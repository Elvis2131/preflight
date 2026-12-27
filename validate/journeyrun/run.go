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
	"unicode"

	"preflight/core"
	"preflight/validate/traffic"
)

const (
	// logGrace is how long a program gets to write what went wrong, after the first sign that something did.
	logGrace = time.Second
	// retryGrace is how long a call that a service could not do gets to be made good: the libraries of AWS try such a call again.
	retryGrace = 3 * time.Second
	// functionLimit is how long a function may run here (functionSettings in validate/locallab). One that is silent for so long has ended.
	functionLimit = 30 * time.Second
	// A function that ends at its start is started again by what has something for it. After so many starts with the same last line and no
	// call, nobody waits for the next one.
	startsAlike = 3
	// silentFor is how long nothing new may come from a function before the person is told what is known so far.
	silentFor = 5 * time.Second
	// leftSlack is how far the time at which a request left may be off: it is known from when its answer came out of a container.
	leftSlack = 250 * time.Millisecond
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
	at     int       // the place of the entry on the path, or -1
	sentAt time.Time // when the message or the request left
	since  time.Time // from when on something is evidence
	end    time.Time
	status int // that the entry answered with, or 0

	before map[string]int // what the targets held before anything was sent
	got    map[string]bool
	// dead are the parts that nothing is to be expected of, with the reason. beyond are those that may have got the test although nothing
	// can show it.
	dead   map[string]string
	beyond map[string]bool

	old map[string]map[string]bool // the errors that the log of a part had before the test
	// oldCalls are the calls of functions that failed before it.
	oldCalls map[failure]bool
	again    map[string]again // when a part last failed like that since the test
	others   bool             // other traffic is running
	signs    map[string]sign  // the newest sign of life of the functions that are waited for

	last  int // the hop that passed last, or -1
	late  string
	why   string // why nothing was seen behind the entry, when that can be said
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
		if r.res.RequestSent {
			in.Past.end(r.others)
		}
		res = r.res
	}()
	if r.at < 0 {
		r.nothingToSend()
		return
	}
	r.skipInFront()
	r.show(traffic.OutcomeRunning, "Sending to "+r.in.name(r.entry))
	r.lookBefore(ctx)
	r.countBefore(ctx)
	if r.send(ctx); ctx.Err() != nil && r.res.Culprit == nil {
		return
	}
	for at := r.at; at < len(r.groups); at++ {
		var hops []int
		for i, h := range r.res.Hops {
			if r.group[i] == at && h.Status == "" {
				hops = append(hops, i)
			}
		}
		r.step(ctx, hops)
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
	r := &run{in: in, id: newID(), at: -1, last: -1, sentAt: now, since: now, end: now.Add(in.Limit), before: map[string]int{}, got: map[string]bool{},
		signs: map[string]sign{}, dead: map[string]string{}, beyond: map[string]bool{}, old: map[string]map[string]bool{}, oldCalls: map[failure]bool{}, again: map[string]again{},
		res: Result{JourneyID: in.Journey.ID, Hops: []Hop{}, TimingLabel: MeasuredLabel, StartedAt: now.UTC(),
			Provenance: core.NewFunctionalObservation("validate/journeyrun", core.Rung2Emulated)}}
	for _, g := range in.Journey.Path {
		r.groups = append(r.groups, split(g))
	}
	r.findEntry()
	for i := 0; i+1 < len(r.groups); i++ {
		for _, from := range r.groups[i] {
			for _, to := range r.groups[i+1] {
				if !in.drawn(from, to) && slices.ContainsFunc(r.groups[i], func(other string) bool { return in.drawn(other, to) }) {
					continue // parts beside each other have the arrows that are drawn, and no others
				}
				r.res.Hops = append(r.res.Hops, Hop{From: from, To: to})
				r.group = append(r.group, i)
				r.states = append(r.states, traffic.TestStep{From: from, To: to, State: traffic.StepWaiting})
			}
		}
	}
	for i := range r.states {
		r.states[i].Says = stepSays(i, len(r.states), in.name(r.states[i].To))
	}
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
	r.since = r.sentAt
	r.res.RequestSent = true
	a := r.ask(ctx)
	if ctx.Err() != nil {
		return
	}
	if a.Left.After(r.sentAt) {
		r.sentAt = a.Left
		if since := a.Left.Add(-leftSlack); since.After(r.since) {
			r.since = since
		}
	}
	r.status = a.Status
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
	return r.in.Prober.Do(ctx, container, q.Port, q.Method, q.Path, q.Body)
}

