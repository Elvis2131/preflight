// This file says what it is about a network ACL that stops traffic: the rule that denies it, or the one rule that falls
// short of letting it through, and in what. What gets through is
// decided in nacl_parts.go, here as in the evaluation.
package analyse

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
)

// NACLLack is what a rule of a network ACL lacks to let traffic through.
type NACLLack string

const (
	NACLLacksNothing   NACLLack = ""          // no single rule can be named
	NACLLacksAction    NACLLack = "action"    // it denies the traffic
	NACLLacksPorts     NACLLack = "ports"     // it is for other ports, or for only a part of them
	NACLLacksProtocol  NACLLack = "protocol"  // it is for another protocol
	NACLLacksAddresses NACLLack = "addresses" // it is for other addresses, or for only a part of them
)

// NACLStop is the rule that stops traffic.
type NACLStop struct {
	Rule  NACLRule
	Lacks NACLLack
	// Addresses are those that do not get through, when they are only some of the needed ones. Ports are the ports that do
	// not, when it is not the end or the start of the rule that says so.
	Addresses, Ports string
	// Extends: with the ports that are missing added to this rule, all of the traffic gets through, and no deny rule
	// loses its effect.
	Extends bool
	// Before is the lowest number of a rule that denies what has to get through, or 0. A rule that lets it through has to
	// come before that one.
	Before int
}

// WhatStopsRequest names the rule that keeps a request to this port out. ok is false when nothing has to change: it gets
// through, or a rule denies only some of the addresses and nobody drew that one of them is used.
func WhatStopsRequest(profile NACLProfile, direction, cidr, protocol string, port int) (stop NACLStop, ok bool) {
	parts := naclParts(profile, direction, cidr, protocol, port, port)
	return whatStops(profile, direction, cidr, protocol, port, port, parts, toLetThrough(partsWhere(parts, isClosed), parts, cidr), false)
}

// WhatStopsReplies names the rule that keeps replies on some of the ports from-to out. ok is as for WhatStopsRequest.
func WhatStopsReplies(profile NACLProfile, direction, cidr, protocol string, from, to int) (stop NACLStop, ok bool) {
	parts := naclParts(profile, direction, cidr, protocol, from, to)
	return whatStops(profile, direction, cidr, protocol, from, to, parts, toLetThrough(closedForReplies(parts, from, to), parts, cidr), true)
}

// whatStops looks for the rule to name for the parts of some traffic that are stopped.
func whatStops(profile NACLProfile, direction, cidr, protocol string, from, to int, all, stopped []naclPart, replies bool) (stop NACLStop, ok bool) {
	if len(stopped) == 0 {
		return NACLStop{}, false
	}
	// A rule that denies whatever is left does the same as the rule * the provider adds, so it is nobody's, unless a rule
	// behind it would let some of that through.
	nobody, most := 0.0, 0.0
	var denies NACLRule
	by := map[NACLRule]float64{}
	for _, p := range stopped {
		if p.found && p.rule.Number != NACLCatchAll && (stop.Before == 0 || p.rule.Number < stop.Before) {
			stop.Before = p.rule.Number
		}
		if !p.found || deniesEverything(p.rule) && !wouldPass(profile, direction, protocol, p) {
			nobody += p.size()
		}
		if p.found {
			by[p.rule] += p.size()
			if size := by[p.rule]; size > most || size == most && p.rule.Number < denies.Number {
				denies, most = p.rule, size
			}
		}
	}
	names := func() NACLStop {
		parts := partsWhere(stopped, func(p naclPart) bool { return p.found && p.rule == denies })
		stop.Rule, stop.Lacks, stop.Addresses, stop.Ports = denies, NACLLacksAction, someOf(parts, cidr), ""
		if portsIn(parts, from, to) <= to-from {
			stop.Ports = portsOf(parts)
		}
		return stop
	}
	if most > nobody {
		return names(), true
	}
	if rule, short := fallsShort(profile, direction, cidr, protocol, from, to); replies && short {
		stop.Rule, stop.Lacks, stop.Extends = rule, NACLLacksPorts, canExtend(profile, rule, cidr, from, to)
		// When another rule has a part of what this one lacks, the ports that are left have to be said.
		first, last := from, to
		if rule.FromPort <= from {
			first = rule.ToPort + 1
		}
		if rule.ToPort >= to {
			last = rule.FromPort - 1
		}
		lacked := func(parts []naclPart) bool { return parts[0].from == first && parts[len(parts)-1].to == last }
		if !lacked(stopped) && !lacked(partsWhere(all, isClosed)) {
			stop.Ports = portsOf(stopped)
		}
		return stop, true
	}
	if !slices.ContainsFunc(stopped, func(p naclPart) bool { return !p.found || p.rule != denies }) {
		return names(), true
	}
	lets := partsWhere(all, naclPart.open)
	if len(lets) > 0 {
		stop.Addresses = someOf(stopped, cidr)
	}
	switch {
	case stop.Addresses == "":
		near := nearest(profile, direction, cidr, protocol, from, to)
		stop.Rule, stop.Lacks = near.Rule, near.Lacks
	case !slices.ContainsFunc(lets, func(p naclPart) bool { return p.rule != lets[0].rule }):
		stop.Rule, stop.Lacks = lets[0].rule, NACLLacksAddresses
	}
	return stop, true
}

// someOf names the addresses of the parts when they are not all that are needed.
func someOf(parts []naclPart, need string) string {
	whole, err := netip.ParsePrefix(need)
	size := 0.0
	for _, p := range parts {
		if p.from == parts[0].from {
			size += naclPart{cidr: p.cidr}.size()
		}
	}
	if err != nil || size >= (naclPart{cidr: whole}).size() {
		return ""
	}
	return cmp.Or(addressesOf(parts), "the other addresses")
}

