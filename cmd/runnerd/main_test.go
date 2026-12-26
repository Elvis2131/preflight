package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"syscall"
	"testing"
	"time"
)

type runs struct {
	left time.Duration // how much time was left when Close was asked
	wait bool          // until the context ends
}

func (r *runs) Close(ctx context.Context) error {
	end, _ := ctx.Deadline()
	r.left = time.Until(end)
	if r.wait {
		<-ctx.Done()
	}
	return ctx.Err()
}

// assessd always has a request open that waits for news. The environments are removed all the same: they do not
// have to do with what that request left of the time.
func TestShutDown_AnOpenRequestTakesNoTimeFromRemovingTheEnvironments(t *testing.T) {
	open := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { close(open); <-r.Context().Done() }))
	defer srv.Close()
	go http.Get(srv.URL) //nolint:errcheck,bodyclose // it is cut off
	<-open
	r := &runs{}
	shutDown(srv.Config, r, nil)
	if r.left < time.Minute {
		t.Errorf("the environments had %s to be removed", r.left)
	}
}

func TestShutDown_ASecondSignalEndsItAtOnce(t *testing.T) {
	again := make(chan os.Signal, 1)
	again <- os.Interrupt
	start := time.Now()
	shutDown(&http.Server{}, &runs{wait: true}, again) //nolint:gosec // it never listens
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("it took %s", d)
	}
}

// It ends also when the removal does not: that is what the second signal is for.
func TestShutDown_ASecondSignalDoesNotWaitForARemovalThatHangs(t *testing.T) {
	again := make(chan os.Signal, 1)
	again <- os.Interrupt
	start := time.Now()
	shutDown(&http.Server{}, hanging{}, again) //nolint:gosec // it never listens
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("it took %s", d)
	}
}

type hanging struct{}

func (hanging) Close(context.Context) error { select {} }

// Closing the terminal window of the runner sends SIGHUP, sometimes twice. It ends the runner as Ctrl-C does, with the environments
// removed. Without somebody to receive it, it would end this test.
func TestEndSignals_AClosedTerminalWindowRemovesTheEnvironmentsToo(t *testing.T) {
	sig := endSignals()
	for range 2 {
		if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := <-sig; got != syscall.SIGHUP {
		t.Fatalf("got %v", got)
	}
	r := &cleaning{}
	shutDown(&http.Server{}, r, sig) //nolint:gosec // it never listens
	if !r.finished {
		t.Error("the second one cut the removal off")
	}
}

// cleaning needs a moment to remove what there is.
type cleaning struct{ finished bool }

func (c *cleaning) Close(ctx context.Context) error {
	select {
	case <-ctx.Done():
	case <-time.After(200 * time.Millisecond):
		c.finished = true
	}
	return ctx.Err()
}
