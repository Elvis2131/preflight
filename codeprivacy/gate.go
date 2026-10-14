package codeprivacy

// The gate (PC-170): the only way a snippet of the user's code reaches an AI provider.
// Everything that must hold before code leaves is checked here, in this order, and the
// first failure stops the run with nothing sent:
//
//  1. consent: the session has opted in, for THIS provider, destination and disclosure;
//  2. snippets only: a bounded number of short, repo-relative snippets, none from a file
//     that normally holds secrets;
//  3. scrubbing: every snippet is scrubbed, and if scrubbing cannot be shown to have worked
//     the run stops;
//  4. the log: the scrubbed snippets are recorded as a SentRun BEFORE they are sent, so
//     what the user can read is never less than what went out, and a log that cannot be
//     written stops the run too;
//  5. only then does the provider see anything.
//
// The gate is provider-agnostic (ProviderKind: NVIDIA or a locally hosted model) and has no
// network code of its own; the adapters live in codeprivacy/provider, which only the reason
// worker (P2) imports, so P1 never gains a path to a provider (ADR-003).
//
// Nothing here writes user code anywhere but the SentRun it is handed to save, and no error
// or log line it produces contains code.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"preflight/applyerr"
)

// More refusal codes, alongside those in types.go. Every one means nothing was sent.
const (
	CodeSnippetRejected = "snippet_rejected" // a snippet is too large, too many, or from a file that holds secrets
	CodeLogFailed       = "log_failed"       // the sent-code log could not be written, so nothing was sent
)

// Snippet is one candidate piece of the user's code, selected for one question. Content is
// raw: the gate scrubs it.
type Snippet struct {
	Path      string // repo-relative, forward slashes
	StartLine int
	EndLine   int
	Purpose   string // the hypothesis this snippet is sent for
	Content   string
}

// Limits keep a run to snippets, never a repository (NFR-16's minimised context).
type Limits struct {
	MaxSnippets        int
	MaxLinesPerSnippet int
	MaxBytesPerSnippet int
	MaxTotalBytes      int
}

// DefaultLimits is what the product uses: at most 20 snippets of at most 120 lines and 8 KiB
// each, 64 KiB in all.
func DefaultLimits() Limits {
	return Limits{MaxSnippets: 20, MaxLinesPerSnippet: 120, MaxBytesPerSnippet: 8 << 10, MaxTotalBytes: 64 << 10}
}

// ProviderRequest is all a provider ever receives: scrubbed snippets and the task. The raw
// content is not reachable from here.
type ProviderRequest struct {
	RunID    string
	Task     string
	Snippets []SentSnippet
}

// Provider sends a ProviderRequest to a model and returns its answer text. The same gate
// and the same tests run against every Provider, so swapping NVIDIA for a local model is a
// configuration change.
type Provider interface {
	Kind() ProviderKind
	// Destination is where the request goes, as shown to the user in the Disclosure.
	Destination() string
	Complete(ctx context.Context, req ProviderRequest) (string, error)
}

// RefusedError is returned when the gate stopped a run. Nothing was sent (except for
// CodeProviderFailed, where the request may have reached the provider).
type RefusedError struct {
	Code   string
	Detail string
}

func (e *RefusedError) Error() string { return e.Code + ": " + e.Detail }

// Gate sends snippets to Provider only when every safeguard holds. Its zero value refuses
// everything: it has no provider, no consent source, no log and no scrubber.
type Gate struct {
	Provider   Provider
	Disclosure Disclosure
	// Consent returns the session's recorded consent; an error is treated as "not granted".
	Consent func(ctx context.Context, sessionID string) (Consent, error)
	// SaveRun records (or updates, by RunID) a SentRun. It is the only place user code is stored.
	SaveRun  func(ctx context.Context, run SentRun) error
	Scrubber *applyerr.Scrubber
	Limits   Limits
	Now      func() time.Time
	NewRunID func() string
}

