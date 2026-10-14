package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/codeanalysis"
	"preflight/core"
	"preflight/server"
)

// faultRunner fakes the runner's faults endpoint (the snippets endpoint comes from codeStack).
type faultRunner struct {
	mu      sync.Mutex
	outcome string
	prov    core.Provenance
	calls   []map[string]any
}

func (f *faultRunner) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/faults") {
			next.ServeHTTP(w, r)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.calls = append(f.calls, body)
		outcome, prov := f.outcome, f.prov
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{
			"fault": body["fault"], "nodeId": body["nodeId"], "pattern": body["pattern"],
			"baseline": map[string]any{"status": 201, "ms": 40}, "during": map[string]any{"status": 201, "ms": 16100}, "after": map[string]any{"status": 201, "ms": 41},
			"outcome": outcome, "evidence": "Injected: latency. Observed: 16100 ms (measured on your machine).", "label": "measured on your machine",
			"startedAt": time.Now().UTC(), "provenance": prov})
	})
}

func rung1Prov() core.Provenance {
	return core.NewFunctionalObservation("validate/faultinject", core.Rung1TopologyReplica)
}

// faultStack: a store with consent, an analysed session (one no_timeout hypothesis) and a runner
// that answers faults.
func faultStack(t *testing.T) (*server.Store, *faultRunner, codeanalysis.Hypothesis) {
	t.Helper()
	store := codePrivacyStore(t)
	cs := &codeStack{snippets: goodSnippets(), answer: goodAnswer}
	cs.attach(t, store)
	grant(t, store)
	st, err := store.RunCodeAnalysis(context.Background(), "s", linkedDesign())
	if err != nil || len(st.Hypotheses) != 1 {
		t.Fatalf("setup: %v %+v", err, st)
	}
	fr := &faultRunner{outcome: "confirmed", prov: rung1Prov()}
	srv := httptest.NewServer(fr.handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })))
	t.Cleanup(srv.Close)
	store.AttachRunner(srv.URL)
	return store, fr, st.Hypotheses[0]
}

func latency() server.LocalFault { return server.LocalFault{Kind: "latency", LatencyMs: 8000} }
func orderReq() server.LiveRequest {
	return server.LiveRequest{Method: "POST", Path: "/orders", Port: 8080}
}

