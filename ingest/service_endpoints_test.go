package ingest

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	awsprovider "preflight/providers/aws"
)

const endpointParts = `
resource "aws_vpc" "v" { cidr_block = "10.0.0.0/16" }
resource "aws_subnet" "a" {
  vpc_id     = aws_vpc.v.id
  cidr_block = "10.0.1.0/24"
}
resource "aws_route_table" "rt" { vpc_id = aws_vpc.v.id }
resource "aws_security_group" "sg" { vpc_id = aws_vpc.v.id }
`

// endpointSummary is what the engine reads about a private endpoint: its facts, its edges, and what could not be read.
func endpointSummary(ir *core.IR, id string) string {
	for _, n := range ir.Nodes {
		if n.ID != id {
			continue
		}
		facts, _ := n.RawAttributes[core.ServiceEndpointAttr].(map[string]any)
		out := []string{fmt.Sprint(facts["service"], " ", facts["kind"], " ", facts["usual_name"])}
		for _, e := range ir.Edges {
			if e.From == id {
				out = append(out, string(e.Type)+" "+e.To)
			}
		}
		if n.IAMResourcePolicy != nil {
			out = append(out, fmt.Sprintf("policy of %d", len(n.IAMResourcePolicy.Statements)))
		}
		for _, affects := range []string{core.AffectsServiceEndpoint, core.AffectsPlacement, core.AffectsSecurityGroups, core.AffectsResourcePolicy} {
			for _, why := range core.UnresolvedInputs(n, affects) {
				out = append(out, "? "+affects+": "+why)
			}
		}
		slices.Sort(out[1:])
		return strings.Join(slices.Compact(out), "\n")
	}
	return "no such component"
}

