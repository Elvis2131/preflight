// This file is PC-118's own acceptance criterion, verbatim: "Budget declared as a hard
// requirement produces a failing finding when exceeded; as a preference, a trade-off
// entry — both tested." Kept separate from findings_builder.go's own BuildFindings
// since cost findings depend on a CostReport (PC-117), a fact BuildFindings' own
// signature (ir, workload) has no way to receive — server.assessFromResult calls this
// alongside BuildFindings, appending its result the same way
// BuildUnsupportedRouteFindings already is.
package core

import "fmt"

func priorityLabel(p RequirementPriority) string {
	if p == PriorityPreference {
		return "nice to have"
	}
	return "must have"
}

// BuildCostBudgetFindings returns zero or one Finding, using the real, existing
// ComplianceStatus vocabulary (satisfied/unsatisfied/not_assessable) so ComputeDelta's
// own compliance-shaped classification applies to it for free, no separate cost-delta
// mechanism needed for the budget-compliance case specifically.
//
// Only a HARD-priority budget ever produces a Finding at all. A PREFERENCE-priority
// budget being exceeded is never a Finding — it is a trade-off, not a regression (the
// Card's own instruction) — reported instead via CostReport.BudgetExceeded, which the
// caller surfaces in the cost dimension directly. No declared budget requirement at
// all -> no finding (nothing to check). A budget that is not a number cannot be compared
// at all, so either priority gets a not_assessable finding saying that. A total that leaves
// parts out can prove that the budget is exceeded, never that it is met (I4).
func BuildCostBudgetFindings(cost *CostReport, requirements []Requirement) []Finding {
	req, declared := declaredRequirement(requirements, CostBudgetRequirementID)
	amount, isNumber := req.numericValue()
	if !declared || (isNumber && req.Priority != PriorityHard) {
		return nil
	}

	prov := NewProvenance(KindDerived, "core/cost:budget-check")

	var status ComplianceStatus
	var rationale string
	switch {
	case !isNumber:
		status = ComplianceNotAssessable
		rationale = req.notANumberReason()
	case cost == nil:
		status = ComplianceNotAssessable
		rationale = "no prices were available, so the monthly cost is not known"
	case cost.BudgetExceeded:
		status = ComplianceUnsatisfied
		rationale = fmt.Sprintf("the parts with a price cost $%.2f a month, more than the budget of $%.2f", cost.PricedTotal, amount)
	case cost.UnpricedCount > 0 && cost.PricedTotal == 0:
		status = ComplianceNotAssessable
		rationale = "no part of the design has a price, so the monthly cost is not known"
	case cost.UnpricedCount > 0:
		status = ComplianceNotAssessable
		rationale = fmt.Sprintf("%s no price, so the whole monthly cost is not known. The parts with a price cost $%.2f, within the budget of $%.2f",
			plural(cost.UnpricedCount, "part of the design has", "parts of the design have"), cost.PricedTotal, amount)
	default:
		status = ComplianceSatisfied
		rationale = fmt.Sprintf("the design costs $%.2f a month, within the budget of $%.2f. That counts hourly prices only: storage, public IPv4 addresses, data transfer and other charges by use are not included", cost.PricedTotal, amount)
	}

	outcome := AssessmentEnvelope{State: AssessmentStateAssessed, Value: string(status), Provenance: prov}
	if status == ComplianceNotAssessable {
		outcome = NotAssessable[any](rationale, prov).ToEnvelope()
	}

	return []Finding{{
		ID:    "finding.cost.budget-compliance",
		Title: "Monthly budget (" + priorityLabel(req.Priority) + ")",
		Dimensions: FailureMode{
			Trigger:            "the assessed architecture's priced monthly cost exceeds a declared hard budget",
			AffectedComponents: nil,
			Detection:          DetectionModeled,
			Impact:             NotAssessable[any]("impact dimension not evaluated by this compliance check", prov).ToEnvelope(),
			Likelihood:         DeriveLikelihood(prov).ToEnvelope(),
			Detectability:      DeriveDetectability(DetectionModeled, prov).ToEnvelope(),
			Recoverability: Recoverability{
				FailoverPathExists: NotAssessable[any]("recoverability not evaluated by this compliance check", prov).ToEnvelope(),
				RPOFeasible:        NotAssessable[any]("recoverability not evaluated by this compliance check", prov).ToEnvelope(),
			},
		},
		Evidence: []EvidenceRef{
			{Description: rationale},
		},
		Outcome: outcome,
	}}
}
