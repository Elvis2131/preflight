// This file is PC-113: the real Network ACL evaluation engine, deliberately separate
// from PC-112's Security Group engine (never collapsed into it — the reference
// project's own guidance the Card cites, and AWS's own documentation, both treat these
// as genuinely different abstractions). Every semantic below is verified against real
// AWS documentation, fetched and read in full before writing any code:
//
//   - Subnet association, one NACL per subnet, default fallback: "Each subnet in your
//     VPC must be associated with a network ACL. If you don't explicitly associate a
//     subnet with a network ACL, the subnet is automatically associated with the
//     default network ACL." "a subnet can be associated with only one network ACL at
//     a time." (docs.aws.amazon.com/vpc/latest/userguide/vpc-network-acls.html,
//     "Network ACL basics", verified 2026-09-25)
//   - Numbered rules, ascending evaluation, first match wins: "Each rule has a number
//     from 1 to 32766. We evaluate the rules in order, starting with the lowest
//     numbered rule ... If the traffic matches a rule, the rule is applied and we do
//     not evaluate any additional rules." (same page)
//   - Catch-all deny: "Each network ACL also includes rules where the rule number is
//     an asterisk (*). These rules ensure that if a packet doesn't match any of the
//     other numbered rules, it's denied."
//     (docs.aws.amazon.com/vpc/latest/userguide/default-network-acl.html, verified
//     2026-09-25)
//   - Both allow AND deny rules exist (unlike SGs): "Rule type: Allow and deny rules"
//     vs. security groups' "Allow rules only."
//     (docs.aws.amazon.com/vpc/latest/userguide/nacl-examples.md, "Differences
//     between network ACLs and security groups", verified 2026-09-25)
//   - Stateless, explicit return traffic required: "NACLs are stateless, which means
//     that information about previously sent or received traffic is not saved. If,
//     for example, you create a NACL rule to allow specific inbound traffic to a
//     subnet, responses to that traffic are not automatically allowed."
//     (vpc-network-acls.html, "Network ACL rules")
//   - Subnet-boundary evaluation only: "We evaluate the network ACL rules when traffic
//     enters and leaves the subnet, not as it is routed within a subnet." (same page)
//   - Ephemeral port default: AWS's own worked NACL example uses "Custom TCP | 1024-
//     65535" for the outbound return-traffic rule (nacl-examples.md's own "Network
//     ACL rules" table) — used here as the DEFAULT (assumed) range when the IR has no
//     declared ephemeral range, per the Card's own instruction not to hardcode one
//     universal OS-specific range as fact; DefaultEphemeralPortRange names this
//     source directly so a caller's decision output can cite it, tagged assumed.
package analyse

import (
	"cmp"
	"slices"
	"sort"
	"strings"
)

// DefaultEphemeralPortRange is AWS's own documented example default (see this file's
// own package doc comment) — used only when the IR has no declared ephemeral range for
// the resource being evaluated; a caller using this default must tag its result
// "assumed", never "stated".
const (
	DefaultEphemeralPortFrom = 1024
	DefaultEphemeralPortTo   = 65535
)

// NACLCatchAll is the sentinel rule number for AWS's own "*" catch-all deny rule —
// always evaluated last, per its own documented meaning ("if a packet doesn't match
// any of the other numbered rules, it's denied").
const NACLCatchAll = -1

// NACLRule is one numbered rule. Number is 1-32766, or NACLCatchAll for the "*" rule.
type NACLRule struct {
	Number    int
	Direction string // "ingress" | "egress"
	Protocol  string
	FromPort  int
	ToPort    int
	CIDR      string
	Allow     bool
}

// NACLProfile is one subnet's associated NACL and its full rule set.
type NACLProfile struct {
	NACLID string
	Rules  []NACLRule
}

// NACLDecision is PC-113's own acceptance criterion, verbatim: "Decision output names
// NACL ID, rule number, action, and reason."
type NACLDecision struct {
	Allowed            bool
	NACLID             string
	MatchedRuleNumber  string // "100", or "*" for the catch-all
	Reason             string
	EphemeralPortsUsed string // set only when this decision relied on a default (assumed) ephemeral range

	// NotAssessable is true when the rules cannot decide (an address only partly covered by a rule's range).
	// Allowed is then false, but the outcome is NOT a denial: callers must report not_assessable (I4).
	NotAssessable bool
}

