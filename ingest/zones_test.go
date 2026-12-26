package ingest

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"preflight/core"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
)

func awsRegistry(t *testing.T) providers.Registry {
	t.Helper()
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

// ingestNode ingests one Terraform file and returns the named node.
func ingestNode(t *testing.T, id string, files map[string]string) core.Node {
	t.Helper()
	dir := t.TempDir()
	files["entry.tf"] = `
resource "aws_route53_record" "entry" {}
resource "aws_dynamodb_table" "store" {}
resource "aws_vpc" "main" { cidr_block = "10.0.0.0/16" }
`
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := Ingest(dir, awsRegistry(t), 1)
	if err != nil || res.IR == nil {
		t.Fatalf("ingest: %v %+v", err, res.Insufficient)
	}
	for _, n := range res.IR.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no node %s", id)
	return core.Node{}
}

func TestSubnetZone_ReadFromALiteralLocalOnly(t *testing.T) {
	const locals = `
locals {
  az_a     = "eu-west-1a"
  computed = var.zone
  list     = ["eu-west-1a"]
}
variable "zone" { default = "eu-west-1a" }
`
	for name, c := range map[string]struct {
		expr       string
		want       any
		unreadable bool
	}{
		"a literal":                           {`"eu-west-1b"`, "eu-west-1b", false},
		"a local that is a literal":           {`local.az_a`, "eu-west-1a", false},
		"a local that is not a literal":       {`local.computed`, nil, true},
		"a local that is not one name":        {`local.list`, nil, true},
		"an element of a local":               {`local.list[0]`, nil, true},
		"a local that does not exist":         {`local.missing`, nil, true},
		"a variable, even one with a default": {`var.zone`, nil, true},
		"text built from a local":             {`"${local.az_a}"`, nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			n := ingestNode(t, "aws_subnet.s", map[string]string{"locals.tf": locals, "net.tf": `
resource "aws_subnet" "s" {
  vpc_id            = aws_vpc.main.id
  availability_zone = ` + c.expr + `
}`})
			if got := n.RawAttributes["availability_zone"]; got != c.want {
				t.Errorf("availability_zone = %v, want %v", got, c.want)
			}
			if got := len(core.UnresolvedInputs(n, core.AffectsZone)) > 0; got != c.unreadable {
				t.Errorf("recorded as unreadable = %v, want %v (%v)", got, c.unreadable, n.RawAttributes[core.UnresolvedInputsAttr])
			}
		})
	}
}

// Only a subnet's zone is read through a local. Any other attribute written that way is still unreadable.
func TestLocals_OtherAttributesStayUnreadable(t *testing.T) {
	n := ingestNode(t, "aws_db_instance.d", map[string]string{"db.tf": `
locals { ha = true }
resource "aws_db_instance" "d" { multi_az = local.ha }`})
	if v, ok := n.RawAttributes["multi_az"]; ok {
		t.Errorf("multi_az = %v, want it left out", v)
	}
	if v, ok := n.RawAttributes[core.ZoneSpreadAttr]; ok {
		t.Errorf("zone spread = %v, want unknown", v)
	}
}

func TestZoneSpread_FromTerraform(t *testing.T) {
	for name, c := range map[string]struct {
		id, src string
		want    any
	}{
		"RDS with a standby":             {"aws_db_instance.d", `resource "aws_db_instance" "d" { multi_az = true }`, core.ZoneSpreadMulti},
		"RDS with a standby, as text":    {"aws_db_instance.d", `resource "aws_db_instance" "d" { multi_az = "true" }`, core.ZoneSpreadMulti},
		"RDS without one":                {"aws_db_instance.d", `resource "aws_db_instance" "d" { multi_az = false }`, core.ZoneSpreadSingle},
		"RDS, not stated":                {"aws_db_instance.d", `resource "aws_db_instance" "d" {}`, nil},
		"RDS, a variable":                {"aws_db_instance.d", `resource "aws_db_instance" "d" { multi_az = var.ha }`, nil},
		"cache in several zones":         {"aws_elasticache_replication_group.c", `resource "aws_elasticache_replication_group" "c" { multi_az_enabled = true }`, core.ZoneSpreadMulti},
		"cache with failover only":       {"aws_elasticache_replication_group.c", `resource "aws_elasticache_replication_group" "c" { automatic_failover_enabled = true }`, nil},
		"queue":                          {"aws_sqs_queue.q", `resource "aws_sqs_queue" "q" {}`, core.ZoneSpreadRegional},
		"instance":                       {"aws_instance.i", `resource "aws_instance" "i" {}`, core.ZoneSpreadSingle},
		"function: in its subnets":       {"aws_lambda_function.f", `resource "aws_lambda_function" "f" {}`, core.ZoneSpreadMulti},
		"a claim under our own name":     {"aws_db_instance.d", `resource "aws_db_instance" "d" { zone_spread = "regional" }`, nil},
		"the same on another service":    {"aws_lb.l", `resource "aws_lb" "l" { zone_spread = "multi_zone" }`, nil},
		"NAT gateway":                    {"aws_nat_gateway.n", `resource "aws_nat_gateway" "n" {}`, core.ZoneSpreadSingle},
		"load balancer: its subnets say": {"aws_lb.l", `resource "aws_lb" "l" {}`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			n := ingestNode(t, c.id, map[string]string{"r.tf": c.src})
			if got := n.RawAttributes[core.ZoneSpreadAttr]; got != c.want {
				t.Errorf("zone spread = %v, want %v", got, c.want)
			}
		})
	}
}

