package server_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"preflight/llmendpoint"
	"preflight/server"
)

func TestLLMSettings_DefaultUntilChosen_ValidatedOnSave_AndNeverStoreAKey(t *testing.T) {
	store := settingsStore(t)
	rec, out := do(server.GetLLMSettingsHandler(store), "GET", "")
	if rec.Code != 200 || out["kind"] != "nvidia" || out["keyEnvPrefix"] != "PREFLIGHT_LLM_KEY_" {
		t.Fatalf("default = %d %v", rec.Code, out)
	}
	put := func(body string) (*httptest.ResponseRecorder, map[string]any) {
		return do(server.PutLLMSettingsHandler(store), "PUT", body)
	}
	rec, out = put(`{"baseUrl":"https://llm.corp.example/v1/","model":"m1","keyEnv":"PREFLIGHT_LLM_KEY_CORP"}`)
	if rec.Code != 200 || out["kind"] != "custom" || out["destination"] != "https://llm.corp.example/v1" {
		t.Fatalf("custom = %d %v", rec.Code, out)
	}
	if got := store.GetLLMSettings(); got.KeyEnv != "PREFLIGHT_LLM_KEY_CORP" || got.BaseURL != "https://llm.corp.example/v1" {
		t.Errorf("stored = %+v", got)
	}
	// Refused choices say why, change nothing, and never echo a typed key.
	for name, body := range map[string]string{
		"NVIDIA's key to another host": `{"baseUrl":"https://evil.example/v1","model":"m","keyEnv":"NVIDIA_API_KEY"}`,
		"credentials in the address":   `{"baseUrl":"https://u:sk-live-123456@evil.example/v1","model":"m","keyEnv":"PREFLIGHT_LLM_KEY_X"}`,
		"the metadata address":         `{"baseUrl":"http://169.254.169.254/v1"}`,
	} {
		rec, out := put(body)
		if rec.Code != 422 || out["error_code"] != "invalid_llm_endpoint" {
			t.Errorf("%s: %d %v", name, rec.Code, out)
		}
		if strings.Contains(rec.Body.String(), "sk-live-123456") {
			t.Errorf("%s: the refusal repeats what was typed", name)
		}
	}
	if got := store.GetLLMSettings(); got.BaseURL != "https://llm.corp.example/v1" {
		t.Errorf("a refused save changed the setting: %+v", got)
	}
	// Back to the default.
	put(`{}`)
	if !store.GetLLMSettings().IsDefault() {
		t.Error("an empty save did not restore the default")
	}
}

// reasonSpy records the endpoint header on every call P1 makes to the reason worker.
type reasonSpy struct {
	mu      sync.Mutex
	headers []string
	paths   []string
}

func (r *reasonSpy) serve(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.headers = append(r.headers, req.Header.Get(server.LLMHeader))
		r.paths = append(r.paths, req.URL.Path)
		r.mu.Unlock()
		switch req.URL.Path {
		case "/v1/llm/check":
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "kind": "custom", "destination": "https://llm.corp.example/v1", "model": "m1", "message": "The endpoint answered a test request."})
		case "/v1/code-disclosure":
			json.NewEncoder(w).Encode(disclosureV("d1"))
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestLLMChoice_ReachesTheReasonWorkerOnEveryCall_AndTheDefaultSendsNothing(t *testing.T) {
	store := settingsStore(t)
	spy := &reasonSpy{}
	store.AttachReasonWorker(spy.serve(t))

	rec, out := do(server.CheckLLMHandler(store), "POST", "")
	if rec.Code != 200 || out["ok"] != true {
		t.Fatalf("check = %d %v", rec.Code, out)
	}
	if spy.headers[0] != "" {
		t.Errorf("the default choice sent a header: %q", spy.headers[0])
	}

	if _, err := store.SetLLMSettings(server.LLMSettings{BaseURL: "https://llm.corp.example/v1", Model: "m1", KeyEnv: "PREFLIGHT_LLM_KEY_CORP"}); err != nil {
		t.Fatal(err)
	}
	do(server.CheckLLMHandler(store), "POST", "")
	// Any other call P1 makes to the worker carries it too (here the code-analysis disclosure).
	call(server.GetCodePrivacyHandler(store), "GET", "/sessions/s1/code-privacy", "")
	for i, h := range spy.headers[1:] {
		raw, err := base64.StdEncoding.DecodeString(h)
		var c llmendpoint.Config
		if err != nil || json.Unmarshal(raw, &c) != nil || c.BaseURL != "https://llm.corp.example/v1" || c.KeyEnv != "PREFLIGHT_LLM_KEY_CORP" || c.Model != "m1" {
			t.Errorf("call %d (%s) header = %q (%+v, %v)", i+1, spy.paths[i+1], h, c, err)
		}
	}
	if len(spy.headers) < 3 {
		t.Errorf("expected the check and the disclosure calls, saw %v", spy.paths)
	}
}

