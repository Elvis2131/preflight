package traffic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"preflight/core"
	"preflight/validate/locallab"
)

// local is Docker and the local AWS of a test: a runner, and what answers the HTTP requests.
type local struct {
	mu     sync.Mutex
	docker [][]string
	asked  []string // targets of the requests to the local AWS
	from   []int64  // startTime of the requests for a log

	status map[string]string // container to "running 0 0001-01-01T00:00:00Z"
	output map[string]string // container to its log with times
	events map[string][]event
	stream []time.Time // when each record arrived
	headed http.Header // of the last request
}

func (l *local) Run(_ context.Context, _ string, env []string, out io.Writer, name string, args ...string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.docker = append(l.docker, append([]string{name}, args...))
	last := args[len(args)-1]
	switch args[0] {
	case "inspect":
		for _, c := range args[5:] {
			if s, ok := l.status[c]; ok {
				fmt.Fprintf(out, "/%s %s\n", c, s)
			} else {
				fmt.Fprintf(out, "Error: No such container: %s\n", c)
			}
		}
	case "logs":
		s, ok := l.output[last]
		if !ok {
			fmt.Fprint(out, "Error response from daemon: No such container: "+last)
			return errors.New("exit status 1")
		}
		since, _ := time.Parse(time.RFC3339Nano, args[slices.Index(args, "--since")+1])
		for row := range strings.SplitAfterSeq(s, "\n") {
			at, err := time.Parse(time.RFC3339Nano, strings.SplitN(row, " ", 2)[0])
			if err != nil || !at.Before(since) {
				io.WriteString(out, row)
			}
		}
	}
	return nil
}

func (l *local) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	target := r.Header.Get("X-Amz-Target")
	l.asked, l.headed = append(l.asked, target), r.Header.Clone()
	var in struct {
		LogGroupName, NextToken, ShardIterator string
		StartTime                              int64
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	switch target {
	case "Logs_20140328.FilterLogEvents":
		l.from = append(l.from, in.StartTime)
		out := []event{}
		for _, e := range l.events[strings.TrimPrefix(in.LogGroupName, "/aws/lambda/")] {
			if e.Timestamp >= in.StartTime {
				out = append(out, e)
			}
		}
		if in.NextToken == "" && len(out) > 1 { // two pages
			_ = json.NewEncoder(w).Encode(map[string]any{"events": out[:1], "nextToken": "f/1"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"events": out[min(1, len(out))*min(1, len(in.NextToken)):]})
	case "Kinesis_20131202.ListShards":
		fmt.Fprint(w, `{"Shards":[{"ShardId":"shardId-0"}]}`)
	case "Kinesis_20131202.GetShardIterator":
		fmt.Fprintf(w, `{"ShardIterator":"%d"}`, len(l.stream))
	case "Kinesis_20131202.GetRecords":
		var at int
		fmt.Sscan(in.ShardIterator, &at)
		_ = json.NewEncoder(w).Encode(map[string]any{"Records": make([]struct{ Data string }, len(l.stream)-at), "NextShardIterator": fmt.Sprint(len(l.stream))})
	default:
		http.Error(w, `{"__type":"UnsupportedOperation","message":"password=hunter2 no"}`, 400)
	}
}

// RoundTrip answers without a network, so that the time of a test can stand still.
func (l *local) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	l.ServeHTTP(rec, r)
	return rec.Result(), nil
}

func (l *local) writes(function, text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events[function] = append(l.events[function], event{fmt.Sprint("e", len(l.events[function])), time.Now().UnixMilli(), text})
}

func (l *local) prints(container, text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for row := range strings.SplitSeq(text, "\n") {
		l.output[container] += time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z") + " " + row + "\n"
	}
}

// firstFrom is the time from which the first log was asked for since the last question about it.
func (l *local) firstFrom() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	from := l.from[0]
	l.from = nil
	return time.UnixMilli(from)
}

func (l *local) is(container, status string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.status[container] = status
}

func (l *local) work() (docker, aws int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.docker), len(l.asked)
}

// The design of the tests: devices send to a gateway, which puts what comes into a stream; a function takes it and writes to a table; an
// API reads the table, writes to a queue and to the table, and a worker takes from the queue.
func design() core.CanvasDocument {
	code := &core.CanvasAppLink{}
	node := func(id, label string, link *core.CanvasAppLink) core.CanvasNode {
		return core.CanvasNode{ID: id, Label: label, Type: core.NodeTypeCompute, AppLink: link}
	}
	edge := func(from, to string) core.CanvasEdge { return core.CanvasEdge{ID: from + to, From: from, To: to} }
	return core.CanvasDocument{
		Nodes: []core.CanvasNode{node("iot", "Gateway", nil), node("stream", "Positions", nil), node("fn", "Writer", code), node("table", "Orders", nil),
			node("api", "Orders API", code), node("queue", "Order queue", nil), node("worker", "Worker", code), node("other", "Audit", nil)},
		Edges: []core.CanvasEdge{edge("iot", "stream"), edge("stream", "fn"), edge("fn", "table"), edge("table", "api"), edge("api", "table"),
			edge("api", "queue"), edge("queue", "worker")},
	}
}

