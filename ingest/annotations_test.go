package ingest

// ADR-008 §2/§4 unit coverage for parseAnnotations/applyAnnotations, against small,
// constructed inputs. generate/roundtrip_test.go covers the same path end-to-end; these
// pin each rule on its own so a regression in one is individually diagnosable.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	awsprovider "preflight/providers/aws"
)

func writeBundle(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const annotatedPreflightTF = `locals {
  preflight = {
    schema = "preflight-bundle/1"
    nodes = {
      "aws_db_instance.db" = {
        id     = "database-1"
        type   = "managed_database"
        label  = "Orders DB"
        design = { multi_az = "true" }
      }
    }
    edges = [
      { id = "e1", type = "reads/writes", from = "aws_lambda_function.fn", to = "aws_db_instance.db" },
    ]
  }
}
`

func TestParseAnnotations_SchemaGate(t *testing.T) {
	cases := []struct {
		name string
		tf   string
	}{
		{"no locals", `resource "aws_sqs_queue" "q" {}`},
		{"locals without preflight", "locals {\n  region = \"eu-west-1\"\n}\n"},
		{"unknown schema", "locals {\n  preflight = {\n    schema = \"preflight-bundle/2\"\n    nodes  = {}\n    edges  = []\n  }\n}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, err := parseAnnotations(writeBundle(t, map[string]string{"main.tf": c.tf}))
			if err != nil {
				t.Fatalf("parseAnnotations: %v", err)
			}
			if a != nil {
				t.Fatalf("parseAnnotations = %+v, want nil", a)
			}
		})
	}
}

func TestParseAnnotations_Decodes(t *testing.T) {
	dir := writeBundle(t, map[string]string{
		"main.tf":      `resource "aws_sqs_queue" "q" {}`,
		"preflight.tf": annotatedPreflightTF,
	})
	a, err := parseAnnotations(dir)
	if err != nil {
		t.Fatalf("parseAnnotations: %v", err)
	}
	if a == nil {
		t.Fatal("parseAnnotations = nil, want annotations")
	}
	n := a.Nodes["aws_db_instance.db"]
	if n.ID != "database-1" || n.Type != "managed_database" || n.Design["multi_az"] != "true" {
		t.Errorf("node = %+v", n)
	}
	if len(a.Edges) != 1 || a.Edges[0].From != "aws_lambda_function.fn" || a.Edges[0].Type != "reads/writes" {
		t.Errorf("edges = %+v", a.Edges)
	}
	if a.sourceFile != filepath.Join(dir, "preflight.tf") || a.sourceLine != 2 {
		t.Errorf("source = %s:%d, want preflight.tf:2", a.sourceFile, a.sourceLine)
	}
}

func TestParseAnnotations_NonLiteralIsAnError(t *testing.T) {
	dir := writeBundle(t, map[string]string{
		"preflight.tf": "locals {\n  preflight = { schema = var.schema }\n}\n",
	})
	if _, err := parseAnnotations(dir); err == nil {
		t.Fatal("parseAnnotations: want error for a non-literal local.preflight")
	}
}

// TestIngest_UnknownSchemaLeavesIRUnchanged is the gate end-to-end: a bundle whose
// local.preflight names another schema ingests exactly as if it had none.
func TestIngest_UnknownSchemaLeavesIRUnchanged(t *testing.T) {
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	main := `resource "aws_lb" "payments" {
  internal = false
}

resource "aws_db_instance" "payments" {
  engine   = "postgres"
  multi_az = true
}
`
	foreign := `locals {
  preflight = {
    schema = "someone-elses/1"
    nodes  = { "aws_db_instance.payments" = { id = "database-1", type = "managed_database", label = "", design = { deletion_protection = "true" } } }
    edges  = [{ id = "e1", type = "routes_to", from = "aws_lb.payments", to = "aws_db_instance.payments" }]
  }
}
`
	// Same directory both times: provenance sources carry the file path, so two temp
	// dirs would differ in hash for reasons unrelated to the gate.
	dir := writeBundle(t, map[string]string{"main.tf": main})
	plain, err := Ingest(dir, reg, 1)
	if err != nil || plain.IR == nil {
		t.Fatalf("Ingest(plain) = %+v, %v; want an IR", plain.Insufficient, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "preflight.tf"), []byte(foreign), 0o644); err != nil {
		t.Fatal(err)
	}
	gated, err := Ingest(dir, reg, 1)
	if err != nil || gated.IR == nil {
		t.Fatalf("Ingest(gated) = %+v, %v; want an IR", gated.Insufficient, err)
	}
	if plain.IR.VersionHash != gated.IR.VersionHash {
		t.Errorf("foreign local.preflight changed the IR: hash %s, want %s", gated.IR.VersionHash, plain.IR.VersionHash)
	}
	for _, n := range gated.IR.Nodes {
		if n.ID == "database-1" {
			t.Errorf("foreign annotation renamed a node: %+v", n)
		}
	}
}

