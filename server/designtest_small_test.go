package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/server"
)

// Testing the connections of a design that cannot be assessed yet: it is too small, or its workload has no name or region.

func service(id, label string, kind core.NodeType, serviceID string) core.CanvasNode {
	return core.CanvasNode{ID: id, Type: kind, Label: label, Capability: map[string]string{}, ServiceID: serviceID}
}

// twoStores is a database wired straight to a table, and nothing else.
func twoStores() core.CanvasDocument {
	return core.CanvasDocument{
		Nodes: []core.CanvasNode{service("n1", "Orders database", core.NodeTypeManagedDatabase, "aws_db_instance"), service("n2", "Orders table", core.NodeTypeManagedDatabase, "aws_dynamodb_table")},
		Edges: []core.CanvasEdge{{ID: "e", Type: core.EdgeTypeReadsWrites, From: "n1", To: "n2"}},
	}
}

// oneThatWorks has a single connection, and that works: S3 delivers its events to a function by itself.
func oneThatWorks() core.CanvasDocument {
	return core.CanvasDocument{
		Nodes: []core.CanvasNode{service("files", "Uploads", core.NodeTypeObjectStore, "aws_s3_bucket"), service("fn", "Resizer", core.NodeTypeCompute, "aws_lambda_function")},
		Edges: []core.CanvasEdge{{ID: "e", Type: core.EdgeTypeRoutesTo, From: "files", To: "fn"}},
	}
}

func notStored(t *testing.T, what string, store *server.Store, got server.DesignTestResponse, status server.AssessmentStatus, missing ...string) {
	t.Helper()
	a := got.Assessment
	if a.Status != status || a.Reason == "" || !slices.Equal(a.Missing, missing) || len(a.Guidance) != len(missing) {
		t.Errorf("%s: assessment = %+v, want %s, missing %v, with a hint for each", what, a, status, missing)
	}
	if got.VersionNumber != 0 || got.ReusedVersion || latestVersion(t, store) != 0 {
		t.Errorf("%s: version %d, reused %v, latest stored %d; nothing may be stored", what, got.VersionNumber, got.ReusedVersion, latestVersion(t, store))
	}
	if got.Status == core.DesignAllWork {
		t.Errorf("%s: a design that was not assessed is no pass", what)
	}
}

// The owner's own case: a database and a table on an empty canvas, with an arrow.
func TestDesignTest_TwoServicesAlone(t *testing.T) {
	store := memoryStore(t)
	got := tested(t, store, twoStores(), workloadWith())
	notStored(t, "two services", store, got, server.AssessmentTooSmall, "entry_point")
	if len(got.Connections) != 1 || got.Counts.NoDocumentedWay != 1 || got.Status != core.DesignProblemsFound {
		t.Fatalf("connections = %+v, counts %+v, overall %s", got.Connections, got.Counts, got.Status)
	}
	c := got.Connections[0]
	if c.Status != core.HopNoDocumentedWay || !strings.Contains(c.Reason, "We found no documented way for Amazon RDS to send its data to Amazon DynamoDB") {
		t.Errorf("%s: %s", c.Status, c.Reason)
	}
	if !strings.Contains(c.Check.Hint, "If this arrow stands for events") {
		t.Errorf("hint = %q, want the purpose under which there is a documented way", c.Check.Hint)
	}
	if c.Check == nil || c.Check.Verdict != core.ConnectionNoDocumentedPath || c.Check.Fix == "" || c.Check.Checked == "" || len(c.Check.Evidence) == 0 {
		t.Errorf("check = %+v, want the reason, the fix, the sources and the date", c.Check)
	}
}

