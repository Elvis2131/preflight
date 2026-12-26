package core

import (
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Losing one availability zone (fault type "zone_loss"). A zone is the availability_zone the design gives its
// subnets, so the fault follows placement: everything placed only in that zone goes together, and a component
// also placed in another zone keeps running there. Two things are never claimed: that what keeps running can
// carry the load (the design does not say how much capacity was in the lost zone), and that a component whose
// zone the design does not settle survived or was lost.

// ZoneSpreadAttr is the RawAttributes key ingest writes when the provider's documentation and the design settle
// whether a component runs in several zones. Absent means unknown.
const (
	ZoneSpreadAttr = "zone_spread"
	// ZoneSpreadRegional: the provider runs it across zones by itself, wherever the design draws it.
	ZoneSpreadRegional = "regional"
	// ZoneSpreadMulti: it runs in more than one of the zones it is placed in.
	ZoneSpreadMulti = "multi_zone"
	// ZoneSpreadSingle: it runs in one zone.
	ZoneSpreadSingle = "single_zone"
	// ZoneSpreadReasonAttr is why ingest withdrew a spread that the service has by default.
	ZoneSpreadReasonAttr = "zone_spread_reason"
)

// The work of an EKS cluster runs on its worker nodes, and Terraform places those apart from the cluster. Ingest
// writes the subnets they use (possibly none) and, when more of them may run elsewhere, why. Absent means the
// component is placed where it is drawn.
const (
	WorkerSubnetsAttr     = "worker_subnets"
	WorkerSubnetsOpenAttr = "worker_subnets_open"
)

const noWorkersStated = "the design does not say where its worker nodes run"

const (
	noStandbyStated   = "the design does not say whether it keeps a copy in another zone"
	whichZoneUnstated = "the design does not say in which of its zones it runs"
	copiesNotPlaced   = "it keeps copies in more than one zone, but the design places it only in the lost one"
)

// zoneNameRE accepts any plausible zone name ("eu-west-1a", "us-west-2-lax-1a", "1"). Anything else is not a
// zone the design states: "EU-WEST-1A" beside "eu-west-1a" must not read as a second zone.
var zoneNameRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// zoneImpact is what losing one or more zones does to each component. A component in none of the maps is not
// touched.
type zoneImpact struct {
	stops   map[string]bool   // placed only in the lost zones
	reduced map[string]bool   // keeps running in another zone, with an unknown share of its capacity gone
	unknown map[string]string // may or may not be lost, with the reason
	partial map[string]bool   // those of them that may also run somewhere the design does not show
	subnets map[string]bool   // the subnets in the lost zones
}

// placement is where the design puts things.
type placement struct {
	ir      *IR
	zoneOf  map[string]string   // subnet -> zone; "" when not stated
	parents map[string][]Edge   // component -> its contained_in edges
	byZone  map[string][]string // zone -> its subnets, in ID order
	unzoned []string            // subnets whose zone is not stated, in ID order
}

func placementOf(ir *IR) placement {
	p := placement{ir: ir, zoneOf: map[string]string{}, parents: map[string][]Edge{}, byZone: map[string][]string{}}
	for _, n := range ir.Nodes {
		// The two ways the request engine recognises a subnet (isSubnet).
		if n.Type != NodeTypeNetworkBoundary {
			continue
		}
		if _, routed := explicitRouteTable(ir, n.ID); !routed && n.RawAttributes["network_role"] != "subnet" {
			continue
		}
		zone, _ := n.RawAttributes["availability_zone"].(string)
		if !zoneNameRE.MatchString(zone) {
			zone = ""
		}
		p.zoneOf[n.ID] = zone
		if zone == "" {
			p.unzoned = append(p.unzoned, n.ID)
		} else {
			p.byZone[zone] = append(p.byZone[zone], n.ID)
		}
	}
	sort.Strings(p.unzoned)
	for _, subnets := range p.byZone {
		sort.Strings(subnets)
	}
	for _, e := range ir.Edges {
		if e.Type == EdgeTypeContainedIn {
			p.parents[e.From] = append(p.parents[e.From], e)
		}
	}
	return p
}

// isSetting reports whether n is a network, a rule set, a route table or a subnet group: something the design
// configures, not something that runs in a zone. A NAT gateway runs (its provider data gives it a zone), and a
// service this project has not mapped may.
func isSetting(n Node) bool {
	return n.Type == NodeTypeNetworkBoundary && n.RawAttributes["capability_level"] != nil && n.RawAttributes[ZoneSpreadAttr] == nil
}

func (p placement) isSubnet(id string) bool {
	_, ok := p.zoneOf[id]
	return ok
}

func (p placement) zones() []string { return sortedKeys(p.byZone) }

// noZone says why the zone of a subnet is not known.
func (p placement) noZone(subnet string) string {
	n, _ := findNode(p.ir, subnet)
	if len(UnresolvedInputs(n, AffectsZone)) > 0 {
		return "the zone of " + subnet + " could not be read"
	}
	if stated, _ := n.RawAttributes["availability_zone"].(string); stated != "" {
		return fmt.Sprintf("%q, stated for %s, is not a zone name", stated, subnet)
	}
	return "no zone is stated for " + subnet
}

// noZones says why there is no zone to lose.
func (p placement) noZones() string {
	why := "no subnet has an availability zone"
	var whys []string
	stated := false
	for _, s := range p.unzoned {
		n, _ := findNode(p.ir, s)
		stated = stated || len(UnresolvedInputs(n, AffectsZone)) > 0 || n.RawAttributes["availability_zone"] != nil
		whys = append(whys, p.noZone(s))
	}
	if stated {
		why = strings.Join(whys, "; ")
	}
	return "this design does not say which zone anything runs in (" + why + "), so the loss of one zone cannot be worked out. Place the components in subnets and give each subnet its zone"
}

// subnetsOf lists the subnets n is placed in, directly or through a subnet group, and why that list may be
// incomplete ("" when it is not).
func (p placement) subnetsOf(n Node) (subnets []string, incomplete string) {
	seen, queue := map[string]bool{n.ID: true}, []Node{n}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if unread := UnresolvedInputs(cur, AffectsPlacement); len(unread) > 0 && incomplete == "" {
			incomplete = "where it is placed could not be read (" + cur.ID + ": " + unread[0] + ")"
		}
		for _, e := range p.parents[cur.ID] {
			if seen[e.To] {
				continue
			}
			seen[e.To] = true
			parent, ok := findNode(p.ir, e.To)
			switch {
			case !ok || e.Resolution != ResolutionKnown:
				if incomplete == "" {
					incomplete = "where it is placed could not be resolved (" + e.To + ")"
				}
			case p.isSubnet(e.To):
				subnets = append(subnets, e.To)
			default:
				queue = append(queue, parent)
			}
		}
	}
	sort.Strings(subnets)
	return subnets, incomplete
}

