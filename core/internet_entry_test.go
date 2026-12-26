package core_test

// Traffic from the internet gets in only when the destination's subnet has a route to an internet
// gateway and the destination holds a public address. Every case goes through real HCL or canvas ingest.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/ingest"
	awsprovider "preflight/providers/aws"
	"preflight/tests/openservices"
)

func ingestHCL(t *testing.T, src string) *core.IR {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	res, err := ingest.Ingest(dir, reg, 1)
	if err != nil {
		t.Fatal(err)
	}
	if res.Insufficient != nil {
		t.Fatalf("insufficient model: %+v", res.Insufficient)
	}
	return res.IR
}

// entryBundle has one VPC, two subnets (each with its own route table), a third one for the NAT gateway, and wide-open
// security groups, so only routing and public addresses can decide.
const entryBundle = `
resource "aws_vpc" "v" {
  cidr_block = "10.0.0.0/16"
  %VPC%
}
resource "aws_internet_gateway" "igw" {
  vpc_id = %IGW_VPC%
  %IGW%
}
resource "aws_eip" "nat" { domain = "vpc" }
resource "aws_subnet" "edge" {
  vpc_id     = aws_vpc.v.id
  cidr_block = "10.0.9.0/24"
}
resource "aws_route_table" "edge" {
  vpc_id = aws_vpc.v.id
  %ROUTE_EDGE%
}
resource "aws_route_table_association" "edge" {
  subnet_id      = aws_subnet.edge.id
  route_table_id = aws_route_table.edge.id
}
resource "aws_nat_gateway" "nat" {
  subnet_id     = aws_subnet.edge.id
  allocation_id = aws_eip.nat.id
  %NAT%
}
resource "aws_subnet" "a" {
  vpc_id     = aws_vpc.v.id
  cidr_block = "10.0.1.0/24"
  %SUBNET%
}
resource "aws_subnet" "b" {
  vpc_id     = aws_vpc.v.id
  cidr_block = "10.0.2.0/24"
  %SUBNET%
}
resource "aws_route_table" "a" {
  vpc_id = aws_vpc.v.id
  %ROUTE_A%
}
resource "aws_route_table" "b" {
  vpc_id = aws_vpc.v.id
  %ROUTE_B%
}
%ASSOCIATIONS%
resource "aws_default_network_acl" "d" {
  default_network_acl_id = aws_vpc.v.default_network_acl_id
  subnet_ids             = [aws_subnet.a.id, aws_subnet.b.id]
  ingress {
    rule_no    = 100
    protocol   = "-1"
    action     = "allow"
    cidr_block = "0.0.0.0/0"
    from_port  = 0
    to_port    = 0
  }
  egress {
    rule_no    = 100
    protocol   = "-1"
    action     = "allow"
    cidr_block = "0.0.0.0/0"
    from_port  = 0
    to_port    = 0
  }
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
resource "aws_lb" "web" {
  %LB_SUBNETS%
  security_groups = [aws_security_group.open.id]
  %LB%
}
resource "aws_db_subnet_group" "db" { subnet_ids = [aws_subnet.a.id, aws_subnet.b.id] }
resource "aws_db_instance" "db" {
  db_subnet_group_name   = aws_db_subnet_group.db.name
  vpc_security_group_ids = [aws_security_group.open.id]
  %DB%
}
resource "aws_instance" "app" {
  subnet_id              = aws_subnet.a.id
  vpc_security_group_ids = [aws_security_group.%APP_GROUP%.id]
  %INSTANCE%
}
resource "aws_eks_node_group" "app" {
  cluster_name = aws_eks_cluster.app.name
  subnet_ids   = [aws_subnet.a.id, aws_subnet.b.id]
}
resource "aws_eks_cluster" "app" {
  vpc_config {
    subnet_ids         = [aws_subnet.a.id, aws_subnet.b.id]
    security_group_ids = [aws_security_group.open.id]
  }
}
%EXTRA%
`

