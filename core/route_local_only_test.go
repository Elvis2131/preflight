package core_test

// A route table that holds only AWS's implicit local route is a valid, common design (an isolated
// database subnet). VPC User Guide, "Route table concepts": "Local route — A default route for
// communication within the VPC", and each route table has one; a subnet is associated with one route
// table. Such a table has no routes_to edge, so the engine must recognise it by its network_role, and
// the only path it guarantees is inside its own VPC. The local route's target can be replaced outside
// the design, so that allow is an assumption (same standing as the implicit main route table).

import (
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

// localOnlyIR is buildFlowTestIR with subnetB's route table reduced to the local route only (no
// routes_to edge, route_table role) and each subnet moved to the named VPC ("" for none).
func localOnlyIR(vpcOfA, vpcOfB string) *core.IR {
	ir := buildFlowTestIR(true, true)
	prov := syntheticProv()
	for i := range ir.Nodes {
		if ir.Nodes[i].ID == "rtB" {
			ir.Nodes[i].RawAttributes = map[string]any{"network_role": "route_table"}
		}
		if ir.Nodes[i].ID == "subnetA" || ir.Nodes[i].ID == "subnetB" {
			ir.Nodes[i].RawAttributes["network_role"] = "subnet"
		}
	}
	var edges []core.Edge
	for _, e := range ir.Edges {
		if e.ID == "e6" { // rtB -> target: the local-only table has no declared route
			continue
		}
		if e.To == "vpc" { // the fixture's own shared VPC
			continue
		}
		edges = append(edges, e)
	}
	seen := map[string]bool{"vpc": true} // already in the fixture
	for _, v := range []string{vpcOfA, vpcOfB} {
		if v != "" && !seen[v] {
			seen[v] = true
			vpc := rt(v, core.NodeTypeNetworkBoundary)
			vpc.RawAttributes = map[string]any{"network_role": "vpc"}
			ir.Nodes = append(ir.Nodes, vpc)
		}
	}
	if vpcOfA != "" {
		edges = append(edges, core.Edge{ID: "v1", Type: core.EdgeTypeContainedIn, From: "subnetA", To: vpcOfA, Resolution: core.ResolutionKnown, Provenance: prov})
	}
	if vpcOfB != "" {
		edges = append(edges, core.Edge{ID: "v2", Type: core.EdgeTypeContainedIn, From: "subnetB", To: vpcOfB, Resolution: core.ResolutionKnown, Provenance: prov})
	}
	ir.Edges = edges
	return ir
}

func routeSelectionStep(t *testing.T, tr core.Trace) core.TraceStep {
	t.Helper()
	for _, s := range tr.Steps {
		if s.Step == "route_selection" {
			return s
		}
	}
	t.Fatalf("no route_selection step in %+v", tr.Steps)
	return core.TraceStep{}
}

func TestTrace_LocalOnlyRouteTable_SameVPCIsAllowedAsAnAssumption(t *testing.T) {
	tr := openservices.BuildTrace(localOnlyIR("vpc", "vpc"), "app", "db", "", "tcp", 5432)
	rs := routeSelectionStep(t, tr)
	if rs.Decision != core.TraceAllow {
		t.Fatalf("route_selection = %v (%s), want allow", rs.Decision, rs.Reason)
	}
	if !tr.Allowed {
		t.Fatalf("the rest of the path (NACL, SG) permits it, so the trace must be allowed: %+v", tr)
	}
	if rs.Provenance.Kind != core.KindAssumed || !strings.Contains(rs.Reason, "local route") {
		t.Errorf("the local route's target can be replaced outside the design, so this is an assumption stating that: kind=%v reason=%q", rs.Provenance.Kind, rs.Reason)
	}
}

func TestTrace_LocalOnlyRouteTable_DifferentVPCsAreDenied(t *testing.T) {
	tr := openservices.BuildTrace(localOnlyIR("vpcA", "vpcB"), "app", "db", "", "tcp", 5432)
	rs := routeSelectionStep(t, tr)
	if rs.Decision != core.TraceDeny || tr.Allowed {
		t.Fatalf("a local route never leaves its VPC, and no other route is declared: got %v allowed=%v", rs.Decision, tr.Allowed)
	}
}

func TestTrace_LocalOnlyRouteTable_UnknownVPCIsNotAssessable(t *testing.T) {
	tr := openservices.BuildTrace(localOnlyIR("", ""), "app", "db", "", "tcp", 5432)
	if rs := routeSelectionStep(t, tr); rs.Decision != core.TraceNotAssessable || tr.Allowed {
		t.Fatalf("without a known VPC the local route establishes nothing: got %v allowed=%v", rs.Decision, tr.Allowed)
	}
}

// The hop decision above rests on the local route, which holds whatever other routes exist. Public or
// private classification does not: a table with no declared route looks the same whether it was authored
// local-only or its routes were removed or never modelled, so it is not classified (never "private").
func TestIsPublicSubnetIR_LocalOnlyRouteTableIsStillUnclassified(t *testing.T) {
	public, has := core.IsPublicSubnetIR(localOnlyIR("vpc", "vpc"), "subnetB")
	if has || public {
		t.Fatalf("a subnet on a table with no declared route must stay unclassified: public=%v has=%v", public, has)
	}
}

// I4 (PC-158): a route ingest could not read means the table's routes are unknown, so "it declares
// no other route" is not a fact and the hop is not decided.
func TestTrace_LocalOnlyRouteTable_UnreadableRouteIsNotAssessable(t *testing.T) {
	ir := localOnlyIR("vpc", "vpc")
	for i := range ir.Nodes {
		if ir.Nodes[i].ID == "rtB" {
			ir.Nodes[i].RawAttributes[core.UnresolvedInputsAttr] = []string{core.AffectsRoutes + ": route[0].gateway_id"}
		}
	}
	tr := openservices.BuildTrace(ir, "app", "db", "", "tcp", 5432)
	if rs := routeSelectionStep(t, tr); rs.Decision != core.TraceNotAssessable || tr.Allowed {
		t.Fatalf("an unreadable route must stay undecided: got %v allowed=%v", rs.Decision, tr.Allowed)
	}
}
