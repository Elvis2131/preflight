package faultinject_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/core"
	"preflight/validate/faultinject"
)

type cmd struct{ args []string }

type fakeDocker struct {
	mu    sync.Mutex
	calls []cmd
	list  string // what the proxies are
	fail  string
}

func (f *fakeDocker) Run(_ context.Context, _ string, _ []string, out io.Writer, name string, args ...string) error {
	f.mu.Lock()
	f.calls = append(f.calls, cmd{append([]string{name}, args...)})
	f.mu.Unlock()
	if len(args) >= 4 && args[3] == "list" {
		io.WriteString(out, f.list)
	}
	if f.fail != "" && strings.Contains(strings.Join(args, " "), f.fail) {
		io.WriteString(out, "boom")
		return errors.New("exit 1")
	}
	return nil
}

func (f *fakeDocker) joined() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		out = append(out, strings.Join(c.args, " "))
	}
	return out
}

func (f *fakeDocker) saw(sub string) bool {
	for _, c := range f.joined() {
		if strings.Contains(c, sub) {
			return true
		}
	}
	return false
}

func inj(f *fakeDocker) *faultinject.Injector {
	return &faultinject.Injector{Runner: f, Container: "tp"}
}

func TestApply_EachFaultBecomesTheRightToxic_AndIsRemoved(t *testing.T) {
	for name, tc := range map[string]struct {
		f    faultinject.Fault
		want []string
	}{
		"latency":   {faultinject.Fault{Kind: faultinject.Latency, LatencyMs: 8000}, []string{"toxic add", "--type latency", "latency=8000"}},
		"jitter":    {faultinject.Fault{Kind: faultinject.Jitter, LatencyMs: 500, JitterMs: 200}, []string{"latency=500", "jitter=200"}},
		"drop":      {faultinject.Fault{Kind: faultinject.Drop, DropPercent: 30}, []string{"--type reset_peer", "--toxicity 0.30"}},
		"bandwidth": {faultinject.Fault{Kind: faultinject.Bandwidth, RateKBps: 10}, []string{"--type bandwidth", "rate=10"}},
		"cut":       {faultinject.Fault{Kind: faultinject.Cut}, []string{"toggle floci"}},
	} {
		d := &fakeDocker{list: "floci\t[::]:4566\tfloci-upstream:4566\tdisabled\t0"}
		remove, err := inj(d).Apply(context.Background(), tc.f)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		all := strings.Join(d.joined(), "\n")
		for _, w := range tc.want {
			if !strings.Contains(all, w) {
				t.Errorf("%s: commands %q lack %q", name, all, w)
			}
		}
		if !strings.Contains(all, "docker exec tp /toxiproxy-cli") {
			t.Errorf("%s: commands are not run inside the Toxiproxy container: %q", name, all)
		}
		remove()
		remove() // idempotent
		if n := strings.Count(strings.Join(d.joined(), "\n"), "toxic delete"); n != 1 {
			t.Errorf("%s: toxic deleted %d times, want exactly once", name, n)
		}
	}
}

func TestApply_ACutIsUndoneByEnablingTheProxyAgain_AndOnlyIfItIsDisabled(t *testing.T) {
	d := &fakeDocker{list: "floci\t[::]:4566\tfloci-upstream:4566\tdisabled\t0"}
	remove, _ := inj(d).Apply(context.Background(), faultinject.Fault{Kind: faultinject.Cut})
	remove()
	if n := strings.Count(strings.Join(d.joined(), "\n"), "toggle floci"); n != 2 {
		t.Errorf("toggled %d times, want 2 (disable, enable)", n)
	}
	d = &fakeDocker{list: "floci\t[::]:4566\tfloci-upstream:4566\tenabled\t0"}
	remove, _ = inj(d).Apply(context.Background(), faultinject.Fault{Kind: faultinject.Cut})
	remove()
	if n := strings.Count(strings.Join(d.joined(), "\n"), "toggle floci"); n != 1 {
		t.Errorf("toggled %d times when already enabled, want 1: a second toggle would cut it again", n)
	}
}

