package pipeline

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"preflight/core"
	"preflight/generate"
	"preflight/providers"
	"preflight/validate/locallab"
	"preflight/validate/traffic"
)

type run struct {
	name string
	args []string
}

type fake struct {
	mu    sync.Mutex
	calls []run
	fn    func(r run, out io.Writer) error
	// A container that tries to reach the recorder does so, unless there is no way. It is not among the calls.
	noWay bool
	at    string // the IP address that it says it reached, containerIP when this is empty
	tries []run
}

func (f *fake) Run(ctx context.Context, _ string, _ []string, out io.Writer, name string, args ...string) error {
	r := run{name, append([]string(nil), args...)}
	f.mu.Lock()
	if strings.Contains(strings.Join(args, " "), "preflight-reach-") {
		f.tries = append(f.tries, r)
		f.mu.Unlock()
		if args[0] == "run" && f.noWay {
			return errors.New("exit status 7")
		}
		var got bytes.Buffer
		err := Curl(ctx, &got, args)
		_, _ = io.WriteString(out, strings.ReplaceAll(got.String(), containerIP, cmp.Or(f.at, containerIP)))
		return err
	}
	f.calls = append(f.calls, r)
	f.mu.Unlock()
	if f.fn != nil {
		return f.fn(r, out)
	}
	return nil
}

// containerIP is the address that this computer has inside a container of Docker Desktop.
const containerIP = "192.168.65.254"

// Curl gets the addresses among args as a container does: it has another name for this computer.
func Curl(ctx context.Context, out io.Writer, args []string) error {
	for _, a := range args {
		if !strings.HasPrefix(a, "http://") {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.Replace(a, "host.docker.internal", "127.0.0.1", 1), nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		_, _ = io.Copy(out, resp.Body)
		_ = resp.Body.Close()
		if i := slices.Index(args, "-w"); i >= 0 {
			_, _ = io.WriteString(out, strings.ReplaceAll(args[i+1], "%{remote_ip}", containerIP))
		}
	}
	return nil
}

func (f *fake) count(name, sub string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c.name == name && len(c.args) > 0 && c.args[0] == sub {
			n++
		}
	}
	return n
}

func appDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "Dockerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(d)
	return real
}

func link(dir string) *core.CanvasAppLink {
	return &core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "local", Path: dir}, Dockerfile: "Dockerfile"}
}

// design: api -> jobs queue and -> payments db; worker has no edges; a third box has no link.
func design(t *testing.T, apiDir, workerDir string) (core.CanvasDocument, generate.Bundle) {
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			{ID: "api", Type: core.NodeTypeCompute, Label: "Orders API", AppLink: link(apiDir)},
			{ID: "worker", Type: core.NodeTypeCompute, Label: "Worker", AppLink: link(workerDir)},
			{ID: "plain", Type: core.NodeTypeCompute, Label: "No app"},
			{ID: "jobs", Type: core.NodeTypeQueueStream, Label: "Jobs"},
			{ID: "db", Type: core.NodeTypeManagedDatabase, Label: "Payments"},
		},
		Edges: []core.CanvasEdge{
			{ID: "e1", Type: core.EdgeTypeReadsWrites, From: "api", To: "jobs"},
			{ID: "e2", Type: core.EdgeTypeDependsOn, From: "api", To: "db"},
		},
	}
	b := generate.Bundle{Addresses: map[string]string{"jobs": "aws_sqs_queue.jobs", "db": "aws_db_instance.payments"}}
	return doc, b
}

func result() *locallab.Result {
	return &locallab.Result{Endpoint: "http://127.0.0.1:1", Outputs: map[string]json.RawMessage{
		"sqs_queue_jobs_url":           json.RawMessage(`"http://localhost:4566/000000000000/jobs"`),
		"db_instance_payments_address": json.RawMessage(`"172.17.0.2"`),
		"db_instance_payments_port":    json.RawMessage(`5432`),
	}}
}

func cov(t string) providers.LocalCoverage {
	if t == "aws_sqs_queue" {
		return providers.LocalRealBackend
	}
	return providers.LocalAPIOnly
}

