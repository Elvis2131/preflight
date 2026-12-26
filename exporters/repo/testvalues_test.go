package repo_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/typeexpr"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty/convert"

	"preflight/core"
	"preflight/exporters/repo"
	"preflight/generate"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
)

// openDesigns are designs that state as little as possible: every service the generator can write with nothing filled in, and
// every one joined to parts that are left out of the code because they lie in another region.
func openDesigns(t *testing.T) map[string]core.CanvasDocument {
	t.Helper()
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	node := func(id string, m providers.ResourceMapping, service string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: m.NodeType, Label: "The " + id, ServiceID: service, Capability: map[string]string{}}
	}
	var services []string
	for service := range reg {
		services = append(services, service)
	}
	slices.Sort(services)

	var bare, joined core.CanvasDocument
	link := func(from, to string, typ core.EdgeType) {
		joined.Edges = append(joined.Edges, core.CanvasEdge{ID: from + " " + to + " " + string(typ), From: from, To: to, Type: typ})
	}
	gone := []string{"aws_vpc", "aws_subnet", "aws_security_group", "aws_iam_role", "aws_internet_gateway", "aws_nat_gateway", "aws_db_subnet_group"}
	for i, service := range gone {
		n := node("gone_"+service, reg[service], service)
		n.Sizing = map[string]string{"region": []string{"eu-west-1", "us-east-1"}[i%2]}
		joined.Nodes = append(joined.Nodes, n)
	}
	for _, service := range services {
		m := reg[service]
		if m.IsEdgeMapping() || m.IngestOnly {
			continue
		}
		n := node(service, m, service)
		bare.Nodes = append(bare.Nodes, n)
		n.ServiceSettings = map[string]string{}
		if service == "aws_lambda_function" {
			n.ServiceSettings["vpc_attached"] = "true"
		}
		if service == "aws_route_table" {
			n.Routes = []core.CanvasRoute{{DestinationCIDR: "0.0.0.0/0", Target: "gone_aws_internet_gateway"}, {DestinationCIDR: "10.9.0.0/16", Target: "gone_aws_nat_gateway"}}
		}
		if service == "aws_security_group" {
			n.SecurityGroupRules = []core.CanvasSecurityGroupRule{{Direction: "ingress", Protocol: "tcp", FromPort: 443, ToPort: 443, SourceSecurityGroup: "gone_aws_security_group"}}
		}
		joined.Nodes = append(joined.Nodes, n)
		for _, to := range gone {
			switch to {
			case "aws_security_group":
				link(service, "gone_"+to, core.EdgeTypeDependsOn)
			case "aws_iam_role":
				link(service, "gone_"+to, core.EdgeTypeAuthenticatesVia)
			case "aws_vpc", "aws_subnet", "aws_db_subnet_group":
				link(service, "gone_"+to, core.EdgeTypeContainedIn)
			}
		}
	}
	raw, err := os.ReadFile("../../generate/testdata/network_drawn_by_hand.json")
	if err != nil {
		t.Fatal(err)
	}
	var drawn core.CanvasDocument
	if err := json.Unmarshal(raw, &drawn); err != nil {
		t.Fatal(err)
	}
	tiers := golden(t, "web-tiers")
	// The same behind a Network Load Balancer, with nothing said about zones: other protocols, and the number of database
	// instances is open.
	network := golden(t, "web-tiers")
	for i := range network.Nodes {
		n := &network.Nodes[i]
		n.AvailabilityZone = ""
		if n.ServiceID == "aws_lb" {
			n.Sizing = map[string]string{"load_balancer_type": "network"}
		}
	}
	return map[string]core.CanvasDocument{"nothing stated": bare, "joined to what is left out": joined, "drawn by hand": drawn, "web tiers": tiers, "web tiers, network load balancer": network}
}

// golden is a design of golden/designs.
func golden(t *testing.T, name string) (doc core.CanvasDocument) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "golden", "designs", name, "canvas.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func buildOpen(t *testing.T) []built {
	t.Helper()
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	var out []built
	for id, doc := range openDesigns(t) {
		b, err := generate.Generate(doc, reg)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		r, err := repo.Build(doc, b, repo.Meta{Name: id})
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		out = append(out, built{id, b, r})
	}
	return out
}

