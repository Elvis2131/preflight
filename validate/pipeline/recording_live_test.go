package pipeline

// Live, with real Docker and the Floci that Preflight starts itself, which has no access to Docker. The sample samples/orders-api is linked
// twice, once with a table and a queue and once with the table only. A request to an app gives the calls of that app, at the right table and
// queue, and a fault that Toxiproxy puts between the apps and the local AWS still works. Opt-in like the other live tests.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"preflight/core"
	"preflight/generate"
	awsprovider "preflight/providers/aws"
	"preflight/validate/appbuild"
	"preflight/validate/apprun"
	"preflight/validate/faultinject"
	"preflight/validate/locallab"
	"preflight/validate/traffic"
)

// With a server of the person's own, a container finds the recorder at the IP address that a function is given, and the server is asked by
// the name that it has in a container.
func TestLive_AFunctionFindsTheRecorderByIP(t *testing.T) {
	if os.Getenv("PREFLIGHT_LOCALLAB_LIVE") == "" {
		t.Skip("PREFLIGHT_LOCALLAB_LIVE not set")
	}
	server, asked := standIn(t)
	runID := "recorder-ip-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	seen := (&AppsStage{}).record(context.Background(), locallab.StageEnv{Lab: &locallab.Lab{RunID: runID}, ExternalEndpoint: server}, []string{"writer"})
	defer seen.close()
	at := seen.ofFunctions["writer"]
	if at == "" || strings.Contains(at, awsprovider.ContainerHost) {
		t.Fatalf("a function finds the local AWS at %q, and that is no IP address", at)
	}
	if err := apprun.CheckEnvOwn([]string{"AWS_ENDPOINT_URL=" + at}, server, at); err != nil {
		t.Error(err)
	}
	if out, err := exec.Command("docker", "run", "--rm", "--label", "preflight.run="+runID, CurlImage, "-sS", "-m", "10", at+"/receipts/1").CombinedOutput(); err != nil || string(out) != "{}" {
		t.Errorf("a container at %s got %q %v", at, out, err)
	}
	if want := strings.Replace(strings.TrimPrefix(server, "http://"), "127.0.0.1", awsprovider.ContainerHost, 1); !slices.Equal(asked(), []string{want}) {
		t.Errorf("the server was asked as %q, want %q", asked(), want)
	}
}