func TestDesignTest_WhatKeepsADesignFromBeingAssessed(t *testing.T) {
	big := realCanvas()
	workload := func(name string, regions ...string) *core.Workload {
		w := workloadWith()
		w.Name, w.Regions = name, regions
		return w
	}
	for _, c := range []struct {
		what    string
		canvas  core.CanvasDocument
		w       *core.Workload
		status  server.AssessmentStatus
		missing []string
		says    []string
	}{
		{"no name", big, workload("", "eu-west-1"), server.AssessmentWorkloadIncomplete, []string{"name"}, []string{"has no name"}},
		{"no region", big, workload("shop"), server.AssessmentWorkloadIncomplete, []string{"regions"}, []string{"has no region"}},
		{"a region left blank", big, workload("shop", ""), server.AssessmentWorkloadIncomplete, []string{"regions"}, []string{"has no region"}},
		{"neither", big, workload(""), server.AssessmentWorkloadIncomplete, []string{"name", "regions"}, []string{"has no name and no region"}},
		{"no workload at all", big, nil, server.AssessmentWorkloadIncomplete, []string{"name", "regions"}, []string{"has no name and no region"}},
		{"too small, and no name", twoStores(), workload("", "eu-west-1"), server.AssessmentTooSmall, []string{"entry_point", "name"}, []string{"too small", "has no name"}},
		{"one that works, alone", oneThatWorks(), workloadWith(), server.AssessmentTooSmall, []string{"entry_point"}, []string{"too small"}},
		{"only a function", core.CanvasDocument{Nodes: []core.CanvasNode{service("fn", "Fn", core.NodeTypeCompute, "aws_lambda_function")}}, workloadWith(), server.AssessmentTooSmall, []string{"entry_point", "stateful_node"}, []string{"too small"}},
	} {
		store := memoryStore(t)
		got := tested(t, store, c.canvas, c.w)
		notStored(t, c.what, store, got, c.status, c.missing...)
		for _, words := range append(c.says, "Nothing was stored") {
			if !strings.Contains(got.Assessment.Reason, words) {
				t.Errorf("%s: the reason %q does not say %q", c.what, got.Assessment.Reason, words)
			}
		}
		for _, text := range append([]string{got.Assessment.Reason}, got.Assessment.Guidance...) {
			for _, bad := range append(c.missing, "server:", "schema", "threshold") {
				if bad != "name" && strings.Contains(text, bad) {
					t.Errorf("%s: %q contains %q", c.what, text, bad)
				}
			}
		}
	}

	works := tested(t, memoryStore(t), oneThatWorks(), workloadWith())
	if works.Counts.Works != 1 || len(works.Connections) != 1 || works.Status != core.DesignNotAllChecked {
		t.Errorf("counts %+v, overall %s: the connection works, and the design as a whole was not assessed", works.Counts, works.Status)
	}

	stored := tested(t, memoryStore(t), realCanvas(), workloadWith())
	if want := (server.DesignAssessment{Status: server.AssessmentStored, Missing: []string{}, Guidance: []string{}}); !reflect.DeepEqual(stored.Assessment, want) {
		t.Errorf("assessment of a stored design = %+v", stored.Assessment)
	}
}

// A missing name changes nothing about the traffic: every answer is the one the stored design gets.
func TestDesignTest_SameAnswersWhetherOrNotItIsStored(t *testing.T) {
	ids, err := templates.IDs()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		tpl, err := templates.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		stored := tested(t, memoryStore(t), tpl.Canvas, &tpl.Workload)
		nameless := tpl.Workload
		nameless.Name = ""
		store := memoryStore(t)
		got := tested(t, store, tpl.Canvas, &nameless)
		notStored(t, id, store, got, server.AssessmentWorkloadIncomplete, "name")
		if stored.Status == core.DesignAllWork {
			stored.Status = core.DesignNotAllChecked
		}
		if asJSON(t, got.DesignCheck) != asJSON(t, stored.DesignCheck) {
			t.Errorf("%s: the answers differ from those of the stored design", id)
		}
	}
}

// Left out is not the same as wrong.
func TestDesignTest_AWrongValueIsStillRefused(t *testing.T) {
	broken := func(change func(*core.Workload)) *core.Workload {
		w := workloadWith()
		w.Name, w.Regions = "", nil
		change(w)
		return w
	}
	for _, c := range []struct {
		what string
		w    *core.Workload
		says string
	}{
		{"a capacity below zero", broken(func(w *core.Workload) { w.Capacity = map[string]float64{"app_node_rps": -5} }), "app_node_rps"},
		{"a capacity for something that is not there", broken(func(w *core.Workload) { w.NodeCapacityRPS = map[string]float64{"ghost": 5} }), "ghost"},
		{"a journey that goes nowhere", broken(func(w *core.Workload) { w.Journeys = []core.DeclaredJourney{checkedJourney("j", "tcp", 443, "n1")} }), "Path"},
		{"one region of two left blank", broken(func(w *core.Workload) { w.Regions = []string{"eu-west-1", ""} }), "Regions"},
	} {
		for size, canvas := range map[string]core.CanvasDocument{"small": twoStores(), "whole": realCanvas()} {
			store := memoryStore(t)
			_, err := server.RunDesignTest(store, server.DesignTestRequest{SessionID: "s", Canvas: canvas, Workload: c.w})
			wantCode(t, err, "invalid_workload")
			var api *server.APIError
			if errors.As(err, &api) && (api.Status != http.StatusUnprocessableEntity || !strings.Contains(api.Message, c.says) || strings.Contains(api.Message, "Workload.Name")) {
				t.Errorf("%s, %s design: %d %q, want 422 about %q only", c.what, size, api.Status, api.Message, c.says)
			}
			if latestVersion(t, store) != 0 {
				t.Errorf("%s: a version was stored", c.what)
			}
		}
	}
}

