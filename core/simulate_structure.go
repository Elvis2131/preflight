package core

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"preflight/core/internal/analyse"
)

// The structural half of /simulate: which data stores each entry point could reach over the connections
// the design draws, before and after the fault. It walks the request-flow graph (flowGraph) only.
// Containment, security groups, route tables and depends_on are not connections between services.

// JourneyStatus is the fate of one entry-point/data-store pair.
type JourneyStatus string

const (
	// JourneySurvives: a drawn path connected the pair before the fault and one still does.
	JourneySurvives JourneyStatus = "survives"
	// JourneyLost: a drawn path connected the pair and none is left, or the store itself was taken down
	// in a design that does not say what is connected to it.
	JourneyLost JourneyStatus = "lost"
	// JourneyNeverConnected: the design draws its traffic and no path leads from this entry point to this
	// store. It is neither a survivor nor severed.
	JourneyNeverConnected JourneyStatus = "never_connected"
	// JourneyNotAssessable: the design does not draw its traffic, or a connection on the way could not be
	// resolved, so whether the pair is connected is unknown. Or the only way there leads over a connection
	// traffic does not get past.
	JourneyNotAssessable JourneyStatus = "not_assessable"
)

// Structural verdict values. See SimulateResponse.Verdict.
const (
	VerdictUnaffected  = "unaffected"
	VerdictDegraded    = "degraded"
	VerdictTotalOutage = "total_outage"
)

const noTrafficDrawnReason = "this design does not say which services send traffic to which: it has no traffic connection between services (Terraform describes resources, not requests). What the fault cuts off cannot be worked out from it. Declare a journey, or draw the connections on the canvas"

func isDataStore(t NodeType) bool {
	switch t {
	case NodeTypeManagedDatabase, NodeTypeCache, NodeTypeQueueStream, NodeTypeObjectStore:
		return true
	}
	return false
}

// reach is what one entry point leads to: sure follows resolved connections only, possible also follows
// the ones whose end could not be resolved, and drawn every one, also those traffic does not get past.
type reach struct{ sure, possible, drawn map[string]bool }

// connectionsThatStopTraffic is the pairs of components joined only by arrows nobody documents or the provider does not
// support, with the answer about them. Traffic does not continue past one (ADR-009).
func connectionsThatStopTraffic(ir *IR, cat ServiceCatalogue) map[[2]string]ConnectionCheck {
	best := map[[2]string]ConnectionCheck{}
	for _, c := range AnswerArrows(ir, cat) {
		pair := [2]string{c.From, c.To}
		if was, seen := best[pair]; !seen || verdictRank(c.Check.Verdict) > verdictRank(was.Verdict) {
			best[pair] = c.Check
		}
	}
	maps.DeleteFunc(best, func(_ [2]string, c ConnectionCheck) bool { return !isConnectionProblem(statusOfVerdict(c.Verdict)) })
	return best
}

// serviceReach computes reach for every entry, skipping killed nodes.
func serviceReach(ir *IR, entries []string, stops map[[2]string]ConnectionCheck, killed map[string]bool) map[string]reach {
	drawnAdj, _, services := flowGraph(ir)
	sureAdj, possibleAdj := map[string][]string{}, map[string][]string{}
	add := func(adj map[string][]string, from, to string) {
		if _, stopped := stops[[2]string{from, to}]; !stopped {
			adj[from] = append(adj[from], to)
		}
	}
	for from, tos := range drawnAdj {
		for _, to := range tos {
			add(sureAdj, from, to)
			add(possibleAdj, from, to)
		}
	}
	for _, e := range ir.Edges {
		if flowEdgeType(e.Type) && e.Resolution != ResolutionKnown && services[e.From] && services[e.To] {
			add(possibleAdj, e.From, e.To)
			drawnAdj[e.From] = append(drawnAdj[e.From], e.To)
		}
	}
	out := map[string]reach{}
	for _, entry := range entries {
		out[entry] = reach{sure: walkFrom(sureAdj, entry, killed), possible: walkFrom(possibleAdj, entry, killed), drawn: walkFrom(drawnAdj, entry, killed)}
	}
	return out
}

