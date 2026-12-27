package generate_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/generate"
	"preflight/ingest"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
)

// identityDoc states every setting this repository knows, one it does not, and every purpose.
func identityDoc() core.CanvasDocument {
	node := func(id string, typ core.NodeType, service string, settings, sizing map[string]string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: typ, Label: id, ServiceID: service, Capability: map[string]string{}, ServiceSettings: settings, Sizing: sizing}
	}
	edge := func(id string, typ core.EdgeType, from, to string, purpose core.ConnectionPurpose) core.CanvasEdge {
		return core.CanvasEdge{ID: id, Type: typ, From: from, To: to, Purpose: purpose}
	}
	return core.CanvasDocument{
		Nodes: []core.CanvasNode{
			node("dns", core.NodeTypeDNS, "aws_route53_record", nil, nil),
			node("vpc", core.NodeTypeNetworkBoundary, "aws_vpc", nil, nil),
			node("subnet", core.NodeTypeNetworkBoundary, "aws_subnet", nil, nil),
			node("group", core.NodeTypeNetworkBoundary, "aws_security_group", nil, nil),
			node("inside", core.NodeTypeCompute, "aws_lambda_function", map[string]string{"vpc_attached": "true"}, nil),
			node("inside-undrawn", core.NodeTypeCompute, "aws_lambda_function", map[string]string{"vpc_attached": "true"}, nil),
			node("outside", core.NodeTypeCompute, "aws_lambda_function", map[string]string{"vpc_attached": "false"}, nil),
			node("unsaid", core.NodeTypeCompute, "aws_lambda_function", nil, nil),
			node("misspelt", core.NodeTypeCompute, "aws_lambda_function", map[string]string{"vpc_attached": "True"}, nil),
			node("db", core.NodeTypeManagedDatabase, "aws_db_instance", map[string]string{"engine": "mysql", "note": "a \"quoted\" ${value}", "for": "a word HCL reserves", "z.b ${c}": "\n"}, nil),
			node("db-unsaid", core.NodeTypeManagedDatabase, "aws_db_instance", nil, nil),
			node("lb", core.NodeTypeLoadBalancer, "aws_lb", nil, map[string]string{"load_balancer_type": "network"}),
			node("lb-unsaid", core.NodeTypeLoadBalancer, "aws_lb", nil, nil),
		},
		Edges: []core.CanvasEdge{
			edge("e01", core.EdgeTypeContainedIn, "subnet", "vpc", ""),
			edge("e02", core.EdgeTypeContainedIn, "group", "vpc", ""),
			edge("e03", core.EdgeTypeContainedIn, "inside", "subnet", ""),
			edge("e04", core.EdgeTypeDependsOn, "inside", "group", ""),
			edge("e05", core.EdgeTypeRoutesTo, "dns", "lb", core.PurposeRequest),
			edge("e06", core.EdgeTypeRoutesTo, "lb", "inside", core.PurposeEvent),
			edge("e07", core.EdgeTypeReadsWrites, "inside", "db", core.PurposeRequest),
			edge("e08", core.EdgeTypeReadsWrites, "inside", "db", core.PurposeAdministration), // same ends, another reason
			edge("e09", core.EdgeTypeReplicatesTo, "db", "db-unsaid", core.PurposeReplication),
			edge("e10", core.EdgeTypeReadsWrites, "outside", "db", core.PurposeLogOrExport),
			edge("e11", core.EdgeTypeReadsWrites, "unsaid", "db", ""),
			edge("e12", core.EdgeTypeDependsOn, "inside", "group", core.PurposeAdministration), // the group is still listed once
			edge("e13", core.EdgeTypeContainedIn, "subnet", "vpc", core.PurposeAdministration), // and the VPC is still the only one
		},
	}
}

// Exporting a design and reading the Terraform back keeps which service each component is, what the design said
// about it, and why each connection exists: nothing lost, nothing added.
func TestGenerate_IdentitySettingsAndPurposeRoundTrip(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	doc := identityDoc()
	drawn, err := ingest.IngestCanvas(doc, registry, 1)
	if err != nil || drawn.IR == nil {
		t.Fatalf("IngestCanvas = %+v, %v", drawn.Insufficient, err)
	}
	back := reingest(t, doc, registry, nil)

	want, got := serviceFacts(drawn.IR), serviceFacts(back)
	// The engine nobody chose is an input variable in the bundle, so reading it back says "not readable", which is
	// recorded as an empty value and means the same as nothing stated.
	want["db-unsaid"] += " engine="
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s came back as %q, want %q", id, got[id], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d facts came back, want %d: %v", len(got), len(want), got)
	}
	for _, n := range back.Nodes {
		for _, s := range n.Service.Settings {
			if s.Provenance.Kind != core.KindStated || s.Provenance.Source == "" {
				t.Errorf("%s %s: provenance %+v, want stated with a source", n.ID, s.Key, s.Provenance)
			}
		}
	}
}

