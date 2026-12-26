package server_test

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
	"preflight/server"
)

// drawnDesign is a design with its workload, as the app saves it.
type drawnDesign struct {
	Canvas   core.CanvasDocument `json:"canvas"`
	Workload core.Workload       `json:"workload"`
}

func readDesign(t *testing.T, file string) (d drawnDesign) {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + file)
	if err == nil {
		err = json.Unmarshal(raw, &d)
	}
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func problemsOf(t *testing.T, d drawnDesign) server.DeriveResponse {
	t.Helper()
	return deriveOK(t, server.DeriveRequest{Canvas: d.Canvas, Workload: &d.Workload}, nil)
}

func (d drawnDesign) with(change core.CanvasChange) drawnDesign {
	d.Canvas = change.ApplyTo(d.Canvas)
	return d
}

func mustFix(problems []core.DesignProblem) (out []core.DesignProblem) {
	for _, p := range problems {
		if p.Level == core.ProblemMustFix {
			out = append(out, p)
		}
	}
	return out
}

// workingIn is every connection and journey that gets through, by the answer of a test and not that of the finder.
func workingIn(t *testing.T, d drawnDesign) map[string]string {
	t.Helper()
	out := map[string]string{}
	r := checkDrawn(t, d)
	for _, c := range r.Connections {
		if c.Status == core.HopWorks {
			out["connection "+c.EdgeID] = c.Reason
		}
	}
	for _, j := range r.Journeys {
		if j.Flows && !j.NotAssessable {
			out["journey "+j.JourneyID] = "flows"
		}
	}
	return out
}

// checkDrawn tests a design the way the button does, without storing anything.
func checkDrawn(t *testing.T, d drawnDesign) core.DesignCheck {
	t.Helper()
	registry, services := drawingFacts()
	return core.CheckDesign(ingest.DeriveCanvasIR(d.Canvas, registry), services, d.Workload)
}

var drawingFacts = sync.OnceValues(func() (providers.Registry, core.ServiceCatalogue) {
	registry, err := awsprovider.Load()
	if err != nil {
		panic(err)
	}
	data, err := awsprovider.LoadServices()
	if err != nil {
		panic(err)
	}
	return registry, core.NewServiceCatalogue(data.Services)
})

// The first design a person drew in Preflight. Six things stood between them and "works", and the app named them one at a
// time. All of them have to be found at once, also those that hide behind another.
func TestProblems_OfTheFirstDesignAreFoundAtOnce(t *testing.T) {
	d := readDesign(t, "first-design.json")
	got := problemsOf(t, d)
	for _, want := range []struct {
		id, title, fix string
		arrow          string // one it stops
		parts          int
	}{
		{"subnet_range:network_boundary-3", "4 subnets have address ranges AWS would refuse", "Give all 4 subnets their own range", "connection-17", 4},
		{"gateway_place:config-7", `The NAT gateway "Internet Access" has no way to the internet from Private Subnet A`, "Move Internet Access to Public Subnet A", "", 0},
		{"too_few_zones:managed_database-18", "Amazon Aurora needs subnets in 2 zones, and it has one", "Put Amazon Aurora in a second zone too", "connection-19", 0},
		{"rule_unreadable:config-12", `The network ACL "Private" has a rule AWS would not take`, "Repair the rule", "connection-19", 0},
		{"network_acl:config-6", `The network ACL "Public" stops 1 connection`, "Extend rule 10 to port 65535", "connection-17", 0},
		{"no_security_group:compute-16", "Amazon EC2 has no security group", "Give Amazon EC2 a security group", "connection-17", 0},
		{"security_group_out:config-15", `The security group "ELB" lets nothing out`, "Let traffic out to Amazon EC2", "connection-17", 0},
	} {
		i := slices.IndexFunc(got.Problems, func(p core.DesignProblem) bool { return p.ID == want.id })
		if i < 0 {
			t.Errorf("%s was not found", want.id)
			continue
		}
		p := got.Problems[i]
		if p.Level != core.ProblemMustFix || p.Title != want.title || len(p.Fixes) == 0 || p.Fixes[0].Label != want.fix || len(p.Parts) != want.parts {
			t.Errorf("%s: %q with the fixes %v and %d parts, want %q, %q and %d", want.id, p.Title, labels(p), len(p.Parts), want.title, want.fix, want.parts)
		}
		if want.arrow != "" && !slices.Contains(p.Arrows, want.arrow) {
			t.Errorf("%s stops %v, want %s among them", want.id, p.Arrows, want.arrow)
		}
	}
	test := tested(t, memoryStore(t), d.Canvas, &d.Workload)
	if !sameList(got.Problems, test.Problems) || !sameList(got.FixAll, test.FixAll) {
		t.Error("a test gives another list than drawing does")
	}
}

func labels(p core.DesignProblem) (out []string) {
	for _, f := range p.Fixes {
		out = append(out, f.Label)
	}
	return out
}

