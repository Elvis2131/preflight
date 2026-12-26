package generate_test

import (
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/generate"
)

// descriptions are the variables of a bundle, by name.
func descriptions(b generate.Bundle) map[string]string {
	out := map[string]string{}
	for _, block := range strings.Split(string(b.Files["variables.tf"]), "variable \"")[1:] {
		name, rest, _ := strings.Cut(block, `"`)
		_, text, _ := strings.Cut(rest, `description = "`)
		out[name], _, _ = strings.Cut(text, "\"\n")
	}
	return out
}

// Whoever fills in a value reads which part it is for, by the name it has on the drawing, and what to put there.
func TestGenerate_EveryOpenValueSaysWhatToPutThere(t *testing.T) {
	fn := part("fn", "aws_lambda_function", "Take\n orders")
	twin := part("twin", "aws_lambda_function", "Take orders")
	queue := core.CanvasNode{ID: "q", Type: core.NodeTypeQueueStream, Label: `The "big" queue`, ServiceID: "aws_sqs_queue", Capability: map[string]string{}}
	// Two regions leave out what is in either, so the route leads to a gateway that is not in the code.
	table, gateway, elsewhere := part("rt", "aws_route_table", "Way out"), part("nat", "aws_nat_gateway", "NAT"), part("lb", "aws_lb", "Front")
	gateway.Sizing, elsewhere.Sizing = map[string]string{"region": "eu-west-1"}, map[string]string{"region": "us-east-1"}
	table.Routes = []core.CanvasRoute{{DestinationCIDR: "0.0.0.0/0", Target: "nat"}}
	got := descriptions(bundleFor(t, core.CanvasDocument{Nodes: []core.CanvasNode{fn, twin, queue, table, gateway, elsewhere}}))
	for name, want := range map[string]string{
		"aws_lambda_function_fn_filename":           "Take orders (aws_lambda_function.fn): where the .zip file with its code is, as a path from this folder, such as build/orders.zip.",
		"aws_lambda_function_twin_runtime":          "Take orders (aws_lambda_function.twin): the language its code runs on, by the name AWS has for it, such as python3.14 or nodejs24.x.",
		"aws_sqs_queue_q_name":                      `The \"big\" queue: the name it gets in AWS, such as orders.`,
		"aws_route_table_rt_route_0_nat_gateway_id": "Way out: the ID of the NAT gateway that one of its routes leads to, such as nat-0123456789abcdef0.",
		"region": "The AWS region to deploy to, such as us-east-1.",
	} {
		if got[name] != want {
			t.Errorf("%s:\n got %s\nwant %s", name, got[name], want)
		}
	}
}

// Two roles are two answers: neither is written, and the export names both.
func TestGenerate_AFunctionWithTwoRoles(t *testing.T) {
	b := bundleFor(t, core.CanvasDocument{
		Nodes: []core.CanvasNode{part("fn", "aws_lambda_function", "Orders"), part("a", "aws_iam_role", "Read"), part("b", "aws_iam_role", "Write")},
		Edges: []core.CanvasEdge{{ID: "1", From: "fn", To: "a", Type: core.EdgeTypeAuthenticatesVia}, {ID: "2", From: "fn", To: "b", Type: core.EdgeTypeAuthenticatesVia}},
	})
	if got := block(t, b, "aws_lambda_function.fn"); !strings.Contains(got, "role = var.aws_lambda_function_fn_role") {
		t.Errorf("one of two roles was picked: %s", got)
	}
	if !slices.ContainsFunc(b.Incomplete, func(u generate.Unsupported) bool {
		return u.NodeID == "fn" && u.Reason == "one role. The drawing gives it Read and Write, and a function runs with only one"
	}) {
		t.Errorf("the two roles are not named: %+v", b.Incomplete)
	}
}
