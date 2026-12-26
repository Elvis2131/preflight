package generate_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/generate"
	"preflight/golden/templates"
	"preflight/ingest"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
	"preflight/providers/catalogue"
)

// webTiers is golden/designs/web-tiers: a load balancer in two public subnets, two instances with one role in two private
// ones, and an Aurora cluster behind them, the way a person draws it.
func webTiers(t *testing.T) (doc core.CanvasDocument, workload core.Workload) {
	t.Helper()
	dir := filepath.Join("..", "golden", "designs", "web-tiers")
	for name, v := range map[string]any{"canvas.json": &doc, "workload.json": &workload} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return doc, workload
}

func awsRegistry(t *testing.T) providers.Registry {
	t.Helper()
	r, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func bundleFor(t *testing.T, doc core.CanvasDocument) generate.Bundle {
	t.Helper()
	b, err := generate.Generate(doc, awsRegistry(t))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// resource is the text of one resource of the code, or "" when the code does not have it.
func resource(b generate.Bundle, address string) string {
	typ, name, _ := strings.Cut(address, ".")
	_, rest, found := strings.Cut(string(b.Files["main.tf"]), `resource "`+typ+`" "`+name+`" {`)
	if !found {
		return ""
	}
	text, _, _ := strings.Cut(rest, "\n}\n")
	return strings.Join(strings.Fields(text), " ")
}

func reasons(list []generate.Unsupported) map[string]string {
	out := map[string]string{}
	for _, u := range list {
		out[u.NodeID] = strings.TrimSpace(out[u.NodeID] + " " + u.Reason)
	}
	return out
}

func TestGenerate_WebTiers(t *testing.T) {
	doc, _ := webTiers(t)
	b := bundleFor(t, doc)
	if len(b.Unsupported) != 0 {
		t.Fatalf("left out: %+v", b.Unsupported)
	}
	// The one thing the drawing says and the code cannot: a size Aurora does not take.
	if len(b.Incomplete) != 1 || b.Incomplete[0].NodeID != "managed_database-19" || !strings.Contains(b.Incomplete[0].Reason, "allocated storage (GB), 100") {
		t.Errorf("incomplete: %+v, want the storage of the cluster and nothing else", b.Incomplete)
	}
	for address, want := range map[string]string{
		"aws_instance.compute_15":                                    `ami = var.aws_instance_compute_15_ami instance_type = var.aws_instance_compute_15_instance_type subnet_id = aws_subnet.network_boundary_7.id vpc_security_group_ids = [aws_security_group.network_boundary_16.id] iam_instance_profile = aws_iam_instance_profile.identity_17.name`,
		"aws_instance.compute_18":                                    `ami = var.aws_instance_compute_18_ami instance_type = var.aws_instance_compute_18_instance_type subnet_id = aws_subnet.network_boundary_11.id vpc_security_group_ids = [aws_security_group.network_boundary_16.id] iam_instance_profile = aws_iam_instance_profile.identity_17.name`,
		"aws_iam_instance_profile.identity_17":                       `role = aws_iam_role.identity_17.name`,
		"aws_lb_listener.load_balancer_13":                           `load_balancer_arn = aws_lb.load_balancer_13.arn port = 443 protocol = "HTTPS" certificate_arn = var.aws_lb_load_balancer_13_certificate_arn default_action { type = "forward" target_group_arn = aws_lb_target_group.load_balancer_13.arn }`,
		"aws_lb_target_group.load_balancer_13":                       `target_type = "instance" port = var.aws_lb_load_balancer_13_target_port protocol = var.aws_lb_load_balancer_13_target_protocol vpc_id = aws_vpc.network_boundary_1.id`,
		"aws_rds_cluster.managed_database_19":                        `master_username = var.aws_rds_cluster_managed_database_19_master_username master_password = var.aws_rds_cluster_managed_database_19_master_password engine = "aurora-postgresql" db_subnet_group_name = aws_db_subnet_group.managed_database_19_subnets.name vpc_security_group_ids = [aws_security_group.network_boundary_20.id]`,
		"aws_db_subnet_group.managed_database_19_subnets":            `subnet_ids = [aws_subnet.network_boundary_7.id, aws_subnet.network_boundary_11.id]`,
		"aws_lb_target_group_attachment.load_balancer_13_compute_15": `target_group_arn = aws_lb_target_group.load_balancer_13.arn target_id = aws_instance.compute_15.id`,
		"aws_lb_target_group_attachment.load_balancer_13_compute_18": `target_group_arn = aws_lb_target_group.load_balancer_13.arn target_id = aws_instance.compute_18.id`,
		"aws_rds_cluster_instance.managed_database_19_1":             `cluster_identifier = aws_rds_cluster.managed_database_19.id engine = aws_rds_cluster.managed_database_19.engine instance_class = var.aws_rds_cluster_managed_database_19_instance_class db_subnet_group_name = aws_rds_cluster.managed_database_19.db_subnet_group_name availability_zone = aws_subnet.network_boundary_7.availability_zone`,
		"aws_rds_cluster_instance.managed_database_19_2":             `cluster_identifier = aws_rds_cluster.managed_database_19.id engine = aws_rds_cluster.managed_database_19.engine instance_class = var.aws_rds_cluster_managed_database_19_instance_class db_subnet_group_name = aws_rds_cluster.managed_database_19.db_subnet_group_name availability_zone = aws_subnet.network_boundary_11.availability_zone`,
	} {
		if got := resource(b, address); got != want {
			t.Errorf("%s:\n got %s\nwant %s", address, got, want)
		}
	}
	main, vars := string(b.Files["main.tf"]), string(b.Files["variables.tf"])
	if n := strings.Count(main, `resource "aws_iam_instance_profile"`); n != 1 {
		t.Errorf("%d instance profiles for one role, want one", n)
	}
	// Two ports are open to the load balancer, so the port is asked for, with both in the question.
	if !strings.Contains(vars, "Server A lets it in on ports 80 and 443, and Server B lets it in on ports 80 and 443") {
		t.Errorf("the question for the port does not say what the drawing allows:\n%s", vars)
	}
	if strings.Contains(main, "health_check") {
		t.Error("the code has a health check that the drawing does not state")
	}
	if again := bundleFor(t, doc); !reflect.DeepEqual(b, again) {
		t.Error("the same design gave different code the second time")
	}
}

// Drawing the design, and exporting it and reading the code back, is the same design: the same parts with the same facts,
// the same connections, and the same answers.
func TestGenerate_WebTiersReadsBackTheSame(t *testing.T) {
	doc, workload := webTiers(t)
	registry := awsRegistry(t)
	drawn, err := ingest.IngestCanvas(doc, registry, 1)
	if err != nil || drawn.IR == nil {
		t.Fatalf("IngestCanvas = %+v, %v", drawn.Insufficient, err)
	}
	back := reingest(t, doc, registry, nil)

	want, got := serviceFacts(drawn.IR), serviceFacts(back)
	sizes := func(ir *core.IR) map[string]string {
		out := map[string]string{}
		for _, n := range ir.Nodes {
			b, _ := json.Marshal(n.Sizing)
			out[n.ID] = string(b)
		}
		return out
	}
	if w, g := sizes(drawn.IR), sizes(back); !mapsAgree(t, "size of", w, g, nil) {
		t.Error("the sizes differ")
	}
	// A subnet group is how AWS takes the subnets of a database. It is one more part of the code, and nothing of the drawing.
	const group = "aws_db_subnet_group.managed_database_19_subnets"
	if !mapsAgree(t, "", want, got, func(key, line string) bool { return strings.Contains(key+" "+line, group) }) {
		t.Error("the parts or the connections differ")
	}

	cat, err := catalogue.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"compute-15", "managed_database-19", "load_balancer-13", "identity-17"} {
		answers := func(ir *core.IR) templates.Derived {
			d, err := templates.DeriveFault(ir, cat, workload, core.Fault{Type: "node_loss", Target: target})
			if err != nil {
				t.Fatal(err)
			}
			return d
		}
		w, g := answers(drawn.IR), answers(back)
		if string(w.Findings) != string(g.Findings) {
			t.Errorf("the findings differ\n--- drawn ---\n%s\n--- read back ---\n%s", w.Findings, g.Findings)
		}
		if string(w.Failure) != string(g.Failure) {
			t.Errorf("losing %s: what breaks differs\n--- drawn ---\n%s\n--- read back ---\n%s", target, w.Failure, g.Failure)
		}
	}
}

// mapsAgree reports every key two maps do not have in common with the same value. more says which keys of got may be extra.
func mapsAgree(t *testing.T, what string, want, got map[string]string, more func(key, line string) bool) bool {
	t.Helper()
	same := true
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s %s came back as %q, want %q", what, k, got[k], w)
			same = false
		}
	}
	for k, g := range got {
		if _, ok := want[k]; !ok && (more == nil || !more(k, g)) {
			t.Errorf("%s %s is new: %q", what, k, g)
			same = false
		}
	}
	return same
}

