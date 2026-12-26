package server_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/server"
)

func hintsFor(t *testing.T, rules ...core.CanvasNACLRule) (*sketch, []core.RuleHint) {
	t.Helper()
	s := shop(t)
	s.add("acl", "aws_network_acl", nil, nil)
	s.node("acl").NACLRules = rules
	return s, deriveOK(t, server.DeriveRequest{Canvas: s.Canvas, Workload: &s.Workload}, nil).RuleHints
}

// A range that is for all ports, or for all that replies use, and ends just before the last one is most often a slip. The
// question is asked, and nothing is a problem because of it.
func TestRuleHints_ALastPortCloseTo65535(t *testing.T) {
	const vpc = "10.0.0.0/16"
	for _, c := range []struct {
		from, to int
		protocol string
		hint     bool
	}{
		{0, 65353, "tcp", true}, {0, 65335, "tcp", true}, {0, 65355, "tcp", true}, {0, 65000, "tcp", true}, {1024, 65534, "tcp", true}, {1024, 60000, "udp", true}, {0, 65353, "6", true},
		{0, 65535, "tcp", false}, {1024, 65535, "tcp", false}, {0, 59999, "tcp", false}, {0, 6553, "tcp", false}, {32768, 61000, "tcp", false}, {8080, 65000, "tcp", false},
		{0, 65353, "-1", false}, {0, 65353, "icmp", false},
	} {
		for _, action := range []string{"allow", "deny"} {
			typed := aclRule("ingress", 100, c.protocol, c.from, c.to, vpc, action)
			first := aclRule("egress", 10, "-1", 0, 0, "0.0.0.0/0", "allow")
			s, hints := hintsFor(t, first, typed)
			if !c.hint || action == "deny" { // to deny up to 65535 would stop more, which nobody asked for
				if len(hints) > 0 {
					t.Errorf("%s %d-%d: %+v, want nothing", c.protocol, c.from, c.to, hints)
				}
				continue
			}
			if len(hints) != 1 {
				t.Errorf("%s %d-%d: %d hints, want one", c.protocol, c.from, c.to, len(hints))
				continue
			}
			h := hints[0]
			if h.NodeID != "acl" || h.Rule != 1 || h.Field != core.FieldToPort || h.Says != "Did you mean 65535?" || h.Fix == nil || h.Fix.Label != "Use 65535" || !strings.HasPrefix(h.Fix.Says, `In "acl", rule 100 of the inbound rules goes to port 65535 instead of `) {
				t.Errorf("%s %d-%d: %+v", c.protocol, c.from, c.to, h)
				continue
			}
			if h.Source == nil || h.Provenance.Kind != core.KindDerived {
				t.Errorf("no page or no provenance: %+v", h)
			}
			typed.ToPort = 65535
			after := &sketch{t, s.with(h.Fix.Change)}
			if got := after.node("acl").NACLRules; !reflect.DeepEqual(got, []core.CanvasNACLRule{first, typed}) {
				t.Errorf("the rules are %+v", got)
			}
			if ch := h.Fix.Change; len(ch.ReplaceNodes) != 1 || len(ch.AddNodes)+len(ch.AddEdges)+len(ch.RemoveEdges) > 0 {
				t.Errorf("it changes more than the rule: %+v", ch)
			}
		}
	}
}

// A second rule that starts where the first one ends shows that the end was meant.
func TestRuleHints_TheRestIsInAnotherRule(t *testing.T) {
	first := aclRule("egress", 100, "tcp", 0, 65000, "0.0.0.0/0", "allow")
	if _, hints := hintsFor(t, first, aclRule("egress", 110, "tcp", 65001, 65535, "0.0.0.0/0", "allow")); len(hints) > 0 {
		t.Errorf("%+v, want nothing", hints)
	}
	if _, hints := hintsFor(t, first, aclRule("ingress", 110, "tcp", 65001, 65535, "0.0.0.0/0", "allow")); len(hints) != 1 {
		t.Errorf("%+v, want the question: the other rule is for the other direction", hints)
	}
}

