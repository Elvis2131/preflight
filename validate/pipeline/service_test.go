package pipeline_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/core"
	"preflight/generate"
	awsprovider "preflight/providers/aws"
	"preflight/validate"
	"preflight/validate/appbuild"
	"preflight/validate/locallab"
	"preflight/validate/pipeline"
)

// fakeFloci answers the lab's health and identity checks as the pinned Floci.
func fakeFloci(t *testing.T) int {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_floci/health" {
			fmt.Fprintf(w, `{"version":%q}`, validate.FlociVersion())
			return
		}
		fmt.Fprint(w, `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>000000000000</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`)
	}))
	t.Cleanup(srv.Close)
	_, p, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	port, _ := strconv.Atoi(p)
	return port
}

// labRunner is tofu and docker for the lab: apply reports each resource, output reports queue urls.
type labRunner struct {
	mu    sync.Mutex
	calls [][]string
	addrs map[string]string
	files map[string]string // what was in the folder of the last apply
}

func (r *labRunner) Run(_ context.Context, dir string, _ []string, out io.Writer, name string, args ...string) error {
	r.mu.Lock()
	if name == "tofu" && args[0] == "apply" {
		r.files = map[string]string{}
		names, _ := filepath.Glob(filepath.Join(dir, "*_override.tf"))
		for _, n := range names {
			b, _ := os.ReadFile(n)
			r.files[filepath.Base(n)] = string(b)
		}
	}
	r.calls = append(r.calls, append([]string{name}, args...))
	addrs := r.addrs
	r.mu.Unlock()
	if name != "tofu" {
		return nil
	}
	switch args[0] {
	case "version":
		io.WriteString(out, `{"terraform_version":"1.13.1"}`)
	case "apply":
		for _, a := range addrs {
			typ, _, _ := strings.Cut(a, ".")
			fmt.Fprintf(out, `{"type":"planned_change","change":{"action":"create","resource":{"addr":%q,"resource_type":%q}}}`+"\n", a, typ)
		}
		for _, a := range addrs {
			typ, _, _ := strings.Cut(a, ".")
			fmt.Fprintf(out, `{"type":"apply_start","hook":{"resource":{"addr":%q,"resource_type":%q}}}`+"\n", a, typ)
			fmt.Fprintf(out, `{"type":"apply_complete","hook":{"resource":{"addr":%q,"resource_type":%q},"elapsed_seconds":0.5}}`+"\n", a, typ)
		}
	case "output":
		fmt.Fprint(out, `{"sqs_queue_jobs_url":{"value":"http://localhost:4566/000000000000/jobs"}}`)
	}
	return nil
}

func (r *labRunner) count(name, sub string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, c := range r.calls {
		if c[0] == name && len(c) > 1 && c[1] == sub {
			n++
		}
	}
	return n
}

func queueDoc() core.CanvasDocument {
	return core.CanvasDocument{Nodes: []core.CanvasNode{
		{ID: "jobs", Type: core.NodeTypeQueueStream, Label: "Jobs", Capability: map[string]string{}, ServiceID: "aws_sqs_queue"},
	}}
}

func newService(t *testing.T, doc core.CanvasDocument) (*pipeline.Service, *labRunner) {
	t.Helper()
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate.Generate(doc, reg)
	if err != nil {
		t.Fatal(err)
	}
	r := &labRunner{addrs: b.Addresses}
	s := &pipeline.Service{Debounce: 30 * time.Millisecond, LastWord: time.Millisecond, BuildRunner: nil, RunRunner: &dockerOK{}}
	s.NewLab = func(runID string, emit func(locallab.Event)) *locallab.Lab {
		l := locallab.NewLab(runID, emit)
		l.Runner, l.Port, l.StartTimeout = r, fakeFloci(t), 5*time.Second
		return l
	}
	t.Cleanup(func() { s.Close(context.Background()) })
	return s, r
}

type dockerOK struct{}

func (dockerOK) Run(ctx context.Context, _ string, _ []string, out io.Writer, _ string, args ...string) error {
	if slices.Contains(args, pipeline.CurlImage) {
		return pipeline.Curl(ctx, out, args)
	}
	return nil
}

// wait polls the log until pred holds for the events so far.
func wait(t *testing.T, s *pipeline.Service, id string, pred func([]locallab.Event) bool) []locallab.Event {
	t.Helper()
	var all []locallab.Event
	after := 0
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		resp := s.Events(context.Background(), id, after, 500*time.Millisecond)
		all = append(all, resp.Events...)
		after = resp.Next
		if pred(all) {
			return all
		}
	}
	t.Fatalf("timed out; saw phases %v", phases(all))
	return nil
}

