package core_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

// A component may run in several subnets, and the design does not say which one carries a request. A hop has
// an answer only when every subnet either end may use gives the same one.

// aclRules is a network ACL that allows everything, or nothing.
func aclRules(allow bool) map[string]any {
	return map[string]any{"nacl_rules": []map[string]any{
		{"number": 100, "direction": "ingress", "protocol": "-1", "cidr": "0.0.0.0/0", "allow": allow},
		{"number": 100, "direction": "egress", "protocol": "-1", "cidr": "0.0.0.0/0", "allow": allow},
	}}
}

// manySubnetIR is app -> db on tcp/5432, with app in source1.. and db in dest1.., each subnet behind its own
// network ACL. The value says whether that ACL lets traffic through.
func manySubnetIR(source, dest []bool) *core.IR {
	ir := buildTwoSubnetIR(true, true)
	ir.Edges = slices.DeleteFunc(ir.Edges, func(e core.Edge) bool { return e.ID == "e1" || e.ID == "e2" })
	var subnets []string
	place := func(component, prefix, table string, open []bool, octet int) {
		for i, allow := range open {
			id := fmt.Sprint(prefix, i+1)
			s := rt(id, core.NodeTypeNetworkBoundary)
			s.RawAttributes = map[string]any{"network_role": "subnet", "cidr_block": fmt.Sprintf("10.0.%d.0/24", octet+i)}
			acl := rt("acl-"+id, core.NodeTypeNetworkBoundary)
			acl.RawAttributes = aclRules(allow)
			ir.Nodes = append(ir.Nodes, s, acl)
			ir.Edges = append(ir.Edges, syntheticEdge(component, id, core.EdgeTypeContainedIn), syntheticEdge(id, table, core.EdgeTypeDependsOn), syntheticEdge(id, acl.ID, core.EdgeTypeDependsOn))
			subnets = append(subnets, id)
		}
	}
	place("app", "source", "rtA", source, 10)
	place("db", "dest", "rtB", dest, 20)
	for i := range ir.Nodes {
		if ir.Nodes[i].ID == "sgDb" {
			ir.Nodes[i].RawAttributes = map[string]any{"security_group_rules": []map[string]any{
				{"direction": "ingress", "protocol": "tcp", "from_port": 5432, "to_port": 5432, "cidr_blocks": []any{"10.0.0.0/16"}},
			}}
		}
	}
	for _, s := range subnets {
		ir.Edges = append(ir.Edges, syntheticEdge(s, "vpc", core.EdgeTypeContainedIn))
	}
	return ir
}

func traceDecision(tr core.Trace) core.TraceDecision {
	if tr.Allowed {
		return core.TraceAllow
	}
	return lastStep(tr).Decision
}

func setAttr(ir *core.IR, id, key string, value any) {
	for i := range ir.Nodes {
		if ir.Nodes[i].ID == id {
			attrs := map[string]any{key: value}
			for k, v := range ir.Nodes[i].RawAttributes {
				if k != key {
					attrs[k] = v
				}
			}
			ir.Nodes[i].RawAttributes = attrs
		}
	}
}

func TestTrace_EverySubnetEitherEndMayUseIsChecked(t *testing.T) {
	const open, shut = true, false
	for name, c := range map[string]struct {
		source, dest []bool
		want         core.TraceDecision
		says         []string
	}{
		"one subnet each, open":            {[]bool{open}, []bool{open}, core.TraceAllow, nil},
		"every destination subnet open":    {[]bool{open}, []bool{open, open}, core.TraceAllow, nil},
		"every destination subnet shut":    {[]bool{open}, []bool{shut, shut}, core.TraceDeny, nil},
		"second destination subnet shut":   {[]bool{open}, []bool{open, shut}, core.TraceNotAssessable, []string{"only part of this traffic", "db in dest2", "db in dest1", "acl-dest2"}},
		"first destination subnet shut":    {[]bool{open}, []bool{shut, open}, core.TraceNotAssessable, []string{"db in dest1", "db in dest2", "acl-dest1"}},
		"second source subnet shut":        {[]bool{open, shut}, []bool{open}, core.TraceNotAssessable, []string{"app in source2", "app in source1", "acl-source2"}},
		"every source subnet shut":         {[]bool{shut, shut}, []bool{open}, core.TraceDeny, nil},
		"one shut on each side":            {[]bool{open, shut}, []bool{open, shut}, core.TraceNotAssessable, []string{"only part of this traffic"}},
		"shut by one end or by the other":  {[]bool{shut}, []bool{open, shut}, core.TraceDeny, nil},
		"three open, the last one is shut": {[]bool{open}, []bool{open, open, shut}, core.TraceNotAssessable, []string{"db in dest3"}},
	} {
		t.Run(name, func(t *testing.T) {
			ir := manySubnetIR(c.source, c.dest)
			tr := openservices.BuildTrace(ir, "app", "db", "", "tcp", 5432)
			if got := traceDecision(tr); got != c.want {
				t.Fatalf("decision = %s, want %s: %s", got, c.want, tr.Concise)
			}
			for _, w := range c.says {
				if !strings.Contains(lastStep(tr).Reason, w) {
					t.Errorf("reason %q does not say %q", lastStep(tr).Reason, w)
				}
			}
			slices.Reverse(ir.Edges)
			slices.Reverse(ir.Nodes)
			if back := openservices.BuildTrace(ir, "app", "db", "", "tcp", 5432); traceDecision(back) != c.want || back.Concise != tr.Concise {
				t.Errorf("the answer depends on the order of the design: %q, then %q", tr.Concise, back.Concise)
			}
		})
	}
}