func sameList(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// Pressing the offered buttons, nothing else, ends with every connection answered: with one press, or one after another.
func TestProblems_OfTheFirstDesignAreGoneAfterPressingWhatIsOffered(t *testing.T) {
	for _, file := range []string{"first-design.json", "first-design-third-try.json"} {
		d := readDesign(t, file)
		all := problemsOf(t, d).FixAll
		if all == nil {
			t.Fatalf("%s: no way to fix all at once", file)
		}
		everythingWorks(t, file+", all at once", d.with(all.Change))

		pressed := []string{}
		for {
			must := mustFix(problemsOf(t, d).Problems)
			if len(must) == 0 {
				break
			}
			if len(must[0].Fixes) == 0 || len(pressed) > 20 {
				t.Fatalf("%s: stuck at %q after %v", file, must[0].Title, pressed)
			}
			pressed = append(pressed, must[0].Fixes[0].Label)
			d = d.with(must[0].Fixes[0].Change)
		}
		everythingWorks(t, fmt.Sprintf("%s, after %v", file, pressed), d)
	}
}

func everythingWorks(t *testing.T, what string, d drawnDesign) {
	t.Helper()
	if must := mustFix(problemsOf(t, d).Problems); len(must) > 0 {
		t.Errorf("%s: still to fix: %q", what, must[0].Title)
	}
	for _, c := range checkDrawn(t, d).Connections {
		if c.Status != core.HopWorks {
			t.Errorf("%s: %s: %s", what, c.Status, c.Reason)
		}
	}
	if len(checkDrawn(t, d).Connections) == 0 {
		t.Errorf("%s: no connection was checked", what)
	}
}

// sketch draws a design part by part.
type sketch struct {
	t *testing.T
	drawnDesign
}

// starter is a network to begin with, in eu-west-1.
func starter(t *testing.T, databaseSubnets bool) *sketch {
	t.Helper()
	got, err := server.StarterNetworkOf(core.StarterNetwork{Region: "eu-west-1", Range: "10.0.0.0/12", Zones: 2, DatabaseSubnets: databaseSubnets})
	if err != nil {
		t.Fatal(err)
	}
	return &sketch{t, drawnDesign{Canvas: got.Canvas, Workload: core.Workload{Regions: []string{"eu-west-1"}, NetworkRanges: []core.NetworkRange{{Region: "eu-west-1", CIDR: "10.0.0.0/12"}}}}}
}

func (s *sketch) node(id string) *core.CanvasNode {
	s.t.Helper()
	for i := range s.Canvas.Nodes {
		if s.Canvas.Nodes[i].ID == id {
			return &s.Canvas.Nodes[i]
		}
	}
	s.t.Fatalf("no %q in the drawing", id)
	return nil
}

var drawnAs = map[string]core.NodeType{"aws_lb": core.NodeTypeLoadBalancer, "aws_instance": core.NodeTypeCompute, "aws_db_instance": core.NodeTypeManagedDatabase,
	"aws_rds_cluster": core.NodeTypeManagedDatabase, "aws_dynamodb_table": core.NodeTypeManagedDatabase, "aws_s3_bucket": core.NodeTypeObjectStore,
	"aws_sqs_queue": core.NodeTypeQueueStream, "aws_ecs_service": core.NodeTypeContainerWorkload, "aws_eks_cluster": core.NodeTypeContainerWorkload,
	"aws_lambda_function": core.NodeTypeCompute, "aws_autoscaling_group": core.NodeTypeCompute, "aws_elasticache_replication_group": core.NodeTypeCache}

// add draws a part. in are the parts it stands in and with those it uses, such as its security group.
func (s *sketch) add(id, service string, in, with []string, settings ...string) *sketch {
	n := core.CanvasNode{ID: id, Type: core.NodeTypeNetworkBoundary, Label: id, Capability: map[string]string{}, ServiceID: service}
	if t, ok := drawnAs[service]; ok {
		n.Type = t
	}
	for i := 0; i < len(settings); i += 2 {
		if settings[i] == "load_balancer_type" {
			n.Sizing = map[string]string{settings[i]: settings[i+1]}
			continue
		}
		if n.ServiceSettings == nil {
			n.ServiceSettings = map[string]string{}
		}
		n.ServiceSettings[settings[i]] = settings[i+1]
	}
	s.Canvas.Nodes = append(s.Canvas.Nodes, n)
	for _, to := range in {
		s.join(core.EdgeTypeContainedIn, id, to)
	}
	for _, to := range with {
		s.join(core.EdgeTypeDependsOn, id, to)
	}
	return s
}

func (s *sketch) join(t core.EdgeType, from, to string) {
	s.Canvas.Edges = append(s.Canvas.Edges, core.CanvasEdge{ID: string(t) + ":" + from + ":" + to, Type: t, From: from, To: to})
}

func (s *sketch) leave(from, to string) {
	s.Canvas.Edges = slices.DeleteFunc(s.Canvas.Edges, func(e core.CanvasEdge) bool { return e.From == from && e.To == to })
}

// calls draws a connection between two services.
func (s *sketch) calls(from, to string) *sketch {
	s.Canvas.Edges = append(s.Canvas.Edges, core.CanvasEdge{ID: from + ">" + to, Type: core.EdgeTypeRoutesTo, From: from, To: to})
	return s
}

// shop is a load balancer, a server and a database where they belong. Everything in it works.
func shop(t *testing.T) *sketch {
	s := starter(t, true).
		add("balancer", "aws_lb", []string{"public-a", "public-b"}, []string{"public-group"}, "load_balancer_type", "application").
		add("server", "aws_instance", []string{"private-a"}, []string{"private-group"}).
		add("orders", "aws_db_instance", []string{"database-a", "database-b"}, []string{"database-group"}, "engine", "postgres")
	return s.calls("balancer", "server").calls("server", "orders")
}

func TestProblems_ADesignWhereEverythingWorksHasNone(t *testing.T) {
	for _, s := range []*sketch{starter(t, false), starter(t, true), shop(t)} {
		if got := problemsOf(t, s.drawnDesign); len(got.Problems) > 0 || got.FixAll != nil {
			t.Errorf("%q", got.Problems[0].Title)
		}
	}
	everythingWorks(t, "the shop", shop(t).drawnDesign)
}

func TestProblems_OneOfEachKind(t *testing.T) {
	const must, advice = core.ProblemMustFix, core.ProblemAdvice
	closed := func(rules ...core.CanvasSecurityGroupRule) []core.CanvasSecurityGroupRule { return rules }
	acl := func(s *sketch, subnet string, rules ...core.CanvasNACLRule) {
		s.add("acl", "aws_network_acl", nil, nil)
		s.node("acl").NACLRules = rules
		s.join(core.EdgeTypeDependsOn, subnet, "acl")
	}
	open := func(direction string, number, from, to int) core.CanvasNACLRule {
		return core.CanvasNACLRule{Direction: direction, Number: number, Protocol: "tcp", FromPort: from, ToPort: to, CIDRBlock: "0.0.0.0/0", Action: "allow"}
	}
	secondVPC := func(s *sketch, cidr, joinedBy string) {
		s.add("other", "aws_vpc", nil, nil)
		s.node("other").CIDRBlock = cidr
		if joinedBy != "" {
			s.add("link", joinedBy, nil, nil)
			s.join(core.EdgeTypeDependsOn, "link", "vpc")
			s.join(core.EdgeTypeDependsOn, "link", "other")
		}
	}
	for _, c := range []struct {
		name  string
		draw  func(*sketch)
		id    string
		level core.ProblemLevel
		title string
		about string // the part to look at first
		fixes []string
		cited bool
		then  func(*sketch) string // what the first fix must have done, "" when it has
	}{
		{"a VPC with something that is no range", func(s *sketch) { s.node("vpc").CIDRBlock = "ten" }, "network_range:vpc", must, `VPC: "ten" is not a range of addresses`, "vpc",
			[]string{"Give VPC a range"}, true, rangeIs("vpc", "10.0.0.0/16")},
		{"a VPC that is too large", func(s *sketch) { s.node("vpc").CIDRBlock = "10.0.0.0/8" }, "network_range:vpc", must, "VPC: 10.0.0.0/8 is too large", "vpc", []string{"Give VPC a range"}, true, nil},
		{"a VPC that is too small", func(s *sketch) { s.node("vpc").CIDRBlock = "10.0.0.0/30" }, "network_range:vpc", must, "VPC: 10.0.0.0/30 is too small", "vpc", []string{"Give VPC a range"}, true, nil},
		{"a VPC with an IPv6 range", func(s *sketch) { s.node("vpc").CIDRBlock = "2001:db8::/56" }, "network_range:vpc", must, "VPC: 2001:db8::/56 is an IPv6 range, and an IPv4 one belongs here", "vpc", []string{"Give VPC a range"}, true, rangeIs("vpc", "10.0.0.0/16")},
		{"a VPC in a range AWS keeps back", func(s *sketch) { s.node("vpc").CIDRBlock = "127.0.0.0/16" }, "network_range:vpc", must, "VPC: AWS takes no network in 127.0.0.0/8", "vpc", []string{"Give VPC a range"}, true, rangeIs("vpc", "10.0.0.0/16")},
		{"a VPC on the link-local range", func(s *sketch) { s.node("vpc").CIDRBlock = "169.254.0.0/16" }, "network_range:vpc", must, "VPC: AWS takes no network in 169.254.0.0/16", "vpc", []string{"Give VPC a range"}, true, nil},
		{"spaces around a range", func(s *sketch) {
			s.node("vpc").CIDRBlock, s.node("private-a").CIDRBlock = " 10.0.0.0/16 ", "10.0.2.0/24\n"
		}, "", "", "", "", nil, false, nil},
		{"a VPC with no range yet", func(s *sketch) { s.node("vpc").CIDRBlock = "" }, "missing_range:vpc", advice, "VPC has no address range yet", "vpc", []string{"Give VPC a range"}, true, nil},
		{"a subnet outside its VPC", func(s *sketch) { s.node("private-a").CIDRBlock = "192.168.0.0/24" }, "subnet_range:vpc", must, "Private A: 192.168.0.0/24 is outside the range of VPC, 10.0.0.0/16", "private-a",
			[]string{"Give Private A its own range"}, true, rangeIs("private-a", "10.0.2.0/24")},
		{"a subnet that overlaps another", func(s *sketch) { s.node("private-a").CIDRBlock = "10.0.0.0/23" }, "subnet_range:vpc", must, "Private A: 10.0.0.0/23 overlaps Public A, which has 10.0.0.0/24", "private-a",
			[]string{"Give Private A its own range"}, true, nil},
		{"two subnets with one range", func(s *sketch) { s.node("private-a").CIDRBlock = "10.0.0.0/24" }, "subnet_range:vpc", must, "Private A: 10.0.0.0/24 is already the range of Public A", "private-a",
			[]string{"Give Private A its own range", "Give Public A its own range"}, true, nil},
		{"subnets outside a VPC that has room only when all of them move", func(s *sketch) { s.node("vpc").CIDRBlock, s.node("public-a").CIDRBlock = "10.0.0.0/24", "10.0.0.0/24" }, "subnet_range:vpc", must, "5 subnets have address ranges AWS would refuse", "public-b",
			[]string{"Make VPC larger", "Give all 6 subnets their own range"}, true, nil},
		{"a subnet that is too small", func(s *sketch) { s.node("private-a").CIDRBlock = "10.0.2.0/29" }, "subnet_range:vpc", must, "Private A: 10.0.2.0/29 is too small", "private-a",
			[]string{"Give Private A its own range"}, true, rangeIs("private-a", "10.0.2.0/24")},
		{"a subnet with no range yet", func(s *sketch) { s.node("private-a").CIDRBlock = "" }, "missing_range:vpc:subnets", advice, "Private A has no address range yet", "private-a",
			[]string{"Give Private A a range"}, true, rangeIs("private-a", "10.0.2.0/24")},
		{"a range that starts in the middle of itself", func(s *sketch) { s.node("private-a").CIDRBlock = "10.0.2.10/24" }, "range_start:private-a", advice, "Private A: AWS stores 10.0.2.10/24 as 10.0.2.0/24", "private-a",
			[]string{"Write 10.0.2.0/24"}, true, rangeIs("private-a", "10.0.2.0/24")},
		{"a VPC outside the project's range", func(s *sketch) { secondVPC(s, "172.16.0.0/16", "") }, "outside_project_range:other", advice, "other has 172.16.0.0/16, outside the range of the project", "other",
			[]string{"Give other a range of its own"}, false, rangeIs("other", "10.1.0.0/16")},
		{"two VPCs that share addresses and are joined", func(s *sketch) { secondVPC(s, "10.0.0.0/16", "aws_vpc_peering_connection") }, "networks_overlap:vpc+other", must, "VPC and other are joined and have the same addresses", "other",
			[]string{"Give other a range of its own", "Give VPC a range of its own"}, true, nil},
		{"two VPCs that share addresses and are not", func(s *sketch) { secondVPC(s, "10.0.0.0/16", "") }, "", "", "", "", nil, false, nil},
		{"a subnet in no VPC", func(s *sketch) { s.leave("private-b", "vpc") }, "subnet_network:private-b", must, "Private B is in no VPC", "private-b", []string{"Put Private B in VPC"}, true, nil},
		{"a subnet in no VPC that has no range either", func(s *sketch) { s.leave("private-b", "vpc"); s.node("private-b").CIDRBlock = "" }, "subnet_network:private-b", must, "Private B is in no VPC", "private-b",
			[]string{"Put Private B in VPC"}, true, rangeIs("private-b", "10.0.3.0/24")},
		{"a zone of another region", func(s *sketch) { s.node("private-b").AvailabilityZone = "us-east-1b" }, "zone_region:vpc", must, "Private B is in us-east-1b, and the project is in eu-west-1", "private-b",
			[]string{"Move Private B to eu-west-1b"}, true, zoneIs("private-b", "eu-west-1b")},
		{"a region where a zone belongs", func(s *sketch) { s.node("private-b").AvailabilityZone = "eu-west-1" }, "zone_region:vpc", must, `Private B: "eu-west-1" is no Availability Zone`, "private-b",
			[]string{"Move Private B to eu-west-1b"}, true, zoneIs("private-b", "eu-west-1b")},
		{"a zone in capitals", func(s *sketch) { s.node("private-b").AvailabilityZone = "EU-WEST-1B" }, "zone_region:vpc", must, `Private B: "EU-WEST-1B" is no Availability Zone`, "private-b",
			[]string{"Move Private B to eu-west-1b"}, true, zoneIs("private-b", "eu-west-1b")},
		{"a zone with a space behind it", func(s *sketch) { s.node("private-a").AvailabilityZone = "eu-west-1a " }, "zone_region:vpc", must, `Private A: "eu-west-1a " is no Availability Zone`, "private-a",
			[]string{"Move Private A to eu-west-1a"}, true, zoneIs("private-a", "eu-west-1a")},
		{"a zone nobody lists", func(s *sketch) { s.node("private-b").AvailabilityZone = "eu-west-1z" }, "zone_unlisted:vpc", advice, "Private B is in eu-west-1z, which is not among the zones Preflight knows", "private-b",
			[]string{"Move Private B to eu-west-1b"}, false, zoneIs("private-b", "eu-west-1b")},
		{"a zone close to a city", func(s *sketch) { s.node("private-b").AvailabilityZone = "eu-west-1-dub-1a" }, "", "", "", "", nil, false, nil},
		{"a subnet with no zone yet", func(s *sketch) { s.node("private-b").AvailabilityZone = "" }, "missing_zone:vpc", advice, "Private B has no zone yet", "private-b",
			[]string{"Choose a zone for Private B"}, true, zoneIs("private-b", "eu-west-1b")},
		{"a NAT gateway in a private subnet", func(s *sketch) {
			s.leave("nat-gateway-a", "public-a")
			s.join(core.EdgeTypeContainedIn, "nat-gateway-a", "private-a")
		}, "gateway_place:nat-gateway-a", must, "NAT gateway A has no way to the internet from Private A", "nat-gateway-a", []string{"Move NAT gateway A to Public A", "Move NAT gateway A to Public B"}, true, nil},
		{"a NAT gateway in no subnet", func(s *sketch) { s.leave("nat-gateway-a", "public-a") }, "gateway_place:nat-gateway-a", must, "NAT gateway A stands in no subnet", "nat-gateway-a",
			[]string{"Move NAT gateway A to Public A", "Move NAT gateway A to Public B"}, true, nil},
		{"a load balancer in one zone", func(s *sketch) { s.leave("balancer", "public-b") }, "too_few_zones:balancer", must, "balancer needs subnets in 2 zones, and it has one", "balancer",
			[]string{"Put balancer in a second zone too"}, true, inSubnet("balancer", "public-b")},
		{"a database in one zone", func(s *sketch) { s.leave("orders", "database-a") }, "too_few_zones:orders", must, "orders needs subnets in 2 zones, and it has one", "orders",
			[]string{"Put orders in a second zone too"}, true, inSubnet("orders", "database-a")},
		{"a service in no subnet", func(s *sketch) { s.leave("server", "private-a") }, "not_in_subnet", must, "server stands in no subnet", "server", []string{"Put server in VPC"}, true, inSubnet("server", "private-a")},
		{"a route to nothing", func(s *sketch) { s.node("public-routes").Routes[0].Target = "gone" }, "route_target:public-routes:0.0.0.0/0:gone", must, "A route of Public routes leads nowhere", "public-routes",
			[]string{"Send it to Internet gateway"}, true, nil},
		{"a route for IPv6", func(s *sketch) {
			s.node("public-routes").Routes = append(s.node("public-routes").Routes, core.CanvasRoute{DestinationCIDR: "::/0", Target: "internet-gateway"})
		}, "", "", "", "", nil, false, nil},
		{"a route with spaces around its range", func(s *sketch) { s.node("public-routes").Routes[0].DestinationCIDR = " 0.0.0.0/0 " }, "", "", "", "", nil, false, nil},
		{"a route with no range", func(s *sketch) { s.node("public-routes").Routes[0].DestinationCIDR = "" }, "route_target:public-routes::internet-gateway", must, "A route of Public routes does not say what it is for", "public-routes",
			[]string{"Send it to Internet gateway"}, true, nil},
		{"a route for something that is no range", func(s *sketch) {
			s.node("public-routes").Routes = append(s.node("public-routes").Routes, core.CanvasRoute{DestinationCIDR: "pl-63a5400a", Target: "internet-gateway"})
		}, "route_target:public-routes:pl-63a5400a:internet-gateway", must, `A route of Public routes is for "pl-63a5400a", which is no range of addresses`, "public-routes", []string{"Remove this route"}, true, nil},
		{"a route Preflight does not follow", func(s *sketch) {
			s.add("partner", "aws_vpn_gateway", nil, nil)
			s.node("public-routes").Routes = append(s.node("public-routes").Routes, core.CanvasRoute{DestinationCIDR: "172.16.0.0/12", Target: "partner"})
		}, "route_not_followed:public-routes:172.16.0.0/12:partner", advice, "Preflight can't follow the route from Public routes to partner yet", "public-routes", nil, false, nil},
		{"a network ACL rule without ports", func(s *sketch) { acl(s, "public-a", open("ingress", 10, 0, 0), open("egress", 10, 0, 65535)) }, "rule_unreadable:acl", must, `The network ACL "acl" has a rule AWS would not take`, "acl",
			[]string{"Repair the rule"}, false, nil},
		{"a network ACL rule with too high a number", func(s *sketch) { acl(s, "public-a", open("ingress", 40000, 1, 65535), open("egress", 10, 1, 65535)) }, "rule_unreadable:acl", must, `The network ACL "acl" has a rule AWS would not take`, "acl",
			[]string{"Repair the rule"}, true, nil},
		{"a network ACL that stops a request", func(s *sketch) { acl(s, "database-a", open("ingress", 10, 1024, 5000), open("egress", 10, 1, 65535)) }, "network_acl:acl", must, `The network ACL "acl" stops 1 connection`, "acl",
			[]string{"Let this traffic through"}, true, nil},
		{"a network ACL that stops the answers", func(s *sketch) { acl(s, "database-a", open("ingress", 10, 1, 65535), open("egress", 10, 1, 65000)) }, "network_acl:acl", must, `The network ACL "acl" stops 1 connection`, "acl",
			[]string{"Extend rule 10 to port 65535"}, true, nil},
		{"a service with no security group", func(s *sketch) { s.leave("server", "private-group") }, "no_security_group:server", must, "server has no security group", "server", []string{"Give server a security group"}, true, nil},
		{"a security group that lets nothing in", func(s *sketch) {
			s.node("database-group").SecurityGroupRules = closed(s.node("database-group").SecurityGroupRules[1])
		}, "security_group_in:database-group", must,
			`The security group "Database group" doesn't let server in`, "database-group", []string{"Let server in"}, true, nil},
		{"a security group that lets nothing out", func(s *sketch) {
			s.node("private-group").SecurityGroupRules = closed(s.node("private-group").SecurityGroupRules[0])
		}, "security_group_out:private-group", must,
			`The security group "Server group" lets nothing out`, "private-group", []string{"Let traffic out to orders", "Let all traffic out"}, true, func(s *sketch) string {
				want := core.CanvasSecurityGroupRule{Direction: "egress", Protocol: "tcp", FromPort: 5432, ToPort: 5432, SourceSecurityGroup: "database-group"}
				if got := s.node("private-group").SecurityGroupRules; len(got) != 2 || !reflect.DeepEqual(got[1], want) {
					return fmt.Sprintf("the group has %+v, want only %+v more", got, want)
				}
				return ""
			}},
		{"a server with no way out to a table", func(s *sketch) {
			s.add("table", "aws_dynamodb_table", nil, nil).calls("server", "table")
			s.node("private-routes-a").Routes = nil
		}, "no_way_out:private-a", must, "Private A has no way to the internet", "private-a", []string{"Send it through NAT gateway A", "Send it through NAT gateway B", "Reach DynamoDB privately"}, true, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := shop(t)
			c.draw(s)
			got := problemsOf(t, s.drawnDesign).Problems
			if c.id == "" {
				if len(got) > 0 {
					t.Errorf("nothing is wrong, and it says %q", got[0].Title)
				}
				everythingWorks(t, c.name, s.drawnDesign)
				return
			}
			i := slices.IndexFunc(got, func(p core.DesignProblem) bool { return p.ID == c.id })
			if i < 0 {
				t.Fatalf("not found. It says %v", titles(got))
			}
			p := got[i]
			if p.Level != c.level || p.Title != c.title || p.About[0] != c.about || !slices.Equal(labels(p), c.fixes) || p.Why == "" || (p.Source != nil) != c.cited {
				t.Errorf("%s %q about %v with %q (%s), cited: %v\nwant %s %q about %s with %q", p.Level, p.Title, p.About, labels(p), p.Why, p.Source != nil, c.level, c.title, c.about, c.fixes)
			}
			if p.Provenance.Kind != core.KindDerived || p.Code != strings.SplitN(c.id, ":", 2)[0] {
				t.Errorf("code %q, provenance %+v", p.Code, p.Provenance)
			}
			if len(p.Fixes) == 0 {
				return
			}
			after := s.with(p.Fixes[0].Change)
			if len(mustFix(got)) == 1 || c.level == advice { // it was the only one
				everythingWorks(t, "after "+p.Fixes[0].Label, after)
			}
			if c.then != nil {
				if wrong := c.then(&sketch{t, after}); wrong != "" {
					t.Error(wrong)
				}
			}
		})
	}
}