func phases(evs []locallab.Event) []string {
	var out []string
	for _, e := range evs {
		out = append(out, string(e.Phase))
	}
	return out
}

func has(evs []locallab.Event, p locallab.Phase) bool {
	for _, e := range evs {
		if e.Phase == p {
			return true
		}
	}
	return false
}

func TestService_SubmitRunsTheLab_AndStreamsOneOrderedReplayableLog(t *testing.T) {
	s, _ := newService(t, queueDoc())
	if err := s.Submit("s1", pipeline.SubmitRequest{Canvas: queueDoc()}); err != nil {
		t.Fatal(err)
	}
	evs := wait(t, s, "s1", func(e []locallab.Event) bool { return has(e, locallab.PhaseReady) })

	for i, e := range evs {
		if e.Seq != i+1 {
			t.Fatalf("event %d has seq %d; the log must be contiguous", i, e.Seq)
		}
	}
	steps := map[locallab.Step]bool{}
	for _, e := range evs {
		if e.StepStatus == locallab.StepRunning || e.StepStatus == locallab.StepSkipped {
			steps[e.Step] = true
		}
	}
	for _, want := range []locallab.Step{locallab.StepPrepare, locallab.StepStart, locallab.StepCreate, locallab.StepBuild, locallab.StepConnect} {
		if !steps[want] {
			t.Errorf("no event started or skipped step %s", want)
		}
	}
	if !has(evs, locallab.PhasePlanned) || !has(evs, locallab.PhaseApplied) {
		t.Errorf("phases %v lack planned/applied", phases(evs))
	}
	if st := s.State("s1"); !st.HasEnvironment || string(st.Outputs["sqs_queue_jobs_url"]) == "" {
		t.Errorf("state = %+v; want an environment with its outputs", st)
	}

	// Replay: asking from 0 again returns the same history; asking from the end returns nothing.
	again := s.Events(context.Background(), "s1", 0, 0)
	if len(again.Events) < len(evs) || again.Events[0].Seq != 1 {
		t.Errorf("replay returned %d events, want at least %d from seq 1", len(again.Events), len(evs))
	}
	tail := s.Events(context.Background(), "s1", evs[len(evs)-1].Seq, 0)
	if len(tail.Events) != 0 || tail.Next != evs[len(evs)-1].Seq {
		t.Errorf("tail = %+v; want no new events and the cursor unchanged", tail)
	}
}

func TestService_LongPollWakesOnNews_UnknownSessionsAreGoneAtOnce_AndSessionsAreIsolated(t *testing.T) {
	s, _ := newService(t, queueDoc())

	// A session that does not exist is reported gone immediately, not waited for.
	start := time.Now()
	if r := s.Events(context.Background(), "nope", 0, 5*time.Second); !r.Gone || time.Since(start) > time.Second {
		t.Errorf("unknown session = %+v after %v; want gone at once", r, time.Since(start))
	}

	// A poll that is already waiting is woken by the first event, well before its timeout.
	if err := s.Submit("a", pipeline.SubmitRequest{Canvas: queueDoc()}); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	r := s.Events(context.Background(), "a", 0, 10*time.Second)
	if len(r.Events) == 0 || time.Since(start) > 5*time.Second {
		t.Errorf("long poll returned %d events after %v; want it woken by the first event", len(r.Events), time.Since(start))
	}
	wait(t, s, "a", func(e []locallab.Event) bool { return has(e, locallab.PhaseReady) })
	if got := s.Events(context.Background(), "b", 0, 0); !got.Gone || len(got.Events) != 0 {
		t.Errorf("session b saw session a's events: %+v", got)
	}
}

func TestService_BadDesignsAreRefusedBeforeAnythingStarts(t *testing.T) {
	s, r := newService(t, queueDoc())
	token := "ghp_PLANTEDservicetoken1234567890"
	linked := queueDoc()
	linked.Nodes = append(linked.Nodes, core.CanvasNode{ID: "app", Type: core.NodeTypeCompute, Label: "App",
		AppLink: &core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "github", Repo: "https://x:" + token + "@github.com/a/b"}, Dockerfile: "Dockerfile"}})
	for name, req := range map[string]pipeline.SubmitRequest{
		"a credential in an app link": {Canvas: linked},
		"an AWS endpoint":             {Canvas: queueDoc(), ExternalEndpoint: "https://sqs.us-east-1.amazonaws.com:443"},
		"nothing buildable":           {Canvas: core.CanvasDocument{Nodes: []core.CanvasNode{{ID: "d", Type: core.NodeTypeDNS, Label: "DNS"}}}},
	} {
		err := s.Submit("bad", req)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if strings.Contains(err.Error(), token) {
			t.Errorf("%s: the error repeats the credential: %v", name, err)
		}
	}
	if got := s.Events(context.Background(), "bad", 0, 0); !got.Gone {
		t.Error("a refused design still created a session")
	}
	time.Sleep(100 * time.Millisecond)
	if len(r.calls) != 0 {
		t.Errorf("commands ran for refused designs: %v", r.calls)
	}
	if err := s.Submit("../etc", pipeline.SubmitRequest{Canvas: queueDoc()}); err == nil {
		t.Error("a path-like session id was accepted")
	}
}