// workerSubnets returns the subnets n's worker nodes use, why there may be more, and whether n has worker nodes
// that are placed apart from it.
func workerSubnets(n Node) (subnets []string, open string, apart bool) {
	stated, apart := n.RawAttributes[WorkerSubnetsAttr]
	open, _ = n.RawAttributes[WorkerSubnetsOpenAttr].(string)
	return stringList(stated), open, apart
}

// onlyZone returns the one zone a component is in, or why there is no single answer.
func (p placement) onlyZone(id string) (zone, reason string) {
	n, ok := findNode(p.ir, id)
	if !ok {
		return "", id + " is not in this design"
	}
	switch spread := n.RawAttributes[ZoneSpreadAttr]; {
	case spread == ZoneSpreadRegional, spread == ZoneSpreadMulti && isDataStore(n.Type):
		return "", id + " runs in several zones"
	}
	if why, _ := n.RawAttributes[ZoneSpreadReasonAttr].(string); why != "" {
		return "", id + ": " + why
	}
	subnets, incomplete := p.subnetsOf(n)
	if workers, open, apart := workerSubnets(n); apart {
		subnets, incomplete = workers, open
	}
	zones := map[string]bool{}
	for _, s := range subnets {
		if p.zoneOf[s] == "" {
			return "", p.noZone(s) + ", where " + id + " is placed"
		}
		zones[p.zoneOf[s]] = true
	}
	switch {
	case incomplete != "":
		return "", id + ": " + incomplete
	case len(zones) == 0:
		return "", "the design does not say which zone " + id + " is in"
	case len(zones) > 1:
		return "", id + " is placed in several zones (" + strings.Join(sortedKeys(zones), ", ") + ")"
	}
	return sortedKeys(zones)[0], ""
}

