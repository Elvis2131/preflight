package analyse

import (
	"fmt"
	"math/rand/v2"
	"net/netip"
	"testing"
)

// packetPasses is the provider's own way to read the rules, for one packet: the first rule that is about it decides.
func packetPasses(rules []NACLRule, address netip.Addr, port int) bool {
	var first *NACLRule
	for i, r := range rules {
		about := netip.MustParsePrefix(r.CIDR).Masked().Contains(address) && (r.Protocol == "-1" || r.Protocol == "tcp" && r.FromPort <= port && port <= r.ToPort)
		if about && (first == nil || r.Number < first.Number) {
			first = &rules[i]
		}
	}
	return first != nil && first.Allow
}

// Whatever the rules are, the answer is what a packet filter does with every address and every port. The first and the last
// port of every rule, and those beside them, stand for all the others: nothing changes in between.
func TestNACL_TheAnswerIsThatOfEveryPacket(t *testing.T) {
	const server = "10.0.2.0/28"
	random := rand.New(rand.NewPCG(7, 11)) // #nosec G404 -- the same rule sets every time
	pick := func(of ...string) string { return of[random.IntN(len(of))] }
	for round := range 3000 {
		var rules []NACLRule
		ports := map[int]bool{1024: true, 65535: true}
		for i := range 1 + random.IntN(5) {
			a, b := []int{0, 1024, 1025, 5000, 5432, 32768, 49152}[random.IntN(7)], []int{1024, 5000, 5432, 32767, 60999, 61000, 65000, 65535}[random.IntN(8)]
			r := NACLRule{Number: 10 * (i + 1), Direction: "ingress", Protocol: pick("tcp", "tcp", "tcp", "-1", "udp"), FromPort: min(a, b), ToPort: max(a, b), Allow: random.IntN(3) > 0,
				CIDR: pick("0.0.0.0/0", "10.0.0.0/16", "10.0.2.0/28", "10.0.2.0/29", "10.0.2.8/29", "10.0.2.6/32", "10.0.3.0/24")}
			rules = append(rules, r)
			for _, p := range []int{r.FromPort - 1, r.FromPort, r.ToPort, r.ToPort + 1} {
				if p >= 1024 && p <= 65535 {
					ports[p] = true
				}
			}
		}
		profile := NACLProfile{NACLID: "acl", Rules: rules}
		passed, stopped := 0, 0
		for port := range ports {
			in, out := 0, 0
			for a := netip.MustParsePrefix(server).Addr(); netip.MustParsePrefix(server).Contains(a); a = a.Next() {
				if packetPasses(rules, a, port) {
					in++
				} else {
					out++
				}
			}
			passed, stopped = passed+in, stopped+out
			d := EvaluateNACLDirectional(profile, "ingress", server, "tcp", port)
			if d.Allowed != (out == 0) || d.NotAssessable != (in > 0 && out > 0) {
				t.Fatalf("round %d, port %d: %d addresses get through and %d do not, and it says %+v of %+v", round, port, in, out, d, rules)
			}
			stop, ok := WhatStopsRequest(profile, "ingress", server, "tcp", port)
			if ok && out == 0 || !ok && in == 0 {
				t.Fatalf("round %d, port %d: %d addresses do not get through, and what stops them is %+v, %v, of %+v", round, port, out, stop, ok, rules)
			}
		}
		replies := evaluateNACLEphemeral(profile, "ingress", server, "tcp", 1024, 65535, "1024-65535")
		if stopped == 0 && !replies.Allowed || passed == 0 && (replies.Allowed || replies.NotAssessable) {
			t.Fatalf("round %d: %d get through and %d do not, and of the replies it says %+v of %+v", round, passed, stopped, replies, rules)
		}
		stop, ok := WhatStopsReplies(profile, "ingress", server, "tcp", 1024, 65535)
		if ok && replies.Allowed || !ok && !replies.Allowed && !replies.NotAssessable {
			t.Fatalf("round %d: of the replies it says %+v, and what stops them is %+v, %v, of %+v", round, replies, stop, ok, rules)
		}
	}
}

