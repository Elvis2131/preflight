package server_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/server"
)

func aclRule(direction string, number int, protocol string, from, to int, cidr, action string) core.CanvasNACLRule {
	return core.CanvasNACLRule{Direction: direction, Number: number, Protocol: protocol, FromPort: from, ToPort: to, CIDRBlock: cidr, Action: action}
}

// aclProblem is what is said about one network ACL.
func aclProblem(t *testing.T, d drawnDesign, id string) core.DesignProblem {
	t.Helper()
	problems := problemsOf(t, d).Problems
	i := slices.IndexFunc(problems, func(p core.DesignProblem) bool { return p.ID == "network_acl:"+id })
	if i < 0 {
		t.Fatalf("nothing is said about the network ACL. It says %v", titles(problems))
	}
	return problems[i]
}

// Somebody allowed the whole VPC and typed 65353 where 65535 was meant. The range of the VPC is right, and only the last
// port is not, so that is what the message says and what the repair changes. No rule comes on top.
func TestNetworkACL_ARuleThatStopsTooEarlyIsNamedAndExtended(t *testing.T) {
	const vpc = "10.0.0.0/24"
	in, out := func(to int) core.CanvasNACLRule { return aclRule("ingress", 100, "tcp", 0, to, vpc, "allow") }, func(to int) core.CanvasNACLRule { return aclRule("egress", 100, "tcp", 0, to, vpc, "allow") }
	const tail = " Replies use ports 1024 to 65535, so some of them are dropped."
	for _, c := range []struct {
		name             string
		rules            []core.CanvasNACLRule
		why, label, says string
	}{
		{"both ways", []core.CanvasNACLRule{in(65353), out(65000)},
			"Rule 100 of the inbound rules stops at port 65353 and rule 100 of the outbound rules stops at port 65000." + tail, "Extend 2 rules to port 65535",
			`In "Private", rule 100 of the inbound rules goes to port 65535 instead of 65353 and rule 100 of the outbound rules goes to port 65535 instead of 65000. The addresses stay the same.`},
		{"one way", []core.CanvasNACLRule{in(65353), out(65535)},
			"Rule 100 of the inbound rules stops at port 65353." + tail, "Extend rule 100 to port 65535",
			`In "Private", rule 100 of the inbound rules goes to port 65535 instead of 65353. It stays for 10.0.0.0/24.`},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := &sketch{t, readDesign(t, "acl-ports-too-low.json")}
			s.node("config-16").NACLRules = c.rules
			p := aclProblem(t, s.drawnDesign, "config-16")
			if p.Why != c.why {
				t.Errorf("it says %q, want %q", p.Why, c.why)
			}
			if p.Source == nil || !strings.HasSuffix(p.Source.URL, "/custom-network-acl.html") {
				t.Errorf("the page is %+v", p.Source)
			}
			if len(p.Fixes) != 1 || p.Fixes[0].Label != c.label || p.Fixes[0].Says != c.says {
				t.Fatalf("the repairs are %+v", p.Fixes)
			}
			after := &sketch{t, s.with(p.Fixes[0].Change)}
			if got, want := after.node("config-16").NACLRules, []core.CanvasNACLRule{in(65535), out(65535)}; !reflect.DeepEqual(got, want) {
				t.Errorf("the rules are %+v, want %+v", got, want)
			}
			if ch := p.Fixes[0].Change; len(ch.ReplaceNodes) != 1 || len(ch.AddNodes)+len(ch.AddEdges)+len(ch.RemoveEdges) > 0 {
				t.Errorf("it changes more than the network ACL: %+v", ch)
			}
			everythingWorks(t, "the design", after.drawnDesign)
		})
	}
}

