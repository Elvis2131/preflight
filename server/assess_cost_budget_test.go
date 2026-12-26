package server_test

// PC-118: end-to-end proof that a declared cost budget requirement (core.Workload.
// Requirements, ID "monthly_cost_budget_usd") produces a real failing compliance
// finding when hard and exceeded, and a trade-off (never a finding) when preference.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"preflight/core"
	"preflight/pricing"
	"preflight/server"
)

func writeWorkloadWithBudget(t *testing.T, priority, amount string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "workload.yaml")
	content := `
schema_version: "1.0.0"
name: payments-api
criticality: tier1
data_classification: PCI
regions:
  - eu-west-1
compliance_profiles:
  - PCI
requirements:
  - id: monthly_cost_budget_usd
    value: ` + amount + `
    priority: ` + priority + `
` + budgetRank(priority)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

func budgetRank(priority string) string {
	if priority == "preference" {
		return "    rank: 1\n"
	}
	return ""
}

func expensiveActiveSnapshot() pricing.Snapshot {
	// Real RDS Multi-AZ + 3-node ElastiCache + ALB rates (core/cost_test.go's own
	// live-fetched fixture) price the golden bundle at roughly $1123/month — a low
	// budget guarantees "exceeded" without depending on exact arithmetic here.
	return pricing.Snapshot{
		ID: "expensive-snap", FetchedAt: time.Now(), Source: "test", Disclaimer: pricing.AWSDisclaimer,
		Entries: []pricing.PriceEntry{
			{Service: "AmazonRDS", Unit: "Hrs", Price: 0.899, Currency: "USD", SKUAttributes: map[string]string{"instanceType": "db.r6g.xlarge", "databaseEngine": "PostgreSQL", "deploymentOption": "Multi-AZ"}},
			// aws-broken declares multi_az = false (Single-AZ) — this row lets both
			// golden bundles resolve against the same snapshot for a clean delta.
			{Service: "AmazonRDS", Unit: "Hrs", Price: 0.45, Currency: "USD", SKUAttributes: map[string]string{"instanceType": "db.r6g.xlarge", "databaseEngine": "PostgreSQL", "deploymentOption": "Single-AZ"}},
			{Service: "AmazonElastiCache", Unit: "Hrs", Price: 0.206, Currency: "USD", SKUAttributes: map[string]string{"instanceType": "cache.r6g.large", "cacheEngine": "Redis", "usagetype": "NodeUsage:cache.r6g.large"}},
			{Service: "AWSELB", Unit: "Hrs", Price: 0.0225, Currency: "USD", SKUAttributes: map[string]string{"usagetype": "LoadBalancerUsage", "operation": "LoadBalancing:Application"}},
		},
	}
}

func TestAssess_HardBudgetExceeded_ProducesFailingFinding(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()
	pricingStore, err := pricing.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("pricing.OpenStore: %v", err)
	}
	defer pricingStore.Close()
	if err := pricingStore.PutSnapshot(expensiveActiveSnapshot()); err != nil {
		t.Fatal(err)
	}
	if err := pricingStore.SetActive("expensive-snap"); err != nil {
		t.Fatal(err)
	}
	store.AttachPricingStore(pricingStore)

	bundleDir, err := filepath.Abs("../golden/aws")
	if err != nil {
		t.Fatal(err)
	}
	workloadPath := writeWorkloadWithBudget(t, "hard", "100")

	resp, err := server.Assess(store, server.AssessRequest{SessionID: "budget-hard", BundleDir: bundleDir, WorkloadPath: workloadPath})
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}
	if resp.Cost == nil || !resp.Cost.BudgetExceeded {
		t.Fatalf("Cost = %+v, want BudgetExceeded=true ($100 budget against a >$1000/month bundle)", resp.Cost)
	}
	if resp.Scorecard.Cost == nil {
		t.Fatal("Scorecard.Cost is nil, want the same Cost report attached as its own dimension")
	}

	found := false
	for _, f := range resp.Findings {
		if f.ID == "finding.cost.budget-compliance" {
			found = true
			status, _ := f.Outcome.Value.(string)
			if status != "unsatisfied" {
				t.Errorf("budget finding status = %q, want unsatisfied", status)
			}
		}
	}
	if !found {
		t.Fatal("expected a finding.cost.budget-compliance finding when a hard budget is exceeded")
	}
}

func TestAssess_PreferenceBudgetExceeded_NoFindingButTradeoffRecorded(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()
	pricingStore, err := pricing.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("pricing.OpenStore: %v", err)
	}
	defer pricingStore.Close()
	if err := pricingStore.PutSnapshot(expensiveActiveSnapshot()); err != nil {
		t.Fatal(err)
	}
	if err := pricingStore.SetActive("expensive-snap"); err != nil {
		t.Fatal(err)
	}
	store.AttachPricingStore(pricingStore)

	bundleDir, err := filepath.Abs("../golden/aws")
	if err != nil {
		t.Fatal(err)
	}
	workloadPath := writeWorkloadWithBudget(t, "preference", "100")

	resp, err := server.Assess(store, server.AssessRequest{SessionID: "budget-pref", BundleDir: bundleDir, WorkloadPath: workloadPath})
	if err != nil {
		t.Fatalf("Assess: %v", err)
	}
	if resp.Cost == nil || !resp.Cost.BudgetExceeded {
		t.Fatalf("Cost = %+v, want BudgetExceeded=true (the trade-off fact must still be recorded)", resp.Cost)
	}
	for _, f := range resp.Findings {
		if f.ID == "finding.cost.budget-compliance" {
			t.Fatalf("got a finding.cost.budget-compliance finding for a PREFERENCE budget — must never happen, got %+v", f)
		}
	}
}