func (g *Gate) defaults() {
	if g.Limits == (Limits{}) {
		g.Limits = DefaultLimits()
	}
	if g.Now == nil {
		g.Now = time.Now
	}
	if g.NewRunID == nil {
		g.NewRunID = func() string {
			b := make([]byte, 8)
			_, _ = rand.Read(b)
			return "run-" + hex.EncodeToString(b)
		}
	}
}

// Send runs the safeguards and, if all hold, asks the provider. It returns the SentRun that
// was recorded (also on refusal: a refused run is logged with no snippets and its reason) and
// the provider's answer. A non-nil error is a *RefusedError.
func (g *Gate) Send(ctx context.Context, sessionID, task string, in []Snippet) (SentRun, string, error) {
	g.defaults()
	run := SentRun{RunID: g.NewRunID(), SessionID: sessionID, StartedAt: g.Now().UTC(), Snippets: []SentSnippet{}}
	if g.Provider != nil {
		run.Provider, run.Destination = g.Provider.Kind(), g.Provider.Destination()
	}
	// refuse records why nothing was sent. If even that cannot be recorded the run is still
	// refused; the caller gets the original reason.
	refuse := func(code, detail string) (SentRun, string, error) {
		run.Snippets = []SentSnippet{}
		run.Error = &SendError{Code: code, Detail: detail}
		if g.SaveRun != nil {
			_ = g.SaveRun(ctx, run)
		}
		return run, "", &RefusedError{Code: code, Detail: detail}
	}

	// 1. Consent.
	if g.Provider == nil || g.Consent == nil {
		return refuse(CodeConsentRequired, "no provider or consent source is configured")
	}
	c, err := g.Consent(ctx, sessionID)
	if err != nil {
		return refuse(CodeConsentRequired, "consent could not be read, so it is treated as not given")
	}
	if !c.Allows(g.Disclosure) {
		return refuse(CodeConsentRequired, "code analysis is off for this project, or consent was given for a different provider, destination or disclosure")
	}

	// 2. Snippets only.
	if d := g.checkSnippets(in); d != "" {
		return refuse(CodeSnippetRejected, d)
	}

	// 3. Scrub every snippet before any is used. One failure stops the whole run.
	sent := make([]SentSnippet, 0, len(in))
	for i, s := range in {
		clean, counts, err := Scrub(g.Scrubber, s.Content)
		if err != nil {
			return refuse(CodeScrubberFailed, fmt.Sprintf("secret scrubbing could not be completed for snippet %d (%s)", i+1, s.Path))
		}
		sent = append(sent, SentSnippet{Seq: i + 1, Path: s.Path, StartLine: s.StartLine, EndLine: s.EndLine, Purpose: s.Purpose, Content: clean, Redactions: counts})
	}

	// 4. The log, before the send.
	run.Snippets = sent
	if g.SaveRun == nil {
		return refuse(CodeLogFailed, "there is nowhere to record what would be sent")
	}
	if err := g.SaveRun(ctx, run); err != nil {
		return refuse(CodeLogFailed, "the sent-code log could not be written, so nothing was sent")
	}

	// 5. The provider.
	answer, err := g.Provider.Complete(ctx, ProviderRequest{RunID: run.RunID, Task: task, Snippets: sent})
	if err != nil {
		run.Error = &SendError{Code: CodeProviderFailed, Detail: "the provider did not return an answer"}
		_ = g.SaveRun(ctx, run)
		return run, "", &RefusedError{Code: CodeProviderFailed, Detail: run.Error.Detail}
	}
	return run, answer, nil
}