// The message names the rule that stops the traffic, and what it lacks. The repair extends a rule only when nothing but
// its last ports is missing. It never widens addresses and never changes a deny rule, and what it adds comes into effect.
func TestNetworkACL_SaysWhatStopsTheTraffic(t *testing.T) {
	const any, vpc, server, other = "0.0.0.0/0", "10.0.0.0/16", "10.0.2.0/24", "10.0.3.0/24"
	in := func(number int, protocol string, from, to int, cidr, action string) core.CanvasNACLRule {
		return aclRule("ingress", number, protocol, from, to, cidr, action)
	}
	out := func(number int, protocol string, from, to int, cidr, action string) core.CanvasNACLRule {
		return aclRule("egress", number, protocol, from, to, cidr, action)
	}
	allIn, allOut := in(10, "-1", 0, 0, any, "allow"), out(10, "-1", 0, 0, any, "allow")
	const tail = " Replies use ports 1024 to 65535, so some of them are dropped."
	const none = "It doesn't let the replies through to Private A: they come back on ports 1024 to 65535, and a network ACL needs a rule for them too."
	for _, c := range []struct {
		name        string
		rules, want []core.CanvasNACLRule // of the database's subnet, before and after the repair
		why, label  string
	}{
		{"ports of a request", []core.CanvasNACLRule{in(100, "tcp", 1024, 5000, vpc, "allow"), allOut},
			[]core.CanvasNACLRule{in(100, "tcp", 1024, 5000, vpc, "allow"), allOut, in(110, "tcp", 5432, 5432, server, "allow")},
			"Rule 100 of the inbound rules stops at port 5000, so TCP 5432 from Private A is dropped.", "Let this traffic through"},
		{"one other port", []core.CanvasNACLRule{in(100, "tcp", 5423, 5423, vpc, "allow"), allOut},
			[]core.CanvasNACLRule{in(100, "tcp", 5423, 5423, vpc, "allow"), allOut, in(110, "tcp", 5432, 5432, server, "allow")},
			"Rule 100 of the inbound rules is only for port 5423, so TCP 5432 from Private A is dropped.", "Let this traffic through"},
		{"addresses", []core.CanvasNACLRule{in(100, "tcp", 5432, 5432, other, "allow"), allOut},
			[]core.CanvasNACLRule{in(100, "tcp", 5432, 5432, other, "allow"), allOut, in(110, "tcp", 5432, 5432, server, "allow")},
			"Rule 100 of the inbound rules is only for 10.0.3.0/24, so TCP 5432 from Private A is dropped.", "Let this traffic through"},
		{"a part of the addresses", []core.CanvasNACLRule{in(100, "tcp", 5432, 5432, "10.0.2.0/25", "allow"), allOut},
			[]core.CanvasNACLRule{in(100, "tcp", 5432, 5432, "10.0.2.0/25", "allow"), allOut, in(110, "tcp", 5432, 5432, server, "allow")},
			"Rule 100 of the inbound rules is only for 10.0.2.0/25, so TCP 5432 from 10.0.2.128/25 in Private A is dropped.", "Let this traffic through"},
		{"protocol", []core.CanvasNACLRule{in(100, "udp", 0, 65535, vpc, "allow"), allOut},
			[]core.CanvasNACLRule{in(100, "udp", 0, 65535, vpc, "allow"), allOut, in(110, "tcp", 5432, 5432, server, "allow")},
			"Rule 100 of the inbound rules is only for UDP, so TCP 5432 from Private A is dropped.", "Let this traffic through"},
		{"action", []core.CanvasNACLRule{in(90, "tcp", 5432, 5432, vpc, "deny"), in(100, "-1", 0, 0, any, "allow"), allOut},
			[]core.CanvasNACLRule{in(90, "tcp", 5432, 5432, vpc, "deny"), in(100, "-1", 0, 0, any, "allow"), allOut, in(89, "tcp", 5432, 5432, server, "allow")},
			"Rule 90 of the inbound rules denies TCP 5432 from Private A.", "Let this traffic through"},
		{"several rules that are for something else", []core.CanvasNACLRule{in(100, "tcp", 443, 443, vpc, "allow"), in(110, "tcp", 5432, 5432, other, "allow"), allOut},
			[]core.CanvasNACLRule{in(100, "tcp", 443, 443, vpc, "allow"), in(110, "tcp", 5432, 5432, other, "allow"), allOut, in(120, "tcp", 5432, 5432, server, "allow")},
			"It doesn't let TCP 5432 in from Private A.", "Let this traffic through"},

		{"first ports of the replies", []core.CanvasNACLRule{allIn, out(100, "tcp", 32768, 65535, vpc, "allow")},
			[]core.CanvasNACLRule{allIn, out(100, "tcp", 1024, 65535, vpc, "allow")},
			"Rule 100 of the outbound rules starts at port 32768." + tail, "Let rule 100 start at port 1024"},
		{"ports on both sides", []core.CanvasNACLRule{allIn, out(100, "tcp", 32768, 61000, vpc, "allow")},
			[]core.CanvasNACLRule{allIn, out(100, "tcp", 1024, 65535, vpc, "allow")},
			"Rule 100 of the outbound rules is only for ports 32768 to 61000." + tail, "Extend rule 100 from port 1024 to 65535"},
		{"a deny for everything behind it", []core.CanvasNACLRule{allIn, out(100, "tcp", 0, 65000, vpc, "allow"), out(200, "-1", 0, 0, any, "deny")},
			[]core.CanvasNACLRule{allIn, out(100, "tcp", 0, 65535, vpc, "allow"), out(200, "-1", 0, 0, any, "deny")},
			"Rule 100 of the outbound rules stops at port 65000." + tail, "Extend rule 100 to port 65535"},
		{"no rule for the replies", []core.CanvasNACLRule{allIn}, []core.CanvasNACLRule{allIn, out(10, "tcp", 1024, 65535, server, "allow")}, none, "Let the replies through"},
		// A rule for a service's own port is no rule for replies. To stretch it would open every port to everybody.
		{"a rule for one port", []core.CanvasNACLRule{allIn, out(100, "tcp", 8080, 8080, any, "allow")},
			[]core.CanvasNACLRule{allIn, out(100, "tcp", 8080, 8080, any, "allow"), out(110, "tcp", 1024, 65535, server, "allow")}, none, "Let the replies through"},
		{"a rule for a few ports", []core.CanvasNACLRule{allIn, out(100, "tcp", 3000, 3010, any, "allow")},
			[]core.CanvasNACLRule{allIn, out(100, "tcp", 3000, 3010, any, "allow"), out(110, "tcp", 1024, 65535, server, "allow")}, none, "Let the replies through"},
		{"addresses of the replies", []core.CanvasNACLRule{allIn, out(100, "tcp", 0, 65535, other, "allow")},
			[]core.CanvasNACLRule{allIn, out(100, "tcp", 0, 65535, other, "allow"), out(110, "tcp", 1024, 65535, server, "allow")},
			"Rule 100 of the outbound rules is only for 10.0.3.0/24, so replies to Private A are dropped.", "Let the replies through"},
		{"protocol of the replies", []core.CanvasNACLRule{allIn, out(100, "udp", 0, 65535, vpc, "allow")},
			[]core.CanvasNACLRule{allIn, out(100, "udp", 0, 65535, vpc, "allow"), out(110, "tcp", 1024, 65535, server, "allow")},
			"Rule 100 of the outbound rules is only for UDP, so replies to Private A are dropped.", "Let the replies through"},
		// Rule 50 denies a few ports on purpose, and keeps doing that. What is missing are the ports between the two.
		{"a deny for a few ports in front", []core.CanvasNACLRule{allIn, out(50, "tcp", 65400, 65535, vpc, "deny"), out(100, "tcp", 0, 65353, vpc, "allow")},
			[]core.CanvasNACLRule{allIn, out(50, "tcp", 65400, 65535, vpc, "deny"), out(100, "tcp", 0, 65535, vpc, "allow")},
			"Rule 100 of the outbound rules stops at port 65353." + tail, "Extend rule 100 to port 65535"},
		// To extend rule 100 would do nothing here: rule 50 is read first.
		{"a deny in front", []core.CanvasNACLRule{allIn, out(50, "tcp", 65000, 65535, vpc, "deny"), out(100, "tcp", 0, 64999, vpc, "allow")},
			[]core.CanvasNACLRule{allIn, out(50, "tcp", 65000, 65535, vpc, "deny"), out(100, "tcp", 0, 64999, vpc, "allow"), out(49, "tcp", 1024, 65535, server, "allow")},
			"Rule 50 of the outbound rules denies replies to Private A on ports 65000 to 65535." + tail, "Let the replies through"},
		{"a deny for everything in front", []core.CanvasNACLRule{allIn, out(100, "-1", 0, 0, any, "deny"), out(110, "tcp", 0, 65535, any, "allow")},
			[]core.CanvasNACLRule{allIn, out(100, "-1", 0, 0, any, "deny"), out(110, "tcp", 0, 65535, any, "allow"), out(99, "tcp", 1024, 65535, server, "allow")},
			"Rule 100 of the outbound rules denies replies to Private A.", "Let the replies through"},
		{"a gap in the middle", []core.CanvasNACLRule{allIn, out(90, "tcp", 1024, 5000, any, "allow"), out(100, "tcp", 49152, 65535, any, "allow")},
			[]core.CanvasNACLRule{allIn, out(90, "tcp", 1024, 5000, any, "allow"), out(100, "tcp", 1024, 65535, any, "allow")},
			"No outbound rule lets replies through on ports 5001 to 49151." + tail, "Let rule 100 start at port 1024"},
		{"most ports denied, and no rule for the others", []core.CanvasNACLRule{allIn, out(10, "tcp", 32768, 60999, any, "deny")},
			[]core.CanvasNACLRule{allIn, out(10, "tcp", 32768, 60999, any, "deny"), out(9, "tcp", 1024, 65535, server, "allow")}, none, "Let the replies through"},
		// And here it would let through what rule 200 is there to stop.
		{"a deny for a port behind it", []core.CanvasNACLRule{allIn, out(100, "tcp", 0, 65000, vpc, "allow"), out(200, "tcp", 65100, 65100, vpc, "deny")},
			[]core.CanvasNACLRule{allIn, out(100, "tcp", 0, 65000, vpc, "allow"), out(200, "tcp", 65100, 65100, vpc, "deny"), out(210, "tcp", 1024, 65535, server, "allow")},
			"Rule 100 of the outbound rules stops at port 65000." + tail, "Let the replies through"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := shop(t)
			s.add("acl", "aws_network_acl", nil, nil)
			s.node("acl").NACLRules = c.rules
			s.join(core.EdgeTypeDependsOn, "database-a", "acl")
			p := aclProblem(t, s.drawnDesign, "acl")
			if p.Why != c.why {
				t.Errorf("it says %q, want %q", p.Why, c.why)
			}
			if len(p.Fixes) != 1 || p.Fixes[0].Label != c.label {
				t.Fatalf("the repairs are %v, want %q", labels(p), c.label)
			}
			after := &sketch{t, s.with(p.Fixes[0].Change)}
			if got := after.node("acl").NACLRules; !reflect.DeepEqual(got, c.want) {
				t.Errorf("the rules are %+v, want %+v. It says %q", got, c.want, p.Fixes[0].Says)
			}
			everythingWorks(t, c.name, after.drawnDesign)
		})
	}
}