func testAnnotations(nodes map[string]AnnotationNode, edges ...AnnotationEdge) *Annotations {
	return &Annotations{Schema: BundleSchema, Nodes: nodes, Edges: edges, sourceFile: "preflight.tf", sourceLine: 7}
}

func refEdge(id string, t core.EdgeType, from, to string) core.Edge {
	return core.Edge{ID: id, Type: t, From: from, To: to, Resolution: core.ResolutionKnown,
		Provenance: core.NewProvenance(core.KindStated, "main.tf:1:"+from)}
}

func TestApplyAnnotations_RenamesNodesAndEdgeEndpoints(t *testing.T) {
	nodes := []core.Node{
		{ID: "aws_lambda_function.fn", Type: core.NodeTypeCompute},
		{ID: "aws_db_instance.db", Type: core.NodeTypeManagedDatabase},
		{ID: "aws_sqs_queue.unannotated", Type: core.NodeTypeQueueStream},
	}
	edges := []core.Edge{
		refEdge("r1", core.EdgeType("depends_on"), "aws_lambda_function.fn", "aws_db_instance.db"),
		refEdge("r2", core.EdgeType("depends_on"), "aws_sqs_queue.unannotated", "aws_lambda_function.fn"),
	}
	a := testAnnotations(map[string]AnnotationNode{
		"aws_lambda_function.fn": {ID: "compute-3"},
		"aws_db_instance.db":     {ID: "database-1", Type: "cache"}, // type disagrees: ignored
	})

	nodes, edges = applyAnnotations(nodes, edges, a)

	wantIDs := []string{"compute-3", "database-1", "aws_sqs_queue.unannotated"}
	for i, want := range wantIDs {
		if nodes[i].ID != want {
			t.Errorf("nodes[%d].ID = %q, want %q", i, nodes[i].ID, want)
		}
	}
	if nodes[1].Type != core.NodeTypeManagedDatabase {
		t.Errorf("annotated type overrode the mapping: %q", nodes[1].Type)
	}
	if edges[0].From != "compute-3" || edges[0].To != "database-1" {
		t.Errorf("edge r1 = %s -> %s, want compute-3 -> database-1", edges[0].From, edges[0].To)
	}
	if edges[1].From != "aws_sqs_queue.unannotated" || edges[1].To != "compute-3" {
		t.Errorf("edge r2 = %s -> %s, want aws_sqs_queue.unannotated -> compute-3", edges[1].From, edges[1].To)
	}
}

func TestApplyAnnotations_MergesDesign(t *testing.T) {
	nodes := []core.Node{{
		ID: "aws_db_instance.db", Type: core.NodeTypeManagedDatabase,
		RawAttributes: map[string]any{"engine": "postgres"},
	}}
	a := testAnnotations(map[string]AnnotationNode{
		"aws_db_instance.db": {ID: "database-1", Design: map[string]string{
			"multi_az":            "true",
			"deletion_protection": "true", // no CapabilityModel slot: raw only
		}},
	})

	nodes, _ = applyAnnotations(nodes, nil, a)

	n := nodes[0]
	if n.Capability == nil || n.Capability.MultiAZImplementation == nil || *n.Capability.MultiAZImplementation != "true" {
		t.Errorf("capability multi_az not merged: %+v", n.Capability)
	}
	for k, want := range map[string]any{"engine": "postgres", "multi_az": "true", "deletion_protection": "true"} {
		if n.RawAttributes[k] != want {
			t.Errorf("raw[%s] = %v, want %v", k, n.RawAttributes[k], want)
		}
	}
}