// Every network ACL that was read shows in an allowed trace, not only the first subnet's.
func TestTrace_AllowedThroughSeveralSubnets_ListsEachACL(t *testing.T) {
	tr := openservices.BuildTrace(manySubnetIR([]bool{true}, []bool{true, true}), "app", "db", "", "tcp", 5432)
	seen := map[string]bool{}
	for _, s := range tr.Steps {
		seen[s.Component] = true
	}
	if !seen["acl-dest1"] || !seen["acl-dest2"] {
		t.Errorf("steps do not name both ACLs: %+v", tr.Steps)
	}
}

func TestTrace_OneSubnetThatCannotBeReadLeavesTheHopUndecided(t *testing.T) {
	ir := manySubnetIR([]bool{true}, []bool{true, true})
	setAttr(ir, "acl-dest2", core.UnresolvedInputsAttr, []string{core.AffectsNACL + ": rule 100 is a variable"})
	tr := openservices.BuildTrace(ir, "app", "db", "", "tcp", 5432)
	if got := traceDecision(tr); got != core.TraceNotAssessable || !strings.Contains(tr.Concise, "dest2") {
		t.Errorf("unread ACL on the second subnet: %s %q, want not_assessable naming dest2", got, tr.Concise)
	}
	// Certain in one subnet, unknown in the other: still unknown.
	ir = manySubnetIR([]bool{true}, []bool{false, true})
	setAttr(ir, "acl-dest2", core.UnresolvedInputsAttr, []string{core.AffectsNACL + ": rule 100 is a variable"})
	if got := traceDecision(openservices.BuildTrace(ir, "app", "db", "", "tcp", 5432)); got != core.TraceNotAssessable {
		t.Errorf("one shut, one unread = %s, want not_assessable", got)
	}
}

func TestTrace_APlacementTheDesignDoesNotDescribeLeavesTheHopUndecided(t *testing.T) {
	ir := manySubnetIR([]bool{true}, []bool{true})
	ir.Edges = append(ir.Edges, core.Edge{ID: "gone", Type: core.EdgeTypeContainedIn, From: "db", To: "aws_subnet.elsewhere", Resolution: core.ResolutionUnresolved, Provenance: syntheticProv()})
	tr := openservices.BuildTrace(ir, "app", "db", "", "tcp", 5432)
	if got := traceDecision(tr); got != core.TraceNotAssessable || !strings.Contains(tr.Concise, "aws_subnet.elsewhere") {
		t.Errorf("a subnet that is not in the design: %s %q, want not_assessable naming it", got, tr.Concise)
	}
}

// Routing: one of the destination's subnets is in another, unconnected VPC.
func TestTrace_RoutingIsCheckedForEverySubnet(t *testing.T) {
	ir := manySubnetIR([]bool{true}, []bool{true, true})
	other := rt("other-vpc", core.NodeTypeNetworkBoundary)
	other.RawAttributes = map[string]any{"network_role": "vpc", "cidr_block": "10.9.0.0/16"}
	ir.Nodes = append(ir.Nodes, other)
	for i, e := range ir.Edges {
		if e.From == "dest2" && e.To == "vpc" {
			ir.Edges[i].To = "other-vpc"
		}
	}
	tr := openservices.BuildTrace(ir, "app", "db", "", "tcp", 5432)
	last := lastStep(tr)
	if last.Step != "route_selection" || last.Decision != core.TraceNotAssessable || !strings.Contains(last.Reason, "db in dest2") {
		t.Errorf("last step = %+v, want route_selection not_assessable naming db in dest2", last)
	}
}

