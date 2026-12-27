package traffic

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"time"
)

// What is known of one part, and what is wrong with it (Diagnose). Only what came after the last time that it did well is asked.

const (
	// slack is how far a time from a log may be off: Docker has a clock of its own where it runs in a virtual machine. A stack trace is
	// written in less, too.
	slack = 250 * time.Millisecond
	// settle is how long a part has to go on without an error until it is said to do well again.
	settle = time.Second
	// startGap: Floci writes no line for the start of a function, so how often it was started cannot be seen. What it does within this
	// time counts as one start. Floci looks for new records and messages once a second.
	startGap = 800 * time.Millisecond

	keepLines  = 400 // of the log of one part
	faultLines = 200 // that go with a request that failed
)

// line is one line of a log.
type line struct {
	at   time.Time
	text string
}

func texts(log []line) []string {
	out := make([]string, len(log))
	for i, l := range log {
		out[i] = l.text
	}
	return out
}

// part is what is known of one part.
type part struct {
	node      string
	container string // of its app, or ""
	function  string // its name in the local AWS, or ""

	requests, failed int
	elsewhere        []string
	lastRun          time.Time // when a start of the function was noted last
	called           bool      // code calls the function itself, so who started it is not certain

	// What is wrong with it, or was not made good yet.
	stop  *Stop
	bad   *badRequest
	open  map[callKind]Call // failed calls that no later one of the same kind made good
	fault *fault
	// since is when it did well last. What its log says of the time before is over.
	since time.Time
	// failing is when it failed last, and again the first thing that it did well after that.
	failing, again, fine time.Time

	log     []line
	next    time.Time // where the next look at the log begins
	seen    map[string]time.Time
	problem *Problem // as it was said last
}

// callKind is what makes two calls of the same kind.
type callKind struct{ service, operation, resource string }

// badRequest is a request to an app that got no answer or a 5xx, with what its code did from then on.
type badRequest struct {
	status   int
	noAnswer string
	from, at time.Time
	calls    []Call
	log      []line
}

// fault is a failure of the code itself, as its log tells it.
type fault struct {
	at  time.Time
	log []string
}

func (w *Watch) part(node string) *part {
	p := w.parts[node]
	if p == nil {
		p = &part{node: node, open: map[callKind]Call{}, seen: map[string]time.Time{}}
		w.parts[node] = p
	}
	return p
}

// noteCall takes note of a call that its code made.
func (p *part) noteCall(c Call) {
	k := callKind{c.Service, c.Operation, c.Resource}
	before, open := p.open[k]
	if c.Failed() {
		if !open || !c.At.Before(before.At) {
			p.open[k] = c
		}
		if p.function != "" {
			p.wentWrong(c.At)
		}
		return
	}
	if open && !c.At.Before(before.At) {
		delete(p.open, k)
	}
	// A function that calls something runs. A program can look for work and find none for as long as it likes.
	if c.Items > 0 || p.function != "" {
		p.wentWell(c.At)
	}
}

// requested takes note of a request that ended now.
func (p *part) requested(status int, ms int64, now time.Time) {
	began := now.Add(-time.Duration(ms) * time.Millisecond)
	p.requests++
	if status == 0 || status >= 500 {
		p.failed++
		p.bad = &badRequest{status: status, from: began, at: now}
		if status == 0 {
			p.bad.noAnswer = fmt.Sprintf(noAnswerWords, ms)
		}
		for _, c := range p.openCalls() {
			if !c.At.Before(began) {
				p.bad.calls = append(p.bad.calls, c)
			}
		}
		p.bad.add(p.log)
		return
	}
	// What failed on the way to an answer was dealt with.
	maps.DeleteFunc(p.open, func(_ callKind, c Call) bool { return !c.At.Before(began) })
	if status < 400 || p.bad == nil { // a page that is not there says nothing about the request that failed before
		p.bad = nil
		p.well(now)
	}
}

func (b *badRequest) add(log []line) {
	for _, l := range log {
		if !l.at.Before(b.from.Add(-slack)) && len(b.log) < faultLines {
			b.log = append(b.log, l)
		}
	}
}

// wrote takes note of new lines of its log, and of when the look at it began.
func (p *part) wrote(fresh []line, looked time.Time) {
	if len(fresh) > 0 {
		if p.bad != nil {
			p.bad.add(fresh)
		}
		from, known := len(p.log), p.fault
		p.log = append(p.log, fresh...)
		all := texts(p.log)
		first := 0 // of the lines since it did well
		for i := range all {
			at := p.log[i].at
			if !at.After(p.since) {
				first = i + 1
				continue
			}
			if i < from-1 { // told before; the line below can tell more about the last one
				continue
			}
			if _, how := weigh(all, i); how >= ended {
				p.fault = &fault{at: at, log: all[max(first, i-logTail):min(len(all), i+1+afterErr)]}
				p.wentWrong(at)
			} else if p.function != "" {
				p.wentWell(at)
			}
		}
		if p.fault != nil && p.fault == known && len(p.fault.log) < logTail+afterErr { // the rest of a stack trace
			p.fault.log = append(slices.Clone(p.fault.log), texts(fresh[:min(len(fresh), afterErr)])...)
		}
		p.log = slices.Clone(p.log[max(0, len(p.log)-keepLines):])
	}
	if !p.again.IsZero() && !looked.Before(p.again.Add(settle)) {
		p.well(p.again)
	}
}