func TestLive_TheCallsOfEachAppAreSeen(t *testing.T) {
	if os.Getenv("PREFLIGHT_LOCALLAB_LIVE") == "" {
		t.Skip("PREFLIGHT_LOCALLAB_LIVE not set")
	}
	for _, bin := range []string{"docker", "tofu"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not on PATH")
		}
	}
	sample, err := filepath.EvalSymlinks(filepath.Join("..", "..", "samples", "orders-api"))
	if err != nil {
		t.Fatal(err)
	}
	if sample, err = filepath.Abs(sample); err != nil {
		t.Fatal(err)
	}
	node := func(id string, typ core.NodeType, service, label string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: typ, ServiceID: service, Label: label, Capability: map[string]string{}}
	}
	doc := core.CanvasDocument{Nodes: []core.CanvasNode{
		node("api", core.NodeTypeCompute, "aws_instance", "Orders API"),
		node("archive", core.NodeTypeCompute, "aws_instance", "Archive"),
		node("jobs", core.NodeTypeQueueStream, "aws_sqs_queue", "Orders queue"),
		node("orders", core.NodeTypeManagedDatabase, "aws_dynamodb_table", "Orders"),
	}, Edges: []core.CanvasEdge{
		{ID: "e1", Type: core.EdgeTypeReadsWrites, From: "api", To: "orders"},
		{ID: "e2", Type: core.EdgeTypeRoutesTo, From: "api", To: "jobs"},
		{ID: "e3", Type: core.EdgeTypeReadsWrites, From: "archive", To: "orders"},
	}}
	for i := range 2 {
		doc.Nodes[i].AppLink = &core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "local", Path: sample}, Dockerfile: "Dockerfile"}
		tag := appbuild.ImageTag(doc.Nodes[i].ID, *doc.Nodes[i].AppLink)
		t.Cleanup(func() { _ = exec.Command("docker", "image", "rm", tag).Run() })
	}
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := generate.Generate(doc, registry)
	if err != nil {
		t.Fatal(err)
	}

	var calls heard
	var live *LiveEnv
	var watched traffic.Running
	stage := &AppsStage{Doc: doc, Bundle: bundle, Region: "us-east-1", OnLive: func(l *LiveEnv) { live = l }, onCall: calls.add, onRunning: func(r traffic.Running) { watched = r }}
	runID := "recorder-live-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	ended := make(chan locallab.Phase, 1)
	at := map[string]string{} // canvas node to the address that the person gets
	mgr := locallab.NewManager(runID, func(e locallab.Event) {
		if len(e.Ports) > 0 {
			at[e.NodeID] = e.Ports[0].URL
		}
		if e.Phase == locallab.PhaseFailed || e.Phase == locallab.PhaseAppFailed || e.Phase == locallab.PhaseNotice {
			t.Logf("%s %s: %s %+v", e.Phase, e.NodeID, e.Message, e.Error)
		}
		if e.Phase == locallab.PhaseReady || e.Phase == locallab.PhaseFailed || e.Phase == locallab.PhaseAppFailed {
			select {
			case ended <- e.Phase:
			default:
			}
		}
	})
	mgr.Debounce = 10 * time.Millisecond
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := mgr.Close(ctx); err != nil {
			t.Errorf("not everything was taken away: %v", err)
		}
	})
	mgr.Submit(locallab.Design{Bundle: bundle, Stage: stage})
	select {
	case phase := <-ended:
		if phase != locallab.PhaseReady {
			t.Fatal("the environment did not start")
		}
	case <-time.After(8 * time.Minute):
		t.Fatal("the environment took too long")
	}
	if !watched.Covered["api"] || !watched.Covered["archive"] || watched.Unseen != nil || !slices.Equal(live.Ports["api"], []int{8080}) {
		t.Fatalf("the watch was told %+v, ports %v", watched, live.Ports)
	}

	ask := func(method, url, body string) (int, map[string]any) {
		t.Helper()
		var resp *http.Response
		var err error
		for range 50 { // the program needs a moment to start
			req, _ := http.NewRequest(method, url, strings.NewReader(body))
			if resp, err = http.DefaultClient.Do(req); err == nil {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		return resp.StatusCode, out
	}
	told := func(since int) []string {
		var out []string
		for _, c := range calls.all()[since:] {
			t.Logf("%+v", c)
			out = append(out, strings.Join([]string{c.From, c.Service, c.Operation, c.To, strconv.Itoa(c.Items), strconv.Itoa(c.Status)}, " "))
		}
		return out
	}

	status, order := ask(http.MethodPost, at["api"]+"/orders", `{"item":"tea","qty":2}`)
	if status != http.StatusCreated {
		t.Fatalf("the app answered %d %v", status, order)
	}
	if got, want := told(0), []string{"api dynamodb PutItem orders 1 200", "api sqs SendMessage jobs 1 200"}; !slices.Equal(got, want) {
		t.Errorf("calls %q, want %q", got, want)
	}
	seen := len(calls.all())
	if status, _ := ask(http.MethodGet, at["archive"]+"/orders/"+order["orderId"].(string), ""); status != http.StatusOK {
		t.Errorf("the other app answered %d", status)
	}
	if got, want := told(seen), []string{"archive dynamodb GetItem orders 1 200"}; !slices.Equal(got, want) {
		t.Errorf("calls %q, want %q", got, want)
	}

	// The fault is between the app and the recorder, so nothing is called while it is there.
	seen = len(calls.all())
	inj := &faultinject.Injector{Runner: apprun.ExecRunner{}, Container: live.Proxy, Env: appbuild.DockerEnv()}
	prober := faultProber{dockerProber{runner: apprun.ExecRunner{}, network: live.Network, runID: live.RunID}}
	request := faultinject.Request{Method: http.MethodPost, Path: "/orders", Body: `{"item":"tea"}`, Port: 8080}
	for _, f := range []struct {
		fault  faultinject.Fault
		during int
		calls  int
	}{{faultinject.Fault{Kind: faultinject.Cut}, http.StatusBadGateway, 4}, {faultinject.Fault{Kind: faultinject.Latency, LatencyMs: 700}, http.StatusCreated, 6}} {
		got, err := faultinject.Test(context.Background(), inj, prober, live.Containers["api"], "api", request, f.fault, "")
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%+v", got)
		if got.Baseline.Status != http.StatusCreated || got.During.Status != f.during || got.After.Status != http.StatusCreated {
			t.Errorf("%s: %d, %d, %d", f.fault.Kind, got.Baseline.Status, got.During.Status, got.After.Status)
		}
		if f.fault.Kind == faultinject.Latency && got.During.Ms < 700 {
			t.Errorf("the fault took %d ms", got.During.Ms)
		}
		if n := len(calls.all()) - seen; n != f.calls {
			t.Errorf("%s: %d calls, want %d", f.fault.Kind, n, f.calls)
		}
		seen = len(calls.all())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := mgr.Close(ctx); err != nil {
		t.Error(err)
	}
	for _, kind := range [][]string{{"ps", "-aq"}, {"network", "ls", "-q"}} {
		if out, _ := exec.Command("docker", append(kind, "--filter", "label=preflight.run="+live.RunID)...).Output(); strings.TrimSpace(string(out)) != "" {
			t.Errorf("docker %s still gives %s", kind[0], out)
		}
	}
	if open(portOf(at["api"])) {
		t.Error("the address of the app is still there")
	}
}
