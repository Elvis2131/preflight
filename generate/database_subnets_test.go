package generate_test

import (
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/generate"
	awsprovider "preflight/providers/aws"
)

// A database that lies in subnets on the drawing is in them in the exported code too. AWS takes the subnets of a database
// through a DB subnet group, so the code gets one when the design has none.
func TestGenerate_ADatabaseInSubnetsGetsASubnetGroup(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	subnet := func(id, cidr, zone string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: core.NodeTypeNetworkBoundary, Label: id, ServiceID: "aws_subnet", CIDRBlock: cidr, AvailabilityZone: zone}
	}
	in := func(id, from, to string) core.CanvasEdge {
		return core.CanvasEdge{ID: id, Type: core.EdgeTypeContainedIn, From: from, To: to}
	}
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			{ID: "vpc", Type: core.NodeTypeNetworkBoundary, Label: "vpc", ServiceID: "aws_vpc", CIDRBlock: "10.0.0.0/16"},
			subnet("data-a", "10.0.1.0/24", "eu-west-1a"), subnet("data-b", "10.0.2.0/24", "eu-west-1b"),
			{ID: "orders", Type: core.NodeTypeManagedDatabase, Label: "Orders", ServiceID: "aws_db_instance"},
			{ID: "front", Type: core.NodeTypeLoadBalancer, Label: "Front", ServiceID: "aws_lb"},
			// A group that has the name already, for another database.
			{ID: "group", Type: core.NodeTypeNetworkBoundary, Label: "Orders", ServiceID: "aws_db_subnet_group"},
			{ID: "other", Type: core.NodeTypeManagedDatabase, Label: "Other", ServiceID: "aws_db_instance"},
		},
		Edges: []core.CanvasEdge{
			in("e1", "data-a", "vpc"), in("e2", "data-b", "vpc"), in("e3", "orders", "data-a"), in("e4", "orders", "data-b"), in("e5", "front", "data-a"),
			in("e6", "group", "data-a"), in("e7", "group", "data-b"), in("e8", "other", "group"),
			{ID: "e9", Type: core.EdgeTypeRoutesTo, From: "front", To: "orders"},
		},
	}
	b, err := generate.Generate(doc, registry)
	if err != nil {
		t.Fatal(err)
	}
	main := string(b.Files["main.tf"])
	if n := strings.Count(main, `resource "aws_db_subnet_group"`); n != 2 {
		t.Errorf("%d subnet groups in the code, want the one of the design and one for the database without:\n%s", n, main)
	}

	ir := reingest(t, doc, registry, nil)
	var partsAround func(id string) []string
	partsAround = func(id string) []string {
		var out []string
		for _, e := range ir.Edges {
			if e.Type == core.EdgeTypeContainedIn && e.From == id {
				out = append(out, e.To)
				out = append(out, partsAround(e.To)...)
			}
		}
		return out
	}
	for _, db := range []string{"orders", "other"} {
		if at := partsAround(db); !slices.Contains(at, "data-a") || !slices.Contains(at, "data-b") {
			t.Errorf("%s is in %v in the exported code, want both subnets", db, at)
		}
	}
}
