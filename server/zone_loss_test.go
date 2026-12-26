package server_test

// zone_loss through the real entry points: every fault type is described to an MCP client and in the API
// document, and losing a zone of a template works end to end, including as a saved scenario in the report.

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/server"
	"preflight/tests/openservices"
)

func TestFaultTypes_AreNamedEverywhere(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	named := func(where, text string) {
		t.Helper()
		for _, f := range core.FaultTypes {
			if !strings.Contains(text, f) {
				t.Errorf("%s does not name the fault type %s", where, f)
			}
		}
	}

	rec := httptest.NewRecorder()
	server.OpenAPISpecHandler()(rec, httptest.NewRequest("GET", "/openapi.json", nil))
	var spec struct {
		Paths map[string]map[string]struct {
			Description string          `json:"description"`
			RequestBody json.RawMessage `json:"requestBody"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatal(err)
	}
	named("the API description of /simulate", spec.Paths["/simulate"]["post"].Description)
	named("the API schema of /simulate", string(spec.Paths["/simulate"]["post"].RequestBody))

	tools, err := mcpClient(t, store).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name != "simulate" {
			continue
		}
		schema, _ := json.Marshal(tool.InputSchema)
		named("the MCP simulate tool's description", tool.Description)
		named("the MCP simulate tool's schema", string(schema))
		return
	}
	t.Error("no simulate tool")
}

func mcpClient(t *testing.T, store *server.Store) *mcp.ClientSession {
	t.Helper()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := server.NewMCPServer(store).Connect(context.Background(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client"}, nil).Connect(context.Background(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close(); ss.Wait() })
	return cs
}

func TestZoneLoss_ThreeTierTemplate_EndToEnd(t *testing.T) {
	server.UseServices(t, openservices.Like) // about the zone, not about which services were reviewed
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	tpl, err := templates.Load("three-tier-vpc")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "zone", Canvas: tpl.Canvas, Workload: &tpl.Workload}); err != nil {
		t.Fatal(err)
	}

	faults := []core.Fault{{Type: "zone_loss", Target: "eu-west-1a"}}
	res, err := mcpClient(t, store).CallTool(context.Background(), &mcp.CallToolParams{Name: "simulate",
		Arguments: map[string]any{"session_id": "zone", "version_number": 1, "faults": faults}})
	if err != nil || res.IsError {
		t.Fatalf("simulate over MCP: %v %+v", err, res)
	}
	buf, _ := json.Marshal(res.StructuredContent)
	var sim core.SimulateResponse
	if err := json.Unmarshal(buf, &sim); err != nil {
		t.Fatal(err)
	}
	if sim.Traffic.Value != core.TrafficAllJourneysFlow {
		t.Errorf("traffic = %+v, want %s", sim.Traffic, core.TrafficAllJourneysFlow)
	}
	if sim.Capacity.State != core.AssessmentStateNotAssessable {
		t.Errorf("capacity = %+v, want not_assessable", sim.Capacity)
	}

	if err := store.SaveScenario("zone", core.SavedScenario{Name: "lose zone a", Faults: faults}); err != nil {
		t.Fatal(err)
	}
	report, err := server.GetReport(store, "zone", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Scenarios) != 1 || report.Scenarios[0].Traffic.Value != core.TrafficAllJourneysFlow {
		t.Errorf("report scenarios = %+v, want the zone loss with every journey flowing", report.Scenarios)
	}
	html, err := core.RenderReportHTML(report)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "lose zone a") {
		t.Error("the HTML report does not show the scenario")
	}
}
