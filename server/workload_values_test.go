package server_test

// What a declared workload does to a real assessment, through the HTTP handlers the canvas and an agent use.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/server"
	"preflight/tests/openservices"
)

type workloadServer struct {
	t   *testing.T
	mux *http.ServeMux
}

func newWorkloadServer(t *testing.T) workloadServer {
	t.Helper()
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	mux := http.NewServeMux()
	mux.HandleFunc("POST /assess", server.AssessHandler(store))
	mux.HandleFunc("POST /sessions/{id}/canvas", server.AssessCanvasHandler(store))
	mux.HandleFunc("POST /simulate", server.SimulateHandler(store))
	mux.HandleFunc("GET /sessions/{id}/versions/{n}", server.GetVersionHandler(store))
	mux.HandleFunc("GET /sessions/{id}/versions/{n}/report", server.GetReportHandler(store))
	return workloadServer{t, mux}
}

// call sends a request and fails the test if the answer has no body.
func (s workloadServer) call(method, path string, body, out any) (int, string) {
	s.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			s.t.Fatal(err)
		}
	}
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest(method, path, &buf))
	if rec.Body.Len() == 0 {
		s.t.Errorf("%s %s: status %d with an empty body", method, path, rec.Code)
	}
	if out != nil && rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			s.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	return rec.Code, rec.Body.String()
}

// simpleNetwork is a real template whose app -> database journey flows, with only a name and region declared.
func simpleNetwork(t *testing.T) (core.CanvasDocument, map[string]any) {
	t.Helper()
	tpl, err := templates.Load("three-tier-vpc")
	if err != nil {
		t.Fatal(err)
	}
	return tpl.Canvas, map[string]any{"schema_version": "1.7.0", "name": "shop", "regions": []string{"eu-west-1"}}
}

func dataJourney(peak float64) map[string]any {
	return map[string]any{"id": "data", "name": "App to database", "path": []string{"aws_eks_cluster.app", "aws_db_instance.db"},
		"protocol": "tcp", "port": 5432, "criticality": "tier2", "peak_rps": peak, "steady_rps": 1}
}

func TestCapacityOfZeroOrLess_IsAClear4xx(t *testing.T) {
	s := newWorkloadServer(t)
	canvas, workload := simpleNetwork(t)
	workload["journeys"] = []any{dataJourney(800)}
	for _, field := range []string{"capacity", "node_capacity_rps"} {
		key := map[string]string{"capacity": "managed_database_rps", "node_capacity_rps": "aws_db_instance.db"}[field]
		for _, v := range []float64{0, -5} {
			workload[field] = map[string]float64{key: v}
			code, body := s.call("POST", "/sessions/zero/canvas", map[string]any{"canvas": canvas, "workload": workload}, nil)
			if code != http.StatusUnprocessableEntity || !strings.Contains(body, key) || !strings.Contains(body, "greater than 0") {
				t.Errorf("%s %v: %d %s, want a 422 naming %s", field, v, code, body, key)
			}
		}
		delete(workload, field)
	}

	golden, err := os.ReadFile(filepath.Join("..", "golden", "workload.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"0", "-5", ".inf", ".nan"} {
		path := filepath.Join(t.TempDir(), "workload.yaml")
		if err := os.WriteFile(path, bytes.Replace(golden, []byte("managed_database_rps: 300"), []byte("managed_database_rps: "+v), 1), 0o600); err != nil {
			t.Fatal(err)
		}
		code, body := s.call("POST", "/assess", server.AssessRequest{SessionID: "zero-tf", BundleDir: filepath.Join("..", "golden", "aws"), WorkloadPath: path}, nil)
		if code != http.StatusUnprocessableEntity || !strings.Contains(body, "managed_database_rps") {
			t.Errorf("terraform %s: %d %s, want a 422 naming managed_database_rps", v, code, body)
		}
	}
}

// These used to stop the request with no answer, or to give a result that could not be sent.
func TestWorkloadNoCheckCanUse_IsAClear422(t *testing.T) {
	s := newWorkloadServer(t)
	canvas, workload := simpleNetwork(t)
	emptyStep, huge := dataJourney(800), dataJourney(1.7e308)
	emptyStep["path"] = []string{"|", "aws_db_instance.db"}
	for want, journey := range map[string]map[string]any{"names no component": emptyStep, "too large": huge} {
		workload["journeys"] = []any{journey}
		code, body := s.call("POST", "/sessions/unusable/canvas", map[string]any{"canvas": canvas, "workload": workload}, nil)
		if code != http.StatusUnprocessableEntity || !strings.Contains(body, want) {
			t.Errorf("%d %s, want a 422 that says %q", code, body, want)
		}
	}
}

func TestOverload_IsAFailingFinding_UnknownCapacityIsNot(t *testing.T) {
	server.UseServices(t, openservices.Like) // about load, not about which services were reviewed
	s := newWorkloadServer(t)
	canvas, workload := simpleNetwork(t)
	workload["journeys"] = []any{dataJourney(800)}
	workload["capacity"] = map[string]float64{"managed_database_rps": 100}

	var resp server.AssessResponse
	if code, body := s.call("POST", "/sessions/load/canvas", map[string]any{"canvas": canvas, "workload": workload}, &resp); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	status := map[string]string{}
	for _, e := range resp.Scorecard.Entries {
		status[e.FindingID] = e.Status
	}
	if got := status["finding.load.bottleneck.aws_db_instance.db"]; got != "unsatisfied" {
		t.Errorf("database at 800 of 100: %q, want unsatisfied", got)
	}
	if got := status["finding.load.bottleneck.aws_eks_cluster.app"]; got != "not_assessable" {
		t.Errorf("app with no declared capacity: %q, want not_assessable", got)
	}

	var sim core.SimulateResponse
	s.call("POST", "/simulate", server.SimulateRequest{SessionID: "load", VersionNumber: 1}, &sim)
	if len(sim.Load) != 2 || sim.Load[0].NodeID != "aws_db_instance.db" || sim.Load[1].OfferedRPS != 800 || sim.Load[1].Capacity != nil || sim.Load[1].NotAssessableReason == "" {
		t.Errorf("load = %+v, want the database first, then the app with 800 arriving and an unknown capacity", sim.Load)
	}

	// Raising the database's capacity shows up as an improvement in the next version.
	workload["node_capacity_rps"] = map[string]float64{"aws_db_instance.db": 1000}
	s.call("POST", "/sessions/load/canvas", map[string]any{"canvas": canvas, "workload": workload}, &resp)
	for _, d := range resp.AssuranceDelta {
		if d.FindingID == "finding.load.bottleneck.aws_db_instance.db" && d.Kind != core.DeltaImprovement {
			t.Errorf("delta = %+v, want an improvement", d)
		}
	}
}

func TestNodeCapacity_ForSomethingNotInTheDesign_IsRejected(t *testing.T) {
	s := newWorkloadServer(t)
	canvas, workload := simpleNetwork(t)
	workload["node_capacity_rps"] = map[string]float64{"aws_db_instance.old": 100}
	code, body := s.call("POST", "/sessions/typo/canvas", map[string]any{"canvas": canvas, "workload": workload}, nil)
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "invalid_workload") || !strings.Contains(body, "aws_db_instance.old") {
		t.Errorf("%d %s, want a 422 naming the unknown component", code, body)
	}
}

