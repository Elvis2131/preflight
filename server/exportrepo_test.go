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
	"preflight/golden/templates"
	"preflight/server"
)

type gateRunner struct {
	mu     sync.Mutex
	gate   map[string]any
	posted []map[string]any
	pushed []map[string]any
	pushOK bool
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
		case r.Method == "GET" && r.URL.Path == "/v1/local/export/gates/eg1":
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
	req := template(t, "three-tier-vpc")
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
	service := map[string]string{}
	for _, n := range req.Canvas.Nodes {
		service[n.ID] = n.ServiceID
	}
	req.Canvas.Edges = slices.DeleteFunc(req.Canvas.Edges, func(e core.CanvasEdge) bool {
		return service[e.From] == "aws_lb" && e.Type == core.EdgeTypeRoutesTo
	})
	v, err := store.StartExport(context.Background(), "s", req)
	if err != nil || v.Status != server.ExportNeedsOmittedAck || len(g.posted) != 0 {
		t.Fatalf("start: %+v %v posted=%d", v, err, len(g.posted))
	}
	if len(v.Omitted) != 1 || v.Omitted[0].ServiceID != "aws_lb" || !v.Omitted[0].Incomplete || !strings.Contains(v.Omitted[0].Reason, "its listener, its target group") {
		t.Errorf("omitted = %+v, want what the load balancer still needs", v.Omitted)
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
