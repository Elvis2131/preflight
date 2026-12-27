package locallab

// The rebuild manager (PC-180, ADR-007 section 4): the stateful layer over Lab.
//
//   - Full rebuild on change. Every Submit replaces the wanted design; once the user has
//     paused for Debounce, the manager builds it from empty in a fresh Lab (its own
//     Floci container, loopback port and working directory). It never updates an
//     environment in place.
//   - A change that arrives while a build runs does not interrupt it. The manager says
//     "changes pending" and rebuilds after the running build finishes and the user has
//     paused again.
//   - The last good environment keeps running until the new one has applied, then the
//     manager swaps, says that it is ready, and then tears the old one down. A failed rebuild is cleaned up and the
//     previous environment stays up, with the failure reported.
//   - Cancel stops the running build, cleans up everything it started, and keeps the
//     last good environment.
//
// Events from every Lab pass through the manager, which re-stamps RunID and Seq so a
// consumer sees one contiguous stream, and tags each with the build Generation.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"preflight/applyerr"
	"preflight/generate"
	"preflight/validate/command"
)

// Phases only the manager emits.
const (
	PhasePending      Phase = "pending"       // the design changed; a rebuild is waiting for a pause
	PhaseSwapping     Phase = "swapping"      // the new environment is ready and takes over; the old one is retired after "ready"
	PhaseReady        Phase = "ready"         // the current environment is the newest build
	PhaseKeptPrevious Phase = "kept_previous" // a rebuild failed; the previous environment is still running
	PhaseCancelling   Phase = "cancelling"    // cancel requested; the build is being stopped and cleaned up, and a failed event after it is only the cut
	PhaseCancelled    Phase = "cancelled"     // the build was stopped and nothing it started remains
	PhaseReplacing    Phase = "replacing"     // a shared Floci server holds one environment: the previous one is removed first
)

// DefaultDebounce is how long the design must stay unchanged before a rebuild starts.
const DefaultDebounce = 2 * time.Second

// firstDelay is the pause before a build when there is no environment yet. That build was asked for with a
// press of a button, not by an edit, so there is no more to wait for.
const firstDelay = 100 * time.Millisecond

// Design is one wanted environment: the bundle to build and the static check that must
// pass first (Lab.StaticCheck; may be nil).
type Design struct {
	Bundle      generate.Bundle
	StaticCheck func(ctx context.Context) error
	// FunctionImages are the images of the functions with linked code, by canvas node (Lab.FunctionImages).
	FunctionImages map[string]string
	// Stage runs after the infrastructure is applied (PC-173): it builds the apps, connects them
	// to the infrastructure and starts them. Nil means infrastructure only. A stage that fails
	// fails the whole build, so the previous environment stays; a stage that succeeds returns a
	// stop function the manager calls when this environment is retired.
	Stage Stage
}

// StageEnv is what a Stage is given about the environment that was just applied.
type StageEnv struct {
	Generation int
	Lab        *Lab
	Result     *Result
	// Container is the managed Floci container name, or "" when Floci is an external server.
	Container string
	// ExternalEndpoint is the Floci server the user named, or "".
	ExternalEndpoint string
}

// Stage is the work after apply. It emits its own events (they are re-stamped onto the manager
// stream) and must stop everything it started when stop is called, and also when it returns an error.
type Stage interface {
	Run(ctx context.Context, env StageEnv, emit func(Event)) (stop func(context.Context), err error)
}

// Preparer is a Stage with work that needs nothing of the infrastructure. The manager starts it as soon as
// the guard has passed, so it runs while the infrastructure is being created: env has no Result yet, and
// env.Lab.Endpoint is the Floci that passed. Prepare returns at once and emits nothing: Run says what
// happened, in the order of the steps. wait returns when the work has ended, which it does soon after ctx.
type Preparer interface {
	Prepare(ctx context.Context, env StageEnv) (wait func())
}

