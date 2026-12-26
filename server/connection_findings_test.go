package server_test

// What an assessment says about connections, through each way in: Terraform, the canvas, HTTP and MCP, with the real
// service data.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"preflight/core"
	"preflight/server"
)

const plainWorkload = `schema_version: "1.0.0"
name: orders
criticality: tier2
regions: [eu-west-1]
`

func workloadFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "workload.yaml")
	writeFile(t, path, plainWorkload)
	return path
}

func assessHCL(t *testing.T, hcl string) server.AssessResponse {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "main.tf"), hcl)
	resp, err := server.Assess(memoryStore(t), server.AssessRequest{SessionID: "s", BundleDir: dir, WorkloadPath: workloadFile(t)})
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// connectionFindings lists "id status" for every finding about connections, in order.
func connectionFindings(fs []core.Finding) []string {
	var out []string
	for _, f := range fs {
		if strings.HasPrefix(f.ID, core.ConnectionFindingPrefix) || f.ID == core.ConnectionSummaryFindingID {
			status := string(f.Outcome.State)
			if v, ok := f.Outcome.Value.(string); ok {
				status = v
			}
			out = append(out, f.ID+" "+status)
		}
	}
	return out
}

func summaryText(t *testing.T, fs []core.Finding) string {
	t.Helper()
	for _, f := range fs {
		if f.ID == core.ConnectionSummaryFindingID {
			var words []string
			for _, e := range f.Evidence {
				words = append(words, e.Description)
			}
			return strings.Join(words, "\n")
		}
	}
	t.Fatal("no summary finding")
	return ""
}

const orderParts = `
resource "aws_lb" "network" { load_balancer_type = "network" }
resource "aws_lb" "web" { load_balancer_type = "application" }
resource "aws_lambda_function" "worker" { function_name = "worker" }
resource "aws_sqs_queue" "jobs" { name = "jobs" }
resource "aws_dynamodb_table" "orders" { name = "orders" }
`

func TestAssess_TerraformConnections(t *testing.T) {
	const undeclared = "does not say which services send traffic to which"
	summary := func(status string) string { return core.ConnectionSummaryFindingID + " " + status }
	for name, c := range map[string]struct {
		hcl  string
		want []string
		says []string
	}{
		"nothing is declared": {orderParts, []string{summary("not_assessable")}, []string{undeclared}},
		// A mention of another resource is not traffic, whichever way it points.
		"a mention is not traffic": {orderParts + `
resource "aws_lambda_function" "api" {
  function_name = "api"
  environment { variables = { TABLE = aws_dynamodb_table.orders.name } }
}`, []string{summary("not_assessable")}, []string{undeclared, "No connection was checked."}},
		"a queue read by a function": {orderParts + `
resource "aws_lambda_event_source_mapping" "jobs" {
  event_source_arn = aws_sqs_queue.jobs.arn
  function_name    = aws_lambda_function.worker.arn
}`, []string{summary("not_assessable")}, []string{undeclared, "1 connection declared: 1 documented."}},
		"a target one load balancer takes and the other does not": {orderParts + `
resource "aws_lb_target_group" "ok" { target_type = "lambda" }
resource "aws_lb_listener" "ok" {
  load_balancer_arn = aws_lb.web.arn
  port              = 443
  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.ok.arn
  }
}
resource "aws_lb_target_group_attachment" "ok" {
  target_group_arn = aws_lb_target_group.ok.arn
  target_id        = aws_lambda_function.worker.arn
}
resource "aws_lb_target_group" "bad" { target_type = "lambda" }
resource "aws_lb_listener" "bad" {
  load_balancer_arn = aws_lb.network.arn
  port              = 443
  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.bad.arn
  }
}
resource "aws_lb_target_group_attachment" "bad" {
  target_group_arn = aws_lb_target_group.bad.arn
  target_id        = aws_lambda_function.worker.arn
}`, []string{"finding.connection.aws_lb.network-target[aws_lb_target_group.bad]->aws_lambda_function.worker unsatisfied", summary("unsatisfied")}, []string{undeclared, "2 connections declared: 1 documented, 1 not supported."}},
		"an end that is a variable": {orderParts + `
resource "aws_lambda_event_source_mapping" "jobs" {
  event_source_arn = var.queue
  function_name    = aws_lambda_function.worker.arn
}`, []string{summary("not_assessable")}, []string{undeclared, "1 connection declared: 1 could not be checked.", "event_source_arn: its value is not a static reference"}},
	} {
		t.Run(name, func(t *testing.T) {
			resp := assessHCL(t, c.hcl)
			if got := connectionFindings(resp.Findings); !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
			text := summaryText(t, resp.Findings)
			for _, s := range c.says {
				if !strings.Contains(text, s) {
					t.Errorf("the summary does not say %q:\n%s", s, text)
				}
			}
			if strings.Contains(text, "No connection is drawn") || strings.Contains(text, "Only one service") {
				t.Errorf("it comments on the shape of a design that does not say what its traffic is:\n%s", text)
			}
		})
	}
}

