package server

// Local fault injection (PC-174), P1's side. The runner (P3) breaks the app's connection to the
// local AWS and reports what the app did; this file decides what that means for an AI hypothesis
// ONLY by passing the runner's observation to codeanalysis.Apply, the one place a hypothesis
// changes status. A fault result is observed at rung 1 and typed functional (I5): the runner's
// provenance is checked here and a result that is not that is refused.
//
// A fault applies to all of an app's traffic to the local AWS (a proxy sees TCP, not requests), so
// results speak of "the local AWS", never of a single service.

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"preflight/codeanalysis"
	"preflight/core"
)

// LocalFault mirrors faultinject.Fault (P1 may not import validate/).
type LocalFault struct {
	Kind        string `json:"kind"`
	LatencyMs   int    `json:"latencyMs,omitempty"`
	JitterMs    int    `json:"jitterMs,omitempty"`
	DropPercent int    `json:"dropPercent,omitempty"`
	RateKBps    int    `json:"rateKBps,omitempty"`
	DeadAfterMs int    `json:"deadAfterMs,omitempty"`
}

// LocalFaultRequest is the body of POST /sessions/{id}/faults/local.
type LocalFaultRequest struct {
	NodeID  string      `json:"nodeId"`
	Fault   LocalFault  `json:"fault"`
	Request LiveRequest `json:"request"`
	// HypothesisID, when set, makes this a test of that AI hypothesis: its pattern is judged and the
	// outcome is recorded against it.
	HypothesisID string `json:"hypothesisId,omitempty"`
}

// FaultObservation mirrors faultinject.Observation.
type FaultObservation struct {
	Status   int    `json:"status"`
	Ms       int64  `json:"ms"`
	Error    string `json:"error,omitempty"`
	TimedOut bool   `json:"timedOut,omitempty"`
}

// LocalFaultResult mirrors faultinject.Result.
type LocalFaultResult struct {
	Fault      LocalFault       `json:"fault"`
	NodeID     string           `json:"nodeId"`
	Baseline   FaultObservation `json:"baseline"`
	During     FaultObservation `json:"during"`
	After      FaultObservation `json:"after"`
	Pattern    string           `json:"pattern,omitempty"`
	Outcome    string           `json:"outcome"`
	Evidence   string           `json:"evidence"`
	Label      string           `json:"label"`
	StartedAt  time.Time        `json:"startedAt"`
	Provenance core.Provenance  `json:"provenance"`
}

// LocalFaultReport is what the canvas gets back.
type LocalFaultReport struct {
	Result LocalFaultResult `json:"result"`
	// RecordID is the stored record of this run (PC-176).
	RecordID string `json:"recordId,omitempty"`
	// Hypothesis is the hypothesis after the test, when one was tested.
	Hypothesis *codeanalysis.Hypothesis `json:"hypothesis,omitempty"`
	// Recorded says whether the outcome was recorded against the hypothesis.
	Recorded bool     `json:"recorded"`
	Notes    []string `json:"notes,omitempty"`
}

// faultsFor lists which faults can test a hypothesis whose test is of this kind.
var faultsFor = map[codeanalysis.CheckKind][]string{
	codeanalysis.CheckFaultSlowDependency: {"latency", "jitter", "bandwidth", "slow_then_dead"},
	codeanalysis.CheckFaultDependencyDown: {"cut", "drop"},
}

