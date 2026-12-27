package locallab

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/generate"
	"preflight/validate"
)

// mgrRunner records commands and lets a test decide what each tofu apply does.
type mgrRunner struct {
	mu      sync.Mutex
	calls   [][]string
	applies int
	// apply is called with the 1-based apply number; it may block until ctx is done.
	apply func(ctx context.Context, n int, stdout io.Writer) error
	// remove, when set, runs in place of docker rm; it may block.
	remove func()
}

func (r *mgrRunner) Run(ctx context.Context, _ string, _ []string, stdout io.Writer, name string, args ...string) error {
	r.mu.Lock()
	r.calls = append(r.calls, append([]string{name}, args...))
	n := 0
	if name == "tofu" && args[0] == "apply" {
		r.applies++
		n = r.applies
	}
	apply, remove := r.apply, r.remove
	r.mu.Unlock()
	if name != "tofu" {
		if args[0] == "rm" && remove != nil {
			remove()
		}
		return nil
	}
	switch args[0] {
	case "version":
		io.WriteString(stdout, `{"terraform_version":"1.13.1"}`)
	case "apply":
		if apply != nil {
			return apply(ctx, n, stdout)
		}
		io.WriteString(stdout, applyOK)
	case "output":
		io.WriteString(stdout, `{"bucket":{"value":"assets"}}`)
	}
	return nil
}

func (r *mgrRunner) count(name, sub string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, c := range r.calls {
		if c[0] == name && len(c) > 1 && c[1] == sub {
			n++
		}
	}
	return n
}

// removed reports the containers that were removed together with the volume Docker made for them. The image of Floci asks for one
// (/app/data), and without -v it stays on the computer, one for each environment.
func (r *mgrRunner) removed() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, c := range r.calls {
		if c[0] == "docker" && c[1] == "rm" && slices.Contains(c, "-v") {
			out = append(out, c[len(c)-1])
		}
	}
	return out
}

type mgrHarness struct {
	t      *testing.T
	m      *Manager
	r      *mgrRunner
	mu     sync.Mutex
	events []Event
}

func newMgr(t *testing.T) *mgrHarness {
	h := &mgrHarness{t: t, r: &mgrRunner{}}
	h.m = NewManager("run", func(e Event) {
		h.mu.Lock()
		h.events = append(h.events, e)
		h.mu.Unlock()
	})
	h.m.Debounce = 40 * time.Millisecond
	h.m.NewLab = func(runID string, emit func(Event)) *Lab {
		l := NewLab(runID, emit)
		l.Runner, l.Port, l.StartTimeout = h.r, fakeFloci(t, validate.FlociVersion(), FlociAccount), 5*time.Second
		return l
	}
	t.Cleanup(func() { h.m.Close(context.Background()) })
	return h
}

func (h *mgrHarness) design() Design { return Design{Bundle: testBundle(s3Bundle)} }

func (h *mgrHarness) phases() []Phase {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Phase, len(h.events))
	for i, e := range h.events {
		out[i] = e.Phase
	}
	return out
}

func (h *mgrHarness) has(p Phase, gen int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range h.events {
		if e.Phase == p && (gen == 0 || e.Generation == gen) {
			return true
		}
	}
	return false
}

func (h *mgrHarness) waitFor(p Phase, gen int) {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if h.has(p, gen) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatalf("timed out waiting for phase %q (generation %d); saw %v", p, gen, h.phases())
}

