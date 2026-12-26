package core_test

import (
	"encoding/json"
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

// rulesDesign is an instance and a database in two subnets of one VPC. The database's subnet has the network ACL rules
// given, and its security group the inbound rule given.
func rulesDesign(t *testing.T, acl []map[string]any, sg map[string]any) *core.IR {
	t.Helper()
	known := core.ResolutionKnown
	node := func(id string, typ core.NodeType, raw map[string]any) core.Node {
		return core.Node{ID: id, Type: typ, Resolution: known, RawAttributes: raw}
	}
	edge := func(typ core.EdgeType, from, to string) core.Edge {
		return core.Edge{ID: from + "-" + to, Type: typ, From: from, To: to, Resolution: known}
	}
	ir := &core.IR{
		Nodes: []core.Node{
			node("vpc", core.NodeTypeNetworkBoundary, map[string]any{"network_role": "vpc", "cidr_block": "10.0.0.0/16"}),
			node("subnet-a", core.NodeTypeNetworkBoundary, map[string]any{"network_role": "subnet", "cidr_block": "10.0.1.0/24"}),
			node("subnet-b", core.NodeTypeNetworkBoundary, map[string]any{"network_role": "subnet", "cidr_block": "10.0.2.0/24"}),
			node("acl", core.NodeTypeNetworkBoundary, map[string]any{"nacl_rules": acl}),
			node("sg-app", core.NodeTypeNetworkBoundary, map[string]any{"security_group_rules": []map[string]any{
				{"direction": "egress", "protocol": "-1", "cidr_blocks": []any{"0.0.0.0/0"}},
			}}),
			node("sg-db", core.NodeTypeNetworkBoundary, map[string]any{"security_group_rules": []map[string]any{sg}}),
			node("app", core.NodeTypeCompute, map[string]any{"capability_level": string(core.CapabilityRequestSimulation)}),
			node("db", core.NodeTypeManagedDatabase, map[string]any{"capability_level": string(core.CapabilityRequestSimulation)}),
		},
		Edges: []core.Edge{
			edge(core.EdgeTypeContainedIn, "subnet-a", "vpc"), edge(core.EdgeTypeContainedIn, "subnet-b", "vpc"),
			edge(core.EdgeTypeContainedIn, "app", "subnet-a"), edge(core.EdgeTypeContainedIn, "db", "subnet-b"),
			edge(core.EdgeTypeDependsOn, "subnet-b", "acl"),
			edge(core.EdgeTypeDependsOn, "app", "sg-app"), edge(core.EdgeTypeDependsOn, "db", "sg-db"),
		},
	}
	// A stored version is read back from JSON: the answers must be the same.
	raw, err := json.Marshal(ir)
	if err != nil {
		t.Fatal(err)
	}
	var stored core.IR
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	return &stored
}

func aclRule(changes map[string]any) map[string]any {
	r := map[string]any{"number": 10, "direction": "ingress", "protocol": "tcp", "from_port": 5432, "to_port": 5432, "cidr": "0.0.0.0/0", "allow": false}
	return changed(r, changes)
}

func sgRule(changes map[string]any) map[string]any {
	return changed(map[string]any{"direction": "ingress", "protocol": "tcp", "from_port": 5432, "to_port": 5432, "source_security_group": "sg-app"}, changes)
}

// changed sets the values given; nil takes one out.
func changed(r, changes map[string]any) map[string]any {
	for k, v := range changes {
		if v == nil {
			delete(r, k)
			continue
		}
		r[k] = v
	}
	return r
}

func answerOf(tr core.Trace) (answer, reason string) {
	last := tr.Steps[len(tr.Steps)-1]
	if last.Decision == core.TraceNotAssessable {
		return "could not check", last.Reason
	}
	if tr.Allowed {
		return "works", ""
	}
	return "blocked", last.Reason
}

func allowAll() []map[string]any {
	return []map[string]any{
		{"number": 100, "direction": "ingress", "protocol": "-1", "cidr": "0.0.0.0/0", "allow": true},
		{"number": 100, "direction": "egress", "protocol": "-1", "cidr": "0.0.0.0/0", "allow": true},
	}
}

// A rule may write its protocol as a number, in capitals or as "all", and Terraform converts a number written as text
// ("Terraform automatically converts number and bool values to strings when needed. It also converts strings to
// numbers", developer.hashicorp.com/terraform/language/expressions/types). AWS: "The IP protocol name (tcp, udp, icmp,
// icmpv6) or number (see Protocol Numbers). Use -1 to specify all protocols." (EC2 API, IpPermission.) "A value of "-1"
// means all protocols. If you specify "-1" or a protocol number other than "6" (TCP), "17" (UDP), or "1" (ICMP), traffic
// on all ports is allowed" (EC2 API, CreateNetworkAclEntry.) All fetched 2026-12-25.
func TestRules_TheSameRuleInAnotherSpellingGivesTheSameAnswer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		changes map[string]any
	}{
		{"tcp", nil},
		{"6", map[string]any{"protocol": "6"}},
		{"6 as a number", map[string]any{"protocol": 6}},
		{"TCP", map[string]any{"protocol": "TCP"}},
		{"-1", map[string]any{"protocol": "-1", "from_port": 0, "to_port": 0}},
		{"-1 as a number", map[string]any{"protocol": -1, "from_port": 0, "to_port": 0}},
		{"all", map[string]any{"protocol": "all", "from_port": nil, "to_port": nil}},
		{"ports as text", map[string]any{"from_port": "5432", "to_port": "5432"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deny := append([]map[string]any{aclRule(tc.changes)}, allowAll()...)
			if got, why := answerOf(openservices.BuildTrace(rulesDesign(t, deny, sgRule(nil)), "app", "db", "", "tcp", 5432)); got != "blocked" {
				t.Errorf("a network ACL that denies it: %s (%s), want blocked", got, why)
			}
			if got, why := answerOf(openservices.BuildTrace(rulesDesign(t, allowAll(), sgRule(tc.changes)), "app", "db", "", "tcp", 5432)); got != "works" {
				t.Errorf("a security group that allows it: %s (%s), want works", got, why)
			}
		})
	}
	t.Run("another protocol does not count", func(t *testing.T) {
		for _, p := range []any{"17", "udp", "47", 1, "icmp", "icmpv6"} {
			deny := append([]map[string]any{aclRule(map[string]any{"protocol": p})}, allowAll()...)
			if got, why := answerOf(openservices.BuildTrace(rulesDesign(t, deny, sgRule(nil)), "app", "db", "", "tcp", 5432)); got != "works" {
				t.Errorf("network ACL denies %v: %s (%s), want works", p, got, why)
			}
			if got, why := answerOf(openservices.BuildTrace(rulesDesign(t, allowAll(), sgRule(map[string]any{"protocol": p})), "app", "db", "", "tcp", 5432)); got != "blocked" {
				t.Errorf("security group allows %v: %s (%s), want blocked", p, got, why)
			}
		}
	})
	t.Run("rule numbers as text keep their order", func(t *testing.T) {
		acl := append(allowAll(), aclRule(map[string]any{"number": "10"}))
		acl[0]["number"] = "100"
		if got, why := answerOf(openservices.BuildTrace(rulesDesign(t, acl, sgRule(nil)), "app", "db", "", "tcp", 5432)); got != "blocked" || !strings.Contains(why, "rule 10 ") {
			t.Errorf("%s (%s), want blocked by rule 10", got, why)
		}
	})
}

