package traffic

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"preflight/core"
	awsprovider "preflight/providers/aws"
)

// Watch is what is seen of one running environment: the calls that its Recorder passes to it, the logs of its code and whether its
// programs run. It makes the feed from that, and it is the Evidence of a test.
//
// It has no goroutine while nothing happens: a frame is made by a timer that a change sets (feed.go), and logs, streams and programs are
// looked at only while somebody follows the feed or a test runs (look.go).
type Watch struct {
	cfg      Config
	endpoint string // Config.Endpoint once it has passed the guard, or ""
	http     *http.Client
	labels   map[string]string
	linked   map[string]bool // nodes with code of the person
	silent   map[string]bool // networks and roles, which send nothing themselves
	drawn    map[arrow]bool
	born     time.Time
	ctx      context.Context // ends with Close
	end      context.CancelFunc

	mu      sync.Mutex
	ready   bool
	closed  bool
	run     Running
	stray   bool   // somebody called the local AWS past the address that was given to it
	calls   []Call // the last keepCalls, as they came
	parts   map[string]*part
	streams map[string]*stream // by the canvas node

	feed
	looking
}

// arrow is one arrow of the drawing, by its ends as it is drawn.
type arrow struct{ from, to string }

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
	Covered    map[string]bool     // the nodes whose calls go through the Recorder, as long as none is stray
	Unseen     []Unseen
}

const (
	keepCalls     = 5000
	maxElsewhere  = 5
	noAnswerWords = "the request ended after %d ms without an answer"
)

// New makes the watch of a new environment. It notes calls from now on, and looks at logs and programs once it is told what runs.
func New(cfg Config) *Watch {
	w := &Watch{cfg: cfg, labels: map[string]string{}, linked: map[string]bool{}, silent: map[string]bool{}, drawn: map[arrow]bool{}, born: time.Now(),
		parts: map[string]*part{}, streams: map[string]*stream{},
		// It follows no redirect: another address has not passed the guard.
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	w.endpoint, _ = awsprovider.NormalizeFlociEndpoint(cfg.Endpoint) // "" when it is refused: then nothing is asked
	w.cfg.Region = cmp.Or(cfg.Region, "us-east-1")
	for _, n := range cfg.Doc.Nodes {
		w.labels[n.ID], w.linked[n.ID] = n.Label, n.AppLink != nil
		w.silent[n.ID] = n.Type == core.NodeTypeNetworkBoundary || n.Type == core.NodeTypeIdentity
	}
	for _, e := range cfg.Doc.Edges {
		w.drawn[arrow{e.From, e.To}] = true
	}
	w.ctx, w.end = context.WithCancel(context.Background())
	w.feed.init()
	w.looking.init(w)
	return w
}

// Started tells what runs. The environment is ready then.
func (w *Watch) Started(r Running) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	r.Containers, r.Functions, r.StartedBy, r.Covered = maps.Clone(r.Containers), maps.Clone(r.Functions), maps.Clone(r.StartedBy), maps.Clone(r.Covered)
	r.Unseen = slices.Clone(r.Unseen)
	w.run, w.ready = r, true
	for node, c := range r.Containers {
		w.part(node).container = c
	}
	for node, f := range r.Functions {
		p := w.part(node)
		p.function = f
		if !p.lastRun.IsZero() { // it was started before this was known
			at := p.lastRun
			p.lastRun = time.Time{}
			w.ran(p, at)
		}
	}
	w.planStreams()
	w.everybodyAnew()
	w.follow()
}

var _ Evidence = (*Watch)(nil)

// Record takes note of a call. The Recorder calls it for each. A call with From "" is one of Preflight itself, or of nobody that is known
// (Call.Stray): it only counts as what brought the records that arrive in a stream.
func (w *Watch) Record(c Call) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	if c.At.IsZero() {
		c.At = time.Now()
	}
	works := !c.Failed()
	if s := w.streams[c.To]; s != nil && !c.Reads && works {
		s.brought += c.Items
	}
	if c.Stray && !w.stray {
		w.strayed()
	}
	if c.From == "" {
		return
	}
	if w.calls = append(w.calls, c); len(w.calls) >= 2*keepCalls {
		w.calls = slices.Clone(w.calls[len(w.calls)-keepCalls:])
	}
	if c.Service == "lambda" && c.To != "" && strings.HasPrefix(c.Operation, "Invoke") {
		w.part(c.To).called = true
	}
	p := w.part(c.From)
	w.ran(p, c.At)
	// A person who closes a page has an app give up its call, and that says nothing. Nobody waits for a function that a queue, a stream or a
	// bus starts. When one gives up a call it may have come to its time limit: Floci ends it then, and writes nothing to its log.
	neither := c.Gone && (p.function == "" || p.called)
	if !neither {
		p.noteCall(c)
	}
	if !works {
		w.kick(p)
	}
	w.light(p, c, neither)
	w.changed()
}

// reasonStray is why a part is not fully seen when a call came to an address that belongs to none.
const reasonStray = "Some code here calls the local AWS at an address of its own and not at the one in AWS_ENDPOINT_URL. Preflight cannot tell which part that is, so calls of this part may be missing."

// strayed takes back that the calls of a part are all seen: the one that was just made may be its own.
func (w *Watch) strayed() {
	w.stray = true
	maps.DeleteFunc(w.streams, func(_ string, s *stream) bool { return s.shared })
	if w.ready {
		w.everybodyAnew()
	}
}

