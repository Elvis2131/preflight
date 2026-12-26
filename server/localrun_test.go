package server_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/applyerr"
	"preflight/core"
	"preflight/server"
)

// fakeLocalRunner stands in for P3: it records what P1 sent and serves a scripted event log.
type fakeLocalRunner struct {
	mu       sync.Mutex
	designs  []map[string]any
	headers  []http.Header
	paths    []string
	afters   []int
	events   []server.LabEvent
	gone     bool
	rejectBy string // when set, PUT design answers 422 with this error
	needs    string // the body POST /v1/local/needs answers with; empty answers as a runner without that question
	asked    []map[string]any
}

func (f *fakeLocalRunner) push(evs ...server.LabEvent) {
	f.mu.Lock()
	for _, e := range evs {
		e.Seq = len(f.events) + 1
		if e.At.IsZero() {
			e.At = time.Now().UTC()
		}
		f.events = append(f.events, e)
	}
	f.mu.Unlock()
}

func (f *fakeLocalRunner) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.paths = append(f.paths, r.Method+" "+r.URL.Path)
		f.headers = append(f.headers, r.Header.Clone())
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/design"):
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			f.designs = append(f.designs, body)
			rej := f.rejectBy
			f.mu.Unlock()
			if rej != "" {
				w.WriteHeader(422)
				json.NewEncoder(w).Encode(map[string]string{"error": rej})
				return
			}
			w.WriteHeader(202)
			json.NewEncoder(w).Encode(map[string]bool{"accepted": true})
		case r.URL.Path == "/v1/local/needs":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			f.asked = append(f.asked, body)
			needs := f.needs
			f.mu.Unlock()
			if needs == "" {
				http.NotFound(w, r)
				return
			}
			w.Write([]byte(needs))
		case strings.HasSuffix(r.URL.Path, "/events"):
			after, _ := strconv.Atoi(r.URL.Query().Get("after"))
			f.mu.Lock()
			f.afters = append(f.afters, after)
			var out []server.LabEvent
			for _, e := range f.events {
				if e.Seq > after {
					out = append(out, e)
				}
			}
			gone := f.gone
			f.mu.Unlock()
			if out == nil {
				out = []server.LabEvent{}
				time.Sleep(50 * time.Millisecond)
			}
			next := after
			if len(out) > 0 {
				next = out[len(out)-1].Seq
			}
			json.NewEncoder(w).Encode(map[string]any{"events": out, "next": next, "gone": gone && len(out) == 0})
		default:
			json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (f *fakeLocalRunner) sawPath(sub string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.paths {
		if strings.Contains(p, sub) {
			return true
		}
	}
	return false
}

func localStore(t *testing.T, runner *fakeLocalRunner) *server.Store {
	t.Helper()
	store := settingsStore(t)
	if runner != nil {
		store.AttachRunner(runner.serve(t).URL)
	}
	return store
}

func goodDesign() core.CanvasDocument {
	return core.CanvasDocument{Nodes: []core.CanvasNode{
		{ID: "jobs", Type: core.NodeTypeQueueStream, Label: "Jobs", Capability: map[string]string{"visibility_timeout_seconds": "30"}, ServiceID: "aws_sqs_queue"},
	}}
}