// A security group rule that admits only one of the source's subnets.
func TestTrace_SecurityGroupRangeIsCheckedForEverySubnet(t *testing.T) {
	ir := manySubnetIR([]bool{true, true}, []bool{true})
	setAttr(ir, "sgDb", "security_group_rules", []map[string]any{
		{"direction": "ingress", "protocol": "tcp", "from_port": 5432, "to_port": 5432, "cidr_blocks": []any{"10.0.10.0/24"}},
	})
	tr := openservices.BuildTrace(ir, "app", "db", "", "tcp", 5432)
	last := lastStep(tr)
	if last.Step != "sg_dest_ingress" || last.Decision != core.TraceNotAssessable || !strings.Contains(last.Reason, "app in source2") {
		t.Errorf("last step = %+v, want sg_dest_ingress not_assessable naming app in source2", last)
	}
}

func TestTrace_InternetReachesEverySubnetOrIsUndecided(t *testing.T) {
	ir := openToInternet(manySubnetIR([]bool{true}, []bool{true, false}), "db", "rtB")
	setAttr(ir, "sgDb", "security_group_rules", []map[string]any{
		{"direction": "ingress", "protocol": "-1", "cidr_blocks": []any{"0.0.0.0/0"}},
	})
	tr := openservices.BuildTrace(ir, "", "db", "0.0.0.0/0", "tcp", 5432)
	if got := traceDecision(tr); got != core.TraceNotAssessable || !strings.Contains(tr.Concise, "db in dest2") {
		t.Errorf("internet -> db with one shut subnet: %s %q, want not_assessable naming db in dest2", got, tr.Concise)
	}
}

// On the way out, each of the source's subnets has its own default route.
func TestOutboundTrace_EverySourceSubnetIsChecked(t *testing.T) {
	ir := realGoldenIR(t)
	const cluster = "aws_eks_cluster.payments"
	for _, z := range []string{"a", "b", "c"} {
		tr := openservices.BuildOutboundTrace(core.WithNATGatewayLost(ir, "aws_nat_gateway.nat_"+z), cluster, "tcp", 443)
		last := lastStep(tr)
		if last.Decision != core.TraceNotAssessable || !strings.Contains(last.Reason, cluster+" in aws_subnet.private_"+z) {
			t.Errorf("nat_%s lost: %+v, want not_assessable naming private_%s", z, last, z)
		}
	}
	none := ir
	for _, z := range []string{"a", "b", "c"} {
		none = core.WithNATGatewayLost(none, "aws_nat_gateway.nat_"+z)
	}
	if got := traceDecision(openservices.BuildOutboundTrace(none, cluster, "tcp", 443)); got != core.TraceDeny {
		t.Errorf("every NAT gateway lost = %s, want deny", got)
	}
}

// A cluster's own subnets hold its control plane; its worker nodes may run in others.
func TestTrace_WorkerNodeSubnetsAreChecked(t *testing.T) {
	ir := manySubnetIR([]bool{true, false}, []bool{true})
	ir.Edges = slices.DeleteFunc(ir.Edges, func(e core.Edge) bool { return e.From == "app" && e.To == "source2" })
	setAttr(ir, "app", core.WorkerSubnetsAttr, []string{"source2"})
	tr := openservices.BuildTrace(ir, "app", "db", "", "tcp", 5432)
	if got := traceDecision(tr); got != core.TraceNotAssessable || !strings.Contains(tr.Concise, "app in source2") {
		t.Errorf("worker nodes in a shut subnet: %s %q, want not_assessable naming app in source2", got, tr.Concise)
	}
}

// A cluster whose node groups are not in the design: its own subnets do not say where its work runs.
func TestTrace_ClusterWithoutWorkerNodes_IsNotDecided(t *testing.T) {
	for _, open := range []bool{true, false} {
		ir := manySubnetIR([]bool{open}, []bool{true})
		setAttr(ir, "app", core.WorkerSubnetsAttr, []string{})
		tr := openservices.BuildTrace(ir, "app", "db", "", "tcp", 5432)
		if got := traceDecision(tr); got != core.TraceNotAssessable || !strings.Contains(tr.Concise, "where its worker nodes run") {
			t.Errorf("cluster subnet open=%v: %s %q, want not_assessable about its worker nodes", open, got, tr.Concise)
		}
	}
}