const (
	otherVPC   = `resource "aws_vpc" "other" { cidr_block = "10.8.0.0/16" }`
	routeToIGW = `route {
    cidr_block = "0.0.0.0/0"
    gateway_id = aws_internet_gateway.igw.id
  }`
	routeToNAT = `route {
    cidr_block     = "0.0.0.0/0"
    nat_gateway_id = aws_nat_gateway.nat.id
  }`
	routeToTGW = `route {
    cidr_block         = "0.0.0.0/0"
    transit_gateway_id = "tgw-0123"
  }`
	bothAssociated = `resource "aws_route_table_association" "a" {
  subnet_id      = aws_subnet.a.id
  route_table_id = aws_route_table.a.id
}
resource "aws_route_table_association" "b" {
  subnet_id      = aws_subnet.b.id
  route_table_id = aws_route_table.b.id
}`
	bothSubnets = `subnets = [aws_subnet.a.id, aws_subnet.b.id]`
)

type entry map[string]string

func mapping(subnet string) string {
	return "subnet_mapping {\n    subnet_id = " + subnet + "\n  }\n  "
}

// moduleGiven is a call to a module ingest does not read, handed the given resources.
func moduleGiven(inputs string) string {
	return "module \"m\" {\n  source = \"./m\"\n  given  = [" + inputs + "]\n}\n"
}

// entryIR fills the bundle. Unless a case says otherwise both subnets are public, and names in the VPC lead to its private
// endpoints.
func entryIR(t *testing.T, over entry) *core.IR {
	t.Helper()
	vals := entry{"ROUTE_A": routeToIGW, "ROUTE_B": routeToIGW, "ROUTE_EDGE": routeToIGW, "ASSOCIATIONS": bothAssociated, "LB_SUBNETS": bothSubnets,
		"LB": "", "DB": "", "INSTANCE": "", "NAT": "", "SUBNET": "", "IGW_VPC": "aws_vpc.v.id", "IGW": "", "VPC": "enable_dns_hostnames = true", "APP_GROUP": "open", "EXTRA": ""}
	for k, v := range over {
		vals[k] = v
	}
	src := entryBundle
	for k, v := range vals {
		src = strings.ReplaceAll(src, "%"+k+"%", v)
	}
	return ingestHCL(t, src)
}

// blockedStep is the step a trace stopped at, or an allow step when it did not stop.
func blockedStep(tr core.Trace) core.TraceStep {
	for _, s := range tr.Steps {
		if s.Decision != core.TraceAllow {
			return s
		}
	}
	return core.TraceStep{Decision: core.TraceAllow}
}