// Rules that let everything through together stop nothing, whichever of them is read first. A rule that denies one address is
// there for that address: it is no problem, and no repair undoes it.
func TestNetworkACL_WhatIsNoProblem(t *testing.T) {
	const any, vpc = "0.0.0.0/0", "10.0.0.0/16"
	in := func(number int, protocol string, from, to int, cidr, action string) core.CanvasNACLRule {
		return aclRule("ingress", number, protocol, from, to, cidr, action)
	}
	allIn, allOut := in(100, "-1", 0, 0, any, "allow"), aclRule("egress", 100, "-1", 0, 0, any, "allow")
	for _, c := range []struct {
		name  string
		rules []core.CanvasNACLRule
		works bool
	}{
		{"one address and then all of them", []core.CanvasNACLRule{in(100, "tcp", 5432, 5432, "10.0.2.10/32", "allow"), in(110, "tcp", 5432, 5432, vpc, "allow"), allOut}, true},
		{"everything from one address and then everything", []core.CanvasNACLRule{in(100, "-1", 0, 0, "10.0.2.10/32", "allow"), in(200, "-1", 0, 0, any, "allow"), allOut}, true},
		{"two halves", []core.CanvasNACLRule{in(100, "tcp", 5432, 5432, "10.0.2.0/25", "allow"), in(110, "tcp", 5432, 5432, "10.0.2.128/25", "allow"), allOut}, true},
		{"one port of the replies is denied", []core.CanvasNACLRule{allIn, aclRule("egress", 90, "tcp", 3389, 3389, any, "deny"), allOut}, true},
		{"one address is denied", []core.CanvasNACLRule{in(90, "-1", 0, 0, "10.0.2.66/32", "deny"), allIn, allOut}, false},
	} {
		s := shop(t)
		s.add("acl", "aws_network_acl", nil, nil)
		s.node("acl").NACLRules = c.rules
		s.join(core.EdgeTypeDependsOn, "database-a", "acl")
		if c.works {
			everythingWorks(t, c.name, s.drawnDesign)
			continue
		}
		if problems := problemsOf(t, s.drawnDesign).Problems; slices.ContainsFunc(problems, func(p core.DesignProblem) bool { return p.ID == "network_acl:acl" }) {
			t.Errorf("%s: it says %v", c.name, titles(problems))
		}
	}
}