// A rule Preflight cannot read is no reason to call a path open or closed, and the answer says which rule it is.
// AWS: "For tcp, udp, and icmp, you must specify a port range." (EC2 API, IpPermission); a network ACL rule's range is
// "Required if specifying protocol 6 (TCP) or 17 (UDP)" (CreateNetworkAclEntry). Both fetched 2026-12-25.
func TestRules_ARuleThatCannotBeReadIsNeverIgnored(t *testing.T) {
	for _, tc := range []struct {
		name, says string
		changes    map[string]any
	}{
		{"unknown protocol", `the protocol "foo"`, map[string]any{"protocol": "foo"}},
		{"no protocol", "no protocol", map[string]any{"protocol": nil}},
		{"empty protocol", "no protocol", map[string]any{"protocol": ""}},
		{"no ports", "no ports", map[string]any{"from_port": nil, "to_port": nil}},
		{"only a first port", "no last port", map[string]any{"to_port": nil}},
		{"ports the wrong way round", "after its last port", map[string]any{"from_port": 6000, "to_port": 5000}},
		{"a port that is no number", `"https"`, map[string]any{"from_port": "https"}},
		{"a port that does not exist", "70000", map[string]any{"to_port": 70000}},
		{"another direction", `"inbound"`, map[string]any{"direction": "inbound"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			acl := append([]map[string]any{aclRule(tc.changes)}, allowAll()...)
			if got, why := answerOf(openservices.BuildTrace(rulesDesign(t, acl, sgRule(nil)), "app", "db", "", "tcp", 5432)); got != "could not check" || !strings.Contains(why, tc.says) || !strings.Contains(why, "acl") {
				t.Errorf("network ACL: %s (%s), want could not check, naming %s", got, why, tc.says)
			}
			if got, why := answerOf(openservices.BuildTrace(rulesDesign(t, allowAll(), sgRule(tc.changes)), "app", "db", "", "tcp", 5432)); got != "could not check" || !strings.Contains(why, tc.says) || !strings.Contains(why, "sg-db") {
				t.Errorf("security group: %s (%s), want could not check, naming %s", got, why, tc.says)
			}
		})
	}
	for name, tc := range map[string]struct {
		says    string
		changes map[string]any
	}{
		"address range": {`"10.0.0"`, map[string]any{"cidr": "10.0.0"}},
		"no range":      {"no address range", map[string]any{"cidr": nil}},
		"no number":     {"no number", map[string]any{"number": nil}},
		"no action":     {"allow or deny", map[string]any{"allow": nil}},
	} {
		t.Run("network ACL "+name, func(t *testing.T) {
			acl := append([]map[string]any{aclRule(tc.changes)}, allowAll()...)
			if got, why := answerOf(openservices.BuildTrace(rulesDesign(t, acl, sgRule(nil)), "app", "db", "", "tcp", 5432)); got != "could not check" || !strings.Contains(why, tc.says) {
				t.Errorf("%s (%s), want could not check, naming %s", got, why, tc.says)
			}
		})
	}
	for name, tc := range map[string]struct {
		says    string
		changes map[string]any
	}{
		"address range": {`"10.0.0"`, map[string]any{"source_security_group": nil, "cidr_blocks": []any{"10.0.0"}}},
		"no source":     {"no source", map[string]any{"source_security_group": nil}},
	} {
		t.Run("security group "+name, func(t *testing.T) {
			if got, why := answerOf(openservices.BuildTrace(rulesDesign(t, allowAll(), sgRule(tc.changes)), "app", "db", "", "tcp", 5432)); got != "could not check" || !strings.Contains(why, tc.says) {
				t.Errorf("%s (%s), want could not check, naming %s", got, why, tc.says)
			}
		})
	}
}