// One of the database's subnets has a route to an internet gateway, the other has not.
func TestCompliance_DatabaseInAPublicAndAPrivateSubnet_IsNotDecided(t *testing.T) {
	status := func(a, b string) core.ComplianceControlResult {
		for _, r := range core.BuildPCIDSS4Catalog(entryIR(t, entry{"ROUTE_A": a, "ROUTE_B": b}), core.ServiceCatalogue{}, core.Workload{}) {
			if r.NodeID == "aws_db_instance.db" && strings.Contains(r.Rationale, "Internet Gateway") {
				return r
			}
		}
		t.Fatal("no answer about the database's subnets")
		return core.ComplianceControlResult{}
	}
	private := strings.Replace(routeToNAT, "0.0.0.0/0", "203.0.113.0/24", 1)
	for name, c := range map[string]struct {
		a, b string
		want core.ComplianceStatus
	}{
		"both public":       {routeToIGW, routeToIGW, core.ComplianceUnsatisfied},
		"both private":      {private, private, core.ComplianceSatisfied},
		"the first public":  {routeToIGW, private, core.ComplianceNotAssessable},
		"the second public": {private, routeToIGW, core.ComplianceNotAssessable},
	} {
		if got := status(c.a, c.b); got.Result.Status != c.want {
			t.Errorf("%s: %s (%s), want %s", name, got.Result.Status, got.Rationale, c.want)
		}
	}
}

// The app leaves through a NAT gateway from one subnet and straight through the internet gateway from the other.
func TestUsageCost_OnlySomeSubnetsUseANATGateway_IsUnknown(t *testing.T) {
	ir := entryIR(t, entry{"ROUTE_A": routeToIGW, "ROUTE_B": routeToNAT, "INSTANCE": "associate_public_ip_address = true"})
	ir.Edges = append(ir.Edges, syntheticEdge("aws_instance.app", "aws_subnet.b", core.EdgeTypeContainedIn))
	j := core.DeclaredJourney{ID: "out", Path: []string{"aws_instance.app", core.JourneyInternetSentinel}, Protocol: "tcp", Port: 443,
		SteadyRPS: steadyRPS(10), AvgRequestBytes: avgBytes(1000), AvgResponseBytes: avgBytes(4000)}
	for _, r := range openservices.ComputeUsageBasedCost(ir, core.Workload{Journeys: []core.DeclaredJourney{j}}, usageCostPriceTable(), nil) {
		if r.Kind == core.UsageCostNATDataProcessing {
			if r.Decision != core.CostUnknown || !strings.Contains(r.Reason, "aws_subnet.a") || !strings.Contains(r.Reason, "aws_subnet.b") {
				t.Errorf("NAT cost = %+v, want unknown naming both subnets", r)
			}
			return
		}
	}
	t.Error("nothing is said about the NAT gateway's cost")
}

// Removing a rule from the ACL of one of two subnets stops part of a journey, not all of it.
func TestBlastSurface_RuleOfOneSubnetOnly_StopsPartOfTheTraffic(t *testing.T) {
	ir := manySubnetIR([]bool{true}, []bool{true, true})
	got := openservices.ComputeConfigurationBlastSurface(ir, core.DeclaredJourney{ID: "j", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432}, nil)
	acls, part := map[string]bool{}, 0
	for _, c := range got.BreakingChanges {
		if c.NACLNodeID != "" {
			acls[c.NACLNodeID] = c.PartOnly
			if c.PartOnly {
				part++
			}
		}
	}
	if !acls["acl-dest1"] || !acls["acl-dest2"] || acls["acl-source1"] || part != 4 {
		t.Errorf("partial = %v (%d), want both rules of each destination ACL and none of the source's", acls, part)
	}
	f := openservices.BuildConfigurationBlastSurfaceFindings(ir, core.Workload{Journeys: []core.DeclaredJourney{{ID: "j", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432}}})
	if v, _ := f[0].Outcome.Value.(string); !strings.Contains(v, "and 4 more may stop part of its traffic") {
		t.Errorf("finding = %q, want the partial ones counted apart", v)
	}
}

