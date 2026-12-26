package server_test

import (
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/server"
)

// threeServices is a load balancer, a server and a database, the way they are when nobody drew a network yet.
func threeServices() core.CanvasDocument {
	node := func(id, service, label string, t core.NodeType, settings map[string]string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: t, Label: label, ServiceID: service, Capability: map[string]string{}, ServiceSettings: settings}
	}
	return core.CanvasDocument{
		Nodes: []core.CanvasNode{node("lb", "aws_lb", "Front door", core.NodeTypeLoadBalancer, nil), node("web", "aws_instance", "Shop server", core.NodeTypeCompute, nil),
			node("db", "aws_db_instance", "Orders", core.NodeTypeManagedDatabase, map[string]string{"engine": "postgres"})},
		Edges: []core.CanvasEdge{{ID: "lb-web", Type: core.EdgeTypeRoutesTo, From: "lb", To: "web"}, {ID: "web-db", Type: core.EdgeTypeRoutesTo, From: "web", To: "db"}},
	}
}

func connectionOf(t *testing.T, r server.DesignTestResponse, edge string) core.CheckedConnection {
	t.Helper()
	i := slices.IndexFunc(r.Connections, func(c core.CheckedConnection) bool { return c.EdgeID == edge })
	if i < 0 {
		t.Fatalf("no answer for %s", edge)
	}
	return r.Connections[i]
}

// What is missing is said about the parts, in the names on the drawing.
func TestDesignTest_ServicesWithoutANetwork(t *testing.T) {
	got := tested(t, memoryStore(t), threeServices(), workloadWith())
	for edge, want := range map[string]core.ConnectionGap{
		"lb-web": {Kind: core.GapPlace, About: []string{"lb", "web"}, Reason: "Front door and Shop server are in no subnet"},
		"web-db": {Kind: core.GapPlace, About: []string{"web", "db"}, Reason: "Shop server and Orders are in no subnet"},
	} {
		c := connectionOf(t, got, edge)
		if c.Gap == nil || c.Gap.Kind != want.Kind || !slices.Equal(c.Gap.About, want.About) || !strings.HasPrefix(c.Gap.Reason, want.Reason) {
			t.Errorf("%s: %+v, want %+v", edge, c.Gap, want)
		}
	}
}

// In a network, the port of the server is all that is missing, and the one of AWS's own example is offered.
func TestDesignTest_OffersThePortOfTheProvidersExample(t *testing.T) {
	doc := threeServices()
	part := func(id, service string, more core.CanvasNode) {
		more.ID, more.ServiceID, more.Type, more.Label, more.Capability = id, service, core.NodeTypeNetworkBoundary, id, map[string]string{}
		doc.Nodes = append(doc.Nodes, more)
	}
	join := func(t core.EdgeType, from, to string) {
		doc.Edges = append(doc.Edges, core.CanvasEdge{ID: from + ":" + to, Type: t, From: from, To: to})
	}
	part("vpc", "aws_vpc", core.CanvasNode{CIDRBlock: "10.0.0.0/16"})
	part("group", "aws_security_group", core.CanvasNode{SecurityGroupRules: []core.CanvasSecurityGroupRule{
		{Direction: "ingress", Protocol: "tcp", FromPort: 1, ToPort: 6000, CIDRBlocks: []string{"10.0.0.0/16"}}, {Direction: "egress", Protocol: "-1", CIDRBlocks: []string{"0.0.0.0/0"}}}})
	for i, s := range []string{"a", "b"} {
		part(s, "aws_subnet", core.CanvasNode{CIDRBlock: []string{"10.0.1.0/24", "10.0.2.0/24"}[i], AvailabilityZone: "eu-west-1" + s})
		join(core.EdgeTypeContainedIn, s, "vpc")
	}
	for _, id := range []string{"lb", "web", "db"} {
		join(core.EdgeTypeContainedIn, id, "a")
		join(core.EdgeTypeDependsOn, id, "group")
	}
	join(core.EdgeTypeContainedIn, "lb", "b")
	join(core.EdgeTypeContainedIn, "db", "b")
	c := connectionOf(t, tested(t, memoryStore(t), doc, workloadWith()), "lb-web")
	if c.Gap == nil || c.Gap.Kind != core.GapPort || c.Port == nil || len(c.Port.Suggestions) != 1 {
		t.Fatalf("want one port offered: %s %+v %+v", c.Reason, c.Gap, c.Port)
	}
	if p := c.Port.Suggestions[0]; p.Number != 80 || p.Provenance.Kind != core.KindAssumed || len(p.Evidence) != 1 || !strings.Contains(p.Evidence[0].Quote, "HTTP on port 80") {
		t.Errorf("offers %+v", p)
	}
}

// With nothing broken the connections go on exactly where the test of the design says that they work. A component that is
// lost stops its own.
func TestSimulate_EveryConnectionOfEveryTemplate(t *testing.T) {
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
		drawn := tested(t, store, tpl.Canvas, &tpl.Workload)
		after := func(faults ...core.Fault) []core.ConnectionUnderFault {
			r, err := server.Simulate(store, server.SimulateRequest{SessionID: "s", VersionNumber: drawn.VersionNumber, Faults: faults})
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Connections) != len(drawn.Connections) {
				t.Fatalf("%s: %d connections, want %d", id, len(r.Connections), len(drawn.Connections))
			}
			return r.Connections
		}
		for i, r := range after() {
			if c := drawn.Connections[i]; r.EdgeID != c.EdgeID || (r.Status == core.BaselineFlowsBeforeAndAfter) != (c.Status == core.HopWorks) {
				t.Errorf("%s: %s is %s with nothing broken, and the test says %s (%s)", id, r.EdgeID, r.Status, c.Status, r.Reason)
			}
		}
		for i, c := range drawn.Connections {
			if c.Status != core.HopWorks {
				continue
			}
			if r := after(core.Fault{Type: "node_loss", Target: c.To})[i]; r.Status != core.BaselineBrokenByFault {
				t.Errorf("%s: %s with %s lost is %s: %s", id, c.EdgeID, c.To, r.Status, r.Reason)
			}
		}
	}
}