// webDoc is a small network for the cases below: a VPC with two public and two private subnets.
type webDoc struct{ core.CanvasDocument }

func newWebDoc(parts ...core.CanvasNode) *webDoc {
	d := &webDoc{}
	d.Nodes = append(d.Nodes, core.CanvasNode{ID: "vpc", Type: core.NodeTypeNetworkBoundary, Label: "Network", ServiceID: "aws_vpc", CIDRBlock: "10.0.0.0/16"})
	for _, s := range []struct{ id, cidr, zone string }{{"pub-a", "10.0.1.0/24", "eu-west-1a"}, {"pub-b", "10.0.2.0/24", "eu-west-1b"}, {"priv-a", "10.0.3.0/24", "eu-west-1a"}, {"priv-b", "10.0.4.0/24", "eu-west-1b"}} {
		d.Nodes = append(d.Nodes, core.CanvasNode{ID: s.id, Type: core.NodeTypeNetworkBoundary, Label: "Subnet " + s.id, ServiceID: "aws_subnet", CIDRBlock: s.cidr, AvailabilityZone: s.zone})
		d.join(core.EdgeTypeContainedIn, s.id, "vpc")
	}
	d.Nodes = append(d.Nodes, parts...)
	return d
}

func (d *webDoc) join(kind core.EdgeType, from string, to ...string) *webDoc {
	for _, t := range to {
		d.Edges = append(d.Edges, core.CanvasEdge{ID: "e-" + from + "-" + t, Type: kind, From: from, To: t})
	}
	return d
}