// checkSnippets returns why the set may not be sent, or "". It never repeats code.
func (g *Gate) checkSnippets(in []Snippet) string {
	l := g.Limits
	if len(in) == 0 {
		return "no snippets were given"
	}
	if len(in) > l.MaxSnippets {
		return fmt.Sprintf("%d snippets exceeds the limit of %d; send only what a question needs", len(in), l.MaxSnippets)
	}
	total := 0
	for i, s := range in {
		if reason := badPath(s.Path); reason != "" {
			return fmt.Sprintf("snippet %d: %s", i+1, reason)
		}
		if s.StartLine < 1 || s.EndLine < s.StartLine {
			return fmt.Sprintf("snippet %d (%s): line range %d-%d is not valid", i+1, s.Path, s.StartLine, s.EndLine)
		}
		if lines := s.EndLine - s.StartLine + 1; lines > l.MaxLinesPerSnippet {
			return fmt.Sprintf("snippet %d (%s) spans %d lines, over the limit of %d", i+1, s.Path, lines, l.MaxLinesPerSnippet)
		}
		if strings.Count(s.Content, "\n")+1 > l.MaxLinesPerSnippet {
			return fmt.Sprintf("snippet %d (%s) has more than %d lines of content", i+1, s.Path, l.MaxLinesPerSnippet)
		}
		if len(s.Content) > l.MaxBytesPerSnippet {
			return fmt.Sprintf("snippet %d (%s) is %d bytes, over the limit of %d", i+1, s.Path, len(s.Content), l.MaxBytesPerSnippet)
		}
		if strings.TrimSpace(s.Purpose) == "" {
			return fmt.Sprintf("snippet %d (%s) has no purpose; every snippet is sent for one stated question", i+1, s.Path)
		}
		total += len(s.Content)
	}
	if total > l.MaxTotalBytes {
		return fmt.Sprintf("snippets total %d bytes, over the limit of %d", total, l.MaxTotalBytes)
	}
	return ""
}

// sensitiveNames are file base names (and prefixes/suffixes below) that normally hold
// secrets. A snippet from one is refused outright, whatever its content looks like.
var sensitiveNames = map[string]bool{
	".env": true, ".npmrc": true, ".netrc": true, ".pypirc": true, "credentials": true,
	"id_rsa": true, "id_dsa": true, "id_ecdsa": true, "id_ed25519": true, "kubeconfig": true, ".htpasswd": true,
	"terraform.tfstate": true, "secrets.yaml": true, "secrets.yml": true, "secrets.json": true,
}

var sensitiveSuffixes = []string{".pem", ".key", ".p12", ".pfx", ".jks", ".keystore", ".tfstate", ".tfstate.backup", ".tfvars", ".kdbx"}

// badPath reports why a snippet's path may not be used, or "".
func badPath(p string) string {
	if p == "" {
		return "has no path"
	}
	if strings.Contains(p, "\\") || strings.HasPrefix(p, "/") || (len(p) > 1 && p[1] == ':') {
		return "path must be repo-relative with forward slashes"
	}
	clean := path.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains("/"+clean+"/", "/../") {
		return "path leaves the repository"
	}
	for _, seg := range strings.Split(clean, "/") {
		if seg == ".git" || seg == ".ssh" || seg == ".aws" || seg == ".gnupg" {
			return "files under " + seg + " are never sent"
		}
	}
	base := strings.ToLower(path.Base(clean))
	if sensitiveNames[base] || strings.HasPrefix(base, ".env.") || strings.HasPrefix(base, "secrets.") {
		return "files that normally hold secrets are never sent"
	}
	for _, suf := range sensitiveSuffixes {
		if strings.HasSuffix(base, suf) {
			return "files that normally hold secrets are never sent"
		}
	}
	return ""
}

// ErrNotRefusal is returned by AsRefusal for an error that is not a gate refusal.
var ErrNotRefusal = errors.New("codeprivacy: not a gate refusal")

// AsRefusal returns the *RefusedError inside err.
func AsRefusal(err error) (*RefusedError, error) {
	var r *RefusedError
	if errors.As(err, &r) {
		return r, nil
	}
	return nil, ErrNotRefusal
}

// SensitivePath reports why a file path may never be sent ("" if it may). Callers that choose
// snippets use it so they never even read such a file into a candidate.
func SensitivePath(p string) string { return badPath(p) }