// A resource that joins two services is checked, and nothing else in the answer depends on it.
func TestAssess_JoiningResourcesChangeOnlyTheConnections(t *testing.T) {
	joined := `
resource "aws_lambda_event_source_mapping" "jobs" {
  event_source_arn = aws_sqs_queue.jobs.arn
  function_name    = aws_lambda_function.worker.arn
}`
	other := func(resp server.AssessResponse) []string {
		var out []string
		for _, f := range resp.Findings {
			if !strings.HasPrefix(f.ID, "finding.connection") {
				out = append(out, f.ID+" "+string(f.Outcome.State))
			}
		}
		return out
	}
	with, without := assessHCL(t, orderParts+joined), assessHCL(t, orderParts)
	if a, b := other(with), other(without); !slices.Equal(a, b) || len(a) == 0 {
		t.Errorf("other findings changed:\n%q\n%q", a, b)
	}
}

// The remarks on a design's shape are only for a design that says what its traffic is, and golden/aws does not.
func TestAssess_NoRemarksOnTheShapeOfTheGoldenDesigns(t *testing.T) {
	for _, dir := range []string{"aws", "aws-broken", "azure", "azure-broken"} {
		resp, err := server.Assess(memoryStore(t), server.AssessRequest{SessionID: "s", BundleDir: "../golden/" + dir, WorkloadPath: "../golden/workload.yaml"})
		if err != nil {
			t.Fatal(err)
		}
		text := summaryText(t, resp.Findings)
		for _, s := range []string{"No connection is drawn", "Only one service", "form a loop"} {
			if strings.Contains(text, s) {
				t.Errorf("%s: %q in\n%s", dir, s, text)
			}
		}
	}
}

func canvasNode(id, kind, resourceType string, settings map[string]string) core.CanvasNode {
	return core.CanvasNode{ID: id, Type: core.NodeType(kind), Label: id, Capability: map[string]string{}, ServiceID: resourceType, ServiceSettings: settings}
}

// databaseToDatabase draws a database that calls a table: nothing in AWS makes a database do that.
func databaseToDatabase() core.CanvasDocument {
	return core.CanvasDocument{
		Nodes: []core.CanvasNode{
			canvasNode("site", "dns", "aws_route53_record", nil), // a design needs a way in; nothing is drawn to this one
			canvasNode("jobs", "queue/stream", "aws_sqs_queue", nil),
			canvasNode("api", "compute", "aws_lambda_function", nil),
			canvasNode("customers", "managed_database", "aws_db_instance", map[string]string{"engine": "mysql"}),
			canvasNode("orders", "managed_database", "aws_dynamodb_table", nil),
		},
		Edges: []core.CanvasEdge{
			{ID: "e1", Type: "routes_to", From: "jobs", To: "api"},
			{ID: "e2", Type: "reads/writes", From: "api", To: "customers"},
			{ID: "e3", Type: "reads/writes", From: "customers", To: "orders"},
		},
	}
}

// The same findings come back whichever way the design comes in.
func TestConnectionFindings_ThroughHTTPAndMCP(t *testing.T) {
	want := []string{"finding.connection.e3 no_documented_path", core.ConnectionSummaryFindingID + " no_documented_path"}
	body := map[string]any{"session_id": "s", "canvas": databaseToDatabase(), "workload_path": workloadFile(t)}

	var answers [][]core.Finding
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/sessions/s/canvas", bytes.NewReader(raw))
	req.SetPathValue("id", "s")
	server.AssessCanvasHandler(memoryStore(t))(rec, req)
	var overHTTP server.AssessResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &overHTTP); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %v %s", rec.Code, err, rec.Body)
	}
	answers = append(answers, overHTTP.Findings)

	var overMCP server.AssessResponse
	if err := json.Unmarshal([]byte(callTool(t, mcpClient(t, memoryStore(t)), "assess_canvas", body)), &overMCP); err != nil {
		t.Fatal(err)
	}
	answers = append(answers, overMCP.Findings)

	for i, fs := range answers {
		if got := connectionFindings(fs); !slices.Equal(got, want) {
			t.Errorf("answer %d: %q, want %q\n%s", i, got, want, summaryText(t, fs))
		}
		for _, f := range fs {
			if f.ID != "finding.connection.e3" {
				continue
			}
			cited := slices.ContainsFunc(f.Evidence, func(e core.EvidenceRef) bool {
				return e.URL != nil && strings.HasPrefix(*e.URL, "https://docs.aws.amazon.com/") && e.Quote != nil && e.Checked != nil
			})
			if !cited || f.Dimensions.Recommendation == "" {
				t.Errorf("answer %d: no page or no fix: %+v", i, f)
			}
		}
	}
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, args any) string {
	t.Helper()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok || res.IsError {
		t.Fatalf("%s: %+v", name, res.Content[0])
	}
	return text.Text
}

