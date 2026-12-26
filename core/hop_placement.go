package core

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"preflight/core/internal/analyse"
)

// A component may run in several subnets (a load balancer, a cluster, a database's subnet group), and the
// design does not say which of them carries a request. So a hop is checked for every pair of subnets its two
// ends may use, and has one answer only when every pair gives the same one. Fetched 2026-12-25:
//   - "Each subnet in your VPC must be associated with a network ACL", and "We evaluate the network ACL rules
//     when traffic enters and leaves the subnet" (docs.aws.amazon.com/vpc/latest/userguide/vpc-network-acls.html);
//   - "From the DB subnet group, Amazon RDS chooses a subnet and an IP address within that subnet"
//     (docs.aws.amazon.com/AmazonRDS/latest/UserGuide/USER_VPC.WorkingWithRDSInstanceinaVPC.html);
//   - "When cross-zone load balancing is enabled, each load balancer node distributes traffic across the
//     registered targets in all enabled Availability Zones"
//     (docs.aws.amazon.com/elasticloadbalancing/latest/userguide/how-elastic-load-balancing-works.html);
//   - "you can also deploy nodes and Kubernetes resources to subnets that you didn't specify when you created
//     the cluster" (docs.aws.amazon.com/eks/latest/userguide/network-reqs.html).

// stepList collects the steps of a trace.
type stepList struct {
	steps []TraceStep
	prov  Provenance
	way   *ServiceWay // set by a call to an address the provider runs, from the design's own subnets
}

func (l *stepList) add(name, component, operation string, decision TraceDecision, reason, rule string) {
	l.addAs(l.prov, name, component, operation, decision, reason, rule)
}

// addAs records a step whose provenance is not the trace's own (an answer that rests on an assumption).
func (l *stepList) addAs(prov Provenance, name, component, operation string, decision TraceDecision, reason, rule string) {
	l.steps = append(l.steps, TraceStep{Step: name, Component: component, Operation: operation, Decision: decision, Reason: reason, RuleCited: rule, Reached: true, Provenance: prov})
}

// stopped reports whether the last step did not let the request through.
func (l *stepList) stopped() bool {
	return len(l.steps) > 0 && l.steps[len(l.steps)-1].Decision != TraceAllow
}

// trafficSubnets lists every subnet a component's traffic may use: where it is placed and, for a cluster, where its
// worker nodes run. unknown says why its traffic cannot be checked, or is "": the subnets are not known, or the
// addresses of one of them are not.
func trafficSubnets(ir *IR, id string) (subnets []string, unknown string) {
	subnets, unknown = placedSubnets(ir, id)
	if unknown != "" {
		return nil, unknown
	}
	if n, ok := findNode(ir, id); ok {
		workers, open, apart := workerSubnets(n)
		if open == "" && apart && len(workers) == 0 {
			open = noWorkersStated
		}
		if open != "" {
			return nil, "not every subnet " + id + " may use is known: " + open
		}
		for _, s := range workers {
			if !slices.Contains(subnets, s) {
				subnets = append(subnets, s)
			}
		}
		slices.Sort(subnets)
	}
	if len(subnets) == 0 {
		return nil, inNoSubnet(id)
	}
	return subnets, unreadableRange(ir, subnets)
}

func inNoSubnet(id string) string {
	return id + " is not placed in a subnet, so the routes and network ACLs its traffic crosses are not known"
}

// MoreRangesAttr is the RawAttributes key ingest writes on a network that may have more address ranges than the one it
// states: what else in the design may add one.
const MoreRangesAttr = "more_address_ranges"

// unreadableRange names the first of these subnets whose own address range, or whose VPC's, cannot be read. Which rules
// its traffic matches is then not known.
func unreadableRange(ir *IR, subnets []string) string {
	for _, s := range subnets {
		vpc, _ := containingVPC(ir, s)
		for _, id := range []string{s, vpc} {
			if cidr, ok := subnetCIDR(ir, id); ok {
				if problem := addressRangeProblem(cidr); problem != "" {
					return "fix the address range of " + id + " first: " + problem
				}
			}
		}
	}
	return ""
}

// checkRanges stops a request in front of the rules when a subnet it crosses has a range its VPC has no room for. Which
// rules hold is not known until the range is right, so none of them may be blamed. "" is a place outside the design.
func (l *stepList) checkRanges(ir *IR, subnets ...string) {
	for _, problem := range []func(ir *IR, subnet, vpc string) string{outsideItsNetwork, overlapsANeighbour} {
		for _, s := range subnets {
			vpc, _ := containingVPC(ir, s)
			if why := problem(ir, s, vpc); why != "" && !l.stopped() {
				l.add("route_selection", s, "check the subnet's range is a part of its VPC's that no other subnet has", TraceNotAssessable, "fix the address range of "+s+" first: "+why, "")
			}
		}
	}
}