func TestInternetEntry(t *testing.T) {
	private := entry{"ROUTE_A": routeToNAT, "ROUTE_B": routeToNAT}
	with := func(base entry, k, v string) entry {
		out := entry{k: v}
		for bk, bv := range base {
			out[bk] = bv
		}
		return out
	}
	const lb, db, ec2, eks = "aws_lb.web", "aws_db_instance.db", "aws_instance.app", "aws_eks_cluster.app"
	allow, deny, na := core.TraceAllow, core.TraceDeny, core.TraceNotAssessable
	cases := []struct {
		name   string
		dest   string
		over   entry
		want   core.TraceDecision
		step   string // where it stops, unless allowed
		reason string
	}{
		{"load balancer in public subnets, scheme undeclared", lb, nil, allow, "", ""},
		{"load balancer declared internet-facing", lb, entry{"LB": `internal = false`}, allow, "", ""},
		{"internal load balancer", lb, entry{"LB": `internal = true`}, deny, "public_address", "internal"},
		{"scheme is a variable", lb, entry{"LB": `internal = var.internal`}, na, "public_address", "could not be read"},
		{"subnets route to a NAT gateway", lb, private, deny, "route_selection", "NAT gateway"},
		{"route tables declare no route", lb, entry{"ROUTE_A": "", "ROUTE_B": ""}, deny, "route_selection", "no route to an internet gateway"},
		{"one subnet public, one private", lb, entry{"ROUTE_B": routeToNAT}, na, "route_selection", "aws_subnet.b"},
		{"route target is a variable", lb, entry{"ROUTE_A": strings.Replace(routeToIGW, "aws_internet_gateway.igw.id", "var.gw", 1), "ROUTE_B": strings.Replace(routeToIGW, "aws_internet_gateway.igw.id", "var.gw", 1)}, na, "route_selection", "could not be read"},
		{"default route to something unmodelled", lb, entry{"ROUTE_A": routeToTGW, "ROUTE_B": routeToTGW}, na, "route_selection", "transit gateway"},
		{"internal, whatever the unknown route", lb, entry{"LB": `internal = true`, "ROUTE_A": routeToTGW, "ROUTE_B": routeToTGW}, deny, "public_address", "internal"},
		{"gateway outside the bundle", lb, entry{"ROUTE_A": strings.Replace(routeToIGW, "igw.id", "gone.id", 1), "ROUTE_B": strings.Replace(routeToIGW, "igw.id", "gone.id", 1)}, na, "route_selection", ""},
		{"subnets not associated, main table not declared", lb, entry{"ASSOCIATIONS": ""}, na, "route_selection", "main route table"},
		{"declared main table routes to the gateway", lb, entry{"ASSOCIATIONS": `resource "aws_default_route_table" "main" {
  default_route_table_id = aws_vpc.v.default_route_table_id
  ` + routeToIGW + `
}`}, allow, "", ""},
		{"load balancer with no subnets", lb, entry{"LB_SUBNETS": ""}, na, "route_selection", "subnet"},
		{"scheme in quotes", lb, entry{"LB": `internal = "true"`}, deny, "public_address", "internal"},
		{"gateway load balancer has no scheme to default", lb, entry{"LB": `load_balancer_type = "gateway"`}, na, "public_address", "Gateway Load Balancer"},
		{"network load balancer, scheme undeclared", lb, entry{"LB": `load_balancer_type = "network"`}, allow, "", ""},
		{"placed by subnet mappings", lb, entry{"LB_SUBNETS": mapping("aws_subnet.a.id") + mapping("aws_subnet.b.id")}, allow, "", ""},
		{"one subnet mapping cannot be read", lb, entry{"LB_SUBNETS": mapping("aws_subnet.a.id") + mapping("var.other")}, na, "route_selection", "subnet_mapping[1].subnet_id"},
		{"the first subnet mapping cannot be read", lb, entry{"LB_SUBNETS": mapping("var.other") + mapping("aws_subnet.a.id")}, na, "route_selection", "subnet_mapping[0].subnet_id"},
		{"a dynamic block adds subnet mappings", lb, entry{"ROUTE_A": routeToNAT, "LB_SUBNETS": mapping("aws_subnet.a.id") + `
  dynamic "subnet_mapping" {
    for_each = var.more
    content {
      subnet_id = subnet_mapping.value
    }
  }`}, na, "route_selection", "dynamic block"},
		{"gateway attached to another VPC", lb, entry{"IGW_VPC": "aws_vpc.other.id", "EXTRA": otherVPC}, deny, "route_selection", "attached to aws_vpc.other"},
		{"gateway's VPC is a variable", lb, entry{"IGW_VPC": "var.vpc"}, na, "route_selection", "which VPC that gateway is attached to"},
		{"gateway created on a condition", lb, entry{"IGW": "count = var.public ? 1 : 0"}, na, "route_selection", "whether the design creates that gateway"},
		{"VPC declared in copies", lb, entry{"VPC": "for_each = var.vpcs"}, na, "route_selection", "more than one VPC"},
		{"a module may add the route", lb, entry{"ROUTE_A": "", "ROUTE_B": "", "EXTRA": moduleGiven("aws_route_table.a.id, aws_route_table.b.id")}, na, "route_selection", "module.m"},
		{"a module may add routes beside the gateway's", lb, entry{"EXTRA": moduleGiven("aws_route_table.a.id")}, allow, "", ""},
		{"a module given other things", lb, entry{"ROUTE_A": "", "ROUTE_B": "", "EXTRA": moduleGiven("aws_vpc.v.id")}, deny, "route_selection", "no route"},
		{"load balancer subnets are a variable", lb, entry{"LB_SUBNETS": `subnets = var.subnets`}, na, "route_selection", "could not be read"},

		{"database in private subnets, open security group", db, private, deny, "route_selection", "NAT gateway"},
		{"database in private subnets, declared public", db, with(private, "DB", `publicly_accessible = true`), deny, "route_selection", "NAT gateway"},
		{"database in public subnets, undeclared", db, nil, na, "public_address", "does not declare publicly_accessible"},
		{"database in public subnets, declared public", db, entry{"DB": `publicly_accessible = true`}, allow, "", ""},
		{"database in public subnets, declared private", db, entry{"DB": `publicly_accessible = false`}, deny, "public_address", "publicly_accessible"},
		{"database flag is a variable", db, entry{"DB": `publicly_accessible = var.public`}, na, "public_address", "could not be read"},

		{"instance the subnet gives a public address", ec2, entry{"SUBNET": `map_public_ip_on_launch = true`}, allow, "", ""},
		{"instance the subnet gives no public address", ec2, entry{"SUBNET": `map_public_ip_on_launch = false`}, deny, "public_address", "map_public_ip_on_launch"},
		{"instance setting in quotes", ec2, entry{"INSTANCE": `associate_public_ip_address = "true"`}, allow, "", ""},
		{"subnet setting in quotes", ec2, entry{"SUBNET": `map_public_ip_on_launch = "true"`}, allow, "", ""},
		{"instance refuses the subnet's address, in quotes", ec2, entry{"SUBNET": `map_public_ip_on_launch = true`, "INSTANCE": `associate_public_ip_address = "false"`}, deny, "public_address", "associate_public_ip_address"},
		{"instance setting that is no setting", ec2, entry{"INSTANCE": `associate_public_ip_address = "maybe"`}, na, "public_address", "neither true nor false"},
		{"service whose public address is not modelled", eks, nil, na, "public_address", "not modelled"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := openservices.BuildTrace(entryIR(t, c.over), "", c.dest, "0.0.0.0/0", "tcp", 443)
			s := blockedStep(tr)
			if s.Decision != c.want || (c.want != allow && s.Step != c.step) {
				t.Fatalf("got %s at %q (%s), want %s at %q", s.Decision, s.Step, s.Reason, c.want, c.step)
			}
			if tr.Allowed != (c.want == allow) {
				t.Errorf("Allowed = %v", tr.Allowed)
			}
			if !strings.Contains(s.Reason, c.reason) {
				t.Errorf("reason %q does not contain %q", s.Reason, c.reason)
			}
		})
	}
}

