package reachability

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"preflight/core"
	"preflight/ingest"
	awsprovider "preflight/providers/aws"
	"preflight/tests/aws-conformance/harness"
	"preflight/tests/openservices"
)

// Two VPCs, open security groups and AWS's own default network ACLs, so that only the rule under test can
// decide. Each %NAME% is a setting a test fills in; one left out is not declared.
const bundle = `
resource "aws_vpc" "a" { cidr_block = "10.1.0.0/16" }
resource "aws_vpc" "b" { cidr_block = "10.2.0.0/16" }
resource "aws_internet_gateway" "a" { vpc_id = %GATEWAY_VPC% }
resource "aws_eip" "nat" { domain = "vpc" }
resource "aws_nat_gateway" "a" {
  subnet_id     = aws_subnet.nat.id
  allocation_id = aws_eip.nat.id
}
resource "aws_subnet" "nat" {
  vpc_id     = aws_vpc.a.id
  cidr_block = "10.1.0.0/24"
}
resource "aws_subnet" "a1" {
  vpc_id     = aws_vpc.a.id
  cidr_block = "10.1.1.0/24"
}
resource "aws_subnet" "a2" {
  vpc_id     = aws_vpc.a.id
  cidr_block = "10.1.2.0/24"
}
resource "aws_subnet" "b" {
  vpc_id     = aws_vpc.b.id
  cidr_block = "10.2.1.0/24"
}
resource "aws_route_table" "a1" {
  vpc_id = aws_vpc.a.id
  %ROUTE_A1%
}
resource "aws_route_table" "a2" {
  vpc_id = aws_vpc.a.id
  %ROUTE_A2%
}
resource "aws_route_table" "b" {
  vpc_id = aws_vpc.b.id
  %ROUTE_B%
}
resource "aws_route_table_association" "a1" {
  subnet_id      = aws_subnet.a1.id
  route_table_id = aws_route_table.a1.id
}
resource "aws_route_table_association" "a2" {
  subnet_id      = aws_subnet.a2.id
  route_table_id = aws_route_table.a2.id
}
resource "aws_route_table_association" "b" {
  subnet_id      = aws_subnet.b.id
  route_table_id = aws_route_table.b.id
}
resource "aws_security_group" "a" {
  vpc_id = aws_vpc.a.id
  %OPEN%
}
resource "aws_security_group" "b" {
  vpc_id = aws_vpc.b.id
  %OPEN%
}
resource "aws_lb" "web" {
  subnets         = [aws_subnet.a1.id, aws_subnet.a2.id]
  security_groups = [aws_security_group.a.id]
  %LB%
}
resource "aws_instance" "web" {
  subnet_id              = aws_subnet.a1.id
  vpc_security_group_ids = [aws_security_group.a.id]
  %INSTANCE%
}
resource "aws_db_subnet_group" "a" { subnet_ids = [aws_subnet.a1.id, aws_subnet.a2.id] }
resource "aws_db_instance" "a" {
  db_subnet_group_name   = aws_db_subnet_group.a.name
  vpc_security_group_ids = [aws_security_group.a.id]
  %DB%
}
resource "aws_db_subnet_group" "b" { subnet_ids = [aws_subnet.b.id] }
resource "aws_db_instance" "b" {
  db_subnet_group_name   = aws_db_subnet_group.b.name
  vpc_security_group_ids = [aws_security_group.b.id]
}
%EXTRA%
`

const (
	openRules = `ingress {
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
  }`
	toGateway = `route {
    cidr_block = "0.0.0.0/0"
    gateway_id = aws_internet_gateway.a.id
  }`
	toNAT = `route {
    cidr_block     = "0.0.0.0/0"
    nat_gateway_id = aws_nat_gateway.a.id
  }`
	peering = `resource "aws_vpc_peering_connection" "ab" {
  vpc_id      = aws_vpc.a.id
  peer_vpc_id = aws_vpc.b.id
}`

	webLB, webInstance, dbInA, dbInB = "aws_lb.web", "aws_instance.web", "aws_db_instance.a", "aws_db_instance.b"
)

type settings map[string]string

