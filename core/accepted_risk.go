package core

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
)

// AcceptedRisk is a person living with the warning about one connection (ADR-009): a Waiver, and what the warning
// rested on when they accepted it. It never turns the warning into a pass.
type AcceptedRisk struct {
	Waiver
	From  string          `json:"from"`
	To    string          `json:"to"`
	Basis ConnectionBasis `json:"basis"`
}

// RiskAcceptance is shown wherever an accepted warning is.
type RiskAcceptance struct {
	AcceptedBy string  `json:"accepted_by" validate:"required" jsonschema:"required"`
	Reason     string  `json:"reason" validate:"required" jsonschema:"required"`
	AcceptedAt string  `json:"accepted_at" validate:"required" jsonschema:"required,format=date-time"`
	ExpiresAt  *string `json:"expires_at,omitempty" jsonschema:"format=date-time"`
	// Status is what the entry would say without the acceptance.
	Status     string     `json:"status" validate:"required" jsonschema:"required,description=The warning that was accepted. It is still there."`
	Provenance Provenance `json:"provenance" validate:"required" jsonschema:"required"`
}

// RiskState says whether an accepted risk still counts.
type RiskState string

const (
	RiskInEffect RiskState = "in_effect"
	RiskExpired  RiskState = "expired"
	RiskLapsed   RiskState = "lapsed"
)

// AcceptConnectionRisk records a person's decision about one finding of a version. Only the warning about a connection
// nobody has found documented can be accepted. A refusal is a problem written for the person asking.
func AcceptConnectionRisk(sc Scorecard, w Waiver) (risk AcceptedRisk, problem string) {
	const only = "Only a warning that one connection has no documented way can be accepted. "
	i := slices.IndexFunc(sc.Connections, func(c ConnectionStatus) bool { return c.FindingID == w.FindingID })
	if i < 0 {
		switch {
		case w.FindingID == ConnectionSummaryFindingID:
			return AcceptedRisk{}, only + "This finding is about all connections together. Accept the warning about each connection instead."
		case slices.ContainsFunc(sc.Entries, func(e ScorecardEntry) bool { return e.FindingID == w.FindingID }):
			return AcceptedRisk{}, only + "This finding is not about a connection."
		}
		return AcceptedRisk{}, fmt.Sprintf("Version %d has no finding %q.", sc.VersionNumber, w.FindingID)
	}
	conn := sc.Connections[i]
	switch conn.Status {
	case StatusNoDocumentedPath:
	case string(ComplianceUnsatisfied):
		return AcceptedRisk{}, only + "The provider does not support this connection, so it has to be changed."
	case string(ComplianceSatisfied):
		return AcceptedRisk{}, only + "This connection is documented, so there is nothing to accept."
	case StatusNotCheckedAsTraffic:
		return AcceptedRisk{}, only + "This connection is not drawn as traffic, so it was not checked."
	default:
		return AcceptedRisk{}, only + "This connection could not be checked."
	}
	w.AcceptedBy, w.Reason, w.AgainstVersion = oneLine(w.AcceptedBy), oneLine(w.Reason), sc.VersionNumber
	switch {
	case !strings.ContainsFunc(w.AcceptedBy, unicode.IsLetter):
		return AcceptedRisk{}, "Give the name of the person who accepts the risk."
	case !strings.ContainsFunc(w.Reason, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }):
		return AcceptedRisk{}, "Say why the risk is accepted."
	}
	return AcceptedRisk{Waiver: w, From: conn.From, To: conn.To, Basis: conn.Basis}, ""
}

// oneLine is what a person typed without what could change how the text around it reads: line breaks, control
// characters and marks that turn the direction of the words after them.
func oneLine(s string) string {
	return strings.TrimSpace(strings.Map(func(c rune) rune {
		switch {
		case unicode.Is(unicode.Bidi_Control, c):
			return -1
		case unicode.IsControl(c):
			return ' '
		}
		return c
	}, s))
}

// StateFor says whether this acceptance still counts for the answers in connections, and if not, why. It lapses when
// the connection's services, their settings or the answer change, and when the connection is gone.
func (r AcceptedRisk) StateFor(connections []ConnectionStatus, versionNumber int, now time.Time) (RiskState, string) {
	if !r.Applies(max(versionNumber, r.AgainstVersion), now) {
		return RiskExpired, "The date it was accepted until has passed."
	}
	if versionNumber < r.AgainstVersion {
		return RiskLapsed, fmt.Sprintf("It was accepted for version %d.", r.AgainstVersion)
	}
	i := slices.IndexFunc(connections, func(c ConnectionStatus) bool { return c.FindingID == r.FindingID })
	if i < 0 {
		return RiskLapsed, "This connection is no longer in the design."
	}
	c := connections[i]
	if c.From != r.From || c.To != r.To {
		return RiskLapsed, "This connection now joins other components."
	}
	if changed := c.Basis.changedSince(r.Basis); changed != "" {
		return RiskLapsed, "It no longer counts because " + changed + "."
	}
	return RiskInEffect, ""
}

// AcceptedRiskFor is the decision in effect for one connection's answer, or nil. A drawing that is not assessed yet can
// ask too: ReviewedConnection.Status gives the answer of one arrow.
func AcceptedRiskFor(c ConnectionStatus, risks []AcceptedRisk, versionNumber int, now time.Time) *AcceptedRisk {
	if c.Status != StatusNoDocumentedPath {
		return nil
	}
	for i, r := range risks {
		if r.FindingID != c.FindingID {
			continue
		}
		if state, _ := r.StateFor([]ConnectionStatus{c}, versionNumber, now); state == RiskInEffect {
			return &risks[i]
		}
	}
	return nil
}

// AcceptanceOf is the same decision as an answer shows it, or nil.
func AcceptanceOf(c ConnectionStatus, risks []AcceptedRisk, versionNumber int, now time.Time) *RiskAcceptance {
	r := AcceptedRiskFor(c, risks, versionNumber, now)
	if r == nil {
		return nil
	}
	return &RiskAcceptance{AcceptedBy: r.AcceptedBy, Reason: r.Reason, AcceptedAt: r.AcceptedAt, ExpiresAt: r.ExpiresAt,
		Status: c.Status, Provenance: NewProvenance(KindStated, "accepted_risk:"+r.FindingID)}
}

// ApplyAcceptedRisks marks the accepted warnings in a scorecard. Every entry stays, and only a warning about a
// connection can be marked: a stored acceptance of anything else has no effect.
func ApplyAcceptedRisks(sc Scorecard, risks []AcceptedRisk, now time.Time) Scorecard {
	out := sc
	out.Entries = slices.Clone(sc.Entries)
	for i, e := range out.Entries {
		c := slices.IndexFunc(sc.Connections, func(c ConnectionStatus) bool { return c.FindingID == e.FindingID })
		if c < 0 || e.Status != sc.Connections[c].Status {
			continue
		}
		if a := AcceptanceOf(sc.Connections[c], risks, sc.VersionNumber, now); a != nil {
			out.Entries[i].Status, out.Entries[i].Accepted = StatusAccepted, a
		}
	}
	return out
}
