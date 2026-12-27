package traffic

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
)

// keepFrames is how many frames are kept for readers who are a little behind.
const keepFrames = 400

// feed is the part of a Watch that makes frames of what changed. Its fields are under the lock of the Watch.
type feed struct {
	frames []Frame
	// seq is the number of the newest frame. It starts at the time of now, so that a reader of an earlier environment has a lower one.
	seq   int64
	last  time.Time     // when a frame was made last, or found to have nothing in it
	timer *time.Timer   // for the next frame, or nil
	news  chan struct{} // closed with the next frame, and when the watch ends

	arrows  map[arrow]*ArrowState
	lit     map[arrow]bool // those that changed since the last frame
	moves   map[arrow]*Move
	shown   map[string]PartState // as the last frame left them
	test    *TestState
	newTest bool
}

func (f *feed) init() {
	f.seq, f.news = time.Now().UnixMicro(), make(chan struct{})
	f.arrows, f.lit, f.moves, f.shown = map[arrow]*ArrowState{}, map[arrow]bool{}, map[arrow]*Move{}, map[string]PartState{}
}

func (f *feed) stop() {
	if f.timer != nil {
		f.timer.Stop()
	}
	close(f.news)
}

func (f *feed) wake() {
	close(f.news)
	f.news = make(chan struct{})
}

// state is what is known of an arrow. It has changed.
func (f *feed) state(a arrow) *ArrowState {
	s := f.arrows[a]
	if s == nil {
		s = &ArrowState{From: a.from, To: a.to}
		f.arrows[a] = s
	}
	f.lit[a] = true
	return s
}

// move notes that something went over an arrow. last is the newest call in words.
func (f *feed) move(m Move, last string) {
	a := arrow{m.From, m.To}
	s := f.state(a)
	s.Calls, s.Failed, s.Items = s.Calls+m.Calls, s.Failed+m.Failed, s.Items+m.Items
	s.Failing, s.Last = m.Failed > 0, last
	if now := f.moves[a]; now != nil {
		now.Calls, now.Failed, now.Items = now.Calls+m.Calls, now.Failed+m.Failed, now.Items+m.Items
		return
	}
	f.moves[a] = &m
}

// moveAgain has an arrow move for something that was counted before and still goes on.
func (f *feed) moveAgain(m Move) {
	if a := (arrow{m.From, m.To}); f.moves[a] == nil {
		f.moves[a] = &m
	}
}

// mended: a call that carried nothing worked, so an arrow that failed does not any more.
func (f *feed) mended(a arrow, last string) {
	if s := f.arrows[a]; s != nil && s.Failing {
		s = f.state(a)
		s.Failing, s.Last = false, last
	}
}

// changed sees to it that a frame is made, at most one per FrameEvery.
func (w *Watch) changed() {
	if w.timer != nil || w.closed {
		return
	}
	w.timer = time.AfterFunc(max(0, FrameEvery-time.Since(w.last)), func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.timer = nil
		w.cut()
	})
}

// cut makes a frame of what changed, if anything did.
func (w *Watch) cut() {
	if w.closed {
		return
	}
	w.last = time.Now()
	f := Frame{At: w.last, Ready: w.ready}
	for _, m := range w.moves {
		f.Moves = append(f.Moves, *m)
	}
	for a := range w.lit {
		f.Arrows = append(f.Arrows, *w.arrows[a])
	}
	now := w.states()
	for node, s := range now {
		if !reflect.DeepEqual(s, w.shown[node]) {
			f.Parts = append(f.Parts, s)
		}
	}
	for node := range w.shown {
		if _, ok := now[node]; !ok { // nothing is wrong with it any more
			f.Parts = append(f.Parts, PartState{NodeID: node})
		}
	}
	if w.newTest {
		f.Test = w.test
	}
	if len(f.Moves)+len(f.Arrows)+len(f.Parts) == 0 && f.Test == nil {
		return
	}
	f.sort()
	w.shown, w.newTest = now, false
	clear(w.moves)
	clear(w.lit)
	w.seq++
	f.Seq = w.seq
	if w.frames = append(w.frames, f); len(w.frames) > keepFrames {
		w.frames = slices.Delete(w.frames, 0, len(w.frames)-keepFrames)
	}
	w.wake()
}

func (f *Frame) sort() {
	slices.SortFunc(f.Moves, func(a, b Move) int { return strings.Compare(a.From+"\x00"+a.To, b.From+"\x00"+b.To) })
	slices.SortFunc(f.Arrows, func(a, b ArrowState) int { return strings.Compare(a.From+"\x00"+a.To, b.From+"\x00"+b.To) })
	slices.SortFunc(f.Parts, func(a, b PartState) int { return strings.Compare(a.NodeID, b.NodeID) })
}

// everybodyAnew makes every reader start from the state as it stands: Unseen is only in a frame with Reset.
func (w *Watch) everybodyAnew() {
	w.frames = nil
	w.seq++
	w.wake()
}

// reset is the state as it stands, in one frame.
func (w *Watch) reset() Frame {
	f := Frame{Seq: w.seq, At: time.Now(), Reset: true, Ready: w.ready, Test: w.test, Unseen: w.unseen()}
	for _, s := range w.arrows {
		f.Arrows = append(f.Arrows, *s)
	}
	f.Parts = slices.Collect(maps.Values(w.states()))
	f.sort()
	return f
}

// Feed answers with the frames after `after`, waiting up to wait for the first one. Gone says that the watch has ended.
func (w *Watch) Feed(ctx context.Context, after int64, wait time.Duration) Feed {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		w.mu.Lock()
		if w.closed {
			w.mu.Unlock()
			return Feed{Frames: []Frame{}, Next: after, Gone: true}
		}
		w.asked = time.Now()
		w.follow()
		if behind := w.seq - after; behind < 0 || behind > int64(len(w.frames)) {
			w.cut() // what stands in no frame would not be taken back in one either
			out := Feed{Frames: []Frame{w.reset()}, Next: w.seq}
			w.mu.Unlock()
			return out
		} else if behind > 0 {
			out := Feed{Frames: slices.Clone(w.frames[len(w.frames)-int(behind):]), Next: w.seq}
			w.mu.Unlock()
			return out
		}
		news := w.news
		w.mu.Unlock()
		select {
		case <-news:
		case <-ctx.Done():
			w.mu.Lock()
			w.asked = time.Now()
			w.mu.Unlock()
			return Feed{Frames: []Frame{}, Next: after}
		}
	}
}

// Show puts the state of a test on the feed at once.
func (w *Watch) Show(t TestState) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	t.Steps = slices.Clone(t.Steps)
	w.test, w.newTest = &t, true
	w.testing = time.Time{}
	switch t.Outcome {
	case OutcomeRunning:
		w.testing = time.Now()
	case OutcomePassed:
		w.passed(t)
	}
	w.follow()
	w.cut()
}
