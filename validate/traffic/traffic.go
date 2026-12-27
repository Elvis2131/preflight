// Package traffic is what a running local environment shows of its own traffic: who called what, whether it worked, and which part is
// the cause when it did not. It runs in P3 (ADR-007 section 6).
//
// Three things are watched, and nothing else is claimed:
//
//   - The calls that linked code makes to the local AWS. The code of each part gets an address of its own for it (Recorder), so who made
//     a call is known and never guessed.
//   - What the code writes to its log, and whether its program still runs (Watch).
//   - The messages and requests that a test sends (validate/journeyrun).
//
// A part of which none of this is seen is said to be unseen. Everything here is observed at rung 2 and functional (I5): the milliseconds
// are of this computer and say nothing about the design.
//
// The bodies of calls and messages are read to find out what a call is about and are not kept. An error text is scrubbed before it is kept.
package traffic

import (
	"context"
	"time"
)

// Call is one call from the code of a part to the local AWS.
type Call struct {
	At time.Time `json:"at"` // when it was made
	// From is the canvas node whose code made it. To is the canvas node it is about, or "" when it is about none that is known: then
	// Resource says what the call named.
	From      string `json:"from"`
	To        string `json:"to,omitempty"`
	Service   string `json:"service"`   // as the call names it: dynamodb, sqs, kinesis, ...
	Operation string `json:"operation"` // PutItem, SendMessage, ...
	Resource  string `json:"resource,omitempty"`
	// Reads is true when data comes back with the answer (GetItem, ReceiveMessage), and false when the call brings data.
	Reads bool `json:"reads,omitempty"`
	// Items is how many messages, records or items it carried. A poll that found nothing carries 0 and is not traffic.
	Items int `json:"items"`
	// Unread is true when data came back in a form that is not read here, such as CBOR. Items is 0 then and says nothing.
	Unread bool `json:"unread,omitempty"`
	// Stray is true for a call to an address that is given to no part, so whose it is nobody knows. From is empty then.
	Stray bool `json:"stray,omitempty"`
	// Status is the HTTP status, or 0 when there was no answer.
	Status int `json:"status"`
	// ErrorType and ErrorText are what the local AWS said when it did not do what was asked.
	ErrorType string `json:"errorType,omitempty"`
	ErrorText string `json:"errorText,omitempty"`
	// Gone is true when the code did not wait for the answer. Then there is none, and nobody knows whether one would have come.
	Gone bool  `json:"gone,omitempty"`
	Ms   int64 `json:"ms"`
}

// over is when the call ended.
func (c Call) over() time.Time { return c.At.Add(time.Duration(c.Ms) * time.Millisecond) }

// Failed reports whether the call did not do what was asked. Some refusals are part of how a program works (Expected).
func (c Call) Failed() bool { return (c.Status == 0 || c.Status >= 400) && !c.Expected() }

// Stop is how the program of a part ended.
type Stop struct {
	ExitCode int       `json:"exitCode"`
	At       time.Time `json:"at"`
}

// Evidence is what a test asks of the running environment. Times are those of this computer.
type Evidence interface {
	// Covers reports whether all calls that the code of node makes are recorded, so that one which is missing was not made.
	Covers(node string) bool
	// CallsSince are the calls made at or after t, the oldest first, and of those made before it the ones that brought something back
	// since: a program asks a queue for messages and waits, so its question is often older than the message that answers it.
	CallsSince(t time.Time) []Call
	// LogSince is what the code of node wrote at or after t, the oldest first, scrubbed, at most the last 200 lines. A node without a
	// log has none.
	LogSince(ctx context.Context, node string, t time.Time) ([]string, error)
	// Starts is the last line of each start of the function of node since t, the oldest start first. Each has a container of its own: the
	// local AWS makes a new one when the one before has ended or is busy. A node that is no function has none.
	Starts(ctx context.Context, node string, t time.Time) ([]string, error)
	// Stopped tells how the program of node ended, or nil when it runs or has no program that runs all the time.
	Stopped(ctx context.Context, node string) *Stop
	// Show puts the state of a test on the feed.
	Show(t TestState)
}

// ---- the feed -------------------------------------------------------------------------
//
// GET /v1/local/sessions/{id}/traffic?after=N&waitMs=M answers a Feed, waiting for news. P1 passes each frame on as it is.

// FrameEvery is the shortest time between two frames. Calls in between are counted together.
const FrameEvery = 250 * time.Millisecond

