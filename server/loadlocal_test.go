package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"preflight/codeanalysis"
	"preflight/core"
	"preflight/server"
)

const poolAnswer = `{"hypotheses":[{"pattern":"oversized_pool","title":"Pool of 500","explanation":"Could exhaust the database.","citations":[{"path":"app/client.py","start_line":6,"end_line":6}]}]}`

// loadRunner fakes the runner's load test endpoints.
type loadRunner struct {
	mu      sync.Mutex
	status  string // what GET returns
	gone    bool   // GET answers 404 (the environment is gone)
	prov    core.Provenance
	verdict map[string]string
	costs   map[string]any
	started []map[string]any
}

func (f *loadRunner) serve(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/loadtests"):
			var b map[string]any
			json.NewDecoder(r.Body).Decode(&b)
			f.started = append(f.started, b)
			w.WriteHeader(202)
			json.NewEncoder(w).Encode(map[string]string{"runId": "lt1"})
		case r.Method == "GET" && strings.Contains(r.URL.Path, "/loadtests/lt1"):
			if f.gone {
				w.WriteHeader(404)
				return
			}
			res := map[string]any{"runId": "lt1", "nodeId": "api", "status": f.status, "provenance": f.prov, "label": "measured on your machine",
				"samples": []any{}, "totals": map[string]any{"requests": 100}, "costs": f.costs}
			if f.status == "done" {
				res["verdict"] = f.verdict
			}
			json.NewEncoder(w).Encode(res)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func loadStack(t *testing.T, answer string) (*server.Store, *loadRunner, codeanalysis.Hypothesis) {
	t.Helper()
	store := codePrivacyStore(t)
	cs := &codeStack{snippets: goodSnippets(), answer: answer}
	cs.attach(t, store)
	grant(t, store)
	st, err := store.RunCodeAnalysis(context.Background(), "s", linkedDesign())
	if err != nil || len(st.Hypotheses) != 1 {
		t.Fatalf("setup: %v %+v", err, st)
	}
	lr := &loadRunner{status: "running", prov: core.NewFunctionalObservation("validate/loadtest", core.Rung1TopologyReplica),
		verdict: map[string]string{"outcome": "confirmed", "evidence": "The app opened 38 connections (measured on your machine)."},
		costs:   map[string]any{"available": true, "cpuMsPerRequest": 5.0, "peakMemMiB": 90.0, "connectionsPerUser": 1.0, "tag": "measured locally"}}
	store.AttachRunner(lr.serve(t))
	return store, lr, st.Hypotheses[0]
}

func loadReq(h string) server.LocalLoadRequest {
	var r server.LocalLoadRequest
	r.Plan.Shape, r.Plan.Concurrency, r.Plan.Seconds = "ramp", 40, 20
	r.Plan.Request = server.LiveRequest{Method: "POST", Path: "/orders", Port: 8080}
	r.HypothesisID, r.DeclaredConnectionLimit = h, 20
	return r
}

func TestLocalLoad_ARunningTestRecordsNothing_AFinishedOneRecordsItsVerdictOnce_WithEvidence(t *testing.T) {
	store, lr, h := loadStack(t, poolAnswer)
	id, err := store.StartLocalLoad(context.Background(), "s", loadReq(h.ID))
	if err != nil || id != "lt1" {
		t.Fatalf("start: %v %v", id, err)
	}
	// The runner is told the pattern from the stored hypothesis, and the user's stated limit.
	if b := lr.started[0]; b["pattern"] != "oversized_pool" || b["nodeId"] != "api" || b["declaredConnectionLimit"] != float64(20) {
		t.Errorf("runner request = %v", b)
	}
	v, err := store.GetLocalLoad(context.Background(), "s", "lt1")
	if err != nil || v["recorded"] != false || store.GetCodeAnalysis("s").Hypotheses[0].Status != codeanalysis.NotYetConfirmed {
		t.Fatalf("while running: %v %v", v["recorded"], err)
	}
	lr.mu.Lock()
	lr.status = "done"
	lr.mu.Unlock()
	v, err = store.GetLocalLoad(context.Background(), "s", "lt1")
	if err != nil || v["recorded"] != true {
		t.Fatalf("when done: %v %v", v["recorded"], err)
	}
	got := store.GetCodeAnalysis("s").Hypotheses[0]
	if got.Status != codeanalysis.Confirmed || got.Result == nil || !strings.Contains(got.Result.Detail, "measured on your machine") || got.Result.Kind != codeanalysis.CheckLoadConcurrency {
		t.Errorf("hypothesis after the run: %+v", got)
	}
	// The finished result is kept: it is still there after the environment is gone.
	lr.mu.Lock()
	lr.gone = true
	lr.mu.Unlock()
	v, err = store.GetLocalLoad(context.Background(), "s", "lt1")
	if err != nil || v["status"] != "done" {
		t.Errorf("after the runner forgot it: %v %v", v["status"], err)
	}
}

func TestLocalLoad_NotConfirmedAndInconclusiveAreRecordedAsSuch(t *testing.T) {
	for outcome, want := range map[string]codeanalysis.Status{"not_confirmed": codeanalysis.NotConfirmed, "inconclusive": codeanalysis.NotYetConfirmed} {
		store, lr, h := loadStack(t, poolAnswer)
		lr.verdict["outcome"], lr.status = outcome, "done"
		store.StartLocalLoad(context.Background(), "s", loadReq(h.ID))
		store.GetLocalLoad(context.Background(), "s", "lt1")
		if got := store.GetCodeAnalysis("s").Hypotheses[0]; got.Status != want || got.Result == nil {
			t.Errorf("%s: %+v", outcome, got)
		}
	}
}

func TestLocalLoad_AHypothesisThatNeedsADifferentTestIsRefusedBeforeAnythingRuns(t *testing.T) {
	store, lr, h := loadStack(t, goodAnswer) // a no_timeout hypothesis: checked by a fault, not a load test
	_, err := store.StartLocalLoad(context.Background(), "s", loadReq(h.ID))
	var apiErr *server.APIError
	if !asAPIError(err, &apiErr) || apiErr.Code != "load_does_not_test_hypothesis" || len(lr.started) != 0 {
		t.Errorf("err=%v started=%d", err, len(lr.started))
	}
	_, err = store.StartLocalLoad(context.Background(), "s", loadReq("hyp-nope"))
	if !asAPIError(err, &apiErr) || apiErr.Code != "hypothesis_not_found" {
		t.Errorf("unknown hypothesis: %v", err)
	}
}

func TestLocalLoad_AResultNotTypedFunctionalRung1IsRefused_AndNeverTouchesAHypothesis(t *testing.T) {
	perf := core.EvidenceTierPerformance
	for name, p := range map[string]core.Provenance{
		"performance tier": core.NewProvenance(core.KindObserved, "x").WithObserved(perf, core.Rung3RealCloud),
		"derived":          core.NewProvenance(core.KindDerived, "x"),
		"rung 2":           core.NewFunctionalObservation("x", core.Rung2Emulated),
	} {
		store, lr, h := loadStack(t, poolAnswer)
		lr.prov, lr.status = p, "done"
		store.StartLocalLoad(context.Background(), "s", loadReq(h.ID))
		_, err := store.GetLocalLoad(context.Background(), "s", "lt1")
		var apiErr *server.APIError
		if !asAPIError(err, &apiErr) || apiErr.Code != "result_not_functional" || store.GetCodeAnalysis("s").Hypotheses[0].Status != codeanalysis.NotYetConfirmed {
			t.Errorf("%s: err=%v", name, err)
		}
	}
}

func TestLocalLoad_CostsAreStoredOnlyWhenAcceptedAndOnlyWhenOffered_AlwaysTagged(t *testing.T) {
	store, lr, h := loadStack(t, poolAnswer)
	store.StartLocalLoad(context.Background(), "s", loadReq(h.ID))
	var apiErr *server.APIError
	if _, err := store.AcceptLocalCosts("s", "lt1"); !asAPIError(err, &apiErr) || apiErr.Code != "load_not_finished" {
		t.Errorf("accepting before the run finished: %v", err)
	}
	lr.mu.Lock()
	lr.status = "done"
	lr.mu.Unlock()
	v, _ := store.GetLocalLoad(context.Background(), "s", "lt1")
	if v["acceptedCosts"] != nil {
		t.Error("costs were stored without being accepted")
	}
	if len(store.ListAcceptedCosts("s")) != 0 {
		t.Error("nothing was accepted yet")
	}
	c, err := store.AcceptLocalCosts("s", "lt1")
	if err != nil || c.Tag != "measured locally" || c.CPUMsPerReq != 5 || c.NodeID != "api" {
		t.Fatalf("accept: %+v %v", c, err)
	}
	if got := store.ListAcceptedCosts("s"); len(got) != 1 || got[0].RunID != "lt1" {
		t.Errorf("stored = %+v", got)
	}
	if _, err := store.AcceptLocalCosts("s", "lt1"); err != nil || len(store.ListAcceptedCosts("s")) != 1 {
		t.Errorf("accepting twice must replace, not duplicate: %v %v", err, store.ListAcceptedCosts("s"))
	}

	// A run whose timing could not be trusted offered no costs: they cannot be accepted.
	store2, lr2, h2 := loadStack(t, poolAnswer)
	lr2.status, lr2.costs = "done", map[string]any{"available": false, "tag": "measured locally", "why": "Not offered: the generator was busy."}
	store2.StartLocalLoad(context.Background(), "s", loadReq(h2.ID))
	store2.GetLocalLoad(context.Background(), "s", "lt1")
	if _, err := store2.AcceptLocalCosts("s", "lt1"); !asAPIError(err, &apiErr) || apiErr.Code != "costs_not_offered" {
		t.Errorf("accepting costs that were not offered: %v", err)
	}
	// And a figure the runner did not tag as measured locally is refused.
	store3, lr3, h3 := loadStack(t, poolAnswer)
	lr3.status, lr3.costs = "done", map[string]any{"available": true, "cpuMsPerRequest": 1.0, "tag": "performance"}
	store3.StartLocalLoad(context.Background(), "s", loadReq(h3.ID))
	store3.GetLocalLoad(context.Background(), "s", "lt1")
	if _, err := store3.AcceptLocalCosts("s", "lt1"); !asAPIError(err, &apiErr) || apiErr.Code != "costs_untagged" {
		t.Errorf("untagged costs: %v", err)
	}
}
