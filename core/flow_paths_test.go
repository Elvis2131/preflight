package core_test

// Finding the path(s) between a start and an end the user picks, with no declared journey. The graph
// walked is the request-flow graph: routes_to and reads/writes edges between services. Network plumbing
// (subnets, security groups, route tables), identity and containment are never a hop.

import (
	"fmt"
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
	got, more := core.FindFlowPaths(flowGraphIR(), core.JourneyInternetSentinel, "db")
	want := [][]string{
		{"internet", "dns", "lb", "app", "db"},
		{"internet", "dns", "lb", "app2", "db"},
	}
	if !reflect.DeepEqual(got, want) || more {
		t.Fatalf("got %v (more: %v) want %v and no more", got, more, want)
	}
}

func TestFindFlowPaths_BetweenTwoServices(t *testing.T) {
	if got, _ := core.FindFlowPaths(flowGraphIR(), "app", "db"); !reflect.DeepEqual(got, [][]string{{"app", "db"}}) {
		t.Fatalf("got %v", got)
	}
	if got, _ := core.FindFlowPaths(flowGraphIR(), "lb", "cache"); !reflect.DeepEqual(got, [][]string{{"lb", "app", "cache"}}) {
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
		if got, more := core.FindFlowPaths(ir, c[0], c[1]); len(got) != 0 || more {
			t.Errorf("%s -> %s: want no path, got %v (more: %v)", c[0], c[1], got, more)
		}
	}
}

