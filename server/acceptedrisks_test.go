package server_test

// A person living with the warning that a connection has no documented way: what can be accepted, what it changes (one
// label), and when it stops counting.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"preflight/core"
	"preflight/server"
)

// risksCall sends one request to /sessions/{id}/accepted-risks and decodes a good answer into out.
func risksCall(t *testing.T, store *server.Store, method, session, query, body string, out any) (status int, text string) {
	t.Helper()
	handler := map[string]http.HandlerFunc{http.MethodPut: server.AcceptRiskHandler(store), http.MethodGet: server.ListAcceptedRisksHandler(store),
		http.MethodDelete: server.WithdrawAcceptedRiskHandler(store)}[method]
	req := httptest.NewRequest(method, "/sessions/"+session+"/accepted-risks"+query, strings.NewReader(body))
	req.SetPathValue("id", session)
	rec := httptest.NewRecorder()
	handler(rec, req)
	if out != nil && rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	return rec.Code, rec.Body.String()
}

func assessDrawn(t *testing.T, store *server.Store, session string, doc core.CanvasDocument) server.AssessResponse {
	t.Helper()
	resp, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: session, Canvas: doc, WorkloadPath: workloadFile(t)})
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func entry(t *testing.T, sc core.Scorecard, findingID string) core.ScorecardEntry {
	t.Helper()
	i := slices.IndexFunc(sc.Entries, func(e core.ScorecardEntry) bool { return e.FindingID == findingID })
	if i < 0 {
		t.Fatalf("no entry for %s", findingID)
	}
	return sc.Entries[i]
}

func countStatus(sc core.Scorecard, status string) int {
	n := 0
	for _, e := range sc.Entries {
		if e.Status == status {
			n++
		}
	}
	return n
}

const badConnection = "finding.connection.e3"

const acceptIt = `{"finding_id": "finding.connection.e3", "accepted_by": " Ada Lovelace ", "reason": "A <b>trigger</b> we run ourselves copies the rows."}`

func TestAcceptedRisk_IsShownEverywhereAndIsNeverAPass(t *testing.T) {
	store := memoryStore(t)
	before := assessDrawn(t, store, "s", databaseToDatabase())

	var saved server.AcceptedRiskState
	if code, text := risksCall(t, store, http.MethodPut, "s", "", acceptIt, &saved); code != http.StatusOK {
		t.Fatalf("%d %s", code, text)
	}
	at, err := time.Parse(time.RFC3339, saved.AcceptedAt)
	if err != nil || time.Since(at) > time.Minute || time.Since(at) < 0 {
		t.Errorf("accepted at %q, %v: the server's own clock says when", saved.AcceptedAt, err)
	}
	if saved.AcceptedBy != "Ada Lovelace" || saved.State != core.RiskInEffect || saved.AgainstVersion != 1 || saved.From != "customers" || saved.To != "orders" {
		t.Errorf("%+v", saved)
	}

	again := assessDrawn(t, store, "s", databaseToDatabase()) // the same design, one version later
	stored, err := server.GetStoredVersion(store, "s", 1)
	if err != nil {
		t.Fatal(err)
	}
	for what, resp := range map[string]server.AssessResponse{"the next assessment": again, "the version read back": stored} {
		e := entry(t, resp.Scorecard, badConnection)
		if e.Status != core.StatusAccepted || e.Accepted == nil {
			t.Fatalf("%s: %+v", what, e)
		}
		if a := *e.Accepted; a.AcceptedBy != "Ada Lovelace" || a.Reason == "" || a.AcceptedAt != saved.AcceptedAt || a.Status != core.StatusNoDocumentedPath || a.Provenance.Kind != core.KindStated {
			t.Errorf("%s: %+v", what, a)
		}
		if got := entry(t, resp.Scorecard, core.ConnectionSummaryFindingID).Status; got != core.StatusNoDocumentedPath {
			t.Errorf("%s: the summary says %q: an accepted warning is still a warning", what, got)
		}
		if a, b := countStatus(resp.Scorecard, "satisfied"), countStatus(before.Scorecard, "satisfied"); a != b {
			t.Errorf("%s: %d satisfied, %d before: accepting is not passing", what, a, b)
		}
		if got, want := connectionFindings(resp.Findings), connectionFindings(before.Findings); !slices.Equal(got, want) {
			t.Errorf("%s: the findings changed: %q", what, got)
		}
	}
	for _, d := range again.AssuranceDelta {
		if strings.HasPrefix(d.FindingID, "finding.connection") && d.Kind != "unchanged" {
			t.Errorf("accepting is no change to the design, but the delta says %+v", d)
		}
	}

	report, err := server.GetReport(store, "s", 2)
	if err != nil {
		t.Fatal(err)
	}
	html, err := core.RenderReportHTML(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Ada Lovelace", "A &lt;b&gt;trigger&lt;/b&gt; we run ourselves", saved.AcceptedAt[:len("2026-12-25")], "No documented way"} {
		if !strings.Contains(html, want) {
			t.Errorf("the report page does not say %q", want)
		}
	}
	if len(report.FailureModes.AcceptedRisks) != 1 || report.FailureModes.AcceptedRisks[0].FindingID != badConnection {
		t.Errorf("the report lists %+v", report.FailureModes.AcceptedRisks)
	}

	if code, text := risksCall(t, store, http.MethodDelete, "s", "?finding_id="+url.QueryEscape(badConnection), "", nil); code != http.StatusNoContent {
		t.Fatalf("%d %s", code, text)
	}
	if stored, err = server.GetStoredVersion(store, "s", 2); err != nil {
		t.Fatal(err)
	}
	if e := entry(t, stored.Scorecard, badConnection); e.Status != core.StatusNoDocumentedPath || e.Accepted != nil {
		t.Errorf("withdrawn, and still %+v", e)
	}
	if code, _ := risksCall(t, store, http.MethodDelete, "s", "?finding_id="+url.QueryEscape(badConnection), "", nil); code != http.StatusNotFound {
		t.Errorf("withdrawn twice: %d", code)
	}
}

