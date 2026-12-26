package pipeline_test

import (
	"context"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/validate/locallab"
	"preflight/validate/pipeline"
)

// oneName is a Docker that keeps the names of its containers. A removal of the environment waits for release.
type oneName struct {
	*labRunner
	mu       sync.Mutex
	there    []string
	conflict string
	release  chan struct{}
}

func (d *oneName) Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	switch name + " " + args[0] {
	case "tofu destroy":
		select {
		case <-d.release:
		case <-time.After(3 * time.Second): // a test that failed ends all the same
		}
	case "docker run":
		n := args[slices.Index(args, "--name")+1]
		d.mu.Lock()
		if slices.Contains(d.there, n) {
			d.conflict = n
		}
		d.there = append(d.there, n)
		d.mu.Unlock()
	case "docker rm":
		d.mu.Lock()
		d.there = slices.DeleteFunc(d.there, func(n string) bool { return n == args[len(args)-1] })
		d.mu.Unlock()
	}
	return d.labRunner.Run(ctx, dir, env, out, name, args...)
}

func (d *oneName) state() (string, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.Join(d.there, " "), d.conflict
}

// Stop, and Build locally again while the environment is still being removed. Both have the same name on this computer: the
// removal must not take the new one.
func TestService_ABuildAfterStopKeepsItsContainer(t *testing.T) {
	s, r := newService(t, queueDoc())
	d := &oneName{labRunner: r, release: make(chan struct{})}
	s.NewLab = func(runID string, emit func(locallab.Event)) *locallab.Lab {
		l := locallab.NewLab(runID, emit)
		l.Runner, l.Port, l.StartTimeout = d, fakeFloci(t), 5*time.Second
		return l
	}
	submit := func() {
		if err := s.Submit("p", pipeline.SubmitRequest{Canvas: queueDoc()}); err != nil {
			t.Fatal(err)
		}
	}
	submit()
	wait(t, s, "p", func(e []locallab.Event) bool { return has(e, locallab.PhaseReady) })
	stopped := make(chan error, 1)
	go func() { stopped <- s.Stop(context.Background(), "p") }()
	for s.State("p").HasEnvironment {
		time.Sleep(time.Millisecond)
	}
	submit()
	wait(t, s, "p", func(e []locallab.Event) bool { return has(e, locallab.PhaseNotice) })
	close(d.release)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	wait(t, s, "p", func(e []locallab.Event) bool { return has(e, locallab.PhaseReady) })
	if there, conflict := d.state(); there != locallab.ContainerName("local-p-1") || conflict != "" {
		t.Errorf("containers %q, name taken %q; want the new environment there", there, conflict)
	}
}