// block returns an apply func that blocks apply number n until release is closed or the
// build is cancelled, and lets every other apply succeed.
func block(n int, started chan<- struct{}, release <-chan struct{}) func(context.Context, int, io.Writer) error {
	return func(ctx context.Context, i int, stdout io.Writer) error {
		if i != n {
			io.WriteString(stdout, applyOK)
			return nil
		}
		close(started)
		select {
		case <-release:
			io.WriteString(stdout, applyOK)
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func TestManager_DebouncesBurstIntoOneBuild(t *testing.T) {
	h := newMgr(t)
	for i := 0; i < 5; i++ {
		h.m.Submit(h.design())
		time.Sleep(5 * time.Millisecond)
	}
	h.waitFor(PhaseReady, 1)
	if n := h.r.count("docker", "run"); n != 1 {
		t.Errorf("builds = %d, want 1 for a burst of 5 edits", n)
	}
	pending := 0
	for _, p := range h.phases() {
		if p == PhasePending {
			pending++
		}
	}
	if pending != 1 {
		t.Errorf("pending events = %d, want 1 (one per quiet period, not per edit)", pending)
	}
	if h.m.Current() == nil || h.m.Current().FlociVersion != validate.FlociVersion() {
		t.Errorf("Current() = %+v after a successful build", h.m.Current())
	}
}

func TestManager_KeepsPreviousUntilSwap(t *testing.T) {
	h := newMgr(t)
	h.m.Submit(h.design())
	h.waitFor(PhaseReady, 1)
	first := h.m.Current()

	started, release := make(chan struct{}), make(chan struct{})
	h.r.mu.Lock()
	h.r.apply = block(2, started, release)
	h.r.mu.Unlock()
	h.m.Submit(h.design())
	<-started // build 2 is mid-apply

	if h.m.Current() != first {
		t.Error("Current() changed before the new environment was ready")
	}
	if rm := h.r.removed(); len(rm) != 0 {
		t.Errorf("containers removed while the rebuild was still running: %v", rm)
	}
	close(release)
	h.waitFor(PhaseReady, 2)
	if h.m.Current() == first {
		t.Error("Current() did not move to the new environment after the swap")
	}
	h.waitFor(PhaseTornDown, 1)
	if rm := h.r.removed(); len(rm) != 1 || rm[0] != ContainerName("run-1") {
		t.Errorf("removed = %v, want exactly the old environment %s", rm, ContainerName("run-1"))
	}
	var sw, rdy int
	for i, p := range h.phases() {
		if p == PhaseSwapping {
			sw = i
		}
		if p == PhaseReady {
			rdy = i
		}
	}
	if sw == 0 || rdy < sw {
		t.Errorf("swapping must precede ready; phases %v", h.phases())
	}
}

// Removing the old environment can take a while. The new one is ready before that, a change that comes
// meanwhile is built afterwards, and Close still waits until everything is gone.
func TestManager_ReadyDoesNotWaitForTheOldEnvironmentToGo(t *testing.T) {
	h := newMgr(t)
	h.m.Submit(h.design())
	h.waitFor(PhaseReady, 1)
	removing, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	h.r.mu.Lock()
	h.r.remove = func() { once.Do(func() { close(removing); <-release }) }
	h.r.mu.Unlock()
	h.m.Submit(h.design())
	<-removing
	if !h.has(PhaseReady, 2) || h.has(PhaseTornDown, 1) {
		t.Fatalf("phases = %v; want the new environment ready while the old one is still being removed", h.phases())
	}
	h.m.Submit(h.design())
	if n := h.r.count("docker", "run"); n != 2 {
		t.Errorf("%d builds; the third must wait", n)
	}
	close(release)
	h.waitFor(PhaseReady, 3)
	if err := h.m.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rm := h.r.removed(); len(rm) != 3 {
		t.Errorf("removed = %v; want all three environments", rm)
	}
}

func TestManager_FailedRebuildKeepsPreviousAndCleansUp(t *testing.T) {
	h := newMgr(t)
	h.m.Submit(h.design())
	h.waitFor(PhaseReady, 1)
	first := h.m.Current()

	h.r.mu.Lock()
	h.r.apply = func(_ context.Context, _ int, stdout io.Writer) error {
		io.WriteString(stdout, `{"type":"diagnostic","diagnostic":{"severity":"error","summary":"boom","detail":"d","address":"aws_s3_bucket.assets"}}`+"\n")
		return errors.New("exit 1")
	}
	h.r.mu.Unlock()
	h.m.Submit(h.design())
	h.waitFor(PhaseKeptPrevious, 2)

	if h.m.Current() != first {
		t.Error("a failed rebuild replaced the last good environment")
	}
	rm := strings.Join(h.r.removed(), ",")
	if !strings.Contains(rm, ContainerName("run-2")) || strings.Contains(rm, ContainerName("run-1")) {
		t.Errorf("removed = %s; want the failed build's container removed and the good one kept", rm)
	}
	if !h.has(PhaseFailed, 2) {
		t.Error("the failure itself was not reported")
	}
}

func TestManager_ChangeDuringBuildWaitsThenRebuilds(t *testing.T) {
	h := newMgr(t)
	started, release := make(chan struct{}), make(chan struct{})
	h.r.apply = block(1, started, release)
	h.m.Submit(h.design())
	<-started

	h.m.Submit(h.design()) // lands mid-build
	time.Sleep(150 * time.Millisecond)
	if n := h.r.count("docker", "run"); n != 1 {
		t.Fatalf("a second build started while the first was running (docker run x%d)", n)
	}
	if !h.has(PhasePending, 0) {
		t.Error("no pending event for a change made mid-build")
	}
	close(release)
	h.waitFor(PhaseReady, 2)
	if n := h.r.count("docker", "run"); n != 2 {
		t.Errorf("builds = %d, want 2 (the running one, then the rebuild)", n)
	}
}

func TestManager_CancelStopsAndCleansUp(t *testing.T) {
	h := newMgr(t)
	h.m.Submit(h.design())
	h.waitFor(PhaseReady, 1)
	first := h.m.Current()

	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	h.r.mu.Lock()
	h.r.apply = block(2, started, release)
	h.r.mu.Unlock()
	h.m.Submit(h.design())
	<-started

	if err := h.m.Cancel(context.Background()); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if !h.has(PhaseCancelling, 2) || !h.has(PhaseCancelled, 2) {
		t.Errorf("cancel events missing; phases %v", h.phases())
	}
	// Said at once, so that the error of the tofu that was cut off is not taken for a failure.
	if p := h.phases(); slices.Index(p, PhaseCancelling) > slices.Index(p, PhaseFailed) || p[len(p)-1] != PhaseCancelled {
		t.Errorf("phases = %v; want cancelling before what it cuts off, and cancelled last", p)
	}
	if h.m.Current() != first {
		t.Error("cancel replaced the last good environment")
	}
	rm := strings.Join(h.r.removed(), ",")
	if !strings.Contains(rm, ContainerName("run-2")) || strings.Contains(rm, ContainerName("run-1")) {
		t.Errorf("removed = %s; want the cancelled build's container gone and the good one kept", rm)
	}
	// Nothing rebuilds afterwards.
	time.Sleep(120 * time.Millisecond)
	if n := h.r.count("docker", "run"); n != 2 {
		t.Errorf("builds = %d after cancel, want 2", n)
	}
}

// A Cancel that comes when the build has already failed and is being cleaned up still ends the stream.
func TestManager_ACancelThatComesTooLateDoesNotLeaveItCancelling(t *testing.T) {
	h := newMgr(t)
	inCleanup, release := make(chan struct{}), make(chan struct{})
	h.r.apply = func(context.Context, int, io.Writer) error { return errors.New("exit status 1") }
	h.r.remove = func() { close(inCleanup); <-release }
	h.m.Submit(h.design())
	<-inCleanup
	done := make(chan error)
	go func() { done <- h.m.Cancel(context.Background()) }()
	h.waitFor(PhaseCancelling, 1)
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if p := h.phases(); p[len(p)-1] != PhaseCancelled {
		t.Errorf("phases = %v; the last one must not be cancelling", p)
	}
}

func TestManager_CancelBeforeBuildStartsDropsThePendingRebuild(t *testing.T) {
	h := newMgr(t)
	h.m.Debounce = time.Hour
	h.m.Submit(h.design())
	if err := h.m.Cancel(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !h.has(PhaseCancelled, 0) || h.r.count("docker", "run") != 0 {
		t.Errorf("phases %v, builds %d", h.phases(), h.r.count("docker", "run"))
	}
}

func TestManager_EventStreamIsContiguousAndTagged(t *testing.T) {
	h := newMgr(t)
	h.m.Submit(h.design())
	h.waitFor(PhaseReady, 1)
	h.m.Submit(h.design())
	h.waitFor(PhaseReady, 2)
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, e := range h.events {
		if e.Seq != i+1 || e.RunID != "run" {
			t.Fatalf("event %d = seq %d run %q; want one contiguous stream under the manager's run id", i, e.Seq, e.RunID)
		}
		if e.Phase != PhasePending && e.Generation == 0 {
			t.Errorf("event %d (%s) has no generation", i, e.Phase)
		}
	}
}

func TestManager_StaticCheckFailureKeepsPrevious(t *testing.T) {
	h := newMgr(t)
	h.m.Submit(h.design())
	h.waitFor(PhaseReady, 1)
	first := h.m.Current()
	d := h.design()
	d.StaticCheck = func(context.Context) error { return errors.New("a hard requirement is unsatisfied") }
	h.m.Submit(d)
	h.waitFor(PhaseKeptPrevious, 2)
	if h.m.Current() != first || h.r.count("docker", "run") != 1 {
		t.Errorf("a design that fails the static checks started a build (docker run x%d)", h.r.count("docker", "run"))
	}
}

var _ = generate.Bundle{}

// Live: real Floci and real OpenTofu. Build, rebuild with a swap, a failed rebuild that
// keeps the good environment, and a cancel mid-build that leaves no container and no
// tofu process behind. Opt-in like the other live tests.
func TestManager_Live(t *testing.T) {
	if os.Getenv("PREFLIGHT_LOCALLAB_LIVE") == "" {
		t.Skip("PREFLIGHT_LOCALLAB_LIVE not set")
	}
	for _, bin := range []string{"docker", "tofu"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not on PATH")
		}
	}
	runID := "mgr-live-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	var mu sync.Mutex
	var events []Event
	m := NewManager(runID, func(e Event) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
		t.Logf("gen %d %-13s %s", e.Generation, e.Phase, e.Message)
	})
	m.Debounce = 300 * time.Millisecond
	m.NewLab = func(id string, emit func(Event)) *Lab {
		l := NewLab(id, emit)
		l.Runner = ExecRunner{}
		return l
	}
	t.Cleanup(func() { m.Close(context.Background()) })
	wait := func(p Phase, gen int) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Minute)
		for time.Now().Before(deadline) {
			mu.Lock()
			for _, e := range events {
				if e.Phase == p && e.Generation == gen {
					mu.Unlock()
					return
				}
			}
			mu.Unlock()
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s in generation %d", p, gen)
	}
	containers := func() []string {
		out, _ := exec.Command("docker", "ps", "-a", "--filter", "name=preflight-locallab-"+runID, "--format", "{{.Names}}").Output()
		return strings.Fields(string(out))
	}

	// 1. First build.
	m.Submit(Design{Bundle: testBundle(s3Bundle)})
	wait(PhaseReady, 1)
	first := m.Current()
	if first == nil || len(containers()) != 1 {
		t.Fatalf("after build 1: current=%v containers=%v", first, containers())
	}

	// 2. A change: rebuild, swap, old environment gone.
	m.Submit(Design{Bundle: testBundle(strings.Replace(s3Bundle, `bucket = "assets"`, `bucket = "assets2"`, 1))})
	wait(PhaseReady, 2)
	if m.Current() == first || m.Current().Endpoint == first.Endpoint {
		t.Error("the swap did not move to a separate environment")
	}
	wait(PhaseTornDown, 1) // the old one goes after "ready"
	if c := containers(); len(c) != 1 || !strings.HasSuffix(c[0], "-2") {
		t.Errorf("after swap, containers = %v; want only generation 2", c)
	}

	// 3. A failing rebuild leaves generation 2 running.
	good := m.Current()
	m.Submit(Design{Bundle: testBundle(s3Bundle), StaticCheck: func(context.Context) error { return errors.New("forced failure") }})
	wait(PhaseKeptPrevious, 3)
	if m.Current() != good {
		t.Error("a failed rebuild replaced the good environment")
	}
	if c := containers(); len(c) != 1 || !strings.HasSuffix(c[0], "-2") {
		t.Errorf("after a failed rebuild, containers = %v; want only generation 2", c)
	}

	// 4. Cancel mid-build: wait until OpenTofu is running (init downloads the provider), then cancel.
	m.Submit(Design{Bundle: testBundle(s3Bundle)})
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		mu.Lock()
		applying := false
		for _, e := range events {
			if e.Generation == 4 && e.Phase == PhasePreflight && strings.HasPrefix(e.Message, "Preparing OpenTofu") {
				applying = true
			}
		}
		mu.Unlock()
		if applying {
			break
		}
	}
	if err := m.Cancel(context.Background()); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	wait(PhaseCancelled, 4)
	if m.Current() != good {
		t.Error("cancel replaced the good environment")
	}
	if c := containers(); len(c) != 1 || !strings.HasSuffix(c[0], "-2") {
		t.Errorf("after cancel, containers = %v; want only generation 2", c)
	}
	if out, _ := exec.Command("pgrep", "-f", "preflight-locallab-[0-9]").Output(); len(strings.TrimSpace(string(out))) > 0 {
		t.Errorf("tofu processes left running after cancel: %s", out)
	}

	// 5. Close removes everything.
	if err := m.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if c := containers(); len(c) != 0 {
		t.Errorf("containers left after Close: %v", c)
	}
}

