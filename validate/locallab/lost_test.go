package locallab

import (
	"context"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"preflight/validate"
)

// stoppableFloci is a fakeFloci that can be ended, as a container ends when Docker is closed.
func stoppableFloci(t *testing.T) (port int, stop func()) {
	t.Helper()
	behind := "http://127.0.0.1:" + strconv.Itoa(fakeFloci(t, validate.FlociVersion(), FlociAccount))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { //nolint:gosec // a test
		req, _ := http.NewRequest(r.Method, behind+r.URL.String(), r.Body)
		req.Header = r.Header
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})}
	go srv.Serve(ln) //nolint:errcheck // it ends with Close
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().(*net.TCPAddr).Port, func() { srv.Close() }
}

// Docker was closed: nobody goes on to say that the environment is there. What is left of it goes before the next build,
// without a word on the stream, and that build is its own.
func TestManager_AnEnvironmentThatIsGoneIsSaid_AndItsRemainsGoWithTheNextBuild(t *testing.T) {
	h := newMgr(t)
	h.m.LookEvery = 20 * time.Millisecond
	port, stop := stoppableFloci(t)
	plain := h.m.NewLab
	builds := 0
	h.m.NewLab = func(runID string, emit func(Event)) *Lab {
		l := plain(runID, emit)
		if builds++; builds == 1 {
			l.Port = port
		}
		return l
	}
	h.m.Submit(h.design())
	h.waitFor(PhaseReady, 1)
	time.Sleep(100 * time.Millisecond)
	if h.has(PhaseLost, 1) || h.m.Current() == nil {
		t.Fatal("an environment that answers was called lost")
	}
	stop()
	h.waitFor(PhaseLost, 1)
	if h.m.Current() != nil {
		t.Error("there is still a current environment")
	}
	h.m.Submit(h.design())
	h.waitFor(PhaseReady, 2)
	if got, want := h.r.removed(), []string{ContainerName("run-1")}; !slices.Equal(got, want) {
		t.Errorf("removed %v, want %v", got, want)
	}
	if n := h.r.count("tofu", "destroy"); n != 0 {
		t.Errorf("tofu destroy ran %d times on a Floci that is gone", n)
	}
	if h.has(PhaseTearingDown, 1) {
		t.Error("the stream tells of the removal of an environment that was already gone")
	}
}

// A runner that was killed left a container with the name this build wants.
func TestLab_AContainerOfAnEarlierRunnerIsReplaced(t *testing.T) {
	r := &nameTaken{}
	l, _ := newTestLab(t, &r.fakeRunner, fakeFloci(t, validate.FlociVersion(), FlociAccount))
	l.Runner = r
	if _, err := l.Up(context.Background(), testBundle(s3Bundle)); err != nil {
		t.Fatal(err)
	}
	if want := []string{"run", "rm", "run"}; !slices.Equal(r.docker, want) {
		t.Errorf("docker %v, want %v", r.docker, want)
	}
}

type nameTaken struct {
	fakeRunner
	docker []string
}

func (r *nameTaken) Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	if name == "docker" {
		r.docker = append(r.docker, args[0])
		if len(r.docker) == 1 {
			return &CommandError{Name: "docker", Err: context.Canceled, Stderr: strings.TrimSpace(`
docker: Error response from daemon: Conflict. The container name "/preflight-locallab-run-1" is already in use by container "0f3a". You have to remove (or rename) that container to be able to reuse that name.`)}
		}
	}
	return r.fakeRunner.Run(ctx, dir, env, out, name, args...)
}
