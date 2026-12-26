package core_test

// PC-127's own backend prerequisite: /simulate must expose PC-126's own real
// utilization data (core.ComponentLoad) alongside FlowDetail, so a Simulate-mode UI
// can show before/after utilization for one injected fault without a second
// round-trip or reimplementing the load engine client-side.

import (
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

func TestSimulate_Load_PopulatedWhenJourneysDeclared(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	workload := core.Workload{
		Journeys: []core.DeclaredJourney{
			{ID: "j1", Name: "j1", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432, Criticality: "tier1", PeakRPS: floatPtr(10), SteadyRPS: floatPtr(5)},
		},
		Capacity: map[string]float64{"managed_database_rps": 100},
	}

	resp := openservices.Simulate(ir, workload, nil, syntheticProv())
	if len(resp.Load) == 0 {
		t.Fatal("Load is empty, want real per-component utilization for the declared journey")
	}

	found := false
	for _, l := range resp.Load {
		if l.NodeID == "db" {
			found = true
			if l.Capacity == nil || *l.Capacity != 100 {
				t.Errorf("db Capacity = %v, want 100 (from workload.Capacity[managed_database_rps])", l.Capacity)
			}
		}
	}
	if !found {
		t.Error("expected a Load entry for node \"db\"")
	}
}

func TestSimulate_Load_ReflectsFault_BeforeAfterComparison(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	workload := core.Workload{
		Journeys: []core.DeclaredJourney{
			{ID: "j1", Name: "j1", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432, Criticality: "tier1", PeakRPS: floatPtr(10), SteadyRPS: floatPtr(5)},
		},
		Capacity: map[string]float64{"managed_database_rps": 100},
	}

	before := openservices.Simulate(ir, workload, nil, syntheticProv())
	loadBefore := loadFor(before.Load, "db")
	if loadBefore == nil || loadBefore.OfferedRPS <= 0 {
		t.Fatalf("before fault: expected db to carry real offered load, got %+v", loadBefore)
	}

	after := openservices.Simulate(ir, workload, []core.Fault{{Type: "node_loss", Target: "app"}}, syntheticProv())
	loadAfter := loadFor(after.Load, "db")
	// "app" is killed, so no traffic reaches "db" at all under this fault — db must
	// not appear carrying load it can no longer receive (ComputeComponentLoad's own
	// "only hops that actually flow" rule, reused verbatim here, not reimplemented).
	if loadAfter != nil && loadAfter.OfferedRPS > 0 {
		t.Errorf("after killing app: db still shows offered load %v, want none — app is the only source of traffic to db", loadAfter.OfferedRPS)
	}
}

func loadFor(loads []core.ComponentLoad, nodeID string) *core.ComponentLoad {
	for i := range loads {
		if loads[i].NodeID == nodeID {
			return &loads[i]
		}
	}
	return nil
}

// The load that certainly arrives is certain whatever another journey does: golden/aws sends 800 requests per
// second to a cluster declared to carry 500, and a journey nobody could check must not hide that.
func TestSimulate_Load_CertainOverloadIsNotHiddenByAnUndecidedJourney(t *testing.T) {
	ir, w := realGoldenIR(t), loadGoldenWorkload(t)
	const cluster = "aws_eks_cluster.payments"
	for name, faults := range map[string][]core.Fault{
		"no fault": nil,
		// One way out to the internet is lost, which the checkout traffic does not use.
		"one NAT gateway lost": {{Type: "nat_gateway_loss", Target: "aws_nat_gateway.nat_a"}},
	} {
		l := loadFor(openservices.Simulate(ir, w, faults, simProv).Load, cluster)
		if l == nil || l.Utilization == nil || *l.Utilization != 1.6 || l.OfferedRPS != 800 {
			t.Errorf("%s: load on the cluster = %+v, want 160%% of its capacity", name, l)
		}
	}
	for _, f := range openservices.LoadFindingsFor(ir, w) { // the assessment says the same
		if f.ID == "finding.load.bottleneck."+cluster && f.Outcome.Value != string(core.ComplianceUnsatisfied) {
			t.Errorf("finding = %+v, want unsatisfied", f.Outcome)
		}
	}
}

// Two applications send to one database, and the fault leaves only the first one's traffic in doubt.
func TestSimulate_Load_CountsOnlyWhatIsCertainUnderAFault(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	open := rt("sgApp2", core.NodeTypeNetworkBoundary)
	open.RawAttributes = map[string]any{"security_group_rules": []map[string]any{{"direction": "egress", "protocol": "-1", "cidr_blocks": []any{"0.0.0.0/0"}}}}
	ir.Nodes = append(ir.Nodes, open, rtCapable("app2", core.NodeTypeCompute, core.CapabilityRequestSimulation))
	ir.Edges = append(ir.Edges, syntheticEdge("app2", "subnetA", core.EdgeTypeContainedIn), syntheticEdge("app2", "sgApp2", core.EdgeTypeDependsOn))
	journey := func(app string, rps float64) core.DeclaredJourney {
		return core.DeclaredJourney{ID: "from-" + app, Path: []string{app, "db"}, Protocol: "tcp", Port: 5432, PeakRPS: floatPtr(rps), SteadyRPS: floatPtr(1)}
	}
	run := func(dbCapacity float64) (core.ComponentLoad, core.AssessmentEnvelope) {
		w := core.Workload{Journeys: []core.DeclaredJourney{journey("app", 100), journey("app2", 500)}, Capacity: map[string]float64{"managed_database_rps": dbCapacity, "compute_rps": 5000}}
		r := openservices.Simulate(ir, w, []core.Fault{{Type: "node_loss", Target: "sgApp"}}, simProv)
		if a, b := baselineOf(t, r, "from-app").Status, baselineOf(t, r, "from-app2").Status; a != core.BaselineNotAssessable || b != core.BaselineFlowsBeforeAndAfter {
			t.Fatalf("precondition: from-app is %s and from-app2 is %s, want one undecided and one flowing", a, b)
		}
		l := loadFor(r.Load, "db")
		if l == nil {
			t.Fatal("no load entry for db")
		}
		return *l, r.Latency[1].Result
	}

	l, latency := run(300) // 500 certainly arrive
	if l.OfferedRPS != 500 || l.Utilization == nil || *l.Utilization != 500.0/300 {
		t.Errorf("over capacity by the certain part alone: %+v, want 500 of 300", l)
	}
	if latency.State != core.AssessmentStateAssessed {
		t.Errorf("latency = %+v, want assessed as saturated", latency)
	}

	l, latency = run(1000) // 500 or 600 of 1000
	if l.OfferedRPS != 500 || l.Utilization != nil || !strings.Contains(l.NotAssessableReason, "from-app") {
		t.Errorf("within capacity: %+v, want 500 certain and no utilisation, naming the undecided journey", l)
	}
	wantNA(t, "latency of the journey that flows", latency, "the load on db", "from-app")
}
