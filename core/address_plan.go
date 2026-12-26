package core

import (
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"preflight/core/internal/analyse"
)

// usualProjectRange is the range networks are taken from when the project does not state one.
const usualProjectRange = "10.0.0.0/12"

// The sizes a new network and a new subnet get where there is room. A subnet of a small network is an eighth of it, so
// that public, private and database subnets in two zones fit with room to spare.
const (
	usualNetworkBits = 16
	usualSubnetBits  = 24
	partOfSmallBits  = 3
)

// NextRange is a free range, and for a subnet the zone, for a part that is about to be added.
type NextRange struct {
	// CIDR is empty when there is no room, or when nothing says where to look. Says then has the reason.
	CIDR string `json:"cidr"`
	// AvailabilityZone is empty for a network, and when no region is known.
	AvailabilityZone string `json:"availability_zone"`
	Says             string `json:"says"`
}

// drawnRanges are the ranges the parts of this kind state, where they can be read.
func (f NetworkFacts) drawnRanges(doc CanvasDocument, part NetworkPart, counts func(CanvasNode) bool) (out []netip.Prefix) {
	for _, n := range doc.Nodes {
		if f.Parts[n.ServiceID] == part && counts(n) {
			if p, ok := analyse.ParseRange(n.CIDRBlock); ok {
				out = append(out, p.Masked())
			}
		}
	}
	return out
}

// projectRange is the range the project takes its networks from in a region.
func projectRange(w Workload, region string) (cidr string, stated bool) {
	for _, r := range w.NetworkRanges {
		if r.Region == region {
			return r.CIDR, true
		}
	}
	if region == "" && len(w.NetworkRanges) == 1 {
		return w.NetworkRanges[0].CIDR, true
	}
	return usualProjectRange, false
}

// NextNetworkRange is a free range for a new network of the project.
func NextNetworkRange(f NetworkFacts, doc CanvasDocument, w Workload, region string) NextRange {
	if region == "" && len(w.Regions) > 0 {
		region = w.Regions[0]
	}
	project, _ := projectRange(w, region)
	within, ok := analyse.ParseRange(project)
	if !ok {
		return NextRange{Says: fmt.Sprintf("The range of the project, %q, is not a range of addresses such as %s.", project, usualProjectRange)}
	}
	within = within.Masked()
	if no := f.Refusal(within); no != "" {
		return NextRange{Says: no + ". Give the project another range."}
	}
	taken := append(f.drawnRanges(doc, PartNetwork, func(CanvasNode) bool { return true }), f.Refused...)
	for _, taken := range [][]netip.Prefix{append(slices.Clone(taken), f.Avoided...), taken} { // what is advised against only when nothing else is left
		for bits := max(usualNetworkBits, within.Bits()); bits <= f.NetworkSize.Smallest; bits++ {
			if free, ok := analyse.FirstFree(within, bits, taken); ok {
				return NextRange{CIDR: free.String(), Says: fmt.Sprintf("%s, room for %s addresses. It is the next free part of the project's range %s.", free, thousands(1<<(32-bits)), within)}
			}
		}
	}
	return NextRange{Says: fmt.Sprintf("The project's range %s has no room for another network. Give the project a larger one.", within)}
}

// NextSubnetRange is a free range and a zone for a new subnet of a network. No networkID means the only one there is.
func NextSubnetRange(f NetworkFacts, doc CanvasDocument, w Workload, networkID, region string) NextRange {
	isNetwork := func(n CanvasNode) bool { return f.Parts[n.ServiceID] == PartNetwork }
	i := slices.IndexFunc(doc.Nodes, func(n CanvasNode) bool { return isNetwork(n) && (n.ID == networkID || networkID == "") })
	if i < 0 || (networkID == "" && slices.ContainsFunc(doc.Nodes[i+1:], isNetwork)) {
		return NextRange{Says: "Put the subnet in a network to give it a range."}
	}
	network := doc.Nodes[i]
	inside := containedIn(doc, network.ID)
	next := NextRange{AvailabilityZone: f.nextZone(doc, w, inside, region)}
	within, ok := analyse.ParseRange(network.CIDRBlock)
	if !ok {
		next.Says = fmt.Sprintf("Give %s a range first.", network.Label)
		return next
	}
	within = within.Masked()
	taken := f.drawnRanges(doc, PartSubnet, func(n CanvasNode) bool { return inside[n.ID] })
	for bits := subnetBits(f, within); bits <= f.SubnetSize.Smallest; bits++ {
		if free, ok := analyse.FirstFree(within, bits, taken); ok {
			next.CIDR = free.String()
			next.Says = f.addresses(free) + "."
			if next.AvailabilityZone != "" {
				next.Says = fmt.Sprintf("%s, in %s.", f.addresses(free), next.AvailabilityZone)
			}
			return next
		}
	}
	next.Says = fmt.Sprintf("%s has no room for another subnet in %s.", network.Label, within)
	return next
}

