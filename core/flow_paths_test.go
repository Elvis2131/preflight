package core_test

// Finding the path(s) between a start and an end the user picks, with no declared journey. The graph
// walked is the request-flow graph: routes_to and reads/writes edges between services. Network plumbing
// (subnets, security groups, route tables), identity and containment are never a hop.

import (
	"reflect"
	"strings"
	"testing"

	"preflight/core"
)

func flowGraphIR() *core.IR {
	prov := syntheticProv()
	dns := rt("dns", core.NodeTypeDNS)
	dns.RawAttributes = map[string]any{"network_role": "name_resolution"}
	nodes := []core.Node{
		dns,
		rt("lb", core.NodeTypeLoadBalancer),
		rt("app", core.NodeTypeCompute),
		rt("app2", core.NodeTypeCompute),
		rt("db", core.NodeTypeManagedDatabase),
		rt("cache", core.NodeTypeCache),
		rt("iam", core.NodeTypeIdentity),
		rt("subnet", core.NodeTypeNetworkBoundary),
		rt("orphan", core.NodeTypeCompute),
	}
	e := func(id string, t core.EdgeType, from, to string) core.Edge {
		return core.Edge{ID: id, Type: t, From: from, To: to, Resolution: core.ResolutionKnown, Provenance: prov}
	}
	edges := []core.Edge{
		e("1", core.EdgeTypeRoutesTo, "dns", "lb"),
		e("2", core.EdgeTypeRoutesTo, "lb", "app"),
		e("3", core.EdgeTypeRoutesTo, "lb", "app2"),
		e("4", core.EdgeTypeReadsWrites, "app", "db"),
		e("5", core.EdgeTypeReadsWrites, "app2", "db"),
		e("6", core.EdgeTypeReadsWrites, "app", "cache"),
		e("7", core.EdgeTypeAuthenticatesVia, "app", "iam"),
		e("8", core.EdgeTypeContainedIn, "app", "subnet"),
		e("9", core.EdgeTypeDependsOn, "db", "subnet"),
	}
	return &core.IR{SchemaVersion: "1.2.0", VersionNumber: 1, VersionHash: "h", Nodes: nodes, Edges: edges}
}

func TestFindFlowPaths_ShortestFirstAndAlternativesListed(t *testing.T) {
	got := core.FindFlowPaths(flowGraphIR(), core.JourneyInternetSentinel, "db")
	want := [][]string{
		{"internet", "dns", "lb", "app", "db"},
		{"internet", "dns", "lb", "app2", "db"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestFindFlowPaths_BetweenTwoServices(t *testing.T) {
	if got := core.FindFlowPaths(flowGraphIR(), "app", "db"); !reflect.DeepEqual(got, [][]string{{"app", "db"}}) {
		t.Fatalf("got %v", got)
	}
	if got := core.FindFlowPaths(flowGraphIR(), "lb", "cache"); !reflect.DeepEqual(got, [][]string{{"lb", "app", "cache"}}) {
		t.Fatalf("got %v", got)
	}
}

func TestFindFlowPaths_NoPathIsEmptyNeverGuessed(t *testing.T) {
	ir := flowGraphIR()
	for _, c := range [][2]string{
		{"db", "app"},                         // against the direction of the edges
		{"app", "iam"},                        // authenticates_via is not a request path
		{"app", "subnet"},                     // network plumbing is never a hop
		{"app", "app"},                        // same start and end
		{"orphan", "db"},                      // nothing drawn
		{"nope", "db"},                        // unknown start
		{"app", core.JourneyInternetSentinel}, // internet is a start only
	} {
		if got := core.FindFlowPaths(ir, c[0], c[1]); len(got) != 0 {
			t.Errorf("%s -> %s: want no path, got %v", c[0], c[1], got)
		}
	}
}

func TestFindFlowPaths_InternetEntersOnlyThroughAnEntryPoint(t *testing.T) {
	// "app" has an inbound edge and is not a DNS or load-balancer entry, so the internet cannot
	// simply be assumed to reach it.
	if got := core.FindFlowPaths(flowGraphIR(), core.JourneyInternetSentinel, "orphan"); len(got) != 0 {
		t.Fatalf("an unconnected service is not reachable from the internet by assumption: %v", got)
	}
	if got := core.FindFlowPaths(flowGraphIR(), core.JourneyInternetSentinel, "dns"); !reflect.DeepEqual(got, [][]string{{"internet", "dns"}}) {
		t.Fatalf("got %v", got)
	}
}

func TestFindFlowPaths_CappedAndDeterministic(t *testing.T) {
	ir := flowGraphIR()
	prov := syntheticProv()
	for i := 0; i < 10; i++ {
		id := "x" + string(rune('a'+i))
		ir.Nodes = append(ir.Nodes, rt(id, core.NodeTypeCompute))
		ir.Edges = append(ir.Edges,
			core.Edge{ID: "a" + id, Type: core.EdgeTypeRoutesTo, From: "lb", To: id, Resolution: core.ResolutionKnown, Provenance: prov},
			core.Edge{ID: "b" + id, Type: core.EdgeTypeReadsWrites, From: id, To: "db", Resolution: core.ResolutionKnown, Provenance: prov})
	}
	a := core.FindFlowPaths(ir, "lb", "db")
	b := core.FindFlowPaths(ir, "lb", "db")
	if len(a) != core.MaxFlowPaths || !reflect.DeepEqual(a, b) {
		t.Fatalf("want %d paths, identical on every run: %d %v", core.MaxFlowPaths, len(a), a)
	}
}

func TestIsFlowPath_RejectsAnythingThatIsNotADrawnRequestPath(t *testing.T) {
	ir := flowGraphIR()
	good := [][]string{{"app", "db"}, {"internet", "dns", "lb", "app", "db"}, {"lb", "app", "cache"}}
	for _, p := range good {
		if !core.IsFlowPath(ir, p) {
			t.Errorf("%v must be accepted", p)
		}
	}
	bad := [][]string{
		{"app"}, {}, {"db", "app"}, {"app", "iam"}, {"app", "subnet"}, {"lb", "db"}, // skips a hop
		{"app", "db", "app"},      // repeats a node
		{"internet", "app", "db"}, // internet may only enter through an entry point
		{"internet", "lb", "app", "no-such"},
	}
	for _, p := range bad {
		if core.IsFlowPath(ir, p) {
			t.Errorf("%v must be rejected", strings.Join(p, " -> "))
		}
	}
}
