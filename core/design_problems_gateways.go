package core

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// What this file looks for is about the way out of a network: gateways, the routes to them, and the subnets that need one.

// isPublic reports whether a subnet is known to have a route to an internet gateway.
func isPublic(ir *IR, subnet string) bool {
	public, _ := IsPublicSubnetIR(ir, subnet)
	return public
}

// leadsOut reports whether traffic to the internet has a way out of a subnet: a route to a gateway that serves it.
func leadsOut(ir *IR, subnet string) bool {
	table, _, ok := ResolveSubnetRouteTable(ir, subnet)
	if !ok {
		return false
	}
	allowed, kind, _ := EvaluateEgressRoute(ir, subnet)
	gateway, _ := defaultRoute(ir, table)
	if !allowed {
		return false
	}
	if kind == "internet_gateway" {
		decision, _ := gatewayServesSubnet(ir, gateway, subnet)
		return decision == TraceAllow
	}
	decision, _, _ := natLeadsOut(ir, gateway, subnet)
	return kind == "nat_gateway" && decision == TraceAllow
}

// gateways looks for address gateways that cannot reach the internet from where they stand.
func (s search) gateways(d *sketch) (out []found) {
	gateways := d.all(PartAddressGateway)
	if len(gateways) == 0 {
		return nil
	}
	ir := s.Read(d.CanvasDocument)
	for _, id := range gateways {
		n, _ := findNode(ir, id)
		if private, unread := noInternetAccess(n); private != "" || unread != "" {
			continue
		}
		in := d.joined(id, EdgeTypeContainedIn, PartSubnet)
		if len(in) == 1 && (isPublic(ir, in[0]) || s.wayUnknown(ir, in[0])) {
			continue
		}
		p := s.problem(ProblemMustFix, "gateway_place", id, "gateway_place", append([]string{id}, in...)...)
		p.Why = "It passes traffic on to an internet gateway, so it has to stand in a subnet with a route to one."
		network := d.networkOf(id)
		name := d.name(id)
		if !strings.Contains(strings.ToLower(name), "gateway") {
			name = "The NAT gateway " + quote(name) // a name like "Internet Access" does not say what stands wrong
		}
		switch len(in) {
		case 0:
			p.Title = name + " stands in no subnet"
		case 1:
			p.Title = name + " has no way to the internet from " + d.name(in[0])
		default:
			p.Title = fmt.Sprintf("%s stands in %d subnets, and takes one", name, len(in))
		}
		zones := map[string]bool{}
		for _, sub := range append(slices.Clone(in), s.subnetsRoutedTo(d, id)...) {
			zones[d.node(sub).AvailabilityZone] = true
		}
		zone := ""
		if len(zones) > 0 {
			zone = sortedKeys(zones)[0]
		}
		public := slices.DeleteFunc(d.all(PartSubnet), func(sub string) bool {
			return !isPublic(ir, sub) || (network != "" && d.networkOf(sub) != network)
		})
		slices.SortStableFunc(public, func(a, b string) int { // its own zone first, so that a lost zone takes nothing else with it
			return boolInt(zones[d.node(b).AvailabilityZone]) - boolInt(zones[d.node(a).AvailabilityZone])
		})
		move := func(d *sketch, sub string) {
			for _, old := range in {
				d.unjoin(EdgeTypeContainedIn, id, old)
			}
			d.join(EdgeTypeContainedIn, "subnets", id, sub)
		}
		for _, sub := range public[:min(len(public), 2)] {
			p.repairs = append(p.repairs, repair{label: "Move " + d.name(id) + " to " + d.name(sub),
				says:  says(d.name(sub) + " has a route to the internet gateway. The subnets that use " + d.name(id) + " keep their routes."),
				apply: func(d *sketch) { move(d, sub) }})
		}
		if len(public) == 0 {
			if len(in) == 1 && s.onlyPublicThingsIn(d, in[0]) {
				p.repairs = append(p.repairs, repair{label: "Give " + d.name(in[0]) + " a route to the internet",
					says: says(d.name(in[0]) + " becomes a public subnet: everything outside the network goes to the internet gateway."), apply: func(d *sketch) { s.openSubnet(d, in[0]) }})
			}
			p.repairs = append(p.repairs, repair{label: "Draw a public subnet for " + d.name(id), says: s.whatIsNew, apply: func(d *sketch) {
				if sub := s.publicSubnet(d, network, zone); sub != "" {
					move(d, sub)
				}
			}})
		}
		out = append(out, p)
	}
	return out
}

