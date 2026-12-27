package journeyrun_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
	"preflight/validate/journeyrun"
	"preflight/validate/traffic"
)

type fakeProber struct {
	status int
	err    error
	calls  []string
	onDo   func()
}

func (f *fakeProber) Do(_ context.Context, container string, port int, method, path, body string) journeyrun.Answer {
	f.calls = append(f.calls, container+" "+method+" "+path)
	if f.onDo != nil {
		f.onDo()
	}
	a := journeyrun.Answer{Status: f.status, Ms: 41}
	if f.err != nil {
		a.NoAnswer = f.err.Error()
	}
	return a
}

// fakeCounter holds counts that the "app" bumps when the request is sent.
type fakeCounter struct {
	mu     sync.Mutex
	counts map[string]int
	fail   bool
}

func (f *fakeCounter) Count(_ context.Context, t journeyrun.Target) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return 0, errors.New("floci unreachable")
	}
	return f.counts[t.Identifier], nil
}
func (f *fakeCounter) bump(id string) { f.mu.Lock(); f.counts[id]++; f.mu.Unlock() }

func cov(typ string) providers.LocalCoverage {
	switch typ {
	case "aws_sqs_queue", "aws_dynamodb_table", "aws_s3_bucket":
		return providers.LocalRealBackend
	}
	return providers.LocalAPIOnly
}

func input(pr journeyrun.Prober, c journeyrun.Counter) journeyrun.Input {
	return journeyrun.Input{
		Journey: journeyrun.Journey{ID: "checkout", Path: []string{"internet", "alb", "api", "orders", "queue", "worker"}},
		Request: journeyrun.Request{Method: "POST", Path: "/orders", Body: `{"item":"x"}`, Port: 8080},
		Apps:    map[string]string{"api": "c-api"},
		Labels:  map[string]string{"alb": "Load balancer", "api": "Orders API", "orders": "Orders table", "queue": "Orders queue", "worker": "Worker"},
		Types:   map[string]string{"alb": "aws_lb", "orders": "aws_dynamodb_table", "queue": "aws_sqs_queue", "worker": "aws_lambda_function"},
		Targets: map[string]journeyrun.Target{
			"orders": {Type: "aws_dynamodb_table", Identifier: "orders_t"},
			"queue":  {Type: "aws_sqs_queue", Identifier: "http://q"},
		},
		Coverage: cov, Prober: pr, Counter: c,
		Settle: 150 * time.Millisecond, Poll: 10 * time.Millisecond,
	}
}

func hop(res journeyrun.Result, from, to string) journeyrun.Hop {
	for _, h := range res.Hops {
		if h.From == from && h.To == to {
			return h
		}
	}
	return journeyrun.Hop{Reason: "MISSING"}
}

func TestRun_FollowsTheRequestHopByHop_AndNeverPassesWhatItCouldNotObserve(t *testing.T) {
	c := &fakeCounter{counts: map[string]int{"orders_t": 0, "http://q": 0}}
	pr := &fakeProber{status: 201, onDo: func() { c.bump("orders_t"); c.bump("http://q") }}
	res := journeyrun.Run(context.Background(), input(pr, c))

	if len(pr.calls) != 1 || pr.calls[0] != "c-api POST /orders" {
		t.Fatalf("calls = %v; want exactly one request, sent to the app's container", pr.calls)
	}
	want := map[[2]string]journeyrun.Status{
		{"internet", "alb"}: journeyrun.CantTestLocally, // before the entry app: the request did not pass through it
		{"alb", "api"}:      journeyrun.CantTestLocally, // the app was entered directly
		{"api", "orders"}:   journeyrun.Passed,
		{"orders", "queue"}: journeyrun.CantTestLocally, // table -> queue is not a call the app makes... not observed
		{"queue", "worker"}: journeyrun.CantTestLocally, // lambda is api_only locally
	}
	for k, st := range want {
		if h := hop(res, k[0], k[1]); h.Status != st {
			t.Errorf("%s -> %s = %s (%s), want %s", k[0], k[1], h.Status, h.Reason, st)
		}
	}
	if h := hop(res, "queue", "worker"); h.MeasuredMs != nil || h.Reason == "" {
		t.Errorf("a hop that was not tested carries a timing or no reason: %+v", h)
	}
	if h := hop(res, "api", "orders"); h.MeasuredMs == nil || h.Reason == "" {
		t.Errorf("a passed observed hop needs a timing and a reason: %+v", h)
	}
	if res.TimingLabel != "measured on your machine" || !res.RequestSent {
		t.Errorf("label=%q sent=%v", res.TimingLabel, res.RequestSent)
	}
	// I5: observed, functional, rung 2.
	p := res.Provenance
	if p.Validate() != nil || p.Kind != core.KindObserved || *p.EvidenceTier != core.EvidenceTierFunctional || *p.Rung != core.Rung2Emulated {
		t.Errorf("provenance = %+v; want observed/functional/rung 2", p)
	}
}

