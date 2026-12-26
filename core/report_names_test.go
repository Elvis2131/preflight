package core_test

import (
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

// The printed report of a drawn design calls each part what the person called it. The ids are in the appendix, for
// whoever reads the data behind the report.
func TestRenderReportHTML_APartHasTheNameTheDrawingGivesIt(t *testing.T) {
	ir := rulesDesign(t, allowAll(), sgRule(nil))
	findings := []core.Finding{{ID: "finding.spof.db", Title: "db has no second copy", Dimensions: core.FailureMode{
		AffectedComponents: []string{"db"}, Trigger: `losing this component db stops app, not app.web or "db of journeys"`, Gap: "db runs once"}}}
	cost := &core.CostReport{Currency: "USD", Components: []core.ComponentCost{{NodeID: "app", Decision: core.CostUnknown, Reason: "no price for app"}}}
	report := openservices.BuildReport("s", 1, "<svg/>", ir, core.Workload{}, findings, core.BuildScorecard(findings, 1), cost, core.PriceTable{}, nil)

	print := func(names map[string]string) string {
		page, err := core.RenderReportHTML(report.WithNames(core.NamesOfParts(names)))
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	page := print(map[string]string{"db": "Orders <b>", "app": "Shop", "subnet-a": " ", "subnet-b": "subnet-b"})
	for _, want := range []string{"Orders &lt;b&gt; has no second copy", `losing this service Orders &lt;b&gt; stops Shop, not app.web or &#34;db of journeys&#34;`,
		"<td>Shop</td>", "no price for Shop", "<tr><td>Orders &lt;b&gt;</td><td><code>db</code></td></tr>", "<tr><td>Shop</td><td><code>app</code></td></tr>"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
	if strings.Contains(page, "<b>") || strings.Contains(page, "<code>subnet-") {
		t.Error("a name became markup, or a part without a name of its own is listed")
	}

	// Two parts with one name cannot be told apart by it.
	if page := print(map[string]string{"db": "Main", "app": "Main"}); !strings.Contains(page, "Main (db) has no second copy") || !strings.Contains(page, "no price for Main (app)") {
		t.Error("two parts with the same name are not told apart")
	}
	// Nor can a part that is called what another one's id is.
	if page := print(map[string]string{"app": "db", "db": "Orders"}); !strings.Contains(page, "no price for db (app)") {
		t.Error("a part named like the id of another one is not told apart from it")
	}
	// A design from Terraform has no names: it keeps its addresses.
	if page := print(nil); !strings.Contains(page, "db has no second copy") || strings.Contains(page, "The names of the parts of the design") {
		t.Error("a design without names is not shown by its ids alone")
	}
}

// A traffic path has the name the workload gives it, also inside a sentence, and also when a part has the same id. An
// amount of money has two decimals.
func TestRenderReportHTML_APathHasItsNameAndMoneyIsRounded(t *testing.T) {
	ir := rulesDesign(t, allowAll(), sgRule(nil))
	workload := core.Workload{Journeys: []core.DeclaredJourney{{ID: "db", Name: `Save <an> order`, Path: []string{"app", "db"}}, {ID: "path-2", Path: []string{"app", "db"}}}}
	finding := func(id, trigger string) core.Finding {
		return core.Finding{ID: id, Title: id, Dimensions: core.FailureMode{Trigger: trigger}}
	}
	findings := []core.Finding{finding("finding.a", `journey "db" stops at db`), finding("finding.b", `journey "path-2" stops`)}
	cost := &core.CostReport{Currency: "USD", PricedTotal: 672.6949999999999, Components: []core.ComponentCost{{NodeID: "app", Decision: core.CostPriced, Currency: "USD", MonthlyAmount: 672.6949999999999},
		{NodeID: "db", Decision: core.CostPriced, Currency: "USD", MonthlyAmount: 0.004}}}
	report := openservices.BuildReport("s", 1, "<svg/>", ir, workload, findings, core.BuildScorecard(findings, 1), cost, core.PriceTable{SnapshotID: "prices"}, nil)
	page, err := core.RenderReportHTML(report.WithNames(core.NamesOfParts(map[string]string{"db": "Orders", "app": "Shop"})))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`traffic path &#34;Save &lt;an&gt; order&#34; stops at Orders`, `traffic path &#34;path-2&#34; stops`, "Priced total: USD 672.69 ", "<td>USD 672.69</td>", "<td>less than USD 0.01</td>",
		`traffic path &#34;Save &lt;an&gt; order&#34; is missing its requests per second on average, which this cost needs`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
	for _, never := range []string{"672.694", "steady_rps —"} {
		if strings.Contains(page, never) {
			t.Errorf("the page says %q", never)
		}
	}
}

// The drawing uses the names too, and a name is only ever text in it.
func TestRenderDrawing_NamesTheParts(t *testing.T) {
	ir := &core.IR{Nodes: []core.Node{{ID: "db", Type: core.NodeTypeManagedDatabase}, {ID: "app", Type: core.NodeTypeCompute}}}
	dot := core.RenderDrawing(ir, map[string]string{"db": `A "B" & \N`})
	for _, want := range []string{`"db" [label="A \"B\" &amp; \\N\nmanaged_database"]`, `"app" [label="app\ncompute"]`} {
		if !strings.Contains(dot, want) {
			t.Errorf("missing %s in\n%s", want, dot)
		}
	}
	if core.RenderDrawing(ir, nil) != core.RenderDOT(ir) {
		t.Error("a drawing without names is not the one there was")
	}
}
