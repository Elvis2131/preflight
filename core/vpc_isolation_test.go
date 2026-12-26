package core_test

// Two VPCs exchange no traffic unless something joins them. What joins them (peering, a transit gateway,
// PrivateLink) is not modelled, so its presence means "could not check", and its absence means "blocked".

import (
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

// twoVPCs is one app and one database, each in its own VPC, with wide-open security groups and network
// ACLs, so only the connection between the VPCs can decide.
const twoVPCs = `
resource "aws_vpc" "a" {
  cidr_block = "10.1.0.0/16"
  %COPIES_OF_VPC_A%
}
resource "aws_vpc" "b" { cidr_block = "10.2.0.0/16" }
resource "aws_vpc" "c" { cidr_block = "10.3.0.0/16" }
resource "aws_internet_gateway" "a" { vpc_id = aws_vpc.a.id }
resource "aws_internet_gateway" "b" { vpc_id = aws_vpc.b.id }
resource "aws_subnet" "a" {
  vpc_id     = %VPC_OF_A%
  cidr_block = "10.1.1.0/24"
  %COPIES_OF_SUBNET_A%
}
resource "aws_subnet" "b" {
  vpc_id     = %VPC_OF_B%
  cidr_block = "%RANGE_OF_B%"
}
resource "aws_route_table" "a" {
  vpc_id = aws_vpc.a.id
  %ROUTE_A%
}
resource "aws_route_table" "b" {
  vpc_id = aws_vpc.b.id
  %ROUTE_B%
}
%ASSOCIATIONS%
resource "aws_network_acl" "a" {
  vpc_id     = aws_vpc.a.id
  subnet_ids = [aws_subnet.a.id]
  %ACL%
}
resource "aws_network_acl" "b" {
  vpc_id     = aws_vpc.b.id
  subnet_ids = [aws_subnet.b.id]
  %ACL%
}
resource "aws_security_group" "a" {
  vpc_id = aws_vpc.a.id
  %SG%
}
resource "aws_security_group" "b" {
  vpc_id = aws_vpc.b.id
  %SG%
}
resource "aws_eks_node_group" "app" {
  cluster_name = aws_eks_cluster.app.name
  subnet_ids   = [aws_subnet.a.id]
}
resource "aws_eks_cluster" "app" {
  vpc_config {
    subnet_ids         = [aws_subnet.a.id]
    security_group_ids = [aws_security_group.a.id]
  }
}
resource "aws_db_subnet_group" "db" { subnet_ids = [%DB_SUBNET%] }
resource "aws_db_instance" "db" {
  db_subnet_group_name   = aws_db_subnet_group.db.name
  vpc_security_group_ids = [aws_security_group.b.id]
}
resource "aws_lb" "front" {
  subnets         = [aws_subnet.b.id]
  security_groups = [aws_security_group.b.id]
}
%EXTRA%
`

func twoVPCsIR(t *testing.T, over entry) *core.IR {
	t.Helper()
	acl, sg := "", ""
	for _, dir := range []string{"ingress", "egress"} {
		acl += dir + ` {
    rule_no    = 100
    protocol   = "-1"
    action     = "allow"
    cidr_block = "0.0.0.0/0"
    from_port  = 0
    to_port    = 0
  }
  `
		sg += dir + ` {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
  `
	}
	vals := entry{"VPC_OF_A": "aws_vpc.a.id", "VPC_OF_B": "aws_vpc.b.id", "ROUTE_A": "", "ROUTE_B": "",
		"ASSOCIATIONS": bothAssociated, "ACL": acl, "SG": sg, "EXTRA": "",
		"COPIES_OF_VPC_A": "", "COPIES_OF_SUBNET_A": "", "DB_SUBNET": "aws_subnet.b.id", "RANGE_OF_B": "10.2.1.0/24"}
	for k, v := range over {
		vals[k] = v
	}
	src := twoVPCs
	for k, v := range vals {
		src = strings.ReplaceAll(src, "%"+k+"%", v)
	}
	return ingestHCL(t, src)
}

func TestHopBetweenVPCs(t *testing.T) {
	const app, db, lb = "aws_eks_cluster.app", "aws_db_instance.db", "aws_lb.front"
	allow, deny, na := core.TraceAllow, core.TraceDeny, core.TraceNotAssessable
	igwA, igwB := strings.Replace(routeToIGW, "igw.id", "a.id", 1), strings.Replace(routeToIGW, "igw.id", "b.id", 1)
	routeVia := func(cidr, target string) string {
		return "route {\n    cidr_block = \"" + cidr + "\"\n    " + target + "\n  }"
	}
	peering := func(side1, side2 string) string {
		return `resource "aws_vpc_peering_connection" "p" {
  vpc_id      = ` + side1 + `
  peer_vpc_id = ` + side2 + `
}`
	}
	attach := func(name, vpc string) string {
		return `resource "aws_ec2_transit_gateway_vpc_attachment" "` + name + `" {
  vpc_id             = ` + vpc + `
  transit_gateway_id = "tgw-1"
  subnet_ids         = ["subnet-1"]
}
`
	}
	cases := []struct {
		name   string
		over   entry
		from   string
		to     string
		want   core.TraceDecision
		reason string
	}{
		{"nothing joins them", nil, app, db, deny, "aws_vpc.a"},
		{"nothing joins them, the other way", nil, db, app, deny, "aws_vpc.b"},
		{"both have their own internet gateway", entry{"ROUTE_A": igwA, "ROUTE_B": igwB}, db, app, na, "over the internet"},
		{"the target's subnet is closed to the internet", entry{"ROUTE_A": igwA}, app, db, deny, "no route"},
		{"a public load balancer reached over the internet", entry{"ROUTE_A": igwA, "ROUTE_B": igwB}, app, lb, na, "over the internet"},
		{"no route tables declared at all", entry{"ASSOCIATIONS": ""}, app, db, na, "main route table"},
		{"only one side's routes are known", entry{"ASSOCIATIONS": strings.Split(bothAssociated, "\nresource")[0]}, app, db, deny, "no route"},

		{"peered", entry{"EXTRA": peering("aws_vpc.a.id", "aws_vpc.b.id")}, app, db, na, "aws_vpc_peering_connection.p"},
		{"peered, the other way", entry{"EXTRA": peering("aws_vpc.b.id", "aws_vpc.a.id")}, app, db, na, "aws_vpc_peering_connection.p"},
		{"peered with a third VPC only", entry{"EXTRA": peering("aws_vpc.a.id", "aws_vpc.c.id")}, app, db, deny, "no route"},
		{"peered with something unreadable", entry{"EXTRA": peering("aws_vpc.a.id", "var.peer")}, app, db, na, "aws_vpc_peering_connection.p"},
		{"a peering whose sides are both unreadable", entry{"EXTRA": peering("var.x", "var.y")}, app, db, na, "aws_vpc_peering_connection.p"},
		{"peered with a VPC outside the bundle", entry{"EXTRA": peering("aws_vpc.a.id", `"vpc-1"`)}, app, db, deny, "no route"},
		{"a route to a peering connection", entry{"ROUTE_A": routeVia("10.2.0.0/16", `vpc_peering_connection_id = "pcx-1"`)}, app, db, na, "vpc_peering"},
		{"a route on the far side only", entry{"ROUTE_B": routeVia("10.0.0.0/8", `transit_gateway_id = "tgw-1"`)}, app, db, na, "transit gateway"},
		{"an unmodelled route elsewhere", entry{"ROUTE_A": routeVia("192.168.0.0/16", `transit_gateway_id = "tgw-1"`)}, app, db, deny, "no route"},

		{"both attached to a transit gateway", entry{"EXTRA": attach("a", "aws_vpc.a.id") + attach("b", "aws_vpc.b.id")}, app, db, na, "transit_gateway"},
		{"only one attached to a transit gateway", entry{"EXTRA": attach("a", "aws_vpc.a.id")}, app, db, deny, "no route"},
		{"an endpoint to another VPC's service", entry{"EXTRA": `resource "aws_vpc_endpoint" "e" {
  vpc_id            = aws_vpc.a.id
  vpc_endpoint_type = "Interface"
  service_name      = var.service
}`}, app, db, na, "aws_vpc_endpoint.e"},
		{"a gateway endpoint reaches storage, not VPCs", entry{"EXTRA": `resource "aws_vpc_endpoint" "e" {
  vpc_id            = aws_vpc.a.id
  vpc_endpoint_type = "Gateway"
  service_name      = "com.amazonaws.eu-west-1.s3"
}`}, app, db, deny, "no route"},
		{"an endpoint is a gateway endpoint unless it says otherwise", entry{"EXTRA": `resource "aws_vpc_endpoint" "e" {
  vpc_id       = aws_vpc.a.id
  service_name = "com.amazonaws.eu-west-1.s3"
}`}, app, db, deny, "no route"},
		{"an endpoint whose type cannot be read", entry{"EXTRA": `resource "aws_vpc_endpoint" "e" {
  vpc_id            = aws_vpc.a.id
  vpc_endpoint_type = var.kind
  service_name      = var.service
}`}, app, db, na, "aws_vpc_endpoint.e"},

		{"a module given both VPCs", entry{"EXTRA": moduleGiven("aws_vpc.a.id, aws_vpc.b.id")}, app, db, na, "module.m"},
		{"a module given a subnet of each", entry{"EXTRA": moduleGiven("aws_subnet.a.id, aws_subnet.b.id")}, app, db, na, "module.m"},
		{"a module given both VPCs through a local value", entry{"EXTRA": "locals {\n  ids  = [aws_vpc.a.id, aws_vpc.b.id]\n  nets = local.ids\n}\n" + moduleGiven("local.nets")}, app, db, na, "module.m"},
		{"a module on one side, a transit gateway on the other", entry{"EXTRA": moduleGiven("aws_vpc.a.id") + attach("b", "aws_vpc.b.id")}, app, db, na, "module.m"},
		{"a module given one VPC only", entry{"EXTRA": moduleGiven("aws_vpc.a.id")}, app, db, deny, "no route"},
		{"a module given a route table", entry{"EXTRA": moduleGiven("aws_route_table.a.id")}, app, db, na, "module.m"},
		{"a module that only waits for them", entry{"EXTRA": "module \"m\" {\n  source     = \"./m\"\n  depends_on = [aws_vpc.a, aws_vpc.b]\n}"}, app, db, deny, "no route"},

		{"one subnet's VPC is a variable", entry{"VPC_OF_B": "var.vpc"}, app, db, na, "which VPC"},
		{"the same VPC", entry{"VPC_OF_B": "aws_vpc.a.id", "RANGE_OF_B": "10.1.2.0/24"}, app, db, allow, ""},
		{"the same VPC, with a range that is not in it", entry{"VPC_OF_B": "aws_vpc.a.id"}, app, db, na, "second range"},
		{"two copies of one VPC declaration", entry{"COPIES_OF_VPC_A": "for_each = var.vpcs", "VPC_OF_A": `aws_vpc.a["x"].id`, "VPC_OF_B": `aws_vpc.a["y"].id`}, app, db, na, "more than one VPC"},
		{"copies of one subnet in copies of one VPC", entry{"COPIES_OF_VPC_A": "for_each = var.vpcs", "COPIES_OF_SUBNET_A": "for_each = var.subnets", "VPC_OF_A": "aws_vpc.a[each.key].id", "DB_SUBNET": `aws_subnet.a["y"].id`}, app, db, na, "more than one VPC"},
		{"copies of one subnet in one VPC", entry{"COPIES_OF_SUBNET_A": "count = 2", "DB_SUBNET": "aws_subnet.a[1].id"}, app, db, allow, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := openservices.BuildTrace(twoVPCsIR(t, c.over), c.from, c.to, "", "tcp", 5432)
			s := blockedStep(tr)
			if s.Decision != c.want || (c.want != allow && s.Step != "route_selection") {
				t.Fatalf("got %s at %q (%s), want %s at route_selection", s.Decision, s.Step, s.Reason, c.want)
			}
			if !strings.Contains(strings.ReplaceAll(s.Reason, "VPC peering", "vpc_peering"), c.reason) {
				t.Errorf("reason %q does not contain %q", s.Reason, c.reason)
			}
		})
	}
}

