package core

import (
	"fmt"
	"slices"
	"strings"
)

// regions are the regions the project runs in.
func (s search) regions() []string {
	return slices.DeleteFunc(slices.Clone(s.workload.Regions), func(r string) bool { return strings.TrimSpace(r) == "" })
}

// inRegion reports whether a zone belongs to a region: its code is that of the region and a letter, or a longer one that
// starts with it, as the zones closer to a city have.
func inRegion(zone, region string) bool {
	rest, ok := strings.CutPrefix(zone, region)
	return ok && region != "" && ((len(rest) == 1 && rest[0] >= 'a' && rest[0] <= 'z') || (strings.HasPrefix(rest, "-") && len(rest) > 1))
}

// zoneRegion is the region of a zone, or "" when it cannot be read.
func (s search) zoneRegion(zone string) string {
	for _, r := range s.regions() {
		if inRegion(zone, r) {
			return r
		}
	}
	for _, r := range s.Facts.Regions {
		if inRegion(zone, r.ID) {
			return r.ID
		}
	}
	r, _ := RegionOfAZ(zone)
	return r
}

// zones looks at the zone of each subnet.
func (s search) zones(d *sketch) (out []found) {
	regions := s.regions()
	if len(regions) == 0 {
		return nil
	}
	for _, network := range append(d.all(PartNetwork), "") {
		var wrong, without, unlisted []string
		home := regions[0]
		for _, id := range s.subnetsIn(d, network) {
			zone := d.node(id).AvailabilityZone
			at := s.zoneRegion(zone)
			switch {
			case strings.TrimSpace(zone) == "":
				without = append(without, id)
			case !slices.Contains(regions, at):
				wrong = append(wrong, id)
			default:
				if home == regions[0] {
					home = at
				}
				// A longer code is that of a zone close to a city, and nobody has a list of those here.
				if r, known := s.Facts.region(at); known && len(zone) == len(at)+1 && !slices.Contains(r.Zones, zone) {
					unlisted = append(unlisted, id)
				}
			}
		}
		if len(wrong) > 0 {
			out = append(out, s.zoneElsewhere(d, network, wrong, home))
		}
		if len(unlisted) > 0 {
			out = append(out, s.zoneUnlisted(d, network, unlisted))
		}
		if _, known := s.Facts.region(home); len(without) > 0 && known {
			p := s.problem(ProblemAdvice, "missing_zone", network, "subnet_zone", without...)
			label := "Choose a zone for " + d.name(without[0])
			p.Title, p.Why = d.name(without[0])+" has no zone yet", "Until it has one, nobody can tell what is lost with a zone."
			if len(without) > 1 {
				p.Title, label = fmt.Sprintf("%d subnets have no zone yet", len(without)), fmt.Sprintf("Choose a zone for all %d", len(without))
			}
			p.repairs = []repair{{label: label, says: s.whatChanged, apply: func(d *sketch) {
				for _, id := range without {
					d.node(id).AvailabilityZone = d.facts.nextZone(d.CanvasDocument, s.workload, containedIn(d.CanvasDocument, network), home)
				}
			}}}
			out = append(out, p)
		}
	}
	return out
}

// zoneUnlisted is the problem of subnets in zones of the right region that are not among those known to be there. The
// provider can give an account other letters, so it is not certainly wrong.
func (s search) zoneUnlisted(d *sketch, network string, ids []string) found {
	first := d.node(ids[0]).AvailabilityZone
	region, _ := s.Facts.region(s.zoneRegion(first))
	p := s.problem(ProblemAdvice, "zone_unlisted", network, "", ids...)
	p.Title = fmt.Sprintf("%s is in %s, which is not among the zones Preflight knows", d.name(ids[0]), first)
	if len(ids) > 1 {
		p.Title = fmt.Sprintf("%d subnets are in zones that are not among those Preflight knows", len(ids))
		for _, id := range ids {
			p.Parts = append(p.Parts, ProblemPart{ID: id, Says: d.node(id).AvailabilityZone + " is not among the zones Preflight knows"})
		}
	}
	p.Why = fmt.Sprintf("In %s it knows %s. If your %s account shows another one, leave it.", region.Name, joinWith(region.Zones, "and"), s.Facts.Provider)
	p.repairs = []repair{s.moveZones(d, ids, region.ID)}
	return p
}

