package core

// ConnectionUnderFault is what a fault does to one connection the design draws, whether or not the workload describes
// traffic over it. Status and the reasons read as those of a declared journey do.
type ConnectionUnderFault struct {
	EdgeID string                `json:"edge_id"`
	From   string                `json:"from"`
	To     string                `json:"to"`
	Status JourneyBaselineStatus `json:"status" jsonschema:"enum=flows_before_and_after,enum=already_blocked,enum=broken_by_fault,enum=not_assessable"`
	// Reason is why it stops, or why nobody can tell. Empty when it goes on.
	Reason     string     `json:"reason,omitempty"`
	Provenance Provenance `json:"provenance"`
}

// ConnectionsUnderFault checks each connection CheckDesign checks once more with the faults applied, on the same port. One
// without an answer before the fault has none after it. It is empty when the faults cannot be applied: Simulate says why.
func ConnectionsUnderFault(ir *IR, cat ServiceCatalogue, workload Workload, faults []Fault) []ConnectionUnderFault {
	out := []ConnectionUnderFault{}
	ir = WithDrawnCalls(ir, cat)
	effect, ok, _ := resolveFaults(ir, workload, faults)
	if !ok {
		return out
	}
	before := CheckDesign(ir, cat, workload).Connections
	over := workload
	over.Journeys = nil
	last := make([]int, len(before)) // where the journeys over a connection end: one, or one for each call it stands for
	for i, c := range before {
		ends := [][]string{{c.From, c.To}}
		if len(c.calls) > 0 {
			ends = nil
			for _, call := range c.calls {
				ends = append(ends, []string{call.From, call.To})
			}
		}
		for _, path := range ends {
			j := DeclaredJourney{ID: c.EdgeID, Name: c.EdgeID, Path: path, Protocol: "tcp"}
			if c.Port != nil && c.Port.Number > 0 {
				j.Protocol, j.Port = c.Port.Protocol, c.Port.Number
			}
			over.Journeys = append(over.Journeys, j)
		}
		last[i] = len(over.Journeys)
	}
	after := journeyFlowsUnderFault(effect.placed, effect.after, cat, over, effect.killed)
	if len(effect.zone.unknown) > 0 {
		worst := effect.zone.allLost(effect.killed)
		effect.zone.settleFlows(effect.placed, over, effect.killed, after, journeyFlowsUnderFault(effect.placed, withGatewaysLost(effect.after, worst), cat, over, worst))
	}
	for i, c := range before {
		r := ConnectionUnderFault{EdgeID: c.EdgeID, From: c.From, To: c.To, Provenance: NewProvenance(KindDerived, "core/fault_connections:"+c.EdgeID)}
		first := 0
		if i > 0 {
			first = last[i-1]
		}
		f := after[first]
		for _, o := range after[first:last[i]] { // what the fault stops counts before what nobody can tell
			if f.Flows && !o.Flows || f.NotAssessable && !o.Flows && !o.NotAssessable {
				f = o
			}
		}
		switch {
		case c.Status.undecided():
			r.Status, r.Reason = BaselineNotAssessable, c.Reason
			if c.Gap != nil {
				r.Reason = c.Gap.Reason
			}
		case c.Status != HopWorks:
			r.Status, r.Reason = BaselineAlreadyBlocked, c.Reason
		case f.Flows:
			r.Status = BaselineFlowsBeforeAndAfter
		case f.NotAssessable:
			r.Status, r.Reason = BaselineNotAssessable, f.BlockedReason
		default:
			r.Status, r.Reason = BaselineBrokenByFault, f.BlockedReason
		}
		out = append(out, r)
	}
	return out
}
