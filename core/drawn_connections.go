package core

import "strings"

// A journey may only follow connections the design draws, in the direction they are drawn.
//
// This holds for a drawn design only: there every connection is on the page, so a missing arrow means
// "not connected". Terraform declares resources, not who talks to whom, so a missing arrow in an IR read
// from it means nothing and is never held against a journey.

// DrawnDesignSource is the provenance source of every node and arrow taken from a drawn design.
const DrawnDesignSource = "canvas"

// dependsOnSaysNothing is why a "depends on" arrow is not taken as traffic.
const dependsOnSaysNothing = "\"Depends on\", which does not say that traffic flows along it. If it does, change it to \"Routes traffic to\" or \"Reads / writes data\""

func drawn(ir *IR, id string) bool {
	n, ok := findNode(ir, id)
	return ok && n.Provenance.Source == DrawnDesignSource
}

// carriesData reports whether an arrow of this type says data flows along it. depends_on only says one
// service needs another; contained_in is placement.
func carriesData(t EdgeType) bool {
	return flowEdgeType(t) || t == EdgeTypeReplicatesTo || t == EdgeTypeAuthenticatesVia
}

// mayCarryData also takes an arrow of a type nobody knows, which has to be asked about and not passed over.
func mayCarryData(t EdgeType) bool { return t != EdgeTypeDependsOn && t != EdgeTypeContainedIn }

// drawnConnection answers whether the design connects one of froms to dest. froms is the hop's source and
// any DNS records looked up on the way, because a record's own arrow says where its name leads.
func drawnConnection(ir *IR, froms []string, dest string) (TraceDecision, string) {
	if dest == JourneyInternetSentinel || !drawn(ir, dest) {
		return TraceAllow, ""
	}
	var sources []string
	for _, f := range froms {
		if f == JourneyInternetSentinel {
			continue
		}
		if !drawn(ir, f) {
			return TraceAllow, "" // a missing or undrawn source is the trace's to explain
		}
		sources = append(sources, f)
	}
	if len(sources) == 0 {
		return TraceAllow, "" // straight from the internet, which has no arrows
	}

	for _, f := range sources {
		if hasArrow(ir, f, dest, carriesData) {
			return TraceAllow, ""
		}
	}
	dependsOn := func(t EdgeType) bool { return t == EdgeTypeDependsOn }
	for _, f := range sources {
		if hasArrow(ir, f, dest, dependsOn) {
			return TraceNotAssessable, "the connection drawn from " + f + " to " + dest +
				" is " + dependsOnSaysNothing
		}
	}
	reason := "no connection is drawn from " + sources[len(sources)-1] + " to " + dest
	for _, f := range sources {
		if hasArrow(ir, dest, f, carriesData) {
			return TraceDeny, reason + ". The one between them is drawn from " + dest + " to " + f + ", and a journey follows each arrow in the direction it is drawn"
		}
	}
	return TraceDeny, reason
}

func hasArrow(ir *IR, from, to string, accept func(EdgeType) bool) bool {
	return len(arrowsBetween(ir, from, to, accept)) > 0
}

// arrowsBetween lists the accepted arrows that run from one component to the other. An arrow may also be
// drawn from, or to, the network a component is placed in (a VPC joined to a transit gateway), unless
// that network holds them both. An arrow a fault cut still counts: the trace explains the fault.
func arrowsBetween(ir *IR, from, to string, accept func(EdgeType) bool) []Edge {
	fromNets, toNets := networksAround(ir, from), networksAround(ir, to)
	isEnd := func(id, end string, nets, otherNets map[string]bool) bool {
		return id == end || (nets[id] && !otherNets[id])
	}
	var out []Edge
	for i := range ir.Edges {
		e := &ir.Edges[i]
		if !accept(e.Type) {
			continue
		}
		if _, isRoute := e.RawAttributes["destination_cidr"]; isRoute {
			continue // a route table entry, not a connection between services
		}
		if isEnd(e.From, from, fromNets, toNets) && isEnd(strings.TrimPrefix(e.To, removedRouteTargetPrefix), to, toNets, fromNets) {
			out = append(out, *e)
		}
	}
	return out
}

// networksAround returns every network boundary id is placed in, directly or through another.
func networksAround(ir *IR, id string) map[string]bool {
	out := map[string]bool{}
	queue := []string{id}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for e := range outgoing(ir.Edges, EdgeTypeContainedIn, cur) {
			if out[e.To] || e.To == id {
				continue
			}
			if n, ok := findNode(ir, e.To); ok && n.Type == NodeTypeNetworkBoundary {
				out[e.To] = true
				queue = append(queue, e.To)
			}
		}
	}
	return out
}