func design(t *testing.T, set settings) *core.IR {
	t.Helper()
	gatewayVPC := set["GATEWAY_VPC"]
	if gatewayVPC == "" {
		gatewayVPC = "aws_vpc.a.id"
	}
	src := strings.ReplaceAll(bundle, "%GATEWAY_VPC%", gatewayVPC)
	for _, name := range []string{"ROUTE_A1", "ROUTE_A2", "ROUTE_B", "LB", "INSTANCE", "DB", "EXTRA"} {
		src = strings.ReplaceAll(src, "%"+name+"%", set[name])
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(strings.ReplaceAll(src, "%OPEN%", openRules)), 0o644); err != nil {
		t.Fatal(err)
	}
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	res, err := ingest.Ingest(dir, reg, 1)
	if err != nil || res.IR == nil {
		t.Fatalf("ingest: %v %+v", err, res.Insufficient)
	}
	return res.IR
}

// check asserts the decision at one step of a trace.
func check(t *testing.T, spec harness.Spec, what string, tr core.Trace, step string, want core.TraceDecision) core.TraceStep {
	t.Helper()
	for _, s := range tr.Steps {
		if s.Step == step {
			if s.Decision != want {
				t.Errorf("%s (%s): %s: %s is %s (%s), want %s — see %s", spec.ID, spec.Rule, what, step, s.Decision, s.Reason, want, spec.Source)
			}
			return s
		}
	}
	t.Errorf("%s: %s: the trace has no %s step: %+v", spec.ID, what, step, tr.Steps)
	return core.TraceStep{}
}

func fromInternet(ir *core.IR, dest string) core.Trace {
	return openservices.BuildTrace(ir, "", dest, "0.0.0.0/0", "tcp", 443)
}

func TestInternetGateway_001_NoRouteNoInternet(t *testing.T) {
	spec := harness.Verify(t, harness.Spec{
		ID:            "INTERNET-IGW-001",
		Rule:          "Because there is no route to the internet gateway, instances in a private subnet can't communicate with the internet, even if they have public IP addresses.",
		Source:        "https://docs.aws.amazon.com/vpc/latest/userguide/VPC_Internet_Gateway.html",
		Scenario:      "An instance with a public address and an open security group, in a subnet with and without a route to the VPC's internet gateway.",
		Configuration: "aws_instance with associate_public_ip_address = true; its route table has 0.0.0.0/0 -> the internet gateway, or no route",
		Request:       "Trace the internet -> instance on tcp/443.",
		Expected:      "With the route: allowed. Without it: denied at route_selection, although the address and the security group are open.",
	})
	public := settings{"INSTANCE": "associate_public_ip_address = true", "ROUTE_A1": toGateway}
	if tr := fromInternet(design(t, public), webInstance); !tr.Allowed {
		t.Errorf("%s: with a gateway route the instance must be reachable: %s — see %s", spec.ID, tr.Concise, spec.Source)
	}
	delete(public, "ROUTE_A1")
	check(t, spec, "without the route", fromInternet(design(t, public), webInstance), "route_selection", core.TraceDeny)
}

func TestInternetGateway_002_PublicAddressRequired(t *testing.T) {
	spec := harness.Verify(t, harness.Spec{
		ID:            "INTERNET-IGW-002",
		Rule:          "To enable communication over the internet for IPv4, an instance must have a public IPv4 address.",
		Source:        "https://docs.aws.amazon.com/vpc/latest/userguide/VPC_Internet_Gateway.html",
		Scenario:      "An instance in a subnet routed to the internet gateway, launched without a public address.",
		Configuration: "aws_instance with associate_public_ip_address = false; 0.0.0.0/0 -> the internet gateway",
		Request:       "Trace the internet -> instance on tcp/443.",
		Expected:      "The route allows, and public_address denies.",
	})
	tr := fromInternet(design(t, settings{"INSTANCE": "associate_public_ip_address = false", "ROUTE_A1": toGateway}), webInstance)
	check(t, spec, "routed to the gateway", tr, "route_selection", core.TraceAllow)
	check(t, spec, "no public address", tr, "public_address", core.TraceDeny)
}

