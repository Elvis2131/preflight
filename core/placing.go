package core

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Placing: what a part that was just put on the drawing still needs, so that nobody has to type it. A network gets a free
// range, a subnet a free range and a zone, and a service the subnets it belongs in and the security group made for its
// kind. What a person said already is never changed.

// PlacedParts are the parts to look at and where they were put.
type PlacedParts struct {
	IDs []string
	// Network is the one a service was let go on, beside its subnets. Empty means none.
	Network string
	// Anywhere: nobody pointed at a place, so a service goes into the network it belongs in, when there is only one.
	Anywhere bool
}

// Place works out what the parts need. says is one line about it, and empty when nothing changes.
func (f ProblemFinder) Place(doc CanvasDocument, w Workload, parts PlacedParts) (says string, change CanvasChange) {
	s := search{ProblemFinder: f, workload: w}
	before := sketchOf(inOrder(doc), f.Facts)
	d := before.copy()
	var lines []string
	for _, kind := range []NetworkPart{PartNetwork, PartSubnet, ""} { // a subnet needs the range of its network, and "" is a service
		for _, id := range parts.IDs {
			if d.part(id) != kind {
				continue
			}
			if line := s.placeOne(d, id, kind, parts); line != "" {
				lines = append(lines, line)
			}
		}
	}
	return strings.Join(lines, " "), changeTo(before.CanvasDocument, d.CanvasDocument)
}

func (s search) placeOne(d *sketch, id string, kind NetworkPart, parts PlacedParts) string {
	switch kind {
	case PartNetwork:
		return s.placeNetwork(d, id)
	case PartSubnet:
		return s.placeSubnet(d, id)
	}
	return s.placeService(d, id, parts)
}

func (s search) placeNetwork(d *sketch, id string) string {
	n := d.node(id)
	if n.CIDRBlock != "" {
		return ""
	}
	next := NextNetworkRange(d.facts, d.CanvasDocument, s.workload, s.regionOf(d, id))
	if n.CIDRBlock = next.CIDR; next.CIDR == "" {
		return next.Says
	}
	return fmt.Sprintf("%s gets %s.", d.name(id), next.CIDR)
}

func (s search) placeSubnet(d *sketch, id string) string {
	n, network := d.node(id), d.networkOf(id)
	if network == "" || (n.CIDRBlock != "" && n.AvailabilityZone != "") {
		return ""
	}
	next := NextSubnetRange(d.facts, d.CanvasDocument, s.workload, network, s.regionOf(d, network))
	hadRange, hadZone := n.CIDRBlock != "", n.AvailabilityZone != ""
	n.CIDRBlock, n.AvailabilityZone = cmp.Or(n.CIDRBlock, next.CIDR), cmp.Or(n.AvailabilityZone, next.AvailabilityZone)
	switch {
	case n.CIDRBlock == "":
		return next.Says
	case hadRange && !hadZone && n.AvailabilityZone != "":
		return fmt.Sprintf("%s is in %s.", d.name(id), n.AvailabilityZone)
	case hadRange:
		return ""
	case hadZone || n.AvailabilityZone == "":
		return fmt.Sprintf("%s gets %s.", d.name(id), n.CIDRBlock)
	}
	return fmt.Sprintf("%s gets %s in %s.", d.name(id), n.CIDRBlock, n.AvailabilityZone)
}

