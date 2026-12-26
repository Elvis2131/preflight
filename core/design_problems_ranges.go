package core

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"preflight/core/internal/analyse"
)

// ranges looks at the address ranges of each network and its subnets.
func (s search) ranges(d *sketch) (out []found) {
	networks := d.all(PartNetwork)
	for _, id := range networks {
		out = append(out, s.networkRange(d, id)...)
	}
	for _, id := range append(networks, "") {
		out = append(out, s.subnetRanges(d, id)...)
	}
	return append(out, s.boundaries(d, out)...)
}

// networkRange looks at the range a network states.
func (s search) networkRange(d *sketch, id string) []found {
	stated := strings.TrimSpace(d.node(id).CIDRBlock)
	give := repair{label: "Give " + d.name(id) + " a range", says: s.whatChanged,
		apply: func(d *sketch) { s.giveNetworkRange(d, id) }}
	if stated == "" {
		p := s.problem(ProblemAdvice, "missing_range", id, "network_size", id)
		p.Title, p.Why = d.name(id)+" has no address range yet", s.Facts.Provider+" makes no network without one."
		p.repairs = []repair{give}
		return []found{p}
	}
	r, readable := analyse.ParseRange(stated)
	fault, rule := s.Facts.sizeFault(stated, r, readable, s.Facts.NetworkSize), "network_size"
	why := fmt.Sprintf("%s takes a range from %s for a network.", s.Facts.Provider, s.Facts.NetworkSize)
	if fault == "" {
		fault, rule = s.Facts.Refusal(r), "network_refused"
		why = "It keeps these ranges back: " + joinWith(texts(s.Facts.Refused), "and") + "."
	}
	if fault == "" {
		return nil
	}
	p := s.problem(ProblemMustFix, "network_range", id, rule, id)
	p.Title, p.Why = d.name(id)+": "+fault, why
	p.Arrows = s.arrowsOf(d, []string{id})
	p.repairs = []repair{give}
	return []found{p}
}

// String says which sizes are taken, the largest first.
func (l RangeLimits) String() string {
	return fmt.Sprintf("/%d (%s addresses) to /%d (%s)", l.Largest, thousands(1<<(32-l.Largest)), l.Smallest, thousands(1<<(32-l.Smallest)))
}

// Refusal says which range that no network can have r lies in, or "".
func (f NetworkFacts) Refusal(r netip.Prefix) string {
	for _, no := range f.Refused {
		if no.Overlaps(r) && analyse.Within(r, no) {
			return fmt.Sprintf("%s takes no network in %s", f.Provider, no)
		}
	}
	return ""
}

func texts(ranges []netip.Prefix) (out []string) {
	for _, r := range ranges {
		out = append(out, r.String())
	}
	return out
}

// sizeFault is what is wrong with a stated range by itself, or "".
func (f NetworkFacts) sizeFault(stated string, r netip.Prefix, readable bool, limits RangeLimits) string {
	six, _ := netip.ParsePrefix(strings.TrimSpace(stated))
	switch {
	case six.Addr().Is6():
		return fmt.Sprintf("%s is an IPv6 range, and an IPv4 one belongs here", stated)
	case !readable:
		return fmt.Sprintf("%q is not a range of addresses", stated)
	case r.Bits() < limits.Largest:
		return fmt.Sprintf("%s is too large", stated)
	case r.Bits() > limits.Smallest:
		return fmt.Sprintf("%s is too small", stated)
	}
	return ""
}

// giveNetworkRange gives a network the next free range of the project, or one that holds the subnets it has when that
// does not. Its subnets that do not fit get a new range in it.
func (s search) giveNetworkRange(d *sketch, id string) {
	n, subnets := d.node(id), d.inside(id, PartSubnet)
	stated := n.CIDRBlock
	n.CIDRBlock = "" // so that its own range does not count as taken
	next := NextNetworkRange(d.facts, d.CanvasDocument, s.workload, s.regionOf(d, id))
	within, _ := analyse.ParseRange(next.CIDR)
	holdsAll := !slices.ContainsFunc(subnets, func(sub string) bool { r, ok := d.rangeOf(sub); return ok && !analyse.Within(r, within) })
	if around, ok := s.around(d, subnets, netip.Prefix{}); ok && !holdsAll {
		n.CIDRBlock = around.String()
	} else {
		n.CIDRBlock = cmp.Or(next.CIDR, stated)
	}
	if _, ok := d.rangeOf(id); ok {
		s.giveSubnetRanges(d, id)
	}
}