func running() Running {
	return Running{Containers: map[string]string{"api": "c-api", "worker": "c-worker"}, Functions: map[string]string{"fn": "writer"},
		StartedBy: map[string][]string{"fn": {"stream"}}, Covered: map[string]bool{"api": true, "worker": true, "fn": true},
		Unseen: []Unseen{{"z", "why"}, {"b", "why"}}}
}

func newLocal() *local {
	return &local{status: map[string]string{"c-api": "running 0 0001-01-01T00:00:00Z", "c-worker": "running 0 0001-01-01T00:00:00Z"},
		output: map[string]string{"c-api": "", "c-worker": ""}, events: map[string][]event{}}
}

// inBubble runs a test in a time of its own, with a watch of the design that is not started yet.
func inBubble(t *testing.T, doc core.CanvasDocument, test func(t *testing.T, w *Watch, l *local)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		l := newLocal()
		w := New(Config{Doc: doc, Endpoint: "http://127.0.0.1:4566", Region: "eu-west-1", Runner: l, Streams: map[string]string{"stream": "positions"}})
		w.http.Transport = l
		defer w.Close()
		test(t, w, l)
	})
}

// reader follows the feed and keeps the state as a drawing would.
type reader struct {
	w      *Watch
	next   int64
	frames []Frame
	moves  map[arrow]Move
	arrows map[arrow]ArrowState
	parts  map[string]PartState
	test   *TestState
	ready  bool
}

func follows(w *Watch) *reader {
	r := &reader{w: w, moves: map[arrow]Move{}}
	r.read(0)
	return r
}

// read asks for news until that time is over.
func (r *reader) read(d time.Duration) {
	end := time.Now().Add(d)
	for {
		f := r.w.Feed(context.Background(), r.next, time.Until(end))
		for _, f := range f.Frames {
			if f.Reset {
				r.arrows, r.parts, r.test = map[arrow]ArrowState{}, map[string]PartState{}, nil
			}
			r.ready = f.Ready
			for _, m := range f.Moves {
				a := arrow{m.From, m.To}
				r.moves[a] = Move{Calls: r.moves[a].Calls + m.Calls, Failed: r.moves[a].Failed + m.Failed, Items: r.moves[a].Items + m.Items}
			}
			for _, a := range f.Arrows {
				r.arrows[arrow{a.From, a.To}] = a
			}
			for _, p := range f.Parts {
				r.parts[p.NodeID] = p
			}
			if f.Test != nil {
				r.test = f.Test
			}
			r.frames = append(r.frames, f)
		}
		r.next = f.Next
		if len(f.Frames) == 0 || f.Gone {
			return
		}
	}
}

func (r *reader) says(node string) string {
	if p := r.parts[node].Problem; p != nil {
		return p.Says
	}
	return ""
}

func (r *reader) wants(t *testing.T, node, says string) {
	t.Helper()
	if got := r.says(node); got != says {
		t.Errorf("%s: %q, want %q", node, got, says)
	}
}

func callOf(from, to, service, operation string, reads bool, items int) Call {
	return Call{At: time.Now(), From: from, To: to, Service: service, Operation: operation, Resource: to, Reads: reads, Items: items, Status: 200}
}

func fails(c Call, status int, kind, text string) Call {
	c.Status, c.ErrorType, c.ErrorText, c.Items = status, kind, text, 0
	return c
}

func TestCallsAreCountedTogetherInFrames(t *testing.T) {
	inBubble(t, design(), func(t *testing.T, w *Watch, l *local) {
		w.Started(running())
		r := follows(w)
		if len(r.frames) != 1 || !r.frames[0].Reset || !r.ready || !reflect.DeepEqual(r.frames[0].Unseen, []Unseen{{"b", "why"}, {"z", "why"}}) {
			t.Fatalf("first frame %+v", r.frames)
		}
		go func() {
			for range 100 {
				w.Record(callOf("api", "queue", "sqs", "SendMessage", false, 1))
				w.Record(callOf("worker", "queue", "sqs", "ReceiveMessage", true, 0)) // finds nothing
				w.Record(callOf("api", "table", "dynamodb", "DescribeTable", true, 0))
				time.Sleep(10 * time.Millisecond)
			}
		}()
		r.read(3 * time.Second)
		if got := r.moves[arrow{"api", "queue"}]; got.Calls != 100 || got.Items != 100 || len(r.moves) != 1 {
			t.Errorf("moves %+v", r.moves)
		}
		if got := r.arrows[arrow{"api", "queue"}]; got.Calls != 100 || got.Last != "SendMessage" || got.Failing {
			t.Errorf("arrow %+v", got)
		}
		if n := len(r.frames); n < 4 || n > 7 {
			t.Errorf("%d frames in a second of traffic", n)
		}
		for i := 2; i < len(r.frames); i++ {
			if d := r.frames[i].At.Sub(r.frames[i-1].At); d < FrameEvery || r.frames[i].Seq != r.frames[i-1].Seq+1 {
				t.Errorf("frame %d after %v with number %d", i, d, r.frames[i].Seq)
			}
		}
		if calls := w.CallsSince(time.Now().Add(-time.Hour)); len(calls) != 300 || w.CallsSince(time.Now()) != nil {
			t.Errorf("%d calls kept", len(calls))
		}
	})
}

