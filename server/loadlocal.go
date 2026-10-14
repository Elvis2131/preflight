package server

// Local load tests (PC-175), P1's side. The runner (P3) drives k6 against a running app and reports
// what the app did; this file forwards the request, keeps the finished result, records a verdict
// against an AI hypothesis (through codeanalysis.Apply, the one place a status changes), and stores
// per-request costs the user chooses to accept.
//
// Everything here is "measured on your machine" and typed functional at rung 1 (I5): a result whose
// provenance is anything else is refused, and no figure is ever copied into a performance field.
// Accepted costs are only stored, tagged "measured locally", and offered as a suggested input; they
// are not applied to any assessment (that would change an assessment's inputs, which is the user's
// call in the workload form).

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"time"

	"preflight/codeanalysis"
	"preflight/core"
)

// LocalLoadRequest is the body of POST /sessions/{id}/loadtests/local.
type LocalLoadRequest struct {
	NodeID string `json:"nodeId"`
	Plan   struct {
		Shape       string      `json:"shape"`
		Concurrency int         `json:"concurrency"`
		Seconds     int         `json:"seconds"`
		Request     LiveRequest `json:"request"`
	} `json:"plan"`
	HypothesisID string `json:"hypothesisId,omitempty"`
	// DeclaredConnectionLimit is what the user says the real database allows. It is a stated input.
	DeclaredConnectionLimit int `json:"declaredConnectionLimit,omitempty"`
}

var loadKinds = map[codeanalysis.CheckKind]bool{
	codeanalysis.CheckLoadConcurrency: true, codeanalysis.CheckLoadRamp: true, codeanalysis.CheckLoadSoak: true,
}

var loadRunIDRe = regexp.MustCompile(`^lt[0-9]{1,6}$`)

// loadHead is the part of the runner's result this file acts on.
type loadHead struct {
	RunID      string          `json:"runId"`
	NodeID     string          `json:"nodeId"`
	Status     string          `json:"status"`
	Pattern    string          `json:"pattern"`
	Provenance core.Provenance `json:"provenance"`
	Verdict    *struct {
		Outcome  string `json:"outcome"`
		Evidence string `json:"evidence"`
	} `json:"verdict"`
	Costs struct {
		Available    bool    `json:"available"`
		CPUMsPerReq  float64 `json:"cpuMsPerRequest"`
		PeakMemMiB   float64 `json:"peakMemMiB"`
		ConnsPerUser float64 `json:"connectionsPerUser"`
		Tag          string  `json:"tag"`
	} `json:"costs"`
}

// LoadView is what the canvas polls: the runner's result, untouched, plus what P1 added.
type LoadView map[string]any

const loadKey = "loadtest:"

type loadMeta struct {
	HypothesisID string          `json:"hypothesisId,omitempty"`
	Applied      bool            `json:"applied"`
	RecordID     string          `json:"recordId,omitempty"` // the stored record of the finished run (PC-176)
	Final        json.RawMessage `json:"final,omitempty"`    // the runner's finished result, kept after the environment is gone
}

func (s *Store) getSetting(key string) (string, bool) {
	var raw string
	if err := s.db.QueryRow(`SELECT value_json FROM settings WHERE key = ?`, key).Scan(&raw); err != nil {
		return "", false
	}
	return raw, true
}