// step follows the hops that leave one place of the path. One that showed nothing is no failure when another one of them worked: parts beside
// each other can share the work.
func (r *run) step(ctx context.Context, hops []int) {
	began, worked := time.Now(), false
	var silent []int
	found := map[int]finding{}
	for _, i := range hops {
		f := r.follow(ctx, i, began)
		if ctx.Err() != nil && r.res.Culprit == nil {
			return
		}
		if f.silent {
			silent, found[i] = append(silent, i), f
			continue
		}
		worked = worked || f.status == Passed || f.reached
		r.settle(i, f)
	}
	for _, i := range silent {
		h, f := r.res.Hops[i], found[i]
		switch {
		case worked:
			f = finding{status: CantTestLocally, ends: "nothing came to " + r.in.name(h.To),
				reason: "Nothing was seen from " + r.in.name(h.From) + " to " + r.in.name(h.To) + ". What is beside it worked, and one of them can be enough."}
		case r.res.Culprit != nil:
			f = r.notReached()
		}
		r.settle(i, f)
	}
}

func (r *run) notReached() finding {
	return finding{status: Failed, notReached: true, reason: "The test stopped at " + r.in.name(r.res.Culprit.NodeID) + "."}
}

// follow waits for the evidence of one hop. began is when the first hop from the same place was looked at.
func (r *run) follow(ctx context.Context, i int, began time.Time) finding {
	h := r.res.Hops[i]
	if r.res.Culprit != nil {
		// A hop beside the one that failed, or behind another one, may have worked. All others were not reached.
		if f := r.seen(ctx, h.From, h.To); f.status == Passed && !r.lost(h.From) {
			return f
		}
		return r.notReached()
	}
	r.states[i].State = traffic.StepRunning
	r.show(traffic.OutcomeRunning, r.states[i].Says)

	missed := r.in.drawn(h.From, h.To) && r.in.unwired(h.From, h.To) == "" // otherwise nothing that is wrong there stops the test
	var trouble, held, first, stuck time.Time
	for {
		now := time.Now()
		w := r.patience(ctx, h, began, now)
		over := !now.Before(w.until)
		f := r.seen(ctx, h.From, h.To)
		var p *traffic.Problem
		if missed {
			p = r.wrong(ctx, h.From, h.To, f, over && !w.short)
		}
		node, old := r.already(ctx, h, now)
		if ctx.Err() != nil {
			return finding{}
		}
		if p == nil {
			trouble = time.Time{}
		}
		if f.status != Passed {
			held = time.Time{}
		}
		if node == "" {
			stuck = time.Time{}
		} else if stuck.IsZero() {
			stuck = now
		}
		last := !now.Before(r.end)
		fails := r.in.function(node) && (f.status != Passed || f.hold) // an app can write an error now and then and work all the same
		switch {
		case p != nil:
			if trouble.IsZero() {
				trouble = now
			}
			if over || now.Sub(trouble) >= grace(p) {
				return finding{status: Failed, reason: p.Says, problem: p}
			}
		case fails && (last || now.Sub(stuck) >= r.in.Settle):
			return r.stuck(ctx, node, old)
		case f.status == Passed:
			if held.IsZero() {
				held, first = now, f.at
			}
			if first.Before(f.at) { // it was there when it was first seen, not only now
				f.at = first
			}
			if !f.hold || last || now.Sub(held) >= r.holdFor(h.To) && !fails {
				return f
			}
		case r.passable(h.From, h.To) && r.seenBehind(ctx, i, true):
			if f = r.seen(ctx, h.From, h.To); f.status == "" { // it may have come in between
				f = finding{status: CantTestLocally, reason: onlyBehind, reached: true}
			}
			return f
		case r.unread(h.To, h.From) && r.seenBehind(ctx, i, false):
			return r.nothing(ctx, h.From, h.To, w)
		case fails: // it may get over it
		case over && w.short:
			r.late = cmp.Or(r.late, r.in.name(h.To))
			return finding{status: CantTestLocally, reason: "The test ran out of time after " + r.in.Limit.String() + ", before this step could show anything."}
		case over:
			f = r.nothing(ctx, h.From, h.To, w)
			if f.silent && !f.lies && r.seenBehind(ctx, i, false) {
				f = finding{status: CantTestLocally, reason: onlyBehind}
			}
			if f.status == Failed && node != "" {
				return r.stuck(ctx, node, old)
			}
			return f
		}
		r.tellSoFar(i, now)
		pause := r.in.Poll
		if left := w.until.Sub(now); left > 0 {
			pause = min(pause, left)
		}
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return finding{}
		}
	}
}

