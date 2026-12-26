package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/server"
)

func TestTemplatesEndpoints_ListAndLoadAndUnknown(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /templates", server.ListTemplatesHandler())
	mux.HandleFunc("GET /templates/{id}", server.GetTemplateHandler())

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/templates", nil))
	var list []templates.Meta
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != 200 || len(list) < 3 {
		t.Fatalf("list: code %d err %v body %s, want 200 and at least 3 templates", rec.Code, err, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/templates/"+list[0].ID, nil))
	var got templates.Template
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 || len(got.Canvas.Nodes) == 0 || got.Meta.ID != list[0].ID {
		t.Fatalf("get: code %d err %v, want 200 and a populated template", rec.Code, err)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/templates/nope", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown template: code %d, want 404", rec.Code)
	}
}

// The picker says which starter designs Preflight can only check in part. The answer is what testing the design as it
// ships gives, not a list somebody keeps.
func TestTemplates_SayHowMuchOfThemCanBeChecked(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /templates", server.ListTemplatesHandler())
	mux.HandleFunc("GET /templates/{id}", server.GetTemplateHandler())
	get := func(path string, into any) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil || rec.Code != 200 {
			t.Fatalf("%s: code %d err %v", path, rec.Code, err)
		}
	}
	var list []server.TemplateEntry
	get("/templates", &list)
	store := codePrivacyStore(t)
	labels := map[string]int{}
	for _, e := range list {
		var one struct {
			Meta server.TemplateEntry `json:"meta"`
			templates.Template
		}
		get("/templates/"+e.ID, &one)
		if one.Meta != e {
			t.Errorf("%s: the template says %+v and the list %+v", e.ID, one.Meta, e)
		}
		tested, err := server.RunDesignTest(store, server.DesignTestRequest{SessionID: e.ID, Canvas: one.Canvas, Workload: &one.Workload})
		if err != nil {
			t.Fatal(err)
		}
		if e.Status != tested.Status {
			t.Errorf("%s is listed as %s, and testing it says %s", e.ID, e.Status, tested.Status)
		}
		if partly := tested.Status == core.DesignNotAllChecked; (e.Label == "partly checkable") != partly || (e.Note != "") != partly {
			t.Errorf("%s (%s): label %q, note %q", e.ID, tested.Status, e.Label, e.Note)
		}
		if strings.ContainsAny(e.Label+e.Note, "_") {
			t.Errorf("%s: internal words in %q", e.ID, e.Note)
		}
		labels[e.Label]++
	}
	if len(labels) != 2 {
		t.Errorf("labels = %v, want designs with and without one", labels)
	}
}