// Manager keeps one current environment and rebuilds it as the design changes.
type Manager struct {
	RunID    string
	Debounce time.Duration // default DefaultDebounce
	// NewLab makes the Lab for one build. Tests replace it; the default is NewLab.
	NewLab func(runID string, emit func(Event)) *Lab
	// ExternalEndpoint, when set, makes every build use that Floci server (PC-181) instead of its
	// own container. A shared server holds ONE environment at a time: two builds would create
	// the same resource names in the same place. So the manager cannot keep the last good
	// environment alongside the new one; it removes the previous one first (after the static
	// checks pass), says so with a replacing event, and a failed rebuild leaves nothing running.
	ExternalEndpoint string
	Emit             func(Event)
	Now              func() time.Time
	// After is closed when the environment that was here before is gone, or nil. It has the same names on this computer, so
	// nothing is built until then.
	After     <-chan struct{}
	LookEvery time.Duration // how often to look whether the environment is still there (lost.go); default 3s

	mu         sync.Mutex
	emitMu     sync.Mutex
	seq        int
	gen        int
	timer      *time.Timer
	wanted     *Design // the latest submitted design not yet built
	building   bool
	cancelCtx  context.CancelFunc
	cancelling bool
	done       chan struct{} // closed when the running build has finished and cleaned up
	current    *Lab
	currentRes *Result
	// currentStop retires what the current environment Stage started; may be nil.
	currentStop func(context.Context)
	remains     []func(context.Context) // what is left of lost environments (lost.go)
	closed      bool
	removals    context.Context // of everything that is being taken away (removalTime)
	hurry       context.CancelFunc
	cleared     bool // nothing of an earlier runner is left (earlier.go); only the running build uses it
}

// NewManager returns a Manager with production defaults.
func NewManager(runID string, emit func(Event)) *Manager {
	return &Manager{RunID: runID, Emit: emit}
}

func (m *Manager) defaults() {
	if m.Debounce == 0 {
		m.Debounce = DefaultDebounce
	}
	if m.NewLab == nil {
		m.NewLab = NewLab
	}
	if m.Now == nil {
		m.Now = time.Now
	}
}

// emit stamps and delivers one event on the manager's single stream.
func (m *Manager) emit(gen int, e Event) {
	m.emitMu.Lock()
	defer m.emitMu.Unlock()
	m.seq++
	e.RunID, e.Seq, e.Generation, e.At = m.RunID, m.seq, gen, m.Now().UTC()
	if m.Emit != nil {
		m.Emit(e)
	}
}

// SetExternalEndpoint changes the Floci server used by the NEXT build ("" means a managed
// container). A build already running keeps the one it started with.
func (m *Manager) SetExternalEndpoint(endpoint string) {
	m.mu.Lock()
	m.ExternalEndpoint = endpoint
	m.mu.Unlock()
}

func (m *Manager) externalEndpoint() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ExternalEndpoint
}

// Current returns the environment a consumer should talk to: the last good build's
// result, or nil if none has succeeded yet.
func (m *Manager) Current() *Result {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.currentRes
}

// Submit records d as the wanted design and (re)starts the debounce. It returns at once;
// everything else happens in the background and is reported as events.
func (m *Manager) Submit(d Design) {
	m.defaults()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	// Say "pending" on the transition into it (and for a change that lands mid-build),
	// not for every keystroke inside one quiet period.
	announce := m.wanted == nil || m.building
	m.wanted = &d
	gen := m.gen
	if m.building {
		// Do not interrupt the running build; the timer is re-armed when it finishes.
		if m.timer != nil {
			m.timer.Stop()
		}
		m.timer = nil
	} else {
		m.armLocked()
	}
	m.mu.Unlock()
	if announce {
		m.emit(gen, Event{Phase: PhasePending, Message: "Changes pending — will rebuild when you're done editing"})
	}
}

// armLocked (re)starts the debounce timer. m.mu must be held.
func (m *Manager) armLocked() {
	if m.timer != nil {
		m.timer.Stop()
	}
	wait := m.Debounce
	if m.current == nil {
		wait = min(wait, firstDelay)
	}
	m.timer = time.AfterFunc(wait, m.fire)
}

// fire is the debounce timer: start a build of the latest wanted design.
func (m *Manager) fire() {
	m.mu.Lock()
	if m.closed || m.building || m.wanted == nil {
		m.mu.Unlock()
		return
	}
	d := *m.wanted
	m.wanted = nil
	m.timer = nil
	m.building = true
	m.cancelling = false
	m.gen++
	gen := m.gen
	ctx, cancel := context.WithCancel(context.Background())
	m.cancelCtx = cancel
	m.done = make(chan struct{})
	done := m.done
	m.mu.Unlock()

	go func() {
		defer close(done)
		m.build(ctx, gen, d)
	}()
}

