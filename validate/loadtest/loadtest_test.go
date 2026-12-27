package loadtest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func okPlan() Plan {
	return Plan{Shape: Ramp, Concurrency: 40, Seconds: 20, Request: Request{Method: "POST", Path: "/orders", Port: 8080, Body: `{"item":"book"}`}}
}

func TestPlanValidate_RefusesAnythingTheLabCannotRun(t *testing.T) {
	if err := okPlan().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*Plan){
		"unknown shape":   func(p *Plan) { p.Shape = "stampede" },
		"no users":        func(p *Plan) { p.Concurrency = 0 },
		"too many users":  func(p *Plan) { p.Concurrency = MaxConcurrency + 1 },
		"too short":       func(p *Plan) { p.Seconds = 1 },
		"too long":        func(p *Plan) { p.Seconds = MaxSeconds + 1 },
		"bad method":      func(p *Plan) { p.Request.Method = "get; rm" },
		"path with quote": func(p *Plan) { p.Request.Path = `/a"+evil()+"` },
		"absolute path":   func(p *Plan) { p.Request.Path = "http://169.254.169.254/" },
		"bad port":        func(p *Plan) { p.Request.Port = 0 },
		"huge body":       func(p *Plan) { p.Request.Body = strings.Repeat("x", 70<<10) },
	} {
		p := okPlan()
		mut(&p)
		if p.Validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestStages_EachShapeAddsUpToTheDuration_AndReachesTheTarget(t *testing.T) {
	total := func(st []stage) (sec, peak int) {
		for _, s := range st {
			var d int
			fmt.Sscanf(s.Duration, "%ds", &d)
			sec += d
			if s.Target > peak {
				peak = s.Target
			}
		}
		return
	}
	for _, sh := range []Shape{Ramp, Spike, Soak} {
		p := okPlan()
		p.Shape, p.Seconds = sh, 100
		sec, peak := total(p.Stages())
		if sec != 100 || peak != 40 {
			t.Errorf("%s: %d s, peak %d; want 100 s reaching 40", sh, sec, peak)
		}
	}
	// A spike starts and ends low; a ramp climbs; a soak holds.
	p := okPlan()
	p.Shape, p.Seconds = Spike, 100
	st := p.Stages()
	if st[0].Target >= st[1].Target || st[len(st)-1].Target >= st[1].Target {
		t.Errorf("spike stages = %v", st)
	}
	p.Shape = Soak
	if st := p.Stages(); st[len(st)-1].Target != 40 {
		t.Errorf("soak stages = %v", st)
	}
}

func TestScript_CannotBeBrokenOutOfByTheRequest(t *testing.T) {
	p := okPlan()
	p.Request.Body = `"}; evil(); //` + "`${x}`"
	s := Script(p, "http://orders:8080/orders")
	if strings.Count(s, "evil()") != 1 || !strings.Contains(s, `\"}; evil(); //`) {
		t.Errorf("the body is not confined to a string literal:\n%s", s)
	}
	for _, want := range []string{"ramping-vus", "http://orders:8080/orders", "expectedStatuses", "'POST'"[1:5]} {
		if !strings.Contains(s, strings.Trim(want, "'")) {
			t.Errorf("script lacks %q", want)
		}
	}
}

func pt(metric string, at time.Time, v float64) []byte {
	b, _ := json.Marshal(map[string]any{"type": "Point", "metric": metric, "data": map[string]any{"time": at, "value": v}})
	return b
}

func TestAggregator_BucketsBySecond_AndTotalsMatch(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a := NewAggregator(start)
	a.AddLine([]byte(`{"type":"Metric","data":{"name":"http_reqs"},"metric":"http_reqs"}`)) // ignored
	a.AddLine([]byte("not json"))
	for i := 0; i < 10; i++ {
		at := start.Add(500 * time.Millisecond)
		a.AddLine(pt("http_reqs", at, 1))
		a.AddLine(pt("http_req_duration", at, float64(10+i)))
		a.AddLine(pt("http_req_failed", at, map[bool]float64{true: 1, false: 0}[i < 2]))
	}
	for i := 0; i < 5; i++ {
		at := start.Add(1500 * time.Millisecond)
		a.AddLine(pt("http_reqs", at, 1))
		a.AddLine(pt("http_req_duration", at, 100))
		a.AddLine(pt("http_req_failed", at, 0))
	}
	a.AddLine(pt("vus", start.Add(1900*time.Millisecond), 25))
	a.AddLine(pt("dropped_iterations", start.Add(time.Second), 3))
	a.AddResources(1, 55.5, 120.25, 30, 17)
	ss := a.Samples()
	if len(ss) != 2 || ss[0].Requests != 10 || ss[0].Errors != 2 || ss[1].Requests != 5 {
		t.Fatalf("samples = %+v", ss)
	}
	if ss[0].AvgMs != 14.5 || ss[1].AvgMs != 100 || ss[0].P95Ms != 19 {
		t.Errorf("latencies = %+v", ss)
	}
	if ss[1].VUs != 25 || ss[1].AppConnections != 17 || ss[1].AppMemMiB != 120.25 {
		t.Errorf("second sample = %+v", ss[1])
	}
	tot := a.Totals()
	if tot.Requests != 15 || tot.Errors != 2 || tot.PeakVUs != 25 || tot.DroppedIters != 3 || tot.PeakConns != 17 {
		t.Errorf("totals = %+v", tot)
	}
	if tot.MedianMs < 10 || tot.MedianMs > 120 {
		t.Errorf("median = %v", tot.MedianMs)
	}
}

func TestCountConnections_CountsOnlyEstablishedToTheLocalAWSPort(t *testing.T) {
	dump := `  sl  local_address rem_address   st tx_queue rx_queue
   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1 1
   1: 0A000002:C001 0A000003:11D6 01 00000000:00000000 00:00000000 00000000     0        0 2 1
   2: 0A000002:C002 0A000003:11D6 01 00000000:00000000 00:00000000 00000000     0        0 3 1
   3: 0A000002:C003 0A000003:11D6 06 00000000:00000000 00:00000000 00000000     0        0 4 1
   4: 0A000002:C004 0A000003:0050 01 00000000:00000000 00:00000000 00000000     0        0 5 1
`
	if n := CountConnections(dump, 4566); n != 2 {
		t.Errorf("connections = %d, want 2 (two ESTABLISHED to :4566; a closing one and one to :80 do not count)", n)
	}
}

func TestParsing_DockerStatsFigures(t *testing.T) {
	if parsePercent("12.50%") != 12.5 || parseMiB("20.5MiB / 7.6GiB") != 20.5 || parseMiB("1.5GiB / 8GiB") != 1536 || parseMiB("512KiB / 1GiB") != 0.5 {
		t.Errorf("parse: %v %v %v %v", parsePercent("12.50%"), parseMiB("20.5MiB / 7.6GiB"), parseMiB("1.5GiB / 8GiB"), parseMiB("512KiB / 1GiB"))
	}
}

func TestSelfCheck_NoClaimUnlessEveryCheckPasses(t *testing.T) {
	good := Totals{Requests: 1000, MedianMs: 25}
	if c := SelfCheck(good, 30, 50, true); !c.ClaimTiming || len(c.Reasons) != 0 {
		t.Errorf("a clean run: %+v", c)
	}
	for name, tc := range map[string]struct {
		t        Totals
		avg      float64
		sampled  bool
		contains string
	}{
		"generator busy":     {good, 91, true, "used 91%"},
		"cannot sample":      {good, 0, false, "could not be sampled"},
		"iterations dropped": {Totals{Requests: 1000, MedianMs: 25, DroppedIters: 4}, 10, true, "could not start 4"},
		"too fast to time":   {Totals{Requests: 1000, MedianMs: 0.9}, 10, true, "below 3 ms"},
		"nothing completed":  {Totals{}, 10, true, "nothing to measure"},
	} {
		c := SelfCheck(tc.t, tc.avg, 100, tc.sampled)
		if c.ClaimTiming || !strings.Contains(strings.Join(c.Reasons, " "), tc.contains) {
			t.Errorf("%s: %+v", name, c)
		}
	}
}

func TestJudge_OversizedPool_NeedsAStatedLimit_AndTheLoadActuallyApplied(t *testing.T) {
	plan := okPlan()
	reached := Totals{Requests: 500, PeakVUs: 40, PeakConns: 38, ErrorRate: 0.01}
	if v := Judge("oversized_pool", plan, reached, 20); v.Outcome != Confirmed || !strings.Contains(v.Evidence, "allows 20 connections") || !strings.Contains(v.Evidence, "measured on your machine") {
		t.Errorf("seeded: %+v", v)
	}
	control := Totals{Requests: 500, PeakVUs: 40, PeakConns: 8}
	if v := Judge("oversized_pool", plan, control, 20); v.Outcome != NotConfirmed {
		t.Errorf("control: %+v", v)
	}
	if v := Judge("oversized_pool", plan, reached, 0); v.Outcome != Inconclusive {
		t.Errorf("no stated limit: %+v", v)
	}
	if v := Judge("oversized_pool", plan, Totals{Requests: 100, PeakVUs: 5, PeakConns: 3}, 20); v.Outcome != Inconclusive || !strings.Contains(v.Evidence, "did not apply the load") {
		t.Errorf("load never reached: %+v", v)
	}
	if v := Judge("n_plus_one", plan, reached, 20); v.Outcome != Inconclusive {
		t.Errorf("a pattern with no rule: %+v", v)
	}
	if v := Judge("", plan, reached, 20); v.Outcome != Inconclusive {
		t.Errorf("no hypothesis: %+v", v)
	}
}

func TestMeasuredCosts_OnlyWhenTheRunCanBeTrusted_AndAlwaysTagged(t *testing.T) {
	plan := okPlan()
	tot := Totals{Requests: 2000, PeakVUs: 40, PeakConns: 40, PeakAppMemMiB: 90}
	c := MeasuredCosts(tot, plan, GeneratorCheck{ClaimTiming: true}, 50) // 50% of a core for 20 s = 10 core-seconds / 2000 requests
	if !c.Available || c.CPUMsPerReq != 5 || c.PeakMemMiB != 90 || c.ConnsPerUser != 1 || c.Tag != "measured locally" {
		t.Errorf("costs = %+v", c)
	}
	d := MeasuredCosts(tot, plan, GeneratorCheck{ClaimTiming: false, Reasons: []string{"the generator was busy."}}, 50)
	if d.Available || !strings.Contains(d.Why, "generator was busy") {
		t.Errorf("a distorted run offered costs: %+v", d)
	}
}

// ---- the run, against a fake docker -------------------------------------------------------

type fakeRunner struct {
	mu    sync.Mutex
	calls []string
	k6    func(out io.Writer)
	fail  bool
}

func (f *fakeRunner) Run(ctx context.Context, _ string, _ []string, out io.Writer, name string, args ...string) error {
	f.mu.Lock()
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	f.mu.Unlock()
	switch {
	case len(args) > 0 && args[0] == "run":
		if f.fail {
			io.WriteString(out, "ERRO[0000] could not parse script")
			return fmt.Errorf("exit 1")
		}
		f.k6(out)
		return nil
	case len(args) > 0 && args[0] == "stats":
		fmt.Fprintf(out, "{\"Name\":\"app\",\"CPUPerc\":\"40.00%%\",\"MemUsage\":\"50MiB / 1GiB\"}\n{\"Name\":\"%s\",\"CPUPerc\":\"20.00%%\",\"MemUsage\":\"90MiB / 1GiB\"}\n", "preflight-k6-run1-lt1")
	case len(args) > 0 && args[0] == "exec":
		io.WriteString(out, "  1: 0A000002:C001 0A000003:11D6 01 00000000:00000000 00:00000000 00000000 0 0 2 1\n")
	}
	return nil
}

func waitDone(t *testing.T, l *Live) Result {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r := l.Snapshot(); r.Status != Running {
			return r
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the run did not finish")
	return Result{}
}

// The page asks once a second and stops at the first answer that is not "running". That answer has to have the result.
func TestSnapshot_ARunThatHasEndedHasItsResult(t *testing.T) {
	base := time.Now().UTC()
	f := &fakeRunner{k6: func(out io.Writer) { out.Write(append(pt("http_reqs", base, 1), '\n')) }}
	for range 300 {
		l, err := Start(context.Background(), Deps{Runner: f, Network: "n", RunID: "run1"}, "lt1", "api", okPlan(), "app", 8080, "oversized_pool", 20)
		if err != nil {
			t.Fatal(err)
		}
		r := l.Snapshot()
		for ; r.Status == Running; r = l.Snapshot() {
			if r.Check.Reasons == nil {
				t.Fatal("while it runs, the reasons are null in the answer and not an empty list")
			}
		}
		if r.Verdict == nil || r.Check.Reasons == nil || r.Costs.Tag == "" && r.Costs.Why == "" {
			t.Fatalf("a run that is %s has no result: %+v", r.Status, r)
		}
	}
}

func TestStart_RunsK6InAContainerOnTheAppsNetwork_AndReportsWhatItSaw(t *testing.T) {
	f := &fakeRunner{k6: func(out io.Writer) {
		base := time.Now().UTC()
		for i := 0; i < 50; i++ {
			out.Write(append(pt("http_reqs", base, 1), '\n'))
			out.Write(append(pt("http_req_duration", base, 30), '\n'))
			out.Write(append(pt("http_req_failed", base, 0), '\n'))
		}
		out.Write(append(pt("vus", base, 40), '\n'))
		time.Sleep(60 * time.Millisecond) // long enough for a resource sample
	}}
	d := Deps{Runner: f, Network: "preflight-net-run1", RunID: "run1", Env: nil, Poll: 20 * time.Millisecond}
	plan := okPlan()
	l, err := Start(context.Background(), d, "lt1", "api", plan, "app", 8080, "oversized_pool", 20)
	if err != nil {
		t.Fatal(err)
	}
	r := waitDone(t, l)
	if r.Status != Done || r.Totals.Requests != 50 || r.Totals.PeakVUs != 40 || r.Label != "measured on your machine" {
		t.Fatalf("result = %+v", r)
	}
	all := strings.Join(f.calls, "\n")
	for _, want := range []string{"--network preflight-net-run1", "--cpus 1", K6Image, "--label preflight.run=run1", "rm -f preflight-k6-run1-lt1", "--out json=/dev/stdout"} {
		if !strings.Contains(all, want) {
			t.Errorf("commands lack %q:\n%s", want, all)
		}
	}
	for _, bad := range []string{" -p ", "--publish", "--privileged", " -v ", "--volume", "--network host"} {
		if strings.Contains(all, bad) {
			t.Errorf("the generator container has %q", bad)
		}
	}
	if r.Verdict == nil || r.Check.Reasons == nil {
		t.Errorf("verdict/self-check missing: %+v", r)
	}
	if !r.Provenance.IsFunctionalObservation() {
		t.Errorf("provenance = %+v", r.Provenance)
	}
	// Median 30 ms and a generator at 20% CPU: this run's timing may be claimed.
	if !r.Check.ClaimTiming {
		t.Errorf("self-check = %+v", r.Check)
	}
}

// An app can find the local AWS at another port than 4566. Its connections are counted there.
func TestStart_CountsTheConnectionsAtThePortOfTheApp(t *testing.T) {
	for port, want := range map[int]int{0: 1, 4566: 1, 51234: 0} { // the fake app has one, to 4566
		f := &fakeRunner{k6: func(out io.Writer) {
			out.Write(append(pt("http_reqs", time.Now().UTC(), 1), '\n'))
			time.Sleep(60 * time.Millisecond)
		}}
		l, err := Start(context.Background(), Deps{Runner: f, Network: "n", RunID: "run1", AWSPort: port, Poll: 20 * time.Millisecond}, "lt1", "api", okPlan(), "app", 8080, "", 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := waitDone(t, l).Totals.PeakConns; got != want {
			t.Errorf("port %d: %d connections, want %d", port, got, want)
		}
	}
}

func TestStart_AGeneratorThatCannotStartIsAFailedRunWithItsReason_AndOneRunAtATime(t *testing.T) {
	f := &fakeRunner{fail: true}
	d := Deps{Runner: f, Network: "n", RunID: "run1", Poll: 20 * time.Millisecond}
	l, _ := Start(context.Background(), d, "lt1", "api", okPlan(), "app", 8080, "", 0)
	r := waitDone(t, l)
	if r.Status != Failed || !strings.Contains(r.Error, "could not parse script") {
		t.Errorf("result = %+v", r)
	}
	if _, err := Start(context.Background(), d, "x", "api", Plan{}, "app", 8080, "", 0); err == nil {
		t.Error("an invalid plan started")
	}

	slow := &fakeRunner{k6: func(out io.Writer) { time.Sleep(300 * time.Millisecond) }}
	reg := &Registry{}
	d2 := Deps{Runner: slow, Network: "n", RunID: "run1", Poll: 50 * time.Millisecond}
	if _, err := reg.Begin(context.Background(), d2, "api", okPlan(), "app", 8080, "", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Begin(context.Background(), d2, "api", okPlan(), "app", 8080, "", 0); err == nil {
		t.Error("two load tests ran at once")
	}
}

func TestCancel_StopsTheRunAndRemovesTheGenerator(t *testing.T) {
	f := &fakeRunner{k6: func(out io.Writer) { time.Sleep(2 * time.Second) }}
	f2 := &cancelAware{fakeRunner: f}
	d := Deps{Runner: f2, Network: "n", RunID: "run1", Poll: 20 * time.Millisecond}
	l, _ := Start(context.Background(), d, "lt1", "api", okPlan(), "app", 8080, "", 0)
	time.Sleep(50 * time.Millisecond)
	l.Cancel()
	r := waitDone(t, l)
	if r.Status != Cancelled {
		t.Errorf("status = %s", r.Status)
	}
	if !strings.Contains(strings.Join(f.calls, "\n"), "rm -f preflight-k6-run1-lt1") {
		t.Error("the generator container was left behind")
	}
}

type cancelAware struct{ *fakeRunner }

func (c *cancelAware) Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	if len(args) > 0 && args[0] == "run" {
		c.mu.Lock()
		c.calls = append(c.calls, name+" "+strings.Join(args, " "))
		c.mu.Unlock()
		<-ctx.Done()
		return ctx.Err()
	}
	return c.fakeRunner.Run(ctx, dir, env, out, name, args...)
}

func TestValidImage_RequiresAFixedTagOrDigest_AndNothingThatCouldBeAnOption(t *testing.T) {
	for _, ok := range []string{"grafana/k6:2.3.0", "registry.example.com:5000/team/k6:1.2.3", "grafana/k6@sha256:" + strings.Repeat("a", 64)} {
		if why := ValidImage(ok); why != "" {
			t.Errorf("%q refused: %s", ok, why)
		}
	}
	for _, bad := range []string{"", "grafana/k6", "grafana/k6:latest", "-v/x:1", "grafana/k6:2.3.0 --privileged", "grafana/k6:2.3.0\n--net=host", "Grafana/k6:1", "a/../b:1", "x:1;rm"} {
		if ValidImage(bad) == "" {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestStart_RunsTheImageChosenInSettings_AndRefusesABadOneBeforeAnythingStarts(t *testing.T) {
	f := &fakeRunner{k6: func(out io.Writer) {}}
	d := Deps{Runner: f, Network: "n", RunID: "run1", Poll: 20 * time.Millisecond, Image: "registry.example.com/team/k6:1.2.3"}
	l, err := Start(context.Background(), d, "lt1", "api", okPlan(), "app", 8080, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, l)
	if all := strings.Join(f.calls, "\n"); !strings.Contains(all, "registry.example.com/team/k6:1.2.3") || strings.Contains(all, K6Image) {
		t.Errorf("the chosen image was not the one run:\n%s", all)
	}
	bad := &fakeRunner{k6: func(out io.Writer) {}}
	if _, err := Start(context.Background(), Deps{Runner: bad, Network: "n", RunID: "r", Image: "grafana/k6:latest"}, "lt1", "api", okPlan(), "app", 8080, "", 0); err == nil || len(bad.calls) != 0 {
		t.Errorf("a floating image started: err=%v calls=%d", err, len(bad.calls))
	}
}
