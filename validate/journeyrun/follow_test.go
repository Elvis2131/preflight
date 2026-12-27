package journeyrun_test

// The rules by which a test is followed, against a made-up environment whose clock is that of testing/synctest: nothing here really waits.

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"preflight/validate/journeyrun"
	"preflight/validate/traffic"
)

// world is a local environment in which everything happens at a time after the test was sent, or before it when that is below zero.
type world struct {
	covered map[string]bool
	calls   []traffic.Call // Ms is when each is made, in milliseconds after the test was sent
	log     map[string][]line
	anew    map[string]bool // each line of its log is of a new start
	stops   map[string]time.Duration
	counts  map[string][]time.Duration // what is added to a target, by its identifier
	there   map[string]int             // what it held before
	blind   map[string]bool            // targets that cannot be counted
	answer  journeyrun.Answer
	err     error // of the request to a container
	onSend  func()
	lead    time.Duration // that passes before a request leaves

	sent   time.Time // when the test leaves
	left   bool
	asked  int // how often something was sent
	states []traffic.TestState
}

type line struct {
	after time.Duration
	text  string
}

func (w *world) now() time.Duration {
	if w.sent.IsZero() {
		w.sent = time.Now().Add(w.lead)
	}
	if !w.left {
		return min(time.Since(w.sent), -1)
	}
	return time.Since(w.sent)
}

func (w *world) went() {
	w.now()
	if w.lead > 0 {
		time.Sleep(w.lead)
		w.answer.Left = time.Now()
	}
	w.left = true
	w.asked++
	if w.onSend != nil {
		w.onSend()
	}
}

func (w *world) Send(context.Context, string, journeyrun.Request) journeyrun.Answer {
	w.went()
	return w.answer
}

func (w *world) Do(context.Context, string, int, string, string, string) journeyrun.Answer {
	w.went()
	if w.err != nil {
		w.answer.NoAnswer = w.err.Error()
	}
	time.Sleep(time.Duration(w.answer.Ms) * time.Millisecond)
	return w.answer
}

func (w *world) Count(_ context.Context, t journeyrun.Target) (int, error) {
	if w.blind[t.Identifier] {
		return 0, errors.New("no answer")
	}
	n := w.there[t.Identifier]
	for _, at := range w.counts[t.Identifier] {
		if at <= w.now() {
			n++
		}
	}
	return n, nil
}

func (w *world) Covers(node string) bool { return w.covered[node] }

func (w *world) CallsSince(t time.Time) []traffic.Call {
	var out []traffic.Call
	for _, c := range w.calls {
		if after := time.Duration(c.Ms) * time.Millisecond; after <= w.now() && !w.sent.Add(after).Before(t) {
			c.At, c.Ms = w.sent.Add(after), 0
			out = append(out, c)
		}
	}
	return out
}

func (w *world) LogSince(_ context.Context, node string, t time.Time) ([]string, error) {
	var out []string
	for _, l := range w.log[node] {
		if l.after <= w.now() && !w.sent.Add(l.after).Before(t) {
			out = append(out, l.text)
		}
	}
	return out, nil
}

func (w *world) Starts(ctx context.Context, node string, t time.Time) ([]string, error) {
	out, err := w.LogSince(ctx, node, t)
	if !w.anew[node] && len(out) > 1 {
		out = out[len(out)-1:]
	}
	return out, err
}

func (w *world) Stopped(_ context.Context, node string) *traffic.Stop {
	if after, ok := w.stops[node]; ok && after <= w.now() {
		return &traffic.Stop{ExitCode: 1, At: w.sent.Add(after)}
	}
	return nil
}

func (w *world) Show(t traffic.TestState) { w.states = append(w.states, t) }

func (w *world) input(id string, path ...string) journeyrun.Input {
	return journeyrun.Input{Journey: journeyrun.Journey{ID: id, Path: path}, Coverage: cov, Prober: w, Sender: w, Counter: w, Evidence: w,
		Labels: map[string]string{"iot": "Vehicle gateway", "stream": "Telemetry stream", "writer": "Position writer", "positions": "Positions",
			"dns": "Orders DNS", "lb": "Load balancer", "api": "Orders API", "orders": "Orders table", "queue": "Orders queue", "worker": "Worker",
			"bus": "Fleet events", "uploads": "Uploads", "geo": "Geofences", "topic": "Alerts", "cache": "Live cache", "failed": "Failed alerts"},
		Types: map[string]string{"iot": "aws_iot_topic_rule", "stream": "aws_kinesis_stream", "writer": "aws_lambda_function", "positions": "aws_dynamodb_table",
			"dns": "aws_route53_record", "lb": "aws_lb", "api": "aws_ecs_service", "orders": "aws_dynamodb_table", "queue": "aws_sqs_queue", "worker": "aws_ecs_service",
			"bus": "aws_cloudwatch_event_bus", "uploads": "aws_s3_bucket", "topic": "aws_sns_topic", "cache": "aws_elasticache_replication_group", "failed": "aws_sqs_queue"},
		Targets: map[string]journeyrun.Target{"stream": {Type: "aws_kinesis_stream", Identifier: "telemetry"}, "positions": {Type: "aws_dynamodb_table", Identifier: "positions"},
			"orders": {Type: "aws_dynamodb_table", Identifier: "orders"}, "queue": {Type: "aws_sqs_queue", Identifier: "queue"}, "failed": {Type: "aws_sqs_queue", Identifier: "failed"}},
	}
}