// FaultCatalogEntry describes one fault the lab can inject.
type FaultCatalogEntry struct {
	Kind        string   `json:"kind"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Params      []string `json:"params,omitempty"`
}

// FaultCatalog is what GET /catalog/local-faults returns.
type FaultCatalog struct {
	Faults      []FaultCatalogEntry `json:"faults"`
	Unsupported []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Reason string `json:"reason"`
	} `json:"unsupported"`
	// Scope says plainly what a fault applies to.
	Scope string `json:"scope"`
}

// LocalFaultCatalog is a fixed list. The unsupported entries mirror faultinject.Unsupported (a test
// in validate/pipeline keeps them from drifting).
func LocalFaultCatalog() FaultCatalog {
	c := FaultCatalog{
		Scope: "A fault applies to all of an app's traffic to the local AWS at once, not to one service, and needs the managed local AWS (not an external Floci server).",
		Faults: []FaultCatalogEntry{
			{"cut", "Cut the connection", "The app's connections to the local AWS are refused.", nil},
			{"latency", "Add latency", "Every response from the local AWS is delayed.", []string{"latencyMs"}},
			{"jitter", "Add jitter", "Responses are delayed by a base time, give or take a random amount.", []string{"latencyMs", "jitterMs"}},
			{"drop", "Drop a share of requests", "A percentage of connections are reset.", []string{"dropPercent"}},
			{"bandwidth", "Limit bandwidth", "Throughput to the local AWS is capped.", []string{"rateKBps"}},
			{"slow_then_dead", "Slow, then dead", "Responses are delayed, then the connection is cut after a while.", []string{"latencyMs", "deadAfterMs"}},
		},
	}
	for _, u := range [][3]string{
		{"az_loss", "Availability zone loss", "Not reproducible locally: one machine has no zones. Use the sandbox."},
		{"region_loss", "Region loss", "Not reproducible locally: one machine has no regions. Use the sandbox."},
	} {
		c.Unsupported = append(c.Unsupported, struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Reason string `json:"reason"`
		}{u[0], u[1], u[2]})
	}
	return c
}

// RunLocalFault runs one fault test through the runner and, for a hypothesis, records the outcome.
func (s *Store) RunLocalFault(ctx context.Context, sessionID string, in LocalFaultRequest) (LocalFaultReport, error) {
	var hyp *codeanalysis.Hypothesis
	pattern := ""
	if in.HypothesisID != "" {
		for _, h := range s.GetCodeAnalysis(sessionID).Hypotheses {
			if h.ID == in.HypothesisID {
				hc := h
				hyp = &hc
			}
		}
		if hyp == nil {
			return LocalFaultReport{}, newAPIError(http.StatusNotFound, "hypothesis_not_found", "server: no hypothesis %s in this session — run the code analysis first", in.HypothesisID)
		}
		allowed := faultsFor[hyp.CheckKind]
		ok := false
		for _, k := range allowed {
			if k == in.Fault.Kind {
				ok = true
			}
		}
		if !ok {
			return LocalFaultReport{}, newAPIError(http.StatusUnprocessableEntity, "fault_does_not_test_hypothesis",
				"server: this hypothesis is checked by %q; a %q fault cannot confirm or reject it", string(hyp.CheckKind), in.Fault.Kind)
		}
		if in.NodeID != "" && in.NodeID != hyp.NodeID {
			return LocalFaultReport{}, newAPIError(http.StatusUnprocessableEntity, "wrong_app", "server: that hypothesis is about %s, not %s", hyp.NodeID, in.NodeID)
		}
		in.NodeID, pattern = hyp.NodeID, string(hyp.Pattern)
	}
	body := map[string]any{"nodeId": in.NodeID, "fault": in.Fault, "request": in.Request, "pattern": pattern}
	resp, err := s.runnerReqFor(ctx, runnerLong, http.MethodPost, "/v1/local/sessions/"+sessionID+"/faults", body)
	if err != nil {
		return LocalFaultReport{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if e.Error == "" {
			e.Error = "the runner could not run the fault"
		}
		return LocalFaultReport{}, newAPIError(http.StatusUnprocessableEntity, "fault_not_run", "server: %s", e.Error)
	}
	var res LocalFaultResult
	if json.NewDecoder(resp.Body).Decode(&res) != nil {
		return LocalFaultReport{}, newAPIError(http.StatusBadGateway, "runner_error", "server: the runner's answer could not be read")
	}
	if !res.Provenance.IsFunctionalObservation() || *res.Provenance.Rung != core.Rung1TopologyReplica {
		return LocalFaultReport{}, newAPIError(http.StatusBadGateway, "result_not_functional",
			"server: a fault result was not typed as an observed, functional, rung 1 result, so it was refused")
	}
	rep := LocalFaultReport{Result: res}
	recID, err := s.AddLocalRecord(sessionID, "fault", map[string]any{"result": res, "hypothesisId": in.HypothesisID})
	if err != nil {
		return rep, err
	}
	rep.RecordID = recID
	if hyp == nil {
		return rep, nil
	}
	tr := codeanalysis.NewTestResult(hyp.ID, hyp.CheckKind, codeanalysis.Outcome(res.Outcome), res.Evidence, "validate/faultinject")
	tr.RecordID = recID
	refused, err := s.ApplyCodeTestResults(sessionID, []codeanalysis.TestResult{tr})
	if err != nil {
		return rep, err
	}
	rep.Notes = refused
	rep.Recorded = len(refused) == 0
	for _, h := range s.GetCodeAnalysis(sessionID).Hypotheses {
		if h.ID == hyp.ID {
			hc := h
			rep.Hypothesis = &hc
		}
	}
	return rep, nil
}

// RunLocalFaultHandler serves POST /sessions/{id}/faults/local.
func RunLocalFaultHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in LocalFaultRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Minute)
		defer cancel()
		rep, err := store.RunLocalFault(ctx, r.PathValue("id"), in)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, rep)
	}
}

// LocalFaultCatalogHandler serves GET /catalog/local-faults.
func LocalFaultCatalogHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { writeJSONStatus(w, http.StatusOK, LocalFaultCatalog()) }
}
