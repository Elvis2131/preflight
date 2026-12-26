package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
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
