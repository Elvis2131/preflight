package journeyrun_test

// A test blames nobody for what it cannot know: what the code does not connect, what a part does by itself, what was there before, and
// what a function that is still at work has not done yet.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"preflight/validate/journeyrun"
	"preflight/validate/traffic"
)

const ms = time.Millisecond

// A topic, a bucket and IoT Core in front of a function get nothing in the code that passes their messages on.
func TestRun_WhatTheCodeDoesNotConnectIsNotMissed(t *testing.T) {
	fn := map[string][]string{"writer": {"stream"}, "worker": {"queue"}}
	for name, c := range map[string]struct {
		w     world
		path  []string
		entry string
		wired map[string][]string
		want  want
	}{
		"a bucket and a function": {world{}, []string{"uploads", "writer", "positions"}, "uploads", nil,
			want{hops: "unseen unseen", outcome: traffic.OutcomeUnclear, within: time.Second,
				says:    "Uploads took 1 message. Nothing here passes messages on from Uploads to Position writer. That takes a notification, and Preflight does not write one yet.",
				reasons: []string{"The test does not get this far here: nothing passes messages on to Position writer."}}},
		"IoT Core and a function": {world{}, []string{"iot", "writer", "positions"}, "iot", nil,
			want{hops: "unseen unseen", outcome: traffic.OutcomeUnclear, within: time.Second,
				says: "Vehicle gateway took 1 message. Nothing here passes messages on from Vehicle gateway to Position writer. That takes a rule, and Preflight does not write that one yet."}},
		"a topic and a queue": {world{}, []string{"topic", "queue", "worker"}, "topic", nil,
			want{hops: "unseen unseen", outcome: traffic.OutcomeUnclear, within: time.Second,
				says: "Alerts took 1 message. Nothing here passes messages on from Alerts to Orders queue. That takes a subscription, and Preflight does not write one yet."}},
		"an app, a topic and a queue": {world{calls: []traffic.Call{went(20, "api", "topic", "Publish", 1)}}, []string{"internet", "api", "topic", "queue", "worker"}, "api", nil,
			want{hops: "passed passed unseen unseen", outcome: traffic.OutcomePassed, within: 2 * time.Second,
				says:    "It works as far as can be seen here: the test reached Alerts in 20 ms on this computer. 2 of 4 arrows cannot be seen here.",
				reasons: []string{"Nothing here passes messages on from Alerts to Orders queue. That takes a subscription, and Preflight does not write one yet."}}},
		"a queue that got something from somebody else": {world{counts: map[string][]time.Duration{"queue": {50 * ms}}}, []string{"topic", "queue"}, "topic", nil,
			want{hops: "unseen", outcome: traffic.OutcomeUnclear, within: time.Second,
				says: "Alerts took 1 message. Nothing here passes messages on from Alerts to Orders queue. That takes a subscription, and Preflight does not write one yet."}},
		"a bus with a rule": {world{counts: map[string][]time.Duration{"queue": {50 * ms}}}, []string{"bus", "queue"}, "bus", map[string][]string{"bus": {"queue"}},
			want{hops: "passed", outcome: traffic.OutcomePassed, says: "It works: the test reached Orders queue in 200 ms on this computer."}},
		"a bus with a rule that lets nothing through": {world{}, []string{"bus", "failed"}, "bus", map[string][]string{"bus": {"failed"}},
			want{hops: "failed", outcome: traffic.OutcomeStopped, culprit: "bus no_call", within: 6 * time.Second,
				says: "Stopped at Fleet events, which took the message, and nothing came to Failed alerts in 5s. Look at what Fleet events passes on to it."}},
		"a bus with a rule for another part": {world{}, []string{"bus", "queue"}, "bus", map[string][]string{"bus": {"stream"}},
			want{hops: "unseen", outcome: traffic.OutcomeUnclear, within: time.Second,
				says: "Fleet events took 1 message. Nothing here passes messages on from Fleet events to Orders queue. That takes a rule, and the local environment has none."}},
		"a bucket that an app looks into": {world{calls: []traffic.Call{reads(went(500, "api", "uploads", "GetObject", 1))}}, []string{"uploads", "api"}, "uploads", nil,
			want{hops: "unseen", outcome: traffic.OutcomeUnclear, within: time.Second, says: "Uploads took 1 message, and what comes after it cannot be seen here."}},
	} {
		t.Run(name, func(t *testing.T) {
			c.w.covered = map[string]bool{"writer": true, "worker": true, "api": true}
			in := c.w.input("message", c.path...)
			in.Entry, in.Functions, in.Wired, in.Apps = c.entry, fn, c.wired, map[string]string{"api": "c-api"}
			in.Message, c.w.answer = c.entry != "api", journeyrun.Answer{Status: 200, Taken: 1}
			in.Request = journeyrun.Request{Method: "POST", Path: "/"}
			res, took := play(t, &c.w, in)
			check(t, res, took, c.want)
		})
	}
}