func TestAcceptedRisk_LapsesWhenTheConnectionChanges(t *testing.T) {
	change := func(edit func(*core.CanvasDocument)) core.CanvasDocument {
		doc := databaseToDatabase()
		edit(&doc)
		return doc
	}
	for name, c := range map[string]struct {
		doc   core.CanvasDocument
		state core.RiskState
		why   string
	}{
		"nothing changes": {databaseToDatabase(), core.RiskInEffect, ""},
		"another part of the design changes": {change(func(d *core.CanvasDocument) {
			d.Nodes = append(d.Nodes, canvasNode("more", "queue/stream", "aws_sqs_queue", nil))
		}), core.RiskInEffect, ""},
		"a setting changes": {change(func(d *core.CanvasDocument) {
			d.Nodes[3].ServiceSettings = map[string]string{"engine": "mariadb"}
		}), core.RiskLapsed, "no longer counts"},
		"a service changes": {change(func(d *core.CanvasDocument) {
			d.Nodes[4] = canvasNode("orders", "queue/stream", "aws_sqs_queue", nil)
		}), core.RiskLapsed, "no longer counts"},
		"the arrow is removed": {change(func(d *core.CanvasDocument) { d.Edges = d.Edges[:2] }), core.RiskLapsed, "no longer in the design"},
	} {
		t.Run(name, func(t *testing.T) {
			store := memoryStore(t)
			assessDrawn(t, store, "s", databaseToDatabase())
			if code, text := risksCall(t, store, http.MethodPut, "s", "", acceptIt, nil); code != http.StatusOK {
				t.Fatalf("%d %s", code, text)
			}
			// Drawing shows the acceptance before the change is assessed, as long as it still counts.
			shown := 0
			for _, a := range deriveOK(t, server.DeriveRequest{Canvas: c.doc, SessionID: "s"}, store).Connections {
				if a.Accepted != nil {
					shown++
					if a.Accepted.FindingID != badConnection || a.Accepted.AcceptedBy != "Ada Lovelace" || a.Check.Verdict != core.ConnectionNoDocumentedPath {
						t.Errorf("drawing shows %+v", a)
					}
				}
			}
			if want := map[bool]int{true: 1}[c.state == core.RiskInEffect]; shown != want {
				t.Errorf("drawing shows %d accepted warnings, want %d", shown, want)
			}
			resp := assessDrawn(t, store, "s", c.doc)
			var listed []server.AcceptedRiskState
			risksCall(t, store, http.MethodGet, "s", "", "", &listed)
			if len(listed) != 1 || listed[0].State != c.state || !strings.Contains(listed[0].Why, c.why) || (c.why == "") != (listed[0].Why == "") {
				t.Fatalf("%+v", listed)
			}
			if got, want := countStatus(resp.Scorecard, core.StatusAccepted), map[core.RiskState]int{core.RiskInEffect: 1}[c.state]; got != want {
				t.Errorf("%d accepted entries, want %d", got, want)
			}
		})
	}
}

func TestAcceptedRisk_Expires(t *testing.T) {
	store := memoryStore(t)
	assessDrawn(t, store, "s", databaseToDatabase())
	later := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	var saved server.AcceptedRiskState
	body := strings.Replace(acceptIt, "}", `, "expires_at": "`+later+`"}`, 1)
	if code, text := risksCall(t, store, http.MethodPut, "s", "", body, &saved); code != http.StatusOK || saved.ExpiresAt == nil || *saved.ExpiresAt != later {
		t.Fatalf("%d %s", code, text)
	}
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	saved.ExpiresAt = &past
	if err := store.SaveAcceptedRisk("s", saved.AcceptedRisk); err != nil {
		t.Fatal(err)
	}
	var listed []server.AcceptedRiskState
	risksCall(t, store, http.MethodGet, "s", "", "", &listed)
	if len(listed) != 1 || listed[0].State != core.RiskExpired {
		t.Errorf("%+v", listed)
	}
	if e := entry(t, assessDrawn(t, store, "s", databaseToDatabase()).Scorecard, badConnection); e.Status != core.StatusNoDocumentedPath || e.Accepted != nil {
		t.Errorf("%+v", e)
	}
}

