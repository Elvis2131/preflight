package core

import (
	"fmt"
	"slices"
	"strings"

	"preflight/core/internal/analyse"
)

const (
	// ConnectionSummaryFindingID is the one finding about connections every design with two or more services gets.
	ConnectionSummaryFindingID = "finding.connections.summary"
	// ConnectionFindingPrefix starts the ID of the finding for one connection that has a problem.
	ConnectionFindingPrefix = "finding.connection."

	// StatusNoDocumentedPath is a warning: nobody has found the provider documenting this connection (ADR-009).
	StatusNoDocumentedPath = analyse.StatusNoDocumentedPath
	// StatusAccepted is a warning a person has accepted. It is never a pass.
	StatusAccepted = "accepted"
	// StatusNotCheckedAsTraffic is an arrow whose type says it carries no traffic, so nobody asked about it.
	StatusNotCheckedAsTraffic = "not_checked_as_traffic"
)

// notDeclared says why there is nothing to judge in a design that does not say who sends traffic to whom.
func (r ConnectionReview) notDeclared() string {
	switch {
	case r.Drawn:
		return "No traffic is drawn between services, so there is nothing to check."
	case len(r.Connections) > 0:
		return "This design does not say which services send traffic to which. Only the connections its resources state were checked. Terraform describes resources, not requests: declare a journey, or draw the connections on the canvas."
	default:
		return "This design does not say which services send traffic to which, so there is nothing to check. Terraform describes resources, not requests: declare a journey, or draw the connections on the canvas."
	}
}

// Findings is what an assessment says about a design's connections: one summary, always there once the design has two
// or more services, and one finding for each connection that has a problem.
func (r ConnectionReview) Findings() []Finding {
	var out []Finding
	for _, c := range r.Connections {
		if isConnectionProblem(statusOfVerdict(c.Check.Verdict)) {
			out = append(out, c.finding())
		}
	}
	if len(r.Services) > 1 || len(r.Connections) > 0 {
		out = append(out, r.summary())
	}
	return out
}

// finding is the problem with one connection, and what the provider's pages say about it.
func (c ReviewedConnection) finding() Finding {
	what, trigger, page := "No documented way", "the design declares a connection nobody has found a documented way for", "One of the pages read to look for a documented way."
	if c.Check.Verdict == ConnectionNotSupported {
		what, trigger, page = "Connection not supported", "the design declares a connection the provider does not support", "What the provider's documentation says."
	}
	title := what + ": " + c.pair()
	if c.FromService != "" && c.ToService != "" {
		title += fmt.Sprintf(" (%s to %s)", c.FromService, c.ToService)
	}
	evidence := []EvidenceRef{c.evidence(c.Check.Reason)}
	if len(c.Journeys) > 0 {
		evidence = append(evidence, c.evidence("The design declares it in "+plural(len(c.Journeys), "journey", "journeys")+": "+strings.Join(c.Journeys, ", ")+"."))
	}
	if c.EdgeID == "" && len(c.Journeys) == 0 {
		evidence = append(evidence, c.evidence("The design declares it in "+c.ID+"."))
	}
	evidence = append(evidence, c.unreadEvidence()...)
	for _, e := range c.Check.Evidence {
		ref := c.evidence(page)
		ref.URL, ref.Quote, ref.Checked = &e.URL, &e.Quote, &e.Checked
		evidence = append(evidence, ref)
	}
	f := connectionFinding(ConnectionFindingPrefix+c.ID, title, c.Check.Provenance)
	f.Dimensions.Trigger = trigger
	f.Dimensions.AffectedComponents = []string{c.From, c.To}
	if c.Call != nil {
		f.Dimensions.AffectedComponents = []string{c.Call.From, c.Call.Through, c.Call.To}
	}
	f.Dimensions.Gap = c.Check.Reason
	f.Dimensions.Recommendation = strings.TrimSpace(c.Check.Fix + " " + c.Check.Hint)
	f.Evidence = evidence
	f.Outcome = AssessmentEnvelope{State: AssessmentStateAssessed, Value: statusOfVerdict(c.Check.Verdict), Provenance: c.Check.Provenance}
	return f
}