// fleet is the path of a position: a message into IoT Core, a stream, a function, a table.
func (w *world) fleet() journeyrun.Input {
	in := w.input("position", "internet", "iot", "stream", "writer", "positions")
	in.Entry, in.Message = "iot", true
	in.Request = journeyrun.Request{Topic: "fleet/V-001/telemetry", Messages: []string{"{}"}}
	in.Functions, in.Wired = map[string][]string{"writer": {"stream"}}, map[string][]string{"iot": {"stream"}}
	w.answer = journeyrun.Answer{Status: 200, Ms: 4, Taken: 1}
	return in
}

// orders is the path of an order: a request past a name and a load balancer to an app, which writes to a table.
func (w *world) orders() journeyrun.Input {
	in := w.input("order", "internet", "dns", "lb", "api", "orders")
	in.Entry = "api"
	in.Request = journeyrun.Request{Method: "POST", Path: "/orders", Port: 8080, Body: "{}"}
	in.Apps = map[string]string{"api": "c-api"}
	return in
}

// went is a call as the environment saw it, at ms after the test was sent.
func went(ms int64, from, to, operation string, items int) traffic.Call {
	return traffic.Call{Ms: ms, From: from, To: to, Service: "aws", Operation: operation, Resource: to, Items: items, Status: 200}
}

func refused(c traffic.Call, status int, kind, text string) traffic.Call {
	c.Status, c.ErrorType, c.ErrorText = status, kind, text
	return c
}

func reads(c traffic.Call) traffic.Call { c.Reads = true; return c }

// play runs a test in the made-up environment and gives its result and how long it took there. It holds for every test that the feed hears
// of the start, of an end, and always of the same test.
func play(t *testing.T, w *world, in journeyrun.Input) (res journeyrun.Result, took time.Duration) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		res = journeyrun.Run(t.Context(), in)
		took = time.Since(began)
	})
	if in.Evidence == nil {
		return res, took
	}
	first, last := w.states[0], w.states[len(w.states)-1]
	for _, s := range w.states {
		if s.ID == "" || s.ID != first.ID || s.JourneyID != in.Journey.ID || s.Says == "" || len(s.Steps) != len(res.Hops) || !s.StartedAt.Equal(res.StartedAt) {
			t.Errorf("a state of the test on the feed: %+v", s)
		}
	}
	if first.Outcome != traffic.OutcomeRunning || last.Outcome != res.Outcome || last.Says != res.Says || last.Culprit != res.Culprit {
		t.Errorf("the feed began with %q and ended with %q %q, and the result is %q %q", first.Outcome, last.Outcome, last.Says, res.Outcome, res.Says)
	}
	for i, h := range res.Hops {
		want := map[journeyrun.Status]traffic.StepState{journeyrun.Passed: traffic.StepPassed, journeyrun.Failed: traffic.StepFailed, journeyrun.CantTestLocally: traffic.StepUnseen}[h.Status]
		if h.NotReached {
			want = traffic.StepNotReached
		}
		if s := last.Steps[i]; s.State != want || s.Reason != h.Reason || h.Reason == "" {
			t.Errorf("%s -> %s is %s %q and on the feed %s %q", h.From, h.To, h.Status, h.Reason, s.State, s.Reason)
		}
	}
	if res.Outcome == traffic.OutcomeStopped && (res.Culprit == nil || res.Culprit.NodeID == "" || res.Culprit.At.IsZero()) {
		t.Errorf("it stopped and the culprit is %+v", res.Culprit)
	}
	if took > 95*time.Second {
		t.Errorf("it took %s", took)
	}
	return res, took
}

