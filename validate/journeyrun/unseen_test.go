package journeyrun_test

import (
	"testing"
	"time"

	"preflight/validate/journeyrun"
	"preflight/validate/traffic"
)

// The Kinesis client of the AWS SDK for Java 2.x speaks CBOR, which is not read here. So nobody knows what its answers held.
func TestRun_AConsumerWhoseAnswersCannotBeRead(t *testing.T) {
	poll := func(ms int64, to string, unread bool) traffic.Call {
		c := reads(went(ms, "worker", to, "GetRecords", 0))
		c.Unread = unread
		return c
	}
	unseen := want{hops: "passed unseen unseen", outcome: traffic.OutcomeUnclear, says: "Telemetry stream took 1 message, and what comes after it cannot be seen here.",
		reasons: []string{"Worker got answers that Preflight cannot read, so nothing here shows whether it took the message from Telemetry stream."}}
	for name, c := range map[string]struct {
		calls []traffic.Call
		want  want
	}{
		"of this stream":        {[]traffic.Call{poll(100, "stream", true)}, unseen},
		"of a stream not known": {[]traffic.Call{poll(100, "", true)}, unseen},
		"it did its work": {[]traffic.Call{poll(100, "stream", true), went(300, "worker", "orders", "PutItem", 1)}, want{hops: "passed unseen passed", outcome: traffic.OutcomePassed,
			says: "It works: the test reached Orders table in 300 ms on this computer. 1 of 3 arrows cannot be seen here."}},
		"of another one": {[]traffic.Call{poll(100, "queue", true), poll(200, "stream", false)}, want{hops: "passed failed !failed", outcome: traffic.OutcomeStopped, culprit: "worker not_taken",
			says: "Stopped at Worker, which did not take the message that Telemetry stream got, in 45s."}},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{covered: map[string]bool{"worker": true}, calls: c.calls, answer: journeyrun.Answer{Status: 200, Taken: 1}}
			in := w.input("trip", "internet", "stream", "worker", "orders")
			in.Entry, in.Message, in.Apps = "stream", true, map[string]string{"worker": "c-worker"}
			res, took := play(t, w, in)
			check(t, res, took, c.want)
		})
	}
}

// When some calls may be missing, one that is there still shows that a step worked, and one that is not shows nothing.
func TestRun_WhereCallsMayBeMissing(t *testing.T) {
	path := func(w *world) journeyrun.Input {
		in := w.input("order", "internet", "api", "bus")
		in.Entry, in.Request, in.Apps = "api", journeyrun.Request{Method: "GET", Path: "/"}, map[string]string{"api": "c-api"}
		w.answer = journeyrun.Answer{Status: 200}
		return in
	}
	w := &world{calls: []traffic.Call{went(0, "api", "bus", "PutEvents", 1)}}
	res, took := play(t, w, path(w))
	check(t, res, took, want{hops: "passed passed", outcome: traffic.OutcomePassed, within: time.Second, says: "It works: the test reached Fleet events in 0 ms on this computer.",
		reasons: []string{"Orders API passed 1 item on to Fleet events (PutEvents)."}})
	w = &world{}
	res, took = play(t, w, path(w))
	check(t, res, took, want{hops: "passed unseen", outcome: traffic.OutcomeUnclear, within: time.Second, says: "Orders API answered GET / with 200, and what comes after it cannot be seen here."})
}