func TestApply_SlowThenDeadCutsAfterTheTimeAndRemovalStopsTheTimer(t *testing.T) {
	d := &fakeDocker{list: "floci\t[::]:4566\tfloci-upstream:4566\tdisabled\t0"}
	remove, err := inj(d).Apply(context.Background(), faultinject.Fault{Kind: faultinject.SlowThenDead, LatencyMs: 100, DeadAfterMs: 40})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if !d.saw("toggle floci") {
		t.Error("the connection was not cut after the stated time")
	}
	remove()

	d2 := &fakeDocker{list: "floci\t[::]:4566\tfloci-upstream:4566\tenabled\t0"}
	remove2, _ := inj(d2).Apply(context.Background(), faultinject.Fault{Kind: faultinject.SlowThenDead, LatencyMs: 100, DeadAfterMs: 200})
	remove2()
	time.Sleep(300 * time.Millisecond)
	if d2.saw("toggle floci") {
		t.Error("a removed fault still cut the connection later")
	}
}

func TestApply_RefusesBadFaultsAndReportsAFailedInjection(t *testing.T) {
	for name, f := range map[string]faultinject.Fault{
		"unknown":       {Kind: "explode"},
		"zero latency":  {Kind: faultinject.Latency},
		"huge latency":  {Kind: faultinject.Latency, LatencyMs: 9999999},
		"jitter > base": {Kind: faultinject.Jitter, LatencyMs: 10, JitterMs: 50},
		"drop 0":        {Kind: faultinject.Drop},
		"drop 101":      {Kind: faultinject.Drop, DropPercent: 101},
		"no rate":       {Kind: faultinject.Bandwidth},
		"never dies":    {Kind: faultinject.SlowThenDead, LatencyMs: 10},
	} {
		d := &fakeDocker{}
		if _, err := inj(d).Apply(context.Background(), f); err == nil || len(d.calls) != 0 {
			t.Errorf("%s: err=%v calls=%d; a bad fault must be refused before any command", name, err, len(d.calls))
		}
	}
	d := &fakeDocker{fail: "toxic add"}
	if _, err := inj(d).Apply(context.Background(), faultinject.Fault{Kind: faultinject.Latency, LatencyMs: 10}); err == nil {
		t.Error("a failed injection was reported as done")
	}
}

type probe struct {
	mu    sync.Mutex
	steps []faultinject.Observation
	i     int
	waits []time.Duration
}

func (p *probe) Do(_ context.Context, _ string, _ int, _, _, _ string, maxWait time.Duration) (int, int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	o := p.steps[p.i]
	p.i++
	p.waits = append(p.waits, maxWait)
	if o.Error != "" {
		return o.Status, o.Ms, errors.New(o.Error)
	}
	return o.Status, o.Ms, nil
}

func ok(ms int64) faultinject.Observation { return faultinject.Observation{Status: 201, Ms: ms} }

func TestJudge_NoTimeout_ConfirmedWhenTheAppWaitsTheWholeDelay_NotConfirmedWhenItGivesUp(t *testing.T) {
	f := faultinject.Fault{Kind: faultinject.Latency, LatencyMs: 8000}
	// A seeded app with no timeout: it waited the whole delay (and more: two calls).
	if o, ev := faultinject.Judge("no_timeout", f, ok(40), ok(16100), ok(40)); o != faultinject.OutcomeConfirmed || !strings.Contains(ev, "nothing cut the wait short") {
		t.Errorf("no timeout: %s %q", o, ev)
	}
	// An app that never answered within the test's own wait is also confirmed.
	hung := faultinject.Observation{Ms: 47000, Error: "curl: (28) Operation timed out", TimedOut: true}
	if o, _ := faultinject.Judge("no_timeout", f, ok(40), hung, ok(40)); o != faultinject.OutcomeConfirmed {
		t.Errorf("hung: %s", o)
	}
	// A correctly configured control: it gave up after about 5 s with a 502.
	if o, ev := faultinject.Judge("no_timeout", f, ok(40), faultinject.Observation{Status: 502, Ms: 5050}, ok(40)); o != faultinject.OutcomeNotConfirmed || !strings.Contains(ev, "limits how long it waits") {
		t.Errorf("control: %s %q", o, ev)
	}
	// The evidence always says what was injected, what was seen, and where the figures come from.
	_, ev := faultinject.Judge("no_timeout", f, ok(40), ok(16100), ok(40))
	for _, w := range []string{"delayed by 8000 ms", "16100 ms", "measured on your machine"} {
		if !strings.Contains(ev, w) {
			t.Errorf("evidence %q lacks %q", ev, w)
		}
	}
}

