// This file is PC-155: an outbound hop. A declared journey may end at the internet
// sentinel (the workload calling an external payment rail through a NAT gateway).
//
// "internet" is not an IR node, so BuildTrace's destination lookup cannot represent it.
// BuildOutboundTrace evaluates only what the design itself decides, in the order AWS
// applies it on the way out, for every subnet the source may use (core/hop_placement.go):
// the subnet's default route (EvaluateEgressRoute, with the route's target still required to
// exist, which is how NAT loss breaks the journey), the subnet's NACL (outbound leg plus the
// stateless return leg), and the source's security groups (outbound rule; the response is
// allowed because SGs are stateful).
//
// The far side is outside the design. Its own network behaviour is never modelled; the
// final step says so and does not gate the verdict (I4: it is stated as out of scope, not
// guessed allow or deny).
package core

import (
	"net/netip"
	"slices"
	"strings"
)

// BuildOutboundTrace traces sourceID -> the internet on protocol/port.
func BuildOutboundTrace(ir *IR, cat ServiceCatalogue, sourceID, protocol string, port int) Trace {
	return CheckHop(ir, cat, Hop{From: sourceID, To: JourneyInternetSentinel, Protocol: protocol, Port: port})
}

// outboundNetwork runs the network checks of a connection caller opens to the internet.
func outboundNetwork(l *stepList, ir *IR, caller Node, protocol string, port int) {
	const capability = "check whether this service supports request simulation"
	if !requestSimulationCapable(caller) {
		l.add("capability_check", caller.ID, capability, TraceNotAssessable, trafficNotModelled(caller.ID), "")
		return
	}
	l.add("capability_check", caller.ID, capability, TraceAllow, "traffic to and from this service is modelled", "")

	subnets, unknown := trafficSubnets(ir, caller.ID)
	if unknown != "" {
		l.add("route_selection", caller.ID, "find the subnets the source uses", TraceNotAssessable, unknown, "")
		return
	}
	srcSG := SecurityGroupProfile(ir.Nodes, ir.Edges, caller.ID)
	var placements []hopPlacement
	for _, s := range subnets {
		placements = append(placements, hopPlacement{source: s, steps: outboundSteps(ir, caller.ID, s, srcSG, protocol, port, l.prov)})
	}
	l.steps = append(l.steps, agreeOnPlacements(placements, caller.ID, "")...)
	if l.stopped() {
		return
	}
	l.add("internet_boundary", JourneyInternetSentinel, "the request leaves the design at the internet boundary", TraceAllow,
		"the far side is outside the design; its own network behaviour is not modelled and nothing is claimed about it", "")
}

// outboundSteps checks the way out for a source running in subnetID, up to the first step that stops it.
func outboundSteps(ir *IR, sourceID, subnetID string, srcSG SGProfile, protocol string, port int, prov Provenance) []TraceStep {
	l := stepList{prov: prov}
	const routeOperation = "select the subnet's default route (0.0.0.0/0) toward the internet"

	// An undeterminable route table (an association or route ingest could not read, or no declared main
	// table) is not a denial: the engine cannot tell, so it says so (PC-158).
	tableID, _, resolvable := ResolveSubnetRouteTable(ir, subnetID)
	if !resolvable {
		l.add("route_selection", subnetID, routeOperation, TraceNotAssessable,
			"the route table of "+subnetID+" is not known: an association or a route could not be read, it has more than one association, or it has none and the design declares no main route table", "")
		return l.steps
	}
	// Route: the default route must exist and its target must still exist.
	allowed, targetKind, reason := EvaluateEgressRoute(ir, subnetID)
	gatewayID, unmodelled := defaultRoute(ir, tableID)
	switch {
	case !allowed:
		decision := TraceDeny
		if unmodelled != nil {
			decision, reason = TraceNotAssessable, unmodelled.mayCover(tableID, "traffic to the internet")
		} else if other := unfollowedRoutes(ir, tableID, "this traffic"); other != "" {
			decision, reason = TraceNotAssessable, reason+". But "+other
		}
		l.add("route_selection", subnetID, routeOperation, decision, reason, "")
		return l.steps
	case targetKind != "nat_gateway" && targetKind != "internet_gateway":
		l.add("route_selection", subnetID, routeOperation, TraceNotAssessable,
			"the default route leads to "+kindWords(targetKind)+", which is not modelled as a way out", "")
		return l.steps
	}
	if targetKind == "internet_gateway" {
		if decision, why := gatewayServesSubnet(ir, gatewayID, subnetID); decision != TraceAllow {
			l.add("route_selection", subnetID, routeOperation, decision, why, internetGatewayRule)
			return l.steps
		}
	} else if decision, why, rule := natLeadsOut(ir, gatewayID, subnetID); decision != TraceAllow {
		l.add("route_selection", subnetID, routeOperation, decision, why, rule)
		return l.steps
	}
	l.add("route_selection", subnetID, routeOperation, TraceAllow, reason, "")

	// An internet gateway only carries IPv4 traffic for a resource that holds a public IPv4
	// address (a NAT gateway supplies its own, so that route needs no such check).
	if targetKind == "internet_gateway" {
		pa := ResolvePublicIPv4(ir, sourceID, subnetID)
		pubProv := prov
		if pa.Assumed {
			pubProv = NewProvenance(KindAssumed, "core/trace_outbound:"+subnetID+":map_public_ip_on_launch-default").WithReason(pa.Reason)
		}
		if other := unfollowedRoutes(ir, tableID, "this traffic"); pa.Decision == TraceDeny && other != "" {
			pa.Decision, pa.Reason = TraceNotAssessable, pa.Reason+". But "+other
		}
		l.addAs(pubProv, "public_address", sourceID,
			"check the source holds a public IPv4 address (an internet gateway only carries IPv4 traffic for one)", pa.Decision, pa.Reason, pa.Rule)
		if l.stopped() {
			return l.steps
		}
	}

	leaveSubnet(&l, ir, sourceID, subnetID, srcSG, protocol, port)
	if targetKind == "nat_gateway" && !l.stopped() {
		crossNATSubnets(&l, ir, gatewayID, subnetID, protocol, port)
	}
	return l.steps
}

