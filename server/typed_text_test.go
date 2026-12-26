package server_test

import (
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/server"
)

// Whatever a person typed is shown as they typed it, never read as part of the page: in the report (the PDF is printed
// from that page) and in the drawing that is put into both screens and the report.
func TestTypedText_IsTextInTheReportAndTheDrawing(t *testing.T) {
	typed := func(what string) string {
		return `<img src=x onerror=alert('` + what + `')>&amp;"]]></script><b>` + what + `</b>\" URL="javascript:alert(1)`
	}
	node := func(id string, kind core.NodeType, service string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: kind, Label: typed("label of " + service), ServiceID: service, Capability: map[string]string{"note": typed("note")}}
	}
	queue, db := typed("queue"), typed("database")
	canvas := core.CanvasDocument{
		Nodes: []core.CanvasNode{node("web", core.NodeTypeDNS, "aws_route53_record"), node(queue, core.NodeTypeQueueStream, "aws_sqs_queue"), node(db, core.NodeTypeManagedDatabase, "aws_db_instance")},
		Edges: []core.CanvasEdge{{ID: "arrow" + typed("arrow"), Type: core.EdgeTypeRoutesTo, From: queue, To: db}},
	}
	rps := 5.0
	workload := core.Workload{SchemaVersion: "1.0.0", Name: typed("workload"), Criticality: typed("criticality"), Regions: []string{typed("region")}, ComplianceProfiles: []string{typed("profile")},
		Requirements: []core.Requirement{{ID: "rto_seconds", Value: typed("target"), Priority: core.PriorityHard}, {ID: typed("requirement"), Value: typed("value"), Priority: core.PriorityHard}},
		Journeys:     []core.DeclaredJourney{{ID: typed("path id"), Name: typed("path"), Path: []string{queue, db}, Protocol: typed("protocol"), Port: 443, PeakRPS: &rps}}}
	store := memoryStore(t)
	got, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "s", Canvas: canvas, Workload: &workload})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.AcceptRisk(store, "s", server.AcceptRiskRequest{FindingID: "finding.connection.arrow" + typed("arrow"), AcceptedBy: typed("person"), Reason: typed("reason")}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveScenario("s", core.SavedScenario{Name: "<b>scenario</b>", Faults: []core.Fault{{Type: "node_loss", Target: typed("target of a fault")}}}); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /sessions/{id}/versions/{n}/report", server.GetReportHandler(store))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sessions/s/versions/1/report?format=html", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	page := rec.Body.String()
	for what, text := range map[string]string{"the report": page, "the drawing": *got.Graph} {
		if m := regexp.MustCompile(`<img|<b>|</script>\s*<b|<[a-z][^>]*javascript:`).FindString(text); m != "" {
			t.Errorf("%s has typed text as markup: %s", what, m)
		}
	}
	shown := html.UnescapeString(page)
	for _, w := range []string{"path", "person", "reason", "arrow"} {
		if !strings.Contains(shown, typed(w)) {
			t.Errorf("the report does not show the %s as it was typed", w)
		}
	}
	if !strings.Contains(shown, "<b>scenario</b>") {
		t.Error("the report does not show the name of the saved scenario as it was typed")
	}
	var labels []string
	for _, m := range regexp.MustCompile(`<text[^>]*>([^<]*)</text>`).FindAllStringSubmatch(*got.Graph, -1) {
		labels = append(labels, html.UnescapeString(m[1]))
	}
	if !slices.Contains(labels, db) || !slices.Contains(labels, queue) {
		t.Errorf("the drawing says %q", labels)
	}
}