func TestService_StopTearsDownAndForgetsTheSession(t *testing.T) {
	s, r := newService(t, queueDoc())
	if err := s.Submit("s", pipeline.SubmitRequest{Canvas: queueDoc()}); err != nil {
		t.Fatal(err)
	}
	wait(t, s, "s", func(e []locallab.Event) bool { return has(e, locallab.PhaseReady) })
	if err := s.Stop(context.Background(), "s"); err != nil {
		t.Fatal(err)
	}
	if r.count("docker", "rm") != 1 {
		t.Errorf("rm=%d; want the environment torn down", r.count("docker", "rm"))
	}
	if st := s.State("s"); st.HasEnvironment {
		t.Error("state still reports an environment")
	}
	if got := s.Events(context.Background(), "s", 0, 0); !got.Gone {
		t.Error("the session is still there after Stop")
	}
	if err := s.Stop(context.Background(), "s"); err != nil {
		t.Errorf("a second Stop failed: %v", err)
	}
}

// assessd follows an environment and is busy for a moment between two questions. When the runner ends, its last answer has to be
// that the environment is gone: nobody is there afterwards, and the page would go on to show it as running.
func TestService_CloseWaitsUntilWhoFollowsHasHeardTheEnd(t *testing.T) {
	s, _ := newService(t, queueDoc())
	s.LastWord = 0 // as the product has it
	if err := s.Submit("s", pipeline.SubmitRequest{Canvas: queueDoc()}); err != nil {
		t.Fatal(err)
	}
	evs := wait(t, s, "s", func(e []locallab.Event) bool { return has(e, locallab.PhaseReady) })
	after, heard := evs[len(evs)-1].Seq, make(chan struct{})
	asked := make(chan struct{})
	go func() {
		close(asked)
		for {
			got := s.Events(context.Background(), "s", after, 20*time.Second)
			if got.Gone {
				close(heard)
				return
			}
			after = got.Next
			time.Sleep(300 * time.Millisecond)
		}
	}()
	<-asked
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-heard:
	case <-time.After(50 * time.Millisecond): // only for the goroutine to go on
		t.Error("the runner ends before it said that the environment is gone")
	}
}

// Nobody may be there any more: then it ends all the same, and soon.
func TestService_CloseDoesNotWaitForWhoIsGone(t *testing.T) {
	s, _ := newService(t, queueDoc())
	s.LastWord = 200 * time.Millisecond
	if err := s.Submit("s", pipeline.SubmitRequest{Canvas: queueDoc()}); err != nil {
		t.Fatal(err)
	}
	wait(t, s, "s", func(e []locallab.Event) bool { return has(e, locallab.PhaseReady) })
	start := time.Now()
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 200*time.Millisecond || d > 5*time.Second {
		t.Errorf("it took %s", d)
	}
}