const natACLRule = "VPC User Guide, Troubleshoot NAT gateways: \"Ensure that the network ACLs that are associated with the private subnet and public subnets do not have rules that block inbound or outbound internet traffic.\""

// crossNATSubnets checks the network ACL of the subnet a NAT gateway is in, which the traffic crosses four times: in
// from the caller's subnet, out to the internet, and the answer back over both. "NAT gateways use ports 1024-65535"
// (VPC User Guide, NAT gateway basics, fetched 2026-12-25), the range the return checks use.
func crossNATSubnets(l *stepList, ir *IR, gatewayID, callerSubnet, protocol string, port int) {
	const step, operation = "nacl_nat_subnet", "evaluate the network ACL of the NAT gateway's own subnet, in and out"
	subnets, _ := placedSubnets(ir, gatewayID) // natLeadsOut has read it
	for _, s := range subnets {
		if l.checkRanges(ir, s); l.stopped() {
			return
		}
		acl, ok := ResolveSubnetNACL(ir.Nodes, ir.Edges, s)
		if !ok {
			l.add(step, s, operation, TraceNotAssessable, acl.unknownNACL(s)+", and "+gatewayID+" is there", natACLRule)
			return
		}
		assumed := ""
		if acl.Source == NACLAssumedDefault {
			assumed = "; " + NACLAssumedDefaultReason
		}
		var refused []NACLDecision
		check := func(ds ...NACLDecision) {
			for _, d := range ds {
				if !d.Allowed && d.NACLID != "" { // a return leg is only filled in when the way there is open
					refused = append(refused, d)
				}
			}
		}
		if s != callerSubnet {
			_, _, in, back := EvaluateNACLPath(callerSubnet, s, openACL, acl.Profile, addressOf(ir, callerSubnet), addressOf(ir, s), protocol, port, 0, 0)
			check(in[1], back[0])
		}
		_, _, out, answer := EvaluateNACLPath(s, "internet", acl.Profile, openACL, addressOf(ir, s), "0.0.0.0/0", protocol, port, 0, 0)
		check(out[0], answer[1])
		if len(refused) > 0 {
			// One certain refusal decides, whatever else is not known.
			d := refused[max(0, slices.IndexFunc(refused, func(d NACLDecision) bool { return !d.NotAssessable }))]
			l.add(step, acl.Profile.NACLID, operation, naclStepDecision(d), "in "+s+", where "+gatewayID+" is: "+d.Reason+assumed, natACLRule)
			return
		}
		l.add(step, acl.Profile.NACLID, operation, TraceAllow, "the network ACL of "+s+", where "+gatewayID+" is, lets the request and its answer through"+assumed, natACLRule)
	}
}

