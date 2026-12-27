package locallab

import (
	"bytes"
	"context"
	"io"
	"regexp"
	"strings"
	"time"
)

// clearEarlier removes what an earlier runner left on this computer for the same design: it was killed, and had no time to
// do it. The next runner counts its builds from 1 again, so those names are also the ones it wants. It returns false when
// Docker did not say what is there.
func (l *Lab) clearEarlier(ctx context.Context, run string) bool {
	l.defaults()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	build := regexp.MustCompile("^" + regexp.QuoteMeta(run) + "-[0-9]+$")
	container := regexp.MustCompile("^" + regexp.QuoteMeta(ContainerName(run)) + "-[0-9]+$")
	docker := func(args ...string) ([][2]string, bool) {
		var out bytes.Buffer
		if l.Runner.Run(ctx, "", nil, &out, "docker", args...) != nil {
			return nil, false
		}
		var found [][2]string
		for line := range strings.Lines(out.String()) {
			name, of, _ := strings.Cut(strings.TrimSpace(line), " ")
			found = append(found, [2]string{name, of})
		}
		return found, true
	}
	containers, ok := docker("ps", "-a", "--filter", "name=preflight-", "--format", `{{.Names}} {{.Label "preflight.run"}}`)
	if !ok {
		return false
	}
	for _, c := range containers {
		if build.MatchString(c[1]) || container.MatchString(c[0]) {
			_ = l.Runner.Run(ctx, "", nil, io.Discard, "docker", "rm", "-f", "-v", c[0])
		}
	}
	networks, ok := docker("network", "ls", "--filter", "label=preflight.run", "--format", `{{.Name}} {{.Label "preflight.run"}}`)
	if !ok {
		return false
	}
	for _, n := range networks {
		if build.MatchString(n[1]) {
			_ = l.Runner.Run(ctx, "", nil, io.Discard, "docker", "network", "rm", n[0])
		}
	}
	return true
}
