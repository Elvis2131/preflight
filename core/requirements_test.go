package core_test

// A declared target is compared as a number or reported as not one, and a missed preference is a
// trade-off, never a failure.

import (
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

func asyncDatabaseIR() *core.IR {
	mode, mechanism := "async", "managed"
	db := syntheticNode("db", core.NodeTypeManagedDatabase)
	db.Capability = &core.CapabilityModel{ReplicationMode: &mode, FailoverMechanism: &mechanism}
	return &core.IR{Nodes: []core.Node{db}}
}

func rpoFinding(t *testing.T, ir *core.IR, reqs ...core.Requirement) core.Finding {
	t.Helper()
	w := minimalWorkload()
	w.Requirements = reqs
	for _, f := range openservices.BuildFindings(ir, w) {
		if strings.Contains(f.ID, "rpo-feasibility") {
			return f
		}
	}
	t.Fatal("no data-loss finding")
	return core.Finding{}
}

func TestRPO_MissedPreferenceIsATradeOff_MissedHardIsAFailure(t *testing.T) {
	missed := func(p core.RequirementPriority) core.Requirement {
		return core.Requirement{ID: "rpo_seconds", Value: 0.0, Priority: p}
	}
	hard := rpoFinding(t, asyncDatabaseIR(), missed(core.PriorityHard))
	if hard.Outcome.Value != "unsatisfied" {
		t.Errorf("hard: outcome = %v, want unsatisfied", hard.Outcome.Value)
	}
	pref := rpoFinding(t, asyncDatabaseIR(), missed(core.PriorityPreference))
	if pref.Outcome.State != core.AssessmentStateAssessed || pref.Outcome.Value != core.OutcomeTradeOff {
		t.Errorf("preference: outcome = %+v, want %s", pref.Outcome, core.OutcomeTradeOff)
	}
	if !strings.Contains(pref.Evidence[0].Description, "preference") {
		t.Errorf("preference: evidence = %q, want it to say why this is not a failure", pref.Evidence[0].Description)
	}
	// The fact itself does not change with the priority.
	if pref.Dimensions.Recoverability.RPOFeasible.Value != false {
		t.Errorf("preference: RPOFeasible = %+v, want false", pref.Dimensions.Recoverability.RPOFeasible)
	}

	// Declared both ways, the constraint decides, in either order.
	for _, reqs := range [][]core.Requirement{
		{missed(core.PriorityPreference), missed(core.PriorityHard)},
		{missed(core.PriorityHard), missed(core.PriorityPreference)},
	} {
		if f := rpoFinding(t, asyncDatabaseIR(), reqs...); f.Outcome.Value != "unsatisfied" {
			t.Errorf("hard and preference: outcome = %v, want unsatisfied", f.Outcome.Value)
		}
	}
}

func TestRPO_MetPreferenceIsSatisfied(t *testing.T) {
	ir := asyncDatabaseIR()
	sync := "sync"
	ir.Nodes[0].Capability.ReplicationMode = &sync
	if f := rpoFinding(t, ir, core.Requirement{ID: "rpo_seconds", Value: 0, Priority: core.PriorityPreference}); f.Outcome.Value != "satisfied" {
		t.Errorf("outcome = %v, want satisfied", f.Outcome.Value)
	}
}

func TestRPO_TextValueSaysNotANumber(t *testing.T) {
	for _, value := range []any{"0", "60s", true, nil} {
		f := rpoFinding(t, asyncDatabaseIR(), core.Requirement{ID: "rpo_seconds", Value: value, Priority: core.PriorityHard})
		if f.Outcome.State != core.AssessmentStateNotAssessable || !strings.Contains(f.Outcome.Reason, "not a number") {
			t.Errorf("%#v: outcome = %+v, want not assessable: not a number", value, f.Outcome)
		}
		if r := f.Dimensions.Recoverability.RPOFeasible; r.State != core.AssessmentStateNotAssessable || r.Reason != f.Outcome.Reason {
			t.Errorf("%#v: RPOFeasible = %+v, want the same reason", value, r)
		}
	}
	undeclared := rpoFinding(t, asyncDatabaseIR())
	if strings.Contains(undeclared.Outcome.Reason, "not a number") || !strings.Contains(undeclared.Outcome.Reason, "no target is declared") {
		t.Errorf("undeclared: reason = %q, want it to say nothing was declared", undeclared.Outcome.Reason)
	}
}

func TestCostBudget_TextValueSaysNotANumber(t *testing.T) {
	report := reportWithTotal(1000)
	for _, p := range []core.RequirementPriority{core.PriorityHard, core.PriorityPreference} {
		reqs := []core.Requirement{{ID: core.CostBudgetRequirementID, Value: "500", Priority: p}}
		if got := core.ApplyCostBudget(report, reqs); got.BudgetUSD != nil || got.BudgetExceeded {
			t.Errorf("%s: %+v, want no budget comparison", p, got)
		}
		fs := core.BuildCostBudgetFindings(&report, reqs)
		if len(fs) != 1 || fs[0].Outcome.State != core.AssessmentStateNotAssessable || !strings.Contains(fs[0].Outcome.Reason, "not a number") {
			t.Errorf("%s: findings = %+v, want one that says the budget is not a number", p, fs)
		}
	}
}

func TestReport_SaysWhichTargetsAreNotNumbers(t *testing.T) {
	w := minimalWorkload()
	w.Requirements = []core.Requirement{
		{ID: "rpo_seconds", Value: "0", Priority: core.PriorityHard},
		{ID: "rto_seconds", Value: "60s", Priority: core.PriorityHard},
		{ID: "monthly_cost_budget_usd", Value: "500", Priority: core.PriorityHard},
		{ID: "rto_seconds", Value: 60, Priority: core.PriorityHard},
		{ID: "latency", Value: "p99<200ms", Priority: core.PriorityHard},
	}
	ir := asyncDatabaseIR()
	findings := append(openservices.BuildFindings(ir, w), core.BuildCostBudgetFindings(nil, w.Requirements)...)
	r := openservices.BuildReport("s", 1, "", ir, w, findings, core.BuildScorecard(findings, 1), nil, core.PriceTable{}, nil)
	for i, wantNaN := range []bool{true, true, true, false, false} {
		e := r.NFRConformance[i]
		if e.Evaluated || strings.Contains(e.Reason, "not a number") != wantNaN {
			t.Errorf("%s = %#v: evaluated %v, reason %q", e.RequirementID, e.Value, e.Evaluated, e.Reason)
		}
	}
}

func TestDelta_AnUnchangedTradeOffIsUnchanged(t *testing.T) {
	d := core.ComputeDelta(map[string]string{"f": core.OutcomeTradeOff}, map[string]string{"f": core.OutcomeTradeOff}, syntheticProv())
	if len(d) != 1 || d[0].Kind != core.DeltaUnchanged {
		t.Fatalf("delta = %+v, want unchanged", d)
	}
	// Moving to a trade-off is a different kind of answer, not a better or worse one.
	d = core.ComputeDelta(map[string]string{"f": "satisfied"}, map[string]string{"f": core.OutcomeTradeOff}, syntheticProv())
	if d[0].Kind == core.DeltaRegression || d[0].Kind == core.DeltaImprovement {
		t.Errorf("delta = %+v, want no claimed direction", d)
	}
}

// Two targets with one ID: only one of them decides, and the report must not say the other was checked.
func TestReport_OnlyTheDecidingTargetIsEvaluated(t *testing.T) {
	w := minimalWorkload()
	w.Requirements = []core.Requirement{
		{ID: "rpo_seconds", Value: 0, Priority: core.PriorityPreference},
		{ID: "rpo_seconds", Value: 0, Priority: core.PriorityHard},
	}
	ir := asyncDatabaseIR()
	sync := "sync"
	ir.Nodes[0].Capability.ReplicationMode = &sync
	findings := openservices.BuildFindings(ir, w)
	r := openservices.BuildReport("s", 1, "", ir, w, findings, core.BuildScorecard(findings, 1), nil, core.PriceTable{}, nil)
	if e := r.NFRConformance[0]; e.Evaluated || len(e.FindingIDs) != 0 || e.Reason == "" {
		t.Errorf("preference = %+v, want not evaluated with a reason", e)
	}
	if e := r.NFRConformance[1]; !e.Evaluated {
		t.Errorf("hard = %+v, want evaluated", e)
	}
}

// A budget that could not be compared was not checked, and the report says why, also in its count.
func TestReport_ABudgetThatCouldNotBeComparedIsNotChecked(t *testing.T) {
	w := minimalWorkload()
	w.Requirements = []core.Requirement{{ID: core.CostBudgetRequirementID, Value: 500, Priority: core.PriorityHard}}
	ir := asyncDatabaseIR()
	for name, tc := range map[string]struct {
		cost    *core.CostReport
		checked bool
		reason  string
	}{
		"no prices":         {nil, false, "no prices were available"},
		"part has no price": {&core.CostReport{PricedTotal: 200, UnpricedCount: 1}, false, "1 part of the design has no price"},
		"nothing has one":   {&core.CostReport{UnpricedCount: 3}, false, "no part of the design has a price"},
		"all priced":        {&core.CostReport{PricedTotal: 200, Components: []core.ComponentCost{{Decision: core.CostPriced}}}, true, ""},
		"over the budget":   {&core.CostReport{PricedTotal: 900, UnpricedCount: 1, BudgetExceeded: true}, true, ""},
	} {
		findings := core.BuildCostBudgetFindings(tc.cost, w.Requirements)
		r := openservices.BuildReport("s", 1, "", ir, w, findings, core.BuildScorecard(findings, 1), tc.cost, core.PriceTable{}, nil)
		e := r.NFRConformance[0]
		if e.Evaluated != tc.checked || !strings.Contains(e.Reason, tc.reason) || (e.Reason == "") != tc.checked {
			t.Errorf("%s: %+v, want checked %v and a reason with %q", name, e, tc.checked, tc.reason)
		}
		if got := r.ExecutiveSummary.NFREvaluatedCount == 1; got != tc.checked {
			t.Errorf("%s: %d of the targets counted as checked", name, r.ExecutiveSummary.NFREvaluatedCount)
		}
	}
}

func TestNotANumber_ShowsTheValueAsItWasWritten(t *testing.T) {
	for want, value := range map[string]any{`"60s"`: "60s", "null": nil, `{"max":5}`: map[string]any{"max": 5}} {
		f := rpoFinding(t, asyncDatabaseIR(), core.Requirement{ID: "rpo_seconds", Value: value, Priority: core.PriorityHard})
		if !strings.Contains(f.Outcome.Reason, want) {
			t.Errorf("reason = %q, want it to show %s", f.Outcome.Reason, want)
		}
	}
}