func TestNameAndRegionOnly_CanBeAssessedAndTested(t *testing.T) {
	s := newWorkloadServer(t)
	canvas, workload := simpleNetwork(t)
	var resp server.AssessResponse
	if code, body := s.call("POST", "/sessions/bare/canvas", map[string]any{"canvas": canvas, "workload": workload}, &resp); code != http.StatusOK {
		t.Fatalf("%d %s, want the design assessed", code, body)
	}
	if len(resp.Findings) == 0 {
		t.Error("no findings")
	}
	for _, f := range resp.Findings {
		if f.Dimensions.Impact.State == core.AssessmentStateAssessed {
			t.Errorf("%s: impact = %+v, want not assessable: criticality is not declared", f.ID, f.Dimensions.Impact)
		}
		if strings.HasPrefix(f.ID, "finding.load.") {
			t.Errorf("%s: no traffic is declared, so there is no load to report", f.ID)
		}
	}
	if code, body := s.call("POST", "/simulate", server.SimulateRequest{SessionID: "bare", VersionNumber: 1}, nil); code != http.StatusOK {
		t.Errorf("simulate: %d %s", code, body)
	}
	for _, path := range []string{"/sessions/bare/versions/1", "/sessions/bare/versions/1/report"} {
		if code, body := s.call("GET", path, nil, nil); code != http.StatusOK {
			t.Errorf("%s: %d %s", path, code, body)
		}
	}
}

// An agent gets the same answers over MCP, whose tools check their arguments and results against schemas:
// a workload with no criticality goes in, and an unknown capacity comes out as null.
func TestMCP_MinimalWorkloadIn_UnknownCapacityOut(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.NewMCPServer(store).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Wait()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	canvas, workload := simpleNetwork(t)
	workload["journeys"] = []any{dataJourney(800)}
	call := func(tool string, args map[string]any, out any) {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil || res.IsError || len(res.Content) == 0 {
			t.Fatalf("%s: %v %+v", tool, err, res)
		}
		if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), out); err != nil {
			t.Fatal(err)
		}
	}
	var assessed server.AssessResponse
	call("assess_canvas", map[string]any{"session_id": "mcp", "canvas": canvas, "workload": workload}, &assessed) // with no path to a file: the workload is right there
	var sim core.SimulateResponse
	call("simulate", map[string]any{"session_id": "mcp", "version_number": assessed.VersionNumber, "faults": []any{}}, &sim)
	if len(sim.Load) != 2 || sim.Load[0].Capacity != nil || sim.Load[0].OfferedRPS != 800 {
		t.Errorf("load = %+v, want two components with 800 arriving and an unknown capacity", sim.Load)
	}
}

func TestAssessCanvas_NoWorkloadAtAllIsSaidPlainly(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, err = server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "s"})
	if err == nil || !strings.Contains(err.Error(), "no workload was sent. Send one in workload") {
		t.Errorf("%v", err)
	}
}
