package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"preflight/server"
)

// The name, the description and the owner of a project say what it is. They decide nothing, so changing them makes no new
// version, and every report shows them as they are now.
func TestProjectWords_AreShownInTheReportAndMakeNoVersion(t *testing.T) {
	store := memoryStore(t)
	projects := projectRoutes(store)
	reports := http.NewServeMux()
	reports.HandleFunc("GET /sessions/{id}/versions/{n}/report", server.GetReportHandler(store))
	report := func(query string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		reports.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sessions/s/versions/1/report"+query, nil))
		return rec
	}

	workload := workloadWith()
	workload.Name, workload.Description, workload.Owner = "Shop", "Sells <tea>", "Team Green"
	assess := func() int {
		t.Helper()
		resp, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "s", Workload: workload, Canvas: realCanvas(), ReuseUnchanged: true})
		if err != nil {
			t.Fatal(err)
		}
		return resp.VersionNumber
	}
	if v := assess(); v != 1 {
		t.Fatalf("version %d", v)
	}
	for _, want := range []string{"<p>Shop, version 1</p>", "Sells &lt;tea&gt;", "Team Green"} {
		if got := report("?format=html").Body.String(); !strings.Contains(got, want) {
			t.Errorf("the page does not say %q", want)
		}
	}

	workload.Name, workload.Description, workload.Owner = "Tea shop", "", "Team Blue"
	if v := assess(); v != 1 {
		t.Errorf("version %d: new words are not a new design", v)
	}
	if got := report("?format=html").Body.String(); !strings.Contains(got, "<p>Tea shop, version 1</p>") || strings.Contains(got, "Team Green") || strings.Contains(got, "Sells") {
		t.Error("the page keeps the old words")
	}

	// As a project it can get a new name without any test after it.
	content := projectContent("Tea house")
	content["workload"].(fields)["owner"] = "Team Red"
	if code, got := projectCall(t, projects, "POST", "/projects", fields{"id": "s", "content": content}); code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, got)
	}
	if got := report("").Body.String(); !strings.Contains(got, `"name":"Tea house"`) || !strings.Contains(got, `"owner":"Team Red"`) || strings.Contains(got, "Team Blue") {
		t.Errorf("the report does not have the project's words of now: %.300s", got)
	}
}