func TestDesignTest_NothingDrawn(t *testing.T) {
	for what, w := range map[string]*core.Workload{"with a workload": workloadWith(), "without one": nil} {
		store := memoryStore(t)
		_, err := server.RunDesignTest(store, server.DesignTestRequest{SessionID: "s", Workload: w})
		wantCode(t, err, "insufficient_model")
		var api *server.APIError
		if errors.As(err, &api) && (api.Status != http.StatusUnprocessableEntity || api.Message != "Nothing is drawn yet. Add a service, then test the design.") {
			t.Errorf("%s: %d %q", what, api.Status, api.Message)
		}
	}
}

// A journey over a fragment is really computed, and one in a design that already has versions leaves those alone.
func TestDesignTest_SmallDesignsAndTheVersionsOfTheSession(t *testing.T) {
	store := memoryStore(t)
	tested(t, store, realCanvas(), workloadWith(checkedJourney("j", "tcp", 443, "n1", "n2")))
	got := tested(t, store, twoStores(), nil) // the workload of version 1
	if got.Assessment.Status != server.AssessmentTooSmall || !slices.Equal(got.Assessment.Missing, []string{"entry_point"}) || got.VersionNumber != 0 {
		t.Errorf("assessment = %+v, version %d", got.Assessment, got.VersionNumber)
	}
	if len(got.Journeys) != 1 || got.Journeys[0].Flows || got.Journeys[0].NotAssessable || got.Journeys[0].BlockedAt != "n2" {
		t.Errorf("journeys = %+v, want the declared one, stopped at the table", got.Journeys)
	}
	if latestVersion(t, store) != 1 {
		t.Errorf("latest version = %d, want 1 still", latestVersion(t, store))
	}
	if again := tested(t, store, realCanvas(), nil); !again.ReusedVersion || again.VersionNumber != 1 || again.Assessment.Status != server.AssessmentStored {
		t.Errorf("back to the first design: version %d, reused %v, %+v", again.VersionNumber, again.ReusedVersion, again.Assessment)
	}
}

// A workload file is read like an inline one: what it leaves out is named, what is wrong with it is refused.
func TestDesignTest_AWorkloadFileWithoutAName(t *testing.T) {
	file := func(text string) string {
		p := filepath.Join(t.TempDir(), "workload.yaml")
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	store := memoryStore(t)
	got, err := server.RunDesignTest(store, server.DesignTestRequest{SessionID: "s", Canvas: realCanvas(), WorkloadPath: file("schema_version: 1.7.0\nregions: [eu-west-1]\n")})
	if err != nil {
		t.Fatal(err)
	}
	notStored(t, "a file without a name", store, got, server.AssessmentWorkloadIncomplete, "name")
	for what, path := range map[string]string{"no such file": filepath.Join(t.TempDir(), "none.yaml"), "a wrong value": file("schema_version: 1.7.0\ncapacity: {app_node_rps: 0}\n")} {
		_, err := server.RunDesignTest(store, server.DesignTestRequest{SessionID: "s", Canvas: realCanvas(), WorkloadPath: path})
		if wantCode(t, err, "invalid_workload"); latestVersion(t, store) != 0 {
			t.Errorf("%s: a version was stored", what)
		}
	}
}

func TestDesignTest_SmallOverHTTPAndMCP(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sessions/{id}/test", server.DesignTestHandler(memoryStore(t)))
	body, err := json.Marshal(map[string]any{"canvas": twoStores()})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sessions/s/test", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("%d: %s", rec.Code, rec.Body)
	}
	if strings.Contains(strings.Replace(rec.Body.String(), `"fix_all":null`, "", 1), "null") { // fix_all is no list: there is one or none
		t.Errorf("a list with nothing in it must be [], not null: %s", rec.Body)
	}
	var overHTTP, overMCP map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &overHTTP); err != nil {
		t.Fatal(err)
	}
	if a, _ := overHTTP["assessment"].(map[string]any); a["status"] != "too_small" || len(a["missing"].([]any)) != 3 || len(a["guidance"].([]any)) != 3 {
		t.Errorf("assessment = %v", overHTTP["assessment"])
	}
	if v, ok := overHTTP["version_number"]; !ok || v != 0.0 {
		t.Errorf("version_number = %v, want 0", v)
	}
	res, err := mcpClient(t, memoryStore(t)).CallTool(context.Background(), &mcp.CallToolParams{Name: "test_design", Arguments: map[string]any{"session_id": "s", "canvas": twoStores()}})
	if err != nil || res.IsError {
		t.Fatalf("over MCP: %v %+v", err, res)
	}
	if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &overMCP); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(overHTTP, overMCP) {
		t.Error("HTTP and MCP answer differently")
	}
}
