package pipeline

import (
	"context"
	"errors"
	"time"

	"preflight/validate/apprun"
	"preflight/validate/faultinject"
	"preflight/validate/journeyrun"
)

// FaultRequest is the body of POST /v1/local/sessions/{id}/faults.
type FaultRequest struct {
	NodeID  string             `json:"nodeId"`
	Fault   faultinject.Fault  `json:"fault"`
	Request journeyrun.Request `json:"request"`
	// Pattern is the AI hypothesis pattern the test is for, or "" for a plain fault.
	Pattern string `json:"pattern,omitempty"`
}

type faultProber struct{ dockerProber }

func (p faultProber) Do(ctx context.Context, container string, port int, method, path, body string, maxWait time.Duration) (int, int64, error) {
	status, ms, _, err := p.DoWait(ctx, container, port, method, path, body, maxWait)
	return status, ms, err
}

// RunFault injects a fault between the named app and the local AWS, sends the request, and
// reports what the app did. One fault test runs at a time per session: faults on a shared proxy
// would otherwise overlap.
func (s *Service) RunFault(ctx context.Context, id string, req FaultRequest) (faultinject.Result, error) {
	ss := s.session(id, false)
	if ss == nil {
		return faultinject.Result{}, errors.New("no local environment is running for this session")
	}
	ss.mu.Lock()
	live := ss.live
	ss.mu.Unlock()
	if live == nil || ss.mgr.Current() == nil {
		return faultinject.Result{}, errors.New("the local environment is not ready yet")
	}
	if live.Proxy == "" {
		return faultinject.Result{}, errors.New("faults need the managed local AWS: with an external Floci server nothing can sit between your app and it")
	}
	container, ok := live.Containers[req.NodeID]
	if !ok {
		return faultinject.Result{}, live.noApp(req.NodeID)
	}
	if err := validRequest(req.Request); err != nil {
		return faultinject.Result{}, err
	}
	if err := req.Fault.Validate(); err != nil {
		return faultinject.Result{}, err
	}
	if !ss.faultMu.TryLock() {
		return faultinject.Result{}, errors.New("another fault test is running; wait for it to finish")
	}
	defer ss.faultMu.Unlock()

	rr := s.RunRunner
	if rr == nil {
		rr = apprun.ExecRunner{}
	}
	inj := &faultinject.Injector{Runner: rr, Container: live.Proxy}
	pr := faultProber{dockerProber{runner: rr, network: live.Network, runID: live.RunID}}
	return faultinject.Test(ctx, inj, pr, container, req.NodeID,
		faultinject.Request{Method: req.Request.Method, Path: req.Request.Path, Body: req.Request.Body, Port: live.port(req.NodeID, req.Request.Port)}, req.Fault, req.Pattern)
}
