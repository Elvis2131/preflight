package server_test

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/server"
)

const nothingThere = `{"seq":0,"reset":true,"ready":false}`

// readTraffic opens the stream and gives its frames, one at a time.
func readTraffic(t *testing.T, store *server.Store) (next func() string, stop func()) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /sessions/{id}/local/traffic", server.StreamTrafficHandler(store))
	srv := httptest.NewServer(server.WithCORS(mux))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(func() { cancel(); srv.Close() })
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/sessions/s/local/traffic", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if got := resp.Header.Get("Content-Type"); got != "text/event-stream" || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("content type %q, allowed for %q", got, resp.Header.Get("Access-Control-Allow-Origin"))
	}
	rd := bufio.NewReader(resp.Body)
	return func() string {
		t.Helper()
		event := ""
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				t.Fatalf("the stream ended: %v", err)
			}
			line = strings.TrimSuffix(line, "\n")
			if e, ok := strings.CutPrefix(line, "event: "); ok {
				event = e
			}
			if data, ok := strings.CutPrefix(line, "data: "); ok {
				if event != "frame" {
					t.Errorf("the event is %q, want frame", event)
				}
				return data
			}
		}
	}, cancel
}

// The frames go on as the runner gave them, also with fields that P1 does not know. An environment that goes away is told once,
// and the next one is read from its beginning.
func TestTraffic_FramesGoOnAsTheyCame_AndANewEnvironmentShowsUpByItself(t *testing.T) {
	defer server.SetTrafficRetryForTest(10 * time.Millisecond)()
	answers := []string{
		"{\"frames\": [{\"seq\": 4, \"reset\": true,\n \"ready\": true, \"later\": {\"x\": 1}}, {\"seq\":5,\"moves\":[{\"from\":\"a\",\"to\":\"b\",\"calls\":2}]}], \"next\": 5}",
		`{"frames": [{"seq":6}], "next": 6}`,
		`{"frames": [], "next": 6, "gone": true}`,
		"502",
		`{"frames": [], "gone": true}`,
		`{"frames": [{"seq":1,"reset":true,"ready":true}], "next": 1}`,
	}
	var mu sync.Mutex
	var asked []string
	closed := make(chan struct{})
	runner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n := len(asked)
		asked = append(asked, r.URL.Query().Get("after"))
		mu.Unlock()
		if r.URL.Path != "/v1/local/sessions/s/traffic" || r.URL.Query().Get("waitMs") != "20000" || r.Header.Get("X-Preflight-Runner") != "1" {
			t.Errorf("asked %s with %v", r.URL, r.Header)
		}
		switch {
		case n >= len(answers): // no news: it waits, until the one who asks goes
			<-r.Context().Done()
			close(closed)
		case answers[n] == "502":
			w.WriteHeader(http.StatusBadGateway)
		default:
			_, _ = w.Write([]byte(answers[n]))
		}
	}))
	defer runner.Close()
	store := settingsStore(t)
	store.AttachRunner(runner.URL)
	next, stop := readTraffic(t, store)
	for _, want := range []string{
		`{"seq":4,"reset":true,"ready":true,"later":{"x":1}}`,
		`{"seq":5,"moves":[{"from":"a","to":"b","calls":2}]}`,
		`{"seq":6}`,
		nothingThere,
		`{"seq":1,"reset":true,"ready":true}`,
	} {
		if got := next(); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
	waitFor(t, "the next question", func() bool { mu.Lock(); defer mu.Unlock(); return len(asked) == len(answers)+1 })
	if want := []string{"0", "5", "6", "0", "0", "0", "1"}; !slices.Equal(asked, want) {
		t.Errorf("asked after %v, want %v", asked, want)
	}
	stop()
	select {
	case <-closed: // the reader has gone, so nobody asks any more
	case <-time.After(5 * time.Second):
		t.Error("the question to the runner outlived its reader")
	}
}

func TestTraffic_WithoutARunnerThereIsOneFrame(t *testing.T) {
	next, _ := readTraffic(t, settingsStore(t))
	if got := next(); got != nothingThere {
		t.Errorf("got %s", got)
	}
}