func TestLLMCheck_WithoutAWorkerSaysSo(t *testing.T) {
	store := settingsStore(t)
	rec, out := do(server.CheckLLMHandler(store), "POST", "")
	if rec.Code != 503 || out["error_code"] != "reason_worker_unavailable" {
		t.Errorf("%d %v", rec.Code, out)
	}
}

func TestChangingTheEndpointMeansConsentGivenForAnotherOneNoLongerCovers(t *testing.T) {
	// The disclosure the worker reports names the destination; consent is checked against it (PC-170).
	store := codePrivacyStore(t)
	fw := &fakeWorker{}
	fw.set(disclosureV("d1"))
	store.AttachReasonWorker(fw.serve(t).URL)
	grant(t, store)
	st, _ := store.CodePrivacyStateForTest(context.Background(), "s")
	if !st.Covered {
		t.Fatal("setup: consent should cover the current disclosure")
	}
	other := disclosureV("d1")
	other.Destination = "https://llm.corp.example/v1"
	fw.set(other)
	st, _ = store.CodePrivacyStateForTest(context.Background(), "s")
	if st.Covered {
		t.Error("consent given for one destination still covers another")
	}
}

func TestK6Settings_DefaultImage_ValidatedOnSave_AndItReachesTheLoadTest(t *testing.T) {
	store := settingsStore(t)
	rec, out := do(server.GetK6SettingsHandler(store), "GET", "")
	if rec.Code != 200 || out["image"] != server.DefaultK6Image || out["isDefault"] != true {
		t.Fatalf("default = %d %v", rec.Code, out)
	}
	if !strings.Contains(strings.Join(toStrings(out["notes"]), " "), "Running it on another machine is not offered") {
		t.Errorf("the screen is not told why there is no remote option: %v", out["notes"])
	}
	rec, out = do(server.PutK6SettingsHandler(store), "PUT", `{"image":"registry.example.com/team/k6:1.2.3"}`)
	if rec.Code != 200 || out["image"] != "registry.example.com/team/k6:1.2.3" || out["isDefault"] != false {
		t.Fatalf("custom = %d %v", rec.Code, out)
	}
	for name, body := range map[string]string{"floating latest": `{"image":"grafana/k6:latest"}`, "no tag": `{"image":"grafana/k6"}`, "an option": `{"image":"--privileged:1"}`, "a space": `{"image":"grafana/k6:1 --net=host"}`} {
		rec, out := do(server.PutK6SettingsHandler(store), "PUT", body)
		if rec.Code != 422 || out["error_code"] != "invalid_k6_image" {
			t.Errorf("%s: %d %v", name, rec.Code, out)
		}
	}
	if store.K6Image() != "registry.example.com/team/k6:1.2.3" {
		t.Errorf("a refused save changed the image: %s", store.K6Image())
	}

	// The load test is started with that image.
	lr := &loadRunner{status: "running", prov: rung1Prov()}
	store.AttachRunner(lr.serve(t))
	req := loadReq("")
	if _, err := store.StartLocalLoad(context.Background(), "s", req); err != nil {
		t.Fatal(err)
	}
	if got := lr.started[0]["k6Image"]; got != "registry.example.com/team/k6:1.2.3" {
		t.Errorf("the runner was told image %v", got)
	}
	// Clearing it restores the pinned default.
	do(server.PutK6SettingsHandler(store), "PUT", `{"image":""}`)
	if store.K6Image() != server.DefaultK6Image {
		t.Errorf("cleared image = %s", store.K6Image())
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}
