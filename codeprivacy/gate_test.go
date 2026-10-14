package codeprivacy

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/applyerr"
)

// plantedValues must never appear in a provider request, a saved run or an error.
var plantedValues = []string{"plantedDbPassw0rd-41", "plantedDsnPassw0rd-77", "AKIAPLANTEDKEY123456", "plantedBearerTokenValue.abc-123"}

// snippetFrom reads lines [start,end] of a file in the planted test repo.
func snippetFrom(t *testing.T, rel string, start, end int, purpose string) Snippet {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "planted-repo", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	return Snippet{Path: rel, StartLine: start, EndLine: end, Purpose: purpose, Content: strings.Join(lines[start-1:end], "\n")}
}

func plantedSnippets(t *testing.T) []Snippet {
	return []Snippet{
		snippetFrom(t, "service/db.go", 9, 13, "how the database connection is configured"),
		snippetFrom(t, "service/db.go", 19, 22, "connection pool sizing"),
		snippetFrom(t, "service/client.go", 5, 12, "outbound HTTP call setup and timeout"),
	}
}

// stubProvider records what it was sent and what the log held at that moment.
type stubProvider struct {
	kind  ProviderKind
	dest  string
	fail  error
	mu    sync.Mutex
	calls []ProviderRequest
	// onComplete runs inside Complete, to observe the world at send time.
	onComplete func()
}

func (p *stubProvider) Kind() ProviderKind  { return p.kind }
func (p *stubProvider) Destination() string { return p.dest }
func (p *stubProvider) Complete(_ context.Context, r ProviderRequest) (string, error) {
	p.mu.Lock()
	p.calls = append(p.calls, r)
	p.mu.Unlock()
	if p.onComplete != nil {
		p.onComplete()
	}
	if p.fail != nil {
		return "", p.fail
	}
	return "answer", nil
}

type harness struct {
	gate     *Gate
	provider *stubProvider
	saved    []SentRun
	consent  Consent
	consentE error
	saveErr  error
}

func newHarness(kind ProviderKind, dest string) *harness {
	h := &harness{provider: &stubProvider{kind: kind, dest: dest}}
	d := Disclosure{Version: "v1", Provider: kind, Destination: dest, LeavesMachine: kind == ProviderNVIDIA}
	h.gate = &Gate{
		Provider: h.provider, Disclosure: d, Scrubber: applyerr.NewScrubber(nil),
		Consent: func(context.Context, string) (Consent, error) { return h.consent, h.consentE },
		SaveRun: func(_ context.Context, r SentRun) error {
			if h.saveErr != nil {
				return h.saveErr
			}
			// keep the latest state per RunID
			for i := range h.saved {
				if h.saved[i].RunID == r.RunID {
					h.saved[i] = r
					return nil
				}
			}
			h.saved = append(h.saved, r)
			return nil
		},
		Now:      func() time.Time { return time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC) },
		NewRunID: func() string { return "run-test" },
	}
	return h
}

func (h *harness) grant() {
	d := h.gate.Disclosure
	h.consent = Consent{SessionID: "s1", Granted: true, Provider: d.Provider, Destination: d.Destination, DisclosureVersion: d.Version}
}

func (h *harness) sentJSON() string {
	b, _ := json.Marshal(struct {
		Calls []ProviderRequest
		Saved []SentRun
	}{h.provider.calls, h.saved})
	return string(b)
}

// Every behaviour below is asserted for BOTH provider kinds: the remote one and a locally
// hosted model go through the same gate and must pass the same tests (PC-170).
func eachProvider(t *testing.T, f func(t *testing.T, h *harness)) {
	for name, tc := range map[string]struct {
		kind ProviderKind
		dest string
	}{
		"remote (NVIDIA-shaped)": {ProviderNVIDIA, "https://remote.example/v1"},
		"local model":            {ProviderLocal, "http://127.0.0.1:11434/v1"},
	} {
		tc := tc
		t.Run(name, func(t *testing.T) { f(t, newHarness(tc.kind, tc.dest)) })
	}
}