func (s *Store) putSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value_json, updated_at) VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json, updated_at=excluded.updated_at`, key, value, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) loadMeta(sessionID, runID string) loadMeta {
	var m loadMeta
	if raw, ok := s.getSetting(loadKey + sessionID + ":" + runID); ok {
		_ = json.Unmarshal([]byte(raw), &m)
	}
	return m
}

func (s *Store) saveLoadMeta(sessionID, runID string, m loadMeta) error {
	b, _ := json.Marshal(m)
	return s.putSetting(loadKey+sessionID+":"+runID, string(b))
}

// StartLocalLoad forwards a load test to the runner and returns its run id.
func (s *Store) StartLocalLoad(ctx context.Context, sessionID string, in LocalLoadRequest) (string, error) {
	pattern := ""
	if in.HypothesisID != "" {
		var hyp *codeanalysis.Hypothesis
		for _, h := range s.GetCodeAnalysis(sessionID).Hypotheses {
			if h.ID == in.HypothesisID {
				hc := h
				hyp = &hc
			}
		}
		if hyp == nil {
			return "", newAPIError(http.StatusNotFound, "hypothesis_not_found", "server: no hypothesis %s in this session — run the code analysis first", in.HypothesisID)
		}
		if !loadKinds[hyp.CheckKind] {
			return "", newAPIError(http.StatusUnprocessableEntity, "load_does_not_test_hypothesis",
				"server: this hypothesis is checked by %q, which a load test cannot do", string(hyp.CheckKind))
		}
		if in.NodeID != "" && in.NodeID != hyp.NodeID {
			return "", newAPIError(http.StatusUnprocessableEntity, "wrong_app", "server: that hypothesis is about %s, not %s", hyp.NodeID, in.NodeID)
		}
		in.NodeID, pattern = hyp.NodeID, string(hyp.Pattern)
	}
	body := map[string]any{"nodeId": in.NodeID, "plan": in.Plan, "pattern": pattern, "declaredConnectionLimit": in.DeclaredConnectionLimit, "k6Image": s.K6Image()}
	resp, err := s.runnerReq(ctx, http.MethodPost, "/v1/local/sessions/"+sessionID+"/loadtests", body)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		RunID string `json:"runId"`
		Error string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != http.StatusAccepted || out.RunID == "" {
		if out.Error == "" {
			out.Error = "the runner could not start the load test"
		}
		return "", newAPIError(http.StatusUnprocessableEntity, "load_not_started", "server: %s", out.Error)
	}
	if err := s.saveLoadMeta(sessionID, out.RunID, loadMeta{HypothesisID: in.HypothesisID}); err != nil {
		return "", err
	}
	return out.RunID, nil
}

// GetLocalLoad returns a load test's state. The first time it sees a finished run it records the
// verdict against the hypothesis the run was for, and keeps the finished result.
func (s *Store) GetLocalLoad(ctx context.Context, sessionID, runID string) (LoadView, error) {
	if !loadRunIDRe.MatchString(runID) {
		return nil, newAPIError(http.StatusBadRequest, "invalid_run", "server: bad load test id")
	}
	meta := s.loadMeta(sessionID, runID)
	var raw json.RawMessage
	if meta.Final != nil {
		raw = meta.Final // finished earlier: the runner may be gone
	} else {
		resp, err := s.runnerReq(ctx, http.MethodGet, "/v1/local/sessions/"+sessionID+"/loadtests/"+runID, nil)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, newAPIError(http.StatusNotFound, "load_not_found", "server: no such load test")
		}
		if json.NewDecoder(resp.Body).Decode(&raw) != nil {
			return nil, newAPIError(http.StatusBadGateway, "runner_error", "server: the runner's answer could not be read")
		}
	}
	var head loadHead
	if json.Unmarshal(raw, &head) != nil {
		return nil, newAPIError(http.StatusBadGateway, "runner_error", "server: the runner's answer could not be read")
	}
	if !head.Provenance.IsFunctionalObservation() || *head.Provenance.Rung != core.Rung1TopologyReplica {
		return nil, newAPIError(http.StatusBadGateway, "result_not_functional",
			"server: a load test result was not typed as an observed, functional, rung 1 result, so it was refused")
	}
	view := LoadView{}
	_ = json.Unmarshal(raw, &view)

	if head.Status != "running" && meta.Final == nil {
		meta.Final = raw
		recID, err := s.AddLocalRecord(sessionID, "load", map[string]any{"result": json.RawMessage(raw), "hypothesisId": meta.HypothesisID})
		if err != nil {
			return nil, err
		}
		meta.RecordID = recID
		if meta.HypothesisID != "" && head.Status == "done" && head.Verdict != nil && !meta.Applied {
			var hyp *codeanalysis.Hypothesis
			for _, h := range s.GetCodeAnalysis(sessionID).Hypotheses {
				if h.ID == meta.HypothesisID {
					hc := h
					hyp = &hc
				}
			}
			if hyp != nil {
				tr := codeanalysis.NewTestResult(hyp.ID, hyp.CheckKind, codeanalysis.Outcome(head.Verdict.Outcome), head.Verdict.Evidence, "validate/loadtest")
				tr.RecordID = meta.RecordID
				refused, err := s.ApplyCodeTestResults(sessionID, []codeanalysis.TestResult{tr})
				if err != nil {
					return nil, err
				}
				meta.Applied = len(refused) == 0
				if len(refused) > 0 {
					view["notes"] = refused
				}
			}
		}
		if err := s.saveLoadMeta(sessionID, runID, meta); err != nil {
			return nil, err
		}
	}
	if meta.HypothesisID != "" {
		view["hypothesisId"] = meta.HypothesisID
		view["recorded"] = meta.Applied
		for _, h := range s.GetCodeAnalysis(sessionID).Hypotheses {
			if h.ID == meta.HypothesisID {
				view["hypothesis"] = h
			}
		}
	}
	if c := s.acceptedCostsFor(sessionID, runID); c != nil {
		view["acceptedCosts"] = c
	}
	return view, nil
}

// CancelLocalLoad stops a load test.
func (s *Store) CancelLocalLoad(ctx context.Context, sessionID, runID string) error {
	if !loadRunIDRe.MatchString(runID) {
		return newAPIError(http.StatusBadRequest, "invalid_run", "server: bad load test id")
	}
	resp, err := s.runnerReq(ctx, http.MethodPost, "/v1/local/sessions/"+sessionID+"/loadtests/"+runID+"/cancel", map[string]string{})
	if resp != nil {
		resp.Body.Close()
	}
	return err
}

// ---- accepted costs ---------------------------------------------------------------------

// AcceptedCost is a per-request cost the user chose to keep, tagged as measured locally.
type AcceptedCost struct {
	RunID        string    `json:"runId"`
	NodeID       string    `json:"nodeId"`
	CPUMsPerReq  float64   `json:"cpuMsPerRequest"`
	PeakMemMiB   float64   `json:"peakMemMiB"`
	ConnsPerUser float64   `json:"connectionsPerUser"`
	Tag          string    `json:"tag"` // "measured locally"
	AcceptedAt   time.Time `json:"acceptedAt"`
}

const costsKey = "measured_costs:"

func (s *Store) acceptedCostsFor(sessionID, runID string) *AcceptedCost {
	for _, c := range s.ListAcceptedCosts(sessionID) {
		if c.RunID == runID {
			cc := c
			return &cc
		}
	}
	return nil
}

// ListAcceptedCosts returns what the user has accepted in a session.
func (s *Store) ListAcceptedCosts(sessionID string) []AcceptedCost {
	out := []AcceptedCost{}
	if raw, ok := s.getSetting(costsKey + sessionID); ok {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

// AcceptLocalCosts stores a finished run's per-request costs, only because the user asked.
func (s *Store) AcceptLocalCosts(sessionID, runID string) (AcceptedCost, error) {
	if !loadRunIDRe.MatchString(runID) {
		return AcceptedCost{}, newAPIError(http.StatusBadRequest, "invalid_run", "server: bad load test id")
	}
	meta := s.loadMeta(sessionID, runID)
	if meta.Final == nil {
		return AcceptedCost{}, newAPIError(http.StatusConflict, "load_not_finished", "server: the load test has not finished")
	}
	var head loadHead
	if json.Unmarshal(meta.Final, &head) != nil || !head.Costs.Available {
		return AcceptedCost{}, newAPIError(http.StatusUnprocessableEntity, "costs_not_offered", "server: this run did not offer per-request costs (its timing could not be trusted)")
	}
	if head.Costs.Tag != "measured locally" {
		return AcceptedCost{}, newAPIError(http.StatusBadGateway, "costs_untagged", "server: the runner's costs were not tagged as measured locally")
	}
	c := AcceptedCost{RunID: runID, NodeID: head.NodeID, CPUMsPerReq: head.Costs.CPUMsPerReq, PeakMemMiB: head.Costs.PeakMemMiB,
		ConnsPerUser: head.Costs.ConnsPerUser, Tag: "measured locally", AcceptedAt: time.Now().UTC()}
	all := s.ListAcceptedCosts(sessionID)
	kept := all[:0]
	for _, a := range all {
		if a.RunID != runID {
			kept = append(kept, a)
		}
	}
	kept = append(kept, c)
	b, _ := json.Marshal(kept)
	return c, s.putSetting(costsKey+sessionID, string(b))
}

// ---- handlers ---------------------------------------------------------------------------

// StartLocalLoadHandler serves POST /sessions/{id}/loadtests/local.
func StartLocalLoadHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in LocalLoadRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}
		id, err := store.StartLocalLoad(r.Context(), r.PathValue("id"), in)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusAccepted, map[string]string{"runId": id})
	}
}

// GetLocalLoadHandler serves GET /sessions/{id}/loadtests/local/{runId}.
func GetLocalLoadHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := store.GetLocalLoad(r.Context(), r.PathValue("id"), r.PathValue("runId"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, v)
	}
}

// CancelLocalLoadHandler serves POST /sessions/{id}/loadtests/local/{runId}/cancel.
func CancelLocalLoadHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := store.CancelLocalLoad(r.Context(), r.PathValue("id"), r.PathValue("runId")); err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]bool{"cancelled": true})
	}
}

// AcceptLocalCostsHandler serves POST /sessions/{id}/loadtests/local/{runId}/accept-costs.
func AcceptLocalCostsHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := store.AcceptLocalCosts(r.PathValue("id"), r.PathValue("runId"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, c)
	}
}

// ListAcceptedCostsHandler serves GET /sessions/{id}/measured-costs.
func ListAcceptedCostsHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSONStatus(w, http.StatusOK, store.ListAcceptedCosts(r.PathValue("id")))
	}
}