// A hand-edited resource argument beats a stale annotation: ingest reads the real
// Terraform, so `multi_az = false` stays false in both raw and capability.
func TestApplyAnnotations_ResourceArgumentBeatsStaleDesign(t *testing.T) {
	falseVal := "false"
	nodes := []core.Node{{
		ID: "aws_db_instance.db", Type: core.NodeTypeManagedDatabase,
		Capability:    &core.CapabilityModel{MultiAZImplementation: &falseVal},
		RawAttributes: map[string]any{"multi_az": false},
	}}
	a := testAnnotations(map[string]AnnotationNode{
		"aws_db_instance.db": {ID: "database-1", Design: map[string]string{
			"multi_az":            "true",
			"deletion_protection": "true",
		}},
	})

	nodes, _ = applyAnnotations(nodes, nil, a)

	n := nodes[0]
	if n.RawAttributes["multi_az"] != false {
		t.Errorf("raw[multi_az] = %v, want the resource argument false", n.RawAttributes["multi_az"])
	}
	if got := n.Capability.MultiAZImplementation; got == nil || *got != "false" {
		t.Errorf("capability multi_az = %v, want the resource argument false", deref(got))
	}
	if n.RawAttributes["deletion_protection"] != "true" {
		t.Errorf("raw[deletion_protection] = %v, want the annotation value for an unset argument", n.RawAttributes["deletion_protection"])
	}
}

func TestApplyAnnotations_RetypesReferenceEdge(t *testing.T) {
	nodes := []core.Node{{ID: "aws_lambda_function.fn"}, {ID: "aws_db_instance.db"}}
	edges := []core.Edge{refEdge("r1", core.EdgeType("depends_on"), "aws_lambda_function.fn", "aws_db_instance.db")}
	a := testAnnotations(
		map[string]AnnotationNode{"aws_lambda_function.fn": {ID: "compute-3"}},
		AnnotationEdge{ID: "e1", Type: "reads/writes", From: "aws_lambda_function.fn", To: "aws_db_instance.db"},
	)

	_, edges = applyAnnotations(nodes, edges, a)

	if len(edges) != 1 {
		t.Fatalf("got %d edges, want the reference edge retyped in place: %+v", len(edges), edges)
	}
	e := edges[0]
	if e.ID != "e1" || e.Type != core.EdgeType("reads/writes") || e.From != "compute-3" || e.To != "aws_db_instance.db" {
		t.Errorf("edge = %+v", e)
	}
	want := core.NewProvenance(core.KindStated, "preflight.tf:7:aws_lambda_function.fn")
	if e.Provenance != want {
		t.Errorf("provenance = %+v, want %+v", e.Provenance, want)
	}
}

func TestApplyAnnotations_RetypesEachReferenceEdgeOnce(t *testing.T) {
	nodes := []core.Node{{ID: "aws_lambda_function.fn"}, {ID: "aws_db_instance.db"}}
	edges := []core.Edge{refEdge("r1", core.EdgeType("depends_on"), "aws_lambda_function.fn", "aws_db_instance.db")}
	a := testAnnotations(nil,
		AnnotationEdge{ID: "e1", Type: "reads/writes", From: "aws_lambda_function.fn", To: "aws_db_instance.db"},
		AnnotationEdge{ID: "e2", Type: "depends_on", From: "aws_lambda_function.fn", To: "aws_db_instance.db"},
	)

	_, edges = applyAnnotations(nodes, edges, a)

	if len(edges) != 2 {
		t.Fatalf("got %d edges, want e1 retyping the reference edge and e2 added beside it: %+v", len(edges), edges)
	}
	if edges[0].ID != "e1" || edges[0].Type != core.EdgeType("reads/writes") {
		t.Errorf("reference edge = %+v, want it claimed by e1 and not retyped again by e2", edges[0])
	}
	if edges[1].ID != "e2" || edges[1].Type != core.EdgeType("depends_on") {
		t.Errorf("added edge = %+v, want e2", edges[1])
	}
}