// A shared Floci server (PC-181) holds one environment at a time, so a rebuild removes the
// previous environment BEFORE building the next, says so, and offers no last-good fallback.
func externalMgr(t *testing.T) *mgrHarness {
	h := newMgr(t)
	port := fakeFloci(t, validate.FlociVersion(), FlociAccount)
	h.m.ExternalEndpoint = "http://127.0.0.1:" + strconv.Itoa(port)
	return h
}

func (r *mgrRunner) order() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, c := range r.calls {
		if c[0] == "tofu" && len(c) > 1 && (c[1] == "apply" || c[1] == "destroy") {
			out = append(out, c[1])
		}
		if c[0] == "docker" {
			out = append(out, "docker-"+c[1])
		}
	}
	return out
}

func TestManager_External_ReplacesInPlace_RemovingThePreviousEnvironmentFirst(t *testing.T) {
	h := externalMgr(t)
	h.m.Submit(h.design())
	h.waitFor(PhaseReady, 1)
	first := h.m.Current()

	h.m.Submit(h.design())
	h.waitFor(PhaseReady, 2)
	if h.m.Current() == first || h.m.Current() == nil {
		t.Error("the current environment did not move to the new build")
	}
	if got := strings.Join(h.r.order(), ","); got != "apply,destroy,apply" {
		t.Errorf("tofu order = %s; want the previous environment destroyed BEFORE the new apply (apply,destroy,apply), and no docker at all", got)
	}
	if !h.has(PhaseReplacing, 2) {
		t.Errorf("no replacing event, so the user is not told why there is no fallback; phases %v", h.phases())
	}
	if h.has(PhaseSwapping, 2) {
		t.Error("a swap was announced although a shared server cannot hold two environments")
	}
}

