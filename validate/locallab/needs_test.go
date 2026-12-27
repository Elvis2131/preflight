package locallab

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/validate"
)

// toolRunner answers each command by its name and records what was asked.
type toolRunner struct {
	mu    sync.Mutex
	calls []string
	do    map[string]func(ctx context.Context) error
}

func (r *toolRunner) Run(ctx context.Context, _ string, _ []string, _ io.Writer, name string, args ...string) error {
	r.mu.Lock()
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	r.mu.Unlock()
	if do := r.do[name]; do != nil {
		return do(ctx)
	}
	return nil
}

func (r *toolRunner) asked() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

func says(stderr string) func(context.Context) error {
	return func(context.Context) error {
		return &CommandError{Name: "x", Err: errors.New("exit status 1"), Stderr: stderr}
	}
}

func absent(context.Context) error {
	return &CommandError{Name: "x", Err: &exec.Error{Name: "x", Err: exec.ErrNotFound}}
}

func codesOf(n NeedsResult) []string {
	out := []string{}
	for _, x := range n.Needs {
		out = append(out, x.Code)
	}
	return out
}

func TestCheckNeeds_TellsTheStatesOfDockerApart(t *testing.T) {
	for name, tc := range map[string]struct {
		docker func(context.Context) error
		want   []string
	}{
		"running":       {nil, []string{}},
		"not installed": {absent, []string{CodeDockerMissing}},
		"stopped, Docker 29": {says("failed to connect to the docker API at unix:///Users/me/.docker/run/docker.sock; check if the path is correct and if the daemon is running: dial unix /Users/me/.docker/run/docker.sock: connect: no such file or directory\n"),
			[]string{CodeDockerStopped}},
		"stopped, older": {says("Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?\n"), []string{CodeDockerStopped}},
		"no permission": {says("permission denied while trying to connect to the Docker daemon socket at unix:///var/run/docker.sock: Get \"http://%2Fvar%2Frun%2Fdocker.sock/v1.24/version\": dial unix /var/run/docker.sock: connect: permission denied\n"),
			[]string{CodeDockerRefused}},
		"too new for the server":      {says("Error response from daemon: client version 1.54 is too new. Maximum supported API version is 1.43\n"), []string{CodeDockerRefused}},
		"an error nobody knows":       {says("Error response from daemon: something else\n"), []string{CodeDockerUnclear}},
		"a context that is not there": {says("Failed to initialize: unable to resolve docker endpoint: context \"nope\": context not found\n"), []string{CodeDockerUnclear}},
		"no answer":                   {func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }, []string{CodeDockerNoAnswer}},
	} {
		t.Run(name, func(t *testing.T) {
			r := &toolRunner{do: map[string]func(context.Context) error{"docker": tc.docker}}
			got := CheckNeeds(context.Background(), r, nil, "", NeedsRequest{})
			if !reflect.DeepEqual(codesOf(got), tc.want) {
				t.Errorf("needs = %v, want %v", codesOf(got), tc.want)
			}
			if got.OS == "" || got.Needs == nil {
				t.Errorf("result = %+v; want the system, and a list also when nothing is missing", got)
			}
			for _, c := range r.asked() {
				if c != "docker version --format {{.Server.Version}}" && c != "tofu version" {
					t.Errorf("the check ran %q; it may only ask for versions", c)
				}
			}
		})
	}
}

func TestCheckNeeds_ReportsEverythingThatIsMissingAtOnce(t *testing.T) {
	r := &toolRunner{do: map[string]func(context.Context) error{"docker": says("Cannot connect to the Docker daemon"), "tofu": absent}}
	got := CheckNeeds(context.Background(), r, nil, "", NeedsRequest{})
	if want := []string{CodeDockerStopped, CodeTofuMissing}; !reflect.DeepEqual(codesOf(got), want) {
		t.Errorf("needs = %v, want %v", codesOf(got), want)
	}
	if got.Needs[0].Output != "Cannot connect to the Docker daemon" {
		t.Errorf("output = %q; want docker's own words", got.Needs[0].Output)
	}
	r = &toolRunner{do: map[string]func(context.Context) error{"tofu": says("dyld: bad CPU type in executable")}}
	if got := CheckNeeds(context.Background(), r, nil, "", NeedsRequest{}); !reflect.DeepEqual(codesOf(got), []string{CodeTofuBroken}) {
		t.Errorf("needs = %v; a tofu that does not run is not a tofu that is not there", codesOf(got))
	}
}

