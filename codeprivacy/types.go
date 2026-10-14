// Package codeprivacy holds the safeguards that must stand between a user's code and
// any AI service (PC-170), before PC-171's code analysis sends anything: per-session
// opt-in consent, the disclosure shown before that consent, and the per-run log of
// exactly which snippets went out. Code analysis is off unless a Consent says
// otherwise; the zero value of every type here means "nothing may be sent".
//
// "Project" in PC-170 is a Preflight session: consent is recorded per session ID.
package codeprivacy

import "time"

// ProviderKind is where snippets would go. The remote provider is never hard-wired:
// the same interface runs against NVIDIA (ADR-005) or a locally hosted model.
type ProviderKind string

const (
	ProviderNVIDIA ProviderKind = "nvidia" // NVIDIA's hosted API (ADR-005); code leaves the machine
	ProviderLocal  ProviderKind = "local"  // a locally hosted model; code does not leave the machine
	ProviderCustom ProviderKind = "custom" // another remote OpenAI-compatible endpoint the person named (settings); code leaves the machine
)

// Disclosure is what the UI shows, verbatim, before the user agrees. The backend
// builds it from the configured provider so the UI never states a destination the
// config does not match.
type Disclosure struct {
	// Version identifies this wording. A Consent records the version it was given
	// against, so a changed disclosure can require consent again.
	Version       string       `json:"version"`
	Provider      ProviderKind `json:"provider"`
	Destination   string       `json:"destination"` // e.g. "https://integrate.api.nvidia.com/v1"
	LeavesMachine bool         `json:"leavesMachine"`
	WillSend      []string     `json:"willSend"`  // plain-language list: "Code snippets relevant to one hypothesis, ..."
	NeverSent     []string     `json:"neverSent"` // "The whole repository", "Credentials, tokens, keys (redacted before sending)", ...
}

// Consent is one session's opt-in decision. The zero value is "not granted".
type Consent struct {
	SessionID         string       `json:"sessionId"`
	Granted           bool         `json:"granted"`
	Provider          ProviderKind `json:"provider,omitempty"`
	Destination       string       `json:"destination,omitempty"`
	DisclosureVersion string       `json:"disclosureVersion,omitempty"`
	// DecidedAt is when the user last granted or withdrew consent; nil if never asked.
	DecidedAt *time.Time `json:"decidedAt,omitempty"`
}

// Allows reports whether this consent covers sending to d. Consent given for one
// provider, destination or disclosure wording does not carry over to another.
func (c Consent) Allows(d Disclosure) bool {
	return c.Granted &&
		c.Provider == d.Provider &&
		c.Destination == d.Destination &&
		c.DisclosureVersion == d.Version
}

// Reasons a granted consent no longer covers the current disclosure, most significant first.
// They name WHAT changed, never the new value: the new destination is only ever stated by the
// Disclosure itself.
const (
	StaleProvider    = "provider"
	StaleDestination = "destination"
	StaleDisclosure  = "disclosure" // the wording (Version) changed
)

// StaleAgainst lists why this consent does not cover d. It is empty when the consent covers d,
// and also when nothing was granted: a withdrawn or never-given consent is not stale, it is off.
// Never nil.
func (c Consent) StaleAgainst(d Disclosure) []string {
	out := []string{}
	if !c.Granted {
		return out
	}
	if c.Provider != d.Provider {
		out = append(out, StaleProvider)
	}
	if c.Destination != d.Destination {
		out = append(out, StaleDestination)
	}
	if c.DisclosureVersion != d.Version {
		out = append(out, StaleDisclosure)
	}
	return out
}

// Codes a refused or failed send can carry. Every one of them means nothing was sent.
const (
	CodeConsentRequired = "consent_required" // no consent, or consent for a different provider/destination/disclosure
	CodeScrubberFailed  = "scrubber_failed"  // secret scrubbing could not run; fail closed
	CodeProviderFailed  = "provider_failed"  // the provider rejected or did not answer the request
)

// CodeDisclosureChanged is a refused grant: the user agreed to a disclosure version that is no
// longer the one in force, so they must read the current one and agree again. Withdrawing is
// never refused for this.
const CodeDisclosureChanged = "disclosure_changed"

// SentSnippet is one snippet exactly as it went out: after scrubbing, never before.
// It is the only place Preflight stores user code (PC-170).
type SentSnippet struct {
	Seq       int    `json:"seq"`
	Path      string `json:"path"`      // repo-relative file path
	StartLine int    `json:"startLine"` // 1-based, inclusive
	EndLine   int    `json:"endLine"`   // 1-based, inclusive
	// Purpose is the hypothesis this snippet was sent for, e.g. "HTTP client timeout setup".
	Purpose string `json:"purpose"`
	// Content is the scrubbed text that was sent. Redactions appear as "[redacted]".
	Content string `json:"content"`
	// Redactions counts what the scrubber removed, by kind ("aws_access_key",
	// "password", "bearer_token", ...). Values are never recorded.
	Redactions map[string]int `json:"redactions,omitempty"`
}

// SendError is why a run sent nothing, or stopped partway. Detail never carries code.
type SendError struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// SentRun is the per-run sent-code log the user can view. A run refused before
// anything went out still has an entry, with no snippets and an Error, so the user
// can see that nothing was sent and why.
type SentRun struct {
	RunID       string        `json:"runId"`
	SessionID   string        `json:"sessionId"`
	Provider    ProviderKind  `json:"provider"`
	Destination string        `json:"destination"`
	StartedAt   time.Time     `json:"startedAt"`
	Snippets    []SentSnippet `json:"snippets"`
	Error       *SendError    `json:"error,omitempty"`
}

// SentRunSummary is one row of the sent-code log list. It carries no code: the snippets are
// read one run at a time (GET .../code-privacy/runs/{runId}).
type SentRunSummary struct {
	RunID        string       `json:"runId"`
	SessionID    string       `json:"sessionId"`
	Provider     ProviderKind `json:"provider"`
	Destination  string       `json:"destination"`
	StartedAt    time.Time    `json:"startedAt"`
	SnippetCount int          `json:"snippetCount"`
	// Redactions totals, by kind, what the scrubber removed across the run's snippets.
	Redactions map[string]int `json:"redactions,omitempty"`
	Error      *SendError     `json:"error,omitempty"`
}

// Summary drops the snippets' paths and content and keeps the counts.
func (r SentRun) Summary() SentRunSummary {
	s := SentRunSummary{RunID: r.RunID, SessionID: r.SessionID, Provider: r.Provider, Destination: r.Destination,
		StartedAt: r.StartedAt, SnippetCount: len(r.Snippets), Error: r.Error}
	for _, sn := range r.Snippets {
		for k, n := range sn.Redactions {
			if s.Redactions == nil {
				s.Redactions = map[string]int{}
			}
			s.Redactions[k] += n
		}
	}
	return s
}