// The scheme default is a documented AWS default, not something the design said, and the step says so.
func TestInternetEntry_UndeclaredSchemeIsTaggedAssumed(t *testing.T) {
	step := func(over entry) core.TraceStep {
		return publicAddressStep(t, openservices.BuildTrace(entryIR(t, over), "", "aws_lb.web", "0.0.0.0/0", "tcp", 443))
	}
	undeclared := step(nil)
	if undeclared.Provenance.Kind != core.KindAssumed || !strings.Contains(undeclared.Reason, "The default is an Internet-facing load balancer") {
		t.Errorf("got %s %q, want assumed, quoting the documented default", undeclared.Provenance.Kind, undeclared.Reason)
	}
	if undeclared.RuleCited == "" {
		t.Error("the default carries no source")
	}
	if stated := step(entry{"LB": `internal = false`}); stated.Provenance.Kind == core.KindAssumed {
		t.Error("a declared scheme was tagged assumed")
	}
}

// Deleting the gateway and its route on a drawn design stops traffic that flowed before.
func TestInternetEntry_DeletingTheGatewayAndRouteStopsTraffic(t *testing.T) {
	doc := threeTierDoc(t)
	path := journeyOver(443, core.JourneyInternetSentinel, ttLB)
	if flow := openservices.ComputeJourneyFlow(canvasIR(t, doc), path, nil); !flow.Flows {
		t.Fatalf("precondition: blocked: %s", flow.BlockedReason)
	}
	const igw = "aws_internet_gateway.igw"
	var nodes []core.CanvasNode
	for _, n := range doc.Nodes {
		if n.ID == igw {
			continue
		}
		if n.ID == "aws_route_table.public" {
			n.Routes = nil
		}
		nodes = append(nodes, n)
	}
	doc.Nodes = nodes
	doc = withoutArrow(doc, igw, "aws_vpc.main")
	flow := openservices.ComputeJourneyFlow(canvasIR(t, doc), path, nil)
	if flow.Flows || flow.NotAssessable || stoppedStep(flow) != "route_selection" {
		t.Fatalf("got %+v, want a deny at the route", flow)
	}
}

