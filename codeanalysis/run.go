package codeanalysis

import (
	"context"

	"preflight/codeprivacy"
)

// Result is what one analysis of one app box produced.
type Result struct {
	NodeID     string              `json:"nodeId"`
	Run        codeprivacy.SentRun `json:"run"`
	Hypotheses []Hypothesis        `json:"hypotheses"`
	Rejected   []Rejection         `json:"rejected"`
	// Refused is set when the gate sent nothing (consent, snippet limits, scrubbing, log) or
	// the provider failed; the code is then in the run's Error, not here.
	Refused *codeprivacy.RefusedError `json:"-"`
}

// Analyse sends the candidates for one app box through the gate and turns the answer into
// hypotheses. The gate is the only path to a model: with no consent, nothing is sent and no
// hypothesis exists. model names the model for provenance.
func Analyse(ctx context.Context, gate *codeprivacy.Gate, sessionID, nodeID, model string, cands []Candidate) (Result, error) {
	res := Result{NodeID: nodeID, Hypotheses: []Hypothesis{}, Rejected: []Rejection{}}
	snips := make([]codeprivacy.Snippet, 0, len(cands))
	for _, c := range cands {
		snips = append(snips, c.Snippet)
	}
	run, answer, err := gate.Send(ctx, sessionID, Task(), snips)
	res.Run = run
	if err != nil {
		if r, e := codeprivacy.AsRefusal(err); e == nil {
			res.Refused = r
		}
		return res, err
	}
	hs, rej, perr := Parse(answer, nodeID, run.RunID, run.Snippets, model)
	if perr != nil {
		res.Rejected = append(res.Rejected, Rejection{Reason: perr.Error()})
		return res, nil
	}
	if hs != nil {
		res.Hypotheses = hs
	}
	if rej != nil {
		res.Rejected = rej
	}
	return res, nil
}
