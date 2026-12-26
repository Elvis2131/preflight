package core

import (
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strings"
)

// Can a request from the internet get in? Two facts decide it before any network ACL or security group
// (VPC User Guide, "Enable internet access for a VPC using an internet gateway"): every subnet the
// destination uses has a route to an internet gateway, and the destination holds a public address.

// UnmodelledRoutesAttr is the RawAttributes key ingest writes on a route table for the routes it read but
// cannot model as an edge: a list of {destination_cidr, target_kind, added_by}. An empty destination_cidr
// means the range is not known. added_by names something ingest does not read that was handed the table and
// may add routes to it. Two kinds are not IPv4 routes of the table and only keep a refusal open
// (unfollowedRoutes): ipv6 marks an IPv6 route, learned a gateway that adds routes to the table by itself.
const UnmodelledRoutesAttr = "unmodelled_routes"

const (
	internetGatewayRule = "VPC User Guide, Enable internet access for a VPC using an internet gateway"
	natGatewayRule      = "VPC User Guide, NAT gateways: external services can't initiate a connection with instances in a private subnet"
)

// tableRoute is one IPv4 route a table declares.
type tableRoute struct {
	dest      netip.Prefix
	destKnown bool
	kind      string // target kind, e.g. "internet_gateway"
	target    string
	addedBy   string // set when the route is only one that something unread may add, e.g. "module.network"
	gone      bool   // the target was removed
	modelled  bool   // the engine knows what the target does
}

// tableRoutes lists every IPv4 route the design gives a table, including the ones the engine cannot follow.
func tableRoutes(ir *IR, tableID string) []tableRoute {
	var out []tableRoute
	add := func(cidr string, r tableRoute) {
		p, err := netip.ParsePrefix(cidr)
		switch {
		case err == nil && !p.Addr().Is4():
			return
		case err == nil:
			r.dest, r.destKnown = p.Masked(), true
		default:
			r.modelled = false
		}
		out = append(out, r)
	}
	for _, e := range ir.Edges {
		cidr, _ := e.RawAttributes["destination_cidr"].(string)
		if e.Type != EdgeTypeRoutesTo || e.From != tableID || cidr == "" {
			continue
		}
		kind, _ := e.RawAttributes["target_kind"].(string)
		target := strings.TrimPrefix(e.To, removedRouteTargetPrefix)
		known := e.Resolution == ResolutionKnown && (kind == "internet_gateway" || kind == "nat_gateway")
		add(cidr, tableRoute{kind: kind, target: target, gone: known && !nodeExists(ir, e.To), modelled: known})
	}
	if n, ok := findNode(ir, tableID); ok {
		for _, m := range rawRuleMaps(n.RawAttributes[UnmodelledRoutesAttr]) {
			if m["ipv6"] == true || m["learned"] == true {
				continue
			}
			cidr, _ := m["destination_cidr"].(string)
			kind, _ := m["target_kind"].(string)
			addedBy, _ := m["added_by"].(string)
			add(cidr, tableRoute{kind: kind, addedBy: addedBy})
		}
	}
	return out
}

// unfollowedRoutes says which routes of a table Preflight does not follow that could still lead what out, or "": IPv6
// routes, and routes a gateway adds by itself. They never make a way out. They only keep "there is none" from being said.
func unfollowedRoutes(ir *IR, tableID, what string) string {
	v6 := func(cidr string) bool { // an unread range counts, a private one does not
		p, err := netip.ParsePrefix(cidr)
		return err != nil || (p.Addr().Is6() && !p.Addr().IsPrivate() && !p.Addr().IsLinkLocalUnicast())
	}
	const ipv6 = " also has an IPv6 route, which Preflight does not follow, so "
	for _, e := range ir.Edges {
		cidr, _ := e.RawAttributes["destination_cidr"].(string)
		if e.Type == EdgeTypeRoutesTo && e.From == tableID && cidr != "" && v6(cidr) && nodeExists(ir, e.To) {
			return tableID + ipv6 + what + " may leave over IPv6"
		}
	}
	n, _ := findNode(ir, tableID)
	learned := ""
	for _, m := range rawRuleMaps(n.RawAttributes[UnmodelledRoutesAttr]) {
		cidr, _ := m["destination_cidr"].(string)
		kind, _ := m["target_kind"].(string)
		switch {
		case m["ipv6"] == true && v6(cidr):
			return tableID + ipv6 + what + " may leave over IPv6"
		case m["learned"] == true:
			learned = tableID + " also takes routes from " + kindWords(kind) + ", which adds them by itself, so " + what + " may have a route the design does not show"
		}
	}
	return learned
}

