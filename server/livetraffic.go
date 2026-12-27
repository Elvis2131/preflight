package server

// What a running local environment shows of its own traffic, passed on to the canvas. The runner (P3) sees and judges it
// (validate/traffic). P1 may not import that package and has no use for what is in a frame: each one goes on as it came.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// noTraffic is the frame for "there is no environment to look at": the reader forgets what it had.
var noTraffic = json.RawMessage(`{"seq":0,"reset":true,"ready":false}`)

// trafficRetry is how long P1 waits before it asks again for an environment that is not there.
var trafficRetry = 2 * time.Second

// trafficFeed mirrors traffic.Feed, with its frames unread.
type trafficFeed struct {
	Frames []json.RawMessage `json:"frames"`
	Next   int64             `json:"next"`
	Gone   bool              `json:"gone"`
}

// askTraffic asks the runner once for the frames after `after`. It waits up to 20 s for the first one, which is well within
// runnerQuick. ok is false when there is no answer that can be read.
func (s *Store) askTraffic(ctx context.Context, sessionID string, after int64) (feed trafficFeed, ok bool) {
	resp, err := s.runnerReq(ctx, http.MethodGet, fmt.Sprintf("/v1/local/sessions/%s/traffic?after=%d&waitMs=20000", url.PathEscape(sessionID), after), nil)
	if err != nil {
		return feed, false
	}
	defer resp.Body.Close()
	ok = resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&feed) == nil
	return feed, ok
}

// followTraffic gives every frame of the session to send, until ctx ends or send says stop. An environment that goes away is
// told once, and one that comes back shows up by itself, from its first frame.
func (s *Store) followTraffic(ctx context.Context, sessionID string, send func(json.RawMessage) bool) {
	after, told := int64(0), false
	for ctx.Err() == nil {
		asked, pause := time.Now(), time.Duration(0)
		feed, ok := s.askTraffic(ctx, sessionID, after)
		if ctx.Err() != nil {
			return
		}
		for _, f := range feed.Frames {
			if !send(f) {
				return
			}
			told = false
		}
		switch {
		case !ok || feed.Gone:
			if !told && !send(noTraffic) {
				return
			}
			if s.runner == nil {
				return // there will be none
			}
			after, told, pause = 0, true, trafficRetry
		default:
			after = feed.Next
			if len(feed.Frames) == 0 && time.Since(asked) < time.Second {
				pause = time.Second // a runner that does not wait for news is not asked without a break
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
}

// StreamTrafficHandler serves GET /sessions/{id}/local/traffic: Server-Sent Events, one "frame" for each frame of the runner.
func StreamTrafficHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			writeError(w, newAPIError(http.StatusInternalServerError, "streaming_unsupported", "streaming unsupported"))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		flusher.Flush() // the first frame can be a while

		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		frames := make(chan json.RawMessage)
		go store.followTraffic(ctx, r.PathValue("id"), func(f json.RawMessage) bool {
			select {
			case frames <- f:
				return true
			case <-ctx.Done():
				return false
			}
		})
		heartbeat := time.NewTicker(15 * time.Second)
		defer heartbeat.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case f := <-frames:
				var line bytes.Buffer
				if json.Compact(&line, f) != nil { // an event is one line
					continue
				}
				fmt.Fprintf(w, "event: frame\ndata: %s\n\n", line.Bytes())
			case <-heartbeat.C:
				fmt.Fprint(w, ": heartbeat\n\n")
			}
			flusher.Flush()
		}
	}
}

func streamTrafficAPI() map[string]any {
	return map[string]any{"get": map[string]any{
		"summary": "Follow what a running local environment shows of its own traffic",
		"description": "Server-Sent Events. Each event is named frame and carries one frame as JSON, as the runner made it: seq, at, reset, ready, moves (what went over an arrow since the frame before), " +
			"arrows and parts (the new state of those that changed), test (the newest test, step by step, with the part that is the cause when it stopped) and unseen (the parts whose calls cannot be seen, with the reason). " +
			"A frame with reset stands alone: forget what was there before. When there is no environment, or no runner that answers, one frame says so, with reset true and ready false, and a new environment shows up by itself. " +
			"Everything in it was observed in an emulator and is functional: the milliseconds are of this computer. A comment comes every 15 seconds when nothing else does.",
		"parameters": []any{sessionParameter()},
		"responses":  map[string]any{"200": map[string]any{"description": "The stream, open until the reader goes", "content": map[string]any{"text/event-stream": map[string]any{"schema": map[string]any{"type": "string"}}}}},
	}}
}

func sessionParameter() map[string]any {
	return map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}, "description": "Session ID."}
}