// A rule that is added in front of one that denies takes the effect of that one away for this traffic, so the repair says so.
// What is denied for one address stays denied.
func TestNetworkACL_ARepairSaysWhatItUndoes(t *testing.T) {
	const any, vpc, server = "0.0.0.0/0", "10.0.0.0/16", "10.0.2.0/24"
	allOut := aclRule("egress", 100, "-1", 0, 0, any, "allow")
	const adds = `Adds 1 rule to "acl" for these subnets and ports only.`
	for _, c := range []struct {
		name  string
		rules []core.CanvasNACLRule
		added core.CanvasNACLRule
		says  string
	}{
		{"one deny", []core.CanvasNACLRule{aclRule("ingress", 90, "tcp", 5432, 5432, vpc, "deny"), allOut}, aclRule("ingress", 89, "tcp", 5432, 5432, server, "allow"),
			adds + " It comes before rule 90 of the inbound rules, which denies this traffic now, so that rule no longer stops it."},
		{"two", []core.CanvasNACLRule{aclRule("ingress", 90, "tcp", 5432, 5432, vpc, "deny"), aclRule("ingress", 95, "-1", 0, 0, "10.0.2.66/32", "deny"), allOut}, aclRule("ingress", 89, "tcp", 5432, 5432, server, "allow"),
			adds + " They come before rule 90 of the inbound rules and rule 95 of the inbound rules, which deny this traffic now, so those rules no longer stop it."},
		{"one address stays denied", []core.CanvasNACLRule{aclRule("ingress", 90, "-1", 0, 0, "10.0.2.66/32", "deny"), allOut}, aclRule("ingress", 100, "tcp", 5432, 5432, server, "allow"), adds},
	} {
		s := shop(t)
		s.add("acl", "aws_network_acl", nil, nil)
		s.node("acl").NACLRules = c.rules
		s.join(core.EdgeTypeDependsOn, "database-a", "acl")
		p := aclProblem(t, s.drawnDesign, "acl")
		if len(p.Fixes) != 1 || p.Fixes[0].Says != c.says {
			t.Errorf("%s: the repairs are %+v", c.name, p.Fixes)
			continue
		}
		after := &sketch{t, s.with(p.Fixes[0].Change)}
		if got, want := after.node("acl").NACLRules, append(slices.Clone(c.rules), c.added); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: the rules are %+v, want %+v", c.name, got, want)
		}
	}
}