// aroundPublic are the address ranges that are never a public address.
var aroundPublic = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("169.254.0.0/16")}

// private reports whether no public address is in the route's range.
func (r tableRoute) private() bool {
	return r.destKnown && slices.ContainsFunc(aroundPublic, func(p netip.Prefix) bool { return p.Bits() <= r.dest.Bits() && p.Contains(r.dest.Addr()) })
}

// publicRoutes splits a table's routes for one public address nobody knows: the default route, and the first route that
// sends only a part of the public addresses, or a part nobody can read, somewhere else.
func publicRoutes(ir *IR, tableID string) (whole, part *tableRoute) {
	routes := tableRoutes(ir, tableID)
	for i := range routes {
		if r := &routes[i]; r.modelled && r.dest.Bits() == 0 {
			whole = r
		}
	}
	for i := range routes {
		r := &routes[i]
		if r.addedBy != "" || r.private() || (r.destKnown && r.dest.Bits() == 0) || (whole != nil && r.modelled && r.target == whole.target) {
			continue
		}
		return whole, r
	}
	return whole, nil
}

// covers says where a route for a part of the public addresses leads, and that nobody knows whether what is in it.
func (r tableRoute) covers(tableID, what string) string {
	to := kindWords(r.kind)
	if r.modelled {
		to = r.target
	}
	if r.gone {
		to += ", which no longer exists"
	}
	if !r.destKnown {
		return tableID + " has a route to " + to + " whose address range is not known, so it may cover " + what
	}
	return tableID + " sends " + r.dest.String() + " to " + to + ", and whether " + what + " is in that range is not known"
}

// kindWords turns a target kind into words a user reads, article included.
func kindWords(kind string) string {
	if kind == "" {
		return "a target the design does not describe"
	}
	words := strings.Split(kind, "_")
	for i, w := range words {
		if w == "nat" || w == "vpc" || w == "vpn" {
			words[i] = strings.ToUpper(w)
		}
	}
	article := "a "
	if strings.ContainsRune("aeio", rune(kind[0])) {
		article = "an "
	}
	return article + strings.Join(words, " ")
}

// mayCover says why a route the engine cannot follow leaves the question open.
func (r tableRoute) mayCover(tableID, what string) string {
	switch {
	case r.addedBy != "":
		return r.addedBy + " is given " + tableID + " and may add routes to it, and what it contains is not read"
	case !r.destKnown:
		return tableID + " has a route to " + kindWords(r.kind) + " whose address range is not known, so it may cover " + what
	}
	return tableID + " has a route to " + kindWords(r.kind) + " that may cover " + what + " and is not modelled"
}

// subnetRouteTable returns the table whose routes the subnet uses, or why that is not known. A table that
// declares no route is still an answer: it holds only the VPC's local route.
func subnetRouteTable(ir *IR, subnetID string) (tableID, unknown string) {
	if sn, ok := findNode(ir, subnetID); ok && len(UnresolvedInputs(sn, AffectsRouting)) > 0 {
		return "", "a route table association for " + subnetID + " could not be read, so its routes are unknown"
	}
	if several := severalRouteTables(ir, subnetID); several != "" {
		return "", several
	}
	id, ok := explicitRouteTable(ir, subnetID)
	if !ok {
		id, _, ok = resolveSubnetRouteTable(ir, subnetID)
	}
	if !ok {
		return "", subnetID + " has no route table the design describes, so it may use its VPC's main route table, whose routes are not declared"
	}
	if tn, found := findNode(ir, id); found && len(UnresolvedInputs(tn, AffectsRoutes)) > 0 {
		return "", "a route in " + id + " could not be read, so the table's routes are unknown"
	}
	return id, ""
}

