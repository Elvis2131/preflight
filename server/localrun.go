package server

// P1's half of the local run (PC-173). The UI talks only to P1. P1:
//
//   - runs the static gate on a submitted design (the same checks AssessCanvas applies before
//     ingest: placement, network controls, app links, and that something can be built at all).
//     Findings do NOT block a build: a design with failing findings is exactly what this product
//     exists to look at; the gate refuses only a design that cannot be built or that AWS would
//     reject for shape reasons;
//   - before all of that, asks the runner what this computer lacks (Docker, OpenTofu), so that a person
//     hears it before the design is taken for the cause;
//   - forwards an accepted design to the runner (P3) by URL, which does every Docker, OpenTofu and
//     Floci action (ADR-007 section 6);
//   - pumps the runner's event log into its own store, so a reload or restart loses nothing;
//   - asks the reason worker (P2) to explain apply errors it has no built-in text for, after the
//     raw error is already on screen, and records what comes back;
//   - projects the stored stream into a Timeline (timeline.go) and streams that to the UI.
//
// P1 starts no process, drives no container and contacts no Floci.

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"preflight/applyerr"
	"preflight/core"
	"preflight/generate"
	awsprovider "preflight/providers/aws"
)

func (s *Store) migrateLocalRuns() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS local_events (
	session_id TEXT NOT NULL,
	seq        INTEGER NOT NULL,
	at         TEXT NOT NULL,
	event_json TEXT NOT NULL,
	PRIMARY KEY (session_id, seq)
)`)
	return err
}

// AppendRunEvent stores one event on a session's stream and returns it with its Seq.
func (s *Store) AppendRunEvent(sessionID string, ev RunEvent) (RunEvent, error) {
	s.appendMu.Lock()
	defer s.appendMu.Unlock()
	var max sql.NullInt64
	if err := s.db.QueryRow(`SELECT MAX(seq) FROM local_events WHERE session_id = ?`, sessionID).Scan(&max); err != nil {
		return ev, err
	}
	ev.Seq = int(max.Int64) + 1
	if ev.At.IsZero() {
		ev.At = time.Now().UTC()
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return ev, err
	}
	_, err = s.db.Exec(`INSERT INTO local_events (session_id, seq, at, event_json) VALUES (?, ?, ?, ?)`,
		sessionID, ev.Seq, ev.At.UTC().Format(time.RFC3339Nano), string(b))
	return ev, err
}

// ListRunEvents returns a session's stream in order. Never nil.
func (s *Store) ListRunEvents(sessionID string) ([]RunEvent, error) {
	rows, err := s.db.Query(`SELECT event_json FROM local_events WHERE session_id = ? ORDER BY seq`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RunEvent{}
	for rows.Next() {
		var js string
		if err := rows.Scan(&js); err != nil {
			return nil, err
		}
		var ev RunEvent
		if json.Unmarshal([]byte(js), &ev) == nil {
			out = append(out, ev)
		}
	}
	return out, rows.Err()
}

// lastRunnerSeq is the highest runner sequence number already stored, the pump's resume point.
func (s *Store) lastRunnerSeq(sessionID string) int {
	evs, _ := s.ListRunEvents(sessionID)
	max := 0
	for _, e := range evs {
		if e.Stop != nil {
			max = 0 // a new runner session after a stop numbers its events from 1 again
			continue
		}
		if e.Lab != nil && e.Lab.Seq > max {
			max = e.Lab.Seq
		}
	}
	return max
}

const localActiveKey = "local_active:"

func (s *Store) setLocalActive(sessionID string, active bool) {
	v := "false"
	if active {
		v = "true"
	}
	_, _ = s.db.Exec(`INSERT INTO settings (key, value_json, updated_at) VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json, updated_at=excluded.updated_at`, localActiveKey+sessionID, v, time.Now().UTC().Format(time.RFC3339Nano))
}

func (s *Store) localActive(sessionID string) bool {
	var v string
	return s.db.QueryRow(`SELECT value_json FROM settings WHERE key = ?`, localActiveKey+sessionID).Scan(&v) == nil && v == "true"
}

// ---- the controller ----------------------------------------------------------------

type localSession struct {
	mu     sync.Mutex
	cancel context.CancelFunc // stops the pump
	pumpID int                // which pump owns cancel, so a dying pump cannot clear a newer one
	doc    core.CanvasDocument
	bundle generate.Bundle
	subs   map[chan struct{}]struct{}
}

type localRuns struct {
	mu       sync.Mutex
	sessions map[string]*localSession
	closed   bool
}

func (s *Store) local() *localRuns {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	if s.localRunsState == nil {
		s.localRunsState = &localRuns{sessions: map[string]*localSession{}}
	}
	return s.localRunsState
}

func (l *localRuns) session(id string) *localSession {
	l.mu.Lock()
	defer l.mu.Unlock()
	ss := l.sessions[id]
	if ss == nil {
		ss = &localSession{subs: map[chan struct{}]struct{}{}}
		l.sessions[id] = ss
	}
	return ss
}

func (l *localRuns) isClosed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

func (ss *localSession) notify() {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	for ch := range ss.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (s *Store) closeLocalRuns() {
	l := s.local()
	l.mu.Lock()
	l.closed = true
	for _, ss := range l.sessions {
		ss.mu.Lock()
		if ss.cancel != nil {
			ss.cancel()
		}
		ss.mu.Unlock()
	}
	l.mu.Unlock()
}

// ---- the static gate -----------------------------------------------------------------

// GateLocalDesign runs the checks that decide whether a design can be built locally at all, and
// returns each problem in words. nil means the design may be built.
func GateLocalDesign(doc core.CanvasDocument) ([]CheckProblem, generate.Bundle, error) {
	if len(doc.Nodes) == 0 {
		return []CheckProblem{{Text: "The drawing is empty. Add a service first, for example an SQS queue or a DynamoDB table"}}, generate.Bundle{}, nil
	}
	var out []CheckProblem
	for _, vs := range [][]core.PlacementViolation{core.ValidateCanvasPlacement(doc), core.ValidateCanvasNetworkControls(doc), core.ValidateCanvasAppLinks(doc)} {
		for _, v := range vs {
			out = append(out, CheckProblem{NodeID: v.ResourceID, Text: v.Message})
		}
	}
	if len(out) > 0 {
		return out, generate.Bundle{}, nil
	}
	registry, err := loadMergedRegistry()
	if err != nil {
		return nil, generate.Bundle{}, err
	}
	bundle, err := generate.Generate(doc, registry)
	if err != nil {
		return []CheckProblem{{Text: "the design cannot be turned into infrastructure: " + strings.TrimPrefix(err.Error(), "generate: ")}}, generate.Bundle{}, nil
	}
	for _, id := range slices.Sorted(maps.Keys(bundle.SeveralVPCs)) {
		out = append(out, CheckProblem{NodeID: id, Text: "It is used in more than one VPC: " + bundle.SeveralVPCs[id] + ". It can belong to only one. Draw another one like it for the other VPC, and choose that one for everything there"})
	}
	if len(out) > 0 {
		return out, generate.Bundle{}, nil
	}
	if len(bundle.Addresses) == 0 {
		for _, u := range bundle.Unsupported { // what the person can change in the drawing, when there is something
			if u.Reason != generate.NotWritten && !awsprovider.NotInLocalAWS(u.ServiceID) {
				out = append(out, CheckProblem{NodeID: u.NodeID, Text: capital(u.Reason)})
			}
		}
		if len(out) > 0 {
			return out, generate.Bundle{}, nil
		}
		return []CheckProblem{{Text: "Preflight cannot build any of these services locally yet. Add one that it can, for example an SQS queue or a DynamoDB table"}}, generate.Bundle{}, nil
	}
	return nil, bundle, nil
}

// LocalSubmit is the body of PUT /sessions/{id}/local/design.
type LocalSubmit struct {
	Canvas core.CanvasDocument `json:"canvas"`
	Region string              `json:"region,omitempty"`
}

// noRunner is what every request gets when P1 has no runner, or none that answers. P1 starts nothing itself.
func (s *Store) noRunner() *APIError {
	w, _ := needWords(s.runnerMissing(), "")
	return newAPIError(http.StatusServiceUnavailable, "runner_unavailable", "%s %s", w.Explanation, w.Fix)
}

func (s *Store) runnerMissing() string {
	if s.runner == nil {
		return runnerNotSet
	}
	return "runner_unavailable"
}

// How long P1 waits for an answer of the runner. The long one is for what the runner itself gives minutes (a removal, a
// journey, a fault test, a push), and is longer than any of those.
const (
	runnerQuick = 45 * time.Second
	runnerLong  = 9 * time.Minute
)

// tooSlow is the answer when a runner that is there did not finish in time.
func tooSlow() *APIError {
	return newAPIError(http.StatusGatewayTimeout, "runner_slow", "This took longer than Preflight waits for it. It may still be going on. Look again in a few minutes before you start it once more.")
}

func (s *Store) runnerReq(ctx context.Context, method, path string, body any) (*http.Response, error) {
	return s.runnerReqFor(ctx, runnerQuick, method, path, body)
}

func (s *Store) runnerReqFor(ctx context.Context, wait time.Duration, method, path string, body any) (*http.Response, error) {
	if s.runner == nil {
		return nil, s.noRunner()
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.runner.url+path, rd)
	if err != nil {
		return nil, s.noRunner()
	}
	req.Header.Set("X-Preflight-Runner", "1")
	if body != nil || method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: wait}).Do(req)
	var slow net.Error
	if errors.As(err, &slow) && slow.Timeout() {
		return nil, tooSlow()
	}
	if err != nil {
		return nil, s.noRunner()
	}
	return resp, nil
}

// ---- what the build needs from this computer --------------------------------------------

// runnerNeed and runnerNeeds mirror locallab.Need and locallab.NeedsResult.
type runnerNeed struct {
	Code    string `json:"code"`
	ForApps bool   `json:"forApps"`
	Output  string `json:"output"`
}

type runnerNeeds struct {
	OS            string       `json:"os"`
	Needs         []runnerNeed `json:"needs"`
	EngineOnLinux bool         `json:"engineOnLinux"`
}

// NotReadyError says that a build was not started, because this computer lacks something it needs.
// Nothing about the design was looked at or stored.
type NotReadyError struct{ Needs []LocalNeed }

func (e *NotReadyError) Error() string { return needsText(e.Needs) }

// LocalNeeds asks the runner what a build of doc needs from this computer and does not find. The list is
// empty when the build can start. A runner that cannot tell is no reason to stop: the build then finds out.
func (s *Store) LocalNeeds(ctx context.Context, doc core.CanvasDocument) []LocalNeed {
	out := []LocalNeed{}
	ctx, cancel := context.WithTimeout(ctx, needsWait)
	defer cancel()
	resp, err := s.runnerReq(ctx, http.MethodPost, "/v1/local/needs", map[string]any{"apps": hasLinkedApp(doc), "externalEndpoint": s.ownFloci()})
	if err != nil {
		if s.runner != nil && ctx.Err() != nil {
			return out // it is there, and slow
		}
		need, _ := localNeed(runnerNeed{Code: s.runnerMissing()}, "")
		need.Code = "runner_unavailable"
		return append(out, need)
	}
	defer resp.Body.Close()
	var got runnerNeeds
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&got) != nil {
		return out
	}
	for _, n := range got.Needs {
		if need, ok := localNeed(n, got.OS); ok {
			out = append(out, need)
		}
	}
	return out
}

// containerWarnings are what can keep the apps from the Floci server at endpoint, which is one the person named. For a
// server on this computer that depends on the Docker there, so the runner is asked. Without a runner nothing is built.
func (s *Store) containerWarnings(ctx context.Context, endpoint string) []string {
	if !awsprovider.FlociEndpointIsLoopback(endpoint) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, needsWait)
	defer cancel()
	var got runnerNeeds
	if resp, err := s.runnerReq(ctx, http.MethodPost, "/v1/local/needs", map[string]any{"apps": true, "externalEndpoint": endpoint}); err == nil {
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&got) != nil {
			got = runnerNeeds{}
		}
	}
	if w := awsprovider.FlociContainerWarning(endpoint, got.EngineOnLinux); w != "" {
		return []string{w}
	}
	return nil
}

// needsWait is a little more than the runner allows itself.
const needsWait = 2500 * time.Millisecond

func hasLinkedApp(doc core.CanvasDocument) bool {
	return slices.ContainsFunc(doc.Nodes, func(n core.CanvasNode) bool { return n.AppLink != nil })
}

// ownFloci is the Floci server the person named in Settings, or "".
func (s *Store) ownFloci() string {
	if st, err := s.GetFlociSettings(); err == nil && st.Mode == FlociExternal {
		return st.Endpoint
	}
	return ""
}

// SubmitLocal makes sure that this computer can build, gates the design, forwards it to the runner and
// makes sure its events are being stored.
func (s *Store) SubmitLocal(ctx context.Context, sessionID string, in LocalSubmit) error {
	if s.runner == nil {
		return s.noRunner()
	}
	if needs := s.LocalNeeds(ctx, in.Canvas); len(needs) > 0 {
		return &NotReadyError{Needs: needs}
	}
	if err := s.EnsureSession(sessionID); err != nil {
		return err
	}
	if s.runnerForgot(ctx, sessionID) {
		s.endLost(ctx, sessionID, func() bool { return s.lastRunnerSeq(sessionID) > 0 })
	}
	_, _ = s.AppendRunEvent(sessionID, RunEvent{Source: "p1", Check: &CheckEvent{Status: "running"}})
	problems, bundle, err := GateLocalDesign(in.Canvas)
	if err != nil {
		return err
	}
	ls := s.local().session(sessionID)
	if len(problems) > 0 {
		texts := make([]string, len(problems))
		for i, p := range problems {
			texts[i] = p.Text
			if p.NodeID != "" {
				texts[i] = p.NodeID + ": " + p.Text
			}
		}
		_, _ = s.AppendRunEvent(sessionID, RunEvent{Source: "p1", Check: &CheckEvent{Status: "failed", Violations: texts, Problems: problems}})
		ls.notify()
		return newAPIError(http.StatusUnprocessableEntity, "invalid_local_design",
			"the design cannot be built locally (%d problem(s)): %s", len(problems), strings.Join(texts, "; "))
	}
	notBuilt, why := make([]string, len(bundle.Unsupported)), make(map[string]string, len(bundle.Unsupported))
	for i, u := range bundle.Unsupported {
		notBuilt[i], why[u.NodeID] = u.NodeID, u.Reason
		if awsprovider.NotInLocalAWS(u.ServiceID) {
			why[u.NodeID] = "not available in the local AWS (Floci)"
		}
	}
	_, _ = s.AppendRunEvent(sessionID, RunEvent{Source: "p1", Check: &CheckEvent{Status: "passed", NotBuilt: notBuilt, NotBuiltWhy: why}})

	resp, err := s.runnerReq(ctx, http.MethodPut, "/v1/local/sessions/"+sessionID+"/design",
		map[string]any{"canvas": in.Canvas, "region": in.Region, "externalEndpoint": s.ownFloci()})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if e.Error == "" {
			e.Error = "the runner did not accept the design"
		}
		return newAPIError(http.StatusUnprocessableEntity, "local_build_refused", "%s", e.Error)
	}
	ls.mu.Lock()
	ls.doc, ls.bundle = in.Canvas, bundle
	ls.mu.Unlock()
	// Kept so the report can say which services of this design the local lab could not exercise (PC-176).
	if b, err := json.Marshal(in.Canvas); err == nil {
		_ = s.putSetting(localDesignKey+sessionID, string(b))
	}
	s.setLocalActive(sessionID, true)
	s.startPump(sessionID)
	ls.notify()
	return nil
}

// CancelLocal stops the running build, keeping the last good environment. It goes on when the page that asked is closed.
func (s *Store) CancelLocal(ctx context.Context, sessionID string) error {
	resp, err := s.runnerReqFor(context.WithoutCancel(ctx), runnerLong, http.MethodPost, "/v1/local/sessions/"+sessionID+"/cancel", map[string]string{})
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// StopLocal tears the environment down and stops rebuilding on edits. It goes on when the page that asked is closed.
func (s *Store) StopLocal(ctx context.Context, sessionID string) error {
	s.setLocalActive(sessionID, false)
	resp, err := s.runnerReqFor(context.WithoutCancel(ctx), runnerLong, http.MethodPost, "/v1/local/sessions/"+sessionID+"/stop", map[string]string{})
	if resp != nil {
		resp.Body.Close()
	}
	stop := &StopEvent{}
	if err != nil {
		stop.Error = "the part of Preflight that does this was not running" // what to do now is the answer to the request
		var e *APIError
		if errors.As(err, &e) && e.Code == "runner_slow" {
			stop.Error = "the removal takes longer than Preflight waits for it"
		}
	}
	// The marker is written whether or not the runner confirmed: the timeline must not keep
	// describing an environment the person asked to remove.
	_, _ = s.AppendRunEvent(sessionID, RunEvent{Source: "p1", Stop: stop})
	ls := s.local().session(sessionID)
	ls.mu.Lock()
	cancel := ls.cancel
	ls.cancel = nil
	ls.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	ls.notify()
	return err
}

// runnerForgot reports whether the runner does not know the session whose events are stored: it was
// restarted, and will number the next ones from 1 again.
func (s *Store) runnerForgot(ctx context.Context, sessionID string) bool {
	after := s.lastRunnerSeq(sessionID)
	if after == 0 {
		return false
	}
	resp, err := s.runnerReq(ctx, http.MethodGet, fmt.Sprintf("/v1/local/sessions/%s/events?after=%d&waitMs=0", sessionID, after), nil)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var got runnerEvents
	return resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&got) == nil && got.Gone
}

// endLost ends the stored stream of a session the runner has forgotten, and the pump that follows it.
// still is asked under the lock, so that a build and the pump of the one before it do not both do this.
func (s *Store) endLost(ctx context.Context, sessionID string, still func() bool) {
	ls := s.local().session(sessionID)
	ls.mu.Lock()
	if ctx.Err() != nil || !still() {
		ls.mu.Unlock()
		return
	}
	s.setLocalActive(sessionID, false)
	_, _ = s.AppendRunEvent(sessionID, RunEvent{Source: "p1", Stop: &StopEvent{Lost: true}})
	if ls.cancel != nil {
		ls.cancel()
		ls.cancel = nil
	}
	ls.mu.Unlock()
	ls.notify()
}

// follow goes on reading the events of an environment that is there. Nobody does so after a restart of this process, and the
// environment can be gone by now: the runner says so at once.
func (s *Store) follow(sessionID string) {
	if s.runner == nil || !s.localActive(sessionID) {
		return
	}
	if v, err := s.LocalViewFor(sessionID); err == nil && v.Active {
		s.startPump(sessionID)
	}
}

// ---- the pump ------------------------------------------------------------------------

func (s *Store) startPump(sessionID string) {
	if s.local().isClosed() {
		return
	}
	ls := s.local().session(sessionID)
	ls.mu.Lock()
	if ls.cancel != nil {
		ls.mu.Unlock()
		return // already pumping
	}
	ctx, cancel := context.WithCancel(context.Background())
	ls.cancel = cancel
	ls.pumpID++
	id := ls.pumpID
	ls.mu.Unlock()
	go func() {
		defer func() {
			ls.mu.Lock()
			if ls.pumpID == id {
				ls.cancel = nil
			}
			ls.mu.Unlock()
		}()
		s.pump(ctx, sessionID, ls)
	}()
}

type runnerEvents struct {
	Events []LabEvent `json:"events"`
	Next   int        `json:"next"`
	Gone   bool       `json:"gone"`
}

func (s *Store) pump(ctx context.Context, sessionID string, ls *localSession) {
	after := s.lastRunnerSeq(sessionID)
	failures := 0
	for ctx.Err() == nil {
		resp, err := s.runnerReq(ctx, http.MethodGet, fmt.Sprintf("/v1/local/sessions/%s/events?after=%d&waitMs=20000", sessionID, after), nil)
		var batch runnerEvents
		if err == nil {
			if resp.StatusCode == http.StatusOK {
				err = json.NewDecoder(resp.Body).Decode(&batch)
			} else {
				err = errors.New("runner error")
			}
			resp.Body.Close()
		}
		if err != nil {
			failures++
			if failures > 20 {
				return // the runner has been gone a long while; the next submit starts the pump again
			}
			select {
			case <-time.After(2 * time.Second):
			case <-ctx.Done():
				return
			}
			continue
		}
		failures = 0
		for i := range batch.Events {
			ev := batch.Events[i]
			if _, err := s.AppendRunEvent(sessionID, RunEvent{Source: "p3", At: ev.At, Lab: &ev}); err != nil {
				continue
			}
			if ev.Phase == "failed" && len(ev.BoxErrors) > 0 {
				go s.explainErrors(sessionID, ls, ev.BoxErrors)
			}
		}
		if batch.Next > after {
			after = batch.Next
		}
		if len(batch.Events) > 0 {
			ls.notify()
		}
		if batch.Gone {
			// Not because the person stopped it: then it would not be active.
			s.endLost(ctx, sessionID, func() bool { v, err := s.LocalViewFor(sessionID); return err == nil && v.Active })
			return
		}
	}
}

// ---- AI explanations (PC-167) ---------------------------------------------------------

// aiErrorContext mirrors reason.ErrorContext's JSON (P1 may not import reason/).
type aiErrorContext struct {
	ID              string            `json:"id"`
	Address         string            `json:"address,omitempty"`
	NodeID          string            `json:"node_id,omitempty"`
	ErrorText       string            `json:"error_text"`
	GeneratedConfig string            `json:"generated_config,omitempty"`
	NodeSettings    map[string]string `json:"node_settings,omitempty"`
}

// explainErrors asks the reason worker to explain each apply error that has no built-in text.
// It runs after the raw error is stored and shown, never blocks anything, and always ends by
// recording an outcome for every error (an explanation, or none) so the UI stops waiting.
func (s *Store) explainErrors(sessionID string, ls *localSession, boxErrs []applyerr.BoxError) {
	ls.mu.Lock()
	doc, bundle := ls.doc, ls.bundle
	ls.mu.Unlock()
	nodes := map[string]core.CanvasNode{}
	for _, n := range doc.Nodes {
		nodes[n.ID] = n
	}
	var ctxs []aiErrorContext
	byID := map[string]applyerr.BoxError{}
	for _, b := range boxErrs {
		if !applyerr.NeedsAI(b) {
			continue
		}
		c := aiErrorContext{ID: b.NodeID + "|" + b.Address, Address: b.Address, NodeID: b.NodeID, ErrorText: b.Raw,
			GeneratedConfig: applyerr.ResourceConfig(bundle.Files, b.Address)}
		if n, ok := nodes[b.NodeID]; ok {
			c.NodeSettings = map[string]string{}
			for k, v := range n.Capability {
				c.NodeSettings[k] = v
			}
			for k, v := range n.Sizing {
				c.NodeSettings[k] = v
			}
		}
		ctxs = append(ctxs, c)
		byID[c.ID] = b
	}
	if len(ctxs) == 0 {
		return
	}
	done := map[string]bool{}
	record := func(c aiErrorContext, exp *AIExplanation) {
		done[c.ID] = true
		s.AppendRunEvent(sessionID, RunEvent{Source: "p2", AI: &AIEvent{NodeID: c.NodeID, Address: c.Address, Explanation: exp}})
		ls.notify()
	}
	defer func() { // whatever happened, nobody is left waiting
		for _, c := range ctxs {
			if !done[c.ID] {
				record(c, nil)
			}
		}
	}()
	if s.reasonWorker == nil {
		return
	}
	body, _ := json.Marshal(map[string]any{"errors": ctxs})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.reasonWorker.url+"/v1/explain-error", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.reasonWorker.client.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return // 503 degraded (no key) or a failure: the raw error and the box are already shown
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	var event string
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data := strings.TrimPrefix(line, "data: ")
			switch event {
			case "explanation":
				var exp AIExplanation
				if json.Unmarshal([]byte(data), &exp) == nil {
					if c, ok := findCtx(ctxs, exp.ErrorID); ok {
						record(c, &exp)
					}
				}
			case "rejected":
				var rej struct {
					ErrorID string `json:"error_id"`
				}
				if json.Unmarshal([]byte(data), &rej) == nil {
					if c, ok := findCtx(ctxs, rej.ErrorID); ok {
						record(c, nil)
					}
				}
			}
		}
	}
}

func findCtx(ctxs []aiErrorContext, id string) (aiErrorContext, bool) {
	for _, c := range ctxs {
		if c.ID == id {
			return c, true
		}
	}
	return aiErrorContext{}, false
}

// ---- the view the UI reads ------------------------------------------------------------

// LocalView is GET /sessions/{id}/local.
type LocalView struct {
	RunnerAvailable bool `json:"runnerAvailable"`
	// Active: an environment exists or is being built, and has not been stopped; the canvas keeps
	// submitting edits while this is true. A build that ended without an environment waits for the person.
	Active   bool     `json:"active"`
	Timeline Timeline `json:"timeline"`
}

// StepHistoryFor returns how long earlier finished runs of the session took per step, from the
// stored stream: the only source of estimates. The run currently shown is excluded.
func StepHistoryFor(events []RunEvent, current Timeline) StepHistory {
	var readies []int
	for i, e := range events {
		if e.Lab != nil && e.Lab.Phase == "ready" {
			readies = append(readies, i)
		}
	}
	if n := len(readies); n > 0 && current.Status == RunReady && events[readies[n-1]].Lab.Generation == current.Generation {
		readies = readies[:n-1]
	}
	if len(readies) > 5 {
		readies = readies[len(readies)-5:]
	}
	h := StepHistory{}
	for _, idx := range readies {
		for id, d := range StepDurations(ProjectTimeline(events[:idx+1], nil)) {
			h[id] = append(h[id], d)
		}
	}
	return h
}

// LocalViewFor builds the view for a session.
func (s *Store) LocalViewFor(sessionID string) (LocalView, error) {
	events, err := s.ListRunEvents(sessionID)
	if err != nil {
		return LocalView{}, err
	}
	base := ProjectTimeline(events, nil)
	ended := !base.HasEnvironment && (base.Status == RunFailed || base.Status == RunCancelled || base.Status == RunStopped)
	return LocalView{
		RunnerAvailable: s.runner != nil,
		Active:          s.localActive(sessionID) && !ended,
		Timeline:        ProjectTimeline(events, StepHistoryFor(events, base)),
	}, nil
}

// ---- handlers ------------------------------------------------------------------------

// PutLocalDesignHandler serves PUT /sessions/{id}/local/design.
func PutLocalDesignHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in LocalSubmit
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&in); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}
		if err := store.SubmitLocal(r.Context(), r.PathValue("id"), in); err != nil {
			var notReady *NotReadyError
			if errors.As(err, &notReady) {
				writeJSONStatus(w, http.StatusConflict, struct {
					errorBody
					Needs []LocalNeed `json:"needs"`
				}{errorBody{Code: "computer_not_ready", Message: notReady.Error()}, notReady.Needs})
				return
			}
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusAccepted, map[string]bool{"accepted": true})
	}
}

// CheckLocalHandler serves POST /sessions/{id}/local/check: what this computer lacks for a build of the
// design in the body. It starts nothing and stores nothing.
func CheckLocalHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in LocalSubmit
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&in); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string][]LocalNeed{"needs": store.LocalNeeds(r.Context(), in.Canvas)})
	}
}

// CancelLocalHandler serves POST /sessions/{id}/local/cancel.
func CancelLocalHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := store.CancelLocal(r.Context(), r.PathValue("id")); err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]bool{"cancelled": true})
	}
}

// StopLocalHandler serves POST /sessions/{id}/local/stop.
func StopLocalHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := store.StopLocal(r.Context(), r.PathValue("id")); err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]bool{"stopped": true})
	}
}

// GetLocalHandler serves GET /sessions/{id}/local.
func GetLocalHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		store.follow(r.PathValue("id"))
		v, err := store.LocalViewFor(r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, v)
	}
}

// StreamLocalHandler serves GET /sessions/{id}/local/stream: Server-Sent Events, each carrying the
// current projected view. The first event is sent at once; later ones whenever the stream changes
// (coalesced), with a heartbeat so a proxy does not close an idle connection.
func StreamLocalHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			writeError(w, newAPIError(http.StatusInternalServerError, "streaming_unsupported", "streaming unsupported"))
			return
		}
		id := r.PathValue("id")
		ls := store.local().session(id)
		ch := make(chan struct{}, 1)
		ls.mu.Lock()
		ls.subs[ch] = struct{}{}
		ls.mu.Unlock()
		defer func() {
			ls.mu.Lock()
			delete(ls.subs, ch)
			ls.mu.Unlock()
		}()
		view := func() ([]byte, error) {
			v, err := store.LocalViewFor(id)
			if err != nil {
				return nil, err
			}
			b, err := json.Marshal(v)
			if err != nil {
				return nil, errEncoding(err)
			}
			return b, nil
		}
		send := func(b []byte) {
			fmt.Fprintf(w, "event: view\ndata: %s\n\n", b)
			flusher.Flush()
		}
		b, err := view()
		if err != nil {
			writeError(w, err) // nothing is sent yet, so the caller still gets a real error
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		send(b)
		store.follow(id)
		heartbeat := time.NewTicker(15 * time.Second)
		defer heartbeat.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ch:
				time.Sleep(80 * time.Millisecond) // coalesce a burst into one update
				select {
				case <-ch:
				default:
				}
				b, err := view()
				if err != nil {
					return
				}
				send(b)
			case <-heartbeat.C:
				fmt.Fprint(w, ": heartbeat\n\n")
				flusher.Flush()
				store.follow(id) // it gives up when the runner does not answer for long
			}
		}
	}
}
