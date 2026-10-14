package server_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/server"
)

func linkedTemplate(t *testing.T, id string) (core.CanvasDocument, string) {
	t.Helper()
	tpl, err := templates.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	doc := tpl.Canvas
	doc.Nodes = append([]core.CanvasNode(nil), doc.Nodes...)
	linked := ""
	for i, n := range doc.Nodes {
		if n.Type == core.NodeTypeCompute && linked == "" {
			doc.Nodes[i].AppLink = &core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "local", Path: "/x"}, Dockerfile: "Dockerfile",
				EnvMap: map[string]string{"PREFLIGHT_QUEUE_JOBS_URL": "JOBS_QUEUE_URL"}}
			linked = n.ID
		}
	}
	if linked == "" {
		t.Skip("template has no compute box")
	}
	return doc, linked
}

func TestWiringHandler_PreviewForARealTemplate_AndRejectsABadLink(t *testing.T) {
	doc, linked := linkedTemplate(t, "event-driven")
	body, _ := json.Marshal(server.WiringRequest{Canvas: doc})
	rec := httptest.NewRecorder()
	server.WiringHandler(nil).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/canvas/wiring", bytes.NewReader(body)))
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var plan []struct {
		NodeID string `json:"nodeId"`
		Vars   []struct {
			Name    string `json:"name"`
			Value   string `json:"value"`
			Pending bool   `json:"pending"`
		} `json:"vars"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan) != 1 || plan[0].NodeID != linked {
		t.Fatalf("plan = %+v; want exactly the one linked box", plan)
	}
	var endpoint string
	var pending int
	for _, v := range plan[0].Vars {
		if v.Name == "AWS_ENDPOINT_URL" {
			endpoint = v.Value
		}
		if v.Pending {
			pending++
		}
	}
	if endpoint != server.DefaultWiringEndpoint {
		t.Errorf("AWS_ENDPOINT_URL = %q", endpoint)
	}
	t.Logf("preview for %s: %d variables, %d pending", linked, len(plan[0].Vars), pending)

	// An unlinked design yields an empty list, not null.
	plain := doc
	plain.Nodes = append([]core.CanvasNode(nil), doc.Nodes...)
	for i := range plain.Nodes {
		plain.Nodes[i].AppLink = nil
	}
	got, err := server.PlanCanvasWiring(server.WiringRequest{Canvas: plain})
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("unlinked design: %v %v; want an empty, non-nil plan", got, err)
	}

	// A link carrying a credential is refused, and the message never repeats it.
	token := "ghp_PLANTEDwiringtoken1234567890"
	bad := doc
	bad.Nodes = append([]core.CanvasNode(nil), doc.Nodes...)
	for i := range bad.Nodes {
		if bad.Nodes[i].ID == linked {
			bad.Nodes[i].AppLink = &core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "github", Repo: "https://x:" + token + "@github.com/a/b"}, Dockerfile: "Dockerfile"}
		}
	}
	_, err = server.PlanCanvasWiring(server.WiringRequest{Canvas: bad})
	var apiErr *server.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "invalid_app_link" || strings.Contains(apiErr.Message, token) {
		t.Errorf("err = %v, want invalid_app_link without the credential", err)
	}
}
