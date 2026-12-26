// This file says what it is about a network ACL that stops traffic: the rule that denies it, or the one rule that falls
// short of letting it through, and in what. It decides nothing: EvaluateNACLDirectional and evaluateNACLEphemeral do.
package analyse

import (
	"fmt"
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
	// Partly: the rule is for a part of the addresses.
	Partly bool
	// Extends: with the ports that are missing added to this rule, all of the traffic gets through, and no deny rule
	// loses its effect.
	Extends bool
}

// WhatStopsRequest names the rule that keeps a request to one of these ports out. It is asked when all of them are
// refused.
func WhatStopsRequest(profile NACLProfile, direction, cidr, protocol string, ports []int) NACLStop {
	first := firstMatch(profile, direction, cidr, protocol, ports[0])
	for _, port := range ports[1:] {
		if m := firstMatch(profile, direction, cidr, protocol, port); !m.found || m != first {
			return NACLStop{}
		}
	}
	if first.found {
		return stoppedBy(first)
	}
	return nearest(profile, direction, cidr, protocol, ports[0], ports[0])
}

// WhatStopsReplies names the rule that keeps replies on some of the ports from-to out. It is asked when the first or the
// last of them is refused, which is how evaluateNACLEphemeral decides.
func WhatStopsReplies(profile NACLProfile, direction, cidr, protocol string, from, to int) NACLStop {
	var last ruleMatch // a rule that denies whatever is left does the same as the rule * the provider adds
	for _, port := range []int{from, to} {
		m := firstMatch(profile, direction, cidr, protocol, port)
		switch {
		case !m.found || m.rule.Allow && !m.partly:
			continue
		case m.partly || !deniesEverything(m.rule):
			return stoppedBy(m)
		}
		last = m
	}
	if rule, ok := fallsShort(profile, direction, cidr, protocol, from, to); ok {
		return NACLStop{Rule: rule, Lacks: NACLLacksPorts, Extends: canExtend(profile, rule, cidr, from, to)}
	}
	if last.found {
		return stoppedBy(last)
	}
	return nearest(profile, direction, cidr, protocol, from, to)
}

func stoppedBy(m ruleMatch) NACLStop {
	if m.rule.Allow {
		return NACLStop{Rule: m.rule, Lacks: NACLLacksAddresses, Partly: true}
	}
	return NACLStop{Rule: m.rule, Lacks: NACLLacksAction, Partly: m.partly}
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
	for _, port := range []int{from, to} {
		if !EvaluateNACLDirectional(tried, rule.Direction, cidr, rule.Protocol, port).Allowed {
			return false
		}
	}
	return true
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