func webPart(id, service string, kind core.NodeType, sizing map[string]string) core.CanvasNode {
	return core.CanvasNode{ID: id, Type: kind, Label: strings.ToUpper(id[:1]) + id[1:], ServiceID: service, Capability: map[string]string{}, Sizing: sizing}
}

func server(id string, sizing map[string]string) core.CanvasNode {
	return webPart(id, "aws_instance", core.NodeTypeCompute, sizing)
}

func rules(id string, in ...core.CanvasSecurityGroupRule) core.CanvasNode {
	for i := range in {
		in[i].Direction = "ingress"
	}
	n := webPart(id, "aws_security_group", core.NodeTypeNetworkBoundary, nil)
	n.SecurityGroupRules = in
	return n
}

func open(port int, from string) core.CanvasSecurityGroupRule {
	r := core.CanvasSecurityGroupRule{Protocol: "tcp", FromPort: port, ToPort: port}
	if strings.Contains(from, "/") {
		r.CIDRBlocks = []string{from}
	} else {
		r.SourceSecurityGroup = from
	}
	return r
}

func TestGenerate_AnInstanceIsWrittenAsDrawn(t *testing.T) {
	role := func(id string) core.CanvasNode { return webPart(id, "aws_iam_role", core.NodeTypeIdentity, nil) }
	stated := server("vm", map[string]string{"instance_type": "t3.small", "count": "1"})
	stated.Capability["ami"] = "ami-0123456789abcdef0"
	b := bundleFor(t, newWebDoc(stated).join(core.EdgeTypeContainedIn, "vm", "priv-a").CanvasDocument)
	if got, want := resource(b, "aws_instance.vm"), `ami = "ami-0123456789abcdef0" instance_type = "t3.small" subnet_id = aws_subnet.priv_a.id`; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	if len(b.Incomplete) != 0 || strings.Contains(string(b.Files["variables.tf"]), "aws_instance") {
		t.Errorf("everything is stated, and the code still asks: %+v\n%s", b.Incomplete, b.Files["variables.tf"])
	}

	for _, tc := range []struct {
		name string
		doc  *webDoc
		code string // in the instance
		says []string
	}{
		{"in no subnet", newWebDoc(server("vm", nil)), "", []string{"a subnet", "none", "default VPC"}},
		{"in two subnets", newWebDoc(server("vm", nil)).join(core.EdgeTypeContainedIn, "vm", "priv-a", "priv-b"), "subnet_id = var.aws_instance_vm_subnet_id", []string{"one subnet", "Subnet priv-a and Subnet priv-b"}},
		{"with two roles", newWebDoc(server("vm", nil), role("reader"), role("writer")).join(core.EdgeTypeContainedIn, "vm", "priv-a").join(core.EdgeTypeAuthenticatesVia, "vm", "reader", "writer"),
			"iam_instance_profile = var.aws_instance_vm_iam_instance_profile", []string{"one role", "Reader and Writer"}},
		{"three of it", newWebDoc(server("vm", map[string]string{"count": "3"})).join(core.EdgeTypeContainedIn, "vm", "priv-a"), "subnet_id = aws_subnet.priv_a.id", []string{"number of instances, 3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := bundleFor(t, tc.doc.CanvasDocument)
			got := resource(b, "aws_instance.vm")
			if got == "" || !strings.Contains(got, tc.code) || (tc.code == "" && strings.Contains(got, "subnet_id")) {
				t.Errorf("the instance is %q, want %q in it", got, tc.code)
			}
			for _, w := range tc.says {
				if !strings.Contains(reasons(b.Incomplete)["vm"], w) {
					t.Errorf("said to be missing: %q, want %q in it", reasons(b.Incomplete)["vm"], w)
				}
			}
		})
	}
}