// A function whose subnets cannot be read must not look like one that is in no VPC at all.
func TestLambda_UnreadableSubnets_ArePlacementNotKnown(t *testing.T) {
	fn := func(vpc string) core.Node {
		return ingestNode(t, "aws_lambda_function.f", map[string]string{"f.tf": `resource "aws_lambda_function" "f" { ` + "\n" + vpc + "\n}"})
	}
	if got := core.UnresolvedInputs(fn("vpc_config {\n subnet_ids = var.subnets\n security_group_ids = []\n}"), core.AffectsPlacement); len(got) != 1 {
		t.Errorf("subnets from a variable: %v, want one record", got)
	}
	if got := core.UnresolvedInputs(fn(""), core.AffectsPlacement); len(got) != 0 {
		t.Errorf("no VPC settings: %v, want none", got)
	}
}

// A cluster's own subnets hold its control plane interfaces. Where its work runs is what its node groups and
// Fargate profiles say, so that is what gets recorded, and anything that leaves it open is recorded too.
func TestWorkerSubnets_ComeFromTheNodeGroups(t *testing.T) {
	const network = `
resource "aws_subnet" "a" {
  vpc_id            = aws_vpc.main.id
  availability_zone = "eu-west-1a"
}
resource "aws_subnet" "b" {
  vpc_id            = aws_vpc.main.id
  availability_zone = "eu-west-1b"
}
`
	const cluster = `
resource "aws_eks_cluster" "c" {
  name = "main"
  vpc_config { subnet_ids = [aws_subnet.a.id, aws_subnet.b.id] }
}
`
	group := func(name, cluster, subnets string) string {
		return "resource \"aws_eks_node_group\" \"" + name + "\" {\n  cluster_name = " + cluster + "\n  subnet_ids = " + subnets + "\n}\n"
	}
	for name, c := range map[string]struct {
		tf   string
		want []string
		open bool
	}{
		"no worker is declared":              {cluster, []string{}, false},
		"one node group":                     {cluster + group("g", "aws_eks_cluster.c.name", "[aws_subnet.a.id]"), []string{"aws_subnet.a"}, false},
		"the cluster named in plain text":    {cluster + group("g", `"main"`, "[aws_subnet.a.id]"), []string{"aws_subnet.a"}, false},
		"two node groups that share one":     {cluster + group("g", "aws_eks_cluster.c.name", "[aws_subnet.b.id]") + group("h", "aws_eks_cluster.c.name", "[aws_subnet.b.id, aws_subnet.a.id]"), []string{"aws_subnet.a", "aws_subnet.b"}, false},
		"another cluster's node group":       {cluster + "resource \"aws_eks_cluster\" \"other\" {}\n" + group("g", "aws_eks_cluster.other.name", "[aws_subnet.a.id]"), []string{}, false},
		"another cluster, in plain text":     {cluster + group("g", `"other"`, "[aws_subnet.a.id]"), []string{}, false},
		"a node group of an unknown cluster": {cluster + group("g", "var.cluster", "[aws_subnet.a.id]"), []string{}, true},
		"subnets that cannot be read":        {cluster + group("g", "aws_eks_cluster.c.name", "var.subnets"), []string{}, true},
		"one group that cannot be read":      {cluster + group("g", "aws_eks_cluster.c.name", "[aws_subnet.a.id]") + group("h", "aws_eks_cluster.c.name", "var.subnets"), []string{"aws_subnet.a"}, true},
		"a Fargate profile": {cluster + `
resource "aws_eks_fargate_profile" "f" {
  cluster_name = aws_eks_cluster.c.name
  subnet_ids   = [aws_subnet.b.id]
}`, []string{"aws_subnet.b"}, false},
		"instances that may have joined it": {cluster + group("g", "aws_eks_cluster.c.name", "[aws_subnet.a.id]") + "resource \"aws_autoscaling_group\" \"x\" {}\n", []string{"aws_subnet.a"}, true},
		"a node group that may be there or not": {cluster + `
resource "aws_eks_node_group" "g" {
  count        = var.extra
  cluster_name = aws_eks_cluster.c.name
  subnet_ids   = [aws_subnet.a.id]
}`, []string{}, true},
		"node groups made with for_each": {cluster + group("g", "aws_eks_cluster.c.name", "[aws_subnet.a.id]") + `
resource "aws_eks_node_group" "h" {
  for_each     = var.groups
  cluster_name = aws_eks_cluster.c.name
  subnet_ids   = [aws_subnet.b.id]
}`, []string{"aws_subnet.a"}, true},
		"a cluster with a dynamic block": {`
resource "aws_eks_cluster" "c" {
  dynamic "compute_config" {
    for_each = var.auto
    content { enabled = true }
  }
}
` + group("g", "aws_eks_cluster.c.name", "[aws_subnet.a.id]"), []string{"aws_subnet.a"}, true},
		"a module that is given the cluster": {cluster + group("g", "aws_eks_cluster.c.name", "[aws_subnet.a.id]") + `
module "nodes" {
  source  = "./nodes"
  cluster = aws_eks_cluster.c.name
}`, []string{"aws_subnet.a"}, true},
		"a module that is given its name": {cluster + group("g", "aws_eks_cluster.c.name", "[aws_subnet.a.id]") + `
module "nodes" {
  source  = "./nodes"
  cluster = "main"
}`, []string{"aws_subnet.a"}, true},
		"a module that is not given it": {cluster + group("g", "aws_eks_cluster.c.name", "[aws_subnet.a.id]") + `
module "bucket" {
  source     = "./bucket"
  name       = "logs"
  depends_on = [aws_eks_cluster.c]
}`, []string{"aws_subnet.a"}, false},
		"EKS Auto Mode": {`
resource "aws_eks_cluster" "c" {
  compute_config { enabled = true }
}`, []string{}, true},
		"EKS Auto Mode turned off": {`
resource "aws_eks_cluster" "c" {
  compute_config { enabled = false }
}`, []string{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			n := ingestNode(t, "aws_eks_cluster.c", map[string]string{"net.tf": network, "eks.tf": c.tf})
			if got := n.RawAttributes[core.WorkerSubnetsAttr]; !reflect.DeepEqual(got, c.want) {
				t.Errorf("worker subnets = %#v, want %#v", got, c.want)
			}
			if why, open := n.RawAttributes[core.WorkerSubnetsOpenAttr]; open != c.open {
				t.Errorf("left open = %v (%v), want %v", open, why, c.open)
			}
		})
	}
}