// Feed is the answer to one question for news.
type Feed struct {
	Frames []Frame `json:"frames"`
	Next   int64   `json:"next"` // what to ask for as after= next time
	Gone   bool    `json:"gone,omitempty"`
}

// Frame is what happened since the frame before it. One with Reset stands alone: whoever reads it forgets what was there before, and
// Arrows and Parts are complete. It comes first, after a new environment, and to a reader who has fallen behind.
type Frame struct {
	Seq   int64     `json:"seq"`
	At    time.Time `json:"at"`
	Reset bool      `json:"reset,omitempty"`
	// Ready is true while there is an environment to send a test to.
	Ready bool `json:"ready"`
	// Moves are what went over an arrow in this frame, for the animation.
	Moves []Move `json:"moves,omitempty"`
	// Arrows and Parts are the new state of those that changed.
	Arrows []ArrowState `json:"arrows,omitempty"`
	Parts  []PartState  `json:"parts,omitempty"`
	// Test is the newest test, whenever it changed.
	Test *TestState `json:"test,omitempty"`
	// Unseen are the parts whose calls cannot be seen here, with the reason. Only with Reset.
	Unseen []Unseen `json:"unseen,omitempty"`
}

// Move is what went over one arrow of the drawing. From and To are its ends as it is drawn, whoever made the call. The arrow to a function
// that goes on without a pause moves again now and then, and the calls of its ArrowState do not grow then.
type Move struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Calls  int    `json:"calls"`
	Failed int    `json:"failed,omitempty"`
	Items  int    `json:"items,omitempty"`
}

// ArrowState is all that went over one arrow since the environment is there. Failing is about the newest call that was good or bad: one
// that an app gave up is neither.
type ArrowState struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Calls   int    `json:"calls"`
	Failed  int    `json:"failed,omitempty"`
	Items   int    `json:"items,omitempty"`
	Failing bool   `json:"failing,omitempty"`
	Last    string `json:"last,omitempty"` // the newest call in words: "PutItem", or "PutItem: ValidationException"
}

// PartState is what is known about one part. Problem is nil when nothing is wrong with it, also when there was something before.
type PartState struct {
	NodeID string `json:"nodeId"`
	// Requests are those that came to an app over its link on this computer, and Failed the ones it answered with 5xx or not at all.
	Requests int `json:"requests,omitempty"`
	Failed   int `json:"failed,omitempty"`
	// Elsewhere are calls of its code to something that has no arrow from or to this part: what the call named, at most five.
	Elsewhere []string `json:"elsewhere,omitempty"`
	Problem   *Problem `json:"problem,omitempty"`
}

// Unseen is a part whose calls cannot be seen, with the reason in one sentence.
type Unseen struct {
	NodeID string `json:"nodeId"`
	Reason string `json:"reason"`
}

// StepState is where one step of a test stands.
type StepState string

const (
	StepWaiting    StepState = "waiting" // not its turn yet
	StepRunning    StepState = "running"
	StepPassed     StepState = "passed"
	StepFailed     StepState = "failed"
	StepUnseen     StepState = "cant_test_locally" // nothing here can show it; it is neither good nor bad
	StepNotReached StepState = "not_reached"       // the test ended before it
)

// TestStep is one arrow of the path that a test follows.
type TestStep struct {
	From  string    `json:"from"`
	To    string    `json:"to"`
	State StepState `json:"state"`
	// Says is the sentence about the test while it is at this step: a drawing that shows the steps one after the other can be behind.
	Says   string `json:"says,omitempty"`
	Reason string `json:"reason,omitempty"`
	Ms     *int64 `json:"ms,omitempty"`
}

// Outcome is how a test ended.
type Outcome string

const (
	OutcomeRunning Outcome = "running"
	OutcomePassed  Outcome = "passed"  // every step that can be seen here passed, and at least one was seen
	OutcomeStopped Outcome = "stopped" // a step failed; Culprit says at which part
	OutcomeUnclear Outcome = "unclear" // nothing failed, and too little can be seen to say that it works
)

// TestState is a test as it stands. Says is one sentence for the person, always set.
type TestState struct {
	ID        string     `json:"id"` // of this run; the same for all its states
	JourneyID string     `json:"journeyId"`
	StartedAt time.Time  `json:"startedAt"`
	Outcome   Outcome    `json:"outcome"`
	Says      string     `json:"says"`
	Steps     []TestStep `json:"steps"`
	Culprit   *Problem   `json:"culprit,omitempty"`
}