// A fault with a rule nobody can read changed nothing, and the answer then said that every journey still works.
func TestSimulate_ARuleChangeThatCannotBeReadIsNotSimulated(t *testing.T) {
	ir := rulesDesign(t, allowAll(), sgRule(nil))
	deny := core.NACLRule{Number: 1, Direction: "ingress", Protocol: "-1", CIDR: "0.0.0.0/0"}
	run := func(f core.Fault) core.SimulateResponse {
		t.Helper()
		return openservices.Simulate(ir, core.Workload{}, []core.Fault{f}, core.NewProvenance(core.KindDerived, "test"))
	}
	for says, change := range map[string]func(*core.NACLRule){
		`"inbound"`:        func(r *core.NACLRule) { r.Direction = "inbound" },
		`"foo"`:            func(r *core.NACLRule) { r.Protocol = "foo" },
		"no protocol":      func(r *core.NACLRule) { r.Protocol = "" },
		"no ports":         func(r *core.NACLRule) { r.Protocol = "tcp" },
		`"10.0.0"`:         func(r *core.NACLRule) { r.CIDR = "10.0.0" },
		"no address range": func(r *core.NACLRule) { r.CIDR = "" },
		"number 0":         func(r *core.NACLRule) { r.Number = 0 },
		"number 40000":     func(r *core.NACLRule) { r.Number = 40000 },
	} {
		rule := deny
		change(&rule)
		got := run(core.Fault{Type: "nacl_rule_change", Target: "acl", NACLRuleAdd: &rule})
		if got.Verdict.State != core.AssessmentStateNotAssessable || !strings.Contains(got.Verdict.Reason, says) {
			t.Errorf("network ACL rule %+v: %s (%s), want not assessable, naming %s", rule, got.Verdict.State, got.Verdict.Reason, says)
		}
	}
	allow := core.SGRule{Direction: "ingress", Protocol: "tcp", FromPort: 443, ToPort: 443, CIDRs: []string{"0.0.0.0/0"}}
	for says, change := range map[string]func(*core.SGRule){
		`"in"`: func(r *core.SGRule) { r.Direction = "in" }, `"foo"`: func(r *core.SGRule) { r.Protocol = "foo" },
		"no source": func(r *core.SGRule) { r.CIDRs = nil }, `"x"`: func(r *core.SGRule) { r.CIDRs = []string{"x"} },
	} {
		rule := allow
		change(&rule)
		got := run(core.Fault{Type: "sg_rule_change", Target: "sg-db", SGRuleAdd: &rule})
		if got.Verdict.State != core.AssessmentStateNotAssessable || !strings.Contains(got.Verdict.Reason, says) {
			t.Errorf("security group rule %+v: %s (%s), want not assessable, naming %s", rule, got.Verdict.State, got.Verdict.Reason, says)
		}
	}
	// The same rule in another spelling is the rule of the design.
	remove := core.SGRule{Direction: "ingress", Protocol: "6", FromPort: 5432, ToPort: 5432, SourceSG: "sg-app"}
	if got := run(core.Fault{Type: "sg_rule_change", Target: "sg-db", SGRuleRemove: &remove}); got.Verdict.State == core.AssessmentStateNotAssessable && strings.Contains(got.Verdict.Reason, "exactly this rule") {
		t.Errorf("the rule written with the protocol number is not found: %s", got.Verdict.Reason)
	}
}

