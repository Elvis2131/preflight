package core

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// subnetNetworks looks for subnets that are in no network, or in more than one.
func (s search) subnetNetworks(d *sketch) (out []found) {
	for _, id := range d.all(PartSubnet) {
		in := d.joined(id, EdgeTypeContainedIn, PartNetwork)
		if len(in) == 1 {
			continue
		}
		p := s.problem(ProblemMustFix, "subnet_network", id, "subnet_network", id)
		p.Title, p.Why = d.name(id)+" is in no VPC", "A subnet is a part of one network, and gets its addresses from it."
		networks := d.all(PartNetwork)
		if len(in) > 1 {
			p.Title, networks = d.name(id)+" is in "+joinWith(d.names(in), "and"), in
		}
		around := s.networksAround(d, id)
		slices.SortStableFunc(networks, func(a, b string) int { return around[b] - around[a] })
		p.repairs = s.intoNetwork(d, []string{id}, networks)
		p.Arrows = s.arrowsOf(d, []string{id})
		out = append(out, p)
	}
	return out
}

// networksOf are the networks the subnets of a service are in, the one with most of them first. A subnet that is in none,
// or in several, says nothing.
func (s search) networksOf(d *sketch, id string) (networks []string, subnets map[string][]string) {
	subnets = map[string][]string{}
	for _, sub := range d.joined(id, EdgeTypeContainedIn, PartSubnet) {
		if network := d.networkOf(sub); network != "" {
			if len(subnets[network]) == 0 {
				networks = append(networks, network)
			}
			subnets[network] = append(subnets[network], sub)
		}
	}
	slices.SortStableFunc(networks, func(a, b string) int { return len(subnets[b]) - len(subnets[a]) })
	return networks, subnets
}

// inTwoNetworks reports whether a service stands in several networks and the provider takes only one.
func (s search) inTwoNetworks(d *sketch, id string) bool {
	_, one := s.Facts.oneNetwork(*d.node(id))
	networks, _ := s.networksOf(d, id)
	return one && len(networks) > 1
}

// oneNetwork looks for services in the subnets of several networks where the provider takes the subnets of one.
func (s search) oneNetwork(d *sketch) (out []found) {
	for _, n := range slices.Clone(d.Nodes) {
		if !s.inTwoNetworks(d, n.ID) {
			continue
		}
		networks, subnets := s.networksOf(d, n.ID)
		apart := map[string][]string{} // what it is connected with and would no longer share a network with, by the one it stays in
		for _, keep := range networks {
			apart[keep] = d.names(s.leftBehind(d, n.ID, networks, keep))
		}
		// With twice as many subnets as any other, a network is clearly the one that is meant.
		clear := len(subnets[networks[0]]) >= 2*len(subnets[networks[1]])
		if !clear {
			slices.SortStableFunc(networks, func(a, b string) int { return len(apart[a]) - len(apart[b]) })
		}
		p := s.problem(ProblemMustFix, "two_networks", n.ID, "", append([]string{n.ID}, d.joined(n.ID, EdgeTypeContainedIn, PartSubnet)...)...)
		rule, _ := s.Facts.oneNetwork(n)
		p.Source, p.Arrows = &rule, s.arrowsOf(d, []string{n.ID})
		p.Title, p.Why = d.name(n.ID)+" stands in "+joinWith(d.names(networks), "and"), "All its subnets have to be in one VPC."
		p.eachCounts, p.Choose = true, !clear || slices.ContainsFunc(networks, func(other string) bool { return len(apart[other]) < len(apart[networks[0]]) })
		for _, keep := range networks {
			p.repairs = append(p.repairs, repair{label: "Keep " + d.name(n.ID) + " in " + d.name(keep) + " only", says: s.whereItStays(n.ID, apart[keep]), apply: func(d *sketch) { s.stayIn(d, n.ID, keep) }})
		}
		out = append(out, p)
	}
	return out
}