func (p *part) wentWrong(at time.Time) {
	if at.After(p.failing) {
		p.failing = at
	}
	if p.again.Before(p.failing.Add(slack)) {
		p.again = time.Time{}
	}
	p.wentWell(p.fine)
}

func (p *part) wentWell(at time.Time) {
	if at.After(p.fine) {
		p.fine = at
	}
	if !p.failing.IsZero() && !at.Before(p.failing.Add(slack)) && (p.again.IsZero() || at.Before(p.again)) {
		p.again = at
	}
}

// well: it did well at that time, so what was wrong before is over. A call of a program that failed is not: another one of the same kind
// has to work.
func (p *part) well(at time.Time) {
	p.since, p.fault, p.failing, p.again = at, nil, time.Time{}, time.Time{}
	if p.function != "" {
		maps.DeleteFunc(p.open, func(_ callKind, c Call) bool { return c.At.Before(at) })
	}
}

func (p *part) openCalls() []Call {
	return slices.SortedFunc(maps.Values(p.open), func(a, b Call) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.Operation, b.Operation), cmp.Compare(a.Resource, b.Resource))
	})
}

// judge says what is wrong with a part now, or nil.
func (w *Watch) judge(p *part) *Problem {
	f := Facts{Node: p.node, Name: w.nameOf}
	switch {
	case p.stop != nil:
		f.Stop, f.At, f.Log = p.stop, p.stop.At, texts(p.log)
	case p.bad != nil:
		f.Status, f.NoAnswer, f.At, f.Calls, f.Log = p.bad.status, p.bad.noAnswer, p.bad.at, p.bad.calls, texts(p.bad.log)
	default:
		f.Calls = p.openCalls()
		if p.fault == nil && len(f.Calls) == 0 {
			return nil // a line that is merely marked as an error is no failure: many programs log what they deal with
		}
		if n := len(f.Calls); n > 0 {
			f.At = f.Calls[n-1].At
			for _, l := range p.log {
				if !l.at.Before(f.At.Add(-slack)) {
					f.Log = append(f.Log, l.text)
				}
			}
		}
		if p.fault != nil && (len(f.Calls) == 0 || len(f.Log) == 0) {
			f.At, f.Log = p.fault.at, p.fault.log
		}
	}
	found := Diagnose(f)
	if old := p.problem; found != nil && old != nil && found.NodeID == old.NodeID && found.Kind == old.Kind && found.Says == old.Says {
		if len(found.Log) <= len(old.Log) {
			return old
		}
		found.At = old.At
	}
	return found
}

// ran notes that a function ran at that time. When only one part starts it, it was that one, over its arrow.
func (w *Watch) ran(p *part, at time.Time) {
	if !w.ready {
		if at.After(p.lastRun) {
			p.lastRun = at
		}
		return
	}
	if p.function == "" || at.Before(p.lastRun.Add(startGap)) {
		return
	}
	p.lastRun = at
	by := slices.Compact(slices.Sorted(slices.Values(w.run.StartedBy[p.node])))
	if len(by) != 1 || p.called || !w.drawn[arrow{by[0], p.node}] {
		return
	}
	w.move(Move{From: by[0], To: p.node, Calls: 1}, "Start")
}

// states are the parts as they stand, those of which something is known.
func (w *Watch) states() map[string]PartState {
	out := map[string]PartState{}
	nodes := slices.Sorted(maps.Keys(w.parts))
	for _, node := range nodes {
		p := w.parts[node]
		p.problem = w.judge(p)
		if p.requests > 0 || len(p.elsewhere) > 0 {
			out[node] = PartState{NodeID: node, Requests: p.requests, Failed: p.failed, Elsewhere: slices.Clone(p.elsewhere)}
		}
	}
	for _, node := range nodes {
		found := w.parts[node].problem
		if found == nil {
			continue
		}
		s := out[found.NodeID]
		s.NodeID = found.NodeID
		// What a part has itself comes before what others say of it, and of those the newest.
		if s.Problem == nil || found.SeenBy == "" || s.Problem.SeenBy != "" && found.At.After(s.Problem.At) {
			s.Problem = found
		}
		out[found.NodeID] = s
	}
	return out
}