// wayUnknown reports whether the design does not say which routes a subnet has.
func (s search) wayUnknown(ir *IR, subnet string) bool {
	_, unknown := subnetRouteTable(ir, subnet)
	return unknown != "" && len(UnresolvedInputs(mustNode(ir, subnet), AffectsRouting)) > 0
}

func mustNode(ir *IR, id string) Node { n, _ := findNode(ir, id); return n }

// subnetsRoutedTo are the subnets whose route table leads to a gateway.
func (s search) subnetsRoutedTo(d *sketch, gateway string) (ids []string) {
	for _, sub := range d.all(PartSubnet) {
		for _, table := range d.joined(sub, EdgeTypeDependsOn, PartRouteTable) {
			if slices.ContainsFunc(d.node(table).Routes, func(r CanvasRoute) bool { return r.Target == gateway }) {
				ids = append(ids, sub)
			}
		}
	}
	return ids
}

// notPublic are the subnets of a route table that are not there for what the internet reaches, or in which nothing says so.
func (s search) notPublic(d *sketch, table string) []string {
	return slices.DeleteFunc(s.subnetsWith(d, table), func(sub string) bool {
		return s.onlyPublicThingsIn(d, sub) && slices.ContainsFunc(d.Edges, func(e CanvasEdge) bool {
			return e.Type == EdgeTypeContainedIn && e.To == sub && d.node(e.From) != nil
		})
	})
}

// onlyPublicThingsIn reports whether nothing stands in a subnet that belongs in a private one.
func (s search) onlyPublicThingsIn(d *sketch, subnet string) bool {
	return !slices.ContainsFunc(d.Edges, func(e CanvasEdge) bool {
		if e.Type != EdgeTypeContainedIn || e.To != subnet || d.node(e.From) == nil || d.part(e.From) == PartAddressGateway {
			return false
		}
		place, ok := s.Facts.place(*d.node(e.From))
		return !ok || place.Tier != TierPublic
	})
}

// publicRoutes returns a route table of a network that leads everything to its internet gateway. It draws what is missing.
func (s search) publicRoutes(d *sketch, network string) string {
	gateway := ""
	for _, id := range d.all(PartInternetGateway) {
		if at := d.joined(id, EdgeTypeContainedIn, PartNetwork); slices.Equal(at, []string{network}) || (len(at) == 0 && gateway == "") {
			gateway = id
		}
	}
	if gateway == "" {
		gateway = d.add("internet-gateway", "Internet gateway", PartInternetGateway, nil)
	}
	d.join(EdgeTypeContainedIn, "internet_gateway", gateway, network)
	for _, table := range d.all(PartRouteTable) {
		if slices.Equal(d.node(table).Routes, []CanvasRoute{{DestinationCIDR: anyAddress, Target: gateway}}) {
			return table
		}
	}
	return d.add("public-routes", "Public routes", PartRouteTable, func(n *CanvasNode) { n.Routes = []CanvasRoute{{DestinationCIDR: anyAddress, Target: gateway}} })
}