// An app that reads a table does that by itself, so it proves nothing about what fills the table.
func TestRun_ReadingWhatIsStoredProvesNothing(t *testing.T) {
	scans := []traffic.Call{reads(went(100, "api", "positions", "Scan", 12)), reads(went(1100, "api", "positions", "Scan", 12)), reads(went(2100, "api", "positions", "Scan", 12))}
	dashboard := func(w *world) journeyrun.Input {
		in := w.fleet()
		in.Journey.Path = append(in.Journey.Path, "api")
		in.Apps = map[string]string{"api": "c-api"}
		return in
	}
	w := &world{covered: map[string]bool{"writer": true, "api": true}, counts: map[string][]time.Duration{"telemetry": {20 * ms}}, calls: scans,
		log: map[string][]line{"writer": {{2000 * ms, "[ERROR] KeyError: 'lat'"}}}}
	res, took := play(t, w, dashboard(w))
	check(t, res, took, want{hops: "passed passed failed !failed !failed", outcome: traffic.OutcomeStopped, culprit: "writer error", within: 4 * time.Second,
		says: "Stopped at Position writer, which failed: KeyError: 'lat'"})

	w = &world{covered: map[string]bool{"writer": true, "api": true}, calls: scans}
	res, took = play(t, w, dashboard(w))
	check(t, res, took, want{hops: "passed failed !failed !failed !failed", outcome: traffic.OutcomeStopped, culprit: "iot no_call", within: 6 * time.Second,
		says: "Stopped at Vehicle gateway, which took the message, and nothing came to Telemetry stream in 5s. Look at what Vehicle gateway passes on to it."})

	// The order was never written. What another app reads there is not it, and the table is no queue that somebody empties.
	w = &world{covered: map[string]bool{"api": true, "worker": true}, calls: []traffic.Call{went(20, "api", "", "PutLogEvents", 1), reads(went(100, "worker", "orders", "Scan", 5))}}
	in := w.orders()
	in.Apps["worker"], w.answer = "c-worker", journeyrun.Answer{Status: 200, Ms: 40}
	res, took = play(t, w, in)
	check(t, res, took, want{hops: "unseen unseen unseen failed", outcome: traffic.OutcomeStopped, culprit: "api no_call", within: 6 * time.Second,
		says: "Stopped at Orders API, which made the call PutLogEvents about something else, and none to Orders table in 5s."})
}

func TestRun_ALineWithTheWordErrorIsNoFailure(t *testing.T) {
	for _, text := range []string{"batch done without error", "batch done records=1 error=0", `{"level":"INFO","message":"batch done","error":null}`} {
		for _, stores := range []bool{true, false} {
			w := &world{covered: map[string]bool{"writer": true}, counts: map[string][]time.Duration{"telemetry": {20 * ms}}, log: map[string][]line{"writer": {{1000 * ms, text}}}}
			c := want{hops: "passed passed passed failed", outcome: traffic.OutcomeStopped, culprit: "writer no_call",
				says: "Stopped at Position writer, which wrote \"" + strings.TrimSuffix(traffic.Plain(text), ".") + "\" and made no call to Positions in 30s."}
			if stores {
				w.calls = []traffic.Call{went(2500, "writer", "positions", "PutItem", 1)}
				c = want{hops: "passed passed passed passed", outcome: traffic.OutcomePassed, says: "It works: the test reached Positions in 2500 ms on this computer."}
			}
			res, took := play(t, w, w.fleet())
			check(t, res, took, c)
		}
	}
	// The same for a function at the end of the path.
	w := &world{covered: map[string]bool{"writer": true}, counts: map[string][]time.Duration{"telemetry": {20 * ms}}, log: map[string][]line{"writer": {{1000 * ms, "batch done records=1 error=0"}}}}
	in := w.fleet()
	in.Journey.Path = in.Journey.Path[:4]
	res, took := play(t, w, in)
	check(t, res, took, want{hops: "passed passed passed", outcome: traffic.OutcomePassed, says: "It works: the test reached Position writer in 1000 ms on this computer."})
}

