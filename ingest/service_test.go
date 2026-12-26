package ingest

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"preflight/core"
	azureprovider "preflight/providers/azure"
)

func setting(n core.Node, key string) *core.NodeServiceSetting {
	if n.Service == nil {
		return nil
	}
	for i := range n.Service.Settings {
		if n.Service.Settings[i].Key == key {
			return &n.Service.Settings[i]
		}
	}
	return nil
}

func TestTerraformService_Settings(t *testing.T) {
	const network = `
resource "aws_subnet" "a" { vpc_id = aws_vpc.main.id }
`
	type want struct {
		value  string
		kind   core.Kind // "" means the setting must be absent: not stated
		reason string    // text the reason must contain
	}
	notStated := want{}
	unreadable := func(attr string) want { return want{"", core.KindStated, attr + ": "} }
	for name, c := range map[string]struct {
		resource, body, key string
		want                want
	}{
		"engine as written":                   {"aws_db_instance", `engine = "oracle-se2"`, "engine", want{"oracle-se2", core.KindStated, ""}},
		"engine from a variable":              {"aws_db_instance", `engine = var.engine`, "engine", unreadable("engine")},
		"engine taken from another resource":  {"aws_db_instance", `engine = aws_db_instance.other.engine`, "engine", unreadable("engine")},
		"no engine, a restored snapshot":      {"aws_db_instance", `snapshot_identifier = "s"`, "engine", notStated},
		"a null engine is not declared":       {"aws_db_instance", `engine = null`, "engine", notStated},
		"an engine that is not text":          {"aws_db_instance", `engine = { a = "b" }`, "engine", unreadable("engine")},
		"a blank engine":                      {"aws_db_instance", `engine = " "`, "engine", unreadable("engine")},
		"load balancer type as written":       {"aws_lb", `load_balancer_type = "network"`, "load_balancer_type", want{"network", core.KindStated, ""}},
		"load balancer type left out":         {"aws_lb", ``, "load_balancer_type", want{"application", core.KindAssumed, "The default value is application"}},
		"a null type takes the default":       {"aws_lb", `load_balancer_type = null`, "load_balancer_type", want{"application", core.KindAssumed, "The default value is application"}},
		"load balancer type from a condition": {"aws_lb", `load_balancer_type = var.nlb ? "network" : "application"`, "load_balancer_type", unreadable("load_balancer_type")},
		"a replication group has nodes":       {"aws_elasticache_replication_group", ``, "deployment", want{"node_based", core.KindDerived, "serverless"}},
		"the cache engine as written":         {"aws_elasticache_replication_group", `engine = "valkey"`, "engine", want{"valkey", core.KindStated, ""}},
		"the cache engine left out":           {"aws_elasticache_replication_group", ``, "engine", want{"redis", core.KindAssumed, "Default is redis"}},
		"the cache engine from a variable":    {"aws_elasticache_replication_group", `engine = var.engine`, "engine", unreadable("engine")},
		"a function in a subnet":              {"aws_lambda_function", `vpc_config { subnet_ids = [aws_subnet.a.id] }`, "vpc_attached", want{"true", core.KindStated, ""}},
		"a function in a subnet by its ID":    {"aws_lambda_function", `vpc_config { subnet_ids = ["subnet-1"] }`, "vpc_attached", want{"true", core.KindStated, ""}},
		"an empty list of subnets":            {"aws_lambda_function", `vpc_config { subnet_ids = [] }`, "vpc_attached", want{"false", core.KindStated, ""}},
		"no vpc_config":                       {"aws_lambda_function", ``, "vpc_attached", want{"false", core.KindAssumed, "Lambda-managed VPC"}},
		"subnets from a variable":             {"aws_lambda_function", `vpc_config { subnet_ids = var.subnets }`, "vpc_attached", unreadable("vpc_config.subnet_ids")},
		"another resource's whole list":       {"aws_lambda_function", `vpc_config { subnet_ids = aws_lambda_function.y.vpc_config[0].subnet_ids }`, "vpc_attached", unreadable("vpc_config.subnet_ids")},
		"a list that names nothing":           {"aws_lambda_function", `vpc_config { subnet_ids = [null, ""] }`, "vpc_attached", unreadable("vpc_config.subnet_ids")},
		"a vpc_config that leaves them out":   {"aws_lambda_function", `vpc_config { security_group_ids = ["sg-1"] }`, "vpc_attached", unreadable("vpc_config.subnet_ids")},
		"vpc_config written as an argument":   {"aws_lambda_function", `vpc_config = [{ subnet_ids = ["subnet-1"] }]`, "vpc_attached", unreadable("vpc_config.subnet_ids")},
		"a generated vpc_config":              {"aws_lambda_function", `dynamic "vpc_config" { for_each = var.v }`, "vpc_attached", unreadable("vpc_config.subnet_ids")},
		"a function on a capacity provider":   {"aws_lambda_function", `capacity_provider_config { x = 1 }`, "vpc_attached", notStated},
	} {
		t.Run(name, func(t *testing.T) {
			id := c.resource + ".x"
			n := ingestNode(t, id, map[string]string{"net.tf": network, "main.tf": "resource \"" + c.resource + "\" \"x\" {\n" + c.body + "\n}\nresource \"aws_db_instance\" \"other\" {}\n"})
			if n.Service == nil || n.Service.ID != c.resource {
				t.Fatalf("service = %+v, want id %s", n.Service, c.resource)
			}
			if want := core.NewProvenance(core.KindStated, n.Provenance.Source); n.Service.Provenance != want {
				t.Errorf("identity provenance = %+v, want %+v", n.Service.Provenance, want)
			}
			got := setting(n, c.key)
			if c.want == notStated {
				if got != nil {
					t.Fatalf("%s = %+v, want it left out", c.key, *got)
				}
				return
			}
			if got == nil {
				t.Fatalf("%s is missing", c.key)
			}
			if got.Value != c.want.value || got.Provenance.Kind != c.want.kind || !strings.Contains(got.Provenance.Reason, c.want.reason) {
				t.Errorf("got %+v, want %+v", *got, c.want)
			}
			if got.Value == "" && got.Provenance.Reason == "" {
				t.Error("an unreadable setting must say why")
			}
			if err := got.Provenance.Validate(); err != nil {
				t.Errorf("provenance: %v", err)
			}
		})
	}
}

