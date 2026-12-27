package generate_test

import (
	"cmp"
	"encoding/json"
	"strings"
	"testing"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
	"preflight/providers/catalogue"
)

// answers is everything the engine says about a design, one text for each question.
func answers(t *testing.T, ir *core.IR, doc core.CanvasDocument, cat core.ServiceCatalogue) map[string]string {
	t.Helper()
	wl := core.Workload{SchemaVersion: "1.0.0", Name: "Test", Criticality: "tier1", Regions: []string{"us-east-1"}}
	prov := core.NewProvenance(core.KindDerived, "test")
	out := map[string]string{}
	add := func(question string, answer any) {
		b, err := json.MarshalIndent(answer, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		out[question] = string(b)
	}
	add("findings", append(core.BuildFindings(ir, cat, wl), core.ReviewConnections(ir, cat, wl, nil).Findings()...))
	add("design check", core.CheckDesign(ir, cat, wl))
	zones := map[string]bool{}
	for _, n := range doc.Nodes {
		add("without "+n.Label, core.Simulate(ir, cat, wl, []core.Fault{{Type: "node_loss", Target: n.ID}}, prov))
		if z := cmp.Or(n.AvailabilityZone, n.Capability["availability_zone"]); z != "" && !zones[z] {
			zones[z] = true
			add("without zone "+z, core.Simulate(ir, cat, wl, []core.Fault{{Type: "zone_loss", Target: z}}, prov))
		}
	}
	return out
}

// firstDifference is the first line in which two texts differ, with a few lines before it.
func firstDifference(a, b string) string {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range x {
		if i >= len(y) || x[i] != y[i] {
			other := "(nothing)"
			if i < len(y) {
				other = y[i]
			}
			return strings.Join(x[max(0, i-6):i], "\n") + "\n drawn: " + x[i] + "\n  code: " + other
		}
	}
	return "the code says more"
}

// sameAnswers checks that Preflight says the same of a drawing and of the code made from it.
func sameAnswers(t *testing.T, doc core.CanvasDocument, registry providers.Registry) {
	t.Helper()
	cat, err := catalogue.Load()
	if err != nil {
		t.Fatal(err)
	}
	drawn, err := ingest.IngestCanvas(doc, registry, 1)
	if err != nil || drawn.IR == nil {
		t.Fatalf("IngestCanvas = %+v, %v", drawn.Insufficient, err)
	}
	code := reingested(t, doc, registry, nil)
	want, got := answers(t, drawn.IR, doc, cat), answers(t, code.IR, doc, cat)
	// Preflight wrote every resource of this code, so none of them is one it does not know.
	if unknown := code.NotChecked(); len(unknown) > 0 {
		t.Errorf("Preflight does not check what it wrote itself: %+v", unknown)
	}
	for _, r := range code.NotPriced() {
		if r.Kind != "aws_rds_cluster_instance" && r.Kind != "aws_eks_node_group" { // these cost money, and Preflight says that it has no price for them
			t.Errorf("Preflight has no price for what it wrote itself: %+v", r)
		}
	}
	for question := range want {
		if want[question] != got[question] {
			t.Errorf("%s: the drawing and its code give two answers:\n%s", question, firstDifference(want[question], got[question]))
		}
	}
}

// What Preflight worked out from the drawing is not a statement of the person who drew it, so writing it into the code must
// not change any answer (ADR-008). This is the web design with functions and an RDS database in it;
// TestGenerate_WebTiersReadsBackTheSame has it as drawn.
func TestGenerate_TheCodeGivesTheSameAnswersAsTheDrawing(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	doc := webTiers(t)
	for i := range doc.Nodes {
		switch n := &doc.Nodes[i]; n.ServiceID {
		case "aws_instance":
			n.ServiceID, n.ServiceSettings = "aws_lambda_function", map[string]string{"vpc_attached": "true"}
		case "aws_rds_cluster":
			n.ServiceID, n.ServiceSettings = "aws_db_instance", map[string]string{"engine": "postgres"}
		}
	}
	sameAnswers(t, doc, registry)
}

// A role someone changed in the code is what they say it is.
func TestGenerate_ARoleChangedInTheCodeIsRead(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{part("lb", "aws_lb", "Front"), part("fn", "aws_lambda_function", "Orders"), part("role", "aws_iam_role", "Role"),
			{ID: "table", Type: core.NodeTypeManagedDatabase, Label: "Table", ServiceID: "aws_dynamodb_table", Capability: map[string]string{}}},
		Edges: []core.CanvasEdge{{ID: "a", From: "fn", To: "role", Type: core.EdgeTypeAuthenticatesVia}, {ID: "b", From: "fn", To: "table", Type: core.EdgeTypeReadsWrites}},
	}
	policy := func(edit func(string) string) *core.PolicyDocument {
		for _, n := range reingest(t, doc, registry, edit).Nodes {
			if n.ID == "role" {
				return n.IAMTrustPolicy
			}
		}
		t.Fatal("the role is not read back")
		return nil
	}
	if got := policy(nil); got != nil {
		t.Errorf("the policy Preflight wrote is read as one the design states: %+v", got)
	}
	open := policy(func(main string) string { return strings.Replace(main, `"lambda.amazonaws.com"`, `"*"`, 1) })
	if open == nil {
		t.Error("the policy written by hand is not read")
	}
}

// A policy the design states is the same policy in its code, so the role gets the same answer.
func TestGenerate_AStatedTrustPolicyIsReadOffTheDrawingToo(t *testing.T) {
	doc := webTiers(t)
	for _, principal := range []string{`{"Service":"ec2.amazonaws.com"}`, `"*"`} {
		for i := range doc.Nodes {
			if doc.Nodes[i].ServiceID == "aws_iam_role" {
				doc.Nodes[i].Capability = map[string]string{"assume_role_policy": `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":` + principal + `,"Action":"sts:AssumeRole"}]}`}
			}
		}
		sameAnswers(t, doc, awsRegistry(t))
	}
}
