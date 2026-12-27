package apprun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
)

type call struct {
	args    []string
	envFile string // contents of the --env-file at the moment docker ran, if any
}

type fakeRunner struct {
	mu    sync.Mutex
	calls []call
	fn    func(args []string, out io.Writer) error
}

func (f *fakeRunner) Run(_ context.Context, _ string, _ []string, out io.Writer, name string, args ...string) error {
	c := call{args: append([]string{name}, args...)}
	for i, a := range args {
		if a == "--env-file" && i+1 < len(args) {
			if b, err := os.ReadFile(args[i+1]); err == nil {
				c.envFile = string(b)
			}
		}
	}
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
	if f.fn != nil {
		return f.fn(append([]string{name}, args...), out)
	}
	return nil
}

func (f *fakeRunner) subs() []string {
	var out []string
	for _, c := range f.calls {
		if len(c.args) > 1 {
			s := c.args[1]
			if s == "network" && len(c.args) > 2 {
				s += " " + c.args[2]
			}
			out = append(out, s)
		}
	}
	return out
}

var goodEnv = []string{"AWS_ENDPOINT_URL=http://floci:4566", "AWS_ACCESS_KEY_ID=test", "AWS_SECRET_ACCESS_KEY=test", "AWS_REGION=us-east-1",
	"PREFLIGHT_QUEUE_JOBS_URL=http://floci:4566/000000000000/jobs", "JOBS_QUEUE_URL=http://floci:4566/000000000000/jobs"}

func rt(r Runner) *Runtime {
	var seqs []Event
	_ = seqs
	return &Runtime{RunID: "Run-1", Runner: r}
}

func TestStart_NetworkWithFlociThenEachAppThroughAnEnvFile(t *testing.T) {
	r := &fakeRunner{}
	var events []Event
	run := rt(r)
	run.Emit = func(e Event) { events = append(events, e) }
	started, err := run.Start(context.Background(), "preflight-locallab-x", []App{
		{NodeID: "api", Label: "API", Image: "preflight-app-api:abc", Env: goodEnv},
		{NodeID: "worker", Image: "preflight-app-worker:def", Env: goodEnv[:4]},
	})
	if err != nil || len(started) != 2 {
		t.Fatalf("Start: %v %v", started, err)
	}
	if got := strings.Join(r.subs(), ","); got != "network create,network connect,image,run,image,run" {
		t.Fatalf("docker sequence = %s", got)
	}
	if a := strings.Join(r.calls[1].args, " "); !strings.Contains(a, "--alias floci preflight-net-run-1 preflight-locallab-x") {
		t.Errorf("Floci was not joined to the apps' network under the alias: %s", a)
	}
	runAPI := r.calls[3]
	a := strings.Join(runAPI.args, " ")
	for _, want := range []string{"run -d", "--name preflight-app-run-1-api", "--network preflight-net-run-1", "--security-opt no-new-privileges", "--label preflight.node=api", "preflight-app-api:abc"} {
		if !strings.Contains(a, want) {
			t.Errorf("run args %q lack %q", a, want)
		}
	}
	// Values travel in the env-file only, never as arguments.
	if strings.Contains(a, "http://floci") || strings.Contains(a, "AWS_") || strings.Contains(a, " -e ") {
		t.Errorf("variables appear in docker's arguments, where a process listing shows them: %s", a)
	}
	if !strings.Contains(runAPI.envFile, "PREFLIGHT_QUEUE_JOBS_URL=http://floci:4566/000000000000/jobs") || !strings.Contains(runAPI.envFile, "JOBS_QUEUE_URL=") {
		t.Errorf("the env-file docker read lacks the variables: %q", runAPI.envFile)
	}
	if strings.Contains(r.calls[5].envFile, "PREFLIGHT_QUEUE") {
		t.Error("the worker (no queue variable in its env) was given the api's variables")
	}
	// Nothing mounted or privileged, and nothing published for an image that names no port.
	for _, banned := range []string{" -p ", "--publish", "--add-host", " -v ", "--volume", "--mount", "--privileged", "--cap-add", "--pid", "--net host", "--network host", "--device"} {
		if strings.Contains(" "+a+" ", banned) {
			t.Errorf("run args contain %q: %s", banned, a)
		}
	}
	if events[0].Phase != PhaseStarting || events[len(events)-1].Phase != PhaseRunning {
		t.Errorf("events = %+v", events)
	}
	for i, e := range events {
		if e.Seq != i+1 {
			t.Fatalf("event %d has seq %d", i, e.Seq)
		}
	}
}