// Whoever types a range that a neighbour has sees it at both subnets, and can move either one.
func TestProblems_AnOverlapIsSaidAtBothSubnets(t *testing.T) {
	s := starter(t, false)
	s.node("private-a").CIDRBlock = "10.0.0.128/25"
	d := s.drawnDesign
	problems := mustFix(problemsOf(t, d).Problems)
	if len(problems) != 1 {
		t.Fatalf("got %v", titles(problems))
	}
	want := []core.ProblemPart{{ID: "public-a", Says: "10.0.0.0/24 overlaps Private A, which has 10.0.0.128/25"}, {ID: "private-a", Says: "10.0.0.128/25 overlaps Public A, which has 10.0.0.0/24"}}
	if p := problems[0]; !slices.Equal(p.Parts, want) || len(labels(p)) < 2 || labels(p)[0] != "Give Public A its own range" || labels(p)[1] != "Give Private A its own range" {
		t.Errorf("got %+v with %q", p.Parts, labels(p))
	}
}

// remove deletes parts the way the canvas does, with all that is attached to them.
func (s *sketch) remove(ids ...string) {
	s.Canvas.Nodes = slices.DeleteFunc(s.Canvas.Nodes, func(n core.CanvasNode) bool { return slices.Contains(ids, n.ID) })
	s.Canvas.Edges = slices.DeleteFunc(s.Canvas.Edges, func(e core.CanvasEdge) bool { return slices.Contains(ids, e.From) || slices.Contains(ids, e.To) })
}