func TestAssess_CostDeltaAcrossVersions(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()
	pricingStore, err := pricing.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("pricing.OpenStore: %v", err)
	}
	defer pricingStore.Close()
	if err := pricingStore.PutSnapshot(expensiveActiveSnapshot()); err != nil {
		t.Fatal(err)
	}
	if err := pricingStore.SetActive("expensive-snap"); err != nil {
		t.Fatal(err)
	}
	store.AttachPricingStore(pricingStore)

	brokenDir, err := filepath.Abs("../golden/aws-broken")
	if err != nil {
		t.Fatal(err)
	}
	realDir, err := filepath.Abs("../golden/aws")
	if err != nil {
		t.Fatal(err)
	}
	workloadPath, err := filepath.Abs("../golden/workload.yaml")
	if err != nil {
		t.Fatal(err)
	}

	v1, err := server.Assess(store, server.AssessRequest{SessionID: "cost-delta-e2e", BundleDir: brokenDir, WorkloadPath: workloadPath})
	if err != nil {
		t.Fatalf("Assess v1: %v", err)
	}
	if v1.CostDelta != nil {
		t.Errorf("v1.CostDelta = %+v, want nil (first version, nothing to diff)", v1.CostDelta)
	}

	v2, err := server.Assess(store, server.AssessRequest{SessionID: "cost-delta-e2e", BundleDir: realDir, WorkloadPath: workloadPath})
	if err != nil {
		t.Fatalf("Assess v2: %v", err)
	}
	if v2.CostSnapshotChanged {
		t.Error("CostSnapshotChanged = true, want false (same active snapshot both times)")
	}
	if len(v2.CostDelta) == 0 {
		t.Fatal("expected real cost delta entries between aws-broken and aws")
	}
	foundIncrease := false
	for _, e := range v2.CostDelta {
		if e.NodeID == "aws_db_instance.payments" && e.ChangeAmount > 0 {
			foundIncrease = true
		}
	}
	if !foundIncrease {
		t.Error("expected the RDS component to show a cost increase (aws-broken is Single-AZ, aws is Multi-AZ)")
	}
}

// The network around a design costs nothing by itself, and AWS says so. It must not keep a budget from being met; one
// part without a price must.
func TestAssessCanvas_PartsAWSDoesNotChargeForDoNotLeaveTheBudgetOpen(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	pricingStore, err := pricing.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer pricingStore.Close()
	if err := errors.Join(pricingStore.PutSnapshot(expensiveActiveSnapshot()), pricingStore.SetActive("expensive-snap")); err != nil {
		t.Fatal(err)
	}
	store.AttachPricingStore(pricingStore)

	node := func(id, service string, typ core.NodeType, sizing map[string]string) core.CanvasNode {
		return core.CanvasNode{ID: id, Label: id, Type: typ, ServiceID: service, Sizing: sizing}
	}
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			node("vpc", "aws_vpc", core.NodeTypeNetworkBoundary, nil),
			node("a", "aws_subnet", core.NodeTypeNetworkBoundary, nil),
			node("b", "aws_subnet", core.NodeTypeNetworkBoundary, nil),
			node("routes", "aws_route_table", core.NodeTypeNetworkBoundary, nil),
			node("firewall", "aws_security_group", core.NodeTypeNetworkBoundary, nil),
			node("rules", "aws_network_acl", core.NodeTypeNetworkBoundary, nil),
			node("internet", "aws_internet_gateway", core.NodeTypeNetworkBoundary, nil),
			node("role", "aws_iam_role", core.NodeTypeIdentity, nil),
			node("lb", "aws_lb", core.NodeTypeLoadBalancer, map[string]string{"load_balancer_type": "application"}),
			node("db", "aws_db_instance", core.NodeTypeManagedDatabase, map[string]string{"instance_class": "db.r6g.xlarge"}),
		},
		Edges: []core.CanvasEdge{
			{From: "a", To: "vpc", Type: core.EdgeTypeContainedIn}, {From: "b", To: "vpc", Type: core.EdgeTypeContainedIn},
			{From: "lb", To: "a", Type: core.EdgeTypeContainedIn}, {From: "lb", To: "b", Type: core.EdgeTypeContainedIn},
			{From: "lb", To: "db", Type: core.EdgeTypeRoutesTo},
		},
	}
	doc.Nodes[1].AvailabilityZone, doc.Nodes[2].AvailabilityZone = "eu-west-1a", "eu-west-1b"
	doc.Nodes[9].Capability = map[string]string{"multi_az": "true", "engine": "postgres"}
	budget := func(session string, doc core.CanvasDocument) (core.Finding, *core.CostReport) {
		t.Helper()
		resp, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: session, Canvas: doc, WorkloadPath: writeWorkloadWithBudget(t, "hard", "5000")})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range resp.Findings {
			if f.ID == "finding.cost.budget-compliance" {
				return f, resp.Cost
			}
		}
		t.Fatal("no budget finding")
		return core.Finding{}, nil
	}

	f, cost := budget("free-parts", doc)
	if cost.UnpricedCount != 0 || f.Outcome.Value != "satisfied" {
		t.Errorf("%d parts without a price, budget %+v, want none and met\n%+v", cost.UnpricedCount, f.Outcome, cost.Components)
	}
	doc.Nodes = append(doc.Nodes, node("nat", "aws_nat_gateway", core.NodeTypeNetworkBoundary, nil))
	doc.Edges = append(doc.Edges, core.CanvasEdge{From: "nat", To: "a", Type: core.EdgeTypeContainedIn})
	if f, cost = budget("with-nat", doc); cost.UnpricedCount != 1 || f.Outcome.State != core.AssessmentStateNotAssessable {
		t.Errorf("with a NAT gateway nobody could price: %d parts without a price, budget %+v, want 1 and not assessable", cost.UnpricedCount, f.Outcome)
	}
}