func TestGenerate_HowManyInstancesAClusterHas(t *testing.T) {
	db := func(sizing map[string]string) core.CanvasNode {
		return webPart("db", "aws_rds_cluster", core.NodeTypeManagedDatabase, sizing)
	}
	count := func(b generate.Bundle) int {
		return strings.Count(string(b.Files["main.tf"]), `resource "aws_rds_cluster_instance"`)
	}
	noZone := newWebDoc(db(nil)).join(core.EdgeTypeContainedIn, "db", "priv-a", "priv-b")
	noZone.Nodes[4].AvailabilityZone = ""
	group := newWebDoc(db(nil), webPart("group", "aws_db_subnet_group", core.NodeTypeNetworkBoundary, nil)).
		join(core.EdgeTypeContainedIn, "group", "priv-a", "priv-b").join(core.EdgeTypeContainedIn, "db", "group")
	for _, tc := range []struct {
		name string
		doc  *webDoc
		want int
		asks bool
	}{
		{"two zones", newWebDoc(db(nil)).join(core.EdgeTypeContainedIn, "db", "priv-a", "priv-b"), 2, false},
		{"two subnets in one zone", newWebDoc(db(nil)).join(core.EdgeTypeContainedIn, "db", "priv-a", "pub-a"), 1, false},
		{"through a subnet group", group, 2, false},
		{"a subnet without a zone", noZone, 1, true},
		{"in no subnet", newWebDoc(db(nil)), 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := bundleFor(t, tc.doc.CanvasDocument)
			if got := count(b); got != tc.want {
				t.Errorf("%d instances written, want %d:\n%s", got, tc.want, b.Files["main.tf"])
			}
			asked := strings.Contains(string(b.Files["variables.tf"]), `variable "aws_rds_cluster_db_instance_count"`)
			if asked != tc.asks || strings.Contains(resource(b, "aws_rds_cluster_instance.db"), "count = var.aws_rds_cluster_db_instance_count") != tc.asks {
				t.Errorf("asks how many = %v, want %v", asked, tc.asks)
			}
		})
	}

	b := bundleFor(t, newWebDoc(db(map[string]string{"instance_class": "db.r6g.large", "storage_type": "aurora-iopt1"})).join(core.EdgeTypeContainedIn, "db", "priv-a").CanvasDocument)
	if got := resource(b, "aws_rds_cluster_instance.db_1"); !strings.Contains(got, `instance_class = "db.r6g.large"`) || strings.Contains(string(b.Files["variables.tf"]), "instance_class") {
		t.Errorf("the class is stated, and the code has %s", got)
	}
	if !strings.Contains(resource(b, "aws_rds_cluster.db"), `storage_type = "aurora-iopt1"`) || len(b.Incomplete) != 0 {
		t.Errorf("the storage type Aurora takes is not written, or is reported: %+v", b.Incomplete)
	}
	b = bundleFor(t, newWebDoc(db(map[string]string{"storage_type": "gp3"})).join(core.EdgeTypeContainedIn, "db", "priv-a").CanvasDocument)
	if strings.Contains(resource(b, "aws_rds_cluster.db"), "storage_type") || !strings.Contains(reasons(b.Incomplete)["db"], "storage type, gp3") {
		t.Errorf("a storage type Aurora does not have is written, or not reported: %+v", b.Incomplete)
	}
}