func TestManager_External_AFailedRebuildLeavesNothingRunning_AndFailedStaticChecksCostNothing(t *testing.T) {
	h := externalMgr(t)
	h.m.Submit(h.design())
	h.waitFor(PhaseReady, 1)

	// A design that fails the static checks does not touch the running environment.
	d := h.design()
	d.StaticCheck = func(context.Context) error { return errors.New("a hard requirement is unsatisfied") }
	h.m.Submit(d)
	h.waitFor(PhaseKeptPrevious, 2)
	if h.m.Current() == nil {
		t.Fatal("a design that failed its static checks removed the running environment")
	}
	if got := strings.Join(h.r.order(), ","); got != "apply" {
		t.Errorf("tofu order = %s; the static-check failure must not have destroyed anything", got)
	}

	// A rebuild that fails AFTER the checks has already replaced the previous environment.
	h.r.mu.Lock()
	h.r.apply = func(_ context.Context, _ int, stdout io.Writer) error { return errors.New("exit 1") }
	h.r.mu.Unlock()
	h.m.Submit(h.design())
	h.waitFor(PhaseFailed, 3)
	deadline := time.Now().Add(5 * time.Second)
	for h.m.Current() != nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if h.m.Current() != nil {
		t.Error("a failed rebuild on a shared server still reports a current environment")
	}
	if h.has(PhaseKeptPrevious, 3) {
		t.Error("kept_previous was claimed although the previous environment was removed first")
	}
}