// openSubnet gives a subnet the routes of a public one.
func (s search) openSubnet(d *sketch, subnet string) {
	network := d.networkOf(subnet)
	if network == "" {
		return
	}
	table := s.publicRoutes(d, network)
	for _, old := range d.joined(subnet, EdgeTypeDependsOn, PartRouteTable) {
		d.unjoin(EdgeTypeDependsOn, subnet, old)
	}
	d.join(EdgeTypeDependsOn, "route_table", subnet, table)
}

// publicSubnet draws a public subnet in a network, in this zone if one is named, and returns its id. No network means the
// first one, or a new one. It returns "" when there is no room.
func (s search) publicSubnet(d *sketch, network, zone string) string {
	if all := d.all(PartNetwork); d.node(network) == nil && len(all) > 0 {
		network = all[0]
	}
	if d.node(network) == nil {
		network = s.drawNetwork(d)
	}
	if _, ok := d.rangeOf(network); !ok {
		s.giveNetworkRange(d, network)
	}
	next := NextSubnetRange(d.facts, d.CanvasDocument, s.workload, network, s.regionOf(d, network))
	if next.CIDR == "" {
		return ""
	}
	zone = cmp.Or(zone, next.AvailabilityZone)
	name := "Public"
	if zone != "" {
		name += " " + strings.ToUpper(zone[len(zone)-1:])
	}
	id := d.add(strings.ToLower(strings.ReplaceAll(name, " ", "-")), name, PartSubnet, func(n *CanvasNode) { n.CIDRBlock, n.AvailabilityZone = next.CIDR, zone })
	d.join(EdgeTypeContainedIn, "vpc", id, network)
	s.openSubnet(d, id)
	return id
}

// whatIsNew names every part a repair draws.
func (s search) whatIsNew(before, after *sketch) string {
	var parts []string
	for _, n := range after.Nodes {
		if before.node(n.ID) != nil {
			continue
		}
		what := after.name(n.ID)
		if n.CIDRBlock != "" {
			what += " with " + n.CIDRBlock
		}
		if n.AvailabilityZone != "" {
			what += " in " + n.AvailabilityZone
		}
		parts = append(parts, what)
	}
	if len(parts) == 0 {
		return s.whatChanged(before, after)
	}
	return "Draws " + joinWith(parts, "and") + ". The rest of the network stays as it is."
}

// noWayOut are the subnets that need a way to the internet and have none.
func (s search) noWayOut(d *sketch, ir *IR, noWay map[string][]string) (out []found) {
	for _, sub := range d.all(PartSubnet) {
		arrows := noWay[sub]
		if len(arrows) == 0 {
			continue
		}
		p := s.problem(ProblemMustFix, "no_way_out", sub, "no_way_out", sub)
		p.Arrows = sortedUnique(arrows)
		p.Title = d.name(sub) + " has no way to the internet"
		p.Why = plural(len(p.Arrows), "connection leaves", "connections leave") + " the network from there, for an address " + s.Facts.Provider + " runs."
		gatewayIsNew := false
		for _, gateway := range d.all(PartAddressGateway) {
			in := d.joined(gateway, EdgeTypeContainedIn, PartSubnet)
			if len(in) != 1 || in[0] == sub || !leadsOut(ir, in[0]) || d.networkOf(gateway) != d.networkOf(sub) {
				continue
			}
			p.repairs = append(p.repairs, repair{label: "Send it through " + d.name(gateway), says: func(before, after *sketch) string {
				table := after.joined(sub, EdgeTypeDependsOn, PartRouteTable)
				if len(table) == 1 && before.node(table[0]) == nil && len(before.joined(sub, EdgeTypeDependsOn, PartRouteTable)) > 0 {
					return fmt.Sprintf("Gives %s a route table of its own: everything outside the network goes to %s. The other subnets keep their routes.", after.name(sub), after.name(gateway))
				}
				return fmt.Sprintf("Adds a route to %s: everything outside the network goes to %s.", joinWith(after.names(table), "and"), after.name(gateway))
			}, apply: func(d *sketch) { s.sendThrough(d, sub, gateway, noWay) }})
		}
		if len(p.repairs) == 0 && d.networkOf(sub) != "" {
			p.repairs = []repair{{label: "Add a NAT gateway for " + d.name(sub), says: s.whatIsNew, apply: func(d *sketch) { s.addGatewayFor(d, sub, noWay) }}}
			gatewayIsNew = true
		}
		if private, names := s.reachPrivately(ir, p.Arrows); len(names) == 1 && gatewayIsNew {
			p.repairs = append([]repair{private}, p.repairs...) // enough by itself, and one part less to run
		} else if len(names) > 0 {
			p.repairs = append(p.repairs, private)
		}
		out = append(out, p)
	}
	return out
}