func TestInternetEntry_PrivateDatabaseStaysUnreachableWithOpenRules(t *testing.T) {
	doc := threeTierDoc(t)
	for i, n := range doc.Nodes {
		if n.ID == "aws_security_group.db" {
			doc.Nodes[i].SecurityGroupRules = []core.CanvasSecurityGroupRule{
				{Direction: "ingress", Protocol: "-1", CIDRBlocks: []string{"0.0.0.0/0"}},
				{Direction: "egress", Protocol: "-1", CIDRBlocks: []string{"0.0.0.0/0"}},
			}
		}
	}
	flow := openservices.ComputeJourneyFlow(canvasIR(t, doc), journeyOver(5432, core.JourneyInternetSentinel, ttDB), nil)
	if flow.Flows || flow.NotAssessable || stoppedStep(flow) != "route_selection" {
		t.Fatalf("got %+v, want a deny at the route", flow)
	}
}

// A gateway drawn but not attached to a VPC, or attached to another one, brings no traffic in or out.
func TestInternetEntry_CanvasGatewayMustBeAttached(t *testing.T) {
	const igw = "aws_internet_gateway.igw"
	path := journeyOver(443, core.JourneyInternetSentinel, ttLB)

	loose := withoutArrow(threeTierDoc(t), igw, "aws_vpc.main")
	if flow := openservices.ComputeJourneyFlow(canvasIR(t, loose), path, nil); flow.Flows || !flow.NotAssessable || !strings.Contains(flow.BlockedReason, igw) {
		t.Errorf("not attached: got %+v, want not assessable, naming the gateway", flow)
	}
	elsewhere := withArrow(loose, core.EdgeTypeContainedIn, igw, "aws_vpc.other")
	elsewhere.Nodes = append(elsewhere.Nodes, core.CanvasNode{ID: "aws_vpc.other", Type: core.NodeTypeNetworkBoundary, Label: "Other", ServiceID: "aws_vpc"})
	if flow := openservices.ComputeJourneyFlow(canvasIR(t, elsewhere), path, nil); flow.Flows || flow.NotAssessable || !strings.Contains(flow.BlockedReason, "attached to aws_vpc.other") {
		t.Errorf("attached elsewhere: got %+v, want a deny", flow)
	}
}

// Canvas settings are text, so the flag must be read from text too.
func TestInternetEntry_CanvasSchemeText(t *testing.T) {
	for value, want := range map[string]core.TraceDecision{
		"false": core.TraceAllow, "true": core.TraceDeny, "": core.TraceAllow, "sometimes": core.TraceNotAssessable,
	} {
		doc := threeTierDoc(t)
		for i, n := range doc.Nodes {
			if n.ID == ttLB {
				doc.Nodes[i].Capability = map[string]string{"internal": value}
			}
		}
		s := blockedStep(openservices.BuildTrace(canvasIR(t, doc), "", ttLB, "0.0.0.0/0", "tcp", 443))
		if s.Decision != want {
			t.Errorf("internal=%q: got %s (%s), want %s", value, s.Decision, s.Reason, want)
		}
	}
}