// whereItStays is whereNow with the connections that lead to another network from then on.
func (s search) whereItStays(id string, apart []string) func(before, after *sketch) string {
	return func(before, after *sketch) string {
		says := s.whereNow(id)(before, after)
		switch len(apart) {
		case 0:
			return says
		case 1:
			return says + " Its connection with " + apart[0] + " then crosses to another VPC."
		}
		return says + " Its connections with " + joinWith(apart, "and") + " then cross to another VPC."
	}
}

// leftBehind are the parts a service is connected with that stand in one of these networks, and not in the one it stays in.
func (s search) leftBehind(d *sketch, id string, networks []string, keep string) (parts []string) {
	for _, e := range d.Edges {
		if !drawnAsTraffic(Edge{Type: e.Type}) || (e.From != id) == (e.To != id) {
			continue
		}
		other := e.To
		if other == id {
			other = e.From
		}
		in, _ := s.networksOf(d, other)
		if !slices.Contains(parts, other) && !slices.Contains(in, keep) && slices.ContainsFunc(in, func(n string) bool { return slices.Contains(networks, n) }) {
			parts = append(parts, other)
		}
	}
	return parts
}

// stayIn takes a service out of every network but one, and gives it as many zones there as it needs.
func (s search) stayIn(d *sketch, id, network string) {
	for _, other := range d.joined(id, EdgeTypeContainedIn, PartNetwork) {
		if other != network {
			d.unjoin(EdgeTypeContainedIn, id, other)
		}
	}
	known := true
	for _, sub := range d.joined(id, EdgeTypeContainedIn, PartSubnet) {
		if in := d.networkOf(sub); in != network && in != "" {
			d.unjoin(EdgeTypeContainedIn, id, sub)
		} else if d.node(sub).AvailabilityZone == "" {
			known = false
		}
	}
	if place, ok := s.Facts.place(*d.node(id)); ok && place.Zones > 0 && known {
		s.spreadOut(d, id, place)
	}
}

// networksAround counts the other subnets of the services in a subnet, by the network they are in.
func (s search) networksAround(d *sketch, subnet string) map[string]int {
	around := map[string]int{}
	for _, e := range d.Edges {
		if e.Type != EdgeTypeContainedIn || e.To != subnet {
			continue
		}
		_, subnets := s.networksOf(d, e.From)
		for network, in := range subnets {
			around[network] += len(in)
		}
	}
	return around
}

// drawNetwork draws a network around every subnet that is in none, and returns its id.
func (s search) drawNetwork(d *sketch) string {
	network := d.add("vpc", "VPC", PartNetwork, nil)
	for _, sub := range s.subnetsIn(d, "") {
		if len(d.joined(sub, EdgeTypeContainedIn, PartNetwork)) == 0 {
			d.join(EdgeTypeContainedIn, "vpc", sub, network)
		}
	}
	s.giveNetworkRange(d, network)
	return network
}

// spread looks for services in fewer zones than they need.
func (s search) spread(d *sketch) (out []found) {
	for _, n := range slices.Clone(d.Nodes) {
		place, ok := s.Facts.place(n)
		if !ok || place.Zones == 0 || s.inTwoNetworks(d, n.ID) {
			continue // which of its subnets count is not known before it stands in one network
		}
		in := d.joined(n.ID, EdgeTypeContainedIn, PartSubnet)
		if len(in) == 0 && d.part(n.ID) == "" {
			continue // standing looks at a service that is in no subnet
		}
		zones, unknown := map[string]int{}, false
		for _, sub := range in {
			zone := d.node(sub).AvailabilityZone
			unknown = unknown || zone == ""
			zones[zone]++
		}
		tooMany := place.OnePerZone && len(in) > len(zones)
		if unknown || (len(zones) >= place.Zones && !tooMany) {
			continue
		}
		p := s.problem(ProblemMustFix, ProblemTooFewZones, n.ID, "", append([]string{n.ID}, in...)...)
		p.Source = &place.ZonesRule
		p.Arrows = s.arrowsOf(d, []string{n.ID})
		p.Title = fmt.Sprintf("%s needs subnets in %d zones, and it has %s", d.name(n.ID), place.Zones, zonesWords(len(zones)))
		p.Why = "With one zone, everything is lost with it. " + s.Facts.Provider + " asks for more than one."
		if len(zones) >= place.Zones {
			p.Title = d.name(n.ID) + " has more than one subnet in the same zone"
			p.Why = s.Facts.Provider + " takes one subnet in each zone."
		}
		p.repairs = []repair{{label: "Give " + d.name(n.ID) + " one subnet in each zone", says: s.whereNow(n.ID), apply: func(d *sketch) { s.spreadOut(d, n.ID, place) }}}
		if !tooMany {
			p.repairs[0].label = "Put " + d.name(n.ID) + " in a second zone too"
		}
		out = append(out, p)
	}
	return out
}