// On a drawn design the connection between VPCs is whatever the user drew between them.
func TestHopBetweenVPCs_Drawn(t *testing.T) {
	// Move the database into a second VPC of its own.
	apart := func() core.CanvasDocument {
		doc := threeTierDoc(t)
		doc.Nodes = append(doc.Nodes,
			core.CanvasNode{ID: "aws_vpc.data", Type: core.NodeTypeNetworkBoundary, Label: "Data VPC", ServiceID: "aws_vpc", CIDRBlock: "10.9.0.0/16"},
			core.CanvasNode{ID: "aws_route_table.data", Type: core.NodeTypeNetworkBoundary, Label: "Data routes", ServiceID: "aws_route_table"})
		for _, s := range []string{"aws_subnet.data_a", "aws_subnet.data_b"} {
			doc = withoutArrow(withoutArrow(doc, s, "aws_vpc.main"), s, "aws_route_table.private")
			doc = withArrow(withArrow(doc, core.EdgeTypeContainedIn, s, "aws_vpc.data"), core.EdgeTypeDependsOn, s, "aws_route_table.data")
		}
		return doc
	}
	gateway := func(doc core.CanvasDocument, id string) core.CanvasDocument {
		doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: id, Type: core.NodeTypeNetworkBoundary, Label: "Transit gateway", ServiceID: "aws_ec2_transit_gateway"})
		return doc
	}
	const tgw, tgw2 = "aws_ec2_transit_gateway.hub", "aws_ec2_transit_gateway.other"
	for _, c := range []struct {
		name string
		doc  core.CanvasDocument
		want core.TraceDecision
	}{
		{"nothing drawn between them", apart(), core.TraceDeny},
		{"both joined to one transit gateway", withArrow(withArrow(gateway(apart(), tgw), core.EdgeTypeRoutesTo, "aws_vpc.main", tgw), core.EdgeTypeRoutesTo, "aws_vpc.data", tgw), core.TraceNotAssessable},
		{"joined through two linked gateways", withArrow(withArrow(withArrow(gateway(gateway(apart(), tgw), tgw2), core.EdgeTypeRoutesTo, "aws_vpc.main", tgw), core.EdgeTypeRoutesTo, tgw, tgw2), core.EdgeTypeDependsOn, "aws_subnet.data_a", tgw2), core.TraceNotAssessable},
		{"only one side joined", withArrow(gateway(apart(), tgw), core.EdgeTypeRoutesTo, "aws_vpc.main", tgw), core.TraceDeny},
		{"a line drawn from VPC to VPC", withArrow(apart(), core.EdgeTypeRoutesTo, "aws_vpc.main", "aws_vpc.data"), core.TraceNotAssessable},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := blockedStep(openservices.BuildTrace(canvasIR(t, c.doc), ttApp, ttDB, "", "tcp", 5432))
			if s.Decision != c.want || s.Step != "route_selection" {
				t.Errorf("got %s at %q (%s), want %s at route_selection", s.Decision, s.Step, s.Reason, c.want)
			}
		})
	}
}

