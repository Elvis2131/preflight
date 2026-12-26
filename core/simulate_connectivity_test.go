package core_test

// What /simulate may say about each entry point and data store: "survives" and "lost" only for a pair the
// design connects with traffic edges, "never_connected" when a drawn design has no path between them, and
// not_assessable when the design does not draw its traffic at all (Terraform).

import (
	"fmt"
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

var simProv = core.NewProvenance(core.KindDerived, "test")

func pairStatus(t *testing.T, r core.SimulateResponse, entry, target string) core.JourneyStatus {
	t.Helper()
	for _, j := range r.Journeys {
		if j.EntryPoint == entry && j.Target == target {
			if j.Survives != (j.Status == core.JourneySurvives) {
				t.Errorf("%s -> %s: survives=%v with status %q; survives must be true only for %q", entry, target, j.Survives, j.Status, core.JourneySurvives)
			}
			return j.Status
		}
	}
	t.Fatalf("no entry for %s -> %s in %+v", entry, target, r.Journeys)
	return ""
}

func wantVerdict(t *testing.T, r core.SimulateResponse, want string) {
	t.Helper()
	if r.Verdict.State != core.AssessmentStateAssessed || r.Verdict.Value != want {
		t.Errorf("verdict = %+v, want assessed %q", r.Verdict, want)
	}
}

func wantVerdictNA(t *testing.T, r core.SimulateResponse, reasonPart string) {
	t.Helper()
	if r.Verdict.State != core.AssessmentStateNotAssessable || !strings.Contains(r.Verdict.Reason, reasonPart) {
		t.Errorf("verdict = %+v, want not_assessable mentioning %q", r.Verdict, reasonPart)
	}
}

// drawnDesign: dns -> lb -> app -> db, plus a second table nothing is connected to.
func drawnDesign() *core.IR {
	return &core.IR{
		Nodes: []core.Node{
			syntheticNode("dns", core.NodeTypeDNS), syntheticNode("lb", core.NodeTypeLoadBalancer),
			syntheticNode("app", core.NodeTypeContainerWorkload), syntheticNode("db", core.NodeTypeManagedDatabase),
			syntheticNode("orphan", core.NodeTypeManagedDatabase),
		},
		Edges: []core.Edge{
			syntheticEdge("dns", "lb", core.EdgeTypeRoutesTo), syntheticEdge("lb", "app", core.EdgeTypeRoutesTo),
			syntheticEdge("app", "db", core.EdgeTypeReadsWrites),
		},
	}
}

func lose(ir *core.IR, ids ...string) core.SimulateResponse {
	faults := make([]core.Fault, 0, len(ids))
	for _, id := range ids {
		faults = append(faults, core.Fault{Type: "node_loss", Target: id})
	}
	return openservices.Simulate(ir, testWorkloadWithRegion("eu-west-1"), faults, simProv)
}

func TestSimulate_UnconnectedStore_NeverSurvivesAndIsNeverSevered(t *testing.T) {
	r := lose(drawnDesign())
	if got := pairStatus(t, r, "dns", "orphan"); got != core.JourneyNeverConnected {
		t.Errorf("a table nothing connects to = %s, want never_connected", got)
	}
	if got := pairStatus(t, r, "dns", "db"); got != core.JourneySurvives {
		t.Errorf("dns -> db with no fault = %s, want survives", got)
	}
	wantVerdict(t, r, "unaffected")

	// Every store the design connects is cut: that is a total outage, whatever the orphan does.
	r = lose(drawnDesign(), "app")
	if got := pairStatus(t, r, "dns", "orphan"); got != core.JourneyNeverConnected {
		t.Errorf("orphan after the app is lost = %s, want never_connected", got)
	}
	if got := pairStatus(t, r, "dns", "db"); got != core.JourneyLost {
		t.Errorf("dns -> db after the app is lost = %s, want lost", got)
	}
	if len(r.SeveredPaths) != 1 || r.SeveredPaths[0] != "db" {
		t.Errorf("severed = %v, want [db]", r.SeveredPaths)
	}
	wantVerdict(t, r, "total_outage")

	// Losing the unconnected table cuts off nothing.
	r = lose(drawnDesign(), "orphan")
	if got := pairStatus(t, r, "dns", "orphan"); got != core.JourneyNeverConnected {
		t.Errorf("orphan after losing it = %s, want never_connected", got)
	}
	if len(r.SeveredPaths) != 0 || len(r.Cascade) != 1 {
		t.Errorf("severed=%v cascade=%v, want none severed and only the lost node in the cascade", r.SeveredPaths, r.Cascade)
	}
	wantVerdict(t, r, "unaffected")
}

// Placement and other plumbing are not traffic: a store that only shares a subnet with the path is not
// connected, and losing the app must not leave its database "reachable" through a security group.
func TestSimulate_PlacementEdgesAreNotTraffic(t *testing.T) {
	ir := drawnDesign()
	ir.Nodes = append(ir.Nodes, syntheticNode("subnet", core.NodeTypeNetworkBoundary), syntheticNode("sg", core.NodeTypeNetworkBoundary))
	ir.Edges = append(ir.Edges,
		syntheticEdge("lb", "subnet", core.EdgeTypeContainedIn), syntheticEdge("subnet", "orphan", core.EdgeTypeContainedIn),
		syntheticEdge("lb", "sg", core.EdgeTypeDependsOn), syntheticEdge("sg", "db", core.EdgeTypeDependsOn))
	r := lose(ir, "app")
	if got := pairStatus(t, r, "dns", "orphan"); got != core.JourneyNeverConnected {
		t.Errorf("orphan = %s, want never_connected", got)
	}
	if got := pairStatus(t, r, "dns", "db"); got != core.JourneyLost {
		t.Errorf("db = %s, want lost", got)
	}
	wantVerdict(t, r, "total_outage")
}

// Two entry points that each reach their own store: the pairs that were never connected are not survivors.
func TestSimulate_EachPairIsJudgedOnItsOwnPath(t *testing.T) {
	ir := &core.IR{
		Nodes: []core.Node{
			syntheticNode("dns.a", core.NodeTypeDNS), syntheticNode("dns.b", core.NodeTypeDNS),
			syntheticNode("app.a", core.NodeTypeContainerWorkload), syntheticNode("app.b", core.NodeTypeContainerWorkload),
			syntheticNode("db.a", core.NodeTypeManagedDatabase), syntheticNode("db.b", core.NodeTypeManagedDatabase),
		},
		Edges: []core.Edge{
			syntheticEdge("dns.a", "app.a", core.EdgeTypeRoutesTo), syntheticEdge("app.a", "db.a", core.EdgeTypeReadsWrites),
			syntheticEdge("dns.b", "app.b", core.EdgeTypeRoutesTo), syntheticEdge("app.b", "db.b", core.EdgeTypeReadsWrites),
		},
	}
	r := lose(ir, "app.a")
	for _, c := range []struct {
		entry, target string
		want          core.JourneyStatus
	}{
		{"dns.a", "db.a", core.JourneyLost}, {"dns.a", "db.b", core.JourneyNeverConnected},
		{"dns.b", "db.a", core.JourneyNeverConnected}, {"dns.b", "db.b", core.JourneySurvives},
	} {
		if got := pairStatus(t, r, c.entry, c.target); got != c.want {
			t.Errorf("%s -> %s = %s, want %s", c.entry, c.target, got, c.want)
		}
	}
	wantVerdict(t, r, "degraded")
}

// A connection whose end could not be resolved is a possible path, not a proven one.
func TestSimulate_UnresolvedConnection_IsNotAssessable(t *testing.T) {
	ir := drawnDesign()
	e := syntheticEdge("app", "orphan", core.EdgeTypeReadsWrites)
	e.Resolution = core.ResolutionUnresolved
	ir.Edges = append(ir.Edges, e)
	r := lose(ir)
	if got := pairStatus(t, r, "dns", "orphan"); got != core.JourneyNotAssessable {
		t.Errorf("orphan behind an unresolved connection = %s, want not_assessable", got)
	}
	wantVerdictNA(t, lose(ir, "app"), "orphan")
}

func TestSimulate_NoEntryPoint_IsNotAssessableNotAnOutage(t *testing.T) {
	ir := &core.IR{
		Nodes: []core.Node{syntheticNode("app", core.NodeTypeContainerWorkload), syntheticNode("db", core.NodeTypeManagedDatabase)},
		Edges: []core.Edge{syntheticEdge("app", "db", core.EdgeTypeReadsWrites)},
	}
	wantVerdictNA(t, lose(ir), "entry point")
}

func TestSimulate_LosingEveryEntryPointIsATotalOutage(t *testing.T) {
	r := lose(drawnDesign(), "dns")
	wantVerdict(t, r, "total_outage")
	if len(r.Journeys) != 0 {
		t.Errorf("journeys = %+v, want none: no entry point is left to start one", r.Journeys)
	}
}

// Stateless services count too when the design has no store: losing the only service behind the entry point
// is an outage, losing one of two is not.
func TestSimulate_NoStore_VerdictFollowsTheServicesBehindTheEntryPoint(t *testing.T) {
	ir := &core.IR{
		Nodes: []core.Node{syntheticNode("lb", core.NodeTypeLoadBalancer), syntheticNode("web.a", core.NodeTypeCompute), syntheticNode("web.b", core.NodeTypeCompute)},
		Edges: []core.Edge{syntheticEdge("lb", "web.a", core.EdgeTypeRoutesTo), syntheticEdge("lb", "web.b", core.EdgeTypeRoutesTo)},
	}
	wantVerdict(t, lose(ir, "web.a"), "unaffected")
	wantVerdict(t, lose(ir, "web.a", "web.b"), "total_outage")
}

// The Terraform golden design declares no traffic connection, so losing its only compute node cannot be
// called harmless.
func TestSimulate_Terraform_NoTrafficDrawn_IsNotAssessable(t *testing.T) {
	ir, w := realGoldenIR(t), loadGoldenWorkload(t)
	sim := func(id string) core.SimulateResponse {
		return openservices.Simulate(ir, w, []core.Fault{{Type: "node_loss", Target: id}}, simProv)
	}
	r := sim("aws_eks_cluster.payments")
	wantVerdictNA(t, r, "does not say which services send traffic to which")
	for _, j := range r.Journeys {
		if j.Status != core.JourneyNotAssessable || j.Survives {
			t.Errorf("%s -> %s = %+v, want not_assessable", j.EntryPoint, j.Target, j)
		}
	}
	if len(r.SeveredPaths) != 0 {
		t.Errorf("severed = %v, want none claimed", r.SeveredPaths)
	}

	// The lost store itself is certainly gone; the others stay undecided.
	r = sim("aws_db_instance.payments")
	for _, j := range r.Journeys {
		want := core.JourneyNotAssessable
		if j.Target == "aws_db_instance.payments" {
			want = core.JourneyLost
		}
		if j.Status != want {
			t.Errorf("%s -> %s = %s, want %s", j.EntryPoint, j.Target, j.Status, want)
		}
	}
	wantVerdictNA(t, r, "does not say which services send traffic to which")
}

// Load balancer registrations read from Terraform are the only connections in the Rung 3 design. They show
// where the balancer sends requests, not what the instances then use.
func TestSimulate_TerraformRegistrationsAlone_SayNothingAboutTheBucket(t *testing.T) {
	ir, w := rung3Design(t)
	r := loseWebA(ir, w)
	if got := pairStatus(t, r, "aws_lb.main", "aws_s3_bucket.content"); got != core.JourneyNotAssessable {
		t.Errorf("bucket = %s, want not_assessable", got)
	}
	r = openservices.Simulate(ir, w, []core.Fault{{Type: "node_loss", Target: "aws_s3_bucket.content"}}, simProv)
	wantVerdictNA(t, r, "aws_s3_bucket.content")
}

// A lost service that nothing is known to call is not a harmless loss: the design may simply not say who uses it.
func TestSimulate_LostServiceNothingLeadsTo_IsNotAssessable(t *testing.T) {
	const reason = "no drawn path leads from an entry point to"
	t.Run("Terraform with load balancer registrations only", func(t *testing.T) {
		ir, w := rung3Design(t)
		ir.Nodes = append(ir.Nodes, syntheticNode("aws_lambda_function.x", core.NodeTypeCompute))
		r := openservices.Simulate(ir, w, []core.Fault{{Type: "node_loss", Target: "aws_lambda_function.x"}}, simProv)
		wantVerdictNA(t, r, reason+" aws_lambda_function.x")
	})
	t.Run("a consumer drawn as the one that reads the queue", func(t *testing.T) {
		ir, w := editedTemplate(t, "event-driven", func(d *core.CanvasDocument) {
			for i, e := range d.Edges {
				if e.From == "aws_sqs_queue.jobs" {
					d.Edges[i].From, d.Edges[i].To = e.To, e.From
				}
			}
		})
		w.Journeys = nil // they follow the arrow the other way
		for _, id := range []string{"aws_lambda_function.consumer", "aws_dynamodb_table.results"} {
			r := openservices.Simulate(ir, w, []core.Fault{{Type: "node_loss", Target: id}}, simProv)
			wantVerdictNA(t, r, reason+" "+id)
		}
	})
	t.Run("a consumer drawn as the one the messages go to", func(t *testing.T) {
		ir, w := templateDesign(t, "event-driven")
		for _, id := range []string{"aws_lambda_function.consumer", "aws_dynamodb_table.results"} {
			r := openservices.Simulate(ir, w, []core.Fault{{Type: "node_loss", Target: id}}, simProv)
			wantVerdict(t, r, core.VerdictDegraded)
		}
	})
	t.Run("a store that no arrow touches in a design that draws its traffic", func(t *testing.T) {
		wantVerdict(t, lose(drawnDesign(), "orphan"), "unaffected")
	})
}

// Nothing is left running, so it does not matter that the design names no entry point.
func TestSimulate_EverythingLost_IsATotalOutageWithNoEntryPoint(t *testing.T) {
	ir := &core.IR{
		Nodes: []core.Node{syntheticNode("app", core.NodeTypeContainerWorkload), syntheticNode("db", core.NodeTypeManagedDatabase)},
		Edges: []core.Edge{syntheticEdge("app", "db", core.EdgeTypeReadsWrites)},
	}
	w := testWorkloadWithRegion("eu-west-1")
	wantVerdict(t, openservices.Simulate(ir, w, []core.Fault{{Type: "region_loss", Target: "eu-west-1"}}, simProv), "total_outage")
	wantVerdictNA(t, openservices.Simulate(ir, w, []core.Fault{{Type: "node_loss", Target: "db"}}, simProv), "entry point")
	wantVerdictNA(t, openservices.Simulate(&core.IR{}, w, nil, simProv), "entry point")
}

// app_node_rps is the capacity of one compute or container component. With none in the design a sum of zero
// would read as "nothing is left", which is not what it means.
func TestSimulate_Capacity_NeedsAnApplicationComponent(t *testing.T) {
	w := testWorkloadWithRegion("eu-west-1")
	w.Capacity = map[string]float64{"app_node_rps": 100}
	storesOnly := &core.IR{
		Nodes: []core.Node{syntheticNode("lb", core.NodeTypeLoadBalancer), syntheticNode("db", core.NodeTypeManagedDatabase)},
		Edges: []core.Edge{syntheticEdge("lb", "db", core.EdgeTypeRoutesTo)},
	}
	for name, ir := range map[string]*core.IR{"stores only": storesOnly, "empty design": {}} {
		if got := openservices.Simulate(ir, w, nil, simProv).Capacity; got.State != core.AssessmentStateNotAssessable || !strings.Contains(got.Reason, "no compute or container component") {
			t.Errorf("%s: capacity = %+v, want not_assessable", name, got)
		}
	}
	// An instance runs the application as much as a container does.
	instances := &core.IR{
		Nodes: []core.Node{syntheticNode("lb", core.NodeTypeLoadBalancer), syntheticNode("vm", core.NodeTypeCompute)},
		Edges: []core.Edge{syntheticEdge("lb", "vm", core.EdgeTypeRoutesTo)},
	}
	if got := openservices.Simulate(instances, w, nil, simProv).Capacity; got.State != core.AssessmentStateAssessed || fmt.Sprint(got.Value) != "100" {
		t.Errorf("instances only: capacity = %+v, want assessed 100", got)
	}
	// One that is there and lost is a real zero.
	r := openservices.Simulate(drawnDesign(), w, []core.Fault{{Type: "node_loss", Target: "app"}}, simProv)
	if r.Capacity.State != core.AssessmentStateAssessed || fmt.Sprint(r.Capacity.Value) != "0" {
		t.Errorf("capacity after losing the only workload = %+v, want assessed 0", r.Capacity)
	}
}
