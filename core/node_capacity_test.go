package core_test

// One declared capacity drives both the surviving-capacity figure and utilisation, a value declared for one
// component wins over its type's, and anything undeclared stays unknown.

import (
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

func loadsByID(loads []core.ComponentLoad) map[string]core.ComponentLoad {
	out := map[string]core.ComponentLoad{}
	for _, l := range loads {
		out[l.NodeID] = l
	}
	return out
}

func appToDB(peak float64) core.DeclaredJourney {
	return core.DeclaredJourney{ID: "j1", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432, PeakRPS: floatPtr(peak), SteadyRPS: floatPtr(peak / 2)}
}

func TestAppNodeRPS_DrivesBothSurvivingCapacityAndUtilisation(t *testing.T) {
	for _, tier := range []core.NodeType{core.NodeTypeCompute, core.NodeTypeContainerWorkload} {
		ir := buildFlowTestIR(true, true)
		for i := range ir.Nodes {
			if ir.Nodes[i].ID == "app" {
				ir.Nodes[i].Type = tier
			}
		}
		w := core.Workload{Journeys: []core.DeclaredJourney{appToDB(100)}, Capacity: map[string]float64{"app_node_rps": 400}}

		resp := openservices.Simulate(ir, w, nil, syntheticProv())
		if resp.Capacity.State != core.AssessmentStateAssessed || resp.Capacity.Value != 400.0 {
			t.Errorf("%s: surviving capacity = %+v, want an assessed 400", tier, resp.Capacity)
		}
		app := loadsByID(resp.Load)["app"]
		if app.Utilization == nil || *app.Utilization != 0.25 {
			t.Errorf("%s: utilisation = %v, want 0.25 (100 of 400)", tier, app.Utilization)
		}
	}
}

// The app-tier key says nothing about a database.
func TestAppNodeRPS_NeverStandsInForAnotherTier(t *testing.T) {
	w := core.Workload{Journeys: []core.DeclaredJourney{appToDB(100)}, Capacity: map[string]float64{"app_node_rps": 400}}
	db := loadsByID(openservices.ComputeComponentLoad(buildFlowTestIR(true, true), w, nil))["db"]
	if db.Utilization != nil || !strings.Contains(db.NotAssessableReason, "managed_database_rps") {
		t.Fatalf("db = %+v, want no utilisation and a reason naming managed_database_rps", db)
	}
}

func TestCapacityResolutionOrder(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	cases := []struct {
		name string
		w    core.Workload
		want float64
	}{
		{"component value first", core.Workload{NodeCapacityRPS: map[string]float64{"app": 50}, Capacity: map[string]float64{"compute_rps": 200, "app_node_rps": 400}}, 50},
		{"then the type", core.Workload{NodeCapacityRPS: map[string]float64{"db": 50}, Capacity: map[string]float64{"compute_rps": 200, "app_node_rps": 400}}, 200},
		{"then app_node_rps", core.Workload{Capacity: map[string]float64{"app_node_rps": 400}}, 400},
	}
	for _, c := range cases {
		c.w.Journeys = []core.DeclaredJourney{appToDB(100)}
		app := loadsByID(openservices.ComputeComponentLoad(ir, c.w, nil))["app"]
		if app.Capacity == nil || *app.Capacity != c.want {
			t.Errorf("%s: capacity = %v, want %v", c.name, app.Capacity, c.want)
		}
		if got := openservices.Simulate(ir, c.w, nil, syntheticProv()).Capacity.Value; got != c.want {
			t.Errorf("%s: surviving capacity = %v, want the same %v", c.name, got, c.want)
		}
	}
}

func twoDatabaseIR() *core.IR {
	ir := buildFlowTestIR(true, true)
	prov := syntheticProv()
	ir.Nodes = append(ir.Nodes, rtCapable("db2", core.NodeTypeManagedDatabase, core.CapabilityFailureSimulation))
	ir.Edges = append(ir.Edges,
		core.Edge{ID: "db2-subnet", Type: core.EdgeTypeContainedIn, From: "db2", To: "subnetB", Resolution: core.ResolutionKnown, Provenance: prov},
		core.Edge{ID: "db2-sg", Type: core.EdgeTypeDependsOn, From: "db2", To: "sgDb", Resolution: core.ResolutionKnown, Provenance: prov},
	)
	return ir
}

func TestTwoDatabases_CanHaveDifferentCapacities(t *testing.T) {
	second := appToDB(100)
	second.ID, second.Path = "j2", []string{"app", "db2"}
	w := core.Workload{
		Journeys:        []core.DeclaredJourney{appToDB(100), second},
		Capacity:        map[string]float64{"compute_rps": 1000, "managed_database_rps": 500},
		NodeCapacityRPS: map[string]float64{"db2": 80},
	}
	loads := loadsByID(openservices.ComputeComponentLoad(twoDatabaseIR(), w, nil))
	if u := loads["db"].Utilization; u == nil || *u != 0.2 {
		t.Errorf("db utilisation = %v, want 0.2 (100 of the type's 500)", u)
	}
	if u := loads["db2"].Utilization; u == nil || *u != 1.25 {
		t.Errorf("db2 utilisation = %v, want 1.25 (100 of its own 80)", u)
	}

	// The latency estimate names the value each one was computed from.
	names := map[string]float64{}
	for _, jl := range openservices.ComputeDegradedLatency(twoDatabaseIR(), w, nil, syntheticProv()) {
		est, ok := jl.Result.Value.(core.JourneyLatencyEstimate)
		if !ok {
			t.Fatalf("latency of %s = %+v, want an estimate", jl.JourneyID, jl.Result)
		}
		for _, in := range est.Inputs {
			names[in.Name] = in.Value
		}
	}
	if names["Workload.Capacity[managed_database_rps]"] != 500 || names["Workload.NodeCapacityRPS[db2]"] != 80 {
		t.Errorf("latency inputs = %v, want the type's 500 and db2's own 80 under different names", names)
	}
}

func TestServiceTimeSCV_StillAppliesToAComponentWithItsOwnCapacity(t *testing.T) {
	w := core.Workload{
		Journeys:        []core.DeclaredJourney{appToDB(50)},
		Capacity:        map[string]float64{"app_node_rps": 200},
		NodeCapacityRPS: map[string]float64{"db": 100},
		ServiceTimeSCV:  map[string]float64{"managed_database_rps": 0, "app_node_rps": 0.5},
	}
	est := openservices.ComputeDegradedLatency(buildFlowTestIR(true, true), w, nil, syntheticProv())[0].Result.Value.(core.JourneyLatencyEstimate)
	for _, c := range est.Components {
		if !c.SCVDeclared {
			t.Errorf("%s: SCVDeclared = false, want the declared variation used", c.NodeID)
		}
	}
}

func TestReadiness_AcceptsTheSameCapacityAsLoad(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	w := core.Workload{Capacity: map[string]float64{"app_node_rps": 400}, NodeCapacityRPS: map[string]float64{"db": 100}}
	if env := core.EvaluateJourneyLoadReadiness(ir, w, appToDB(10), syntheticProv()); env.State != core.AssessmentStateAssessed {
		t.Fatalf("readiness = %+v, want assessed", env)
	}
}

func TestSurvivingCapacity_SomeAppNodesUndeclared_NamesThem(t *testing.T) {
	ir := &core.IR{Nodes: []core.Node{syntheticNode("web-a", core.NodeTypeCompute), syntheticNode("web-b", core.NodeTypeCompute)}}
	w := core.Workload{NodeCapacityRPS: map[string]float64{"web-a": 100}}
	got := openservices.Simulate(ir, w, nil, syntheticProv()).Capacity
	if got.State != core.AssessmentStateNotAssessable || !strings.Contains(got.Reason, "web-b") || strings.Contains(got.Reason, "web-a") {
		t.Fatalf("capacity = %+v, want not assessable naming only web-b", got)
	}
	// With web-b gone, everything that survives has a declared value.
	got = openservices.Simulate(ir, w, []core.Fault{{Type: "node_loss", Target: "web-b"}}, syntheticProv()).Capacity
	if got.Value != 100.0 {
		t.Fatalf("capacity after losing web-b = %+v, want 100", got)
	}
}

func TestSurvivingCapacity_NothingDeclared_KeepsTheKnownReason(t *testing.T) {
	ir := &core.IR{Nodes: []core.Node{syntheticNode("web-a", core.NodeTypeCompute)}}
	got := openservices.Simulate(ir, core.Workload{Capacity: map[string]float64{"managed_database_rps": 10}}, nil, syntheticProv()).Capacity
	if got.State != core.AssessmentStateNotAssessable || !strings.HasPrefix(got.Reason, `capacity_unknown: "app_node_rps"`) {
		t.Fatalf("capacity = %+v, want capacity_unknown", got)
	}
}

// A version stored before zero was rejected may still carry it.
func TestStoredZeroCapacity_IsUnknownAndStaysEncodable(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	for _, bad := range []float64{0, -5} {
		w := core.Workload{Journeys: []core.DeclaredJourney{appToDB(100)}, Capacity: map[string]float64{"app_node_rps": bad, "managed_database_rps": bad}}
		resp := openservices.Simulate(ir, w, nil, syntheticProv())
		for _, l := range resp.Load {
			if l.Utilization != nil || l.Capacity != nil || !strings.Contains(l.NotAssessableReason, "greater than 0") {
				t.Errorf("capacity %v: %+v, want unknown with the reason", bad, l)
			}
		}
		if len(resp.Load) != 2 {
			t.Errorf("capacity %v: %d load entries, want both components listed", bad, len(resp.Load))
		}
		if resp.Capacity.State != core.AssessmentStateNotAssessable {
			t.Errorf("capacity %v: surviving capacity = %+v, want not assessable", bad, resp.Capacity)
		}
	}
}

func TestLoad_ListsUnknownCapacityAfterAssessed_NeverNull(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	w := core.Workload{Journeys: []core.DeclaredJourney{appToDB(800)}, Capacity: map[string]float64{"managed_database_rps": 1000}}
	load := openservices.Simulate(ir, w, nil, syntheticProv()).Load
	if len(load) != 2 || load[0].NodeID != "db" || load[1].NodeID != "app" {
		t.Fatalf("load = %+v, want db (assessed) then app (unknown)", load)
	}
	if load[1].OfferedRPS != 800 || load[1].Capacity != nil || load[1].Utilization != nil || load[1].NotAssessableReason == "" {
		t.Errorf("app = %+v, want 800 arriving with an unknown capacity and a reason", load[1])
	}
	if core.RankBottlenecks(nil) == nil {
		t.Error("RankBottlenecks(nil) = nil, want an empty list")
	}
}

// flowTestIRWithUncheckedNode adds a component whose requests this engine cannot check.
func flowTestIRWithUncheckedNode() *core.IR {
	ir := twoDatabaseIR()
	ir.Nodes = append(ir.Nodes, rt("unchecked", core.NodeTypeCompute))
	return ir
}

func TestLoad_TrafficThatCouldNotBeFollowed_NeverReadsAsWithinCapacity(t *testing.T) {
	stopped := appToDB(900)
	stopped.ID, stopped.Path = "stopped", []string{"app", "unchecked", "db"}
	w := core.Workload{
		Journeys: []core.DeclaredJourney{appToDB(100), stopped},
		Capacity: map[string]float64{"compute_rps": 5000, "managed_database_rps": 500},
	}
	loads := loadsByID(openservices.ComputeComponentLoad(flowTestIRWithUncheckedNode(), w, nil))
	db := loads["db"]
	if db.Utilization != nil || db.Capacity == nil || db.OfferedRPS != 100 {
		t.Fatalf("db = %+v, want at least 100 arriving, a known capacity and no utilisation", db)
	}
	if !strings.Contains(db.NotAssessableReason, "stopped") {
		t.Errorf("reason = %q, want it to name the journey that could not be followed", db.NotAssessableReason)
	}
	if app := loads["app"]; app.Utilization == nil || *app.Utilization != 0.2 {
		t.Errorf("app = %+v, want 1000 of 5000: everything reaches the start", app)
	}
	if _, ok := loads["unchecked"]; ok {
		t.Error("a component with no confirmed load must not be listed with a load of 0")
	}

	// Already over capacity from confirmed traffic alone: unknown extra traffic cannot fix that.
	w.Capacity["managed_database_rps"] = 50
	if db := loadsByID(openservices.ComputeComponentLoad(flowTestIRWithUncheckedNode(), w, nil))["db"]; db.Utilization == nil || *db.Utilization != 2 {
		t.Errorf("db = %+v, want 200%% from the confirmed 100 alone", db)
	}
}

func TestLoad_BlockedTrafficIsNotUncertain(t *testing.T) {
	blocked := appToDB(900)
	blocked.ID, blocked.Port = "blocked", 9999
	w := core.Workload{
		Journeys: []core.DeclaredJourney{appToDB(100), blocked},
		Capacity: map[string]float64{"compute_rps": 5000, "managed_database_rps": 500},
	}
	if db := loadsByID(openservices.ComputeComponentLoad(buildFlowTestIR(true, true), w, nil))["db"]; db.Utilization == nil || *db.Utilization != 0.2 {
		t.Fatalf("db = %+v, want 0.2: a refused request adds no load", db)
	}
}

// Half the members of a group could not be checked, so the split between them is unknown.
func TestLoad_UncheckedParallelMember_LeavesTheSplitUnknown(t *testing.T) {
	j := appToDB(300)
	j.Path = []string{"app", "db|unchecked"}
	w := core.Workload{Journeys: []core.DeclaredJourney{j}, Capacity: map[string]float64{"compute_rps": 1000, "managed_database_rps": 200}}
	db := loadsByID(openservices.ComputeComponentLoad(flowTestIRWithUncheckedNode(), w, nil))["db"]
	if db.Utilization != nil || db.OfferedRPS != 150 {
		t.Fatalf("db = %+v, want at least 150 (an even split) and no utilisation: it could be 150 or 300 of 200", db)
	}
}

// Only the members that could not be checked share the uncertainty; one that is refused takes no part.
func TestLoad_ARefusedParallelMemberTakesNoShare(t *testing.T) {
	ir := flowTestIRWithUncheckedNode()
	ir.Nodes = append(ir.Nodes, rtCapable("refused", core.NodeTypeManagedDatabase, core.CapabilityFailureSimulation))
	prov := syntheticProv()
	ir.Edges = append(ir.Edges, core.Edge{ID: "refused-subnet", Type: core.EdgeTypeContainedIn, From: "refused", To: "subnetB", Resolution: core.ResolutionKnown, Provenance: prov},
		core.Edge{ID: "refused-sg", Type: core.EdgeTypeDependsOn, From: "refused", To: "sgApp", Resolution: core.ResolutionKnown, Provenance: prov})
	j := appToDB(300)
	j.Path = []string{"app", "db|refused|unchecked"}
	for _, h := range openservices.ComputeJourneyFlow(ir, j, nil).Hops {
		if h.To == "refused" && (h.Allowed || h.NotAssessable) {
			t.Fatalf("setup: %+v, want a refused hop", h)
		}
	}
	w := core.Workload{Journeys: []core.DeclaredJourney{j}, Capacity: map[string]float64{"compute_rps": 1000, "managed_database_rps": 120}}
	db := loadsByID(openservices.ComputeComponentLoad(ir, w, nil))["db"]
	if db.OfferedRPS != 150 || db.Utilization == nil || *db.Utilization != 1.25 {
		t.Fatalf("db = %+v, want at least 150 of 120: the split is between two members at most", db)
	}
}

// A deleted component takes no share either, so the one that is left carries all of it.
func TestLoad_ADeletedParallelMemberTakesNoShare(t *testing.T) {
	j := appToDB(150)
	j.Path = []string{"app|deleted", "db"}
	w := core.Workload{Journeys: []core.DeclaredJourney{j}, Capacity: map[string]float64{"app_node_rps": 100, "managed_database_rps": 1000}}
	app := loadsByID(openservices.ComputeComponentLoad(buildFlowTestIR(true, true), w, nil))["app"]
	if app.OfferedRPS != 150 || app.Utilization == nil || *app.Utilization != 1.5 || app.LoadDivisionNote != "" {
		t.Fatalf("app = %+v, want all 150 of 100", app)
	}
}

// Traffic that switches to a fallback path is not modelled, so what it lands on is never "within capacity".
func TestLoad_FallbackTrafficLeavesItsPathUnknown(t *testing.T) {
	rerouted := appToDB(900)
	rerouted.ID, rerouted.Path = "rerouted", []string{"app", "db2"}
	rerouted.Fallback = &core.JourneyFallback{Description: "use the other database", Path: []string{"app", "db"}}
	w := core.Workload{Journeys: []core.DeclaredJourney{appToDB(100), rerouted}, Capacity: map[string]float64{"compute_rps": 5000, "managed_database_rps": 1000}}

	healthy := loadsByID(openservices.ComputeComponentLoad(twoDatabaseIR(), w, nil))["db"]
	if healthy.Utilization == nil || *healthy.Utilization != 0.1 {
		t.Errorf("no fault: db = %+v, want 0.1: the fallback is not in use", healthy)
	}
	loads := loadsByID(openservices.ComputeComponentLoad(twoDatabaseIR(), w, map[string]bool{"db2": true}))
	if db := loads["db"]; db.Utilization != nil || db.OfferedRPS != 100 || !strings.Contains(db.NotAssessableReason, "rerouted") {
		t.Errorf("db2 lost: db = %+v, want at least 100 arriving and no utilisation", db)
	}
	if app := loads["app"]; app.Utilization == nil || *app.Utilization != 0.2 {
		t.Errorf("db2 lost: app = %+v, want 1000 of 5000: it is on both paths and counted once", app)
	}
}

func TestSurvivingCapacity_NoAppTierInTheDesign_IsNotZero(t *testing.T) {
	w := core.Workload{Capacity: map[string]float64{"app_node_rps": 100}}
	ir := &core.IR{Nodes: []core.Node{syntheticNode("db", core.NodeTypeManagedDatabase)}}
	if got := openservices.Simulate(ir, w, nil, syntheticProv()).Capacity; got.State != core.AssessmentStateNotAssessable {
		t.Errorf("capacity = %+v, want not assessable: there is no compute or container component", got)
	}
	// Losing the only one there is really does leave nothing.
	ir.Nodes = append(ir.Nodes, syntheticNode("web", core.NodeTypeCompute))
	if got := openservices.Simulate(ir, w, []core.Fault{{Type: "node_loss", Target: "web"}}, syntheticProv()).Capacity; got.Value != 0.0 {
		t.Errorf("capacity after losing web = %+v, want 0", got)
	}
}
