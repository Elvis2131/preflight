package pipeline

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/core"
	"preflight/generate"
	awsprovider "preflight/providers/aws"
	"preflight/validate/locallab"
	"preflight/validate/traffic"
)

// What Floci 2.2.0 answers to a call. The first was read from a Floci without access to Docker (2026-12-27). The second is what Docker says
// when an image has no program of its own (the same day), in the words that Floci's source puts around it. The others are from its source
// and from the runtime of AWS for Python.
const (
	saysNoDocker  = `{"errorMessage":"Failed to start Lambda container: java.net.SocketException: No such file or directory","errorType":"Lambda.InitError"}`
	saysNoProgram = `{"errorMessage":"Failed to start Lambda container: Status 400: {\"message\":\"failed to create task for container: exec: \\\"` + noSuchHandler + `\\\": executable file not found in $PATH\"}","errorType":"Lambda.InitError"}`
	saysTimedOut  = `{"errorMessage":"Task timed out after 20 seconds","errorType":"Function.TimedOut"}`
	saysEnded     = `{"errorMessage":"RequestId: 1 Error: Runtime exited with error: exit status 1","errorType":"Runtime.ExitError"}`
	saysNoHandler = `{"errorMessage":"Unable to import module 'preflight_ask': No module named 'preflight_ask'","errorType":"Runtime.ImportModuleError","stackTrace":[]}`
)

func TestReadAnswer(t *testing.T) {
	for _, c := range []struct {
		failed, body string
		want         verdict
	}{
		{"", `"ok"`, runs},
		{"Unhandled", saysNoHandler, runs},
		{"Unhandled", `{"errorType":"Runtime.HandlerNotFound","errorMessage":"x"}`, runs},
		{"Unhandled", saysNoDocker, noContainer},
		{"Unhandled", saysNoProgram, noLambdaImage},
		{"Unhandled", saysTimedOut, noAnswer},
		{"Unhandled", saysEnded, programEnded},
		{"Unhandled", `{"errorType":"Lambda.UnknownError","errorMessage":"x"}`, unclear},
		{"Unhandled", `{"errorType":"InvocationError","errorMessage":"x"}`, unclear},
		{"Unhandled", `{"errorType":"ContainerStopped","errorMessage":"Container stopped"}`, unclear},
		{"Unhandled", `<html>`, unclear},
		{"Unhandled", `{}`, unclear},
	} {
		if got, _ := readAnswer(c.failed, []byte(c.body)); got != c.want {
			t.Errorf("%s %s = %s, want %s", c.failed, c.body, got, c.want)
		}
	}
}

// localLambda is the Lambda API of a Floci server.
type localLambda struct {
	t       *testing.T
	answers map[string]string // image ID -> what a call to a function with it answers; "hang" for never
	then    map[string]string // the same for a function that has variables, where that is another answer
	sources map[string][]string
	refuse  string        // the request that is refused, as in calls
	slow    time.Duration // that making a function takes, also when the caller has gone

	mu        sync.Mutex
	functions map[string]map[string]string // name -> variables
	images    map[string]string
	on        map[string]bool // event source -> its trigger is on
	held      map[string]bool // functions that nothing can start
	logs      map[string]bool // of the functions that were started
	asked     []map[string]string
	calls     []string // without the reading ones
	hosts     []string // what the code of the person called the server
}

func newLocalLambda(t *testing.T, answers map[string]string) (*localLambda, string) {
	l := &localLambda{t: t, answers: answers, on: map[string]bool{}, held: map[string]bool{}, logs: map[string]bool{}, images: map[string]string{},
		functions: map[string]map[string]string{"preflight-writer": {"FROM_THE_DESIGN": "kept"}, "preflight-alert": nil},
		sources:   map[string][]string{"preflight-writer": {"positions-in"}, "preflight-alert": {"alerts"}}}
	srv := httptest.NewServer(l)
	t.Cleanup(srv.Close)
	return l, srv.URL
}

