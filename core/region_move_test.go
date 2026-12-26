package core_test

import (
	"reflect"
	"testing"

	"preflight/core"
)

var moveFacts = core.NetworkFacts{Regions: []core.Region{
	{ID: "eu-west-1", Name: "Europe (Ireland)", Zones: []string{"eu-west-1a", "eu-west-1b", "eu-west-1c"}},
	{ID: "ca-central-1", Name: "Canada (Central)", Zones: []string{"ca-central-1a", "ca-central-1b", "ca-central-1d"}},
}}

func subnet(id, label, zone string) core.CanvasNode {
	return core.CanvasNode{ID: id, Type: core.NodeTypeNetworkBoundary, Label: label, ServiceID: "aws_subnet", AvailabilityZone: zone, CIDRBlock: "10.0.0.0/24"}
}

// Changing the region of a project says what stands in the old one, and what to do about it is one change that a person
// makes or does not make. The letters of the zones stay; a letter the new region does not have is left where it is.
func TestMoveRegion(t *testing.T) {
	doc := core.CanvasDocument{Nodes: []core.CanvasNode{
		subnet("s-1", "Public A", "eu-west-1a"),
		subnet("s-2", "Public C", "eu-west-1c"),
		subnet("s-3", "Elsewhere", "eu-west-2a"), // another region that begins alike
		subnet("s-4", "Not said yet", ""),
		{ID: "db", Type: core.NodeTypeManagedDatabase, Label: "Orders", Sizing: map[string]string{"region": "eu-west-1", "instance_class": "db.t3.micro"}},
		{ID: "copy", Type: core.NodeTypeManagedDatabase, Label: "Copy", Sizing: map[string]string{"region": "eu-west-10"}},
		{ID: "ep", Type: core.NodeTypeNetworkBoundary, ServiceSettings: map[string]string{"service_name": "com.amazonaws.eu-west-1.s3", "vpc_endpoint_type": "Gateway"}},
	}}
	before := core.CanvasChange{}.ApplyTo(doc)

	got := core.MoveRegion(moveFacts, doc, "eu-west-1", "ca-central-1")
	if want := "2 subnets are in zones of eu-west-1, and 2 other parts name it."; got.Says != want {
		t.Errorf("says %q, want %q", got.Says, want)
	}
	if want := []string{"Public C stays in eu-west-1c, because Canada (Central) has no zone with this letter to choose from."}; !reflect.DeepEqual(got.Stays, want) {
		t.Errorf("stays %q, want %q", got.Stays, want)
	}
	if len(got.Change.AddNodes)+len(got.Change.AddEdges)+len(got.Change.RemoveEdges) != 0 {
		t.Errorf("the change adds or removes something: %+v", got.Change)
	}
	after := got.Change.ApplyTo(doc)
	want := core.CanvasChange{}.ApplyTo(doc)
	want.Nodes[0].AvailabilityZone = "ca-central-1a"
	want.Nodes[4].Sizing = map[string]string{"region": "ca-central-1", "instance_class": "db.t3.micro"}
	want.Nodes[6].ServiceSettings = map[string]string{"service_name": "com.amazonaws.ca-central-1.s3", "vpc_endpoint_type": "Gateway"}
	if !reflect.DeepEqual(after, want) {
		t.Errorf("after the change:\n%+v\nwant\n%+v", after.Nodes, want.Nodes)
	}
	if !reflect.DeepEqual(doc.Nodes[4].Sizing, before.Nodes[4].Sizing) || doc.Nodes[4].Sizing["region"] != "eu-west-1" {
		t.Error("the design that was given has changed")
	}
}

func TestMoveRegion_Words(t *testing.T) {
	one := core.CanvasDocument{Nodes: []core.CanvasNode{subnet("s-1", "A", "eu-west-1a")}}
	part := core.CanvasDocument{Nodes: []core.CanvasNode{{ID: "db", Label: "Orders", Sizing: map[string]string{"region": "eu-west-1"}}}}
	for _, c := range []struct {
		what     string
		doc      core.CanvasDocument
		to, says string
		replaced int
	}{
		{"one subnet", one, "ca-central-1", "1 subnet is in a zone of eu-west-1.", 1},
		{"one part", part, "ca-central-1", "1 part names eu-west-1.", 1},
		// Nobody can say which zones a region has that is not in the list, so the letters are taken as they are.
		{"a region that is typed", one, "eu-nowhere-9", "1 subnet is in a zone of eu-west-1.", 1},
		{"nothing there", core.CanvasDocument{}, "ca-central-1", "", 0},
		{"the same region", one, "eu-west-1", "", 0},
	} {
		got := core.MoveRegion(moveFacts, c.doc, "eu-west-1", c.to)
		if got.Says != c.says || len(got.Change.ReplaceNodes) != c.replaced || len(got.Stays) != 0 {
			t.Errorf("%s: %+v", c.what, got)
		}
	}
}
