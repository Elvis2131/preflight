package generate_test

import (
	"cmp"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"preflight/core"
	"preflight/generate"
	"preflight/ingest"
	awsprovider "preflight/providers/aws"
	"preflight/providers/catalogue"
)

const readsOnly = `{"Statement":[{"Effect":"Allow","Principal":"*","Action":"dynamodb:GetItem","Resource":"arn:aws:dynamodb:*:*:table/${aws:PrincipalTag/team}"}]}`

// endpointDoc is a function in two private subnets that reads a table through a gateway endpoint with a policy, and sends to
// a queue through an interface endpoint. There is one for S3 as well.
func endpointDoc() core.CanvasDocument {
	part := func(id, service string, settings map[string]string) core.CanvasNode {
		n := core.CanvasNode{ID: id, Type: core.NodeTypeNetworkBoundary, Label: id, ServiceID: service, Capability: map[string]string{}, ServiceSettings: settings}
		switch service {
		case "aws_lambda_function":
			n.Type = core.NodeTypeCompute
		case "aws_sqs_queue":
			n.Type = core.NodeTypeQueueStream
		case "aws_dynamodb_table":
			n.Type = core.NodeTypeManagedDatabase
		}
		return n
	}
	edges := []core.CanvasEdge{}
	link := func(typ core.EdgeType, from string, to ...string) {
		for _, t := range to {
			edges = append(edges, core.CanvasEdge{ID: from + ">" + t, Type: typ, From: from, To: t})
		}
	}
	rules := part("rules", "aws_security_group", nil)
	rules.SecurityGroupRules = []core.CanvasSecurityGroupRule{{Direction: "ingress", Protocol: "tcp", FromPort: 443, ToPort: 443, CIDRBlocks: []string{"10.0.0.0/16"}},
		{Direction: "egress", Protocol: "tcp", FromPort: 443, ToPort: 443, CIDRBlocks: []string{"0.0.0.0/0"}}}
	vpc := part("vpc", "aws_vpc", map[string]string{"enable_dns_support": "true", "enable_dns_hostnames": "true"})
	vpc.CIDRBlock = "10.0.0.0/16"
	a, b := part("a", "aws_subnet", nil), part("b", "aws_subnet", nil)
	a.CIDRBlock, b.CIDRBlock = "10.0.1.0/24", "10.0.2.0/24"
	doc := core.CanvasDocument{Nodes: []core.CanvasNode{
		vpc, a, b, part("routes", "aws_route_table", nil), rules,
		part("orders", "aws_lambda_function", map[string]string{"vpc_attached": "true"}), part("queue", "aws_sqs_queue", nil), part("table", "aws_dynamodb_table", nil),
		part("to-table", "aws_vpc_endpoint", map[string]string{"service_name": "dynamodb", "vpc_endpoint_type": "Gateway", "policy": readsOnly}),
		part("to-queue", "aws_vpc_endpoint", map[string]string{"service_name": "sqs", "vpc_endpoint_type": "Interface", "private_dns_enabled": "true"}),
		part("to-files", "aws_vpc_endpoint", map[string]string{"service_name": "s3", "vpc_endpoint_type": "Interface", "private_dns_enabled": "true"}),
	}}
	link(core.EdgeTypeContainedIn, "a", "vpc")
	link(core.EdgeTypeContainedIn, "b", "vpc")
	link(core.EdgeTypeContainedIn, "routes", "vpc")
	link(core.EdgeTypeContainedIn, "rules", "vpc")
	link(core.EdgeTypeDependsOn, "a", "routes")
	link(core.EdgeTypeDependsOn, "b", "routes")
	link(core.EdgeTypeContainedIn, "orders", "a", "b")
	link(core.EdgeTypeReadsWrites, "orders", "queue", "table")
	link(core.EdgeTypeContainedIn, "to-table", "vpc")
	link(core.EdgeTypeDependsOn, "to-table", "routes")
	link(core.EdgeTypeContainedIn, "to-queue", "a", "b")
	link(core.EdgeTypeDependsOn, "to-queue", "rules")
	link(core.EdgeTypeContainedIn, "to-files", "a", "b")
	link(core.EdgeTypeDependsOn, "to-files", "rules")
	link(core.EdgeTypeDependsOn, "orders", "rules")
	doc.Edges = edges
	return doc
}

