package core

import (
	"fmt"
	"sort"
	"strings"
)

// The traffic half of /simulate: what a fault does to the journeys the workload declares.

// Values of SimulateResponse.Traffic when it is assessed.
const (
	TrafficAllJourneysFlow    = "all_journeys_flow"
	TrafficSomeJourneysBroken = "some_journeys_broken"
	TrafficAllJourneysBroken  = "all_journeys_broken"
)

// TrafficOutcome summarises the baseline comparison: of the declared journeys, all of which flowed before
// the fault, how many the fault stopped. A journey left with only its declared fallback does not flow as
// declared, so it counts as some_journeys_broken and never as flowing. It is not_assessable when no
// journey is declared, when one was already blocked or undecidable before the fault, and when one that
// could not be decided under the fault would change the answer.
func TrafficOutcome(workload Workload, b BaselineValidity, prov Provenance) AssessmentEnvelope {
	na := func(reason string) AssessmentEnvelope { return NotAssessable[any](reason, prov).ToEnvelope() }
	if len(workload.Journeys) == 0 {
		return na("no journey is declared, so what the fault does to real traffic was not checked. Declare a journey to check it")
	}
	var flows, degraded, broken, notBefore, notAfter []string
	for _, j := range b.Journeys {
		switch {
		case j.Status == BaselineFlowsBeforeAndAfter:
			flows = append(flows, j.JourneyID)
		case j.Status == BaselineDegradedByFault:
			degraded = append(degraded, j.JourneyID)
		case j.Status == BaselineBrokenByFault:
			broken = append(broken, j.JourneyID)
		case j.Status == BaselineAlreadyBlocked:
			notBefore = append(notBefore, fmt.Sprintf("%s was already blocked before the fault (%s)", j.JourneyID, j.BaselineReason))
		case j.BaselineReason != "" || j.AfterFaultReason == "":
			notBefore = append(notBefore, fmt.Sprintf("whether %s flowed before the fault could not be decided (%s)", j.JourneyID, j.BaselineReason))
		default:
			notAfter = append(notAfter, fmt.Sprintf("whether %s still flows could not be decided (%s)", j.JourneyID, j.AfterFaultReason))
		}
	}
	stopped := ""
	if len(broken) > 0 {
		stopped = ". The fault does stop " + strings.Join(broken, ", ")
	}
	switch {
	case len(notBefore) > 0:
		return na("the declared journeys cannot be judged as a whole: " + strings.Join(append(notBefore, notAfter...), "; ") + stopped)
	case len(notAfter) > 0 && len(degraded) == 0 && (len(broken) == 0 || len(flows) == 0):
		return na(strings.Join(notAfter, "; ") + stopped)
	case len(broken) == len(b.Journeys):
		return Assessed[any](TrafficAllJourneysBroken, prov).ToEnvelope()
	case len(broken)+len(degraded) > 0:
		return Assessed[any](TrafficSomeJourneysBroken, prov).ToEnvelope()
	default:
		return Assessed[any](TrafficAllJourneysFlow, prov).ToEnvelope()
	}
}

// journeyFlowsUnderFault runs the flow engine on the faulted design, then withdraws the answers the engine
// cannot stand behind:
//   - it traces a component from one of its subnets only, so a fault that touches another subnet would be
//     missed, and one that touches only that subnet would read as a full break;
//   - it reads a lost node only when that node is on the journey's path, so a lost subnet, security group or
//     role under the path would read as "flows";
//   - it does not say when a declared fallback could not be checked, so that would read as "broken".
func journeyFlowsUnderFault(before, after *IR, workload Workload, killed map[string]bool) []JourneyFlowResult {
	flows := make([]JourneyFlowResult, 0, len(workload.Journeys))
	for i, f := range ComputeAllJourneyFlows(after, workload, killed) {
		j := workload.Journeys[i]
		undecided := func(at, reason string) {
			f.Flows, f.Degraded, f.DegradedVia, f.NotAssessable = false, false, "", true
			f.BlockedAt, f.BlockedReason = at, reason
		}
		if before == after && len(killed) == 0 {
			flows = append(flows, f) // no fault
			continue
		}
		if !f.NotAssessable {
			if at, reason := partlyCutOff(before, after, j, killed); reason != "" {
				undecided(at, reason)
			}
		}
		if j.Fallback != nil && !f.Flows && !f.Degraded && !f.NotAssessable {
			other := j
			other.Path, other.Fallback = j.Fallback.Path, nil
			fb := ComputeJourneyFlow(after, other, killed)
			at, reason := fb.BlockedAt, fb.BlockedReason
			if !fb.NotAssessable {
				at, reason = partlyCutOff(before, after, other, killed)
			}
			if reason != "" {
				undecided(at, fmt.Sprintf("the main path is cut off (%s), and whether its fallback gets through could not be decided (%s)", f.BlockedReason, reason))
			}
		}
		used := j
		if f.Degraded {
			used.Path, used.Fallback = j.Fallback.Path, nil
			if at, reason := partlyCutOff(before, after, used, killed); reason != "" {
				undecided(at, reason)
			}
		}
		if f.Flows || f.Degraded {
			if lost, user := lostUnderPath(before, used, killed); lost != "" {
				undecided(lost, fmt.Sprintf("%s is lost and %s relies on it; how much of this traffic still gets through is not worked out", lost, user))
			}
		}
		flows = append(flows, f)
	}
	return flows
}

