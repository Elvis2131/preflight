package codeanalysis

import (
	"errors"
	"fmt"

	"preflight/core"
)

// NewTestResult builds a result with observed provenance, functional tier, validation rung 1
// (a local replica). Only code that really ran a local test should call it; there is no
// constructor that takes a model's words.
func NewTestResult(hypothesisID string, kind CheckKind, outcome Outcome, detail, source string) TestResult {
	return TestResult{
		HypothesisID: hypothesisID, Kind: kind, Outcome: outcome, Detail: detail,
		Provenance: core.NewFunctionalObservation(source, core.Rung1TopologyReplica),
	}
}

// Validate reports why a result may not be applied.
func (r TestResult) Validate() error {
	if !r.Provenance.IsFunctionalObservation() {
		return errors.New("a test result must be observed in a real local test (functional tier, rung 1 or 2)")
	}
	switch r.Outcome {
	case OutcomeConfirmed, OutcomeNotConfirmed, OutcomeInconclusive:
	default:
		return fmt.Errorf("unknown outcome %q", r.Outcome)
	}
	return nil
}

// Apply returns hs with the given results applied, and the reasons any result was refused. A
// result changes a hypothesis only if it is valid, observed, names an existing hypothesis, and
// is the very test that hypothesis calls for. An inconclusive result changes nothing but is kept
// as the latest note. hs is not modified.
func Apply(hs []Hypothesis, results []TestResult) ([]Hypothesis, []string) {
	out := append([]Hypothesis(nil), hs...)
	index := map[string]int{}
	for i, h := range out {
		index[h.ID] = i
	}
	var refused []string
	for _, r := range results {
		i, ok := index[r.HypothesisID]
		if !ok {
			refused = append(refused, "no hypothesis "+r.HypothesisID)
			continue
		}
		if err := r.Validate(); err != nil {
			refused = append(refused, r.HypothesisID+": "+err.Error())
			continue
		}
		if r.Kind != out[i].CheckKind {
			refused = append(refused, fmt.Sprintf("%s: a %s result cannot decide a hypothesis checked by %s", r.HypothesisID, r.Kind, out[i].CheckKind))
			continue
		}
		rc := r
		out[i].Result = &rc
		switch r.Outcome {
		case OutcomeConfirmed:
			out[i].Status = Confirmed
		case OutcomeNotConfirmed:
			out[i].Status = NotConfirmed
		}
	}
	return out, refused
}