func TestGenerate_PortsComeFromTheSecurityGroups(t *testing.T) {
	const listener, group = "aws_lb_listener.lb", "aws_lb_target_group.lb"
	front := func(in ...core.CanvasSecurityGroupRule) core.CanvasNode { return rules("front", in...) }
	back := func(in ...core.CanvasSecurityGroupRule) core.CanvasNode { return rules("back", in...) }
	design := func(kind string, groups ...core.CanvasNode) *webDoc {
		sizing := map[string]string{}
		if kind != "" {
			sizing["load_balancer_type"] = kind
		}
		d := newWebDoc(append(groups, webPart("lb", "aws_lb", core.NodeTypeLoadBalancer, sizing), server("vm", nil))...).
			join(core.EdgeTypeContainedIn, "lb", "pub-a", "pub-b").join(core.EdgeTypeContainedIn, "vm", "priv-a").join(core.EdgeTypeRoutesTo, "lb", "vm")
		for _, g := range groups {
			d.join(core.EdgeTypeDependsOn, map[string]string{"front": "lb", "back": "vm"}[g.ID], g.ID)
		}
		return d
	}
	for _, tc := range []struct {
		name           string
		doc            *webDoc
		listens, sends string
		asks           []string
	}{
		{"one port each", design("", front(open(80, "0.0.0.0/0")), back(open(80, "front"))), `port = 80 protocol = "HTTP" default_action`, `port = 80 protocol = "HTTP"`, nil},
		{"the same port twice", design("application", front(open(443, "0.0.0.0/0"), open(443, "10.0.0.0/8")), back(open(443, "front"))), `port = 443 protocol = "HTTPS" certificate_arn = var.aws_lb_lb_certificate_arn`, `port = 443 protocol = "HTTPS"`, []string{"certificate_arn"}},
		// The port is known. Whether HTTP or HTTPS is spoken on it is not.
		{"a port of their own", design("", front(open(8080, "0.0.0.0/0")), back(open(3000, "front"))), "port = 8080 protocol = var.aws_lb_lb_listener_protocol certificate_arn = var.aws_lb_lb_certificate_arn", "port = 3000 protocol = var.aws_lb_lb_target_protocol", []string{"listener_protocol", "target_protocol"}},
		{"two answers", design("", front(open(80, "0.0.0.0/0"), open(443, "0.0.0.0/0")), back(open(80, "front"), open(8080, "front"))), "port = var.aws_lb_lb_listener_port", "port = var.aws_lb_lb_target_port", []string{"listener_port", "listener_protocol", "target_port", "target_protocol"}},
		{"a range", design("", front(core.CanvasSecurityGroupRule{Protocol: "tcp", FromPort: 80, ToPort: 443, CIDRBlocks: []string{"0.0.0.0/0"}}), back(core.CanvasSecurityGroupRule{Protocol: "-1", SourceSecurityGroup: "front"})), "port = var.aws_lb_lb_listener_port", "port = var.aws_lb_lb_target_port", []string{"listener_port", "target_port"}},
		{"no security group", design(""), "port = var.aws_lb_lb_listener_port", "port = var.aws_lb_lb_target_port", []string{"listener_port", "target_port"}},
		// The office may come in on 22; the load balancer stands in 10.0.1.0/24 and 10.0.2.0/24.
		{"a rule by address", design("", front(open(80, "0.0.0.0/0")), back(open(22, "192.0.2.0/24"), open(80, "10.0.0.0/16"))), `port = 80 protocol = "HTTP"`, `port = 80 protocol = "HTTP"`, nil},
		{"a rule that names the load balancer says it best", design("", front(open(80, "0.0.0.0/0")), back(open(22, "0.0.0.0/0"), open(80, "front"))), `port = 80 protocol = "HTTP"`, `port = 80 protocol = "HTTP"`, nil},
		// TCP and TLS can both be on port 443 of a Network Load Balancer.
		{"a network load balancer", design("network", front(open(443, "0.0.0.0/0")), back(open(443, "front"))), "port = 443 protocol = var.aws_lb_lb_listener_protocol", "port = 443 protocol = var.aws_lb_lb_target_protocol", []string{"listener_protocol", "target_protocol"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := bundleFor(t, tc.doc.CanvasDocument)
			if got := resource(b, listener); !strings.Contains(got, tc.listens) {
				t.Errorf("the listener is %s\nwant %s in it", got, tc.listens)
			}
			if got := resource(b, group); !strings.Contains(got, tc.sends) || !strings.Contains(got, "vpc_id = aws_vpc.vpc.id") {
				t.Errorf("the target group is %s\nwant %s in it", got, tc.sends)
			}
			vars := string(b.Files["variables.tf"])
			for _, arg := range []string{"listener_port", "listener_protocol", "target_port", "target_protocol"} {
				if got, want := strings.Contains(vars, `"aws_lb_lb_`+arg+`"`), slices.Contains(tc.asks, arg); want && !got || got && tc.asks == nil {
					t.Errorf("asks for %s = %v, want %v", arg, got, want)
				}
			}
			if len(b.Incomplete) != 0 {
				t.Errorf("said to be missing: %+v, want nothing: what is open is a variable", b.Incomplete)
			}
		})
	}
}

