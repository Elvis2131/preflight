package pipeline

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/validate/apprun"
	"preflight/validate/locallab"
	"preflight/validate/traffic"
)

// standIn is a local AWS that answers everything with nothing, and says as whom it was asked.
func standIn(t *testing.T) (at string, asked func() []string) {
	t.Helper()
	var mu sync.Mutex
	var hosts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hosts = append(hosts, r.Host)
		mu.Unlock()
		io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(hosts) }
}

const sendTarget = "AmazonSQS.SendMessage"

// send puts a message in the queue of the design, as the code that finds the local AWS at address does. host is what it calls it.
func send(t *testing.T, address, host string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, address+"/", strings.NewReader(`{"QueueUrl":"http://floci:4566/000000000000/jobs","MessageBody":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	req.Header.Set("X-Amz-Target", sendTarget)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
}

// heard are the calls that were noted.
type heard struct {
	mu    sync.Mutex
	calls []traffic.Call
}

func (h *heard) add(c traffic.Call) { h.mu.Lock(); h.calls = append(h.calls, c); h.mu.Unlock() }
func (h *heard) all() []traffic.Call {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.calls)
}

// variables are those that a `docker run` gives an app, and the canvas node of that app.
func variables(r run) (node string, vars map[string]string) {
	vars = map[string]string{}
	for i, a := range r.args {
		if n, ok := strings.CutPrefix(a, "preflight.node="); ok {
			node = n
		}
		if a == "--env-file" {
			text, _ := os.ReadFile(r.args[i+1])
			for _, line := range strings.Split(strings.TrimSpace(string(text)), "\n") {
				name, value, _ := strings.Cut(line, "=")
				vars[name] = value
			}
		}
	}
	return node, vars
}

func open(port int) bool {
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), time.Second)
	if err == nil {
		_ = c.Close()
	}
	return err == nil
}

// subs are docker commands in short.
func subs(runs []run) string {
	var out []string
	for _, r := range runs {
		n := 1
		if r.args[0] == "network" {
			n = 2
		}
		out = append(out, strings.Join(r.args[:n], " "))
	}
	return strings.Join(out, ",")
}

// after is the word that follows name among the arguments of the docker commands so far.
func after(f *fake, name string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		for i, a := range c.args {
			if a == name {
				out = append(out, c.args[i+1])
			}
		}
	}
	return out
}

// labelled are the values of a label in all that was started.
func labelled(f *fake, name string) []string {
	var out []string
	for _, l := range after(f, "--label") {
		if v, ok := strings.CutPrefix(l, name+"="); ok {
			out = append(out, v)
		}
	}
	return out
}

func TestRecording_EachAppHasANameOfItsOwnBeforeTheManagedFloci(t *testing.T) {
	floci, asked := standIn(t)
	doc, b := design(t, appDir(t), appDir(t))
	envs := map[string]map[string]string{}
	rt := &fake{fn: func(r run, _ io.Writer) error {
		if node, vars := variables(r); node != "" {
			envs[node] = vars
		}
		return nil
	}}
	s := stage(t, doc, b, &fake{}, rt)
	s.HostOS = "darwin"
	var calls heard
	s.onCall = calls.add
	var live *LiveEnv
	s.OnLive = func(l *LiveEnv) { live = l }
	var r traffic.Running
	s.onRunning = func(got traffic.Running) { r = got }
	e := env()
	e.Result.Endpoint = floci
	emit, evs := collect()
	stop, err := s.Run(context.Background(), e, emit)
	if err != nil {
		t.Fatal(err)
	}

	api, worker := aliasFor("api"), aliasFor("worker")
	if got, want := after(rt, "--network-alias"), []string{"floci", api, worker}; !slices.Equal(got, want) {
		t.Errorf("the proxy is known as %q, want %q", got, want)
	}
	if got := after(rt, "--listen"); !slices.Equal(got, []string{"0.0.0.0:4566"}) {
		t.Errorf("the proxy listens at %q", got)
	}
	upstream := after(rt, "--upstream")
	if len(upstream) != 1 || !strings.HasPrefix(upstream[0], "host.docker.internal:") || !slices.Equal(after(rt, "--add-host"), []string{"host.docker.internal:host-gateway"}) {
		t.Fatalf("the proxy leads to %q", upstream)
	}
	if envs["api"]["AWS_ENDPOINT_URL"] != "http://"+api+":4566" || envs["api"]["PREFLIGHT_QUEUE_JOBS_URL"] != "http://"+api+":4566/000000000000/jobs" || envs["worker"]["AWS_ENDPOINT_URL"] != "http://"+worker+":4566" {
		t.Errorf("the apps got %v", envs)
	}
	if got := labelled(rt, apprun.AWSLabel); !slices.Equal(got, []string{floci, floci}) {
		t.Errorf("the apps say that the local AWS is at %q", got)
	}
	port := portOf("http://" + upstream[0])
	at := fmt.Sprintf("http://127.0.0.1:%d", port)
	send(t, at, worker+":4566")
	send(t, at, "floci:4566") // code that has this address written in it
	if got := asked(); !slices.Equal(got, []string{"floci:4566", "floci:4566"}) {
		t.Errorf("Floci was asked as %q", got)
	}
	if got := calls.all(); len(got) != 2 || got[0].From != "worker" || got[0].To != "jobs" || got[1].From != "" || !got[1].Stray {
		t.Errorf("calls = %+v", got)
	}
	if !reflect.DeepEqual(r.Covered, map[string]bool{"api": true, "worker": true}) || r.Unseen != nil || !reflect.DeepEqual(r.Containers, live.Containers) || len(r.Containers) != 2 {
		t.Errorf("the watch was told %+v", r)
	}
	if live.Traffic == nil || live.Proxy == "" || live.AWSPort["api"] != 4566 {
		t.Errorf("live = %+v", live)
	}
	if got := say(*evs, locallab.PhaseNotice); got != nil {
		t.Errorf("the person reads %q", got)
	}
	if try := strings.Join(rt.tries[0].args, " "); len(rt.tries) != 1 || !strings.Contains(try, "--rm") || !strings.Contains(try, "--label preflight.run=r-1") || !strings.Contains(try, "--security-opt no-new-privileges") || !strings.Contains(try, CurlImage) {
		t.Errorf("tried with %v", rt.tries)
	}
	stop(context.Background())
	if open(port) {
		t.Error("the recorder is still there")
	}
}

// Without a way for a container to the recorder, everything is as it was before there was one.
func TestRecording_WithoutAWayTheAppsAreConnectedAsBefore(t *testing.T) {
	doc, b := design(t, appDir(t), appDir(t))
	rt := &fake{noWay: true}
	var got []string
	rt.fn = func(r run, _ io.Writer) error {
		if node, vars := variables(r); node != "" {
			got = append(got, vars["AWS_ENDPOINT_URL"])
		}
		return nil
	}
	s := stage(t, doc, b, &fake{}, rt)
	s.HostOS = "darwin"
	var r traffic.Running
	s.onRunning = func(got traffic.Running) { r = got }
	var live *LiveEnv
	s.OnLive = func(l *LiveEnv) { live = l }
	emit, evs := collect()
	stop, err := s.Run(context.Background(), env(), emit)
	if err != nil {
		t.Fatal(err)
	}
	defer stop(context.Background())
	if want := "http://floci:4566"; !slices.Equal(got, []string{want, want}) {
		t.Errorf("the apps got %q", got)
	}
	if a, u, h := after(rt, "--network-alias"), after(rt, "--upstream"), after(rt, "--add-host"); !slices.Equal(a, []string{"floci"}) || !slices.Equal(u, []string{"floci-upstream:4566"}) || h != nil {
		t.Errorf("the proxy is known as %q, leads to %q and knows %q", a, u, h)
	}
	if want := []traffic.Unseen{{NodeID: "api", Reason: unseenHere}, {NodeID: "worker", Reason: unseenHere}}; !reflect.DeepEqual(r.Unseen, want) || len(r.Covered) != 0 || len(r.Containers) != 2 {
		t.Errorf("the watch was told %+v", r)
	}
	if got := say(*evs, locallab.PhaseNotice); !slices.Equal(got, []string{noticeUnseen}) {
		t.Errorf("the person reads %q", got)
	}
	if live.Traffic == nil {
		t.Error("there is no watch")
	}
	if port := portOf(rt.tries[0].args[len(rt.tries[0].args)-1]); port == 0 || open(port) {
		t.Errorf("the recorder that nobody reaches is still at %d", port)
	}
}

func TestRecording_AServerElsewhereIsCalledDirectly(t *testing.T) {
	doc, b := design(t, appDir(t), appDir(t))
	rt := &fake{}
	s := stage(t, doc, b, &fake{}, rt)
	var r traffic.Running
	s.onRunning = func(got traffic.Running) { r = got }
	e := env()
	e.ExternalEndpoint, e.Container = "http://10.0.0.5:4566", ""
	emit, evs := collect()
	stop, err := s.Run(context.Background(), e, emit)
	if err != nil {
		t.Fatal(err)
	}
	defer stop(context.Background())
	if want := []traffic.Unseen{{NodeID: "api", Reason: unseenElsewhere}, {NodeID: "worker", Reason: unseenElsewhere}}; !reflect.DeepEqual(r.Unseen, want) || len(r.Covered) != 0 {
		t.Errorf("the watch was told %+v", r)
	}
	if len(rt.tries) != 0 || say(*evs, locallab.PhaseNotice) != nil {
		t.Errorf("tried %v, and the person reads %q", rt.tries, say(*evs, locallab.PhaseNotice))
	}
}

// A start that fails half way leaves neither the recorder nor the address of an app that did start.
func TestRecording_AHalfStartLeavesNothing(t *testing.T) {
	app := httptest.NewServer(http.NotFoundHandler())
	defer app.Close()
	doc, b := design(t, appDir(t), appDir(t))
	rt := &fake{}
	at := 0
	rt.fn = func(r run, out io.Writer) error {
		switch node, _ := variables(r); {
		case r.args[0] == "image":
			io.WriteString(out, `{"8080/tcp":{}}`)
		case r.args[0] == "port":
			io.WriteString(out, "8080/tcp -> "+strings.TrimPrefix(app.URL, "http://")+"\n")
		case node == "worker":
			return errors.New("exit status 125")
		}
		return nil
	}
	s := stage(t, doc, b, &fake{}, rt)
	s.HostOS = "darwin"
	_, err := s.Run(context.Background(), env(), func(e locallab.Event) {
		if len(e.Ports) > 0 {
			at = portOf(e.Ports[0].URL)
			if !open(at) {
				t.Error("the app that started cannot be opened")
			}
		}
	})
	if err == nil {
		t.Fatal("the build went on")
	}
	if upstream := after(rt, "--upstream"); len(upstream) != 1 || open(portOf("http://"+upstream[0])) || at == 0 || open(at) {
		t.Errorf("something is still there: %q, %d", upstream, at)
	}
}

// When the infrastructure fails, Run never comes. The manager cancels and waits.
func TestRecording_WhatWasPreparedForNothingIsClosed(t *testing.T) {
	doc, b := design(t, appDir(t), appDir(t))
	rt := &fake{}
	s := stage(t, doc, b, &fake{}, rt)
	s.HostOS = "darwin"
	ctx, cancel := context.WithCancel(context.Background())
	wait := s.Prepare(ctx, env())
	<-s.early.tried
	port := portOf("http://" + strings.SplitN(strings.TrimPrefix(rt.tries[0].args[len(rt.tries[0].args)-1], "http://"), "/", 2)[0])
	if !open(port) {
		t.Fatal("the recorder is not there")
	}
	cancel()
	wait()
	if open(port) {
		t.Error("the recorder is still there")
	}
}

func TestAliasFor(t *testing.T) {
	for _, node := range []string{"api", "upstream", "", "Compute #1!", "compute-1", "compute_1", strings.Repeat("x", 300)} {
		alias := aliasFor(node)
		if err := apprun.CheckEnvOwn([]string{"AWS_ENDPOINT_URL=http://" + alias + ":4566"}, "", "http://"+alias+":4566"); err != nil || len(alias) > 63 {
			t.Errorf("%q has the name %q: %v", node, alias, err)
		}
	}
	if aliasFor("compute-1") == aliasFor("compute_1") {
		t.Error("two nodes have one name")
	}
}