func naclProtocolMatches(rule NACLRule, protocol string) bool {
	return rule.Protocol == "-1" || rule.Protocol == protocol
}

func naclPortMatches(rule NACLRule, port int) bool {
	if rule.Protocol == "-1" || rule.Protocol == "icmp" {
		return true
	}
	return port >= rule.FromPort && port <= rule.ToPort
}

// rulesInOrder are one direction's rules in the order the provider reads them: ascending by number, the catch-all last.
func rulesInOrder(profile NACLProfile, direction string) []NACLRule {
	var directional []NACLRule
	for _, r := range profile.Rules {
		if r.Direction == direction {
			directional = append(directional, r)
		}
	}
	sort.SliceStable(directional, func(i, j int) bool {
		ni, nj := directional[i].Number, directional[j].Number
		if ni == NACLCatchAll {
			return false
		}
		if nj == NACLCatchAll {
			return true
		}
		return ni < nj
	})
	return directional
}

// EvaluateNACLDirectional evaluates one direction's numbered rules in real AWS order
// (ascending by number, catch-all last). For each address the FIRST rule that is about it
// decides — allow or deny, whichever the matching rule says (unlike SGs, a NACL rule can deny) —
// so several rules can let a range through together.
func EvaluateNACLDirectional(profile NACLProfile, direction, cidr, protocol string, port int) NACLDecision {
	return decided(profile.NACLID, direction, naclParts(profile, direction, cidr, protocol, port, port))
}

// decided puts together what the rules do with each part of some traffic.
func decided(id, direction string, parts []naclPart) NACLDecision {
	closed := partsWhere(parts, isClosed)
	rules := directionWord(direction) + " network ACL rule"
	d := NACLDecision{Allowed: len(closed) == 0, NACLID: id, MatchedRuleNumber: numbersOf(parts)}
	switch {
	case d.Allowed:
		d.Reason = numbered(rules, parts, "allows", "allow") + " it"
		return d
	case len(closed) < len(parts):
		d.NotAssessable = true
	}
	denied, unmatched := partsWhere(closed, func(p naclPart) bool { return p.found }), partsWhere(closed, func(p naclPart) bool { return !p.found })
	if !d.NotAssessable {
		switch {
		case len(denied) == 0:
			d.Reason = "no " + rules + " matches, so it is denied"
		case len(unmatched) == 0:
			d.Reason = numbered(rules, denied, "denies", "deny") + " it"
		default:
			d.Reason = numbered(rules, denied, "denies", "deny") + " a part of it and no rule matches the rest, so it is denied"
		}
		return d
	}
	d.MatchedRuleNumber = numbersOf(partsWhere(parts, func(p naclPart) bool { return p.found }))
	var why []string
	if len(denied) > 0 {
		why = append(why, strings.TrimSuffix(numbered(rules, denied, "denies ", "deny ")+cmp.Or(addressesOf(denied), "a part of the addresses"), " "))
	}
	if len(unmatched) > 0 {
		why = append(why, "no "+rules+" matches "+cmp.Or(addressesOf(unmatched), "a part of the addresses"))
	}
	d.Reason = inWords(why) + ", so only part of the address range gets through, and whether the real address does is not known"
	return d
}

// numbered is "inbound network ACL rule 100 allows", or "inbound network ACL rules 100 and 110 allow".
func numbered(rules string, parts []naclPart, one, several string) string {
	n := numbersOf(parts)
	if strings.Contains(n, " ") {
		return rules + "s " + n + " " + several
	}
	return rules + " " + n + " " + one
}

func ruleNumberLabel(n int) string {
	if n == NACLCatchAll {
		return "*"
	}
	return itoa(n)
}

// directionWord is a rule's direction in the words the AWS console uses.
func directionWord(direction string) string {
	if direction == "egress" {
		return "outbound"
	}
	return "inbound"
}