// leaveSubnet checks what every request to an address outside the design's subnets crosses on the way out: the network
// ACL of the subnet it leaves, and the source's security groups. It stops at the first that does not let it through.
func leaveSubnet(l *stepList, ir *IR, sourceID, subnetID string, srcSG SGProfile, protocol string, port int) {
	if l.checkRanges(ir, subnetID); l.stopped() {
		return
	}
	// NACL: the outbound rule on the source subnet, and the stateless return leg.
	srcRes, hasNACL := ResolveSubnetNACL(ir.Nodes, ir.Edges, subnetID)
	if !hasNACL {
		l.add("nacl_check", subnetID, "resolve the associated NACL for the source subnet", TraceNotAssessable, srcRes.unknownNACL(subnetID), "")
		return
	}
	srcCIDR := addressOf(ir, subnetID)
	_, naclOK, fwd, ret := EvaluateNACLPath(subnetID, "internet", srcRes.Profile, openACL, srcCIDR, "0.0.0.0/0", protocol, port, 0, 0)
	assumedNote := ""
	if srcRes.Source == NACLAssumedDefault {
		assumedNote = "; " + NACLAssumedDefaultReason
	}
	l.add("nacl_source_egress", srcRes.Profile.NACLID, "evaluate source subnet's NACL, outbound", naclStepDecision(fwd[0]), fwd[0].Reason+assumedNote, "NACL "+fwd[0].NACLID+" rule "+fwd[0].MatchedRuleNumber)
	if l.stopped() {
		return
	}
	if !naclOK {
		l.add("nacl_response_path", srcRes.Profile.NACLID, "evaluate the stateless return path (source subnet inbound, ephemeral ports)", naclStepDecision(ret[1]), returnTraffic(ret[1])+ret[1].Reason+assumedNote, "")
		return
	}

	// Security group: outbound rule on the source; a response is allowed back (stateful).
	const sgOperation = "evaluate source's security groups, outbound (union of all attached SGs)"
	if len(srcSG.Unresolved) > 0 {
		l.add("sg_source_egress", sourceID, sgOperation, TraceNotAssessable,
			"a security group input could not be read, so the rules are incomplete: "+strings.Join(srcSG.Unresolved, "; "), "")
		return
	}
	if len(srcSG.SGIDs) == 0 {
		l.add("sg_source_egress", sourceID, sgOperation, TraceNotAssessable,
			"the design shows no security group with rules for "+sourceID+", so what it may send is not known", "")
		return
	}
	openSG := SGProfile{SGIDs: []string{"internet"}, Rules: []SGRule{{Direction: "ingress", Protocol: "-1", CIDRs: []string{"0.0.0.0/0"}}}}
	_, initD, _ := EvaluateConnection(srcSG, openSG, srcCIDR, "0.0.0.0/0", protocol, port)
	l.add("sg_source_egress", sourceID, sgOperation, sgStepDecision(initD), sgReasonOrDefault(initD), "SG "+initD.MatchedSG)
}

// returnTraffic opens the reason of a return leg that is not known to be open.
func returnTraffic(ds ...NACLDecision) string {
	if slices.ContainsFunc(ds, func(d NACLDecision) bool { return !d.Allowed && !d.NotAssessable }) {
		return "return traffic not permitted: "
	}
	return "whether return traffic gets back is not known: "
}

// defaultRoute returns the gateway a table's default route leads to, and a route the engine cannot follow
// that may be a default route itself (nil when there is none).
func defaultRoute(ir *IR, tableID string) (gatewayID string, unmodelled *tableRoute) {
	bits := -1
	routes := tableRoutes(ir, tableID)
	for i, r := range routes {
		switch {
		case !r.modelled && (!r.destKnown || r.dest.Bits() == 0):
			unmodelled = &routes[i]
		case r.modelled && r.dest.Contains(netip.IPv4Unspecified()) && r.dest.Bits() > bits:
			gatewayID, bits = r.target, r.dest.Bits()
		}
	}
	return gatewayID, unmodelled
}

// PublicAddress is ResolvePublicIPv4's answer: whether a resource holds a public IPv4 address,
// and from which declared fact.
type PublicAddress struct {
	Decision TraceDecision
	Reason   string
	Rule     string
	// Assumed is true when the answer rests on a documented default for an attribute the design
	// does not declare, rather than on a stated value.
	Assumed bool
}

