package generate_test

import (
	"bytes"
	"os/exec"
	"sort"
	"strings"
	"testing"

	"preflight/core"
	"preflight/generate"
	"preflight/golden/templates"
	awsprovider "preflight/providers/aws"
)

// TestGenerate_NetworkTemplates_Partial pins the network slices of PC-164: every
// primitive, load balancer, database, subnet group and IAM role node generates, the
// partial bundle passes terraform validate, generation is deterministic, and exactly the
// nodes with no emitter yet are reported. No round trip against the fixtures: the edges of a node that is left out are
// dropped, and the role of the simple network states its trust policy, which only the code reader reads.
func TestGenerate_NetworkTemplates_Partial(t *testing.T) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not on PATH")
	}
	plugins := pluginDir(t)
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	for _, tc := range []struct {
		template    string
		generated   int
		unsupported []string
	}{
		{"simple-aws-network", 22, nil},
		{"three-tier-vpc", 22, []string{"aws_eks_cluster.app", "aws_elasticache_replication_group.cache"}},
	} {
		t.Run(tc.template, func(t *testing.T) {
			tpl, err := templates.Load(tc.template)
			if err != nil {
				t.Fatalf("load template: %v", err)
			}
			bundle, err := generate.Generate(tpl.Canvas, registry)
			if err != nil {
				t.Fatalf("generate: %v", err)
			}

			var got []string
			for _, u := range bundle.Unsupported {
				got = append(got, u.NodeID)
			}
			sort.Strings(got)
			if strings.Join(got, ",") != strings.Join(tc.unsupported, ",") {
				t.Fatalf("unsupported nodes:\n got %v\nwant %v", got, tc.unsupported)
			}
			if len(bundle.Addresses) != tc.generated {
				t.Fatalf("generated %d nodes, want %d", len(bundle.Addresses), tc.generated)
			}

			again, err := generate.Generate(tpl.Canvas, registry)
			if err != nil {
				t.Fatal(err)
			}
			for name, b := range bundle.Files {
				if !bytes.Equal(b, again.Files[name]) {
					t.Fatalf("%s differs between two generations of the same design", name)
				}
			}

			dir := t.TempDir()
			if err := bundle.WriteDir(dir); err != nil {
				t.Fatalf("write bundle: %v", err)
			}
			terraform(t, dir, "init", "-backend=false", "-input=false", "-plugin-dir="+plugins)
			terraform(t, dir, "validate", "-no-color")
		})
	}
}

// TestGenerate_Sizing reports what no argument can carry instead of dropping it: a
// sizing key the emitter has no argument for, and a node region in a design that names
// more than one (re-ingest can only fall back to a single workload region).
func TestGenerate_Sizing(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	lb := func(id string, sizing map[string]string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: core.NodeTypeLoadBalancer, ServiceID: "aws_lb", Capability: map[string]string{}, Sizing: sizing}
	}
	reasons := func(doc core.CanvasDocument) map[string]string {
		b, err := generate.Generate(doc, registry)
		if err != nil {
			t.Fatalf("generate: %v", err)
		}
		r := map[string]string{}
		for _, u := range b.Unsupported {
			r[u.NodeID] = u.Reason
		}
		return r
	}

	got := reasons(core.CanvasDocument{Nodes: []core.CanvasNode{
		lb("aws_lb.a", map[string]string{"load_balancer_type": "application", "region": "eu-west-1"}),
		lb("aws_lb.b", map[string]string{"region": "eu-west-1"}),
	}})
	if len(got) != 0 {
		t.Fatalf("single-region design: unexpected unsupported %v", got)
	}

	got = reasons(core.CanvasDocument{Nodes: []core.CanvasNode{
		lb("aws_lb.a", map[string]string{"region": "eu-west-1"}),
		lb("aws_lb.b", map[string]string{"region": "us-east-1"}),
		lb("aws_lb.c", map[string]string{"instance_type": "t3.micro"}),
	}})
	for _, id := range []string{"aws_lb.a", "aws_lb.b"} {
		if !strings.Contains(got[id], "more than one region") {
			t.Errorf("%s: reason %q, want the multi-region report", id, got[id])
		}
	}
	if !strings.Contains(got["aws_lb.c"], "instance type") {
		t.Errorf("aws_lb.c: reason %q, want the instance type reported", got["aws_lb.c"])
	}
}