// A design exported from the canvas renames its nodes. The node groups still belong to the renamed cluster, and
// the subnets they use are listed under the names the rest of the design uses.
func TestWorkerSubnets_FollowRenamedNodes(t *testing.T) {
	n := ingestNode(t, "cluster-1", map[string]string{
		"preflight.tf": `
locals {
  preflight = {
    schema = "preflight-bundle/1"
    nodes = {
      "aws_eks_cluster.c" = { id = "cluster-1", type = "container_workload" }
      "aws_subnet.a"      = { id = "subnet-1", type = "network_boundary" }
    }
    edges = []
  }
}`,
		"eks.tf": `
resource "aws_subnet" "a" { vpc_id = aws_vpc.main.id }
resource "aws_subnet" "b" { vpc_id = aws_vpc.main.id }
resource "aws_eks_cluster" "c" { name = "main" }
resource "aws_eks_node_group" "g" {
  cluster_name = aws_eks_cluster.c.name
  subnet_ids   = [aws_subnet.a.id, aws_subnet.b.id]
}`,
	})
	if got, want := n.RawAttributes[core.WorkerSubnetsAttr], []string{"aws_subnet.b", "subnet-1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("worker subnets = %#v, want %#v", got, want)
	}
	if why, open := n.RawAttributes[core.WorkerSubnetsOpenAttr]; open {
		t.Errorf("left open: %v", why)
	}
}

// Which zones a service runs in is a fact about the service. The canvas cannot author an instance, but one that
// is drawn by hand is still in one zone, and nobody can claim the fact under the name it is stored by.
func TestZoneSpread_FromTheCanvas(t *testing.T) {
	for name, c := range map[string]struct {
		node core.CanvasNode
		want any
	}{
		"instance":              {core.CanvasNode{Type: core.NodeTypeCompute, ServiceID: "aws_instance"}, core.ZoneSpreadSingle},
		"queue":                 {core.CanvasNode{Type: core.NodeTypeQueueStream, ServiceID: "aws_sqs_queue"}, core.ZoneSpreadRegional},
		"claim, unknown spread": {core.CanvasNode{Type: core.NodeTypeManagedDatabase, ServiceID: "aws_db_instance", Capability: map[string]string{core.ZoneSpreadAttr: "regional"}}, nil},
		"claim, no service":     {core.CanvasNode{Type: core.NodeTypeManagedDatabase, Capability: map[string]string{core.ZoneSpreadAttr: "regional"}}, nil},
	} {
		c.node.ID = "x"
		res, err := IngestCanvas(core.CanvasDocument{Nodes: []core.CanvasNode{
			c.node, {ID: "entry", Type: core.NodeTypeDNS}, {ID: "store", Type: core.NodeTypeObjectStore},
		}}, awsRegistry(t), 1)
		if err != nil || res.IR == nil {
			t.Fatalf("%s: %v %+v", name, err, res.Insufficient)
		}
		for _, n := range res.IR.Nodes {
			if n.ID == "x" && n.RawAttributes[core.ZoneSpreadAttr] != c.want {
				t.Errorf("%s: zone spread = %v, want %v", name, n.RawAttributes[core.ZoneSpreadAttr], c.want)
			}
		}
	}
}
