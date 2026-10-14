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
//     manager swaps and tears the old one down. A failed rebuild is cleaned up and the
//     previous environment stays up, with the failure reported.
//   - Cancel stops the running build, cleans up everything it started, and keeps the
//     last good environment.
//
// Events from every Lab pass through the manager, which re-stamps RunID and Seq so a
// consumer sees one contiguous stream, and tags each with the build Generation.

import (
	"context"
	"fmt"
	"sync"
	"time"

	"preflight/generate"
)

// Phases only the manager emits.
const (
	PhasePending      Phase = "pending"       // the design changed; a rebuild is waiting for a pause
	PhaseSwapping     Phase = "swapping"      // the new environment is ready; the old one is being retired
	PhaseReady        Phase = "ready"         // the current environment is the newest build
	PhaseKeptPrevious Phase = "kept_previous" // a rebuild failed; the previous environment is still running
	PhaseCancelling   Phase = "cancelling"    // cancel requested; the build is being stopped and cleaned up
	PhaseCancelled    Phase = "cancelled"     // the build was stopped and nothing it started remains
	PhaseReplacing    Phase = "replacing"     // a shared Floci server holds one environment: the previous one is removed first
)

// DefaultDebounce is how long the design must stay unchanged before a rebuild starts.
const DefaultDebounce = 2 * time.Second

// Design is one wanted environment: the bundle to build and the static check that must
// pass first (Lab.StaticCheck; may be nil).
type Design struct {
	Bundle      generate.Bundle
	StaticCheck func(ctx context.Context) error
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
	closed     bool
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
	m.timer = time.AfterFunc(m.Debounce, m.fire)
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

// build runs one full rebuild and decides between swap, keep-previous and cancel.
func (m *Manager) build(ctx context.Context, gen int, d Design) {
	lab := m.NewLab(fmt.Sprintf("%s-%d", m.RunID, gen), func(e Event) { m.emit(gen, e) })
	lab.StaticCheck = d.StaticCheck
	if m.ExternalEndpoint != "" {
		lab.ExternalEndpoint = m.ExternalEndpoint
		// The previous environment goes only once the design has passed its static checks, so a
		// design that fails them costs the user nothing.
		lab.StaticCheck = func(ctx context.Context) error {
			if d.StaticCheck != nil {
				if err := d.StaticCheck(ctx); err != nil {
					return err
				}
			}
			m.mu.Lock()
			old := m.current
			m.current, m.currentRes = nil, nil
			m.mu.Unlock()
			if old != nil {
				m.emit(gen, Event{Phase: PhaseReplacing, Message: "This Floci server holds one environment at a time, so the previous one is being removed before the new one is built"})
				cctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				_ = old.Down(cctx)
				cancel()
			}
			return nil
		}
	}
	res, err := lab.Up(ctx, d.Bundle)

	// Cleanup never uses the build's own context: it may be the thing that was cancelled.
	cleanup := func() {
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		_ = lab.Down(cctx)
	}

	m.mu.Lock()
	wasCancelled := m.cancelling || ctx.Err() != nil
	m.mu.Unlock()

	switch {
	case wasCancelled:
		m.emit(gen, Event{Phase: PhaseCancelling, Message: "Stopping the build and cleaning up"})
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
		if m.ExternalEndpoint == "" {
			m.emit(gen, Event{Phase: PhaseSwapping, Message: "New environment is ready; switching over"})
		}
		m.mu.Lock()
		old := m.current
		m.current, m.currentRes = lab, res
		m.mu.Unlock()
		if old != nil {
			cctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			_ = old.Down(cctx)
			cancel()
		}
		m.emit(gen, Event{Phase: PhaseReady, Message: "Environment ready"})
	}

	m.mu.Lock()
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
	if err := m.Cancel(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	cur := m.current
	m.current, m.currentRes = nil, nil
	m.mu.Unlock()
	if cur != nil {
		return cur.Down(ctx)
	}
	return nil
}
