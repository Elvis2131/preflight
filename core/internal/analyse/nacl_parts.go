// This file takes some traffic apart the way a network ACL does: by packet. "As soon as a rule matches traffic, it's
// applied regardless of any higher-numbered rule that might contradict it" (docs.aws.amazon.com/vpc/latest/userguide/
// nacl-rules.html, fetched 2026-12-26). A subnet and a range of ports are many packets, so several rules can each decide a
// part of them. What counts is what the rules let through together, never one rule alone.
package analyse

import (
	"cmp"
	"net/netip"
	"slices"
	"strings"
)

// naclPart is a part of some traffic, ports and addresses, about which one rule decides.
type naclPart struct {
	from, to int
	cidr     netip.Prefix
	rule     NACLRule
	found    bool // a numbered rule is about it. Without one, the rule * the provider adds denies it
}

func (p naclPart) open() bool { return p.found && p.rule.Allow }

// size is how much of the traffic the part is, to compare it with others.
func (p naclPart) size() float64 {
	addresses := 1.0
	if p.cidr.IsValid() {
		for range p.cidr.Addr().BitLen() - p.cidr.Bits() {
			addresses *= 2
		}
	}
	return addresses * float64(p.to-p.from+1)
}

// naclParts are the parts of the traffic from or to cidr on the ports from-to, by port and then by address.
func naclParts(profile NACLProfile, direction, cidr, protocol string, from, to int) []naclPart {
	need, err := netip.ParsePrefix(cidr)
	if err != nil {
		return []naclPart{{from: from, to: to}}
	}
	type ranged struct {
		NACLRule
		cidr netip.Prefix
	}
	var rules []ranged
	cuts := []int{from}
	for _, r := range rulesInOrder(profile, direction) {
		p, err := netip.ParsePrefix(r.CIDR)
		if err != nil || !naclProtocolMatches(r, protocol) || !p.Overlaps(need) {
			continue
		}
		rules = append(rules, ranged{r, p.Masked()})
		for _, cut := range []int{r.FromPort, r.ToPort + 1} {
			if cut > from && cut <= to {
				cuts = append(cuts, cut)
			}
		}
	}
	slices.Sort(cuts)
	cuts = slices.Compact(cuts)
	var all, last []naclPart
	for i, low := range cuts {
		high := to
		if i+1 < len(cuts) {
			high = cuts[i+1] - 1
		}
		var here []naclPart
		left := []netip.Prefix{need.Masked()}
		for _, r := range rules {
			if len(left) == 0 {
				break
			}
			if !naclPortMatches(r.NACLRule, low) {
				continue
			}
			var after []netip.Prefix
			for _, l := range left {
				switch {
				case !r.cidr.Overlaps(l):
					after = append(after, l)
				case r.cidr.Bits() <= l.Bits():
					here = append(here, naclPart{low, high, l, r.NACLRule, true})
				default:
					here = append(here, naclPart{low, high, r.cidr, r.NACLRule, true})
					after = append(after, without(l, r.cidr)...)
				}
			}
			left = after
		}
		for _, l := range left {
			here = append(here, naclPart{from: low, to: high, cidr: l})
		}
		slices.SortFunc(here, func(a, b naclPart) int { return a.cidr.Addr().Compare(b.cidr.Addr()) })
		if slices.EqualFunc(last, here, func(a, b naclPart) bool { return a.cidr == b.cidr && a.rule == b.rule && a.found == b.found }) {
			for k := range last {
				last[k].to = high // the same rules decide here as on the ports before
			}
			continue
		}
		all, last = append(all, last...), here
	}
	return append(all, last...)
}

// without is what is left of a range without a smaller one inside it.
func without(whole, inner netip.Prefix) (left []netip.Prefix) {
	for bits := whole.Bits() + 1; bits <= inner.Bits(); bits++ {
		half := netip.PrefixFrom(inner.Addr(), bits).Masked()
		address := half.Addr().AsSlice()
		address[(bits-1)/8] ^= 1 << (7 - (bits-1)%8)
		other, _ := netip.AddrFromSlice(address)
		left = append(left, netip.PrefixFrom(other, bits))
	}
	return left
}