// A lost route or gateway stops new traffic coming in, not only traffic going out.
func TestInternetEntry_RemovedRouteDenies(t *testing.T) {
	ir := core.WithRouteRemoved(entryIR(t, entry{"ROUTE_B": routeToIGW}), "aws_route_table.a", "0.0.0.0/0")
	ir = core.WithRouteRemoved(ir, "aws_route_table.b", "0.0.0.0/0")
	s := blockedStep(openservices.BuildTrace(ir, "", "aws_lb.web", "0.0.0.0/0", "tcp", 443))
	if s.Decision != core.TraceDeny || s.Step != "route_selection" || strings.Contains(s.Reason, "!!") {
		t.Errorf("got %s at %q (%s), want a readable deny at the route", s.Decision, s.Step, s.Reason)
	}
}

// Routing is decided for the caller's own address when the request names one.
func TestInternetEntry_SourceAddress(t *testing.T) {
	office := strings.Replace(routeToIGW, "0.0.0.0/0", "203.0.113.0/24", 1)
	ir := entryIR(t, entry{"ROUTE_A": office, "ROUTE_B": office})
	for _, c := range []struct {
		cidr string
		want core.TraceDecision
	}{
		{"203.0.113.7/32", core.TraceAllow},
		{"203.0.113.7", core.TraceAllow},
		{"198.51.100.7/32", core.TraceDeny},
		{"0.0.0.0/0", core.TraceNotAssessable}, // only some of the internet can get in
		{"10.0.9.9/32", core.TraceNotAssessable},
		{"not-an-address", core.TraceNotAssessable},
	} {
		if s := blockedStep(openservices.BuildTrace(ir, "", "aws_lb.web", c.cidr, "tcp", 443)); s.Decision != c.want {
			t.Errorf("from %s: got %s at %q (%s), want %s", c.cidr, s.Decision, s.Step, s.Reason, c.want)
		}
	}
}

// Every shipped design with a journey from the internet, checked by hand against its own files: which
// gateway the entry point's subnets route to, and whether its public address is declared or AWS's default.
func TestInternetEntry_ShippedDesigns(t *testing.T) {
	template := func(id string) *core.IR {
		tpl, err := templates.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		return canvasIR(t, tpl.Canvas)
	}
	for _, c := range []struct {
		name, entry, gateway string
		ir                   *core.IR
		assumed              bool
	}{
		// golden/aws/alb.tf: internal = false, in the three public subnets of network.tf.
		{"golden Terraform", "aws_lb.payments", "aws_internet_gateway.payments", realGoldenIR(t), false},
		// The template leaves the scheme out, so it is internet-facing by AWS's default.
		{"three-tier-vpc", "aws_lb.web", "aws_internet_gateway.igw", template("three-tier-vpc"), true},
		{"simple-aws-network", "aws_lb.simple", "", template("simple-aws-network"), false},
		{"enterprise-aws-network", "aws_lb.production", "aws_internet_gateway.prod", template("enterprise-aws-network"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := openservices.BuildTrace(c.ir, "", c.entry, "0.0.0.0/0", "tcp", 443)
			if !tr.Allowed {
				t.Fatalf("blocked: %s", tr.Concise)
			}
			if rs := routeSelectionStep(t, tr); !strings.Contains(rs.Reason, c.gateway) || !strings.Contains(rs.Reason, "aws_internet_gateway.") {
				t.Errorf("route reason %q does not name the gateway %s", rs.Reason, c.gateway)
			}
			if got := publicAddressStep(t, tr).Provenance.Kind == core.KindAssumed; got != c.assumed {
				t.Errorf("public address assumed = %v, want %v", got, c.assumed)
			}
		})
	}
}
