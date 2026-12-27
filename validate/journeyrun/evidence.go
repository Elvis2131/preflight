package journeyrun

// What counts as evidence that a hop worked, and as proof that it did not. In this order:
//
//  1. A call that the code of a part made about the next one. Who made it is certain (validate/traffic).
//  2. A sign that linked code got to work after what it reads from had the test: it took a message, or it runs as a function and made a
//     call or wrote to its log.
//  3. A queue, a table or a stream that holds more than before. Who put it there is not certain, so this says nothing against a call that
//     is known.
//  4. What the reader of a queue did, when it takes the messages before anybody can count them.
//
// A hop fails when a part that got the test has a problem (traffic.Diagnose), or had its time and passed nothing on. All else is not known.

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"preflight/validate/traffic"
)

// passes are the types that hold messages or pass them on, all of which work on the local AWS (Floci 2.2.0, tried by
// validate/pipeline/senders_live_test.go on 2026-12-27). True is for those that hand a message to the next part by themselves.
var passes = map[string]bool{
	"aws_iot_topic_rule": true, "aws_sns_topic": true, "aws_cloudwatch_event_bus": true, "aws_s3_bucket": true,
	"aws_kinesis_stream": false, "aws_sqs_queue": false,
}

// finding is what looking at a hop brought. Without a status that is nothing yet.
type finding struct {
	status  Status
	reason  string
	at      time.Time
	problem *traffic.Problem
	// hold is true when a problem may still follow, so that it is worth a moment.
	hold bool
	// reached is true for a hop that nothing shows and that must have worked, because of what was seen behind it.
	reached bool
}

func (in Input) name(id string) string {
	if l := in.Labels[id]; l != "" {
		return l
	}
	if id == "internet" {
		return "the internet"
	}
	return id
}

func (in Input) function(n string) bool  { _, ok := in.Functions[n]; return ok }
func (in Input) container(n string) bool { _, ok := in.Apps[n]; return ok }
func (in Input) linked(n string) bool    { return in.function(n) || in.container(n) }

// starts reports whether from starts the function fn. Functions has the queues, streams and buses that do.
func (in Input) starts(from, fn string) bool {
	starters, ok := in.Functions[fn]
	return ok && (slices.Contains(starters, from) || passes[in.Types[from]] && in.Types[from] != "aws_cloudwatch_event_bus")
}

// idle reports whether node is the code of a function that runs in a container here, where no queue or stream starts it.
func (in Input) idle(node string) bool {
	return in.Types[node] == "aws_lambda_function" && in.container(node) && node != in.Entry
}

// alive reports whether something runs behind node here that the code of a part reaches through the local AWS.
func (in Input) alive(node string) bool {
	t := in.Types[node]
	if _, ok := passes[t]; ok || in.linked(node) {
		return true
	}
	return t != "" && in.Coverage != nil && in.Coverage(t).AllowsLiveVerdict()
}

// cantTest explains why a hop to `to` cannot be tested here, from the coverage registry.
func (in Input) cantTest(from, to string) string {
	if starters, ok := in.Functions[to]; ok {
		if in.Evidence != nil {
			return in.name(to) + " runs as a function, and nothing here shows whether it ran."
		}
		if slices.Contains(starters, from) {
			return in.name(from) + " starts " + in.name(to) + ", which runs as a function. Preflight does not see it run, only what it leaves in a queue or a table."
		}
		return in.name(to) + " runs as a function, and Preflight does not see it run, only what it leaves in a queue or a table."
	}
	if t := in.Types[to]; t != "" && in.Coverage != nil && !in.alive(to) {
		return in.name(to) + " is set up here, but nothing runs behind it, so there is no traffic to follow into it."
	}
	if in.container(to) && in.container(from) {
		return "Calls from one of your apps to another are not observed locally."
	}
	return fmt.Sprintf("There is no way to observe %s receiving traffic on the local environment.", in.name(to))
}