// A subnet or VPC whose address range cannot be read says nothing about which rules its traffic matches: that is not a
// blocked path, and the answer names the range to correct.
func TestTrace_AnAddressRangeThatCannotBeReadIsNeverABlockedPath(t *testing.T) {
	narrow := []map[string]any{
		{"number": 100, "direction": "ingress", "protocol": "-1", "cidr": "10.0.0.0/16", "allow": true},
		{"number": 100, "direction": "egress", "protocol": "-1", "cidr": "10.0.0.0/16", "allow": true},
	}
	for id, cidr := range map[string]string{"subnet-a": "hello", "subnet-b": "10.0.2.0", "vpc": "10.0.0.0/99"} {
		for name, acl := range map[string][]map[string]any{"every address": allowAll(), "the VPC's addresses": narrow} {
			ir := rulesDesign(t, acl, sgRule(nil))
			setAttr(ir, id, "cidr_block", cidr)
			got, why := answerOf(openservices.BuildTrace(ir, "app", "db", "", "tcp", 5432))
			if got != "could not check" || !strings.Contains(why, id) || !strings.Contains(why, `"`+cidr+`"`) {
				t.Errorf("%s is %q, rules for %s: %s (%s), want could not check, naming both", id, cidr, name, got, why)
			}
		}
	}
	// The ranges as they should be: both rules let it through.
	for _, acl := range [][]map[string]any{allowAll(), narrow} {
		if got, why := answerOf(openservices.BuildTrace(rulesDesign(t, acl, sgRule(nil)), "app", "db", "", "tcp", 5432)); got != "works" {
			t.Errorf("readable ranges: %s (%s), want works", got, why)
		}
	}
}

// A subnet outside the range its VPC states may be in a second range, which AWS allows and a design cannot always say. So
// it is never a blocked path and never a path that works: the answer names both ranges.
func TestTrace_ASubnetOutsideTheRangeOfItsVPC(t *testing.T) {
	answer := func(edit func(*core.IR)) (string, string) {
		ir := rulesDesign(t, allowAll(), sgRule(nil))
		edit(ir)
		return answerOf(openservices.BuildTrace(ir, "app", "db", "", "tcp", 5432))
	}
	for name, cidr := range map[string]string{"another network": "10.9.1.0/24", "larger than the VPC": "10.0.0.0/8", "next to it": "10.1.0.0/24"} {
		got, why := answer(func(ir *core.IR) { setAttr(ir, "subnet-b", "cidr_block", cidr) })
		if got != "could not check" || !strings.Contains(why, "fix the address range of subnet-b first: "+cidr) || !strings.Contains(why, "10.0.0.0/16") || !strings.Contains(why, "second range") {
			t.Errorf("%s: %s (%s), want could not check, naming both ranges", name, got, why)
		}
	}
	for name, edit := range map[string]func(*core.IR){
		"the same range as the VPC": func(ir *core.IR) { // the other one states none: two of that size would overlap
			setAttr(ir, "vpc", "cidr_block", "10.0.2.0/24")
			setAttr(ir, "subnet-a", "cidr_block", nil)
		},
		"a VPC with no range": func(ir *core.IR) { setAttr(ir, "vpc", "cidr_block", nil) },
		"a VPC that may have more ranges": func(ir *core.IR) {
			setAttr(ir, "subnet-b", "cidr_block", "10.9.1.0/24")
			setAttr(ir, "vpc", core.MoreRangesAttr, []string{"extra"})
		},
	} {
		if got, why := answer(edit); got != "works" {
			t.Errorf("%s: %s (%s), want works", name, got, why)
		}
	}
}