func TestApplyAnnotations_AddsAnnotationOnlyEdge(t *testing.T) {
	nodes := []core.Node{{ID: "aws_lambda_function.fn"}, {ID: "aws_sqs_queue.q"}}
	edges := []core.Edge{refEdge("r1", core.EdgeType("depends_on"), "aws_sqs_queue.q", "aws_lambda_function.fn")}
	a := testAnnotations(nil,
		AnnotationEdge{ID: "e1", Type: "reads/writes", From: "aws_lambda_function.fn", To: "aws_sqs_queue.q"},
		AnnotationEdge{ID: "stale", Type: "depends_on", From: "aws_lambda_function.fn", To: "aws_s3_bucket.gone"},
	)

	_, edges = applyAnnotations(nodes, edges, a)

	if len(edges) != 2 {
		t.Fatalf("got %d edges, want reference edge kept + one added (stale skipped): %+v", len(edges), edges)
	}
	if edges[0].ID != "r1" || edges[0].Type != core.EdgeType("depends_on") {
		t.Errorf("opposite-direction reference edge was changed: %+v", edges[0])
	}
	added := edges[1]
	if added.ID != "e1" || added.From != "aws_lambda_function.fn" || added.To != "aws_sqs_queue.q" ||
		added.Resolution != core.ResolutionKnown || added.Provenance.Kind != core.KindStated {
		t.Errorf("added edge = %+v", added)
	}
}

func deref(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

// Two connections between the same two nodes are two facts (a request, and an export of logs), with or without a
// reference that joins them.
func TestApplyAnnotations_KeepsEveryConnectionBetweenTheSameTwoNodes(t *testing.T) {
	for _, edges := range [][]core.Edge{nil, {refEdge("r1", core.EdgeType("depends_on"), "aws_lambda_function.fn", "aws_db_instance.db")}} {
		nodes := []core.Node{{ID: "aws_lambda_function.fn"}, {ID: "aws_db_instance.db"}}
		a := testAnnotations(nil,
			AnnotationEdge{ID: "e1", Type: "reads/writes", From: "aws_lambda_function.fn", To: "aws_db_instance.db", Purpose: core.PurposeRequest},
			AnnotationEdge{ID: "e2", Type: "reads/writes", From: "aws_lambda_function.fn", To: "aws_db_instance.db", Purpose: core.PurposeLogOrExport},
		)
		_, got := applyAnnotations(nodes, edges, a)
		got = dedupeIdenticalEdges(got)
		if len(got) != 2 || got[0].ID != "e1" || got[0].Purpose != core.PurposeRequest || got[1].ID != "e2" || got[1].Purpose != core.PurposeLogOrExport {
			t.Errorf("with %d reference edges: got %+v, want e1 (request) and e2 (log_or_export)", len(edges), got)
		}
	}
}

// An unknown purpose is an error that names it; a bundle written before settings and purposes existed still reads.
func TestParseAnnotations_SettingsAndPurpose(t *testing.T) {
	old, err := parseAnnotations(writeBundle(t, map[string]string{"preflight.tf": annotatedPreflightTF}))
	if err != nil || old == nil {
		t.Fatalf("a bundle without the new fields: %v, %v", old, err)
	}
	if old.Nodes["aws_db_instance.db"].Settings != nil || old.Edges[0].Purpose != "" {
		t.Errorf("a bundle that states neither got %+v", old)
	}
	with := func(purpose, setting string) (*Annotations, error) {
		tf := strings.Replace(annotatedPreflightTF, `to = "aws_db_instance.db" }`, `to = "aws_db_instance.db", purpose = "`+purpose+`" }`, 1)
		tf = strings.Replace(tf, `design = {`, `settings = [{ key = "`+setting+`", value = "mysql" }]
        design = {`, 1)
		return parseAnnotations(writeBundle(t, map[string]string{"preflight.tf": tf}))
	}
	a, err := with("event", "engine")
	if err != nil || a.Edges[0].Purpose != core.PurposeEvent || !slices.Equal(a.Nodes["aws_db_instance.db"].Settings, []AnnotationSetting{{Key: "engine", Value: "mysql"}}) {
		t.Errorf("with(event) = %+v, %v", a, err)
	}
	if _, err := with("event", " "); err == nil || !strings.Contains(err.Error(), "aws_db_instance.db") {
		t.Errorf("a setting with no name: err = %v, want one naming the resource", err)
	}
	if _, err := with("logs", "engine"); err == nil || !strings.Contains(err.Error(), "logs") || !strings.Contains(err.Error(), "e1") {
		t.Errorf("with(logs): err = %v, want one naming the connection and the purpose", err)
	}
}