func (l *localLambda) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	target, service := r.Header.Get("X-Amz-Target"), "lambda"
	if target == sendTarget { // from the code of the person
		l.mu.Lock()
		l.hosts = append(l.hosts, r.Host)
		l.mu.Unlock()
		return
	}
	if target != "" {
		service = "logs"
	}
	if !strings.Contains(r.Header.Get("Authorization"), "Credential="+locallab.DummyAccessKey+"/20000101/us-east-1/"+service+"/aws4_request") {
		l.t.Errorf("%s %s carries %q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
	}
	var in struct {
		FunctionName, PackageType, ImageUri string
		Code                                struct{ ImageUri string }
		ImageConfig                         struct{ Command []string }
		Environment                         struct{ Variables map[string]string }
		Enabled                             bool
		MemorySize                          int
		ReservedConcurrentExecutions        *int
		LogGroupName                        string
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	path := strings.TrimPrefix(r.URL.Path, "/2015-03-31/")
	path = strings.TrimPrefix(path, "/2017-10-31/") // of the call about concurrency alone
	name := strings.Split(path+"//", "/")[1]
	l.mu.Lock()
	defer l.mu.Unlock()
	call := r.Method + " " + path
	if target != "" {
		name = strings.TrimPrefix(in.LogGroupName, "/aws/lambda/")
		call = target + " " + name
	}
	if in.Enabled {
		call += " on"
	}
	if strings.HasPrefix(name, "preflight-ask-") {
		call = strings.ReplaceAll(call, name, "ask")
	}
	if r.Method != http.MethodGet {
		l.calls = append(l.calls, strings.TrimSuffix(call, "/"))
	}
	if l.refuse != "" && strings.HasPrefix(call, l.refuse) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"message":"the disk is full","__type":"ServiceException"}`)
		return
	}
	switch {
	case target == "Logs_20140328.DeleteLogGroup":
		if !l.logs[in.LogGroupName] {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"__type":"ResourceNotFoundException","message":"The specified log group does not exist: x"}`)
		}
		delete(l.logs, in.LogGroupName)
	case path == "functions":
		if in.PackageType != "Image" || !reflect.DeepEqual(in.ImageConfig.Command, []string{noSuchHandler}) {
			l.t.Errorf("the function to ask is %+v; the person's own code could run", in)
		}
		if in.MemorySize != locallab.FunctionMemoryMB {
			l.t.Errorf("the function to ask has %d MB, and the one of the design %d", in.MemorySize, locallab.FunctionMemoryMB)
		}
		if l.slow > 0 {
			l.mu.Unlock()
			time.Sleep(l.slow)
			l.mu.Lock()
		}
		l.functions[in.FunctionName], l.images[in.FunctionName] = in.Environment.Variables, in.Code.ImageUri
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{}`)
	case strings.HasSuffix(path, "/invocations"):
		answer := l.answers[l.images[name]]
		if then := l.then[l.images[name]]; then != "" && len(l.functions[name]) > 0 {
			answer = then
		}
		l.asked = append(l.asked, l.functions[name])
		if !strings.Contains(answer, "Failed to start") {
			l.logs["/aws/lambda/"+name] = true
		}
		if answer == "hang" {
			_, _ = io.Copy(io.Discard, r.Body) // only then the server sees that the caller has gone
			l.mu.Unlock()
			<-r.Context().Done()
			l.mu.Lock()
			return
		}
		w.Header().Set("X-Amz-Function-Error", "Unhandled")
		_, _ = io.WriteString(w, answer)
	case r.Method == http.MethodDelete:
		delete(l.functions, name)
		w.WriteHeader(http.StatusNoContent)
	case strings.HasSuffix(path, "/concurrency") && strings.HasPrefix(r.URL.Path, "/2017-10-31/"):
		if in.ReservedConcurrentExecutions == nil || *in.ReservedConcurrentExecutions != 0 {
			l.t.Errorf("%s may run %v at once, want 0", name, in.ReservedConcurrentExecutions)
		}
		l.held[name] = true
		_, _ = io.WriteString(w, `{"ReservedConcurrentExecutions":0}`)
	case strings.HasSuffix(path, "/code"):
		l.images[name] = in.ImageUri
		_, _ = io.WriteString(w, `{}`)
	case strings.HasSuffix(path, "/configuration") && r.Method == http.MethodPut:
		l.functions[name] = in.Environment.Variables // all of them, as Floci does
		_, _ = io.WriteString(w, `{}`)
	case strings.HasSuffix(path, "/configuration"):
		_ = json.NewEncoder(w).Encode(map[string]any{"Environment": map[string]any{"Variables": l.functions[name]}})
	case path == "event-source-mappings":
		var out []map[string]string
		for _, s := range l.sources[r.URL.Query().Get("FunctionName")] {
			out = append(out, map[string]string{"UUID": s, "EventSourceArn": "arn:aws:sqs:us-east-1:000000000000:" + s, "State": "Disabled"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"EventSourceMappings": out})
	case strings.HasPrefix(path, "event-source-mappings/"):
		l.on[name] = in.Enabled
		w.WriteHeader(http.StatusAccepted)
		_, _ = fmt.Fprintf(w, `{"UUID":%q,"State":%q}`, name, map[bool]string{true: "Enabled", false: "Disabled"}[in.Enabled])
	default:
		l.t.Errorf("no such call: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}
}

// nothingLeft fails when a function that was made to ask is still there, or its log, or a trigger is on.
func (l *localLambda) nothingLeft() {
	l.t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	for name := range l.functions {
		if strings.HasPrefix(name, "preflight-ask-") {
			l.t.Errorf("%s is still there", name)
		}
	}
	for log := range l.logs {
		l.t.Errorf("the log %s is still there", log)
	}
	for source, on := range l.on {
		if on {
			l.t.Errorf("the trigger of %s is still on", source)
		}
	}
}

func (l *localLambda) count(call string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, c := range l.calls {
		if c == call {
			n++
		}
	}
	return n
}

// two functions that queues start, and an app that fills one of the queues.
func functionDesign(t *testing.T) (core.CanvasDocument, generate.Bundle) {
	t.Helper()
	node := func(id string, typ core.NodeType, service, label string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: typ, ServiceID: service, Label: label, Capability: map[string]string{}}
	}
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			node("alert", core.NodeTypeCompute, "aws_lambda_function", "Alert handler"),
			node("alerts", core.NodeTypeQueueStream, "aws_sqs_queue", "Alerts"),
			node("api", core.NodeTypeCompute, "aws_instance", "Trips API"),
			node("incoming", core.NodeTypeQueueStream, "aws_sqs_queue", "Incoming positions"),
			node("table", core.NodeTypeManagedDatabase, "aws_dynamodb_table", "Positions"),
			node("writer", core.NodeTypeCompute, "aws_lambda_function", "Position writer"),
		},
		Edges: []core.CanvasEdge{
			{ID: "e1", Type: core.EdgeTypeRoutesTo, From: "incoming", To: "writer"},
			{ID: "e2", Type: core.EdgeTypeReadsWrites, From: "writer", To: "table"},
			{ID: "e3", Type: core.EdgeTypeRoutesTo, From: "alerts", To: "alert"},
			{ID: "e4", Type: core.EdgeTypeRoutesTo, From: "api", To: "incoming"},
			{ID: "e5", Type: core.EdgeTypeRoutesTo, From: "api", To: "alert"},
		},
	}
	for i := range doc.Nodes {
		if doc.Nodes[i].Type == core.NodeTypeCompute {
			doc.Nodes[i].AppLink = link(appDir(t))
		}
	}
	for i, n := range doc.Nodes {
		if n.ID == "writer" {
			doc.Nodes[i].AppLink.EnvMap = map[string]string{"PREFLIGHT_TABLE_POSITIONS_NAME": "POSITIONS_TABLE"}
		}
	}
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate.Generate(doc, reg)
	if err != nil {
		t.Fatal(err)
	}
	return doc, b
}

// functionStage is a stage for functionDesign with a server of the person's own, or with Preflight's when endpoint is "".
func functionStage(t *testing.T, endpoint string) (*AppsStage, locallab.StageEnv, *fake, **LiveEnv) {
	t.Helper()
	doc, b := functionDesign(t)
	res := func(node string) string { _, name, _ := strings.Cut(b.Addresses[node], "."); return name }
	build := &fake{fn: func(r run, out io.Writer) error {
		if len(r.args) > 1 && r.args[0] == "image" && r.args[1] == "inspect" {
			tag, _, _ := strings.Cut(strings.TrimPrefix(r.args[len(r.args)-1], "preflight-app-"), ":")
			_, _ = fmt.Fprintf(out, "sha256:%s\n", tag)
		}
		return nil
	}}
	rt := &fake{}
	s := stage(t, doc, b, build, rt)
	live := new(*LiveEnv)
	s.OnLive = func(l *LiveEnv) { *live = l }
	s.patience = 5 * time.Second
	s.HostOS = "darwin" // on Linux it asks Docker which kind it is, wherever these tests run
	value := func(s string) json.RawMessage { v, _ := json.Marshal(s); return v }
	e := locallab.StageEnv{Generation: 1, Lab: &locallab.Lab{RunID: "r-1"}, Container: "preflight-locallab-r-1", Result: &locallab.Result{Endpoint: cmp.Or(endpoint, "http://127.0.0.1:1"),
		Outputs: map[string]json.RawMessage{
			"lambda_function_" + res("writer") + "_function_name": value("preflight-writer"),
			"lambda_function_" + res("alert") + "_function_name":  value("preflight-alert"),
			"sqs_queue_" + res("incoming") + "_url":               value("http://floci:4566/000000000000/positions-in"),
			"sqs_queue_" + res("alerts") + "_url":                 value("http://localhost:4566/000000000000/alerts"),
			"dynamodb_table_" + res("table") + "_name":            value("positions"),
		}}}
	if endpoint != "" {
		e.ExternalEndpoint, e.Container = endpoint, ""
	}
	return s, e, rt, live
}

func say(evs []locallab.Event, phase locallab.Phase) []string {
	var out []string
	for _, e := range evs {
		if e.Phase == phase {
			out = append(out, strings.TrimSpace(e.NodeID+" "+e.Message))
		}
	}
	return out
}

func started(rt *fake) []string {
	var out []string
	for _, c := range rt.calls {
		if c.name == "docker" && c.args[0] == "run" {
			for _, a := range c.args {
				if node, ok := strings.CutPrefix(a, "preflight.node="); ok {
					out = append(out, node)
				}
			}
		}
	}
	return out
}

func TestFunctions_RunWhereTheServerCan(t *testing.T) {
	l, url := newLocalLambda(t, map[string]string{"sha256:writer": saysNoHandler, "sha256:alert": saysNoHandler})
	s, e, rt, live := functionStage(t, url)
	rt.fn = func(r run, _ io.Writer) error { // the app is started before anything can call it
		l.mu.Lock()
		defer l.mu.Unlock()
		if r.args[0] == "run" && len(l.on) > 0 {
			t.Errorf("a trigger is on before %v", r.args)
		}
		return nil
	}
	var r traffic.Running
	s.onRunning = func(got traffic.Running) { r = got }
	var calls heard
	s.onCall = calls.add
	emit, evs := collect()
	stop, err := s.Run(context.Background(), e, emit)
	if err != nil {
		t.Fatal(err)
	}

	if got := started(rt); !reflect.DeepEqual(got, []string{"api"}) {
		t.Errorf("containers for %v; want one for the app and none for the functions", got)
	}
	want := []string{"api Trips API is running", "alert Alert handler runs as a function and is started by Alerts.",
		"writer Position writer runs as a function and is started by Incoming positions.", "Your apps are running and connected"}
	if got := say(*evs, locallab.PhaseAppRunning); !reflect.DeepEqual(got, want) {
		t.Errorf("the person reads\n%q\nwant\n%q", got, want)
	}
	if got := say(*evs, locallab.PhaseNotice); got != nil {
		t.Errorf("notices %q; there is nothing to say", got)
	}
	// Each has an address of its own for the local AWS, so that it is known whose calls come there, also in the address of a queue. It is an
	// IP address, or code that uses S3 would look for "bucket.host.docker.internal". No question had one.
	own := l.functions["preflight-writer"]["AWS_ENDPOINT_URL"]
	wantVars := map[string]string{"FROM_THE_DESIGN": "kept", "PREFLIGHT_TABLE_POSITIONS_NAME": "positions", "POSITIONS_TABLE": "positions",
		"AWS_ENDPOINT_URL": own, "PREFLIGHT_QUEUE_INCOMING_POSITIONS_URL": own + "/000000000000/positions-in"}
	if got := l.functions["preflight-writer"]; !reflect.DeepEqual(got, wantVars) {
		t.Errorf("variables of the function = %v\nwant %v", got, wantVars)
	}
	for _, name := range []string{"preflight-writer", "preflight-alert"} {
		at := l.functions[name]["AWS_ENDPOINT_URL"]
		if !strings.HasPrefix(at, "http://"+containerIP+":") || portOf(at) == portOf(url) {
			t.Errorf("%s finds the local AWS at %q", name, at)
		}
		send(t, strings.Replace(at, containerIP, "127.0.0.1", 1), strings.TrimPrefix(at, "http://"))
	}
	if at := strings.Replace(strings.TrimPrefix(url, "http://"), "127.0.0.1", "host.docker.internal", 1); !slices.Equal(l.hosts, []string{at, at}) {
		t.Errorf("the server was asked as %q, want %q", l.hosts, at)
	}
	if got := calls.all(); len(got) != 2 || got[0].From != "writer" || got[1].From != "alert" {
		t.Errorf("calls = %+v", got)
	}
	if !reflect.DeepEqual(r.Functions, map[string]string{"writer": "preflight-writer", "alert": "preflight-alert"}) || !r.Covered["writer"] || !r.Covered["alert"] || !r.Covered["api"] || r.Unseen != nil ||
		!reflect.DeepEqual(r.StartedBy, (*live).Functions) || !reflect.DeepEqual(r.Containers, (*live).Containers) {
		t.Errorf("the watch was told %+v", r)
	}
	for _, vars := range l.asked {
		if vars["AWS_ENDPOINT_URL"] != "" {
			t.Errorf("a question was asked with %v", vars)
		}
	}
	if l.images["preflight-writer"] != "sha256:writer" || l.images["preflight-alert"] != "sha256:alert" {
		t.Errorf("images = %v; want the ones that were just built, by ID", l.images)
	}
	log := strings.Join(say(*evs, locallab.PhaseAppLog), "\n")
	for _, w := range []string{"is an address with localhost", "Alert handler is configured locally but nothing runs behind it"} {
		if strings.Contains(log, w) {
			t.Errorf("a function that runs is said to have a problem: %q\n%s", w, log)
		}
	}
	if !l.on["alerts"] || !l.on["positions-in"] {
		t.Errorf("triggers on: %v", l.on)
	}
	if got := (*live).Functions; !reflect.DeepEqual(got, map[string][]string{"alert": {"alerts"}, "writer": {"incoming"}}) || len((*live).Containers) != 1 {
		t.Errorf("live = %+v %+v", got, (*live).Containers)
	}
	if got := (*live).noApp("writer"); !strings.Contains(got.Error(), "runs as a function here") {
		t.Errorf("a load test on a function says %q", got)
	}

	stop(context.Background())
	l.nothingLeft()
}

// The IP address of this computer is not always known, and a container cannot always reach Preflight.
func TestFunctions_TheAddressTheyGet(t *testing.T) {
	const alerts, says = "/000000000000/alerts", "alert PREFLIGHT_QUEUE_ALERTS_URL is an address with localhost"
	for name, c := range map[string]struct {
		noWay bool
		ip    string // that the container says it reached
		at    string // what the address starts with, "" when they get none of their own
		queue string
	}{
		"by IP":                              {at: "http://" + containerIP + ":"},
		"by name, as there is no IP":         {ip: "0.0.0.0", at: "http://host.docker.internal:"},
		"by name, as the IP is no local one": {ip: "203.0.113.7", at: "http://host.docker.internal:"},
		"by name, as it is IPv6":             {ip: "fdc4:f303:9324::254", at: "http://host.docker.internal:"},
		"none":                               {noWay: true, queue: "http://localhost:4566" + alerts},
	} {
		t.Run(name, func(t *testing.T) {
			l, url := newLocalLambda(t, map[string]string{"sha256:writer": saysNoHandler, "sha256:alert": saysNoHandler})
			s, e, rt, _ := functionStage(t, url)
			rt.noWay, rt.at = c.noWay, c.ip
			emit, evs := collect()
			stop, err := s.Run(context.Background(), e, emit)
			if err != nil {
				t.Fatal(err)
			}
			defer stop(context.Background())
			vars := l.functions["preflight-alert"]
			own := vars["AWS_ENDPOINT_URL"]
			if (c.at == "") != (own == "") || !strings.HasPrefix(own, c.at) {
				t.Errorf("the function finds the local AWS at %q, want %q", own, c.at)
			}
			if want := cmp.Or(c.queue, own+alerts); vars["PREFLIGHT_QUEUE_ALERTS_URL"] != want {
				t.Errorf("the queue is at %q, want %q", vars["PREFLIGHT_QUEUE_ALERTS_URL"], want)
			}
			if log := strings.Join(say(*evs, locallab.PhaseAppLog), "\n"); strings.Contains(log, says) != (own == "") {
				t.Errorf("the person reads\n%s", log)
			}
		})
	}
}

// Without a network of containers there is nothing for Docker to do after the build.
func TestFunctions_OnlyFunctions_StartNoContainer(t *testing.T) {
	l, url := newLocalLambda(t, map[string]string{"sha256:writer": saysNoHandler, "sha256:alert": saysNoHandler})
	s, e, rt, live := functionStage(t, url)
	for i := range s.Doc.Nodes {
		if s.Doc.Nodes[i].ID == "api" {
			s.Doc.Nodes[i].AppLink = nil
		}
	}
	emit, evs := collect()
	stop, err := s.Run(context.Background(), e, emit)
	if err != nil {
		t.Fatal(err)
	}
	stop(context.Background())
	if len(rt.calls) != 0 || (*live).Network != "" {
		t.Errorf("docker was asked for %v", rt.calls)
	}
	if last := (*evs)[len(*evs)-1]; last.StepStatus != locallab.StepDone {
		t.Errorf("the last event is %+v", last)
	}
	l.nothingLeft()
}

// Where it does not run, everything is as it was before: a container each, no trigger, and a sentence that says why.
func TestFunctions_RunAsContainersWhereTheServerCannot(t *testing.T) {
	both := "Alert handler and Position writer run as containers and not as functions, because "
	stay := " No queue or stream starts Alert handler and Position writer, and the messages stay where they are."
	bothHeld := []string{"preflight-alert", "preflight-writer"}
	for _, c := range []struct {
		name    string
		answers map[string]string
		refuse  string
		managed bool
		asked   int
		held    []string // what the server is told not to start
		notices []string
		running []string
	}{
		{name: "the Floci that Preflight starts is not asked", managed: true,
			notices: []string{both + "the local AWS that Preflight starts has no access to Docker." + stay}, running: []string{"alert", "api", "writer"}},
		{name: "a server without Docker is asked once", answers: map[string]string{"sha256:alert": saysNoDocker, "sha256:writer": saysNoHandler}, asked: 1, held: bothHeld,
			notices: []string{both + "your Floci server could not start a container for that." + stay}, running: []string{"alert", "api", "writer"}},
		{name: "one image is not for Lambda", answers: map[string]string{"sha256:alert": saysNoProgram, "sha256:writer": saysNoHandler}, asked: 2, held: []string{"preflight-alert"},
			notices: []string{"Alert handler runs as a container and not as a function, because that takes an image that works with AWS Lambda. No queue or stream starts Alert handler, and the messages stay where they are."},
			running: []string{"alert", "api"}},
		{name: "a program that never asks for work, or is slow", answers: map[string]string{"sha256:alert": saysTimedOut, "sha256:writer": saysTimedOut}, asked: 2, held: bothHeld,
			notices: []string{both + "a test call got no answer within 20 seconds." + stay}, running: []string{"alert", "api", "writer"}},
		{name: "a program that ends, with its variables too", answers: map[string]string{"sha256:alert": saysEnded, "sha256:writer": saysEnded}, asked: 4, held: bothHeld,
			notices: []string{both + "a test call got no answer before the program ended." + stay}, running: []string{"alert", "api", "writer"}},
		{name: "an answer nobody knows is no yes", answers: map[string]string{"sha256:alert": `<html>`, "sha256:writer": saysNoHandler}, asked: 1, held: bothHeld,
			notices: []string{both + "your Floci server gave no clear answer whether it can run functions." + stay}, running: []string{"alert", "api", "writer"}},
		{name: "a server that hangs", answers: map[string]string{"sha256:alert": "hang", "sha256:writer": saysNoHandler}, asked: 1, held: bothHeld,
			notices: []string{both + "your Floci server gave no clear answer whether it can run functions." + stay}, running: []string{"alert", "api", "writer"}},
		{name: "a server that refuses", refuse: "POST functions", held: bothHeld,
			notices: []string{both + "your Floci server gave no clear answer whether it can run functions." + stay}, running: []string{"alert", "api", "writer"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, url := newLocalLambda(t, c.answers)
			l.refuse = c.refuse
			if c.managed {
				url = ""
			}
			s, e, rt, live := functionStage(t, url)
			if c.answers["sha256:alert"] == "hang" {
				s.patience = 100 * time.Millisecond
			}
			emit, evs := collect()
			stop, err := s.Run(context.Background(), e, emit)
			if err != nil {
				t.Fatal(err)
			}
			if got := say(*evs, locallab.PhaseNotice); !reflect.DeepEqual(got, c.notices) {
				t.Errorf("the person reads\n%q\nwant\n%q", got, c.notices)
			}
			got := slices.Sorted(maps.Keys((*live).Containers))
			if !reflect.DeepEqual(got, c.running) || !reflect.DeepEqual(started(rt), c.running) {
				t.Errorf("containers for %v, want %v", got, c.running)
			}
			if got := strings.Join(say(*evs, locallab.PhaseAppLog), "\n"); !strings.Contains(got, "Alert handler is configured locally but nothing runs behind it") {
				t.Errorf("nothing says that the app cannot call the function:\n%s", got)
			}
			if n := l.count("POST functions/ask/invocations"); n != c.asked {
				t.Errorf("asked %d times, want %d", n, c.asked)
			}
			if c.managed && len(l.calls) > 0 {
				t.Errorf("Preflight's own Floci was asked: %v", l.calls)
			}
			if l.on["alerts"] {
				t.Error("a trigger is on for a function that does not run: it takes messages away")
			}
			if got := slices.Sorted(maps.Keys(l.held)); !slices.Equal(got, c.held) {
				t.Errorf("the server is kept from starting %v, want %v", got, c.held)
			}
			if got := strings.Join(say(*evs, locallab.PhaseAppLog), "\n"); strings.Contains(got, "could not remove") { // a function that never started has no log
				t.Errorf("the person reads that something is left:\n%s", got)
			}
			stop(context.Background())
			l.nothingLeft()
		})
	}
}

// A function that cannot be set up fails the build on its box, as an app that does not start does, and nothing stays half switched on.
func TestFunctions_OneThatFailsFailsTheBuild(t *testing.T) {
	for _, c := range []struct {
		refuse, node, says string
		missing            bool
		containers         int
	}{
		{refuse: "PUT functions/preflight-alert/code", node: "alert", says: "The function did not get its code: the local AWS answered 500: the disk is full"},
		{refuse: "PUT functions/preflight-writer/configuration", node: "writer", says: "The function did not get its variables: the local AWS answered 500: the disk is full"},
		{refuse: "PUT event-source-mappings/positions-in on", node: "writer", containers: 1,
			says: "What starts the function could not be switched on: arn:aws:sqs:us-east-1:000000000000:positions-in: the local AWS answered 500: the disk is full"},
		{missing: true, node: "writer", containers: 1, says: "What starts the function could not be switched on: the design has 1 for it, and the local AWS has 0"},
	} {
		t.Run(c.says, func(t *testing.T) {
			l, url := newLocalLambda(t, map[string]string{"sha256:writer": saysNoHandler, "sha256:alert": saysNoHandler})
			l.refuse = c.refuse
			if c.missing {
				l.sources["preflight-writer"] = nil
			}
			s, e, rt, live := functionStage(t, url)
			emit, evs := collect()
			stop, err := s.Run(context.Background(), e, emit)
			if err == nil || stop != nil {
				t.Fatal("the build went on")
			}
			last := (*evs)[len(*evs)-1]
			if last.Phase != locallab.PhaseAppFailed || last.NodeID != c.node || last.Error == nil || last.Error.Code != codeFunctionFailed || last.Error.Detail != c.says {
				t.Errorf("the last event is %+v %+v", last, last.Error)
			}
			for _, r := range say(*evs, locallab.PhaseAppRunning) {
				if strings.Contains(r, "function") {
					t.Errorf("it was said that %q", r)
				}
			}
			if *live != nil {
				t.Error("an environment that failed can be used")
			}
			if len(started(rt)) != c.containers || rt.count("docker", "rm") != c.containers {
				t.Errorf("%d containers started, %d removed; want %d", len(started(rt)), rt.count("docker", "rm"), c.containers)
			}
			l.nothingLeft()
		})
	}
}

// A function that was made to ask and could not be removed is named, and so is its log: the person has to know what is on their server.
func TestFunctions_WhatIsLeftOfAskingIsSaid(t *testing.T) {
	for refuse, want := range map[string]string{
		"DELETE functions/ask":         "writer Preflight made the function preflight-ask-",
		"Logs_20140328.DeleteLogGroup": "writer Preflight could not remove the log /aws/lambda/preflight-ask-",
	} {
		l, url := newLocalLambda(t, map[string]string{"sha256:writer": saysNoHandler, "sha256:alert": saysNoHandler})
		l.refuse = refuse
		s, e, _, _ := functionStage(t, url)
		emit, evs := collect()
		if _, err := s.Run(context.Background(), e, emit); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(say(*evs, locallab.PhaseAppLog), "\n"); !strings.Contains(got, want) || !strings.Contains(got, ": the local AWS answered 500: the disk is full") {
			t.Errorf("nothing says that it is still there:\n%s", got)
		}
	}
}

func TestFunctions_OneThatNothingStartsRunsToo(t *testing.T) {
	l, url := newLocalLambda(t, map[string]string{"sha256:writer": saysNoHandler, "sha256:alert": saysNoHandler})
	s, e, _, _ := functionStage(t, url)
	s.Doc.Edges = nil
	reg, _ := awsprovider.Load()
	s.Bundle, _ = generate.Generate(s.Doc, reg)
	emit, evs := collect()
	if _, err := s.Run(context.Background(), e, emit); err != nil {
		t.Fatal(err)
	}
	if got := say(*evs, locallab.PhaseAppRunning); !slices.Contains(got, "writer Position writer runs as a function. No queue or stream starts it, but it can be called.") {
		t.Errorf("the person reads %q", got)
	}
	l.nothingLeft()
}

// An event bus starts a function by a rule, which is no trigger that Lambda has: nothing is switched on for it.
func TestFunctions_AnEventBusStartsOneToo(t *testing.T) {
	const (
		noImage     = "Position writer runs as a container and not as a function, because that takes an image that works with AWS Lambda. No queue or stream starts Position writer, and the messages stay where they are."
		noDocker    = "Alert handler and Position writer run as containers and not as functions, because your Floci server could not start a container for that. No queue or stream starts Alert handler and Position writer, and the messages stay where they are."
		concurrency = "PUT functions/preflight-writer/concurrency"
	)
	for _, c := range []struct {
		writer, refuse, phase, want string
		told                        int // the server, not to start it
	}{
		{writer: saysNoHandler, phase: "running", want: "writer Position writer runs as a function and is started by Incoming positions and Shop events."},
		{writer: saysNoProgram, phase: "notice", want: noImage + " An event that goes to Position writer does nothing there.", told: 1},
		{writer: saysNoProgram, refuse: concurrency, phase: "notice", told: 1,
			want: noImage + " For each event that goes to Position writer, your Floci server may start the code once more, without its variables."},
		{writer: saysNoDocker, phase: "notice", want: noDocker + " An event that goes to Position writer does nothing there.", told: 1}, // that image was never asked about
	} {
		alert := saysNoHandler
		if c.writer == saysNoDocker {
			alert = saysNoDocker
		}
		l, url := newLocalLambda(t, map[string]string{"sha256:writer": c.writer, "sha256:alert": alert})
		l.refuse = c.refuse
		s, e, _, _ := functionStage(t, url)
		s.Doc.Nodes = append(s.Doc.Nodes, core.CanvasNode{ID: "bus", Type: core.NodeTypeQueueStream, ServiceID: "aws_cloudwatch_event_bus", Label: "Shop events", Capability: map[string]string{}})
		s.Doc.Edges = append(s.Doc.Edges, core.CanvasEdge{ID: "e6", Type: core.EdgeTypeRoutesTo, From: "bus", To: "writer"})
		reg, _ := awsprovider.Load()
		s.Bundle, _ = generate.Generate(s.Doc, reg)
		emit, evs := collect()
		stop, err := s.Run(context.Background(), e, emit)
		if err != nil {
			t.Fatal(err)
		}
		phase := locallab.PhaseAppRunning
		if c.phase == "notice" {
			phase = locallab.PhaseNotice
		}
		if got := say(*evs, phase); !slices.Contains(got, c.want) {
			t.Errorf("the person reads\n%q\nwant\n%q", got, c.want)
		}
		if got := l.count(concurrency); got != c.told {
			t.Errorf("%s: the server was told %d times not to start it, want %d", c.want, got, c.told)
		}
		if got := strings.Join(say(*evs, locallab.PhaseAppLog), "\n"); c.refuse != "" && !strings.Contains(got, "writer Preflight could not keep your Floci server from starting Position writer: the local AWS answered 500: the disk is full") {
			t.Errorf("nothing says why:\n%s", got)
		}
		stop(context.Background())
		l.nothingLeft()
	}
}

// The question is asked while the infrastructure is being created, it ends with a build that is cancelled, and it leaves nothing.
func TestFunctions_ACancelledQuestionLeavesNothing(t *testing.T) {
	l, url := newLocalLambda(t, map[string]string{"sha256:writer": "hang", "sha256:alert": "hang"})
	s, e, _, _ := functionStage(t, url)
	ctx, cancel := context.WithCancel(context.Background())
	wait := s.Prepare(ctx, e)
	waitFor(t, func() bool { return l.count("POST functions/ask/invocations") > 0 })
	cancel()
	done := make(chan struct{})
	go func() { wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("it goes on asking")
	}
	l.nothingLeft()
}

// A server goes on making a function when the caller has gone. The removal must not come before that.
func TestFunctions_OneThatIsStillBeingMadeIsRemovedToo(t *testing.T) {
	l, url := newLocalLambda(t, map[string]string{"sha256:writer": "hang", "sha256:alert": "hang"})
	l.slow = 300 * time.Millisecond
	s, e, _, _ := functionStage(t, url)
	ctx, cancel := context.WithCancel(context.Background())
	wait := s.Prepare(ctx, e)
	waitFor(t, func() bool { return l.count("POST functions") > 0 })
	cancel()
	wait()
	time.Sleep(2 * l.slow)
	l.nothingLeft()
}

// waitFor waits until something is so.
func waitFor(t *testing.T, so func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !so(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Error("it did not happen")
			return
		}
	}
}

// A person who cancels while the server is being asked reads nothing about the server, and nothing is started after that.
func TestFunctions_CancelledWhileTheServerIsAsked(t *testing.T) {
	for _, c := range []struct {
		name          string
		answers, then map[string]string
		refuse        string
		asked         int
	}{
		{name: "the first time", answers: map[string]string{"sha256:writer": "hang", "sha256:alert": "hang"}, asked: 1},
		{name: "with the variables", answers: map[string]string{"sha256:writer": saysEnded, "sha256:alert": saysNoHandler}, then: map[string]string{"sha256:writer": "hang"}, asked: 3},
		{name: "and the function cannot be removed", answers: map[string]string{"sha256:writer": "hang", "sha256:alert": "hang"}, refuse: "DELETE functions/ask", asked: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, url := newLocalLambda(t, c.answers)
			l.then, l.refuse = c.then, c.refuse
			s, e, rt, live := functionStage(t, url)
			ctx, cancel := context.WithCancel(context.Background())
			go func() {
				waitFor(t, func() bool { return l.count("POST functions/ask/invocations") == c.asked })
				cancel()
			}()
			emit, evs := collect()
			stop, err := s.Run(ctx, e, emit)
			if !errors.Is(err, context.Canceled) || stop != nil || *live != nil {
				t.Errorf("the build went on: %v", err)
			}
			if got := say(*evs, locallab.PhaseNotice); got != nil {
				t.Errorf("the person reads %q", got)
			}
			if got := say(*evs, locallab.PhaseAppLog); slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "your Floci server answered") }) {
				t.Errorf("the person reads %q", got)
			}
			if len(rt.calls) > 0 {
				t.Errorf("docker was asked for %v", rt.calls)
			}
			if c.refuse == "" {
				l.nothingLeft()
			} else if got := strings.Join(say(*evs, locallab.PhaseAppLog), "\n"); !strings.Contains(got, "Preflight made the function preflight-ask-") {
				t.Errorf("nothing says what is left:\n%s", got)
			}
		})
	}
}

// A program in Go or Rust that reads its variables at the start ends without them, and that says nothing about running as a function.
func TestFunctions_AProgramThatEndsWithoutItsVariablesIsAskedWithThem(t *testing.T) {
	l, url := newLocalLambda(t, map[string]string{"sha256:writer": saysEnded, "sha256:alert": saysNoHandler})
	l.then = map[string]string{"sha256:writer": saysNoHandler}
	s, e, rt, _ := functionStage(t, url)
	emit, evs := collect()
	stop, err := s.Run(context.Background(), e, emit)
	if err != nil {
		t.Fatal(err)
	}
	if got := say(*evs, locallab.PhaseAppRunning); !slices.Contains(got, "writer Position writer runs as a function and is started by Incoming positions.") {
		t.Errorf("the person reads %q", got)
	}
	if got := say(*evs, locallab.PhaseNotice); got != nil {
		t.Errorf("notices %q; there is nothing to say", got)
	}
	if got := say(*evs, locallab.PhaseAppStarting); !slices.Contains(got, "writer Asking your Floci server whether it can run Position writer with its variables") {
		t.Errorf("nothing says what takes the time: %q", got)
	}
	if got := started(rt); !slices.Equal(got, []string{"api"}) {
		t.Errorf("containers for %v", got)
	}
	want := []map[string]string{{}, {}, {"PREFLIGHT_TABLE_POSITIONS_NAME": "positions", "POSITIONS_TABLE": "positions", "PREFLIGHT_QUEUE_INCOMING_POSITIONS_URL": "http://floci:4566/000000000000/positions-in"}}
	if !reflect.DeepEqual(l.asked, want) {
		t.Errorf("asked with the variables %v\nwant %v", l.asked, want)
	}
	if !l.on["positions-in"] || len(l.held) > 0 || l.images["preflight-writer"] != "sha256:writer" {
		t.Errorf("triggers on %v, held %v, images %v", l.on, l.held, l.images)
	}
	stop(context.Background())
	l.nothingLeft()
}

// Without variables the second question would be the first one again.
func TestFunctions_AProgramThatNeedsNoVariablesIsAskedOnce(t *testing.T) {
	l, url := newLocalLambda(t, map[string]string{"sha256:writer": saysEnded, "sha256:alert": saysEnded})
	s, e, _, _ := functionStage(t, url)
	s.Doc.Edges = nil
	reg, _ := awsprovider.Load()
	s.Bundle, _ = generate.Generate(s.Doc, reg)
	emit, evs := collect()
	if _, err := s.Run(context.Background(), e, emit); err != nil {
		t.Fatal(err)
	}
	if n := l.count("POST functions/ask/invocations"); n != 2 {
		t.Errorf("asked %d times about two images", n)
	}
	if got, want := say(*evs, locallab.PhaseNotice), "Alert handler and Position writer run as containers and not as functions, because a test call got no answer before the program ended."; !slices.Equal(got, []string{want}) {
		t.Errorf("the person reads %q, want %q", got, want)
	}
}

// A function that runs takes the messages of its queue, also those that are meant for one that does not.
func TestFunctions_TheMessagesOfASharedQueueDoNotStay(t *testing.T) {
	_, url := newLocalLambda(t, map[string]string{"sha256:writer": saysNoHandler, "sha256:alert": saysNoProgram})
	s, e, _, _ := functionStage(t, url)
	for i := range s.Doc.Edges {
		if s.Doc.Edges[i].ID == "e3" {
			s.Doc.Edges[i].From = "incoming"
		}
	}
	reg, _ := awsprovider.Load()
	s.Bundle, _ = generate.Generate(s.Doc, reg)
	emit, evs := collect()
	if _, err := s.Run(context.Background(), e, emit); err != nil {
		t.Fatal(err)
	}
	want := []string{"Alert handler runs as a container and not as a function, because that takes an image that works with AWS Lambda. No queue or stream starts Alert handler."}
	if got := say(*evs, locallab.PhaseNotice); !slices.Equal(got, want) {
		t.Errorf("the person reads\n%q\nwant\n%q", got, want)
	}
}

// An app that does not build is what the person reads about; nobody asks about functions then.
func TestFunctions_NothingIsAskedWhenAnAppDoesNotBuild(t *testing.T) {
	l, url := newLocalLambda(t, nil)
	s, e, _, _ := functionStage(t, url)
	s.BuildRunner = &fake{fn: func(run, io.Writer) error { return errors.New("exit status 1") }}
	emit, _ := collect()
	if _, err := s.Run(context.Background(), e, emit); err == nil {
		t.Fatal("the build went on")
	}
	if len(l.calls) != 0 {
		t.Errorf("calls %v", l.calls)
	}
}

func TestLambdaAPI_FollowsNoRedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a request went to an address that did not pass the guard")
	}))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer srv.Close()
	if err := (lambdaAPI{endpoint: srv.URL, region: "us-east-1"}).setImage(context.Background(), "f", "sha256:x"); err == nil || !strings.Contains(err.Error(), "answered 307") {
		t.Errorf("err = %v", err)
	}
}
