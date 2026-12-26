package generate_test

import (
	"regexp"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
)

// What the Terraform provider makes up a name for when the code has none, and the argument the code gives it with.
var namedByTheProvider = map[string]string{
	"aws_s3_bucket": "bucket_prefix", "aws_db_instance": "identifier_prefix", "aws_db_subnet_group": "name_prefix",
	"aws_rds_cluster": "cluster_identifier_prefix", "aws_rds_cluster_instance": "identifier_prefix",
	"aws_security_group": "name_prefix", "aws_iam_role": "name_prefix", "aws_iam_instance_profile": "name_prefix",
	"aws_lb": "name", "aws_lb_target_group": "name",
}

// Every resource that would otherwise be called "terraform-" and a number says whose it is.
func TestGenerate_NoNameIsLeftToTheProvider(t *testing.T) {
	designs := map[string]core.CanvasDocument{"web tiers": webTiers(t)}
	for _, id := range []string{"fleet-tracking", "simple-aws-network", "three-tier-vpc", "enterprise-aws-network", "serverless-api", "event-driven"} {
		tpl, err := templates.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		designs[id] = tpl.Canvas
	}
	head := regexp.MustCompile(`(?m)^resource "(\w+)" "(\w+)" \{$`)
	seen := map[string]bool{}
	for design, doc := range designs {
		b := bundleFor(t, doc)
		names := map[string]string{}
		for _, m := range head.FindAllStringSubmatch(string(b.Files["main.tf"]), -1) {
			argument, ok := namedByTheProvider[m[1]]
			if !ok {
				continue
			}
			seen[m[1]] = true
			text := resource(b, m[1]+"."+m[2])
			_, name, found := strings.Cut(" "+text, " "+argument+` = "`)
			if !found || !strings.HasPrefix(name, "preflight-") {
				t.Errorf("%s: %s.%s has no name that starts with preflight-: %s", design, m[1], m[2], text)
				continue
			}
			name = m[1] + " " + name[:strings.IndexAny(name, `"`)]
			if other := names[name]; other != "" {
				t.Errorf("%s: %s and %s have the same name, %s", design, other, m[2], name)
			}
			names[name] = m[2]
		}
	}
	for typ := range namedByTheProvider {
		if !seen[typ] {
			t.Errorf("no design here has a %s, so its name is not tested", typ)
		}
	}
}

// AWS takes 32 characters for a load balancer, and refuses a second one with the same name. Two that differ only in what does
// not fit still get two names.
func TestGenerate_LongNamesStayApart(t *testing.T) {
	vpc := part("vpc", "aws_vpc", "Network")
	vpc.CIDRBlock = "10.0.0.0/16"
	first, second := part("load_balancer_of_the_shop_13", "aws_lb", "A"), part("load_balancer_of_the_shop_14", "aws_lb", "B")
	upper, lower := part("Front", "aws_lb", "C"), part("front", "aws_lb", "D")
	doc := core.CanvasDocument{Nodes: []core.CanvasNode{vpc, first, second, upper, lower}}
	for _, n := range []string{first.ID, second.ID, upper.ID, lower.ID} {
		doc.Edges = append(doc.Edges, core.CanvasEdge{ID: "in-" + n, From: n, To: "vpc", Type: core.EdgeTypeContainedIn})
	}
	b := bundleFor(t, doc)
	for address, want := range map[string]string{
		"aws_lb.load_balancer_of_the_shop_13": `name = "preflight-load-balancer-${substr(md5(join(" ", [aws_vpc.vpc.id, "load_balancer_of_the_shop_13"])), 0, 6)}"`,
		"aws_lb.load_balancer_of_the_shop_14": `name = "preflight-load-balancer-${substr(md5(join(" ", [aws_vpc.vpc.id, "load_balancer_of_the_shop_14"])), 0, 6)}"`,
		"aws_lb.Front":                        `name = "preflight-front-${substr(md5(join(" ", [aws_vpc.vpc.id, "Front"])), 0, 6)}"`,
		"aws_lb.front":                        `name = "preflight-front-${substr(md5(aws_vpc.vpc.id), 0, 6)}"`,
	} {
		if got := resource(b, address); !strings.Contains(got, want) {
			t.Errorf("%s:\n got %s\nwant %s", address, got, want)
		}
	}
}

// A target group is replaced when its port, its protocol or its VPC changes, and the new one is made while the old one is
// there, so each of those changes its name.
func TestGenerate_ANewTargetGroupHasANewName(t *testing.T) {
	got := resource(bundleFor(t, webTiers(t)), "aws_lb_target_group.load_balancer_13")
	for _, part := range []string{"aws_vpc.network_boundary_1.id", `"instance"`, "var.aws_lb_load_balancer_13_target_port", "var.aws_lb_load_balancer_13_target_protocol"} {
		_, name, _ := strings.Cut(got, "name = ")
		name, _, _ = strings.Cut(name, " target_type")
		if !strings.Contains(name, part) {
			t.Errorf("the name does not change with %s: %s", part, name)
		}
	}
}