// The calls of the app are not seen here, and a count shows neither that something was read nor that something was replaced.
func TestRun_AnEffectThatNeverAppearsIsNoPass_AndNoFailureWhereNobodySeesTheCalls(t *testing.T) {
	c := &fakeCounter{counts: map[string]int{"orders_t": 3, "http://q": 0}}
	pr := &fakeProber{status: 201} // the app answers, but nothing is written
	res := journeyrun.Run(context.Background(), input(pr, c))
	const want = "Orders table still holds 3 after 150ms, and the calls of Orders API cannot be seen here. It may have read or replaced something there."
	if h := hop(res, "api", "orders"); h.Status != journeyrun.CantTestLocally || h.Reason != want || res.Outcome != traffic.OutcomeUnclear || res.Culprit != nil {
		t.Errorf("api -> orders = %s (%s), and the test ended as %s: %s", h.Status, h.Reason, res.Outcome, res.Says)
	}
}

func TestRun_TheEntryHopFollowsTheAnswer(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		err    error
		want   journeyrun.Status
	}{
		"200": {200, nil, journeyrun.Passed}, "500": {500, nil, journeyrun.Failed}, "404": {404, nil, journeyrun.Failed},
		"no answer": {0, errors.New("connection refused"), journeyrun.Failed},
	} {
		in := input(&fakeProber{status: tc.status, err: tc.err}, &fakeCounter{counts: map[string]int{}})
		in.Journey.Path = []string{"internet", "api"}
		res := journeyrun.Run(context.Background(), in)
		if h := hop(res, "internet", "api"); h.Status != tc.want {
			t.Errorf("%s: internet -> api = %s (%s), want %s", name, h.Status, h.Reason, tc.want)
		}
	}
}

func TestRun_WithNoRunningApp_NothingIsSentAndEveryHopSaysSo(t *testing.T) {
	pr := &fakeProber{status: 200}
	in := input(pr, &fakeCounter{counts: map[string]int{}})
	in.Apps = map[string]string{}
	res := journeyrun.Run(context.Background(), in)
	if len(pr.calls) != 0 || res.RequestSent {
		t.Fatal("a request was sent with no app to send it to")
	}
	for _, h := range res.Hops {
		if h.Status != journeyrun.CantTestLocally || h.Reason == "" {
			t.Errorf("hop %+v; want can't test with a reason", h)
		}
	}
}

func TestRun_ManagementOnlyServicesAreNeverPassedOrFailed(t *testing.T) {
	// The path ends in an api_only database right after the app: the request cannot go there.
	in := input(&fakeProber{status: 200}, &fakeCounter{counts: map[string]int{}})
	in.Journey.Path = []string{"internet", "api", "db"}
	in.Types["db"] = "aws_db_instance"
	in.Labels["db"] = "Orders database"
	h := hop(journeyrun.Run(context.Background(), in), "api", "db")
	if h.Status != journeyrun.CantTestLocally || h.Reason == "" || h.MeasuredMs != nil {
		t.Fatalf("api -> db = %+v", h)
	}
	if want := "nothing runs behind it"; !contains(h.Reason, want) {
		t.Errorf("reason %q should say %q (from the coverage registry)", h.Reason, want)
	}
}

func TestRun_ParallelMembersAreEachReported(t *testing.T) {
	in := input(&fakeProber{status: 200}, &fakeCounter{counts: map[string]int{}})
	in.Apps["api2"] = "c-api2"
	in.Journey.Path = []string{"internet", "api|api2"}
	res := journeyrun.Run(context.Background(), in)
	if len(res.Hops) != 2 {
		t.Fatalf("hops = %+v; want one per parallel member", res.Hops)
	}
	if hop(res, "internet", "api").Status != journeyrun.Passed || hop(res, "internet", "api2").Status != journeyrun.CantTestLocally {
		t.Errorf("hops = %+v; only the member the request entered through is tested", res.Hops)
	}
}