func TestStart_TheEnvFileIsGoneOnceDockerHasRead(t *testing.T) {
	dir := t.TempDir()
	r := &fakeRunner{}
	run := rt(r)
	run.MkdirTemp = func(_, _ string) (string, error) { return dir, nil }
	if _, err := run.Start(context.Background(), "floci", []App{{NodeID: "api", Image: "i", Env: goodEnv}}); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("env files left on disk after start: %v", entries)
	}
}

// The guard runs for every app before docker is touched: one bad environment starts nothing.
func TestStart_RefusesUnsafeEnvironmentsBeforeAnyDockerCommand(t *testing.T) {
	cases := map[string][]string{
		"a real access key":      {"AWS_ACCESS_KEY_ID=AKIAREALREALREAL1234"},
		"a real secret key":      {"AWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"},
		"a session token":        {"AWS_SESSION_TOKEN=anything"},
		"a profile":              {"AWS_PROFILE=prod"},
		"a credentials file":     {"AWS_SHARED_CREDENTIALS_FILE=/Users/me/.aws/credentials"},
		"a web identity":         {"AWS_WEB_IDENTITY_TOKEN_FILE=/x", "AWS_ROLE_ARN=arn:aws:iam::1:role/x"},
		"the real AWS endpoint":  {"AWS_ENDPOINT_URL=https://sqs.us-east-1.amazonaws.com"},
		"another local address":  {"AWS_ENDPOINT_URL=http://127.0.0.1:4566"},
		"https to floci":         {"AWS_ENDPOINT_URL=https://floci:4566"},
		"LD_PRELOAD":             {"LD_PRELOAD=/tmp/evil.so"},
		"PATH":                   {"PATH=/tmp"},
		"a secret-looking value": {"DB_URL=postgres://u:supersecretpw@db:5432/x"},
		"a bearer token":         {"AUTH=Bearer abcdefghijklmnopqrstuvwxyz"},
		"a labelled password":    {"CONFIG=password=hunter2"},
		"a newline":              {"A=line1\nB=injected"},
		"a variable set twice":   {"A=1", "A=2"},
		"a bad name":             {"1BAD=x"},
		"no equals sign":         {"JUSTANAME"},
	}
	for name, env := range cases {
		r := &fakeRunner{}
		_, err := rt(r).Start(context.Background(), "floci", []App{{NodeID: "api", Image: "i", Env: env}})
		if err == nil {
			t.Errorf("%s: an unsafe environment was accepted", name)
		}
		if len(r.calls) != 0 {
			t.Errorf("%s: docker ran (%v) before the guard refused", name, r.subs())
		}
	}
	// One bad app among good ones starts none of them.
	r := &fakeRunner{}
	_, err := rt(r).Start(context.Background(), "floci", []App{
		{NodeID: "good", Image: "i", Env: goodEnv},
		{NodeID: "bad", Image: "i", Env: []string{"AWS_ACCESS_KEY_ID=AKIAREALREALREAL1234"}},
	})
	if err == nil || len(r.calls) != 0 {
		t.Errorf("err=%v calls=%v; want nothing started because one app is unsafe", err, r.subs())
	}
	if err := CheckEnv(goodEnv); err != nil {
		t.Errorf("the plan's own environment was refused: %v", err)
	}
	for _, img := range []string{"", "  ", "-rf"} {
		if _, err := rt(&fakeRunner{}).Start(context.Background(), "floci", []App{{NodeID: "a", Image: img}}); err == nil {
			t.Errorf("image %q accepted", img)
		}
	}
}

