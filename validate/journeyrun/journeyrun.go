// Package journeyrun sends a real request through a journey on the local environment and reports
// what each hop did (PC-172). It runs in P3, against the app containers and the local AWS (Floci)
// that the pipeline started.
//
// What "tested" means here, stated plainly so no result claims more than it saw:
//
//   - The request is sent to the first app of yours on the journey, from inside the apps' Docker
//     network (a short-lived curl container); no port is published on the host. The hop into that
//     app passes or fails on its answer. Hops BEFORE it (a load balancer, DNS) exist only as
//     configuration locally, so the request did not pass through them: those are "can't test locally".
//   - A hop from your app to a queue or table passes only if its effect was observed: the queue
//     holds more messages, or the table more items, than before the request. No effect within the
//     settle time is a failure. A hop to a service with no way to observe it is "can't test locally".
//   - A hop that only exists as configuration (a service the local lab does not run, per the
//     coverage registry, PC-178) is "can't test locally", with that reason. It is never passed or failed.
//
// Every result is observed at validation rung 2 (an emulated control plane) and typed functional (I5).
// The millisecond figures are how long things took on this machine, labelled so; they are not
// performance evidence about the design and are never put in a performance field.
package journeyrun

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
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
	Identifier string // the queue URL, or the table name
}

// Prober sends the request inside the apps' network.
type Prober interface {
	Do(ctx context.Context, container string, port int, method, path, body string) (status int, ms int64, err error)
}

// Counter reads how many things a queue or table holds.
type Counter interface {
	Count(ctx context.Context, t Target) (int, error)
}

// Input is everything a run needs; the pipeline fills it from the running environment.
type Input struct {
	Journey Journey
	Request Request
	// Apps maps a canvas node ID to the container running its app.
	Apps map[string]string
	// Functions maps the node of linked code that runs as a function to the nodes that start it. A request cannot be sent to one, but
	// what it leaves in a queue or a table can be seen, and it takes the messages off the queues that start it.
	Functions map[string][]string
	// Labels maps node IDs to the names shown to the user.
	Labels map[string]string
	// Types maps node IDs to their resource type (aws_sqs_queue, ...), where the node has one.
	Types map[string]string
	// Targets are the nodes whose effects can be observed.
	Targets  map[string]Target
	Coverage func(resourceType string) providers.LocalCoverage
	Prober   Prober
	Counter  Counter
	// Settle is how long to wait for an effect after the request; Poll how often to look.
	Settle, Poll time.Duration
}

// Hop is one transition of the journey and what the live run made of it.
type Hop struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Status Status `json:"status"`
	// Reason is always set: why it passed, why it failed, or why it cannot be tested here.
	Reason string `json:"reason"`
	// MeasuredMs is how long it took on this machine, when it was timed.
	MeasuredMs *int64 `json:"measuredMs,omitempty"`
	// NotReached is true for a hop that the test did not get to, because a hop before it failed.
	NotReached bool `json:"notReached,omitempty"`
}