// With a Floci server of the person's own, only a linked app needs Docker (ADR-007 amendment, PC-181).
func TestCheckNeeds_OwnFlociServer_DockerOnlyForApps(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	stopped := map[string]func(context.Context) error{"docker": says("Cannot connect to the Docker daemon")}

	r := &toolRunner{do: stopped}
	if got := CheckNeeds(context.Background(), r, nil, "", NeedsRequest{ExternalEndpoint: srv.URL}); len(got.Needs) != 0 {
		t.Errorf("without an app: %+v; Docker is not needed then", got.Needs)
	}
	for _, c := range r.asked() {
		if strings.HasPrefix(c, "docker") {
			t.Errorf("docker was asked (%s) for a build that does not use it", c)
		}
	}
	got := CheckNeeds(context.Background(), &toolRunner{do: stopped}, nil, "", NeedsRequest{ExternalEndpoint: srv.URL, Apps: true})
	if len(got.Needs) != 1 || got.Needs[0].Code != CodeDockerStopped || !got.Needs[0].ForApps {
		t.Errorf("with an app: %+v; want docker, for the apps", got.Needs)
	}
	gone := srv.URL
	srv.Close()
	got = CheckNeeds(context.Background(), &toolRunner{}, nil, "", NeedsRequest{ExternalEndpoint: gone})
	if !reflect.DeepEqual(codesOf(got), []string{CodeServerSilent}) || !strings.Contains(got.Needs[0].Output, "connection refused") {
		t.Errorf("an address where nothing listens: %+v", got.Needs)
	}
}

// Whether a container reaches 127.0.0.1 of this computer depends on whose Docker it is. What does not answer is not taken
// for Docker Engine.
func TestEngineOnLinux(t *testing.T) {
	for _, c := range []struct {
		goos, system string
		want         bool
	}{{"linux", "Ubuntu 24.04.3 LTS", true}, {"linux", "Docker Desktop", false}, {"linux", "", false}, {"darwin", "Ubuntu 24.04.3 LTS", false}, {"windows", "Ubuntu 24.04.3 LTS", false}} {
		if got := EngineOnLinux(context.Background(), systemRunner(c.system), c.goos); got != c.want {
			t.Errorf("%s with %q = %v, want %v", c.goos, c.system, got, c.want)
		}
	}
	stopped := &toolRunner{do: map[string]func(context.Context) error{"docker": says("Cannot connect to the Docker daemon")}}
	if EngineOnLinux(context.Background(), stopped, "linux") {
		t.Error("a Docker that does not answer was taken for Docker Engine")
	}
	// The answer to P1 has it, for a server on this computer and an app that needs it.
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	for apps, want := range map[bool]bool{true: runtime.GOOS == "linux", false: false} {
		if got := CheckNeeds(context.Background(), systemRunner("Ubuntu 24.04.3 LTS"), nil, "", NeedsRequest{ExternalEndpoint: srv.URL, Apps: apps}); got.EngineOnLinux != want {
			t.Errorf("apps %v: engineOnLinux = %v, want %v", apps, got.EngineOnLinux, want)
		}
	}
}

// systemRunner is a Docker that runs on this system.
type systemRunner string

func (s systemRunner) Run(_ context.Context, _ string, _ []string, out io.Writer, name string, args ...string) error {
	if name == "docker" && args[0] == "info" {
		_, err := io.WriteString(out, string(s)+"\n")
		return err
	}
	return nil
}

// Real processes that hang, with a child that keeps the output open: the answer still comes in time.
func TestCheckNeeds_IsNeverSlow(t *testing.T) {
	dir := t.TempDir()
	for _, tool := range []string{"docker", "tofu"} {
		if err := os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/sh\n/bin/sleep 5 &\n/bin/sleep 5\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	began := time.Now()
	got := CheckNeeds(context.Background(), nil, nil, "", NeedsRequest{})
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("the check took %s; it may take 2 seconds", took)
	}
	if want := []string{CodeDockerNoAnswer}; !reflect.DeepEqual(codesOf(got), want) {
		t.Errorf("needs = %v, want %v: a slow tofu is left to the build", codesOf(got), want)
	}
}

func TestCheckNeeds_AnEmptyPath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	got := CheckNeeds(context.Background(), nil, nil, "", NeedsRequest{})
	if want := []string{CodeDockerMissing, CodeTofuMissing}; !reflect.DeepEqual(codesOf(got), want) {
		t.Errorf("needs = %v, want %v", codesOf(got), want)
	}
}