// Exporting a design must not change what Preflight says about its connections. The engine nobody chose comes back as a
// variable, so this holds only because a setting that cannot be read counts as one that was not stated.
func TestGenerate_ConnectionAnswersSurviveTheRoundTrip(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	data, err := awsprovider.LoadServices()
	if err != nil {
		t.Fatal(err)
	}
	cat := core.NewServiceCatalogue(data.Services)
	answers := func(ir *core.IR) map[string]core.ConnectionCheck {
		nodes, out := map[string]core.Node{}, map[string]core.ConnectionCheck{}
		for _, n := range ir.Nodes {
			nodes[n.ID] = n
		}
		for _, e := range ir.Edges {
			out[e.ID] = core.CheckConnection(cat, core.ConnectionQuestionOf(e, nodes[e.From], nodes[e.To]))
		}
		return out
	}
	doc := identityDoc()
	doc.Edges = append(doc.Edges, core.CanvasEdge{ID: "e14", Type: core.EdgeTypeReadsWrites, From: "db-unsaid", To: "inside", Purpose: core.PurposeRequest})
	drawn, err := ingest.IngestCanvas(doc, registry, 1)
	if err != nil || drawn.IR == nil {
		t.Fatalf("IngestCanvas = %+v, %v", drawn.Insufficient, err)
	}
	want, got := answers(drawn.IR), answers(reingest(t, doc, registry, nil))
	if len(want["e14"].MissingSettings) == 0 {
		t.Fatalf("e14 should depend on the engine nobody chose: %+v", want["e14"])
	}
	for id, w := range want {
		if !reflect.DeepEqual(got[id], w) {
			t.Errorf("%s: drawn: %s: %s\nexported: %s: %s", id, w.Verdict, w.Reason, got[id].Verdict, got[id].Reason)
		}
	}
}

// What the design states is what Terraform applies: a plain argument, never a variable beside it.
func TestGenerate_SettingsAreRealArguments(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate.Generate(identityDoc(), registry)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Unsupported) != 0 {
		t.Fatalf("unsupported: %+v", b.Unsupported)
	}
	main, vars, notes := squeeze(b.Files["main.tf"]), string(b.Files["variables.tf"]), squeeze(b.Files["preflight.tf"])
	for _, want := range []string{
		`engine = "mysql"`, `engine = var.aws_db_instance_db_unsaid_engine`, `load_balancer_type = "network"`,
		"vpc_config { subnet_ids = [aws_subnet.subnet.id] security_group_ids = [aws_security_group.group.id] }",
		"vpc_config { subnet_ids = var.aws_lambda_function_inside_undrawn_vpc_config_subnet_ids security_group_ids = var.aws_lambda_function_inside_undrawn_vpc_config_security_group_ids }",
	} {
		if strings.Count(main, want) != 1 {
			t.Errorf("main.tf has %d of %q, want 1", strings.Count(main, want), want)
		}
	}
	if n := strings.Count(main, "vpc_id = aws_vpc.vpc.id"); n != 2 {
		t.Errorf("main.tf has %d references to the VPC, want 2: from the subnet and from the group", n)
	}
	if n := strings.Count(main, "vpc_config {"); n != 2 {
		t.Errorf("main.tf has %d vpc_config blocks, want 2: only a function the design puts in a VPC gets one", n)
	}
	if strings.Contains(vars, `"aws_db_instance_db_engine"`) {
		t.Error("the engine the design states is also asked for as a variable")
	}
	for _, notWant := range []string{"mysql", "load_balancer_type"} {
		if strings.Contains(notes, notWant) {
			t.Errorf("preflight.tf repeats %q, which main.tf already states", notWant)
		}
	}
}

