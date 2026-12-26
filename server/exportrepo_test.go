package server_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"preflight/core"
	"preflight/exporters/repo"
	"preflight/golden/templates"
	"preflight/server"
)

type gateRunner struct {
	mu     sync.Mutex
	gate   map[string]any
	posted []map[string]any
	pushed []map[string]any
	pushOK bool
	// forgotten: the runner was started again, and has no checks.
	forgotten bool
}

func (g *gateRunner) serve(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		switch {
		case r.Method == "POST" && r.URL.Path == "/v1/local/export/gates":
			var b map[string]any
			json.NewDecoder(r.Body).Decode(&b)
			g.posted = append(g.posted, b)
			w.WriteHeader(202)
			json.NewEncoder(w).Encode(map[string]string{"gateId": "eg1"})
		case r.Method == "GET" && r.URL.Path == "/v1/local/export/gates/eg1" && !g.forgotten:
			json.NewEncoder(w).Encode(g.gate)
		case r.Method == "POST" && r.URL.Path == "/v1/local/export/push":
			var b map[string]any
			json.NewDecoder(r.Body).Decode(&b)
			g.pushed = append(g.pushed, b)
			if !g.pushOK {
				w.WriteHeader(422)
				json.NewEncoder(w).Encode(map[string]string{"error": "the branch already exists"})
				return
			}
			json.NewEncoder(w).Encode(map[string]bool{"pushed": true})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func passedGate() map[string]any {
	return map[string]any{"done": true, "passed": true, "unverified": []string{}, "steps": []any{map[string]any{"id": "tofu-validate", "label": "OpenTofu: validate", "status": "passed"}}}
}

func exportStore(t *testing.T) (*server.Store, *gateRunner) {
	store := codePrivacyStore(t)
	g := &gateRunner{gate: passedGate(), pushOK: true}
	store.AttachRunner(g.serve(t))
	return store, g
}

func template(t *testing.T, id string) server.ExportRequest {
	tpl, err := templates.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	return server.ExportRequest{Canvas: tpl.Canvas, Name: tpl.Meta.Name, Version: 2}
}

// orders is a design without a gap. Whoever exports it has seen the list of gaps all the same.
func orders(t *testing.T) server.ExportRequest {
	req := template(t, "local-orders-api")
	req.AcknowledgeOmitted = true
	return req
}

// withoutTargets takes the arrows of a load balancer away. It is then written, and lacks its listener.
func withoutTargets(req server.ExportRequest) server.ExportRequest {
	service := map[string]string{}
	for _, n := range req.Canvas.Nodes {
		service[n.ID] = n.ServiceID
	}
	req.Canvas.Edges = slices.DeleteFunc(slices.Clone(req.Canvas.Edges), func(e core.CanvasEdge) bool {
		return service[e.From] == "aws_lb" && e.Type == core.EdgeTypeRoutesTo
	})
	return req
}

// AWS refuses a load balancer or a database with subnets in one zone. The checks of the code cannot see that, so the export says it.
func TestExport_SaysThatAPartStandsInTooFewZones(t *testing.T) {
	store, _ := exportStore(t)
	about := func(zoneOfTheSecond, kind string) (needs []string) {
		req := template(t, "simple-aws-network")
		req.PlanOnly = true
		balancer, seen := "", map[string]bool{}
		for _, n := range req.Canvas.Nodes {
			if n.ServiceID == "aws_lb" {
				balancer = n.ID
			}
		}
		for i := range req.Canvas.Nodes {
			n := &req.Canvas.Nodes[i]
			if n.ID == balancer {
				n.Sizing, n.ServiceSettings = map[string]string{"load_balancer_type": kind}, nil
			}
			for _, e := range req.Canvas.Edges {
				if e.From == balancer && e.Type == core.EdgeTypeContainedIn && e.To == n.ID && n.ServiceID == "aws_subnet" {
					if seen["one"] && zoneOfTheSecond != "" {
						n.AvailabilityZone = zoneOfTheSecond
					}
					seen["one"] = true
				}
			}
		}
		v, err := store.StartExport(context.Background(), "s", req)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range v.Omitted {
			if o.NodeID == balancer && strings.Contains(o.Reason, "zone") {
				needs = append(needs, o.Reason)
				if !o.Incomplete || o.NotInCode {
					t.Errorf("not said as something to add: %+v", o)
				}
			}
		}
		return needs
	}
	const oneZone, twice = "other subnets. HTTPS entry point needs subnets in 2 zones, and it has one. With one zone, everything is lost with it. AWS asks for more than one.", "other subnets. HTTPS entry point has more than one subnet in the same zone. AWS takes one subnet in each zone."
	for _, c := range []struct{ zone, kind, want string }{
		{"", "application", ""},
		{"", "", ""},
		{"", "network", ""},
		{"eu-west-1a", "application", oneZone},
		{"eu-west-1a", "", oneZone + " The drawing does not state its load balancer type, and AWS then takes application."},
		{"eu-west-1a", "network", twice}, // one zone is enough for it, and two subnets there are not
	} {
		if got := strings.Join(about(c.zone, c.kind), "|"); got != c.want {
			t.Errorf("type %q, second subnet in %q:\n%q, want\n%q", c.kind, c.zone, got, c.want)
		}
	}
}

func TestExport_APassingCheckHandsOverARepoWithEverythingTheGateChecked(t *testing.T) {
	store, g := exportStore(t)
	v, err := store.StartExport(context.Background(), "s", orders(t))
	if err != nil || v.ID == "" || v.Status != server.ExportChecking {
		t.Fatalf("start: %+v %v", v, err)
	}
	// What the runner was asked to check is the exported repository, with the lab's addresses.
	posted := g.posted[0]["files"].(map[string]any)
	for _, want := range []string{"compute.tf", "providers.tf", "tests/design.tftest.hcl", ".github/workflows/ci.yml", "README.md", "variables.tf"} {
		if _, ok := posted[want]; !ok {
			t.Errorf("the gate was not given %s", want)
		}
	}
	if _, ok := g.posted[0]["addresses"].(map[string]any)["aws_sqs_queue.orders"]; !ok {
		t.Errorf("addresses = %v", g.posted[0]["addresses"])
	}
	got, err := store.GetExport(context.Background(), "s", v.ID)
	if err != nil || got.Status != server.ExportReady || len(got.Steps) != 1 || len(got.Files) < 8 {
		t.Fatalf("get: %+v %v", got, err)
	}
	zb, err := store.ExportZip("s", v.ID)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zb), int64(len(zb)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		names[f.Name] = string(b)
	}
	if !strings.Contains(names["README.md"], "report version 2") || names["providers.tf"] == "" || strings.Contains(names["providers.tf"], "floci") {
		t.Errorf("zip contents wrong: README=%q", names["README.md"][:80])
	}
	again, _ := store.ExportZip("s", v.ID)
	if !bytes.Equal(zb, again) {
		t.Error("the same export gave different zip bytes")
	}
}

func TestExport_AFailedCheckWithholdsTheRepository_NoZipNoPush_AndSaysWhy(t *testing.T) {
	store, g := exportStore(t)
	g.gate = map[string]any{"done": true, "passed": false, "unverified": []string{}, "steps": []any{
		map[string]any{"id": "floci-apply", "label": "Apply to a fresh local AWS (Floci)", "status": "failed", "detail": "Error: creating SQS Queue: QueueAlreadyExists"}}}
	v, _ := store.StartExport(context.Background(), "s", orders(t))
	got, err := store.GetExport(context.Background(), "s", v.ID)
	if err != nil || got.Status != server.ExportFailed || len(got.Files) != 0 || !strings.Contains(got.Steps[0].Detail, "QueueAlreadyExists") {
		t.Fatalf("get: %+v %v", got, err)
	}
	var apiErr *server.APIError
	if _, err := store.ExportZip("s", v.ID); !asAPIError(err, &apiErr) || apiErr.Code != "export_failed" {
		t.Errorf("zip of a failed export: %v", err)
	}
	if err := store.PushExportRepo(context.Background(), "s", v.ID, "https://github.com/o/r.git", "b"); !asAPIError(err, &apiErr) || len(g.pushed) != 0 {
		t.Errorf("push of a failed export: %v pushed=%d", err, len(g.pushed))
	}
	if err := store.AcknowledgeExport("s", v.ID); !asAPIError(err, &apiErr) || apiErr.Code != "export_failed" {
		t.Errorf("acknowledging a failed export must not unlock it: %v", err)
	}
}

func TestExport_ChecksThatCouldNotRunNeedAnExplicitAcknowledgement(t *testing.T) {
	store, g := exportStore(t)
	g.gate = map[string]any{"done": true, "passed": true, "unverified": []string{"Terraform: init", "tflint"}, "steps": []any{}}
	v, _ := store.StartExport(context.Background(), "s", orders(t))
	got, _ := store.GetExport(context.Background(), "s", v.ID)
	if got.Status != server.ExportNeedsUnverifiedAck || len(got.Unverified) != 2 {
		t.Fatalf("status = %+v", got)
	}
	var apiErr *server.APIError
	if _, err := store.ExportZip("s", v.ID); !asAPIError(err, &apiErr) || apiErr.Code != "export_unverified" {
		t.Errorf("zip before acknowledging: %v", err)
	}
	if err := store.AcknowledgeExport("s", v.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.GetExport(context.Background(), "s", v.ID); got.Status != server.ExportReady {
		t.Errorf("after acknowledging: %+v", got)
	}
	if _, err := store.ExportZip("s", v.ID); err != nil {
		t.Errorf("zip after acknowledging: %v", err)
	}
}

func TestExport_PartsTheGeneratorCouldNotEmitMustBeAcknowledgedBeforeAnythingIsChecked(t *testing.T) {
	store, g := exportStore(t)
	req := template(t, "fleet-tracking")
	v, err := store.StartExport(context.Background(), "s", req)
	if err != nil || v.Status != server.ExportNeedsOmittedAck || len(v.Omitted) == 0 || v.ID != "" || len(g.posted) != 0 {
		t.Fatalf("start: %+v %v posted=%d", v, err, len(g.posted))
	}
	req.AcknowledgeOmitted = true
	v, err = store.StartExport(context.Background(), "s", req)
	if err != nil || v.Status != server.ExportChecking || v.ID == "" || len(g.posted) != 1 {
		t.Fatalf("acknowledged start: %+v %v", v, err)
	}
	got, _ := store.GetExport(context.Background(), "s", v.ID)
	if len(got.Omitted) == 0 {
		t.Error("the omitted parts disappeared from the view after acknowledging")
	}
	files, _ := g.posted[0]["files"].(map[string]any)
	if !strings.Contains(files["README.md"].(string), "## Not included") {
		t.Error("the README does not say what is missing")
	}
}

// A load balancer without an arrow to a target is in the repository, and passes nothing on without a listener. That is one of
// the gaps the person has to see before anything is handed over. With the arrow there is no gap, and nothing to acknowledge.
func TestExport_SaysThatALoadBalancerHasNoListener(t *testing.T) {
	store, g := exportStore(t)
	req := template(t, "local-orders-api")
	if v, err := store.StartExport(context.Background(), "s", req); err != nil || v.Status != server.ExportChecking || len(v.Omitted) != 0 || len(g.posted) != 1 {
		t.Fatalf("a complete design: %+v %v posted=%d", v, err, len(g.posted))
	}
	g.posted = nil
	req = withoutTargets(req)
	v, err := store.StartExport(context.Background(), "s", req)
	if err != nil || v.Status != server.ExportNeedsOmittedAck || len(g.posted) != 0 {
		t.Fatalf("start: %+v %v posted=%d", v, err, len(g.posted))
	}
	if len(v.Omitted) != 1 || v.Omitted[0].ServiceID != "aws_lb" || !v.Omitted[0].Incomplete || !strings.Contains(v.Omitted[0].Reason, "its listener, its target group") {
		t.Errorf("omitted = %+v, want what the load balancer still needs", v.Omitted)
	}
}

// A person can ask what they would get before anything runs, and the answer names everything they drew once: in the
// repository, or not in it.
func TestExport_SaysWhatWillBeInTheRepositoryBeforeAnythingIsChecked(t *testing.T) {
	for _, id := range []string{"three-tier-vpc", "local-orders-api"} {
		store, g := exportStore(t)
		req := template(t, id)
		req.PlanOnly = true
		v, err := store.StartExport(context.Background(), "s", req)
		if err != nil || v.Status != server.ExportPlanned || v.ID != "" || len(g.posted) != 0 || len(v.Steps) != 0 {
			t.Fatalf("%s: %+v %v posted=%d", id, v, err, len(g.posted))
		}
		seen := map[string]int{}
		for _, p := range v.Included {
			seen[p.NodeID]++
		}
		for _, o := range v.Omitted {
			if !o.Incomplete {
				seen[o.NodeID]++
			}
		}
		for _, n := range req.Canvas.Nodes {
			if seen[n.ID] != 1 {
				t.Errorf("%s: %s is named %d times", id, n.Label, seen[n.ID])
			}
		}
		if len(seen) != len(req.Canvas.Nodes) || len(v.Included) == 0 || len(v.Files) == 0 {
			t.Errorf("%s: %d parts named of %d, %d in the repository, %d files", id, len(seen), len(req.Canvas.Nodes), len(v.Included), len(v.Files))
		}
		want := map[string]repo.OpenValue{
			"three-tier-vpc":   {Name: "aws_db_instance_db_allocated_storage", What: "Database (Multi-AZ): how much storage it gets, in GB, such as 20."},
			"local-orders-api": {Name: "aws_sqs_queue_orders_name", What: "Orders queue: the name it gets in AWS, such as orders."},
		}[id]
		if !slices.Contains(v.OpenValues, want) {
			t.Errorf("%s: the values that are still open are %+v, without %+v", id, v.OpenValues, want)
		}
	}
}

// A design of which nothing can be written gets the list of why, not an error.
func TestExport_ADesignWithNothingToExportSaysWhy(t *testing.T) {
	store := codePrivacyStore(t)
	req := server.ExportRequest{Canvas: core.CanvasDocument{Nodes: []core.CanvasNode{{ID: "x", Type: core.NodeTypeCompute, Label: "Desk", ServiceID: "aws_workspaces_workspace", Capability: map[string]string{}}}}, PlanOnly: true}
	v, err := store.StartExport(context.Background(), "s", req)
	if err != nil || v.Status != server.ExportPlanned || len(v.Included) != 0 || len(v.Files) != 0 || len(v.Omitted) != 1 || v.Omitted[0].Reason == "" {
		t.Errorf("plan: %+v %v", v, err)
	}
	var apiErr *server.APIError
	req.PlanOnly = false
	if _, err := store.StartExport(context.Background(), "s", req); !asAPIError(err, &apiErr) || apiErr.Code != "nothing_to_export" {
		t.Errorf("export: %v", err)
	}
}

// The runner names a part by the label the person gave it, and what it says reaches the canvas whole.
func TestExport_AFailureCarriesItsSentenceWhatToDoAndTheToolsText(t *testing.T) {
	store, g := exportStore(t)
	step := map[string]any{"id": "tofu-test", "label": "OpenTofu: the tests of the code", "status": "failed", "detail": "The code for Orders did not pass.", "todo": "Open its settings.", "output": "Error: x"}
	g.gate = map[string]any{"done": true, "passed": false, "steps": []any{step}}
	v, err := store.StartExport(context.Background(), "s", withoutTargets(orders(t)))
	if err != nil {
		t.Fatal(err)
	}
	if labels, _ := g.posted[0]["labels"].(map[string]any); labels["aws_sqs_queue.orders"] == nil || labels["aws_sqs_queue.orders"] == "" {
		t.Errorf("the runner was not told the names of the parts: %v", g.posted[0]["labels"])
	}
	got, err := store.GetExport(context.Background(), "s", v.ID)
	if err != nil || len(got.Steps) != 1 || got.Steps[0].Detail != step["detail"] || got.Steps[0].Todo != step["todo"] || got.Steps[0].Output != step["output"] {
		t.Errorf("steps = %+v %v", got.Steps, err)
	}
	if len(got.Included) == 0 || len(got.Omitted) == 0 {
		t.Errorf("the lists of what is in the repository are gone: %+v", got)
	}
}

// The runner was started again while it checked, and does not know the check any more. Nothing is handed over, and the person is not left waiting.
func TestExport_ACheckTheRunnerNoLongerKnowsIsNotAPassedOne(t *testing.T) {
	store, g := exportStore(t)
	v, err := store.StartExport(context.Background(), "s", orders(t))
	if err != nil {
		t.Fatal(err)
	}
	g.forgotten = true
	got, err := store.GetExport(context.Background(), "s", v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != server.ExportFailed || len(got.Steps) != 1 || got.Steps[0].Status != "failed" || !strings.Contains(got.Steps[0].Detail, "started again") || got.Steps[0].Todo == "" {
		t.Errorf("status %q, steps %+v; want a failed check that says what happened and what to do", got.Status, got.Steps)
	}
	if _, err := store.ExportZip("s", v.ID); err == nil {
		t.Error("a check without a result handed the repository over")
	}
	g.forgotten = false // even if somebody answers under that name again
	if got, _ = store.GetExport(context.Background(), "s", v.ID); got.Status != server.ExportFailed {
		t.Errorf("status %q; want it to stay failed", got.Status)
	}
}

func TestExport_PushGoesToANewBranchThroughTheRunner_AndAFailureIsReported(t *testing.T) {
	store, g := exportStore(t)
	v, _ := store.StartExport(context.Background(), "s", orders(t))
	store.GetExport(context.Background(), "s", v.ID)
	if err := store.PushExportRepo(context.Background(), "s", v.ID, "git@github.com:o/r.git", "preflight-export"); err != nil {
		t.Fatal(err)
	}
	if p := g.pushed[0]; p["repo"] != "git@github.com:o/r.git" || p["branch"] != "preflight-export" || len(p["files"].(map[string]any)) < 8 {
		t.Errorf("push = %v", p)
	}
	g.pushOK = false
	var apiErr *server.APIError
	if err := store.PushExportRepo(context.Background(), "s", v.ID, "git@github.com:o/r.git", "preflight-export"); !asAPIError(err, &apiErr) || apiErr.Code != "push_failed" || !strings.Contains(apiErr.Message, "already exists") {
		t.Errorf("failed push: %v", err)
	}
}

func TestExport_AnotherSessionCannotReadOrDownloadIt_AndTheRunnerIsRequired(t *testing.T) {
	store, _ := exportStore(t)
	v, _ := store.StartExport(context.Background(), "s", orders(t))
	var apiErr *server.APIError
	if _, err := store.GetExport(context.Background(), "someone-else", v.ID); !asAPIError(err, &apiErr) || apiErr.Code != "export_not_found" {
		t.Errorf("other session: %v", err)
	}
	bare := codePrivacyStore(t)
	if _, err := bare.StartExport(context.Background(), "s", orders(t)); !asAPIError(err, &apiErr) || apiErr.Code != "runner_unavailable" {
		t.Errorf("no runner: %v", err)
	}
}
