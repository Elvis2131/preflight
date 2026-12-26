package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/pricing"
	"preflight/server"
)

// tested tests a design in the session "s". Without a workload it sends none.
func tested(t *testing.T, store *server.Store, canvas core.CanvasDocument, w *core.Workload) server.DesignTestResponse {
	t.Helper()
	got, err := server.RunDesignTest(store, server.DesignTestRequest{SessionID: "s", Canvas: canvas, Workload: w})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func workloadWith(journeys ...core.DeclaredJourney) *core.Workload {
	w := baseInlineWorkload(nil)
	w.Journeys = journeys
	return &w
}

func checkedJourney(id, protocol string, port int, path ...string) core.DeclaredJourney {
	return core.DeclaredJourney{ID: id, Name: id, Criticality: "tier1", Path: path, Protocol: protocol, Port: port}
}

func latestVersion(t *testing.T, store *server.Store) int {
	t.Helper()
	v, _, err := store.LatestVersion("s")
	if err != nil {
		t.Fatal(err)
	}
	return v.VersionNumber
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var api *server.APIError
	if !errors.As(err, &api) || api.Code != code {
		t.Errorf("error = %v, want %s", err, code)
	}
}

// With the real service records: what makes sense, what nobody documents, and what the design leaves open.
func TestDesignTest_OneAnswerPerConnection(t *testing.T) {
	got := tested(t, memoryStore(t), realCanvas(), workloadWith(checkedJourney("over UDP", "udp", 443, "caller", "lb")))
	answers := map[string]core.CheckedConnection{}
	for _, c := range got.Connections {
		answers[c.EdgeID] = c
	}
	for id, want := range map[string]core.HopStatus{
		"fn-table":     core.HopNetworkNotChecked,
		"caller-lb":    core.HopBlocked,
		"orders-table": core.HopNoDocumentedWay,
		"table-orders": core.HopNoDocumentedWay,
	} {
		if answers[id].Status != want {
			t.Errorf("%s is %q, want %s: %s", id, answers[id].Status, want, answers[id].Reason)
		}
	}
	if len(got.Connections) != 8 {
		t.Errorf("%d connections, want the 8 arrows that carry traffic", len(got.Connections))
	}
	if p := answers["fn-orders"].Port; p == nil || p.Number != 5432 || p.Source != core.PortAssumed || len(p.Evidence) == 0 || p.Provenance.Kind != core.KindAssumed {
		t.Errorf("port of the PostgreSQL database = %+v, want the documented default, cited", p)
	}
	if c := answers["fn-unnamed"]; c.Port != nil || c.Network.Step == "port" {
		t.Errorf("nobody knows what lets traffic out of the function, and yet a port is asked for: %+v, %+v", c.Port, c.Network)
	}
	for _, c := range tested(t, memoryStore(t), withOpenPorts(realCanvas()), workloadWith()).Connections {
		says := map[string]string{"app-stock": "Which port? " + whichStockPort + ".", "app-Cache": "Which port? " + whichCachePort + "."}[c.EdgeID]
		if says == "" {
			continue
		}
		if p := c.Port; p == nil || p.Source != core.PortUnknown || p.Number != 0 || p.Provenance.Reason != says || c.Network.Reason != says {
			t.Errorf("%s: port %+v, network %q, want %q", c.EdgeID, p, c.Network.Reason, says)
		}
	}
	if c := answers["orders-table"]; c.Check == nil || c.Check.Fix == "" || len(c.Check.Evidence) == 0 {
		t.Errorf("a way nobody documents must come with its sources and what to do instead: %+v", c.Check)
	}
	if got.Status != core.DesignProblemsFound {
		t.Errorf("status = %s", got.Status)
	}
	if len(got.Journeys) != 1 || got.Journeys[0].Flows || got.Journeys[0].NotAssessable {
		t.Errorf("journeys = %+v, want the declared one, blocked", got.Journeys)
	}
}

// The counts are of the listed connections, and "all connections work" is never said while one of them does not or is
// not known to.
func TestDesignTest_EveryTemplate(t *testing.T) {
	ids, err := templates.IDs()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		tpl, err := templates.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		store := memoryStore(t)
		first := tested(t, store, tpl.Canvas, &tpl.Workload)
		count := map[core.HopStatus]int{}
		for _, c := range first.Connections {
			count[c.Status]++
			if c.Reason == "" || c.Network.Reason == "" || c.Provenance.Kind != core.KindDerived {
				t.Errorf("%s: %s says too little: %+v", id, c.EdgeID, c)
			}
		}
		want := core.HopCounts{Works: count[core.HopWorks], NetworkNotChecked: count[core.HopNetworkNotChecked], Blocked: count[core.HopBlocked],
			NoDocumentedWay: count[core.HopNoDocumentedWay], NotSupported: count[core.HopNotSupported], CouldNotCheck: count[core.HopCouldNotCheck]}
		if first.Counts != want {
			t.Errorf("%s: counts = %+v, want %+v", id, first.Counts, want)
		}
		if first.Status == core.DesignAllWork && (count[core.HopWorks] != len(first.Connections) || len(first.NotCheckedAsTraffic) > 0) {
			t.Errorf("%s: all connections work, with %+v", id, first.Counts)
		}
		if len(first.Connections) == 0 || len(first.Paths) == 0 {
			t.Errorf("%s: %d connections, %d paths", id, len(first.Connections), len(first.Paths))
		}
		t.Logf("%s: %s %+v, %d paths, %d not traffic, unconnected %v", id, first.Status, first.Counts, len(first.Paths), len(first.NotCheckedAsTraffic), first.Unconnected)

		second := tested(t, store, tpl.Canvas, &tpl.Workload)
		if first.ReusedVersion || !second.ReusedVersion {
			t.Errorf("%s: reused = %v, then %v", id, first.ReusedVersion, second.ReusedVersion)
		}
		second.ReusedVersion = false
		if !reflect.DeepEqual(first, second) {
			t.Errorf("%s: the second answer differs from the first", id)
		}
	}
}