// Two servers in one subnet need the same rule of the database's network ACL, so they get one and not two.
func TestNetworkACL_OneRuleForTheSameTraffic(t *testing.T) {
	s := shop(t)
	s.add("second", "aws_instance", []string{"private-a"}, []string{"private-group"}).calls("second", "orders")
	s.add("acl", "aws_network_acl", nil, nil)
	s.node("acl").NACLRules = []core.CanvasNACLRule{aclRule("ingress", 10, "tcp", 443, 443, "10.0.9.0/24", "allow")}
	s.join(core.EdgeTypeDependsOn, "database-a", "acl")
	p := aclProblem(t, s.drawnDesign, "acl")
	after := &sketch{t, s.with(p.Fixes[0].Change)}
	want := []core.CanvasNACLRule{aclRule("ingress", 10, "tcp", 443, 443, "10.0.9.0/24", "allow"), aclRule("ingress", 20, "tcp", 5432, 5432, "10.0.2.0/24", "allow"), aclRule("egress", 10, "tcp", 1024, 65535, "10.0.2.0/24", "allow")}
	if got := after.node("acl").NACLRules; !reflect.DeepEqual(got, want) || !strings.HasPrefix(p.Fixes[0].Says, "Adds 2 rules ") {
		t.Errorf("the rules are %+v, and it says %q", got, p.Fixes[0].Says)
	}
	everythingWorks(t, "with two servers", after.drawnDesign)
}

