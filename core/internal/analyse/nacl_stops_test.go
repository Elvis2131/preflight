package analyse

import "testing"

// Each row is an inbound rule set, and the rule that keeps replies from 10.0.2.0/24 on the ports 1024-65535 out.
func TestWhatStopsReplies(t *testing.T) {
	const vpc, server, other, all = "10.0.0.0/16", "10.0.2.0/24", "10.0.3.0/24", "0.0.0.0/0"
	rule := func(number int, protocol string, from, to int, cidr string, allow bool) NACLRule {
		return NACLRule{Number: number, Direction: "ingress", Protocol: protocol, FromPort: from, ToPort: to, CIDR: cidr, Allow: allow}
	}
	for name, c := range map[string]struct {
		rules   []NACLRule
		number  int
		lacks   NACLLack
		extends bool
		short   string
	}{
		"it stops too early":             {[]NACLRule{rule(100, "tcp", 0, 65353, vpc, true)}, 100, NACLLacksPorts, true, "stops at port 65353"},
		"it stops very early":            {[]NACLRule{rule(100, "tcp", 0, 6500, vpc, true)}, 100, NACLLacksPorts, true, "stops at port 6500"},
		"it starts too late":             {[]NACLRule{rule(100, "tcp", 49152, 65535, vpc, true)}, 100, NACLLacksPorts, true, "starts at port 49152"},
		"what Linux really uses":         {[]NACLRule{rule(100, "tcp", 32768, 60999, vpc, true)}, 100, NACLLacksPorts, true, "is only for ports 32768 to 60999"},
		"both":                           {[]NACLRule{rule(100, "tcp", 32768, 61000, vpc, true)}, 100, NACLLacksPorts, true, "is only for ports 32768 to 61000"},
		"the one with more of the ports": {[]NACLRule{rule(90, "tcp", 1024, 5000, vpc, true), rule(100, "tcp", 0, 60000, vpc, true)}, 100, NACLLacksPorts, true, "stops at port 60000"},
		"the first of two alike":         {[]NACLRule{rule(110, "tcp", 0, 60000, all, true), rule(100, "tcp", 0, 60000, vpc, true)}, 100, NACLLacksPorts, true, "stops at port 60000"},
		"a rule for one port":            {[]NACLRule{rule(100, "tcp", 8080, 8080, all, true)}, 0, NACLLacksNothing, false, ""},
		"the first port only":            {[]NACLRule{rule(100, "tcp", 1024, 1024, all, true)}, 0, NACLLacksNothing, false, ""},
		"the ports of known services":    {[]NACLRule{rule(100, "tcp", 0, 1024, all, true)}, 0, NACLLacksNothing, false, ""},
		"a few ports in between":         {[]NACLRule{rule(100, "tcp", 9000, 9100, all, true)}, 0, NACLLacksNothing, false, ""},
		"no rule":                        {nil, 0, NACLLacksNothing, false, ""},
		"a deny for everything in front": {[]NACLRule{rule(100, "-1", 0, 0, all, false), rule(110, "tcp", 0, 65535, all, true)}, 100, NACLLacksAction, false, ""},
		"the same, and too few ports":    {[]NACLRule{rule(100, "-1", 0, 0, all, false), rule(110, "tcp", 1024, 5000, all, true)}, 100, NACLLacksAction, false, ""},
		"most of the ports denied":       {[]NACLRule{rule(90, "tcp", 32768, 60999, all, false), rule(100, "-1", 0, 0, all, true)}, 90, NACLLacksAction, false, ""},
		"a few denied and a few missing": {[]NACLRule{rule(50, "tcp", 65400, 65535, vpc, false), rule(100, "tcp", 0, 65353, vpc, true)}, 100, NACLLacksPorts, true, "stops at port 65353"},
		"a deny in front of it":          {[]NACLRule{rule(50, "tcp", 65000, 65535, all, false), rule(100, "tcp", 0, 64999, vpc, true)}, 50, NACLLacksAction, false, ""},
		"a deny for the rest behind it":  {[]NACLRule{rule(100, "tcp", 0, 64999, vpc, true), rule(200, "tcp", 65000, 65535, vpc, false)}, 200, NACLLacksAction, false, ""},
		"a deny inside the rest":         {[]NACLRule{rule(100, "tcp", 0, 64999, vpc, true), rule(200, "-1", 0, 0, server, false)}, 200, NACLLacksAction, false, ""},
		"a deny for one port of it":      {[]NACLRule{rule(100, "tcp", 0, 64999, vpc, true), rule(200, "tcp", 65100, 65100, "10.0.0.0/8", false)}, 100, NACLLacksPorts, false, "stops at port 64999"},
		"a deny for another network":     {[]NACLRule{rule(100, "tcp", 0, 64999, vpc, true), rule(200, "tcp", 65100, 65100, "192.168.0.0/16", false)}, 100, NACLLacksPorts, true, "stops at port 64999"},
		"a deny for another protocol":    {[]NACLRule{rule(100, "tcp", 0, 64999, vpc, true), rule(200, "udp", 65100, 65100, vpc, false)}, 100, NACLLacksPorts, true, "stops at port 64999"},
		"a deny for a port it has":       {[]NACLRule{rule(100, "tcp", 0, 64999, vpc, true), rule(200, "tcp", 3389, 3389, vpc, false)}, 100, NACLLacksPorts, true, "stops at port 64999"},
		"a deny for everything behind":   {[]NACLRule{rule(100, "tcp", 0, 64999, vpc, true), rule(200, "-1", 0, 0, all, false)}, 100, NACLLacksPorts, true, "stops at port 64999"},
		"only a deny for everything":     {[]NACLRule{rule(200, "-1", 0, 0, all, false)}, 200, NACLLacksAction, false, ""},
		"the * rule of the provider":     {[]NACLRule{rule(100, "tcp", 0, 64999, vpc, true), rule(NACLCatchAll, "-1", 0, 0, all, false)}, 100, NACLLacksPorts, true, "stops at port 64999"},
		"other addresses":                {[]NACLRule{rule(100, "tcp", 0, 65535, other, true)}, 100, NACLLacksAddresses, false, ""},
		"a part of the addresses":        {[]NACLRule{rule(100, "tcp", 0, 65535, "10.0.2.0/25", true)}, 100, NACLLacksAddresses, false, ""},
		"another protocol":               {[]NACLRule{rule(100, "udp", 0, 65535, vpc, true)}, 100, NACLLacksProtocol, false, ""},
		"two things at once":             {[]NACLRule{rule(100, "udp", 0, 65535, other, true)}, 0, NACLLacksNothing, false, ""},
		"two rules, each for another":    {[]NACLRule{rule(100, "tcp", 0, 65535, other, true), rule(110, "udp", 0, 65535, vpc, true)}, 0, NACLLacksNothing, false, ""},
	} {
		got, stopped := WhatStopsReplies(NACLProfile{NACLID: "acl", Rules: c.rules}, "ingress", server, "tcp", 1024, 65535)
		if !stopped || got.Lacks != c.lacks || got.Rule.Number != c.number || got.Extends != c.extends {
			t.Errorf("%s: %+v, want rule %d, which lacks %q, extends: %v", name, got, c.number, c.lacks, c.extends)
		}
		if c.lacks == NACLLacksPorts && got.Rule.Short(1024, 65535) != c.short {
			t.Errorf("%s: it %s, want: it %s", name, got.Rule.Short(1024, 65535), c.short)
		}
		// Whatever is said, the decision is that of the evaluation: replies do not get through as it is.
		if d := evaluateNACLEphemeral(NACLProfile{NACLID: "acl", Rules: c.rules}, "ingress", server, "tcp", 1024, 65535, "1024-65535"); d.Allowed {
			t.Errorf("%s: the replies get through, so nothing stops them", name)
		}
	}
}

// The reason of a check names the rule that falls short, and the answer itself stays "not known".
func TestReplies_TheReasonNamesTheRule(t *testing.T) {
	rules := []NACLRule{{Number: 100, Direction: "ingress", Protocol: "tcp", ToPort: 65353, CIDR: "10.0.0.0/24", Allow: true}}
	d := evaluateNACLEphemeral(NACLProfile{NACLID: "acl", Rules: rules}, "ingress", "10.0.0.64/27", "tcp", 1024, 65535, "1024-65535")
	const want = "inbound network ACL rule 100 stops at port 65353, so replies get through on only a part of the ports 1024-65535, and which of them the caller uses is not known"
	if d.Allowed || !d.NotAssessable || d.Reason != want {
		t.Errorf("got %+v, want not assessable with %q", d, want)
	}
}