// internetSource reads the caller's address. An empty one means anywhere on the internet.
func internetSource(cidr string) (src netip.Prefix, problem string) {
	if cidr == "" {
		cidr = "0.0.0.0/0"
	}
	p, err := netip.ParsePrefix(cidr)
	if err != nil {
		a, aerr := netip.ParseAddr(cidr)
		if aerr != nil {
			return netip.Prefix{}, "the source address " + cidr + " could not be read"
		}
		p = netip.PrefixFrom(a, a.BitLen())
	}
	if !p.Addr().Is4() {
		return netip.Prefix{}, "the source address " + cidr + " is IPv6, and only IPv4 routes are modelled"
	}
	if p.Bits() > 0 && p.Addr().IsPrivate() {
		return netip.Prefix{}, "the source address " + cidr + " is private, so the request does not arrive through an internet gateway; choose the component it comes from instead"
	}
	return p.Masked(), ""
}

// internetRoute decides whether subnetID exchanges traffic with src through an internet gateway.
func internetRoute(ir *IR, subnetID string, src netip.Prefix) (TraceDecision, string, string) {
	tableID, unknown := subnetRouteTable(ir, subnetID)
	if unknown != "" {
		return TraceNotAssessable, unknown, ""
	}
	anywhere := src.Bits() == 0

	var best *tableRoute                       // the most specific route covering all of src (AWS: longest prefix match)
	var partly, elsewhere, unclear *tableRoute // routes for part of src: to an internet gateway, to a known target, to an unknown one
	routes := tableRoutes(ir, tableID)
	for i := range routes {
		r := &routes[i]
		switch {
		case !r.destKnown:
			unclear = r
		case r.dest.Bits() <= src.Bits() && r.dest.Contains(src.Addr()):
			if best == nil || r.dest.Bits() > best.dest.Bits() {
				best = r
			}
		case !src.Contains(r.dest.Addr()):
		case !r.modelled:
			if !anywhere || !r.dest.Addr().IsPrivate() {
				unclear = r
			}
		case r.kind == "internet_gateway" && !r.gone:
			partly = r
		default:
			elsewhere = r
		}
	}

	// A design open to the internet at large stays open when part of it is routed elsewhere.
	open := best != nil && best.modelled && !best.gone && best.kind == "internet_gateway"
	switch {
	case open && (anywhere || (unclear == nil && elsewhere == nil)):
		if decision, why := gatewayServesSubnet(ir, best.target, subnetID); decision != TraceAllow {
			return decision, why, internetGatewayRule
		}
		return TraceAllow, subnetID + " has a route to " + best.target + " in " + tableID, internetGatewayRule
	case best != nil && !best.modelled:
		return TraceNotAssessable, tableID + " sends this traffic to " + kindWords(best.kind) + ", which is not modelled, so whether the internet can reach " + subnetID + " is unknown", ""
	case unclear != nil:
		return TraceNotAssessable, unclear.mayCover(tableID, "this traffic"), ""
	case open:
		return TraceNotAssessable, tableID + " routes only part of this address range to an internet gateway", ""
	case partly != nil:
		return TraceNotAssessable, tableID + " routes only " + partly.dest.String() + " to an internet gateway, so only part of the internet can reach " + subnetID, ""
	case best != nil && best.gone:
		return TraceDeny, "the internet route in " + tableID + " points at " + best.target + ", which no longer exists, so the internet cannot reach " + subnetID, internetGatewayRule
	case best != nil:
		return TraceDeny, tableID + " sends internet traffic through NAT gateway " + best.target + ", which lets connections out but not in, so the internet cannot reach " + subnetID, natGatewayRule
	}
	return TraceDeny, tableID + " has no route to an internet gateway for this traffic, so the internet cannot reach " + subnetID, internetGatewayRule
}