func stage(t *testing.T, doc core.CanvasDocument, b generate.Bundle, build, rt *fake) *AppsStage {
	return &AppsStage{Doc: doc, Bundle: b, Region: "us-east-1", BuildRunner: build, RunRunner: rt, Coverage: cov}
}

func env() locallab.StageEnv {
	return locallab.StageEnv{Generation: 1, Lab: &locallab.Lab{RunID: "r-1"}, Result: result(), Container: "preflight-locallab-r-1"}
}

func collect() (func(locallab.Event), *[]locallab.Event) {
	var evs []locallab.Event
	var mu sync.Mutex
	return func(e locallab.Event) { mu.Lock(); evs = append(evs, e); mu.Unlock() }, &evs
}

func TestAppsStage_BuildsConnectsAndStarts_WiredFromTheRealOutputs(t *testing.T) {
	doc, b := design(t, appDir(t), appDir(t))
	build, rt := &fake{}, &fake{}
	emit, evs := collect()
	stop, err := stage(t, doc, b, build, rt).Run(context.Background(), env(), emit)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if build.count("docker", "build") != 2 {
		t.Errorf("docker builds = %d, want one per linked box (and none for the unlinked one)", build.count("docker", "build"))
	}
	if rt.count("docker", "network") < 2 || rt.count("docker", "run") != 3 { // the fault proxy and the two apps
		t.Errorf("runtime calls: networks=%d runs=%d", rt.count("docker", "network"), rt.count("docker", "run"))
	}
	if stop == nil {
		t.Fatal("no stop function: the apps could never be retired")
	}
	stop(context.Background())
	if rt.count("docker", "rm") != 3 {
		t.Errorf("stop removed %d containers, want 3 (two apps and the proxy)", rt.count("docker", "rm"))
	}

	// Steps: build starts running, connect starts running then ends done.
	var phases []locallab.Phase
	var stepStarts []locallab.Step
	for _, e := range *evs {
		phases = append(phases, e.Phase)
		if e.StepStatus == locallab.StepRunning {
			stepStarts = append(stepStarts, e.Step)
		}
	}
	if got := strings.Join(stepNames(stepStarts), ","); got != "build_apps,connect_apps" {
		t.Errorf("steps started = %s", got)
	}
	last := (*evs)[len(*evs)-1]
	if last.Step != locallab.StepConnect || last.StepStatus != locallab.StepDone {
		t.Errorf("last event = %+v; want connect_apps done", last)
	}
	var built, running int
	for _, e := range *evs {
		if e.Phase == locallab.PhaseAppBuilt && e.Image != "" && e.NodeID != "" {
			built++
		}
		if e.Phase == locallab.PhaseAppRunning && e.NodeID != "" {
			running++
		}
	}
	if built != 2 || running != 2 {
		t.Errorf("built=%d running=%d; want an event per box for each", built, running)
	}
}

// An image needs nothing of the infrastructure, so it is built while that is being created. What happened is
// told by Run, in the order of the steps, and nothing is built twice.
func TestAppsStage_Prepare_BuildsBeforeRun_AndRunTellsIt(t *testing.T) {
	doc, b := design(t, appDir(t), appDir(t))
	build, rt := &fake{}, &fake{}
	s := stage(t, doc, b, build, rt)
	s.Prepare(context.Background(), env())()
	if n := build.count("docker", "build"); n != 2 || rt.count("docker", "run") != 0 {
		t.Fatalf("after Prepare: %d builds, %d containers; want the two images and nothing started", n, rt.count("docker", "run"))
	}
	emit, early := collect()
	if _, err := s.Run(context.Background(), env(), emit); err != nil {
		t.Fatal(err)
	}
	if n := build.count("docker", "build"); n != 2 {
		t.Errorf("docker builds = %d; want no second build", n)
	}
	emit, late := collect()
	if _, err := stage(t, doc, b, &fake{}, &fake{}).Run(context.Background(), env(), emit); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*early, *late) {
		t.Errorf("events differ from a build without Prepare:\n got %+v\nwant %+v", *early, *late)
	}
}