func TestService_HTTP_RequiresTheRunnerHeaderAndJSON_AndRoundTrips(t *testing.T) {
	s, _ := newService(t, queueDoc())
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	body, _ := json.Marshal(pipeline.SubmitRequest{Canvas: queueDoc()})
	do := func(method, path, ct, header string, b []byte) *http.Response {
		req, _ := http.NewRequest(method, srv.URL+path, bytes.NewReader(b))
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		if header != "" {
			req.Header.Set(locallab.RunnerHeader, header)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	if c := do("PUT", "/v1/local/sessions/h/design", "application/json", "", body).StatusCode; c != 403 {
		t.Errorf("no header = %d, want 403", c)
	}
	if c := do("PUT", "/v1/local/sessions/h/design", "text/plain", "1", body).StatusCode; c != 415 {
		t.Errorf("text/plain = %d, want 415", c)
	}
	if c := do("PUT", "/v1/local/sessions/..%2Fx/design", "application/json", "1", body).StatusCode; c == 202 {
		t.Error("a path-like session id was accepted over HTTP")
	}
	if c := do("PUT", "/v1/local/sessions/h/design", "application/json", "1", []byte("not json")).StatusCode; c != 400 {
		t.Errorf("bad body = %d, want 400", c)
	}
	if c := do("PUT", "/v1/local/sessions/h/design", "application/json", "1", body).StatusCode; c != 202 {
		t.Fatalf("a good design = %d, want 202", c)
	}
	wait(t, s, "h", func(e []locallab.Event) bool { return has(e, locallab.PhaseReady) })

	resp := do("GET", "/v1/local/sessions/h/events?after=0&waitMs=100", "", "1", nil)
	var er pipeline.EventsResponse
	if err := json.NewDecoder(resp.Body).Decode(&er); err != nil || len(er.Events) == 0 || er.Events[0].Seq != 1 {
		t.Errorf("events over HTTP: %v %+v", err, er)
	}
	if resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Error("the service sends CORS headers, which would let a web page call it")
	}
	var st pipeline.StateResponse
	json.NewDecoder(do("GET", "/v1/local/sessions/h/state", "", "1", nil).Body).Decode(&st)
	if !st.HasEnvironment {
		t.Errorf("state = %+v", st)
	}
	if c := do("POST", "/v1/local/sessions/h/stop", "application/json", "1", []byte("{}")).StatusCode; c != 200 {
		t.Errorf("stop = %d", c)
	}
}

// The needs of a build are asked without a session, and nothing is started to answer.
func TestService_HTTP_NeedsAsksAndStartsNothing(t *testing.T) {
	s, lab := newService(t, queueDoc())
	s.NeedsRunner = noDocker{}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ask := func(header, body string) (int, locallab.NeedsResult) {
		req, _ := http.NewRequest("POST", srv.URL+"/v1/local/needs", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if header != "" {
			req.Header.Set(locallab.RunnerHeader, header)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got locallab.NeedsResult
		if resp.StatusCode == 200 {
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
		}
		return resp.StatusCode, got
	}
	if c, _ := ask("", "{}"); c != 403 {
		t.Errorf("no header = %d, want 403", c)
	}
	if c, _ := ask("1", "nonsense"); c != 400 {
		t.Errorf("bad body = %d, want 400", c)
	}
	c, got := ask("1", `{"apps":false}`)
	if c != 200 || got.OS == "" || len(got.Needs) != 1 || got.Needs[0].Code != locallab.CodeDockerMissing {
		t.Errorf("needs = %d %+v; want docker_missing alone", c, got)
	}
	if len(lab.calls) != 0 {
		t.Errorf("the question started something: %v", lab.calls)
	}
}

type noDocker struct{}

func (noDocker) Run(_ context.Context, _ string, _ []string, _ io.Writer, name string, _ ...string) error {
	if name == "docker" {
		return exec.ErrNotFound
	}
	return nil
}

// A function with linked code is made from the image of that code, and the one without stays a stand-in. The person reads once why the
// code does not run as a function in the local AWS that Preflight starts.
func TestService_AFunctionWithCodeIsMadeFromItsImage(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	doc := queueDoc()
	for _, id := range []string{"mine", "other"} {
		doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: id, Type: core.NodeTypeCompute, Label: strings.ToUpper(id[:1]) + id[1:], ServiceID: "aws_lambda_function", Capability: map[string]string{}})
		doc.Edges = append(doc.Edges, core.CanvasEdge{ID: "jobs-" + id, Type: core.EdgeTypeRoutesTo, From: "jobs", To: id})
	}
	link := core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "local", Path: dir}, Dockerfile: "Dockerfile"}
	doc.Nodes[1].AppLink = &link
	s, r := newService(t, doc)
	s.BuildRunner = &dockerOK{}
	if err := s.Submit("s1", pipeline.SubmitRequest{Canvas: doc}); err != nil {
		t.Fatal(err)
	}
	evs := wait(t, s, "s1", func(e []locallab.Event) bool { return has(e, locallab.PhaseReady) })

	got := r.files["zz_preflight_locallab_function_override.tf"]
	if want := "image_uri = \"" + appbuild.ImageTag("mine", link) + "\""; !strings.Contains(got, want) || strings.Count(got, "resource ") != 1 {
		t.Errorf("the lab applied\n%s\nwant one function with %s", got, want)
	}
	var notices []string
	for _, e := range evs {
		if e.Phase == locallab.PhaseNotice {
			notices = append(notices, e.Message)
		}
	}
	if len(notices) != 2 || !strings.HasPrefix(notices[0], "No queue or stream starts Other in the local environment.") ||
		notices[1] != "Mine runs as a container and not as a function, because the local AWS that Preflight starts has no access to Docker. No queue or stream starts Mine, and the messages stay where they are." {
		t.Errorf("the person reads %q", notices)
	}
}