// removalTime is the time to take something away. It is never the build's own context, which may be the thing that was
// cancelled. Close cuts it short when its own time is up.
func (m *Manager) removalTime() (context.Context, context.CancelFunc) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removalsLocked()
	return context.WithTimeout(m.removals, 5*time.Minute)
}

func (m *Manager) removalsLocked() {
	if m.removals == nil {
		m.removals, m.hurry = context.WithCancel(context.Background())
	}
}

// waitForTheOneBefore returns when the environment that was here before is gone, or ctx ends.
func (m *Manager) waitForTheOneBefore(ctx context.Context, gen int) {
	if m.After == nil {
		return
	}
	select {
	case <-m.After:
		return
	default:
	}
	m.emit(gen, Event{Phase: PhaseNotice, Message: "This build starts when the environment before it has been removed."})
	select {
	case <-m.After:
	case <-ctx.Done():
	}
}

// build runs one full rebuild and decides between swap, keep-previous and cancel.
func (m *Manager) build(ctx context.Context, gen int, d Design) {
	m.waitForTheOneBefore(ctx, gen)
	m.clearRemains(context.WithoutCancel(ctx)) // also when this build is cancelled at once
	var said atomic.Bool                       // whether the stream has the failure
	tell := func(e Event) {
		if e.Phase == PhaseFailed || e.Phase == PhaseAppFailed {
			said.Store(true)
		}
		m.emit(gen, e)
	}
	lab := m.NewLab(fmt.Sprintf("%s-%d", m.RunID, gen), tell)
	lab.StaticCheck, lab.FunctionImages = d.StaticCheck, d.FunctionImages
	ext := m.externalEndpoint() // fixed for this whole build, even if the setting changes meanwhile
	// With a server of the person's own, only a stage starts containers.
	if !m.cleared && m.Current() == nil && (ext == "" || d.Stage != nil) {
		m.cleared = lab.clearEarlier(ctx, m.RunID)
	}
	if ext != "" {
		lab.ExternalEndpoint = ext
		// The previous environment goes only once the design has passed its static checks, so a
		// design that fails them costs the user nothing.
		lab.StaticCheck = func(ctx context.Context) error {
			if d.StaticCheck != nil {
				if err := d.StaticCheck(ctx); err != nil {
					return err
				}
			}
			m.mu.Lock()
			old, oldStop := m.current, m.currentStop
			m.current, m.currentRes, m.currentStop = nil, nil, nil
			m.mu.Unlock()
			if old != nil {
				m.emit(gen, Event{Phase: PhaseReplacing, Message: "This Floci server holds one environment at a time, so the previous one is being removed before the new one is built"})
				cctx, cancel := m.removalTime()
				if oldStop != nil {
					oldStop(cctx)
				}
				_ = old.Down(cctx)
				cancel()
			}
			return nil
		}
	}
	prepCtx, stopPrep := context.WithCancel(ctx)
	defer stopPrep()
	waitPrep := func() {}
	if p, ok := d.Stage.(Preparer); ok {
		lab.AfterGuard = func() {
			waitPrep = p.Prepare(prepCtx, StageEnv{Generation: gen, Lab: lab, Container: lab.Container(), ExternalEndpoint: ext})
		}
	}
	res, err := lab.Up(ctx, d.Bundle)
	if err != nil { // there is nothing left to prepare for
		stopPrep()
		waitPrep()
	}
	var stageStop func(context.Context)
	if err == nil && d.Stage != nil {
		stop, serr := d.Stage.Run(ctx, StageEnv{Generation: gen, Lab: lab, Result: res, Container: lab.Container(), ExternalEndpoint: ext}, tell)
		stageStop = stop
		if serr != nil {
			err = serr
			if stageStop != nil {
				cctx, cancel := m.removalTime()
				stageStop(cctx)
				cancel()
				stageStop = nil
			}
		}
	}

	cleanup := func() {
		cctx, cancel := m.removalTime()
		defer cancel()
		_ = lab.Down(cctx)
	}

	m.mu.Lock()
	wasCancelled := m.cancelling || ctx.Err() != nil
	m.mu.Unlock()
	if err != nil && !said.Load() && !wasCancelled {
		// A stage that stopped without a word would leave the run looking busy for ever.
		text := applyerr.NewScrubber(nil).Scrub(err.Error())
		m.emit(gen, Event{Phase: PhaseFailed, Message: text, Error: &EventError{Code: CodeInternal, Detail: text}})
	}

	switch {
	case wasCancelled: // Cancel has said that it is cancelling
		if stageStop != nil {
			cctx, cancel := m.removalTime()
			stageStop(cctx)
			cancel()
		}
		cleanup()
		m.emit(gen, Event{Phase: PhaseCancelled, Message: "Build cancelled; nothing it started is left running"})
	case err != nil:
		cleanup()
		m.mu.Lock()
		kept := m.current != nil
		m.mu.Unlock()
		if kept {
			// The Lab already emitted the failure itself (code, box errors); this says what it
			// means for the user.
			m.emit(gen, Event{Phase: PhaseKeptPrevious, Message: "The rebuild failed — your previous environment is still running"})
		}
	default:
		if ext == "" {
			m.emit(gen, Event{Phase: PhaseSwapping, Message: "New environment is ready; switching over"})
		}
		m.mu.Lock()
		if ext == "" { // a server of the person's own is theirs to watch
			go m.watch(lab) // it waits for this lock
		}
		old, oldStop := m.current, m.currentStop
		m.current, m.currentRes, m.currentStop = lab, res, stageStop
		m.mu.Unlock()
		// Nobody waits for the old one to be removed: the new one does not depend on it.
		m.emit(gen, Event{Phase: PhaseReady, Message: "Environment ready"})
		if old != nil {
			cctx, cancel := m.removalTime()
			if oldStop != nil {
				oldStop(cctx)
			}
			_ = old.Down(cctx)
			cancel()
		}
	}

	m.mu.Lock()
	if m.cancelling && !wasCancelled {
		// Cancel came when this build was already over, so the stream ends with what is there.
		if err != nil {
			m.emit(gen, Event{Phase: PhaseCancelled, Message: "Build cancelled; nothing it started is left running"})
		} else {
			m.emit(gen, Event{Phase: PhaseReady, Message: "Environment ready"})
		}
	}
	m.building, m.cancelCtx, m.cancelling = false, nil, false
	// A change that arrived while building starts a fresh quiet period.
	if m.wanted != nil && !m.closed {
		m.armLocked()
	}
	m.mu.Unlock()
}

