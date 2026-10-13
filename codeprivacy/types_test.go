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