func TestStart_AFailurePartwayRemovesEverythingItMade(t *testing.T) {
	r := &fakeRunner{fn: func(args []string, out io.Writer) error {
		if len(args) > 1 && args[1] == "run" && strings.Contains(strings.Join(args, " "), "preflight-app-b") {
			io.WriteString(out, "docker: Error response from daemon: no space left on device\n")
			return errors.New("exit status 125")
		}
		return nil
	}}
	runtime := rt(r)
	var failed []Event
	runtime.Emit = func(e Event) {
		if e.Phase == PhaseFailed {
			failed = append(failed, e)
		}
	}
	_, err := runtime.Start(context.Background(), "floci", []App{
		{NodeID: "a", Image: "preflight-app-a:1", Env: goodEnv},
		{NodeID: "b", Image: "preflight-app-b:1", Env: goodEnv},
	})
	if err == nil {
		t.Fatal("a failed docker run was not reported")
	}
	if len(failed) != 1 || failed[0].NodeID != "b" || !strings.Contains(failed[0].Output, "no space left") {
		t.Errorf("failed events = %+v; want one, about b, with what docker wrote", failed)
	}
	joined := strings.Join(r.subs(), ",")
	for _, want := range []string{"rm", "network disconnect", "network rm"} {
		if !strings.Contains(joined, want) {
			t.Errorf("cleanup lacks %q: %s", want, joined)
		}
	}
	removed := 0
	for _, c := range r.calls {
		if len(c.args) > 3 && c.args[1] == "rm" && c.args[2] == "-f" {
			removed++
		}
	}
	if removed != 2 {
		t.Errorf("removed %d containers, want both a and the failed b", removed)
	}
}

func TestStop_IsIdempotentAndSafeBeforeStart(t *testing.T) {
	r := &fakeRunner{}
	run := rt(r)
	if err := run.Stop(context.Background()); err != nil || len(r.calls) != 0 {
		t.Fatalf("Stop before Start ran docker: %v %v", err, r.subs())
	}
	if _, err := run.Start(context.Background(), "floci", []App{{NodeID: "a", Image: "i", Env: goodEnv}}); err != nil {
		t.Fatal(err)
	}
	if err := run.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	n := len(r.calls)
	if err := run.Stop(context.Background()); err != nil || len(r.calls) != n {
		t.Errorf("a second Stop ran docker again: %v", r.subs()[n:])
	}
}

func TestWait_ReturnsTheExitCodeAndAScrubbedLog(t *testing.T) {
	r := &fakeRunner{fn: func(args []string, out io.Writer) error {
		switch args[1] {
		case "wait":
			io.WriteString(out, "3\n")
		case "logs":
			io.WriteString(out, "starting\nusing password=hunter2 to connect\n")
		}
		return nil
	}}
	code, logs, err := rt(r).Wait(context.Background(), "c")
	if err != nil || code != 3 {
		t.Fatalf("Wait = %d %v", code, err)
	}
	if strings.Contains(logs, "hunter2") || !strings.Contains(logs, "starting") {
		t.Errorf("logs = %q; want the log with the secret redacted", logs)
	}
}

func TestContainerName_IsSafeAndDeterministic(t *testing.T) {
	run := &Runtime{RunID: "Run 1/../x"}
	got := run.containerName("Compute #1!")
	if got != run.containerName("Compute #1!") || strings.ContainsAny(got, " /#!") || !strings.HasPrefix(got, "preflight-app-") {
		t.Errorf("container name = %q", got)
	}
}

