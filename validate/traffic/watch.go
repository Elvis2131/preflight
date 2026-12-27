package traffic

import (
	"context"
	"io"
	"time"

	"preflight/core"
)

// Watch is what is seen of one running environment: the calls that its Recorder passes to it, the logs of its code and whether its
// programs run. It makes the feed from that, and it is the Evidence of a test.
type Watch struct{}

// Runner runs one external command (apprun.Runner).
type Runner interface {
	Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error
}

// Config is what a Watch needs to know of an environment before anything runs in it.
type Config struct {
	Doc core.CanvasDocument
	// Endpoint is the local AWS as the runner reaches it, and Region the one the design is in.
	Endpoint, Region string
	Runner           Runner
	// Streams maps the canvas node of a Kinesis stream to its name.
	Streams map[string]string
}

// Running is what runs, once it does.
type Running struct {
	Containers map[string]string   // canvas node to the container of its app
	Functions  map[string]string   // canvas node to the name of its function in the local AWS
	StartedBy  map[string][]string // canvas node of a function to the nodes that start it
	Covered    map[string]bool     // the nodes whose calls go through the Recorder
	Unseen     []Unseen
}

// New makes the watch of a new environment. It notes calls from now on, and looks at logs and programs once it is told what runs.
func New(cfg Config) *Watch { return &Watch{} }

// Started tells what runs. The environment is ready then.
func (w *Watch) Started(r Running) {}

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