// startRunner fails `docker run` with what docker wrote.
type startRunner struct {
	fakeRunner
	stderr string
}

func (r *startRunner) Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	if name == "docker" && args[0] == "run" {
		return &CommandError{Name: "docker", Err: errors.New("exit status 125"), Stderr: r.stderr}
	}
	return r.fakeRunner.Run(ctx, dir, env, out, name, args...)
}

func TestLab_AFlociThatDoesNotStart_SaysWhy(t *testing.T) {
	for _, tc := range []struct{ stderr, want string }{
		{"docker: Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?", CodeDockerStopped},
		{"docker: permission denied while trying to connect to the Docker daemon socket", CodeDockerRefused},
		{"Unable to find image 'floci/floci:2.2.0' locally\ndocker: Error response from daemon: Get \"https://registry-1.docker.io/v2/\": dial tcp: lookup registry-1.docker.io: no such host", CodeImageDownload},
		{"Unable to find image 'floci/floci:2.2.0' locally\ndocker: failed to register layer: write /x: no space left on device", CodeDockerDiskFull},
		{"docker: Error response from daemon: Conflict. The container name \"/preflight-locallab-run-1\" is already in use", CodeFlociUnavailable},
	} {
		r := &startRunner{stderr: tc.stderr}
		var events []Event
		l := NewLab("run-1", func(e Event) { events = append(events, e) })
		l.Runner = r
		if _, err := l.Up(context.Background(), testBundle(s3Bundle)); err == nil {
			t.Fatal("Up succeeded without Floci")
		}
		last := events[len(events)-1]
		if last.Error == nil || last.Error.Code != tc.want || last.Error.Output != tc.stderr {
			t.Errorf("%.60q: error = %+v; want code %s and docker's own text as the output", tc.stderr, last.Error, tc.want)
		}
		if tc.want == CodeFlociUnavailable && last.Error.Kind != KindManaged {
			t.Errorf("kind = %q; want it said that this was Preflight's own container", last.Error.Kind)
		}
	}
}

// Every input without a value is on the event, with the node it belongs to, also when it is an input of
// a resource the generator wrote next to the node's own.
func TestLab_MissingInputs_AreAllListedWithTheirNodes(t *testing.T) {
	bundle := testBundle(`variable "aws_security_group_web_vpc_id" { type = string }
variable "aws_security_group_rule_web_ingress_0_source_security_group_id" { type = string }
variable "aws_route_table_out_route_0_nat_gateway_id" { type = string }
variable "aws_eks_cluster_who_knows" { type = string }
`)
	bundle.Addresses = map[string]string{"sg": "aws_security_group.web", "rt": "aws_route_table.out"}
	l, events := newTestLab(t, &fakeRunner{}, fakeFloci(t, validate.FlociVersion(), FlociAccount))
	if _, err := l.Up(context.Background(), bundle); err == nil {
		t.Fatal("Up succeeded with missing inputs")
	}
	last := (*events)[len(*events)-1]
	want := []MissingInput{
		{Variable: "aws_eks_cluster_who_knows"},
		{Variable: "aws_route_table_out_route_0_nat_gateway_id", Address: "aws_route_table.out", NodeID: "rt", Argument: "route_0_nat_gateway_id"},
		{Variable: "aws_security_group_rule_web_ingress_0_source_security_group_id", Address: "aws_security_group.web", NodeID: "sg", Argument: "ingress_0_source_security_group_id"},
		{Variable: "aws_security_group_web_vpc_id", Address: "aws_security_group.web", NodeID: "sg", Argument: "vpc_id"},
	}
	if last.Error == nil || last.Error.Code != CodeInputsMissing || !reflect.DeepEqual(last.Missing, want) {
		t.Errorf("event = %+v\nmissing = %+v\nwant %+v", last.Error, last.Missing, want)
	}
	if last.Error.Output != "" {
		t.Errorf("output = %q; no tool said anything", last.Error.Output)
	}
}

func TestLab_AGuardRefusalNamesItsLayer(t *testing.T) {
	l, events := newTestLab(t, &fakeRunner{}, fakeFloci(t, "0.0.1", FlociAccount))
	if _, err := l.Up(context.Background(), testBundle(s3Bundle)); err == nil {
		t.Fatal("Up succeeded on another version")
	}
	if last := (*events)[len(*events)-1]; last.Error == nil || last.Error.Code != CodeGuardRefused || last.Error.Kind != "identity" {
		t.Errorf("error = %+v", last.Error)
	}
}
