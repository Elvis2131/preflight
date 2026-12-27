package traffic

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

// What is known of one part, and what is wrong with it (Diagnose). Only what came after the last time that it did well is asked.

const (
	// slack is how far a time from a log may be off: Docker has a clock of its own where it runs in a virtual machine. A stack trace is
	// written in less, too.
	slack = 250 * time.Millisecond
	// settle is how long a part has to go on without an error until it is said to do well again. One that fails again within comesBack has
	// to go on for that much longer than it did before: a function can wait for a while and then fail, each time.
	settle    = time.Second
	comesBack = time.Minute
	// Floci writes no line for the start of a function, so how often it was started cannot be seen. What it does within startGap counts
	// as one start, and so does what it does without a pause. Floci looks for new records and messages once a second.
	// Under steady load there may be no pause between two starts, so the arrow moves again each stillRuns, and nothing more is counted.
	startGap  = 800 * time.Millisecond
	pause     = 400 * time.Millisecond
	stillRuns = 5 * time.Second

	keepLines   = 400 // of the log of one part
	faultLines  = 200 // that go with a request that failed
	badRequests = 20  // of one part, that were not made good
	// aftermath is how long after a failure what the code writes, or fails at, is still about that one.
	aftermath = 2 * time.Second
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

	requests, failures int
	elsewhere          []string
	lastRun, active    time.Time // when a start of the function was noted last, and when it did anything last
	moved              time.Time // when the arrow to the function moved last
	called             bool      // code calls the function itself, so who started it is not certain

	// What is wrong with it, or was not made good yet.
	stop  *Stop
	bad   []*badRequest     // requests that failed and that the same one did not make good later, the newest last
	open  map[callKind]Call // failed calls that no later one of the same kind made good
	fault *fault
	// since is when it did well last. What its log says of the time before is over.
	since time.Time
	// failing is when it failed last, and again the first thing that it did well after that. Both are gone when it does well again.
	failing, again, fine time.Time
	// failed is when it failed last, also when that is over. good is the first thing that it did well after that, or the newest when it is
	// long ago. wait is how long it went on from there until it failed again.
	failed, good time.Time
	wait         time.Duration

	log     []line
	next    time.Time // where the next look at the log begins
	seen    map[string]time.Time
	problem *Problem // as it was said last
}

// callKind is what makes two calls of the same kind.
type callKind struct{ service, operation, resource string }

// badRequest is a request to an app that got no answer or a 5xx, with what its code did in that time.
type badRequest struct {
	request  string // its method and path
	status   int
	noAnswer string
	from, at time.Time
	calls    []Call // the failed one that explains it, if there is one
	log      []line
}

// covers reports whether what the code wrote at that time can be about this request.
func (b *badRequest) covers(at time.Time) bool {
	return !at.Before(b.from.Add(-slack)) && !at.After(b.at.Add(aftermath))
}

// fault is a failure of the code itself, as its log tells it.
type fault struct {
	at   time.Time
	log  []string
	said string // the error with what was written at the same moment
}

// noAWS finds an error about an AWS that could not be reached, in the words of botocore ("Could not connect to the endpoint URL", "An HTTP
// Client raised an unhandled exception"), of the AWS SDK for Java and of Node.js. A name with port 4566 is that of the local AWS.
var noAWS = regexp.MustCompile(`endpoint URL: |An HTTP Client |Unable to execute HTTP request|socket hang up|read ECONNRESET|connect ECONNREFUSED \S+:4566\b`)