func view(t *testing.T, store *server.Store, id string) server.LocalView {
	t.Helper()
	v, err := store.LocalViewFor(id)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestLocal_AGoodDesignIsForwardedWithTheSavedFlociChoice_AndItsEventsAreStoredAndProjected(t *testing.T) {
	fr := &fakeLocalRunner{}
	store := localStore(t, fr)
	if _, err := store.SetFlociSettings(server.FlociSettings{Mode: server.FlociExternal, Endpoint: "http://10.0.0.5:4566"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SubmitLocal(context.Background(), "s1", server.LocalSubmit{Canvas: goodDesign(), Region: "eu-west-1"}); err != nil {
		t.Fatalf("SubmitLocal: %v", err)
	}
	if len(fr.designs) != 1 || fr.designs[0]["externalEndpoint"] != "http://10.0.0.5:4566" || fr.designs[0]["region"] != "eu-west-1" {
		t.Fatalf("forwarded = %v; want the design with the saved server and the region", fr.designs)
	}
	if fr.headers[0].Get("X-Preflight-Runner") != "1" || fr.headers[0].Get("Content-Type") != "application/json" {
		t.Errorf("headers = %v; the runner requires its guard header and JSON", fr.headers[0])
	}

	fr.push(
		server.LabEvent{Generation: 1, Phase: "preflight", Step: "prepare_infra", StepStatus: "running", Message: "Writing"},
		server.LabEvent{Generation: 1, Phase: "planned", NodeID: "jobs", Resource: "aws_sqs_queue.jobs", Total: 1, Message: "Will create"},
		server.LabEvent{Generation: 1, Phase: "applying", Step: "create_resources", StepStatus: "running", Message: "Applying"},
		server.LabEvent{Generation: 1, Phase: "applying", NodeID: "jobs", Resource: "aws_sqs_queue.jobs", Message: "Created aws_sqs_queue.jobs", Total: 1, Done: 1},
		server.LabEvent{Generation: 1, Phase: "ready", Message: "Environment ready"},
	)
	waitFor(t, "the run to be ready", func() bool { return view(t, store, "s1").Timeline.Status == server.RunReady })
	v := view(t, store, "s1")
	if !v.Active || !v.RunnerAvailable || !v.Timeline.HasEnvironment || v.Timeline.Nodes["jobs"].State != "ready" {
		t.Errorf("view = %+v", v)
	}
	if st := v.Timeline.Steps[0]; st.ID != "check_design" || st.Status != "done" {
		t.Errorf("the check step = %+v; want done (the gate passed before the runner was asked)", st)
	}
	stored, _ := store.ListRunEvents("s1")
	for i, e := range stored {
		if e.Seq != i+1 {
			t.Fatalf("stored event %d has seq %d; the stored stream must be contiguous", i, e.Seq)
		}
	}
}

func TestLocal_TheStaticGateStopsADesignThatCannotBeBuilt_NothingIsForwarded(t *testing.T) {
	fr := &fakeLocalRunner{}
	store := localStore(t, fr)
	nothing := core.CanvasDocument{Nodes: []core.CanvasNode{{ID: "d", Type: core.NodeTypeDNS, Label: "DNS"}}}
	token := "ghp_PLANTEDgatetoken1234567890"
	badLink := goodDesign()
	badLink.Nodes = append(badLink.Nodes, core.CanvasNode{ID: "app", Type: core.NodeTypeCompute, Label: "App",
		AppLink: &core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "github", Repo: "https://x:" + token + "@github.com/a/b"}, Dockerfile: "Dockerfile"}})
	for name, doc := range map[string]core.CanvasDocument{"nothing buildable": nothing, "a credential in an app link": badLink} {
		err := store.SubmitLocal(context.Background(), "gate-"+strings.ReplaceAll(name, " ", "-"), server.LocalSubmit{Canvas: doc})
		var apiErr *server.APIError
		if err == nil || !asAPIError(err, &apiErr) || apiErr.Code != "invalid_local_design" || apiErr.Status != 422 {
			t.Errorf("%s: err = %v, want 422 invalid_local_design", name, err)
			continue
		}
		if strings.Contains(apiErr.Message, token) {
			t.Errorf("%s: the message repeats the credential", name)
		}
		id := "gate-" + strings.ReplaceAll(name, " ", "-")
		v := view(t, store, id)
		if v.Timeline.Status != server.RunFailed || v.Timeline.Steps[0].Status != "failed" || len(v.Timeline.Steps[0].Failures) != 1 {
			t.Errorf("%s: timeline = %+v; want the check step failed with the reasons", name, v.Timeline.Steps[0])
		}
		if v.Active {
			t.Errorf("%s: a refused design made the session active", name)
		}
	}
	if len(fr.designs) != 0 {
		t.Errorf("refused designs were forwarded: %v", fr.designs)
	}
}

// A design with FAILING FINDINGS is exactly what this product exists to look at. The gate must
// not refuse it.
func TestLocal_FailingFindingsDoNotBlockABuild(t *testing.T) {
	fr := &fakeLocalRunner{}
	store := localStore(t, fr)
	d := core.CanvasDocument{Nodes: []core.CanvasNode{
		{ID: "db", Type: core.NodeTypeManagedDatabase, Label: "DB", Capability: map[string]string{"encryption_mechanism": "false"}, ServiceID: "aws_db_instance"},
		{ID: "jobs", Type: core.NodeTypeQueueStream, Label: "Jobs", ServiceID: "aws_sqs_queue"},
	}}
	if err := store.SubmitLocal(context.Background(), "findings", server.LocalSubmit{Canvas: d}); err != nil {
		t.Fatalf("a design with an unencrypted database was refused: %v", err)
	}
	if len(fr.designs) != 1 {
		t.Error("the design was not forwarded")
	}
}

func asAPIError(err error, target **server.APIError) bool {
	if e, ok := err.(*server.APIError); ok {
		*target = e
		return true
	}
	return false
}

func TestLocal_WithoutARunnerNothingStartsAndTheViewSaysSo(t *testing.T) {
	store := localStore(t, nil)
	err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: goodDesign()})
	var apiErr *server.APIError
	if err == nil || !asAPIError(err, &apiErr) || apiErr.Code != "runner_unavailable" {
		t.Fatalf("err = %v, want runner_unavailable", err)
	}
	v := view(t, store, "s")
	if v.RunnerAvailable || v.Active || v.Timeline.Status != server.RunIdle {
		t.Errorf("view = %+v", v)
	}
}