// One press does all of it when one rule falls short and another is missing, and it says both.
func TestNetworkACL_ExtendsOneRuleAndAddsAnother(t *testing.T) {
	s := shop(t)
	s.add("acl", "aws_network_acl", nil, nil)
	s.join(core.EdgeTypeDependsOn, "database-a", "acl")
	short, web := aclRule("egress", 100, "tcp", 0, 65000, "10.0.0.0/16", "allow"), aclRule("ingress", 7, "tcp", 443, 443, "0.0.0.0/0", "allow")
	s.node("acl").NACLRules = []core.CanvasNACLRule{short, web, aclRule("ingress", 8, "tcp", 80, 80, "0.0.0.0/0", "allow")}
	p := aclProblem(t, s.drawnDesign, "acl")
	if want := "It doesn't let TCP 5432 in from Private A. Rule 100 of the outbound rules stops at port 65000. Replies use ports 1024 to 65535, so some of them are dropped."; p.Why != want {
		t.Errorf("it says %q, want %q", p.Why, want)
	}
	if want := `In "acl", rule 100 of the outbound rules goes to port 65535 instead of 65000. It stays for 10.0.0.0/16. Adds 1 rule to "acl" for these subnets and ports only.`; len(p.Fixes) != 1 || p.Fixes[0].Label != "Let this traffic through" || p.Fixes[0].Says != want {
		t.Fatalf("the repairs are %+v", p.Fixes)
	}
	after := &sketch{t, s.with(p.Fixes[0].Change)}
	short.ToPort = 65535
	// The rules that are there keep their numbers: there is room behind them.
	want := []core.CanvasNACLRule{short, web, aclRule("ingress", 8, "tcp", 80, 80, "0.0.0.0/0", "allow"), aclRule("ingress", 10, "tcp", 5432, 5432, "10.0.2.0/24", "allow")}
	if got := after.node("acl").NACLRules; !reflect.DeepEqual(got, want) {
		t.Errorf("the rules are %+v, want %+v", got, want)
	}
	everythingWorks(t, "the shop", after.drawnDesign)
}

// A rule that is taken out because nobody can read it is replaced by what the connections need, and "the other rules stay
// as they are" holds for one that falls short too.
func TestNetworkACL_AnUnreadableRuleGoesAndTheOthersStay(t *testing.T) {
	s := shop(t)
	s.add("acl", "aws_network_acl", nil, nil)
	s.join(core.EdgeTypeDependsOn, "database-a", "acl")
	short := aclRule("egress", 100, "tcp", 0, 65000, "10.0.0.0/16", "allow")
	s.node("acl").NACLRules = []core.CanvasNACLRule{short, aclRule("ingress", 100, "tcp", 5432, 5432, "ten", "allow")}
	problems := problemsOf(t, s.drawnDesign).Problems
	i := slices.IndexFunc(problems, func(p core.DesignProblem) bool { return p.ID == "rule_unreadable:acl" })
	if i < 0 || len(problems[i].Fixes) != 1 || !strings.HasSuffix(problems[i].Fixes[0].Says, " The other rules stay as they are.") {
		t.Fatalf("got %+v", problems)
	}
	after := &sketch{t, s.with(problems[i].Fixes[0].Change)}
	if got := after.node("acl").NACLRules; got[0] != short {
		t.Errorf("rule 100 of the outbound rules is now %+v", got[0])
	}
	everythingWorks(t, "the shop", after.drawnDesign)
}