// The orders design is made to be tried locally. Its request goes to the app itself, past the DNS name and the load
// balancer, which are configuration only here, and the queue and the table are really observed.
func TestRun_TheOrdersTemplatesJourneysReachTheAppAndItsStores(t *testing.T) {
	tpl, err := templates.Load("local-orders-api")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	const app = "aws_lambda_function.api"
	types, targets := map[string]string{}, map[string]journeyrun.Target{}
	for _, n := range tpl.Canvas.Nodes {
		types[n.ID] = n.ServiceID
		if n.ServiceID == "aws_sqs_queue" || n.ServiceID == "aws_dynamodb_table" {
			targets[n.ID] = journeyrun.Target{Type: n.ServiceID, Identifier: n.ID}
		}
	}
	for _, j := range tpl.Workload.Journeys {
		store := j.Path[len(j.Path)-1]
		c := &fakeCounter{counts: map[string]int{}}
		pr := &fakeProber{status: 201, onDo: func() { c.bump(store) }}
		res := journeyrun.Run(context.Background(), journeyrun.Input{
			Journey: journeyrun.Journey{ID: j.ID, Path: j.Path}, Request: journeyrun.Request{Method: "POST", Path: "/orders", Port: 8080},
			Apps: map[string]string{app: "c-api"}, Types: types, Targets: targets,
			Coverage: func(typ string) providers.LocalCoverage { return reg[typ].LocalCoverage },
			Prober:   pr, Counter: c, Settle: 150 * time.Millisecond, Poll: 10 * time.Millisecond,
		})
		if len(pr.calls) != 1 || pr.calls[0] != "c-api POST /orders" || res.Entry == nil || res.Entry.NodeID != app || res.Entry.Status != journeyrun.Passed {
			t.Errorf("%s: calls = %v, entry = %+v", j.ID, pr.calls, res.Entry)
		}
		if len(res.Hops) != 4 {
			t.Fatalf("%s: hops = %+v, want 4", j.ID, res.Hops)
		}
		for _, h := range res.Hops[:3] { // the internet to the name, the name to the load balancer, the load balancer to the app
			if h.Status != journeyrun.CantTestLocally {
				t.Errorf("%s: %s -> %s = %s (%s)", j.ID, h.From, h.To, h.Status, h.Reason)
			}
		}
		if h := res.Hops[0]; !contains(h.Reason, "nothing runs behind it") {
			t.Errorf("%s: the DNS name: %s", j.ID, h.Reason)
		}
		if h := res.Hops[3]; h.From != app || h.To != store || h.Status != journeyrun.Passed {
			t.Errorf("%s: %s -> %s = %s (%s), want the app's write observed", j.ID, h.From, h.To, h.Status, h.Reason)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// A function has no address of its own and takes the messages off its queue. What it leaves behind counts, and what it takes away proves
// nothing.
func TestRun_LinkedCodeThatRunsAsAFunction(t *testing.T) {
	run := func(put ...string) journeyrun.Result {
		c := &fakeCounter{counts: map[string]int{}}
		in := input(&fakeProber{status: 201, onDo: func() {
			for _, id := range put {
				c.bump(id)
			}
		}}, c)
		in.Journey.Path = []string{"internet", "api", "queue", "worker", "orders"}
		in.Functions = map[string][]string{"worker": {"queue"}}
		return journeyrun.Run(context.Background(), in)
	}
	for _, c := range []struct {
		from, to string
		put      []string
		want     journeyrun.Status
		reason   string
	}{
		{"api", "queue", []string{"http://q"}, journeyrun.Passed, "Orders queue now holds 1 (was 0) after the request."},
		{"api", "queue", nil, journeyrun.CantTestLocally, "Orders queue holds 0 after 150ms. Worker takes its messages as they arrive, so that does not say whether the request reached it."},
		{"queue", "worker", nil, journeyrun.CantTestLocally, "Orders queue starts Worker, which runs as a function. Preflight does not see it run, only what it leaves in a queue or a table."},
		{"worker", "orders", []string{"orders_t"}, journeyrun.Passed, "Orders table now holds 1 (was 0) after the request."},
		{"worker", "orders", nil, journeyrun.CantTestLocally, "Orders table still holds 0 after 150ms. Worker runs as a function, and the first start of one can take longer than that."},
	} {
		if h := hop(run(c.put...), c.from, c.to); h.Status != c.want || h.Reason != c.reason {
			t.Errorf("%s -> %s = %s %q\nwant %s %q", c.from, c.to, h.Status, h.Reason, c.want, c.reason)
		}
	}

	// Nothing to send a request to: the reason is not that there is no code.
	in := input(&fakeProber{status: 200}, &fakeCounter{counts: map[string]int{}})
	in.Apps, in.Functions = nil, map[string][]string{"api": nil}
	res := journeyrun.Run(context.Background(), in)
	if h := hop(res, "alb", "api"); res.RequestSent || h.Status != journeyrun.CantTestLocally || h.Reason != "The code on this journey runs as a function, and Preflight cannot send a request straight to one." {
		t.Errorf("sent=%v hop=%+v", res.RequestSent, h)
	}
}