func TestLocal_ThePumpResumesFromTheStoredCursor_AfterARestart(t *testing.T) {
	fr := &fakeLocalRunner{}
	fr.push(server.LabEvent{Generation: 1, Phase: "preflight", Step: "prepare_infra", StepStatus: "running", Message: "x"},
		server.LabEvent{Generation: 1, Phase: "ready", Message: "ready"})
	store := localStore(t, fr)
	if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: goodDesign()}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "two runner events stored", func() bool {
		evs, _ := store.ListRunEvents("s")
		n := 0
		for _, e := range evs {
			if e.Lab != nil {
				n++
			}
		}
		return n == 2
	})
	fr.push(server.LabEvent{Generation: 1, Phase: "pending", Message: "Changes pending"})
	waitFor(t, "the third event", func() bool { return view(t, store, "s").Timeline.PendingChanges })
	fr.mu.Lock()
	afters := append([]int(nil), fr.afters...)
	fr.mu.Unlock()
	sawCursor := false
	for _, a := range afters {
		if a == 2 {
			sawCursor = true
		}
	}
	if !sawCursor {
		t.Errorf("poll cursors = %v; want the pump to ask for events after 2, not replay from 0", afters)
	}
	// No event was stored twice.
	evs, _ := store.ListRunEvents("s")
	seen := map[int]bool{}
	for _, e := range evs {
		if e.Lab != nil {
			if seen[e.Lab.Seq] {
				t.Fatalf("runner event %d stored twice", e.Lab.Seq)
			}
			seen[e.Lab.Seq] = true
		}
	}
}

func TestLocal_CancelAndStopAreForwarded_StopEndsTheActiveState(t *testing.T) {
	fr := &fakeLocalRunner{}
	store := localStore(t, fr)
	if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: goodDesign()}); err != nil {
		t.Fatal(err)
	}
	if !view(t, store, "s").Active {
		t.Fatal("not active after a submit")
	}
	if err := store.CancelLocal(context.Background(), "s"); err != nil || !fr.sawPath("POST /v1/local/sessions/s/cancel") {
		t.Errorf("cancel: %v %v", err, fr.paths)
	}
	if err := store.StopLocal(context.Background(), "s"); err != nil || !fr.sawPath("POST /v1/local/sessions/s/stop") {
		t.Errorf("stop: %v %v", err, fr.paths)
	}
	if view(t, store, "s").Active {
		t.Error("still active after Stop; edits would keep rebuilding")
	}
}

// --- AI explanations -------------------------------------------------------------

type fakeReasond struct {
	mu     sync.Mutex
	bodies []string
	mode   string // "explain" | "degraded" | "reject"
}