// A build that did not work is told by Run as well, on its box.
func TestAppsStage_Prepare_AFailedBuildFailsRun(t *testing.T) {
	doc, b := design(t, appDir(t), appDir(t))
	build := &fake{fn: func(r run, out io.Writer) error { return errors.New("exit status 1") }}
	s := stage(t, doc, b, build, &fake{})
	s.Prepare(context.Background(), env())()
	emit, evs := collect()
	if _, err := s.Run(context.Background(), env(), emit); err == nil {
		t.Fatal("Run succeeded")
	}
	failed := 0
	for _, e := range *evs {
		if e.Phase == locallab.PhaseAppFailed && e.NodeID != "" {
			failed++
		}
	}
	if failed != 2 {
		t.Errorf("%d boxes told that they failed; want 2", failed)
	}
}

func stepNames(s []locallab.Step) []string {
	out := make([]string, len(s))
	for i, x := range s {
		out[i] = string(x)
	}
	return out
}

func TestAppsStage_NoLinkedApp_SkipsBothStepsAndStartsNothing(t *testing.T) {
	doc, b := design(t, "", "")
	for i := range doc.Nodes {
		doc.Nodes[i].AppLink = nil
	}
	build, rt := &fake{}, &fake{}
	emit, evs := collect()
	stop, err := stage(t, doc, b, build, rt).Run(context.Background(), env(), emit)
	if err != nil || stop == nil { // the watch of the environment is there all the same, and has to end
		t.Fatalf("stop=%v err=%v", stop != nil, err)
	}
	stop(context.Background())
	if len(build.calls)+len(rt.calls) != 0 {
		t.Error("a command ran although no app is linked")
	}
	var skipped []locallab.Step
	for _, e := range *evs {
		if e.StepStatus == locallab.StepSkipped {
			skipped = append(skipped, e.Step)
		}
	}
	if got := strings.Join(stepNames(skipped), ","); got != "build_apps,connect_apps" {
		t.Errorf("skipped = %s", got)
	}
}

// One broken box is reported on that box with its log; the good box is still built (so one run
// shows every problem), nothing is started, and the stage fails.
func TestAppsStage_ABrokenBuildIsPinnedToItsBoxWithItsLog_NothingStarts(t *testing.T) {
	for _, system := range []string{"darwin", "linux"} {
		t.Run(system, func(t *testing.T) { aBrokenBuildStartsNothing(t, system) })
	}
}

func aBrokenBuildStartsNothing(t *testing.T, system string) {
	good, bad := appDir(t), appDir(t)
	doc, b := design(t, good, bad)
	build := &fake{fn: func(r run, out io.Writer) error {
		if strings.Contains(strings.Join(r.args, " "), bad) {
			io.WriteString(out, "#5 ERROR: failed to compute cache key: \"/missing\": not found\n")
			return errors.New("exit status 1")
		}
		return nil
	}}
	rt := &fake{}
	emit, evs := collect()
	s := stage(t, doc, b, build, rt)
	s.HostOS = system
	stop, err := s.Run(context.Background(), env(), emit)
	if err == nil || !strings.Contains(err.Error(), "app build(s) failed") || !strings.Contains(err.Error(), "worker") {
		t.Fatalf("err = %v; want the build failure itself, naming the broken box (not a later symptom)", err)
	}
	if stop != nil {
		t.Error("a stop function was returned for a stage that started nothing")
	}
	if len(rt.calls) != rt.count("docker", "info") { // on Linux Docker is asked what it runs on, which starts nothing
		t.Errorf("containers were started although a build failed: %v", rt.calls)
	}
	if build.count("docker", "build") != 2 {
		t.Error("the good box was not built, so the run could not show it works")
	}
	var failed *locallab.Event
	for i, e := range *evs {
		if e.Phase == locallab.PhaseAppFailed {
			failed = &(*evs)[i]
		}
	}
	if failed == nil || failed.NodeID != "worker" || failed.Error == nil || failed.Error.Code != "build_failed" ||
		!strings.Contains(strings.Join(failed.LogTail, "\n"), "failed to compute cache key") {
		t.Fatalf("failed event = %+v; want it pinned to the worker with the log", failed)
	}
}