// lose works out the loss of the given zones. ok is false, with a reason, when the design has no placement to
// go on or does not use one of the zones.
func (p placement) lose(zones []string) (impact zoneImpact, ok bool, reason string) {
	if len(p.byZone) == 0 {
		return zoneImpact{}, false, p.noZones()
	}
	impact = zoneImpact{stops: map[string]bool{}, reduced: map[string]bool{}, unknown: map[string]string{}, partial: map[string]bool{}, subnets: map[string]bool{}}
	lost := map[string]bool{}
	for _, z := range zones {
		subnets, used := p.byZone[z]
		if !used {
			reason = fmt.Sprintf("no subnet in this design is in zone %q. Its zones are %s", z, strings.Join(p.zones(), ", "))
			for _, s := range p.unzoned {
				reason += "; " + p.noZone(s)
			}
			return zoneImpact{}, false, reason
		}
		lost[z] = true
		for _, s := range subnets {
			impact.subnets[s], impact.stops[s] = true, true
		}
	}
	for _, n := range p.ir.Nodes {
		if p.isSubnet(n.ID) {
			continue
		}
		switch fate, why := p.fateOf(n, lost); fate {
		case fateStops:
			impact.stops[n.ID] = true
		case fateReduced:
			impact.reduced[n.ID] = true
		case fateUnknown:
			impact.unknown[n.ID] = why
			placed, incomplete := p.subnetsOf(n)
			left := slices.DeleteFunc(placed, func(s string) bool { return impact.subnets[s] })
			impact.partial[n.ID] = incomplete != "" || len(left) == 0
		}
	}
	return impact, true, ""
}

type zoneFate int

const (
	fateUntouched zoneFate = iota
	fateReduced
	fateStops
	fateUnknown
)

func (p placement) fateOf(n Node, lost map[string]bool) (zoneFate, string) {
	spread, _ := n.RawAttributes[ZoneSpreadAttr].(string)
	if spread == ZoneSpreadRegional {
		return fateReduced, ""
	}
	if why, _ := n.RawAttributes[ZoneSpreadReasonAttr].(string); why != "" {
		return fateUnknown, why // wherever the design draws it
	}
	subnets, incomplete := p.subnetsOf(n)
	inLost, kept, lostZones := 0, 0, map[string]bool{}
	for _, s := range subnets {
		switch zone := p.zoneOf[s]; {
		case zone == "":
			if incomplete == "" {
				incomplete = p.noZone(s) + ", where it is placed"
			}
		case lost[zone]:
			inLost++
			lostZones[zone] = true
		default:
			kept++
		}
	}
	if workers, open, apart := workerSubnets(n); apart {
		return p.fateOfWorkers(workers, open, lost, inLost > 0 || incomplete != "")
	}
	keepsData := isDataStore(n.Type)

	// A zone stated on the component itself (an instance, a single-zone database).
	if own, _ := n.RawAttributes["availability_zone"].(string); zoneNameRE.MatchString(own) && spread != ZoneSpreadMulti && (keepsData || spread == ZoneSpreadSingle || len(subnets) == 0) {
		switch {
		case !lost[own]:
			return fateUntouched, ""
		case keepsData && spread != ZoneSpreadSingle:
			return fateUnknown, noStandbyStated
		}
		return fateStops, ""
	}

	if len(subnets) == 0 && incomplete == "" {
		switch {
		case n.Type == NodeTypeExternalDependency:
			return fateUntouched, "" // outside this design
		case spread == ZoneSpreadMulti:
			return fateReduced, ""
		case isSetting(n):
			return fateUntouched, ""
		}
		return fateUnknown, "the design does not say which zone it runs in"
	}

	switch {
	case inLost == 0 && incomplete == "":
		return fateUntouched, ""
	case kept == 0 && incomplete == "" && keepsData && spread == ZoneSpreadMulti && len(lostZones) == 1:
		return fateUnknown, copiesNotPlaced
	case kept == 0 && incomplete == "":
		return fateStops, ""
	case kept == 0:
		return fateUnknown, incomplete
	// An instance, a NAT gateway or a single-zone database drawn in several subnets is in one of them.
	case spread == ZoneSpreadSingle:
		return fateUnknown, whichZoneUnstated
	case !keepsData:
		return fateReduced, ""
	// A data store in several subnets runs in one or two of their zones, not in all of them.
	case spread != ZoneSpreadMulti:
		return fateUnknown, noStandbyStated
	case len(lostZones) > 1:
		return fateUnknown, "all of its copies may have been in the lost zones"
	case incomplete != "" && len(lost) > 1:
		return fateUnknown, incomplete
	}
	return fateReduced, ""
}

// fateOfWorkers decides by where the worker nodes run. touched says that the component itself has, or may have,
// a subnet in a lost zone.
func (p placement) fateOfWorkers(workers []string, open string, lost map[string]bool, touched bool) (zoneFate, string) {
	inLost, kept := 0, 0
	for _, s := range workers {
		switch zone := p.zoneOf[s]; {
		case zone == "":
			open = p.noZone(s) + ", where its worker nodes run"
		case lost[zone]:
			inLost++
		default:
			kept++
		}
	}
	switch {
	case kept > 0 && inLost == 0 && open == "" && !touched:
		return fateUntouched, ""
	case kept > 0:
		return fateReduced, ""
	case open != "":
		return fateUnknown, open
	case inLost == 0:
		return fateUnknown, noWorkersStated
	}
	return fateStops, ""
}