// fakeStage records its lifecycle. A Stage is the work after apply (build apps, connect, run).
type fakeStage struct {
	mu      sync.Mutex
	runs    int
	stops   []int // generations whose stop was called
	failGen int   // fail this generation's Run
	block   chan struct{}
}

func (f *fakeStage) Run(ctx context.Context, env StageEnv, emit func(Event)) (func(context.Context), error) {
	f.mu.Lock()
	f.runs++
	fail, gen := f.failGen == env.Generation, env.Generation
	f.mu.Unlock()
	emit(Event{Phase: PhaseAppBuilding, Step: StepBuild, StepStatus: StepRunning, NodeID: "app", Message: "Building"})
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	stop := func(context.Context) { f.mu.Lock(); f.stops = append(f.stops, gen); f.mu.Unlock() }
	if fail {
		return stop, errors.New("an app could not be built")
	}
	emit(Event{Phase: PhaseAppRunning, Step: StepConnect, NodeID: "app", Message: "Running"})
	return stop, nil
}

func (f *fakeStage) stopped() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.stops...)
}

func (h *mgrHarness) stagedDesign(st Stage) Design { d := h.design(); d.Stage = st; return d }

func TestManager_Stage_RunsAfterApply_EventsJoinTheStream_AndIsRetiredAtSwapAndClose(t *testing.T) {
	h := newMgr(t)
	st := &fakeStage{}
	h.m.Submit(h.stagedDesign(st))
	h.waitFor(PhaseReady, 1)
	if st.runs != 1 || !h.has(PhaseAppBuilding, 1) || !h.has(PhaseAppRunning, 1) {
		t.Fatalf("runs=%d phases=%v; want the stage to run once and its events on generation 1's stream", st.runs, h.phases())
	}
	// Order: applied, then the stage's events, then swapping/ready.
	order := h.phases()
	idx := func(p Phase) int {
		for i, x := range order {
			if x == p {
				return i
			}
		}
		return -1
	}
	if !(idx(PhaseApplied) < idx(PhaseAppBuilding) && idx(PhaseAppRunning) < idx(PhaseReady)) {
		t.Errorf("order = %v; want applied, the stage's events, then ready", order)
	}

	h.m.Submit(h.stagedDesign(st))
	h.waitFor(PhaseReady, 2)
	h.waitFor(PhaseTornDown, 1)
	if got := st.stopped(); len(got) != 1 || got[0] != 1 {
		t.Errorf("stopped generations = %v; want generation 1's apps stopped when generation 2 took over", got)
	}
	if err := h.m.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := st.stopped(); len(got) != 2 || got[1] != 2 {
		t.Errorf("stopped generations after Close = %v; want 1 then 2", got)
	}
}