// Cancel stops the running build (if any), waits until everything it started has been
// removed, discards any wanted-but-unbuilt design, and keeps the last good environment.
func (m *Manager) Cancel(ctx context.Context) error {
	m.mu.Lock()
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	hadWanted := m.wanted != nil
	m.wanted = nil
	cancel, done, gen := m.cancelCtx, m.done, m.gen
	if m.building {
		// Said before anything is stopped: the errors of the tools that are cut off are no failures.
		if !m.cancelling {
			m.emit(gen, Event{Phase: PhaseCancelling, Message: "Stopping the build and cleaning up"})
		}
		m.cancelling = true
	}
	building := m.building
	m.mu.Unlock()

	if !building {
		if hadWanted {
			m.emit(gen, Event{Phase: PhaseCancelled, Message: "Pending rebuild cancelled"})
		}
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close cancels any build and tears down the current environment. The manager accepts
// no further Submit.
func (m *Manager) Close(ctx context.Context) error {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	late := m.Cancel(ctx)
	if late != nil {
		m.mu.Lock()
		m.removalsLocked()
		m.hurry() // no time is left for the apps to end by themselves; the containers still go
		m.mu.Unlock()
		rctx, cancel := command.Removal(ctx)
		_ = m.Cancel(rctx)
		cancel()
	}
	m.mu.Lock()
	cur, curStop := m.current, m.currentStop
	m.current, m.currentRes, m.currentStop = nil, nil, nil
	m.mu.Unlock()
	m.clearRemains(ctx)
	if curStop != nil {
		curStop(ctx)
	}
	if cur != nil {
		return errors.Join(late, cur.Down(ctx))
	}
	return late
}