// Docker that went away between the check and the app part is named as that, not as a broken app.
func TestAppsStage_DockerThatIsGoneIsNamed(t *testing.T) {
	const gone = "failed to connect to the docker API at unix:///x/docker.sock; check if the path is correct and if the daemon is running: dial unix /x/docker.sock: connect: no such file or directory"
	for name, runners := range map[string]func() (*fake, *fake){
		"while building": func() (*fake, *fake) {
			return &fake{fn: func(_ run, out io.Writer) error {
				io.WriteString(out, "ERROR: "+gone+"\n")
				return errors.New("exit status 1")
			}}, &fake{}
		},
		"while starting": func() (*fake, *fake) {
			return &fake{}, &fake{fn: func(r run, out io.Writer) error {
				if r.args[0] != "run" {
					return nil
				}
				io.WriteString(out, gone+"\n")
				return errors.New("exit status 125")
			}}
		},
	} {
		doc, b := design(t, appDir(t), appDir(t))
		build, rt := runners()
		emit, evs := collect()
		if _, err := stage(t, doc, b, build, rt).Run(context.Background(), env(), emit); err == nil {
			t.Fatalf("%s: the stage succeeded", name)
		}
		n := 0
		for _, e := range *evs {
			if e.Phase == locallab.PhaseAppFailed {
				n++
				if e.Error == nil || e.Error.Code != locallab.CodeDockerStopped {
					t.Errorf("%s: error = %+v; want docker_stopped", name, e.Error)
				}
			}
		}
		if n == 0 {
			t.Errorf("%s: no app failed", name)
		}
	}
}

// What the lab can only configure is said plainly, per app, with the coverage the registry recorded.
func TestAppsStage_SaysWhatTheAppCannotUseLocally_FromTheCoverageRecord(t *testing.T) {
	doc, b := design(t, appDir(t), appDir(t))
	emit, evs := collect()
	if _, err := stage(t, doc, b, &fake{}, &fake{}).Run(context.Background(), env(), emit); err != nil {
		t.Fatal(err)
	}
	var notes []string
	for _, e := range *evs {
		if e.Phase == locallab.PhaseAppLog && e.NodeID == "api" && e.Step == locallab.StepConnect {
			notes = append(notes, e.Message)
		}
	}
	joined := strings.Join(notes, "\n")
	if !strings.Contains(joined, "Payments is configured locally but nothing runs behind it (api_only)") {
		t.Errorf("notes = %q; want the database called out as config-only", joined)
	}
	if strings.Contains(joined, "Jobs is configured") {
		t.Errorf("the queue (real_backend) was called config-only: %q", joined)
	}
}

func TestAppsStage_AnExternalServerIsWhatTheAppsAreTold(t *testing.T) {
	doc, b := design(t, appDir(t), appDir(t))
	rt := &fake{}
	e := env()
	e.ExternalEndpoint, e.Container = "http://10.0.0.5:4566", ""
	emit, _ := collect()
	var envFile string
	rt.fn = func(r run, _ io.Writer) error {
		for i, a := range r.args {
			if a == "--env-file" && i+1 < len(r.args) {
				if bts, err := os.ReadFile(r.args[i+1]); err == nil && strings.Contains(string(bts), "PREFLIGHT_QUEUE_JOBS_URL") {
					envFile = string(bts)
				}
			}
		}
		return nil
	}
	if _, err := stage(t, doc, b, &fake{}, rt).Run(context.Background(), e, emit); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(envFile, "AWS_ENDPOINT_URL=http://10.0.0.5:4566") || !strings.Contains(envFile, "PREFLIGHT_QUEUE_JOBS_URL=http://10.0.0.5:4566/000000000000/jobs") {
		t.Errorf("api env file = %q; want the configured server's address", envFile)
	}
	for _, c := range rt.calls {
		if len(c.args) > 1 && c.args[0] == "network" && c.args[1] == "connect" {
			t.Error("a Floci that is not ours was joined to the apps network")
		}
	}
}