func TestManager_Stage_AFailingStageFailsTheBuild_KeepsThePreviousEnvironment_AndStopsWhatItStarted(t *testing.T) {
	h := newMgr(t)
	st := &fakeStage{failGen: 2}
	h.m.Submit(h.stagedDesign(st))
	h.waitFor(PhaseReady, 1)
	first := h.m.Current()

	h.m.Submit(h.stagedDesign(st))
	h.waitFor(PhaseKeptPrevious, 2)
	if h.m.Current() != first {
		t.Error("a build whose stage failed replaced the previous environment")
	}
	if !h.has(PhaseFailed, 2) {
		t.Errorf("phases = %v; a stage that stops without a word still has to be reported as failed", h.phases())
	}
	if got := st.stopped(); len(got) != 1 || got[0] != 2 {
		t.Errorf("stopped = %v; want only the failed generation's apps stopped (the previous ones keep running)", got)
	}
	rm := strings.Join(h.r.removed(), ",")
	if !strings.Contains(rm, ContainerName("run-2")) || strings.Contains(rm, ContainerName("run-1")) {
		t.Errorf("removed = %s; want the failed build's Floci removed and the good one kept", rm)
	}
}

func TestManager_Stage_CancelWhileTheStageRunsStopsItAndCleansUp(t *testing.T) {
	h := newMgr(t)
	st := &fakeStage{block: make(chan struct{})}
	h.m.Submit(h.stagedDesign(st))
	deadline := time.Now().Add(10 * time.Second)
	for !h.has(PhaseAppBuilding, 1) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if err := h.m.Cancel(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !h.has(PhaseCancelled, 1) || h.m.Current() != nil {
		t.Errorf("phases %v current %v", h.phases(), h.m.Current())
	}
	if !strings.Contains(strings.Join(h.r.removed(), ","), ContainerName("run-1")) {
		t.Error("the cancelled build's Floci was not removed")
	}
}

// earlyStage is a Stage that has something to do while the infrastructure is being created.
type earlyStage struct {
	fakeStage
	began, ended chan struct{}
}

func (e *earlyStage) Prepare(ctx context.Context, _ StageEnv) func() {
	close(e.began)
	go func() { <-ctx.Done(); close(e.ended) }()
	return func() { <-e.ended }
}

// The early work starts once the guard has passed, while the apply runs, and ends with a build that fails.
func TestManager_Stage_PreparesDuringTheApply_AndStopsWithAFailedBuild(t *testing.T) {
	h := newMgr(t)
	st := &earlyStage{began: make(chan struct{}), ended: make(chan struct{})}
	h.r.apply = func(context.Context, int, io.Writer) error {
		select {
		case <-st.began:
		case <-time.After(5 * time.Second):
			t.Error("nothing was prepared while the apply ran")
		}
		return errors.New("exit status 1")
	}
	h.m.Submit(h.stagedDesign(st))
	h.waitFor(PhaseTornDown, 1)
	select {
	case <-st.ended:
	default:
		t.Error("the early work outlived the build that failed")
	}
	if st.runs != 0 {
		t.Error("the stage ran although the apply failed")
	}
}

// The early work can reach the network, so a build that the guard refuses never starts it.
func TestManager_Stage_PreparesNothingWhenTheGuardRefuses(t *testing.T) {
	h := newMgr(t)
	h.m.NewLab = func(runID string, emit func(Event)) *Lab {
		l := NewLab(runID, emit)
		l.Runner, l.Port, l.StartTimeout = h.r, fakeFloci(t, "9.9.9", FlociAccount), 5*time.Second
		return l
	}
	st := &earlyStage{began: make(chan struct{}), ended: make(chan struct{})}
	h.m.Submit(h.stagedDesign(st))
	h.waitFor(PhaseTornDown, 1)
	select {
	case <-st.began:
		t.Error("the early work began although the guard refused")
	default:
	}
}

// The first build was asked for with a press of a button: it does not wait for more edits.
func TestManager_TheFirstBuildDoesNotWaitForAPause(t *testing.T) {
	h := newMgr(t)
	h.m.Debounce = time.Hour
	h.m.Submit(h.design())
	h.waitFor(PhaseReady, 1)
	h.m.Submit(h.design())
	time.Sleep(3 * firstDelay)
	if n := h.r.count("docker", "run"); n != 1 {
		t.Errorf("%d builds; an edit of a running environment waits for the pause", n)
	}
}