// around is the smallest range a network can have that holds all of these subnets, and with. ok is false when they
// cannot all be read, overlap, or would need more than the largest or a range no network can have.
func (s search) around(d *sketch, subnets []string, with netip.Prefix) (netip.Prefix, bool) {
	all := []netip.Prefix{}
	if with.IsValid() {
		all = append(all, with)
	}
	for i, id := range subnets {
		r, ok := d.rangeOf(id)
		if !ok || r.Bits() < s.Facts.SubnetSize.Largest || r.Bits() > s.Facts.SubnetSize.Smallest {
			return netip.Prefix{}, false
		}
		for _, other := range subnets[:i] {
			if o, _ := d.rangeOf(other); o.Overlaps(r) {
				return netip.Prefix{}, false
			}
		}
		all = append(all, r)
	}
	if len(subnets) == 0 {
		return netip.Prefix{}, false
	}
	for bits := s.Facts.NetworkSize.Smallest; bits >= s.Facts.NetworkSize.Largest; bits-- {
		holds := netip.PrefixFrom(all[0].Addr(), bits).Masked()
		if !slices.ContainsFunc(all, func(p netip.Prefix) bool { return !analyse.Within(p, holds) }) {
			return holds, s.Facts.Refusal(holds) == ""
		}
	}
	return netip.Prefix{}, false
}

// rangeFault is what is wrong with the range of one subnet, and the page about it. with is the subnet it overlaps.
type rangeFault struct{ subnet, says, rule, with string }

// overlapWords say that a subnet has addresses of another one.
func overlapWords(d *sketch, id, with string) string {
	own, _ := d.rangeOf(id)
	other, _ := d.rangeOf(with)
	stated := strings.TrimSpace(d.node(id).CIDRBlock)
	if own == other {
		return fmt.Sprintf("%s is already the range of %s", stated, d.name(with))
	}
	return fmt.Sprintf("%s overlaps %s, which has %s", stated, d.name(with), other)
}

// subnetFaults are the subnets of a network whose range the provider would refuse, in the order they were drawn. Of
// subnets that overlap, the smaller one keeps its range, or else the one drawn first. network is "" for subnets in none.
func (s search) subnetFaults(d *sketch, network string) (faults []rangeFault) {
	subnets := s.subnetsIn(d, network)
	within, inNetwork := d.rangeOf(network)
	fault := func(id, rule, format string, args ...any) {
		faults = append(faults, rangeFault{subnet: id, rule: rule, says: fmt.Sprintf(format, args...)})
	}
	bySize := slices.Clone(subnets)
	slices.SortStableFunc(bySize, func(a, b string) int {
		x, _ := d.rangeOf(a)
		y, _ := d.rangeOf(b)
		return y.Bits() - x.Bits()
	})
	kept := []string{}
	for _, id := range bySize {
		stated := strings.TrimSpace(d.node(id).CIDRBlock)
		if stated == "" {
			continue
		}
		r, readable := d.rangeOf(id)
		if wrong := s.Facts.sizeFault(stated, r, readable, s.Facts.SubnetSize); wrong != "" {
			fault(id, "subnet_size", "%s", wrong)
			continue
		}
		if inNetwork && r.Bits() < within.Bits() {
			fault(id, "subnet_outside", "%s is larger than the range of %s, %s", stated, d.name(network), within)
			continue
		}
		if inNetwork && !analyse.Within(r, within) {
			fault(id, "subnet_outside", "%s is outside the range of %s, %s", stated, d.name(network), within)
			continue
		}
		if i := slices.IndexFunc(kept, func(k string) bool { other, _ := d.rangeOf(k); return other.Overlaps(r) }); i >= 0 && network != "" {
			fault(id, "subnet_overlap", "%s", overlapWords(d, id, kept[i]))
			faults[len(faults)-1].with = kept[i]
			continue
		}
		kept = append(kept, id)
	}
	slices.SortStableFunc(faults, func(a, b rangeFault) int { return slices.Index(subnets, a.subnet) - slices.Index(subnets, b.subnet) })
	return faults
}

// subnetsIn are the subnets of a network, or those in none or in several when network is "".
func (s search) subnetsIn(d *sketch, network string) (ids []string) {
	for _, id := range d.all(PartSubnet) {
		if d.networkOf(id) == network {
			ids = append(ids, id)
		}
	}
	return ids
}

