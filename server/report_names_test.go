package server_test

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"preflight/server"
)

// The exported report of a drawn design has the names typed on the canvas, also after a part was renamed without another
// change: that is not a new version of the design.
func TestGetReportHandler_FormatHTML_HasTheNamesOfTheDrawing(t *testing.T) {
	store := memoryStore(t)
	canvas := realCanvas()
	page := func() string {
		t.Helper()
		resp, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "s", Workload: workloadWith(), Canvas: canvas, ReuseUnchanged: true})
		if err != nil {
			t.Fatal(err)
		}
		if resp.VersionNumber != 1 {
			t.Fatalf("version %d: a new name is not a new design", resp.VersionNumber)
		}
		mux := http.NewServeMux()
		mux.HandleFunc("GET /sessions/{id}/versions/{n}/report", server.GetReportHandler(store))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sessions/s/versions/1/report?format=html", nil))
		return rec.Body.String()
	}
	_, noGraphviz := exec.LookPath("dot")
	for _, name := range []string{"Payments & orders", "Order book"} {
		canvas.Nodes[3].Label = name
		shown := strings.ReplaceAll(name, "&", "&amp;")
		got := page()
		if row := "<tr><td>" + shown + "</td><td><code>" + canvas.Nodes[3].ID + "</code></td></tr>"; !strings.Contains(got, row) {
			t.Errorf("the page does not list %s", row)
		}
		if noGraphviz == nil && !strings.Contains(got, ">"+shown+"</text>") {
			t.Errorf("the drawing does not say %s", shown)
		}
		if strings.Count(got, shown) < 3 {
			t.Errorf("the findings do not say %s", shown)
		}
	}
}