const onlyBehind = "Nothing here shows this step itself, but what comes after it was seen."

// holdFor is how long a hop that passed waits for an error that may follow. With other traffic the first sign can be about that.
func (r *run) holdFor(to string) time.Duration {
	if r.others && r.isLast(to) {
		return retryGrace
	}
	return logGrace
}

// patience is how long a hop is waited for.
type patience struct {
	until time.Time
	// short is true when the test ends before the hop had its chance.
	short bool
	// waited is what the person is told about it. alike is how often the function was started, when it ended the same each time.
	waited time.Duration
	alike  int
}

func (r *run) patience(ctx context.Context, h Hop, began, now time.Time) patience {
	wait := r.wait(h.From, h.To) // which can grow, when somebody turns out to read there
	w := patience{until: began.Add(wait), waited: wait}
	s := r.signOf(ctx, h.From, now)
	works := wait > 0 && !s.at.IsZero()
	if works {
		if s.calls == 0 && s.lines >= startsAlike {
			if n := r.endsAlike(ctx, h.From); n > 0 {
				return patience{until: now, waited: wait, alike: n}
			}
		}
		// It may be at work until its time is over. When something of it is seen all the time, the run that had to do with the test began at
		// the latest when the one before it was over.
		w.until, w.waited = s.at.Add(functionLimit), functionLimit
		if most := began.Add(2 * functionLimit); most.Before(w.until) {
			w.until, w.waited = most, 2*functionLimit
		}
	}
	if w.until.After(r.end) {
		w.short = works || r.end.Sub(began) < wait/2 // otherwise it had its chance
		w.until = r.end
	}
	return w
}

// sign is what was last seen of a function: how many calls and lines, the last line, and when the newest of them was seen.
type sign struct {
	calls, lines int
	line         string
	at           time.Time
	told         bool
}

// signOf is the newest sign of a function that something here started. One that the test called itself has ended when it answers.
func (r *run) signOf(ctx context.Context, node string, now time.Time) sign {
	if !r.in.function(node) || node == r.entry || !r.covers(node) {
		return sign{}
	}
	calls, log := len(r.callsOf(node, "")), r.logOf(ctx, node)
	s, line := r.signs[node], lastLine(log)
	if calls > s.calls || len(log) > s.lines || len(log) > 0 && line != s.line {
		s.calls, s.lines, s.line, s.at = calls, len(log), line, now
		r.signs[node] = s
	}
	return s
}

