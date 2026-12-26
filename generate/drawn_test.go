package generate_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/generate"
	awsprovider "preflight/providers/aws"
)

// drawnByHand is an ordinary network as someone drew it: the subnets lie in the VPC, and everything else is joined to a
// subnet or a service and to nothing more.
func drawnByHand(t *testing.T) core.CanvasDocument {
	t.Helper()
	raw, err := os.ReadFile("testdata/network_drawn_by_hand.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc core.CanvasDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func bundleOf(t *testing.T, doc core.CanvasDocument) generate.Bundle {
	t.Helper()
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate.Generate(doc, registry)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// block is the text of one generated resource.
func block(t *testing.T, b generate.Bundle, address string) string {
	t.Helper()
	typ, name, _ := strings.Cut(address, ".")
	_, rest, ok := strings.Cut(string(b.Files["main.tf"]), `resource "`+typ+`" "`+name+`" {`)
	if !ok {
		t.Fatalf("there is no %s in the code:\n%s", address, b.Files["main.tf"])
	}
	text, _, _ := strings.Cut(rest, "\n}\n")
	return squeeze([]byte(text))
}

// What the drawing says is in the code: nobody is asked which VPC a security group is in when the services that use it lie
// in one.
func TestGenerate_WhatTheDrawingSaysIsWritten(t *testing.T) {
	b := bundleOf(t, drawnByHand(t))
	for _, address := range []string{
		"aws_network_acl.config_5", "aws_network_acl.config_16", // by the subnets they are drawn to
		"aws_route_table.config_3", "aws_route_table.config_15",
		"aws_security_group.config_24", "aws_security_group.config_26", "aws_security_group.config_33", // by the services that use them
		"aws_internet_gateway.config_4", "aws_subnet.config_10",
	} {
		if got := block(t, b, address); !strings.Contains(got, "vpc_id = aws_vpc.network_boundary_1.id") {
			t.Errorf("%s does not say which VPC it is in: %s", address, got)
		}
	}
	for address, want := range map[string]string{
		"aws_network_acl.config_5":                        "subnet_ids = [aws_subnet.config_6.id, aws_subnet.network_boundary_2.id]",
		"aws_route_table.config_3":                        "gateway_id = aws_internet_gateway.config_4.id",
		"aws_route_table.config_15":                       "nat_gateway_id = aws_nat_gateway.config_14.id",
		"aws_route_table_association.config_15_config_17": "subnet_id = aws_subnet.config_17.id route_table_id = aws_route_table.config_15.id",
		"aws_nat_gateway.config_14":                       "subnet_id = aws_subnet.config_6.id allocation_id = aws_eip.config_14.id depends_on = [aws_internet_gateway.config_4]",
		"aws_eip.config_14":                               `domain = "vpc"`,
		"aws_iam_role.config_27":                          `assume_role_policy = jsonencode({ Statement = [{ Action = "sts:AssumeRole" Effect = "Allow" Principal = { Service = "ec2.amazonaws.com" } }] Version = "2012-10-17" })`,
	} {
		if got := block(t, b, address); !strings.Contains(got, want) {
			t.Errorf("%s:\n got %s\nwant %s", address, got, want)
		}
	}
	vars := string(b.Files["variables.tf"])
	for _, answered := range []string{"vpc_id", "subnet_id", "allocation_id", "assume_role_policy"} {
		if strings.Contains(vars, answered) {
			t.Errorf("variables.tf asks for a %s that the drawing answers:\n%s", answered, vars)
		}
	}
	if !strings.Contains(squeeze([]byte(vars)), `variable "region" { type = string description = "The AWS region to deploy to. The design is drawn in this one." default = "us-east-1" }`) {
		t.Errorf("the zones of the drawing are all in us-east-1, and the code asks for the region:\n%s", vars)
	}
	for _, u := range b.Incomplete {
		if strings.Contains(u.Reason, "VPC") || strings.Contains(u.Reason, "subnet") {
			t.Errorf("said to be missing although the drawing says it: %+v", u)
		}
	}
}

// The region is written when the drawing names one. Two of them, or the name of a zone that says none, leave it open.
func TestGenerate_WhichRegion(t *testing.T) {
	subnet := func(id, zone string) core.CanvasNode {
		n := part(id, "aws_subnet", id)
		n.AvailabilityZone = zone
		return n
	}
	inRegion := part("lb", "aws_lb", "Front")
	inRegion.Sizing = map[string]string{"region": "eu-west-1"}
	for _, c := range []struct {
		name  string
		nodes []core.CanvasNode
		want  string
	}{
		{"zones of one region", []core.CanvasNode{subnet("a", "eu-west-1a"), subnet("b", "eu-west-1b"), inRegion}, "eu-west-1"},
		{"a service that states it", []core.CanvasNode{inRegion}, "eu-west-1"},
		{"a region with a long name", []core.CanvasNode{subnet("a", "us-gov-west-1a")}, "us-gov-west-1"},
		{"two regions", []core.CanvasNode{subnet("a", "eu-west-1a"), subnet("b", "us-east-1a")}, ""},
		{"nothing says it", []core.CanvasNode{subnet("a", ""), subnet("b", "somewhere")}, ""},
	} {
		_, region, _ := strings.Cut(squeeze(bundleOf(t, core.CanvasDocument{Nodes: c.nodes}).Files["variables.tf"]), `variable "region" {`)
		region, _, _ = strings.Cut(region, "}")
		if got := strings.Contains(region, "default ="); got != (c.want != "") || !strings.Contains(region, c.want) {
			t.Errorf("%s: %s, want %q", c.name, region, c.want)
		}
	}
}

func part(id, service, label string) core.CanvasNode {
	kind := core.NodeTypeNetworkBoundary
	switch service {
	case "aws_iam_role":
		kind = core.NodeTypeIdentity
	case "aws_lambda_function":
		kind = core.NodeTypeCompute
	case "aws_lb":
		kind = core.NodeTypeLoadBalancer
	case "aws_ecs_service", "aws_eks_cluster":
		kind = core.NodeTypeContainerWorkload
	case "aws_instance", "aws_workspaces_workspace":
		kind = core.NodeTypeCompute
	}
	return core.CanvasNode{ID: id, Type: kind, Label: label, ServiceID: service, Capability: map[string]string{}}
}

func line(id string, kind core.EdgeType, from, to string) core.CanvasEdge {
	return core.CanvasEdge{ID: id, Type: kind, From: from, To: to}
}

// twoNetworks has a load balancer in each of two VPCs.
func twoNetworks() core.CanvasDocument {
	return core.CanvasDocument{
		Nodes: []core.CanvasNode{
			part("shop", "aws_vpc", "Shop"), part("office", "aws_vpc", "Office"),
			part("shop-a", "aws_subnet", "Shop A"), part("office-a", "aws_subnet", "Office A"),
			part("shop-lb", "aws_lb", "Shop front"), part("office-lb", "aws_lb", "Office front"),
		},
		Edges: []core.CanvasEdge{
			line("e1", core.EdgeTypeContainedIn, "shop-a", "shop"), line("e2", core.EdgeTypeContainedIn, "office-a", "office"),
			line("e3", core.EdgeTypeContainedIn, "shop-lb", "shop-a"), line("e4", core.EdgeTypeContainedIn, "office-lb", "office-a"),
		},
	}
}

// Every way a drawing can say which VPC a shared part is in, and the two ways it can fail to.
func TestGenerate_WhichVPC(t *testing.T) {
	group := func(id string, sources ...string) core.CanvasNode {
		n := part(id, "aws_security_group", "Group "+id)
		for _, s := range sources {
			n.SecurityGroupRules = append(n.SecurityGroupRules, core.CanvasSecurityGroupRule{Direction: "ingress", Protocol: "tcp", FromPort: 443, ToPort: 443, SourceSecurityGroup: s})
		}
		return n
	}
	table := func(target string) core.CanvasNode {
		n := part("x", "aws_route_table", "Table")
		n.Routes = []core.CanvasRoute{{DestinationCIDR: "0.0.0.0/0", Target: target}}
		return n
	}
	uses, in := core.EdgeTypeDependsOn, core.EdgeTypeContainedIn
	for _, c := range []struct {
		name  string
		nodes []core.CanvasNode
		edges []core.CanvasEdge
		want  string // the VPC
		says  string // or what is still missing
	}{
		{"the box it stands in", []core.CanvasNode{group("x")}, []core.CanvasEdge{line("a", in, "x", "shop")}, "shop", ""},
		{"a box within the box", []core.CanvasNode{group("x")}, []core.CanvasEdge{line("a", in, "x", "shop-a")}, "shop", ""},
		{"a service that uses it", []core.CanvasNode{group("x")}, []core.CanvasEdge{line("a", uses, "shop-lb", "x")}, "shop", ""},
		{"a group whose rule names it", []core.CanvasNode{group("x"), group("y", "x")}, []core.CanvasEdge{line("a", uses, "shop-lb", "y")}, "shop", ""},
		{"a group its own rule names", []core.CanvasNode{group("x", "y"), group("y")}, []core.CanvasEdge{line("a", uses, "shop-lb", "y")}, "shop", ""},
		{"a group two rules away", []core.CanvasNode{group("x", "y"), group("y", "z"), group("z")}, []core.CanvasEdge{line("a", uses, "office-lb", "z")}, "office", ""},
		{"a rule about a group of the other VPC changes nothing", []core.CanvasNode{group("x", "y"), group("y")}, []core.CanvasEdge{line("a", uses, "shop-lb", "x"), line("b", uses, "office-lb", "y")}, "shop", ""},
		{"a subnet it filters", []core.CanvasNode{part("x", "aws_network_acl", "List")}, []core.CanvasEdge{line("a", uses, "office-a", "x")}, "office", ""},
		{"the gateway its route leads to", []core.CanvasNode{table("gw"), part("gw", "aws_internet_gateway", "Way out")}, []core.CanvasEdge{line("a", in, "gw", "shop")}, "shop", ""},
		{"the table that leads to the gateway", []core.CanvasNode{table("x2"), part("x2", "aws_internet_gateway", "Way out")}, []core.CanvasEdge{line("a", uses, "shop-a", "x")}, "shop", ""},

		{"nothing", []core.CanvasNode{group("x")}, nil, "", "a VPC. Nothing in the drawing says which one it belongs to"},
		{"services in two VPCs", []core.CanvasNode{group("x")}, []core.CanvasEdge{line("a", uses, "shop-lb", "x"), line("b", uses, "office-lb", "x")}, "", "one VPC. The drawing puts it in Office and Shop, and it can belong to only one"},
		{"a box in one and a service in the other", []core.CanvasNode{group("x")}, []core.CanvasEdge{line("a", in, "x", "shop"), line("b", uses, "office-lb", "x")}, "", "one VPC. The drawing puts it in Office and Shop, and it can belong to only one"},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc := twoNetworks()
			doc.Nodes, doc.Edges = append(doc.Nodes, c.nodes...), append(doc.Edges, c.edges...)
			b := bundleOf(t, doc)
			i := slices.IndexFunc(b.Incomplete, func(u generate.Unsupported) bool { return u.NodeID == "x" })
			if c.want != "" {
				if got := block(t, b, b.Addresses["x"]); !strings.Contains(got, "vpc_id = aws_vpc."+c.want+".id") {
					t.Errorf("want the VPC %s: %s", c.want, got)
				}
				if i >= 0 {
					t.Errorf("said to be missing: %+v", b.Incomplete[i])
				}
				return
			}
			if got := block(t, b, b.Addresses["x"]); !strings.Contains(got, "vpc_id = var.") {
				t.Errorf("the drawing gives no single answer, and one was written: %s", got)
			}
			if i < 0 || b.Incomplete[i].Reason != c.says || !b.Incomplete[i].Incomplete {
				t.Errorf("incomplete = %+v, want %q", b.Incomplete, c.says)
			}
		})
	}
}