func TestInternetGateway_003_MustBeAttachedToTheVPC(t *testing.T) {
	spec := harness.Verify(t, harness.Spec{
		ID:            "INTERNET-IGW-003",
		Rule:          "To use an internet gateway, you must attach it to a VPC and configure routing.",
		Source:        "https://docs.aws.amazon.com/vpc/latest/userguide/VPC_Internet_Gateway.html",
		Scenario:      "An instance with a public address in VPC A, whose route table names an internet gateway attached to VPC A, to VPC B, or to a VPC that cannot be read.",
		Configuration: "aws_internet_gateway with vpc_id = VPC A, VPC B, or a variable; 0.0.0.0/0 -> that gateway",
		Request:       "Trace the internet -> instance on tcp/443.",
		Expected:      "Attached to VPC A: route_selection allows. To VPC B: denied. Not readable: not_assessable.",
	})
	for vpc, want := range map[string]core.TraceDecision{
		"aws_vpc.a.id": core.TraceAllow, "aws_vpc.b.id": core.TraceDeny, "var.vpc": core.TraceNotAssessable,
	} {
		tr := fromInternet(design(t, settings{"INSTANCE": "associate_public_ip_address = true", "ROUTE_A1": toGateway, "GATEWAY_VPC": vpc}), webInstance)
		check(t, spec, "gateway attached to "+vpc, tr, "route_selection", want)
	}
}

func TestNATGateway_001_LetsNothingIn(t *testing.T) {
	spec := harness.Verify(t, harness.Spec{
		ID:            "INTERNET-NAT-001",
		Rule:          "Instances in a private subnet can connect to services outside the VPC through a NAT gateway, but external services can't initiate a connection with those instances.",
		Source:        "https://docs.aws.amazon.com/vpc/latest/userguide/vpc-nat-gateway.html",
		Scenario:      "A subnet whose default route is a NAT gateway, holding an instance with a public address.",
		Configuration: "0.0.0.0/0 -> NAT gateway; aws_instance with associate_public_ip_address = true",
		Request:       "Trace the internet -> instance on tcp/443.",
		Expected:      "Denied at route_selection: the NAT gateway lets connections out, not in.",
	})
	tr := fromInternet(design(t, settings{"INSTANCE": "associate_public_ip_address = true", "ROUTE_A1": toNAT}), webInstance)
	check(t, spec, "behind a NAT gateway", tr, "route_selection", core.TraceDeny)
}

func TestLoadBalancerScheme_001_InternalIsNotPublic(t *testing.T) {
	spec := harness.Verify(t, harness.Spec{
		ID:            "INTERNET-ELB-SCHEME-001",
		Rule:          "The nodes of an internal load balancer have only private IP addresses, so it can route requests only from clients with access to its VPC.",
		Source:        "https://docs.aws.amazon.com/elasticloadbalancing/latest/APIReference/API_CreateLoadBalancer.html",
		Scenario:      "An internal load balancer in public subnets, asked for by the internet and by an instance in its own VPC.",
		Configuration: "aws_lb with internal = true; both its subnets route 0.0.0.0/0 -> the internet gateway",
		Request:       "Trace the internet -> load balancer, and an instance in the VPC -> load balancer, on tcp/443.",
		Expected:      "The internet is denied at public_address. The instance gets through.",
	})
	ir := design(t, settings{"LB": "internal = true", "ROUTE_A1": toGateway, "ROUTE_A2": toGateway})
	check(t, spec, "from the internet", fromInternet(ir, webLB), "public_address", core.TraceDeny)
	if tr := openservices.BuildTrace(ir, webInstance, webLB, "", "tcp", 443); !tr.Allowed {
		t.Errorf("%s: a client inside the VPC must reach an internal load balancer: %s", spec.ID, tr.Concise)
	}
}

func TestLoadBalancerScheme_002_DefaultIsInternetFacing(t *testing.T) {
	spec := harness.Verify(t, harness.Spec{
		ID:            "INTERNET-ELB-SCHEME-002",
		Rule:          "The default scheme is an internet-facing load balancer, and the nodes of an internet-facing load balancer have public IP addresses.",
		Source:        "https://docs.aws.amazon.com/elasticloadbalancing/latest/APIReference/API_CreateLoadBalancer.html",
		Scenario:      "A load balancer whose scheme is not declared, and one whose scheme is declared but cannot be read.",
		Configuration: "aws_lb with no internal argument, or internal = var.internal; both its subnets route 0.0.0.0/0 -> the internet gateway",
		Request:       "Trace the internet -> load balancer on tcp/443.",
		Expected:      "Not declared: public_address allows, tagged assumed because it rests on AWS's default. Unreadable: not_assessable, never the default.",
	})
	routed := settings{"ROUTE_A1": toGateway, "ROUTE_A2": toGateway}
	if s := check(t, spec, "scheme not declared", fromInternet(design(t, routed), webLB), "public_address", core.TraceAllow); s.Provenance.Kind != core.KindAssumed {
		t.Errorf("%s: an answer from a default must be tagged assumed, got %q", spec.ID, s.Provenance.Kind)
	}
	routed["LB"], routed["EXTRA"] = "internal = var.internal", `variable "internal" {}`
	check(t, spec, "scheme not readable", fromInternet(design(t, routed), webLB), "public_address", core.TraceNotAssessable)
}