func TestOnlyTheNewestCallsAreKept(t *testing.T) {
	inBubble(t, design(), func(t *testing.T, w *Watch, l *local) {
		for i := range 3*keepCalls + 7 {
			w.Record(callOf("api", fmt.Sprint(i), "sqs", "ReceiveMessage", true, 0))
		}
		if got := w.CallsSince(time.Time{}); len(got) != keepCalls || got[keepCalls-1].To != fmt.Sprint(3*keepCalls+6) {
			t.Errorf("%d calls, the last %+v", len(got), got[len(got)-1])
		}
	})
}

// A call to the address that belongs to no part can be one that a test misses. From then on no part counts as fully seen, and the person
// reads why.
func TestACallOfNobodyTakesTheCertaintyAway(t *testing.T) {
	stray := Call{To: "queue", Service: "sqs", Operation: "SendMessage", Resource: "queue", Items: 1, Status: 200, Stray: true}
	reasons := func(w *Watch) map[string]string {
		f := w.Feed(context.Background(), 0, 0).Frames[0]
		if !f.Reset || !slices.IsSortedFunc(f.Unseen, func(a, b Unseen) int { return strings.Compare(a.NodeID, b.NodeID) }) {
			t.Errorf("%+v", f)
		}
		out := map[string]string{}
		for _, u := range f.Unseen {
			out[u.NodeID] = u.Reason
		}
		return out
	}
	all := map[string]string{"z": "why", "b": "why", "api": reasonStray, "worker": reasonStray, "fn": reasonStray}
	for name, early := range map[string]bool{"before it is known what runs": true, "while it runs": false} {
		t.Run(name, func(t *testing.T) {
			doc := design()
			doc.Edges = append(doc.Edges, core.CanvasEdge{ID: "x", From: "api", To: "stream"})
			inBubble(t, doc, func(t *testing.T, w *Watch, l *local) {
				if early {
					w.Record(stray)
				}
				w.Started(running())
				r := follows(w)
				if !early {
					w.Record(Call{To: "stream", Service: "kinesis", Operation: "PutRecord", Items: 1, Status: 200}) // of a test
					if !w.Covers("api") || !w.Covers("fn") || len(reasons(w)) != 2 {
						t.Errorf("not covered before: %v", reasons(w))
					}
					w.Record(stray)
					before := r.next
					if r.read(0); r.next == before || !r.frames[len(r.frames)-1].Reset {
						t.Errorf("who follows is not told: %+v", r.frames)
					}
					w.Record(stray)
					if f := w.Feed(context.Background(), r.next, 0); len(f.Frames) != 0 {
						t.Errorf("told twice: %+v", f)
					}
				}
				if w.Covers("api") || w.Covers("worker") || w.Covers("fn") || !reflect.DeepEqual(reasons(w), all) {
					t.Errorf("covered, or unseen %v", reasons(w))
				}
				if got := w.CallsSince(time.Time{}); len(got) != 0 {
					t.Errorf("whose are these: %+v", got)
				}
				if len(w.streams) != 0 { // the app may have written to it unseen
					t.Errorf("it is still told where records come from: %v", w.streams)
				}
				w.Record(callOf("api", "queue", "sqs", "SendMessage", false, 1)) // this one is known
				if r.read(time.Second); r.arrows[arrow{"api", "queue"}].Items != 1 {
					t.Errorf("arrows %+v", r.arrows)
				}
			})
		})
	}
}

