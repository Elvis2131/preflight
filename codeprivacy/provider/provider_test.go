package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"preflight/applyerr"
	"preflight/codeprivacy"
)

// pinned: editing the wording without bumping DisclosureVersion fails this, so an old
// consent can never silently cover new text.
const pinnedWordingHash = "b64f85172d2c"

func TestDisclosureWordingMatchesItsVersion(t *testing.T) {
	if got := WordingHash(); got != pinnedWordingHash || DisclosureVersion != "2026-10-14.1" {
		t.Fatalf("disclosure wording hash is %s for version %s. If the wording changed on purpose, bump DisclosureVersion and update the pin here so earlier consents stop applying.", got, DisclosureVersion)
	}
}

func TestDisclosureStatesTheLimitsOfRedaction(t *testing.T) {
	_, d, err := New(Config{NVIDIAKey: "k", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(append(d.WillSend, d.NeverSent...), "\n")
	for _, want := range []string{"cannot be recognised and would be sent as it is", "Your whole repository", ".env files", "exactly as sent"} {
		if !strings.Contains(all, want) {
			t.Errorf("disclosure lacks %q", want)
		}
	}
	if !d.LeavesMachine || d.Provider != codeprivacy.ProviderNVIDIA || d.Version != DisclosureVersion {
		t.Errorf("disclosure = %+v", d)
	}
}

func TestNew_ProviderIsChosenByConfig(t *testing.T) {
	p, d, err := New(Config{NVIDIAKey: "k", Model: "m"})
	if err != nil || p.Kind() != codeprivacy.ProviderNVIDIA || !strings.Contains(p.Destination(), "nvidia.com") || !d.LeavesMachine {
		t.Fatalf("default: %v %+v", err, d)
	}
	p, d, err = New(Config{Kind: "local", LocalModel: "llama3"})
	if err != nil || p.Kind() != codeprivacy.ProviderLocal || d.LeavesMachine || !strings.HasPrefix(p.Destination(), "http://127.0.0.1") {
		t.Fatalf("local: %v %+v", err, d)
	}
	if d.Destination != p.Destination() {
		t.Error("the disclosure names a destination other than the provider's own")
	}
	for name, cfg := range map[string]Config{
		"nvidia without a key":     {Kind: "nvidia", Model: "m"},
		"local without a model":    {Kind: "local"},
		"local on a remote host":   {Kind: "local", LocalModel: "m", LocalURL: "https://models.example.com/v1"},
		"local on a LAN address":   {Kind: "local", LocalModel: "m", LocalURL: "http://192.168.1.20:11434/v1"},
		"local with a junk url":    {Kind: "local", LocalModel: "m", LocalURL: "not a url"},
		"an unknown provider kind": {Kind: "openai", NVIDIAKey: "k", Model: "m"},
	} {
		if _, _, err := New(cfg); err == nil {
			t.Errorf("%s: configuration accepted", name)
		}
	}
	for _, ok := range []string{"http://localhost:8080/v1", "http://[::1]:11434/v1", "http://127.0.0.2:9/v1"} {
		if _, _, err := New(Config{Kind: "local", LocalModel: "m", LocalURL: ok}); err != nil {
			t.Errorf("loopback URL %s refused: %v", ok, err)
		}
	}
}

// End to end through the real gate and the real HTTP adapter: the bytes on the wire hold no
// planted secret, and the same holds for the local kind.
func TestGateThroughTheAdapter_NoPlantedSecretOnTheWire(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "ok"}, "finish_reason": "stop"}},
			"usage":   map[string]any{"total_tokens": 1},
		})
	}))
	defer srv.Close()

	for _, kind := range []string{"local"} { // NVIDIA's base URL is fixed to its real address; the adapter code path is the same
		p, d, err := New(Config{Kind: kind, LocalModel: "m", LocalURL: srv.URL + "/v1"})
		if err != nil {
			t.Fatal(err)
		}
		var runs []codeprivacy.SentRun
		g := &codeprivacy.Gate{
			Provider: p, Disclosure: d, Scrubber: applyerr.NewScrubber(nil),
			Consent: func(context.Context, string) (codeprivacy.Consent, error) {
				return codeprivacy.Consent{Granted: true, Provider: d.Provider, Destination: d.Destination, DisclosureVersion: d.Version}, nil
			},
			SaveRun: func(_ context.Context, r codeprivacy.SentRun) error { runs = append(runs, r); return nil },
		}
		in := []codeprivacy.Snippet{
			{Path: "service/db.go", StartLine: 1, EndLine: 4, Purpose: "pool sizing", Content: "const DB_PASSWORD = \"plantedDbPassw0rd-41\"\ndsn := \"postgres://payments:plantedDsnPassw0rd-77@db:5432/x\"\ndb.SetMaxOpenConns(500)"},
			{Path: "service/client.go", StartLine: 1, EndLine: 3, Purpose: "timeouts", Content: "key := \"AKIAPLANTEDKEY123456\"\nreq.Header.Set(\"Authorization\", \"Bearer plantedBearerTokenValue.abc-123\")"},
		}
		_, ans, err := g.Send(context.Background(), "s1", "find risks", in)
		if err != nil || ans != "ok" {
			t.Fatalf("%s: Send: %v %q", kind, err, ans)
		}
		if len(bodies) != 1 {
			t.Fatalf("%s: HTTP requests = %d, want 1", kind, len(bodies))
		}
		for _, secret := range []string{"plantedDbPassw0rd-41", "plantedDsnPassw0rd-77", "AKIAPLANTEDKEY123456", "plantedBearerTokenValue.abc-123"} {
			if strings.Contains(bodies[0], secret) {
				t.Errorf("%s: secret %q was on the wire", kind, secret)
			}
		}
		if !strings.Contains(bodies[0], "SetMaxOpenConns(500)") || !strings.Contains(bodies[0], "service/db.go:1-4") {
			t.Errorf("%s: the request lacks the code and its location:\n%s", kind, bodies[0])
		}
	}
}

// An upstream error that echoes the request must not reach the gate's error.
func TestComplete_UpstreamErrorTextNeverSurfaces(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.WriteHeader(500)
		w.Write(b) // echoes everything it was sent
	}))
	defer srv.Close()
	p, _, err := New(Config{Kind: "local", LocalModel: "m", LocalURL: srv.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Complete(context.Background(), codeprivacy.ProviderRequest{Task: "t", Snippets: []codeprivacy.SentSnippet{{Path: "a.go", StartLine: 1, EndLine: 1, Purpose: "p", Content: "UNIQUE_MARKER_5521"}}})
	if err == nil || strings.Contains(err.Error(), "UNIQUE_MARKER_5521") {
		t.Fatalf("err = %v; want a failure that does not repeat the request", err)
	}
}

func TestDisclosureHandler(t *testing.T) {
	_, d, _ := New(Config{NVIDIAKey: "k", Model: "m"})
	rec := httptest.NewRecorder()
	NewDisclosureHandler(&d, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/code-disclosure", nil))
	var got codeprivacy.Disclosure
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Version != DisclosureVersion || got.Destination != d.Destination {
		t.Errorf("200 case: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	NewDisclosureHandler(nil, errors.New("no NVIDIA_API_KEY is configured")).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/code-disclosure", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"degraded":"no_provider"`) || !strings.Contains(rec.Body.String(), "NVIDIA_API_KEY") {
		t.Errorf("503 case: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	NewDisclosureHandler(&d, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/code-disclosure", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d, want 405", rec.Code)
	}
}