func TestFindFlowPaths_InternetEntersOnlyThroughAnEntryPoint(t *testing.T) {
	// "app" has an inbound edge and is not a DNS or load-balancer entry, so the internet cannot
	// simply be assumed to reach it.
	if got, _ := core.FindFlowPaths(flowGraphIR(), core.JourneyInternetSentinel, "orphan"); len(got) != 0 {
		t.Fatalf("an unconnected service is not reachable from the internet by assumption: %v", got)
	}
	if got, _ := core.FindFlowPaths(flowGraphIR(), core.JourneyInternetSentinel, "dns"); !reflect.DeepEqual(got, [][]string{{"internet", "dns"}}) {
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
	a, more := core.FindFlowPaths(ir, "lb", "db")
	b, _ := core.FindFlowPaths(ir, "lb", "db")
	if len(a) != core.MaxFlowPaths || !more || !reflect.DeepEqual(a, b) {
		t.Fatalf("want %d paths, identical on every run, and to be told there are more (%v): %d %v", core.MaxFlowPaths, more, len(a), a)
	}
}

// pathsDesign draws a routes_to arrow for each pair "from>to".
func pathsDesign(arrows ...string) *core.IR {
	ir := &core.IR{SchemaVersion: "1.2.0", VersionNumber: 1, VersionHash: "h"}
	seen := map[string]bool{}
	for _, a := range arrows {
		from, to, _ := strings.Cut(a, ">")
		for _, id := range []string{from, to} {
			if !seen[id] {
				seen[id] = true
				ir.Nodes = append(ir.Nodes, rt(id, core.NodeTypeCompute))
			}
		}
		ir.Edges = append(ir.Edges, core.Edge{ID: a, Type: core.EdgeTypeRoutesTo, From: from, To: to, Resolution: core.ResolutionKnown, Provenance: syntheticProv()})
	}
	return ir
}

func TestFindFlowPaths_SaysWhenTheListWasCutShort(t *testing.T) {
	var arrows []string
	for _, mid := range []string{"a", "b", "c", "d", "e"} {
		arrows = append(arrows, "start>"+mid, mid+">end")
	}
	if got, more := core.FindFlowPaths(pathsDesign(arrows...), "start", "end"); len(got) != 5 || more {
		t.Errorf("five paths: %d listed, more = %v, want all five and no more", len(got), more)
	}
	if got, more := core.FindFlowPaths(pathsDesign(append(arrows, "start>f", "f>end")...), "start", "end"); len(got) != 5 || !more {
		t.Errorf("a sixth path: %d listed, more = %v, want five and a notice", len(got), more)
	}

	// A chain longer than the search looks is not "no connection".
	var chain []string
	for i := 0; i < core.MaxFlowHops; i++ {
		chain = append(chain, fmt.Sprintf("n%02d>n%02d", i, i+1))
	}
	last := fmt.Sprintf("n%02d", core.MaxFlowHops)
	if got, more := core.FindFlowPaths(pathsDesign(chain...), "n00", last); len(got) != 0 || !more {
		t.Errorf("a chain of %d: %v, more = %v, want none listed and a notice", core.MaxFlowHops+1, got, more)
	}
	if got, more := core.FindFlowPaths(pathsDesign(chain...), "n01", last); len(got) != 1 || more {
		t.Errorf("a chain of %d: %v, more = %v, want the one path", core.MaxFlowHops, got, more)
	}
	// A short path and one too long to list: the second is announced.
	if got, more := core.FindFlowPaths(pathsDesign(append(chain, "n00>"+last)...), "n00", last); len(got) != 1 || !more {
		t.Errorf("a short and a long path: %v, more = %v, want one listed and a notice", got, more)
	}
	// A loop is not another path.
	if got, more := core.FindFlowPaths(pathsDesign("start>a", "a>b", "b>a", "a>end"), "start", "end"); len(got) != 1 || more {
		t.Errorf("a loop on the way: %v, more = %v, want the one path and no notice", got, more)
	}
}

// A flow is checked from service to service. When only a gateway or a VPN joins the two, that is said, never that
// nothing is drawn.
func TestNetworkBetween(t *testing.T) {
	ir := flowGraphIR()
	add := func(id string, typ core.EdgeType, from, to string) {
		ir.Edges = append(ir.Edges, core.Edge{ID: id, Type: typ, From: from, To: to, Resolution: core.ResolutionKnown, Provenance: syntheticProv()})
	}
	for _, id := range []string{"vpn", "hub", "vpc"} {
		ir.Nodes = append(ir.Nodes, rt(id, core.NodeTypeNetworkBoundary))
	}
	ir.Nodes = append(ir.Nodes, rt("office", core.NodeTypeExternalDependency), rt("inside", core.NodeTypeCompute))
	add("n1", core.EdgeTypeRoutesTo, "office", "vpn")
	add("n2", core.EdgeTypeRoutesTo, "vpn", "hub")
	add("n3", core.EdgeTypeRoutesTo, "hub", "orphan")
	add("n4", core.EdgeTypeRoutesTo, "vpc", "hub")
	add("n5", core.EdgeTypeContainedIn, "inside", "vpc")
	for _, c := range []struct {
		from, to string
		want     []string
	}{
		{"office", "orphan", []string{"vpn", "hub"}},
		{"inside", "orphan", []string{"vpc", "hub"}}, // the arrow is drawn from the network it is in
		{"orphan", "office", nil},                    // arrows are followed in their direction
		{"office", "db", nil},
		{"app", "db", nil}, // a direct arrow passes no part of the network
		{"office", "office", nil},
	} {
		if got := core.NetworkBetween(ir, c.from, c.to); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s to %s: %v, want %v", c.from, c.to, got, c.want)
		}
	}
}

// In a design where everything is joined to everything, the direct arrow must still come first.
func TestFindFlowPaths_FindsTheShortestInADenseDesign(t *testing.T) {
	var arrows []string
	for i := 0; i < 40; i++ {
		for j := 0; j < 40; j++ {
			if i != j {
				arrows = append(arrows, fmt.Sprintf("n%02d>n%02d", i, j))
			}
		}
	}
	got, more := core.FindFlowPaths(pathsDesign(arrows...), "n00", "n39")
	if len(got) != core.MaxFlowPaths || !more || !reflect.DeepEqual(got[0], []string{"n00", "n39"}) {
		t.Fatalf("got %v (more: %v), want the direct connection first", got, more)
	}
	for _, p := range got[1:] {
		if len(p) != 3 {
			t.Errorf("%v listed before the paths with one stop", p)
		}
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