// itoa avoids importing strconv for one call site's single int-to-string need in this
// file — kept trivial and local.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// EvaluateNACLConnection is the real, STATELESS, full-connection answer for a request
// crossing subnet boundaries — the opposite of EvaluateConnection's statefulness: BOTH
// the forward leg (source subnet's egress, dest subnet's ingress) AND the return leg
// (dest subnet's egress, source subnet's ingress, on the ephemeral port range) must be
// separately allowed, because "responses to that traffic are not automatically
// allowed" (this file's own package doc comment). If the caller supplies no declared
// ephemeral range, DefaultEphemeralPortFrom/To is used and EphemeralPortsUsed is
// stamped on both legs' decisions so a caller can tag the result assumed.
func EvaluateNACLConnection(source, dest NACLProfile, sourceCIDR, destCIDR, protocol string, port int, ephemeralFrom, ephemeralTo int) (allowed bool, forward, returnLeg [2]NACLDecision) {
	if ephemeralFrom == 0 && ephemeralTo == 0 {
		ephemeralFrom, ephemeralTo = DefaultEphemeralPortFrom, DefaultEphemeralPortTo
	}
	ephemeralLabel := rangeLabel(ephemeralFrom, ephemeralTo)

	fwdOut := EvaluateNACLDirectional(source, "egress", destCIDR, protocol, port)
	fwdIn := EvaluateNACLDirectional(dest, "ingress", sourceCIDR, protocol, port)
	forward = [2]NACLDecision{fwdOut, fwdIn}
	if !fwdOut.Allowed || !fwdIn.Allowed {
		return false, forward, [2]NACLDecision{}
	}

	retOut := evaluateNACLEphemeral(dest, "egress", sourceCIDR, protocol, ephemeralFrom, ephemeralTo, ephemeralLabel)
	retIn := evaluateNACLEphemeral(source, "ingress", destCIDR, protocol, ephemeralFrom, ephemeralTo, ephemeralLabel)
	returnLeg = [2]NACLDecision{retOut, retIn}
	return retOut.Allowed && retIn.Allowed, forward, returnLeg
}

// evaluateNACLEphemeral checks an answer can come back on the ports from-to. The caller picks one of them, and which ones it
// picks from depends on its system, which the design does not say. So rules that let through what only some systems use
// decide nothing. closedForReplies says which ports count as closed.
func evaluateNACLEphemeral(profile NACLProfile, direction, cidr, protocol string, from, to int, label string) NACLDecision {
	parts := naclParts(profile, direction, cidr, protocol, from, to)
	closed := closedForReplies(parts, from, to)
	open := partsWhere(parts, naclPart.open)
	if len(closed) == 0 {
		d := decided(profile.NACLID, direction, open)
		d.EphemeralPortsUsed = label
		return d
	}
	// What the rules do on the first of the ports that is closed is what is said about it.
	first := closed[0].from
	d := decided(profile.NACLID, direction, partsWhere(parts, func(p naclPart) bool { return p.from <= first && first <= p.to }))
	d.EphemeralPortsUsed = label
	mostOpen := slices.ContainsFunc(systemPorts, func(s [2]int) bool {
		return s[0] >= from && s[1] <= to && 2*portsIn(open, s[0], s[1]) > s[1]-s[0]+1
	})
	if d.NotAssessable || !mostOpen {
		return d
	}
	d.NotAssessable = true
	some := ", and which of them the caller uses is not known"
	d.Reason = "the " + directionWord(direction) + " network ACL rules let replies through on only a part of the ports " + label + some
	if shut := portsOf(closed); shut != "" {
		d.Reason = "the " + directionWord(direction) + " network ACL rules let replies through on only a part of the ports " + label + ", not on " + shut + some
	}
	if stop, _ := WhatStopsReplies(profile, direction, cidr, protocol, from, to); stop.Lacks == NACLLacksPorts && stop.Ports == "" {
		d.Reason = directionWord(direction) + " network ACL rule " + ruleNumberLabel(stop.Rule.Number) + " " + stop.Rule.Short(from, to) +
			", so replies get through on only a part of the ports " + label + some
	}
	return d
}

func rangeLabel(from, to int) string {
	return itoa(from) + "-" + itoa(to)
}