// takers are the linked parts that read a queue or stream: the functions that it starts, and the apps that were seen to ask it.
func (r *run) takers(node string) []string {
	var out []string
	for _, f := range slices.Sorted(maps.Keys(r.in.Functions)) {
		if slices.Contains(r.in.Functions[f], node) {
			out = append(out, f)
		}
	}
	for _, c := range r.calls() {
		if r.in.container(c.From) && c.To == node && c.Reads && !slices.Contains(out, c.From) {
			out = append(out, c.From)
		}
	}
	return out
}

// emptied reports whether messages can be gone from node before anybody counts them. A stream keeps its records.
func (r *run) emptied(node string) bool {
	_, counted := r.before[node]
	if _, holds := passes[r.in.Types[node]]; !holds || counted && r.in.Types[node] == "aws_kinesis_stream" {
		return false
	}
	return len(r.takers(node)) > 0
}

func (r *run) covers(node string) bool { return r.in.Evidence != nil && r.in.Evidence.Covers(node) }

// calls are the calls since the test was sent.
func (r *run) calls() []traffic.Call {
	if r.in.Evidence == nil {
		return nil
	}
	return r.in.Evidence.CallsSince(r.sentAt)
}

func (r *run) callsOf(node, about string) []traffic.Call {
	var out []traffic.Call
	for _, c := range r.calls() {
		if c.From == node && (about == "" || c.To == about) {
			out = append(out, c)
		}
	}
	return out
}

func (r *run) logOf(ctx context.Context, node string) []string {
	if r.in.Evidence == nil {
		return nil
	}
	log, err := r.in.Evidence.LogSince(ctx, node, r.sentAt)
	if err != nil {
		return nil
	}
	return log
}

// took reports whether a call took messages from node.
func took(c traffic.Call, node string) bool {
	return c.To == node && c.Reads && c.Items > 0 && !c.Failed()
}

// lookups are calls that read what is stored. One that finds nothing got its answer all the same, which a poll of a queue did not.
var lookups = map[string]bool{"GetItem": true, "BatchGetItem": true, "Query": true, "Scan": true, "GetObject": true, "ListObjectsV2": true}

// brings are the calls that put something into a queue or stream. All others about one, such as those that read it or delete what was read,
// do not go the way of the arrow.
var brings = map[string]string{"aws_sqs_queue": "SendMessage", "aws_kinesis_stream": "PutRecord"}