// Whether names in a network lead to a private endpoint is an argument of the network. An older design states it among
// the exported arguments. Two different answers write neither and say so, and nothing stated writes nothing.
func TestGenerate_TheNameSettingsOfANetwork(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name                 string
		settings, capability map[string]string
		want                 []string
	}{
		{"stated", map[string]string{"enable_dns_support": "true", "enable_dns_hostnames": "true"}, nil, []string{"enable_dns_hostnames = true", "enable_dns_support = true"}},
		{"stated in both places", map[string]string{"enable_dns_hostnames": "false"}, map[string]string{"enable_dns_support": "true", "enable_dns_hostnames": "False"}, []string{"enable_dns_hostnames = false", "enable_dns_support = true"}},
		{"two different answers", map[string]string{"enable_dns_hostnames": "false"}, map[string]string{"enable_dns_support": "true", "enable_dns_hostnames": "true"}, []string{"enable_dns_support = true"}},
		{"nothing stated", nil, nil, nil},
	} {
		doc := identityDoc()
		for i, n := range doc.Nodes {
			if n.ServiceID == "aws_vpc" {
				doc.Nodes[i].ServiceSettings, doc.Nodes[i].Capability = c.settings, c.capability
			}
		}
		b, err := generate.Generate(doc, registry)
		if err != nil {
			t.Fatal(err)
		}
		main := squeeze(b.Files["main.tf"])
		if n := strings.Count(main, "enable_dns_"); n != len(c.want) {
			t.Errorf("%s: %d settings written, want %d", c.name, n, len(c.want))
		}
		for _, w := range c.want {
			if !strings.Contains(main, w) {
				t.Errorf("%s: main.tf has no %q", c.name, w)
			}
		}
		if strings.Contains(string(b.Files["preflight.tf"]), "enable_dns_") {
			t.Errorf("%s: preflight.tf repeats what main.tf states", c.name)
		}
		said := slices.ContainsFunc(b.Incomplete, func(u generate.Unsupported) bool {
			return u.ServiceID == "aws_vpc" && strings.Contains(u.Reason, "one answer to whether DNS hostnames should be on: the design states both false and true")
		})
		if said != (c.name == "two different answers") {
			t.Errorf("%s: said to be contradictory: %v", c.name, said)
		}
	}
}

// A design that uses none of the new fields exports exactly the bundle it always did.
func TestGenerate_NothingStatedNothingWritten(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	doc := identityDoc()
	for i := range doc.Nodes {
		doc.Nodes[i].ServiceSettings = nil
	}
	for i := range doc.Edges {
		doc.Edges[i].Purpose = ""
	}
	b, err := generate.Generate(doc, registry)
	if err != nil {
		t.Fatal(err)
	}
	for _, notWant := range []string{"settings", "purpose"} {
		if strings.Contains(string(b.Files["preflight.tf"]), notWant) {
			t.Errorf("preflight.tf mentions %s for a design that states none", notWant)
		}
	}
	if got := strings.Count(string(b.Files["main.tf"]), "vpc_config"); got != 1 {
		t.Errorf("%d functions got a vpc_config, want the one that is drawn in a subnet with a security group", got)
	}
}

// A blank box is not a statement: it must not become an argument Terraform refuses.
func TestGenerate_ABlankLoadBalancerTypeIsNotWritten(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, blank := range []string{"", " "} {
		b, err := generate.Generate(core.CanvasDocument{Nodes: []core.CanvasNode{{ID: "lb", Type: core.NodeTypeLoadBalancer, Label: "LB",
			ServiceID: "aws_lb", Sizing: map[string]string{"load_balancer_type": blank}}}}, registry)
		if err != nil {
			t.Fatal(err)
		}
		if main := string(b.Files["main.tf"]); strings.Contains(main, "load_balancer_type") {
			t.Errorf("a type of %q was written:\n%s", blank, main)
		}
	}
}

