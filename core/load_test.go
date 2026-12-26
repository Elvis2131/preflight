package core_test

// PC-126: ComputeComponentLoad/RankBottlenecks/BuildLoadFindings' own tests, against
// the same hand-built synthetic architecture core/journey_flow_test.go established
// (real per-property behavior needs a scenario built to exercise it).

import (
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

func TestComputeComponentLoad_HandVerified_SingleJourney(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	workload := core.Workload{
		Journeys: []core.DeclaredJourney{
			{ID: "j1", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432, PeakRPS: floatPtr(100)},
		},
		Capacity: map[string]float64{
			core.JourneyCapacityKey(core.NodeTypeCompute):         200,
			core.JourneyCapacityKey(core.NodeTypeManagedDatabase): 150,
		},
	}
	loads := openservices.ComputeComponentLoad(ir, workload, nil)

	byID := map[string]core.ComponentLoad{}
	for _, l := range loads {
		byID[l.NodeID] = l
	}

	app, ok := byID["app"]
	if !ok || app.OfferedRPS != 100 {
		t.Fatalf("app: got %+v, want OfferedRPS=100", app)
	}
	if app.Utilization == nil || *app.Utilization != 0.5 {
		t.Errorf("app: Utilization = %v, want 0.5 (100/200, hand-verified)", app.Utilization)
	}

	db, ok := byID["db"]
	if !ok || db.OfferedRPS != 100 {
		t.Fatalf("db: got %+v, want OfferedRPS=100", db)
	}
	wantUtil := 100.0 / 150.0
	if db.Utilization == nil || *db.Utilization != wantUtil {
		t.Errorf("db: Utilization = %v, want %v (100/150, hand-verified)", db.Utilization, wantUtil)
	}
}

func TestComputeComponentLoad_SumsAcrossMultipleJourneys(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	workload := core.Workload{
		Journeys: []core.DeclaredJourney{
			{ID: "j1", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432, PeakRPS: floatPtr(100)},
			{ID: "j2", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432, PeakRPS: floatPtr(50)},
		},
		Capacity: map[string]float64{
			core.JourneyCapacityKey(core.NodeTypeCompute):         500,
			core.JourneyCapacityKey(core.NodeTypeManagedDatabase): 500,
		},
	}
	loads := openservices.ComputeComponentLoad(ir, workload, nil)
	for _, l := range loads {
		if l.NodeID == "db" && l.OfferedRPS != 150 {
			t.Errorf("db: OfferedRPS = %v, want 150 (100+50, hand-verified sum across two journeys)", l.OfferedRPS)
		}
	}
}

func TestComputeComponentLoad_MissingCapacity_NotAssessable(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	workload := core.Workload{
		Journeys: []core.DeclaredJourney{
			{ID: "j1", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432, PeakRPS: floatPtr(100)},
		},
		// No declared capacity at all.
	}
	loads := openservices.ComputeComponentLoad(ir, workload, nil)
	for _, l := range loads {
		if l.Utilization != nil {
			t.Errorf("%s: Utilization = %v, want nil (no declared capacity)", l.NodeID, l.Utilization)
		}
		if l.NotAssessableReason == "" {
			t.Errorf("%s: NotAssessableReason is empty, want a reason naming the missing capacity key", l.NodeID)
		}
	}
}

func TestComputeComponentLoad_JourneyMissingPeakRPS_ContributesNoLoad(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	workload := core.Workload{
		Journeys: []core.DeclaredJourney{
			{ID: "j1", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432}, // no PeakRPS
		},
		Capacity: map[string]float64{
			core.JourneyCapacityKey(core.NodeTypeCompute):         500,
			core.JourneyCapacityKey(core.NodeTypeManagedDatabase): 500,
		},
	}
	loads := openservices.ComputeComponentLoad(ir, workload, nil)
	if len(loads) != 0 {
		t.Fatalf("got %+v, want no components at all — a journey with no declared peak_rps must never contribute a guessed load", loads)
	}
}

func TestComputeComponentLoad_BlockedHop_ContributesNoLoadPastTheBlock(t *testing.T) {
	ir := buildFlowTestIR(false, true) // SG denies app->db
	workload := core.Workload{
		Journeys: []core.DeclaredJourney{
			{ID: "j1", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432, PeakRPS: floatPtr(100)},
		},
		Capacity: map[string]float64{
			core.JourneyCapacityKey(core.NodeTypeCompute):         500,
			core.JourneyCapacityKey(core.NodeTypeManagedDatabase): 500,
		},
	}
	loads := openservices.ComputeComponentLoad(ir, workload, nil)
	for _, l := range loads {
		if l.NodeID == "db" {
			t.Fatalf("db must not receive any load — the only hop reaching it is blocked by SG, got %+v", l)
		}
	}
}

// TestComputeComponentLoad_FaultRecompute_HandVerified is PC-126's own acceptance
// criterion: "Under AZ loss, recomputed utilisation matches a hand-worked expected
// result."
func TestComputeComponentLoad_FaultRecompute_HandVerified(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	workload := core.Workload{
		Journeys: []core.DeclaredJourney{
			{ID: "j1", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432, PeakRPS: floatPtr(100)},
		},
		Capacity: map[string]float64{
			core.JourneyCapacityKey(core.NodeTypeCompute):         500,
			core.JourneyCapacityKey(core.NodeTypeManagedDatabase): 500,
		},
	}

	before := openservices.ComputeComponentLoad(ir, workload, nil)
	var dbBefore *core.ComponentLoad
	for i := range before {
		if before[i].NodeID == "db" {
			dbBefore = &before[i]
		}
	}
	if dbBefore == nil || dbBefore.OfferedRPS != 100 {
		t.Fatalf("before the fault: got %+v, want db offered 100", dbBefore)
	}

	// db's own subnet is killed — the journey can no longer reach it at all.
	after := openservices.ComputeComponentLoad(ir, workload, map[string]bool{"db": true})
	for _, l := range after {
		if l.NodeID == "db" {
			t.Fatalf("db is in the killed set — it must not appear in the load report at all (a dead component has no utilisation), got %+v", l)
		}
	}
}

func TestRankBottlenecks_AssessedDescendingThenUnassessed(t *testing.T) {
	loads := []core.ComponentLoad{
		{NodeID: "low", Utilization: floatPtr(0.2)},
		{NodeID: "high", Utilization: floatPtr(1.5)},
		{NodeID: "unassessed"}, // nil Utilization
		{NodeID: "mid", Utilization: floatPtr(0.8)},
		{NodeID: "unassessed-too"},
	}
	ranked := core.RankBottlenecks(loads)
	var got []string
	for _, l := range ranked {
		got = append(got, l.NodeID)
	}
	want := "high,mid,low,unassessed,unassessed-too"
	if strings.Join(got, ",") != want {
		t.Fatalf("got order %v, want %s (descending utilisation, then the ones that could not be assessed)", got, want)
	}
}

func TestBuildLoadFindings_OverCapacity_Unsatisfied(t *testing.T) {
	prov := core.NewProvenance(core.KindDerived, "test")
	loads := []core.ComponentLoad{
		{NodeID: "db", OfferedRPS: 200, Capacity: floatPtr(100), Utilization: floatPtr(2.0)},
	}
	findings := core.BuildLoadFindings(loads, prov)
	if len(findings) != 1 {
		t.Fatalf("got %d findings, want 1", len(findings))
	}
	status, _ := findings[0].Outcome.Value.(string)
	if status != "unsatisfied" {
		t.Errorf("status = %q, want unsatisfied (200 rps offered against 100 declared capacity)", status)
	}
}

func TestBuildLoadFindings_WithinCapacity_Satisfied(t *testing.T) {
	prov := core.NewProvenance(core.KindDerived, "test")
	loads := []core.ComponentLoad{
		{NodeID: "db", OfferedRPS: 50, Capacity: floatPtr(100), Utilization: floatPtr(0.5)},
	}
	findings := core.BuildLoadFindings(loads, prov)
	status, _ := findings[0].Outcome.Value.(string)
	if status != "satisfied" {
		t.Errorf("status = %q, want satisfied", status)
	}
}

func TestBuildLoadFindings_NoCapacity_NotAssessable(t *testing.T) {
	prov := core.NewProvenance(core.KindDerived, "test")
	loads := []core.ComponentLoad{
		{NodeID: "db", OfferedRPS: 50, NotAssessableReason: "no declared capacity for node type \"managed_database\""},
	}
	findings := core.BuildLoadFindings(loads, prov)
	if findings[0].Outcome.State != core.AssessmentStateNotAssessable {
		t.Errorf("State = %v, want not_assessable", findings[0].Outcome.State)
	}
}

// A component whose traffic could not be followed is listed with an unknown load. Leaving it out reads as "no
// load reaches it".
func TestSimulate_ListsAComponentWhoseLoadIsUnknown(t *testing.T) {
	ir := buildTwoSubnetIR(true, true)
	for i := range ir.Nodes {
		if ir.Nodes[i].ID == "db" {
			ir.Nodes[i].RawAttributes = map[string]any{"capability_level": string(core.CapabilityConfiguration)}
		}
	}
	peak := 100.0
	w := core.Workload{
		Journeys: []core.DeclaredJourney{{ID: "web", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432, PeakRPS: &peak}},
		Capacity: map[string]float64{"managed_database_rps": 400},
	}
	res := openservices.Simulate(ir, w, nil, core.NewProvenance(core.KindDerived, "test"))
	if !res.FlowDetail[0].NotAssessable {
		t.Fatalf("flow = %+v, want not_assessable", res.FlowDetail[0])
	}
	for _, l := range res.Load {
		if l.NodeID != "db" {
			continue
		}
		if l.Utilization != nil || l.OfferedRPS != 0 || !strings.Contains(l.NotAssessableReason, "the load is unknown") || !strings.Contains(l.NotAssessableReason, "web") {
			t.Errorf("load on db = %+v, want an unknown load naming the journey", l)
		}
		if l.Capacity == nil || *l.Capacity != 400 {
			t.Errorf("capacity of db = %v, want the declared 400: only its load is unknown", l.Capacity)
		}
		return
	}
	t.Errorf("load = %+v, want db listed", res.Load)
}

// An undeclared capacity is not the only gap when more traffic may arrive than the figure given.
func TestSimulate_UnknownCapacityStillSaysThatMoreMayArrive(t *testing.T) {
	ir := buildTwoSubnetIR(true, true)
	for i := range ir.Nodes {
		if ir.Nodes[i].ID == "db" {
			ir.Nodes[i].RawAttributes = map[string]any{"capability_level": string(core.CapabilityConfiguration)}
		}
	}
	peak := 100.0
	w := core.Workload{Journeys: []core.DeclaredJourney{
		{ID: "web", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432, PeakRPS: &peak},
		{ID: "export", Path: []string{"db", "app"}, Protocol: "tcp", Port: 443, PeakRPS: &peak},
		{ID: "unrated", Path: []string{"db", "app"}, Protocol: "tcp", Port: 443},
	}}
	for _, l := range openservices.Simulate(ir, w, nil, core.NewProvenance(core.KindDerived, "test")).Load {
		if l.NodeID != "db" {
			continue
		}
		if l.OfferedRPS != 100 || l.Capacity != nil || l.Utilization != nil {
			t.Fatalf("load on db = %+v, want the 100 that start there and no capacity", l)
		}
		for _, want := range []string{"no capacity is declared for db", "More may arrive: ", `whether all the traffic of "web" reaches this component could not be checked`, `no peak rate is declared for "unrated"`} {
			if !strings.Contains(l.NotAssessableReason, want) {
				t.Errorf("reason %q does not say %q", l.NotAssessableReason, want)
			}
		}
		return
	}
	t.Error("db is not listed")
}