// gatewayServesSubnet checks a route's internet gateway can carry the subnet's traffic: "To use an internet
// gateway, you must attach it to a VPC and configure routing" (VPC User Guide, "Enable internet access for a
// VPC using an internet gateway"), so it has to be attached to the subnet's own VPC.
func gatewayServesSubnet(ir *IR, gatewayID, subnetID string) (TraceDecision, string) {
	if declaredInCopies(ir, gatewayID) {
		return TraceNotAssessable, subnetID + " has a route to " + gatewayID + ", but it is declared with count or for_each, so whether the design creates that gateway is not known"
	}
	gatewayVPC, attached := containingVPC(ir, gatewayID)
	subnetVPC, placed := containingVPC(ir, subnetID)
	switch {
	case !attached:
		return TraceNotAssessable, subnetID + " has a route to " + gatewayID + ", but the design does not show which VPC that gateway is attached to, and it carries traffic only for that VPC"
	case !placed:
		return TraceNotAssessable, subnetID + " has a route to " + gatewayID + ", but which VPC the subnet is in is not known, and the gateway carries traffic only for " + gatewayVPC
	case gatewayVPC != subnetVPC:
		return TraceDeny, subnetID + " is in " + subnetVPC + " and has a route to " + gatewayID + ", which is attached to " + gatewayVPC + ", so it carries no traffic for this subnet"
	case declaredInCopies(ir, subnetVPC):
		return TraceNotAssessable, subnetID + " has a route to " + gatewayID + ". " + copiedVPCReason(subnetVPC)
	}
	return TraceAllow, ""
}

// NoInternetAccessAttr is the RawAttributes key ingest writes on a gateway whose own settings make it no way to the
// internet: the provider's words for it.
const NoInternetAccessAttr = "no_internet_access"

// noInternetAccess reads that: the provider's words when the gateway is no way to the internet, or why it is not known.
func noInternetAccess(gateway Node) (says, unknown string) {
	if unread := UnresolvedInputs(gateway, AffectsInternetAccess); len(unread) > 0 {
		return "", "whether " + gateway.ID + " leads to the internet could not be read: " + strings.Join(unread, "; ")
	}
	says, _ = gateway.RawAttributes[NoInternetAccessAttr].(string)
	return says, ""
}

const natPlacementRule = "VPC User Guide, Troubleshoot NAT gateways: \"The NAT gateway must be in a public subnet with a route table that routes internet traffic to an internet gateway.\""

// natLeadsOut checks a route's NAT gateway takes a subnet's traffic on to the internet: the design surely creates it,
// it is a public one, and it is itself in a subnet with a route to an internet gateway. A gateway drawn in no subnet
// is not judged on that last point: a regional one has none.
func natLeadsOut(ir *IR, gatewayID, subnetID string) (decision TraceDecision, why, rule string) {
	leads := subnetID + " has a route to " + gatewayID
	if declaredInCopies(ir, gatewayID) {
		return TraceNotAssessable, leads + ", but it is declared with count or for_each, so whether the design creates that gateway is not known", ""
	}
	n, _ := findNode(ir, gatewayID)
	private, unread := noInternetAccess(n)
	subnets, unknown := placedSubnets(ir, gatewayID)
	switch {
	case unread != "":
		return TraceNotAssessable, leads + ", but " + unread, ""
	case private != "":
		onlyPrivate := leads + ", but " + gatewayID + " is private: it leads to other private networks, not to the internet"
		// One of those networks may have a way out of its own, so where the gateway's own subnet leads has to be known.
		if unknown != "" {
			return TraceNotAssessable, onlyPrivate + ". Whether they lead on is not known: " + unknown, private
		}
		for _, s := range subnets {
			tableID, unknown := subnetRouteTable(ir, s)
			if unknown != "" {
				return TraceNotAssessable, onlyPrivate + ". Whether they lead on is not known: " + unknown, private
			}
			if _, unmodelled := defaultRoute(ir, tableID); unmodelled != nil {
				return TraceNotAssessable, onlyPrivate + ". From there, " + unmodelled.mayCover(tableID, "traffic to the internet"), private
			}
		}
		return TraceDeny, onlyPrivate, private
	}
	if unknown != "" {
		return TraceNotAssessable, leads + ", but " + unknown, ""
	}
	for _, s := range subnets {
		tableID, unknown := subnetRouteTable(ir, s)
		if unknown != "" {
			return TraceNotAssessable, leads + ", which is in " + s + ", but whether that subnet leads to the internet is not known: " + unknown, ""
		}
		target, unmodelled := defaultRoute(ir, tableID)
		kind := ""
		for _, r := range tableRoutes(ir, tableID) {
			if r.target == target && r.modelled && !r.gone && target != "" {
				kind = r.kind
			}
		}
		switch {
		case kind == "internet_gateway":
			if decision, why := gatewayServesSubnet(ir, target, s); decision != TraceAllow {
				return decision, leads + ", which is in " + s + ". " + why, internetGatewayRule
			}
		case unmodelled != nil:
			return TraceNotAssessable, leads + ", which is in " + s + ", but " + unmodelled.mayCover(tableID, "traffic to the internet"), ""
		default:
			return TraceDeny, leads + ", but that gateway is in " + s + ", whose route table " + tableID + " has no route to an internet gateway", natPlacementRule
		}
	}
	return TraceAllow, "", ""
}

