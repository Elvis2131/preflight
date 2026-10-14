package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"preflight/llmendpoint"
)

func header(c llmendpoint.Config) string {
	b, _ := json.Marshal(c)
	return base64.StdEncoding.EncodeToString(b)
}

// fakeLLM is an OpenAI-compatible endpoint that records what it was sent.
type fakeLLM struct {
	mu    sync.Mutex
	auths []string
	paths []string
}

func (f *fakeLLM) serve(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.auths = append(f.auths, r.Header.Get("Authorization"))
		f.paths = append(f.paths, r.URL.Path)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "ok"}, "finish_reason": "stop"}}, "usage": map[string]int{"total_tokens": 3}})
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func call(s *llmServer, path string, hdr string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	s.route(mux, "/v1/llm/check", func(s *llmSet) http.Handler { return s.check })
	s.route(mux, "/v1/annotate", func(s *llmSet) http.Handler { return s.annotate })
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
	if hdr != "" {
		req.Header.Set(LLMHeader, hdr)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestCheck_AnEndpointOnThisMachineIsTriedWithATinyRequest_AndTheKeyVariableIsOptional(t *testing.T) {
	f := &fakeLLM{}
	url := f.serve(t)
	s := newLLMServer(func(string) string { return "" }, "default-model", "")
	rec := call(s, "/v1/llm/check", header(llmendpoint.Config{BaseURL: url + "/v1", Model: "llama3"}))
	var out struct {
		OK          bool   `json:"ok"`
		Kind        string `json:"kind"`
		Destination string `json:"destination"`
		Model       string `json:"model"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if !out.OK || out.Kind != "local" || out.Model != "llama3" || !strings.HasSuffix(out.Destination, "/v1") {
		t.Fatalf("check = %d %s", rec.Code, rec.Body.String())
	}
	if len(f.paths) != 1 || f.paths[0] != "/v1/chat/completions" {
		t.Errorf("the endpoint was sent %v", f.paths)
	}
}

func TestPickKey_NVIDIAsKeyGoesToNVIDIAAndNothingElse(t *testing.T) {
	env := map[string]string{"NVIDIA_API_KEY": "nv-secret", "PREFLIGHT_LLM_KEY_CORP": "corp-secret", "AWS_SECRET_ACCESS_KEY": "aws-secret"}
	get := func(k string) string { return env[k] }
	cases := []struct {
		c    llmendpoint.Config
		want string
	}{
		{llmendpoint.Config{}, "nv-secret"},
		{llmendpoint.Config{BaseURL: "https://integrate.api.nvidia.com/v1"}, "nv-secret"},
		{llmendpoint.Config{BaseURL: "https://llm.corp.example/v1", Model: "m", KeyEnv: "PREFLIGHT_LLM_KEY_CORP"}, "corp-secret"},
		{llmendpoint.Config{BaseURL: "http://127.0.0.1:11434/v1", Model: "m"}, "local"},
	}
	for _, tc := range cases {
		n, kind, err := llmendpoint.Normalize(tc.c)
		if err != nil {
			t.Fatal(err)
		}
		if got := pickKey(get, n, kind); got != tc.want {
			t.Errorf("%+v: key = %q, want %q", tc.c, got, tc.want)
		}
	}
	// Every custom endpoint gets its own key or none: never NVIDIA's.
	n, kind, _ := llmendpoint.Normalize(llmendpoint.Config{BaseURL: "https://llm.corp.example/v1", Model: "m", KeyEnv: "PREFLIGHT_LLM_KEY_UNSET"})
	if pickKey(get, n, kind) != "" {
		t.Error("a custom endpoint whose variable is unset fell back to another key")
	}
}

func TestTheWorkerDoesNotTrustTheHeader_ABadChoiceIsRefusedBeforeAnythingIsSent(t *testing.T) {
	f := &fakeLLM{}
	url := f.serve(t)
	s := newLLMServer(func(k string) string { return map[string]string{"NVIDIA_API_KEY": "nv-secret"}[k] }, "m", "")
	for name, h := range map[string]string{
		"NVIDIA's key to another host": header(llmendpoint.Config{BaseURL: "https://evil.example/v1", Model: "m", KeyEnv: "NVIDIA_API_KEY"}),
		"a remote host with no key":    header(llmendpoint.Config{BaseURL: "https://evil.example/v1", Model: "m"}),
		"the metadata address":         header(llmendpoint.Config{BaseURL: "http://169.254.169.254/v1"}),
		"garbage":                      "%%%not-base64%%%",
		"valid base64 of not json":     base64.StdEncoding.EncodeToString([]byte("nope")),
	} {
		rec := call(s, "/v1/llm/check", h)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d body %s", name, rec.Code, rec.Body.String())
		}
	}
	if len(f.paths) != 0 {
		t.Errorf("a refused choice still reached an endpoint: %v", f.paths)
	}
	_ = url
}

func TestNoHeaderMeansTheDefaults_AndAMissingKeyDegradesInsteadOfFailing(t *testing.T) {
	s := newLLMServer(func(string) string { return "" }, "default-model", "")
	rec := call(s, "/v1/annotate", "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "no_api_key") {
		t.Errorf("annotate with no key = %d %s", rec.Code, rec.Body.String())
	}
	rec = call(s, "/v1/llm/check", "")
	var out struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out.OK || out.Message == "" {
		t.Errorf("check with no key = %s", rec.Body.String())
	}
}

func TestOneSetPerChoice_SoSettingsChangesNeedNoRestart(t *testing.T) {
	f := &fakeLLM{}
	url := f.serve(t)
	s := newLLMServer(func(string) string { return "" }, "m", "")
	h1 := header(llmendpoint.Config{BaseURL: url + "/v1", Model: "a"})
	h2 := header(llmendpoint.Config{BaseURL: url + "/v1", Model: "b"})
	call(s, "/v1/llm/check", h1)
	call(s, "/v1/llm/check", h1)
	call(s, "/v1/llm/check", h2)
	if len(s.sets) != 2 {
		t.Errorf("sets = %d, want one per distinct choice", len(s.sets))
	}
}