// What is wrong with an address range is said at its field. The range that is meant is offered when there is only one.
func TestRuleHints_AnAddressRangeNobodyCanRead(t *testing.T) {
	for _, c := range []struct{ typed, says, meant string }{
		{"0.0.0/0", `An address has four numbers, and 0.0.0/0 has three. Did you mean 0.0.0.0/0?`, "0.0.0.0/0"},
		{"0/0", `An address has four numbers, and 0/0 has one. Did you mean 0.0.0.0/0?`, "0.0.0.0/0"},
		{"10.0.0/24", `An address has four numbers, and 10.0.0/24 has three. Did you mean 10.0.0.0/24?`, "10.0.0.0/24"},
		{"10.0/16", `An address has four numbers, and 10.0/16 has two. Did you mean 10.0.0.0/16?`, "10.0.0.0/16"},
		{"0.0.0.0", `A range ends with a slash and a length, such as /24. Did you mean 0.0.0.0/0?`, "0.0.0.0/0"},
		{" 0.0.0/0 ", `An address has four numbers, and 0.0.0/0 has three. Did you mean 0.0.0.0/0?`, "0.0.0.0/0"},
		// The number that is missing decides which addresses these are for, so nobody can say what is meant.
		{"10.0/24", `An address has four numbers, and 10.0/24 has two.`, ""},
		{"10.0.0.0", `A range ends with a slash and a length, such as /24.`, ""},
		{"10.0.0.0/33", `The length after the slash goes from 0 to 32.`, ""},
		{"10.0.0.0/", `A range ends with a slash and a length, such as /24.`, ""},
		{"10.0.300.0/24", `Each number of an address goes from 0 to 255.`, ""},
		{"10.0.0.0.0/24", `An address has four numbers, and 10.0.0.0.0/24 has five.`, ""},
		{"10..0.0/24", `10..0.0/24 is not an address range. One looks like 10.0.0.0/24.`, ""},
		{"ten", `ten is not an address range. One looks like 10.0.0.0/24.`, ""},
		{"", "", ""}, {"0.0.0.0/0", "", ""}, {" 10.0.0.0/16", "", ""}, {"10.0.0.9/24", "", ""}, {"::/0", "", ""},
	} {
		s, hints := hintsFor(t, aclRule("ingress", 100, "tcp", 443, 443, c.typed, "allow"))
		if c.says == "" {
			if len(hints) > 0 {
				t.Errorf("%q: %+v, want nothing", c.typed, hints)
			}
			continue
		}
		if len(hints) != 1 || hints[0].Field != core.FieldCIDRBlock || hints[0].Typed != strings.TrimSpace(c.typed) || hints[0].Says != c.says || (hints[0].Fix != nil) != (c.meant != "") || hints[0].Source == nil {
			t.Errorf("%q: %+v, want %q", c.typed, hints, c.says)
			continue
		}
		if c.meant == "" {
			continue
		}
		f := hints[0].Fix
		if f.Label != "Use "+c.meant || f.Says != `In "acl", rule 100 of the inbound rules is for `+c.meant+"." {
			t.Errorf("%q: %q, %q", c.typed, f.Label, f.Says)
		}
		after := &sketch{t, s.with(f.Change)}
		if got := after.node("acl").NACLRules; !reflect.DeepEqual(got, []core.CanvasNACLRule{aclRule("ingress", 100, "tcp", 443, 443, c.meant, "allow")}) {
			t.Errorf("%q: the rules are %+v", c.typed, got)
		}
		// The problem that is listed for the rule has the same repair. It used to take the rule out.
		problems := problemsOf(t, s.drawnDesign).Problems
		i := slices.IndexFunc(problems, func(p core.DesignProblem) bool { return p.ID == "rule_unreadable:acl" })
		if i < 0 || len(problems[i].Fixes) != 1 || !sameList(problems[i].Fixes[0].Change, f.Change) || !strings.Contains(problems[i].Fixes[0].Says, "Rule 100 is for "+c.meant+".") {
			t.Errorf("%q: the problem offers %+v", c.typed, problems)
		}
	}
}

// The rules somebody drew: both ends are asked about, in the order of the fields, and twice the same.
func TestRuleHints_OfTheDrawnDesign(t *testing.T) {
	d := readDesign(t, "acl-ports-too-low.json")
	hints := problemsOf(t, d).RuleHints
	if len(hints) != 2 || hints[0].NodeID != "config-16" || hints[0].Typed != "65353" || hints[1].Rule != 1 || hints[1].Typed != "65000" {
		t.Fatalf("got %+v", hints)
	}
	first, _ := json.Marshal(hints)
	if again, _ := json.Marshal(problemsOf(t, d).RuleHints); string(first) != string(again) {
		t.Error("the same design has other hints the second time")
	}
	if none := problemsOf(t, shop(t).drawnDesign).RuleHints; none == nil || len(none) > 0 {
		t.Errorf("a design without a network ACL: %+v, want an empty list", none)
	}
}