// ipv4RangeOf is the range a network or subnet states, when it is one of IPv4.
func ipv4RangeOf(ir *IR, id string) (netip.Prefix, bool) {
	cidr, _ := subnetCIDR(ir, id)
	p, err := netip.ParsePrefix(cidr)
	return p.Masked(), err == nil && p.Addr().Is4()
}

// outsideItsNetwork says that a subnet's range is not inside its VPC's. That is not certainly wrong: a VPC can have more
// ranges than one ("You can associate secondary IPv4 CIDR blocks with your VPC", VPC User Guide, "VPC CIDR blocks", fetched
// 2026-12-25), and a design states one. Two IPv4 ranges are compared, and nothing is said about any other pair.
func outsideItsNetwork(ir *IR, subnet, vpc string) string {
	network, ok := findNode(ir, vpc)
	in, okIn := ipv4RangeOf(ir, subnet)
	out, okOut := ipv4RangeOf(ir, vpc)
	if !ok || network.RawAttributes[MoreRangesAttr] != nil || !okIn || !okOut || analyse.Within(in, out) {
		return ""
	}
	inner, _ := subnetCIDR(ir, subnet)
	outer, _ := subnetCIDR(ir, vpc)
	return fmt.Sprintf("%s is outside the range of %s, %s. If %s has a second range, this design does not say so", inner, vpc, outer, vpc)
}

// overlapsANeighbour says that a subnet shares addresses with another one of its VPC. "If you create more than one subnet in
// a VPC, the CIDR blocks of the subnets cannot overlap" (VPC User Guide, "Subnet CIDR blocks", fetched 2026-12-26).
func overlapsANeighbour(ir *IR, subnet, vpc string) string {
	own, ok := ipv4RangeOf(ir, subnet)
	if !ok || vpc == "" {
		return ""
	}
	for _, n := range ir.Nodes {
		if n.ID == subnet || n.RawAttributes["network_role"] != "subnet" {
			continue
		}
		if other, ok := ipv4RangeOf(ir, n.ID); ok && own.Overlaps(other) {
			if at, _ := containingVPC(ir, n.ID); at == vpc {
				return fmt.Sprintf("%s overlaps %s, which has %s", own, n.ID, other)
			}
		}
	}
	return ""
}

// hopPlacement is one way a hop may run: the subnet each end uses, "" for an end outside the design.
type hopPlacement struct {
	source, dest string
	steps        []TraceStep // up to and including the first one that did not let the request through
}

func (p hopPlacement) last() TraceStep { return p.steps[len(p.steps)-1] }

// where names the subnets in which p differs from other.
func (p hopPlacement) where(other hopPlacement, sourceID, destID string) string {
	var parts []string
	if p.source != other.source {
		parts = append(parts, sourceID+" in "+p.source)
	}
	if p.dest != other.dest {
		parts = append(parts, destID+" in "+p.dest)
	}
	return strings.Join(parts, " and ")
}

// undecided returns p's steps with the last one turned into "could not be decided".
func (p hopPlacement) undecided(reason string) []TraceStep {
	steps := slices.Clone(p.steps)
	last := &steps[len(steps)-1]
	last.Decision, last.Reason = TraceNotAssessable, reason
	return steps
}

// agreeOnPlacements gives a hop the steps of its placements when they all agree. Otherwise the hop could not
// be decided, and the last step says what differs.
func agreeOnPlacements(ps []hopPlacement, sourceID, destID string) []TraceStep {
	byDecision := map[TraceDecision][]hopPlacement{}
	for _, p := range ps {
		byDecision[p.last().Decision] = append(byDecision[p.last().Decision], p)
	}
	allowed, denied, unknown := byDecision[TraceAllow], byDecision[TraceDeny], byDecision[TraceNotAssessable]
	switch {
	case len(allowed) == len(ps):
		return everyStep(ps)
	case len(denied) == len(ps):
		return denied[0].steps
	case len(unknown) > 0:
		p := unknown[0]
		sameAnswer, fixed := true, p // fixed keeps the ends that have no choice of subnet
		for _, q := range ps {
			sameAnswer = sameAnswer && q.last().Decision == TraceNotAssessable && q.last().Reason == p.last().Reason
			if q.source != p.source {
				fixed.source = ""
			}
			if q.dest != p.dest {
				fixed.dest = ""
			}
		}
		if sameAnswer {
			return p.steps
		}
		return p.undecided("with " + p.where(fixed, sourceID, destID) + ": " + p.last().Reason)
	}
	shut, open := denied[0], allowed[0]
	for _, q := range allowed { // one that differs at a single end shows best what makes the difference
		if (q.source == shut.source) != (q.dest == shut.dest) {
			open = q
			break
		}
	}
	return shut.undecided(fmt.Sprintf("only part of this traffic gets through: not with %s (%s: %s), but it does with %s. The design does not say which subnet carries a request",
		shut.where(open, sourceID, destID), shut.last().Component, shut.last().Reason, open.where(shut, sourceID, destID)))
}