// placedSubnets returns every subnet id is placed in (directly, or through a subnet group), sorted, or why
// the placement is not known.
func placedSubnets(ir *IR, id string) (subnets []string, unknown string) {
	seen := map[string]bool{id: true}
	queue := []string{id}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if n, ok := findNode(ir, cur); ok {
			if unread := UnresolvedInputs(n, AffectsPlacement); len(unread) > 0 {
				return nil, "the subnets of " + id + " could not be read: " + strings.Join(unread, "; ")
			}
		}
		for e := range outgoing(ir.Edges, EdgeTypeContainedIn, cur) {
			if seen[e.To] {
				continue
			}
			seen[e.To] = true
			if e.Resolution != ResolutionKnown {
				return nil, cur + " is placed in " + e.To + ", which the design does not describe"
			}
			if isSubnet(ir, e.To) {
				subnets = append(subnets, e.To)
			} else {
				queue = append(queue, e.To)
			}
		}
	}
	sort.Strings(subnets)
	return subnets, ""
}

// isSubnet recognises a subnet by its role, or by having a route table. Never by a provider's naming.
func isSubnet(ir *IR, id string) bool {
	if n, ok := findNode(ir, id); ok && n.RawAttributes["network_role"] == "subnet" {
		return true
	}
	_, ok := explicitRouteTable(ir, id)
	return ok
}

// publicAddress decides whether id holds a public IPv4 address the internet can address.
func publicAddress(ir *IR, id string, subnets []string) PublicAddress {
	n, _ := findNode(ir, id)
	if n.RawAttributes["public_address_model"] == "declared_flag" {
		return declaredPublicAddress(n)
	}
	var first PublicAddress
	for i, sub := range subnets {
		pa := ResolvePublicIPv4(ir, id, sub)
		if i == 0 {
			first = pa
		} else if pa.Decision != first.Decision {
			return PublicAddress{Decision: TraceNotAssessable, Reason: "whether " + id + " gets a public address differs between " + subnets[0] + " and " + sub}
		}
	}
	return first
}

// declaredBool reads a true/false setting. The canvas holds every setting as text and Terraform accepts the
// quoted form too, so text counts. unread says why a declared value is neither.
func declaredBool(n Node, attr string) (value, declared bool, unread string) {
	switch v := n.RawAttributes[attr].(type) {
	case nil:
		return false, false, ""
	case bool:
		return v, true, ""
	case string:
		if v == "" || v == "true" || v == "false" {
			return v == "true", v != "", ""
		}
	}
	return false, true, fmt.Sprintf("%s declares %s = %v, which is neither true nor false", n.ID, attr, n.RawAttributes[attr])
}