func TestJudge_NeverGuesses(t *testing.T) {
	f := faultinject.Fault{Kind: faultinject.Latency, LatencyMs: 8000}
	// The request failed before the fault: the fault cannot be blamed.
	if o, _ := faultinject.Judge("no_timeout", f, faultinject.Observation{Status: 500, Ms: 10}, ok(16100), ok(40)); o != faultinject.OutcomeInconclusive {
		t.Errorf("a broken baseline gave %s", o)
	}
	// A pattern/fault pair with no rule is inconclusive, with the observation kept.
	if o, ev := faultinject.Judge("retry_without_backoff", faultinject.Fault{Kind: faultinject.Cut}, ok(40), ok(10), ok(40)); o != faultinject.OutcomeInconclusive || !strings.Contains(ev, "no rule yet") {
		t.Errorf("no rule: %s %q", o, ev)
	}
	// A latency fault says nothing about a different pattern.
	if o, _ := faultinject.Judge("n_plus_one", f, ok(40), ok(16100), ok(40)); o != faultinject.OutcomeInconclusive {
		t.Errorf("unrelated pattern gave %s", o)
	}
	// No hypothesis: an observation only.
	if o, _ := faultinject.Judge("", f, ok(40), ok(16100), ok(40)); o != faultinject.OutcomeInconclusive {
		t.Errorf("no hypothesis gave %s", o)
	}
}

func TestTest_RunsBaselineThenFaultThenRecovery_AlwaysRemovesTheFault_AndIsFunctionalRung1(t *testing.T) {
	d := &fakeDocker{}
	p := &probe{steps: []faultinject.Observation{ok(40), ok(16100), ok(45)}}
	res, err := faultinject.Test(context.Background(), inj(d), p, "app", "api", faultinject.Request{Method: "POST", Path: "/orders", Port: 8080},
		faultinject.Fault{Kind: faultinject.Latency, LatencyMs: 8000}, "no_timeout")
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != faultinject.OutcomeConfirmed || res.Baseline.Ms != 40 || res.During.Ms != 16100 || res.After.Ms != 45 {
		t.Errorf("result = %+v", res)
	}
	if !d.saw("toxic add") || !d.saw("toxic delete") {
		t.Errorf("the fault was not added and removed: %v", d.joined())
	}
	// The wait during the fault is longer than the fault, so the app's own giving up can be told from the test's.
	if p.waits[1] <= 8*time.Second*2 {
		t.Errorf("the wait during the fault was %v; it must comfortably exceed the injected delay", p.waits[1])
	}
	prov := res.Provenance
	if !prov.IsFunctionalObservation() || *prov.Rung != core.Rung1TopologyReplica || res.Label != "measured on your machine" {
		t.Errorf("provenance=%+v label=%q", prov, res.Label)
	}
}

func TestTest_ABadFaultSendsNothing(t *testing.T) {
	p := &probe{}
	if _, err := faultinject.Test(context.Background(), inj(&fakeDocker{}), p, "app", "api", faultinject.Request{}, faultinject.Fault{Kind: "x"}, ""); err == nil || p.i != 0 {
		t.Errorf("err=%v requests=%d", err, p.i)
	}
}

func TestUnsupportedFaultsSayWhy(t *testing.T) {
	ids := map[string]string{}
	for _, u := range faultinject.Unsupported {
		ids[u.ID] = u.Reason
	}
	for _, id := range []string{"az_loss", "region_loss"} {
		if !strings.Contains(ids[id], "Use the sandbox") {
			t.Errorf("%s: %q", id, ids[id])
		}
	}
}
