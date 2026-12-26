package server_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"preflight/core"
	"preflight/server"
)

// testdata/old-product was written by the server of the tag "baseline", before connection checks, service settings and
// connection purposes existed: a database with sessions, scenarios and settings, and the designs that were posted to it.
// What a person saved then has to open now, with every value it had.

type oldDesign struct {
	Canvas   json.RawMessage `json:"canvas"`
	Workload json.RawMessage `json:"workload"`
}

func oldProduct(t *testing.T) (*server.Store, map[string]oldDesign) {
	t.Helper()
	dump, err := os.ReadFile("testdata/old-product/sessions.sql")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sessions.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(dump)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	store, err := server.OpenStore(path)
	if err != nil {
		t.Fatalf("the new product cannot open a database of the old one: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	raw, err := os.ReadFile("testdata/old-product/designs.json")
	if err != nil {
		t.Fatal(err)
	}
	designs := map[string]oldDesign{}
	if err := json.Unmarshal(raw, &designs); err != nil {
		t.Fatal(err)
	}
	return store, designs
}

func TestOldProduct_StoredSessionsOpen(t *testing.T) {
	store, designs := oldProduct(t)
	for sid, d := range designs {
		versions, err := server.ListVersions(store, sid)
		if err != nil || len(versions) != 1 || len(versions[0].Findings) == 0 {
			t.Fatalf("%s: %d versions, %v", sid, len(versions), err)
		}
		stored, _, err := store.GetVersion(sid, 1)
		if err != nil {
			t.Fatal(err)
		}
		if lost := missingFrom(plain(t, stored.Workload), plain(t, d.Workload), ""); len(lost) > 0 {
			t.Errorf("%s: the stored workload lost %v", sid, lost)
		}
		if _, err := server.GetReport(store, sid, 1); err != nil {
			t.Errorf("%s: report: %v", sid, err)
		}
		for _, faults := range [][]core.Fault{nil, {{Type: "region_loss", Target: "eu-west-1"}}} {
			if _, err := server.Simulate(store, server.SimulateRequest{SessionID: sid, VersionNumber: 1, Faults: faults}); err != nil {
				t.Errorf("%s: simulate %v: %v", sid, faults, err)
			}
		}
	}
	if saved, err := server.EvaluateSavedScenarios(store, "tpl-event-driven", 1); err != nil || len(saved) != 3 {
		t.Errorf("saved scenarios: %d, %v, want the three that were saved", len(saved), err)
	}
	if got := store.K6Image(); got != "grafana/k6:1.0.0" {
		t.Errorf("the load test image is %q", got)
	}
	if got, err := store.GetFlociSettings(); err != nil || got.Mode != "external" || got.Endpoint != "http://127.0.0.1:9778" {
		t.Errorf("the local AWS setting is %+v", got)
	}
	if got := store.GetLLMSettings(); got.BaseURL != "http://127.0.0.1:9779/v1" || got.Model != "m1" {
		t.Errorf("the language model setting is %+v", got)
	}
}

// The files themselves: the design and the workload as the old product took them.
func TestOldProduct_SavedDesignsAreTakenWithEveryValue(t *testing.T) {
	store, designs := oldProduct(t)
	for sid, d := range designs {
		var canvas core.CanvasDocument
		var workload core.Workload
		if err := json.Unmarshal(d.Canvas, &canvas); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(d.Workload, &workload); err != nil {
			t.Fatal(err)
		}
		if lost := missingFrom(plain(t, canvas), plain(t, d.Canvas), ""); len(lost) > 0 {
			t.Errorf("%s: the canvas lost %v", sid, lost)
		}
		got, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: sid, Canvas: canvas, Workload: &workload})
		if sid == "w-capzero" { // the old product took a capacity of 0 and divided by it
			wantCode(t, err, "invalid_workload")
			continue
		}
		if err != nil || got.VersionNumber != 2 {
			t.Errorf("%s: version %d, %v", sid, got.VersionNumber, err)
			continue
		}
		before, _, _ := store.GetVersion(sid, 1)
		after, _, err := store.GetVersion(sid, 2)
		if err != nil {
			t.Fatal(err)
		}
		if lost := missingFrom(plain(t, after.IR), plain(t, before.IR), ""); len(lost) > 0 {
			t.Errorf("%s: what the engine is given lost %v", sid, lost)
		}
	}
}

func plain(t *testing.T, v any) any {
	t.Helper()
	b, ok := v.(json.RawMessage)
	if !ok {
		var err error
		if b, err = json.Marshal(v); err != nil {
			t.Fatal(err)
		}
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// missingFrom names what old says and now does not. The version of a format may change, and with it the hash.
func missingFrom(now, old any, at string) (lost []string) {
	switch o := old.(type) {
	case map[string]any:
		n, _ := now.(map[string]any)
		for k, v := range o {
			if v == nil || k == "schema_version" || k == "version_hash" || k == "version_number" {
				continue
			}
			lost = append(lost, missingFrom(n[k], v, at+"/"+k)...)
		}
	case []any:
		n, _ := now.([]any)
		for i, v := range o {
			if i >= len(n) {
				lost = append(lost, fmt.Sprintf("%s/%d", at, i))
				continue
			}
			lost = append(lost, missingFrom(n[i], v, fmt.Sprintf("%s/%d", at, i))...)
		}
	default:
		if !reflect.DeepEqual(now, old) {
			lost = append(lost, fmt.Sprintf("%s: %v is now %v", at, old, now))
		}
	}
	return lost
}