func TestDesignTest_ASixthPathIsAnnounced(t *testing.T) {
	fanOut := func(functions int) core.CanvasDocument {
		add := func(d *core.CanvasDocument, id string, kind core.NodeType, service string) {
			d.Nodes = append(d.Nodes, core.CanvasNode{ID: id, Type: kind, Label: id, Capability: map[string]string{}, ServiceID: service})
		}
		var d core.CanvasDocument
		add(&d, "start", core.NodeTypeLoadBalancer, "aws_lb")
		add(&d, "table", core.NodeTypeManagedDatabase, "aws_dynamodb_table")
		for i := range functions {
			id := fmt.Sprintf("fn%d", i)
			add(&d, id, core.NodeTypeCompute, "aws_lambda_function")
			d.Edges = append(d.Edges, core.CanvasEdge{ID: "a" + id, Type: core.EdgeTypeRoutesTo, From: "start", To: id},
				core.CanvasEdge{ID: "b" + id, Type: core.EdgeTypeReadsWrites, From: id, To: "table"})
		}
		return d
	}
	five := tested(t, memoryStore(t), fanOut(5), workloadWith())
	if len(five.Paths) != 5 || five.PathsTruncated != nil {
		t.Errorf("five paths: %d listed, cut = %+v", len(five.Paths), five.PathsTruncated)
	}
	six := tested(t, memoryStore(t), fanOut(6), workloadWith())
	if cut := six.PathsTruncated; len(six.Paths) != 5 || cut == nil || cut.Shown != 5 || cut.Limit != 5 || !strings.Contains(cut.Reason, "from start to table") {
		t.Errorf("six paths: %d listed, cut = %+v", len(six.Paths), cut)
	}
	if len(six.Connections) != 12 {
		t.Errorf("%d connections, want all 12: cutting the list of paths leaves none unchecked", len(six.Connections))
	}
}

func TestDesignTest_DependsOnIsNotAPass(t *testing.T) {
	canvas := realCanvas()
	canvas.Edges = append(canvas.Edges, core.CanvasEdge{ID: "dep", Type: core.EdgeTypeDependsOn, From: "caller", To: "table"})
	got := tested(t, memoryStore(t), canvas, workloadWith())
	if len(got.NotCheckedAsTraffic) != 1 || got.NotCheckedAsTraffic[0].EdgeID != "dep" || !strings.Contains(got.NotCheckedAsTraffic[0].Reason, "Depends on") {
		t.Errorf("not checked as traffic = %+v", got.NotCheckedAsTraffic)
	}
	if slices.ContainsFunc(got.Connections, func(c core.CheckedConnection) bool { return c.EdgeID == "dep" }) {
		t.Error(`"depends on" was checked as traffic`)
	}
}

