package traffic

import (
	"context"
	"time"
)

// Watch is what is seen of one running environment: the calls that its Recorder passes to it, the logs of its code and whether its
// programs run. It makes the feed from that, and it is the Evidence of a test.
type Watch struct{}

var _ Evidence = (*Watch)(nil)

// Record takes note of a call. The Recorder calls it for each.
func (w *Watch) Record(Call) {}

// Request takes note of a request that came to an app over its link on this computer. status 0 means that there was no answer.
func (w *Watch) Request(node string, status int, ms int64) {}

func (w *Watch) Covers(string) bool                                            { return false }
func (w *Watch) CallsSince(time.Time) []Call                                   { return nil }
func (w *Watch) LogSince(context.Context, string, time.Time) ([]string, error) { return nil, nil }
func (w *Watch) Stopped(context.Context, string) *Stop                         { return nil }
func (w *Watch) Show(TestState)                                                {}

// Feed answers with the frames after `after`, waiting up to wait for the first one.
func (w *Watch) Feed(ctx context.Context, after int64, wait time.Duration) Feed { return Feed{} }

// Close ends the watch, and with it every wait for news.
func (w *Watch) Close() {}
