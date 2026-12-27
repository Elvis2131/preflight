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
	for _, node := range path {
		if !in.linked(node) || !r.covers(node) {
			continue
		}
		log, err := in.Evidence.LogSince(ctx, node, now.Add(-lookBack))
		if err != nil {
			continue
		}
		for i := range log {
			if said := errorAt(log, i); said != "" {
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

// news is a log without the errors that the part had before the test, and the last of those that came again.
func (r *run) news(node string, log []string) (fresh []string, old string) {
	if len(r.old[node]) == 0 {
		return log, ""
	}
	for i, line := range log {
		if said := errorAt(log, i); r.old[node][said] {
			old = said
			continue
		}
		fresh = append(fresh, line)
	}
	return fresh, old
}

// already names the function at one end of a hop that goes on failing as it did before the test, with the error. It may be busy with an
// earlier message: Floci gives a function the same records of a stream until it takes them (KinesisEventSourcePoller, 2.2.0).
func (r *run) already(ctx context.Context, h Hop) (node, old string) {
	if r.deadEnd(h.From) != "" {
		return "", ""
	}
	for _, node := range []string{h.From, h.To} {
		if !r.in.function(node) || node == r.entry || node == h.To && !r.in.starts(h.From, node) {
			continue
		}
		if _, old := r.news(node, r.logOf(ctx, node)); old != "" {
			return node, old
		}
	}
	return "", ""
}

// withOthers adds to what is said about a test that not all of it has to be from the test.
func withOthers(says string) string {
	if !strings.ContainsAny(says[len(says)-1:], ".!?") {
		says += "."
	}
	return says + " Other traffic is running too, and what was seen may be from that."
}