func TestServiceEndpoints_Terraform(t *testing.T) {
	const notStatic = "its value is not a static value (a variable, function or expression)"
	for name, c := range map[string]struct{ hcl, want string }{
		"gateway, by default": {`resource "aws_vpc_endpoint" "e" {
  vpc_id          = aws_vpc.v.id
  service_name    = "com.amazonaws.eu-west-1.s3"
  route_table_ids = [aws_route_table.rt.id]
}`, "s3 route no\ncontained_in aws_vpc.v\ndepends_on aws_route_table.rt"},
		"interface": {`resource "aws_vpc_endpoint" "e" {
  vpc_id              = aws_vpc.v.id
  service_name        = "com.amazonaws.${var.region}.ecr.api"
  vpc_endpoint_type   = "Interface"
  private_dns_enabled = true
  subnet_ids          = [aws_subnet.a.id]
  security_group_ids  = [aws_security_group.sg.id]
}`, "ecr.api address yes\ncontained_in aws_subnet.a\ncontained_in aws_vpc.v\ndepends_on aws_security_group.sg"},
		"the same, from resources of their own": {`resource "aws_vpc_endpoint" "e" {
  vpc_id              = aws_vpc.v.id
  service_name        = "com.amazonaws.${var.region}.ecr.api"
  vpc_endpoint_type   = "Interface"
  private_dns_enabled = "true"
}
resource "aws_vpc_endpoint_subnet_association" "s" {
  vpc_endpoint_id = aws_vpc_endpoint.e.id
  subnet_id       = aws_subnet.a.id
}
resource "aws_vpc_endpoint_security_group_association" "g" {
  vpc_endpoint_id   = aws_vpc_endpoint.e.id
  security_group_id = aws_security_group.sg.id
}`, "ecr.api address yes\ncontained_in aws_subnet.a\ncontained_in aws_vpc.v\ndepends_on aws_security_group.sg"},
		"only for calls from outside the VPC": {`resource "aws_vpc_endpoint" "e" {
  service_name        = "com.amazonaws.eu-west-1.s3"
  vpc_endpoint_type   = "Interface"
  private_dns_enabled = true
  dns_options {
    private_dns_only_for_inbound_resolver_endpoint = true
  }
}`, "s3 address no"},
		"S3, which AWS leaves to calls from outside when nobody says": {`resource "aws_vpc_endpoint" "e" {
  service_name        = "com.amazonaws.eu-west-1.s3"
  vpc_endpoint_type   = "Interface"
  private_dns_enabled = true
}`, "s3 address no"},
		"S3 for the calls of the VPC as well": {`resource "aws_vpc_endpoint" "e" {
  service_name        = "com.amazonaws.eu-west-1.s3"
  vpc_endpoint_type   = "Interface"
  private_dns_enabled = true
  dns_options {
    private_dns_only_for_inbound_resolver_endpoint = false
  }
}`, "s3 address yes"},
		"somebody else's service": {`resource "aws_vpc_endpoint" "e" {
  service_name      = "com.amazonaws.vpce.eu-west-1.vpce-svc-0123"
  vpc_endpoint_type = "GatewayLoadBalancer"
}`, "eu-west-1.vpce-svc-0123 GatewayLoadBalancer no"},
		"a name in another form": {`resource "aws_vpc_endpoint" "e" {
  service_name = "cn.com.amazonaws.cn-north-1.s3"
}`, "<nil> route no\n? service_endpoint: service_name: cn.com.amazonaws.cn-north-1.s3 is not in the form of a name of the provider's own services, so which service it is for is not known"},
		"nothing can be read": {`resource "aws_vpc_endpoint" "e" {
  vpc_id              = var.vpc
  service_name        = "com.amazonaws.eu-west-1.${var.service}"
  vpc_endpoint_type   = var.type
  private_dns_enabled = var.names
  policy              = var.policy
}`, "<nil>  no\n? placement: vpc_id: its value is not a static reference (a variable, function or expression)\n" +
			"? resource_policy: aws_vpc_endpoint.e: the policy document is not a static value: it references var.policy, which is not a resource in this bundle\n" +
			"? service_endpoint: private_dns_enabled: " + notStatic + "\n" +
			"? service_endpoint: service_name: the part that names the service is not a static value (a variable, function or expression)\n" +
			"? service_endpoint: vpc_endpoint_type: " + notStatic},
		"associations that cannot be read": {`resource "aws_vpc_endpoint" "e" { service_name = "com.amazonaws.eu-west-1.s3" }
resource "aws_vpc_endpoint_route_table_association" "which_table" {
  vpc_endpoint_id = aws_vpc_endpoint.e.id
  route_table_id  = var.table
}
resource "aws_vpc_endpoint_route_table_association" "which_endpoint" {
  vpc_endpoint_id = var.endpoint
  route_table_id  = aws_route_table.rt.id
}
resource "aws_vpc_endpoint_route_table_association" "maybe" {
  count           = var.on ? 1 : 0
  vpc_endpoint_id = aws_vpc_endpoint.e.id
  route_table_id  = aws_route_table.rt.id
}`, "s3 route no\n" +
			"? service_endpoint: aws_vpc_endpoint_route_table_association.maybe: it uses count or for_each, so whether the design creates it is not known\n" +
			"? service_endpoint: aws_vpc_endpoint_route_table_association.which_endpoint: an association that could not be read\n" +
			"? service_endpoint: aws_vpc_endpoint_route_table_association.which_table: an association that could not be read\n" +
			"depends_on aws_route_table.rt"},
		"for the service in another region": {`resource "aws_vpc_endpoint" "e" {
  service_name      = "com.amazonaws.us-east-1.sqs"
  service_region    = "us-east-1"
  vpc_endpoint_type = "Interface"
}`, "sqs address no\n? service_endpoint: service_region: it is for the service in a region of its own, and whether these calls go to that region is not known"},
		"a policy of its own": {`resource "aws_vpc_endpoint" "e" { service_name = "com.amazonaws.eu-west-1.s3" }
resource "aws_vpc_endpoint_policy" "p" {
  vpc_endpoint_id = aws_vpc_endpoint.e.id
  policy          = "{\"Statement\":[{\"Effect\":\"Allow\",\"Principal\":\"*\",\"Action\":\"s3:GetObject\",\"Resource\":\"*\"}]}"
}`, "s3 route no\npolicy of 1"},
		"a policy whose endpoint cannot be read": {`resource "aws_vpc_endpoint" "e" { service_name = "com.amazonaws.eu-west-1.s3" }
resource "aws_vpc_endpoint_policy" "p" {
  vpc_endpoint_id = var.endpoint
  policy          = "{}"
}`, "s3 route no\n? resource_policy: aws_vpc_endpoint_policy.p: the endpoint it belongs to could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			res := ingestIntegrations(t, endpointParts+c.hcl)
			if got := endpointSummary(res.IR, "aws_vpc_endpoint.e"); got != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
			for _, o := range res.OutOfVocabulary {
				if strings.HasPrefix(o.ResourceType, "aws_vpc_endpoint") {
					t.Errorf("%s is out of the vocabulary", o.ResourceType)
				}
			}
		})
	}
}

