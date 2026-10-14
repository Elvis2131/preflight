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
	"preflight/codeprivacy"
	"preflight/core"
	"preflight/server"
)

// codeStack is a fake runner (the snippets endpoint) and a fake reason worker (disclosure and the
// courier endpoint), recording what each was asked.
type codeStack struct {
	mu        sync.Mutex
	snippets  []map[string]any // what the runner returns for the one app
	snipErr   string
	answer    string
	asked     int // snippet requests
	completed []codeprivacy.ProviderRequest
}

func (c *codeStack) attach(t *testing.T, store *server.Store) {
	runner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/local/code/snippets" {
			http.NotFound(w, r)
			return
		}
		c.mu.Lock()
		c.asked++
		sn, errText := c.snippets, c.snipErr
		c.mu.Unlock()
		app := map[string]any{"nodeId": "api", "label": "API", "files": 4, "snippets": sn}
		if errText != "" {
			app["error"] = errText
		}
		json.NewEncoder(w).Encode(map[string]any{"apps": []any{app}})
	}))
	t.Cleanup(runner.Close)
	store.AttachRunner(runner.URL)

	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/code-disclosure":
			json.NewEncoder(w).Encode(disclosureV("d1"))
		case "/v1/complete-code":
			var req codeprivacy.ProviderRequest
			json.NewDecoder(r.Body).Decode(&req)
			c.mu.Lock()
			c.completed = append(c.completed, req)
			ans := c.answer
			c.mu.Unlock()
			json.NewEncoder(w).Encode(map[string]string{"answer": ans})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(worker.Close)
	store.AttachReasonWorker(worker.URL)
}

func linkedDesign() core.CanvasDocument {
	return core.CanvasDocument{Nodes: []core.CanvasNode{{ID: "api", Type: core.NodeTypeCompute, Label: "API",
		AppLink: &core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "local", Path: "/tmp/app"}, Dockerfile: "Dockerfile"}}}}
}

func grant(t *testing.T, store *server.Store) {
	t.Helper()
	d := disclosureV("d1")
	if err := store.SetConsent(codeprivacy.Consent{SessionID: "s", Granted: true, Provider: d.Provider, Destination: d.Destination, DisclosureVersion: d.Version}); err != nil {
		t.Fatal(err)
	}
}

func goodSnippets() []map[string]any {
	return []map[string]any{{"path": "app/client.py", "startLine": 1, "endLine": 12, "purpose": "outbound call", "pattern": "no_timeout",
		"content": "import requests\n\n\ndef charge(o):\n    token = 'ghp_PLANTEDcodetoken1234567890abcd'\n    return requests.post(URL, json=o)\n"}}
}

const goodAnswer = `{"hypotheses":[{"pattern":"no_timeout","title":"Charge call can hang","explanation":"No timeout is set.","citations":[{"path":"app/client.py","start_line":6,"end_line":6}]},
{"pattern":"n_plus_one","title":"invented","explanation":"x","citations":[{"path":"app/other.py","start_line":1,"end_line":2}]}]}`

func TestCodeAnalysis_WithoutConsentNothingIsRequestedFromTheRunnerOrSent(t *testing.T) {
	store := codePrivacyStore(t)
	cs := &codeStack{snippets: goodSnippets(), answer: goodAnswer}
	cs.attach(t, store)
	_, err := store.RunCodeAnalysis(context.Background(), "s", linkedDesign())
	var apiErr *server.APIError
	if !asAPIError(err, &apiErr) || apiErr.Code != "consent_required" || apiErr.Status != 403 {
		t.Fatalf("err = %v, want 403 consent_required", err)
	}
	if cs.asked != 0 || len(cs.completed) != 0 {
		t.Errorf("runner asked %d times, provider called %d times; with no consent the code must not even be read", cs.asked, len(cs.completed))
	}
}

func TestCodeAnalysis_NeedsALinkedApp(t *testing.T) {
	store := codePrivacyStore(t)
	(&codeStack{}).attach(t, store)
	grant(t, store)
	_, err := store.RunCodeAnalysis(context.Background(), "s", core.CanvasDocument{Nodes: []core.CanvasNode{{ID: "q", Type: core.NodeTypeQueueStream}}})
	var apiErr *server.APIError
	if !asAPIError(err, &apiErr) || apiErr.Code != "no_linked_app" {
		t.Fatalf("err = %v", err)
	}
}

func TestCodeAnalysis_WithConsent_SendsScrubbedSnippets_LogsThem_AndStoresUnconfirmedHypotheses(t *testing.T) {
	store := codePrivacyStore(t)
	cs := &codeStack{snippets: goodSnippets(), answer: goodAnswer}
	cs.attach(t, store)
	grant(t, store)
	st, err := store.RunCodeAnalysis(context.Background(), "s", linkedDesign())
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Hypotheses) != 1 || len(st.Rejected) != 1 {
		t.Fatalf("hypotheses=%d rejected=%v; want the cited one kept and the invented one rejected", len(st.Hypotheses), st.Rejected)
	}
	h := st.Hypotheses[0]
	if h.Status != codeanalysis.NotYetConfirmed || h.NodeID != "api" || h.Provenance.Kind != core.KindLLMReasoned {
		t.Errorf("hypothesis = %+v", h)
	}
	if len(cs.completed) != 1 || strings.Contains(cs.completed[0].Snippets[0].Content, "PLANTED") {
		t.Fatalf("provider requests = %+v; want exactly one with the planted token scrubbed", cs.completed)
	}
	runs, _ := store.ListRuns("s")
	if len(runs) != 1 || runs[0].RunID != h.RunID || strings.Contains(runs[0].Snippets[0].Content, "PLANTED") || len(runs[0].Snippets) != 1 {
		t.Errorf("sent-code log = %+v; want the one run, scrubbed, matching the hypothesis' run", runs)
	}
	if st.Apps[0].Status != "analysed" || st.Apps[0].SnippetsSent != 1 {
		t.Errorf("app outcome = %+v", st.Apps[0])
	}
	// What was stored is what GET returns.
	if got := store.GetCodeAnalysis("s"); len(got.Hypotheses) != 1 || got.Hypotheses[0].ID != h.ID {
		t.Errorf("stored = %+v", got)
	}
}