// stoppedBefore is why something an entry point leads to never got its traffic, or "" when all of it did.
func stoppedBefore(was map[string]reach, stops map[[2]string]ConnectionCheck) string {
	var found [][2]string
	for pair := range stops {
		for _, r := range was {
			if r.possible[pair[0]] && !r.possible[pair[1]] {
				found = append(found, pair)
				break
			}
		}
	}
	if len(found) == 0 {
		return ""
	}
	slices.SortFunc(found, func(a, b [2]string) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1])) })
	more := ""
	if len(found) > 1 {
		more = fmt.Sprintf(" (and %d more like it)", len(found)-1)
	}
	return fmt.Sprintf("traffic does not get past the connection from %s to %s%s, with or without the fault, so the fault cannot be said to leave this design unaffected. %s",
		found[0][0], found[0][1], more, strings.TrimSuffix(stops[found[0]].Reason, "."))
}

func walkFrom(adj map[string][]string, start string, killed map[string]bool) map[string]bool {
	seen := map[string]bool{}
	if killed[start] {
		return seen
	}
	seen[start] = true
	queue := []string{start}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, next := range adj[cur] {
			if !seen[next] && !killed[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	return seen
}

// drawsTraffic reports whether the design as a whole draws its request paths. Load-balancer targets read
// from Terraform attachments do not count: they are true facts, but the other connections are missing, so
// the absence of a path proves nothing.
func drawsTraffic(ir *IR) (drawn, anyConnection bool) {
	_, _, services := flowGraph(ir)
	for _, e := range ir.Edges {
		if !flowEdgeType(e.Type) || !services[e.From] || !services[e.To] {
			continue
		}
		anyConnection = true
		if e.RawAttributes["registration_scope"] != registrationAttachmentsOnly {
			drawn = true
		}
	}
	return drawn, anyConnection
}

type structuralResult struct {
	journeys         []Journey
	severed, cascade []string
	verdict          AssessmentEnvelope
}

// structuralImpact compares what the entry points reach in before (the design as drawn) with what the
// surviving ones reach in after (the same design with the fault applied). stops is connectionsThatStopTraffic of before.
func structuralImpact(before, after *IR, stops map[[2]string]ConnectionCheck, killed map[string]bool, prov Provenance) structuralResult {
	adj, entries, services := flowGraph(before)
	was, is := serviceReach(before, entries, stops, nil), serviceReach(after, entries, stops, killed)
	drawn, anyConnection := drawsTraffic(before)

	var stores, alive []string
	for _, n := range before.Nodes {
		if isDataStore(n.Type) {
			stores = append(stores, n.ID)
		}
	}
	sort.Strings(stores)
	for _, e := range entries {
		if !killed[e] {
			alive = append(alive, e)
		}
	}

	res := structuralResult{journeys: make([]Journey, 0, len(stores)*len(alive))}
	connected, severedSet := 0, map[string]bool{}
	var undecided []string // stores the fault may or may not have cut off
	for _, store := range stores {
		for _, e := range alive {
			st := pairJourneyStatus(was[e], is[e], store, killed[store], drawn)
			res.journeys = append(res.journeys, Journey{EntryPoint: e, Target: store, Survives: st == JourneySurvives, Status: st})
		}

		wasSure, wasPossible := reachedByAny(was, store)
		isSure, isPossible := reachedByAny(is, store)
		switch {
		case wasSure:
			connected++
			if !isSure && isPossible {
				undecided = append(undecided, store)
			} else if !isSure {
				severedSet[store] = true
			}
		case wasPossible && !isPossible:
			undecided = append(undecided, store)
		case !drawn && killed[store]:
			severedSet[store] = true
			undecided = append(undecided, store)
		}
	}

	cascadeSet := map[string]bool{}
	for id := range killed {
		cascadeSet[id] = true
	}
	servedBefore, servedAfter := 0, 0 // services behind an entry point
	isEntry := map[string]bool{}
	for _, e := range entries {
		isEntry[e] = true
	}
	for _, n := range before.Nodes {
		wasSure, _ := reachedByAny(was, n.ID)
		isSure, isPossible := reachedByAny(is, n.ID)
		if wasSure && !isSure && !isPossible {
			cascadeSet[n.ID] = true
		}
		if wasSure && !isEntry[n.ID] {
			servedBefore++
			if isSure {
				servedAfter++
			}
		}
	}

	// Lost services no entry point leads to, though they do send or receive traffic, or the design does not say
	// whether they do. What losing one of them cuts off is not covered by what the entry points still reach.
	exchanges, running := map[string]bool{}, 0
	for from, tos := range adj {
		exchanges[from] = true
		for _, to := range tos {
			exchanges[to] = true
		}
	}
	var aside []string
	for _, n := range before.Nodes {
		if !services[n.ID] {
			continue
		}
		if !killed[n.ID] {
			running++
		} else if _, led := reachedByAny(was, n.ID); !led && (exchanges[n.ID] || !drawn) {
			aside = append(aside, n.ID)
		}
	}
	sort.Strings(aside)

	// Ordered by hop distance from the failure along the request flow (PC-89), not alphabetically.
	var flowEdges []DirectedEdge
	for from, tos := range adj {
		for _, to := range tos {
			flowEdges = append(flowEdges, DirectedEdge{From: from, To: to})
		}
	}
	res.cascade = analyse.CascadeOrder(flowEdges, killed, cascadeSet)
	res.severed = analyse.CascadeOrder(flowEdges, killed, severedSet)

	stopped := stoppedBefore(was, stops)
	na := func(reason string) AssessmentEnvelope { return NotAssessable[any](reason, prov).ToEnvelope() }
	assessed := func(v string) AssessmentEnvelope { return Assessed[any](v, prov).ToEnvelope() }
	switch {
	case len(services) > 0 && running == 0:
		res.verdict = assessed(VerdictTotalOutage)
	case len(entries) == 0:
		res.verdict = na("this design has no entry point (a DNS record or a load balancer that nothing else sends traffic to), so there is no path from outside to follow")
	case len(alive) == 0:
		res.verdict = assessed(VerdictTotalOutage)
	case !anyConnection:
		res.verdict = na(noTrafficDrawnReason)
	case len(undecided) > 0:
		res.verdict = na(fmt.Sprintf("whether the fault cuts traffic off from %s cannot be decided: the design does not show, or could not resolve, what is connected to it", strings.Join(undecided, ", ")))
	case connected > 0 && len(severedSet) == connected:
		res.verdict = assessed(VerdictTotalOutage)
	case len(severedSet) > 0:
		res.verdict = assessed(VerdictDegraded)
	case connected == 0 && servedBefore > 0 && servedAfter == 0:
		res.verdict = assessed(VerdictTotalOutage)
	case stopped != "":
		res.verdict = na(stopped)
	case connected == 0 && servedBefore == 0:
		res.verdict = na("no connection leads from an entry point to any other service, so there is no traffic for the fault to cut off")
	case len(aside) > 0:
		res.verdict = na(fmt.Sprintf("no drawn path leads from an entry point to %s, so what its loss cuts off could not be worked out", strings.Join(aside, ", ")))
	default:
		res.verdict = assessed(VerdictUnaffected)
	}
	return res
}

func reachedByAny(r map[string]reach, id string) (sure, possible bool) {
	for _, one := range r {
		sure = sure || one.sure[id]
		possible = possible || one.possible[id]
	}
	return sure, possible
}

func pairJourneyStatus(was, is reach, store string, storeKilled, drawn bool) JourneyStatus {
	switch {
	case was.sure[store] && is.sure[store]:
		return JourneySurvives
	case was.sure[store] && !is.possible[store]:
		return JourneyLost
	case was.drawn[store]:
		return JourneyNotAssessable
	case drawn:
		return JourneyNeverConnected
	case storeKilled:
		return JourneyLost
	default:
		return JourneyNotAssessable
	}
}