// Two VPCs with the same name are told apart by their addresses.
func TestGenerate_TwoVPCsWithOneName(t *testing.T) {
	doc := twoNetworks()
	doc.Nodes[0].Label, doc.Nodes[0].CIDRBlock, doc.Nodes[1].Label, doc.Nodes[1].CIDRBlock = "VPC", "10.0.0.0/16", "VPC", "10.1.0.0/16"
	doc.Nodes = append(doc.Nodes, part("x", "aws_security_group", "Web"))
	doc.Edges = append(doc.Edges, line("a", core.EdgeTypeDependsOn, "shop-lb", "x"), line("b", core.EdgeTypeDependsOn, "office-lb", "x"))
	b := bundleOf(t, doc)
	if !slices.ContainsFunc(b.Incomplete, func(u generate.Unsupported) bool {
		return u.NodeID == "x" && strings.Contains(u.Reason, "VPC (10.1.0.0/16) and VPC (10.0.0.0/16)")
	}) {
		t.Errorf("incomplete = %+v", b.Incomplete)
	}
}

// A NAT gateway stands in one subnet. A public one has an address of its own, and a private one may not have any.
func TestGenerate_NATGateway(t *testing.T) {
	for _, c := range []struct {
		name       string
		capability map[string]string
		subnets    []string
		want, says string
		addresses  int
	}{
		{"public by default", map[string]string{}, []string{"shop-a"}, "subnet_id = aws_subnet.shop_a.id allocation_id = aws_eip.nat.id", "", 1},
		{"private", map[string]string{"connectivity_type": "private"}, []string{"shop-a"}, `connectivity_type = "private" subnet_id = aws_subnet.shop_a.id`, "", 0},
		{"nowhere", map[string]string{}, nil, "subnet_id = var.aws_nat_gateway_nat_subnet_id", "a subnet. The drawing puts it in none", 1},
		{"in two", map[string]string{}, []string{"shop-a", "office-a"}, "subnet_id = var.aws_nat_gateway_nat_subnet_id", "one subnet. The drawing puts it in Office A and Shop A, and it can stand in only one", 1},
	} {
		doc := twoNetworks()
		n := part("nat", "aws_nat_gateway", "NAT")
		n.Capability = c.capability
		doc.Nodes = append(doc.Nodes, n)
		for _, s := range c.subnets {
			doc.Edges = append(doc.Edges, line("nat-"+s, core.EdgeTypeContainedIn, "nat", s))
		}
		b := bundleOf(t, doc)
		if got := block(t, b, "aws_nat_gateway.nat"); !strings.Contains(got, c.want) || strings.Contains(got, "depends_on") {
			t.Errorf("%s: %s", c.name, got)
		}
		if got := strings.Count(string(b.Files["main.tf"]), `resource "aws_eip"`); got != c.addresses {
			t.Errorf("%s: %d Elastic IP addresses, want %d", c.name, got, c.addresses)
		}
		i := slices.IndexFunc(b.Incomplete, func(u generate.Unsupported) bool { return u.NodeID == "nat" })
		if (i >= 0) != (c.says != "") || i >= 0 && b.Incomplete[i].Reason != c.says {
			t.Errorf("%s: incomplete = %+v, want %q", c.name, b.Incomplete, c.says)
		}
	}
}