// withoutLostSubnets returns a copy of ir in which every component that is not certainly lost is placed, and has
// its worker nodes, only in the subnets that are left.
func (z zoneImpact) withoutLostSubnets(ir *IR) *IR {
	out := *ir
	out.Nodes = slices.Clone(ir.Nodes)
	for i, n := range out.Nodes {
		workers, _, apart := workerSubnets(n)
		if !apart || z.stops[n.ID] {
			continue
		}
		out.Nodes[i].RawAttributes = maps.Clone(n.RawAttributes)
		out.Nodes[i].RawAttributes[WorkerSubnetsAttr] = slices.DeleteFunc(slices.Clone(workers), func(s string) bool { return z.subnets[s] })
	}
	out.Edges = make([]Edge, 0, len(ir.Edges))
	for _, e := range ir.Edges {
		if e.Type != EdgeTypeContainedIn || !z.subnets[e.To] || z.stops[e.From] {
			out.Edges = append(out.Edges, e)
		}
	}
	return &out
}

// withGatewaysLost makes the routes that lead to a lost gateway lead nowhere (WithNATGatewayLost for several), and
// marks the lost private endpoints.
func withGatewaysLost(ir *IR, lost map[string]bool) *IR {
	out := *ir
	out.Nodes = withEndpointsLost(ir.Nodes, lost)
	out.Edges = make([]Edge, 0, len(ir.Edges))
	for _, e := range ir.Edges {
		if e.Type == EdgeTypeRoutesTo && lost[e.To] {
			if n, ok := findNode(ir, e.To); ok && n.Type == NodeTypeNetworkBoundary {
				e.To = removedRouteTargetPrefix + e.To
			}
		}
		out.Edges = append(out.Edges, e)
	}
	return &out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// summary says what happens to the design's running parts.
func (p placement) summary(z zoneImpact) string {
	var stops, reduced, unknown []string
	for _, n := range p.ir.Nodes {
		if isSetting(n) || p.isSubnet(n.ID) {
			continue
		}
		why, open := z.unknown[n.ID]
		switch {
		case z.stops[n.ID]:
			id := n.ID
			if _, _, apart := workerSubnets(n); apart {
				id += " (all its worker nodes run there)"
			}
			stops = append(stops, id)
		case z.reduced[n.ID]:
			reduced = append(reduced, n.ID)
		case open:
			unknown = append(unknown, n.ID+" ("+why+")")
		}
	}
	var parts []string
	for _, group := range []struct {
		label string
		ids   []string
	}{
		{"Stops: ", stops},
		{"Keeps running in another zone, though how much capacity is left is not known: ", reduced},
		{"Could not be decided: ", unknown},
	} {
		if len(group.ids) > 0 {
			sort.Strings(group.ids)
			parts = append(parts, group.label+strings.Join(group.ids, ", ")+".")
		}
	}
	if len(parts) == 0 {
		return "Nothing that runs is placed only in this zone."
	}
	return strings.Join(parts, " ")
}

func (z zoneImpact) touched(id string) bool {
	_, unknown := z.unknown[id]
	return unknown || z.reduced[id]
}

// because lists components and why their fate is unknown.
func (z zoneImpact) because(ids []string) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, id+" ("+z.unknown[id]+")")
	}
	return strings.Join(parts, ", ")
}

// allLost is killed plus every component that may have been lost. The answers worked out with only the certain
// losses and with all of these bracket the truth: losing more never brings traffic back.
func (z zoneImpact) allLost(killed map[string]bool) map[string]bool {
	out := make(map[string]bool, len(killed)+len(z.unknown))
	for id := range killed {
		out[id] = true
	}
	for id := range z.unknown {
		out[id] = true
	}
	return out
}

