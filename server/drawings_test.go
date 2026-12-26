package server

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"preflight/core"
)

func drawingOf(name string) *core.IR {
	return &core.IR{Nodes: []core.Node{{ID: name, Type: core.NodeTypeCompute}}}
}

// A big design takes seconds to lay out. A list of versions, a report and a second tab must not each do it again.
func TestDrawings_OneDesignIsDrawnOnce(t *testing.T) {
	var drawn atomic.Int32
	d := newDrawings(func(dot string) (string, error) {
		drawn.Add(1)
		time.Sleep(20 * time.Millisecond)
		return "<svg>" + dot + "</svg>", nil
	})
	var all sync.WaitGroup
	for range 20 {
		all.Go(func() {
			if got := d.of(drawingOf("a")); !strings.Contains(got, "a") {
				t.Errorf("%q", got)
			}
		})
	}
	all.Wait()
	if n := drawn.Load(); n != 1 {
		t.Errorf("drawn %d times", n)
	}
	if d.of(drawingOf("b")) == d.of(drawingOf("a")) || drawn.Load() != 2 {
		t.Error("another design got the same picture")
	}
}

// A drawing that ran out of time may work later, when the machine is less busy.
func TestDrawings_AFailureIsTriedAgainLater(t *testing.T) {
	var drawn int
	d := newDrawings(func(string) (string, error) {
		if drawn++; drawn == 1 {
			return "", errors.New("too big to draw")
		}
		return "<svg/>", nil
	})
	for range 2 {
		if got := d.of(drawingOf("a")); got != "graph rendering failed: too big to draw" {
			t.Errorf("%q", got)
		}
	}
	for _, p := range d.made {
		p.failed = p.failed.Add(-2 * retryDrawing)
	}
	if got := d.of(drawingOf("a")); got != "<svg/>" || drawn != 2 {
		t.Errorf("%q after %d drawings", got, drawn)
	}
}

func TestDrawings_KeepsNoMoreThanItsLimit(t *testing.T) {
	big := strings.Repeat("x", drawingsLimit/4)
	d := newDrawings(func(string) (string, error) { return big, nil })
	for _, name := range strings.Split("abcdefgh", "") {
		d.of(drawingOf(name))
	}
	if len(d.made) > 4 || d.size > drawingsLimit {
		t.Errorf("%d pictures, %d bytes", len(d.made), d.size)
	}
}