// A server of the person's own on this computer. Each app gets a port of its own that leads there, in the address of the queue as well, and
// the server reads the name that a container has for it. Where a container does not reach the recorder, the apps get that name themselves.
// That a port on 127.0.0.1 is out of reach is said with Docker Engine on Linux, and only there.
func TestAppsStage_AServerOnThisComputer(t *testing.T) {
	const engine = "Ubuntu 24.04 LTS"
	for _, c := range []struct {
		name, os, docker, gateway string
		noWay, seen, warned       bool
	}{
		{name: "a Mac", os: "darwin", docker: "never asked", seen: true},
		{name: "Docker Desktop on Linux", os: "linux", docker: "Docker Desktop", seen: true},
		{name: "Docker that does not answer", os: "linux", seen: true},
		{name: "Docker Engine", os: "linux", docker: engine, gateway: "127.0.0.1", seen: true}, // 172.17.0.1 in life
		{name: "Docker Engine without a gateway", os: "linux", docker: engine, warned: true},
		{name: "Docker Engine that listens everywhere", os: "linux", docker: engine, gateway: "0.0.0.0", warned: true},
		{name: "Docker Engine behind a firewall", os: "linux", docker: engine, gateway: "127.0.0.1", noWay: true, warned: true},
		{name: "a Mac without a way", os: "darwin", docker: "never asked", noWay: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			floci, asked := standIn(t)
			doc, b := design(t, appDir(t), appDir(t))
			rt := &fake{noWay: c.noWay}
			envs := map[string]map[string]string{}
			rt.fn = func(r run, out io.Writer) error {
				switch {
				case r.args[0] == "info":
					if c.docker == "" {
						return errors.New("exit status 1")
					}
					io.WriteString(out, c.docker+"\n")
				case r.args[0] == "network" && r.args[1] == "inspect":
					io.WriteString(out, c.gateway+" \n")
				case r.args[0] == "run":
					node, vars := variables(r)
					envs[node] = vars
				}
				return nil
			}
			e := env()
			e.ExternalEndpoint, e.Container = strings.Replace(floci, "127.0.0.1", "localhost", 1), ""
			emit, evs := collect()
			s := stage(t, doc, b, &fake{}, rt)
			s.HostOS = c.os
			var live *LiveEnv
			s.OnLive = func(l *LiveEnv) { live = l }
			var r traffic.Running
			s.onRunning = func(got traffic.Running) { r = got }
			var calls heard
			s.onCall = calls.add
			stop, err := s.Run(context.Background(), e, emit)
			if err != nil {
				t.Fatal(err)
			}
			direct := strings.Replace(e.ExternalEndpoint, "localhost", "host.docker.internal", 1)
			api, worker := envs["api"]["AWS_ENDPOINT_URL"], envs["worker"]["AWS_ENDPOINT_URL"]
			if want := api + "/000000000000/jobs"; envs["api"]["PREFLIGHT_QUEUE_JOBS_URL"] != want {
				t.Errorf("the queue is at %q, want %q", envs["api"]["PREFLIGHT_QUEUE_JOBS_URL"], want)
			}
			if got := labelled(rt, "preflight.aws"); !slices.Equal(got, []string{e.ExternalEndpoint, e.ExternalEndpoint}) {
				t.Errorf("the apps say that the local AWS is at %q, want %q", got, e.ExternalEndpoint)
			}
			if live.AWSPort["api"] != portOf(api) || live.AWSPort["worker"] != portOf(worker) || portOf(api) == 0 {
				t.Errorf("connections are counted at %v, and the apps use %s and %s", live.AWSPort, api, worker)
			}
			var notices []string
			if !c.seen {
				if api != direct || worker != direct {
					t.Errorf("the apps got %q and %q, want %q", api, worker, direct)
				}
				if want := []traffic.Unseen{{NodeID: "api", Reason: unseenHere}, {NodeID: "worker", Reason: unseenHere}}; !reflect.DeepEqual(r.Unseen, want) || len(r.Covered) != 0 {
					t.Errorf("unseen %v, covered %v", r.Unseen, r.Covered)
				}
				notices = []string{noticeUnseen}
			} else {
				if api == direct || api == worker || !strings.HasPrefix(api, "http://host.docker.internal:") {
					t.Errorf("the apps got %q and %q; want an address each", api, worker)
				}
				if !reflect.DeepEqual(r.Covered, map[string]bool{"api": true, "worker": true}) || r.Unseen != nil {
					t.Errorf("unseen %v, covered %v", r.Unseen, r.Covered)
				}
				send(t, strings.Replace(api, "host.docker.internal", "127.0.0.1", 1), strings.TrimPrefix(api, "http://"))
				if got, want := asked(), []string{strings.TrimPrefix(direct, "http://")}; !slices.Equal(got, want) {
					t.Errorf("the server was asked as %q, want %q", got, want)
				}
				if got := calls.all(); len(got) != 1 || got[0].From != "api" || got[0].To != "jobs" || got[0].Operation != "SendMessage" {
					t.Errorf("calls = %+v", got)
				}
			}
			if got := say(*evs, locallab.PhaseNotice); !slices.Equal(got, notices) {
				t.Errorf("the person reads %q, want %q", got, notices)
			}
			warned := 0
			for _, ev := range *evs {
				if strings.Contains(ev.Message, "Docker Engine on Linux") {
					warned++
				}
			}
			if want := map[bool]int{true: 2}[c.warned]; warned != want {
				t.Errorf("said %d times, want %d (once for each app)", warned, want)
			}
			if c.os == "darwin" && rt.count("docker", "info") != 0 {
				t.Error("Docker was asked for what the system says already")
			}
			stop(context.Background())
			if c.seen && open(portOf(api)) {
				t.Error("the recorder is still there")
			}
			if c.docker == engine && c.gateway == "127.0.0.1" && subs(rt.tries) != map[bool]string{false: "network create,run,network rm", true: "network create,run,rm,network rm"}[c.noWay] {
				t.Errorf("tried with %s", subs(rt.tries))
			}
		})
	}
}

