package core

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// ConnectionStatus is the answer one declared connection got in one version. The scorecard keeps every one, also
// those without a problem, because a finding that is gone does not say whether the connection was fixed, removed or
// can no longer be checked.
type ConnectionStatus struct {
	// FindingID is the finding this connection has, or would have, when there is a problem with it.
	FindingID string `json:"finding_id" validate:"required" jsonschema:"required"`
	EdgeID    string `json:"edge_id,omitempty" jsonschema:"description=Set when an arrow of the design declares it."`
	From      string `json:"from" validate:"required" jsonschema:"required"`
	To        string `json:"to" validate:"required" jsonschema:"required"`
	// Reaches is set when To is a part of the network, so that a connection redrawn through it is not taken for gone.
	Reaches []string `json:"reaches,omitempty" jsonschema:"description=Set when to is a part of the network: the services the traffic goes on to from there."`
	Status  string   `json:"status" validate:"required,oneof=satisfied no_documented_path unsatisfied not_assessable not_checked_as_traffic" jsonschema:"required"`
	Reason  string   `json:"reason,omitempty"`
	// Basis is what the answer rests on. Accepting the warning holds only while it stays the same.
	Basis      ConnectionBasis `json:"basis"`
	Provenance Provenance      `json:"provenance" validate:"required" jsonschema:"required"`
}

// ConnectionBasis is the services, their stated settings, what the connection is for and the answer.
type ConnectionBasis struct {
	FromService  string            `json:"from_service,omitempty"`
	FromSettings map[string]string `json:"from_settings,omitempty"`
	ToService    string            `json:"to_service,omitempty"`
	ToSettings   map[string]string `json:"to_settings,omitempty"`
	Purpose      string            `json:"purpose,omitempty"`
	Verdict      ConnectionVerdict `json:"verdict"`
	// Answer is the reason without the day it was checked: reading the same pages again is not a new answer.
	Answer string `json:"answer,omitempty"`
}

func basisOf(c ReviewedConnection) ConnectionBasis {
	return ConnectionBasis{
		FromService: c.Question.Source.ServiceID, FromSettings: c.Question.Source.Settings,
		ToService: c.Question.Target.ServiceID, ToSettings: c.Question.Target.Settings,
		Purpose: c.Question.Purpose, Verdict: c.Check.Verdict, Answer: strings.ReplaceAll(c.Check.Reason, " (checked "+c.Check.Checked+")", ""),
	}
}

// changedSince says in words what is different from an earlier basis, or "" when nothing is.
func (b ConnectionBasis) changedSince(old ConnectionBasis) string {
	switch {
	case b.FromService != old.FromService || b.ToService != old.ToService:
		return "one of its services changed"
	case !maps.Equal(b.FromSettings, old.FromSettings) || !maps.Equal(b.ToSettings, old.ToSettings):
		return "a setting of one of its services changed"
	case b.Purpose != old.Purpose:
		return "what it is for changed"
	case b.Verdict != old.Verdict || b.Answer != old.Answer:
		return "the answer about it changed"
	}
	return ""
}

// ComputeScorecardDelta is ComputeDelta for two whole scorecards. A connection only has a finding while there is a
// problem with it, so for those the kept answers say what a finding that came or went means. Accepted warnings are
// compared as the warnings they are: accepting one is not an improvement.
func ComputeScorecardDelta(older, newer Scorecard, prov Provenance) []DeltaEntry {
	entries := ComputeDelta(older.underlyingStatuses(), newer.underlyingStatuses(), prov)
	stillThere := false // a connection that had a problem was neither fixed nor removed
	for i := range entries {
		e := &entries[i]
		if !strings.HasPrefix(e.FindingID, ConnectionFindingPrefix) {
			continue
		}
		explainConnectionDelta(e, older.Connections, newer.Connections)
		stillThere = stillThere || (isConnectionProblem(e.OldStatus) && e.Kind != DeltaResolvedRisk)
	}
	for i := range entries {
		if entries[i].FindingID == ConnectionSummaryFindingID {
			explainSummaryDelta(&entries[i], older.Connections == nil, stillThere)
		}
	}
	return entries
}

const connectionsNotCheckedBefore = "The earlier version was saved before connections were checked, so this may not be new."

