// This file is PC-126: per-component offered load, utilisation, and a ranked
// bottleneck list, computed from PC-124's declared journeys/capacity and PC-125's
// structural flow — never a second load-computation path, and never a composite
// score (only utilisation per component, ranked, same "no single number" discipline
// PC-19 already established for the scorecard).
//
// CAPACITY DISCIPLINE, carried over unchanged from core/internal/analyse/capacity.go
// (CLAUDE.md §9): capacity is declared-only. Sizing.Count (PC-115) or any other
// instance-count fact is NEVER multiplied into a capacity figure by this file —
// proven structurally, core/load_test.go's own grep-style check.
//
// LOAD-DIVISION ASSUMPTION, recorded once here rather than left implicit (the Card's
// own instruction): load across a journey's own parallel path members (PC-125's own
// "|"-separated Path groups) divides evenly among however many of that position's
// members are actually reached right now — under a fault that kills some but not all
// of a group, the SAME total flow continues through fewer members, each now carrying
// more (the Card's own named example: "2 of 3 app nodes lost, survivors at 150% of
// declared capacity"). Never assumed to be AWS's own real ALB/routing algorithm;
// stated as a modelling simplification, applied identically regardless of which
// specific members survive.
package core

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// LoadDivisionAssumption is PC-126's own recorded rule for dividing load across a
// journey's own parallel path members — see this file's own package doc comment. Now
// genuinely exercised (core/load_parallel_test.go) since core/journey_flow.go gained
// real "|"-separated parallel Path groups.
const LoadDivisionAssumption = "even split across parallel paths (not AWS's own real load-balancing algorithm — a stated modelling simplification)"

// ComponentLoad is one component's offered load and (if capacity is declared)
// utilisation, for one evaluated scenario (no fault, or a specific declared one).
type ComponentLoad struct {
	NodeID              string
	NodeType            NodeType
	OfferedRPS          float64 // confirmed arrivals: a lower bound when more may arrive than could be counted
	CapacityKey         string
	Capacity            *float64 `jsonschema:"oneof_type=number;null"` // nil when undeclared — never a guessed default
	Utilization         *float64 `jsonschema:"oneof_type=number;null"` // nil when it could not be assessed
	NotAssessableReason string   // populated only when Utilization is nil

	// LoadDivisionNote is PC-126's own explicit "visible in output" acceptance
	// criterion: populated with LoadDivisionAssumption's own text, but ONLY for a
	// component that is actually a member of a currently-reached parallel group of
	// more than one (i.e. OfferedRPS above genuinely reflects an even-split
	// assumption, not just a linear pass-through) — empty for every other component,
	// so this never implies an assumption was applied where it wasn't.
	LoadDivisionNote string

	capacityInput string   // the workload field Capacity came from, named in the latency estimate's inputs
	uncounted     []string // journeys that may add to OfferedRPS but declare no peak rate
	unconfirmed   bool     // no traffic is confirmed to arrive, so OfferedRPS says nothing
}

// ComputeComponentLoad sums every fully-specified journey's (declared PeakRPS, PC-124)
// load onto every node it actually reaches, under the given fault (killed may be nil
// for no fault — same convention as core.ComputeJourneyFlow). A node is credited with
// a journey's load only for hops that actually flow (JourneyHopFlow.Allowed) —
// traffic that never arrives at a node contributes no load to it, and a killed node
// is reported unreachable by ComputeJourneyFlow itself, never assigned a load figure
// implying it is still handling requests.
//
// What is reported is the load that is certain. A component that more traffic may also reach has a utilisation
// only if the certain part alone already exceeds its capacity. More may arrive from a hop that could not be
// DECIDED (not_assessable, as opposed to denied), from a journey switched to its fallback path (that load is not
// modelled), or from a journey with no declared peak rate.
func ComputeComponentLoad(ir *IR, workload Workload, killed map[string]bool) []ComponentLoad {
	confirmed, _ := componentLoads(ir, workload, killed)
	return confirmed
}