// maxPlacementCombinations bounds partlyCutOff's work, so that a simulation stays interactive (NFR-7): eight
// components in two subnets each, or five in three.
const maxPlacementCombinations = 256

// partlyCutOff re-runs the journey with every multi-subnet component on its path pinned to each of its
// remaining subnets in turn. It returns a reason when the fault leaves some of those placements working and
// stops others: how requests spread over the subnets is not modelled, so the journey is neither flowing nor
// broken. A placement that did not work before the fault is not held against a journey that still flows, but
// it does not make one broken either while another placement works.
func partlyCutOff(before, after *IR, j DeclaredJourney, killed map[string]bool) (at, reason string) {
	j.Fallback = nil
	if surelyCut(j, killed) || before == after && !anyLost(j, killed) {
		return "", "" // no placement gets through, or the fault changes nothing the flow engine reads here
	}
	var members []string
	subnets := map[string][]string{}
	combinations := 1
	for _, hop := range j.Path {
		for _, m := range splitJourneyHopGroup(hop) {
			if _, done := subnets[m]; done || m == JourneyInternetSentinel || killed[m] {
				continue
			}
			subnets[m] = subnetsHolding(after, m)
			if n := len(subnets[m]); n > 1 {
				members = append(members, m)
				if combinations *= n; combinations > maxPlacementCombinations {
					return m, "the components on this path can be placed in too many subnet combinations to check them all under the fault"
				}
			}
		}
	}
	if len(members) == 0 {
		return "", ""
	}
	type outcome struct {
		pinned map[string]string
		flow   JourneyFlowResult
	}
	flowsNow := ComputeJourneyFlow(after, j, killed).Flows
	var works, stops, unsure []outcome
	for c := 0; c < combinations; c++ {
		pinned, rest := map[string]string{}, c
		for _, m := range members {
			pinned[m] = subnets[m][rest%len(subnets[m])]
			rest /= len(subnets[m])
		}
		o := outcome{pinned, ComputeJourneyFlow(pinnedTo(after, pinned), j, killed)}
		switch {
		case o.flow.Flows:
			works = append(works, o)
		case !ComputeJourneyFlow(pinnedTo(before, pinned), j, nil).Flows:
			switch {
			case flowsNow:
			case o.flow.NotAssessable:
				unsure = append(unsure, o)
			default:
				stops = append(stops, o)
			}
		case o.flow.NotAssessable:
			unsure = append(unsure, o)
		default:
			stops = append(stops, o)
		}
	}
	where := func(o outcome, than map[string]string) string {
		var parts []string
		for _, m := range members {
			if than == nil || o.pinned[m] != than[m] {
				parts = append(parts, m+" in "+o.pinned[m])
			}
		}
		return strings.Join(parts, " and ")
	}
	switch {
	case len(stops) > 0 && len(works) > 0:
		s, closest := stops[0], works[0].pinned
		for _, w := range works {
			if pinnedDifference(s.pinned, w.pinned) < pinnedDifference(s.pinned, closest) {
				closest = w.pinned
			}
		}
		return s.flow.BlockedAt, fmt.Sprintf("the fault stops only part of this traffic: %s does not get through (%s), while another subnet still does. How requests spread over the subnets is not modelled", where(s, closest), s.flow.BlockedReason)
	case len(unsure) > 0:
		u := unsure[0]
		return u.flow.BlockedAt, fmt.Sprintf("with %s: %s", where(u, nil), u.flow.BlockedReason)
	}
	return "", ""
}