// Every resource type gets an identity, whichever provider it belongs to and even when it expands to many.
func TestTerraformService_EveryNodeHasOne(t *testing.T) {
	n := ingestNode(t, "aws_sqs_queue.q", map[string]string{"q.tf": "resource \"aws_sqs_queue\" \"q\" {\n  count = 2\n}\n"})
	if n.Resolution != core.ResolutionUnresolved || n.Service == nil || n.Service.ID != "aws_sqs_queue" || n.Service.Settings != nil {
		t.Errorf("node = %+v service = %+v, want an unresolved node that still says it is a queue", n.Resolution, n.Service)
	}
	azure, err := azureprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	res, err := Ingest("../golden/azure", azure, 1)
	if err != nil || res.IR == nil {
		t.Fatalf("ingest: %v", err)
	}
	for _, n := range res.IR.Nodes {
		if n.Service == nil || !strings.HasPrefix(n.ID, n.Service.ID+".") {
			t.Errorf("%s: service = %+v", n.ID, n.Service)
		}
	}
}

func canvasNode(t *testing.T, n core.CanvasNode) core.Node {
	t.Helper()
	n.ID, n.Label = "n", "N"
	doc := core.CanvasDocument{Nodes: []core.CanvasNode{n,
		{ID: "entry", Type: core.NodeTypeDNS, Label: "DNS"}, {ID: "store", Type: core.NodeTypeManagedDatabase, Label: "DB"}}}
	res, err := IngestCanvas(doc, awsRegistry(t), 1)
	if err != nil || res.IR == nil {
		t.Fatalf("ingest: %v %+v", err, res.Insufficient)
	}
	if err := res.IR.Validate(); err != nil {
		t.Errorf("the IR does not satisfy its own contract: %v", err)
	}
	for _, got := range res.IR.Nodes {
		if got.ID == "n" {
			return got
		}
	}
	t.Fatal("no node n")
	return core.Node{}
}