func TestGate_OffByDefault_NothingSentWithoutOptIn(t *testing.T) {
	eachProvider(t, func(t *testing.T, h *harness) {
		// consent is the zero value: never asked
		run, ans, err := h.gate.Send(context.Background(), "s1", "find timeouts", plantedSnippets(t))
		r, aerr := AsRefusal(err)
		if aerr != nil || r.Code != CodeConsentRequired {
			t.Fatalf("err = %v, want a consent_required refusal", err)
		}
		if len(h.provider.calls) != 0 || ans != "" {
			t.Fatalf("the provider was called without consent: %d calls", len(h.provider.calls))
		}
		if len(run.Snippets) != 0 || len(h.saved) != 1 || h.saved[0].Error == nil || h.saved[0].Error.Code != CodeConsentRequired {
			t.Errorf("a refused run must still be logged, with no snippets and its reason: %+v", h.saved)
		}
	})
}

func TestGate_ConsentDoesNotCarryOver(t *testing.T) {
	eachProvider(t, func(t *testing.T, h *harness) {
		d := h.gate.Disclosure
		for name, c := range map[string]Consent{
			"withdrawn":         {Granted: false, Provider: d.Provider, Destination: d.Destination, DisclosureVersion: d.Version},
			"other destination": {Granted: true, Provider: d.Provider, Destination: "https://elsewhere.invalid", DisclosureVersion: d.Version},
			"older disclosure":  {Granted: true, Provider: d.Provider, Destination: d.Destination, DisclosureVersion: "v0"},
			"other provider":    {Granted: true, Provider: "other", Destination: d.Destination, DisclosureVersion: d.Version},
		} {
			h.consent = c
			if _, _, err := h.gate.Send(context.Background(), "s1", "t", plantedSnippets(t)); err == nil {
				t.Errorf("%s: consent that does not cover this provider/destination/disclosure allowed a send", name)
			}
		}
		h.consent, h.consentE = Consent{}, errors.New("db down")
		h.grant()
		h.consentE = errors.New("db down")
		if _, _, err := h.gate.Send(context.Background(), "s1", "t", plantedSnippets(t)); err == nil {
			t.Error("a consent lookup that failed was treated as granted")
		}
		if len(h.provider.calls) != 0 {
			t.Errorf("the provider was called %d times with no valid consent", len(h.provider.calls))
		}
	})
}

func TestGate_PlantedSecretsNeverReachTheProviderOrTheLog(t *testing.T) {
	eachProvider(t, func(t *testing.T, h *harness) {
		h.grant()
		run, ans, err := h.gate.Send(context.Background(), "s1", "find risks", plantedSnippets(t))
		if err != nil || ans != "answer" {
			t.Fatalf("Send: %v %q", err, ans)
		}
		if len(h.provider.calls) != 1 {
			t.Fatalf("provider calls = %d, want 1", len(h.provider.calls))
		}
		all := h.sentJSON()
		for _, v := range plantedValues {
			if strings.Contains(all, v) {
				t.Errorf("planted secret %q reached the provider request or the saved log", v)
			}
		}
		// What is NOT secret still goes: the analysis needs the code.
		if !strings.Contains(all, "SetMaxOpenConns(500)") || !strings.Contains(all, "no timeout set") {
			t.Error("scrubbing removed the code the analysis is about")
		}
		// The log shows what went out, and what was removed, never the values.
		total := 0
		for _, s := range run.Snippets {
			for _, n := range s.Redactions {
				total += n
			}
		}
		if len(run.Snippets) != 3 || total < 4 {
			t.Errorf("run has %d snippets and %d redactions; want 3 and at least 4", len(run.Snippets), total)
		}
		for i, s := range run.Snippets {
			if s.Seq != i+1 || s.Content != h.provider.calls[0].Snippets[i].Content {
				t.Errorf("snippet %d: the log differs from what the provider received", i+1)
			}
		}
	})
}