const copiedSubnetsHCL = `
resource "aws_route53_record" "r" {}
resource "aws_vpc" "v" { cidr_block = "10.0.0.0/16" }
resource "aws_subnet" "p" {
  count      = 3
  vpc_id     = VPC
  cidr_block = "10.0.${count.index}.0/24"
}
resource "aws_network_acl" "acl" {
  vpc_id     = aws_vpc.v.id
  subnet_ids = [aws_subnet.p[0].id, aws_subnet.p[1].id]
  RULES
}
resource "aws_security_group" "open" {
  vpc_id = aws_vpc.v.id
  ingress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}
resource "aws_instance" "app" {
  subnet_id              = aws_subnet.p[0].id
  vpc_security_group_ids = [aws_security_group.open.id]
}
resource "aws_db_subnet_group" "g" { subnet_ids = [aws_subnet.p[1].id] }
resource "aws_db_instance" "db" {
  db_subnet_group_name   = aws_db_subnet_group.g.name
  vpc_security_group_ids = [aws_security_group.open.id]
}
`

// A subnet declared with count or for_each is one entry in the design and several subnets in the account, so
// two components "in" it may be in different ones, with a network ACL between them.
func TestTrace_CopiesOfOneSubnetAreNotOneSubnet(t *testing.T) {
	const allowAll = `
  ingress {
    rule_no    = 100
    action     = "allow"
    protocol   = "-1"
    from_port  = 0
    to_port    = 0
    cidr_block = "0.0.0.0/0"
  }
  egress {
    rule_no    = 100
    action     = "allow"
    protocol   = "-1"
    from_port  = 0
    to_port    = 0
    cidr_block = "0.0.0.0/0"
  }`
	for name, c := range map[string]struct {
		vpc, rules string
		want       core.TraceDecision
	}{
		"the network ACL lets everything through": {"aws_vpc.v.id", allowAll, core.TraceAllow},
		"the network ACL lets nothing through":    {"aws_vpc.v.id", "", core.TraceNotAssessable},
		"the VPC is not known":                    {"var.vpc_id", allowAll, core.TraceNotAssessable},
	} {
		ir := ingestHCL(t, strings.NewReplacer("VPC", c.vpc, "RULES", c.rules).Replace(copiedSubnetsHCL))
		tr := openservices.BuildTrace(ir, "aws_instance.app", "aws_db_instance.db", "", "tcp", 5432)
		if got := traceDecision(tr); got != c.want {
			t.Errorf("%s: %s %q, want %s", name, got, tr.Concise, c.want)
		}
		said := false
		for _, s := range tr.Steps {
			if strings.Contains(s.Reason, "same subnet, so") {
				t.Errorf("%s: %q, but they may be in different copies", name, s.Reason)
			}
			said = said || strings.Contains(s.Reason, "declared with count or for_each")
		}
		if !said {
			t.Errorf("%s: no step says the subnet is declared with count or for_each: %+v", name, tr.Steps)
		}
	}
}

// AWS gives a subnet one network ACL and one route table at a time. A design that names two (often two copies
// of a counted subnet, each with its own) does not say which one a request meets, whatever the order they are
// written in.
func TestTrace_TwoNetworkACLsOnOneSubnet_AreNotDecided(t *testing.T) {
	for _, second := range []bool{true, false} {
		ir := manySubnetIR([]bool{true}, []bool{!second})
		acl := rt("acl-second", core.NodeTypeNetworkBoundary)
		acl.RawAttributes = aclRules(second)
		ir.Nodes = append(ir.Nodes, acl)
		ir.Edges = append(ir.Edges, syntheticEdge("dest1", "acl-second", core.EdgeTypeDependsOn))
		tr := openservices.BuildTrace(ir, "app", "db", "", "tcp", 5432)
		if got := traceDecision(tr); got != core.TraceNotAssessable || !strings.Contains(tr.Concise, "dest1") {
			t.Errorf("second ACL open=%v: %s %q, want not_assessable naming dest1", second, got, tr.Concise)
		}
	}
}

func TestResolveSubnetRouteTable_TwoTablesOnOneSubnet_AreNotDecided(t *testing.T) {
	ir := manySubnetIR([]bool{true}, []bool{true})
	if id, _, ok := core.ResolveSubnetRouteTable(ir, "source1"); !ok || id != "rtA" {
		t.Fatalf("one table = %q %v, want rtA", id, ok)
	}
	ir.Edges = append(ir.Edges, syntheticEdge("source1", "rtB", core.EdgeTypeDependsOn))
	if id, _, ok := core.ResolveSubnetRouteTable(ir, "source1"); ok {
		t.Errorf("two tables = %q, want not known", id)
	}
	tr := openservices.BuildOutboundTrace(ir, "app", "tcp", 443)
	if got := traceDecision(tr); got != core.TraceNotAssessable || !strings.Contains(tr.Concise, "source1") {
		t.Errorf("way out of a subnet with two tables: %s %q, want not_assessable naming source1", got, tr.Concise)
	}
}