// A version is a step in the design. Testing the same design again is not one.
func TestDesignTest_AnUnchangedDesignKeepsItsVersion(t *testing.T) {
	store := memoryStore(t)
	version := func(what string, canvas core.CanvasDocument, w *core.Workload, want int, reused bool) {
		t.Helper()
		got := tested(t, store, canvas, w)
		if got.VersionNumber != want || got.ReusedVersion != reused || latestVersion(t, store) != want {
			t.Errorf("%s: version %d, reused %v, latest %d, want version %d, reused %v", what, got.VersionNumber, got.ReusedVersion, latestVersion(t, store), want, reused)
		}
	}
	version("the first test", realCanvas(), workloadWith(), 1, false)
	version("the same again", realCanvas(), workloadWith(), 1, true)
	version("without a workload", realCanvas(), nil, 1, true)

	moved := realCanvas()
	slices.Reverse(moved.Nodes)
	slices.Reverse(moved.Edges)
	version("listed in another order", moved, workloadWith(), 1, true)

	cut := realCanvas()
	cut.Edges = cut.Edges[:len(cut.Edges)-1]
	version("a connection less", cut, workloadWith(), 2, false)
	version("back to the first design", realCanvas(), workloadWith(), 3, false)
	version("a journey more", realCanvas(), workloadWith(checkedJourney("j", "tcp", 6000, "fn", "orders")), 4, false)
	if got := tested(t, store, realCanvas(), nil); got.VersionNumber != 4 || len(got.Journeys) != 1 {
		t.Errorf("without a workload the latest version's counts: version %d, journeys %+v", got.VersionNumber, got.Journeys)
	}

	engine := realCanvas()
	for i := range engine.Nodes {
		if engine.Nodes[i].ID == "orders" {
			engine.Nodes[i].ServiceSettings = map[string]string{"engine": "mysql"}
		}
	}
	version("another setting", engine, nil, 5, false)
}

func TestDesignTest_TakesUpFromAnAssessment(t *testing.T) {
	store := memoryStore(t)
	assess := func() server.AssessResponse {
		t.Helper()
		got, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "s", Canvas: realCanvas(), Workload: workloadWith()})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	assess()
	if got := tested(t, store, realCanvas(), workloadWith()); got.VersionNumber != 1 || !got.ReusedVersion {
		t.Errorf("after an assessment of the same design: version %d, reused %v", got.VersionNumber, got.ReusedVersion)
	}
	if got := assess(); got.VersionNumber != 2 || got.Graph == nil || *got.Graph == "" {
		t.Errorf("an assessment always makes a version, with its picture: %d", got.VersionNumber)
	}
}

func TestDesignTest_ClicksAtTheSameTimeMakeOneVersion(t *testing.T) {
	store, err := server.OpenStore(filepath.Join(t.TempDir(), "sessions.db")) // each connection to ":memory:" is a database of its own
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const clicks = 8
	answers, errs := make([]server.DesignTestResponse, clicks), make([]error, clicks)
	var wg sync.WaitGroup
	for i := range clicks {
		wg.Go(func() {
			answers[i], errs[i] = server.RunDesignTest(store, server.DesignTestRequest{SessionID: "s", Canvas: realCanvas(), Workload: workloadWith()})
		})
	}
	wg.Wait()
	stored := 0
	for i := range clicks {
		if errs[i] != nil || answers[i].VersionNumber != 1 {
			t.Fatalf("click %d: version %d, %v", i, answers[i].VersionNumber, errs[i])
		}
		if !answers[i].ReusedVersion {
			stored++
		}
	}
	if stored != 1 || latestVersion(t, store) != 1 {
		t.Errorf("%d of them stored a version, the latest is %d", stored, latestVersion(t, store))
	}
}

func TestDesignTest_AnotherPriceListMakesAVersion(t *testing.T) {
	prices, err := pricing.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer prices.Close()
	for _, id := range []string{"spring", "autumn"} {
		if err := prices.PutSnapshot(realPricingSnapshot(id)); err != nil {
			t.Fatal(err)
		}
	}
	store := memoryStore(t)
	store.AttachPricingStore(prices)
	run := func(snapshot string) (server.DesignTestResponse, error) {
		return server.RunDesignTest(store, server.DesignTestRequest{SessionID: "s", Canvas: realCanvas(), Workload: workloadWith(), PriceSnapshotID: snapshot})
	}
	for i, c := range []struct {
		snapshot string
		version  int
	}{{"spring", 1}, {"spring", 1}, {"", 1}, {"autumn", 2}, {"autumn", 2}} {
		if got, err := run(c.snapshot); err != nil || got.VersionNumber != c.version {
			t.Errorf("call %d, prices %q: version %d, %v, want %d", i, c.snapshot, got.VersionNumber, err, c.version)
		}
	}
	_, err = run("winter")
	wantCode(t, err, "snapshot_not_found")
}

