package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"preflight/server"
)

// A runner that works for a while is not a runner that is off, and starting it again would not help.
func TestLocal_ARunnerThatTakesTooLongIsNotSaidToBeOff(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	store := settingsStore(t)
	store.AttachRunner(srv.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := store.StartExport(ctx, "s", orders(t))
	var apiErr *server.APIError
	if !asAPIError(err, &apiErr) || apiErr.Code != "runner_slow" || apiErr.Status != http.StatusGatewayTimeout || strings.Contains(apiErr.Message, "not running") {
		t.Errorf("err = %+v", err)
	}
}

// The page that asked for it is closed. What the person asked for goes on, and is not noted as if the runner had been off.
func TestLocal_StopGoesOnWhenThePageIsClosed(t *testing.T) {
	asked := make(chan struct{})
	var finished atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(asked)
		select {
		case <-r.Context().Done():
		case <-time.After(150 * time.Millisecond):
			finished.Store(true)
		}
	}))
	defer srv.Close()
	store := settingsStore(t)
	store.AttachRunner(srv.URL)
	ctx, closePage := context.WithCancel(context.Background())
	go func() { <-asked; closePage() }()
	if err := store.StopLocal(ctx, "s"); err != nil || !finished.Load() {
		t.Errorf("err = %v, the runner finished: %v", err, finished.Load())
	}
	if v := view(t, store, "s"); strings.Contains(strings.Join(v.Timeline.Notices, " "), "could not confirm") {
		t.Errorf("notices %q", v.Timeline.Notices)
	}
}
