package core

import (
	"net/netip"
	"sort"
)

// A VPC "is logically isolated from other virtual networks in the AWS Cloud" (VPC User Guide, "How Amazon
// VPC works"), and even peered VPCs exchange traffic only once "you ... add a route to the route tables
// associated with the subnets for both instances" (VPC Peering Guide, "Update your route tables").
// So a hop between two VPCs is blocked when the design joins them in no way, and could not be checked when
// something this engine does not model may join them.

// UnmodelledLinksAttr is the RawAttributes key ingest writes on a VPC for every resource that can join it
// to another network by a path this engine does not model: a list of {resource, peer, hub}. peer names the
// one VPC it leads to, when known. hub marks a link that reaches only networks joined to a hub as well.
const UnmodelledLinksAttr = "unmodelled_links"

const vpcIsolationRule = "VPC User Guide, How Amazon VPC works: a VPC is logically isolated from other virtual networks"

// routeBetweenVPCs decides the route_selection step for a hop whose subnets are in different VPCs.
func routeBetweenVPCs(ir *IR, sourceSubnet, destSubnet, sourceVPC, destVPC, destID string) (TraceDecision, string, string) {
	apart := sourceSubnet + " is in " + sourceVPC + " and " + destSubnet + " is in " + destVPC
	if link := linkBetweenVPCs(ir, sourceVPC, destVPC); link != "" {
		return TraceNotAssessable, apart + ". " + link + " may join them, and routing through it is not modelled", ""
	}

	known, unknown := "", ""
	for _, side := range [][3]string{{sourceSubnet, destSubnet, destVPC}, {destSubnet, sourceSubnet, sourceVPC}} {
		table, why := subnetRouteTable(ir, side[0])
		if why != "" {
			if unknown == "" {
				unknown = why
			}
			continue
		}
		if known == "" {
			known = table
		}
		if r := unmodelledRouteTo(ir, table, side[1], side[2]); r != nil {
			return TraceNotAssessable, apart + ". " + r.mayCover(table, "the other VPC"), ""
		}
	}
	if known == "" {
		return TraceNotAssessable, apart + ". " + unknown, ""
	}
	if mayLeaveToInternet(ir, sourceSubnet) && mayEnterFromInternet(ir, destID) {
		return TraceNotAssessable, apart + ". " + destID + " may be reached over the internet instead, which is not evaluated for a hop between two services", ""
	}
	return TraceDeny, apart + ". VPCs are isolated from each other, and " + known + " has no route to the other one. If they are connected, add the connection (VPC peering or a transit gateway) and its routes to the design", vpcIsolationRule
}

// declaredInCopies reports whether one node stands for a resource declared with count or for_each, so it
// may be several resources, or none. Two things placed in it may be in different copies.
func declaredInCopies(ir *IR, id string) bool {
	n, ok := findNode(ir, id)
	return ok && n.Resolution != ResolutionKnown
}

func copiedVPCReason(vpcID string) string {
	return vpcID + " may be more than one VPC (it is declared with count or for_each), so whether both ends are in the same one is not known"
}

// unmodelledRouteTo returns a route the engine cannot follow that may lead to subnetID in vpcID, or nil.
func unmodelledRouteTo(ir *IR, tableID, subnetID, vpcID string) *tableRoute {
	cidr, ok := subnetCIDR(ir, subnetID)
	if !ok {
		cidr, _ = subnetCIDR(ir, vpcID)
	}
	dest, err := netip.ParsePrefix(cidr)
	routes := tableRoutes(ir, tableID)
	for i, r := range routes {
		if !r.modelled && (err != nil || !r.destKnown || r.dest.Overlaps(dest)) {
			return &routes[i]
		}
	}
	return nil
}

// mayLeaveToInternet is false only when the subnet's routes are known and none can lead to the internet.
func mayLeaveToInternet(ir *IR, subnetID string) bool {
	table, unknown := subnetRouteTable(ir, subnetID)
	if unknown != "" {
		return true
	}
	for _, r := range tableRoutes(ir, table) {
		if !r.gone && (!r.destKnown || !r.dest.Addr().IsPrivate()) {
			return true
		}
	}
	return false
}