// Someone may edit an exported bundle by hand. The resource then says what is deployed, not the old annotation.
func TestReingest_AnEditedResourceBeatsTheOldAnnotation(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	edit := func(from, to string) func(string) string {
		return func(s string) string {
			if strings.Count(s, from) != 1 {
				t.Fatalf("the bundle has %d of %q, want 1", strings.Count(s, from), from)
			}
			return strings.Replace(s, from, to, 1)
		}
	}
	inside := "  vpc_config {\n    subnet_ids         = [aws_subnet.subnet.id]\n    security_group_ids = [aws_security_group.group.id]\n  }\n"
	outside := "resource \"aws_lambda_function\" \"outside\" {\n"
	for _, c := range []struct {
		name, node, want string
		kind             core.Kind
		edit             func(string) string
	}{
		{"the engine is changed", "db", "postgres", core.KindStated, edit(`"mysql"`, `"postgres"`)},
		{"the engine becomes a variable", "db", "", core.KindStated, edit(`"mysql"`, `var.engine`)},
		{"the function leaves the VPC", "inside", "false", core.KindAssumed, edit(inside, "")},
		{"the function joins a VPC", "outside", "true", core.KindStated, edit(outside, outside+inside)},
		{"the function joins subnets that cannot be read", "outside", "", core.KindStated,
			edit(outside, outside+"  vpc_config {\n    subnet_ids = var.subnets\n  }\n")},
	} {
		key := map[string]string{"db": "engine"}[c.node]
		if key == "" {
			key = "vpc_attached"
		}
		found := false
		for _, n := range reingest(t, identityDoc(), registry, c.edit).Nodes {
			for _, s := range n.Service.Settings {
				if n.ID != c.node || s.Key != key {
					continue
				}
				found = true
				if s.Value != c.want || s.Provenance.Kind != c.kind {
					t.Errorf("%s: %s = %q (%s), want %q (%s)", c.name, key, s.Value, s.Provenance.Kind, c.want, c.kind)
				}
			}
		}
		if !found {
			t.Errorf("%s: %s has no %s", c.name, c.node, key)
		}
	}
}

// Generation is refused, with the reason, for a design the server would refuse too.
func TestGenerate_RefusesAnUnknownPurpose(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	doc := identityDoc()
	doc.Edges[4].Purpose = "logs"
	if _, err := generate.Generate(doc, registry); err == nil || !strings.Contains(err.Error(), "logs") {
		t.Fatalf("err = %v, want one naming the purpose", err)
	}
}

// A service Preflight only names is reported in plain words, not by an internal lookup.
func TestGenerate_AServiceItCannotWriteIsNamed(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate.Generate(core.CanvasDocument{Nodes: []core.CanvasNode{
		{ID: "a", Type: core.NodeTypeExternalDependency, Label: "Amazon Location", ServiceID: "aws_service:location-service", Capability: map[string]string{}},
	}}, registry)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Unsupported) != 1 || b.Unsupported[0].Reason != "Preflight cannot write Terraform for this service yet" || b.Unsupported[0].ServiceID != "aws_service:location-service" {
		t.Errorf("unsupported = %+v", b.Unsupported)
	}
}

// reingest generates doc's bundle, applies edit to its main.tf, and reads it back as Terraform.
func reingest(t *testing.T, doc core.CanvasDocument, registry providers.Registry, edit func(string) string) *core.IR {
	t.Helper()
	return reingested(t, doc, registry, edit).IR
}

func reingested(t *testing.T, doc core.CanvasDocument, registry providers.Registry, edit func(string) string) ingest.Result {
	t.Helper()
	b, err := generate.Generate(doc, registry)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Unsupported) != 0 {
		t.Fatalf("unsupported: %+v", b.Unsupported)
	}
	dir := t.TempDir()
	if err := b.WriteDir(dir); err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(edit(string(b.Files["main.tf"]))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := ingest.Ingest(dir, registry, 1)
	if err != nil || res.IR == nil {
		t.Fatalf("Ingest = %+v, %v", res.Insufficient, err)
	}
	return res
}

// serviceFacts is each node's service and settings, and each connection's ends and purpose, as one line each.
func serviceFacts(ir *core.IR) map[string]string {
	out := map[string]string{}
	for _, n := range ir.Nodes {
		line := n.Service.ID
		for _, s := range n.Service.Settings {
			line += " " + s.Key + "=" + s.Value
		}
		out[n.ID] = line
	}
	for _, e := range ir.Edges {
		out[e.ID] = string(e.Type) + " " + e.From + " " + e.To + " " + string(e.Purpose)
	}
	return out
}

func squeeze(b []byte) string { return strings.Join(strings.Fields(string(b)), " ") }

// The bundle with every setting stated is one the real Terraform CLI accepts.
func TestGenerate_SettingsPassTerraformValidate(t *testing.T) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not on PATH")
	}
	plugins := pluginDir(t)
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate.Generate(identityDoc(), registry)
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
