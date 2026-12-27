package journeyrun

// What went on before a test. Nothing ties a call or a line of a log to one message, so what was there already is no news, and the person
// is told when somebody else is busy on the same path.

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"preflight/validate/traffic"
)

const (
	// lookBack is how far before a test other traffic is looked for.
	lookBack = 10 * time.Second
	// restOfTest is how long the code may still be busy with a test that has ended.
	restOfTest = 2 * time.Second
)

// Past is what the tests of one environment know of the ones before them: what one of those caused is no other traffic.
type Past struct {
	mu     sync.Mutex
	ended  time.Time
	others bool
}

// since is from when on something on the path is other traffic. others is true when there was some at the test before this one, and too
// little time has gone by to see it again.
func (p *Past) since(now time.Time) (from time.Time, others bool) {
	from = now.Add(-lookBack)
	if p == nil {
		return from, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if calm := p.ended.Add(restOfTest); !p.ended.IsZero() && calm.After(from) {
		from = calm
	}
	return from, p.others && now.Sub(from) < restOfTest
}

func (p *Past) end(others bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ended, p.others = time.Now(), others
}

// lookBefore finds out what the linked code from the entry on did just before the test: which errors its logs have already, and whether
// other traffic is running.
func (r *run) lookBefore(ctx context.Context) {
	in := r.in
	if in.Evidence == nil {
		return
	}
	now := time.Now()
	from, others := in.Past.since(now)
	r.others = others
	path := slices.Concat(r.groups[r.at:]...)
	for _, c := range in.Evidence.CallsSince(now.Add(-lookBack)) {
		if c.Failed() && in.function(c.From) && c.From != r.entry {
			r.oldCalls[sameCall(c)] = true
		}
	}
	for _, node := range path {
		if !in.linked(node) || !r.covers(node) {
			continue
		}
		log, err := in.Evidence.LogSince(ctx, node, now.Add(-lookBack))
		if err != nil {
			continue
		}
		for i := range log {
			if said := errorAt(log, i); said != "" && node != r.entry { // what the entry writes after the request is about the request
				if r.old[node] == nil {
					r.old[node] = map[string]bool{}
				}
				r.old[node][said] = true
			}
		}
		// A function writes only when something started it. An app can write whenever it likes.
		if in.function(node) && len(log) > 0 && from.Before(now) {
			fresh, _ := in.Evidence.LogSince(ctx, node, from)
			r.others = r.others || len(fresh) > 0
		}
	}
	for _, c := range in.Evidence.CallsSince(from) {
		if (c.Items > 0 || c.Failed()) && slices.Contains(path, c.From) && (in.function(c.From) || slices.Contains(path, c.To)) {
			r.others = true
		}
	}
}

// errorAt is the error that line i of a log tells of, or "". The line below can belong to it: a stack trace makes an error of a message.
func errorAt(log []string, i int) string {
	end := min(i+2, len(log))
	if traffic.Broke(log[i+1 : end]) {
		end = i + 1
	}
	if !traffic.Broke(log[i:end]) {
		return ""
	}
	said, _ := traffic.ErrorLine(log[i:end])
	return said
}

// news is a log without the errors that the part had before the test, the last of those that came again, and how many came.
func (r *run) news(node string, log []string) (fresh []string, old string, times int) {
	if len(r.old[node]) == 0 {
		return log, "", 0
	}
	for i, line := range log {
		if said := errorAt(log, i); r.old[node][said] {
			old, times = said, times+1
			continue
		}
		fresh = append(fresh, line)
	}
	return fresh, old, times
}

// failure is what is the same about a call each time that it fails.
type failure struct {
	from, to, service, operation, resource, kind string
	status                                       int
}

func sameCall(c traffic.Call) failure {
	return failure{c.From, c.To, c.Service, c.Operation, c.Resource, c.ErrorType, c.Status}
}

// newCalls are the calls of a part since the test, without those that fail as they did before it.
func (r *run) newCalls(node, about string) []traffic.Call {
	return slices.DeleteFunc(r.callsOf(node, about), func(c traffic.Call) bool { return c.Failed() && r.oldCalls[sameCall(c)] })
}

// again is when a part last failed as it did before the test.
type again struct {
	times int
	at    time.Time
}

// already names the part at one end of a hop that goes on failing as it did before the test, and the error when its log has one. It may be
// busy with an earlier message: Floci gives a function the same records of a stream until it takes them (KinesisEventSourcePoller, 2.2.0).
func (r *run) already(ctx context.Context, h Hop, now time.Time) (node, old string) {
	if r.deadEnd(h.From) != "" {
		return "", ""
	}
	for _, node := range []string{h.From, h.To} {
		switch in := r.in; {
		case node == r.entry || !in.linked(node):
			continue
		case node == h.To && !in.starts(h.From, node) && !(in.container(node) && in.asked(h.From)):
			continue
		}
		_, old, times := r.news(node, r.logOf(ctx, node))
		if times > r.again[node].times {
			r.again[node] = again{times, now}
		}
		if old != "" && !r.gotOver(node, now) {
			return node, old
		}
		// A call that is refused each time is no failure by itself: the code may count on it. About the next part of the path it is.
		if calls := r.callsOf(h.From, h.To); node == h.From && len(r.newCalls(node, h.To)) < len(calls) && r.refusal(node, calls) != nil {
			return node, ""
		}
	}
	return "", ""
}

// gotOver reports whether a part has made a call that worked since it last failed as before, and did not fail like that again.
func (r *run) gotOver(node string, now time.Time) bool {
	return slices.ContainsFunc(r.callsOf(node, ""), func(c traffic.Call) bool {
		return !c.Failed() && ended(c).After(r.again[node].at) && now.Sub(ended(c)) >= r.holdFor(node)
	})
}

// stuck is the problem of a function that goes on failing as it did before the test. Nothing shows whether it had this message yet, so that
// is no failure of the step. But it fails now, and from a stream no message gets past it, so it is what the person has to look at.
func (r *run) stuck(ctx context.Context, node, old string) finding {
	name := r.in.name(node)
	p := traffic.Diagnose(traffic.Facts{Node: node, Name: r.in.name, Calls: r.callsOf(node, ""), Log: r.logOf(ctx, node), At: time.Now().UTC()})
	if p == nil {
		p = &traffic.Problem{NodeID: node, Kind: traffic.KindError, Says: name + " failed: " + old, Detail: old, At: time.Now().UTC()}
	}
	who := "It"
	if p.NodeID != node {
		who = name
	}
	p.Says = strings.TrimSuffix(p.Says, ".") + ". " + who + " had this error before the test too, so it may still be busy with an earlier message."
	r.others = false // that says it already
	return finding{status: CantTestLocally, reason: p.Says, problem: p}
}

// withOthers adds to what is said about a test that not all of it has to be from the test.
func withOthers(says string) string {
	if !strings.ContainsAny(says[len(says)-1:], ".!?") {
		says += "."
	}
	return says + " Other traffic is running too, and what was seen may be from that."
}