// reached says in words what a call of a part did with the next one, or "" when it did not pass anything on.
func (r *run) reached(c traffic.Call) string {
	from, to := r.in.name(c.From), r.in.name(c.To)
	switch only, ok := brings[r.in.Types[c.To]]; {
	case c.Failed(), ok && !strings.HasPrefix(c.Operation, only):
		return ""
	case c.Expected() && c.Status >= 400:
		return fmt.Sprintf("%s made the call %s, and %s answered it with %s, which programs count on.", from, c.Operation, to, c.ErrorType)
	case c.Reads && c.Items > 0:
		return fmt.Sprintf("%s read %s from %s (%s).", from, count(c.Items, "item"), to, c.Operation)
	case lookups[c.Operation]:
		return fmt.Sprintf("%s asked %s, which has nothing that fits (%s).", from, to, c.Operation)
	case c.Items > 0:
		return fmt.Sprintf("%s passed %s on to %s (%s).", from, count(c.Items, "item"), to, c.Operation)
	}
	return ""
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// seen looks for evidence that a hop worked. It gives nothing when there is none so far.
func (r *run) seen(ctx context.Context, from, to string) finding {
	in := r.in
	certain := in.linked(from) && r.covers(from)
	if in.linked(from) { // a call that was noted counts, also where others may be missing
		for _, c := range r.callsOf(from, to) {
			if says := r.reached(c); says != "" {
				return finding{status: Passed, reason: says, at: ended(c), hold: r.isLast(to) && in.linked(to)}
			}
		}
		certain = certain && r.elsewhere(from) == nil // such a call may have been this one
	}
	if in.linked(to) {
		if f := r.worked(ctx, to, from); f.status != "" {
			return f
		}
	}
	if certain || !in.linked(from) && !passes[in.Types[from]] {
		return finding{}
	}
	if was, ok := r.before[to]; ok {
		if now, err := in.Counter.Count(ctx, in.Targets[to]); err == nil && now > was {
			f := finding{status: Passed, at: time.Now(), reason: fmt.Sprintf("%s now holds %d (was %d) after the %s.", in.name(to), now, was, r.what())}
			if in.Types[to] == "aws_kinesis_stream" {
				f.reason = fmt.Sprintf("%s got %s after the %s.", in.name(to), count(now-was, "new record"), r.what())
			}
			return f
		}
	}
	for _, reader := range r.takers(to) {
		if f := r.worked(ctx, reader, to); f.status != "" {
			return finding{status: Passed, at: f.at, reason: fmt.Sprintf("It was gone from %s before it could be counted. %s", in.name(to), f.reason)}
		}
	}
	return finding{}
}

// elsewhere is a call of a part that brought something to what no arrow is known for, or nil.
func (r *run) elsewhere(node string) *traffic.Call {
	for _, c := range r.callsOf(node, "") {
		if c.To == "" && c.Items > 0 && !c.Reads && !c.Failed() {
			return &c
		}
	}
	return nil
}

func ended(c traffic.Call) time.Time { return c.At.Add(time.Duration(c.Ms) * time.Millisecond) }

// worked looks for a sign that linked code got to work on what from had for it.
func (r *run) worked(ctx context.Context, node, from string) finding {
	name, last := r.in.name(node), r.isLast(node)
	if r.in.container(node) {
		for _, c := range r.callsOf(node, from) {
			if took(c, from) {
				return finding{status: Passed, at: ended(c), hold: last, reason: fmt.Sprintf("%s took %s from %s (%s).", name, count(c.Items, "message"), r.in.name(from), c.Operation)}
			}
		}
		return finding{}
	}
	if !r.in.starts(from, node) {
		return finding{}
	}
	if calls := r.callsOf(node, ""); len(calls) > 0 {
		return finding{status: Passed, at: calls[0].At, hold: last, reason: fmt.Sprintf("%s ran: it made the call %s.", name, calls[0].Operation)}
	}
	if len(r.logOf(ctx, node)) > 0 {
		return finding{status: Passed, at: time.Now(), hold: true, reason: name + " ran: it wrote to its log."}
	}
	return finding{}
}

// isLast reports whether node is where the path ends, so that no later hop would show that it failed.
func (r *run) isLast(node string) bool {
	return slices.Contains(r.groups[len(r.groups)-1], node)
}

// seenBehind reports whether something was seen behind hop i that can only be there because that hop worked.
func (r *run) seenBehind(ctx context.Context, i int) bool {
	for j := i + 1; j < len(r.res.Hops); j++ {
		h := r.res.Hops[j]
		if r.group[j] == r.group[i] || r.group[j] == r.group[i]+1 && h.From != r.res.Hops[i].To || h.Status != "" {
			continue
		}
		if r.seen(ctx, h.From, h.To).status == Passed {
			return true
		}
	}
	return false
}

// wrong finds the problem because of which a hop does not work, or nil. f is what was seen of the hop, and over is true when nobody waits
// for more.
func (r *run) wrong(ctx context.Context, from, to string, f finding, over bool) *traffic.Problem {
	if r.in.Evidence == nil {
		return nil
	}
	if r.in.linked(from) {
		if p := r.refused(ctx, from, to); p != nil {
			return p
		}
	}
	if f.status == Passed {
		if f.hold {
			return r.broken(ctx, to, over)
		}
		return nil
	}
	if r.in.linked(from) {
		if p := r.broken(ctx, from, over); p != nil && (r.got[from] || p.Kind == traffic.KindStopped) {
			return p
		}
	}
	if !r.in.linked(to) || r.in.idle(to) {
		return nil
	}
	if p := r.refused(ctx, to, from); p != nil {
		return p
	}
	// An error in the log of a part of which nobody can say whether it got the test may be about anything.
	watched := r.watched(from, to)
	if p := r.broken(ctx, to, over && watched); p != nil && (watched || p.Kind == traffic.KindStopped) {
		return p
	}
	return nil
}

// refused is the problem that the calls of a part about another one have, or nil.
func (r *run) refused(ctx context.Context, node, about string) *traffic.Problem {
	calls := r.callsOf(node, about)
	if len(calls) == 0 || traffic.Diagnose(traffic.Facts{Node: node, Name: r.in.name, Calls: calls}) == nil {
		return nil
	}
	return r.diagnose(ctx, node, calls)
}

// broken is the problem that a part has with itself, or nil. An error in the log of a function ends its run. An app goes on after most of
// them, so there it counts only when the time is over.
func (r *run) broken(ctx context.Context, node string, over bool) *traffic.Problem {
	p := r.diagnose(ctx, node, r.callsOf(node, ""))
	if p == nil || p.Kind == traffic.KindStopped || over {
		return p
	}
	if _, wrote := traffic.ErrorLine(p.Log); wrote && r.in.function(node) {
		return p
	}
	return nil
}

func (r *run) diagnose(ctx context.Context, node string, calls []traffic.Call) *traffic.Problem {
	stop := r.in.Evidence.Stopped(ctx, node)
	return traffic.Diagnose(traffic.Facts{Node: node, Name: r.in.name, Stop: stop, Calls: calls, Log: r.lastWords(ctx, node, stop, r.logOf(ctx, node)), At: time.Now().UTC()})
}

// lastWords is the log of a part. One that had stopped before the test wrote nothing since then, and what it wrote before it ended counts.
func (r *run) lastWords(ctx context.Context, node string, stop *traffic.Stop, log []string) []string {
	if stop == nil || len(log) > 0 {
		return log
	}
	log, _ = r.in.Evidence.LogSince(ctx, node, stop.At.Add(-time.Minute))
	return log
}

// watched reports whether it shows here that a part got to work on what from has for it.
func (r *run) watched(from, to string) bool {
	if r.in.container(to) {
		_, holds := passes[r.in.Types[from]]
		return holds && r.covers(to)
	}
	return r.in.Evidence != nil && r.in.starts(from, to)
}

// wait is how long a hop gets to show something. It is no time at all where nothing could.
func (r *run) wait(from, to string) time.Duration {
	in := r.in
	_, counted := r.before[to]
	reads := in.Evidence != nil && r.emptied(to) // then only what the reader does may show it
	calls := in.linked(from) && r.covers(from) && in.alive(to) && !in.container(to)
	counts := (counted || reads) && (in.linked(from) || passes[in.Types[from]])
	switch {
	case r.deadEnd(from) != "" || in.idle(to) || !calls && !counts && !r.watched(from, to):
		return 0
	case in.Evidence == nil:
		return in.Settle
	case r.watched(from, to), in.function(from) && from != r.entry, !calls && reads:
		return in.SettleLong
	}
	return in.Settle
}

// nothing says what it means that a hop showed nothing in the time it had.
func (r *run) nothing(ctx context.Context, from, to string, waited time.Duration) finding {
	in, name := r.in, r.in.name
	unseen := func(reason string) finding { return finding{status: CantTestLocally, reason: reason} }
	failed := func(node string, kind traffic.Kind, reason, says string) finding {
		p := &traffic.Problem{NodeID: node, Kind: kind, Says: says, At: time.Now().UTC()}
		if in.linked(node) {
			p.Log = traffic.Tail(r.logOf(ctx, node))
		}
		return finding{status: Failed, reason: reason, problem: p}
	}
	was, counted := r.before[to]
	last := was
	if counted {
		if n, err := in.Counter.Count(ctx, in.Targets[to]); err == nil {
			last = n
		}
	}
	switch root := r.deadEnd(from); {
	case root != "":
		return unseen("The test does not get this far here: nothing comes out of " + root + ".")
	case in.idle(to):
		return unseen("The code of " + name(to) + " runs in a container here, and nothing starts it there. It is started where it can run as a function: on a Floci server of your own that has access to Docker.")
	case r.watched(from, to):
		return r.notTaken(ctx, from, to, waited, unseen, failed)
	case in.linked(from) && r.covers(from) && in.alive(to) && !in.container(to):
		if !r.got[from] && !(in.function(from) && len(r.callsOf(from, ""))+len(r.logOf(ctx, from)) > 0) {
			return unseen("Nothing here shows that " + name(from) + " got the test, so its call to " + name(to) + " is not missed.")
		}
		says := fmt.Sprintf("%s ran and made no call to %s in %s. If this test should cause one, look at %s.", name(from), name(to), waited, name(from))
		c := r.elsewhere(from)
		if c != nil && !counted {
			return unseen(fmt.Sprintf("%s made the call %s about %s, and nothing here shows whether that is %s.", name(from), c.Operation, cmp.Or(c.Resource, "something"), name(to)))
		}
		wrote := lastLine(r.logOf(ctx, from))
		if wrote != "" { // it often says why, so it comes first
			says = fmt.Sprintf("%s wrote \"%s\" and made no call to %s in %s.", name(from), wrote, name(to), waited)
		}
		if c != nil {
			wrote = ""
			says = fmt.Sprintf("%s made the call %s about %s, and none to %s in %s.", name(from), c.Operation, cmp.Or(c.Resource, "something else"), name(to), waited)
		}
		f := failed(from, traffic.KindNoCall, says, says)
		f.problem.Detail = wrote
		return f
	case !counted || !in.linked(from) && !passes[in.Types[from]]:
		return unseen(in.cantTest(from, to))
	}
	// Only a count could have shown it.
	switch {
	case r.emptied(to): // an empty queue says nothing when somebody empties it
		return unseen(fmt.Sprintf("%s holds %d after %s. %s takes its messages as they arrive, so that does not say whether the %s reached it.", name(to), last, waited, name(r.takers(to)[0]), r.what()))
	case in.function(from) && from != r.entry: // its first start can take longer than anyone waits here
		return unseen(fmt.Sprintf("%s still holds %d after %s. %s runs as a function, and the first start of one can take longer than that.", name(to), last, waited, name(from)))
	case !in.linked(from) && !r.got[from], in.linked(from) && !r.got[from] && !r.today:
		return unseen(fmt.Sprintf("%s still holds %d after %s, and nothing here shows that %s got the test.", name(to), last, waited, name(from)))
	case !in.linked(from):
		says := fmt.Sprintf("%s took the message, and nothing came to %s in %s. Look at what %s passes on to it.", name(from), name(to), waited, name(from))
		return failed(from, traffic.KindNoCall, says, says)
	}
	return failed(from, traffic.KindNoCall, fmt.Sprintf("%s still holds %d after %s, so the %s left no trace there.", name(to), last, waited, r.what()),
		fmt.Sprintf("%s ran, and nothing came to %s in %s. If this test should put something there, look at %s.", name(from), name(to), waited, name(from)))
}

// lastLine is the last line of a log with something in it, short enough for a sentence.
func lastLine(log []string) string {
	for _, line := range slices.Backward(log) {
		if line = strings.Join(strings.Fields(traffic.Plain(line)), " "); line != "" {
			if cut := []rune(line); len(cut) > 200 {
				line = string(cut[:200]) + "..."
			}
			return line
		}
	}
	return ""
}

// notTaken says what it means that linked code showed no sign of having got what from has for it.
func (r *run) notTaken(ctx context.Context, from, to string, waited time.Duration, unseen func(string) finding, failed func(string, traffic.Kind, string, string) finding) finding {
	a, b := r.in.name(from), r.in.name(to)
	if was, ok := r.before[from]; ok && r.in.Types[from] == "aws_sqs_queue" {
		n, err := r.in.Counter.Count(ctx, r.in.Targets[from])
		switch {
		case err != nil:
			return unseen(r.in.cantTest(from, to))
		case n > was:
			says := fmt.Sprintf("%s did not take the message that lies in %s, in %s.", b, a, waited)
			return failed(to, traffic.KindNotTaken, says, says)
		}
		return unseen(fmt.Sprintf("No message lies in %s any more, and nothing here shows that %s took it.", a, b))
	}
	if !r.got[from] {
		return unseen("Nothing here shows that " + a + " got the test, so " + b + " may have had nothing to do.")
	}
	if !r.covers(to) {
		return unseen(r.in.cantTest(from, to))
	}
	if slices.ContainsFunc(r.callsOf(to, ""), func(c traffic.Call) bool { return c.Unread && (c.To == from || c.To == "") }) {
		return unseen(fmt.Sprintf("%s got answers that Preflight cannot read, so nothing here shows whether it took the message from %s.", b, a))
	}
	says := fmt.Sprintf("%s showed no sign of a start in %s after %s got the message: it made no call and wrote nothing to its log.", b, waited, a)
	if r.in.container(to) {
		says = fmt.Sprintf("%s did not take the message that %s got, in %s.", b, a, waited)
	}
	return failed(to, traffic.KindNotTaken, says, says)
}

// judge says what the answer of the entry means, with the problem when it means one.
func (r *run) judge(ctx context.Context, a Answer) (Entry, *traffic.Problem) {
	name, q := r.in.name(r.entry), r.in.Request
	e := Entry{NodeID: r.entry, Status: Failed, MeasuredMs: &a.Ms}
	if r.in.Message {
		if a.Refusal == "" && a.NoAnswer == "" {
			e.Status, e.Reason = Passed, name+" took "+count(a.Taken, "message")+"."
			return e, nil
		}
		p := &traffic.Problem{NodeID: r.entry, Kind: traffic.KindRefused, Detail: a.Refusal, At: time.Now().UTC(),
			Says: name + " did not accept the message: " + strings.TrimSuffix(a.Refusal, ".") + ". Look at what was sent, not at " + name + "."}
		switch {
		case a.NoAnswer != "":
			p.Kind, p.Detail, p.Says = traffic.KindNoAnswer, a.NoAnswer, name+" did not answer: "+a.NoAnswer
		case a.Busy || a.Status >= 500:
			p.Kind, p.Says = traffic.KindService, name+" could not take the message: "+a.Refusal
		}
		e.Reason = p.Says
		if a.Taken > 0 {
			e.Reason += " It took " + count(a.Taken, "message") + " before that."
		}
		return e, p
	}
	switch {
	case a.NoAnswer != "":
		e.Reason = name + " did not answer: " + a.NoAnswer
	case a.Broke:
		e.Reason = name + " ran and failed."
		if line, ok := traffic.ErrorLine(a.Log); ok {
			e.Reason = name + " failed: " + line
		}
	case a.Wrong != "":
		e.Reason = name + " " + a.Wrong + "."
	case a.Status == 0:
		e.Status, e.Reason = Passed, name+" ran without an error."
		return e, nil
	default:
		e.Reason = fmt.Sprintf("%s answered %s %s with %d.", name, q.Method, q.Path, a.Status)
		if a.Status >= 200 && a.Status < 400 {
			e.Status = Passed
			return e, nil
		}
		if a.Said != "" {
			e.Reason = strings.TrimSuffix(e.Reason, ".") + ": " + a.Said
		}
	}
	p := traffic.Diagnose(r.factsOfEntry(ctx, a))
	if p == nil || a.Wrong != "" && p.Kind == traffic.KindError {
		p = &traffic.Problem{NodeID: r.entry, Kind: traffic.KindError, Says: e.Reason, Log: a.Log, At: time.Now().UTC()}
	}
	return e, p
}

// factsOfEntry are what is known about the part that did not do what was asked. Its log can be a moment behind its answer.
func (r *run) factsOfEntry(ctx context.Context, a Answer) traffic.Facts {
	f := traffic.Facts{Node: r.entry, Name: r.in.name, Status: a.Status, NoAnswer: a.NoAnswer, Said: a.Said, Log: a.Log, At: time.Now().UTC()}
	if a.Broke || a.Wrong != "" {
		f.Status = 0
	}
	if r.in.Evidence == nil {
		return f
	}
	for until := time.Now().Add(logGrace); ; {
		f.Stop, f.Calls, f.Log = r.in.Evidence.Stopped(ctx, r.entry), r.callsOf(r.entry, ""), r.logOf(ctx, r.entry)
		_, wrote := traffic.ErrorLine(f.Log)
		if wrote || f.Stop != nil || a.Status >= 400 && a.Status < 500 || a.Wrong != "" || !time.Now().Before(until) {
			if !wrote {
				f.Log = append(f.Log, a.Log...)
			}
			f.Log = r.lastWords(ctx, r.entry, f.Stop, f.Log)
			return f
		}
		select {
		case <-time.After(r.in.Poll):
		case <-ctx.Done():
			return f
		}
	}
}