func partsWhere(parts []naclPart, keep func(naclPart) bool) (out []naclPart) {
	for _, p := range parts {
		if keep(p) {
			out = append(out, p)
		}
	}
	return out
}

func isClosed(p naclPart) bool { return !p.open() }

// systemPorts are the narrower ranges from which some callers pick the port an answer comes back on: "Many Linux kernels
// (including the Amazon Linux kernel) use ports 32768-61000", "Windows operating systems through Windows Server 2003 use
// ports 1025-5000", "Windows Server 2008 and later versions use ports 49152-65535" (VPC User Guide, "Custom network ACLs",
// docs.aws.amazon.com/vpc/latest/userguide/custom-network-acl.html, fetched 2026-12-25).
var systemPorts = [][2]int{{32768, 61000}, {49152, 65535}, {1025, 5000}}

// portsIn counts the ports of from-to that at least one of the parts is about.
func portsIn(parts []naclPart, from, to int) (n int) {
	next := from
	for _, p := range parts { // they are in the order of their ports
		if low, high := max(p.from, next), min(p.to, to); low <= high {
			n += high - low + 1
			next = high + 1
		}
	}
	return n
}

// closedForReplies are the parts of the replies that are stopped. Single ports somebody denies are not among them: "you can
// also add rules to the ACL to deny traffic on any malicious ports within that range" (custom-network-acl.html, fetched
// 2026-12-26). They may be one in a hundred of the ports any one kind of caller uses. A port no rule is about is one that
// was forgotten, and counts.
func closedForReplies(parts []naclPart, from, to int) []naclPart {
	onPurpose := func(p naclPart) bool { return p.found && !p.rule.Allow && !deniesEverything(p.rule) }
	some := partsWhere(parts, onPurpose)
	few := !slices.ContainsFunc(append([][2]int{{from, to}}, systemPorts...), func(s [2]int) bool {
		return 100*portsIn(some, s[0], s[1]) > s[1]-s[0]+1
	})
	return partsWhere(parts, func(p naclPart) bool { return isClosed(p) && !(few && onPurpose(p)) })
}

// toLetThrough are the parts a network ACL stops and has to let through. A rule that denies only some of the addresses is
// there for those addresses, and nobody drew that one of them is used, so it stays out of this as long as there are others.
func toLetThrough(closed, all []naclPart, need string) []naclPart {
	forSome := func(p naclPart) bool {
		covers, _ := cidrMatch(p.rule.CIDR, need)
		return p.found && !p.rule.Allow && !covers
	}
	if !slices.ContainsFunc(all, func(p naclPart) bool { return !forSome(p) }) {
		return closed
	}
	return partsWhere(closed, func(p naclPart) bool { return !forSome(p) })
}

// numbersOf names the rules that decide the parts, "100 and 110", in the order the provider reads them.
func numbersOf(parts []naclPart) string {
	var numbers []int
	for _, p := range parts {
		if p.found && !slices.Contains(numbers, p.rule.Number) {
			numbers = append(numbers, p.rule.Number)
		}
	}
	slices.SortFunc(numbers, func(a, b int) int {
		return cmp.Or(cmp.Compare(boolInt(a == NACLCatchAll), boolInt(b == NACLCatchAll)), cmp.Compare(a, b))
	})
	labels := make([]string, len(numbers))
	for i, n := range numbers {
		labels[i] = ruleNumberLabel(n)
	}
	return inWords(labels)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func inWords(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// addressesOf names the address ranges of the parts, or is "" when there are too many to read.
func addressesOf(parts []naclPart) string {
	var names []string
	for _, p := range parts {
		if name := p.cidr.String(); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(names) > 3 {
		return ""
	}
	return inWords(names)
}

// portsOf names the ports of the parts, "5001-49151", or is "" when there are too many ranges to read.
func portsOf(parts []naclPart) string {
	var names []string
	from, to := 0, -1
	add := func() {
		switch {
		case from == to:
			names = append(names, itoa(from))
		case from < to:
			names = append(names, rangeLabel(from, to))
		}
	}
	for _, p := range parts {
		if to >= from && p.from <= to+1 {
			to = max(to, p.to)
			continue
		}
		add()
		from, to = p.from, p.to
	}
	if add(); len(names) > 3 {
		return ""
	}
	return inWords(names)
}
