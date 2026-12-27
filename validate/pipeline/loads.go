package pipeline

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"preflight/validate/apprun"
	"preflight/validate/loadtest"
)

// LoadRequest is the body of POST /v1/local/sessions/{id}/loadtests.
type LoadRequest struct {
	NodeID string        `json:"nodeId"`
	Plan   loadtest.Plan `json:"plan"`
	// Pattern is the AI hypothesis pattern being tested, or "".
	Pattern string `json:"pattern,omitempty"`
	// DeclaredConnectionLimit is how many connections the real database allows, stated by the user
	// (it cannot be known locally). It is only used to judge a pool hypothesis.
	DeclaredConnectionLimit int `json:"declaredConnectionLimit,omitempty"`
	// K6Image is the load generator image chosen in Settings; empty means the pinned default.
	K6Image string `json:"k6Image,omitempty"`
}

var loadRunRe = regexp.MustCompile(`^lt[0-9]{1,6}$`)

func (s *Service) liveFor(id string) (*session, *LiveEnv, error) {
	ss := s.session(id, false)
	if ss == nil {
		return nil, nil, errors.New("no local environment is running for this session")
	}
	ss.mu.Lock()
	live := ss.live
	ss.mu.Unlock()
	if live == nil || ss.mgr.Current() == nil {
		return nil, nil, errors.New("the local environment is not ready yet")
	}
	return ss, live, nil
}

// noApp says why no test can be sent to a node.
func (l *LiveEnv) noApp(node string) error {
	if _, ok := l.Functions[node]; ok {
		return fmt.Errorf("the code in %q runs as a function here, so a test cannot send requests straight to it", node)
	}
	return fmt.Errorf("no app of yours is running in %q", node)
}

// StartLoad begins a load test against one running app and returns its run id at once; progress is
// read with LoadState.
func (s *Service) StartLoad(ctx context.Context, id string, req LoadRequest) (string, error) {
	ss, live, err := s.liveFor(id)
	if err != nil {
		return "", err
	}
	container, ok := live.Containers[req.NodeID]
	if !ok {
		return "", live.noApp(req.NodeID)
	}
	req.Plan.Request.Port = live.port(req.NodeID, req.Plan.Request.Port)
	if err := req.Plan.Validate(); err != nil {
		return "", err
	}
	rr := s.RunRunner
	if rr == nil {
		rr = apprun.ExecRunner{}
	}
	ss.mu.Lock()
	if ss.loads == nil {
		ss.loads = &loadtest.Registry{}
	}
	reg := ss.loads
	ss.mu.Unlock()
	return reg.Begin(ctx, loadtest.Deps{Runner: rr, Network: live.Network, RunID: live.RunID, Image: req.K6Image, AWSPort: live.AWSPort[req.NodeID]}, req.NodeID, req.Plan, container, req.Plan.Request.Port, req.Pattern, req.DeclaredConnectionLimit)
}

// LoadState returns a load test as it stands.
func (s *Service) LoadState(id, runID string) (loadtest.Result, error) {
	if !loadRunRe.MatchString(runID) {
		return loadtest.Result{}, errors.New("bad run id")
	}
	ss := s.session(id, false)
	if ss == nil {
		return loadtest.Result{}, errors.New("no local environment is running for this session")
	}
	ss.mu.Lock()
	reg := ss.loads
	ss.mu.Unlock()
	if reg == nil {
		return loadtest.Result{}, errors.New("no such load test")
	}
	return reg.Get(runID)
}

// CancelLoad stops a load test.
func (s *Service) CancelLoad(id, runID string) error {
	if !loadRunRe.MatchString(runID) {
		return errors.New("bad run id")
	}
	ss := s.session(id, false)
	if ss == nil {
		return errors.New("no local environment is running for this session")
	}
	ss.mu.Lock()
	reg := ss.loads
	ss.mu.Unlock()
	if reg == nil {
		return errors.New("no such load test")
	}
	return reg.Cancel(runID)
}