// sendThrough sends everything that leaves the network from a subnet to a gateway. Another subnet with the same table,
// which has no way out and does not need one, keeps it as it is: this one then gets a table of its own.
func (s search) sendThrough(d *sketch, subnet, gateway string, noWay map[string][]string) {
	tables := d.joined(subnet, EdgeTypeDependsOn, PartRouteTable)
	if len(tables) > 1 {
		return
	}
	isDefault := func(r CanvasRoute) bool { return r.DestinationCIDR == anyAddress }
	own := []CanvasRoute{}
	if len(tables) == 1 {
		own = slices.DeleteFunc(slices.Clone(d.node(tables[0]).Routes), isDefault)
		if len(own) == len(d.node(tables[0]).Routes) && slices.ContainsFunc(s.subnetsWith(d, tables[0]), func(other string) bool { return other != subnet && len(noWay[other]) == 0 }) {
			d.unjoin(EdgeTypeDependsOn, subnet, tables[0])
			tables = nil
		}
	}
	if len(tables) == 0 {
		tables = []string{d.add("routes-"+subnet, d.name(subnet)+" routes", PartRouteTable, nil)}
		d.join(EdgeTypeDependsOn, "route_table", subnet, tables[0])
	}
	d.node(tables[0]).Routes = append(own, CanvasRoute{DestinationCIDR: anyAddress, Target: gateway})
}

// subnetsWith are the subnets that use a route table.
func (s search) subnetsWith(d *sketch, table string) []string {
	return slices.DeleteFunc(d.all(PartSubnet), func(sub string) bool {
		return !slices.Contains(d.joined(sub, EdgeTypeDependsOn, PartRouteTable), table)
	})
}

// addGatewayFor draws an address gateway in a public subnet of the network, and that subnet too when there is none, and
// sends a subnet through it.
func (s search) addGatewayFor(d *sketch, subnet string, noWay map[string][]string) {
	network, zone := d.networkOf(subnet), d.node(subnet).AvailabilityZone
	ir, stands := s.Read(d.CanvasDocument), ""
	for _, id := range s.subnetsIn(d, network) {
		if isPublic(ir, id) && id != subnet && (stands == "" || d.node(id).AvailabilityZone == zone) {
			stands = id
		}
	}
	if stands == "" {
		stands = s.publicSubnet(d, network, zone)
	}
	if stands == "" {
		return
	}
	gateway := d.add("nat-gateway", "NAT gateway", PartAddressGateway, nil)
	d.join(EdgeTypeContainedIn, "subnets", gateway, stands)
	s.sendThrough(d, subnet, gateway, noWay)
}