func TestGenerate_WhatALoadBalancerCannotBeGiven(t *testing.T) {
	fn := func(id string) core.CanvasNode { return webPart(id, "aws_lambda_function", core.NodeTypeCompute, nil) }
	lb := func(kind string) core.CanvasNode {
		return webPart("lb", "aws_lb", core.NodeTypeLoadBalancer, map[string]string{"load_balancer_type": kind})
	}
	other := newWebDoc(lb("application"), server("vm", nil), server("far", nil),
		core.CanvasNode{ID: "vpc-2", Type: core.NodeTypeNetworkBoundary, Label: "Other network", ServiceID: "aws_vpc"},
		core.CanvasNode{ID: "far-a", Type: core.NodeTypeNetworkBoundary, Label: "Far", ServiceID: "aws_subnet"}).
		join(core.EdgeTypeContainedIn, "far-a", "vpc-2").join(core.EdgeTypeContainedIn, "far", "far-a").
		join(core.EdgeTypeContainedIn, "vm", "priv-a").join(core.EdgeTypeRoutesTo, "lb", "vm", "far")
	logs := newWebDoc(lb("application"), server("vm", nil)).join(core.EdgeTypeContainedIn, "vm", "priv-a")
	logs.Edges = append(logs.Edges, core.CanvasEdge{ID: "logs", Type: core.EdgeTypeRoutesTo, From: "lb", To: "vm", Purpose: core.PurposeLogOrExport})
	for _, tc := range []struct {
		name     string
		doc      *webDoc
		attached int
		says     []string
	}{
		{"functions and instances", newWebDoc(lb("application"), fn("api"), server("vm", nil)).join(core.EdgeTypeContainedIn, "vm", "priv-a").join(core.EdgeTypeRoutesTo, "lb", "api", "vm"), 0, []string{"Api and Vm", "separate target groups"}},
		{"two functions", newWebDoc(lb("application"), fn("api"), fn("shop")).join(core.EdgeTypeRoutesTo, "lb", "api", "shop"), 0, []string{"Api and Shop", "separate target groups"}},
		{"a function behind a network load balancer", newWebDoc(lb("network"), fn("api")).join(core.EdgeTypeRoutesTo, "lb", "api"), 0, []string{"its listener", "Api, which is no kind of target"}},
		{"a gateway load balancer", newWebDoc(lb("gateway"), server("vm", nil)).join(core.EdgeTypeContainedIn, "vm", "priv-a").join(core.EdgeTypeRoutesTo, "lb", "vm"), 0, []string{"its listener", "application or network", `"gateway"`}},
		{"a target in another VPC", other.join(core.EdgeTypeContainedIn, "lb", "pub-a"), 1, []string{"Far, which is in another VPC"}},
		{"an arrow for its logs", logs, 0, []string{"no arrow"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := bundleFor(t, tc.doc.CanvasDocument)
			main := string(b.Files["main.tf"])
			if got := strings.Count(main, `resource "aws_lb_target_group_attachment"`); got != tc.attached || strings.Contains(main, `"aws_lb_listener"`) != (tc.attached > 0) {
				t.Errorf("%d targets attached, want %d, and a listener only with one:\n%s", got, tc.attached, main)
			}
			for _, w := range tc.says {
				if !strings.Contains(reasons(b.Incomplete)["lb"], w) {
					t.Errorf("said to be missing: %q, want %q in it", reasons(b.Incomplete)["lb"], w)
				}
			}
		})
	}
}