func (s search) placeService(d *sketch, id string, parts PlacedParts) string {
	place, ok := s.Facts.place(*d.node(id))
	if !ok {
		return ""
	}
	on := d.joined(id, EdgeTypeContainedIn, PartSubnet)
	network := cmp.Or(d.networkOf(id), parts.Network)
	if all := d.all(PartNetwork); network == "" && parts.Anywhere && len(all) == 1 {
		network = all[0]
	}
	if d.part(network) != PartNetwork {
		return ""
	}
	if len(on) == 0 || place.Everywhere {
		s.putIn(d, id, network, on)
	}
	in := d.joined(id, EdgeTypeContainedIn, PartSubnet)
	slices.SortFunc(in, func(a, b string) int { return cmp.Compare(d.name(a), d.name(b)) })
	name, moved := d.name(id), !slices.Equal(slices.Sorted(slices.Values(on)), slices.Sorted(slices.Values(in)))
	grouped := len(in) > 0 && s.joinGroup(d, id)
	var says []string
	if len(in) > 0 && (moved || grouped) {
		says = append(says, "is in "+joinWith(d.names(in), "and"))
	}
	if grouped {
		says = append(says, "uses "+quote(d.name(d.joined(id, EdgeTypeDependsOn, PartSecurityGroup)[0])))
	}
	if len(says) == 0 {
		return ""
	}
	return name + " " + strings.Join(says, " and ") + "."
}

// AddZone draws the subnets of a network once more in the next zone of its region. says has the reason when it cannot.
func (f ProblemFinder) AddZone(doc CanvasDocument, w Workload, network string) (says string, change CanvasChange) {
	s := search{ProblemFinder: f, workload: w}
	before := sketchOf(inOrder(doc), f.Facts)
	d := before.copy()
	says = s.addZone(d, network)
	return says, changeTo(before.CanvasDocument, d.CanvasDocument)
}

func (s search) addZone(d *sketch, network string) string {
	home := s.regionOf(d, network)
	region, known := s.Facts.region(home)
	inZone := map[string][]string{}
	for _, id := range s.subnetsIn(d, network) {
		zone := d.node(id).AvailabilityZone
		inZone[zone] = append(inZone[zone], id)
	}
	i := slices.IndexFunc(region.Zones, func(z string) bool { return len(inZone[z]) == 0 })
	switch {
	case !known:
		return "Choose the region of the project first."
	case i < 0:
		return home + " has no other zone to choose from."
	}
	zone, like := region.Zones[i], ""
	for _, z := range sortedKeys(inZone) { // the zone that has the most is the one to repeat
		if like == "" || len(inZone[z]) > len(inZone[like]) {
			like = z
		}
	}
	if len(inZone[like]) == 0 {
		return d.name(network) + " has no subnets yet. Add one first."
	}

	at := d.copy()
	twins, gateways, tables := map[string]string{}, map[string]string{}, map[string]string{}
	var names []string
	for _, old := range inZone[like] {
		twin := s.twinIn(at, old, zone)
		if twin == "" {
			return d.name(network) + " has no room for another subnet."
		}
		twins[old], names = twin, append(names, at.name(twin))
		for _, gateway := range d.all(PartAddressGateway) {
			if slices.Equal(d.joined(gateway, EdgeTypeContainedIn, PartSubnet), []string{old}) {
				gateways[gateway] = at.add(gateway+"-"+zone[len(zone)-1:], twinName(d.name(gateway), like, zone), PartAddressGateway, nil)
				at.join(EdgeTypeContainedIn, "subnets", gateways[gateway], twin)
			}
		}
	}
	for _, old := range inZone[like] {
		for _, table := range d.joined(old, EdgeTypeDependsOn, PartRouteTable) {
			routes := slices.Clone(d.node(table).Routes)
			own := false // a table that leads to the gateway of one zone is for that zone
			for i, r := range routes {
				if gateway := gateways[r.Target]; gateway != "" {
					routes[i].Target, own = gateway, true
				}
			}
			if !own {
				continue
			}
			if tables[table] == "" {
				tables[table] = at.add(table+"-"+zone[len(zone)-1:], twinName(d.name(table), like, zone), PartRouteTable, func(n *CanvasNode) { n.Routes = routes })
			}
			at.unjoin(EdgeTypeDependsOn, twins[old], table)
			at.join(EdgeTypeDependsOn, "route_table", twins[old], tables[table])
		}
	}
	*d = *at
	return fmt.Sprintf("%s in %s, like %s, with the same routes.", isNew(names), zone, cmp.Or(like, "the ones there"))
}

func isNew(names []string) string {
	if len(names) == 1 {
		return names[0] + " is new"
	}
	return joinWith(names, "and") + " are new"
}
