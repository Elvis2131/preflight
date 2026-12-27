package journeyrun

// One test from the start to the end: what is sent, hop after hop, and how it stands on the feed meanwhile.

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"preflight/core"
	"preflight/validate/traffic"
)

const (
	// logGrace is how long a program gets to write what went wrong, after the first sign that something did.
	logGrace = time.Second
	// retryGrace is how long a call that a service could not do gets to be made good: the libraries of AWS try such a call again.
	retryGrace = 3 * time.Second
	// quietAfter is how long a function that ran has to be silent before nobody waits for its next call any more.
	quietAfter = 10 * time.Second
	// A function that ends at its start is started again by what has something for it, and writes the same each time. It is not waited for
	// when its log grew so often with the same last line, for so long, and it made no call. One batch that writes a line for each record
	// is over sooner.
	startsAgain = 3
	againFor    = 2 * time.Second
)

// run is a test under way.
type run struct {
	in     Input
	res    Result
	id     string
	groups [][]string
	group  []int // of each hop: the place on the path that it starts from
	states []traffic.TestStep

	entry  string
	at     int // the place of the entry on the path, or -1
	sentAt time.Time
	end    time.Time

	before map[string]int // what the targets held before anything was sent
	got    map[string]bool
	// dead are the parts that nothing comes out of here, with the name of the part that is the reason. beyond are those that may have got
	// the test although nothing can show it.
	dead   map[string]string
	beyond map[string]bool
	// today is true where nothing is known but counts: what an app leaves behind is all that says whether it got the test.
	today bool

	signs map[string]sign // the newest sign of life of the functions that are waited for

	last  int // the hop that passed last, or -1
	late  string
	ended bool
}

// Run executes one journey. It never returns an error: whatever could not be done is a hop that says so. However it ends, the feed hears
// of an end.
func Run(ctx context.Context, in Input) (res Result) {
	r := begin(in)
	defer func() {
		if !r.ended { // a panic, or a caller that went away
			r.cutOff()
		}
		res = r.res
	}()
	if r.at < 0 {
		r.nothingToSend()
		return
	}
	r.skipInFront()
	r.countBefore(ctx)
	r.show(traffic.OutcomeRunning, "Sending to "+r.in.name(r.entry))
	if r.send(ctx); ctx.Err() != nil && r.res.Culprit == nil {
		return
	}
	for i := range r.res.Hops {
		if r.group[i] < r.at || r.res.Hops[i].Status != "" {
			continue
		}
		r.follow(ctx, i)
		if ctx.Err() != nil && r.res.Culprit == nil {
			return
		}
	}
	r.finish()
	return
}