// A Floci server the user named (PC-181): the apps get exactly that address, nothing is joined
// to a network, and no other address passes the guard.
func TestStart_External_UsesTheConfiguredServerOnly(t *testing.T) {
	ext := "http://10.0.0.5:4566"
	env := []string{"AWS_ENDPOINT_URL=" + ext, "AWS_ACCESS_KEY_ID=test", "AWS_SECRET_ACCESS_KEY=test", "PREFLIGHT_QUEUE_JOBS_URL=" + ext + "/000000000000/jobs"}
	r := &fakeRunner{}
	run := rt(r)
	run.ExternalEndpoint = ext
	if _, err := run.Start(context.Background(), "ignored", []App{{NodeID: "api", Image: "i", Env: env}}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got := strings.Join(r.subs(), ","); got != "network create,image,run" {
		t.Errorf("docker sequence = %s; want no `network connect`: the server is not a container of ours", got)
	}
	if err := run.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, c := range r.calls {
		if len(c.args) > 2 && c.args[1] == "network" && c.args[2] == "disconnect" {
			t.Error("Stop detached a Floci that Preflight did not attach")
		}
	}
	// Any other endpoint is refused, including the managed alias and real AWS.
	for name, bad := range map[string]string{
		"the managed alias":    "http://floci:4566",
		"another host":         "http://10.0.0.6:4566",
		"another port":         "http://10.0.0.5:9999",
		"the same host, https": "https://10.0.0.5:4566",
		"real AWS":             "https://sqs.us-east-1.amazonaws.com",
		"a path on the server": ext + "/other",
	} {
		r := &fakeRunner{}
		run := rt(r)
		run.ExternalEndpoint = ext
		_, err := run.Start(context.Background(), "x", []App{{NodeID: "api", Image: "i", Env: []string{"AWS_ENDPOINT_URL=" + bad}}})
		if err == nil || len(r.calls) != 0 {
			t.Errorf("%s: err=%v calls=%v; want a refusal before docker", name, err, r.subs())
		}
	}
	// The configured address itself must be a valid one.
	for _, bad := range []string{"https://sts.amazonaws.com:443", "http://169.254.169.254:80", "http://u:p@10.0.0.5:4566"} {
		r := &fakeRunner{}
		run := rt(r)
		run.ExternalEndpoint = bad
		if _, err := run.Start(context.Background(), "x", []App{{NodeID: "api", Image: "i", Env: goodEnv}}); err == nil || len(r.calls) != 0 {
			t.Errorf("a configured endpoint of %q was accepted", bad)
		}
	}
	// The managed rule is unchanged: the external address is not accepted without being configured.
	if err := CheckEnv([]string{"AWS_ENDPOINT_URL=" + ext}); err == nil {
		t.Error("the managed guard accepted a non-alias endpoint")
	}
}

// What an image EXPOSEs can be opened from this computer and from nowhere else, at the port Docker gave it.
func TestStart_AnExposedPortIsPublishedOnThisComputerOnly(t *testing.T) {
	images := map[string]string{"map": `{"9090/tcp":{},"8080/tcp":{},"5353/udp":{},"443/tcp":{},"x/tcp":{}}`, "quiet": "null", "gone": "", "ended": `{"8080/tcp":{}}`}
	r := &fakeRunner{}
	r.fn = func(args []string, out io.Writer) error {
		switch args[1] {
		case "image":
			if images[args[len(args)-1]] == "" {
				return errors.New("no such image")
			}
			io.WriteString(out, "WARNING: something about the daemon\n"+images[args[len(args)-1]]+"\n")
		case "port":
			if args[2] == "preflight-app-run-1-ended" {
				return errors.New("exit status 1")
			}
			io.WriteString(out, "443/tcp -> 127.0.0.1:55003\n8080/tcp -> 127.0.0.1:55001\n8080/tcp -> [::]:55009\n9090/tcp -> 127.0.0.1:55002\n")
		}
		return nil
	}
	run := rt(r)
	run.Proxy = true
	ports := map[string][]Port{}
	run.Emit = func(e Event) {
		if e.Phase == PhaseRunning {
			ports[e.NodeID] = e.Ports
		} else if e.Ports != nil {
			t.Errorf("%s has ports: %v", e.Phase, e.Ports)
		}
	}
	if _, err := run.Start(context.Background(), "floci-ctr", []App{{NodeID: "map", Image: "map", Env: goodEnv}, {NodeID: "quiet", Image: "quiet"}, {NodeID: "gone", Image: "gone"}, {NodeID: "ended", Image: "ended"}}); err != nil {
		t.Fatal(err)
	}
	if want := []Port{{443, "https://127.0.0.1:55003"}, {8080, "http://127.0.0.1:55001"}, {9090, "http://127.0.0.1:55002"}}; !slices.Equal(ports["map"], want) {
		t.Errorf("ports = %v; want the TCP ones, the lowest first: %v", ports["map"], want)
	}
	if ports["quiet"] != nil || ports["gone"] != nil || ports["ended"] != nil {
		t.Errorf("ports that nobody can open: %v", ports)
	}
	for _, line := range strings.Split(allCalls(r), "\n") {
		if !strings.HasPrefix(line, "docker run") {
			continue
		}
		var published []string
		args := strings.Fields(line)
		for i, a := range args {
			if a == "-p" {
				published = append(published, args[i+1])
			}
		}
		want := map[string]string{"map": "127.0.0.1::443 127.0.0.1::8080 127.0.0.1::9090", "ended": "127.0.0.1::8080"}[args[len(args)-1]]
		if got := strings.Join(published, " "); got != want { // of the proxy nothing
			t.Errorf("%s publishes %q, want %q", args[len(args)-1], got, want)
		}
	}
}

func TestStart_AnImageWithARangeOfPortsGetsTheFirstFew(t *testing.T) {
	var named []string
	for p := 40000; p < 41000; p++ {
		named = append(named, fmt.Sprintf(`"%d/tcp":{}`, p))
	}
	r := &fakeRunner{fn: func(args []string, out io.Writer) error {
		if args[1] == "image" {
			io.WriteString(out, "{"+strings.Join(named, ",")+"}")
		}
		return nil
	}}
	if _, err := rt(r).Start(context.Background(), "floci", []App{{NodeID: "a", Image: "i"}}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(allCalls(r), " -p "); got != maxPorts || !strings.Contains(allCalls(r), "127.0.0.1::40000 ") {
		t.Errorf("%d ports published, want the lowest %d", got, maxPorts)
	}
}

// A Floci server of the person's own on this computer: a container has another name for it, and that name is the one address
// that passes.
func TestStart_AServerOnThisComputerHasAnotherNameInAContainer(t *testing.T) {
	for _, own := range []string{"http://localhost:4577", "http://127.0.0.1:4577", "http://[::1]:4577"} {
		start := func(endpoint string) (*fakeRunner, error) {
			r := &fakeRunner{}
			run := rt(r)
			run.ExternalEndpoint = own
			_, err := run.Start(context.Background(), "", []App{{NodeID: "api", Image: "i", Env: []string{"AWS_ENDPOINT_URL=" + endpoint}}})
			return r, err
		}
		r, err := start("http://host.docker.internal:4577")
		if err != nil {
			t.Fatalf("%s: %v", own, err)
		}
		if all := allCalls(r); strings.Count(all, "--add-host host.docker.internal:host-gateway") != 1 {
			t.Errorf("%s: the container does not know the name:\n%s", own, all)
		}
		for _, bad := range []string{own, "http://localhost:4577", "http://127.0.0.1:4577", "http://host.docker.internal:4566", "https://host.docker.internal:4577",
			"http://host.docker.internal", "http://host.docker.internal:4577/x", "http://gateway.docker.internal:4577", "http://host.docker.internal.evil.example:4577", "http://172.17.0.1:4577"} {
			if r, err := start(bad); err == nil || len(r.calls) != 0 {
				t.Errorf("%s: %s passed the guard", own, bad)
			}
		}
	}
	// The name is no way around the guard for a server somewhere else, or for the managed Floci.
	for _, external := range []string{"", "http://10.0.0.5:4566"} {
		if CheckEnvFor([]string{"AWS_ENDPOINT_URL=http://host.docker.internal:4566"}, external) == nil {
			t.Errorf("host.docker.internal passed for %q", external)
		}
	}
	// It is only made known where it is needed.
	r := &fakeRunner{}
	run := rt(r)
	run.ExternalEndpoint = "http://10.0.0.5:4566"
	if _, err := run.Start(context.Background(), "", []App{{NodeID: "api", Image: "i"}}); err != nil || strings.Contains(allCalls(r), "--add-host") {
		t.Errorf("%v:\n%s", err, allCalls(r))
	}
}

func allCalls(f *fakeRunner) string {
	var s []string
	for _, c := range f.calls {
		s = append(s, strings.Join(c.args, " "))
	}
	return strings.Join(s, "\n")
}

func TestStart_WithAProxy_ToxiproxyTakesTheFlociAlias_AndFlociMovesBehindIt(t *testing.T) {
	f := &fakeRunner{}
	r := rt(f)
	r.Proxy = true
	if _, err := r.Start(context.Background(), "floci-ctr", []App{{NodeID: "api", Image: "img", Env: goodEnv}}); err != nil {
		t.Fatal(err)
	}
	all := allCalls(f)
	for _, want := range []string{
		"network connect --alias floci-upstream", // the real Floci is reachable only under the upstream name
		"--network-alias floci",                  // the proxy answers to the name the apps use
		ToxiproxyImage,                           // pinned
		"exec preflight-proxy-",                  // the proxy to Floci is created inside it
		"--upstream floci-upstream:4566",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("commands lack %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "network connect --alias floci ") {
		t.Errorf("Floci must not keep the apps' alias when a proxy stands in front of it:\n%s", all)
	}
	if strings.Index(all, ToxiproxyImage) > strings.Index(all, "--env-file") {
		t.Error("the proxy must be running before the first app starts")
	}
	if r.ProxyContainer() == "" {
		t.Error("ProxyContainer is empty")
	}
	// The apps' environment is untouched: still the guarded address.
	if env := f.calls[len(f.calls)-1].envFile; env != "" && !strings.Contains(env, "AWS_ENDPOINT_URL=http://floci:4566") {
		t.Errorf("the app's environment changed: %q", env)
	}
	if err := r.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(allCalls(f), "rm -f -v preflight-proxy-") {
		t.Errorf("the proxy container was not removed:\n%s", allCalls(f))
	}
	if r.ProxyContainer() != "" {
		t.Error("ProxyContainer is not cleared by Stop")
	}
}

func TestStart_WithoutAProxy_NothingChanges_AndAnExternalFlociIgnoresTheProxy(t *testing.T) {
	f := &fakeRunner{}
	if _, err := rt(f).Start(context.Background(), "floci-ctr", []App{{NodeID: "api", Image: "img", Env: goodEnv}}); err != nil {
		t.Fatal(err)
	}
	if all := allCalls(f); !strings.Contains(all, "network connect --alias floci ") || strings.Contains(all, ToxiproxyImage) {
		t.Errorf("default start changed:\n%s", all)
	}
	f2 := &fakeRunner{}
	r := rt(f2)
	r.Proxy, r.ExternalEndpoint = true, "http://10.0.0.5:4566"
	env := []string{"AWS_ENDPOINT_URL=http://10.0.0.5:4566", "AWS_ACCESS_KEY_ID=test", "AWS_SECRET_ACCESS_KEY=test", "AWS_REGION=us-east-1"}
	if _, err := r.Start(context.Background(), "", []App{{NodeID: "api", Image: "img", Env: env}}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(allCalls(f2), ToxiproxyImage) {
		t.Error("a proxy was started in front of an external Floci, where it cannot sit")
	}
}

func TestStart_AProxyThatNeverBecomesReadyFailsTheStartAndCleansUp(t *testing.T) {
	f := &fakeRunner{fn: func(args []string, out io.Writer) error {
		if len(args) > 2 && args[1] == "exec" {
			return errors.New("not ready")
		}
		return nil
	}}
	r := rt(f)
	r.Proxy = true
	ctx, cancel := context.WithTimeout(context.Background(), 600*1e6)
	defer cancel()
	if _, err := r.Start(ctx, "floci-ctr", []App{{NodeID: "api", Image: "img", Env: goodEnv}}); err == nil {
		t.Fatal("a start with a dead proxy succeeded")
	}
	if !strings.Contains(allCalls(f), "rm -f -v preflight-proxy-") || strings.Contains(allCalls(f), "--env-file") {
		t.Errorf("no app may start behind a dead proxy, and the proxy must be removed:\n%s", allCalls(f))
	}
}

// An app with an address of its own for the local AWS gets exactly that one, and it has to be one that Preflight can have made.
func TestCheckEnvOwn_OnlyTheAddressThatWasMadeForTheApp(t *testing.T) {
	const own, here = "http://floci-api-1a2b3c:4566", "http://127.0.0.1:4577"
	for _, c := range []struct{ external, own, value string }{
		{"", own, own},
		{here, "http://host.docker.internal:51234", "http://host.docker.internal:51234"},
		{"http://127.0.0.2:4577", "http://host.docker.internal:51234", "http://host.docker.internal:51234"},
		{here, "http://192.168.65.254:51234", "http://192.168.65.254:51234"}, // the same, for a function
		{here, "http://172.17.0.1:51234", "http://172.17.0.1:51234"},
	} {
		if err := CheckEnvOwn([]string{"AWS_ENDPOINT_URL=" + c.value}, c.external, c.own); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
	for _, c := range []struct{ external, own, value string }{
		{"", own, "http://floci:4566"}, // whose calls these are would not be known
		{"", own, "http://floci-api-1a2b3d:4566"},
		{"", own, own + "/"},
		{"", own, own + "/x"},
		{"", own, "https://floci-api-1a2b3c:4566"},
		{"", own, "http://127.0.0.1:4566"},
		{"", own, "https://sqs.us-east-1.amazonaws.com"},
		{"", "", own}, // it was not made
		{here, "http://host.docker.internal:51234", "http://host.docker.internal:4577"},
		{here, "http://host.docker.internal:51234", "http://host.docker.internal:51235"},
		{here, "", "http://host.docker.internal:51234"},
		// Addresses that nobody makes for an app.
		{"", "http://floci-upstream:4566", "http://floci-upstream:4566"}, // past the faults
		{"", "http://floci:4566", "http://floci:4566"},
		{"", "http://floci-api:80", "http://floci-api:80"},
		{"", "http://floci-api.example.com:4566", "http://floci-api.example.com:4566"},
		{"", "http://host.docker.internal:51234", "http://host.docker.internal:51234"},
		{here, own, own},
		{here, "http://host.docker.internal:51234/x", "http://host.docker.internal:51234/x"},
		{here, "https://sqs.us-east-1.amazonaws.com:443", "https://sqs.us-east-1.amazonaws.com:443"},
		{"http://10.0.0.5:4566", "http://host.docker.internal:51234", "http://host.docker.internal:51234"},
		{here, "http://192.168.65.254:51234", "http://192.168.65.253:51234"},
		{here, "http://203.0.113.7:51234", "http://203.0.113.7:51234"},
		{here, "http://169.254.169.254:80", "http://169.254.169.254:80"},
		{here, "http://10.1:51234", "http://10.1:51234"},
		{here, "http://receipts.host.docker.internal:51234", "http://receipts.host.docker.internal:51234"},
		{here, "http://192.168.65.254:51234/x", "http://192.168.65.254:51234/x"},
		{"", "http://192.168.65.254:51234", "http://192.168.65.254:51234"},
		{"http://10.0.0.5:4566", "http://192.168.65.254:51234", "http://192.168.65.254:51234"},
	} {
		if CheckEnvOwn([]string{"AWS_ENDPOINT_URL=" + c.value}, c.external, c.own) == nil {
			t.Errorf("%+v passed", c)
		}
		r := &fakeRunner{}
		run := rt(r)
		run.Proxy, run.ExternalEndpoint = true, c.external
		if _, err := run.Start(context.Background(), "floci", []App{{NodeID: "api", Image: "i", Env: []string{"AWS_ENDPOINT_URL=" + c.value}, Endpoint: c.own}}); err == nil || len(r.calls) != 0 {
			t.Errorf("%+v: err=%v calls=%v; want a refusal before docker", c, err, r.subs())
		}
	}
	// Everything else is refused as before.
	for _, bad := range []string{"AWS_ACCESS_KEY_ID=AKIAREALREALREAL1234", "AWS_PROFILE=prod", "LD_PRELOAD=/x", "DB_URL=postgres://u:supersecretpw@db:5432/x"} {
		if CheckEnvOwn([]string{"AWS_ENDPOINT_URL=" + own, bad}, "", own) == nil {
			t.Errorf("%s passed", bad)
		}
	}
}

// Each app with an address of its own has a name of its own for the proxy, and the proxy leads to the recorder.
func TestStart_TheProxyHasANameForEachAppAndLeadsToTheRecorder(t *testing.T) {
	r := &fakeRunner{fn: func(args []string, out io.Writer) error {
		switch args[1] {
		case "image":
			io.WriteString(out, `{"8443/tcp":{},"8080/tcp":{}}`)
		case "port":
			io.WriteString(out, "8080/tcp -> 127.0.0.1:55001\n8443/tcp -> 127.0.0.1:55002\n")
		}
		return nil
	}}
	run := rt(r)
	run.Proxy, run.Upstream = true, "host.docker.internal:51234"
	run.Front = func(node, url string) string { return url + "/through/" + node }
	var ports []Port
	run.Emit = func(e Event) {
		if e.Phase == PhaseRunning {
			ports = append(ports, e.Ports...)
		}
	}
	app := func(node string) App {
		at := "http://floci-" + node + ":4566"
		return App{NodeID: node, Image: "i", Env: []string{"AWS_ENDPOINT_URL=" + at}, Endpoint: at}
	}
	started, err := run.Start(context.Background(), "floci-ctr", []App{app("a"), app("b")})
	if err != nil {
		t.Fatal(err)
	}
	all := allCalls(r)
	for _, want := range []string{"--network-alias floci --network-alias floci-a --network-alias floci-b --label", "--add-host host.docker.internal:host-gateway " + ToxiproxyImage,
		"create --listen 0.0.0.0:4566 --upstream host.docker.internal:51234 floci", "network connect --alias floci-upstream"} {
		if !strings.Contains(all, want) {
			t.Errorf("commands lack %q:\n%s", want, all)
		}
	}
	if strings.Count(all, "--add-host") != 1 { // the apps need no way to this computer
		t.Errorf("commands:\n%s", all)
	}
	if want := []Port{{8080, "http://127.0.0.1:55001/through/a"}, {8443, "https://127.0.0.1:55002"}, {8080, "http://127.0.0.1:55001/through/b"}, {8443, "https://127.0.0.1:55002"}}; !slices.Equal(ports, want) {
		t.Errorf("ports = %v, want %v", ports, want)
	}
	if len(started) != 2 || !slices.Equal(started[0].Ports, []int{8080, 8443}) {
		t.Errorf("started = %+v", started)
	}
}
