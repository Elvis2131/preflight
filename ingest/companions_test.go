package ingest_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"preflight/core"
	"preflight/ingest"
	awsprovider "preflight/providers/aws"
)

// webCode is a page in front of a machine with a role, and an Aurora cluster behind it, as a person would write it.
const webCode = `
resource "aws_route53_record" "www" { name = "www" }
resource "aws_iam_role" "server" { assume_role_policy = "{}" }
resource "aws_iam_instance_profile" "server" { role = aws_iam_role.server.name }
resource "aws_instance" "web" {
  instance_type        = "t3.small"
  iam_instance_profile = aws_iam_instance_profile.server.name
}
resource "aws_rds_cluster" "orders" { engine = "aurora-postgresql" }
resource "aws_rds_cluster_instance" "orders_1" {
  cluster_identifier = aws_rds_cluster.orders.id
  engine             = "aurora-postgresql"
  instance_class     = "db.r6g.large"
}
resource "aws_rds_cluster_instance" "orders_2" {
  cluster_identifier = aws_rds_cluster.orders.id
  engine             = "aurora-postgresql"
  instance_class     = "db.r6g.large"
}
resource "aws_lb" "front" {}
resource "aws_lb_listener" "front" {
  load_balancer_arn = aws_lb.front.arn
  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.front.arn
  }
}
resource "aws_lb_target_group" "front" {}
resource "aws_lb_target_group_attachment" "front_web" {
  target_group_arn = aws_lb_target_group.front.arn
  target_id        = aws_instance.web.id
}
`

func readCode(t *testing.T, files map[string]string) ingest.Result {
	t.Helper()
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	res, err := ingest.Ingest(dir, registry, 1)
	if err != nil || res.IR == nil {
		t.Fatalf("Ingest = %+v, %v", res.Insufficient, err)
	}
	return res
}

func nodeByID(t *testing.T, ir *core.IR, id string) core.Node {
	t.Helper()
	i := slices.IndexFunc(ir.Nodes, func(n core.Node) bool { return n.ID == id })
	if i < 0 {
		t.Fatalf("no %s in %v", id, ir.Nodes)
	}
	return ir.Nodes[i]
}

// An instance uses a role through a profile, so the profile gives the connection to the role.
func TestIngest_AnInstanceUsesTheRoleOfItsProfile(t *testing.T) {
	res := readCode(t, map[string]string{"main.tf": webCode})
	var found []core.Edge
	for _, e := range res.IR.Edges {
		if e.Type == core.EdgeTypeAuthenticatesVia {
			found = append(found, e)
		}
	}
	if len(found) != 1 || found[0].From != "aws_instance.web" || found[0].To != "aws_iam_role.server" || found[0].Provenance.Kind != core.KindStated || found[0].Provenance.Source == "" {
		t.Errorf("roles in use: %+v, want the role of the profile once", found)
	}
}

// The size of an instance is on the instance; that of an Aurora cluster is on the instances of the cluster.
func TestIngest_SizesOfInstancesAndClusters(t *testing.T) {
	size := func(n core.Node) string {
		switch {
		case n.Sizing == nil:
			return ""
		case n.Sizing.InstanceType != nil:
			return *n.Sizing.InstanceType
		case n.Sizing.InstanceClass != nil:
			return *n.Sizing.InstanceClass
		}
		return ""
	}
	ir := readCode(t, map[string]string{"main.tf": webCode}).IR
	if got := size(nodeByID(t, ir, "aws_instance.web")); got != "t3.small" {
		t.Errorf("the instance has the size %q", got)
	}
	if got := size(nodeByID(t, ir, "aws_rds_cluster.orders")); got != "db.r6g.large" {
		t.Errorf("the cluster has the size %q", got)
	}
	// Two answers, or one that cannot be read, are none.
	for _, other := range []string{`"db.r6g.xlarge"`, `var.size`} {
		text := webCode[:len(webCode)-1] + `
resource "aws_rds_cluster_instance" "orders_3" {
  cluster_identifier = aws_rds_cluster.orders.id
  engine             = "aurora-postgresql"
  instance_class     = ` + other + `
}
`
		if got := size(nodeByID(t, readCode(t, map[string]string{"main.tf": text}).IR, "aws_rds_cluster.orders")); got != "" {
			t.Errorf("with a third instance of %s the cluster has the size %q, want none", other, got)
		}
	}
}

// What was read for another component is not on the list of what was not looked at. An Aurora instance costs money that is
// not in the price, and a profile does not.
func TestIngest_CompanionsAreReadButNotAllAreFree(t *testing.T) {
	res := readCode(t, map[string]string{"main.tf": webCode})
	if got := res.NotChecked(); len(got) != 0 {
		t.Errorf("not checked: %+v, want nothing", got)
	}
	var kinds []string
	for _, r := range res.NotPriced() {
		kinds = append(kinds, r.Kind+"."+r.Name)
	}
	if want := []string{"aws_rds_cluster_instance.orders_1", "aws_rds_cluster_instance.orders_2"}; !slices.Equal(kinds, want) {
		t.Errorf("not priced: %v, want %v", kinds, want)
	}
}