// What the parts say together: rules that each let through a part, and gaps between them.
func TestNACL_RulesDecideTogether(t *testing.T) {
	const all, server = "0.0.0.0/0", "10.0.2.0/24"
	rule := func(number int, from, to int, cidr string, allow bool) NACLRule {
		return NACLRule{Number: number, Direction: "ingress", Protocol: "tcp", FromPort: from, ToPort: to, CIDR: cidr, Allow: allow}
	}
	const unknown = ", so only part of the address range gets through, and whether the real address does is not known"
	for name, c := range map[string]struct {
		rules  []NACLRule
		reason string
		open   bool
	}{
		"one address, then all of them": {[]NACLRule{rule(100, 5432, 5432, "10.0.2.10/32", true), rule(110, 5432, 5432, "10.0.0.0/16", true)}, "inbound network ACL rules 100 and 110 allow it", true},
		"two halves":                    {[]NACLRule{rule(100, 5432, 5432, "10.0.2.0/25", true), rule(110, 5432, 5432, "10.0.2.128/25", true)}, "inbound network ACL rules 100 and 110 allow it", true},
		"one half":                      {[]NACLRule{rule(100, 5432, 5432, "10.0.2.0/25", true)}, "no inbound network ACL rule matches 10.0.2.128/25" + unknown, false},
		"one address":                   {[]NACLRule{rule(100, 5432, 5432, "10.0.2.10/32", true)}, "no inbound network ACL rule matches a part of the addresses" + unknown, false},
		"all but one address":           {[]NACLRule{rule(90, 0, 65535, "10.0.2.66/32", false), rule(100, 0, 65535, all, true)}, "inbound network ACL rule 90 denies 10.0.2.66/32" + unknown, false},
	} {
		d := EvaluateNACLDirectional(NACLProfile{NACLID: "acl", Rules: c.rules}, "ingress", server, "tcp", 5432)
		if d.Reason != c.reason || d.Allowed != c.open {
			t.Errorf("%s: %+v, want %q", name, d, c.reason)
		}
	}
}

// How much of the ports of the replies has to be open, and which of them are not.
func TestNACL_GapsInTheReplyPorts(t *testing.T) {
	const all = "0.0.0.0/0"
	rule := func(number int, from, to int, allow bool) NACLRule {
		return NACLRule{Number: number, Direction: "egress", Protocol: "tcp", FromPort: from, ToPort: to, CIDR: all, Allow: allow}
	}
	part := func(ports string) string {
		return fmt.Sprintf("the outbound network ACL rules let replies through on only a part of the ports 1024-65535, not on %s, and which of them the caller uses is not known", ports)
	}
	for name, c := range map[string]struct {
		rules  []NACLRule
		reason string // "" when they get through
	}{
		"a gap in the middle":               {[]NACLRule{rule(90, 1024, 5000, true), rule(100, 49152, 65535, true)}, part("5001-49151")},
		"what Linux uses is denied":         {[]NACLRule{rule(90, 32768, 60999, false), rule(100, 0, 65535, true)}, part("32768-60999")},
		"the last ones are denied":          {[]NACLRule{rule(100, 65001, 65535, false), rule(110, 0, 65535, true)}, part("65001-65535")},
		"one port nobody thought of":        {[]NACLRule{rule(100, 0, 5000, true), rule(110, 5002, 65535, true)}, part("5001")},
		"one port is denied":                {[]NACLRule{rule(90, 3389, 3389, false), rule(100, 0, 65535, true)}, ""},
		"the last port is denied":           {[]NACLRule{rule(90, 65535, 65535, false), rule(100, 0, 65535, true)}, ""},
		"a few ports of a service":          {[]NACLRule{rule(90, 6000, 6063, false), rule(100, 0, 65535, true)}, ""},
		"two rules that meet":               {[]NACLRule{rule(90, 0, 65000, true), rule(100, 65001, 65535, true)}, ""},
		"too many for one kind of a caller": {[]NACLRule{rule(90, 3000, 3100, false), rule(100, 0, 65535, true)}, part("3000-3100")},
	} {
		d := evaluateNACLEphemeral(NACLProfile{NACLID: "acl", Rules: c.rules}, "egress", "10.0.2.0/24", "tcp", 1024, 65535, "1024-65535")
		if d.Allowed != (c.reason == "") || d.NotAssessable != (c.reason != "") || c.reason != "" && d.Reason != c.reason {
			t.Errorf("%s: %+v, want %q", name, d, c.reason)
		}
	}
}