// everyStep merges the steps of placements that all let the request through, in the order they were checked,
// each different one once.
func everyStep(ps []hopPlacement) []TraceStep {
	longest := ps[0].steps
	for _, p := range ps {
		if len(p.steps) > len(longest) {
			longest = p.steps
		}
	}
	var out []TraceStep
	seen := map[string]bool{}
	for _, l := range longest {
		if seen[l.Step] {
			continue
		}
		seen[l.Step] = true
		for _, p := range ps {
			for _, s := range p.steps {
				if s.Step == l.Step && !slices.Contains(out, s) {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

// hopCheck runs the routes, network ACLs and security groups of one hop for a given pair of subnets.
type hopCheck struct {
	ir               *IR
	sourceID, destID string // sourceID is "" for a request from the internet
	sourceCIDR       string
	protocol         string
	port             int
	prov             Provenance
	sourceSG, destSG SGProfile
}

func newHopCheck(ir *IR, sourceID, destID, sourceCIDR, protocol string, port int, prov Provenance) hopCheck {
	h := hopCheck{ir: ir, sourceID: sourceID, destID: destID, sourceCIDR: sourceCIDR, protocol: protocol, port: port, prov: prov,
		destSG: SecurityGroupProfile(ir.Nodes, ir.Edges, destID)}
	if sourceID != "" {
		h.sourceSG = SecurityGroupProfile(ir.Nodes, ir.Edges, sourceID)
	} else {
		h.sourceSG = SGProfile{Rules: []SGRule{{Direction: "egress", Protocol: "-1", CIDRs: []string{"0.0.0.0/0"}}}}
	}
	return h
}

// steps checks the hop with its source in sourceSubnet ("" for the internet) and its destination in destSubnet.
func (h hopCheck) steps(sourceSubnet, destSubnet string) []TraceStep {
	l := stepList{prov: h.prov}
	if sourceSubnet != "" {
		h.routes(&l, sourceSubnet, destSubnet)
	}
	l.checkRanges(h.ir, sourceSubnet, destSubnet)
	copies := sourceSubnet == destSubnet && declaredInCopies(h.ir, sourceSubnet)
	if !l.stopped() && (sourceSubnet != destSubnet || copies) {
		h.networkACLs(&l, sourceSubnet, destSubnet)
	}
	if last := len(l.steps) - 1; copies && last >= 0 && l.steps[last].Decision == TraceDeny {
		l.steps[last].Decision = TraceNotAssessable
		l.steps[last].Reason = "the two ends may be in different copies of " + sourceSubnet + " (it is declared with count or for_each), and then " + l.steps[last].Reason
	}
	if !l.stopped() {
		h.securityGroups(&l, sourceSubnet, destSubnet)
	}
	return l.steps
}

// routes checks that a request can be routed between two subnets of the design.
func (h hopCheck) routes(l *stepList, sourceSubnet, destSubnet string) {
	ir := h.ir
	const operation = "select a route from source to destination subnet"
	unknown := func(component, reason string) {
		l.add("route_selection", component, operation, TraceNotAssessable, reason, "")
	}
	srcVPC, srcOK := containingVPC(ir, sourceSubnet)
	dstVPC, dstOK := containingVPC(ir, destSubnet)
	if sourceSubnet == destSubnet {
		if declaredInCopies(ir, sourceSubnet) {
			switch {
			case !srcOK:
				unknown(sourceSubnet, sourceSubnet+" may be more than one subnet (it is declared with count or for_each) and its VPC is not known, so the two ends cannot be shown to be in the same VPC")
			case declaredInCopies(ir, srcVPC):
				unknown(srcVPC, copiedVPCReason(srcVPC))
			default:
				l.add("route_selection", sourceSubnet, operation, TraceAllow, sourceSubnet+" may be more than one subnet (it is declared with count or for_each); they are all in "+srcVPC+", so the traffic stays inside one VPC", "")
			}
			return
		}
		l.add("route_selection", sourceSubnet, operation, TraceAllow, "source and destination are in the same subnet, so the traffic crosses no route table or network ACL", "")
		return
	}

	switch {
	case !srcOK || !dstOK:
		unplaced := sourceSubnet
		if srcOK {
			unplaced = destSubnet
		}
		unknown(unplaced, "which VPC "+unplaced+" is in is not known, so the two subnets cannot be shown to be in the same VPC, or connected")
		return
	case srcVPC != dstVPC:
		decision, reason, rule := routeBetweenVPCs(ir, sourceSubnet, destSubnet, srcVPC, dstVPC, h.destID)
		l.add("route_selection", sourceSubnet, operation, decision, reason, rule)
		return
	case declaredInCopies(ir, srcVPC):
		unknown(srcVPC, copiedVPCReason(srcVPC))
		return
	}

	_, srcRouted := EffectiveRouteTableID(ir.Edges, sourceSubnet)
	_, dstRouted := EffectiveRouteTableID(ir.Edges, destSubnet)
	if srcRouted && dstRouted {
		l.add("route_selection", sourceSubnet, operation, TraceAllow, "source and destination are in different subnets, and a route table applies", "")
		return
	}
	// PC-151: a subnet with no explicit association is implicitly associated with the VPC's main route table
	// (VPC User Guide, "Subnet route tables"), and every route table has a local route for the whole VPC. That
	// is the ONLY routing fact AWS guarantees here, so only intra-VPC reachability is decided; anything needing
	// another route stays out of this step. The same holds for a subnet explicitly associated with a table that
	// declares no route of its own (a local-only table, e.g. an isolated database subnet).
	localOnly := false
	for _, side := range []struct {
		subnet string
		routed bool
	}{{sourceSubnet, srcRouted}, {destSubnet, dstRouted}} {
		// PC-158: a route (or association) ingest could not read means this table's routes are unknown, so
		// "it declares no other route" is not a fact. No verdict is drawn from it.
		table, associated := explicitRouteTable(ir, side.subnet)
		sn, _ := findNode(ir, side.subnet)
		if len(UnresolvedInputs(sn, AffectsRouting)) > 0 || (!associated && hasExplicitRouteTableAssociation(ir, side.subnet)) {
			unknown(side.subnet, "a route table association for "+side.subnet+" could not be read, so its routes are unknown")
			return
		}
		if tn, found := findNode(ir, table); found && len(UnresolvedInputs(tn, AffectsRoutes)) > 0 {
			unknown(table, "a route in "+table+" could not be read, so the table's routes are unknown")
			return
		}
		localOnly = localOnly || (associated && !side.routed)
	}
	reason, why, via := ImplicitMainRouteTableReason, "at least one has no explicit route table association, so it uses the VPC's main route table, whose local route covers the whole VPC; ", "main-route-table"
	if localOnly {
		reason, why, via = LocalOnlyRouteTableReason, "at least one is associated with a route table that declares no route of its own, so only its local route (covering the whole VPC) applies; ", "local-route"
	}
	l.addAs(NewProvenance(KindAssumed, "core/trace:"+sourceSubnet+"->"+destSubnet+":"+via).WithReason(reason),
		"route_selection", sourceSubnet, operation, TraceAllow, "both subnets are in "+srcVPC+" and "+why+reason, "")
}

// openACL stands in for the internet, which has no network ACL of its own to check.
var openACL = NACLProfile{NACLID: "internet", Rules: []NACLRule{
	{Number: NACLCatchAll, Direction: "ingress", Protocol: "-1", CIDR: "0.0.0.0/0", Allow: true},
	{Number: NACLCatchAll, Direction: "egress", Protocol: "-1", CIDR: "0.0.0.0/0", Allow: true},
}}

// networkACLs checks the network ACL at each subnet boundary the request crosses. A request from the internet
// has no source subnet, but it still crosses the destination subnet's network ACL on the way in.
func (h hopCheck) networkACLs(l *stepList, sourceSubnet, destSubnet string) {
	read := func(subnet, which string) (NACLResolution, bool) {
		if subnet == "" {
			return NACLResolution{Profile: openACL, Source: NACLExplicit}, true
		}
		acl, ok := ResolveSubnetNACL(h.ir.Nodes, h.ir.Edges, subnet)
		if !ok {
			l.add("nacl_check", subnet, "resolve the associated NACL for the "+which+" subnet", TraceNotAssessable, acl.unknownNACL(subnet), "")
		}
		return acl, ok
	}
	dst, ok := read(destSubnet, "destination")
	if !ok {
		return
	}
	src, ok := read(sourceSubnet, "source")
	if !ok {
		return
	}
	assumed := NewProvenance(KindAssumed, "core/trace:"+destSubnet+":default-nacl").WithReason(NACLAssumedDefaultReason)
	add := func(acl NACLResolution, name, component, operation string, decision TraceDecision, reason, rule string) {
		if acl.Source == NACLAssumedDefault {
			l.addAs(assumed, name, component, operation, decision, reason+"; "+NACLAssumedDefaultReason, rule)
			return
		}
		l.add(name, component, operation, decision, reason, rule)
	}

	allowed, fwd, ret := analyse.EvaluateNACLConnection(src.Profile, dst.Profile, h.sourceAddress(sourceSubnet), addressOf(h.ir, destSubnet), h.protocol, h.port, 0, 0)
	add(src, "nacl_source_egress", src.Profile.NACLID, "evaluate source subnet's NACL, outbound", naclStepDecision(fwd[0]), fwd[0].Reason, "NACL "+fwd[0].NACLID+" rule "+fwd[0].MatchedRuleNumber)
	if !fwd[0].Allowed {
		return
	}
	add(dst, "nacl_dest_ingress", dst.Profile.NACLID, "evaluate destination subnet's NACL, inbound", naclStepDecision(fwd[1]), fwd[1].Reason, "NACL "+fwd[1].NACLID+" rule "+fwd[1].MatchedRuleNumber)
	if !fwd[1].Allowed || allowed {
		return
	}
	// Both forward legs passed; the failure is on the return leg.
	decision := TraceDeny
	if ret[0].NotAssessable || ret[1].NotAssessable {
		decision = TraceNotAssessable
	}
	reason := returnTraffic(ret[0], ret[1]) + ret[0].Reason + "; " + ret[1].Reason
	if src.Source == NACLAssumedDefault || dst.Source == NACLAssumedDefault {
		reason += "; " + NACLAssumedDefaultReason
	}
	l.add("nacl_response_path", dst.Profile.NACLID, "evaluate the stateless return path (destination egress, source ingress, ephemeral ports)", decision, reason, "")
}

// addressOf is the address range that stands in for a component in subnet. The IR holds no address per
// component, so the closest real fact is its subnet's cidr_block. When even that is not known it is every
// address, which makes a rule for a narrower range ambiguous (not_assessable) rather than a guess.
func addressOf(ir *IR, subnet string) string {
	if c, ok := subnetCIDR(ir, subnet); ok && addressRangeProblem(c) == "" {
		return c
	}
	return "0.0.0.0/0"
}

func (h hopCheck) sourceAddress(sourceSubnet string) string {
	if h.sourceCIDR != "" {
		return h.sourceCIDR
	}
	return addressOf(h.ir, sourceSubnet)
}

// securityGroups checks the destination's inbound rules and the source's outbound ones: the one step every
// request gets, whichever subnets it uses.
func (h hopCheck) securityGroups(l *stepList, sourceSubnet, destSubnet string) {
	const operation = "evaluate destination's security groups, inbound (union of all attached SGs)"
	// PC-158: a security group input ingest could not read (an attachment, or a rule's protocol, port, source
	// or direction) makes the profile incomplete; no verdict is drawn from it.
	if unresolved := slices.Concat(h.destSG.Unresolved, h.sourceSG.Unresolved); len(unresolved) > 0 {
		l.add("sg_dest_ingress", h.destID, operation, TraceNotAssessable, "a security group input could not be read, so the rules are incomplete: "+strings.Join(unresolved, "; "), "")
		return
	}
	// PC-137: a resource with ZERO attached security groups is a missing-data case, not a "no rule matched"
	// implicit deny (I4). A security group that IS attached but whose rules are empty, or do not match, is a
	// computed deny (AWS: "allow rules only").
	if len(h.destSG.SGIDs) == 0 || (h.sourceID != "" && len(h.sourceSG.SGIDs) == 0) {
		bare := h.destID
		if len(h.destSG.SGIDs) > 0 {
			bare = h.sourceID
		}
		l.add("sg_dest_ingress", bare, operation, TraceNotAssessable, "the design shows no security group with rules for "+bare+", so what it accepts or sends is not known", "")
		return
	}
	_, initiator, responder := EvaluateConnection(h.sourceSG, h.destSG, h.sourceAddress(sourceSubnet), addressOf(h.ir, destSubnet), h.protocol, h.port)
	decides, reason := responder, sgReasonOrDefault(responder)
	if !initiator.Allowed {
		decides, reason = initiator, "on the way out of "+h.sourceID+", "+sgReasonOrDefault(initiator)
	}
	l.add("sg_dest_ingress", h.destID, operation, sgStepDecision(decides), reason, "SG "+decides.MatchedSG)
}