// settleStructure keeps the structural answers that hold whether the unknown components are up or lost, and
// withdraws the rest. best has only the certain losses, worst has them all.
func (z zoneImpact) settleStructure(design *IR, best, worst structuralResult, prov Provenance) structuralResult {
	type pair struct{ entry, store string }
	stillThere := map[pair]bool{}
	for _, j := range worst.journeys {
		stillThere[pair{j.EntryPoint, j.Target}] = j.Status == JourneySurvives
	}
	for i, j := range best.journeys {
		if j.Status == JourneySurvives && !stillThere[pair{j.EntryPoint, j.Target}] {
			best.journeys[i].Status, best.journeys[i].Survives = JourneyNotAssessable, false
		}
	}
	if best.verdict.State == AssessmentStateAssessed && !reflect.DeepEqual(best.verdict, worst.verdict) {
		_, entries, _ := flowGraph(design)
		reached := serviceReach(design, entries, nil, nil)
		var matter []string
		for _, id := range sortedKeys(z.unknown) {
			if _, possible := reachedByAny(reached, id); possible {
				matter = append(matter, id)
			}
		}
		if len(matter) == 0 {
			matter = sortedKeys(z.unknown)
		}
		best.verdict = NotAssessable[any]("what this cuts off depends on components that may or may not be in the lost zone: "+z.because(matter), prov).ToEnvelope()
	}
	return best
}

// settleFlows does the same for the declared journeys. A component that may also run where the design cannot be
// read has a way through that best did not try, so best cannot call its journey broken either.
func (z zoneImpact) settleFlows(design *IR, workload Workload, killed map[string]bool, best, worst []JourneyFlowResult) {
	for i := range best {
		b, w := &best[i], worst[i]
		j := workload.Journeys[i]
		onPath, partial := map[string]bool{}, false
		for _, id := range journeyMembers(j) {
			onPath[id] = true
			partial = partial || z.partial[id]
		}
		if b.Flows || b.Degraded {
			if b.Flows == w.Flows && b.Degraded == w.Degraded {
				continue
			}
		} else if !partial || surelyCut(j, killed) {
			continue
		}
		var matter []string
		for _, id := range sortedKeys(z.unknown) {
			under := false
			if !onPath[id] {
				lost, _ := lostUnderPath(design, j, map[string]bool{id: true})
				under = lost != ""
			}
			if onPath[id] || under {
				matter = append(matter, id)
			}
		}
		if len(matter) == 0 {
			matter = sortedKeys(z.unknown)
		}
		b.Flows, b.Degraded, b.DegradedVia, b.NotAssessable = false, false, "", true
		b.BlockedAt = matter[0]
		b.BlockedReason = "it depends on components that may or may not be in the lost zone: " + z.because(matter)
	}
}

// surelyCut reports whether each path j declares has a position whose every member is lost.
func surelyCut(j DeclaredJourney, killed map[string]bool) bool {
	cut := func(path []string) bool {
		for _, hop := range path {
			lost := true
			for _, m := range splitJourneyHopGroup(hop) {
				lost = lost && killed[m]
			}
			if lost {
				return true
			}
		}
		return false
	}
	return cut(j.Path) && (j.Fallback == nil || cut(j.Fallback.Path))
}

// journeyMembers lists every component a journey names, on its path and its fallback.
func journeyMembers(j DeclaredJourney) []string {
	hops := j.Path
	if j.Fallback != nil {
		hops = append(append([]string(nil), hops...), j.Fallback.Path...)
	}
	var out []string
	for _, hop := range hops {
		for _, m := range splitJourneyHopGroup(hop) {
			if m != JourneyInternetSentinel {
				out = append(out, m)
			}
		}
	}
	return out
}

// lostShare says why a component's remaining capacity is not known.
func (z zoneImpact) lostShare(id string) string {
	if why, ok := z.unknown[id]; ok {
		return fmt.Sprintf("whether %s is still running is not known: %s", id, why)
	}
	return fmt.Sprintf("%s keeps running in another zone, but the design does not say how much of its capacity was in the lost zone", id)
}

// settleCapacity withdraws a surviving-capacity figure that counts a component which lost a zone, or may have.
func (z zoneImpact) settleCapacity(ir *IR, capacity AssessmentEnvelope, killed map[string]bool, prov Provenance) AssessmentEnvelope {
	if capacity.State != AssessmentStateAssessed {
		return capacity
	}
	var parts []string
	for _, n := range ir.Nodes {
		if isAppTier(n.Type) && !killed[n.ID] && z.touched(n.ID) {
			parts = append(parts, z.lostShare(n.ID))
		}
	}
	if len(parts) == 0 {
		return capacity
	}
	sort.Strings(parts)
	return NotAssessable[any](strings.Join(parts, "; "), prov).ToEnvelope()
}

// settleLoad withdraws the capacity from before the loss, and what was worked out from it, from every component
// that lost a zone or may have.
func (z zoneImpact) settleLoad(load []ComponentLoad) {
	for i := range load {
		if l := &load[i]; z.touched(l.NodeID) {
			l.Capacity, l.Utilization, l.NotAssessableReason = nil, nil, z.lostShare(l.NodeID)
		}
	}
}