func publicSubnets(t *testing.T, d drawnDesign) (ids []string) {
	t.Helper()
	for _, f := range problemsOf(t, d).Subnets {
		if f.Visibility == core.SubnetPublic {
			ids = append(ids, f.NodeID)
		}
	}
	return ids
}

// Somebody deletes the NAT gateways. The routes to them lead nowhere, and the internet gateway is the only one left. Sent
// there, the server and the database would stand in public subnets, so that is never what is pressed for them.
func TestProblems_RepairingARouteDoesNotOpenAPrivateSubnet(t *testing.T) {
	s := shop(t)
	s.remove("nat-gateway-a", "nat-gateway-b")
	got := problemsOf(t, s.drawnDesign)
	was := publicSubnets(t, s.drawnDesign)
	if len(mustFix(got.Problems)) != 2 || got.FixAll == nil {
		t.Fatalf("got %v", titles(got.Problems))
	}
	all := s.with(got.FixAll.Change)
	everythingWorks(t, "all at once", all)
	if now := publicSubnets(t, all); !slices.Equal(now, was) {
		t.Errorf("all at once: public are %v, and %v were", now, was)
	}
	for _, p := range mustFix(got.Problems) {
		if want := []string{"Remove this route", "Send it to Internet gateway"}; !slices.Equal(labels(p), want) {
			t.Fatalf("%s offers %q, want %q", p.Title, labels(p), want)
		}
		if says := p.Fixes[1].Says; !strings.Contains(says, "becomes a public subnet") {
			t.Errorf("it does not say what it opens: %q", says)
		}
	}
}

