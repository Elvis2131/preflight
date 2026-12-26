package core

import (
	"slices"
	"sort"
)

// Finding the path(s) between a start and an end the user picks, with no declared journey.
//
// The graph walked is the request-flow graph, nothing else:
//   - edges: routes_to and reads/writes, known (resolved) only. authenticates_via, replicates_to,
//     contained_in and depends_on are not request paths.
//   - nodes: services. A network_boundary node (subnet, security group, route table, VPC) is plumbing
//     the trace evaluates between two services, never a hop of its own.
//
// "internet" may be the start. It enters only through an entry point: a DNS or load-balancer node that
// no other service routes to. Reaching any other service from the internet is not assumed.
//
// Nothing here decides whether traffic flows. It only proposes which declared connections to follow;
// ComputeJourneyFlow gives the verdict for a chosen path.
const (
	// MaxFlowPaths is how many alternative paths are returned, shortest first.
	MaxFlowPaths = 5
	// MaxFlowHops bounds how many components one path has, so a dense graph cannot explode the search.
	MaxFlowHops = 12
	// maxFlowExpansions bounds the search itself, for the same reason.
	maxFlowExpansions = 100000
)

func flowEdgeType(t EdgeType) bool { return t == EdgeTypeRoutesTo || t == EdgeTypeReadsWrites }

// flowGraph is the request-flow adjacency: node ID -> sorted successor IDs.
func flowGraph(ir *IR) (adj map[string][]string, entries []string, services map[string]bool) {
	services = map[string]bool{}
	for _, n := range ir.Nodes {
		if n.Type != NodeTypeNetworkBoundary {
			services[n.ID] = true
		}
	}
	has := map[string]map[string]bool{}
	inbound := map[string]bool{}
	for _, e := range ir.Edges {
		if !flowEdgeType(e.Type) || e.Resolution != ResolutionKnown || !services[e.From] || !services[e.To] {
			continue
		}
		if has[e.From] == nil {
			has[e.From] = map[string]bool{}
		}
		has[e.From][e.To] = true
		inbound[e.To] = true
	}
	adj = map[string][]string{}
	for from, tos := range has {
		for to := range tos {
			adj[from] = append(adj[from], to)
		}
		sort.Strings(adj[from])
	}
	for _, n := range ir.Nodes {
		if (n.Type == NodeTypeDNS || n.Type == NodeTypeLoadBalancer) && !inbound[n.ID] {
			entries = append(entries, n.ID)
		}
	}
	sort.Strings(entries)
	return adj, entries, services
}

// FindFlowPaths returns up to MaxFlowPaths simple paths from start to end, shortest first and then in
// ID order, so the answer is deterministic. more says the design draws further paths that are not listed, or that
// the search stopped before it could rule them out. No path and more == false means no connection is drawn between
// them; nothing is guessed. start may be JourneyInternetSentinel; end may not.
func FindFlowPaths(ir *IR, start, end string) (paths [][]string, more bool) {
	if ir == nil || start == end || end == JourneyInternetSentinel {
		return nil, false
	}
	adj, entries, services := flowGraph(ir)
	if !services[end] {
		return nil, false
	}
	var starts []string
	var prefix []string
	if start == JourneyInternetSentinel {
		starts, prefix = entries, []string{JourneyInternetSentinel}
	} else if services[start] {
		starts = []string{start}
	} else {
		return nil, false
	}

	expansions := 0
	return searchFlowPaths(adj, starts, prefix, end, distancesFrom(reversed(adj), end), &expansions)
}

// searchFlowPaths lists the paths from any of starts to end. toEnd is the fewest connections from each service to end;
// a service without an entry cannot reach it. expansions counts the steps taken, and may be shared between searches.
func searchFlowPaths(adj map[string][]string, starts, prefix []string, end string, toEnd map[string]int, expansions *int) (paths [][]string, more bool) {
	limit := *expansions + maxFlowExpansions
	onPath := map[string]bool{}
	tooLong := false // a way on that would pass MaxFlowHops was not followed
	// walk lists the paths of exactly length components. It only takes steps from which end is still near enough.
	var walk func(cur string, path []string, length int)
	walk = func(cur string, path []string, length int) {
		if len(paths) > MaxFlowPaths || *expansions >= limit {
			return
		}
		*expansions++
		if cur == end {
			if len(path) == length {
				paths = append(paths, slices.Clone(path))
			}
			return
		}
		for _, next := range adj[cur] {
			left, reaches := toEnd[next]
			if !reaches || onPath[next] {
				continue
			}
			if len(path)+1+left > length {
				tooLong = tooLong || length == MaxFlowHops
				continue
			}
			onPath[next] = true
			walk(next, append(path, next), length)
			onPath[next] = false
		}
	}
	for length := 1; length <= MaxFlowHops && len(paths) <= MaxFlowPaths; length++ {
		for _, s := range starts {
			left, reaches := toEnd[s]
			if !reaches {
				continue
			}
			if len(prefix)+1+left > length {
				tooLong = tooLong || length == MaxFlowHops
				continue
			}
			onPath[s] = true
			walk(s, append(slices.Clone(prefix), s), length)
			onPath[s] = false
		}
	}
	if len(paths) > MaxFlowPaths {
		return paths[:MaxFlowPaths], true
	}
	return paths, tooLong || *expansions >= limit
}