// ResolvePublicIPv4 decides whether sourceID holds a public IPv4 address, from facts the design
// declares, in AWS's own precedence (VPC User Guide, "Enable internet access for a VPC using an
// internet gateway" and "IP addressing"):
//  1. an Elastic IP associated with the resource gives it one, whatever else is set;
//  2. otherwise a launch-time setting on the resource overrides the subnet's attribute;
//  3. otherwise the subnet's auto-assign attribute decides, and when it is not declared the
//     Terraform provider's documented default (false) applies, tagged assumed.
//
// A value declared but not literal (a variable) is unknown, never read as absent. A resource
// type whose mapping gives no public_address_model is not_assessable: how that service obtains a
// public address is not modelled (a Lambda function in a VPC, for one, is never given one by the
// subnet attribute, so applying it would be wrong).
func ResolvePublicIPv4(ir *IR, sourceID, subnetID string) PublicAddress {
	src, ok := findNode(ir, sourceID)
	if !ok {
		return PublicAddress{Decision: TraceNotAssessable, Reason: notInDesign(sourceID)}
	}
	if src.RawAttributes["public_address_model"] != "launch_attribute" {
		return PublicAddress{Decision: TraceNotAssessable,
			Reason: "how " + sourceID + " obtains a public IPv4 address is not modelled, so whether it can use an internet gateway is not assessable"}
	}

	for _, e := range ir.Edges {
		if e.From == "" || e.To != sourceID {
			continue
		}
		if n, ok := findNode(ir, e.From); ok && n.RawAttributes["network_role"] == "elastic_ip" {
			return PublicAddress{Decision: TraceAllow, Reason: "an Elastic IP (" + e.From + ") is associated with " + sourceID,
				Rule: "VPC User Guide, Enable internet access for a VPC using an internet gateway"}
		}
	}

	const instanceAttr, subnetAttr = "associate_public_ip_address", "map_public_ip_on_launch"
	if attrUnresolved(src, instanceAttr) {
		return PublicAddress{Decision: TraceNotAssessable, Reason: sourceID + " sets " + instanceAttr + " to a value the design does not resolve, and no Elastic IP is associated"}
	}
	if v, declared, unread := declaredBool(src, instanceAttr); unread != "" {
		return PublicAddress{Decision: TraceNotAssessable, Reason: unread}
	} else if declared {
		rule := "VPC User Guide, IP addressing: the launch-time setting overrides the subnet's attribute"
		if v {
			return PublicAddress{Decision: TraceAllow, Reason: sourceID + " is launched with " + instanceAttr + " = true", Rule: rule}
		}
		return PublicAddress{Decision: TraceDeny, Reason: sourceID + " is launched with " + instanceAttr + " = false and no Elastic IP is associated, so it has no public IPv4 address for the internet gateway to translate", Rule: rule}
	}

	sub, ok := findNode(ir, subnetID)
	if !ok {
		return PublicAddress{Decision: TraceNotAssessable, Reason: "subnet " + subnetID + " is not in the design"}
	}
	if attrUnresolved(sub, subnetAttr) {
		return PublicAddress{Decision: TraceNotAssessable, Reason: subnetID + " sets " + subnetAttr + " to a value the design does not resolve, and " + sourceID + " neither overrides it nor has an Elastic IP"}
	}
	rule := "VPC User Guide, IP addressing: the subnet attribute decides whether a network interface created in it receives a public IPv4 address"
	if v, declared, unread := declaredBool(sub, subnetAttr); unread != "" {
		return PublicAddress{Decision: TraceNotAssessable, Reason: unread}
	} else if declared {
		if v {
			return PublicAddress{Decision: TraceAllow, Reason: subnetID + " auto-assigns a public IPv4 address (" + subnetAttr + " = true) and " + sourceID + " does not override it", Rule: rule}
		}
		return PublicAddress{Decision: TraceDeny, Reason: subnetID + " does not auto-assign a public IPv4 address (" + subnetAttr + " = false), " + sourceID + " does not override it, and no Elastic IP is associated", Rule: rule}
	}
	return PublicAddress{Decision: TraceDeny, Assumed: true, Rule: rule,
		Reason: subnetID + " does not declare " + subnetAttr + ", so the Terraform AWS provider's documented default (false) applies; " + sourceID + " does not override it and no Elastic IP is associated"}
}

// attrUnresolved reports whether the node declared attr with a non-literal expression.
func attrUnresolved(n Node, attr string) bool {
	switch names := n.RawAttributes["unresolved_attributes"].(type) {
	case []string:
		for _, x := range names {
			if x == attr {
				return true
			}
		}
	case []any:
		for _, x := range names {
			if s, _ := x.(string); s == attr {
				return true
			}
		}
	}
	return false
}
