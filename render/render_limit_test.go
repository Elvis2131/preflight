package render

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Laying out a very big design can take minutes. The drawing is one part of an answer, so it must not hold up the rest.
func TestSVG_GivesUpOnADrawingThatTakesTooLong(t *testing.T) {
	slow := t.TempDir()
	if err := os.WriteFile(filepath.Join(slow, "dot"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil { //nolint:gosec // it has to be run
		t.Fatal(err)
	}
	t.Setenv("PATH", slow+string(os.PathListSeparator)+os.Getenv("PATH"))
	defer func(d time.Duration) { layoutLimit = d }(layoutLimit)
	layoutLimit = 200 * time.Millisecond

	svg, err := SVG("digraph g { a -> b; }")
	if err == nil || svg != "" || !strings.Contains(err.Error(), "too big to draw") {
		t.Errorf("got %q, %v, want an error that says the design is too big to draw", svg, err)
	}
}
