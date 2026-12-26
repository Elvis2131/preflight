package core

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// DesignFact is something worth knowing about the shape of a design. It is information, never a result: nothing
// here is right or wrong, and no status is ever based on it.
type DesignFact struct {
	Kind       DesignFactKind
	Components []string
	Text       string
}

// DesignFactKind names the kinds of fact.
type DesignFactKind string

const (
	FactUnconnected    DesignFactKind = "unconnected"
	FactOneSidedQueue  DesignFactKind = "one_sided_queue"
	FactConnectionLoop DesignFactKind = "connection_loop"
)

// designFacts lists the facts of a design that draws its traffic. Without drawn traffic a missing arrow means
// nothing, so the caller must not ask.
func designFacts(ir *IR, declared []ReviewedConnection) []DesignFact {
	services := map[string]bool{}
	for _, n := range ir.Nodes {
		if isService(n) {
			services[n.ID] = true
		}
	}

	neighbours := map[string]map[string]bool{} // who it has any arrow with
	partners := map[string]map[string]bool{}   // who it exchanges data with
	link := func(from, to string, data bool) {
		for _, p := range [][2]string{{from, to}, {to, from}} {
			for _, m := range []map[string]map[string]bool{neighbours, partners} {
				if m[p[0]] == nil {
					m[p[0]] = map[string]bool{}
				}
			}
			neighbours[p[0]][p[1]] = true
			if data {
				partners[p[0]][p[1]] = true
			}
		}
	}
	for _, e := range ir.Edges {
		if _, isRoute := e.RawAttributes["destination_cidr"]; !isRoute && e.Type != EdgeTypeContainedIn {
			link(e.From, e.To, carriesData(e.Type))
		}
	}
	for _, c := range declared {
		link(c.From, c.To, true)
	}

	var out []DesignFact
	ids := make([]string, 0, len(services))
	for id := range services {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if len(neighbours[id]) > 0 {
			continue
		}
		// An arrow drawn to the network a service sits in reaches the service too.
		viaNetwork := false
		for network := range networksAround(ir, id) {
			viaNetwork = viaNetwork || len(partners[network]) > 0
		}
		if viaNetwork {
			continue
		}
		out = append(out, DesignFact{Kind: FactUnconnected, Components: []string{id}, Text: "No connection is drawn to or from " + id + "."})
	}
	for _, id := range ids {
		n, _ := findNode(ir, id)
		if n.Type != NodeTypeQueueStream || len(partners[id]) != 1 || len(neighbours[id]) != 1 {
			continue
		}
		for partner := range partners[id] {
			out = append(out, DesignFact{Kind: FactOneSidedQueue, Components: []string{id},
				Text: fmt.Sprintf("Only one service is connected to the queue or topic %s: %s.", id, partner)})
		}
	}
	for _, loop := range connectionLoops(ir) {
		text := "These services send to each other in a loop: " + strings.Join(loop, ", ") + "."
		if len(loop) == 1 {
			text = loop[0] + " sends to itself."
		}
		out = append(out, DesignFact{Kind: FactConnectionLoop, Components: loop, Text: text})
	}
	return out
}

// connectionLoops finds the groups of services that can each reach every other by following the drawn traffic.
func connectionLoops(ir *IR) [][]string {
	next, _, services := flowGraph(ir)
	reach := map[string]map[string]bool{}
	for id := range services {
		seen := map[string]bool{}
		queue := slices.Clone(next[id])
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if seen[cur] {
				continue
			}
			seen[cur] = true
			queue = append(queue, next[cur]...)
		}
		reach[id] = seen
	}
	ids := make([]string, 0, len(services))
	for id := range services {
		if reach[id][id] {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	grouped := map[string]bool{}
	var out [][]string
	for _, id := range ids {
		if grouped[id] {
			continue
		}
		var loop []string
		for _, other := range ids {
			if other == id || (reach[id][other] && reach[other][id]) {
				loop, grouped[other] = append(loop, other), true
			}
		}
		out = append(out, loop)
	}
	return out
}