// wouldPass: without the rule that denies this part, one behind it would let some of it through.
func wouldPass(profile NACLProfile, direction, protocol string, p naclPart) bool {
	rules := rulesInOrder(profile, direction)
	return slices.ContainsFunc(rules[slices.Index(rules, p.rule)+1:], func(r NACLRule) bool {
		return r.Allow && naclProtocolMatches(r, protocol) && opens(r, p.from, p.to) && overlaps(r.CIDR, p.cidr.String())
	})
}

func deniesEverything(r NACLRule) bool {
	covers, _ := cidrMatch(r.CIDR, "0.0.0.0/0")
	return !r.Allow && covers && (r.Protocol == "-1" || r.FromPort <= 1 && r.ToPort == 65535)
}

// fallsShort finds the allow rule that is for these replies and lets only some of their ports through. It has all the ports
// of one kind of caller the provider lists (systemPorts), or a quarter of them all. A rule for fewer, such as 8080 or
// 0-1024, is for the ports of a service. To stretch that one would open what nobody asked for.
func fallsShort(profile NACLProfile, direction, cidr, protocol string, from, to int) (best NACLRule, ok bool) {
	most := 0
	for _, r := range rulesInOrder(profile, direction) {
		if covers, _ := cidrMatch(r.CIDR, cidr); !r.Allow || r.Protocol != protocol || !covers {
			continue
		}
		shared := min(r.ToPort, to) - max(r.FromPort, from) + 1
		oneKind := slices.ContainsFunc(systemPorts, func(s [2]int) bool { return naclPortMatches(r, s[0]) && naclPortMatches(r, s[1]) })
		if shared > most && (oneKind || 4*shared >= to-from+1) {
			best, most = r, shared
		}
	}
	return best, most > 0
}

// Extended is the rule with these ports added to its own.
func (r NACLRule) Extended(from, to int) NACLRule {
	r.FromPort, r.ToPort = min(r.FromPort, from), max(r.ToPort, to)
	return r
}

// canExtend tries the rule with the ports it lacks. A deny rule in front of it may stop the rest all the same, and one
// behind it may be there for just these ports.
func canExtend(profile NACLProfile, rule NACLRule, cidr string, from, to int) bool {
	longer := rule.Extended(from, to)
	tried := NACLProfile{NACLID: profile.NACLID}
	for _, r := range profile.Rules {
		if r == rule {
			r = longer
		}
		if r.Direction == rule.Direction && !r.Allow && r.Number > rule.Number && !deniesEverything(r) && naclProtocolMatches(r, rule.Protocol) && overlaps(r.CIDR, rule.CIDR) &&
			(opens(r, longer.FromPort, rule.FromPort-1) || opens(r, rule.ToPort+1, longer.ToPort)) {
			return false
		}
		tried.Rules = append(tried.Rules, r)
	}
	parts := naclParts(tried, rule.Direction, cidr, rule.Protocol, from, to)
	return len(toLetThrough(closedForReplies(parts, from, to), parts, cidr)) == 0
}

// Overrules reports whether this rule is read before the other one and is about some of the same traffic.
func (r NACLRule) Overrules(o NACLRule) bool {
	sameProtocol := r.Protocol == "-1" || o.Protocol == "-1" || r.Protocol == o.Protocol
	samePorts := naclPortMatches(o, r.FromPort) || naclPortMatches(r, o.FromPort)
	return r.Direction == o.Direction && r.Number < o.Number && sameProtocol && samePorts && overlaps(r.CIDR, o.CIDR)
}

// opens reports whether a rule is about one of the ports from-to.
func opens(r NACLRule, from, to int) bool {
	return from <= to && (naclPortMatches(r, from) || r.FromPort >= from && r.FromPort <= to)
}

func overlaps(a, b string) bool {
	covers, partly := cidrMatch(a, b)
	return covers || partly
}

// nearest is the allow rule that lacks one thing only. When several do, none of them is what stops the traffic. Of the
// rules for replies, fallsShort has looked at the ports already.
func nearest(profile NACLProfile, direction, cidr, protocol string, from, to int) (stop NACLStop) {
	found := 0
	for _, r := range rulesInOrder(profile, direction) {
		if !r.Allow {
			continue
		}
		var lacks []NACLLack
		if !naclPortMatches(r, from) || !naclPortMatches(r, to) {
			lacks = append(lacks, NACLLacksPorts)
		}
		if !naclProtocolMatches(r, protocol) {
			lacks = append(lacks, NACLLacksProtocol)
		}
		if covers, _ := cidrMatch(r.CIDR, cidr); !covers {
			lacks = append(lacks, NACLLacksAddresses)
		}
		if len(lacks) == 1 && (from == to || lacks[0] != NACLLacksPorts) {
			stop, found = NACLStop{Rule: r, Lacks: lacks[0]}, found+1
		}
	}
	if found != 1 {
		return NACLStop{}
	}
	return stop
}

// Short says in words where the ports of a rule end, seen from the ports from-to that are needed.
func (r NACLRule) Short(from, to int) string {
	switch {
	case r.FromPort == r.ToPort:
		return fmt.Sprintf("is only for port %d", r.FromPort)
	case r.FromPort <= from && r.ToPort < to:
		return fmt.Sprintf("stops at port %d", r.ToPort)
	case r.FromPort > from && r.ToPort >= to:
		return fmt.Sprintf("starts at port %d", r.FromPort)
	}
	return fmt.Sprintf("is only for ports %d to %d", r.FromPort, r.ToPort)
}
