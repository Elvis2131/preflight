package analyse

import (
	"net/netip"
	"strings"
)

// ParseRange reads an IPv4 range, with or without spaces around it. As the provider does, it takes one that does not start on its boundary: Masked is
// then where it starts.
func ParseRange(cidr string) (netip.Prefix, bool) {
	p, err := netip.ParsePrefix(strings.TrimSpace(cidr))
	if err != nil || !p.Addr().Is4() {
		return netip.Prefix{}, false
	}
	return p, true
}

// Within reports whether inner lies in outer from its first address to its last.
func Within(inner, outer netip.Prefix) bool {
	return inner.Bits() >= outer.Bits() && outer.Contains(inner.Masked().Addr())
}

// FirstFree is the first range of this size in within that touches none of taken.
func FirstFree(within netip.Prefix, bits int, taken []netip.Prefix) (netip.Prefix, bool) {
	if bits < within.Bits() || bits > 32 {
		return netip.Prefix{}, false
	}
	next, end := prefixToUint32(within), prefixToUint32(within)+uint64(1)<<(32-within.Bits())
	step := uint64(1) << (32 - bits)
	for next < end {
		candidate := netip.PrefixFrom(uint32ToAddr(uint32(next)), bits) // #nosec G115 -- below 2^32: next is below the end of an IPv4 range
		after := next + step
		free := true
		for _, t := range taken {
			if candidate.Overlaps(t) {
				free = false
				past := prefixToUint32(t) + uint64(1)<<(32-t.Bits())
				after = max(after, (past+step-1)/step*step) // the first start behind it that is on the boundary
			}
		}
		if free {
			return candidate, true
		}
		next = after
	}
	return netip.Prefix{}, false
}

// SamePlace is where inner lies when the range around it moves from one to another: as far from the start as before.
// ok is false when it would not fit there.
func SamePlace(inner, from, to netip.Prefix) (netip.Prefix, bool) {
	from, to = from.Masked(), to.Masked()
	at := prefixToUint32(to) + prefixToUint32(inner.Masked()) - prefixToUint32(from)
	if inner.Bits() < to.Bits() || at >= prefixToUint32(to)+uint64(1)<<(32-to.Bits()) {
		return netip.Prefix{}, false
	}
	p := netip.PrefixFrom(uint32ToAddr(uint32(at)), inner.Bits()) // #nosec G115 -- it lies inside an IPv4 range
	return p, p == p.Masked()
}