// The route table is one that other subnets use, which nobody gave a way out. They do not get one with it.
func TestProblems_AWayOutIsForTheSubnetThatNeedsIt(t *testing.T) {
	s := shop(t)
	s.add("table", "aws_dynamodb_table", nil, nil).calls("server", "table")
	s.leave("private-a", "private-routes-a")
	s.join(core.EdgeTypeDependsOn, "private-a", "database-routes")
	got := problemsOf(t, s.drawnDesign).Problems
	i := slices.IndexFunc(got, func(p core.DesignProblem) bool { return p.ID == "no_way_out:private-a" })
	if i < 0 || got[i].Fixes[0].Label != "Send it through NAT gateway A" {
		t.Fatalf("got %v", titles(got))
	}
	after := s.with(got[i].Fixes[0].Change)
	everythingWorks(t, got[i].Fixes[0].Says, after)
	for _, f := range problemsOf(t, after).Subnets {
		if strings.HasPrefix(f.NodeID, "database-") && f.Visibility != core.SubnetIsolated {
			t.Errorf("%s is %s now: %s", f.NodeID, f.Visibility, got[i].Fixes[0].Says)
		}
	}
	if !strings.Contains(got[i].Fixes[0].Says, "a route table of its own") {
		t.Errorf("it says %q", got[i].Fixes[0].Says)
	}
}