// mayEnterFromInternet is false only when the internet certainly cannot reach destID.
func mayEnterFromInternet(ir *IR, destID string) bool {
	for _, s := range internetEntrySteps(ir, destID, "", Provenance{}) {
		if s.Decision == TraceDeny {
			return false
		}
	}
	return true
}

// linkBetweenVPCs returns the ID of something unmodelled that may join two VPCs, or "". It reads both what
// ingest recorded on each VPC and what a drawn design connects them through.
func linkBetweenVPCs(ir *IR, a, b string) string {
	hub := map[string]string{}
	for _, side := range [][2]string{{a, b}, {b, a}} {
		n, _ := findNode(ir, side[0])
		for _, l := range rawRuleMaps(n.RawAttributes[UnmodelledLinksAttr]) {
			resource, _ := l["resource"].(string)
			peer, _ := l["peer"].(string)
			isHub, _ := l["hub"].(bool)
			switch {
			case peer == side[1], peer == "" && !isHub:
				return resource
			case isHub && hub[side[0]] == "":
				hub[side[0]] = resource
			}
		}
	}
	if hub[a] != "" && hub[b] != "" {
		return hub[a]
	}
	return drawnLinkBetweenVPCs(ir, a, b)
}

// drawnLinkBetweenVPCs follows the lines out of VPC a and everything placed in it, only ever passing
// through network components this engine does not model, and returns the one that reaches VPC b. A line
// straight from one VPC or subnet to the other counts; a line between two services does not, because
// whether that line can carry traffic is the question being asked.
func drawnLinkBetweenVPCs(ir *IR, a, b string) string {
	byID := make(map[string]Node, len(ir.Nodes))
	for _, n := range ir.Nodes {
		byID[n.ID] = n
	}
	// A component that is only identified or configured says nothing about what it connects.
	// A private endpoint is only modelled as a way to a service of the provider, and one can also lead into another VPC.
	unmodelled := func(id string) bool {
		n, ok := byID[id]
		if n.RawAttributes["network_role"] == NetworkRoleServiceEndpoint {
			return true
		}
		level, _ := n.RawAttributes["capability_level"].(string)
		return ok && !CapabilityLevel(level).AtLeast(CapabilityConnectivity) && (n.Type == NodeTypeNetworkBoundary || n.Type == NodeTypeExternalDependency)
	}
	network := func(id string) bool {
		role := byID[id].RawAttributes["network_role"]
		return role == "vpc" || role == "subnet"
	}
	neighbours := map[string][]string{}
	for _, e := range ir.Edges {
		if _, isRoute := e.RawAttributes["destination_cidr"]; isRoute || e.Type == EdgeTypeContainedIn {
			continue
		}
		neighbours[e.From] = append(neighbours[e.From], e.To)
		neighbours[e.To] = append(neighbours[e.To], e.From)
	}

	inA, inB := placedIn(ir, a), placedIn(ir, b)
	var queue []string
	seen := map[string]bool{}
	for id := range inA {
		queue = append(queue, id)
		seen[id] = true
	}
	sort.Strings(queue)
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, next := range neighbours[cur] {
			if inB[next] {
				switch {
				case unmodelled(cur):
					return cur
				case unmodelled(next):
					return next
				case network(cur) && network(next):
					return "the connection drawn between " + cur + " and " + next
				}
			}
			if !seen[next] && unmodelled(next) {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	return ""
}

// placedIn returns vpcID and everything placed in it, directly or through a subnet or group.
func placedIn(ir *IR, vpcID string) map[string]bool {
	inside := map[string]bool{vpcID: true}
	for grew := true; grew; {
		grew = false
		for _, e := range ir.Edges {
			if e.Type == EdgeTypeContainedIn && inside[e.To] && !inside[e.From] {
				inside[e.From] = true
				grew = true
			}
		}
	}
	return inside
}