func TestTheArrowOfACall(t *testing.T) {
	inBubble(t, design(), func(t *testing.T, w *Watch, l *local) {
		r := follows(w)
		w.Record(callOf("api", "table", "dynamodb", "PutItem", false, 1))
		w.Record(callOf("api", "table", "dynamodb", "GetItem", true, 1))      // the arrow in the other direction
		w.Record(callOf("worker", "queue", "sqs", "ReceiveMessage", true, 2)) // from the queue to the worker
		w.Record(callOf("api", "queue", "sqs", "ReceiveMessage", true, 1))    // only one arrow, so that one
		w.Record(fails(callOf("fn", "table", "dynamodb", "PutItem", false, 1), 0, "", "reset"))
		r.read(time.Second)
		want := map[arrow]Move{{"api", "table"}: {Calls: 1, Items: 1}, {"table", "api"}: {Calls: 1, Items: 1}, {"queue", "worker"}: {Calls: 1, Items: 2},
			{"api", "queue"}: {Calls: 1, Items: 1}, {"fn", "table"}: {Calls: 1, Failed: 1}}
		if !reflect.DeepEqual(r.moves, want) {
			t.Errorf("moves %+v", r.moves)
		}
		if a := r.arrows[arrow{"fn", "table"}]; !a.Failing || a.Last != "PutItem: no answer" {
			t.Errorf("arrow %+v", a)
		}
		w.Record(callOf("fn", "table", "dynamodb", "PutItem", false, 0)) // it works again
		r.read(time.Second)
		if a := r.arrows[arrow{"fn", "table"}]; a.Failing || a.Last != "PutItem" || a.Calls != 1 {
			t.Errorf("arrow %+v", a)
		}
	})
}

func TestACallWithoutAnArrowIsElsewhere(t *testing.T) {
	inBubble(t, design(), func(t *testing.T, w *Watch, l *local) {
		r := follows(w)
		w.Record(callOf("api", "other", "sqs", "SendMessage", false, 1))
		w.Record(callOf("api", "other", "sqs", "SendMessage", false, 1))
		w.Record(callOf("api", "other", "sqs", "ReceiveMessage", true, 0))
		w.Record(Call{From: "api", Service: "sts", Operation: "GetCallerIdentity", Status: 200})
		for i := range 9 {
			w.Record(Call{From: "api", Service: "s3", Operation: "PutObject", Resource: fmt.Sprint("bucket-", 9-i), Items: 1, Status: 200})
		}
		r.read(time.Second)
		if got := r.parts["api"].Elsewhere; !slices.Equal(got, []string{"Audit", "bucket-6", "bucket-7", "bucket-8", "bucket-9"}) || len(r.moves) != 0 {
			t.Errorf("elsewhere %q, moves %+v", got, r.moves)
		}
	})
}

func TestTheStartOfAFunction(t *testing.T) {
	start := arrow{"stream", "fn"}
	t.Run("from its log and its calls", func(t *testing.T) {
		inBubble(t, design(), func(t *testing.T, w *Watch, l *local) {
			w.Record(callOf("fn", "table", "dynamodb", "PutItem", false, 1)) // before it is known what runs
			w.Started(running())
			r := follows(w)
			if r.arrows[start].Calls != 1 {
				t.Errorf("arrow %+v", r.arrows)
			}
			time.Sleep(5 * time.Second)
			w.Record(callOf("fn", "table", "dynamodb", "PutItem", false, 1))
			w.Record(callOf("fn", "table", "dynamodb", "PutItem", false, 1)) // the same start
			r.read(3 * time.Second)
			l.writes("writer", "3 positions")
			r.read(3 * time.Second)
			if got := r.arrows[start]; got.Calls != 3 || got.Failed != 0 || r.moves[start].Calls != 3 {
				t.Errorf("arrow %+v, moves %+v", got, r.moves)
			}
		})
	})
	for name, change := range map[string]func(*Running, *core.CanvasDocument, *Watch){
		"two parts start it": func(r *Running, _ *core.CanvasDocument, _ *Watch) { r.StartedBy["fn"] = []string{"stream", "queue"} },
		"nothing starts it":  func(r *Running, _ *core.CanvasDocument, _ *Watch) { r.StartedBy = nil },
		"no arrow":           func(r *Running, _ *core.CanvasDocument, _ *Watch) { r.StartedBy["fn"] = []string{"other"} },
		"code calls it, too": func(_ *Running, _ *core.CanvasDocument, w *Watch) {
			w.Record(callOf("api", "fn", "lambda", "Invoke", false, 1))
		},
	} {
		t.Run(name, func(t *testing.T) {
			doc := design()
			inBubble(t, doc, func(t *testing.T, w *Watch, l *local) {
				run := running()
				change(&run, &doc, w)
				w.Started(run)
				r := follows(w)
				w.Record(callOf("fn", "table", "dynamodb", "PutItem", false, 1))
				l.writes("writer", "ran")
				r.read(3 * time.Second)
				for a, m := range r.moves {
					if a.to == "fn" && a.from != "api" {
						t.Errorf("move %v %+v", a, m)
					}
				}
			})
		})
	}
}

