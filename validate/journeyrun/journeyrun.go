// Package journeyrun sends a real request, or messages, into a journey on the local environment,
// follows them hop by hop and names the part that is the cause when they do not get through
// (PC-172). It runs in P3, against the linked code and the local AWS (Floci) that the pipeline
// started.
//
// What "tested" means here, stated plainly so no result claims more than it saw:
//
//   - The test goes into the first part of the journey that can take it (generate.TestEntry): a
//     request to linked code, or messages into a queue, a stream, a topic, an event bus, a bucket or
//     IoT Core. That hop passes or fails on the answer. Hops BEFORE it (a load balancer, DNS) exist
//     only as configuration locally, so the test did not pass through them: those are "can't test
//     locally".
//   - Every hop after it passes only on evidence (evidence.go): a call that the code of a part made,
//     a sign that a function ran, or a queue, table or stream that holds more than before. A part
//     that got the test and passed nothing on in time has failed. Where nothing can show a hop, it
//     is "can't test locally", and the test goes on behind it.
//   - A connection that the code of the design does not have (a subscription, a notification, a rule)
//     is "can't test locally" too, and nothing behind it is missed.
//   - A hop that only exists as configuration (a service the local lab does not run, per the
//     coverage registry, PC-178) is "can't test locally", with that reason. It is never passed or failed.
//   - After the first hop that failed, the rest was not reached. They count as failed and say so.
//
// Everything that needs the running environment is asked through interfaces: Prober and Sender send, Counter
// counts, and traffic.Evidence knows what the linked code did.
//
// Every result is observed at validation rung 2 (an emulated control plane) and typed functional (I5).
// The millisecond figures are how long things took on this machine, labelled so; they are not
// performance evidence about the design and are never put in a performance field.
package journeyrun

import (
	"context"
	"time"

	"preflight/core"
	"preflight/providers"
	"preflight/validate/traffic"
)

// MeasuredLabel is the wording a UI shows next to every timing.
const MeasuredLabel = "measured on your machine"

// Status of one hop.
type Status string

const (
	Passed          Status = "passed"
	Failed          Status = "failed"
	CantTestLocally Status = "cant_test_locally"
)

// Journey is the declared path to run. Path elements may name parallel members joined by "|".
type Journey struct {
	ID   string   `json:"id"`
	Path []string `json:"path"`
}

// Request is what a test sends: an HTTP request to the journey's first app, or messages to the first part that takes them
// (generate.TestEntry says which it is).
type Request struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Body   string `json:"body,omitempty"`
	// Port is where the app listens. 0 means the first port that its image EXPOSEs, or 8080.
	Port int `json:"port"`
	// Messages are sent one after the other, in place of the request. "{{now_ms}}" and "{{uuid}}" in one of them and in Body stand for
	// the time in milliseconds and for a new ID.
	Messages []string `json:"messages,omitempty"`
	// Topic is where a message goes inside the part that takes it: the MQTT topic, the key of the object, or the detail-type of the
	// event. Source is the source of an event.
	Topic  string `json:"topic,omitempty"`
	Source string `json:"source,omitempty"`
}

// Target is something whose effect can be observed in Floci.
type Target struct {
	Type       string // resource type, e.g. aws_sqs_queue
	Identifier string // the queue URL, or the name of the table or stream
}

// Prober sends the request inside the apps' network.
type Prober interface {
	Do(ctx context.Context, container string, port int, method, path, body string) Answer
}

// Sender sends what no container can be asked: a call to a function, or messages into a part of the local AWS.
type Sender interface {
	Send(ctx context.Context, node string, r Request) Answer
}

