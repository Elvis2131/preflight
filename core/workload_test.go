package core_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

func minimalWorkload() core.Workload {
	return core.Workload{SchemaVersion: "1.7.0", Name: "w", Regions: []string{"eu-west-1"}}
}

func TestWorkload_NameAndRegionAreEnough(t *testing.T) {
	if err := minimalWorkload().Validate(); err != nil {
		t.Fatalf("a workload with only a name and a region must be accepted: %v", err)
	}
	noName, noRegion := minimalWorkload(), minimalWorkload()
	noName.Name, noRegion.Regions = "", nil
	for _, w := range []core.Workload{noName, noRegion} {
		if w.Validate() == nil {
			t.Errorf("%+v was accepted, want the missing name or region rejected", w)
		}
	}
}

func TestWorkload_RejectsNumbersNoCheckCanUse(t *testing.T) {
	journey := core.DeclaredJourney{ID: "j", Name: "j", Path: []string{"a", "b"}, Protocol: "tcp", Port: 443, Criticality: "tier1"}
	cases := map[string]struct {
		set  func(*core.Workload)
		want []string
	}{
		"zero capacity":           {func(w *core.Workload) { w.Capacity = map[string]float64{"app_node_rps": 0} }, []string{"app_node_rps", "greater than 0", "leave it out"}},
		"negative capacity":       {func(w *core.Workload) { w.Capacity = map[string]float64{"app_node_rps": -5} }, []string{"app_node_rps", "greater than 0", "-5"}},
		"infinite capacity":       {func(w *core.Workload) { w.Capacity = map[string]float64{"app_node_rps": math.Inf(1)} }, []string{"app_node_rps"}},
		"capacity not a number":   {func(w *core.Workload) { w.Capacity = map[string]float64{"app_node_rps": math.NaN()} }, []string{"app_node_rps"}},
		"zero component capacity": {func(w *core.Workload) { w.NodeCapacityRPS = map[string]float64{"db": 0} }, []string{"node_capacity_rps", "db", "greater than 0"}},
		"first bad key by name":   {func(w *core.Workload) { w.Capacity = map[string]float64{"b": 0, "a": 0, "c": 0} }, []string{`"a"`}},
		"negative peak":           {func(w *core.Workload) { j := journey; j.PeakRPS = floatPtr(-1); w.Journeys = []core.DeclaredJourney{j} }, []string{"peak_rps", "0 or more"}},
		"negative steady": {func(w *core.Workload) {
			j := journey
			j.SteadyRPS = floatPtr(-1)
			w.Journeys = []core.DeclaredJourney{j}
		}, []string{"steady_rps"}},
		"infinite payload": {func(w *core.Workload) {
			j := journey
			j.AvgRequestBytes = floatPtr(math.Inf(1))
			w.Journeys = []core.DeclaredJourney{j}
		}, []string{"avg_request_bytes"}},
		"infinite service time": {func(w *core.Workload) { w.ServiceTimeMS = map[string]float64{"a": math.Inf(1)} }, []string{"service_time_ms"}},
		"negative payload": {func(w *core.Workload) {
			j := journey
			j.AvgResponseBytes = floatPtr(-1)
			w.Journeys = []core.DeclaredJourney{j}
		}, []string{"avg_response_bytes", "0 or more"}},
		"negative service time": {func(w *core.Workload) { w.ServiceTimeMS = map[string]float64{"a": -1} }, []string{"service_time_ms", "0 or more"}},
		"a rate too large to add up": {func(w *core.Workload) {
			j := journey
			j.PeakRPS = floatPtr(1.7e308)
			w.Journeys = []core.DeclaredJourney{j}
		}, []string{"peak_rps", "too large"}},
		"a capacity too large to add up":    {func(w *core.Workload) { w.Capacity = map[string]float64{"app_node_rps": 1.7e308} }, []string{"app_node_rps", "too large"}},
		"a capacity too small to divide by": {func(w *core.Workload) { w.NodeCapacityRPS = map[string]float64{"db": 1e-320} }, []string{"db", "too small"}},
		"infinite target": {func(w *core.Workload) {
			w.Requirements = []core.Requirement{{ID: "x", Value: math.Inf(1), Priority: "hard"}}
		}, []string{`"x"`}},
		"negative data-loss limit": {func(w *core.Workload) {
			w.Requirements = []core.Requirement{{ID: "rpo_seconds", Value: -5, Priority: "hard"}}
		}, []string{"rpo_seconds", "0 or more"}},
	}
	for name, c := range cases {
		w := minimalWorkload()
		c.set(&w)
		err := w.Validate()
		if err == nil {
			t.Errorf("%s: accepted, want an error", name)
			continue
		}
		for _, want := range c.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error %q does not mention %q", name, err, want)
			}
		}
	}

	ok := minimalWorkload()
	ok.Capacity, ok.NodeCapacityRPS = map[string]float64{"app_node_rps": 0.5}, map[string]float64{"db": 1}
	idle := journey
	idle.PeakRPS, idle.SteadyRPS = floatPtr(0), floatPtr(0)
	ok.Journeys = []core.DeclaredJourney{idle}
	if err := ok.Validate(); err != nil {
		t.Errorf("small capacities and an idle journey must be accepted: %v", err)
	}
}