func TestWhatArrivesInAStream(t *testing.T) {
	in := arrow{"iot", "stream"}
	arrives := func(l *local, n int) {
		l.mu.Lock()
		defer l.mu.Unlock()
		for range n {
			l.stream = append(l.stream, time.Now())
		}
	}
	with := func(from string) core.CanvasDocument {
		d := design()
		d.Edges = append(d.Edges, core.CanvasEdge{ID: "x", From: from, To: "stream"})
		return d
	}
	t.Run("from the only part that can send", func(t *testing.T) {
		inBubble(t, design(), func(t *testing.T, w *Watch, l *local) {
			arrives(l, 7) // before anybody looks
			w.Started(running())
			r := follows(w)
			r.read(1500 * time.Millisecond)
			arrives(l, 4)
			r.read(2 * time.Second)
			arrives(l, 1)
			r.read(2 * time.Second)
			if got := r.arrows[in]; got.Calls != 5 || got.Items != 5 {
				t.Errorf("arrow %+v", got)
			}
		})
	})
	t.Run("not what recorded calls brought", func(t *testing.T) {
		inBubble(t, with("api"), func(t *testing.T, w *Watch, l *local) {
			w.Started(running())
			r := follows(w)
			r.read(500 * time.Millisecond)
			arrives(l, 3) // two are of a call that is noted only after the next look
			r.read(700 * time.Millisecond)
			w.Record(callOf("api", "stream", "kinesis", "PutRecords", false, 2))
			r.read(3 * time.Second)
			w.Record(Call{To: "stream", Service: "kinesis", Operation: "PutRecord", Items: 1, Status: 200}) // of a test
			arrives(l, 1)
			r.read(3 * time.Second)
			if got := r.arrows; got[in].Items != 1 || got[arrow{"api", "stream"}].Items != 2 {
				t.Errorf("arrows %+v", got)
			}
		})
	})
	for name, c := range map[string]struct {
		doc  core.CanvasDocument
		seen bool
	}{"two parts can send": {with("other"), true}, "code that is not seen can send": {with("api"), false}} {
		t.Run(name, func(t *testing.T) {
			inBubble(t, c.doc, func(t *testing.T, w *Watch, l *local) {
				run := running()
				run.Covered["api"] = c.seen
				w.Started(run)
				r := follows(w)
				r.read(1500 * time.Millisecond)
				arrives(l, 4)
				r.read(3 * time.Second)
				if len(r.arrows) != 0 {
					t.Errorf("arrows %+v", r.arrows)
				}
			})
		})
	}
}

func TestAProblemOfAFunctionComesAndGoes(t *testing.T) {
	inBubble(t, design(), func(t *testing.T, w *Watch, l *local) {
		w.Started(running())
		r := follows(w)
		l.writes("writer", "[ERROR] KeyError: 'lat'\rTraceback (most recent call last):\r  File \"/var/task/app.py\", line 9, in handler")
		r.read(1500 * time.Millisecond)
		r.wants(t, "fn", "Writer failed: KeyError: 'lat'")
		if p := r.parts["fn"].Problem; len(p.Log) != 3 || p.Kind != KindError {
			t.Errorf("problem %+v", p)
		}
		frames := len(r.frames)
		r.read(20 * time.Second)
		if len(r.frames) != frames {
			t.Errorf("%d frames more, and nothing changed: %+v", len(r.frames)-frames, r.frames[frames:])
		}
		// It fails again, some time after its first call works.
		w.Record(callOf("fn", "table", "dynamodb", "PutItem", false, 1))
		l.writes("writer", "[ERROR] KeyError: 'lat'")
		r.read(5 * time.Second)
		r.wants(t, "fn", "Writer failed: KeyError: 'lat'")
		l.writes("writer", "3 positions")
		r.read(5 * time.Second)
		r.wants(t, "fn", "")
		if _, ok := r.parts["fn"]; !ok {
			t.Error("nobody was told that it is over")
		}
		l.writes("writer", "2026-12-27T10:00:03.005Z 8f50 Task timed out after 3.00 seconds")
		r.read(2 * time.Second)
		r.wants(t, "fn", "Writer failed: Task timed out after 3.00 seconds")
	})
}

func TestAProblemOfAServiceIsOverWhenTheSameCallWorks(t *testing.T) {
	inBubble(t, design(), func(t *testing.T, w *Watch, l *local) {
		w.Started(running())
		r := follows(w)
		put := func() Call { return callOf("api", "table", "dynamodb", "PutItem", false, 1) }
		w.Record(fails(put(), 500, "InternalServerError", "disk"))
		r.read(time.Second)
		r.wants(t, "table", "Orders could not do the call PutItem of Orders API: InternalServerError: disk")
		r.wants(t, "api", "")
		if p := r.parts["table"].Problem; p.SeenBy != "api" {
			t.Errorf("problem %+v", p)
		}
		w.Record(callOf("api", "queue", "sqs", "SendMessage", false, 1))
		r.read(5 * time.Second)
		if r.says("table") == "" {
			t.Error("another call cannot show that it works")
		}
		w.Record(put())
		r.read(time.Second)
		r.wants(t, "table", "")
		w.Record(fails(put(), 400, "ValidationException", "no key"))
		r.read(time.Second)
		r.wants(t, "api", "Orders API made the call PutItem, and Orders refused it: ValidationException: no key")
	})
}