// anyLost reports whether the fault took down a component on j's path.
func anyLost(j DeclaredJourney, killed map[string]bool) bool {
	for _, m := range journeyMembers(j) {
		if killed[m] {
			return true
		}
	}
	return false
}

func pinnedDifference(a, b map[string]string) int {
	n := 0
	for m := range a {
		if a[m] != b[m] {
			n++
		}
	}
	return n
}

// subnetsHolding lists the subnets a component is placed in, directly or through a subnet group, in ID order.
func subnetsHolding(ir *IR, id string) []string {
	seen, queue := map[string]bool{id: true}, []string{id}
	var out []string
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if n, ok := findNode(ir, cur); ok && cur != id && n.RawAttributes["network_role"] == "subnet" {
			out = append(out, cur)
			continue
		}
		for _, e := range ir.Edges {
			if e.Type == EdgeTypeContainedIn && e.From == cur && !seen[e.To] {
				seen[e.To] = true
				queue = append(queue, e.To)
			}
		}
	}
	sort.Strings(out)
	return out
}

// pinnedTo returns a copy of ir with each named component placed in exactly the given subnet.
func pinnedTo(ir *IR, pinned map[string]string) *IR {
	out := *ir
	out.Edges = make([]Edge, 0, len(ir.Edges)+len(pinned))
	for _, e := range ir.Edges {
		if _, ok := pinned[e.From]; !ok || e.Type != EdgeTypeContainedIn {
			out.Edges = append(out.Edges, e)
		}
	}
	members := make([]string, 0, len(pinned))
	for m := range pinned {
		members = append(members, m)
	}
	sort.Strings(members)
	for _, m := range members {
		out.Edges = append(out.Edges, Edge{ID: m + "@" + pinned[m], Type: EdgeTypeContainedIn, From: m, To: pinned[m], Resolution: ResolutionKnown,
			Provenance: NewProvenance(KindDerived, "core/simulate: one placement at a time")})
	}
	return &out
}

// lostUnderPath returns the first lost node (in ID order) that a component still running on j's path relies on,
// and that component.
func lostUnderPath(ir *IR, j DeclaredJourney, killed map[string]bool) (lost, user string) {
	if len(killed) == 0 {
		return "", ""
	}
	path := j.Path
	groups := make([][]string, len(path))
	for i, hop := range path {
		groups[i] = splitJourneyHopGroup(hop)
	}
	facesInternet := func(i int) bool {
		return (i > 0 && path[i-1] == JourneyInternetSentinel) || (i+1 < len(path) && path[i+1] == JourneyInternetSentinel)
	}
	usedBy := map[string]string{}
	add := func(id, by string) {
		if _, ok := usedBy[id]; killed[id] && !ok {
			usedBy[id] = by
		}
	}
	for i, members := range groups {
		for _, m := range members {
			// A lost member of a parallel group carries nothing, so what it relied on no longer matters.
			if m == JourneyInternetSentinel || killed[m] {
				continue
			}
			for _, id := range underpinning(ir, m, facesInternet(i)) {
				add(id, m)
			}
			// The names clients look up to reach the first component.
			if i == 1 && path[0] == JourneyInternetSentinel {
				for _, e := range ir.Edges {
					n, ok := findNode(ir, e.From)
					if e.To == m && ok && n.RawAttributes["network_role"] == NetworkRoleNameResolution {
						add(e.From, m)
					}
				}
			}
		}
	}
	if j.IAMCheck != nil && len(groups) > 0 && len(groups[len(groups)-1]) > 0 {
		add(j.IAMCheck.PrincipalID, groups[len(groups)-1][0])
	}
	ids := make([]string, 0, len(usedBy))
	for id := range usedBy {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return "", ""
	}
	sort.Strings(ids)
	return ids[0], usedBy[ids[0]]
}