// What a drawn endpoint states is what Terraform applies: its service in the region of the design, its kind, where it is,
// and its policy as it was written.
func TestGenerate_VPCEndpoints(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate.Generate(endpointDoc(), registry)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range append(b.Unsupported, b.Incomplete...) {
		t.Errorf("%s: %s", u.NodeID, u.Reason)
	}
	main := squeeze(b.Files["main.tf"])
	for _, want := range []string{
		`resource "aws_vpc_endpoint" "to_table" { vpc_id = aws_vpc.vpc.id service_name = "com.amazonaws.${var.region}.dynamodb" vpc_endpoint_type = "Gateway" route_table_ids = [aws_route_table.routes.id] policy = "{`,
		`resource "aws_vpc_endpoint" "to_queue" { vpc_id = aws_vpc.vpc.id service_name = "com.amazonaws.${var.region}.sqs" vpc_endpoint_type = "Interface" subnet_ids = [aws_subnet.a.id, aws_subnet.b.id] security_group_ids = [aws_security_group.rules.id] private_dns_enabled = true }`,
		// AWS keeps an S3 endpoint that says nothing here for calls from outside the VPC, and refuses it without a gateway endpoint.
		`private_dns_enabled = true dns_options { private_dns_only_for_inbound_resolver_endpoint = false } }`,
		`$${aws:PrincipalTag/team}`,
	} {
		if !strings.Contains(main, want) {
			t.Errorf("main.tf has no %s:\n%s", want, b.Files["main.tf"])
		}
	}
	if notes := string(b.Files["preflight.tf"]); strings.Contains(notes, "private_dns_enabled") || strings.Contains(notes, "Statement") {
		t.Error("preflight.tf repeats what main.tf states")
	}
	if !strings.Contains(string(b.Files["providers.tf"]), "ec2") {
		t.Error("the local target has no address for the endpoints")
	}
}

// What the design leaves out is asked for or said, never taken from Terraform's defaults, which nobody chose here.
func TestGenerate_VPCEndpointsThatAreNotFinished(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		settings map[string]string
		asks     []string
		lacks    string
	}{
		"nothing stated":            {nil, []string{"vpc_id", "service_name", "vpc_endpoint_type"}, ""},
		"no route table":            {map[string]string{"service_name": "s3", "vpc_endpoint_type": "Gateway"}, []string{"vpc_id"}, "a route table"},
		"no subnet":                 {map[string]string{"service_name": "sqs", "vpc_endpoint_type": "Interface"}, []string{"vpc_id", "private_dns_enabled"}, "a subnet"},
		"a name nobody can read":    {map[string]string{"service_name": "com.amazonaws.vpce.eu-west-1.vpce-svc-1", "vpc_endpoint_type": "Interface", "private_dns_enabled": "maybe"}, []string{"vpc_id", "private_dns_enabled"}, "a subnet"},
		"a service of other region": {map[string]string{"service_name": "sqs", "service_region": "us-east-1", "vpc_endpoint_type": "Interface", "private_dns_enabled": "false"}, []string{"vpc_id"}, "a subnet"},
	} {
		b, err := generate.Generate(core.CanvasDocument{Nodes: []core.CanvasNode{
			{ID: "e", Type: core.NodeTypeNetworkBoundary, Label: "e", ServiceID: "aws_vpc_endpoint", ServiceSettings: c.settings}}}, registry)
		if err != nil {
			t.Fatal(err)
		}
		var asks []string
		for _, line := range strings.Split(squeeze(b.Files["variables.tf"]), `variable "aws_vpc_endpoint_e_`)[1:] {
			asks = append(asks, line[:strings.Index(line, `"`)])
		}
		if !reflect.DeepEqual(asks, c.asks) {
			t.Errorf("%s: asks for %v, want %v", name, asks, c.asks)
		}
		const noVPC = "a VPC. Nothing in the drawing says which one it belongs to"
		var said []string
		for _, u := range b.Incomplete {
			said = append(said, u.Reason)
		}
		if len(said) == 0 || said[0] != noVPC || len(said) != 1+min(1, len(c.lacks)) || !strings.HasPrefix(said[len(said)-1], cmp.Or(c.lacks, noVPC)) {
			t.Errorf("%s: says it lacks %q, want a VPC and %q", name, said, c.lacks)
		}
		main := squeeze(b.Files["main.tf"])
		if name == "a name nobody can read" && !strings.Contains(main, `service_name = "com.amazonaws.vpce.eu-west-1.vpce-svc-1"`) {
			t.Errorf("%s: a name that is whole already was changed: %s", name, main)
		}
		if name == "a service of other region" && !strings.Contains(main, `service_name = "com.amazonaws.us-east-1.sqs"`) {
			t.Errorf("%s: the endpoint is for the region of the design: %s", name, main)
		}
	}
}