// subnetRanges looks at the ranges of the subnets of one network.
func (s search) subnetRanges(d *sketch, network string) (out []found) {
	if empty := slices.DeleteFunc(s.subnetsIn(d, network), func(id string) bool { return strings.TrimSpace(d.node(id).CIDRBlock) != "" }); len(empty) > 0 && network != "" {
		p := s.problem(ProblemAdvice, "missing_range", network+":subnets", "subnet_outside", empty...)
		p.Title, p.Why = joinWith(d.names(empty), "and")+" has no address range yet", "Every subnet needs a part of the range of "+d.name(network)+"."
		label := "Give " + d.name(empty[0]) + " a range"
		if len(empty) > 1 {
			p.Title, label = fmt.Sprintf("%d subnets have no address range yet", len(empty)), fmt.Sprintf("Give all %d a range", len(empty))
		}
		p.repairs = []repair{{label: label, says: s.whatChanged, apply: func(d *sketch) { s.giveRangesTo(d, network, empty) }}}
		out = append(out, p)
	}

	faults := s.subnetFaults(d, network)
	if len(faults) == 0 {
		return out
	}
	about := make([]string, len(faults))
	for i, f := range faults {
		about[i] = f.subnet
	}
	key := network
	if key == "" {
		key = "no-network"
	}
	p := s.problem(ProblemMustFix, "subnet_range", key, faults[0].rule, about...)
	p.Arrows = s.arrowsOf(d, about)
	p.Title = d.name(about[0]) + ": " + faults[0].says
	p.Why = fmt.Sprintf("%s takes a range from %s for a subnet.", s.Facts.Provider, s.Facts.SubnetSize)
	if within, ok := d.rangeOf(network); ok {
		p.Why = fmt.Sprintf("Each subnet needs a part of %s, the range of %s, that no other subnet has.", within, d.name(network))
		if slices.ContainsFunc(faults, func(f rangeFault) bool { return f.rule == "subnet_outside" }) {
			p.Why += " A second range of " + d.name(network) + " cannot be stated here yet."
		}
	}
	label := "Give " + d.name(about[0]) + " its own range"
	if len(faults) > 1 {
		p.Title = fmt.Sprintf("%d subnets have address ranges %s would refuse", len(faults), s.Facts.Provider)
		label = fmt.Sprintf("Give all %d subnets their own range", s.rangesMoved(d, network, len(faults)))
		for _, f := range faults {
			p.Parts = append(p.Parts, ProblemPart{ID: f.subnet, Says: f.says})
		}
	}
	p.repairs = []repair{{label: label, says: s.whatChanged, apply: func(d *sketch) { s.giveSubnetRanges(d, network) }}}
	// It is said at the other subnet too, and that one can be moved as well: it may be the one that was typed last.
	for _, f := range faults {
		if f.with == "" || slices.Contains(about, f.with) || slices.ContainsFunc(p.Parts, func(x ProblemPart) bool { return x.ID == f.with }) {
			continue
		}
		if len(faults) == 1 {
			p.Parts = []ProblemPart{{ID: f.subnet, Says: f.says}}
			p.repairs = append(p.repairs, repair{label: "Give " + d.name(f.with) + " its own range", says: s.whatChanged, apply: func(d *sketch) { s.giveRangesTo(d, network, []string{f.with}) }})
		}
		p.Parts = append(p.Parts, ProblemPart{ID: f.with, Says: overlapWords(d, f.with, f.subnet)})
	}
	if network == "" {
		p.repairs = s.intoNetwork(d, about, d.all(PartNetwork))
	}
	if old, ok := d.rangeOf(network); ok {
		if larger, ok := s.around(d, s.subnetsIn(d, network), old); ok && larger != old {
			widen := repair{label: "Make " + d.name(network) + " larger", says: s.whatChanged, apply: func(d *sketch) { d.node(network).CIDRBlock = larger.String() }}
			if len(faults) > 1 { // it leaves more as it is
				p.repairs = slices.Insert(p.repairs, 0, widen)
			} else {
				p.repairs = append(p.repairs, widen)
			}
		}
	}
	if network != "" {
		after := d.copy()
		if s.giveSubnetRanges(after, network); len(s.subnetFaults(after, network)) > 0 { // they don't fit in there
			larger := s.moveNetwork(d, network)
			larger.label = "Give " + d.name(network) + " a larger range"
			p.repairs = append(p.repairs, larger)
		}
	}
	return append(out, p)
}