// Nobody waits for anything on a step that cannot be seen, so nothing is missing there either.
func TestRun_WhatAnAppWritesDoesNotStopAStepThatNobodySees(t *testing.T) {
	const unclear = "Orders API answered POST /orders with 200, and what comes after it cannot be seen here."
	for name, c := range map[string]struct {
		w    world
		want want
	}{
		"a line with an error":  {world{log: map[string][]line{"api": {{20 * ms, "[error] redis is not there, going on without it"}}}}, want{hops: "passed unseen", outcome: traffic.OutcomeUnclear, says: unclear}},
		"an error with a name":  {world{log: map[string][]line{"api": {{20 * ms, "redis.exceptions.ConnectionError: Error 111 connecting to cache:6379"}}}}, want{hops: "passed unseen", outcome: traffic.OutcomeUnclear, says: unclear}},
		"a poll that is failed": {world{calls: []traffic.Call{refused(reads(went(20, "api", "failed", "ReceiveMessage", 0)), 400, "AccessDenied", "no")}}, want{hops: "passed unseen", outcome: traffic.OutcomeUnclear, says: unclear}},
		"it ended": {world{stops: map[string]time.Duration{"api": 0}}, want{hops: "passed failed", outcome: traffic.OutcomeStopped, culprit: "api stopped",
			says: "Stopped at Orders API, which stopped with exit code 1."}},
	} {
		t.Run(name, func(t *testing.T) {
			c.w.covered = map[string]bool{"api": true}
			in := c.w.orders()
			in.Journey.Path, c.w.answer = []string{"internet", "api", "cache"}, journeyrun.Answer{Status: 200, Ms: 50}
			c.want.within = time.Second
			res, took := play(t, &c.w, in)
			check(t, res, took, c.want)
		})
	}
}

const alsoOthers = " Other traffic is running too, and what was seen may be from that."

func TestRun_OtherTrafficOnThePath(t *testing.T) {
	arrives := map[string][]time.Duration{"telemetry": {20 * ms}}
	const keyError = "[ERROR] KeyError: 'lat'"
	var again []line // Floci gives the function the same records until it takes them
	for at := -20 * time.Second; at < 80*time.Second; at += time.Second {
		again = append(again, line{at, keyError})
	}
	busy := []traffic.Call{went(-3000, "writer", "positions", "PutItem", 1), went(300, "writer", "positions", "PutItem", 1)}
	const stuck = " It had this error before the test too, so it may still be busy with an earlier message."
	var noTable []traffic.Call // the code names a table that is not there, and fails with it
	var noTableLog []line
	for at := int64(-8000); at < 20000; at += 1000 {
		c := refused(went(at, "writer", "", "PutItem", 0), 400, "ResourceNotFoundException", "Requested resource not found")
		c.Service, c.Resource = "dynamodb", "positions-old"
		noTable, noTableLog = append(noTable, c), append(noTableLog, line{time.Duration(at) * ms, "[ERROR] ResourceNotFoundException: Requested resource not found"})
	}
	for name, c := range map[string]struct {
		w    world
		want want
	}{
		"it goes well": {world{calls: busy}, want{hops: "passed passed passed passed", outcome: traffic.OutcomePassed, within: 5 * time.Second,
			says: "It works: the test reached Positions in 300 ms on this computer." + alsoOthers}},
		"it fails after the message of somebody else was stored": {world{calls: busy, log: map[string][]line{"writer": {{1500 * ms, keyError}}}},
			want{hops: "passed passed passed failed", outcome: traffic.OutcomeStopped, culprit: "writer error", within: 5 * time.Second,
				says: "Stopped at Position writer, which failed: KeyError: 'lat'." + alsoOthers}},
		"it has an earlier message that it fails on": {world{log: map[string][]line{"writer": again}},
			want{hops: "passed passed unseen !failed", outcome: traffic.OutcomeStopped, culprit: "writer error", within: 10 * time.Second,
				says: "Stopped at Position writer, which failed: KeyError: 'lat'." + stuck, reasons: []string{"Position writer failed: KeyError: 'lat'." + stuck}}},
		"it goes on asking for a table that is not there": {world{calls: noTable, log: map[string][]line{"writer": noTableLog}},
			want{hops: "passed passed unseen !failed", outcome: traffic.OutcomeStopped, culprit: "writer refused", within: 10 * time.Second,
				says: "Stopped at Position writer, which made the call PutItem about positions-old, and the local AWS has nothing of that name." + stuck}},
		"it had an earlier message that it failed on, and gets over it": {world{log: map[string][]line{"writer": again[:22]}, calls: []traffic.Call{went(3000, "writer", "positions", "PutItem", 1)}},
			want{hops: "passed passed passed passed", outcome: traffic.OutcomePassed, says: "It works: the test reached Positions in 3000 ms on this computer." + alsoOthers}},
		"it fails on this one too, in another way": {world{log: map[string][]line{"writer": append(slices.Clone(again[:22]), line{3 * time.Second, "[ERROR] ValueError: no time"})}},
			want{hops: "passed passed failed !failed", outcome: traffic.OutcomeStopped, culprit: "writer error", says: "Stopped at Position writer, which failed: ValueError: no time." + alsoOthers}},
		"nobody else": {world{calls: []traffic.Call{went(-30000, "writer", "positions", "PutItem", 1), went(300, "writer", "positions", "PutItem", 1)}},
			want{hops: "passed passed passed passed", outcome: traffic.OutcomePassed, within: time.Second, says: "It works: the test reached Positions in 300 ms on this computer."}},
	} {
		t.Run(name, func(t *testing.T) {
			c.w.covered, c.w.counts = map[string]bool{"writer": true}, arrives
			res, took := play(t, &c.w, c.w.fleet())
			check(t, res, took, c.want)
		})
	}
}

