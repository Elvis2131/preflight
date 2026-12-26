package core_test

import (
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

func TestLoadFindingsFor_OverloadFails_MissingCapacityIsUnknown(t *testing.T) {
	w := core.Workload{Journeys: []core.DeclaredJourney{appToDB(800)}, Capacity: map[string]float64{"managed_database_rps": 100}}
	byID := map[string]core.Finding{}
	for _, f := range openservices.LoadFindingsFor(buildFlowTestIR(true, true), w) {
		if err := f.Validate(); err != nil {
			t.Errorf("%s: %v", f.ID, err)
		}
		byID[f.ID] = f
	}
	if len(byID) != 2 {
		t.Fatalf("got %d findings, want one per component that receives traffic", len(byID))
	}
	db := byID["finding.load.bottleneck.db"]
	if db.Outcome.Value != "unsatisfied" || !strings.Contains(db.Evidence[0].Description, "800%") {
		t.Errorf("db = %+v, want unsatisfied at 800%%", db.Outcome)
	}
	app := byID["finding.load.bottleneck.app"]
	if app.Outcome.State != core.AssessmentStateNotAssessable || !strings.Contains(app.Outcome.Reason, "compute_rps") || !strings.Contains(app.Outcome.Reason, "800") {
		t.Errorf("app = %+v, want not assessable naming the load and the missing capacity", app.Outcome)
	}
}

func TestLoadFindingsFor_NoDeclaredTraffic_NoFindings(t *testing.T) {
	quiet := appToDB(1)
	quiet.PeakRPS = nil
	w := core.Workload{Journeys: []core.DeclaredJourney{quiet}, Capacity: map[string]float64{"app_node_rps": 100}}
	if fs := openservices.LoadFindingsFor(buildFlowTestIR(true, true), w); len(fs) != 0 {
		t.Fatalf("got %+v, want none: no peak rate is declared, so there is no load to compare", fs)
	}
}

// A journey with no declared peak rate adds an unknown amount, so what it shares is never "within capacity".
func TestLoadFindingsFor_AJourneyWithNoPeakRateLeavesTheTotalUnknown(t *testing.T) {
	uncounted := appToDB(1)
	uncounted.ID, uncounted.PeakRPS = "nightly", nil
	w := core.Workload{
		Journeys: []core.DeclaredJourney{appToDB(50), uncounted},
		Capacity: map[string]float64{"app_node_rps": 100, "managed_database_rps": 100},
	}
	ir := buildFlowTestIR(true, true)
	for _, f := range openservices.LoadFindingsFor(ir, w) {
		if f.Outcome.State != core.AssessmentStateNotAssessable || !strings.Contains(f.Outcome.Reason, "nightly") || !strings.Contains(f.Outcome.Reason, "at least 50.0") {
			t.Errorf("%s: %+v, want not assessable naming the 50 that is certain and the uncounted journey", f.ID, f.Outcome)
		}
	}

	// Already over capacity without it: more traffic cannot fix that, and the finding still says what it leaves out.
	w.Capacity = map[string]float64{"app_node_rps": 40, "managed_database_rps": 40}
	for _, f := range openservices.LoadFindingsFor(ir, w) {
		if f.Outcome.Value != "unsatisfied" || !strings.Contains(f.Evidence[0].Description, "nightly") {
			t.Errorf("%s: %v %q, want unsatisfied and the uncounted journey named", f.ID, f.Outcome.Value, f.Evidence[0].Description)
		}
	}

	// A declared 0 says the traffic is already counted elsewhere.
	w.Capacity = map[string]float64{"app_node_rps": 100, "managed_database_rps": 100}
	w.Journeys[1].PeakRPS = floatPtr(0)
	for _, f := range openservices.LoadFindingsFor(ir, w) {
		if f.Outcome.Value != "satisfied" {
			t.Errorf("%s: %+v, want satisfied: every rate is declared", f.ID, f.Outcome)
		}
	}

	// One that is refused before it gets there adds nothing.
	w.Journeys[1].PeakRPS, w.Journeys[1].Port = nil, 9999
	for _, f := range openservices.LoadFindingsFor(ir, w) {
		if f.ID == "finding.load.bottleneck.db" && f.Outcome.Value != "satisfied" {
			t.Errorf("db: %+v, want satisfied: the uncounted journey never reaches it", f.Outcome)
		}
	}
}

// A journey may still name a component that was deleted from the canvas, or a DNS record, which is looked up
// and never sent a request. Neither receives traffic.
func TestLoadFindingsFor_OnlyRealComponentsThatReceiveTraffic(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	record := syntheticNode("record", core.NodeTypeDNS)
	record.RawAttributes = map[string]any{"network_role": core.NetworkRoleNameResolution}
	ir.Nodes = append(ir.Nodes, record)
	for name, c := range map[string]struct {
		path []string
		want []string
	}{
		"deleted start":           {[]string{"deleted", "db"}, []string{"finding.load.bottleneck.db"}},
		"deleted end":             {[]string{"app", "deleted"}, []string{"finding.load.bottleneck.app"}},
		"deleted parallel member": {[]string{"app|deleted", "db"}, []string{"finding.load.bottleneck.app", "finding.load.bottleneck.db"}},
		"dns record":              {[]string{"app", "record", "db"}, []string{"finding.load.bottleneck.app", "finding.load.bottleneck.db"}},
	} {
		j := appToDB(80)
		j.Path = c.path
		w := core.Workload{Journeys: []core.DeclaredJourney{j}, Capacity: map[string]float64{"app_node_rps": 100, "managed_database_rps": 100}}
		var got []string
		for _, f := range openservices.LoadFindingsFor(ir, w) {
			got = append(got, f.ID)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: findings %v, want %v", name, got, c.want)
		}
	}

	// Whether traffic still arrives past a deleted component is not known, so what it adds is not known either.
	past := appToDB(900)
	past.ID, past.Path = "past", []string{"app", "deleted", "db"}
	for _, journeys := range [][]core.DeclaredJourney{{past}, {appToDB(10), past}} {
		w := core.Workload{Journeys: journeys, Capacity: map[string]float64{"app_node_rps": 1000, "managed_database_rps": 100}}
		found := false
		for _, f := range openservices.LoadFindingsFor(ir, w) {
			if f.ID == "finding.load.bottleneck.db" {
				found = f.Outcome.State == core.AssessmentStateNotAssessable && strings.Contains(f.Outcome.Reason, "past")
			}
		}
		if !found {
			t.Errorf("%d journeys: want db not assessable, naming the journey that goes through a deleted component", len(journeys))
		}
	}

	// The record needs no capacity, so it does not hold back the latency estimate either.
	j := appToDB(50)
	j.Path = []string{"app", "record", "db"}
	w := core.Workload{Journeys: []core.DeclaredJourney{j}, Capacity: map[string]float64{"app_node_rps": 100, "managed_database_rps": 100}}
	if l := openservices.ComputeDegradedLatency(ir, w, nil, syntheticProv())[0].Result; l.State != core.AssessmentStateAssessed {
		t.Errorf("latency through a DNS record = %+v, want an estimate", l)
	}
}

// Declared traffic that could not be followed may still arrive, so its load is reported as unknown, not left out.
func TestLoadFindingsFor_TrafficThatCouldNotBeFollowedIsReported(t *testing.T) {
	stopped := appToDB(900)
	stopped.ID, stopped.Path = "stopped", []string{"app", "unchecked", "db"}
	w := core.Workload{Journeys: []core.DeclaredJourney{stopped}, Capacity: map[string]float64{"compute_rps": 5000, "managed_database_rps": 100}}
	ir := flowTestIRWithUncheckedNode()
	var ids []string
	for _, f := range openservices.LoadFindingsFor(ir, w) {
		ids = append(ids, f.ID)
		if f.ID == "finding.load.bottleneck.app" {
			continue
		}
		if f.Outcome.State != core.AssessmentStateNotAssessable || !strings.Contains(f.Outcome.Reason, "stopped") || strings.Contains(f.Outcome.Reason, "0.0") {
			t.Errorf("%s: %+v, want not assessable naming the journey and no made-up load", f.ID, f.Outcome)
		}
	}
	if want := []string{"finding.load.bottleneck.app", "finding.load.bottleneck.db", "finding.load.bottleneck.unchecked"}; !slices.Equal(ids, want) {
		t.Errorf("findings %v, want %v", ids, want)
	}

	// Traffic that is refused does not arrive, so there is nothing to report past that point.
	w.Journeys[0].Path, w.Journeys[0].Port = []string{"app", "db"}, 9999
	if fs := openservices.LoadFindingsFor(ir, w); len(fs) != 1 {
		t.Errorf("refused: %d findings, want only the start of the journey", len(fs))
	}
}

func TestLoadFindingsFor_StatesTheEvenSplitWhereItWasUsed(t *testing.T) {
	j := appToDB(300)
	j.Path = []string{"app|app2|app3", "db"}
	w := core.Workload{Journeys: []core.DeclaredJourney{j}, Capacity: map[string]float64{"app_node_rps": 100, "managed_database_rps": 500}}
	for _, f := range openservices.LoadFindingsFor(addParallelAppReplicas(buildFlowTestIR(true, true)), w) {
		split := strings.Contains(f.Evidence[0].Description, core.LoadDivisionAssumption)
		if want := f.ID != "finding.load.bottleneck.db"; split != want {
			t.Errorf("%s: mentions the even split = %v, want %v", f.ID, split, want)
		}
	}
}