func TestAcceptedRisk_Refusals(t *testing.T) {
	store := memoryStore(t)
	assessDrawn(t, store, "drawn", databaseToDatabase())
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "main.tf"), orderParts+`
resource "aws_lb_target_group" "g" { target_type = "lambda" }
resource "aws_lb_listener" "l" {
  load_balancer_arn = aws_lb.network.arn
  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.g.arn
  }
}
resource "aws_lb_target_group_attachment" "a" {
  target_group_arn = aws_lb_target_group.g.arn
  target_id        = aws_lambda_function.worker.arn
}`)
	if _, err := server.Assess(store, server.AssessRequest{SessionID: "red", BundleDir: dir, WorkloadPath: workloadFile(t)}); err != nil {
		t.Fatal(err)
	}
	const red = "finding.connection.aws_lb.network-target[aws_lb_target_group.g]->aws_lambda_function.worker"
	body := func(finding, by, reason, more string) string {
		return `{"finding_id": "` + finding + `", "accepted_by": "` + by + `", "reason": "` + reason + `"` + more + `}`
	}
	for name, c := range map[string]struct {
		session, body string
		status        int
		says          string
	}{
		"a connection the provider does not support": {"red", body(red, "Ada", "fine", ""), 422, "does not support this connection"},
		"the summary":            {"drawn", body(core.ConnectionSummaryFindingID, "Ada", "fine", ""), 422, "each connection instead"},
		"a documented one":       {"drawn", body("finding.connection.e2", "Ada", "fine", ""), 422, "nothing to accept"},
		"another kind":           {"drawn", body("finding.compliance.nat-gateway-redundancy", "Ada", "fine", ""), 422, "not about a connection"},
		"no such finding":        {"drawn", body("finding.connection.none", "Ada", "fine", ""), 422, "has no finding"},
		"no name":                {"drawn", body(badConnection, "  ", "fine", ""), 422, "Give the name"},
		"a name nobody can read": {"drawn", body(badConnection, `\u200b`, "fine", ""), 422, "Give the name"},
		"a reason without end":   {"drawn", body(badConnection, "Ada", strings.Repeat("so ", 10000), ""), 400, "too large"},
		"no reason":              {"drawn", body(badConnection, "Ada", " ", ""), 422, "Say why"},
		"an end in the past":     {"drawn", body(badConnection, "Ada", "fine", `, "expires_at": "2020-01-01T00:00:00Z"`), 422, "already passed"},
		"an end nobody can read": {"drawn", body(badConnection, "Ada", "fine", `, "expires_at": "next year"`), 422, "2027-01-31T00:00:00Z"},
		"a misspelt field":       {"drawn", body(badConnection, "Ada", "fine", `, "expires": "2099-01-01T00:00:00Z"`), 400, "expires"},
		"no such version":        {"drawn", body(badConnection, "Ada", "fine", `, "version_number": 9`), 404, "version 9"},
		"no such session":        {"nobody", body(badConnection, "Ada", "fine", ""), 404, "nobody"},
	} {
		t.Run(name, func(t *testing.T) {
			code, text := risksCall(t, store, http.MethodPut, c.session, "", c.body, nil)
			if code != c.status || !strings.Contains(text, c.says) {
				t.Errorf("%d %s, want %d saying %q", code, text, c.status, c.says)
			}
		})
	}
	for _, session := range []string{"drawn", "red"} {
		var listed []server.AcceptedRiskState
		if code, text := risksCall(t, store, http.MethodGet, session, "", "", &listed); code != http.StatusOK || strings.TrimSpace(text) != "[]" {
			t.Errorf("%s: a refusal was kept: %d %s", session, code, text)
		}
	}
	if code, _ := risksCall(t, store, http.MethodGet, "nobody", "", "", nil); code != http.StatusNotFound {
		t.Errorf("the risks of a session that does not exist: %d", code)
	}
}

// Accepting is a person's decision. An agent sees that it was made, and is told it cannot make it.
func TestAcceptedRisk_IsNotOfferedToAgents(t *testing.T) {
	tools, err := mcpClient(t, memoryStore(t)).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	told := 0
	for _, tool := range tools.Tools {
		in, _ := json.Marshal(tool.InputSchema)
		if strings.Contains(tool.Name, "accept") || strings.Contains(string(in), "accepted_by") {
			t.Errorf("%s takes an acceptance", tool.Name)
		}
		if strings.Contains(tool.Description, "Only a person can accept") {
			told++
		}
	}
	if told != 2 {
		t.Errorf("%d tools say who can accept a warning, want assess and assess_canvas", told)
	}
}