// intoNetwork puts subnets in one network, where they get a range as well: one of these, or a new one when there is none.
func (s search) intoNetwork(d *sketch, ids, networks []string) (repairs []repair) {
	what := d.name(ids[0])
	if len(ids) > 1 {
		what = fmt.Sprintf("all %d", len(ids))
	}
	for _, network := range networks {
		repairs = append(repairs, repair{label: "Put " + what + " in " + d.name(network), says: s.whatChanged, apply: func(d *sketch) {
			for _, id := range ids {
				for _, other := range d.joined(id, EdgeTypeContainedIn, PartNetwork) {
					d.unjoin(EdgeTypeContainedIn, id, other)
				}
				d.join(EdgeTypeContainedIn, "vpc", id, network)
			}
			s.giveSubnetRanges(d, network)
			if empty := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return strings.TrimSpace(d.node(id).CIDRBlock) != "" }); len(empty) > 0 {
				s.giveRangesTo(d, network, empty)
			}
		}})
	}
	if len(repairs) == 0 {
		repairs = []repair{{label: "Draw a VPC around " + what, says: s.whatChanged, apply: func(d *sketch) { s.drawNetwork(d) }}}
	}
	return repairs
}

// rangesMoved counts the subnets that giveSubnetRanges changes. With little room they are more than the ones at fault.
func (s search) rangesMoved(d *sketch, network string, faults int) (moved int) {
	after := d.copy()
	s.giveSubnetRanges(after, network)
	for _, id := range s.subnetsIn(d, network) {
		if after.node(id).CIDRBlock != d.node(id).CIDRBlock {
			moved++
		}
	}
	return max(moved, faults)
}

// giveSubnetRanges gives every subnet of a network whose range would be refused a free one.
func (s search) giveSubnetRanges(d *sketch, network string) {
	faults := s.subnetFaults(d, network)
	if len(faults) == 0 || network == "" {
		return
	}
	if _, ok := d.rangeOf(network); !ok {
		s.giveNetworkRange(d, network) // it comes back here
		return
	}
	ids := make([]string, len(faults))
	for i, f := range faults {
		ids[i] = f.subnet
	}
	if !s.giveRangesTo(d, network, ids) {
		s.giveRangesTo(d, network, s.subnetsIn(d, network)) // there is only room when all of them move together
	}
}

// giveRangesTo gives these subnets free parts of their network, all of one size where they state no smaller one. With
// too little room nothing changes, and it returns false.
func (s search) giveRangesTo(d *sketch, network string, ids []string) bool {
	within, ok := d.rangeOf(network)
	if !ok {
		return false
	}
	taken := []netip.Prefix{}
	for _, id := range s.subnetsIn(d, network) {
		if r, ok := d.rangeOf(id); ok && !slices.Contains(ids, id) {
			taken = append(taken, r)
		}
	}
	for bits := subnetBits(d.facts, within); bits <= d.facts.SubnetSize.Smallest; bits++ {
		used, given := slices.Clone(taken), map[string]netip.Prefix{}
		for _, id := range ids {
			size := bits
			if own, ok := d.rangeOf(id); ok && own.Bits() <= d.facts.SubnetSize.Smallest {
				size = max(size, own.Bits())
			}
			if free, ok := analyse.FirstFree(within, size, used); ok {
				used, given[id] = append(used, free), free
			}
		}
		if len(given) == len(ids) {
			for id, r := range given {
				d.node(id).CIDRBlock = r.String()
			}
			return true
		}
	}
	return false
}

// boundaries says where a range starts in the middle of itself. The provider takes it and stores another one.
func (s search) boundaries(d *sketch, faults []found) (out []found) {
	refused := map[string]bool{}
	for _, f := range faults {
		if f.Level == ProblemMustFix {
			for _, id := range f.About {
				refused[id] = true
			}
		}
	}
	for _, n := range d.Nodes {
		kind := s.Facts.Parts[n.ServiceID]
		r, ok := analyse.ParseRange(n.CIDRBlock)
		if (kind != PartNetwork && kind != PartSubnet) || !ok || r == r.Masked() || refused[n.ID] {
			continue
		}
		rule := map[NetworkPart]string{PartNetwork: "network_boundary", PartSubnet: "subnet_boundary"}[kind]
		p := s.problem(ProblemAdvice, "range_start", n.ID, rule, n.ID)
		id, stored := n.ID, r.Masked().String()
		p.Title = fmt.Sprintf("%s: %s stores %s as %s", d.name(id), s.Facts.Provider, n.CIDRBlock, stored)
		p.Why = fmt.Sprintf("A /%d range starts at %s, so this is the same range written in another way.", r.Bits(), r.Masked().Addr())
		p.repairs = []repair{{label: "Write " + stored, says: s.whatChanged, apply: func(d *sketch) { d.node(id).CIDRBlock = stored }}}
		out = append(out, p)
	}
	return out
}