// underpinning lists the network and identity nodes id relies on: its placement, security groups, roles,
// and each subnet's route table and network ACL. With gateways it also follows routes out to the internet
// or NAT gateway, which only matters to a hop that enters from or leaves to the internet.
func underpinning(ir *IR, id string, gateways bool) []string {
	seen := map[string]bool{id: true}
	var out []string
	queue := []string{id}
	visit := func(next string) {
		n, ok := findNode(ir, next)
		if !ok || seen[next] || (n.Type != NodeTypeNetworkBoundary && n.Type != NodeTypeIdentity) {
			return
		}
		seen[next] = true
		out = append(out, next)
		queue = append(queue, next)
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, e := range ir.Edges {
			if e.From != cur {
				continue
			}
			switch e.Type {
			case EdgeTypeContainedIn, EdgeTypeDependsOn, EdgeTypeAuthenticatesVia:
				visit(e.To)
			case EdgeTypeRoutesTo:
				if gateways && cur != id {
					visit(e.To)
				}
			}
		}
		if n, ok := findNode(ir, cur); ok && n.RawAttributes["network_role"] == "subnet" {
			if table, _, ok := ResolveSubnetRouteTable(ir, cur); ok {
				visit(table)
			}
			if acl, ok := ResolveSubnetNACL(ir.Nodes, ir.Edges, cur); ok {
				visit(acl.Profile.NACLID)
			}
		}
	}
	return out
}

// faultedDesign is a design under one reading of a fault set.
type faultedDesign struct {
	ir     *IR
	killed map[string]bool
}

// keepCertainLoad corrects load, which assumes that every journey the flow engine let through does get through.
// cases are the readings of the fault: with the certain losses only and, when a zone fault leaves some open,
// with all of them. OfferedRPS becomes the part that arrives in every case. A component that may get more has
// a utilisation only if that part alone is over its capacity, as in ComputeComponentLoad.
func keepCertainLoad(design *IR, cases []faultedDesign, workload Workload, flows []JourneyFlowResult, load []ComponentLoad) {
	certain, why := map[string]float64{}, map[string]string{}
	for i, j := range workload.Journeys {
		alone := workload
		alone.Journeys = []DeclaredJourney{j}
		least := map[string]float64{}
		for _, l := range ComputeComponentLoad(cases[0].ir, alone, cases[0].killed) {
			least[l.NodeID] = l.OfferedRPS
		}
		reason := "how much traffic reaches it depends on components that may or may not be in the lost zone"
		if flows[i].NotAssessable && arrivalInDoubt(design, cases, j) {
			reason = fmt.Sprintf("whether journey %q still reaches this component under the fault could not be decided, so its load is unknown", j.ID)
			for id := range least {
				if least[id] > 0 && why[id] == "" {
					why[id] = reason
				}
				least[id] = 0
			}
		}
		for _, c := range cases[1:] {
			arrives := map[string]float64{}
			for _, l := range ComputeComponentLoad(c.ir, alone, c.killed) {
				arrives[l.NodeID] = l.OfferedRPS
			}
			for id := range least {
				if arrives[id] < least[id] {
					if why[id] == "" {
						why[id] = reason
					}
					least[id] = arrives[id]
				}
			}
		}
		for id, rps := range least {
			certain[id] += rps
		}
	}
	for i := range load {
		l := &load[i]
		if why[l.NodeID] == "" {
			continue
		}
		l.OfferedRPS = certain[l.NodeID]
		if l.Capacity == nil {
			continue // already not assessable, and still for want of a capacity
		}
		if util := l.OfferedRPS / *l.Capacity; util > 1 {
			l.Utilization, l.NotAssessableReason = &util, ""
		} else {
			l.Utilization, l.NotAssessableReason = nil, why[l.NodeID]
		}
	}
}

// arrivalInDoubt reports whether the part of j's path the flow engine let through may not carry all of the
// journey after all: the fault stops some placements of a component on it, or took something it relies on. A
// journey can be undecided further on and still certainly reach what comes before.
func arrivalInDoubt(design *IR, cases []faultedDesign, j DeclaredJourney) bool {
	reached := ComputeJourneyFlow(cases[0].ir, j, cases[0].killed).ReachedByGroup
	n := 0
	for n < len(reached) && len(reached[n]) > 0 {
		n++
	}
	j.Path, j.Fallback, j.IAMCheck = j.Path[:n], nil, nil
	for _, c := range cases {
		if _, reason := partlyCutOff(design, c.ir, j, c.killed); reason != "" {
			return true
		}
		if lost, _ := lostUnderPath(design, j, c.killed); lost != "" {
			return true
		}
	}
	return false
}
