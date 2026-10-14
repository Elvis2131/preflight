// Package codeanalysis is the AI half of failure-mode analysis for the user's own app code
// (PC-171). The infrastructure's failure modes keep coming from the deterministic engine; this
// package only looks at what a topology cannot show: how the code calls its dependencies.
//
// The rules that make it safe to ship (I3, I5, PC-170):
//
//   - Every finding is a Hypothesis, tagged llm_reasoned, shown as "AI suspected — not yet
//     confirmed". Nothing here can make a hypothesis confirmed except Apply, which accepts only
//     an observed result from a real local test (confirm.go). The model re-reading its own
//     output changes nothing.
//   - A hypothesis must cite files and lines that were really sent (parse.go). A citation
//     outside the sent snippets rejects the finding.
//   - Code reaches a model only through codeprivacy.Gate: consent, snippets only, scrubbing, and
//     the sent-code log all come before the provider (run.go has no other path).
//   - How a hypothesis is checked (which local test would confirm it) is fixed by its pattern
//     in this package, not chosen by the model.
//
// This package has no I/O: files are handed in, the gate does the sending.
package codeanalysis

import (
	"time"

	"preflight/core"
)

// Pattern names one kind of code-level failure mode (the starting list of PC-171).
type Pattern string

const (
	NoTimeout           Pattern = "no_timeout"            // an outbound call with no timeout, or a very long one
	RetryWithoutBackoff Pattern = "retry_without_backoff" // retries with no backoff or jitter: retry-storm risk
	OversizedPool       Pattern = "oversized_pool"        // a connection pool that could exceed the database's limit
	NPlusOne            Pattern = "n_plus_one"            // a query issued once per item of a loop
	NoCircuitBreaker    Pattern = "no_circuit_breaker"    // a critical dependency called with nothing to stop calling it when it fails
	NoGracefulShutdown  Pattern = "no_graceful_shutdown"  // no draining of connections on shutdown
	UnboundedCache      Pattern = "unbounded_cache"       // an in-memory cache or queue with no size bound
)

// AllPatterns is the closed list, in the order they are documented.
var AllPatterns = []Pattern{NoTimeout, RetryWithoutBackoff, OversizedPool, NPlusOne, NoCircuitBreaker, NoGracefulShutdown, UnboundedCache}

// CheckKind is the local test that could confirm a hypothesis: a load-test pattern (PC-175) or
// a fault injection (PC-174).
type CheckKind string

const (
	CheckFaultSlowDependency   CheckKind = "fault:slow_dependency"    // add latency to a dependency
	CheckFaultDependencyDown   CheckKind = "fault:dependency_down"    // cut a dependency off
	CheckFaultRestartUnderLoad CheckKind = "fault:restart_under_load" // stop the app while it serves traffic
	CheckLoadConcurrency       CheckKind = "load_test:concurrency"    // many concurrent clients
	CheckLoadRamp              CheckKind = "load_test:ramp"           // rising request rate
	CheckLoadSoak              CheckKind = "load_test:soak"           // steady load over time
)

// CheckFor returns the local test that would confirm a pattern. It is a fixed table: the model
// does not get to say how its own claim is verified.
func CheckFor(p Pattern) (CheckKind, string, bool) {
	switch p {
	case NoTimeout:
		return CheckFaultSlowDependency, "Make the dependency slow (fault injection) and see whether the app's own requests hang with it.", true
	case RetryWithoutBackoff:
		return CheckFaultDependencyDown, "Cut the dependency off (fault injection) and watch the request rate the app sends to it while it is down.", true
	case OversizedPool:
		return CheckLoadConcurrency, "Run many concurrent clients (load test) and watch how many connections the app opens against the database.", true
	case NPlusOne:
		return CheckLoadRamp, "Ramp the request rate (load test) and watch whether queries per request grow with the size of the data.", true
	case NoCircuitBreaker:
		return CheckFaultDependencyDown, "Cut the dependency off (fault injection) and see whether the app keeps calling it and slows down for everything else.", true
	case NoGracefulShutdown:
		return CheckFaultRestartUnderLoad, "Stop the app while it is serving traffic (fault injection) and count the requests that fail.", true
	case UnboundedCache:
		return CheckLoadSoak, "Run steady load for a while (soak test) and watch the app's memory.", true
	}
	return "", "", false
}

// Status of a hypothesis. It starts, and stays, NotYetConfirmed until a local test result says
// otherwise (Apply).
type Status string

const (
	NotYetConfirmed Status = "not_yet_confirmed"
	Confirmed       Status = "confirmed"
	NotConfirmed    Status = "not_confirmed"
)

// StatusLabel is the wording a UI shows with an unconfirmed hypothesis.
const StatusLabel = "AI suspected — not yet confirmed"

// Citation points into the user's code, inside a snippet that was actually sent.
type Citation struct {
	Path      string `json:"path"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
}

// Hypothesis is one suspected failure mode in the user's code. It is never a verdict.
type Hypothesis struct {
	ID          string     `json:"id"`
	NodeID      string     `json:"nodeId"` // the canvas box whose code this is
	Pattern     Pattern    `json:"pattern"`
	Title       string     `json:"title"`
	Explanation string     `json:"explanation"`
	Citations   []Citation `json:"citations"`
	// CheckKind and CheckDetail say which local test would confirm it (fixed by Pattern).
	CheckKind   CheckKind `json:"checkKind"`
	CheckDetail string    `json:"checkDetail"`
	Status      Status    `json:"status"`
	Label       string    `json:"label"`
	// RunID is the sent-code run (codeprivacy.SentRun) this came from, so a hypothesis can be traced to exactly what was sent.
	RunID      string          `json:"runId"`
	Provenance core.Provenance `json:"provenance"`
	// Result is set once a local test has decided the hypothesis.
	Result *TestResult `json:"result,omitempty"`
}

// Rejection records a finding that was discarded, and why. Nothing is repaired.
type Rejection struct {
	Pattern string `json:"pattern,omitempty"`
	Reason  string `json:"reason"`
}

// TestResult is the outcome of a real local test (PC-174 fault injection, PC-175 load test)
// for one hypothesis. It is the only input that can change a hypothesis' status. It must carry
// observed provenance; Apply refuses anything else.
type TestResult struct {
	HypothesisID string `json:"hypothesisId"`
	// RecordID names the stored record of the test run that produced this result (a fault or load
	// test), so a report can trace the evidence back to it.
	RecordID   string          `json:"recordId,omitempty"`
	Kind       CheckKind       `json:"kind"`
	Outcome    Outcome         `json:"outcome"`
	Detail     string          `json:"detail"`
	At         time.Time       `json:"at"`
	Provenance core.Provenance `json:"provenance"`
}

// Outcome of a local test.
type Outcome string

const (
	OutcomeConfirmed    Outcome = "confirmed"     // the test showed the suspected behaviour
	OutcomeNotConfirmed Outcome = "not_confirmed" // the test ran and did not show it
	OutcomeInconclusive Outcome = "inconclusive"  // the test could not decide; the hypothesis is unchanged
)