func TestServiceEndpoints_Canvas(t *testing.T) {
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		settings map[string]string
		edges    []core.CanvasEdge
		want     string
	}{
		"nothing stated": {nil, nil, "<nil>  no\n? service_endpoint: the design does not say which service it is for\n? service_endpoint: the design does not say which type of endpoint it is"},
		"gateway": {map[string]string{"service_name": "dynamodb", "vpc_endpoint_type": "Gateway"},
			[]core.CanvasEdge{{ID: "e1", Type: core.EdgeTypeDependsOn, From: "e", To: "rt"}}, "dynamodb route no\ndepends_on rt"},
		"gateway in no route table": {map[string]string{"service_name": "dynamodb", "vpc_endpoint_type": "Gateway"}, nil,
			"dynamodb route no\n? service_endpoint: the design does not say which route tables it is in"},
		"interface": {map[string]string{"service_name": "com.amazonaws.eu-west-1.sqs", "vpc_endpoint_type": "Interface", "private_dns_enabled": "true"},
			[]core.CanvasEdge{{ID: "e1", Type: core.EdgeTypeContainedIn, From: "e", To: "subnet"}}, "sqs address yes\ncontained_in subnet"},
		"a name in another form": {map[string]string{"service_name": "cn.com.amazonaws.cn-north-1.sqs", "vpc_endpoint_type": "Gateway"},
			[]core.CanvasEdge{{ID: "e1", Type: core.EdgeTypeDependsOn, From: "e", To: "rt"}},
			"<nil> route no\n? service_endpoint: cn.com.amazonaws.cn-north-1.sqs is not in the form of a name of the provider's own services, so which service it is for is not known\ndepends_on rt"},
		"interface to another region": {map[string]string{"service_name": "sqs", "vpc_endpoint_type": "Interface", "private_dns_enabled": "true", "service_region": "us-east-1"}, nil,
			"sqs address yes\n? service_endpoint: service_region: it is for the service in a region of its own, and whether these calls go to that region is not known"},
		"with a policy": {map[string]string{"service_name": "dynamodb", "vpc_endpoint_type": "Gateway", "policy": `{"Statement":[{"Effect":"Allow","Principal":"*","Action":"dynamodb:GetItem","Resource":"*"}]}`},
			[]core.CanvasEdge{{ID: "e1", Type: core.EdgeTypeDependsOn, From: "e", To: "rt"}}, "dynamodb route no\ndepends_on rt\npolicy of 1"},
		"with a policy nobody can read": {map[string]string{"service_name": "dynamodb", "vpc_endpoint_type": "Gateway", "policy": "only reads"},
			[]core.CanvasEdge{{ID: "e1", Type: core.EdgeTypeDependsOn, From: "e", To: "rt"}}, "dynamodb route no\n? resource_policy: it is not a policy document in JSON\ndepends_on rt"},
		"interface, names not stated": {map[string]string{"service_name": "sqs", "vpc_endpoint_type": "Interface"}, nil,
			"sqs address no\n? service_endpoint: the design does not say whether calls to the usual name of the service go to it"},
	} {
		t.Run(name, func(t *testing.T) {
			part := func(id, service string) core.CanvasNode {
				return core.CanvasNode{ID: id, Type: core.NodeTypeNetworkBoundary, Label: id, ServiceID: service}
			}
			endpoint := part("e", "aws_vpc_endpoint")
			endpoint.ServiceSettings = c.settings
			ir := DeriveCanvasIR(core.CanvasDocument{Nodes: []core.CanvasNode{part("rt", "aws_route_table"), part("subnet", "aws_subnet"), endpoint}, Edges: c.edges}, reg)
			if got := endpointSummary(ir, "e"); got != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

// Two settings of a VPC decide whether names in it lead to its private endpoints. Terraform gives each a default, which
// is a fact about the design. A drawn VPC has none: what it leaves out is not stated, and said only when it matters.
func TestNamesInAVPC(t *testing.T) {
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	facts := func(ir *core.IR, id string) map[string]any {
		for _, n := range ir.Nodes {
			if n.ID == id {
				got, _ := n.RawAttributes[core.NameLookupAttr].(map[string]any)
				return got
			}
		}
		t.Fatalf("no %s", id)
		return nil
	}
	both := func(resolution, hostnames string) map[string]any {
		out := map[string]any{}
		for key, v := range map[string]string{core.NameLookupResolution: resolution, core.NameLookupHostnames: hostnames} {
			if v != "" {
				out[key] = v
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	for settings, want := range map[string]map[string]any{
		"":                                both("", core.NameLookupOffByDefault),
		"enable_dns_hostnames = true":     both("", ""),
		"enable_dns_hostnames = \"true\"": both("", ""),
		"enable_dns_hostnames = false":    both("", core.NameLookupOff),
		"enable_dns_hostnames = null":     both("", core.NameLookupOffByDefault),
		"enable_dns_hostnames = var.on":   both("", core.NameLookupUnread),
		"enable_dns_hostnames = true\n  enable_dns_support = false":   both(core.NameLookupOff, ""),
		"enable_dns_hostnames = true\n  enable_dns_support = var.dns": both(core.NameLookupUnread, ""),
	} {
		res := ingestIntegrations(t, "resource \"aws_vpc\" \"names\" {\n  cidr_block = \"10.9.0.0/16\"\n  "+settings+"\n}\n")
		if got := facts(res.IR, "aws_vpc.names"); !reflect.DeepEqual(got, want) {
			t.Errorf("Terraform with %q: got %v, want %v", settings, got, want)
		}
	}
	for _, c := range []struct {
		name             string
		sizing, settings map[string]string
		endpoint         bool
		want             map[string]any
	}{
		{"nothing stated and nothing to use it", nil, nil, false, nil},
		{"nothing stated", nil, nil, true, both(core.NameLookupNotStated, core.NameLookupNotStated)},
		{"both on", map[string]string{"enable_dns_support": "true", "enable_dns_hostnames": "true"}, nil, true, nil},
		{"one off", map[string]string{"enable_dns_support": "false", "enable_dns_hostnames": "true"}, nil, false, both(core.NameLookupOff, "")},
		{"something else", map[string]string{"enable_dns_support": "true", "enable_dns_hostnames": "maybe"}, nil, true, both("", core.NameLookupUnread)},
		{"the same in two places", map[string]string{"enable_dns_support": "false"}, map[string]string{"enable_dns_support": "False"}, false, both(core.NameLookupOff, "")},
		{"on and off", map[string]string{"enable_dns_support": "false"}, map[string]string{"enable_dns_support": "true"}, false, both(core.NameLookupContradicted, "")},
	} {
		doc := core.CanvasDocument{Nodes: []core.CanvasNode{{ID: "vpc", Type: core.NodeTypeNetworkBoundary, Label: "vpc", ServiceID: "aws_vpc", Sizing: c.sizing, ServiceSettings: c.settings}}}
		if c.endpoint {
			doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: "e", Type: core.NodeTypeNetworkBoundary, Label: "e", ServiceID: "aws_vpc_endpoint"})
		}
		if got := facts(DeriveCanvasIR(doc, reg), "vpc"); !reflect.DeepEqual(got, c.want) {
			t.Errorf("drawn, %s: got %v, want %v", c.name, got, c.want)
		}
	}
}
