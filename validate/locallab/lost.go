package locallab

// An environment that ends without anybody asking for it: Docker was closed, or somebody removed the container.
// The container has no restart policy and keeps nothing on disk, so it does not come back with Docker. Whoever is
// told that the environment is there has to hear that it is not.

import (
	"context"
	"time"
)

// PhaseLost says that the environment that was running is gone, and that nobody asked for that.
const PhaseLost Phase = "lost"

// defaultLookEvery is how often the current environment is looked for. It is one request on this computer.
const defaultLookEvery = 3 * time.Second

// watch looks for the environment of lab until another one takes its place, or it is gone. Only a refused
// connection, twice in a row, means gone: a paused or a busy Docker answers late, and is still there.
func (m *Manager) watch(lab *Lab) {
	every := m.LookEvery
	if every == 0 {
		every = defaultLookEvery
	}
	refused := 0
	for {
		time.Sleep(every)
		m.mu.Lock()
		mine := m.current == lab
		m.mu.Unlock()
		if !mine {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), every)
		err := reachable(ctx, lab.HTTP, lab.endpointNow())
		cancel()
		if err == nil || netReason(err) != "connection refused" {
			refused = 0
			continue
		}
		if refused++; refused < 2 {
			continue
		}
		m.lose(lab)
		return
	}
}

// lose forgets the environment of lab and says so. What is left of it is removed before the next build, because
// Docker may not be there to do it now.
func (m *Manager) lose(lab *Lab) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current != lab {
		return
	}
	stop := m.currentStop
	m.current, m.currentRes, m.currentStop = nil, nil, nil
	m.remains = append(m.remains, func(ctx context.Context) {
		if stop != nil {
			stop(ctx)
		}
		lab.downSilently(ctx)
	})
	m.emit(m.gen, Event{Phase: PhaseLost, Message: "The local environment is gone: its container does not run any more"})
}

// clearRemains removes what is left of lost environments.
func (m *Manager) clearRemains(ctx context.Context) {
	m.mu.Lock()
	remains := m.remains
	m.remains = nil
	m.mu.Unlock()
	for _, remove := range remains {
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		remove(cctx)
		cancel()
	}
}

func (l *Lab) endpointNow() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.endpoint
}

// downSilently removes the container and the working directory of a lab whose Floci is gone. There is nothing left
// for OpenTofu to destroy, and nothing to tell: the stream already belongs to another build.
func (l *Lab) downSilently(ctx context.Context) {
	l.mu.Lock()
	l.attempted, l.fixDone, l.Emit = false, false, nil
	l.mu.Unlock()
	_ = l.Down(ctx)
}