func TestGate_ScrubberFailure_NothingIsSent(t *testing.T) {
	eachProvider(t, func(t *testing.T, h *harness) {
		h.grant()
		h.gate.Scrubber = nil
		_, _, err := h.gate.Send(context.Background(), "s1", "t", plantedSnippets(t))
		if r, _ := AsRefusal(err); r == nil || r.Code != CodeScrubberFailed {
			t.Fatalf("err = %v, want scrubber_failed", err)
		}
		if len(h.provider.calls) != 0 {
			t.Fatal("snippets went out although scrubbing could not run")
		}
		if len(h.saved) != 1 || len(h.saved[0].Snippets) != 0 || h.saved[0].Error.Code != CodeScrubberFailed {
			t.Errorf("saved = %+v; want one refused run with no snippets", h.saved)
		}
	})
}

// One bad snippet stops the whole run: the others are not sent alone.
func TestGate_OneUnscrubbableSnippetStopsTheWholeRun(t *testing.T) {
	eachProvider(t, func(t *testing.T, h *harness) {
		h.grant()
		in := plantedSnippets(t)
		in[2].Content = "token=\xff\xfe broken"
		_, _, err := h.gate.Send(context.Background(), "s1", "t", in)
		if r, _ := AsRefusal(err); r == nil || r.Code != CodeScrubberFailed {
			t.Fatalf("err = %v, want scrubber_failed", err)
		}
		if len(h.provider.calls) != 0 {
			t.Error("the good snippets were sent although one could not be scrubbed")
		}
	})
}

func TestGate_LogsBeforeSending_AndAnUnwritableLogStopsTheSend(t *testing.T) {
	eachProvider(t, func(t *testing.T, h *harness) {
		h.grant()
		var seen int
		h.provider.onComplete = func() {
			if len(h.saved) == 1 {
				seen = len(h.saved[0].Snippets)
			}
		}
		if _, _, err := h.gate.Send(context.Background(), "s1", "t", plantedSnippets(t)); err != nil {
			t.Fatal(err)
		}
		if seen != 3 {
			t.Errorf("at send time the log held %d snippets, want all 3: the user must be able to see what went out", seen)
		}

		h2 := newHarness(h.provider.kind, h.provider.dest)
		h2.grant()
		h2.saveErr = errors.New("disk full")
		_, _, err := h2.gate.Send(context.Background(), "s1", "t", plantedSnippets(t))
		if r, _ := AsRefusal(err); r == nil || r.Code != CodeLogFailed {
			t.Fatalf("err = %v, want log_failed", err)
		}
		if len(h2.provider.calls) != 0 {
			t.Error("snippets were sent although the log could not be written")
		}
	})
}

func TestGate_ProviderFailureIsLoggedWithoutCode(t *testing.T) {
	eachProvider(t, func(t *testing.T, h *harness) {
		h.grant()
		h.provider.fail = errors.New("429 from upstream: echo of request: SetMaxOpenConns(500)")
		run, _, err := h.gate.Send(context.Background(), "s1", "t", plantedSnippets(t))
		r, _ := AsRefusal(err)
		if r == nil || r.Code != CodeProviderFailed {
			t.Fatalf("err = %v, want provider_failed", err)
		}
		if strings.Contains(r.Detail, "SetMaxOpenConns") || strings.Contains(run.Error.Detail, "SetMaxOpenConns") {
			t.Error("the provider's error text (which may echo code) leaked into the error or the log")
		}
		if len(h.saved[0].Snippets) != 3 || h.saved[0].Error.Code != CodeProviderFailed {
			t.Errorf("the log must keep what was attempted and record the failure: %+v", h.saved[0])
		}
	})
}