// An exported endpoint is read back as what was drawn, and every call gets the same answer.
func TestGenerate_VPCEndpointsSurviveTheRoundTrip(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	cat, err := catalogue.Load()
	if err != nil {
		t.Fatal(err)
	}
	doc := endpointDoc()
	doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: "name", Type: core.NodeTypeDNS, Label: "name", ServiceID: "aws_route53_record", Capability: map[string]string{}}) // a design has a way in
	drawn, err := ingest.IngestCanvas(doc, registry, 1)
	if err != nil || drawn.IR == nil {
		t.Fatalf("IngestCanvas = %+v, %v", drawn.Insufficient, err)
	}
	back := reingest(t, doc, registry, nil)
	node := func(ir *core.IR, id string) core.Node {
		for _, n := range ir.Nodes {
			if n.ID == id {
				return n
			}
		}
		t.Fatalf("%s is gone", id)
		return core.Node{}
	}
	for _, id := range []string{"to-table", "to-queue", "to-files"} {
		was, is := node(drawn.IR, id), node(back, id)
		if !reflect.DeepEqual(was.RawAttributes[core.ServiceEndpointAttr], is.RawAttributes[core.ServiceEndpointAttr]) {
			t.Errorf("%s came back as %v, want %v", id, is.RawAttributes[core.ServiceEndpointAttr], was.RawAttributes[core.ServiceEndpointAttr])
		}
		if (was.IAMResourcePolicy == nil) != (is.IAMResourcePolicy == nil) || was.IAMResourcePolicy != nil && !reflect.DeepEqual(was.IAMResourcePolicy.Statements, is.IAMResourcePolicy.Statements) {
			t.Errorf("%s: its policy came back as %+v, want %+v", id, is.IAMResourcePolicy, was.IAMResourcePolicy)
		}
	}
	want, got := serviceFacts(drawn.IR), serviceFacts(back)
	for _, e := range doc.Edges {
		if got[e.ID] != want[e.ID] {
			t.Errorf("%s came back as %q, want %q", e.ID, got[e.ID], want[e.ID])
		}
	}
	calls := func(ir *core.IR) map[string]core.ServiceWay {
		out := map[string]core.ServiceWay{}
		for _, c := range core.CallsToServices(ir, cat) {
			out[c.EdgeID] = *c.Network.ServiceWay
		}
		return out
	}
	was, is := calls(drawn.IR), calls(back)
	if way := was["orders>queue"]; way.Answer != core.NetworkOpen || !reflect.DeepEqual(way.Through, []string{"to-queue"}) {
		t.Fatalf("the call to the queue should go through its endpoint: %+v", way)
	}
	if !reflect.DeepEqual(was, is) {
		t.Errorf("the calls came back as %+v, want %+v", is, was)
	}
}

func TestGenerate_VPCEndpointsPassTerraformValidate(t *testing.T) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not on PATH")
	}
	plugins := pluginDir(t)
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate.Generate(endpointDoc(), registry)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := b.WriteDir(dir); err != nil {
		t.Fatal(err)
	}
	terraform(t, dir, "init", "-backend=false", "-input=false", "-plugin-dir="+plugins)
	terraform(t, dir, "validate", "-no-color")
}