func (f *fakeReasond) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Errors []map[string]any `json:"errors"`
		}
		b := new(strings.Builder)
		sc := bufio.NewReader(r.Body)
		buf, _ := sc.ReadString(0)
		b.WriteString(buf)
		f.mu.Lock()
		f.bodies = append(f.bodies, b.String())
		mode := f.mode
		f.mu.Unlock()
		json.Unmarshal([]byte(b.String()), &req)
		if mode == "degraded" {
			w.WriteHeader(503)
			fmt.Fprint(w, `{"degraded":"no_api_key"}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: started\ndata: {}\n\n")
		for _, e := range req.Errors {
			id, _ := e["id"].(string)
			if mode == "reject" {
				fmt.Fprintf(w, "event: rejected\ndata: {\"error_id\":%q,\"reason\":\"no\",\"kind\":\"invalid\"}\n\n", id)
				continue
			}
			exp, _ := json.Marshal(map[string]any{"error_id": id, "what_went_wrong": "The Elastic IP does not exist.", "likely_cause": "allocation_id points at nothing.",
				"suggested_fix": "Create an Elastic IP.", "cited": []string{"allocation_id"}, "label": "AI-written explanation — a suggestion, not applied", "applied": false,
				"provenance": core.NewProvenance(core.KindLLMReasoned, "reason/test")})
			fmt.Fprintf(w, "event: explanation\ndata: %s\n\n", exp)
		}
		fmt.Fprint(w, "event: done\ndata: {}\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv
}

func failedEvent() server.LabEvent {
	return server.LabEvent{Generation: 1, Phase: "failed", Message: "Apply failed", Error: &server.LabEventError{Code: "apply_failed", Detail: "x"},
		BoxErrors: []applyerr.BoxError{
			{NodeID: "jobs", Address: "aws_sqs_queue.jobs", Class: applyerr.ClassUnknown, Raw: "InvalidAllocationID.NotFound: password=hunter2 not found"},
			{NodeID: "other", Address: "aws_subnet.x", Class: applyerr.ClassCIDROverlap, Explanation: "built in", Raw: "InvalidSubnet.Conflict"},
		}}
}

func TestLocal_AIExplanationsFollowTheRawError_OnlyForErrorsWithNoBuiltInText_AndSendOnlyTheErrorContext(t *testing.T) {
	fr := &fakeLocalRunner{}
	store := localStore(t, fr)
	rd := &fakeReasond{mode: "explain"}
	store.AttachReasonWorker(rd.serve(t).URL)
	if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: goodDesign()}); err != nil {
		t.Fatal(err)
	}
	fr.push(server.LabEvent{Generation: 1, Phase: "applying", Step: "create_resources", StepStatus: "running", Message: "Applying"}, failedEvent())
	waitFor(t, "the AI text", func() bool {
		for _, f := range view(t, store, "s").Timeline.Steps[3].Failures {
			if f.AI != nil {
				return true
			}
		}
		return false
	})

	v := view(t, store, "s")
	fs := v.Timeline.Steps[3].Failures
	var unknown, known *server.StepFailure
	for i := range fs {
		if fs[i].NodeID == "jobs" {
			unknown = &fs[i]
		} else {
			known = &fs[i]
		}
	}
	if unknown == nil || known == nil || unknown.AI == nil || unknown.AIPending || !strings.Contains(unknown.AI.Label, "AI-written") || unknown.Raw == "" {
		t.Fatalf("unknown = %+v known = %+v", unknown, known)
	}
	if known.AI != nil || known.Explanation != "built in" {
		t.Errorf("an error with a built-in explanation was sent to the AI or lost its text: %+v", known)
	}
	// Exactly one error was sent; its context is the error text, the generated config and the
	// node's settings, nothing else.
	rd.mu.Lock()
	body := rd.bodies[0]
	rd.mu.Unlock()
	var sent struct {
		Errors []map[string]any `json:"errors"`
	}
	json.Unmarshal([]byte(body), &sent)
	if len(sent.Errors) != 1 {
		t.Fatalf("sent %d errors, want only the one without built-in text", len(sent.Errors))
	}
	e := sent.Errors[0]
	if e["node_id"] != "jobs" || e["address"] != "aws_sqs_queue.jobs" || !strings.Contains(fmt.Sprint(e["generated_config"]), `resource "aws_sqs_queue"`) {
		t.Errorf("context = %v; want the address, the node and the generated config of that resource", e)
	}
	if ns, _ := e["node_settings"].(map[string]any); ns["visibility_timeout_seconds"] != "30" {
		t.Errorf("node_settings = %v; want the canvas node's settings", e["node_settings"])
	}
	keys := map[string]bool{}
	for k := range e {
		keys[k] = true
	}
	for k := range keys {
		switch k {
		case "id", "address", "node_id", "error_text", "generated_config", "node_settings":
		default:
			t.Errorf("the AI request carries an unexpected field %q", k)
		}
	}
}

func TestLocal_WhenTheAIIsDownOrRefuses_NobodyIsLeftWaiting_AndTheRawErrorStands(t *testing.T) {
	for _, mode := range []string{"degraded", "reject"} {
		fr := &fakeLocalRunner{}
		store := localStore(t, fr)
		store.AttachReasonWorker((&fakeReasond{mode: mode}).serve(t).URL)
		if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: goodDesign()}); err != nil {
			t.Fatal(err)
		}
		fr.push(server.LabEvent{Generation: 1, Phase: "applying", Step: "create_resources", StepStatus: "running", Message: "x"}, failedEvent())
		waitFor(t, mode+": the wait to end", func() bool {
			for _, f := range view(t, store, "s").Timeline.Steps[3].Failures {
				if f.NodeID == "jobs" && !f.AIPending {
					return true
				}
			}
			return false
		})
		for _, f := range view(t, store, "s").Timeline.Steps[3].Failures {
			if f.NodeID == "jobs" && (f.AI != nil || !strings.Contains(f.Raw, "InvalidAllocationID")) {
				t.Errorf("%s: failure = %+v; want no AI text and the raw error intact", mode, f)
			}
		}
	}
	// And with no reason worker configured at all.
	fr := &fakeLocalRunner{}
	store := localStore(t, fr)
	if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: goodDesign()}); err != nil {
		t.Fatal(err)
	}
	fr.push(server.LabEvent{Generation: 1, Phase: "applying", Step: "create_resources", StepStatus: "running", Message: "x"}, failedEvent())
	waitFor(t, "no worker: the wait to end", func() bool {
		for _, f := range view(t, store, "s").Timeline.Steps[3].Failures {
			if f.NodeID == "jobs" && !f.AIPending {
				return true
			}
		}
		return false
	})
}

func TestLocal_TheStreamSendsTheProjectedViewNowAndOnEveryChange(t *testing.T) {
	fr := &fakeLocalRunner{}
	store := localStore(t, fr)
	if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: goodDesign()}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /sessions/{id}/local/stream", server.StreamLocalHandler(store))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/sessions/s/local/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("content type = %s", resp.Header.Get("Content-Type"))
	}
	rd := bufio.NewReader(resp.Body)
	next := func() server.LocalView {
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				t.Fatalf("stream ended: %v", err)
			}
			if strings.HasPrefix(line, "data: ") {
				var v server.LocalView
				json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &v)
				return v
			}
		}
	}
	first := next()
	if first.Timeline.Status == server.RunReady {
		t.Fatal("the first view is already ready")
	}
	fr.push(server.LabEvent{Generation: 1, Phase: "preflight", Step: "prepare_infra", StepStatus: "running", Message: "x"}, server.LabEvent{Generation: 1, Phase: "ready", Message: "ready"})
	for i := 0; i < 5; i++ {
		if next().Timeline.Status == server.RunReady {
			return
		}
	}
	t.Error("the stream never delivered the ready view")
}

// The estimates a run shows come from earlier runs of THIS session that really finished.
func TestLocal_EstimatesAppearOnlyAfterARealRunHasFinished(t *testing.T) {
	fr := &fakeLocalRunner{}
	store := localStore(t, fr)
	if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: goodDesign()}); err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC().Add(-time.Minute)
	run := func(g int, startSec int) []server.LabEvent {
		at := func(s int) time.Time { return base.Add(time.Duration(startSec+s) * time.Second) }
		return []server.LabEvent{
			{Generation: g, At: at(0), Phase: "preflight", Step: "prepare_infra", StepStatus: "running", Message: "x"},
			{Generation: g, At: at(2), Phase: "preflight", Step: "start_aws", StepStatus: "running", Message: "x"},
			{Generation: g, At: at(10), Phase: "applying", Step: "create_resources", StepStatus: "running", Message: "x"},
			{Generation: g, At: at(12), Phase: "applied", Step: "create_resources", StepStatus: "done", Message: "x"},
			{Generation: g, At: at(13), Phase: "ready", Message: "ready"},
		}
	}
	fr.push(run(1, 0)...)
	waitFor(t, "run 1 ready", func() bool { return view(t, store, "s").Timeline.Status == server.RunReady })
	for _, st := range view(t, store, "s").Timeline.Steps {
		if st.EstimateMs != nil {
			t.Errorf("step %s shows an estimate based only on the run being shown", st.ID)
		}
	}
	fr.push(run(2, 20)...)
	waitFor(t, "run 2 ready", func() bool {
		return view(t, store, "s").Timeline.Generation == 2 && view(t, store, "s").Timeline.Status == server.RunReady
	})
	v := view(t, store, "s")
	var start *server.TimelineStep
	for i := range v.Timeline.Steps {
		if v.Timeline.Steps[i].ID == "start_aws" {
			start = &v.Timeline.Steps[i]
		}
	}
	if start == nil || start.EstimateMs == nil || *start.EstimateMs != 8000 {
		t.Errorf("start_aws = %+v; want an estimate of run 1's real 8000ms", start)
	}
}

// After Stop the runner's session is gone and its next one numbers events from 1 again. The pump
// must not resume from the old cursor, or the new environment would never be seen.
func TestLocal_AfterStopTheTimelineSaysStopped_AndANewBuildIsFollowedFromTheStart(t *testing.T) {
	fr := &fakeLocalRunner{}
	store := localStore(t, fr)
	if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: goodDesign()}); err != nil {
		t.Fatal(err)
	}
	fr.push(server.LabEvent{Generation: 1, Phase: "preflight", Step: "prepare_infra", StepStatus: "running", Message: "x"},
		server.LabEvent{Generation: 1, Phase: "applying", NodeID: "jobs", Resource: "aws_sqs_queue.jobs", Message: "x", Total: 1, Done: 1},
		server.LabEvent{Generation: 1, Phase: "ready", Message: "ready"})
	waitFor(t, "ready", func() bool { return view(t, store, "s").Timeline.Status == server.RunReady })

	if err := store.StopLocal(context.Background(), "s"); err != nil {
		t.Fatal(err)
	}
	v := view(t, store, "s")
	if v.Timeline.Status != server.RunStopped || v.Timeline.HasEnvironment || len(v.Timeline.Nodes) != 0 || v.Active {
		t.Fatalf("after stop: %+v; want stopped, no environment, no box states", v.Timeline)
	}

	// A fresh runner session: sequence numbers restart.
	fr.mu.Lock()
	fr.events = nil
	fr.mu.Unlock()
	if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: goodDesign()}); err != nil {
		t.Fatal(err)
	}
	fr.push(server.LabEvent{Generation: 1, Phase: "preflight", Step: "prepare_infra", StepStatus: "running", Message: "x"},
		server.LabEvent{Generation: 1, Phase: "ready", Message: "ready"})
	waitFor(t, "the second environment to be seen", func() bool { return view(t, store, "s").Timeline.Status == server.RunReady })
}

// The runner was restarted. It knows nothing of the environment it had, and numbers its events from 1 again. The next build is
// followed from its first event, and the end of the earlier one is not taken for its end.
func TestLocal_AfterTheRunnerWasRestarted_ANewBuildIsFollowedFromTheStart(t *testing.T) {
	fr := &fakeLocalRunner{}
	store := localStore(t, fr)
	submit := func() {
		t.Helper()
		if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: goodDesign()}); err != nil {
			t.Fatal(err)
		}
	}
	submit()
	fr.push(server.LabEvent{Generation: 1, Phase: "preflight", Step: "prepare_infra", StepStatus: "running", Message: "x"},
		server.LabEvent{Generation: 1, Phase: "planned", NodeID: "jobs", Total: 1, Message: "x"},
		server.LabEvent{Generation: 1, Phase: "failed", Message: "x", Error: &server.LabEventError{Code: "docker_stopped", Detail: "x"}})
	waitFor(t, "the first build to fail", func() bool { return view(t, store, "s").Timeline.Status == server.RunFailed })

	fr.mu.Lock()
	fr.events, fr.gone = nil, true
	fr.mu.Unlock()
	submit()
	fr.mu.Lock()
	fr.gone = false
	fr.mu.Unlock()
	fr.push(server.LabEvent{Generation: 1, Phase: "preflight", Step: "prepare_infra", StepStatus: "running", Message: "x"},
		server.LabEvent{Generation: 1, Phase: "ready", Message: "ready"})
	waitFor(t, "the second build to be seen", func() bool { return view(t, store, "s").Timeline.Status == server.RunReady })
	if v := view(t, store, "s"); !v.Active || len(v.Timeline.Notices) != 0 {
		t.Errorf("the second build: active %v, notices %v", v.Active, v.Timeline.Notices)
	}
}

// The runner was restarted while its environment was shown. It is gone, so the timeline does not go on to say it is there, and
// edits do not build it again by themselves.
func TestLocal_AnEnvironmentTheRunnerLostIsNotShownAsThere(t *testing.T) {
	fr := &fakeLocalRunner{}
	store := localStore(t, fr)
	if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: goodDesign()}); err != nil {
		t.Fatal(err)
	}
	fr.push(server.LabEvent{Generation: 1, Phase: "ready", Message: "ready"})
	waitFor(t, "ready", func() bool { return view(t, store, "s").Timeline.Status == server.RunReady })
	fr.mu.Lock()
	fr.events, fr.gone = nil, true
	fr.mu.Unlock()
	waitFor(t, "the environment to be gone", func() bool { return !view(t, store, "s").Timeline.HasEnvironment })
	v := view(t, store, "s")
	if want := "Preflight was restarted, so the local environment is gone. Press Build locally to build it again."; v.Active || v.Timeline.Status != server.RunStopped || !slices.Equal(v.Timeline.Notices, []string{want}) {
		t.Errorf("active %v, status %q, notices %q", v.Active, v.Timeline.Status, v.Timeline.Notices)
	}
}

// Docker is not running: the person hears it before anything else, and nothing is stored that looks like a failed design.
func TestLocal_WhatTheComputerLacksIsSaidFirst_NothingStartsAndNothingIsRecorded(t *testing.T) {
	fr := &fakeLocalRunner{needs: `{"os":"darwin","needs":[{"code":"docker_stopped","output":"Cannot connect to the Docker daemon"},{"code":"tofu_missing"},{"code":"a_code_of_tomorrow"}]}`}
	store := localStore(t, fr)
	broken := core.CanvasDocument{Nodes: []core.CanvasNode{{ID: "d", Type: core.NodeTypeDNS, Label: "DNS"}}} // a design that has a fault of its own
	err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: broken})
	var notReady *server.NotReadyError
	if !errors.As(err, &notReady) || len(notReady.Needs) != 2 {
		t.Fatalf("err = %v; want what is missing, and nothing about a code nobody has words for", err)
	}
	if n := notReady.Needs[0]; n.What != "Docker is not running on this computer." || n.Todo != "Open Docker Desktop, wait until it says it is running, then press Build locally." || n.Details != "Cannot connect to the Docker daemon" {
		t.Errorf("need = %+v", n)
	}
	if n := notReady.Needs[1]; n.Link == nil || n.Details != "" {
		t.Errorf("need = %+v; want where to get it, and no details when no tool said anything", n)
	}
	if v := view(t, store, "s"); v.Timeline.Status != server.RunIdle || v.Active || len(fr.designs) != 0 {
		t.Errorf("view = %+v, forwarded %d; want nothing started and nothing failed", v, len(fr.designs))
	}
	if evs, _ := store.ListRunEvents("s"); len(evs) != 0 {
		t.Errorf("stored %+v", evs)
	}

	// Over HTTP: the question alone, and the refusal of a build.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("id", "s")
		if r.Method == http.MethodPut {
			server.PutLocalDesignHandler(store)(w, r)
			return
		}
		server.CheckLocalHandler(store)(w, r)
	}))
	defer srv.Close()
	for _, method := range []string{"POST", "PUT"} {
		body, _ := json.Marshal(server.LocalSubmit{Canvas: goodDesign()})
		req, _ := http.NewRequest(method, srv.URL, bytes.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Code    string             `json:"error_code"`
			Message string             `json:"message"`
			Needs   []server.LocalNeed `json:"needs"`
		}
		json.NewDecoder(resp.Body).Decode(&got)
		resp.Body.Close()
		want := map[string]int{"POST": 200, "PUT": 409}[method]
		if resp.StatusCode != want || len(got.Needs) != 2 {
			t.Errorf("%s = %d %+v", method, resp.StatusCode, got)
		}
		if method == "PUT" && (got.Code != "computer_not_ready" || !strings.HasPrefix(got.Message, "Docker is not running on this computer.")) {
			t.Errorf("refusal = %+v", got)
		}
	}

	// Docker is started, and the same press builds.
	fr.mu.Lock()
	fr.needs = `{"os":"darwin","needs":[]}`
	fr.mu.Unlock()
	if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: goodDesign()}); err != nil || len(fr.designs) != 1 {
		t.Errorf("after it was put right: %v, forwarded %d", err, len(fr.designs))
	}
}

func TestLocal_TheCheckAsksForWhatThisDesignAndThisSettingNeed(t *testing.T) {
	fr := &fakeLocalRunner{needs: `{"os":"linux","needs":[{"code":"docker_stopped","forApps":true}]}`}
	store := localStore(t, fr)
	if _, err := store.SetFlociSettings(server.FlociSettings{Mode: server.FlociExternal, Endpoint: "http://10.0.0.5:4566"}); err != nil {
		t.Fatal(err)
	}
	d := goodDesign()
	d.Nodes[0].AppLink = &core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "local", Path: "/x"}, Dockerfile: "Dockerfile"}
	got := store.LocalNeeds(context.Background(), d)
	if fr.asked[0]["apps"] != true || fr.asked[0]["externalEndpoint"] != "http://10.0.0.5:4566" {
		t.Errorf("asked %v", fr.asked)
	}
	if len(got) != 1 || got[0].What != "Docker is not running on this computer. The app that is linked to a service needs it." || strings.Contains(got[0].Todo, "Docker Desktop") {
		t.Errorf("needs = %+v; want why Docker is needed at all, and nothing about an app this system does not have", got)
	}
	store.LocalNeeds(context.Background(), goodDesign())
	if fr.asked[1]["apps"] != false {
		t.Errorf("asked %v", fr.asked[1])
	}
}

func TestLocal_WithoutARunnerThatIsWhatIsMissing(t *testing.T) {
	store := localStore(t, nil)
	if got := store.LocalNeeds(context.Background(), goodDesign()); len(got) != 1 || got[0].Code != "runner_unavailable" {
		t.Errorf("no runner: %+v", got)
	}
	gone := httptest.NewServer(http.NotFoundHandler())
	store.AttachRunner(gone.URL)
	if got := store.LocalNeeds(context.Background(), goodDesign()); got == nil || len(got) != 0 {
		t.Errorf("a runner that does not know the question: %+v; want the build to go on", got)
	}
	gone.Close()
	if got := store.LocalNeeds(context.Background(), goodDesign()); len(got) != 1 || got[0].Code != "runner_unavailable" {
		t.Errorf("a runner that is gone: %+v", got)
	}
}

// After a build that ended without an environment nothing is rebuilt behind the person's back.
func TestLocal_AFailedBuildWithoutAnEnvironmentIsNotActive(t *testing.T) {
	fr := &fakeLocalRunner{}
	store := localStore(t, fr)
	if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: goodDesign()}); err != nil {
		t.Fatal(err)
	}
	if !view(t, store, "s").Active {
		t.Error("a build that was accepted is active")
	}
	fr.push(server.LabEvent{Generation: 1, Phase: "preflight", Step: "start_aws", StepStatus: "running", Message: "x"},
		server.LabEvent{Generation: 1, Phase: "failed", Message: "x", Error: &server.LabEventError{Code: "docker_stopped", Detail: "x"}})
	waitFor(t, "the failure", func() bool { return view(t, store, "s").Timeline.Status == server.RunFailed })
	if view(t, store, "s").Active {
		t.Error("nothing runs and nothing is being built, so there is nothing to keep up to date")
	}
}

// Preflight was started again, and so was its runner. Whoever opens the project hears that the environment is gone, without
// having to press anything.
func TestLocal_AfterBothWereStartedAgain_OpeningTheProjectFindsOutThatTheEnvironmentIsGone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	fr := &fakeLocalRunner{}
	runner := fr.serve(t).URL
	open := func() *server.Store {
		store, err := server.OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		store.AttachRunner(runner)
		return store
	}
	store := open()
	if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: goodDesign()}); err != nil {
		t.Fatal(err)
	}
	fr.push(server.LabEvent{Generation: 1, Phase: "ready", Message: "ready"})
	waitFor(t, "ready", func() bool { return view(t, store, "s").Timeline.Status == server.RunReady })
	store.Close()
	fr.mu.Lock()
	fr.events, fr.gone = nil, true
	fr.mu.Unlock()

	store = open()
	defer store.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /sessions/{id}/local", server.GetLocalHandler(store))
	mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/sessions/s/local", nil))
	waitFor(t, "the environment to be gone", func() bool { v := view(t, store, "s"); return !v.Timeline.HasEnvironment && !v.Active })
}

// One security group used in two VPCs: the advice is not what the person has already done.
func TestGateLocalDesign_AGroupUsedInTwoVPCsIsSaidWithTheirNames(t *testing.T) {
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			{ID: "a", Type: core.NodeTypeNetworkBoundary, ServiceID: "aws_vpc", Label: "Shop network", CIDRBlock: "10.0.0.0/16"},
			{ID: "b", Type: core.NodeTypeNetworkBoundary, ServiceID: "aws_vpc", Label: "Office network", CIDRBlock: "10.1.0.0/16"},
			{ID: "sa", Type: core.NodeTypeNetworkBoundary, ServiceID: "aws_subnet", Label: "Shop subnet", CIDRBlock: "10.0.1.0/24"},
			{ID: "sb", Type: core.NodeTypeNetworkBoundary, ServiceID: "aws_subnet", Label: "Office subnet", CIDRBlock: "10.1.1.0/24"},
			{ID: "one", Type: core.NodeTypeCompute, ServiceID: "aws_instance", Label: "One"},
			{ID: "two", Type: core.NodeTypeCompute, ServiceID: "aws_instance", Label: "Two"},
			{ID: "sg", Type: core.NodeTypeNetworkBoundary, ServiceID: "aws_security_group", Label: "Server group"},
		},
		Edges: []core.CanvasEdge{
			{ID: "1", From: "sa", To: "a", Type: core.EdgeTypeContainedIn}, {ID: "2", From: "sb", To: "b", Type: core.EdgeTypeContainedIn},
			{ID: "3", From: "one", To: "sa", Type: core.EdgeTypeContainedIn}, {ID: "4", From: "two", To: "sb", Type: core.EdgeTypeContainedIn},
			{ID: "5", From: "one", To: "sg", Type: core.EdgeTypeDependsOn}, {ID: "6", From: "two", To: "sg", Type: core.EdgeTypeDependsOn},
		},
	}
	problems, _, err := server.GateLocalDesign(doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 1 || problems[0].NodeID != "sg" || !strings.HasPrefix(problems[0].Text, "It is used in Shop network and Office network, and Preflight can build it in one VPC only.") {
		t.Errorf("problems %+v", problems)
	}
}

func TestGateLocalDesign_AnEmptyDrawing(t *testing.T) {
	problems, _, err := server.GateLocalDesign(core.CanvasDocument{})
	if err != nil || len(problems) != 1 || !strings.HasPrefix(problems[0].Text, "The drawing is empty.") {
		t.Errorf("problems %+v, %v", problems, err)
	}
}
