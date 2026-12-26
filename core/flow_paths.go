package core

import (
	"sort"
	"strings"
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
	// MaxFlowHops bounds a path's length so a dense graph cannot explode the search.
	MaxFlowHops = 12
	// maxFlowExpansions bounds the search itself, for the same reason.
	maxFlowExpansions = 20000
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
// ID order, so the answer is deterministic. An empty result means no connection is drawn between them;
// nothing is guessed. start may be JourneyInternetSentinel; end may not.
func FindFlowPaths(ir *IR, start, end string) [][]string {
	if ir == nil || start == end || end == JourneyInternetSentinel {
		return nil
	}
	adj, entries, services := flowGraph(ir)
	if !services[end] {
		return nil
	}
	var starts []string
	var prefix []string
	if start == JourneyInternetSentinel {
		starts, prefix = entries, []string{JourneyInternetSentinel}
	} else if services[start] {
		starts = []string{start}
	} else {
		return nil
	}

	var found [][]string
	expansions := 0
	onPath := map[string]bool{}
	var walk func(cur string, path []string)
	walk = func(cur string, path []string) {
		if expansions++; expansions > maxFlowExpansions {
			return
		}
		if cur == end {
			found = append(found, append([]string(nil), path...))
			return
		}
		if len(path) >= MaxFlowHops {
			return
		}
		for _, next := range adj[cur] {
			if onPath[next] {
				continue
			}
			onPath[next] = true
			walk(next, append(path, next))
			onPath[next] = false
		}
	}
	for _, s := range starts {
		onPath[s] = true
		walk(s, append(append([]string(nil), prefix...), s))
		onPath[s] = false
	}

	sort.SliceStable(found, func(i, j int) bool {
		if len(found[i]) != len(found[j]) {
			return len(found[i]) < len(found[j])
		}
		return strings.Join(found[i], "\x00") < strings.Join(found[j], "\x00")
	})
	if len(found) > MaxFlowPaths {
		found = found[:MaxFlowPaths]
	}
	return found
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
