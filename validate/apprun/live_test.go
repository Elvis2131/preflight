package apprun_test

// Live, end to end (PC-169): the real chain, no fakes. A design with two linked apps and one
// queue is generated and applied to the pinned Floci by the local lab; the wiring plan is made from
// the REAL apply outputs; each app's image is built by appbuild; apprun starts them on Floci's
// network. The connected app sends and receives a message through the queue using only the
// variables it was injected with. The app with no edge to the queue is given no queue variable
// and says so. Opt-in like the other live tests.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"preflight/core"
	"preflight/generate"
	awsprovider "preflight/providers/aws"
	"preflight/validate/appbuild"
	"preflight/validate/apprun"
	"preflight/validate/locallab"
)

const appSource = `package main

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

func call(action string, p map[string]string) (string, error) {
	v := url.Values{"Action": {action}, "Version": {"2012-11-05"}}
	for k, x := range p {
		v.Set(k, x)
	}
	resp, err := http.PostForm(os.Getenv("AWS_ENDPOINT_URL")+"/", v)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b), nil
}

func main() {
	q := os.Getenv("PREFLIGHT_QUEUE_JOBS_URL")
	if q == "" {
		fmt.Println("NO_QUEUE_VAR")
		os.Exit(3)
	}
	body := "hello-from-the-app"
	if _, err := call("SendMessage", map[string]string{"QueueUrl": q, "MessageBody": body}); err != nil {
		fmt.Println("SEND_FAILED", err)
		os.Exit(1)
	}
	out, err := call("ReceiveMessage", map[string]string{"QueueUrl": q, "WaitTimeSeconds": "2"})
	if err != nil || !strings.Contains(out, body) {
		fmt.Println("RECEIVE_FAILED", err, out)
		os.Exit(1)
	}
	fmt.Println("OK", body, "via", os.Getenv("AWS_ENDPOINT_URL"))
}
`

func TestLive_AppsReachTheQueueThroughInjectedVariablesOnly(t *testing.T) {
	if os.Getenv("PREFLIGHT_LOCALLAB_LIVE") == "" {
		t.Skip("PREFLIGHT_LOCALLAB_LIVE not set")
	}
	for _, bin := range []string{"docker", "tofu", "go"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not on PATH")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	// 1. A static Linux binary, and a context for each app.
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "main.go"), []byte(appSource), 0o644); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-o", filepath.Join(work, "app"), filepath.Join(work, "main.go"))
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+runtime.GOARCH, "CGO_ENABLED=0", "GO111MODULE=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the test app: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(work, "Dockerfile"), []byte("FROM scratch\nCOPY app /app\nENTRYPOINT [\"/app\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "local", Path: work}, Dockerfile: "Dockerfile"}

	// 2. The design: orders -> jobs queue; reports has no edge to anything.
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			{ID: "orders", Type: core.NodeTypeCompute, Label: "Orders API", Capability: map[string]string{}, AppLink: &link},
			{ID: "reports", Type: core.NodeTypeCompute, Label: "Reports", Capability: map[string]string{}, AppLink: &link},
			{ID: "jobs", Type: core.NodeTypeQueueStream, Label: "Jobs", Capability: map[string]string{}, ServiceID: "aws_sqs_queue"},
		},
		Edges: []core.CanvasEdge{{ID: "e1", Type: core.EdgeTypeReadsWrites, From: "orders", To: "jobs"}},
	}
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := generate.Generate(doc, registry)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := bundle.Addresses["jobs"]; !ok {
		t.Fatalf("the queue was not generated: %+v", bundle.Unsupported)
	}

	// 3. Apply to the real Floci.
	runID := "apprun-live-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	lab := locallab.NewLab(runID, nil)
	lab.Runner = locallab.ExecRunner{}
	t.Cleanup(func() { lab.Down(context.Background()) })
	res, err := lab.Up(ctx, bundle)
	if err != nil {
		t.Fatalf("Up: %v", err)
	}
	outputs := generate.OutputValues(res.Outputs)
	t.Logf("apply outputs: %v", outputs)

	// 4. The plan, from the real outputs.
	plan := map[string]generate.AppWiring{}
	for _, w := range generate.PlanWiring(doc, bundle, outputs, generate.WiringEnv{Endpoint: "http://" + apprun.FlociAlias + ":4566"}) {
		plan[w.NodeID] = w
	}
	if !strings.Contains(strings.Join(plan["orders"].ContainerEnv(), "\n"), "PREFLIGHT_QUEUE_JOBS_URL=http://floci:4566/") {
		t.Fatalf("orders was not wired to the queue: %v", plan["orders"].ContainerEnv())
	}
	if strings.Contains(strings.Join(plan["reports"].ContainerEnv(), "\n"), "PREFLIGHT_QUEUE") {
		t.Fatal("reports, with no edge to the queue, was wired to it")
	}

	// 5. Build and run.
	var apps []apprun.App
	for _, id := range []string{"orders", "reports"} {
		img, err := (&appbuild.Builder{}).Build(ctx, appbuild.Spec{NodeID: id, Label: id, Link: link})
		if err != nil {
			t.Fatalf("build %s: %v", id, err)
		}
		t.Cleanup(func() { exec.Command("docker", "rmi", "-f", img).Run() })
		apps = append(apps, apprun.App{NodeID: id, Label: id, Image: img, Env: plan[id].ContainerEnv()})
	}
	rt := &apprun.Runtime{RunID: runID}
	t.Cleanup(func() { rt.Stop(context.Background()) })
	started, err := rt.Start(ctx, locallab.ContainerName(runID), apps)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	exit := map[string]int{}
	logs := map[string]string{}
	for _, s := range started {
		code, log, err := rt.Wait(ctx, s.Container)
		if err != nil {
			t.Fatalf("Wait %s: %v", s.NodeID, err)
		}
		exit[s.NodeID], logs[s.NodeID] = code, log
		t.Logf("%s exited %d: %s", s.NodeID, code, strings.TrimSpace(log))
	}
	if exit["orders"] != 0 || !strings.Contains(logs["orders"], "OK hello-from-the-app via http://floci:4566") {
		t.Errorf("the connected app did not reach its queue through injected variables: exit %d, log %q", exit["orders"], logs["orders"])
	}
	if exit["reports"] != 3 || !strings.Contains(logs["reports"], "NO_QUEUE_VAR") {
		t.Errorf("the unconnected app should have seen no queue variable: exit %d, log %q", exit["reports"], logs["reports"])
	}

	// 6. Teardown leaves nothing.
	if err := rt.Stop(ctx); err != nil {
		t.Errorf("Stop: %v", err)
	}
	if out, _ := exec.Command("docker", "ps", "-a", "--filter", "label=preflight.run="+runID, "--format", "{{.Names}}").Output(); strings.TrimSpace(string(out)) != "" {
		t.Errorf("containers left after Stop: %s", out)
	}
	if out, _ := exec.Command("docker", "network", "ls", "--filter", "label=preflight.run="+runID, "--format", "{{.Name}}").Output(); strings.TrimSpace(string(out)) != "" {
		t.Errorf("network left after Stop: %s", out)
	}
}
