package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/codeprivacy"
	"preflight/server"
)

func codePrivacyStore(t *testing.T) *server.Store {
	t.Helper()
	store, err := server.OpenStore(t.TempDir() + "/s.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

// fakeWorker serves GET /v1/code-disclosure; set .d to change the disclosure, nil for 503.
type fakeWorker struct {
	mu sync.Mutex
	d  *codeprivacy.Disclosure
}

func (f *fakeWorker) set(d *codeprivacy.Disclosure) { f.mu.Lock(); f.d = d; f.mu.Unlock() }

func (f *fakeWorker) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		d := f.d
		f.mu.Unlock()
		if r.URL.Path != "/v1/code-disclosure" {
			http.NotFound(w, r)
			return
		}
		if d == nil {
			w.WriteHeader(503)
			json.NewEncoder(w).Encode(map[string]string{"degraded": "no_provider", "reason": "code analysis is unavailable: no NVIDIA_API_KEY is configured"})
			return
		}
		json.NewEncoder(w).Encode(d)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func disclosureV(version string) *codeprivacy.Disclosure {
	return &codeprivacy.Disclosure{Version: version, Provider: codeprivacy.ProviderNVIDIA, Destination: "https://remote.example/v1", LeavesMachine: true,
		WillSend: []string{"snippets"}, NeverSent: []string{"the repo"}}
}

func call(h http.Handler, method, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.SetPathValue("id", "s1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var m map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	return rec, m
}

func TestCodePrivacy_OffByDefault_AndUnavailableWithoutAWorker(t *testing.T) {
	store := codePrivacyStore(t)
	rec, st := call(server.GetCodePrivacyHandler(store), "GET", "/sessions/s1/code-privacy", "")
	if rec.Code != 200 || st["available"] != false || st["covered"] != false {
		t.Fatalf("state = %d %v; want unavailable and not covered", rec.Code, st)
	}
	if !strings.Contains(st["unavailableReason"].(string), "no reason worker") {
		t.Errorf("unavailableReason = %v", st["unavailableReason"])
	}
	if c, ok := st["consent"]; !ok || c != nil {
		t.Errorf("a session never asked has consent %v, want null", c)
	}
	if s, ok := st["consentStale"].([]any); !ok || len(s) != 0 {
		t.Errorf("consentStale = %#v, want []", st["consentStale"])
	}
	// Granting with nothing to agree to is refused, and nothing is recorded.
	rec, _ = call(server.SetConsentHandler(store), "PUT", "/sessions/s1/code-privacy/consent", `{"granted":true,"disclosureVersion":"v1"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("grant with no worker = %d, want 503", rec.Code)
	}
	if c, _ := store.GetConsent("s1"); c.Granted {
		t.Error("consent was recorded although there was no disclosure to agree to")
	}
}

func TestCodePrivacy_GrantRecordsTheDisclosureInForce_ChangesInvalidateIt_WithdrawAlwaysWorks(t *testing.T) {
	store := codePrivacyStore(t)
	fw := &fakeWorker{}
	fw.set(disclosureV("v1"))
	store.AttachReasonWorker(fw.serve(t).URL)

	rec, st := call(server.SetConsentHandler(store), "PUT", "/x", `{"granted":true,"disclosureVersion":"v1"}`)
	if rec.Code != 200 || st["covered"] != true {
		t.Fatalf("grant = %d %v", rec.Code, st)
	}
	c, _ := store.GetConsent("s1")
	if !c.Granted || c.Provider != codeprivacy.ProviderNVIDIA || c.Destination != "https://remote.example/v1" || c.DisclosureVersion != "v1" || c.DecidedAt == nil {
		t.Errorf("recorded consent = %+v; want it to name the provider, destination and wording agreed to", c)
	}

	// The wording changes: the old consent no longer covers a send until the user agrees again.
	fw.set(disclosureV("v2"))
	_, st = call(server.GetCodePrivacyHandler(store), "GET", "/x", "")
	if st["covered"] != false {
		t.Errorf("consent still covers a changed disclosure: %v", st)
	}
	if stale, _ := st["consentStale"].([]any); len(stale) != 1 || stale[0] != "disclosure" {
		t.Errorf("consentStale = %v, want [disclosure]", st["consentStale"])
	}
	if c, _ := store.GetConsent("s1"); !c.Allows(*disclosureV("v1")) || c.Allows(*disclosureV("v2")) {
		t.Error("Consent.Allows must hold for v1 and not for v2")
	}

	// The worker goes away: not available, still withdrawable.
	fw.set(nil)
	_, st = call(server.GetCodePrivacyHandler(store), "GET", "/x", "")
	if st["available"] != false || !strings.Contains(st["unavailableReason"].(string), "NVIDIA_API_KEY") {
		t.Errorf("state with the worker degraded = %v", st)
	}
	rec, _ = call(server.SetConsentHandler(store), "PUT", "/x", `{"granted":false}`)
	if rec.Code != 200 {
		t.Fatalf("withdraw = %d", rec.Code)
	}
	if c, _ := store.GetConsent("s1"); c.Granted {
		t.Error("withdrawn consent is still granted")
	}
}

func TestCodePrivacy_RejectsAMalformedConsentBody(t *testing.T) {
	store := codePrivacyStore(t)
	for _, body := range []string{``, `{}`, `{"granted":"yes"}`, `not json`} {
		if rec, _ := call(server.SetConsentHandler(store), "PUT", "/x", body); rec.Code != http.StatusBadRequest {
			t.Errorf("body %q = %d, want 400", body, rec.Code)
		}
	}
}

// The store is the gate's SaveRun: it keeps the latest state per run, newest run first, and
// a refused run is listed with no snippets and its reason.
func TestCodePrivacy_RunsAreStoredByRunIDAndListedNewestFirst(t *testing.T) {
	store := codePrivacyStore(t)
	t0 := time.Date(2026, 10, 14, 10, 0, 0, 0, time.UTC)
	run := func(id string, at time.Time, snippets int, e *codeprivacy.SendError) codeprivacy.SentRun {
		r := codeprivacy.SentRun{RunID: id, SessionID: "s1", Provider: codeprivacy.ProviderNVIDIA, Destination: "d", StartedAt: at, Error: e}
		for i := 0; i < snippets; i++ {
			r.Snippets = append(r.Snippets, codeprivacy.SentSnippet{Seq: i + 1, Path: "a.go", StartLine: 1, EndLine: 2, Purpose: "p", Content: "x := [redacted]", Redactions: map[string]int{"password": 1}})
		}
		return r
	}
	ctx := context.Background()
	for _, r := range []codeprivacy.SentRun{
		run("a", t0, 2, nil),
		run("b", t0.Add(time.Minute), 0, &codeprivacy.SendError{Code: codeprivacy.CodeConsentRequired, Detail: "off"}),
		run("a", t0, 2, &codeprivacy.SendError{Code: codeprivacy.CodeProviderFailed, Detail: "no answer"}), // update of the same run
	} {
		if err := store.SaveRun(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := store.ListRuns("s1")
	if err != nil || len(runs) != 2 {
		t.Fatalf("runs = %d %v, want 2 (the update replaced, not duplicated)", len(runs), err)
	}
	if runs[0].RunID != "b" || runs[1].RunID != "a" {
		t.Errorf("order = %s,%s; want newest first", runs[0].RunID, runs[1].RunID)
	}
	if len(runs[0].Snippets) != 0 || runs[0].Error.Code != codeprivacy.CodeConsentRequired {
		t.Errorf("refused run = %+v", runs[0])
	}
	if len(runs[1].Snippets) != 2 || runs[1].Error.Code != codeprivacy.CodeProviderFailed || runs[1].Snippets[0].Redactions["password"] != 1 {
		t.Errorf("updated run = %+v", runs[1])
	}
	_, _ = call(server.ListCodeRunsHandler(store), "GET", "/x", "")
	if other, _ := store.ListRuns("other-session"); len(other) != 0 || other == nil {
		t.Errorf("another session sees %v; want an empty, non-nil list", other)
	}
}

// ADR-003: P1 holds consent and the log but has no path to a provider adapter.
func TestP1_HasNoPathToTheProviderAdapters(t *testing.T) {
	for _, pkg := range []string{"./cmd/assessd", "./server"} {
		cmd := exec.Command("go", "list", "-deps", pkg)
		cmd.Dir = repoRoot(t)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go list -deps %s: %v\n%s", pkg, err, out)
		}
		deps := string(out)
		if strings.Contains(deps, "preflight/codeprivacy/provider") {
			t.Errorf("%s depends on codeprivacy/provider — only the reason worker may", pkg)
		}
		if !strings.Contains(deps, "preflight/codeprivacy\n") {
			t.Errorf("%s no longer depends on codeprivacy; this test is looking at the wrong thing", pkg)
		}
	}
}

// A grant must name the disclosure the user read. A stale or missing version is refused with 409
// and the current disclosure, so the UI can show it and ask again; nothing is recorded.
func TestCodePrivacy_AGrantAgainstAStaleDisclosureIs409WithTheCurrentOne(t *testing.T) {
	store := codePrivacyStore(t)
	fw := &fakeWorker{}
	fw.set(disclosureV("v2"))
	store.AttachReasonWorker(fw.serve(t).URL)
	for _, body := range []string{`{"granted":true,"disclosureVersion":"v1"}`, `{"granted":true}`} {
		rec, m := call(server.SetConsentHandler(store), "PUT", "/x", body)
		if rec.Code != http.StatusConflict || m["error_code"] != "disclosure_changed" {
			t.Fatalf("%s = %d %v, want 409 disclosure_changed", body, rec.Code, m)
		}
		if d, _ := m["disclosure"].(map[string]any); d["version"] != "v2" || d["destination"] != "https://remote.example/v1" {
			t.Errorf("%s: 409 disclosure = %v, want the current one (v2)", body, m["disclosure"])
		}
		if c, _ := store.GetConsent("s1"); c.Granted || c.DecidedAt != nil {
			t.Errorf("%s: a refused grant recorded consent %+v", body, c)
		}
	}
}

// Withdrawing is never blocked by the disclosure: stale, missing or no worker at all. It is
// recorded as a decision, so the state shows "you turned this off", not the first-time prompt.
func TestCodePrivacy_WithdrawIgnoresTheDisclosureVersion_AndIsRecorded(t *testing.T) {
	store := codePrivacyStore(t)
	fw := &fakeWorker{}
	fw.set(disclosureV("v1"))
	store.AttachReasonWorker(fw.serve(t).URL)
	if rec, _ := call(server.SetConsentHandler(store), "PUT", "/x", `{"granted":true,"disclosureVersion":"v1"}`); rec.Code != 200 {
		t.Fatalf("grant = %d", rec.Code)
	}
	fw.set(disclosureV("v2"))
	for _, body := range []string{`{"granted":false,"disclosureVersion":"v1"}`, `{"granted":false,"disclosureVersion":"nonsense"}`, `{"granted":false}`} {
		rec, st := call(server.SetConsentHandler(store), "PUT", "/x", body)
		if rec.Code != 200 {
			t.Fatalf("withdraw %s = %d %v, want 200", body, rec.Code, st)
		}
		c, _ := st["consent"].(map[string]any)
		if c == nil || c["granted"] != false || c["decidedAt"] == nil {
			t.Errorf("withdraw %s: consent = %v, want a recorded granted:false", body, st["consent"])
		}
		if stale, _ := st["consentStale"].([]any); stale == nil || len(stale) != 0 {
			t.Errorf("withdraw %s: consentStale = %v, want []", body, st["consentStale"])
		}
	}
}

// The list carries counts, never code; one run is read by id, and only within its own session.
func TestCodePrivacy_RunListIsSummaries_AndOneRunIsReadByID(t *testing.T) {
	store := codePrivacyStore(t)
	ctx := context.Background()
	t0 := time.Date(2026, 10, 14, 10, 0, 0, 0, time.UTC)
	_ = store.SaveRun(ctx, codeprivacy.SentRun{RunID: "a", SessionID: "s1", Provider: codeprivacy.ProviderNVIDIA, Destination: "d", StartedAt: t0,
		Snippets: []codeprivacy.SentSnippet{{Seq: 1, Path: "svc/db.go", StartLine: 9, EndLine: 11, Content: "PW = [redacted] PLANTED_BODY", Redactions: map[string]int{"password": 1}}}})
	_ = store.SaveRun(ctx, codeprivacy.SentRun{RunID: "b", SessionID: "s1", StartedAt: t0.Add(time.Minute), Error: &codeprivacy.SendError{Code: "consent_required", Detail: "off"}})
	_ = store.SaveRun(ctx, codeprivacy.SentRun{RunID: "z", SessionID: "other", StartedAt: t0})

	rec, _ := call(server.ListCodeRunsHandler(store), "GET", "/x", "")
	var list []map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if rec.Code != 200 || len(list) != 2 || list[0]["runId"] != "b" || list[1]["snippetCount"] != float64(1) || list[0]["snippetCount"] != float64(0) {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "PLANTED_BODY") || strings.Contains(rec.Body.String(), "svc/db.go") || strings.Contains(rec.Body.String(), `"snippets"`) {
		t.Errorf("the run list carries code: %s", rec.Body)
	}

	get := func(runID string) (*httptest.ResponseRecorder, map[string]any) {
		req := httptest.NewRequest("GET", "/x", nil)
		req.SetPathValue("id", "s1")
		req.SetPathValue("runId", runID)
		rec := httptest.NewRecorder()
		server.GetCodeRunHandler(store).ServeHTTP(rec, req)
		var m map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
		return rec, m
	}
	rec, m := get("a")
	if sn, _ := m["snippets"].([]any); rec.Code != 200 || len(sn) != 1 || !strings.Contains(rec.Body.String(), "PLANTED_BODY") {
		t.Errorf("run a = %d %s", rec.Code, rec.Body)
	}
	for _, id := range []string{"z", "missing"} { // z belongs to another session
		if rec, m := get(id); rec.Code != 404 || m["error_code"] != "run_not_found" {
			t.Errorf("run %s = %d %v, want 404 run_not_found", id, rec.Code, m)
		}
	}
}