// endsAlike is how often a function was started, when the last starts all ended with the same line, or else 0. A queue or a stream starts it once at a time, so a new
// start says that the one before has ended (activePolls in SqsEventSourcePoller and KinesisEventSourcePoller, Floci 2.2.0). Of a bus, or of
// several parts that start it, that is not so.
func (r *run) endsAlike(ctx context.Context, node string) int {
	if by := r.in.Functions[node]; len(by) != 1 || !r.in.asked(by[0]) {
		return 0
	}
	ends, err := r.in.Evidence.Starts(ctx, node, r.since)
	if err != nil || len(ends) < startsAlike {
		return 0
	}
	last := withoutNumbers(ends[len(ends)-1])
	if slices.ContainsFunc(ends[len(ends)-startsAlike:], func(line string) bool { return withoutNumbers(line) != last }) {
		return 0
	}
	return len(ends)
}

// withoutNumbers is a line without what differs each time that a program writes it, such as the time.
func withoutNumbers(line string) string {
	return strings.Map(func(c rune) rune {
		if unicode.IsDigit(c) {
			return -1
		}
		return c
	}, line)
}

// tellSoFar puts what is known of a function that has been silent for a while into the sentence of the step that waits for it.
func (r *run) tellSoFar(i int, now time.Time) {
	h := r.res.Hops[i]
	s := r.signs[h.From]
	if s.at.IsZero() || !s.told && now.Sub(s.at) < silentFor {
		return
	}
	did := ""
	if calls := r.callsOf(h.From, ""); s.line != "" {
		did = " wrote \"" + s.line + "\" so far."
	} else if len(calls) > 0 {
		did = " made the call " + calls[len(calls)-1].Operation + " so far."
	}
	s.told = true
	r.signs[h.From] = s
	if says := stepSays(i, len(r.states), r.in.name(h.To)) + ". " + r.in.name(h.From) + did; did != "" && says != r.states[i].Says {
		r.states[i].Says = says
		r.show(traffic.OutcomeRunning, says)
	}
}

// grace is how long a problem has to stay before it counts.
func grace(p *traffic.Problem) time.Duration {
	if p.Kind == traffic.KindService || p.Kind == traffic.KindNoAnswer {
		return retryGrace
	}
	return logGrace
}

// lost reports whether the test did not get to node because every way there failed.
func (r *run) lost(node string) bool {
	if node == r.entry {
		return r.res.Entry != nil && r.res.Entry.Status == Failed
	}
	ways := 0
	for _, h := range r.res.Hops {
		if h.To != node {
			continue
		}
		if h.Status != Failed {
			return false
		}
		ways++
	}
	return ways > 0
}

// settle writes down what was found out about a hop.
func (r *run) settle(i int, f finding) {
	h := &r.res.Hops[i]
	h.Status, h.Reason, h.NotReached = f.status, f.reason, f.notReached
	if r.res.Culprit == nil {
		r.res.Culprit = f.problem
	}
	switch f.status {
	case Passed:
		ms := max(f.at.Sub(r.sentAt).Milliseconds(), 0)
		h.MeasuredMs, r.got[h.To], r.last = &ms, true, i
	case Failed:
	default:
		r.why = cmp.Or(r.why, f.why)
		switch why := cmp.Or(r.deadEnd(h.From), f.ends); {
		case f.reached:
			r.got[h.To] = true
		case why != "":
			r.dead[h.To] = why
		case r.in.idle(h.To) || !r.in.alive(h.To):
			r.dead[h.To] = "nothing comes out of " + r.in.name(h.To)
		default:
			r.beyond[h.To] = true
		}
	}
	r.settled(i)
}

// passable reports whether the test can get over a hop at all here.
func (r *run) passable(from, to string) bool {
	return r.deadEnd(from) == "" && r.in.alive(to) && !r.in.idle(to) && r.in.unwired(from, to) == ""
}

// deadEnd says why nothing is to be expected of node here, or gives "".
func (r *run) deadEnd(node string) string {
	if r.got[node] || r.beyond[node] {
		return ""
	}
	return r.dead[node]
}

func (r *run) unseen(i int, reason string) {
	r.res.Hops[i].Status, r.res.Hops[i].Reason = CantTestLocally, reason
	r.states[i].State, r.states[i].Reason = traffic.StepUnseen, reason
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
		r.show(traffic.OutcomeRunning, r.states[i].Says)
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