func TestAProgramThatEnds(t *testing.T) {
	inBubble(t, design(), func(t *testing.T, w *Watch, l *local) {
		w.Started(running())
		r := follows(w)
		r.read(5 * time.Second)
		l.prints("c-worker", "starting\nTraceback (most recent call last):\n  File \"/app/w.py\", line 3\nValueError: no queue")
		l.is("c-worker", "exited 1 "+time.Now().UTC().Format(time.RFC3339Nano))
		r.read(3 * time.Second)
		r.wants(t, "worker", "Worker stopped with exit code 1: ValueError: no queue")
		if s := w.Stopped(t.Context(), "worker"); s == nil || s.ExitCode != 1 || w.Stopped(t.Context(), "api") != nil || w.Stopped(t.Context(), "fn") != nil {
			t.Errorf("stopped %+v", s)
		}
		l.is("c-worker", "running 0 0001-01-01T00:00:00Z")
		if w.Stopped(t.Context(), "worker") != nil {
			t.Error("it runs")
		}
		w.Record(callOf("worker", "queue", "sqs", "ReceiveMessage", true, 1))
		r.read(5 * time.Second)
		r.wants(t, "worker", "")
	})
}

func TestTheLogOfAProgram(t *testing.T) {
	inBubble(t, design(), func(t *testing.T, w *Watch, l *local) {
		w.Started(running())
		r := follows(w)
		l.prints("c-api", "2026-12-27 10:00:00,000 ERROR could not reach the cache, going on")
		r.read(5 * time.Second)
		r.wants(t, "api", "")
		l.prints("c-worker", "\x1b[31mpanic: assignment to entry in nil map\x1b[0m\n\ngoroutine 1 [running]:")
		r.read(5 * time.Second)
		r.wants(t, "worker", "Worker failed: panic: assignment to entry in nil map")
		w.Record(callOf("worker", "queue", "sqs", "ReceiveMessage", true, 0)) // it only looks for work
		r.read(5 * time.Second)
		if r.says("worker") == "" {
			t.Error("a poll that finds nothing shows nothing")
		}
		w.Record(callOf("worker", "queue", "sqs", "ReceiveMessage", true, 1))
		r.read(5 * time.Second)
		r.wants(t, "worker", "")
	})
}

func TestRequestsOverTheLinkOfAnApp(t *testing.T) {
	inBubble(t, design(), func(t *testing.T, w *Watch, l *local) {
		w.Started(running())
		r := follows(w)
		l.prints("c-api", "ValueError: an old one")
		time.Sleep(5 * time.Second)
		w.Request("api", 200, 5)
		r.read(3 * time.Second)
		r.wants(t, "api", "")
		time.Sleep(30 * time.Millisecond)
		l.prints("c-api", "Traceback (most recent call last):\nKeyError: 'lat'")
		w.Request("api", 500, 20)
		r.read(3 * time.Second)
		r.wants(t, "api", "Orders API answered 500: KeyError: 'lat'")
		w.Request("api", 404, 1) // a page that is not there
		r.read(3 * time.Second)
		r.wants(t, "api", "Orders API answered 500: KeyError: 'lat'")
		if p := r.parts["api"]; p.Requests != 3 || p.Failed != 1 || !slices.Equal(p.Problem.Log, []string{"Traceback (most recent call last):", "KeyError: 'lat'"}) {
			t.Errorf("part %+v %+v", p, p.Problem)
		}
		time.Sleep(time.Second)
		w.Request("api", 200, 5)
		r.read(3 * time.Second)
		r.wants(t, "api", "")
		// What failed on the way to an answer was dealt with; what fails without one is the cause.
		w.Record(fails(callOf("api", "table", "dynamodb", "GetItem", true, 1), 400, "ResourceNotFoundException", ""))
		w.Request("api", 200, 5)
		r.read(3 * time.Second)
		r.wants(t, "api", "")
		w.Record(fails(callOf("api", "table", "dynamodb", "GetItem", true, 1), 0, "", "connection reset"))
		w.Request("api", 0, 5)
		r.read(3 * time.Second)
		r.wants(t, "api", "")
		r.wants(t, "table", "Orders did not answer the call GetItem of Orders API: connection reset")
		w.Record(callOf("api", "table", "dynamodb", "GetItem", true, 1))
		w.Request("api", 200, 5)
		w.Request("worker", 0, 12)
		r.read(3 * time.Second)
		r.wants(t, "table", "")
		r.wants(t, "worker", "Worker did not answer: the request ended after 12 ms without an answer")
	})
}