// A step that names nothing used to pass validation and then stop the whole assessment.
func TestWorkload_RejectsAPathStepThatNamesNothing(t *testing.T) {
	for _, step := range []string{"|", " ", " | "} {
		for name, set := range map[string]func(*core.DeclaredJourney){
			"path":  func(j *core.DeclaredJourney) { j.Path = []string{"a", step} },
			"start": func(j *core.DeclaredJourney) { j.Path = []string{step, "b"} },
			"fallback": func(j *core.DeclaredJourney) {
				j.Fallback = &core.JourneyFallback{Description: "d", Path: []string{"a", step}}
			},
		} {
			j := core.DeclaredJourney{ID: "checkout", Name: "j", Path: []string{"a", "b"}, Protocol: "tcp", Port: 443, Criticality: "tier1"}
			set(&j)
			w := minimalWorkload()
			w.Journeys = []core.DeclaredJourney{j}
			if err := w.Validate(); err == nil || !strings.Contains(err.Error(), "checkout") {
				t.Errorf("%s step %q: error = %v, want it refused by journey name", name, step, err)
			}
		}
	}
}

// The largest and smallest numbers that are accepted still give an answer that can be sent.
func TestWorkload_EveryAcceptedNumberGivesAnEncodableAnswer(t *testing.T) {
	j := appToDB(1e15)
	j.Name, j.Criticality, j.SteadyRPS = "j", "tier1", floatPtr(1e15)
	j.AvgRequestBytes, j.AvgResponseBytes = floatPtr(1e15), floatPtr(1e15)
	for _, capacity := range []float64{1e-9, 1e15} {
		w := minimalWorkload()
		w.Capacity = map[string]float64{"app_node_rps": capacity, "managed_database_rps": 1e15}
		w.ServiceTimeSCV = map[string]float64{"managed_database_rps": 1e15}
		w.Journeys = []core.DeclaredJourney{j, j}
		if err := w.Validate(); err != nil {
			t.Fatal(err)
		}
		ir := buildFlowTestIR(true, true)
		if _, err := json.Marshal(openservices.Simulate(ir, w, nil, syntheticProv())); err != nil {
			t.Errorf("capacity %v: simulate: %v", capacity, err)
		}
		if _, err := json.Marshal(openservices.ComputeUsageBasedCost(ir, w, core.PriceTable{}, nil)); err != nil {
			t.Errorf("capacity %v: usage cost: %v", capacity, err)
		}
	}
}

func TestWorkload_RankIsOptionalForAPreferenceAndRefusedOnAHardRequirement(t *testing.T) {
	w := minimalWorkload()
	w.Requirements = []core.Requirement{{ID: "rpo_seconds", Value: 5, Priority: core.PriorityPreference}}
	if err := w.Validate(); err != nil {
		t.Errorf("a preference with no rank was rejected: %v", err)
	}
	rank := 1
	w.Requirements = []core.Requirement{{ID: "rpo_seconds", Value: 5, Priority: core.PriorityHard, Rank: &rank}}
	if w.Validate() == nil {
		t.Error("a hard requirement with a rank was accepted")
	}
}

// Nothing reads a journey's own criticality, so not stating it must not stop its traffic being checked.
func TestWorkload_AJourneyNeedsNoCriticality(t *testing.T) {
	w := minimalWorkload()
	w.Journeys = []core.DeclaredJourney{{ID: "j", Name: "J", Path: []string{"a", "b"}, Protocol: "tcp", Port: 443}}
	if err := w.Validate(); err != nil {
		t.Fatalf("a journey with no criticality was refused: %v", err)
	}
	if buf, err := json.Marshal(w.Journeys[0]); err != nil || strings.Contains(string(buf), "criticality") {
		t.Errorf("got %s (%v), want an unstated criticality to stay absent", buf, err)
	}
	w.Journeys[0].Port = 0
	if w.Validate() == nil {
		t.Error("a journey with no port was accepted")
	}
}

func TestWorkload_ValidateAgainst_NamesTheUnknownComponent(t *testing.T) {
	ir := &core.IR{Nodes: []core.Node{syntheticNode("db", core.NodeTypeManagedDatabase)}}
	w := minimalWorkload()
	w.NodeCapacityRPS = map[string]float64{"db": 100}
	if err := w.ValidateAgainst(ir); err != nil {
		t.Errorf("a real component was refused: %v", err)
	}
	w.NodeCapacityRPS["dbb"] = 100
	if err := w.ValidateAgainst(ir); err == nil || !strings.Contains(err.Error(), "dbb") {
		t.Errorf("error = %v, want it to name dbb", err)
	}
}

// What was not declared stays absent when a workload is stored and read back; an empty list stays a list.
func TestWorkload_JSONKeepsUndeclaredFieldsAbsent(t *testing.T) {
	w := minimalWorkload()
	w.Requirements = []core.Requirement{}
	buf, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"schema_version":"1.7.0","name":"w","regions":["eu-west-1"],"requirements":[]}`; string(buf) != want {
		t.Errorf("got %s\nwant %s", buf, want)
	}
}

func TestUnstatedCriticality_ImpactIsNotAssessable(t *testing.T) {
	impact := core.DeriveImpact(3, "", syntheticProv()).ToEnvelope()
	if impact.State != core.AssessmentStateNotAssessable || !strings.Contains(impact.Reason, "not declared") {
		t.Fatalf("impact = %+v, want not assessable because criticality is not declared", impact)
	}
}