// overlaps looks at networks that are joined and share addresses, and at those outside the range of the project.
func (s search) overlaps(d *sketch) (out []found) {
	networks := d.all(PartNetwork)
	var ir *IR
	for i, b := range networks {
		rb, ok := d.rangeOf(b)
		if !ok {
			continue
		}
		for _, a := range networks[:i] {
			ra, ok := d.rangeOf(a)
			if !ok || !ra.Overlaps(rb) {
				continue
			}
			if ir == nil {
				ir = s.Read(d.CanvasDocument)
			}
			link := linkBetweenVPCs(ir, a, b)
			if link == "" {
				continue
			}
			rule := "networks_overlap"
			if d.part(link) == PartNetworkHub {
				rule = "networks_overlap_hub"
			}
			p := s.problem(ProblemMustFix, "networks_overlap", a+"+"+b, rule, b, a)
			p.Title = fmt.Sprintf("%s and %s are joined and have the same addresses", d.name(a), d.name(b))
			p.Why = fmt.Sprintf("%s has %s and %s has %s. Traffic for a shared address stays in its own network.", d.name(a), ra, d.name(b), rb)
			p.repairs = []repair{s.moveNetwork(d, b), s.moveNetwork(d, a)}
			out = append(out, p)
		}
	}
	for _, id := range networks {
		r, ok := d.rangeOf(id)
		cidr, stated := projectRange(s.workload, s.regionOf(d, id))
		project, readable := analyse.ParseRange(cidr)
		if !ok || !stated || !readable || analyse.Within(r, project.Masked()) {
			continue
		}
		p := s.problem(ProblemAdvice, "outside_project_range", id, "", id)
		p.Title = fmt.Sprintf("%s has %s, outside the range of the project", d.name(id), r)
		p.Why = fmt.Sprintf("The project takes its networks from %s, so that none overlaps another.", project.Masked())
		p.repairs = []repair{s.moveNetwork(d, id)}
		out = append(out, p)
	}
	return out
}

// moveNetwork gives a network the next free range of the project. Its subnets keep their place in it when the new range
// is as large as the old one, and get a free part of it otherwise.
func (s search) moveNetwork(d *sketch, id string) repair {
	return repair{label: "Give " + d.name(id) + " a range of its own", says: s.whatChanged, apply: func(d *sketch) {
		old, _ := d.rangeOf(id)
		subnets, n, region := s.subnetsIn(d, id), d.node(id), s.regionOf(d, id)
		stated := n.CIDRBlock
		n.CIDRBlock = "" // so that its own range does not count as taken
		next := NextNetworkRange(d.facts, d.CanvasDocument, s.workload, region)
		if next.CIDR == "" { // the project's range is full, and two networks with the same addresses are worse than one outside it
			next = NextNetworkRange(d.facts, d.CanvasDocument, Workload{}, region)
		}
		n.CIDRBlock = cmp.Or(next.CIDR, stated)
		moved, ok := analyse.ParseRange(next.CIDR)
		if !ok {
			return
		}
		for _, sub := range subnets {
			if r, ok := d.rangeOf(sub); ok && analyse.Within(r, old) {
				if at, ok := analyse.SamePlace(r, old, moved); ok {
					d.node(sub).CIDRBlock = at.String()
				}
			}
		}
		s.giveSubnetRanges(d, id)
	}}
}

// regionOf is the region a network is in: that of the zones of its subnets, or else the project's only one.
func (s search) regionOf(d *sketch, network string) string {
	for _, id := range d.inside(network, PartSubnet) {
		if r := s.zoneRegion(d.node(id).AvailabilityZone); r != "" {
			return r
		}
	}
	if regions := s.regions(); len(regions) > 0 {
		return regions[0]
	}
	return ""
}

// whatChanged names every range and zone a repair filled in, in the order the parts were drawn.
func (s search) whatChanged(before, after *sketch) string {
	var parts []string
	for _, n := range after.Nodes {
		old := before.node(n.ID)
		if old == nil {
			continue
		}
		var gets []string
		if old.CIDRBlock != n.CIDRBlock {
			gets = append(gets, n.CIDRBlock)
		}
		if old.AvailabilityZone != n.AvailabilityZone {
			gets = append(gets, n.AvailabilityZone)
		}
		if len(gets) > 0 {
			parts = append(parts, after.name(n.ID)+" gets "+strings.Join(gets, " in "))
		}
	}
	if len(parts) == 0 {
		return "Nothing else changes." // the label of the repair says all there is
	}
	return joinWith(parts, "and") + ". Nothing else changes."
}