func TestAReaderWhoIsBehind(t *testing.T) {
	inBubble(t, design(), func(t *testing.T, w *Watch, l *local) {
		w.Started(running())
		r := follows(w)
		begin := r.next
		send := func(n int) {
			for range n {
				w.Record(callOf("api", "queue", "sqs", "SendMessage", false, 1))
				time.Sleep(2 * FrameEvery)
			}
		}
		send(5)
		if f := w.Feed(t.Context(), begin, 0); len(f.Frames) != 5 || f.Frames[0].Reset || f.Next != begin+5 {
			t.Errorf("a little behind: %+v", f)
		}
		if f := w.Feed(t.Context(), begin+5, 0); f.Frames == nil || len(f.Frames) != 0 || f.Next != begin+5 || f.Gone {
			t.Errorf("not behind: %+v", f)
		}
		send(keepFrames)
		for name, after := range map[string]int64{"nothing yet": 0, "too far behind": begin, "of a later one": begin + 1e6, "nonsense": -3} {
			f := w.Feed(t.Context(), after, time.Minute)
			if len(f.Frames) != 1 || !f.Frames[0].Reset || !f.Frames[0].Ready || f.Frames[0].Moves != nil || f.Next != f.Frames[0].Seq ||
				len(f.Frames[0].Arrows) != 1 || f.Frames[0].Arrows[0].Calls != keepFrames+5 {
				t.Errorf("%s: %+v", name, f)
			}
		}
		if f := w.Feed(t.Context(), begin+5, 0); len(f.Frames) != keepFrames {
			t.Errorf("as far behind as can be: %d frames", len(f.Frames))
		}
		time.Sleep(time.Second)
		later := New(Config{Doc: design()})
		defer later.Close()
		if f := later.Feed(t.Context(), w.Feed(t.Context(), 0, 0).Next, time.Minute); len(f.Frames) != 1 || !f.Frames[0].Reset || f.Frames[0].Ready {
			t.Errorf("a new environment: %+v", f)
		}
	})
}

func TestReadersAreWoken(t *testing.T) {
	inBubble(t, design(), func(t *testing.T, w *Watch, l *local) {
		early := w.Feed(t.Context(), 0, 0)
		if early.Frames[0].Ready {
			t.Error("not ready yet")
		}
		got := make(chan Feed)
		ask := func(after int64) { go func() { got <- w.Feed(context.Background(), after, 30*time.Second) }() }
		ask(early.Next)
		synctest.Wait()
		w.Started(running())
		f := <-got
		if len(f.Frames) != 1 || !f.Frames[0].Reset || !f.Frames[0].Ready || len(f.Frames[0].Unseen) != 2 {
			t.Errorf("started: %+v", f)
		}
		ask(f.Next)
		synctest.Wait()
		began := time.Now()
		w.Show(TestState{ID: "t1", Outcome: OutcomeRunning, Says: "Sending", Steps: []TestStep{{From: "iot", To: "stream", State: StepRunning}}})
		f = <-got
		if time.Since(began) != 0 || len(f.Frames) != 1 || f.Frames[0].Test == nil || f.Frames[0].Test.ID != "t1" {
			t.Errorf("a test is shown at once: %+v after %v", f, time.Since(began))
		}
		ask(f.Next)
		synctest.Wait()
		w.Close()
		if f = <-got; !f.Gone || f.Frames == nil || time.Since(began) != 0 {
			t.Errorf("closed: %+v after %v", f, time.Since(began))
		}
		w.Close()
		w.Record(callOf("api", "queue", "sqs", "SendMessage", false, 1))
		w.Request("api", 500, 1)
		w.Show(TestState{})
		w.Started(running())
		if f = w.Feed(context.Background(), 0, time.Minute); !f.Gone {
			t.Errorf("after the end: %+v", f)
		}
	})
}