// subnetBits is the size a new subnet of this network gets.
func subnetBits(f NetworkFacts, network netip.Prefix) int {
	return min(max(usualSubnetBits, network.Bits()+partOfSmallBits), f.SubnetSize.Smallest)
}

// addresses says how large a subnet is, the way the provider counts.
func (f NetworkFacts) addresses(p netip.Prefix) string {
	return fmt.Sprintf("%s, %s addresses for you and %d kept by %s", p, thousands(1<<(32-p.Bits())-f.KeptAddresses), f.KeptAddresses, f.Provider)
}

// RangeWords says how many addresses a part of the drawing has, the way the provider counts them.
type RangeWords struct {
	ID   string `json:"id"`
	Says string `json:"says"`
}

// CountAddresses counts the addresses of every network and subnet whose range the provider takes, sorted by id.
func (f NetworkFacts) CountAddresses(doc CanvasDocument) []RangeWords {
	out := []RangeWords{}
	d := sketchOf(doc, f)
	for _, n := range doc.Nodes {
		kind := f.Parts[n.ServiceID]
		r, ok := d.rangeOf(n.ID)
		limits := map[NetworkPart]RangeLimits{PartNetwork: f.NetworkSize, PartSubnet: f.SubnetSize}[kind]
		if !ok || f.sizeFault(n.CIDRBlock, r, ok, limits) != "" {
			continue
		}
		all := 1 << (32 - r.Bits())
		says := fmt.Sprintf("%s addresses for you, %d kept by %s", thousands(all-f.KeptAddresses), f.KeptAddresses, f.Provider)
		if kind == PartNetwork {
			used, subnets := 0, 0
			for _, id := range d.inside(n.ID, PartSubnet) {
				if r, ok := d.rangeOf(id); ok {
					used, subnets = used+1<<(32-r.Bits()), subnets+1
				}
			}
			says = thousands(all) + " addresses"
			if used > 0 && used <= all {
				says += fmt.Sprintf(", %s of them in %s", thousands(used), plural(subnets, "subnet", "subnets"))
			}
		}
		out = append(out, RangeWords{ID: n.ID, Says: says})
	}
	slices.SortFunc(out, func(a, b RangeWords) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// nextZone is the zone for one more subnet: the first two zones in turn, and after that those the network already uses.
func (f NetworkFacts) nextZone(doc CanvasDocument, w Workload, inside map[string]bool, region string) string {
	used := map[string]int{}
	for _, n := range doc.Nodes {
		if inside[n.ID] && f.Parts[n.ServiceID] == PartSubnet && n.AvailabilityZone != "" {
			used[n.AvailabilityZone]++
			if at, ok := RegionOfAZ(n.AvailabilityZone); ok && region == "" {
				region = at
			}
		}
	}
	if region == "" && len(w.Regions) > 0 {
		region = w.Regions[0]
	}
	r, ok := f.region(region)
	if !ok {
		return ""
	}
	best := ""
	spread := len(used) >= 2
	for _, zone := range r.Zones {
		if (spread && used[zone] == 0) || (best != "" && used[zone] >= used[best]) {
			continue
		}
		best = zone
	}
	return best
}

// containedIn has the parts that lie directly in the one with this id.
func containedIn(doc CanvasDocument, id string) map[string]bool {
	inside := map[string]bool{}
	for _, e := range doc.Edges {
		if e.Type == EdgeTypeContainedIn && e.To == id {
			inside[e.From] = true
		}
	}
	return inside
}

// thousands writes a number the way people read it: 65,536.
func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
