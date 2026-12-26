package core_test

import (
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

func freeTable() core.PriceTable {
	table := realPriceTable()
	table.NoCharge = map[string]core.NoCharge{
		"example_network": {Quote: "There is no charge for a network.", URL: "https://docs.example.test/network"},
		"example_gateway": {Quote: "A mistake in the data.", URL: "https://docs.example.test/gateway"},
	}
	return table
}

func serviceNode(id, service string, typ core.NodeType) core.Node {
	n := syntheticNode(id, typ)
	n.Service = &core.NodeService{ID: service}
	return n
}

func pricedBalancer() core.Node {
	n := serviceNode("lb", "example_balancer", core.NodeTypeLoadBalancer)
	n.Sizing = &core.Sizing{LoadBalancerType: sp("application")}
	return n
}

func TestComputeCost_APartWithoutAChargeIsNotUnpriced(t *testing.T) {
	ir := &core.IR{Nodes: []core.Node{pricedBalancer(), serviceNode("net", "example_network", core.NodeTypeNetworkBoundary)}}
	report := core.ComputeCost(ir, freeTable(), []string{"eu-west-1"}, syntheticProv())
	if report.UnpricedCount != 0 {
		t.Errorf("UnpricedCount = %d, want 0", report.UnpricedCount)
	}
	free := report.Components[1]
	if free.Decision != core.CostNoCharge || free.MonthlyAmount != 0 || free.SourceURL != "https://docs.example.test/network" || !strings.Contains(free.Reason, "There is no charge for a network.") {
		t.Errorf("network = %+v, want no charge, with the provider's words and their page", free)
	}
	if err := free.Provenance.Validate(); err != nil {
		t.Errorf("provenance: %v", err)
	}

	budget := hardBudgetRequirement(500)
	report = core.ApplyCostBudget(report, budget)
	f := core.BuildCostBudgetFindings(&report, budget)
	if len(f) != 1 || f[0].Outcome.Value != string(core.ComplianceSatisfied) || !strings.Contains(f[0].Evidence[0].Description, "storage, public IPv4 addresses, data transfer and other charges by use are not included") {
		t.Errorf("budget = %+v, want met, and still saying what is not included", f)
	}
}

// One part nobody can price is enough to leave the budget open, however many cost nothing.
func TestComputeCost_FreePartsDoNotHideAnUnpricedOne(t *testing.T) {
	budget := hardBudgetRequirement(500)
	for name, other := range map[string]core.Node{
		"no price for the service":           serviceNode("x", "example_cluster", core.NodeTypeContainerWorkload),
		"a network part nobody says is free": serviceNode("x", "example_subnet_group", core.NodeTypeNetworkBoundary),
		"a box with no service":              syntheticNode("x", core.NodeTypeNetworkBoundary),
	} {
		ir := &core.IR{Nodes: []core.Node{pricedBalancer(), serviceNode("net", "example_network", core.NodeTypeNetworkBoundary), other}}
		report := core.ApplyCostBudget(core.ComputeCost(ir, freeTable(), []string{"eu-west-1"}, syntheticProv()), budget)
		f := core.BuildCostBudgetFindings(&report, budget)
		if report.UnpricedCount != 1 || len(f) != 1 || f[0].Outcome.State != core.AssessmentStateNotAssessable {
			t.Errorf("%s: %d unpriced, budget %+v, want 1 and not assessable", name, report.UnpricedCount, f)
		}
	}
}

// What the design uses as a NAT gateway costs money, whatever the list of free parts says about its service.
func TestComputeCost_ANATGatewayIsNeverFree(t *testing.T) {
	ir := &core.IR{
		Nodes: []core.Node{serviceNode("rt", "example_table", core.NodeTypeNetworkBoundary), serviceNode("nat", "example_gateway", core.NodeTypeNetworkBoundary)},
		Edges: []core.Edge{{From: "rt", To: "nat", Type: core.EdgeTypeRoutesTo, RawAttributes: map[string]any{"target_kind": "nat_gateway"}}},
	}
	if got := core.ComputeCost(ir, freeTable(), []string{"eu-west-1"}, syntheticProv()).Components[1]; got.Decision == core.CostNoCharge {
		t.Errorf("nat = %+v, want a price or none, never free", got)
	}
}

func TestComputeCostDelta_NoChargeIsAKnownPrice(t *testing.T) {
	at := func(d core.CostDecision, amount float64) *core.CostReport {
		return &core.CostReport{SnapshotID: "s", Components: []core.ComponentCost{{NodeID: "n", Decision: d, MonthlyAmount: amount}}}
	}
	for _, tc := range []struct {
		old, new *core.CostReport
		want     core.CostDeltaKind
	}{
		{at(core.CostNoCharge, 0), at(core.CostNoCharge, 0), core.CostDeltaUnchanged},
		{at(core.CostNoCharge, 0), at(core.CostPriced, 10), core.CostDeltaIncreased},
		{at(core.CostPriced, 10), at(core.CostNoCharge, 0), core.CostDeltaDecreased},
		{at(core.CostNoCharge, 0), at(core.CostUnknown, 0), core.CostDeltaBecameUnknown},
	} {
		entries, _ := core.ComputeCostDelta(tc.old, tc.new, syntheticProv())
		if entries[0].Kind != tc.want {
			t.Errorf("%s to %s: %s, want %s", tc.old.Components[0].Decision, tc.new.Components[0].Decision, entries[0].Kind, tc.want)
		}
	}
}

// Prices of another day do not make a free part look as if its price moved.
func TestComputeCostDelta_NoChargeHasNoPriceToMove(t *testing.T) {
	at := func(snapshot string) *core.CostReport {
		return &core.CostReport{SnapshotID: snapshot, Components: []core.ComponentCost{{NodeID: "n", Decision: core.CostNoCharge}}}
	}
	if entries, changed := core.ComputeCostDelta(at("a"), at("b"), syntheticProv()); !changed || entries[0].Kind != core.CostDeltaUnchanged {
		t.Errorf("%+v (changed %v), want unchanged", entries, changed)
	}
}

// How many there are decides what they cost. A box that stands for several, or for none, has no price, and neither has a
// cache that does not say how many nodes it has.
func TestComputeCost_AnUnknownNumberHasNoPrice(t *testing.T) {
	copies := pricedBalancer()
	copies.Resolution = core.ResolutionUnresolved
	oneWithALoop := copies
	oneWithALoop.Provenance = oneWithALoop.Provenance.WithReason(core.DynamicBlockReason)
	freeCopies := serviceNode("net", "example_network", core.NodeTypeNetworkBoundary)
	freeCopies.Resolution = core.ResolutionUnresolved
	cache := func(count *int) core.Node {
		n := serviceNode("cache", "example_cache", core.NodeTypeCache)
		n.Sizing, n.RawAttributes = &core.Sizing{CacheNodeType: sp("cache.r6g.large"), Count: count}, map[string]any{"engine": "redis"}
		return n
	}
	three, none := 3, 0
	for name, c := range map[string]struct {
		node core.Node
		want core.CostDecision
	}{
		"one":                       {pricedBalancer(), core.CostPriced},
		"count or for_each":         {copies, core.CostUnknown},
		"a loop in its settings":    {oneWithALoop, core.CostPriced},
		"copies of a free part":     {freeCopies, core.CostNoCharge},
		"a cache of three":          {cache(&three), core.CostPriced},
		"a cache that does not say": {cache(nil), core.CostUnknown},
		"a cache of none":           {cache(&none), core.CostUnknown},
	} {
		if got := core.ComputeCost(&core.IR{Nodes: []core.Node{c.node}}, freeTable(), []string{"eu-west-1"}, syntheticProv()).Components[0]; got.Decision != c.want || (got.Decision == core.CostUnknown && got.MonthlyAmount != 0) {
			t.Errorf("%s: %+v, want %s", name, got, c.want)
		}
	}
}

// A design that calls a database a network contradicts itself. It must not make the database free.
func TestComputeCost_OnlyAPartOfTheNetworkOrAnIdentityIsFree(t *testing.T) {
	db := pricedBalancer()
	db.Service.ID = "example_network"
	if got := core.ComputeCost(&core.IR{Nodes: []core.Node{db}}, freeTable(), []string{"eu-west-1"}, syntheticProv()).Components[0]; got.Decision != core.CostPriced {
		t.Errorf("%+v, want its price", got)
	}
}

func TestReportHTML_SaysWhatCostsNothingAndWhatHasNoPrice(t *testing.T) {
	ir := &core.IR{Nodes: []core.Node{pricedBalancer(), serviceNode("net", "example_network", core.NodeTypeNetworkBoundary), serviceNode("x", "example_cluster", core.NodeTypeContainerWorkload)}}
	cost := core.ComputeCost(ir, freeTable(), []string{"eu-west-1"}, syntheticProv())
	r := openservices.BuildReport("s", 1, "", ir, minimalWorkload(), nil, core.Scorecard{}, &cost, core.PriceTable{}, nil)
	page, err := core.RenderReportHTML(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"no charge</td>", `<a href="https://docs.example.test/network">`, "1 part of the design has no price and is not in this total", "do not include public IPv4 addresses or usage-based charges (data transfer"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not have %q", want)
		}
	}
}