// The person opens an app at an address of the runner, which leads to where Docker has published it.
func TestAppsStage_AnAppThatCanBeOpenedSaysWhere(t *testing.T) {
	doc, b := design(t, appDir(t), appDir(t))
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "the app at "+r.Host) }))
	defer app.Close()
	rt := &fake{fn: func(r run, out io.Writer) error {
		switch {
		case r.args[0] == "image" && strings.Contains(r.args[len(r.args)-1], "api"):
			io.WriteString(out, `{"8080/tcp":{},"8443/tcp":{}}`)
		case r.args[0] == "port":
			io.WriteString(out, "8080/tcp -> "+strings.TrimPrefix(app.URL, "http://")+"\n8443/tcp -> 127.0.0.1:55002\n")
		}
		return nil
	}}
	emit, evs := collect()
	s := stage(t, doc, b, &fake{}, rt)
	var live *LiveEnv
	s.OnLive = func(l *LiveEnv) { live = l }
	stop, err := s.Run(context.Background(), env(), emit)
	if err != nil {
		t.Fatal(err)
	}
	at := ""
	for _, e := range *evs {
		if e.Phase != locallab.PhaseAppRunning || e.NodeID != "api" {
			if e.Ports != nil {
				t.Errorf("%s %s has %v", e.Phase, e.NodeID, e.Ports)
			}
			continue
		}
		if len(e.Ports) != 2 || e.Ports[0].Port != 8080 || e.Ports[1] != (locallab.AppPort{Port: 8443, URL: "https://127.0.0.1:55002"}) {
			t.Fatalf("ports = %v", e.Ports)
		}
		at = e.Ports[0].URL
	}
	if u, err := url.Parse(at); err != nil || u.Hostname() != "127.0.0.1" || at == app.URL {
		t.Fatalf("the app is at %q; want an address of the runner on this computer", at)
	}
	resp, err := http.Get(at)
	if err != nil {
		t.Fatal(err)
	}
	said, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(said) != "the app at "+strings.TrimPrefix(at, "http://") {
		t.Errorf("the person reads %q", said)
	}
	if !reflect.DeepEqual(live.Ports, map[string][]int{"api": {8080, 8443}}) || live.Traffic == nil {
		t.Errorf("ports = %v, traffic = %v", live.Ports, live.Traffic)
	}
	stop(context.Background())
	if open(portOf(at)) {
		t.Error("the address is still there")
	}
}