// TestGenerate_FallbackVariablesDoNotCollide pins the fallback-variable naming: names
// are unique per resource type only, so two same-named resources of different types
// falling back on the same argument, and one route table associated with several
// subnets the bundle cannot hold, must each get their own variable and still validate.
func TestGenerate_FallbackVariablesDoNotCollide(t *testing.T) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not on PATH")
	}
	plugins := pluginDir(t)
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	node := func(id string, typ core.NodeType, service string, sizing map[string]string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: typ, ServiceID: service, Capability: map[string]string{}, Sizing: sizing}
	}
	for _, tc := range []struct {
		name        string
		doc         core.CanvasDocument
		wantVars    []string
		unsupported int
	}{
		{
			name: "same name, different types",
			doc: core.CanvasDocument{Nodes: []core.CanvasNode{
				node("aws_db_subnet_group.main", core.NodeTypeNetworkBoundary, "aws_db_subnet_group", nil),
				node("aws_elasticache_subnet_group.main", core.NodeTypeNetworkBoundary, "aws_elasticache_subnet_group", nil),
			}},
			wantVars: []string{"aws_db_subnet_group_main_subnet_ids", "aws_elasticache_subnet_group_main_subnet_ids"},
		},
		{
			// The subnets name two regions, so they are reported and their
			// associations fall back to one variable each.
			name: "one owner, several companions",
			doc: core.CanvasDocument{
				Nodes: []core.CanvasNode{
					node("aws_route_table.rt", core.NodeTypeNetworkBoundary, "aws_route_table", nil),
					node("aws_subnet.a", core.NodeTypeNetworkBoundary, "aws_subnet", map[string]string{"region": "eu-west-1"}),
					node("aws_subnet.b", core.NodeTypeNetworkBoundary, "aws_subnet", map[string]string{"region": "us-east-1"}),
				},
				Edges: []core.CanvasEdge{
					{ID: "e1", Type: core.EdgeTypeDependsOn, From: "aws_subnet.a", To: "aws_route_table.rt"},
					{ID: "e2", Type: core.EdgeTypeDependsOn, From: "aws_subnet.b", To: "aws_route_table.rt"},
				},
			},
			wantVars:    []string{"aws_route_table_association_rt_a_subnet_id", "aws_route_table_association_rt_b_subnet_id"},
			unsupported: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bundle, err := generate.Generate(tc.doc, registry)
			if err != nil {
				t.Fatalf("generate: %v", err)
			}
			if len(bundle.Unsupported) != tc.unsupported {
				t.Fatalf("unsupported: got %+v, want %d", bundle.Unsupported, tc.unsupported)
			}
			vars := string(bundle.Files["variables.tf"])
			for _, v := range tc.wantVars {
				if strings.Count(vars, `variable "`+v+`"`) != 1 {
					t.Errorf("variables.tf should declare %q exactly once:\n%s", v, vars)
				}
			}
			dir := t.TempDir()
			if err := bundle.WriteDir(dir); err != nil {
				t.Fatalf("write bundle: %v", err)
			}
			terraform(t, dir, "init", "-backend=false", "-input=false", "-plugin-dir="+plugins)
			terraform(t, dir, "validate", "-no-color")
		})
	}
}