func TestLoadBalancerScheme_003_GatewayLoadBalancerHasNone(t *testing.T) {
	spec := harness.Verify(t, harness.Spec{
		ID:            "INTERNET-ELB-SCHEME-003",
		Rule:          "You can't specify a scheme for a Gateway Load Balancer.",
		Source:        "https://docs.aws.amazon.com/elasticloadbalancing/latest/APIReference/API_CreateLoadBalancer.html",
		Scenario:      "A Gateway Load Balancer, whose scheme is necessarily not declared.",
		Configuration: "aws_lb with load_balancer_type = \"gateway\"; both its subnets route 0.0.0.0/0 -> the internet gateway",
		Request:       "Trace the internet -> load balancer on tcp/443.",
		Expected:      "public_address is not_assessable: the internet-facing default is not applied to a type that has no scheme.",
	})
	ir := design(t, settings{"LB": "load_balancer_type = \"gateway\"", "ROUTE_A1": toGateway, "ROUTE_A2": toGateway})
	check(t, spec, "scheme not applicable", fromInternet(ir, webLB), "public_address", core.TraceNotAssessable)
}

func TestLoadBalancerSubnets_001_MustBePublic(t *testing.T) {
	spec := harness.Verify(t, harness.Spec{
		ID:            "INTERNET-ELB-SUBNET-001",
		Rule:          "An internet-facing load balancer must have public subnets, and a public subnet has a route to the VPC's internet gateway; attached to a private subnet, clients cannot connect to it.",
		Source:        "https://docs.aws.amazon.com/elasticloadbalancing/latest/application/load-balancer-troubleshooting.html",
		Scenario:      "An internet-facing load balancer in two public subnets, in none, and in one of each.",
		Configuration: "aws_lb with internal = false in two subnets, whose route tables do or do not route to the internet gateway",
		Request:       "Trace the internet -> load balancer on tcp/443.",
		Expected:      "Both public: allowed. Neither: denied at route_selection. One of each: not_assessable, because only part of the load balancer can be reached.",
	})
	facing := func(a1, a2 string) core.Trace {
		return fromInternet(design(t, settings{"LB": "internal = false", "ROUTE_A1": a1, "ROUTE_A2": a2}), webLB)
	}
	if tr := facing(toGateway, toGateway); !tr.Allowed {
		t.Errorf("%s: a load balancer in public subnets must be reachable: %s — see %s", spec.ID, tr.Concise, spec.Source)
	}
	check(t, spec, "private subnets", facing("", ""), "route_selection", core.TraceDeny)
	check(t, spec, "one private subnet", facing(toGateway, ""), "route_selection", core.TraceNotAssessable)
}

func TestRDSPublicAccess_001_PrivateWhenNotPubliclyAccessible(t *testing.T) {
	spec := harness.Verify(t, harness.Spec{
		ID:            "INTERNET-RDS-PUBLIC-001",
		Rule:          "When a DB instance isn't publicly accessible, it is an internal DB instance with a DNS name that resolves to a private IP address. The default when PubliclyAccessible is not specified depends on whether a DBSubnetGroup is specified.",
		Source:        "https://docs.aws.amazon.com/AmazonRDS/latest/APIReference/API_CreateDBInstance.html",
		Scenario:      "A database with an open security group in public subnets, declared public, declared private, and not declared either way.",
		Configuration: "aws_db_instance with publicly_accessible = true, = false, or absent; both its subnets route 0.0.0.0/0 -> the internet gateway",
		Request:       "Trace the internet -> database on tcp/443.",
		Expected:      "true: allowed. false: denied at public_address. Absent: not_assessable, because AWS documents no single default.",
	})
	for declared, want := range map[string]core.TraceDecision{
		"publicly_accessible = true":  core.TraceAllow,
		"publicly_accessible = false": core.TraceDeny,
		"":                            core.TraceNotAssessable,
	} {
		tr := fromInternet(design(t, settings{"DB": declared, "ROUTE_A1": toGateway, "ROUTE_A2": toGateway}), dbInA)
		check(t, spec, "with "+declared, tr, "public_address", want)
		if want == core.TraceAllow && !tr.Allowed {
			t.Errorf("%s: a public database in public subnets must be reachable: %s", spec.ID, tr.Concise)
		}
	}
}

