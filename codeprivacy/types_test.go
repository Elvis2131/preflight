package codeprivacy

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestConsent_ZeroValueAllowsNothing(t *testing.T) {
	d := Disclosure{Version: "v1", Provider: ProviderNVIDIA, Destination: "https://integrate.api.nvidia.com/v1"}
	if (Consent{}).Allows(d) {
		t.Fatal("zero-value consent allowed a send; code analysis must be off by default")
	}
	if (Consent{}).Allows(Disclosure{}) {
		t.Fatal("zero-value consent allowed a send against a zero-value disclosure")
	}
}

func TestConsent_DoesNotCarryOver(t *testing.T) {
	d := Disclosure{Version: "v1", Provider: ProviderNVIDIA, Destination: "https://integrate.api.nvidia.com/v1"}
	ok := Consent{SessionID: "s", Granted: true, Provider: d.Provider, Destination: d.Destination, DisclosureVersion: d.Version}
	if !ok.Allows(d) {
		t.Fatal("matching granted consent was refused")
	}
	for name, c := range map[string]Consent{
		"withdrawn":        {Granted: false, Provider: d.Provider, Destination: d.Destination, DisclosureVersion: d.Version},
		"other provider":   {Granted: true, Provider: ProviderLocal, Destination: d.Destination, DisclosureVersion: d.Version},
		"other endpoint":   {Granted: true, Provider: d.Provider, Destination: "https://example.invalid/v1", DisclosureVersion: d.Version},
		"older disclosure": {Granted: true, Provider: d.Provider, Destination: d.Destination, DisclosureVersion: "v0"},
	} {
		if c.Allows(d) {
			t.Errorf("%s: consent allowed a send it does not cover", name)
		}
	}
}

func TestJSONFieldNames(t *testing.T) {
	now := time.Date(2026, 10, 14, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		v    any
		keys []string
	}{
		{Disclosure{Version: "v1", Provider: ProviderNVIDIA, Destination: "d", LeavesMachine: true, WillSend: []string{"a"}, NeverSent: []string{"b"}},
			[]string{`"version"`, `"provider"`, `"destination"`, `"leavesMachine"`, `"willSend"`, `"neverSent"`}},
		{Consent{SessionID: "s", Granted: true, Provider: ProviderLocal, Destination: "d", DisclosureVersion: "v1", DecidedAt: &now},
			[]string{`"sessionId"`, `"granted"`, `"provider"`, `"destination"`, `"disclosureVersion"`, `"decidedAt"`}},
		{SentRun{RunID: "r", SessionID: "s", Provider: ProviderNVIDIA, Destination: "d", StartedAt: now,
			Snippets: []SentSnippet{{Seq: 1, Path: "p", StartLine: 1, EndLine: 2, Purpose: "h", Content: "c", Redactions: map[string]int{"password": 1}}},
			Error:    &SendError{Code: CodeScrubberFailed, Detail: "x"}},
			[]string{`"runId"`, `"sessionId"`, `"provider"`, `"destination"`, `"startedAt"`, `"snippets"`, `"seq"`, `"path"`,
				`"startLine"`, `"endLine"`, `"purpose"`, `"content"`, `"redactions"`, `"error"`, `"code"`, `"detail"`}},
	} {
		b, _ := json.Marshal(tc.v)
		for _, k := range tc.keys {
			if !strings.Contains(string(b), k) {
				t.Errorf("%T JSON %s lacks %s", tc.v, b, k)
			}
		}
	}
}

// A refused run still serialises an empty snippets array, not null, so the log view
// can show "nothing was sent" without special-casing.
func TestSentRun_RefusedRunHasEmptySnippets(t *testing.T) {
	b, _ := json.Marshal(SentRun{RunID: "r", Snippets: []SentSnippet{}, Error: &SendError{Code: CodeConsentRequired}})
	if !strings.Contains(string(b), `"snippets":[]`) {
		t.Errorf("refused run JSON %s lacks an empty snippets array", b)
	}
}

func TestConsent_StaleAgainstNamesWhatChanged_MostSignificantFirst(t *testing.T) {
	d := Disclosure{Version: "v2", Provider: ProviderNVIDIA, Destination: "https://b.example/v1"}
	for name, tc := range map[string]struct {
		c    Consent
		want string
	}{
		"covers":      {Consent{Granted: true, Provider: ProviderNVIDIA, Destination: "https://b.example/v1", DisclosureVersion: "v2"}, ""},
		"never given": {Consent{}, ""},
		"withdrawn":   {Consent{Granted: false, Provider: ProviderLocal, Destination: "x", DisclosureVersion: "v0"}, ""},
		"wording":     {Consent{Granted: true, Provider: ProviderNVIDIA, Destination: "https://b.example/v1", DisclosureVersion: "v1"}, "disclosure"},
		"endpoint":    {Consent{Granted: true, Provider: ProviderNVIDIA, Destination: "https://a.example/v1", DisclosureVersion: "v2"}, "destination"},
		"everything":  {Consent{Granted: true, Provider: ProviderLocal, Destination: "http://127.0.0.1/v1", DisclosureVersion: "v1"}, "provider,destination,disclosure"},
	} {
		got := tc.c.StaleAgainst(d)
		if got == nil || strings.Join(got, ",") != tc.want {
			t.Errorf("%s: StaleAgainst = %#v, want %q", name, got, tc.want)
		}
		if (len(got) == 0 && tc.c.Granted) != tc.c.Allows(d) {
			t.Errorf("%s: StaleAgainst and Allows disagree", name)
		}
	}
}

func TestSentRun_SummaryCarriesCountsNotCode(t *testing.T) {
	r := SentRun{RunID: "r", SessionID: "s", Provider: ProviderNVIDIA, Destination: "d", StartedAt: time.Unix(0, 0).UTC(),
		Snippets: []SentSnippet{
			{Seq: 1, Path: "secret/path.go", Content: "PLANTED_CONTENT", Redactions: map[string]int{"password": 1}},
			{Seq: 2, Path: "b.go", Content: "x", Redactions: map[string]int{"password": 2, "aws_access_key": 1}},
		}}
	s := r.Summary()
	if s.SnippetCount != 2 || s.Redactions["password"] != 3 || s.Redactions["aws_access_key"] != 1 {
		t.Errorf("summary = %+v", s)
	}
	b, _ := json.Marshal(s)
	if strings.Contains(string(b), "PLANTED_CONTENT") || strings.Contains(string(b), "secret/path.go") || strings.Contains(string(b), "snippets\"") {
		t.Errorf("summary JSON carries code or paths: %s", b)
	}
	if empty := (SentRun{RunID: "x"}).Summary(); empty.SnippetCount != 0 || empty.Redactions != nil {
		t.Errorf("empty run summary = %+v", empty)
	}
}