func begin(in Input) *run {
	in.Settle = cmp.Or(in.Settle, 5*time.Second)
	in.SettleLong = cmp.Or(in.SettleLong, 45*time.Second)
	in.Limit = cmp.Or(in.Limit, 90*time.Second)
	in.Poll = cmp.Or(in.Poll, 200*time.Millisecond)
	now := time.Now()
	r := &run{in: in, id: newID(), at: -1, last: -1, sentAt: now, end: now.Add(in.Limit),
		before: map[string]int{}, got: map[string]bool{}, signs: map[string]sign{}, dead: map[string]string{}, beyond: map[string]bool{},
		res: Result{JourneyID: in.Journey.ID, Hops: []Hop{}, TimingLabel: MeasuredLabel, StartedAt: now.UTC(),
			Provenance: core.NewFunctionalObservation("validate/journeyrun", core.Rung2Emulated)}}
	for _, g := range in.Journey.Path {
		r.groups = append(r.groups, split(g))
	}
	r.findEntry()
	for i := 0; i+1 < len(r.groups); i++ {
		for _, from := range r.groups[i] {
			for _, to := range r.groups[i+1] {
				r.res.Hops = append(r.res.Hops, Hop{From: from, To: to})
				r.group = append(r.group, i)
				r.states = append(r.states, traffic.TestStep{From: from, To: to, State: traffic.StepWaiting})
			}
		}
	}
	r.today = !in.Message && !slices.ContainsFunc(slices.Concat(r.groups...), func(n string) bool { return in.linked(n) && r.covers(n) })
	return r
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func split(group string) []string {
	var out []string
	for m := range strings.SplitSeq(group, core.JourneyParallelSeparator) {
		if m = strings.TrimSpace(m); m != "" {
			out = append(out, m)
		}
	}
	return out
}

// findEntry looks the entry up on the path. Without one it is the first running app behind the start.
func (r *run) findEntry() {
	if r.in.NoEntry != "" {
		return
	}
	for i, g := range r.groups {
		for _, n := range g {
			_, app := r.in.Apps[n]
			if n == r.in.Entry || r.in.Entry == "" && i > 0 && app {
				r.at, r.entry = i, n
				return
			}
		}
	}
}

// nothingToSend ends a test that has nowhere to go in.
func (r *run) nothingToSend() {
	why := r.in.NoEntry
	switch {
	case why != "":
	case slices.ContainsFunc(slices.Concat(r.groups...), func(n string) bool { return r.in.function(n) }):
		why = "The code on this journey runs as a function, and Preflight cannot send a request straight to one."
	default:
		why = "None of your apps is running on this journey, so no request was sent. Link an app to a box on it and build locally."
	}
	for i := range r.res.Hops {
		r.unseen(i, why)
	}
	r.close(traffic.OutcomeUnclear, why)
}

// skipInFront settles the hops that the test goes past: those in front of its entry, and those into and out of parts beside it.
func (r *run) skipInFront() {
	entry := r.in.name(r.entry)
	for i, h := range r.res.Hops {
		switch at := r.group[i]; {
		case at+1 < r.at:
			r.unseen(i, "The "+r.what()+" was sent straight to "+entry+", so it did not pass through "+r.in.name(h.To)+". "+r.in.cantTest(h.From, h.To))
		case at+1 == r.at && h.To == r.entry && h.From != core.JourneyInternetSentinel:
			r.unseen(i, "The "+r.what()+" was sent straight to "+entry+", so it did not come from "+r.in.name(h.From)+".")
		case at+1 == r.at && h.To != r.entry:
			r.unseen(i, "The "+r.what()+" entered through "+entry+", not "+r.in.name(h.To)+".")
		case at == r.at && h.From != r.entry:
			r.unseen(i, "The "+r.what()+" entered through "+entry+", not "+r.in.name(h.From)+".")
		}
	}
}

func (r *run) what() string {
	if r.in.Message {
		return "message"
	}
	return "request"
}

// countBefore counts what the targets of the path hold before anything is sent. A message lies in the entry itself too.
func (r *run) countBefore(ctx context.Context) {
	for i := r.at; i < len(r.groups); i++ {
		for _, n := range r.groups[i] {
			if t, ok := r.in.Targets[n]; ok && r.in.Counter != nil && (i > r.at || r.in.Message) {
				if c, err := r.in.Counter.Count(ctx, t); err == nil {
					r.before[n] = c
				}
			}
		}
	}
}

// send sends what the test is about and settles the hop into the entry.
func (r *run) send(ctx context.Context) {
	into := slices.IndexFunc(r.res.Hops, func(h Hop) bool {
		return h.To == r.entry && h.From == core.JourneyInternetSentinel && h.Status == ""
	})
	if into >= 0 {
		r.states[into].State = traffic.StepRunning
		r.show(traffic.OutcomeRunning, "Sending to "+r.in.name(r.entry))
	}
	r.sentAt = time.Now()
	r.res.RequestSent = true
	a := r.ask(ctx)
	if ctx.Err() != nil {
		return
	}
	e, problem := r.judge(ctx, a)
	r.res.Entry = &e
	if problem != nil {
		r.res.Culprit = problem
	} else {
		r.got[r.entry] = true
	}
	if into >= 0 {
		h := &r.res.Hops[into]
		h.Status, h.Reason, h.MeasuredMs = e.Status, e.Reason, e.MeasuredMs
		r.settled(into)
	}
}

func (r *run) ask(ctx context.Context) Answer {
	container, app := r.in.Apps[r.entry]
	if !app || r.in.Message {
		return r.in.Sender.Send(ctx, r.entry, r.in.Request)
	}
	q := r.in.Request
	status, ms, err := r.in.Prober.Do(ctx, container, q.Port, q.Method, q.Path, q.Body)
	a := Answer{Status: status, Ms: ms}
	if err != nil {
		a.NoAnswer = cmp.Or(err.Error(), "no reason was given")
	}
	return a
}

// follow waits for the evidence of one hop and settles it.
func (r *run) follow(ctx context.Context, i int) {
	h := r.res.Hops[i]
	if r.res.Culprit != nil {
		// A hop beside the one that failed may have worked. All others were not reached.
		if f := r.seen(ctx, h.From, h.To); f.status == Passed && !r.failedBefore(i) {
			r.settle(i, f)
			return
		}
		r.res.Hops[i].Status, r.res.Hops[i].NotReached = Failed, true
		r.res.Hops[i].Reason = "The test stopped at " + r.in.name(r.res.Culprit.NodeID) + "."
		r.settled(i)
		return
	}
	r.states[i].State = traffic.StepRunning
	r.show(traffic.OutcomeRunning, stepSays(i, len(r.res.Hops), r.in.name(h.To)))

	began := time.Now()
	var trouble, held time.Time
	for {
		now, wait := time.Now(), r.wait(h.From, h.To) // which can grow, when somebody turns out to read there
		deadline, short := began.Add(wait), false
		if deadline.After(r.end) {
			short = r.end.Sub(began) < wait/2 // otherwise it had its chance
			deadline = r.end
		}
		over := !now.Before(deadline)
		if !over && r.quiet(ctx, h.From, now) {
			over, short, wait = true, false, now.Sub(began).Round(time.Second)
		}
		f := r.seen(ctx, h.From, h.To)
		p := r.wrong(ctx, h.From, h.To, f, over && !short)
		if ctx.Err() != nil {
			return
		}
		switch {
		case p != nil:
			if trouble.IsZero() {
				trouble = now
			}
			if over || now.Sub(trouble) >= grace(p) {
				r.settle(i, finding{status: Failed, reason: p.Says, problem: p})
				return
			}
		case f.status == Passed:
			if held.IsZero() {
				held = now
			}
			if !f.hold || over || now.Sub(held) >= logGrace {
				r.settle(i, f)
				return
			}
		case r.passable(h.From, h.To) && r.seenBehind(ctx, i):
			if f = r.seen(ctx, h.From, h.To); f.status == "" { // it may have come in between
				f = finding{status: CantTestLocally, reason: "Nothing here shows this step itself, but what comes after it was seen.", reached: true}
			}
			r.settle(i, f)
			return
		case over && short:
			r.late = cmp.Or(r.late, r.in.name(h.To))
			r.settle(i, finding{status: CantTestLocally, reason: "The test ran out of time after " + r.in.Limit.String() + ", before this step could show anything."})
			return
		case over:
			r.settle(i, r.nothing(ctx, h.From, h.To, wait))
			return
		default:
			trouble, held = time.Time{}, time.Time{}
		}
		select {
		case <-time.After(min(r.in.Poll, max(deadline.Sub(now), time.Millisecond))):
		case <-ctx.Done():
			return
		}
	}
}

// sign is what was last seen of a function: how much, and when it became more; the last line of its log, since when it is that one, and how
// often the log grew with it.
type sign struct {
	much  int
	at    time.Time
	line  string
	since time.Time
	times int
}

// quiet reports whether a function that was started has done all that it will do for this test.
func (r *run) quiet(ctx context.Context, node string, now time.Time) bool {
	if !r.in.function(node) || !r.covers(node) {
		return false
	}
	calls, log := len(r.callsOf(node, "")), r.logOf(ctx, node)
	s := r.signs[node]
	if much := calls + len(log); much > s.much {
		s.much, s.at = much, now
		if line := lastLine(log); line != s.line || s.times == 0 {
			s.line, s.since, s.times = line, now, 0
		}
		s.times++
		r.signs[node] = s
	}
	if calls == 0 && s.times >= startsAgain && now.Sub(s.since) >= againFor {
		return true
	}
	return s.much > 0 && now.Sub(s.at) >= quietAfter
}

// grace is how long a problem has to stay before it counts.
func grace(p *traffic.Problem) time.Duration {
	if p.Kind == traffic.KindService || p.Kind == traffic.KindNoAnswer {
		return retryGrace
	}
	return logGrace
}

// failedBefore reports whether a hop that starts earlier on the path than hop i failed.
func (r *run) failedBefore(i int) bool {
	for j := range i {
		if r.res.Hops[j].Status == Failed && r.group[j] < r.group[i] {
			return true
		}
	}
	return r.res.Entry != nil && r.res.Entry.Status == Failed
}

// settle writes down what was found out about a hop.
func (r *run) settle(i int, f finding) {
	h := &r.res.Hops[i]
	h.Status, h.Reason = f.status, f.reason
	switch f.status {
	case Passed:
		ms := max(f.at.Sub(r.sentAt).Milliseconds(), 0)
		h.MeasuredMs, r.got[h.To], r.last = &ms, true, i
	case Failed:
		if r.res.Culprit == nil {
			r.res.Culprit = f.problem
		}
	default:
		switch root := r.deadEnd(h.From); {
		case f.reached:
			r.got[h.To] = true
		case root != "":
			r.dead[h.To] = root
		case r.in.idle(h.To) || !r.in.alive(h.To):
			r.dead[h.To] = r.in.name(h.To)
		default:
			r.beyond[h.To] = true
		}
	}
	r.settled(i)
}

// passable reports whether the test can get over a hop at all here.
func (r *run) passable(from, to string) bool {
	return r.deadEnd(from) == "" && r.in.alive(to) && !r.in.idle(to)
}

// deadEnd names the part because of which nothing comes out of node here, or gives "".
func (r *run) deadEnd(node string) string {
	if r.got[node] || r.beyond[node] {
		return ""
	}
	return r.dead[node]
}

func (r *run) unseen(i int, reason string) {
	r.res.Hops[i].Status, r.res.Hops[i].Reason = CantTestLocally, reason
	r.states[i] = traffic.TestStep{From: r.res.Hops[i].From, To: r.res.Hops[i].To, State: traffic.StepUnseen, Reason: reason}
}

// settled puts a hop that has its status on the feed.
func (r *run) settled(i int) {
	h := r.res.Hops[i]
	s := &r.states[i]
	s.Reason, s.Ms = h.Reason, h.MeasuredMs
	switch {
	case h.NotReached:
		s.State = traffic.StepNotReached
	case h.Status == Passed:
		s.State = traffic.StepPassed
	case h.Status == Failed:
		s.State = traffic.StepFailed
	default:
		s.State = traffic.StepUnseen
	}
	if r.res.Culprit == nil { // otherwise the end follows at once
		r.show(traffic.OutcomeRunning, stepSays(i, len(r.res.Hops), r.in.name(h.To)))
	}
}

func (r *run) show(o traffic.Outcome, says string) {
	if r.in.Evidence == nil {
		return
	}
	r.in.Evidence.Show(traffic.TestState{ID: r.id, JourneyID: r.in.Journey.ID, StartedAt: r.res.StartedAt, Outcome: o, Says: says,
		Steps: slices.Clone(r.states), Culprit: r.res.Culprit})
}

func (r *run) close(o traffic.Outcome, says string) {
	r.ended = true
	r.res.Outcome, r.res.Says = o, says
	r.show(o, says)
}

// cutOff ends a test that nobody waits for any more. What was not looked at is neither good nor bad.
func (r *run) cutOff() {
	const why = "The test was cut off before this step."
	for i := range r.res.Hops {
		if r.res.Hops[i].Status == "" {
			r.unseen(i, why)
			r.states[i].State = traffic.StepNotReached
		}
	}
	r.close(traffic.OutcomeUnclear, "The test was cut off before it ended.")
}