// An arrow of the drawing and the attachment that was written for it are one connection. It is the arrow: it has its name
// and its purpose, and with it the list of targets is the whole list, as it is on the canvas.
func TestIngest_AnArrowToATargetIsTheAttachmentToIt(t *testing.T) {
	const notes = `
locals {
  preflight = {
    schema = "preflight-bundle/1"
    nodes = {
      "aws_lb.front"            = { id = "lb-1", type = "load_balancer", label = "Front", design = {} }
      "aws_instance.web"        = { id = "vm-1", type = "compute", label = "Web", design = {}, sizing = [{ key = "count", value = "3" }, { key = "instance_type", value = "stale" }] }
      "aws_rds_cluster.orders"  = { id = "db-1", type = "managed_database", label = "Orders", design = {}, sizing = [{ key = "allocated_storage_gb", value = "100" }] }
    }
    edges = [
      { id = "arrow-1", type = "routes_to", from = "aws_lb.front", to = "aws_instance.web", purpose = "request" },
      { id = "arrow-2", type = "routes_to", from = "aws_lb.front", to = "aws_instance.web", purpose = "administration" },
    ]
  }
}
`
	ir := readCode(t, map[string]string{"main.tf": webCode, "preflight.tf": notes}).IR
	arrows := map[string]core.Edge{}
	for _, e := range ir.Edges {
		if e.From == "lb-1" && e.To == "vm-1" {
			arrows[e.ID] = e
		}
	}
	if len(arrows) != 2 || arrows["arrow-1"].Purpose != core.PurposeRequest || arrows["arrow-2"].Purpose != core.PurposeAdministration {
		t.Fatalf("connections from the load balancer: %+v, want the two arrows", arrows)
	}
	for id, e := range arrows {
		if len(e.RawAttributes) != 0 {
			t.Errorf("%s still says %v", id, e.RawAttributes)
		}
	}
	// The sizes no argument states are back too, and an argument wins over a note about it.
	if s := nodeByID(t, ir, "vm-1").Sizing; s == nil || s.Count == nil || *s.Count != 3 || s.InstanceType == nil || *s.InstanceType != "t3.small" {
		t.Errorf("sizes of the instance: %+v", s)
	}
	if s := nodeByID(t, ir, "db-1").Sizing; s == nil || s.AllocatedStorageGB == nil || *s.AllocatedStorageGB != 100 || s.InstanceClass == nil {
		t.Errorf("sizes of the cluster: %+v", s)
	}

	// Without a note the attachment alone gives the connection, and says that it is only that.
	for _, e := range readCode(t, map[string]string{"main.tf": webCode}).IR.Edges {
		if e.From == "aws_lb.front" && e.RawAttributes["registration_scope"] != ingest.RegistrationScopeAttachments {
			t.Errorf("%s: %v, want a connection known from the attachment", e.ID, e.RawAttributes)
		}
	}
}

// Who may call a function is read by nothing. Only the permission that a load balancer needs for its own target says no more
// than the target does.
func TestIngest_APermissionToCallAFunctionIsNotChecked(t *testing.T) {
	const rest = `
resource "aws_lambda_function" "admin" {
  function_name = "admin"
}
resource "aws_lb_target_group" "admin" {
  target_type = "lambda"
}
resource "aws_lambda_permission" "it" {
  function_name = aws_lambda_function.admin.function_name
`
	for _, c := range []struct {
		name, says string
		checked    bool
	}{
		{"everybody", `principal = "*"`, false},
		{"another service", `principal = "events.amazonaws.com"`, false},
		{"every load balancer", `principal = "elasticloadbalancing.amazonaws.com"`, false},
		{"a target group of another bundle", "principal = \"elasticloadbalancing.amazonaws.com\"\nsource_arn = \"arn:aws:elasticloadbalancing:us-east-1:123456789012:targetgroup/x/1\"", false},
		{"everybody, by way of a target group", "principal = \"*\"\nsource_arn = aws_lb_target_group.admin.arn", false},
		{"its own target group", "principal = \"elasticloadbalancing.amazonaws.com\"\nsource_arn = aws_lb_target_group.admin.arn", true},
	} {
		res := readCode(t, map[string]string{"main.tf": webCode + rest + c.says + "\n}\n"})
		got := res.NotChecked()
		if c.checked && len(got) != 0 || !c.checked && !slices.Equal(got, []core.ResourceNotChecked{{Kind: "aws_lambda_permission", Name: "it"}}) {
			t.Errorf("%s: not checked: %+v", c.name, got)
		}
	}
}

// How a bucket encrypts is a resource of its own in Terraform. It says something about the bucket, and is nothing left unread.
func TestIngest_ABucketHasTheEncryptionOfItsConfiguration(t *testing.T) {
	const encryption = `
resource "aws_s3_bucket" "files" {}
resource "aws_s3_bucket" "logs" {}
resource "aws_s3_bucket_server_side_encryption_configuration" "files" {
  bucket = aws_s3_bucket.files.id
  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "aws:kms"
    }
  }
}
`
	res := readCode(t, map[string]string{"main.tf": webCode + encryption})
	if got := nodeByID(t, res.IR, "aws_s3_bucket.files").RawAttributes["server_side_encryption"]; got != true {
		t.Errorf("the encryption of the bucket is %v, want true", got)
	}
	if got, stated := nodeByID(t, res.IR, "aws_s3_bucket.logs").RawAttributes["server_side_encryption"]; stated {
		t.Errorf("the other bucket got it too: %v", got)
	}
	for _, r := range append(res.NotChecked(), res.NotPriced()...) {
		if r.Kind == "aws_s3_bucket_server_side_encryption_configuration" {
			t.Errorf("said to be unread or unpriced: %+v", r)
		}
	}
}