// What the test before this one caused is no other traffic.
func TestRun_TheTestBeforeIsNoOtherTraffic(t *testing.T) {
	past := &journeyrun.Past{}
	synctest.Test(t, func(t *testing.T) {
		stored := []traffic.Call{went(300, "writer", "positions", "PutItem", 1), went(1500, "writer", "positions", "PutItem", 1)}
		run := func(calls []traffic.Call) string {
			w := &world{covered: map[string]bool{"writer": true}, counts: map[string][]time.Duration{"telemetry": {20 * ms}}, calls: calls}
			in := w.fleet()
			in.Past = past
			return journeyrun.Run(t.Context(), in).Says
		}
		first := run(stored)
		time.Sleep(4 * time.Second) // the calls of the first test are 4.0 and 2.8 seconds old
		second := run([]traffic.Call{went(-4000, "writer", "positions", "PutItem", 1), went(-2800, "writer", "positions", "PutItem", 1), went(300, "writer", "positions", "PutItem", 1)})
		time.Sleep(6 * time.Second)
		third := run([]traffic.Call{went(-1000, "writer", "positions", "PutItem", 1), went(300, "writer", "positions", "PutItem", 1)})
		if works := "It works: the test reached Positions in 300 ms on this computer."; first != works || second != works || third != works+alsoOthers {
			t.Errorf("the tests say\n%s\n%s\n%s", first, second, third)
		}
	})
}

