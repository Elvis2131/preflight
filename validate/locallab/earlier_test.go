package locallab

import (
	"context"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
)

// leftBehind is a Docker with what a killed runner left there, next to what belongs to others.
type leftBehind struct {
	*mgrRunner
	mu       sync.Mutex
	removed  []string
	networks []string
}

func (r *leftBehind) Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	if name == "docker" {
		switch line := strings.Join(args, " "); {
		case args[0] == "ps":
			io.WriteString(out, "preflight-locallab-run-4 \npreflight-proxy-run-4 run-4\npreflight-app-run-4-api run-4\n"+
				"preflight-locallab-run-4-1 \npreflight-app-run-4-1-api run-4-1\npreflight-locallab-other-1 \npreflight-app-other-1-api other-1\npreflight-notes \n")
		case strings.HasPrefix(line, "network ls"):
			io.WriteString(out, "preflight-net-run-4 run-4\npreflight-net-run-4-1 run-4-1\npreflight-net-other-1 other-1\n")
		case args[0] == "rm" || strings.HasPrefix(line, "network rm"):
			r.mu.Lock()
			defer r.mu.Unlock()
			r.removed = append(r.removed, args[len(args)-1])
		}
	}
	return r.mgrRunner.Run(ctx, dir, env, out, name, args...)
}

// A runner that was killed left containers and a network of this design behind. The first build of the next runner removes them,
// whatever number they have, and nothing of another design. What this runner starts itself stays until it is replaced.
func TestManager_TheFirstBuildRemovesWhatAnEarlierRunnerLeftForThisDesign(t *testing.T) {
	h := newMgr(t)
	docker := &leftBehind{mgrRunner: h.r}
	newLab := h.m.NewLab
	h.m.NewLab = func(runID string, emit func(Event)) *Lab {
		l := newLab(runID, emit)
		l.Runner = docker
		return l
	}
	h.m.Submit(h.design())
	h.waitFor(PhaseReady, 1)
	docker.mu.Lock()
	got := slices.Clone(docker.removed)
	docker.mu.Unlock()
	if want := []string{"preflight-locallab-run-4", "preflight-proxy-run-4", "preflight-app-run-4-api", "preflight-net-run-4"}; !slices.Equal(got, want) {
		t.Errorf("removed %q\nwant %q", got, want)
	}
	h.m.Submit(h.design())
	h.waitFor(PhaseReady, 2)
	if n := h.r.count("docker", "ps"); n != 1 {
		t.Errorf("looked %d times for what an earlier runner left, want once", n)
	}
}