// A table has an address nobody can name, so the rule for it is for any address, and the repair says so.
func TestProblems_ARuleForAnyAddressIsSaidToBeOne(t *testing.T) {
	s := shop(t)
	s.add("table", "aws_dynamodb_table", nil, nil).calls("server", "table")
	s.node("private-group").SecurityGroupRules = s.node("private-group").SecurityGroupRules[:1]
	got := mustFix(problemsOf(t, s.drawnDesign).Problems)
	if len(got) != 1 || got[0].Fixes[0].Says != `Adds 2 rules to "Server group": TCP 443 to any address and TCP 5432, and nothing more.` {
		t.Fatalf("got %+v", got)
	}
	everythingWorks(t, got[0].Fixes[0].Label, s.with(got[0].Fixes[0].Change))
}

// AWS stores 10.0.2.9/24 as 10.0.2.0/24, so that is what a new rule says. A subnet whose range has to change gets a rule for
// the one it will have. Both hold in whichever order the repairs are pressed.
func TestProblems_ANewRuleIsForTheRangeTheSubnetWillHave(t *testing.T) {
	for _, cidr := range []string{"10.0.2.0/24", "10.0.2.9/24", "10.0.2.0/16", "192.168.0.0/24"} {
		for name, rules := range map[string][]core.CanvasNACLRule{"no rule": nil, "a rule nobody can read": {{Direction: "ingress", Number: 10, Protocol: "tcp", CIDRBlock: "0.0.0.0/0", Action: "allow"}}} {
			s := shop(t)
			s.node("private-a").CIDRBlock = cidr
			s.add("acl", "aws_network_acl", nil, nil)
			s.node("acl").NACLRules = append(rules, core.CanvasNACLRule{Direction: "egress", Number: 20, Protocol: "tcp", ToPort: 65535, CIDRBlock: "0.0.0.0/0", Action: "allow"})
			s.join(core.EdgeTypeDependsOn, "database-a", "acl")
			problems := problemsOf(t, s.drawnDesign).Problems
			i := slices.IndexFunc(problems, func(p core.DesignProblem) bool { return p.About[0] == "acl" })
			if i < 0 || len(problems[i].Fixes) == 0 {
				t.Fatalf("%s, %s: %v", cidr, name, titles(problems))
			}
			var in []string
			for _, r := range s.with(problems[i].Fixes[0].Change).Canvas.Nodes {
				for _, r := range r.NACLRules {
					if r.Direction == "ingress" {
						in = append(in, r.CIDRBlock)
					}
				}
			}
			if !slices.Equal(in, []string{"10.0.2.0/24"}) {
				t.Errorf("%s, %s: rules for %v", cidr, name, in)
			}
		}
	}
}