// Who sends the same again gets the same answer again. before is what the test 5 s earlier left behind.
func TestRun_SendAgain(t *testing.T) {
	const stuck = " It had this error before the test too, so it may still be busy with an earlier message."
	twice := func(lines ...line) (out []line) {
		for _, l := range lines {
			out = append(out, line{l.after - 5*time.Second, l.text}, l)
		}
		slices.SortFunc(out, func(a, b line) int { return int(a.after - b.after) })
		return out
	}
	calls := func(all ...traffic.Call) (out []traffic.Call) {
		for _, c := range all {
			was := c
			was.Ms -= 5000
			out = append(out, was, c)
		}
		slices.SortFunc(out, func(a, b traffic.Call) int { return int(a.Ms - b.Ms) })
		return out
	}
	app, function := map[string]string{"api": "c-api"}, map[string][]string{"worker": {"queue"}}
	optional := refused(went(200, "writer", "", "GetParameter", 0), 400, "ParameterNotFound", "")
	optional.Service, optional.Resource = "ssm", "/app/optional"
	fails := []line{{300 * ms, "Traceback (most recent call last):"}, {301 * ms, "KeyError: 'ORDERS_TABLE'"}}
	java := reads(went(100, "worker", "stream", "GetRecords", 0))
	java.Unread = true
	var now []line
	for at := -20 * time.Second; at < 80*time.Second; at += 5 * time.Second {
		now = append(now, line{at, "redis.exceptions.ConnectionError: Error 111 connecting to cache:6379"})
	}
	for name, c := range map[string]struct {
		w      world
		path   []string
		starts map[string][]string
		apps   map[string]string
		method string
		want   want
	}{
		"an app that takes messages fails": {world{log: map[string][]line{"worker": twice(line{300 * ms, "KeyError: 'lat'"})}, calls: calls(went(50, "api", "queue", "SendMessage", 1), reads(went(200, "worker", "queue", "ReceiveMessage", 1)))},
			[]string{"internet", "api", "queue", "worker", "orders"}, nil, map[string]string{"api": "c-api", "worker": "c-worker"}, "POST",
			want{hops: "passed passed passed unseen", outcome: traffic.OutcomeStopped, culprit: "worker error", within: 15 * time.Second, says: "Stopped at Worker, which failed: KeyError: 'lat'." + stuck}},
		"a function at the end reads something and fails": {world{log: map[string][]line{"worker": twice(line{500 * ms, "[ERROR] KeyError: 'total'"})}, calls: calls(went(50, "api", "queue", "SendMessage", 1), reads(went(300, "worker", "", "GetItem", 1)))},
			[]string{"internet", "api", "queue", "worker"}, function, app, "POST",
			want{hops: "passed passed unseen", outcome: traffic.OutcomeStopped, culprit: "worker error", within: 7 * time.Second, says: "Stopped at Worker, which failed: KeyError: 'total'." + stuck}},
		"a function at the end does well after it failed on an earlier message": {world{log: map[string][]line{"worker": twice(line{500 * ms, "[ERROR] KeyError: 'total'"})}, calls: append(calls(went(50, "api", "queue", "SendMessage", 1), reads(went(300, "worker", "", "GetItem", 1))), reads(went(1300, "worker", "", "GetItem", 1)))},
			[]string{"internet", "api", "queue", "worker"}, function, app, "POST",
			want{hops: "passed passed passed", outcome: traffic.OutcomePassed, within: 5 * time.Second, says: "It works: the test reached Worker in 300 ms on this computer." + alsoOthers}},
		"a function gets a refusal that it counts on": {world{calls: calls(optional, went(400, "writer", "", "PutItem", 1))}, []string{"stream", "writer", "cache"}, map[string][]string{"writer": {"stream"}}, nil, "",
			want{hops: "passed unseen", outcome: traffic.OutcomePassed, within: 2 * time.Second, says: "It works as far as can be seen here: the test reached Position writer in 400 ms on this computer. 1 of 2 arrows cannot be seen here." + alsoOthers}},
		"it does its work a while after that": {world{calls: append(calls(optional), went(8000, "writer", "positions", "PutItem", 1))}, []string{"stream", "writer", "positions"}, map[string][]string{"writer": {"stream"}}, nil, "",
			want{hops: "passed passed", outcome: traffic.OutcomePassed, within: 12 * time.Second, says: "It works: the test reached Positions in 8000 ms on this computer." + alsoOthers}},
		"an app answers and logs why it did nothing, to a GET": {world{log: map[string][]line{"api": twice(fails...)}}, []string{"internet", "api", "orders"}, nil, app, "GET",
			want{hops: "passed failed", outcome: traffic.OutcomeStopped, culprit: "api error", within: 7 * time.Second, says: "Stopped at Orders API, which failed: KeyError: 'ORDERS_TABLE'"}},
		"and to a POST": {world{log: map[string][]line{"api": twice(fails...)}}, []string{"internet", "api", "orders"}, nil, app, "POST",
			want{hops: "passed failed", outcome: traffic.OutcomeStopped, culprit: "api error", within: 7 * time.Second, says: "Stopped at Orders API, which failed: KeyError: 'ORDERS_TABLE'"}},
		"an app that writes an error now and then does its work": {world{log: map[string][]line{"worker": now}, calls: calls(java, went(500, "worker", "orders", "PutItem", 1))}, []string{"stream", "worker", "orders"}, nil, map[string]string{"worker": "c-worker"}, "",
			want{hops: "unseen passed", outcome: traffic.OutcomePassed, within: 2 * time.Second, says: "It works: the test reached Orders table in 500 ms on this computer. 1 of 2 arrows cannot be seen here." + alsoOthers}},
	} {
		t.Run(name, func(t *testing.T) {
			c.w.covered = map[string]bool{"api": true, "worker": true, "writer": true}
			in := c.w.input("again", c.path...)
			in.Functions, in.Apps, in.Entry = c.starts, c.apps, "api"
			in.Request, c.w.answer = journeyrun.Request{Method: c.method, Path: "/orders", Port: 8080, Body: "{}"}, journeyrun.Answer{Status: 200, Ms: 40}
			if c.method == "" {
				in.Entry, in.Message, in.Request, c.w.answer = "stream", true, journeyrun.Request{Messages: []string{"{}"}}, journeyrun.Answer{Status: 200, Taken: 1}
			}
			res, took := play(t, &c.w, in)
			check(t, res, took, c.want)
		})
	}
}