func zonesWords(n int) string {
	return []string{"none", "one", "two", "three"}[min(n, 3)]
}

// spreadOut gives a service subnets like the ones it has in as many zones as it needs, and draws one where there is none.
func (s search) spreadOut(d *sketch, id string, place NetworkPlace) {
	in := d.joined(id, EdgeTypeContainedIn, PartSubnet)
	zones := map[string]bool{}
	for _, sub := range in {
		zone := d.node(sub).AvailabilityZone
		if zones[zone] && place.OnePerZone {
			d.unjoin(EdgeTypeContainedIn, id, sub)
		}
		zones[zone] = true
	}
	ir := s.Read(d.CanvasDocument)
	network := d.networkOf(id)
	like := ""
	if len(in) > 0 {
		like = in[0]
	} else if all := d.all(PartNetwork); network == "" && len(all) > 0 {
		network = all[0]
	}
	for _, sub := range s.subnetsFor(d, ir, place, network, like, nil) {
		if zone := d.node(sub).AvailabilityZone; len(zones) < place.Zones && zone != "" && !zones[zone] {
			zones[zone] = true
			d.join(EdgeTypeContainedIn, "subnets", id, sub)
		}
	}
	for len(zones) < place.Zones && like != "" {
		sub := s.twin(d, like)
		if sub == "" || zones[d.node(sub).AvailabilityZone] {
			return
		}
		zones[d.node(sub).AvailabilityZone] = true
		d.join(EdgeTypeContainedIn, "subnets", id, sub)
	}
}

// whereNow says which subnets a service got.
func (s search) whereNow(ids ...string) func(before, after *sketch) string {
	return func(before, after *sketch) string {
		var parts []string
		names := func(d *sketch, subnets []string) string {
			out := make([]string, len(subnets))
			for i, sub := range subnets {
				out[i] = after.name(sub)
				if network := d.networkOf(sub); network != "" && slices.ContainsFunc(after.all(PartSubnet), func(o string) bool { return o != sub && after.name(o) == out[i] && after.networkOf(o) != network }) {
					out[i] += " in " + d.name(network) // another network has a subnet of this name
				}
			}
			return joinWith(out, "and")
		}
		for _, id := range ids {
			had := before.joined(id, EdgeTypeContainedIn, PartSubnet)
			has := after.joined(id, EdgeTypeContainedIn, PartSubnet)
			added := slices.DeleteFunc(slices.Clone(has), func(sub string) bool { return slices.Contains(had, sub) })
			gone := slices.DeleteFunc(slices.Clone(had), func(sub string) bool { return slices.Contains(has, sub) })
			if len(added) > 0 {
				parts = append(parts, after.name(id)+" also stands in "+names(after, added))
				if len(had) == 0 {
					parts[len(parts)-1] = after.name(id) + " stands in " + names(after, added)
				}
			}
			if len(gone) > 0 {
				parts = append(parts, after.name(id)+" leaves "+names(before, gone))
			}
			for _, sub := range added {
				if before.node(sub) == nil {
					n := after.node(sub)
					parts = append(parts, fmt.Sprintf("%s is new, with %s in %s", n.Label, n.CIDRBlock, n.AvailabilityZone))
				}
			}
		}
		return strings.Join(parts, ". ") + "."
	}
}