func (w *Watch) covers(node string) bool { return w.run.Covered[node] && !w.stray }

// unseen are the parts of which calls can be missing, with the reason.
func (w *Watch) unseen() []Unseen {
	out := slices.Clone(w.run.Unseen)
	if w.stray {
		for node, is := range w.run.Covered {
			if is {
				out = append(out, Unseen{NodeID: node, Reason: reasonStray})
			}
		}
	}
	slices.SortFunc(out, func(a, b Unseen) int { return strings.Compare(a.NodeID, b.NodeID) })
	return out
}

// light puts a call on the arrow between the two parts, or notes that there is none. Only traffic counts: a poll that found nothing and a
// call that only looked around are none, but they can show that what failed before works again. A call that is neither good nor bad is
// traffic, and leaves the arrow as failing as it was.
func (w *Watch) light(p *part, c Call, neither bool) {
	isTraffic := c.Items > 0 || c.Failed()
	a, ok := w.arrowOf(c)
	switch {
	case !ok && !isTraffic:
	case !ok:
		name := cmp.Or(w.labels[c.To], c.Resource, c.To, c.Service)
		if name != "" && c.To != c.From && len(p.elsewhere) < maxElsewhere && !slices.Contains(p.elsewhere, name) {
			p.elsewhere = append(p.elsewhere, name)
			slices.Sort(p.elsewhere)
		}
	case isTraffic:
		m := Move{From: a.from, To: a.to, Calls: 1, Items: c.Items}
		last := c.Operation
		if c.Failed() {
			m.Failed, m.Items = 1, 0
			why := cmp.Or(c.ErrorType, map[bool]string{true: "no answer", false: statusWords(c.Status)}[c.Status == 0])
			if c.Gone {
				why = c.ErrorText
			}
			last += ": " + why
		}
		if neither {
			m.Failed = 0
			if s := w.arrows[a]; s != nil && s.Failing {
				w.move(m, s.Last)
				s.Failing = true
				return
			}
		}
		w.move(m, last)
	default:
		w.mended(a, c.Operation)
	}
}

// arrowOf is the arrow that a call went over. With arrows both ways it is the one in the direction in which the data goes.
func (w *Watch) arrowOf(c Call) (arrow, bool) {
	a := arrow{c.From, c.To}
	if c.Reads {
		a = arrow{c.To, c.From}
	}
	if w.drawn[a] {
		return a, true
	}
	a = arrow{a.to, a.from}
	return a, w.drawn[a]
}

// Request takes note of a request that came to an app over its link on this computer. request is its method and path. status 0 means that
// there was no answer.
func (w *Watch) Request(node, request string, status int, ms int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	p, now := w.part(node), time.Now()
	began := now.Add(-time.Duration(ms) * time.Millisecond)
	if status == 0 || status >= 500 {
		r := &badRequest{request: request, status: status, from: began, at: now}
		if status == 0 {
			r.noAnswer = fmt.Sprintf(noAnswerWords, ms)
		}
		// Among all calls, also those that another request seems to have dealt with: which of two that overlap made one is not known.
		var calls []Call
		for _, c := range w.calls[max(0, len(w.calls)-keepCalls):] {
			if c.From == node && !c.At.Before(began) {
				calls = append(calls, c)
			}
		}
		if c := failing(calls); c != nil {
			r.calls = []Call{*c}
		}
		p.requestFailed(r)
		w.kick(p)
	} else {
		p.requestAnswered(request, status, began, now)
	}
	w.changed()
}

func (w *Watch) Covers(node string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.covers(node)
}

func (w *Watch) CallsSince(t time.Time) []Call {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []Call
	for _, c := range w.calls[max(0, len(w.calls)-keepCalls):] {
		at := c.At
		if c.Reads && c.Items > 0 {
			at = c.over()
		}
		if !at.Before(t) {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b Call) int { return a.At.Compare(b.At) }) // a call is noted when it is over
	return out
}

// LogSince asks for the log at once.
func (w *Watch) LogSince(ctx context.Context, node string, t time.Time) ([]string, error) {
	w.mu.Lock()
	container, function := w.run.Containers[node], w.run.Functions[node]
	w.mu.Unlock()
	var log []line
	var err error
	switch {
	case function != "":
		var events []event
		events, err = w.events(ctx, function, t)
		log = eventLines(events)
	case container != "":
		log, err = w.containerLog(ctx, container, t)
	}
	if err != nil {
		return nil, err
	}
	log = slices.DeleteFunc(log, func(l line) bool { return l.at.Before(t.Truncate(time.Millisecond)) })
	return texts(log[max(0, len(log)-answerLines):]), nil
}

// Stopped asks at once whether the program runs.
func (w *Watch) Stopped(ctx context.Context, node string) *Stop {
	w.mu.Lock()
	container := w.run.Containers[node]
	w.mu.Unlock()
	if container == "" {
		return nil
	}
	w.lookAtPrograms(ctx, []string{container})
	w.mu.Lock()
	defer w.mu.Unlock()
	if s := w.part(node).stop; s != nil {
		out := *s
		return &out
	}
	return nil
}

// Close ends the watch, and with it every wait for news.
func (w *Watch) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	w.closed, w.ready = true, false
	w.end()
	w.http.CloseIdleConnections()
	w.feed.stop()
}

func (w *Watch) nameOf(node string) string { return cmp.Or(w.labels[node], node) }