// Two subnets of one VPC cannot share addresses, and until that is put right no rule is blamed for anything.
func TestTrace_SubnetsThatOverlap(t *testing.T) {
	for name, group := range map[string]map[string]any{"open": sgRule(nil), "closed": sgRule(map[string]any{"from_port": 1, "to_port": 1})} {
		ir := rulesDesign(t, allowAll(), group)
		setAttr(ir, "subnet-b", "cidr_block", "10.0.1.128/25")
		got, why := answerOf(openservices.BuildTrace(ir, "app", "db", "", "tcp", 5432))
		if got != "could not check" || !strings.Contains(why, "fix the address range of subnet-a first: 10.0.1.0/24 overlaps subnet-b, which has 10.0.1.128/25") {
			t.Errorf("with the security group %s: %s (%s), want could not check, naming both ranges", name, got, why)
		}
	}
}

// The same question for a call that leaves the subnet for an address outside the VPC. The range comes before the rules, so
// a closed security group is only blamed once the range is right.
func TestTrace_ASubnetOutsideTheRangeOfItsVPC_OnTheWayOut(t *testing.T) {
	cat := realCatalogue(t)
	const app = "aws_instance.app"
	table := core.Hop{From: app, To: "aws_dynamodb_table.orders", Edge: core.EdgeTypeReadsWrites, Protocol: "tcp", Port: 443}
	internet := core.Hop{From: app, To: core.JourneyInternetSentinel, Protocol: "tcp", Port: 443}
	for _, c := range []struct {
		name  string
		hop   core.Hop
		group string
		want  core.NetworkAnswer
	}{
		{"to a service of the provider", table, "open", core.NetworkCouldNotCheck},
		{"to a service of the provider, with a closed security group", table, "closed", core.NetworkCouldNotCheck},
		{"to the internet", internet, "open", core.NetworkCouldNotCheck},
		{"to the internet, with a closed security group", internet, "closed", core.NetworkCouldNotCheck},
	} {
		ir := entryIR(t, entry{"ROUTE_A": routeToNAT, "APP_GROUP": c.group, "EXTRA": appTable + closedGroup})
		setAttr(ir, "aws_subnet.a", "cidr_block", "10.9.1.0/24")
		got := core.CheckHop(ir, cat, c.hop)
		if got.Network != c.want || strings.Contains(got.NetworkReason, "second range") != (c.want == core.NetworkCouldNotCheck) {
			t.Errorf("%s: %s (%s), want %s", c.name, got.Network, got.NetworkReason, c.want)
		}
	}
}

// Traffic to the internet also crosses the subnet the NAT gateway is in.
func TestTrace_TheSubnetOfANATGatewayOutsideTheRangeOfItsVPC(t *testing.T) {
	cat := realCatalogue(t)
	for name, c := range map[string]struct {
		over entry
		want core.NetworkAnswer
	}{
		"lets it through": {entry{"ROUTE_A": routeToNAT, "ROUTE_EDGE": routeToIGW}, core.NetworkCouldNotCheck},
		"refuses it":      {entry{"ROUTE_A": routeToNAT, "ROUTE_EDGE": routeToIGW, "APP_GROUP": "closed", "EXTRA": closedGroup}, core.NetworkBlocked},
	} {
		ir := entryIR(t, c.over)
		out := core.Hop{From: "aws_instance.app", To: core.JourneyInternetSentinel, Protocol: "tcp", Port: 443}
		if before := core.CheckHop(ir, cat, out).Network; before == core.NetworkCouldNotCheck {
			t.Fatalf("%s: %s before the range is changed", name, before)
		}
		setAttr(ir, "aws_subnet.edge", "cidr_block", "10.9.1.0/24")
		got := core.CheckHop(ir, cat, out)
		if got.Network != c.want || strings.Contains(got.NetworkReason, "second range") != (c.want == core.NetworkCouldNotCheck) {
			t.Errorf("%s: %s (%s), want %s", name, got.Network, got.NetworkReason, c.want)
		}
	}
}