func explainConnectionDelta(e *DeltaEntry, older, newer []ConnectionStatus) {
	set := func(kind DeltaKind, reason string) { e.Kind, e.Reason = kind, reason }
	switch {
	case e.OldStatus != "" && e.NewStatus != "": // a problem before and after: the two statuses say it
		was, now := named(older, e.FindingID), named(newer, e.FindingID)
		if was != nil && now != nil && !was.sameEnds(*now) {
			e.Reason = fmt.Sprintf("It joined other components in the earlier version: %s then, %s now.", was.pair(), now.pair())
		}
	case e.OldStatus == "":
		if older == nil {
			set(DeltaNotAssessable, connectionsNotCheckedBefore)
			return
		}
		was, how := counterpart(e.FindingID, newer, older)
		if was == nil {
			return // a new connection with a problem: new_risk
		}
		e.OldStatus = was.Status
		before := map[match]string{
			sameConnection: "This connection",
			sameTwo:        fmt.Sprintf("The same two components were already connected (%s). That connection", was.FindingID),
			sameID:         fmt.Sprintf("It joined other components in the earlier version (%s). That connection", was.pair()),
		}[how]
		switch {
		case was.Status == string(ComplianceSatisfied):
			set(DeltaRegression, before+" was documented in the earlier version.")
		case was.Status == string(ComplianceNotAssessable):
			set(DeltaNewRisk, before+" could not be checked in the earlier version.")
		case was.Status == StatusNotCheckedAsTraffic:
			set(DeltaNewRisk, before+" was not checked as traffic in the earlier version.")
		default: // the same problem under another ID
			set(rankedChange(was.Status, e.NewStatus), before+" had a problem too.")
		}
	default:
		now, how := counterpart(e.FindingID, older, newer)
		if now == nil {
			set(DeltaResolvedRisk, "This connection is no longer in the design.")
			return
		}
		e.NewStatus = now.Status
		after := map[match]string{
			sameConnection: "This connection",
			sameTwo:        fmt.Sprintf("The same two components are now connected by %s. That connection", now.FindingID),
			sameID:         fmt.Sprintf("It now joins other components (%s). That connection", now.pair()),
		}[how]
		switch {
		case now.Status == string(ComplianceSatisfied):
			set(DeltaResolvedRisk, after+" is documented.")
		case now.Status == string(ComplianceNotAssessable):
			set(DeltaNotAssessable, after+" cannot be checked in this version, so the problem may still be there. "+now.Reason)
		case now.Status == StatusNotCheckedAsTraffic:
			set(DeltaNotAssessable, after+" is no longer drawn as traffic, so it is not checked and the problem may still be there.")
		default:
			set(rankedChange(e.OldStatus, now.Status), after+" has a problem too.")
		}
	}
}

// match says what makes a connection of one version the counterpart of one in another.
type match int

const (
	sameConnection match = iota // the ID and the two components
	sameTwo                     // the two components, under another ID
	sameID                      // the ID, between other components
)

func named(list []ConnectionStatus, id string) *ConnectionStatus {
	if i := slices.IndexFunc(list, func(c ConnectionStatus) bool { return c.FindingID == id }); i >= 0 {
		return &list[i]
	}
	return nil
}

func (c ConnectionStatus) sameEnds(o ConnectionStatus) bool { return c.From == o.From && c.To == o.To }

// joinsLike reports whether the two connections join the same services, also when one is drawn through the network.
func (c ConnectionStatus) joinsLike(o ConnectionStatus) bool {
	return c.From == o.From && (c.To == o.To || slices.Contains(c.Reaches, o.To) || slices.Contains(o.Reaches, c.To))
}

func (c ConnectionStatus) pair() string { return c.From + " to " + c.To }

// counterpart finds in there the connection that findingID was here. The components count before the ID: an arrow can
// get another ID when a design is written out again, and its old ID can go to a connection that has nothing to do with
// it. The worst answer counts when several arrows join the two.
func counterpart(findingID string, here, there []ConnectionStatus) (*ConnectionStatus, match) {
	self := named(here, findingID)
	if self == nil {
		return nil, sameConnection
	}
	same := named(there, findingID)
	if same != nil && same.sameEnds(*self) {
		return same, sameConnection
	}
	worst := func(status string) int {
		return slices.Index([]string{string(ComplianceUnsatisfied), StatusNoDocumentedPath, StatusNotCheckedAsTraffic, string(ComplianceNotAssessable), string(ComplianceSatisfied)}, status)
	}
	var found *ConnectionStatus
	for i, c := range there {
		if !c.joinsLike(*self) {
			continue
		}
		if twin := named(here, c.FindingID); twin != nil && twin.sameEnds(c) {
			continue // it was beside this one already
		}
		if found == nil || worst(c.Status) < worst(found.Status) {
			found = &there[i]
		}
	}
	if found != nil {
		return found, sameTwo
	}
	return same, sameID
}

func rankedChange(older, newer string) DeltaKind {
	return ComputeDelta(map[string]string{"": older}, map[string]string{"": newer}, Provenance{})[0].Kind
}

func explainSummaryDelta(e *DeltaEntry, neverChecked, stillThere bool) {
	switch {
	case e.OldStatus == "" && neverChecked:
		e.Kind, e.Reason = DeltaNotAssessable, connectionsNotCheckedBefore
	case e.NewStatus != string(ComplianceNotAssessable) || e.OldStatus == "" || e.OldStatus == e.NewStatus:
	case isConnectionProblem(e.OldStatus) && !stillThere:
		e.Kind, e.Reason = DeltaImprovement, "Every connection that had a problem was fixed or removed. Something else about the connections could not be checked."
	case isConnectionProblem(e.OldStatus):
		e.Kind, e.Reason = DeltaNotAssessable, "A connection that had a problem can no longer be checked, so the problem may still be there."
	default:
		e.Kind, e.Reason = DeltaNotAssessable, "Every connection was documented in the earlier version. Some could not be checked in this one."
	}
}