// What becomes of each rule that cannot be read is said, nothing is opened that nobody asked for, and a rule that may be
// there to keep traffic out only goes when somebody says so.
func TestProblems_ARuleThatCannotBeReadOpensNothing(t *testing.T) {
	nacl := func(direction string, number, from, to int, cidr, action string) core.CanvasNACLRule {
		return core.CanvasNACLRule{Direction: direction, Number: number, Protocol: "tcp", FromPort: from, ToPort: to, CIDRBlock: cidr, Action: action}
	}
	everyPort := func(direction string) core.CanvasNACLRule {
		return nacl(direction, 100, 0, 65535, "0.0.0.0/0", "allow")
	}
	const any = "0.0.0.0/0"
	for _, c := range []struct {
		name        string
		rules, want []core.CanvasNACLRule
		label       string
		says        []string
		all         bool // it is a part of Fix all
	}{
		{"an allow rule without ports", []core.CanvasNACLRule{nacl("ingress", 10, 0, 0, any, "allow"), everyPort("egress")},
			[]core.CanvasNACLRule{everyPort("egress"), nacl("ingress", 10, 5432, 5432, "10.0.2.0/24", "allow")}, "Repair the rule",
			[]string{"Rule 10 is taken out.", "In its place comes what your connections need: TCP 5432 in from 10.0.2.0/24."}, true},
		{"an allow rule nothing needs", []core.CanvasNACLRule{everyPort("ingress"), everyPort("egress"), nacl("ingress", 110, 0, 0, any, "allow")},
			[]core.CanvasNACLRule{everyPort("ingress"), everyPort("egress")}, "Remove the rule", []string{"Rule 110 is taken out. The other rules stay as they are."}, true},
		{"ports the wrong way round", []core.CanvasNACLRule{everyPort("ingress"), everyPort("egress"), nacl("ingress", 110, 2200, 22, any, "allow")},
			[]core.CanvasNACLRule{everyPort("ingress"), everyPort("egress"), nacl("ingress", 110, 22, 2200, any, "allow")}, "Repair the rule", []string{"Rule 110 is for TCP 22-2200."}, true},
		{"a deny rule without ports denies every port", []core.CanvasNACLRule{everyPort("ingress"), everyPort("egress"), nacl("ingress", 110, 0, 0, any, "deny")},
			[]core.CanvasNACLRule{everyPort("ingress"), everyPort("egress"), nacl("ingress", 110, 0, 65535, any, "deny")}, "Repair the rule", []string{"Rule 110 is for TCP on every port."}, true},
		{"a deny rule for no range", []core.CanvasNACLRule{nacl("ingress", 10, 22, 22, "10.0.0.0/33", "deny"), everyPort("ingress"), everyPort("egress")},
			[]core.CanvasNACLRule{everyPort("ingress"), everyPort("egress")}, "Remove the rule", []string{"Rule 10 is taken out. It may be there to keep traffic out."}, false},
		{"a deny rule in front of all", []core.CanvasNACLRule{nacl("ingress", 0, 22, 22, any, "deny"), everyPort("ingress"), everyPort("egress")},
			[]core.CanvasNACLRule{nacl("ingress", 99, 22, 22, any, "deny"), everyPort("ingress"), everyPort("egress")}, "Repair the rule", []string{"Rule 0 gets the number 99."}, true},
	} {
		s := shop(t)
		s.add("acl", "aws_network_acl", nil, nil)
		s.join(core.EdgeTypeDependsOn, "database-a", "acl")
		s.node("acl").NACLRules = c.rules
		got := problemsOf(t, s.drawnDesign)
		i := slices.IndexFunc(got.Problems, func(p core.DesignProblem) bool { return p.ID == "rule_unreadable:acl" })
		if i < 0 || len(got.Problems[i].Fixes) != 1 || got.Problems[i].Fixes[0].Label != c.label || (got.FixAll != nil) != c.all {
			t.Errorf("%s: %+v, fix all: %v", c.name, got.Problems, got.FixAll != nil)
			continue
		}
		fix := got.Problems[i].Fixes[0]
		for _, want := range c.says {
			if !strings.Contains(fix.Says, want) {
				t.Errorf("%s: it says %q, want %q in it", c.name, fix.Says, want)
			}
		}
		after := &sketch{t, s.with(fix.Change)}
		if rules := after.node("acl").NACLRules; !reflect.DeepEqual(rules, c.want) {
			t.Errorf("%s: the rules are %+v, want %+v", c.name, rules, c.want)
		}
		everythingWorks(t, c.name, after.drawnDesign)
	}
}

