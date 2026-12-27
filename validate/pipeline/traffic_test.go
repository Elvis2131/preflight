package pipeline

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"preflight/core"
	"preflight/validate/locallab"
	"preflight/validate/traffic"
)

func readyWatch() *traffic.Watch {
	w := traffic.New(traffic.Config{Doc: core.CanvasDocument{Edges: []core.CanvasEdge{{From: "api", To: "queue"}}}})
	w.Started(traffic.Running{})
	return w
}

func answerWith(w *traffic.Watch) {
	w.Record(traffic.Call{From: "api", To: "queue", Service: "sqs", Operation: "SendMessage", Items: 1, Status: 200})
}

func TestTrafficFollowsTheEnvironmentOfASession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Service{}
		got := make(chan traffic.Feed)
		ask := func(after int64, wait time.Duration) {
			go func() { got <- s.Traffic(t.Context(), "p", after, wait) }()
			synctest.Wait()
		}
		notReady := func(f traffic.Feed) bool {
			return !f.Gone && len(f.Frames) == 1 && f.Frames[0].Reset && !f.Frames[0].Ready && f.Next == 0
		}
		reset := func(f traffic.Feed) bool {
			return !f.Gone && len(f.Frames) == 1 && f.Frames[0].Reset && f.Frames[0].Ready && f.Next == f.Frames[0].Seq
		}
		began := time.Now()
		at := func(d time.Duration) bool { return time.Since(began) == d }

		if f := s.Traffic(t.Context(), "p", 3, time.Minute); !f.Gone || f.Frames == nil || f.Next != 3 || !at(0) {
			t.Fatalf("no session: %+v", f)
		}
		ss := s.session("p", true)
		ask(0, 10*time.Second)
		if f := <-got; !notReady(f) || !at(10*time.Second) {
			t.Errorf("no environment came: %+v after %v", f, time.Since(began))
		}

		// The first one is ready while somebody waits. One without a watch is none.
		began = time.Now()
		ask(0, 10*time.Second)
		ss.setLive(&LiveEnv{})
		synctest.Wait()
		first := readyWatch()
		ss.setLive(&LiveEnv{Traffic: first})
		f := <-got
		if !reset(f) || !at(0) {
			t.Errorf("the first environment: %+v after %v", f, time.Since(began))
		}
		answerWith(first)
		if f = s.Traffic(t.Context(), "p", f.Next, 10*time.Second); len(f.Frames) != 1 || f.Frames[0].Reset || len(f.Frames[0].Moves) != 1 {
			t.Errorf("a call: %+v", f)
		}
		began = time.Now()
		if g := s.Traffic(t.Context(), "p", f.Next, 5*time.Second); len(g.Frames) != 0 || g.Frames == nil || g.Next != f.Next || g.Gone || !at(5*time.Second) {
			t.Errorf("no news: %+v after %v", g, time.Since(began))
		}

		// Another one takes its place.
		began = time.Now()
		ask(f.Next, 10*time.Second)
		second := readyWatch()
		ss.setLive(&LiveEnv{Traffic: second})
		if g := <-got; !reset(g) || g.Next <= f.Next || !at(0) {
			t.Errorf("a new environment: %+v after %v", g, time.Since(began))
		}
		first.Close()

		// It goes away before the next one is there: who followed it hears so at once, and then waits for the next one.
		ask(second.Feed(t.Context(), 0, 0).Next, 10*time.Second)
		second.Close()
		if g := <-got; !notReady(g) || !at(0) {
			t.Errorf("no environment any more: %+v after %v", g, time.Since(began))
		}
		ask(0, 10*time.Second)
		third := readyWatch()
		defer third.Close()
		ss.setLive(&LiveEnv{Traffic: third})
		g := <-got
		if !reset(g) || !at(0) {
			t.Errorf("the next environment: %+v after %v", g, time.Since(began))
		}

		// The session ends while somebody waits, and before its environment is gone.
		ask(g.Next, 10*time.Second)
		if err := s.Stop(t.Context(), "p"); err != nil {
			t.Fatal(err)
		}
		if g = <-got; !g.Gone || !at(0) {
			t.Errorf("stopped: %+v after %v", g, time.Since(began))
		}
	})
}

func TestTheTrafficRouteAndItsGuard(t *testing.T) {
	s := &Service{}
	w := readyWatch()
	defer w.Close()
	s.session("p", true).setLive(&LiveEnv{Traffic: w})
	answerWith(w)
	get := func(path, header string) (int, []byte) {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if header != "" {
			r.Header.Set(locallab.RunnerHeader, header)
		}
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, r)
		return rec.Code, rec.Body.Bytes()
	}
	for path, want := range map[string]int{"/v1/local/sessions/p/traffic": http.StatusForbidden, "/v1/local/sessions/..%2Fp/traffic": http.StatusForbidden} {
		if code, _ := get(path, ""); code != want {
			t.Errorf("%s without the header: %d", path, code)
		}
	}
	if code, _ := get("/v1/local/sessions/%20p/traffic", "1"); code != http.StatusBadRequest {
		t.Errorf("a bad id: %d", code)
	}
	var f struct {
		Frames []struct {
			Seq    int64
			Reset  bool
			Ready  bool
			Arrows []struct{ From, To, Last string }
		}
		Next int64
		Gone bool
	}
	code, body := get("/v1/local/sessions/p/traffic?after=0&waitMs=-5", "1")
	if err := json.Unmarshal(body, &f); err != nil || code != http.StatusOK || len(f.Frames) != 1 || !f.Frames[0].Reset || !f.Frames[0].Ready ||
		len(f.Frames[0].Arrows) != 1 || f.Frames[0].Arrows[0].Last != "SendMessage" || f.Next != f.Frames[0].Seq {
		t.Errorf("%d %s", code, body)
	}
	if code, body = get("/v1/local/sessions/nope/traffic?waitMs=9000", "1"); code != http.StatusOK || string(body) != `{"frames":[],"next":0,"gone":true}`+"\n" {
		t.Errorf("no session: %d %s", code, body)
	}
}