// A network ACL nobody has written rules for denies everything as it is drawn. It is never read as one that lets all through.
func TestNetworkACL_WithoutRules(t *testing.T) {
	s := shop(t)
	s.add("acl", "aws_network_acl", nil, nil)
	s.join(core.EdgeTypeDependsOn, "database-a", "acl")
	p := aclProblem(t, s.drawnDesign, "acl")
	if p.Title != `The network ACL "acl" has no rules yet` || p.Why != "AWS denies everything that no rule allows, so it stops 1 connection." || p.Level != core.ProblemMustFix || len(p.Fixes) != 1 {
		t.Fatalf("got %+v", p)
	}
	unknown := 0
	for _, c := range checkDrawn(t, s.drawnDesign).Connections {
		if c.Status == core.HopNetworkNotChecked && strings.Contains(c.Reason, "it has no rules in the design yet") {
			unknown++
		}
	}
	if unknown != 1 {
		t.Errorf("%d connections are not checked because of the rules, want the one to the database", unknown)
	}
	after := &sketch{t, s.with(p.Fixes[0].Change)}
	want := []core.CanvasNACLRule{aclRule("ingress", 10, "tcp", 5432, 5432, "10.0.2.0/24", "allow"), aclRule("egress", 10, "tcp", 1024, 65535, "10.0.2.0/24", "allow")}
	if got := after.node("acl").NACLRules; !reflect.DeepEqual(got, want) {
		t.Errorf("the rules are %+v, want %+v", got, want)
	}
	everythingWorks(t, "with its rules", after.drawnDesign)
}

// AWS takes a number once in each direction. The repair keeps the order the rules stand in.
func TestNetworkACL_ANumberUsedTwice(t *testing.T) {
	const any = "0.0.0.0/0"
	allIn, allow, deny := aclRule("ingress", 100, "-1", 0, 0, any, "allow"), aclRule("egress", 100, "tcp", 1024, 65535, any, "allow"), aclRule("egress", 100, "tcp", 1024, 65535, any, "deny")
	s := shop(t)
	s.add("acl", "aws_network_acl", nil, nil)
	s.join(core.EdgeTypeDependsOn, "database-a", "acl")
	s.node("acl").NACLRules = []core.CanvasNACLRule{allIn, allow, deny, aclRule("egress", 101, "udp", 53, 53, any, "allow")}
	problems := problemsOf(t, s.drawnDesign)
	i := slices.IndexFunc(problems.Problems, func(p core.DesignProblem) bool { return p.ID == "rule_unreadable:acl" })
	if i < 0 {
		t.Fatalf("nothing is said: %v", titles(problems.Problems))
	}
	p := problems.Problems[i]
	if p.Why != "Two outbound rules have the number 100." || p.Source == nil || !strings.HasSuffix(p.Source.URL, "/create-network-acl.html") || problems.FixAll != nil || len(p.Fixes) != 1 {
		t.Fatalf("got %+v", p)
	}
	if want := "Rule 100 (deny TCP 1024-65535 out to 0.0.0.0/0) gets the number 101. Rule 101 (allow UDP 53 out to 0.0.0.0/0) gets the number 102. The other rules stay as they are."; p.Fixes[0].Says != want {
		t.Errorf("it says %q", p.Fixes[0].Says)
	}
	deny.Number = 101
	if got := (&sketch{t, s.with(p.Fixes[0].Change)}).node("acl").NACLRules; !reflect.DeepEqual(got, []core.CanvasNACLRule{allIn, allow, deny, aclRule("egress", 102, "udp", 53, 53, any, "allow")}) {
		t.Errorf("the rules are %+v", got)
	}
}

// A security group somebody uses in two VPCs stops the local build before it starts, with the names of both.
func TestGateLocalDesign_AGroupUsedInTwoVPCs(t *testing.T) {
	s := shop(t)
	s.add("office", "aws_vpc", nil, nil)
	s.node("office").CIDRBlock = "10.9.0.0/16"
	s.add("office-a", "aws_subnet", []string{"office"}, nil)
	s.node("office-a").CIDRBlock, s.node("office-a").AvailabilityZone = "10.9.1.0/24", "eu-west-1a"
	s.add("desk", "aws_instance", []string{"office-a"}, []string{"private-group"})
	problems, _, err := server.GateLocalDesign(s.Canvas)
	if err != nil || len(problems) != 1 {
		t.Fatalf("got %+v, %v", problems, err)
	}
	p := problems[0]
	if p.NodeID != "private-group" || !strings.HasPrefix(p.Text, "It is used in more than one VPC: ") || !strings.Contains(p.Text, "office") || strings.Contains(p.Text, "choose this security group there") {
		t.Errorf("got %+v", p)
	}
	alone, _, err := server.GateLocalDesign(shop(t).Canvas)
	if err != nil || len(alone) > 0 {
		t.Errorf("the shop: %+v, %v", alone, err)
	}
}
