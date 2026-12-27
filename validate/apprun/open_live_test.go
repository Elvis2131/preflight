package apprun_test

// Live: with the real Docker and a tiny image of its own. An app whose image EXPOSEs a port is opened from this computer at
// the address its event gives, and it reaches a server on this computer that the person named as 127.0.0.1. No Floci is
// needed for either. Opt-in like the other live tests.

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"preflight/validate/apprun"
)

const pageSource = `package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
)

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		resp, err := http.Get(os.Getenv("AWS_ENDPOINT_URL") + "/hello")
		if err != nil {
			fmt.Fprint(w, "the app did not reach the server: ", err)
			return
		}
		b, _ := io.ReadAll(resp.Body)
		fmt.Fprintf(w, "the app got: %s", b)
	})
	go http.ListenAndServe(":9090", nil)
	http.ListenAndServe(":8080", nil)
}
`

func TestLive_AnAppIsOpenedAndReachesAServerOnThisComputer(t *testing.T) {
	if os.Getenv("PREFLIGHT_LOCALLAB_LIVE") == "" {
		t.Skip("PREFLIGHT_LOCALLAB_LIVE not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	id := "open-live-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	image := "preflight-" + id + ":test"

	work := t.TempDir()
	for name, text := range map[string]string{"main.go": pageSource, "Dockerfile": "FROM scratch\nCOPY app /app\nEXPOSE 9090 8080 5353/udp\nENTRYPOINT [\"/app\"]\n"} {
		if err := os.WriteFile(filepath.Join(work, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	build := exec.CommandContext(ctx, "go", "build", "-o", "app", "main.go")
	build.Dir, build.Env = work, append(os.Environ(), "GOOS=linux", "GOARCH="+runtime.GOARCH, "CGO_ENABLED=0", "GO111MODULE=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the test app: %v\n%s", err, out)
	}
	if out, err := exec.CommandContext(ctx, "docker", "build", "-q", "-t", image, work).CombinedOutput(); err != nil {
		t.Fatalf("docker build: %v\n%s", err, out)
	}
	t.Cleanup(func() { exec.Command("docker", "rmi", "-f", image).Run() })

	// The server of the person. Where a container does not reach 127.0.0.1 of this computer it has to listen on Docker's
	// bridge too, as the warning says (awsprovider.FlociContainerWarning).
	listen := "127.0.0.1:0"
	if runtime.GOOS == "linux" {
		listen = "0.0.0.0:0"
	}
	l, err := net.Listen("tcp", listen)
	if err != nil {
		t.Fatal(err)
	}
	srv := &httptest.Server{Listener: l, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, "%s for %s", r.URL.Path, r.Host) })}}
	srv.Start()
	defer srv.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())

	var ports []apprun.Port
	rt := &apprun.Runtime{RunID: id, ExternalEndpoint: "http://127.0.0.1:" + port, Emit: func(e apprun.Event) {
		if e.Phase == apprun.PhaseRunning {
			ports = e.Ports
		}
	}}
	t.Cleanup(func() { rt.Stop(context.Background()) })
	started, err := rt.Start(ctx, "", []apprun.App{{NodeID: "web", Label: "Web", Image: image, Env: []string{"AWS_ENDPOINT_URL=http://host.docker.internal:" + port}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(ports) != 2 || ports[0].Port != 8080 || ports[1].Port != 9090 {
		t.Fatalf("ports = %+v; want 8080 to open and 9090 with it", ports)
	}
	for _, p := range ports {
		if u, err := url.Parse(p.URL); err != nil || u.Hostname() != "127.0.0.1" {
			t.Fatalf("%q is no address on this computer", p.URL)
		}
		var said string
		for i := 0; i < 50 && !strings.HasPrefix(said, "the app"); i++ {
			if resp, err := http.Get(p.URL); err == nil {
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				said = string(b)
			} else {
				time.Sleep(100 * time.Millisecond)
			}
		}
		t.Logf("port %d at %s: %s", p.Port, p.URL, said)
		if want := "the app got: /hello for host.docker.internal:" + port; said != want {
			t.Errorf("port %d answers %q, want %q", p.Port, said, want)
		}
	}
	// Docker itself says that nothing listens on another address than 127.0.0.1.
	out, err := exec.Command("docker", "inspect", "--format", "{{range $p, $at := .HostConfig.PortBindings}}{{range $at}}{{.HostIp}} {{end}}{{end}}", started[0].Container).Output()
	if err != nil || strings.TrimSpace(string(out)) != "127.0.0.1 127.0.0.1" {
		t.Errorf("published on %q (%v)", out, err)
	}
	if err := rt.Stop(ctx); err != nil {
		t.Error(err)
	}
	if resp, err := http.Get(ports[0].URL); err == nil {
		resp.Body.Close()
		t.Error("the address still answers after Stop")
	}
}
