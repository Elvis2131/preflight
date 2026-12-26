package generate_test

import (
	"encoding/json"
	"strings"
	"testing"

	"preflight/core"
	"preflight/generate"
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
		if z := n.Capability["availability_zone"]; z != "" && !zones[z] {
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
	want, got := answers(t, drawn.IR, doc, cat), answers(t, reingest(t, doc, registry, nil), doc, cat)
	for question := range want {
		if want[question] != got[question] {
			t.Errorf("%s: the drawing and its code give two answers:\n%s", question, firstDifference(want[question], got[question]))
		}
	}
}

// What Preflight worked out from the drawing is not a statement of the person who drew it, so writing it into the code must
// not change any answer (ADR-008).
func TestGenerate_TheCodeGivesTheSameAnswersAsTheDrawing(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("as drawn", func(t *testing.T) {
		doc := drawnByHand(t)
		b, err := generate.Generate(doc, registry)
		if err != nil {
			t.Fatal(err)
		}
		if len(b.Unsupported) > 0 {
			t.Skipf("Preflight cannot write all of it yet: %+v", b.Unsupported)
		}
		sameAnswers(t, doc, registry)
	})
	t.Run("with services of the first set", func(t *testing.T) {
		doc := drawnByHand(t)
		for i := range doc.Nodes {
			switch n := &doc.Nodes[i]; n.ServiceID {
			case "aws_instance":
				n.ServiceID, n.ServiceSettings = "aws_lambda_function", map[string]string{"vpc_attached": "true"}
			case "aws_rds_cluster":
				n.ServiceID, n.ServiceSettings = "aws_db_instance", map[string]string{"engine": "postgres"}
			}
		}
		sameAnswers(t, doc, registry)
	})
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