func TestLocalFault_AConfirmingResultIsRecordedWithItsEvidence_AndIsTypedFunctionalRung1(t *testing.T) {
	store, fr, h := faultStack(t)
	rep, err := store.RunLocalFault(context.Background(), "s", server.LocalFaultRequest{Fault: latency(), Request: orderReq(), HypothesisID: h.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Recorded || rep.Hypothesis == nil || rep.Hypothesis.Status != codeanalysis.Confirmed {
		t.Fatalf("report = %+v", rep)
	}
	if rep.Hypothesis.Result == nil || !strings.Contains(rep.Hypothesis.Result.Detail, "measured on your machine") || !rep.Hypothesis.Result.Provenance.IsFunctionalObservation() {
		t.Errorf("the evidence did not travel with the hypothesis: %+v", rep.Hypothesis.Result)
	}
	if got := store.GetCodeAnalysis("s").Hypotheses[0].Status; got != codeanalysis.Confirmed {
		t.Errorf("stored status = %s", got)
	}
	// The runner was told which app, which fault and which pattern: taken from the stored hypothesis, not the browser.
	if c := fr.calls[0]; c["nodeId"] != "api" || c["pattern"] != "no_timeout" {
		t.Errorf("runner call = %v", c)
	}
}

func TestLocalFault_NotConfirmed_AndInconclusive_AndNoHypothesis(t *testing.T) {
	store, fr, h := faultStack(t)
	fr.outcome = "not_confirmed"
	rep, _ := store.RunLocalFault(context.Background(), "s", server.LocalFaultRequest{Fault: latency(), Request: orderReq(), HypothesisID: h.ID})
	if rep.Hypothesis.Status != codeanalysis.NotConfirmed {
		t.Errorf("not confirmed: %+v", rep.Hypothesis)
	}
	fr.outcome = "inconclusive"
	store2, fr2, h2 := faultStack(t)
	fr2.outcome = "inconclusive"
	rep, _ = store2.RunLocalFault(context.Background(), "s", server.LocalFaultRequest{Fault: latency(), Request: orderReq(), HypothesisID: h2.ID})
	if rep.Hypothesis.Status != codeanalysis.NotYetConfirmed || rep.Hypothesis.Result == nil {
		t.Errorf("inconclusive must leave the status alone and keep the evidence: %+v", rep.Hypothesis)
	}
	// A plain fault test (no hypothesis) changes nothing.
	store3, _, _ := faultStack(t)
	rep, err := store3.RunLocalFault(context.Background(), "s", server.LocalFaultRequest{NodeID: "api", Fault: latency(), Request: orderReq()})
	if err != nil || rep.Hypothesis != nil || store3.GetCodeAnalysis("s").Hypotheses[0].Status != codeanalysis.NotYetConfirmed {
		t.Errorf("a plain fault changed a hypothesis: %+v %v", rep, err)
	}
}

func TestLocalFault_AFaultThatDoesNotTestTheHypothesisIsRefusedBeforeAnythingRuns(t *testing.T) {
	store, fr, h := faultStack(t)
	_, err := store.RunLocalFault(context.Background(), "s", server.LocalFaultRequest{Fault: server.LocalFault{Kind: "cut"}, Request: orderReq(), HypothesisID: h.ID})
	var apiErr *server.APIError
	if !asAPIError(err, &apiErr) || apiErr.Code != "fault_does_not_test_hypothesis" || len(fr.calls) != 0 {
		t.Errorf("err=%v calls=%d; a cut cannot decide a no-timeout hypothesis", err, len(fr.calls))
	}
	_, err = store.RunLocalFault(context.Background(), "s", server.LocalFaultRequest{Fault: latency(), Request: orderReq(), HypothesisID: "hyp-nope"})
	if !asAPIError(err, &apiErr) || apiErr.Code != "hypothesis_not_found" {
		t.Errorf("unknown hypothesis: %v", err)
	}
	_, err = store.RunLocalFault(context.Background(), "s", server.LocalFaultRequest{NodeID: "other", Fault: latency(), Request: orderReq(), HypothesisID: h.ID})
	if !asAPIError(err, &apiErr) || apiErr.Code != "wrong_app" {
		t.Errorf("wrong app: %v", err)
	}
}

func TestLocalFault_AResultThatIsNotAFunctionalRung1ObservationNeverReachesAHypothesis(t *testing.T) {
	perf := core.EvidenceTierPerformance
	for name, p := range map[string]core.Provenance{
		"llm":                 core.NewProvenance(core.KindLLMReasoned, "x").WithReason("r"),
		"rung 3 performance":  core.NewProvenance(core.KindObserved, "x").WithObserved(perf, core.Rung3RealCloud),
		"rung 2 (not rung 1)": core.NewFunctionalObservation("x", core.Rung2Emulated),
	} {
		store, fr, h := faultStack(t)
		fr.prov = p
		_, err := store.RunLocalFault(context.Background(), "s", server.LocalFaultRequest{Fault: latency(), Request: orderReq(), HypothesisID: h.ID})
		var apiErr *server.APIError
		if !asAPIError(err, &apiErr) || apiErr.Code != "result_not_functional" {
			t.Errorf("%s: err = %v", name, err)
		}
		if store.GetCodeAnalysis("s").Hypotheses[0].Status != codeanalysis.NotYetConfirmed {
			t.Errorf("%s changed a hypothesis", name)
		}
	}
}

func TestLocalFaultCatalog_ListsEveryFault_AndSaysAZAndRegionLossNeedTheSandbox(t *testing.T) {
	c := server.LocalFaultCatalog()
	kinds := map[string]bool{}
	for _, f := range c.Faults {
		kinds[f.Kind] = true
	}
	for _, k := range []string{"cut", "latency", "jitter", "drop", "bandwidth", "slow_then_dead"} {
		if !kinds[k] {
			t.Errorf("fault %s missing", k)
		}
	}
	if len(c.Unsupported) != 2 || !strings.Contains(c.Unsupported[0].Reason, "Use the sandbox") || !strings.Contains(c.Scope, "all of an app's traffic") {
		t.Errorf("catalog = %+v", c)
	}
}