// about reports whether the failure is about AWS that could not be reached, or about a call like this one.
func (f *fault) about(c Call) bool {
	return noAWS.MatchString(f.said) || strings.Contains(f.said, "when calling the "+c.Operation+" operation")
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
			p.wentWrong(c.over())
		}
		return
	}
	if open && !c.At.Before(before.At) {
		delete(p.open, k)
	}
	if c.Status < 400 && c.Resource != "" { // what it looked for and did not find is there now: many programs make it then
		maps.DeleteFunc(p.open, func(k callKind, o Call) bool {
			return k.service == c.Service && k.resource == c.Resource && !c.At.Before(o.At) &&
				(missing.MatchString(o.ErrorType) || o.Operation == "HeadBucket" && o.Status == 404)
		})
	}
	// A program that asks for work and finds none shows that AWS can be reached, and not that it can do its work.
	if c.Items > 0 || p.function != "" || p.fault != nil && p.fault.about(c) {
		p.wentWell(c.over())
	}
}

// requestFailed takes note of a request that got no answer or a 5xx.
func (p *part) requestFailed(b *badRequest) {
	p.requests++
	p.failures++
	b.add(p.log)
	p.bad = append(slices.DeleteFunc(p.bad, func(o *badRequest) bool { return o.request == b.request }), b)
	p.bad = p.bad[max(0, len(p.bad)-badRequests):]
}

// requestAnswered takes note of a request that the app answered now. It makes good the same one that failed before, and no other: a page
// can send several at once, of which one fails.
func (p *part) requestAnswered(request string, status int, began, now time.Time) {
	p.requests++
	covered := func(time.Time) bool { return false }
	if i := slices.IndexFunc(p.bad, func(b *badRequest) bool { return b.request == request }); i >= 0 && status < 400 {
		covered = p.bad[i].covers
		p.bad = slices.Delete(p.bad, i, i+1)
	}
	// What failed on the way to an answer was dealt with.
	maps.DeleteFunc(p.open, func(_ callKind, c Call) bool { return !c.At.Before(began) || covered(c.At) })
	switch {
	case status >= 400 && len(p.bad) > 0: // a page that is not there says nothing about a request that failed before
	case p.fault == nil || !p.fault.at.Before(began.Add(-slack)) || covered(p.fault.at):
		p.well(now)
	default:
		p.wentWell(now)
	}
}

func (b *badRequest) add(log []line) {
	for _, l := range log {
		if b.covers(l.at) && len(b.log) < faultLines {
			b.log = append(b.log, l)
		}
	}
}