// connectionAgent stands in for an agent repairing connections. It is handed what the tool returned, its findings and
// its delta, and its own design, and nothing else. It knows one move, the one the fix describes: put a function
// between the two services and connect it to both.
type connectionAgent struct {
	t      *testing.T
	design core.CanvasDocument
}

// repair makes one change and says whether there was anything left to do.
func (a *connectionAgent) repair(findings []core.Finding) bool {
	for _, f := range findings {
		if !strings.HasPrefix(f.ID, core.ConnectionFindingPrefix) {
			continue
		}
		if !strings.Contains(f.Dimensions.Recommendation, "Put a function") || f.Evidence[0].EdgeID == nil {
			a.t.Fatalf("the finding does not tell the agent what to do, or which arrow: %+v", f)
		}
		edge, ends := *f.Evidence[0].EdgeID, f.Dimensions.AffectedComponents
		a.design.Edges = slices.DeleteFunc(a.design.Edges, func(e core.CanvasEdge) bool { return e.ID == edge })
		between := ends[0] + "-to-" + ends[1]
		a.design.Nodes = append(a.design.Nodes, canvasNode(between, "compute", "aws_lambda_function", nil))
		a.design.Edges = append(a.design.Edges,
			core.CanvasEdge{ID: between + "-read", Type: "reads/writes", From: between, To: ends[0]},
			core.CanvasEdge{ID: between + "-write", Type: "reads/writes", From: between, To: ends[1]})
		return true
	}
	return false
}

// The loop, for connections: a design with a connection AWS does not document is repaired from the answer alone, and
// the delta says it was repaired.
func TestAgentLoop_RepairsAConnectionFromTheAnswerAlone(t *testing.T) {
	session, workload := mcpClient(t, memoryStore(t)), workloadFile(t)
	agent := connectionAgent{t: t, design: databaseToDatabase()}
	var last server.AssessResponse
	repaired := map[string]core.DeltaEntry{}
	for round := 1; ; round++ {
		if round > maxConvergenceIterations {
			t.Fatalf("not repaired after %d rounds: %q", maxConvergenceIterations, connectionFindings(last.Findings))
		}
		last = server.AssessResponse{}
		if err := json.Unmarshal([]byte(callTool(t, session, "assess_canvas",
			map[string]any{"session_id": "loop", "canvas": agent.design, "workload_path": workload})), &last); err != nil {
			t.Fatal(err)
		}
		for _, d := range last.AssuranceDelta {
			if strings.HasPrefix(d.FindingID, "finding.connection") {
				repaired[d.FindingID] = d
			}
		}
		if !agent.repair(last.Findings) {
			break
		}
	}
	if got := connectionFindings(last.Findings); !slices.Equal(got, []string{core.ConnectionSummaryFindingID + " satisfied"}) {
		t.Errorf("at the end: %q", got)
	}
	if d := repaired["finding.connection.e3"]; string(d.Kind) != "resolved_risk" {
		t.Errorf("the repaired connection reads %+v", d)
	}
	if d := repaired[core.ConnectionSummaryFindingID]; string(d.Kind) != "resolved_risk" && string(d.Kind) != "improvement" {
		t.Errorf("the summary reads %+v", d)
	}

	// Drawn again, it is something new to put right, not a change nobody mentions.
	agent.design.Edges = append(agent.design.Edges, core.CanvasEdge{ID: "back", Type: "reads/writes", From: "customers", To: "orders"})
	if err := json.Unmarshal([]byte(callTool(t, session, "assess_canvas",
		map[string]any{"session_id": "loop", "canvas": agent.design, "workload_path": workload})), &last); err != nil {
		t.Fatal(err)
	}
	classes := map[string]string{}
	for _, d := range last.AssuranceDelta {
		classes[d.FindingID] = string(d.Kind)
	}
	if classes["finding.connection.back"] != "new_risk" || classes[core.ConnectionSummaryFindingID] != "regression" {
		t.Errorf("drawn again: %v", classes)
	}
}
