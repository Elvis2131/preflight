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
			notBefore = append(notBefore, fmt.Sprintf("journey %q did not work before the fault (%s)", j.JourneyID, j.BaselineReason))
		case j.BaselineReason != "" || j.AfterFaultReason == "":
			notBefore = append(notBefore, fmt.Sprintf("whether journey %q flowed before the fault could not be decided (%s)", j.JourneyID, j.BaselineReason))
		default:
			notAfter = append(notAfter, fmt.Sprintf("whether journey %q still flows could not be decided (%s)", j.JourneyID, j.AfterFaultReason))
		}
	}
	stopped := ""
	if len(broken) > 0 {
		stopped = ". The fault does stop " + quotedList(broken)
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
//   - it reads a lost node only when that node is on the journey's path, so a lost subnet, security group or
//     role under the path would read as "flows";
//   - it does not say when a declared fallback could not be checked, so that would read as "broken".
func journeyFlowsUnderFault(before, after *IR, cat ServiceCatalogue, workload Workload, killed map[string]bool) []JourneyFlowResult {
	flows := make([]JourneyFlowResult, 0, len(workload.Journeys))
	for i, f := range ComputeAllJourneyFlows(after, cat, workload, killed) {
		j := workload.Journeys[i]
		undecided := func(at, reason string) {
			f.Flows, f.Degraded, f.DegradedVia, f.NotAssessable = false, false, "", true
			f.BlockedAt, f.BlockedReason = at, reason
		}
		if before == after && len(killed) == 0 {
			flows = append(flows, f) // no fault
			continue
		}
		if j.Fallback != nil && !f.Flows && !f.Degraded && !f.NotAssessable {
			if fb := fallbackFlow(after, cat, j, killed); fb.NotAssessable {
				undecided(fb.BlockedAt, fmt.Sprintf("the main path is cut off (%s), and whether its fallback gets through could not be decided (%s)", f.BlockedReason, fb.BlockedReason))
			}
		}
		used := j
		if f.Degraded {
			used.Path, used.Fallback = j.Fallback.Path, nil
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
func keepCertainLoad(design *IR, cat ServiceCatalogue, cases []faultedDesign, workload Workload, flows []JourneyFlowResult, load []ComponentLoad) {
	certain, why := map[string]float64{}, map[string]string{}
	for i, j := range workload.Journeys {
		alone := workload
		alone.Journeys = []DeclaredJourney{j}
		least := map[string]float64{}
		for _, l := range ComputeComponentLoad(cases[0].ir, cat, alone, cases[0].killed) {
			least[l.NodeID] = l.OfferedRPS
		}
		reason := "how much traffic reaches it depends on components that may or may not be in the lost zone"
		if flows[i].NotAssessable && arrivalInDoubt(design, cat, cases, j) {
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
			for _, l := range ComputeComponentLoad(c.ir, cat, alone, c.killed) {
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
// journey after all, because the fault took something it relies on. A journey can be undecided further on and
// still certainly reach what comes before.
func arrivalInDoubt(design *IR, cat ServiceCatalogue, cases []faultedDesign, j DeclaredJourney) bool {
	reached := ComputeJourneyFlow(cases[0].ir, cat, j, cases[0].killed).ReachedByGroup
	n := 0
	for n < len(reached) && len(reached[n]) > 0 {
		n++
	}
	j.Path, j.Fallback, j.IAMCheck = j.Path[:n], nil, nil
	for _, c := range cases {
		if lost, _ := lostUnderPath(design, j, c.killed); lost != "" {
			return true
		}
	}
	return false
}