// Terraform holds more than the engine reads. Whatever is left out has a cost nobody looked at, so the budget stays open,
// and the cost lists it. A load balancer's own settings are no part with a price.
func TestAssess_ABudgetIsNotMetByADesignThatWasOnlyPartlyRead(t *testing.T) {
	store := memoryStore(t)
	pricingStore, err := pricing.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer pricingStore.Close()
	if err := errors.Join(pricingStore.PutSnapshot(expensiveActiveSnapshot()), pricingStore.SetActive("expensive-snap")); err != nil {
		t.Fatal(err)
	}
	store.AttachPricingStore(pricingStore)
	const src = `
resource "aws_vpc" "v" { cidr_block = "10.0.0.0/16" }
resource "aws_lb" "l" { load_balancer_type = "application" }
resource "aws_db_instance" "d" {
  instance_class = "db.r6g.xlarge"
  engine         = "postgres"
  multi_az       = true
}
`
	for name, c := range map[string]struct{ extra, open string }{
		"all read":                          {"", ""},
		"a target group and a listener":     {`resource "aws_lb_target_group" "t" {}` + "\n" + `resource "aws_lb_listener" "l" {}`, ""},
		"data about something else":         {`data "aws_ami" "a" {}`, ""},
		"a file system":                     {`resource "aws_efs_file_system" "f" {}`, "aws_efs_file_system.f"},
		"a module":                          {`module "app" { source = "./app" }`, "module.app"},
		"nodes of a cluster kept elsewhere": {`resource "aws_eks_node_group" "n" { cluster_name = "main" }`, "aws_eks_node_group.n"},
		"a transit gateway attachment":      {`resource "aws_ec2_transit_gateway_vpc_attachment" "t" { vpc_id = aws_vpc.v.id }`, "aws_ec2_transit_gateway_vpc_attachment.t"},
		"an egress-only gateway, free":      {`resource "aws_egress_only_internet_gateway" "e" { vpc_id = aws_vpc.v.id }`, ""},
		"copies of a load balancer":         {`resource "aws_lb" "many" {` + "\n" + `count = 10` + "\n" + `load_balancer_type = "application"` + "\n}", "aws_lb.many"},
		"one per name":                      {`resource "aws_lb" "many" {` + "\n" + `for_each = var.names` + "\n" + `load_balancer_type = "application"` + "\n}", "aws_lb.many"},
		"one with a setting made by a loop": {`resource "aws_lb" "one" {` + "\n" + `load_balancer_type = "application"` + "\n" + `dynamic "access_logs" {` + "\n" + `for_each = var.logs` + "\n" + `content { bucket = access_logs.value }` + "\n}\n}", ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src+c.extra), 0o644); err != nil {
				t.Fatal(err)
			}
			resp, err := server.Assess(store, server.AssessRequest{SessionID: t.Name(), BundleDir: dir, WorkloadPath: writeWorkloadWithBudget(t, "hard", "5000")})
			if err != nil {
				t.Fatal(err)
			}
			var open []string
			for _, p := range resp.Cost.Components {
				if p.Decision == core.CostUnknown {
					open = append(open, p.NodeID)
				}
			}
			var budget core.Finding
			for _, f := range resp.Findings {
				if f.ID == "finding.cost.budget-compliance" {
					budget = f
				}
			}
			met := budget.Outcome.Value == "satisfied"
			if strings.Join(open, " ") != c.open || resp.Cost.UnpricedCount != len(open) || met != (c.open == "") {
				t.Errorf("without a price: %v (%d), budget met: %v; want %q", open, resp.Cost.UnpricedCount, met, c.open)
			}
		})
	}
}
