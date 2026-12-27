package traffic

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"preflight/applyerr"
	"preflight/validate/appbuild"
)

// What code writes, and whether programs run. Every text is scrubbed before anything else is done with it.

const (
	answerLines = 200 // of a log, for whoever asks for it
	lineLimit   = 500
	dockerLines = "1000"  // of one log at one look
	dockerBytes = 4 << 20 // of what Docker writes at one look
)

var colour = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// readLog reads a log of which each line begins with its time, as docker logs --timestamps writes it. A line without one belongs to the
// line before it.
func readLog(raw string) []line {
	raw = colour.ReplaceAllString(applyerr.NewScrubber(nil).Scrub(strings.ToValidUTF8(raw, "?")), "")
	var out []line
	for row := range strings.SplitSeq(raw, "\n") {
		first, text, _ := strings.Cut(row, " ")
		at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(first))
		if err != nil {
			if len(out) == 0 {
				continue
			}
			at, text = out[len(out)-1].at, row
		}
		for part := range strings.SplitSeq(text, "\r") {
			if part = strings.TrimRight(part, " \t"); part == "" {
				continue
			}
			if r := []rune(part); len(r) > lineLimit {
				part = string(r[:lineLimit])
			}
			out = append(out, line{at, part})
		}
	}
	slices.SortStableFunc(out, func(a, b line) int { return a.at.Compare(b.at) })
	return out
}

// runDocker runs one docker command and gives what it wrote, no more than dockerBytes of it.
func (w *Watch) runDocker(ctx context.Context, args ...string) (string, error) {
	if w.cfg.Runner == nil {
		return "", errors.New("Docker cannot be asked here")
	}
	ctx, cancel := context.WithTimeout(ctx, askFor)
	defer cancel()
	out := beginning{left: dockerBytes}
	err := w.cfg.Runner.Run(ctx, "", appbuild.DockerEnv(), &out, "docker", args...)
	return out.String(), err
}

// beginning keeps the beginning of what is written to it.
type beginning struct {
	bytes.Buffer
	left int
}

func (b *beginning) Write(p []byte) (int, error) {
	n := min(len(p), b.left)
	b.left -= n
	b.Buffer.Write(p[:n])
	return len(p), nil
}

// containerLog is what a container wrote from then on.
func (w *Watch) containerLog(ctx context.Context, container string, from time.Time) ([]line, error) {
	out, err := w.runDocker(ctx, "logs", "--timestamps", "--since", from.UTC().Format(time.RFC3339Nano), "--tail", dockerLines, container)
	if err != nil {
		return nil, fmt.Errorf("the log of the app could not be read: %s", clip(applyerr.NewScrubber(nil).Scrub(cmp.Or(strings.TrimSpace(out), err.Error()))))
	}
	return slices.DeleteFunc(readLog(out), func(l line) bool { return l.at.Before(from) }), nil
}

// lookAtPrograms asks Docker, in one command, which of the containers have ended.
func (w *Watch) lookAtPrograms(ctx context.Context, containers []string) {
	w.programs.Lock()
	defer w.programs.Unlock()
	out, _ := w.runDocker(ctx, append([]string{"inspect", "--type", "container", "--format", "{{.Name}} {{.State.Status}} {{.State.ExitCode}} {{.State.FinishedAt}}"}, containers...)...)
	// Docker answers for those that are there also when another one is not.
	stops := map[string]*Stop{}
	for row := range strings.SplitSeq(out, "\n") {
		f := strings.Fields(row)
		if len(f) != 4 || !slices.Contains(containers, strings.TrimPrefix(f[0], "/")) {
			continue
		}
		var stop *Stop
		if f[1] == "exited" || f[1] == "dead" {
			stop = &Stop{}
			stop.ExitCode, _ = strconv.Atoi(f[2])
			stop.At, _ = time.Parse(time.RFC3339Nano, f[3])
		}
		stops[strings.TrimPrefix(f[0], "/")] = stop
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for node, container := range w.run.Containers {
		if stop, ok := stops[container]; ok {
			w.part(node).stop = stop
		}
	}
}