func TestRun_PartsBesideEachOtherShareTheWork(t *testing.T) {
	enough := func(from, to string) string {
		return "Nothing was seen from " + from + " to " + to + ". What is beside it worked, and one of them can be enough."
	}
	for name, c := range map[string]struct {
		w      world
		path   []string
		arrows map[string][]string
		want   want
	}{
		"each has a table of its own": {world{calls: []traffic.Call{went(900, "writer", "positions", "PutItem", 1), went(1000, "worker", "orders", "PutItem", 1)}},
			[]string{"stream", "writer|worker", "positions|orders"}, map[string][]string{"stream": {"writer", "worker"}, "writer": {"positions"}, "worker": {"orders"}},
			want{hops: "passed passed passed passed", outcome: traffic.OutcomePassed, within: 2 * time.Second, says: "It works: the test reached Orders table in 1000 ms on this computer."}},
		"one of two gets the record": {world{calls: []traffic.Call{went(900, "writer", "positions", "PutItem", 1)}},
			[]string{"stream", "writer|worker", "positions"}, map[string][]string{"stream": {"writer", "worker"}, "writer": {"positions"}, "worker": {"positions"}},
			want{hops: "passed unseen passed unseen", outcome: traffic.OutcomePassed, within: 46 * time.Second, says: "It works: the test reached Positions in 900 ms on this computer. 2 of 4 arrows cannot be seen here.",
				reasons: []string{enough("Telemetry stream", "Worker"), "The test does not get this far here: nothing came to Worker."}}},
		"one of two tables gets it": {world{calls: []traffic.Call{went(900, "writer", "positions", "PutItem", 1)}},
			[]string{"stream", "writer", "positions|orders"}, map[string][]string{"stream": {"writer"}, "writer": {"positions", "orders"}},
			want{hops: "passed passed unseen", outcome: traffic.OutcomePassed, within: 46 * time.Second, says: "It works: the test reached Positions in 900 ms on this computer. 1 of 3 arrows cannot be seen here.",
				reasons: []string{enough("Position writer", "Orders table")}}},
		"none of them does anything": {world{}, []string{"stream", "writer|worker", "positions"}, map[string][]string{"stream": {"writer", "worker"}, "writer": {"positions"}, "worker": {"positions"}},
			want{hops: "failed !failed !failed !failed", outcome: traffic.OutcomeStopped, culprit: "writer not_taken", within: 46 * time.Second,
				says: "Stopped at Position writer, which showed no sign of a start in 45s after Telemetry stream got the message: it made no call and wrote nothing to its log."}},
		"one of them fails": {world{calls: []traffic.Call{went(900, "writer", "positions", "PutItem", 1)}, log: map[string][]line{"worker": {{500 * ms, "[ERROR] KeyError: 'lat'"}}}},
			[]string{"stream", "writer|worker", "positions"}, map[string][]string{"stream": {"writer", "worker"}, "writer": {"positions"}, "worker": {"positions"}},
			want{hops: "passed failed passed !failed", outcome: traffic.OutcomeStopped, culprit: "worker error", within: 4 * time.Second, says: "Stopped at Worker, which failed: KeyError: 'lat'"}},
		"no arrow leads there": {world{calls: []traffic.Call{went(900, "writer", "positions", "PutItem", 1)}},
			[]string{"stream", "writer", "orders", "worker"}, map[string][]string{"stream": {"writer"}, "writer": {"positions"}},
			want{hops: "passed unseen unseen", outcome: traffic.OutcomePassed, within: 2 * time.Second, says: "It works as far as can be seen here: the test reached Position writer in 900 ms on this computer. 2 of 3 arrows cannot be seen here.",
				reasons: []string{"The drawing has no arrow from Position writer to Orders table, so nothing is missed there.", "The test does not get this far here: no arrow leads to Orders table."}}},
	} {
		t.Run(name, func(t *testing.T) {
			c.w.covered = map[string]bool{"writer": true, "worker": true}
			in := c.w.input("shared", c.path...)
			in.Entry, in.Message, in.Arrows = "stream", true, c.arrows
			in.Functions, c.w.answer = map[string][]string{"writer": {"stream"}, "worker": {"stream"}}, journeyrun.Answer{Status: 200, Taken: 1}
			res, took := play(t, &c.w, in)
			check(t, res, took, c.want)
		})
	}
}

