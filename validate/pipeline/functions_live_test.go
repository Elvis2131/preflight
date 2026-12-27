package pipeline_test

// Live, end to end (ADR-007): linked code as a real function, and the same code where the server cannot run functions. Nothing is faked:
// a design is generated, applied with OpenTofu to a Floci server that somebody started, its images are built, and a message goes through
// a queue. Each test names the server it needs in a variable and is skipped without it. A server that can run functions has access to
// Docker, which is access to this whole computer, so nothing here starts one.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"preflight/core"
	"preflight/validate/locallab"
	"preflight/validate/pipeline"
)

const (
	liveSession = "fleetdev-functions-live"
	liveHandler = `import os
import boto3

sqs = boto3.client("sqs")

def handler(event, context):
    for r in event["Records"]:
        sqs.send_message(QueueUrl=os.environ["RESULTS_URL"], MessageBody="VERSION " + r["body"])
`
)

func liveServer(t *testing.T, variable string) string {
	t.Helper()
	endpoint := os.Getenv(variable)
	if endpoint == "" {
		t.Skip(variable + " not set (the address of a Floci server)")
	}
	for _, bin := range []string{"docker", "tofu"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not on PATH")
		}
	}
	return strings.TrimRight(endpoint, "/")
}

func liveApp(t *testing.T, files map[string]string) *core.CanvasAppLink {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "local", Path: dir}, Dockerfile: "Dockerfile"}
}

// liveDesign is a queue that starts a function, which answers in another queue, and a second function whose image is a plain web server.
func liveDesign(t *testing.T) core.CanvasDocument {
	node := func(id string, typ core.NodeType, service, label string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: typ, ServiceID: service, Label: label, Capability: map[string]string{}}
	}
	doc := core.CanvasDocument{Nodes: []core.CanvasNode{
		node("incoming", core.NodeTypeQueueStream, "aws_sqs_queue", "Fleetdev functions incoming"),
		node("results", core.NodeTypeQueueStream, "aws_sqs_queue", "Fleetdev functions results"),
		node("web", core.NodeTypeCompute, "aws_lambda_function", "Fleetdev functions web"),
		node("writer", core.NodeTypeCompute, "aws_lambda_function", "Fleetdev functions writer"),
	}, Edges: []core.CanvasEdge{
		{ID: "e1", Type: core.EdgeTypeRoutesTo, From: "incoming", To: "writer"},
		{ID: "e2", Type: core.EdgeTypeRoutesTo, From: "writer", To: "results"},
	}}
	doc.Nodes[2].AppLink = liveApp(t, map[string]string{"Dockerfile": "FROM python:3.14-alpine\nCMD [\"python\", \"-m\", \"http.server\", \"8080\"]\n"})
	doc.Nodes[3].AppLink = liveApp(t, map[string]string{"app.py": strings.Replace(liveHandler, "VERSION", "first", 1),
		"Dockerfile": "FROM public.ecr.aws/lambda/python:3.14\nCOPY app.py ${LAMBDA_TASK_ROOT}/\nCMD [\"app.handler\"]\n"})
	doc.Nodes[3].AppLink.EnvMap = map[string]string{"PREFLIGHT_QUEUE_FLEETDEV_FUNCTIONS_RESULTS_URL": "RESULTS_URL"}
	return doc
}

// liveRun builds doc on the server and gives the events of that build. Everything is taken away at the end of the test.
type liveRun struct {
	t        *testing.T
	endpoint string
	s        *pipeline.Service
	images   map[string]bool
	seen     int
}

func newLiveRun(t *testing.T, endpoint string) *liveRun {
	l := &liveRun{t: t, endpoint: endpoint, s: &pipeline.Service{Debounce: 50 * time.Millisecond}, images: map[string]bool{}}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := l.s.Close(ctx); err != nil {
			t.Errorf("not everything was taken away: %v", err)
		}
		for tag := range l.images {
			_ = exec.Command("docker", "image", "rm", tag).Run()
		}
	})
	return l
}