func TestGate_SnippetsOnly_NeverARepoOrASecretFile(t *testing.T) {
	good := Snippet{Path: "service/db.go", StartLine: 1, EndLine: 3, Purpose: "p", Content: "a\nb\nc"}
	mk := func(f func(s *Snippet)) []Snippet { s := good; f(&s); return []Snippet{s} }
	cases := map[string][]Snippet{
		"none": {},
		"too many": func() []Snippet {
			var s []Snippet
			for i := 0; i < 21; i++ {
				s = append(s, good)
			}
			return s
		}(),
		"too many lines":   mk(func(s *Snippet) { s.EndLine = 200 }),
		"content too long": mk(func(s *Snippet) { s.Content = strings.Repeat("x\n", 130) }),
		"too many bytes":   mk(func(s *Snippet) { s.Content = strings.Repeat("x", 9<<10) }),
		"bad range":        mk(func(s *Snippet) { s.StartLine, s.EndLine = 5, 2 }),
		"no purpose":       mk(func(s *Snippet) { s.Purpose = " " }),
		"absolute path":    mk(func(s *Snippet) { s.Path = "/etc/passwd" }),
		"windows path":     mk(func(s *Snippet) { s.Path = `C:\repo\x.go` }),
		"leaves the repo":  mk(func(s *Snippet) { s.Path = "../../.aws/credentials" }),
		"env file":         mk(func(s *Snippet) { s.Path = ".env" }),
		"env variant":      mk(func(s *Snippet) { s.Path = "deploy/.env.production" }),
		"private key":      mk(func(s *Snippet) { s.Path = "keys/id_rsa" }),
		"pem":              mk(func(s *Snippet) { s.Path = "certs/server.PEM" }),
		"terraform state":  mk(func(s *Snippet) { s.Path = "infra/terraform.tfstate" }),
		"tfvars":           mk(func(s *Snippet) { s.Path = "infra/prod.tfvars" }),
		"git dir":          mk(func(s *Snippet) { s.Path = ".git/config" }),
		"aws dir":          mk(func(s *Snippet) { s.Path = "home/.aws/config" }),
	}
	eachProvider(t, func(t *testing.T, h *harness) {
		h.grant()
		for name, in := range cases {
			_, _, err := h.gate.Send(context.Background(), "s1", "t", in)
			if r, _ := AsRefusal(err); r == nil || r.Code != CodeSnippetRejected {
				t.Errorf("%s: err = %v, want snippet_rejected", name, err)
			}
		}
		if len(h.provider.calls) != 0 {
			t.Errorf("a rejected snippet set reached the provider")
		}
		if _, _, err := h.gate.Send(context.Background(), "s1", "t", []Snippet{good}); err != nil {
			t.Errorf("a valid snippet was refused: %v", err)
		}
	})
}

// A refusal's text names files and limits, never the code.
func TestGate_NoRefusalCarriesCode(t *testing.T) {
	eachProvider(t, func(t *testing.T, h *harness) {
		marker := "UNIQUE_CODE_MARKER_8841"
		in := []Snippet{{Path: ".env", StartLine: 1, EndLine: 1, Purpose: "p", Content: "x := \"" + marker + "\""}}
		h.grant()
		for _, scrubber := range []*applyerr.Scrubber{h.gate.Scrubber, nil} {
			h.gate.Scrubber = scrubber
			_, _, err := h.gate.Send(context.Background(), "s1", "t", in)
			if err == nil || strings.Contains(err.Error(), marker) {
				t.Errorf("err = %v; must exist and not contain code", err)
			}
		}
		for _, r := range h.saved {
			b, _ := json.Marshal(r)
			if strings.Contains(string(b), marker) {
				t.Error("a refused run's log entry contains the code")
			}
		}
	})
}

func TestGate_ZeroValueRefusesEverything(t *testing.T) {
	var g Gate
	_, _, err := g.Send(context.Background(), "s", "t", []Snippet{{Path: "a.go", StartLine: 1, EndLine: 1, Purpose: "p", Content: "x"}})
	if r, _ := AsRefusal(err); r == nil || r.Code != CodeConsentRequired {
		t.Fatalf("err = %v, want a refusal from the zero-value gate", err)
	}
}