func TestRun_AFunctionThatIsStillAtWorkIsNotBlamed(t *testing.T) {
	line1 := func(from, every, until time.Duration, text string) (out []line) {
		for at := from; at < until; at += every {
			out = append(out, line{at, text})
		}
		return out
	}
	put := func(at int64) []traffic.Call { return []traffic.Call{went(at, "writer", "positions", "PutItem", 1)} }
	works := func(at int) want {
		return want{hops: "passed passed passed passed", outcome: traffic.OutcomePassed, says: fmt.Sprintf("It works: the test reached Positions in %d ms on this computer.", at)}
	}
	stamped := []line{{1500 * ms, "2026-12-27T10:00:01Z no table"}, {2600 * ms, "2026-12-27T10:00:02Z no table"}, {3700 * ms, "2026-12-27T10:00:03Z no table"}}
	for name, c := range map[string]struct {
		w    world
		want want
	}{
		"it writes the same line while it waits":    {world{log: map[string][]line{"writer": line1(2*time.Second, time.Second, 6*time.Second, "waiting for the database")}, calls: put(6500)}, works(6500)},
		"it writes one line and is silent for 12 s": {world{log: map[string][]line{"writer": {{3 * time.Second, "asking the partner"}}}, calls: put(15000)}, works(15000)},
		"it writes for longer than it may run": {world{log: map[string][]line{"writer": line1(2*time.Second, time.Second, 85*time.Second, "waiting for the database")}},
			want{hops: "passed passed passed failed", outcome: traffic.OutcomeStopped, culprit: "writer no_call", within: 64 * time.Second,
				says: "Stopped at Position writer, which wrote \"waiting for the database\" and made no call to Positions in 60s."}},
		"it is started again and again, and writes the time": {world{log: map[string][]line{"writer": stamped}, anew: map[string]bool{"writer": true}},
			want{hops: "passed passed passed failed", outcome: traffic.OutcomeStopped, culprit: "writer no_call", within: 4 * time.Second,
				says: "Stopped at Position writer, which was started 3 times, wrote \"2026-12-27T10:00:03Z no table\" each time and made no call to Positions."}},
		"its time is over when the test ends": {world{log: map[string][]line{"writer": {{44 * time.Second, "a slow start"}, {62 * time.Second, "still here"}}}},
			want{hops: "passed passed passed unseen", outcome: traffic.OutcomeUnclear, within: 91 * time.Second, says: "The test ran out of time after 1m30s, before Positions showed anything."}},
	} {
		t.Run(name, func(t *testing.T) {
			c.w.covered, c.w.counts = map[string]bool{"writer": true}, map[string][]time.Duration{"telemetry": {20 * ms}}
			res, took := play(t, &c.w, c.w.fleet())
			check(t, res, took, c.want)
		})
	}
}

// While nothing is decided, the person reads what is known so far.
func TestRun_TheStepThatWaitsSaysWhatWasSeenSoFar(t *testing.T) {
	w := &world{covered: map[string]bool{"writer": true}, counts: map[string][]time.Duration{"telemetry": {20 * ms}}, calls: []traffic.Call{went(14000, "writer", "positions", "PutItem", 1)},
		log: map[string][]line{"writer": {{2 * time.Second, "batch of 1"}, {9 * time.Second, "batch done (stored 0)"}}}}
	play(t, w, w.fleet())
	var says []string
	for _, s := range w.states {
		if strings.Contains(s.Says, " so far") && (len(says) == 0 || says[len(says)-1] != s.Says) {
			says = append(says, s.Says)
			if s.Steps[3].Says != s.Says || s.Steps[3].State != traffic.StepRunning {
				t.Errorf("the step says %q", s.Steps[3].Says)
			}
		}
	}
	want := []string{`Step 4 of 4: waiting for Positions. Position writer wrote "batch of 1" so far.`, `Step 4 of 4: waiting for Positions. Position writer wrote "batch done (stored 0)" so far.`}
	if !slices.Equal(says, want) {
		t.Errorf("the person reads\n%s\nwant\n%s", strings.Join(says, "\n"), strings.Join(want, "\n"))
	}
}