// routes looks for routes that lead nowhere or cannot be read.
func (s search) routes(d *sketch) (out []found) {
	for _, table := range d.all(PartRouteTable) {
		seen := map[string]int{}
		for _, r := range d.node(table).Routes {
			key := fmt.Sprintf("%s:%s:%s", table, r.DestinationCIDR, r.Target)
			if seen[key]++; seen[key] > 1 {
				key = fmt.Sprintf("%s:%d", key, seen[key])
			}
			_, err := netip.ParsePrefix(r.DestinationCIDR) // of IPv6 too, which a table can have beside the other
			readable := err == nil
			kind := d.part(r.Target)
			gateway := kind == PartInternetGateway || kind == PartAddressGateway
			switch {
			case d.node(r.Target) != nil && !gateway:
				p := s.problem(ProblemAdvice, "route_not_followed", key, "", table, r.Target)
				p.Source = nil
				p.Title = fmt.Sprintf("Preflight can't follow the route from %s to %s yet", d.name(table), d.name(r.Target))
				p.Why = "It only follows routes to an internet gateway or a NAT gateway. That is no fault in your design."
				out = append(out, p)
			case gateway && readable:
			default:
				p := s.problem(ProblemMustFix, "route_target", key, "route_target", table)
				p.Title, p.Why = "A route of "+d.name(table)+" leads nowhere", "A route says where traffic for a range of addresses goes, so it needs both."
				switch {
				case gateway && r.DestinationCIDR == "":
					p.Title = "A route of " + d.name(table) + " does not say what it is for"
				case gateway:
					p.Title = fmt.Sprintf("A route of %s is for %q, which is no range of addresses", d.name(table), r.DestinationCIDR)
				}
				var others []repair // what sends more somewhere, or lets more in, than was asked for
				for _, target := range s.gatewaysFor(d, table) {
					if gateway && target != r.Target {
						continue
					}
					to, ask := r.DestinationCIDR, &p.repairs
					if !readable {
						if slices.ContainsFunc(d.node(table).Routes, func(o CanvasRoute) bool { return o.DestinationCIDR == anyAddress }) {
							continue // everything has its way already
						}
						if to = anyAddress; r.DestinationCIDR != "" && !strings.HasPrefix(anyAddress, r.DestinationCIDR) {
							ask = &others
						}
					}
					what := fmt.Sprintf("%s then sends traffic for %s to %s.", d.name(table), to, d.name(target))
					if opens := s.notPublic(d, table); d.part(target) == PartInternetGateway && len(opens) > 0 {
						become := " becomes a public subnet"
						if len(opens) > 1 {
							become = " become public subnets"
						}
						ask, what = &others, joinWith(d.names(opens), "and")+become+", open to the internet where the rules allow it. "+what
					}
					*ask = append(*ask, repair{label: "Send it to " + d.name(target), says: says(what),
						apply: func(d *sketch) { d.changeRoute(table, r, CanvasRoute{DestinationCIDR: to, Target: target}) }})
				}
				p.repairs = append(p.repairs, repair{label: "Remove this route", says: says("The other routes of " + d.name(table) + " stay as they are."), apply: func(d *sketch) { d.changeRoute(table, r) }})
				p.repairs = append(p.repairs, others...)
				out = append(out, p)
			}
		}
	}
	return out
}

// changeRoute puts others in the place of a route. Another repair may have changed the table, so its place is looked up.
func (d *sketch) changeRoute(table string, old CanvasRoute, others ...CanvasRoute) {
	n := d.node(table)
	if i := slices.Index(n.Routes, old); i >= 0 {
		n.Routes = slices.Replace(slices.Clone(n.Routes), i, i+1, others...)
	}
}

// gatewaysFor are the gateways a route table could lead to: address gateways that stand in none of its own subnets
// first, then the internet gateway.
func (s search) gatewaysFor(d *sketch, table string) (out []string) {
	network, own := "", s.subnetsWith(d, table)
	for _, sub := range own {
		network = cmp.Or(network, d.networkOf(sub))
	}
	for _, kind := range []NetworkPart{PartAddressGateway, PartInternetGateway} {
		for _, id := range d.all(kind) {
			in := d.joined(id, EdgeTypeContainedIn, PartSubnet)
			if (network == "" || d.networkOf(id) == network) && !slices.ContainsFunc(in, func(sub string) bool { return slices.Contains(own, sub) }) {
				out = append(out, id)
			}
		}
	}
	return out
}
