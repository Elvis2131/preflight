package traffic

import (
	"context"
	"slices"
	"time"
)

// Starts tells apart the starts of a function by the stream that each container writes to (event).
func (w *Watch) Starts(ctx context.Context, node string, t time.Time) ([]string, error) {
	w.mu.Lock()
	function := w.run.Functions[node]
	w.mu.Unlock()
	if function == "" {
		return nil, nil
	}
	events, err := w.events(ctx, function, t)
	if err != nil {
		return nil, err
	}
	var streams []string
	of := map[string][]event{}
	for _, e := range events {
		if !slices.Contains(streams, e.Stream) {
			streams = append(streams, e.Stream)
		}
		of[e.Stream] = append(of[e.Stream], e)
	}
	var out []string
	for _, s := range streams {
		if lines := eventLines(of[s]); len(lines) > 0 {
			out = append(out, lines[len(lines)-1].text)
		}
	}
	return out, nil
}