// TestGenerate_Route53Record_StatedArgs: a record's name and type are literals when the
// design states them. Both templates lead the name to a load balancer, so what it answers with and its type are in the drawing;
// zone_id never is.
func TestGenerate_Route53Record_StatedArgs(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	for _, tc := range []struct {
		template, name string
		literals       []string
		vars           []string
	}{
		{"simple-aws-network", "simple", []string{`name    = "app.example.com"`, `type    = "A"`, "aws_lb.simple.dns_name"}, []string{"zone_id", "evaluate_target_health"}},
		{"three-tier-vpc", "app", []string{"aws_lb.web.dns_name"}, []string{"zone_id", "name", "evaluate_target_health"}},
	} {
		t.Run(tc.template, func(t *testing.T) {
			tpl, err := templates.Load(tc.template)
			if err != nil {
				t.Fatalf("load template: %v", err)
			}
			bundle, err := generate.Generate(tpl.Canvas, registry)
			if err != nil {
				t.Fatalf("generate: %v", err)
			}
			main, vars := string(bundle.Files["main.tf"]), string(bundle.Files["variables.tf"])
			for _, l := range tc.literals {
				if !strings.Contains(main, l) {
					t.Errorf("main.tf lacks %s", l)
				}
			}
			for _, arg := range []string{"zone_id", "name", "type", "ttl", "records", "evaluate_target_health"} {
				v := "aws_route53_record_" + tc.name + "_" + arg
				want := false
				for _, a := range tc.vars {
					want = want || a == arg
				}
				if got := strings.Contains(vars, `variable "`+v+`"`); got != want {
					t.Errorf("variable %s declared = %v, want %v", v, got, want)
				}
			}
		})
	}
}

// A load balancer with an arrow to a target is written with its listener, its target group and the target. One without an
// arrow is written too, and what it needs before it works is listed: the drawing does not say where it sends anything.
func TestGenerate_ALoadBalancerWithoutATargetIsIncomplete(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	node := func(id string, kind core.NodeType, service string, sizing map[string]string) core.CanvasNode {
		return core.CanvasNode{ID: id, Label: "Box " + id, Type: kind, ServiceID: service, Capability: map[string]string{}, Sizing: sizing}
	}
	b, err := generate.Generate(core.CanvasDocument{
		Nodes: []core.CanvasNode{
			node("web", core.NodeTypeLoadBalancer, "aws_lb", nil), node("plain", core.NodeTypeLoadBalancer, "aws_lb", nil),
			node("odd", core.NodeTypeLoadBalancer, "aws_lb", map[string]string{"instance_type": "t3.micro"}),
			node("fn", core.NodeTypeCompute, "aws_lambda_function", nil), node("jobs", core.NodeTypeQueueStream, "aws_sqs_queue", nil),
		},
		Edges: []core.CanvasEdge{{ID: "e", From: "web", To: "fn", Type: core.EdgeTypeRoutesTo}, {ID: "f", From: "fn", To: "jobs", Type: core.EdgeTypeRoutesTo}},
	}, registry)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Unsupported) != 1 || b.Unsupported[0].NodeID != "odd" || b.Unsupported[0].Incomplete {
		t.Errorf("left out: %+v, want only the one that is not written", b.Unsupported)
	}
	if len(b.Incomplete) != 1 || b.Incomplete[0].NodeID != "plain" || !b.Incomplete[0].Incomplete ||
		!strings.Contains(b.Incomplete[0].Reason, "listener") || !strings.Contains(b.Incomplete[0].Reason, "target group") || !strings.Contains(b.Incomplete[0].Reason, "no arrow") {
		t.Errorf("incomplete: %+v, want the one that sends nothing anywhere", b.Incomplete)
	}
	main := string(b.Files["main.tf"])
	for _, part := range []string{`"aws_lb_listener" "web"`, `"aws_lb_target_group" "web"`, `"aws_lb_target_group_attachment" "web_fn"`, `"aws_lambda_permission" "web_fn"`} {
		if strings.Count(main, "resource "+part) != 1 {
			t.Errorf("the code has %d of %s, want one:\n%s", strings.Count(main, "resource "+part), part, main)
		}
	}
}