// wrote takes note of new lines of its log, and of when the look at it began.
func (p *part) wrote(fresh []line, looked time.Time) {
	if len(fresh) > 0 {
		for _, b := range p.bad {
			b.add(fresh)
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
				top := i
				for top > first && !p.log[top-1].at.Before(at.Add(-slack)) {
					top--
				}
				p.fault = &fault{at: at, log: all[max(first, i-logTail):min(len(all), i+1+afterErr)], said: strings.Join(all[top:i+1], "\n")}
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
	if p.stop != nil && p.stop.At.Before(looked) { // it did not go on after that
		looked = p.stop.At
	}
	if !p.again.IsZero() && !looked.Before(p.again.Add(p.wait+settle)) {
		p.well(p.again)
	}
}

func (p *part) wentWrong(at time.Time) {
	if at.After(p.failing) {
		p.failing = at
	}
	if at.After(p.failed) {
		if p.good.After(p.failed) {
			if p.wait = at.Sub(p.good); p.wait < 0 || p.wait > comesBack {
				p.wait = 0
			}
		}
		p.failed = at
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
	if !at.Before(p.failed.Add(slack)) && (!p.good.After(p.failed) || at.Before(p.good) || at.Sub(p.failed) > comesBack) {
		p.good = at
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

// passed: a test went through the code on its passed steps, so what was wrong with that before the test is over. This says nothing of what
// went wrong while it ran, of a service that it did not come to, nor of a program that has ended.
func (w *Watch) passed(t TestState) {
	on := map[string]bool{}
	for _, s := range t.Steps {
		if s.State == StepPassed {
			on[s.From], on[s.To] = true, true
		}
	}
	for node := range on {
		p := w.parts[node]
		if p == nil || !w.linked[node] || p.stop != nil {
			continue
		}
		p.bad = slices.DeleteFunc(p.bad, func(b *badRequest) bool { return b.at.Before(t.StartedAt) })
		if before := t.StartedAt.Add(-slack); before.After(p.since) {
			p.since = before
		}
		if p.fault != nil && !p.fault.at.After(p.since) {
			p.fault = nil
		}
		maps.DeleteFunc(p.open, func(_ callKind, c Call) bool {
			if !c.over().Before(t.StartedAt) {
				return false
			}
			cause := Diagnose(Facts{Node: node, Name: w.nameOf, Calls: []Call{c}})
			return cause == nil || on[cause.NodeID]
		})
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
	written := func(t time.Time) (out []string) { // since then
		for _, l := range p.log {
			if !l.at.Before(t) {
				out = append(out, l.text)
			}
		}
		return out
	}
	// Of what went wrong at different times the newest counts. What goes wrong soon after a request or a call failed is about that one.
	var fault, call, request time.Time
	calls := p.openCalls()
	if p.fault != nil {
		fault = p.fault.at
	}
	if n := len(calls); n > 0 {
		call = calls[n-1].over()
	}
	if n := len(p.bad); n > 0 {
		request = p.bad[n-1].at
	}
	newest := func(t time.Time, others ...time.Time) bool {
		return !t.IsZero() && !slices.ContainsFunc(others, func(o time.Time) bool { return o.After(t.Add(aftermath)) })
	}
	switch {
	case p.stop != nil:
		f.Stop, f.At, f.Log = p.stop, p.stop.At, written(p.since.Add(1))
	case newest(request, call, fault):
		b := p.bad[len(p.bad)-1]
		f.Status, f.NoAnswer, f.At, f.Calls, f.Log = b.status, b.noAnswer, b.at, b.calls, texts(b.log)
	case newest(call, fault):
		f.Calls, f.At, f.Log = calls, call, written(calls[len(calls)-1].At.Add(-slack))
		if p.fault != nil && len(f.Log) == 0 {
			f.Log = p.fault.log
		}
	case p.fault != nil:
		f.At, f.Log = p.fault.at, p.fault.log
	default:
		return nil // a line that is merely marked as an error is no failure: many programs log what they deal with
	}
	found := Diagnose(f)
	if found != nil && p.stop != nil && found.Detail == "" { // what it wrote before does not say why, and can be read all the same
		found.Log = Tail(texts(p.log))
	}
	// It says when that was seen last. Once a second is enough for that.
	if old := p.problem; found != nil && old != nil && found.NodeID == old.NodeID && found.Kind == old.Kind && found.Says == old.Says &&
		found.At.Sub(old.At).Abs() < settle && len(found.Log) <= len(old.Log) {
		return old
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
	if p.function == "" {
		return
	}
	goesOn := at.Before(p.lastRun.Add(startGap)) || at.Before(p.active.Add(pause))
	if at.After(p.active) {
		p.active = at
	}
	if goesOn && at.Before(p.moved.Add(stillRuns)) {
		return
	}
	p.moved = at
	if !goesOn {
		p.lastRun = at
	}
	by := slices.Compact(slices.Sorted(slices.Values(w.run.StartedBy[p.node])))
	if len(by) != 1 || p.called || !w.drawn[arrow{by[0], p.node}] {
		return
	}
	m := Move{From: by[0], To: p.node, Calls: 1}
	if goesOn {
		w.moveAgain(m)
	} else {
		w.move(m, "Start")
	}
}

// states are the parts as they stand, those of which something is known.
func (w *Watch) states() map[string]PartState {
	out := map[string]PartState{}
	nodes := slices.Sorted(maps.Keys(w.parts))
	for _, node := range nodes {
		p := w.parts[node]
		p.problem = w.judge(p)
		if p.requests > 0 || len(p.elsewhere) > 0 {
			out[node] = PartState{NodeID: node, Requests: p.requests, Failed: p.failures, Elsewhere: slices.Clone(p.elsewhere)}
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