// Whatever a design leaves open, the exported test has a value of the right type for it, and the example file says in a
// sentence what to put there.
func TestEveryOpenValueHasATestValueAndASentence(t *testing.T) {
	sentence := regexp.MustCompile(`^# (.+: .+ .+|The AWS region .+)\.$`) // a bare argument name is one word
	seen := 0
	for _, b := range append(buildAll(t), buildOpen(t)...) {
		values := testVariables(t, b.repo.Files["tests/design.tftest.hcl"])
		example := strings.Split(string(b.repo.Files["terraform.tfvars.example"]), "\n")
		f, diags := hclsyntax.ParseConfig(b.repo.Files["variables.tf"], "variables.tf", hcl.InitialPos)
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		for _, blk := range f.Body.(*hclsyntax.Body).Blocks {
			if _, has := blk.Body.Attributes["default"]; blk.Type != "variable" || has {
				continue
			}
			name := blk.Labels[0]
			seen++
			typ, diags := typeexpr.TypeConstraint(blk.Body.Attributes["type"].Expr)
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			value, ok := values[name]
			if !ok {
				t.Errorf("%s: the test has no value for %s", b.id, name)
				continue
			}
			got, diags := value.Expr.Value(nil)
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			if _, err := convert.Convert(got, typ); err != nil {
				t.Errorf("%s: the value of %s in the test is no %s: %v", b.id, name, typ.FriendlyName(), err)
			}
			if strings.HasSuffix(name, "_policy") && !json.Valid([]byte(got.AsString())) {
				t.Errorf("%s: the policy %s in the test is not JSON: %s", b.id, name, got.AsString())
			}
			at := slices.IndexFunc(example, func(l string) bool { return l == "# "+name+" = ..." || strings.Contains(l, "TF_VAR_"+name+".") })
			if at < 1 {
				t.Errorf("%s: terraform.tfvars.example does not list %s", b.id, name)
				continue
			}
			if s := example[at-1]; !sentence.MatchString(s) {
				t.Errorf("%s: no sentence says what to put in %s: %q", b.id, name, s)
			}
		}
	}
	if seen < 40 {
		t.Errorf("only %d open values were looked at", seen)
	}
}

func testVariables(t *testing.T, src []byte) hclsyntax.Attributes {
	t.Helper()
	f, diags := hclsyntax.ParseConfig(src, "design.tftest.hcl", hcl.InitialPos)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	for _, blk := range f.Body.(*hclsyntax.Body).Blocks {
		if blk.Type == "variables" {
			return blk.Body.Attributes
		}
	}
	return nil
}

// A type nobody thought of gets a value too: before, the export stopped on it.
func TestAVariableOfAnyTypeGetsAValue(t *testing.T) {
	src := `resource "aws_vpc" "x" {}` + "\n"
	for _, typ := range []string{"string", "number", "bool", "list(string)", "set(number)", "map(string)", "list(object({ name = string, ports = list(number) }))", "object({ on = bool, extra = optional(string) })", "tuple([string, number])", "any"} {
		b := generate.Bundle{Files: map[string][]byte{"main.tf": []byte(src), "variables.tf": []byte("variable \"v\" {\n  type = " + typ + "\n}\n")}}
		r, err := repo.Build(core.CanvasDocument{}, b, repo.Meta{})
		if err != nil {
			t.Errorf("%s: %v", typ, err)
			continue
		}
		value, diags := testVariables(t, r.Files["tests/design.tftest.hcl"])["v"].Expr.Value(nil)
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		expr, _ := hclsyntax.ParseExpression([]byte(typ), "", hcl.InitialPos)
		want, _ := typeexpr.TypeConstraint(expr)
		if _, err := convert.Convert(value, want); err != nil {
			t.Errorf("%s: %v", typ, err)
		}
	}
}