// summary says how all the connections stand. It passes only when there is a declared connection and every one of
// them is documented: one that could not be checked, or is not drawn as traffic, keeps it from passing.
func (r ConnectionReview) summary() Finding {
	prov := NewProvenance(KindDerived, "core/connection_findings:summary")
	count := map[string]int{}
	var problems, unchecked []ReviewedConnection
	for _, c := range r.Connections {
		status := statusOfVerdict(c.Check.Verdict)
		count[status]++
		switch {
		case isConnectionProblem(status):
			problems = append(problems, c)
		case status == string(ComplianceNotAssessable):
			unchecked = append(unchecked, c)
		}
	}

	f := connectionFinding(ConnectionSummaryFindingID, "Every connection between services is documented", prov)
	f.Dimensions.Trigger = "the design declares a connection the provider does not document"
	f.Evidence = []EvidenceRef{{Description: r.counts(count)}}
	// With arrows on the page that are not drawn as traffic, there is something to check, and it says so below.
	silent := !r.DeclaresTraffic && !(r.Drawn && len(r.NotCheckedAsTraffic) > 0)
	if silent {
		f.Evidence = append(f.Evidence, EvidenceRef{Description: r.notDeclared()})
	}
	for _, c := range problems {
		f.Evidence = append(f.Evidence, c.evidence(c.pair()+": "+c.Check.Reason))
	}
	for _, c := range unchecked {
		f.Evidence = append(f.Evidence, c.evidence(c.pair()+" could not be checked. "+c.Check.Reason))
		f.Evidence = append(f.Evidence, c.unreadEvidence()...)
	}
	for _, c := range r.NotCheckedAsTraffic {
		f.Evidence = append(f.Evidence, c.evidence(c.pair()+" is not checked as traffic. "+c.Check.Reason+" If data flows along it, change its type."))
	}
	if n := len(r.PartOfNetwork); n > 0 {
		pairs := make([]string, n)
		for i, c := range r.PartOfNetwork {
			pairs[i] = c.pair()
		}
		f.Evidence = append(f.Evidence, EvidenceRef{Description: fmt.Sprintf("%s to or from a part of the network, or an identity, and not in this answer: %s.",
			plural(n, "arrow is", "arrows are"), strings.Join(pairs, ", "))})
	}
	for _, fact := range r.Facts {
		ref := EvidenceRef{Description: fact.Text}
		if len(fact.Components) == 1 {
			ref.NodeID = &fact.Components[0]
		}
		f.Evidence = append(f.Evidence, ref)
	}

	assessed := func(status string) {
		f.Outcome = AssessmentEnvelope{State: AssessmentStateAssessed, Value: status, Provenance: prov}
	}
	switch {
	case count[string(ComplianceUnsatisfied)] > 0:
		assessed(string(ComplianceUnsatisfied))
	case count[StatusNoDocumentedPath] > 0:
		assessed(StatusNoDocumentedPath)
	case silent:
		f.Outcome = NotAssessable[any](r.notDeclared(), prov).ToEnvelope()
	case len(unchecked)+len(r.NotCheckedAsTraffic) > 0:
		f.Outcome = NotAssessable[any](r.uncheckedReason(len(unchecked)), prov).ToEnvelope()
	case len(r.Connections) == 0:
		f.Outcome = NotAssessable[any]("No connection between services was checked.", prov).ToEnvelope()
	default:
		assessed(string(ComplianceSatisfied))
	}

	about := problems
	if len(about) == 0 {
		about = slices.Concat(unchecked, r.NotCheckedAsTraffic)
	}
	for _, c := range about {
		f.Dimensions.AffectedComponents = append(f.Dimensions.AffectedComponents, c.From, c.To)
	}
	f.Dimensions.AffectedComponents = slices.DeleteFunc(sortedUnique(f.Dimensions.AffectedComponents), func(id string) bool {
		return !slices.Contains(r.Services, id) // an end the design does not have
	})
	if len(f.Dimensions.AffectedComponents) == 0 {
		f.Dimensions.AffectedComponents = r.Services
	}
	return f
}

func (r ConnectionReview) counts(count map[string]int) string {
	n := len(r.Connections)
	var parts []string
	add := func(n int, words string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, words))
		}
	}
	add(count[string(ComplianceSatisfied)], "documented")
	add(count[StatusNoDocumentedPath], "with no documented way")
	add(count[string(ComplianceUnsatisfied)], "not supported")
	add(count[string(ComplianceNotAssessable)], "could not be checked")
	s := "No connection was checked."
	if n > 0 {
		s = fmt.Sprintf("%s declared: %s.", plural(n, "connection", "connections"), strings.Join(parts, ", "))
	}
	if k := len(r.NotCheckedAsTraffic); k > 0 && n > 0 {
		s += fmt.Sprintf(" %s not checked as traffic.", plural(k, "more arrow is", "more arrows are"))
	} else if k > 0 {
		s += fmt.Sprintf(" %s not drawn as traffic.", plural(k, "arrow between services is", "arrows between services are"))
	}
	return s
}

func (r ConnectionReview) uncheckedReason(unchecked int) string {
	var parts []string
	if unchecked > 0 {
		parts = append(parts, plural(unchecked, "connection", "connections")+" could not be checked")
	}
	if k := len(r.NotCheckedAsTraffic); k > 0 {
		parts = append(parts, plural(k, "arrow between services is", "arrows between services are")+" not checked as traffic")
	}
	return joinWith(parts, "and") + ". The evidence says which, and why."
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func (c ReviewedConnection) evidence(description string) EvidenceRef {
	ref := EvidenceRef{Description: description}
	if c.EdgeID != "" {
		ref.EdgeID = &c.EdgeID
	}
	return ref
}

// unreadEvidence shows, next to the answer, why a setting it depends on could not be read.
func (c ReviewedConnection) unreadEvidence() []EvidenceRef {
	var out []EvidenceRef
	for _, u := range c.Unread {
		out = append(out, EvidenceRef{NodeID: &u.Component, Attribute: &u.Key, Description: "This setting could not be read: " + sentence(u.Reason)})
	}
	return out
}

// connectionFinding is a finding with the four dimensions this check has nothing to say about.
func connectionFinding(id, title string, prov Provenance) Finding {
	na := func(what string) AssessmentEnvelope {
		return NotAssessable[any](what+" not evaluated by the connection check", prov).ToEnvelope()
	}
	return Finding{ID: id, Title: title, Dimensions: FailureMode{
		Detection:      DetectionModeled,
		Impact:         na("impact"),
		Likelihood:     DeriveLikelihood(prov).ToEnvelope(),
		Detectability:  DeriveDetectability(DetectionModeled, prov).ToEnvelope(),
		Recoverability: Recoverability{FailoverPathExists: na("recoverability"), RPOFeasible: na("recoverability")},
	}}
}