// declaredPublicAddress reads the attribute the provider mapping names as deciding whether the service is
// public. The meaning, the default and their source are all provider data.
func declaredPublicAddress(n Node) PublicAddress {
	flag, _ := n.RawAttributes["public_address_flag"].(map[string]any)
	attr, _ := flag["attribute"].(string)
	publicWhen, ok := flag["public_when"].(bool)
	rule, _ := flag["rule"].(string)
	if attr == "" || !ok {
		return PublicAddress{Decision: TraceNotAssessable, Reason: "how " + n.ID + " obtains a public address is not modelled"}
	}
	if unread := UnresolvedInputs(n, AffectsExposure); len(unread) > 0 {
		return PublicAddress{Decision: TraceNotAssessable, Reason: "whether " + n.ID + " is public could not be read: " + strings.Join(unread, "; ")}
	}

	value, declared, unread := declaredBool(n, attr)
	if unread != "" {
		return PublicAddress{Decision: TraceNotAssessable, Reason: unread}
	}

	answer := func(public, assumed bool, because string) PublicAddress {
		if public {
			return PublicAddress{Decision: TraceAllow, Assumed: assumed, Rule: rule, Reason: because + ", so it has a public address"}
		}
		return PublicAddress{Decision: TraceDeny, Assumed: assumed, Rule: rule, Reason: because + ", so it has only private addresses and the internet cannot reach it"}
	}
	if declared {
		return answer(value == publicWhen, false, fmt.Sprintf("%s declares %s = %v", n.ID, attr, value))
	}
	why, _ := flag["when_undeclared"].(string)
	undeclared := n.ID + " does not declare " + attr + ". " + why
	if public, ok := flag["default_public"].(bool); ok {
		return answer(public, true, undeclared)
	}
	return PublicAddress{Decision: TraceNotAssessable, Reason: undeclared + ", so whether it has a public address is unknown", Rule: rule}
}

// internetEntrySteps answers whether the internet can reach destID, as the trace steps to record. A step
// that certainly blocks comes before one that is merely unknown.
func internetEntrySteps(ir *IR, destID, sourceCIDR string, prov Provenance) []TraceStep {
	route := TraceStep{Step: "route_selection", Component: destID, Operation: "check the destination's subnets have a route to an internet gateway", Decision: TraceNotAssessable, Provenance: prov}

	src, problem := internetSource(sourceCIDR)
	if problem != "" {
		route.Reason = problem
		return []TraceStep{route}
	}
	subnets, unknown := placedSubnets(ir, destID)
	if unknown == "" && len(subnets) == 0 {
		unknown = destID + " is not placed in a subnet, so whether the internet can reach it is unknown"
	}
	if unknown != "" {
		route.Reason = unknown
	} else {
		route.Component, route.Decision, route.Reason, route.RuleCited = internetRoutes(ir, destID, subnets, src)
	}

	pa := publicAddress(ir, destID, subnets)
	if pa.Decision == "" {
		return []TraceStep{route} // no subnet to read a public address from
	}
	address := TraceStep{Step: "public_address", Component: destID, Operation: "check the destination holds a public address the internet can reach",
		Decision: pa.Decision, Reason: pa.Reason, RuleCited: pa.Rule, Provenance: prov}
	if pa.Assumed {
		address.Provenance = NewProvenance(KindAssumed, "core/trace:"+destID+":public-address-default").WithReason(pa.Reason)
	}
	if route.Decision == TraceNotAssessable && address.Decision == TraceDeny {
		return []TraceStep{address, route}
	}
	return []TraceStep{route, address}
}

// internetRoutes combines internetRoute over every subnet the destination uses. Some open and some closed
// is neither: only part of the service can be reached.
func internetRoutes(ir *IR, destID string, subnets []string, src netip.Prefix) (component string, decision TraceDecision, reason, rule string) {
	first := map[TraceDecision]string{}
	reasons, rules := map[string]string{}, map[string]string{}
	for _, s := range subnets {
		d, why, cite := internetRoute(ir, s, src)
		reasons[s], rules[s] = why, cite
		if _, seen := first[d]; !seen {
			first[d] = s
		}
	}
	unknown, isUnknown := first[TraceNotAssessable]
	closed, isClosed := first[TraceDeny]
	open, isOpen := first[TraceAllow]
	switch {
	case isUnknown:
		return unknown, TraceNotAssessable, reasons[unknown], rules[unknown]
	case isClosed && isOpen:
		return closed, TraceNotAssessable, reasons[closed] + ". " + open + " can be reached, so only part of " + destID + " is open to the internet", rules[closed]
	case isClosed:
		return closed, TraceDeny, reasons[closed], rules[closed]
	}
	return open, TraceAllow, reasons[open], rules[open]
}