func TestDesignTest_RefusesWhatAnAssessmentRefuses(t *testing.T) {
	misplaced := realCanvas()
	misplaced.Edges = misplaced.Edges[1:]
	purpose := realCanvas()
	purpose.Edges[4].Purpose = "gossip"
	for _, c := range []struct {
		name string
		req  server.DesignTestRequest
		code string
	}{
		{"no session", server.DesignTestRequest{Canvas: realCanvas(), Workload: workloadWith()}, "invalid_request_body"},
		{"a journey that goes nowhere", server.DesignTestRequest{SessionID: "s", Canvas: realCanvas(), Workload: workloadWith(checkedJourney("j", "tcp", 443, "fn"))}, "invalid_workload"},
		{"a subnet in no network", server.DesignTestRequest{SessionID: "s", Canvas: misplaced, Workload: workloadWith()}, "invalid_placement"},
		{"a purpose that does not exist", server.DesignTestRequest{SessionID: "s", Canvas: purpose, Workload: workloadWith()}, "invalid_service_facts"},
		{"nothing drawn", server.DesignTestRequest{SessionID: "s", Workload: workloadWith()}, "insufficient_model"},
	} {
		store := memoryStore(t)
		_, err := server.RunDesignTest(store, c.req)
		wantCode(t, err, c.code)
		if latestVersion(t, store) != 0 {
			t.Errorf("%s: a version was stored", c.name)
		}
	}
	store := memoryStore(t)
	tested(t, store, realCanvas(), workloadWith())
	_, err := server.RunDesignTest(store, server.DesignTestRequest{SessionID: "s"})
	wantCode(t, err, "insufficient_model")
}

func TestDesignTest_SameOverHTTPAndMCP(t *testing.T) {
	mux := http.NewServeMux()
	overHTTP, overMCP := memoryStore(t), memoryStore(t)
	mux.HandleFunc("POST /sessions/{id}/test", server.DesignTestHandler(overHTTP))
	post := func(body []byte) (int, []byte) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sessions/s/test", bytes.NewReader(body)))
		return rec.Code, rec.Body.Bytes()
	}
	body, err := json.Marshal(map[string]any{"session_id": "another one", "canvas": realCanvas(), "workload": workloadWith(checkedJourney("j", "tcp", 6000, "fn", "orders"))})
	if err != nil {
		t.Fatal(err)
	}
	code, answer := post(body)
	if code != http.StatusOK {
		t.Fatalf("%d: %s", code, answer)
	}
	var fields map[string]any
	if err := json.Unmarshal(answer, &fields); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"session_id", "version_number", "reused_version", "status", "counts", "connections", "paths", "not_checked_as_traffic", "unconnected", "journeys", "provenance"} {
		if v, ok := fields[f]; !ok || v == nil {
			t.Errorf("%s is missing from the answer", f)
		}
	}
	if fields["session_id"] != "s" {
		t.Errorf("session = %v, want the one in the URL", fields["session_id"])
	}

	var args map[string]any
	if err := json.Unmarshal(body, &args); err != nil {
		t.Fatal(err)
	}
	args["session_id"] = "s"
	res, err := mcpClient(t, overMCP).CallTool(context.Background(), &mcp.CallToolParams{Name: "test_design", Arguments: args})
	if err != nil || res.IsError {
		t.Fatalf("over MCP: %v %+v", err, res)
	}
	var same map[string]any
	if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &same); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fields, same) {
		t.Error("HTTP and MCP answer differently")
	}

	if code, answer := post([]byte(`{"canvas":`)); code != http.StatusBadRequest || !strings.Contains(string(answer), "invalid_request_body") {
		t.Errorf("half a body: %d %s", code, answer)
	}
	if code, answer := post([]byte(`{"canvas":{"nodes":[],"edges":[]}}`)); code != http.StatusUnprocessableEntity || !strings.Contains(string(answer), "insufficient_model") {
		t.Errorf("an empty design: %d %s", code, answer)
	}
}
