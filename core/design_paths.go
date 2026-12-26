package core

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
)

const (
	// maxDesignPaths is how many paths a test of a whole design lists.
	maxDesignPaths = 100
	// maxDesignExpansions bounds the search for them, over all pairs of ends together.
	maxDesignExpansions = 10 * maxFlowExpansions
)

// CheckedPath is one way through the design and its answer.
type CheckedPath struct {
	Nodes  []string  `json:"nodes"`
	Status HopStatus `json:"status" jsonschema:"enum=works,enum=makes_sense_network_not_checked,enum=blocked,enum=no_documented_way,enum=not_supported,enum=could_not_check,description=The answer of the first connection that stops the traffic. When none does: the weakest one."`
	// StoppedAt is the component the path does not reach, or may not. Absent when the path works.
	StoppedAt string `json:"stopped_at,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// PathsCut says that the list of paths is not complete.
type PathsCut struct {
	Shown int `json:"shown"`
	Limit int `json:"limit" jsonschema:"description=The most paths listed from one start to one end or in the whole answer, whichever cut the list."`
	// Reason says in words what was left out.
	Reason string `json:"reason"`
}

// path gives a path the answers of its connections, as a journey over it would. A name on the way is only looked up:
// the request goes from the component before it to the one after it.
func (d designRun) path(nodes []string) CheckedPath {
	out := CheckedPath{Nodes: nodes, Status: HopWorks}
	var lookups []string
	source := ""
	if d.isName(nodes[0]) {
		lookups = []string{nodes[0]}
	} else {
		source = nodes[0]
	}
	for i := 1; i < len(nodes); i++ {
		to := nodes[i]
		if d.isName(to) {
			lookups = append(lookups, to)
			continue
		}
		var c CheckedConnection
		switch {
		case len(lookups) == 0 && d.leads[[2]string{source, to}]:
			// The component before it only says where to go, so the request comes from whoever asked it.
			if c = d.wayIn([]string{source}, to); i > 1 {
				c = d.throughNames(nodes[i-2], to, []string{source})
			}
		case len(lookups) == 0:
			c = d.between[[2]string{source, to}]
		case source == "":
			c = d.between[[2]string{nodes[i-1], to}]
			if in := d.wayIn(lookups, to); in.Status.rank() > c.Status.rank() {
				c = in
			}
		default:
			c = d.throughNames(source, to, lookups)
		}
		if c.Status.rank() > out.Status.rank() {
			out.Status, out.StoppedAt, out.Reason = c.Status, to, c.Reason
		}
		if c.Status.refused() {
			return out
		}
		source, lookups = to, nil
	}
	if last := nodes[len(nodes)-1]; len(lookups) > 0 && out.Status.rank() < HopCouldNotCheck.rank() {
		out.Status, out.StoppedAt, out.Reason = HopCouldNotCheck, last, stoppedAt(last, HopCouldNotCheck, onlyLookedUp+", and the design does not show where the name leads")
	}
	return out
}

func (d designRun) isName(id string) bool {
	n, ok := findNode(d.ir, id)
	return ok && isNameResolution(n)
}

// wayIn checks the request that follows when somebody the design does not show looks up a name. Who that is only a
// journey can say. Until one does, nothing says that anybody gets in.
func (d designRun) wayIn(names []string, to string) CheckedConnection {
	var callers []string
	for _, name := range names {
		callers = append(callers, d.ports.through[[2]string{name, to}]...)
	}
	if len(d.ports.over[[2]string{JourneyInternetSentinel, to}]) > 0 {
		callers = append(callers, JourneyInternetSentinel)
	}
	if len(callers) == 0 {
		why := "the design does not show who looks up " + joinWith(names, "and") + ", so whether they get in to " + to + " is not known. Declare a journey that starts at the internet, or at whoever calls, to check it"
		return CheckedConnection{Status: HopNetworkNotChecked, Reason: stoppedAt(to, HopNetworkNotChecked, why)}
	}
	var worst CheckedConnection
	for i, from := range sortedUnique(callers) {
		if c := d.throughNames(from, to, names); i == 0 || c.Status.rank() > worst.Status.rank() {
			worst = c
		}
	}
	return worst
}

// throughNames checks the request a component sends after looking up names, by the best of the arrows that carry it.
func (d designRun) throughNames(source, to string, lookups []string) CheckedConnection {
	var best CheckedConnection
	for i, h := range asDrawn(d.ir, lookups, Hop{From: source, To: to, SourceCIDR: anyAddress}) {
		if c := d.hop(h); i == 0 || c.Status.rank() < best.Status.rank() {
			best = c
		}
	}
	return best
}

// designPaths lists the paths from every start of the design to every end, shortest first for each pair.
func designPaths(ir *IR) (paths [][]string, cut *PathsCut) {
	adj, _, _ := flowGraph(ir)
	for from, tos := range adj {
		adj[from] = slices.DeleteFunc(tos, func(to string) bool { return to == from }) // an arrow to itself leads nowhere
	}
	back := reversed(adj)
	starts := flowStarts(ir, adj, back)
	ends := flowEnds(adj, back, distancesFrom(adj, starts...))

	incomplete, why := 0, "" // how many pairs of ends have paths that are not listed, and what is left out for the first
	spent := 0
	for _, start := range starts {
		reached := distancesFrom(adj, start)
		for _, end := range ends {
			steps, ok := reached[end]
			if !ok || end == start {
				continue
			}
			room := maxDesignPaths - len(paths)
			full := room == 0 || spent >= maxDesignExpansions
			var found [][]string
			more := true
			if !full && steps < MaxFlowHops { // with more steps even the shortest path is too long to list
				found, more = searchFlowPaths(adj, []string{start}, nil, end, distancesFrom(back, end), &spent)
			}
			if full || len(found) > room {
				paths = append(paths, found[:min(len(found), room)]...)
				return paths, &PathsCut{Shown: len(paths), Limit: maxDesignPaths,
					Reason: fmt.Sprintf("The design has more paths than the %d listed. Every connection is still checked on its own.", len(paths))}
			}
			paths = append(paths, found...)
			if !more {
				continue
			}
			if incomplete++; incomplete > 1 {
				continue
			}
			why = fmt.Sprintf("Longer paths may lead from %s to %s: only those of up to %d components are listed.", start, end, MaxFlowHops)
			if len(found) == MaxFlowPaths {
				why = fmt.Sprintf("More than %d paths lead from %s to %s, and only the shortest %d are listed.", MaxFlowPaths, start, end, MaxFlowPaths)
			}
		}
	}
	if incomplete == 0 {
		return paths, nil
	}
	if others := incomplete - 1; others > 0 {
		why += fmt.Sprintf(" Paths are also left out between %d other pairs of ends.", others)
	}
	return paths, &PathsCut{Shown: len(paths), Limit: MaxFlowPaths, Reason: why + " Every connection is still checked on its own."}
}

// flowStarts lists the services no connection leads to. A loop nothing leads into has none, so one of its services is
// picked: a DNS or load balancer one if there is one, then the first by ID.
func flowStarts(ir *IR, adj, back map[string][]string) []string {
	var starts []string
	for id := range adj {
		if len(back[id]) == 0 && len(adj[id]) > 0 {
			starts = append(starts, id)
		}
	}
	reached := distancesFrom(adj, starts...)
	entry := map[string]bool{}
	for _, n := range ir.Nodes {
		entry[n.ID] = n.Type == NodeTypeDNS || n.Type == NodeTypeLoadBalancer
	}
	var rest []string
	for id := range adj {
		if _, ok := reached[id]; !ok && len(adj[id]) > 0 {
			rest = append(rest, id)
		}
	}
	slices.SortFunc(rest, func(a, b string) int {
		if entry[a] != entry[b] {
			if entry[a] {
				return -1
			}
			return 1
		}
		return cmp.Compare(a, b)
	})
	for _, id := range rest {
		if _, ok := reached[id]; !ok {
			starts = append(starts, id)
			for r := range distancesFrom(adj, id) {
				reached[r] = 0
			}
		}
	}
	sort.Strings(starts)
	return starts
}

// flowEnds lists the services that lead nowhere further. An answer is often drawn as an arrow of its own, back to the
// caller: a service whose every connection only goes back like that is an end too.
func flowEnds(adj, back map[string][]string, fromStart map[string]int) []string {
	// loop is one loop's name for every service on it: two services share it when each leads to the other.
	loop := map[string]string{}
	loopOf := func(id string) string {
		if _, known := loop[id]; !known {
			leadsHere := distancesFrom(back, id)
			for reached := range distancesFrom(adj, id) {
				if _, ok := leadsHere[reached]; ok {
					loop[reached] = id
				}
			}
		}
		return loop[id]
	}
	var ends []string
	for id, dist := range fromStart {
		onward := slices.ContainsFunc(adj[id], func(next string) bool { return fromStart[next] > dist })
		if onward {
			continue
		}
		if slices.ContainsFunc(adj[id], func(next string) bool { return loopOf(next) != loopOf(id) }) {
			continue
		}
		ends = append(ends, id)
	}
	sort.Strings(ends)
	return ends
}
