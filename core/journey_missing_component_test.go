package core_test

import (
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

// A journey that names a component the design does not have is a gap in the declaration. Nothing in the
// design refuses that traffic, so it is not_assessable and never "blocked".

func notInDesign(t *testing.T, flow core.JourneyFlowResult, id string) {
	t.Helper()
	if flow.Flows || !flow.NotAssessable {
		t.Errorf("flows=%v not_assessable=%v (%s), want not_assessable", flow.Flows, flow.NotAssessable, flow.BlockedReason)
	}
	if !strings.Contains(flow.BlockedReason, id+" is not in the design") {
		t.Errorf("reason %q does not say that %s is not in the design", flow.BlockedReason, id)
	}
}

func TestJourney_NamesAComponentTheDesignDoesNotHave_NotAssessable(t *testing.T) {
	ir := buildTwoSubnetIR(true, true)
	for name, path := range map[string][]string{
		"as the end":                    {"app", "gone"},
		"as the start":                  {"gone", "db"},
		"in the middle":                 {"app", "gone", "db"},
		"as the start, to the internet": {"gone", core.JourneyInternetSentinel},
		"as the first after internet":   {core.JourneyInternetSentinel, "gone"},
		"every member of a position":    {"app", "gone|gone2"},
	} {
		t.Run(name, func(t *testing.T) {
			j := core.DeclaredJourney{ID: "j", Path: path, Protocol: "tcp", Port: 5432}
			notInDesign(t, openservices.ComputeJourneyFlow(ir, j, nil), "gone")
		})
	}
}

func TestJourney_MissingFallbackComponent_IsNotAWorkingFallback(t *testing.T) {
	ir := buildTwoSubnetIR(true, true)
	j := core.DeclaredJourney{ID: "j", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432,
		Fallback: &core.JourneyFallback{Path: []string{"app", "gone"}, Description: "use the standby"}}
	res := openservices.Simulate(ir, core.Workload{Journeys: []core.DeclaredJourney{j}}, []core.Fault{{Type: "node_loss", Target: "db"}}, core.NewProvenance(core.KindDerived, "test"))
	got := res.Baseline.Journeys[0]
	if got.Status != core.BaselineNotAssessable || !strings.Contains(got.AfterFaultReason, "gone is not in the design") {
		t.Errorf("got %+v, want not_assessable because the fallback names a component the design does not have", got)
	}
}

// A parallel position still flows through the member the design has. The other is recorded as undecided.
func TestJourney_OneMemberOfAPositionMissing_StillFlowsThroughTheOther(t *testing.T) {
	ir := buildTwoSubnetIR(true, true)
	flow := openservices.ComputeJourneyFlow(ir, core.DeclaredJourney{ID: "j", Path: []string{"app", "db|gone"}, Protocol: "tcp", Port: 5432}, nil)
	if !flow.Flows || !slices.Equal(flow.ReachedByGroup[1], []string{"db"}) {
		t.Fatalf("got %+v, want it to flow through db only", flow)
	}
	for _, h := range flow.Hops {
		if h.To == "gone" && (h.Allowed || !h.NotAssessable) {
			t.Errorf("the hop to the missing member is %+v, want not_assessable", h)
		}
	}
}

// What the design does refuse before the missing component is still a definite answer.
func TestJourney_BlockedBeforeTheMissingComponent_StaysBlocked(t *testing.T) {
	ir := buildTwoSubnetIR(true, false)
	flow := openservices.ComputeJourneyFlow(ir, core.DeclaredJourney{ID: "j", Path: []string{"app", "db", "gone"}, Protocol: "tcp", Port: 5432}, nil)
	if flow.Flows || flow.NotAssessable || flow.BlockedAt != "db" {
		t.Errorf("got %+v, want blocked at db", flow)
	}
}

func TestSimulate_JourneyNamesAMissingComponent_BaselineIsNotAssessableNotBlocked(t *testing.T) {
	ir := buildTwoSubnetIR(true, true)
	w := core.Workload{Journeys: []core.DeclaredJourney{{ID: "j", Path: []string{"app", "gone"}, Protocol: "tcp", Port: 5432}}}
	res := openservices.Simulate(ir, w, []core.Fault{{Type: "node_loss", Target: "db"}}, core.NewProvenance(core.KindDerived, "test"))
	if got := res.Baseline.Journeys[0].Status; got != core.BaselineNotAssessable {
		t.Errorf("baseline status %q, want not_assessable", got)
	}
	if res.Baseline.Summary.State != core.AssessmentStateNotAssessable {
		t.Errorf("baseline summary %+v, want not_assessable", res.Baseline.Summary)
	}
}

func TestBlastSurface_JourneyThatCouldNotBeChecked_IsNotCalledBroken(t *testing.T) {
	w := core.Workload{Journeys: []core.DeclaredJourney{{ID: "j", Path: []string{"app", "gone"}, Protocol: "tcp", Port: 5432}}}
	got := openservices.BuildConfigurationBlastSurfaceFindings(buildTwoSubnetIR(true, true), w)[0].Outcome
	if got.State != core.AssessmentStateNotAssessable || strings.Contains(got.Reason, "does not") && strings.Contains(got.Reason, "flow today") {
		t.Errorf("got %+v, want not_assessable without saying the journey does not flow", got)
	}
}