// short is a result in few words: the status of each hop, with ! for one that was not reached.
func short(res journeyrun.Result) string {
	var out []string
	for _, h := range res.Hops {
		s := map[journeyrun.Status]string{journeyrun.Passed: "passed", journeyrun.Failed: "failed", journeyrun.CantTestLocally: "unseen"}[h.Status]
		if h.NotReached {
			s = "!" + s
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

type want struct {
	hops    string
	outcome traffic.Outcome
	says    string
	culprit string // node and kind
	seenBy  string
	log     string        // something in the log of the culprit
	detail  string        // of the culprit, when it matters
	reasons []string      // some of the reasons, in any order
	within  time.Duration // that it may take
}

func check(t *testing.T, res journeyrun.Result, took time.Duration, w want) {
	t.Helper()
	if got := short(res); got != w.hops || res.Outcome != w.outcome || res.Says != w.says {
		t.Errorf("got  %s, %s: %s\nwant %s, %s: %s", got, res.Outcome, res.Says, w.hops, w.outcome, w.says)
	}
	culprit, seenBy, log, all := "", "", "", ""
	if c := res.Culprit; c != nil {
		culprit, seenBy, log = c.NodeID+" "+string(c.Kind), c.SeenBy, strings.Join(c.Log, "\n")
	}
	if culprit != w.culprit || seenBy != w.seenBy || !strings.Contains(log, w.log) {
		t.Errorf("culprit %q seen by %q with the log %q; want %q, %q, %q", culprit, seenBy, log, w.culprit, w.seenBy, w.log)
	}
	if w.detail != "" && (res.Culprit == nil || res.Culprit.Detail != w.detail) {
		t.Errorf("culprit %+v, want the detail %q", res.Culprit, w.detail)
	}
	for _, h := range res.Hops {
		all += h.Reason + "\n"
	}
	for _, reason := range w.reasons {
		if !strings.Contains(all, reason+"\n") {
			t.Errorf("no hop says %q:\n%s", reason, all)
		}
	}
	if w.within > 0 && took > w.within {
		t.Errorf("it took %s, want at most %s", took, w.within)
	}
}

func TestRun_FollowsAPositionThroughTheFleet(t *testing.T) {
	arrives := map[string][]time.Duration{"telemetry": {20 * ms}}
	keyError := []line{{2000 * ms, "[ERROR] KeyError: 'lat'"}, {2000 * ms, "Traceback (most recent call last):"}, {2001 * ms, `  File "/var/task/app.py", line 27, in handler`}}
	var again []line
	for at := 1500 * ms; at < 40*time.Second; at += 1100 * ms {
		again = append(again, line{at, "Missing in the environment: POSITIONS_TABLE"})
	}
	for name, c := range map[string]struct {
		w    world
		want want
	}{
		"all is well": {world{counts: arrives, covered: map[string]bool{"writer": true}, log: map[string][]line{"writer": {{3100 * ms, "batch done"}}},
			calls: []traffic.Call{went(3000, "writer", "positions", "PutItem", 1)}},
			want{hops: "passed passed passed passed", outcome: traffic.OutcomePassed, within: 4 * time.Second,
				says: "It works: the test reached Positions in 3000 ms on this computer.",
				reasons: []string{"Vehicle gateway took 1 message.", "Telemetry stream got 1 new record after the message.", "Position writer ran: it made the call PutItem.",
					"Position writer passed 1 item on to Positions (PutItem)."}}},
		"its code fails": {world{counts: arrives, covered: map[string]bool{"writer": true}, log: map[string][]line{"writer": keyError}},
			want{hops: "passed passed failed !failed", outcome: traffic.OutcomeStopped, culprit: "writer error", log: "line 27, in handler", within: 4 * time.Second,
				says: "Stopped at Position writer, which failed: KeyError: 'lat'", reasons: []string{"The test stopped at Position writer."}}},
		"its code fails a moment after it said that it began": {world{counts: arrives, covered: map[string]bool{"writer": true},
			log: map[string][]line{"writer": append([]line{{1500 * ms, "got a batch"}}, keyError...)}},
			want{hops: "passed passed failed !failed", outcome: traffic.OutcomeStopped, culprit: "writer error", within: 4 * time.Second,
				says: "Stopped at Position writer, which failed: KeyError: 'lat'"}},
		"the table refuses": {world{counts: arrives, covered: map[string]bool{"writer": true}, log: map[string][]line{"writer": {{3100 * ms, "[ERROR] ClientError: An error occurred (ValidationException)"}}},
			calls: []traffic.Call{refused(went(3000, "writer", "positions", "PutItem", 1), 400, "ValidationException", "Missing the key id in the item")}},
			want{hops: "passed passed passed failed", outcome: traffic.OutcomeStopped, culprit: "writer refused", log: "ClientError", within: 5 * time.Second,
				says: "Stopped at Position writer, which made the call PutItem, and Positions refused it: ValidationException: Missing the key id in the item"}},
		"the function never starts": {world{counts: arrives, covered: map[string]bool{"writer": true}},
			want{hops: "passed passed failed !failed", outcome: traffic.OutcomeStopped, culprit: "writer not_taken", within: 46 * time.Second,
				says: "Stopped at Position writer, which showed no sign of a start in 45s after Telemetry stream got the message: it made no call and wrote nothing to its log."}},
		"the function runs and writes nothing": {world{counts: arrives, covered: map[string]bool{"writer": true}, log: map[string][]line{"writer": {{3000 * ms, "batch done, 0 stored"}}}},
			want{hops: "passed passed passed failed", outcome: traffic.OutcomeStopped, culprit: "writer no_call", log: "0 stored", detail: "batch done, 0 stored", within: 34 * time.Second,
				says:    "Stopped at Position writer, which wrote \"batch done, 0 stored\" and made no call to Positions in 30s.",
				reasons: []string{"Position writer ran: it wrote to its log."}}},
		"the function ends at its start, again and again": {world{counts: arrives, covered: map[string]bool{"writer": true}, log: map[string][]line{"writer": again}, anew: map[string]bool{"writer": true}},
			want{hops: "passed passed passed failed", outcome: traffic.OutcomeStopped, culprit: "writer no_call", log: "Missing in the environment: POSITIONS_TABLE (3 times)", within: 4 * time.Second,
				detail: "Missing in the environment: POSITIONS_TABLE",
				says:   "Stopped at Position writer, which was started 3 times, wrote \"Missing in the environment: POSITIONS_TABLE\" each time and made no call to Positions."}},
		"a line for each record is not a new start": {world{counts: arrives, covered: map[string]bool{"writer": true},
			log:   map[string][]line{"writer": {{3000 * ms, "a record"}, {3300 * ms, "a record"}, {3600 * ms, "a record"}, {3900 * ms, "a record"}}},
			calls: []traffic.Call{went(9000, "writer", "positions", "PutItem", 1)}},
			want{hops: "passed passed passed passed", outcome: traffic.OutcomePassed, says: "It works: the test reached Positions in 9000 ms on this computer."}},
		"the table had it already": {world{counts: arrives, covered: map[string]bool{"writer": true},
			calls: []traffic.Call{refused(went(3000, "writer", "positions", "PutItem", 1), 400, "ConditionalCheckFailedException", "The conditional request failed")}},
			want{hops: "passed passed passed passed", outcome: traffic.OutcomePassed, says: "It works: the test reached Positions in 3000 ms on this computer.",
				reasons: []string{"Position writer made the call PutItem, and Positions answered it with ConditionalCheckFailedException, which programs count on."}}},
		"the stream gets nothing": {world{covered: map[string]bool{"writer": true}},
			want{hops: "passed failed !failed !failed", outcome: traffic.OutcomeStopped, culprit: "iot no_call", within: 6 * time.Second,
				says: "Stopped at Vehicle gateway, which took the message, and nothing came to Telemetry stream in 5s. Look at what Vehicle gateway passes on to it."}},
		"the stream cannot be counted, and what comes after it is seen": {world{blind: map[string]bool{"telemetry": true}, covered: map[string]bool{"writer": true}, log: map[string][]line{"writer": {{3100 * ms, "batch done"}}},
			calls: []traffic.Call{went(3000, "writer", "positions", "PutItem", 1)}},
			want{hops: "passed passed passed passed", outcome: traffic.OutcomePassed, says: "It works: the test reached Positions in 3000 ms on this computer.",
				reasons: []string{"It was gone from Telemetry stream before it could be counted. Position writer ran: it made the call PutItem."}}},
		"the function is at work on something else, and the stream gets nothing": {world{covered: map[string]bool{"writer": true}, calls: []traffic.Call{went(3000, "writer", "positions", "PutItem", 1)}},
			want{hops: "passed unseen passed passed", outcome: traffic.OutcomePassed, says: "It works: the test reached Positions in 3000 ms on this computer. 1 of 4 arrows cannot be seen here.",
				reasons: []string{"Nothing here shows this step itself, but what comes after it was seen."}}},
		"nothing is known of the function but its table": {world{counts: map[string][]time.Duration{"telemetry": {20 * ms}, "positions": {9 * time.Second}}},
			want{hops: "passed passed unseen passed", outcome: traffic.OutcomePassed, within: 10 * time.Second,
				says:    "It works: the test reached Positions in 9000 ms on this computer. 1 of 4 arrows cannot be seen here.",
				reasons: []string{"Nothing here shows this step itself, but what comes after it was seen.", "Positions now holds 1 (was 0) after the message."}}},
		"nothing at all is known of the function": {world{counts: arrives},
			want{hops: "passed passed unseen unseen", outcome: traffic.OutcomePassed, within: 91 * time.Second,
				says: "It works as far as can be seen here: the test reached Telemetry stream in 200 ms on this computer. 2 of 4 arrows cannot be seen here."}},
	} {
		t.Run(name, func(t *testing.T) {
			res, took := play(t, &c.w, c.w.fleet())
			check(t, res, took, c.want)
			if c.w.asked != 1 || !res.RequestSent || res.Entry == nil || res.Entry.NodeID != "iot" || res.Entry.Status != journeyrun.Passed {
				t.Errorf("sent %d times, entry %+v", c.w.asked, res.Entry)
			}
		})
	}
}

func TestRun_AMessageThatIsRefusedStopsAtTheFirstStep(t *testing.T) {
	for name, c := range map[string]struct {
		answer journeyrun.Answer
		want   want
	}{
		"what was sent is wrong": {journeyrun.Answer{Status: 400, Refusal: "InvalidRequestException: the topic has a wildcard"},
			want{culprit: "iot refused", says: "Stopped at Vehicle gateway, which did not accept the message: InvalidRequestException: the topic has a wildcard. Look at what was sent, not at Vehicle gateway."}},
		"the service is busy": {journeyrun.Answer{Status: 400, Busy: true, Refusal: "ThrottlingException: slow down"},
			want{culprit: "iot service", says: "Stopped at Vehicle gateway, which could not take the message: ThrottlingException: slow down"}},
		"the service fails": {journeyrun.Answer{Status: 500, Refusal: "InternalFailureException", Taken: 2},
			want{culprit: "iot service", says: "Stopped at Vehicle gateway, which could not take the message: InternalFailureException",
				reasons: []string{"Vehicle gateway could not take the message: InternalFailureException It took 2 messages before that."}}},
		"nothing answers": {journeyrun.Answer{NoAnswer: "connection refused"},
			want{culprit: "iot no_answer", says: "Stopped at Vehicle gateway, which did not answer: connection refused"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{covered: map[string]bool{"writer": true}}
			in := w.fleet()
			w.answer = c.answer
			c.want.hops, c.want.outcome, c.want.within = "failed !failed !failed !failed", traffic.OutcomeStopped, time.Second
			res, took := play(t, w, in)
			check(t, res, took, c.want)
		})
	}
}

func TestRun_FollowsAnOrder(t *testing.T) {
	trace := []line{{30 * ms, "Traceback (most recent call last):"}, {30 * ms, `  File "/app/app.py", line 12, in do_POST`}, {30 * ms, "TypeError: unsupported operand type(s) for +: 'int' and 'str'"}}
	wrote := went(35, "api", "orders", "PutItem", 1)
	for name, c := range map[string]struct {
		w      world
		status int
		said   string
		err    error
		want   want
	}{
		"all is well": {world{calls: []traffic.Call{wrote}}, 201, "", nil,
			want{hops: "unseen unseen unseen passed", outcome: traffic.OutcomePassed, within: time.Second,
				says: "It works: the test reached Orders table in 35 ms on this computer. 3 of 4 arrows cannot be seen here."}},
		"there is no such page": {world{log: map[string][]line{"api": {{20 * ms, `"POST /orders HTTP/1.1" 404 -`}}}}, 404, "", nil,
			want{hops: "unseen unseen unseen !failed", outcome: traffic.OutcomeStopped, culprit: "api refused", within: time.Second,
				says: "Stopped at Orders API, which answered 404, so it did not accept the request."}},
		"its code fails": {world{log: map[string][]line{"api": trace}}, 500, "", nil,
			want{hops: "unseen unseen unseen !failed", outcome: traffic.OutcomeStopped, culprit: "api error", log: "line 12, in do_POST", within: 2 * time.Second,
				says: "Stopped at Orders API, which answered 500: TypeError: unsupported operand type(s) for +: 'int' and 'str'"}},
		"the table could not do it": {world{calls: []traffic.Call{refused(wrote, 500, "InternalServerError", "try again")}}, 502, "", nil,
			want{hops: "unseen unseen unseen !failed", outcome: traffic.OutcomeStopped, culprit: "orders service", seenBy: "api", within: 2 * time.Second,
				says: "Stopped at Orders table, which could not do the call PutItem of Orders API: InternalServerError: try again"}},
		"its container has stopped": {world{stops: map[string]time.Duration{"api": 0}, log: map[string][]line{"api": {{0, "KeyError: 'TABLE'"}}}}, 0, "", errors.New("curl: (6) Could not resolve host: c-api"),
			want{hops: "unseen unseen unseen !failed", outcome: traffic.OutcomeStopped, culprit: "api stopped", within: 2 * time.Second,
				says: "Stopped at Orders API, which stopped with exit code 1: KeyError: 'TABLE'"}},
		"it had stopped long before": {world{stops: map[string]time.Duration{"api": -5 * time.Minute}, log: map[string][]line{"api": {{-9 * time.Minute, "ready"}, {-5 * time.Minute, "KeyError: 'TABLE'"}}}}, 0, "", errors.New("curl: (6) Could not resolve host: c-api"),
			want{hops: "unseen unseen unseen !failed", outcome: traffic.OutcomeStopped, culprit: "api stopped", log: "KeyError", within: 2 * time.Second,
				says: "Stopped at Orders API, which stopped with exit code 1: KeyError: 'TABLE'"}},
		"it says what is wrong with the request": {world{}, 404, "No position of such a vehicle was seen yet.", nil,
			want{hops: "unseen unseen unseen !failed", outcome: traffic.OutcomeStopped, culprit: "api refused", detail: "No position of such a vehicle was seen yet.",
				says: "Stopped at Orders API, which answered 404, so it did not accept the request: No position of such a vehicle was seen yet."}},
		"it answers and writes nothing": {world{}, 201, "", nil,
			want{hops: "unseen unseen unseen failed", outcome: traffic.OutcomeStopped, culprit: "api no_call", within: 6 * time.Second,
				says: "Stopped at Orders API, which ran and made no call to Orders table in 5s. If this test should cause one, look at Orders API."}},
		"it says that all is well and the table refused": {world{calls: []traffic.Call{refused(wrote, 400, "ValidationException", "no key")}}, 200, "", nil,
			want{hops: "unseen unseen unseen failed", outcome: traffic.OutcomeStopped, culprit: "api refused", within: 2 * time.Second,
				says: "Stopped at Orders API, which made the call PutItem, and Orders table refused it: ValidationException: no key"}},
		"the second try gets through": {world{calls: []traffic.Call{refused(wrote, 500, "InternalServerError", "try again"), went(1500, "api", "orders", "PutItem", 1)}}, 201, "", nil,
			want{hops: "unseen unseen unseen passed", outcome: traffic.OutcomePassed,
				says: "It works: the test reached Orders table in 1500 ms on this computer. 3 of 4 arrows cannot be seen here."}},
		"it only looks something up that is not there": {world{calls: []traffic.Call{reads(went(35, "api", "orders", "Query", 0))}}, 200, "", nil,
			want{hops: "unseen unseen unseen passed", outcome: traffic.OutcomePassed, reasons: []string{"Orders API asked Orders table, which has nothing that fits (Query)."},
				says: "It works: the test reached Orders table in 35 ms on this computer. 3 of 4 arrows cannot be seen here."}},
		"somebody else writes to the table": {world{counts: map[string][]time.Duration{"orders": {20 * ms}}}, 201, "", nil,
			want{hops: "unseen unseen unseen failed", outcome: traffic.OutcomeStopped, culprit: "api no_call",
				says: "Stopped at Orders API, which ran and made no call to Orders table in 5s. If this test should cause one, look at Orders API."}},
		"it wrote to something that nobody knows, and the table grew": {world{counts: map[string][]time.Duration{"orders": {20 * ms}}, calls: []traffic.Call{went(20, "api", "", "PutItem", 1)}}, 201, "", nil,
			want{hops: "unseen unseen unseen passed", outcome: traffic.OutcomePassed, reasons: []string{"Orders table now holds 1 (was 0) after the request."},
				says: "It works: the test reached Orders table in 40 ms on this computer. 3 of 4 arrows cannot be seen here."}},
		"it writes to another table": {world{calls: []traffic.Call{{Ms: 20, From: "api", Operation: "PutItem", Resource: "orders-old", Items: 1, Status: 200}}}, 201, "", nil,
			want{hops: "unseen unseen unseen failed", outcome: traffic.OutcomeStopped, culprit: "api no_call",
				says: "Stopped at Orders API, which made the call PutItem about orders-old, and none to Orders table in 5s."}},
	} {
		t.Run(name, func(t *testing.T) {
			c.w.covered = map[string]bool{"api": true}
			in := c.w.orders()
			c.w.answer, c.w.err = journeyrun.Answer{Status: c.status, Ms: 40, Said: c.said}, c.err
			res, took := play(t, &c.w, in)
			check(t, res, took, c.want)
			if ok := c.status >= 200 && c.status < 400; (res.Entry.Status == journeyrun.Passed) != ok {
				t.Errorf("entry %+v", res.Entry)
			}
		})
	}
}

func TestRun_AFunctionThatIsCalledItself(t *testing.T) {
	for name, c := range map[string]struct {
		answer journeyrun.Answer
		calls  []traffic.Call
		want   want
	}{
		"it answers": {journeyrun.Answer{Status: 201, Ms: 90}, []traffic.Call{went(80, "api", "orders", "PutItem", 1)},
			want{hops: "unseen unseen unseen passed", outcome: traffic.OutcomePassed, says: "It works: the test reached Orders table in 80 ms on this computer. 3 of 4 arrows cannot be seen here."}},
		"it fails": {journeyrun.Answer{Status: 200, Broke: true, Log: []string{`  File "/var/task/app.py", line 3, in handler`, "KeyError: 'item'"}}, nil,
			want{hops: "unseen unseen unseen !failed", outcome: traffic.OutcomeStopped, culprit: "api error", log: "line 3, in handler", says: "Stopped at Orders API, which failed: KeyError: 'item'"}},
		"it fails because the table refuses": {journeyrun.Answer{Status: 200, Broke: true, Log: []string{"ClientError: no key"}},
			[]traffic.Call{refused(went(80, "api", "orders", "PutItem", 1), 400, "ValidationException", "no key")},
			want{hops: "unseen unseen unseen !failed", outcome: traffic.OutcomeStopped, culprit: "api refused",
				says: "Stopped at Orders API, which made the call PutItem, and Orders table refused it: ValidationException: no key"}},
		"its answer is not one": {journeyrun.Answer{Status: 200, Wrong: "gave an answer without a statusCode"}, nil,
			want{hops: "unseen unseen unseen !failed", outcome: traffic.OutcomeStopped, culprit: "api error", says: "Stopped at Orders API, which gave an answer without a statusCode."}},
		"it answers, and says what it dealt with": {journeyrun.Answer{Status: 201}, []traffic.Call{went(2500, "api", "orders", "PutItem", 1)},
			want{hops: "unseen unseen unseen passed", outcome: traffic.OutcomePassed, says: "It works: the test reached Orders table in 2500 ms on this computer. 3 of 4 arrows cannot be seen here."}},
		"it writes nothing": {journeyrun.Answer{Status: 200}, nil,
			want{hops: "unseen unseen unseen failed", outcome: traffic.OutcomeStopped, culprit: "api no_call", within: 6 * time.Second, // its run is over, so nobody waits 45 seconds
				says: "Stopped at Orders API, which ran and made no call to Orders table in 5s. If this test should cause one, look at Orders API."}},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{covered: map[string]bool{"api": true}, calls: c.calls}
			if strings.Contains(name, "dealt with") {
				w.log = map[string][]line{"api": {{20 * time.Millisecond, "KeyError: 'coupon'"}}}
			}
			in := w.orders()
			in.Apps, in.Functions, w.answer = nil, map[string][]string{"api": nil}, c.answer
			res, took := play(t, w, in)
			check(t, res, took, c.want)
		})
	}
}

// A queue that somebody empties, a consumer that polls, and one that does not.
func TestRun_FollowsAMessageThroughAQueue(t *testing.T) {
	for name, c := range map[string]struct {
		w        world
		function bool // the worker runs as a function
		api      bool // the calls of the api are seen
		want     want
	}{
		"a consumer that polls": {world{calls: []traffic.Call{reads(went(100, "worker", "queue", "ReceiveMessage", 0)), reads(went(9000, "worker", "queue", "ReceiveMessage", 1)), went(9100, "worker", "orders", "PutItem", 1)}}, false, false,
			want{hops: "passed passed passed passed", outcome: traffic.OutcomePassed, within: 10 * time.Second, says: "It works: the test reached Orders table in 9100 ms on this computer.",
				reasons: []string{"It was gone from Orders queue before it could be counted. Worker took 1 message from Orders queue (ReceiveMessage).", "Worker took 1 message from Orders queue (ReceiveMessage)."}}},
		"a function that empties it": {world{calls: []traffic.Call{went(9000, "worker", "orders", "PutItem", 1)}}, true, false,
			want{hops: "passed passed passed passed", outcome: traffic.OutcomePassed, within: 10 * time.Second, says: "It works: the test reached Orders table in 9000 ms on this computer.",
				reasons: []string{"It was gone from Orders queue before it could be counted. Worker ran: it made the call PutItem."}}},
		"nobody takes it": {world{counts: map[string][]time.Duration{"queue": {50 * ms}}, calls: []traffic.Call{went(50, "api", "queue", "SendMessage", 1)}}, true, true,
			want{hops: "passed passed failed !failed", outcome: traffic.OutcomeStopped, culprit: "worker not_taken", within: 46 * time.Second,
				says: "Stopped at Worker, which did not take the message that lies in Orders queue, in 45s."}},
		"a consumer that writes something by itself before it takes it": {world{calls: []traffic.Call{went(50, "api", "queue", "SendMessage", 1), went(100, "worker", "orders", "PutItem", 1), reads(went(9000, "worker", "queue", "ReceiveMessage", 1))}}, false, true,
			want{hops: "passed passed passed passed", outcome: traffic.OutcomePassed, says: "It works: the test reached Orders table in 100 ms on this computer.",
				reasons: []string{"Worker took 1 message from Orders queue (ReceiveMessage)."}}},
		"a consumer that writes something by itself and never takes it": {world{counts: map[string][]time.Duration{"queue": {50 * ms}}, calls: []traffic.Call{went(50, "api", "queue", "SendMessage", 1), went(100, "worker", "orders", "PutItem", 1)}}, false, true,
			want{hops: "passed passed failed !failed", outcome: traffic.OutcomeStopped, culprit: "worker not_taken", within: 46 * time.Second,
				says: "Stopped at Worker, which did not take the message that lies in Orders queue, in 45s."}},
		"it is gone and nobody was seen": {world{calls: []traffic.Call{went(50, "api", "queue", "SendMessage", 1)}}, true, true,
			want{hops: "passed passed unseen unseen", outcome: traffic.OutcomePassed,
				says:    "It works as far as can be seen here: the test reached Orders queue in 50 ms on this computer. 2 of 4 arrows cannot be seen here.",
				reasons: []string{"No message lies in Orders queue any more, and nothing here shows that Worker took it."}}},
		"the app only empties the queue itself": {world{calls: []traffic.Call{reads(went(50, "api", "queue", "ReceiveMessage", 1)), went(60, "api", "queue", "DeleteMessage", 1)}}, true, true,
			want{hops: "passed failed !failed !failed", outcome: traffic.OutcomeStopped, culprit: "api no_call",
				says: "Stopped at Orders API, which ran and made no call to Orders queue in 5s. If this test should cause one, look at Orders API."}},
		"the consumer stopped": {world{counts: map[string][]time.Duration{"queue": {50 * ms}}, stops: map[string]time.Duration{"worker": 3 * time.Second}}, false, false,
			want{hops: "passed passed failed !failed", outcome: traffic.OutcomeStopped, culprit: "worker stopped", within: 5 * time.Second, says: "Stopped at Worker, which stopped with exit code 1."}},
	} {
		t.Run(name, func(t *testing.T) {
			c.w.covered = map[string]bool{"worker": true, "api": c.api}
			in := c.w.input("order", "internet", "api", "queue", "worker", "orders")
			in.Entry, in.Request, c.w.answer = "api", journeyrun.Request{Method: "POST", Path: "/"}, journeyrun.Answer{Status: 202}
			in.Apps = map[string]string{"api": "c-api", "worker": "c-worker"}
			if c.function {
				in.Functions = map[string][]string{"worker": {"queue"}}
				delete(in.Apps, "worker")
			}
			res, took := play(t, &c.w, in)
			check(t, res, took, c.want)
		})
	}
}

// Where nothing runs behind a part, nothing after it is missed, and no time is lost with waiting.
func TestRun_WhatCannotBeSeenIsNeitherGoodNorBad(t *testing.T) {
	w := &world{covered: map[string]bool{"worker": true}}
	in := w.input("alert", "iot", "geo", "bus", "queue", "worker", "topic")
	in.Entry, in.Message, in.Functions = "iot", true, map[string][]string{"worker": {"queue"}}
	w.answer = journeyrun.Answer{Status: 200, Taken: 1}
	res, took := play(t, w, in)
	check(t, res, took, want{hops: "unseen unseen unseen unseen unseen", outcome: traffic.OutcomeUnclear, within: time.Second,
		says: "Vehicle gateway took 1 message, and what comes after it cannot be seen here.", reasons: []string{"The test does not get this far here: nothing comes out of Geofences."}})

	// The code of a function in a container, where nothing starts it.
	w = &world{covered: map[string]bool{"writer": true}, counts: map[string][]time.Duration{"telemetry": {0}}}
	in = w.fleet()
	in.Functions, in.Apps = nil, map[string]string{"writer": "c-writer"}
	res, took = play(t, w, in)
	check(t, res, took, want{hops: "passed passed unseen unseen", outcome: traffic.OutcomePassed, within: time.Second,
		says: "It works as far as can be seen here: the test reached Telemetry stream in 0 ms on this computer. 2 of 4 arrows cannot be seen here.",
		reasons: []string{"The code of Position writer runs in a container here, and nothing starts it there. It is started where it can run as a function: on a Floci server of your own that has access to Docker.",
			"The test does not get this far here: nothing comes out of Position writer."}})

	// A cache is not called through the local AWS, so a call to it is not missed.
	w = &world{covered: map[string]bool{"api": true}}
	in = w.orders()
	in.Journey.Path, w.answer = []string{"internet", "api", "cache"}, journeyrun.Answer{Status: 200}
	res, took = play(t, w, in)
	check(t, res, took, want{hops: "passed unseen", outcome: traffic.OutcomeUnclear, within: time.Second,
		says: "Orders API answered POST /orders with 200, and what comes after it cannot be seen here."})

	// Nothing to send, with the reason.
	in.NoEntry = "No part of this path can take a test here."
	in.Evidence = nil
	res, took = play(t, w, in)
	check(t, res, took, want{hops: "unseen unseen", outcome: traffic.OutcomeUnclear, says: "No part of this path can take a test here."})
	if w.asked != 1 || res.RequestSent || res.Entry != nil {
		t.Errorf("%+v", res)
	}
}

func TestRun_PartsBesideEachOtherAreHopsOfTheirOwn(t *testing.T) {
	w := &world{covered: map[string]bool{"api": true}, calls: []traffic.Call{went(10, "api", "orders", "PutItem", 1), refused(went(5, "api", "queue", "SendMessage", 1), 400, "InvalidMessageContents", "")}}
	in := w.orders()
	in.Journey.Path, w.answer = []string{"internet", "api", "queue|orders", "worker"}, journeyrun.Answer{Status: 200}
	res, took := play(t, w, in)
	check(t, res, took, want{hops: "passed failed passed !failed !failed", outcome: traffic.OutcomeStopped, culprit: "api refused", within: 3 * time.Second,
		says: "Stopped at Orders API, which made the call SendMessage, and Orders queue refused it: InvalidMessageContents"})
}

func TestRun_TheFeedFollowsTheTest(t *testing.T) {
	w := &world{covered: map[string]bool{"writer": true}, counts: map[string][]time.Duration{"telemetry": {500 * time.Millisecond}}, calls: []traffic.Call{went(3000, "writer", "positions", "PutItem", 1)}}
	play(t, w, w.fleet())
	var says []string
	for _, s := range w.states {
		if len(says) == 0 || says[len(says)-1] != s.Says {
			says = append(says, s.Says)
		}
	}
	want := []string{"Sending to Vehicle gateway", "Step 1 of 4: waiting for Vehicle gateway", "Step 2 of 4: waiting for Telemetry stream", "Step 3 of 4: waiting for Position writer",
		"Step 4 of 4: waiting for Positions", "It works: the test reached Positions in 3000 ms on this computer."}
	if !reflect.DeepEqual(says, want) {
		t.Errorf("the person reads\n%s\nwant\n%s", strings.Join(says, "\n"), strings.Join(want, "\n"))
	}
	if s := w.states[0].Steps; s[0].State != traffic.StepWaiting || s[3].State != traffic.StepWaiting || s[0].Says != want[1] || s[3].Says != want[4] {
		t.Errorf("at the start: %+v", s)
	}
	running := false
	for _, s := range w.states {
		running = running || s.Steps[2].State == traffic.StepRunning && s.Steps[1].State == traffic.StepPassed && s.Steps[3].State == traffic.StepWaiting
	}
	if !running {
		t.Error("the feed never shows the third step as the one that is running")
	}
}

// Whatever happens, the feed hears of an end.
func TestRun_ATestThatIsCutOffEndsOnTheFeed(t *testing.T) {
	end := func(t *testing.T, w *world) {
		t.Helper()
		last := w.states[len(w.states)-1]
		if last.Outcome != traffic.OutcomeUnclear || last.Says != "The test was cut off before it ended." || last.Steps[3].State != traffic.StepNotReached {
			t.Errorf("the last that the feed hears is %+v", last)
		}
	}
	t.Run("the browser goes away", func(t *testing.T) {
		w := &world{covered: map[string]bool{"writer": true}, counts: map[string][]time.Duration{"telemetry": {0}}}
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			res := journeyrun.Run(ctx, w.fleet())
			if short(res) != "passed passed unseen unseen" || res.Outcome != traffic.OutcomeUnclear || time.Since(w.sent) > 11*time.Second {
				t.Errorf("%s %+v", short(res), res)
			}
		})
		end(t, w)
	})
	t.Run("while it is sent", func(t *testing.T) {
		w := &world{}
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			w.onSend = cancel
			if res := journeyrun.Run(ctx, w.fleet()); res.Culprit != nil || short(res) != "unseen unseen unseen unseen" {
				t.Errorf("%s %+v", short(res), res)
			}
		})
		end(t, w)
	})
	t.Run("a panic", func(t *testing.T) {
		w := &world{}
		w.onSend = func() { panic("made up") }
		func() {
			defer func() {
				if recover() == nil {
					t.Error("the panic was hidden")
				}
			}()
			journeyrun.Run(context.Background(), w.fleet())
		}()
		end(t, w)
	})
}

func TestRun_GivesUpWhenItsTimeIsOver(t *testing.T) {
	w := &world{covered: map[string]bool{"writer": true}, counts: map[string][]time.Duration{"telemetry": {0}}}
	in := w.fleet()
	in.Limit = 10 * time.Second
	res, took := play(t, w, in)
	check(t, res, took, want{hops: "passed passed unseen unseen", outcome: traffic.OutcomeUnclear, within: 11 * time.Second,
		says: "The test ran out of time after 10s, before Position writer showed anything."})
}