// zoneElsewhere is the problem of subnets in zones of a region the project is not in, or in none.
func (s search) zoneElsewhere(d *sketch, network string, wrong []string, home string) found {
	p := s.problem(ProblemMustFix, "zone_region", network, "zone_region", wrong...)
	p.Arrows = s.arrowsOf(d, wrong)
	in := "The project is in " + joinWith(s.regions(), "and") + "."
	first := d.node(wrong[0])
	p.Title = fmt.Sprintf("%s is in %s, and the project is in %s", d.name(first.ID), first.AvailabilityZone, joinWith(s.regions(), "and"))
	p.Why = "A zone belongs to one region, and everything in a network is in the region of that network."
	if s.zoneRegion(first.AvailabilityZone) == "" {
		p.Title = fmt.Sprintf("%s: %q is no Availability Zone", d.name(first.ID), first.AvailabilityZone)
		p.Why = fmt.Sprintf("A zone has the code of its region and a letter, such as %sa.", home)
	}
	if len(wrong) > 1 {
		p.Title = fmt.Sprintf("%d subnets are in no zone of the project's region", len(wrong))
		p.Why = in + " " + p.Why
		for _, id := range wrong {
			says := fmt.Sprintf("%s is in %s", d.node(id).AvailabilityZone, s.zoneRegion(d.node(id).AvailabilityZone))
			if s.zoneRegion(d.node(id).AvailabilityZone) == "" {
				says = fmt.Sprintf("%q is no zone of %s", d.node(id).AvailabilityZone, home)
			}
			p.Parts = append(p.Parts, ProblemPart{ID: id, Says: says})
		}
	}
	p.repairs = []repair{s.moveZones(d, wrong, home)}
	return p
}

// moveZones puts subnets in zones of a region, by the letter of the zone they are in where there is one with it.
func (s search) moveZones(d *sketch, wrong []string, home string) repair {
	move := map[string]string{} // each old zone and its new one, so that two zones stay two
	taken := map[string]bool{}
	region, _ := s.Facts.region(home)
	for _, id := range wrong {
		old := d.node(id).AvailabilityZone
		if move[old] != "" || old == "" {
			continue
		}
		letter := strings.ToLower(strings.TrimSpace(old))
		want := home + letter[len(letter)-1:]
		used := func(zone string) bool { return taken[zone] || s.partnerIn(d, zone, old, wrong) }
		if len(region.Zones) > 0 && (!slices.Contains(region.Zones, want) || used(want)) {
			// The letter says nothing here, so it is the zone the next subnet of the network would get.
			emptiest := d.facts.nextZone(d.CanvasDocument, s.workload, containedIn(d.CanvasDocument, d.networkOf(id)), home)
			want = region.Zones[0]
			for _, z := range append([]string{emptiest}, region.Zones...) {
				if z != "" && !used(z) {
					want = z
					break
				}
			}
		}
		if inRegion(want, home) {
			move[old], taken[want] = want, true
		}
	}
	label := fmt.Sprintf("Move all %d to %s", len(wrong), home)
	if len(wrong) == 1 {
		label = fmt.Sprintf("Move %s to %s", d.name(wrong[0]), move[d.node(wrong[0]).AvailabilityZone])
	}
	return repair{label: label, says: s.whatChanged, apply: func(d *sketch) {
		for _, id := range wrong {
			if n := d.node(id); move[n.AvailabilityZone] != "" {
				n.AvailabilityZone = move[n.AvailabilityZone]
			}
		}
	}}
}

// partnerIn reports whether one of these subnets, in the zone old, shares its routes or a service with a subnet in zone.
// The two are there to be in two zones, so they stay in two.
func (s search) partnerIn(d *sketch, zone, old string, subnets []string) bool {
	share := func(a, b string) bool {
		if tables := d.joined(a, EdgeTypeDependsOn, PartRouteTable); len(tables) > 0 && s.sameNeighbours(d, a, b) {
			return true
		}
		return slices.ContainsFunc(d.Nodes, func(n CanvasNode) bool {
			in := d.joined(n.ID, EdgeTypeContainedIn, PartSubnet)
			return slices.Contains(in, a) && slices.Contains(in, b)
		})
	}
	return slices.ContainsFunc(subnets, func(id string) bool {
		return d.node(id).AvailabilityZone == old && slices.ContainsFunc(d.all(PartSubnet), func(other string) bool {
			return d.node(other).AvailabilityZone == zone && !slices.Contains(subnets, other) && share(id, other)
		})
	})
}