func TestCanvasService(t *testing.T) {
	stated := core.NewProvenance(core.KindStated, core.DrawnDesignSource)
	settings := func(kv ...string) []core.NodeServiceSetting {
		var out []core.NodeServiceSetting
		for i := 0; i < len(kv); i += 2 {
			out = append(out, core.NodeServiceSetting{Key: kv[i], Value: kv[i+1], Provenance: stated})
		}
		return out
	}
	for name, c := range map[string]struct {
		node core.CanvasNode
		want *core.NodeService
	}{
		"no service chosen": {core.CanvasNode{Type: core.NodeTypeCompute}, nil},
		"a directory service": {core.CanvasNode{Type: core.NodeTypeExternalDependency, ServiceID: "aws_service:athena"},
			&core.NodeService{ID: "aws_service:athena", Provenance: stated}},
		"settings are sorted and a blank one is not stated": {
			core.CanvasNode{Type: core.NodeTypeManagedDatabase, ServiceID: "aws_db_instance", ServiceSettings: map[string]string{"z": "1", "engine": "postgres", "a": "2", "blank": "", "spaces": "  "}},
			&core.NodeService{ID: "aws_db_instance", Settings: settings("a", "2", "engine", "postgres", "z", "1"), Provenance: stated}},
		"a load balancer's type comes from its sizing": {
			core.CanvasNode{Type: core.NodeTypeLoadBalancer, ServiceID: "aws_lb", Sizing: map[string]string{"load_balancer_type": "network"}},
			&core.NodeService{ID: "aws_lb", Settings: settings("load_balancer_type", "network"), Provenance: stated}},
		"a blank sizing value does not hide the setting": {
			core.CanvasNode{Type: core.NodeTypeLoadBalancer, ServiceID: "aws_lb", Sizing: map[string]string{"load_balancer_type": " "}, ServiceSettings: map[string]string{"load_balancer_type": "network"}},
			&core.NodeService{ID: "aws_lb", Settings: settings("load_balancer_type", "network"), Provenance: stated}},
		"nothing is assumed about a drawn load balancer": {
			core.CanvasNode{Type: core.NodeTypeLoadBalancer, ServiceID: "aws_lb"}, &core.NodeService{ID: "aws_lb", Provenance: stated}},
		"nor about a drawn function": {
			core.CanvasNode{Type: core.NodeTypeCompute, ServiceID: "aws_lambda_function"}, &core.NodeService{ID: "aws_lambda_function", Provenance: stated}},
		"nor about a drawn cache, which may be serverless": {
			core.CanvasNode{Type: core.NodeTypeCache, ServiceID: "aws_elasticache_replication_group"}, &core.NodeService{ID: "aws_elasticache_replication_group", Provenance: stated}},
		"a sizing field of another service is not its setting": {
			core.CanvasNode{Type: core.NodeTypeManagedDatabase, ServiceID: "aws_db_instance", Sizing: map[string]string{"load_balancer_type": "network"}},
			&core.NodeService{ID: "aws_db_instance", Provenance: stated}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := canvasNode(t, c.node).Service; !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

// The sizing value is the source of truth, and the one it overrides is named rather than lost.
func TestCanvasService_ContradictingLoadBalancerTypes(t *testing.T) {
	n := canvasNode(t, core.CanvasNode{Type: core.NodeTypeLoadBalancer, ServiceID: "aws_lb",
		Sizing: map[string]string{"load_balancer_type": "application"}, ServiceSettings: map[string]string{"load_balancer_type": "network"}})
	s := setting(n, "load_balancer_type")
	if s == nil || s.Value != "application" || !strings.Contains(s.Provenance.Reason, `"network"`) {
		t.Errorf("setting = %+v, want application with a reason naming network", s)
	}
}

// The same load balancer, drawn and written in Terraform, has the same service apart from where it was stated.
func TestService_BothProducersGiveTheSameShape(t *testing.T) {
	drawn := canvasNode(t, core.CanvasNode{Type: core.NodeTypeLoadBalancer, ServiceID: "aws_lb", Sizing: map[string]string{"load_balancer_type": "network"}})
	written := ingestNode(t, "aws_lb.x", map[string]string{"lb.tf": "resource \"aws_lb\" \"x\" {\n  load_balancer_type = \"network\"\n}\n"})
	shape := func(n core.Node) string {
		s := *n.Service
		s.Provenance.Source = ""
		s.Settings = append([]core.NodeServiceSetting(nil), s.Settings...)
		for i := range s.Settings {
			s.Settings[i].Provenance.Source = ""
		}
		b, _ := json.Marshal(s)
		return string(b)
	}
	if shape(drawn) != shape(written) {
		t.Errorf("drawn   %s\nwritten %s", shape(drawn), shape(written))
	}
}

func TestCanvasEdge_PurposeReachesTheIR(t *testing.T) {
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{{ID: "entry", Type: core.NodeTypeDNS, Label: "DNS"}, {ID: "store", Type: core.NodeTypeManagedDatabase, Label: "DB"}},
		Edges: []core.CanvasEdge{{ID: "e", Type: core.EdgeTypeRoutesTo, From: "entry", To: "store"}},
	}
	for _, p := range append([]core.ConnectionPurpose{""}, core.ConnectionPurposes...) {
		doc.Edges[0].Purpose = p
		res, err := IngestCanvas(doc, awsRegistry(t), 1)
		if err != nil || res.IR == nil {
			t.Fatal(err)
		}
		if got := res.IR.Edges[0].Purpose; got != p {
			t.Errorf("purpose = %q, want %q", got, p)
		}
		if err := res.IR.Validate(); err != nil {
			t.Errorf("purpose %q: %v", p, err)
		}
	}
}
