package locallab

import (
	"context"
	"io"
	"slices"
	"testing"
	"time"
)

// strict starts nothing when its context has already ended, like exec.CommandContext.
type strict struct{ *mgrRunner }

func (r strict) Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return r.mgrRunner.Run(ctx, dir, env, out, name, args...)
}

// slowApps are apps that take until their context ends to stop.
type slowApps struct{ began chan struct{} }

func (s slowApps) Run(context.Context, StageEnv, func(Event)) (func(context.Context), error) {
	return func(ctx context.Context) {
		select {
		case s.began <- struct{}{}:
		default:
		}
		<-ctx.Done()
	}, nil
}

func slowly(t *testing.T) (*mgrHarness, Design, slowApps) {
	h := newMgr(t)
	newLab := h.m.NewLab
	h.m.NewLab = func(runID string, emit func(Event)) *Lab {
		l := newLab(runID, emit)
		l.Runner = strict{h.r}
		return l
	}
	d, apps := h.design(), slowApps{began: make(chan struct{}, 1)}
	d.Stage = apps
	return h, d, apps
}

func closeIn(m *Manager, d time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return m.Close(ctx)
}

// The time for clearing up is used up by the apps. The local AWS goes all the same.
func TestManager_Close_TheContainerGoesAlsoWhenTheTimeIsUp(t *testing.T) {
	h, d, _ := slowly(t)
	h.m.Submit(d)
	h.waitFor(PhaseReady, 1)
	if err := closeIn(h.m, 100*time.Millisecond); err != nil {
		t.Error(err)
	}
	if got, want := h.r.removed(), []string{ContainerName("run-1")}; !slices.Equal(got, want) {
		t.Errorf("removed %v, want %v", got, want)
	}
}

// Close comes while the environment before a rebuild is still being removed: that one goes, and the new one too.
func TestManager_Close_TheNewEnvironmentGoesTooWhenTheOldOneTakesAllTheTime(t *testing.T) {
	h, d, apps := slowly(t)
	h.m.Submit(d)
	h.waitFor(PhaseReady, 1)
	h.m.Submit(d)
	h.waitFor(PhaseReady, 2)
	<-apps.began
	_ = closeIn(h.m, 100*time.Millisecond)
	got := h.r.removed()
	slices.Sort(got)
	if want := []string{ContainerName("run-1"), ContainerName("run-2")}; !slices.Equal(got, want) {
		t.Errorf("removed %v, want %v", got, want)
	}
}

// The environment that was stopped has the names of the first build of the next one.
func TestManager_NothingIsBuiltBeforeTheEnvironmentBeforeIsGone(t *testing.T) {
	h := newMgr(t)
	gone := make(chan struct{})
	h.m.After = gone
	h.m.Submit(h.design())
	h.waitFor(PhaseNotice, 1)
	time.Sleep(50 * time.Millisecond)
	if n := h.r.count("docker", "run"); n != 0 {
		t.Errorf("%d containers were started next to the one that is being removed", n)
	}
	close(gone)
	h.waitFor(PhaseReady, 1)
}

func TestManager_ABuildThatWaitsForTheEnvironmentBeforeCanBeCancelled(t *testing.T) {
	h := newMgr(t)
	h.m.After = make(chan struct{})
	h.m.Submit(h.design())
	h.waitFor(PhaseNotice, 1)
	if err := h.m.Cancel(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !h.has(PhaseCancelled, 1) || h.has(PhaseReady, 1) {
		t.Errorf("phases %v", h.phases())
	}
}