// subnetsFor are the subnets of a network a service belongs in, one of each zone. like is a subnet it stands in already,
// whose kind counts more than the usual tier. first are the ones to take before others.
func (s search) subnetsFor(d *sketch, ir *IR, place NetworkPlace, network, like string, first []string) []string {
	var public, private, closed, all []string
	subnets := append(slices.Clone(first), slices.DeleteFunc(d.all(PartSubnet), func(id string) bool { return slices.Contains(first, id) })...)
	for _, id := range subnets {
		if network != "" && d.networkOf(id) != network {
			continue
		}
		all = append(all, id)
		switch {
		case isPublic(ir, id):
			public = append(public, id)
		case leadsOut(ir, id) || !s.localOnly(ir, id):
			private = append(private, id)
		default:
			closed = append(closed, id)
		}
	}
	tier := place.Tier
	switch {
	case slices.Contains(public, like):
		tier = TierPublic
	case slices.Contains(private, like):
		tier = TierPrivate
	case slices.Contains(closed, like):
		tier = TierData
	}
	order := map[NetworkTier][][]string{
		TierPublic:  {public, all},
		TierPrivate: {private, closed, all},
		TierData:    {closed, private, all},
	}[tier]
	for _, group := range order {
		if like == "" && place.Zones > 0 && s.zoneCount(d, group) < place.Zones && s.zoneCount(d, all) >= place.Zones {
			continue // too few of this kind, so the next kind, which has enough
		}
		if len(group) > 0 {
			return s.besideEachOther(d, group, slices.Concat([]string{like}, first))
		}
	}
	return nil
}

// besideEachOther takes one subnet of each zone. Where the service stands in one already, the others are the ones that
// come as late in their own zone, by address: the second subnet of one zone goes with the second of the next.
func (s search) besideEachOther(d *sketch, subnets, stands []string) []string {
	out := s.onePerZone(d, subnets)
	i := slices.IndexFunc(stands, func(id string) bool { return slices.Contains(subnets, id) })
	if i < 0 {
		return out
	}
	byAddress := slices.Clone(subnets)
	slices.SortStableFunc(byAddress, func(a, b string) int {
		p, _ := d.rangeOf(a)
		q, _ := d.rangeOf(b)
		return p.Addr().Compare(q.Addr())
	})
	inZone := func(zone string) []string {
		return slices.DeleteFunc(slices.Clone(byAddress), func(id string) bool { return d.node(id).AvailabilityZone != zone })
	}
	zone := func(id string) string { return d.node(id).AvailabilityZone }
	at := slices.Index(inZone(zone(stands[i])), stands[i])
	for n, id := range out {
		if there := inZone(zone(id)); !slices.Contains(stands, id) && at < len(there) {
			out[n] = there[at]
		}
	}
	return out
}

// localOnly reports whether a subnet has a route table that leads nowhere outside its network.
func (s search) localOnly(ir *IR, subnet string) bool {
	table, unknown := subnetRouteTable(ir, subnet)
	return unknown == "" && !slices.ContainsFunc(tableRoutes(ir, table), func(r tableRoute) bool { return !r.gone })
}

func (s search) zoneCount(d *sketch, subnets []string) int { return len(s.onePerZone(d, subnets)) }

func (s search) onePerZone(d *sketch, subnets []string) (out []string) {
	seen := map[string]bool{}
	for _, id := range subnets {
		if zone := d.node(id).AvailabilityZone; !seen[zone] {
			seen[zone] = true
			out = append(out, id)
		}
	}
	return out
}