func TestRun_ARequestThatOnlyAsksMayBeAnsweredFromMemory(t *testing.T) {
	for name, c := range map[string]struct {
		method string
		status int
		calls  []traffic.Call
		want   want
	}{
		"GET and no call": {"GET", 200, nil, want{hops: "passed unseen unseen", outcome: traffic.OutcomeUnclear, within: 6 * time.Second,
			says: "Orders API answered GET /orders with 200. It made no call to Orders table, so it may have answered from memory.",
			reasons: []string{"Orders API made no call to Orders table, so it may have answered from memory.",
				"The test does not get this far here: Orders API made no call to Orders table."}}},
		"HEAD and no call": {"HEAD", 304, nil, want{hops: "passed unseen unseen", outcome: traffic.OutcomeUnclear, within: 6 * time.Second,
			says: "Orders API answered HEAD /orders with 304. It made no call to Orders table, so it may have answered from memory."}},
		"GET and a call": {"GET", 200, []traffic.Call{reads(went(20, "api", "orders", "Scan", 3))}, want{hops: "passed passed unseen", outcome: traffic.OutcomePassed,
			says: "It works as far as can be seen here: the test reached Orders table in 20 ms on this computer. 1 of 3 arrows cannot be seen here."}},
		"GET and a call that is refused": {"GET", 200, []traffic.Call{refused(reads(went(20, "api", "orders", "Scan", 0)), 400, "ValidationException", "no")},
			want{hops: "passed failed !failed", outcome: traffic.OutcomeStopped, culprit: "api refused", says: "Stopped at Orders API, which made the call Scan, and Orders table refused it: ValidationException: no"}},
		"DELETE and no call": {"DELETE", 204, nil, want{hops: "passed failed !failed", outcome: traffic.OutcomeStopped, culprit: "api no_call", within: 6 * time.Second,
			says: "Stopped at Orders API, which ran and made no call to Orders table in 5s. If this test should cause one, look at Orders API."}},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{covered: map[string]bool{"api": true}, calls: c.calls}
			in := w.orders()
			in.Journey.Path, in.Request.Method, w.answer = []string{"internet", "api", "orders", "cache"}, c.method, journeyrun.Answer{Status: c.status, Ms: 5}
			res, took := play(t, w, in)
			check(t, res, took, c.want)
		})
	}
}

// Where the calls of the code cannot be seen, a table that did not grow says nothing about it.
func TestRun_CodeWhoseCallsAreNotSeenIsNotBlamed(t *testing.T) {
	for _, method := range []string{"GET", "POST"} {
		w := &world{there: map[string]int{"orders": 3}}
		in := w.orders()
		in.Request.Method, w.answer = method, journeyrun.Answer{Status: 200, Ms: 40}
		res, took := play(t, w, in)
		check(t, res, took, want{hops: "unseen unseen unseen unseen", outcome: traffic.OutcomeUnclear, within: 6 * time.Second,
			says:    "Orders API answered " + method + " /orders with 200, and what comes after it cannot be seen here.",
			reasons: []string{"Orders table still holds 3 after 5s, and the calls of Orders API cannot be seen here. It may have read or replaced something there."}})
	}
}

// The container that sends the request needs a while to start. That is no time of the app, and what the app does meanwhile is no evidence.
func TestRun_TheClockBeginsWhenTheRequestLeaves(t *testing.T) {
	for name, c := range map[string]struct {
		call int64
		want want
	}{
		"a call because of the request": {3, want{hops: "unseen unseen unseen passed", outcome: traffic.OutcomePassed,
			says: "It works: the test reached Orders table in 3 ms on this computer. 3 of 4 arrows cannot be seen here."}},
		"a call from before it": {-1200, want{hops: "unseen unseen unseen failed", outcome: traffic.OutcomeStopped, culprit: "api no_call",
			says: "Stopped at Orders API, which ran and made no call to Orders table in 5s. If this test should cause one, look at Orders API."}},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{covered: map[string]bool{"api": true}, lead: 1500 * ms, calls: []traffic.Call{went(c.call, "api", "orders", "PutItem", 1)}}
			in := w.orders()
			w.answer = journeyrun.Answer{Status: 201, Ms: 5}
			res, took := play(t, w, in)
			check(t, res, took, c.want)
		})
	}
}