// reversed turns every connection of adj around.
func reversed(adj map[string][]string) map[string][]string {
	out := map[string][]string{}
	for from, tos := range adj {
		for _, to := range tos {
			out[to] = append(out[to], from)
		}
	}
	return out
}

// distancesFrom counts the fewest connections from any of starts to each service it can reach, over adj.
func distancesFrom(adj map[string][]string, starts ...string) map[string]int {
	dist := map[string]int{}
	for _, s := range starts {
		dist[s] = 0
	}
	for queue := slices.Clone(starts); len(queue) > 0; queue = queue[1:] {
		for _, next := range adj[queue[0]] {
			if _, seen := dist[next]; !seen {
				dist[next] = dist[queue[0]] + 1
				queue = append(queue, next)
			}
		}
	}
	return dist
}

// NetworkBetween names the parts of the network, such as a VPN and a transit gateway, that the drawn arrows pass on the
// shortest way from start to end, and is empty when no arrows lead there. FindFlowPaths does not follow such a way: a
// flow is checked from one service to the next. An arrow of the network a component is placed in counts as its own.
func NetworkBetween(ir *IR, start, end string) []string {
	if ir == nil || start == end {
		return nil
	}
	parts := map[string]bool{}
	for _, n := range ir.Nodes {
		parts[n.ID] = n.Type == NodeTypeNetworkBoundary
	}
	adj := map[string][]string{}
	for _, e := range ir.Edges {
		if _, isRoute := e.RawAttributes["destination_cidr"]; !isRoute && flowEdgeType(e.Type) && e.Resolution == ResolutionKnown {
			adj[e.From] = append(adj[e.From], e.To)
		}
	}
	startNets, endNets := networksAround(ir, start), networksAround(ir, end)
	starts := []string{start}
	if start == JourneyInternetSentinel {
		_, starts, _ = flowGraph(ir)
	}
	for _, id := range sortedKeys(startNets) {
		if !endNets[id] {
			starts = append(starts, id)
		}
	}
	before := map[string]string{}
	for _, id := range starts {
		before[id] = ""
	}
	for queue := starts; len(queue) > 0; queue = queue[1:] {
		at := queue[0]
		if at == end || endNets[at] && !startNets[at] {
			var out []string
			for ; at != ""; at = before[at] {
				if parts[at] {
					out = append(out, at)
				}
			}
			slices.Reverse(out)
			return out
		}
		for _, id := range sortedUnique(slices.Clone(adj[at])) {
			if _, seen := before[id]; !seen {
				before[id] = at
				queue = append(queue, id)
			}
		}
	}
	return nil
}

// IsFlowPath reports whether path is a real path of the request-flow graph: every consecutive pair is a
// drawn connection, no node repeats, and the internet (if first) enters through an entry point. The
// server uses it so a client cannot ask for a verdict on a path the design does not draw.
func IsFlowPath(ir *IR, path []string) bool {
	if ir == nil || len(path) < 2 {
		return false
	}
	adj, entries, services := flowGraph(ir)
	seen := map[string]bool{}
	for i, id := range path {
		if seen[id] {
			return false
		}
		seen[id] = true
		switch {
		case i == 0 && id == JourneyInternetSentinel:
			ok := false
			for _, e := range entries {
				ok = ok || e == path[1]
			}
			if !ok {
				return false
			}
		case !services[id]:
			return false
		}
		if i == 0 || (i == 1 && path[0] == JourneyInternetSentinel) {
			continue
		}
		linked := false
		for _, next := range adj[path[i-1]] {
			linked = linked || next == id
		}
		if !linked {
			return false
		}
	}
	return true
}