// twin draws a subnet like another one in the next zone, with the same routes and network ACL, and returns its id.
func (s search) twin(d *sketch, like string) string {
	network := d.networkOf(like)
	if network == "" {
		return ""
	}
	used := map[string]bool{}
	for _, id := range s.subnetsIn(d, network) {
		if s.sameNeighbours(d, id, like) {
			used[d.node(id).AvailabilityZone] = true
		}
	}
	region, _ := s.Facts.region(s.regionOf(d, network))
	i := slices.IndexFunc(region.Zones, func(z string) bool { return !used[z] })
	if i < 0 {
		return ""
	}
	return s.twinIn(d, like, region.Zones[i])
}

// twinIn is twin in a zone that is chosen already. It returns "" when the network has no room for another subnet.
func (s search) twinIn(d *sketch, like, zone string) string {
	network := d.networkOf(like)
	home := s.regionOf(d, network)
	next := NextSubnetRange(d.facts, d.CanvasDocument, s.workload, network, home)
	if next.CIDR == "" {
		return ""
	}
	id := d.add("subnet-"+strings.TrimPrefix(zone, home), twinName(d.name(like), d.node(like).AvailabilityZone, zone), PartSubnet, func(n *CanvasNode) {
		n.CIDRBlock, n.AvailabilityZone = next.CIDR, zone
	})
	d.join(EdgeTypeContainedIn, "vpc", id, network)
	for _, table := range d.joined(like, EdgeTypeDependsOn, PartRouteTable) {
		d.join(EdgeTypeDependsOn, "route_table", id, table)
	}
	for _, acl := range d.joined(like, EdgeTypeDependsOn, PartNetworkACL) {
		d.join(EdgeTypeDependsOn, "network_acl", id, acl)
	}
	return id
}

// sameNeighbours reports whether two subnets have the same route tables.
func (s search) sameNeighbours(d *sketch, a, b string) bool {
	return slices.Equal(d.joined(a, EdgeTypeDependsOn, PartRouteTable), d.joined(b, EdgeTypeDependsOn, PartRouteTable))
}

// twinName is the name of a subnet with the letter of another zone: "Public A" becomes "Public B".
func twinName(name, zone, next string) string {
	letter := func(z string) string {
		if z == "" {
			return ""
		}
		return strings.ToUpper(z[len(z)-1:])
	}
	if base, ok := strings.CutSuffix(name, " "+letter(zone)); ok && zone != "" {
		return base + " " + letter(next)
	}
	if base, ok := strings.CutSuffix(name, " "+zone); ok && zone != "" {
		return base + " " + next
	}
	return name + " " + letter(next)
}

// standing looks for services that need a subnet and are in none.
func (s search) standing(d *sketch) []found {
	var without []string
	var rule ConnectionEvidence
	for _, n := range d.Nodes {
		place, ok := s.Facts.place(n)
		if ok && place.Needed && !slices.ContainsFunc(d.Edges, func(e CanvasEdge) bool {
			return e.From == n.ID && e.Type == EdgeTypeContainedIn && d.node(e.To) != nil && d.part(e.To) != PartNetwork
		}) {
			if len(without) == 0 {
				rule = place.NeededRule
			}
			without = append(without, n.ID)
		}
	}
	if len(without) == 0 {
		return nil
	}
	networks := slices.DeleteFunc(d.all(PartNetwork), func(id string) bool { return len(d.inside(id, PartSubnet)) == 0 })
	level := ProblemMustFix
	if len(networks) == 0 {
		level = ProblemAdvice // nobody has drawn a network yet, so there is nothing to be missing from
	}
	p := s.problem(level, "not_in_subnet", "", "", without...)
	p.Source = &rule
	p.Arrows = s.arrowsOf(d, without)
	p.Title, p.Why = d.name(without[0])+" stands in no subnet", "Until it does, nobody can tell which way its traffic goes and which rules it meets."
	what, them := d.name(without[0]), "it"
	if len(without) > 1 {
		p.Title, what, them = fmt.Sprintf("%d services stand in no subnet", len(without)), fmt.Sprintf("all %d", len(without)), "them"
		p.Why = "Until they do, nobody can tell which way their traffic goes and which rules it meets."
		for _, id := range without {
			p.Parts = append(p.Parts, ProblemPart{ID: id, Says: "It stands in no subnet"})
		}
	}
	for _, network := range networks {
		p.repairs = append(p.repairs, repair{label: "Put " + what + " in " + d.name(network), says: s.whereNow(without...), apply: func(d *sketch) {
			for _, id := range without {
				s.settle(d, id, network)
			}
		}})
	}
	if len(networks) == 0 {
		p.repairs = []repair{{label: "Draw a network around " + them, says: says("Draws a VPC with public and private subnets in two zones and the way to the internet, and puts " + what + " where it belongs, with the rules its arrows need."),
			apply: func(d *sketch) { s.drawNetworkAround(d, without) }}}
	}
	return []found{p}
}