func TestProblems_AGroupRuleThatCannotBeReadOpensNothing(t *testing.T) {
	s := shop(t)
	kept := s.node("private-group").SecurityGroupRules[0]
	s.node("private-group").SecurityGroupRules = []core.CanvasSecurityGroupRule{kept, {Direction: "egress", Protocol: "tcp", CIDRBlocks: []string{"0.0.0.0/0"}}}
	got := problemsOf(t, s.drawnDesign).Problems
	if len(got) != 1 || got[0].Fixes[0].Says != "Rule 2 in the list is taken out. In its place comes what your connections need: TCP 5432 out to Database group. The other rules stay as they are." {
		t.Fatalf("got %+v", got)
	}
	after := &sketch{t, s.with(got[0].Fixes[0].Change)}
	want := []core.CanvasSecurityGroupRule{kept, {Direction: "egress", Protocol: "tcp", FromPort: 5432, ToPort: 5432, SourceSecurityGroup: "database-group"}}
	if rules := after.node("private-group").SecurityGroupRules; !reflect.DeepEqual(rules, want) {
		t.Errorf("the rules are %+v", rules)
	}
	everythingWorks(t, "the shop", after.drawnDesign)
}

// Several routes of one table lead nowhere. Taking them out leaves the good one, whatever the order.
func TestProblems_SeveralDeadRoutesOfOneTable(t *testing.T) {
	s := shop(t)
	s.remove("nat-gateway-a", "nat-gateway-b")
	good := core.CanvasRoute{DestinationCIDR: "::/0", Target: "internet-gateway"}
	s.node("private-routes-a").Routes = []core.CanvasRoute{{DestinationCIDR: "10.8.0.0/16", Target: "gone"}, {DestinationCIDR: "10.9.0.0/16", Target: "gone-too"}, good, {DestinationCIDR: "10.8.0.0/16", Target: "gone"}}
	all := problemsOf(t, s.drawnDesign).FixAll
	if all == nil {
		t.Fatal("no way to fix all")
	}
	after := &sketch{t, s.with(all.Change)}
	if got := after.node("private-routes-a").Routes; !slices.Equal(got, []core.CanvasRoute{good}) {
		t.Errorf("the routes are %+v", got)
	}
	everythingWorks(t, all.Says, after.drawnDesign)
}

func TestProblems_OfSeveralPartsAreSaidOfSeveral(t *testing.T) {
	s := shop(t)
	s.leave("server", "private-a")
	s.leave("orders", "database-a")
	s.leave("orders", "database-b")
	s.node("private-a").AvailabilityZone, s.node("private-b").AvailabilityZone = "eu-west-1y", "eu-west-1z"
	got := problemsOf(t, s.drawnDesign).Problems
	for id, want := range map[string]string{"not_in_subnet": "Until they do, nobody", "zone_unlisted:vpc": "If your AWS account shows another one, leave it."} {
		i := slices.IndexFunc(got, func(p core.DesignProblem) bool { return p.ID == id })
		if i < 0 || !strings.HasPrefix(got[i].Title, "2 s") || len(got[i].Parts) != 2 || !strings.Contains(got[i].Why, want) {
			t.Errorf("%s: %+v", id, got)
		}
	}
}

// A VPC can have a second range, and a drawing states one. So a subnet outside of it is not certainly wrong, and that is said.
func TestProblems_ASubnetOutsideMayBeInASecondRange(t *testing.T) {
	s := starter(t, false)
	s.node("private-a").CIDRBlock = "100.64.0.0/24"
	problems := problemsOf(t, s.drawnDesign).Problems
	if len(problems) != 1 || !strings.Contains(problems[0].Why, "A second range of VPC cannot be stated here yet") {
		t.Errorf("got %+v", problems)
	}
}

func titles(problems []core.DesignProblem) (out []string) {
	for _, p := range problems {
		out = append(out, p.ID+" "+p.Title)
	}
	return out
}

func rangeIs(id, want string) func(*sketch) string {
	return func(s *sketch) string {
		if got := s.node(id).CIDRBlock; got != want {
			return fmt.Sprintf("%s got %s, want %s", id, got, want)
		}
		return ""
	}
}

func zoneIs(id, want string) func(*sketch) string {
	return func(s *sketch) string {
		if got := s.node(id).AvailabilityZone; got != want {
			return fmt.Sprintf("%s got %s, want %s", id, got, want)
		}
		return ""
	}
}

func inSubnet(id, subnet string) func(*sketch) string {
	return func(s *sketch) string {
		if !slices.ContainsFunc(s.Canvas.Edges, func(e core.CanvasEdge) bool { return e.From == id && e.To == subnet }) {
			return id + " is not in " + subnet
		}
		return ""
	}
}
