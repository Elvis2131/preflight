package ingest_test

// The same standby choice gives the same replication facts, and so the same data-loss answer, whether the
// database was drawn on the canvas or read from Terraform.

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers"
	azureprovider "preflight/providers/azure"
	"preflight/tests/openservices"
)

func mergedRegistry(t *testing.T) providers.Registry {
	t.Helper()
	azure, err := azureprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	return providers.Merge(loadRegistry(t), azure)
}

type standbyCase struct {
	resource string
	nodeType core.NodeType
	attr     string
}

// fromTerraform and fromCanvas ingest one entry point plus one stateful component; value "" leaves the
// standby setting out.
func (c standbyCase) fromTerraform(t *testing.T, value string) core.Node {
	t.Helper()
	body := ""
	if value != "" {
		body = "  " + c.attr + " = " + value + "\n"
	}
	dir := t.TempDir()
	tf := "resource \"aws_lb\" \"web\" {}\nresource \"" + c.resource + "\" \"data\" {\n" + body + "}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(tf), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := ingest.Ingest(dir, mergedRegistry(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	return nodeNamed(t, r, c.resource+".data")
}

func (c standbyCase) fromCanvas(t *testing.T, capability map[string]string) core.Node {
	t.Helper()
	r, err := ingest.IngestCanvas(core.CanvasDocument{Nodes: []core.CanvasNode{
		{ID: "aws_lb.web", Type: core.NodeTypeLoadBalancer, Label: "LB", ServiceID: "aws_lb"},
		{ID: c.resource + ".data", Type: c.nodeType, Label: "Data", ServiceID: c.resource, Capability: capability},
	}}, mergedRegistry(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	return nodeNamed(t, r, c.resource+".data")
}

func nodeNamed(t *testing.T, r ingest.Result, id string) core.Node {
	t.Helper()
	if r.Insufficient != nil {
		t.Fatalf("insufficient: %+v", r.Insufficient)
	}
	for _, n := range r.IR.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no node %s", id)
	return core.Node{}
}

func rpoAnswer(t *testing.T, n core.Node) (core.AssessmentState, any, string) {
	t.Helper()
	w := core.Workload{Requirements: []core.Requirement{{ID: "rpo_seconds", Value: 0, Priority: core.PriorityHard}}}
	for _, f := range openservices.BuildFindings(&core.IR{Nodes: []core.Node{n}}, w) {
		if strings.Contains(f.ID, "rpo-feasibility") {
			return f.Outcome.State, f.Outcome.Value, f.Outcome.Reason
		}
	}
	return "", nil, ""
}

func TestStandbyChoice_SameAnswerFromCanvasAndTerraform(t *testing.T) {
	for _, c := range []standbyCase{
		{"aws_db_instance", core.NodeTypeManagedDatabase, "multi_az"},
		{"azurerm_mssql_database", core.NodeTypeManagedDatabase, "zone_redundant"},
		{"aws_elasticache_replication_group", core.NodeTypeCache, "automatic_failover_enabled"},
	} {
		for _, value := range []string{"true", "false", ""} {
			capability := map[string]string{}
			if value != "" {
				capability[c.attr] = value
			}
			tf, canvas := c.fromTerraform(t, value), c.fromCanvas(t, capability)
			tfMode, tfMech := core.DeriveNodeReplicationAndFailover(tf)
			cvMode, cvMech := core.DeriveNodeReplicationAndFailover(canvas)
			if !reflect.DeepEqual(tfMode, cvMode) || !reflect.DeepEqual(tfMech, cvMech) {
				t.Errorf("%s %s=%q: canvas gives %v/%v, Terraform %v/%v", c.resource, c.attr, value, deref(cvMode), deref(cvMech), deref(tfMode), deref(tfMech))
			}
			if (value == "") != (cvMode == nil) {
				t.Errorf("%s %s=%q: replication mode = %v, want it known exactly when the choice was made", c.resource, c.attr, value, deref(cvMode))
			}
			ts, tv, tr := rpoAnswer(t, tf)
			cs, cv, cr := rpoAnswer(t, canvas)
			if ts != cs || tv != cv || tr != cr {
				t.Errorf("%s %s=%q: canvas answers %v %v %q, Terraform %v %v %q", c.resource, c.attr, value, cs, cv, cr, ts, tv, tr)
			}
		}
	}
	// A real verdict, not two matching unknowns.
	if _, v, _ := rpoAnswer(t, (standbyCase{"aws_db_instance", core.NodeTypeManagedDatabase, "multi_az"}).fromCanvas(t, map[string]string{"multi_az": "true"})); v != "satisfied" {
		t.Errorf("a Multi-AZ database drawn on the canvas: %v, want satisfied for zero data loss", v)
	}
}

func deref(s *string) string {
	if s == nil {
		return "unknown"
	}
	return *s
}

func TestStandbyChoice_CanvasNeverGuesses(t *testing.T) {
	rds := standbyCase{"aws_db_instance", core.NodeTypeManagedDatabase, "multi_az"}
	for _, value := range []string{"", "yes", "TRUE", "1"} {
		if m, _ := core.DeriveNodeReplicationAndFailover(rds.fromCanvas(t, map[string]string{"multi_az": value})); m != nil {
			t.Errorf("multi_az=%q: replication mode = %s, want unknown", value, *m)
		}
	}
	// The setting of another service means nothing here.
	if m, _ := core.DeriveNodeReplicationAndFailover(rds.fromCanvas(t, map[string]string{"zone_redundant": "true"})); m != nil {
		t.Errorf("zone_redundant on RDS: replication mode = %s, want unknown", *m)
	}
	// With no service chosen, or one of another kind, there is no documented mechanism to apply.
	for _, n := range []core.CanvasNode{
		{ID: "db", Type: core.NodeTypeManagedDatabase, Capability: map[string]string{"multi_az": "true"}},
		{ID: "db", Type: core.NodeTypeManagedDatabase, ServiceID: "aws_lb", Capability: map[string]string{"multi_az": "true"}},
	} {
		r, err := ingest.IngestCanvas(core.CanvasDocument{Nodes: []core.CanvasNode{{ID: "lb", Type: core.NodeTypeLoadBalancer}, n}}, mergedRegistry(t), 1)
		if err != nil {
			t.Fatal(err)
		}
		if m, _ := core.DeriveNodeReplicationAndFailover(nodeNamed(t, r, "db")); m != nil {
			t.Errorf("service %q: replication mode = %s, want unknown", n.ServiceID, *m)
		}
	}
	// Two spellings of one setting that disagree cannot both be right.
	azure := standbyCase{"azurerm_mssql_database", core.NodeTypeManagedDatabase, "zone_redundant"}
	if m, _ := core.DeriveNodeReplicationAndFailover(azure.fromCanvas(t, map[string]string{"zone_redundant": "true", "zone_redundant_configured": "false"})); m != nil {
		t.Errorf("contradicting values: replication mode = %s, want unknown", *m)
	}
	if m, _ := core.DeriveNodeReplicationAndFailover(azure.fromCanvas(t, map[string]string{"zone_redundant_configured": "true"})); m == nil || *m != "sync" {
		t.Errorf("canonical field name: replication mode = %v, want sync", deref(m))
	}
	// A replication mode stated directly is the user's own answer.
	if m, _ := core.DeriveNodeReplicationAndFailover(rds.fromCanvas(t, map[string]string{"multi_az": "true", "replication_mode": "async"})); m == nil || *m != "async" {
		t.Errorf("stated replication mode = %v, want async kept", deref(m))
	}
	// A field left blank is not an answer.
	if m, _ := core.DeriveNodeReplicationAndFailover(rds.fromCanvas(t, map[string]string{"multi_az": "true", "replication_mode": ""})); m == nil || *m != "sync" {
		t.Errorf("blank replication mode = %v, want it worked out from multi_az", deref(m))
	}
}