// Entry is the real request itself: where it was sent and how that app answered. It is reported
// apart from the hops because the request goes straight to your app, whatever stands in front of
// it on the path.
type Entry struct {
	NodeID     string `json:"nodeId"`
	Status     Status `json:"status"` // passed (answered 2xx/3xx) or failed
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

func split(group string) []string {
	var out []string
	for _, m := range strings.Split(group, core.JourneyParallelSeparator) {
		if m = strings.TrimSpace(m); m != "" {
			out = append(out, m)
		}
	}
	return out
}

func (in Input) name(id string) string {
	if l := in.Labels[id]; l != "" {
		return l
	}
	if id == core.JourneyInternetSentinel {
		return "the internet"
	}
	return id
}

// cantTest explains why a hop to `to` cannot be tested here, from the coverage registry.
func (in Input) cantTest(from, to string) string {
	if starters, ok := in.Functions[to]; ok {
		if slices.Contains(starters, from) {
			return in.name(from) + " starts " + in.name(to) + ", which runs as a function. Preflight does not see it run, only what it leaves in a queue or a table."
		}
		return in.name(to) + " runs as a function, and Preflight does not see it run, only what it leaves in a queue or a table."
	}
	if t := in.Types[to]; t != "" && in.Coverage != nil {
		if cov := in.Coverage(t); !cov.AllowsLiveVerdict() {
			return fmt.Sprintf("%s is configured locally but nothing runs behind it (%s), so there is no traffic to follow into it.", in.name(to), cov)
		}
	}
	if _, ok := in.Apps[to]; ok {
		if _, fromApp := in.Apps[from]; fromApp {
			return "Calls from one of your apps to another are not observed locally."
		}
	}
	return fmt.Sprintf("There is no way to observe %s receiving traffic on the local environment.", in.name(to))
}

// takenBy names a function that takes the messages off a queue or stream, or "".
func (in Input) takenBy(node string) string {
	for _, f := range slices.Sorted(maps.Keys(in.Functions)) {
		if slices.Contains(in.Functions[f], node) {
			return in.name(f)
		}
	}
	return ""
}

// onAFunction reports whether a node of the path runs as a function.
func (in Input) onAFunction(groups [][]string) bool {
	for _, g := range groups {
		for _, n := range g {
			if _, ok := in.Functions[n]; ok {
				return true
			}
		}
	}
	return false
}

// Run executes one journey. It never returns an error: whatever could not be done is a hop that
// says so.
func Run(ctx context.Context, in Input) Result {
	now := time.Now().UTC()
	res := Result{JourneyID: in.Journey.ID, Hops: []Hop{}, TimingLabel: MeasuredLabel, StartedAt: now,
		Provenance: core.NewFunctionalObservation("validate/journeyrun", core.Rung2Emulated)}
	if in.Settle == 0 {
		in.Settle = 3 * time.Second
	}
	if in.Poll == 0 {
		in.Poll = 100 * time.Millisecond
	}

	// The groups of the path, and the first group that contains a running app of the user's.
	var groups [][]string
	for _, g := range in.Journey.Path {
		groups = append(groups, split(g))
	}
	entryGroup, entryNode := -1, ""
	for i, g := range groups {
		if i == 0 {
			continue // the start (the internet, or a node the request cannot enter at)
		}
		for _, n := range g {
			if _, ok := in.Apps[n]; ok && entryNode == "" {
				entryGroup, entryNode = i, n
			}
		}
		if entryNode != "" {
			break
		}
	}

	// 1. Counters before the request, for every observable target on the path.
	before := map[string]int{}
	counted := map[string]bool{}
	for i, g := range groups {
		if entryNode == "" || i <= entryGroup {
			continue
		}
		for _, n := range g {
			if t, ok := in.Targets[n]; ok && in.Counter != nil {
				if c, err := in.Counter.Count(ctx, t); err == nil {
					before[n], counted[n] = c, true
				}
			}
		}
	}

	// 2. The real request, sent once to the entry app.
	reqStatus, reqMs, reqErr := 0, int64(0), error(nil)
	sentAt := time.Now()
	if entryNode != "" && in.Prober != nil {
		reqStatus, reqMs, reqErr = in.Prober.Do(ctx, in.Apps[entryNode], in.Request.Port, in.Request.Method, in.Request.Path, in.Request.Body)
		res.RequestSent = true
		e := &Entry{NodeID: entryNode, MeasuredMs: &reqMs}
		switch {
		case reqErr != nil:
			e.Status, e.Reason = Failed, in.name(entryNode)+" did not answer: "+reqErr.Error()
		case reqStatus >= 200 && reqStatus < 400:
			e.Status, e.Reason = Passed, fmt.Sprintf("%s answered %s %s with %d.", in.name(entryNode), in.Request.Method, in.Request.Path, reqStatus)
		default:
			e.Status, e.Reason = Failed, fmt.Sprintf("%s answered %s %s with %d.", in.name(entryNode), in.Request.Method, in.Request.Path, reqStatus)
		}
		res.Entry = e
	}

	// 3. One result per hop, in path order.
	for i := 0; i+1 < len(groups); i++ {
		for _, from := range groups[i] {
			for _, to := range groups[i+1] {
				h := Hop{From: from, To: to}
				switch {
				case entryNode == "" && in.onAFunction(groups):
					h.Status = CantTestLocally
					h.Reason = "The code on this journey runs as a function, and Preflight cannot send a request straight to one."
				case entryNode == "":
					h.Status = CantTestLocally
					h.Reason = "None of your apps is running on this journey, so no request was sent. Link an app to a box on it and build locally."
				case i+1 < entryGroup || (i+1 == entryGroup && from != core.JourneyInternetSentinel):
					h.Status = CantTestLocally
					h.Reason = "The request was sent straight to " + in.name(entryNode) + ", so it did not pass through " + in.name(from) + " or " + in.name(to) + ". " + in.cantTest(from, to)
				case i+1 == entryGroup && to == entryNode:
					h.Status, h.Reason, h.MeasuredMs = res.Entry.Status, res.Entry.Reason, res.Entry.MeasuredMs
				case i+1 == entryGroup:
					// A parallel member of the entry group that was not the one entered.
					h.Status, h.Reason = CantTestLocally, "The request entered through "+in.name(entryNode)+", not "+in.name(to)+"."
				default:
					t, observable := in.Targets[to]
					_, fromApp := in.Apps[from]
					_, fromFunction := in.Functions[from]
					if !(observable && counted[to] && (fromApp || fromFunction)) {
						h.Status, h.Reason = CantTestLocally, in.cantTest(from, to)
						break
					}
					start := sentAt
					seen, last := false, before[to]
					deadline := time.Now().Add(in.Settle)
					for {
						c, err := in.Counter.Count(ctx, t)
						if err == nil {
							last = c
							if c > before[to] {
								seen = true
								break
							}
						}
						if time.Now().After(deadline) || ctx.Err() != nil {
							break
						}
						select {
						case <-time.After(in.Poll):
						case <-ctx.Done():
						}
					}
					ms := time.Since(start).Milliseconds()
					switch taker := in.takenBy(to); {
					case seen:
						h.Status, h.MeasuredMs = Passed, &ms
						h.Reason = fmt.Sprintf("%s now holds %d (was %d) after the request.", in.name(to), last, before[to])
					case taker != "": // an empty queue says nothing when somebody empties it
						h.Status = CantTestLocally
						h.Reason = fmt.Sprintf("%s holds %d after %s. %s takes its messages as they arrive, so that does not say whether the request reached it.", in.name(to), last, in.Settle, taker)
					case fromFunction: // its first start can take longer than anyone waits here
						h.Status = CantTestLocally
						h.Reason = fmt.Sprintf("%s still holds %d after %s. %s runs as a function, and the first start of one can take longer than that.", in.name(to), last, in.Settle, in.name(from))
					default:
						h.Status = Failed
						h.Reason = fmt.Sprintf("%s still holds %d after %s, so the request left no trace there.", in.name(to), last, in.Settle)
					}
				}
				res.Hops = append(res.Hops, h)
			}
		}
	}
	return res
}