// Who may use a role follows from what is drawn to use it. Nobody, or a service whose name Preflight does not know, leaves
// the role out: a role that says nothing about it is refused.
func TestGenerate_WhoMayUseARole(t *testing.T) {
	stated := part("role", "aws_iam_role", "Reader")
	stated.Capability["assume_role_policy"] = `{"Version":"2012-10-17","Statement":[]}`
	for _, c := range []struct {
		name  string
		role  core.CanvasNode
		users []core.CanvasNode
		want  string // in the role
		out   string // why it is left out
		says  string // what it still needs
	}{
		{"one service", part("role", "aws_iam_role", "Reader"), []core.CanvasNode{part("a", "aws_lambda_function", "Orders")}, `Principal = { Service = "lambda.amazonaws.com" }`, "", ""},
		{"two services", part("role", "aws_iam_role", "Reader"), []core.CanvasNode{part("a", "aws_lambda_function", "Orders"), part("b", "aws_ecs_service", "Shop"), part("c", "aws_lambda_function", "Mail")},
			`Principal = { Service = ["ecs-tasks.amazonaws.com", "lambda.amazonaws.com"] }`, "", ""},
		{"one known and one not", part("role", "aws_iam_role", "Reader"), []core.CanvasNode{part("a", "aws_instance", "App"), part("b", "aws_workspaces_workspace", "Desk")},
			`Principal = { Service = "ec2.amazonaws.com" }`, "", "a line that lets Desk use it. Preflight does not know the name AWS has for that service in a role"},
		{"only one that is not known", part("role", "aws_iam_role", "Reader"), []core.CanvasNode{part("b", "aws_workspaces_workspace", "Desk")}, "",
			"a role has to name the AWS services that may use it, and Preflight does not know that name for Desk", ""},
		{"nobody", part("role", "aws_iam_role", "Reader"), nil, "", "nothing in the drawing uses this role, so there is no service to give it to", ""},
		{"stated", stated, []core.CanvasNode{part("a", "aws_lambda_function", "Orders")}, `assume_role_policy = "{\"Version\":\"2012-10-17\",\"Statement\":[]}"`, "", ""},
	} {
		doc := core.CanvasDocument{Nodes: append([]core.CanvasNode{c.role}, c.users...)}
		for _, u := range c.users {
			doc.Edges = append(doc.Edges, line("use-"+u.ID, core.EdgeTypeAuthenticatesVia, u.ID, "role"))
		}
		b := bundleOf(t, doc)
		if c.want != "" {
			if got := block(t, b, "aws_iam_role.role"); !strings.Contains(got, c.want) || strings.Count(got, "assume_role_policy") != 1 {
				t.Errorf("%s: %s", c.name, got)
			}
		}
		about := func(list []generate.Unsupported) string {
			for _, u := range list {
				if u.NodeID == "role" {
					return u.Reason
				}
			}
			return ""
		}
		if got := about(b.Unsupported); got != c.out {
			t.Errorf("%s: left out because %q, want %q", c.name, got, c.out)
		}
		if got := about(b.Incomplete); got != c.says {
			t.Errorf("%s: still needs %q, want %q", c.name, got, c.says)
		}
		if strings.Contains(string(b.Files["variables.tf"]), "assume_role_policy") {
			t.Errorf("%s: the policy is asked for", c.name)
		}
	}
}

// A function that is drawn with a role has it in the code.
func TestGenerate_AFunctionGetsTheRoleItIsDrawnWith(t *testing.T) {
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{part("fn", "aws_lambda_function", "Orders"), part("bare", "aws_lambda_function", "Mail"), part("role", "aws_iam_role", "Reader")},
		Edges: []core.CanvasEdge{line("a", core.EdgeTypeAuthenticatesVia, "fn", "role")},
	}
	b := bundleOf(t, doc)
	if got := block(t, b, "aws_lambda_function.fn"); !strings.Contains(got, "role = aws_iam_role.role.arn") {
		t.Errorf("fn: %s", got)
	}
	if got := block(t, b, "aws_lambda_function.bare"); !strings.Contains(got, "role = var.aws_lambda_function_bare_role") {
		t.Errorf("bare: %s", got)
	}
}