func (l *liveRun) build(doc core.CanvasDocument) []locallab.Event {
	l.t.Helper()
	if err := l.s.Submit(liveSession, pipeline.SubmitRequest{Canvas: doc, ExternalEndpoint: l.endpoint}); err != nil {
		l.t.Fatal(err)
	}
	var all []locallab.Event
	for end := time.Now().Add(8 * time.Minute); time.Now().Before(end); {
		resp := l.s.Events(context.Background(), liveSession, l.seen, 2*time.Second)
		l.seen = resp.Next
		for _, e := range resp.Events {
			all = append(all, e)
			if e.Image != "" {
				l.images[e.Image] = true
			}
			if e.Phase != locallab.PhasePlanned && e.Phase != locallab.PhaseApplying {
				l.t.Logf("%s %-14s %s %s", e.At.Format("15:04:05.0"), e.Phase, e.NodeID, e.Message)
			}
			if e.Error != nil && e.Phase != locallab.PhaseLeftOut {
				l.t.Fatalf("%s: %+v %+v", e.Phase, *e.Error, e.BoxErrors)
			}
			if e.Phase == locallab.PhaseReady {
				return all
			}
		}
	}
	l.t.Fatal("the build did not end")
	return nil
}

func (l *liveRun) sqs(action string, form url.Values) string {
	l.t.Helper()
	form.Set("Action", action)
	form.Set("Version", "2012-11-05")
	resp, err := http.PostForm(l.endpoint+"/", form)
	if err != nil {
		l.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func (l *liveRun) queue(name string) string {
	l.t.Helper()
	m := regexp.MustCompile(`<QueueUrl>([^<]*` + name + `)</QueueUrl>`).FindStringSubmatch(l.sqs("ListQueues", url.Values{}))
	if m == nil {
		l.t.Fatalf("there is no queue %s", name)
	}
	return m[1]
}

func said(evs []locallab.Event, text string) bool {
	for _, e := range evs {
		if strings.Contains(e.Message, text) {
			return true
		}
	}
	return false
}

// PREFLIGHT_FLOCI_WITH_DOCKER is the address of a Floci server that can start functions, for example http://localhost:4566.
func TestLive_LinkedCodeRunsAsAFunction(t *testing.T) {
	l := newLiveRun(t, liveServer(t, "PREFLIGHT_FLOCI_WITH_DOCKER"))
	doc := liveDesign(t)
	for i, version := range []string{"first", "second"} { // the second is built under the same tag
		app := strings.Replace(liveHandler, "VERSION", version, 1)
		if err := os.WriteFile(filepath.Join(doc.Nodes[3].AppLink.Source.Path, "app.py"), []byte(app), 0o644); err != nil {
			t.Fatal(err)
		}
		evs := l.build(doc)
		for _, want := range []string{"Fleetdev functions writer runs as a function and is started by Fleetdev functions incoming.",
			"Fleetdev functions web runs as a container and not as a function, because that takes an image that works with AWS Lambda.", "Fleetdev functions web is running"} {
			if !said(evs, want) {
				t.Errorf("build %d does not say %q", i+1, want)
			}
		}
		l.sqs("SendMessage", url.Values{"QueueUrl": {l.queue("incoming")}, "MessageBody": {"hello"}})
		got := ""
		for end := time.Now().Add(90 * time.Second); got == "" && time.Now().Before(end); time.Sleep(time.Second) {
			if m := regexp.MustCompile(`<Body>([^<]*)</Body>`).FindStringSubmatch(l.sqs("ReceiveMessage", url.Values{"QueueUrl": {l.queue("results")}})); m != nil {
				got = m[1]
			}
		}
		if want := version + " hello"; got != want {
			t.Fatalf("the function left %q in its queue, want %q", got, want)
		}
	}
	l.gone()
}

// PREFLIGHT_FLOCI_WITHOUT_DOCKER is the address of a Floci server that was started without access to Docker.
func TestLive_WhereTheServerRunsNoFunctionsTheCodeRunsInAContainer(t *testing.T) {
	l := newLiveRun(t, liveServer(t, "PREFLIGHT_FLOCI_WITHOUT_DOCKER"))
	evs := l.build(liveDesign(t))
	for _, want := range []string{"Fleetdev functions web and Fleetdev functions writer run as containers and not as functions, because your Floci server could not start a container for that. " +
		"No queue or stream starts Fleetdev functions writer, and the messages stay where they are.", "Fleetdev functions web is running", "Fleetdev functions writer is running"} {
		if !said(evs, want) {
			t.Errorf("nothing says %q", want)
		}
	}
	incoming := l.queue("incoming")
	l.sqs("SendMessage", url.Values{"QueueUrl": {incoming}, "MessageBody": {"hello"}})
	time.Sleep(3 * time.Second)
	if got := l.sqs("ReceiveMessage", url.Values{"QueueUrl": {incoming}}); !strings.Contains(got, "<Body>hello</Body>") {
		t.Errorf("the message is gone: %s", got)
	}
	l.gone()
}

// The same server, with one thing made up: that a function answers a call. All the rest is Floci's own answer: that it takes the image by
// its ID, the variables beside those it has, and the trigger. Whether code then runs is for the first test to show.
func TestLive_FlociTakesTheCodeTheVariablesAndTheTrigger(t *testing.T) {
	floci, err := url.Parse(liveServer(t, "PREFLIGHT_FLOCI_WITHOUT_DOCKER"))
	if err != nil {
		t.Fatal(err)
	}
	pass := httputil.NewSingleHostReverseProxy(floci)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/invocations") {
			w.Header().Set("X-Amz-Function-Error", "Unhandled")
			_, _ = io.WriteString(w, `{"errorType":"Runtime.ImportModuleError","errorMessage":"made up"}`)
			return
		}
		pass.ServeHTTP(w, r)
	}))
	defer srv.Close()
	l := newLiveRun(t, srv.URL)
	doc := liveDesign(t)
	doc.Nodes[2].AppLink = nil // the stand-in stays as it is beside a function with code
	evs := l.build(doc)
	if want := "Fleetdev functions writer runs as a function and is started by Fleetdev functions incoming."; !said(evs, want) {
		t.Errorf("nothing says %q", want)
	}
	name := regexp.MustCompile(`preflight-[a-z0-9_-]*writer`).FindString(l.get("/2015-03-31/functions"))
	got := l.get("/2015-03-31/functions/" + name)
	for _, want := range []string{`"ImageUri":"sha256:`, `"PackageType":"Image"`, `"Timeout":30`, `"MemorySize":512`, `"RESULTS_URL":"http`, `"PREFLIGHT_QUEUE_FLEETDEV_FUNCTIONS_RESULTS_URL":"http`} {
		if !strings.Contains(got, want) {
			t.Errorf("the function %s has no %s: %s", name, want, got)
		}
	}
	if strings.Contains(got, "AWS_") {
		t.Errorf("Preflight gave the function variables of AWS: %s", got)
	}
	if got := l.get("/2015-03-31/event-source-mappings?FunctionName=" + name); !strings.Contains(got, `"State":"Enabled"`) {
		t.Errorf("the trigger: %s", got)
	}
	l.gone()
	if got := l.get("/2015-03-31/event-source-mappings"); strings.Contains(got, name) {
		t.Errorf("the trigger is left: %s", got)
	}
}

