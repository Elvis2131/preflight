package server

import (
	"crypto/sha256"
	"errors"
	"sync"
	"time"

	"preflight/core"
	"preflight/render"
)

const (
	drawingsLimit = 64 << 20         // bytes of pictures kept
	retryDrawing  = 10 * time.Minute // a drawing that failed may only have been out of time on a busy machine
)

// drawings remembers the pictures made. The same design always gives the same picture and a big one takes seconds, so a
// list of forty versions, or the report after the assessment, does not lay out again what was laid out before.
type drawings struct {
	draw func(dot string) (string, error)

	mu   sync.Mutex
	made map[[sha256.Size]byte]*drawing
	size int
}

type drawing struct {
	done   chan struct{}
	text   string
	failed time.Time // zero when it worked
}

var pictures = newDrawings(render.SVG)

func newDrawings(draw func(string) (string, error)) *drawings {
	return &drawings{draw: draw, made: map[[sha256.Size]byte]*drawing{}}
}

// of is the picture of a design with the ids of its parts, see named.
func (d *drawings) of(ir *core.IR) string { return d.named(ir, nil) }

// named is the picture of a design with the names of its parts (core.NamesOfParts), or a sentence that says why there is
// none. Callers who ask for the same picture at the same time wait for one drawing.
func (d *drawings) named(ir *core.IR, names map[string]string) string {
	dot := core.RenderDrawing(ir, names)
	key := sha256.Sum256([]byte(dot))
	d.mu.Lock()
	p := d.made[key]
	if p != nil && (p.failed.IsZero() || time.Since(p.failed) < retryDrawing) {
		d.mu.Unlock()
		<-p.done
		return p.text
	}
	if p != nil {
		d.size -= len(p.text)
	}
	p = &drawing{done: make(chan struct{})}
	d.made[key] = p
	d.mu.Unlock()

	svg, err := "", errors.New("the drawing stopped half way")
	defer func() { // also when draw panics: others wait for this one
		d.mu.Lock()
		defer d.mu.Unlock()
		p.text = svg
		if err != nil {
			p.text, p.failed = "graph rendering failed: "+err.Error(), time.Now()
		}
		close(p.done)
		d.size += len(p.text)
		d.trim(key)
	}()
	svg, err = d.draw(dot)
	if err != nil {
		return "graph rendering failed: " + err.Error()
	}
	return svg
}

// trim drops finished pictures until the rest fits. Which ones go does not matter: they are made again when asked for.
func (d *drawings) trim(keep [sha256.Size]byte) {
	for k, p := range d.made {
		if d.size <= drawingsLimit {
			return
		}
		select {
		case <-p.done:
			if k != keep {
				d.size -= len(p.text)
				delete(d.made, k)
			}
		default: // still being made
		}
	}
}