func TestCodeAnalysis_TheGateStillRefusesASecretsFile_EvenIfTheRunnerSendsOne(t *testing.T) {
	store := codePrivacyStore(t)
	cs := &codeStack{answer: goodAnswer, snippets: []map[string]any{{"path": ".env", "startLine": 1, "endLine": 2, "purpose": "x", "pattern": "no_timeout", "content": "A=1\nB=2"}}}
	cs.attach(t, store)
	grant(t, store)
	st, err := store.RunCodeAnalysis(context.Background(), "s", linkedDesign())
	if err != nil {
		t.Fatal(err)
	}
	if st.Apps[0].Status != "refused" || st.Apps[0].RefusalCode != codeprivacy.CodeSnippetRejected || len(st.Hypotheses) != 0 || len(cs.completed) != 0 {
		t.Errorf("app=%+v hyps=%d provider calls=%d; want refused with nothing sent", st.Apps[0], len(st.Hypotheses), len(cs.completed))
	}
}

func TestCodeAnalysis_AnUnreadableSourceIsReportedPerApp(t *testing.T) {
	store := codePrivacyStore(t)
	cs := &codeStack{snipErr: "source_missing: the folder does not exist"}
	cs.attach(t, store)
	grant(t, store)
	st, err := store.RunCodeAnalysis(context.Background(), "s", linkedDesign())
	if err != nil || st.Apps[0].Status != "source_error" || !strings.Contains(st.Apps[0].Detail, "does not exist") {
		t.Fatalf("st=%+v err=%v", st, err)
	}
}

// A hypothesis changes status only through ApplyCodeTestResults with an observed result, and a
// later analysis does not throw that outcome away.
func TestCodeAnalysis_OnlyARealTestResultConfirms_AndARerunKeepsIt(t *testing.T) {
	store := codePrivacyStore(t)
	cs := &codeStack{snippets: goodSnippets(), answer: goodAnswer}
	cs.attach(t, store)
	grant(t, store)
	st, _ := store.RunCodeAnalysis(context.Background(), "s", linkedDesign())
	h := st.Hypotheses[0]

	// Running the analysis again is not evidence.
	st, _ = store.RunCodeAnalysis(context.Background(), "s", linkedDesign())
	if st.Hypotheses[0].Status != codeanalysis.NotYetConfirmed {
		t.Fatal("re-running the analysis changed a status")
	}
	forged := codeanalysis.TestResult{HypothesisID: h.ID, Kind: h.CheckKind, Outcome: codeanalysis.OutcomeConfirmed,
		Provenance: core.NewProvenance(core.KindLLMReasoned, "reason/x").WithReason("I think so")}
	refused, err := store.ApplyCodeTestResults("s", []codeanalysis.TestResult{forged})
	if err != nil || len(refused) != 1 || store.GetCodeAnalysis("s").Hypotheses[0].Status != codeanalysis.NotYetConfirmed {
		t.Fatalf("a non-observed result was accepted: refused=%v err=%v", refused, err)
	}
	real := codeanalysis.NewTestResult(h.ID, h.CheckKind, codeanalysis.OutcomeConfirmed, "requests hung for 30s with 5s of added latency", "locallab:toxiproxy")
	if refused, err := store.ApplyCodeTestResults("s", []codeanalysis.TestResult{real}); err != nil || len(refused) != 0 {
		t.Fatalf("refused=%v err=%v", refused, err)
	}
	if got := store.GetCodeAnalysis("s").Hypotheses[0]; got.Status != codeanalysis.Confirmed || got.Result == nil {
		t.Fatalf("after a real result: %+v", got)
	}
	st, _ = store.RunCodeAnalysis(context.Background(), "s", linkedDesign())
	if st.Hypotheses[0].Status != codeanalysis.Confirmed {
		t.Error("a later analysis threw away the outcome of a real test")
	}
}

// A withdrawal stops the next send, even from a tab that still shows analysis as on.
func TestCodeAnalysis_ASendAfterAWithdrawalIsRefused(t *testing.T) {
	store := codePrivacyStore(t)
	cs := &codeStack{snippets: goodSnippets(), answer: goodAnswer}
	cs.attach(t, store)
	grant(t, store)
	req := httptest.NewRequest("PUT", "/x", strings.NewReader(`{"granted":false}`))
	req.SetPathValue("id", "s")
	rec := httptest.NewRecorder()
	server.SetConsentHandler(store).ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("withdraw = %d %s", rec.Code, rec.Body)
	}
	_, err := store.RunCodeAnalysis(context.Background(), "s", linkedDesign())
	var apiErr *server.APIError
	if !asAPIError(err, &apiErr) || apiErr.Code != "consent_required" {
		t.Fatalf("send after withdraw: err = %v, want consent_required", err)
	}
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if cs.asked != 0 || len(cs.completed) != 0 {
		t.Errorf("after a withdrawal the runner was asked %d times and the provider %d times; want 0", cs.asked, len(cs.completed))
	}
}