// componentLoads also returns the components that declared traffic may reach but none is confirmed to: their
// load is unknown, not 0.
func componentLoads(ir *IR, workload Workload, killed map[string]bool) (confirmed, unconfirmed []ComponentLoad) {
	byID := make(map[string]Node, len(ir.Nodes))
	for _, n := range ir.Nodes {
		byID[n.ID] = n
	}
	// A journey may still name a component that was deleted from the design, and a DNS record is looked up, not
	// sent the request. Neither has any load.
	receives := func(id string) bool {
		n, ok := byID[id]
		return ok && id != JourneyInternetSentinel && !isNameResolution(n)
	}

	offered := map[string]float64{}
	divided := map[string]bool{}
	uncertain := map[string][]string{} // component -> journeys whose traffic may or may not add to it
	uncounted := map[string][]string{} // component -> journeys that may reach it but declare no peak rate
	var order []string

	for _, j := range workload.Journeys {
		doubts := uncertain
		if j.PeakRPS == nil {
			doubts = uncounted
		}
		doubt := func(id string) {
			if !slices.Contains(doubts[id], j.ID) {
				doubts[id] = append(doubts[id], j.ID)
			}
		}

		flow := ComputeJourneyFlow(ir, j, killed)
		reached := map[string]bool{}
		// Each reached member of each Path position is credited EXACTLY ONCE, with
		// *j.PeakRPS divided by however many members of that same position were
		// actually reached (LoadDivisionAssumption above) — crediting per Hops entry
		// instead would double- (or N-) count a node that is the source or
		// destination of more than one evaluated pair in a parallel group (e.g. three
		// sources fanning into one shared destination is 3 Hops entries but ONE real
		// arrival of the journey's own total rate at that destination). A singleton
		// position (len 1, every pre-parallel-paths journey) divides by 1, crediting
		// the full declared rate — this function's own original behaviour, unchanged.
		undecided := false // an earlier position could not be decided, so anything after it may be reached
		for i, hop := range j.Path {
			var members []string
			if i < len(flow.ReachedByGroup) {
				members = flow.ReachedByGroup[i]
			}
			unchecked := map[string]bool{}
			for _, h := range flow.Hops {
				if h.GroupIndex == i && !slices.Contains(members, h.To) && h.NotAssessable {
					unchecked[h.To] = true
				}
			}
			var possible []string // not confirmed to be reached, but not ruled out either
			for _, m := range splitJourneyHopGroup(hop) {
				if receives(m) && !killed[m] && !slices.Contains(members, m) && (undecided || unchecked[m]) {
					possible = append(possible, m)
					doubt(m)
				}
			}
			undecided = undecided || len(unchecked) > 0

			sharedBy := len(possible)
			for _, nodeID := range members {
				if receives(nodeID) || nodeID == JourneyInternetSentinel {
					sharedBy++
				}
			}
			for _, nodeID := range members {
				if !receives(nodeID) {
					continue
				}
				reached[nodeID] = true
				if j.PeakRPS == nil {
					doubt(nodeID)
					continue // no declared peak load — nothing countable, never guessed
				}
				if _, seen := offered[nodeID]; !seen {
					order = append(order, nodeID)
				}
				offered[nodeID] += *j.PeakRPS / float64(sharedBy)
				if sharedBy > 1 {
					divided[nodeID] = true
				}
				if len(possible) > 0 {
					doubt(nodeID)
				}
			}
		}

		if !flow.Flows && j.Fallback != nil {
			fallback := j
			fallback.Path, fallback.Fallback = j.Fallback.Path, nil
			if f := ComputeJourneyFlow(ir, fallback, killed); f.Flows || f.NotAssessable {
				for _, hop := range fallback.Path {
					for _, m := range splitJourneyHopGroup(hop) {
						if receives(m) && !killed[m] && !reached[m] {
							doubt(m)
						}
					}
				}
			}
		}
	}

	sort.Strings(order) // deterministic (NFR-1): output order never depends on journey/hop iteration order

	for nodeID, js := range uncertain {
		if _, ok := offered[nodeID]; !ok {
			c := resolveNodeCapacity(workload, byID[nodeID])
			l := ComponentLoad{NodeID: nodeID, NodeType: byID[nodeID].Type, CapacityKey: c.Key, unconfirmed: true,
				NotAssessableReason: "the load is unknown: whether the traffic of " + quotedList(js) + " reaches this component could not be checked"}
			if c.Known {
				l.Capacity = &c.Value
			}
			unconfirmed = append(unconfirmed, l)
		}
	}
	sort.Slice(unconfirmed, func(a, b int) bool { return unconfirmed[a].NodeID < unconfirmed[b].NodeID })

	out := make([]ComponentLoad, 0, len(order))
	for _, nodeID := range order {
		node := byID[nodeID]
		c := resolveNodeCapacity(workload, node)
		cl := ComponentLoad{NodeID: nodeID, NodeType: node.Type, OfferedRPS: offered[nodeID], CapacityKey: c.Key, capacityInput: c.Input, uncounted: uncounted[nodeID]}
		if divided[nodeID] {
			cl.LoadDivisionNote = LoadDivisionAssumption
		}
		var gaps []string
		if js := uncertain[nodeID]; len(js) > 0 {
			gaps = append(gaps, "whether all the traffic of "+quotedList(js)+" reaches this component could not be checked")
		}
		if js := cl.uncounted; len(js) > 0 {
			gaps = append(gaps, "no peak rate is declared for "+quotedList(js)+", which may add to it (declare 0 for traffic that is already counted)")
		}
		if !c.Known {
			cl.NotAssessableReason = unknownCapacityReason(node, c)
			if len(gaps) > 0 {
				cl.NotAssessableReason += ". More may arrive: " + strings.Join(gaps, " and ")
			}
			out = append(out, cl)
			continue
		}
		cl.Capacity = &c.Value
		if util := cl.OfferedRPS / c.Value; util > 1 || len(gaps) == 0 {
			cl.Utilization = &util
		} else {
			cl.NotAssessableReason = fmt.Sprintf("at least %.1f requests per second arrive, but %s", cl.OfferedRPS, strings.Join(gaps, " and "))
		}
		out = append(out, cl)
	}
	return out, unconfirmed
}

// quotedList names journeys in a sentence. A journey's id may be an ordinary word ("data"), so every text puts it
// in quotes: a reader, and the canvas that swaps in the journey's name, can tell it from the words around it.
func quotedList(ids []string) string {
	quoted := make([]string, len(ids))
	for i, id := range ids {
		quoted[i] = fmt.Sprintf("%q", id)
	}
	return strings.Join(quoted, ", ")
}

// RankBottlenecks orders components by utilisation, highest first, followed by those whose utilisation
// could not be assessed, in the order given — a ranked LIST, never collapsed into one composite score.
// Never nil, so it is always a list on the wire.
func RankBottlenecks(loads []ComponentLoad) []ComponentLoad {
	ranked := make([]ComponentLoad, len(loads))
	copy(ranked, loads)
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := ranked[i].Utilization, ranked[j].Utilization
		if a == nil || b == nil {
			return a != nil && b == nil
		}
		return *a > *b
	})
	return ranked
}
