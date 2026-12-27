package traffic

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"
)

// Logs, streams and programs are looked at only while somebody follows the feed or a test runs. After a pause the look starts where the
// last one ended, but not more than lookBack ago.

const (
	followedFor = 30 * time.Second // after the last question for news
	testFor     = 10 * time.Minute // a test that never said how it ended
	lookBack    = 10 * time.Minute
	awsEvery    = time.Second
	dockerEvery = 2 * time.Second
	kickAfter   = 300 * time.Millisecond // after something failed: what the code writes about it needs a moment
	askFor      = 10 * time.Second       // the longest that one question takes
	atOnce      = 4                      // questions to Docker, each of which is a process
)

// looking is the part of a Watch that looks. Its fields are under the lock of the Watch.
type looking struct {
	asked   time.Time // the last question for news
	testing time.Time // when a test that runs was shown last, or zero
	aws     look
	docker  look
	// programs are looked at by one at a time, so that an old answer does not follow a new one.
	programs sync.Mutex
}

type look struct {
	every time.Duration
	do    func(context.Context)
	on    bool
	kick  chan struct{}
}

func (l *looking) init(w *Watch) {
	l.aws = look{every: awsEvery, do: w.lookAtAWS, kick: make(chan struct{}, 1)}
	l.docker = look{every: dockerEvery, do: w.lookAtDocker, kick: make(chan struct{}, 1)}
}

func (w *Watch) followed() bool {
	return time.Since(w.asked) < followedFor || time.Since(w.testing) < testFor
}

// follow begins to look, if there is a reason to and something to look at.
func (w *Watch) follow() {
	if !w.ready || w.closed || !w.followed() {
		return
	}
	if !w.aws.on && w.endpoint != "" && len(w.run.Functions)+len(w.streams) > 0 {
		w.aws.on = true
		go w.keepLooking(&w.aws)
	}
	if !w.docker.on && w.cfg.Runner != nil && len(w.run.Containers) > 0 {
		w.docker.on = true
		go w.keepLooking(&w.docker)
	}
}

func (w *Watch) keepLooking(l *look) {
	for {
		l.do(w.ctx)
		w.mu.Lock()
		w.changed()
		if w.closed || !w.followed() {
			l.on = false
			w.mu.Unlock()
			return
		}
		w.mu.Unlock()
		select {
		case <-w.ctx.Done():
		case <-time.After(l.every):
		case <-l.kick:
			select {
			case <-w.ctx.Done():
			case <-time.After(kickAfter):
			}
		}
	}
}

// kick has the next look at a part come soon.
func (w *Watch) kick(p *part) {
	l := &w.docker
	if p.function != "" {
		l = &w.aws
	}
	select {
	case l.kick <- struct{}{}:
	default:
	}
}

// begin is when a look at the log of a part starts, and from when on it asks.
func (w *Watch) begin(p *part) (now, from time.Time) {
	now, from = time.Now(), p.next
	if from.IsZero() {
		from = w.born.Add(-slack)
	}
	if limit := now.Add(-lookBack); from.Before(limit) {
		from = limit
	}
	return now, from
}

func (w *Watch) lookAtAWS(ctx context.Context) {
	w.mu.Lock()
	functions, streams := maps.Clone(w.run.Functions), slices.Collect(maps.Values(w.streams))
	w.mu.Unlock()
	var wg sync.WaitGroup
	for node, name := range functions {
		wg.Go(func() { w.lookAtFunction(ctx, node, name) })
	}
	for _, s := range streams {
		wg.Go(func() { w.lookAtStream(ctx, s) })
	}
	wg.Wait()
}

func (w *Watch) lookAtFunction(ctx context.Context, node, name string) {
	w.mu.Lock()
	now, from := w.begin(w.part(node))
	w.mu.Unlock()
	events, err := w.events(ctx, name, from)
	if err != nil {
		return // the next look asks for the same again
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.part(node)
	events = slices.DeleteFunc(events, func(e event) bool { _, ok := p.seen[e.EventID]; return ok })
	for _, e := range events {
		p.seen[e.EventID] = e.time()
		// The time is that of when Floci got the line, and several containers can write at once, so the last second is asked for twice.
		if next := e.time().Add(-settle); next.After(p.next) {
			p.next = next
		}
	}
	maps.DeleteFunc(p.seen, func(_ string, at time.Time) bool { return at.Before(p.next) })
	log := eventLines(events)
	for _, l := range log {
		w.ran(p, l.at)
	}
	p.wrote(log, now)
}

func (w *Watch) lookAtDocker(ctx context.Context) {
	w.mu.Lock()
	containers := maps.Clone(w.run.Containers)
	w.mu.Unlock()
	w.lookAtPrograms(ctx, slices.Sorted(maps.Values(containers)))
	var wg sync.WaitGroup
	free := make(chan struct{}, atOnce)
	for node, container := range containers {
		wg.Go(func() {
			free <- struct{}{}
			defer func() { <-free }()
			w.lookAtLog(ctx, node, container)
		})
	}
	wg.Wait()
}

func (w *Watch) lookAtLog(ctx context.Context, node, container string) {
	w.mu.Lock()
	p := w.part(node)
	now, from := w.begin(p)
	if p.stop != nil && len(p.log) == 0 { // it ended while nobody looked
		if end := p.stop.At.Add(-time.Minute); end.Before(from) {
			from = end
		}
	}
	w.mu.Unlock()
	log, err := w.containerLog(ctx, container, from)
	if err != nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(log) > 0 {
		p.next = log[len(log)-1].at.Add(1)
	}
	p.wrote(log, now)
}