func (l *liveRun) get(path string) string {
	l.t.Helper()
	resp, err := http.Get(l.endpoint + path)
	if err != nil {
		l.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// gone stops the environment and looks whether anything is left of it.
func (l *liveRun) gone() {
	l.t.Helper()
	if err := l.s.Stop(context.Background(), liveSession); err != nil {
		l.t.Errorf("stop: %v", err)
	}
	left := l.get("/2015-03-31/functions")
	for _, name := range []string{"preflight-ask-", "fleetdev"} {
		if strings.Contains(left, name) {
			l.t.Errorf("a function with %q in its name is left: %s", name, left)
		}
	}
	req, err := http.NewRequest(http.MethodPost, l.endpoint+"/", strings.NewReader("{}"))
	if err != nil {
		l.t.Fatal(err)
	}
	req.Header = http.Header{"Content-Type": {"application/x-amz-json-1.1"}, "X-Amz-Target": {"Logs_20140328.DescribeLogGroups"}}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	defer resp.Body.Close()
	if logs, _ := io.ReadAll(resp.Body); !strings.Contains(string(logs), "logGroups") || strings.Contains(string(logs), "preflight-ask-") {
		l.t.Errorf("the log of a question is left: %s", logs)
	}
	out, _ := exec.Command("docker", "ps", "-a", "--filter", "label=preflight.run", "--format", "{{.Names}}").Output()
	if strings.Contains(string(out), liveSession) {
		l.t.Errorf("containers are left: %s", out)
	}
}