// Answer is what came back for what a test sent.
type Answer struct {
	Status int // the HTTP status, or 0 when there is none: no answer, or a function that ran and gave none
	Ms     int64
	// NoAnswer is why there was no answer.
	NoAnswer string
	// Said is what an answer that is an error says, in a few words.
	Said string
	// Broke is true when the code of a function failed, and Log is what it said about that.
	Broke bool
	Log   []string
	// Wrong is what is wrong with the answer of a function, in words that go on after its name.
	Wrong string
	// Taken is how many messages were taken, and Refusal what was said about the first one that was not.
	Taken   int
	Refusal string
	// Busy is true when a refusal is about the service and not about the message, as when it throttles.
	Busy bool
	// Left is when the request left, for a prober that needs time of its own before that. The zero time says that nobody knows.
	Left time.Time
}

// Counter reads how many things a queue or table holds, or how many records a stream got since it was first asked.
type Counter interface {
	Count(ctx context.Context, t Target) (int, error)
}

// Input is everything a run needs; the pipeline fills it from the running environment.
type Input struct {
	Journey Journey
	Request Request
	// Entry is the part that the test is sent into, and Message says that it takes messages. "" is the first running app on the path, or
	// none at all when NoEntry says why nothing can be sent.
	Entry   string
	Message bool
	NoEntry string
	// Apps maps a canvas node ID to the container running its app.
	Apps map[string]string
	// Functions maps the node of linked code that runs as a function to the nodes that start it.
	Functions map[string][]string
	// Wired maps a node that passes messages on by itself (a topic, a bus, IoT Core) to the nodes that it really passes them on to here.
	Wired map[string][]string
	// Arrows maps each node of the drawing to those that an arrow leads to from it. Nil says that nobody knows them, and then each step of
	// the path counts as drawn.
	Arrows map[string][]string
	// Labels maps node IDs to the names shown to the user.
	Labels map[string]string
	// Types maps node IDs to their resource type (aws_sqs_queue, ...), where the node has one.
	Types map[string]string
	// Targets are the nodes whose effects can be observed.
	Targets  map[string]Target
	Coverage func(resourceType string) providers.LocalCoverage
	Prober   Prober
	Sender   Sender
	Counter  Counter
	// Evidence is what the running environment knows of its own traffic. Without it, only counts say what happened.
	Evidence traffic.Evidence
	// Past is shared by all tests of one environment.
	Past *Past
	// Settle is how long to wait for what an app in a container does, SettleLong for a function or for a program that polls, whose first
	// start can take long, and Limit for the whole test. Poll is how often to look.
	Settle, SettleLong, Limit, Poll time.Duration
}

// Hop is one transition of the journey and what the live run made of it.
type Hop struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Status Status `json:"status"`
	// Reason is always set: what was seen, why it failed, or why it cannot be tested here.
	Reason string `json:"reason"`
	// MeasuredMs is how long it took on this machine, when it was timed.
	MeasuredMs *int64 `json:"measuredMs,omitempty"`
	// NotReached is true for a hop that the test did not get to, because a hop before it failed.
	NotReached bool `json:"notReached,omitempty"`
}

// Entry is what was sent itself: where it went in and how that part answered. It is reported
// apart from the hops because it goes straight to that part, whatever stands in front of it on the
// path.
type Entry struct {
	NodeID     string `json:"nodeId"`
	Status     Status `json:"status"` // passed (answered below 400, or took the messages) or failed
	Reason     string `json:"reason"`
	MeasuredMs *int64 `json:"measuredMs,omitempty"`
}

// Result is one journey's live run.
type Result struct {
	JourneyID   string `json:"journeyId"`
	Entry       *Entry `json:"entry,omitempty"`
	Hops        []Hop  `json:"hops"`
	RequestSent bool   `json:"requestSent"`
	// Outcome is how it ended, and Says the same in one sentence. Culprit is the part that is the cause when it was stopped.
	Outcome     traffic.Outcome  `json:"outcome,omitempty"`
	Says        string           `json:"says,omitempty"`
	Culprit     *traffic.Problem `json:"culprit,omitempty"`
	TimingLabel string           `json:"timingLabel"`
	StartedAt   time.Time        `json:"startedAt"`
	Provenance  core.Provenance  `json:"provenance"`
}