// A drawn connector the catalogue only identifies says nothing about what it joins, so it is as unmodelled
// as one the catalogue does not know.
func TestHopBetweenVPCs_DrawnConnectorKnownByNameOnly(t *testing.T) {
	const tgw = "aws_ec2_transit_gateway.hub"
	doc := threeTierDoc(t)
	doc.Nodes = append(doc.Nodes,
		core.CanvasNode{ID: "aws_vpc.data", Type: core.NodeTypeNetworkBoundary, Label: "Data VPC", ServiceID: "aws_vpc", CIDRBlock: "10.9.0.0/16"},
		core.CanvasNode{ID: tgw, Type: core.NodeTypeNetworkBoundary, Label: "Transit gateway", ServiceID: "aws_ec2_transit_gateway"})
	for _, s := range []string{"aws_subnet.data_a", "aws_subnet.data_b"} {
		doc = withArrow(withoutArrow(doc, s, "aws_vpc.main"), core.EdgeTypeContainedIn, s, "aws_vpc.data")
	}
	doc = withArrow(withArrow(doc, core.EdgeTypeRoutesTo, "aws_vpc.main", tgw), core.EdgeTypeRoutesTo, "aws_vpc.data", tgw)
	for _, level := range []core.CapabilityLevel{core.CapabilityMetadataOnly, core.CapabilityConfiguration} {
		ir := canvasIR(t, doc)
		for i, n := range ir.Nodes {
			if n.ID == tgw {
				ir.Nodes[i].RawAttributes = map[string]any{"capability_level": string(level)}
			}
		}
		s := blockedStep(openservices.BuildTrace(ir, ttApp, ttDB, "", "tcp", 5432))
		if s.Decision != core.TraceNotAssessable || !strings.Contains(s.Reason, tgw) {
			t.Errorf("%s: got %s (%s), want not assessable, naming the gateway", level, s.Decision, s.Reason)
		}
	}
}