func TestRDSPublicAccess_002_SubnetsMustBePublic(t *testing.T) {
	spec := harness.Verify(t, harness.Spec{
		ID:            "INTERNET-RDS-PUBLIC-002",
		Rule:          "For a DB instance to be publicly accessible, all of the subnets in its DB subnet group must be public.",
		Source:        "https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/USER_VPC.WorkingWithRDSInstanceinaVPC.html",
		Scenario:      "A database declared publicly accessible with an open security group, whose subnets have no route to the internet gateway, or where only one does.",
		Configuration: "aws_db_instance with publicly_accessible = true; no route, or a route in one of its two subnets",
		Request:       "Trace the internet -> database on tcp/443.",
		Expected:      "No public subnet: denied at route_selection. One of two: not allowed.",
	})
	none := fromInternet(design(t, settings{"DB": "publicly_accessible = true"}), dbInA)
	check(t, spec, "in private subnets", none, "route_selection", core.TraceDeny)
	one := fromInternet(design(t, settings{"DB": "publicly_accessible = true", "ROUTE_A1": toGateway}), dbInA)
	check(t, spec, "in one public subnet", one, "route_selection", core.TraceNotAssessable)
}

func TestVPC_001_IsolatedFromOtherVPCs(t *testing.T) {
	spec := harness.Verify(t, harness.Spec{
		ID:            "VPC-ISOLATION-001",
		Rule:          "A VPC is logically isolated from other virtual networks in the AWS Cloud.",
		Source:        "https://docs.aws.amazon.com/vpc/latest/userguide/how-it-works.html",
		Scenario:      "An instance and a database in two different VPCs with nothing joining them, and open security groups.",
		Configuration: "aws_instance in VPC A, aws_db_instance in VPC B, each subnet with its own route table and no route to the other VPC",
		Request:       "Trace instance -> database and database -> instance on tcp/5432.",
		Expected:      "Both denied at route_selection. The same trace inside one VPC is allowed.",
	})
	ir := design(t, nil)
	check(t, spec, "A to B", openservices.BuildTrace(ir, webInstance, dbInB, "", "tcp", 5432), "route_selection", core.TraceDeny)
	check(t, spec, "B to A", openservices.BuildTrace(ir, dbInB, webInstance, "", "tcp", 5432), "route_selection", core.TraceDeny)
	if tr := openservices.BuildTrace(ir, webInstance, dbInA, "", "tcp", 5432); !tr.Allowed {
		t.Errorf("%s: within one VPC the same request must pass: %s", spec.ID, tr.Concise)
	}
}

func TestVPC_002_PeeringNeedsRoutes(t *testing.T) {
	spec := harness.Verify(t, harness.Spec{
		ID:            "VPC-PEERING-001",
		Rule:          "To enable private IPv4 traffic between instances in peered VPCs, you must add a route to the route tables associated with the subnets for both instances.",
		Source:        "https://docs.aws.amazon.com/vpc/latest/peering/vpc-peering-routing.html",
		Scenario:      "Two VPCs joined by a peering connection, with and without a route to it.",
		Configuration: "aws_vpc_peering_connection between VPC A and VPC B; optionally 10.2.0.0/16 -> the peering connection in the instance's route table",
		Request:       "Trace instance (VPC A) -> database (VPC B) on tcp/5432.",
		Expected:      "Routing through a peering connection is not modelled, so both are not_assessable: never allowed because the VPCs are joined, and never called isolated.",
	})
	route := `route {
    cidr_block                = "10.2.0.0/16"
    vpc_peering_connection_id = aws_vpc_peering_connection.ab.id
  }`
	for what, set := range map[string]settings{
		"peered, no route": {"EXTRA": peering},
		"peered, routed":   {"EXTRA": peering, "ROUTE_A1": route},
	} {
		tr := openservices.BuildTrace(design(t, set), webInstance, dbInB, "", "tcp", 5432)
		check(t, spec, what, tr, "route_selection", core.TraceNotAssessable)
	}
}