func TestNobodyLooksWithoutAReader(t *testing.T) {
	inBubble(t, design(), func(t *testing.T, w *Watch, l *local) {
		w.Started(running())
		w.Record(callOf("fn", "table", "dynamodb", "PutItem", false, 1))
		w.Request("api", 500, 1)
		time.Sleep(time.Minute)
		if d, a := l.work(); d+a != 0 {
			t.Fatalf("%d commands and %d requests, and nobody follows", d, a)
		}
		l.writes("writer", "one")
		r := follows(w)
		r.read(2 * time.Second)
		if first := l.firstFrom(); first.After(w.born) {
			t.Errorf("the first look begins %v after the environment", first.Sub(w.born))
		}
		time.Sleep(time.Minute)
		d, a := l.work()
		if d == 0 || a == 0 {
			t.Fatal("nobody looked")
		}
		time.Sleep(time.Hour)
		if d2, a2 := l.work(); d2 != d || a2 != a {
			t.Errorf("%d commands and %d requests after the reader was gone", d2-d, a2-a)
		}
		l.mu.Lock()
		l.from = nil
		l.mu.Unlock()
		began := time.Now()
		r.read(time.Second)
		if since := began.Sub(l.firstFrom()); since > lookBack+2*time.Second || since < lookBack-2*time.Second {
			t.Errorf("after a long pause the look goes %v back", since)
		}
		time.Sleep(time.Minute)
		d, a = l.work()
		w.Show(TestState{ID: "t", Outcome: OutcomeRunning})
		time.Sleep(time.Minute)
		if d2, a2 := l.work(); d2 < d+30 || a2 < a+60 {
			t.Errorf("a test runs, and there were %d commands and %d requests", d2-d, a2-a)
		}
		w.Show(TestState{ID: "t", Outcome: OutcomePassed})
		time.Sleep(time.Minute)
		d, a = l.work()
		time.Sleep(time.Minute)
		if d2, a2 := l.work(); d2 != d || a2 != a {
			t.Error("the test is over, and somebody still looks")
		}
	})
}

func TestLogSinceAsksAtOnce(t *testing.T) {
	inBubble(t, design(), func(t *testing.T, w *Watch, l *local) {
		w.Started(running())
		l.writes("writer", "before")
		l.prints("c-api", "before")
		time.Sleep(time.Second)
		from := time.Now()
		l.writes("writer", "a\n  b\r\nc password=hunter2")
		l.writes("writer", strings.Repeat("x", 900))
		for i := range 300 {
			l.prints("c-api", fmt.Sprint("row ", i))
		}
		got, err := w.LogSince(t.Context(), "fn", from)
		if want := []string{"a", "  b", "c password=[redacted]", strings.Repeat("x", 500)}; err != nil || !slices.Equal(got, want) {
			t.Errorf("function: %q, %v", got, err)
		}
		if got, err = w.LogSince(t.Context(), "api", from); err != nil || len(got) != 200 || got[199] != "row 299" {
			t.Errorf("program: %d lines, %v", len(got), err)
		}
		if got, err = w.LogSince(t.Context(), "table", from); err != nil || got != nil && len(got) != 0 {
			t.Errorf("no log: %q, %v", got, err)
		}
		delete(l.output, "c-api")
		if _, err = w.LogSince(t.Context(), "api", from); err == nil || !strings.Contains(err.Error(), "No such container") {
			t.Errorf("no container: %v", err)
		}
		if !w.Covers("api") || w.Covers("table") {
			t.Error("covers")
		}
		for _, c := range l.docker {
			if c[0] != "docker" || c[1] != "logs" && c[1] != "inspect" {
				t.Errorf("ran %q", c)
			}
		}
	})
}

// With a real server: the keys are the dummy ones, a redirect is not followed, and an address that is not local is not asked.
func TestOnlyTheLocalAWSIsAsked(t *testing.T) {
	l := newLocal()
	l.events["writer"] = []event{{"1", time.Now().UnixMilli(), "hello"}}
	srv := httptest.NewServer(l)
	defer srv.Close()
	w := New(Config{Doc: design(), Endpoint: srv.URL, Region: "eu-west-1", Runner: l})
	defer w.Close()
	w.Started(running())
	if got, err := w.LogSince(t.Context(), "fn", time.Now().Add(-time.Minute)); err != nil || !slices.Equal(got, []string{"hello"}) {
		t.Errorf("%q, %v", got, err)
	}
	if a := l.headed.Get("Authorization"); !strings.Contains(a, "Credential="+locallab.DummyAccessKey+"/20000101/eu-west-1/logs/aws4_request") {
		t.Errorf("signed %q", a)
	}
	var out struct{}
	if err := w.ask(t.Context(), "logs", "Nothing", nil, &out); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("a refusal: %v", err)
	}
	away := httptest.NewServer(http.RedirectHandler(srv.URL, http.StatusTemporaryRedirect))
	defer away.Close()
	for _, endpoint := range []string{away.URL, "https://logs.eu-west-1.amazonaws.com:443", ""} {
		n := len(l.asked)
		w := New(Config{Doc: design(), Endpoint: endpoint, Runner: l})
		w.Started(running())
		if _, err := w.LogSince(t.Context(), "fn", time.Now()); err == nil || len(l.asked) != n {
			t.Errorf("%q: %v", endpoint, err)
		}
		w.Close()
	}
}