// sameIn counts the other services of a kind that stand in the zone of a subnet. The next one goes where there are the
// fewest, so that a lost zone does not take all of them.
func (s search) sameIn(d *sketch, id, subnet string) (count int) {
	for _, n := range d.Nodes {
		if n.ID != id && n.ServiceID == d.node(id).ServiceID && slices.ContainsFunc(d.joined(n.ID, EdgeTypeContainedIn, PartSubnet), func(sub string) bool {
			return d.node(sub).AvailabilityZone == d.node(subnet).AvailabilityZone
		}) {
			count++
		}
	}
	return count
}

// putIn puts a service into the subnets of a network where it belongs. on are the subnets it is in now: they are the ones
// it gets, where they will do.
func (s search) putIn(d *sketch, id, network string, on []string) {
	place, ok := s.Facts.place(*d.node(id))
	if !ok {
		return
	}
	subnets := s.subnetsFor(d, s.Read(d.CanvasDocument), place, network, "", on)
	switch {
	case place.Everywhere || len(subnets) == 0:
	case len(on) > 0:
		subnets = subnets[:1]
	default:
		subnets = []string{slices.MinFunc(subnets, func(a, b string) int { return cmp.Compare(s.sameIn(d, id, a), s.sameIn(d, id, b)) })}
	}
	for _, old := range on {
		if len(subnets) > 0 && !slices.Contains(subnets, old) {
			d.unjoin(EdgeTypeContainedIn, id, old)
		}
	}
	for _, sub := range subnets {
		d.join(EdgeTypeContainedIn, "subnets", id, sub)
	}
}

// settle puts a service where it belongs in a network, and draws a subnet more where it needs a zone more.
func (s search) settle(d *sketch, id, network string) {
	s.putIn(d, id, network, nil)
	if place, _ := s.Facts.place(*d.node(id)); place.Zones > s.zoneCount(d, d.joined(id, EdgeTypeContainedIn, PartSubnet)) {
		s.spreadOut(d, id, place)
	}
}

// drawNetworkAround draws a network to begin with and puts these services in it, with the rules their arrows need.
func (s search) drawNetworkAround(d *sketch, ids []string) {
	region := ""
	if regions := s.regions(); len(regions) > 0 {
		region = regions[0]
	}
	starter := StarterNetwork{Region: region, Zones: 2}
	if len(s.workload.NetworkRanges) > 0 {
		starter.Range, _ = projectRange(s.workload, region)
	}
	for _, id := range ids {
		place, _ := s.Facts.place(*d.node(id))
		starter.DatabaseSubnets = starter.DatabaseSubnets || place.Tier == TierData
	}
	network, err := starter.Canvas(s.Facts)
	if err != nil || slices.ContainsFunc(network.Nodes, func(n CanvasNode) bool { return d.node(n.ID) != nil }) {
		return
	}
	d.Nodes, d.Edges = append(d.Nodes, network.Nodes...), append(d.Edges, network.Edges...)
	for _, id := range ids {
		s.settle(d, id, starterNetworkID)
		s.joinGroup(d, id)
	}
	for _, p := range s.traffic(d) {
		if p.Level == ProblemMustFix && len(p.repairs) > 0 {
			p.repairs[0].apply(d)
		}
	}
}
