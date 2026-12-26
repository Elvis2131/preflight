package core_test

// PC-122's own acceptance criteria: "Test asserts mandatory sections/disclaimers are
// present in rendered output." Cost disclaimer, not_assessable reasons, compliance
// not-assessable-from-architecture counts, and the assumptions appendix — the Card's
// own explicit list of content a template must never drop.

import (
	"regexp"
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

func minimalReportForHTML() core.Report {
	ir := &core.IR{}
	workload := core.Workload{}
	report := openservices.BuildReport("s1", 1, "<svg>diagram</svg>", ir, workload, nil, core.Scorecard{VersionNumber: 1}, nil, core.PriceTable{}, nil)
	return report
}

func TestRenderReportHTML_ContainsMandatoryContent(t *testing.T) {
	report := minimalReportForHTML()
	html, err := core.RenderReportHTML(report)
	if err != nil {
		t.Fatalf("RenderReportHTML: %v", err)
	}

	mustContain := []string{
		"<svg>diagram</svg>",                  // the embedded PC-81 diagram, verbatim
		"Cost figures are estimates derived",  // the cost disclaimer, verbatim
		"Assumptions and provenance appendix", // the assumptions appendix section
		"not_assessable",                      // real not_assessable reasons appear
	}
	for _, s := range mustContain {
		if !strings.Contains(html, s) {
			t.Errorf("rendered HTML is missing mandatory content: %q", s)
		}
	}
}

func TestRenderReportHTML_GoldenBundle_ContainsComplianceNotAssessableCounts(t *testing.T) {
	ir := realGoldenIR(t)
	workload := loadGoldenWorkload(t)
	findings := openservices.BuildFindings(ir, workload)
	scorecard := core.BuildScorecard(findings, 1)
	report := openservices.BuildReport("golden", 1, "<svg>diagram</svg>", ir, workload, findings, scorecard, nil, core.PriceTable{}, nil)

	html, err := core.RenderReportHTML(report)
	if err != nil {
		t.Fatalf("RenderReportHTML: %v", err)
	}

	// Hand-verified against the real golden PCI DSS catalog result (core/
	// compliance_catalog_test.go's own TestPCIDSS4_GoldenBundle_HandVerified):
	// PCI DSS shows 12 not-assessable-from-architecture controls (1 assessable, 6 partial).
	if !strings.Contains(html, "<td>PCI DSS 4</td><td>1</td><td>6</td><td class=\"not-assessable\">12</td>") {
		t.Error("rendered HTML does not show the real golden PCI DSS counts (1 assessable, 6 partial, 12 not)")
	}
	if !strings.Contains(html, report.FailureModes.Findings[0].ID) {
		t.Error("rendered HTML does not contain a real finding ID from the golden bundle")
	}
}

// The page is read by people who never saw the contract: its own values and ids are in the appendix only.
func TestRenderReportHTML_MainTextIsPlain(t *testing.T) {
	ir, workload := realGoldenIR(t), loadGoldenWorkload(t)
	findings := openservices.BuildFindings(ir, workload)
	changed := []core.DeltaEntry{{FindingID: findings[0].ID, Kind: "new_risk", OldStatus: "satisfied", NewStatus: "not_assessable", Reason: "a declared journey \"declared journey\" stopped"},
		{FindingID: findings[0].ID, Kind: "unchanged", OldStatus: "not_assessable", NewStatus: "not_assessable", Reason: `no capacity is declared for app: declare one for this component, or "compute_rps" or "app_node_rps" for every component of its kind`},
		{FindingID: findings[0].ID, Kind: "unchanged", OldStatus: "not_assessable", NewStatus: "not_assessable", Reason: "no rpo_seconds requirement declared in workload.yaml"},
		{FindingID: findings[0].ID, Kind: "unchanged", OldStatus: "not_assessable", NewStatus: "not_assessable", Reason: "this IR has no managed_database node to evaluate"}}
	report := openservices.BuildReport("golden", 1, "<svg/>", ir, workload, findings, core.BuildScorecard(findings, 1), nil, core.PriceTable{}, changed)
	fault := core.Fault{Type: "node_loss", Target: ir.Nodes[0].ID}
	report = openservices.WithScenarios(report, ir, workload, []core.SavedScenario{{Name: "lose one", Faults: []core.Fault{fault}}})
	page, err := core.RenderReportHTML(report)
	if err != nil {
		t.Fatal(err)
	}
	_, page, _ = strings.Cut(page, "</style>")
	main, appendix, found := strings.Cut(page, "<h2>Assumptions")
	if !found {
		t.Fatal("the page has no appendix")
	}
	main = regexp.MustCompile(`<[^>]*>`).ReplaceAllString(main, " | ")
	for _, n := range ir.Nodes { // a component's id is its only name in Terraform
		main = strings.ReplaceAll(main, n.ID, "component")
	}
	for _, code := range regexp.MustCompile(`finding\.\S+|\b[a-z]+(?:_[a-z0-9]+)+\b|\bIR\b|workload\.yaml|dimension not evaluated|(?i)\bjourneys?\b`).FindAllString(main, -1) {
		if i := strings.Index(main, code); code != "journey" || !strings.Contains(main[max(0, i-20):i], "&#34;declared") {
			t.Errorf("the main text says %q: …%s…", code, main[max(0, i-60):min(len(main), i+60)])
		}
	}
	for _, f := range findings {
		if !strings.Contains(appendix, "<code>"+f.ID+"</code>") {
			t.Errorf("the appendix does not list %s", f.ID)
		}
	}
	for _, want := range []string{"new risk | ", "met | ", "couldn&#39;t be checked", "a traffic path &#34;declared journey&#34; stopped", "no capacity is declared for app. State it in the settings of the service, or in Traffic and limits for all of its kind"} {
		if !strings.Contains(main, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
}

// A change can be about a check this version no longer has: a connection that was taken away.
func TestRenderReportHTML_NamesACheckThatIsGone(t *testing.T) {
	ir, workload := realGoldenIR(t), loadGoldenWorkload(t)
	findings := openservices.BuildFindings(ir, workload)
	gone := core.Finding{ID: "finding.connection.edge-11", Title: "No documented way: orders to sessions"}
	changed := []core.DeltaEntry{{FindingID: gone.ID, Kind: core.DeltaResolvedRisk, OldStatus: "no_documented_path"}}
	report := openservices.BuildReport("golden", 2, "<svg/>", ir, workload, findings, core.BuildScorecard(findings, 2), nil, core.PriceTable{}, changed)
	page, err := core.RenderReportHTML(report.WithEarlierFindings([]core.Finding{gone}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page, "<td>"+gone.Title+"</td><td>risk gone</td>") || strings.Contains(page, "edge-11") {
		t.Error("the change table does not name the connection that is gone by its title")
	}
}

// The page starts with the name the architect gave the workload. The id of the session is for whoever looks up the data.
func TestRenderReportHTML_StartsWithTheNameOfTheWorkload(t *testing.T) {
	ir, workload := realGoldenIR(t), loadGoldenWorkload(t)
	findings := openservices.BuildFindings(ir, workload)
	page, err := core.RenderReportHTML(openservices.BuildReport("session-7f3a", 3, "<svg/>", ir, workload, findings, core.BuildScorecard(findings, 3), nil, core.PriceTable{}, nil))
	if err != nil {
		t.Fatal(err)
	}
	main, appendix, _ := strings.Cut(page, "<h2>Assumptions")
	if !strings.Contains(main, "<p>"+workload.Name+", version 3</p>") || strings.Contains(main, "session-7f3a") || !strings.Contains(appendix, "session-7f3a") {
		t.Errorf("the page does not start with %q, or has the session id outside its appendix", workload.Name)
	}
	if !strings.Contains(main, "@media print{.diagram{overflow:visible") {
		t.Error("on paper the drawing is cut off where it would scroll")
	}
}

// TestRenderReportHTML_Deterministic proves the same Report value renders to
// byte-identical HTML every time — NFR-1, the same guarantee core.RenderDOT's own
// tests already prove for the diagram.
func TestRenderReportHTML_Deterministic(t *testing.T) {
	report := minimalReportForHTML()
	first, err := core.RenderReportHTML(report)
	if err != nil {
		t.Fatalf("RenderReportHTML: %v", err)
	}
	for i := 0; i < 5; i++ {
		again, err := core.RenderReportHTML(report)
		if err != nil {
			t.Fatalf("RenderReportHTML: %v", err)
		}
		if again != first {
			t.Fatalf("run %d produced different output than the first run", i)
		}
	}
}

// TestRenderReportHTML_EscapesArchitectSuppliedText proves html/template's own
// escaping actually applies to real report content (never assumed) — an XSS-shaped
// finding title must never appear unescaped in the output.
func TestRenderReportHTML_EscapesArchitectSuppliedText(t *testing.T) {
	prov := core.NewProvenance(core.KindDerived, "test")
	findings := []core.Finding{{
		ID: "finding.x", Title: "<script>alert(1)</script>",
		Dimensions: core.FailureMode{
			Trigger: "t", AffectedComponents: []string{"n1"}, Detection: core.DetectionModeled,
			Impact: core.NotAssessable[any]("x", prov).ToEnvelope(), Likelihood: core.DeriveLikelihood(prov).ToEnvelope(),
			Detectability: core.DeriveDetectability(core.DetectionModeled, prov).ToEnvelope(),
			Recoverability: core.Recoverability{
				FailoverPathExists: core.NotAssessable[any]("x", prov).ToEnvelope(),
				RPOFeasible:        core.NotAssessable[any]("x", prov).ToEnvelope(),
			},
		},
		Evidence: []core.EvidenceRef{{Description: "x"}},
		Outcome:  core.NotAssessable[any]("x", prov).ToEnvelope(),
	}}
	scorecard := core.BuildScorecard(findings, 1)
	report := openservices.BuildReport("s1", 1, "<svg>diagram</svg>", &core.IR{}, core.Workload{}, findings, scorecard, nil, core.PriceTable{}, nil)

	html, err := core.RenderReportHTML(report)
	if err != nil {
		t.Fatalf("RenderReportHTML: %v", err)
	}
	if strings.Contains(html, "<script>alert(1)</script>") {
		t.Fatal("finding title was not escaped — real XSS risk in a rendered report")
	}
	if !strings.Contains(html, "&lt;script&gt;") {
		t.Error("expected the finding title to appear HTML-escaped")
	}
	// The diagram itself must still render unescaped — it is real SVG, not text.
	if !strings.Contains(html, "<svg>diagram</svg>") {
		t.Error("the diagram SVG must render unescaped even though other content is escaped")
	}
}

// The drawing is markup already, and it holds the names a design gives its components. Nothing in it may become part of
// the page, nor may the text that says why there is no drawing.
func TestRenderReportHTML_NothingInTheDrawingBecomesMarkup(t *testing.T) {
	const label, escaped = "<img src=x onerror=alert(1)>", "&lt;img src=x onerror=alert(1)&gt;"
	cases := []struct{ name, graph, has string }{
		{"a name in a drawing", `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><!-- c --><g id="n1" class="node"><title>` + escaped + `</title><text x="1">` + escaped + `</text></g></svg>`,
			`<g id="n1" class="node"><title>` + escaped + `</title><text x="1">` + escaped + `</text></g></svg>`},
		{"a value that leaves its quotes", `<svg><g id="&quot;&gt;` + escaped + `"><text>a</text></g></svg>`, `<g id="&#34;&gt;` + escaped + `"><text>a</text></g>`},
		{"things no drawing is made of", `<svg onload="alert(1)"><script>alert(1)</script><g onclick="alert(1)"><foreignObject><img src="x" onerror="alert(1)"/></foreignObject><a href="javascript:alert(1)">b</a><text>kept</text></g></svg>`,
			`<svg><g><text>kept</text></g></svg>`},
		{"a name put in without escaping it", `<svg><text>` + label + `</text></svg>`, `&lt;svg&gt;&lt;text&gt;` + escaped},
		{"drawing failed, and the reason quotes a name", "graph rendering failed: syntax error near '" + label + "'", "graph rendering failed: syntax error near &#39;" + escaped + "&#39;"},
		{"drawing failed, and the name looks like a drawing", "graph rendering failed: near '<svg onload=alert(1)></svg>'", "near &#39;&lt;svg onload=alert(1)&gt;"},
		{"another page", "<html>" + label + "</html>", "&lt;html&gt;" + escaped},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			report := minimalReportForHTML()
			report.Graph = c.graph
			page, err := core.RenderReportHTML(report)
			if err != nil {
				t.Fatal(err)
			}
			_, drawing, _ := strings.Cut(page, `<div class="diagram">`)
			drawing, _, _ = strings.Cut(drawing, "</div>")
			if !strings.Contains(drawing, c.has) {
				t.Errorf("the page has %q, want %q in it", drawing, c.has)
			}
			for _, bad := range []string{"<img", "<script", "<a ", "<foreignObject", "<html", "<svg on", `onclick="`, `onload="`} {
				if strings.Contains(drawing, bad) {
					t.Errorf("%q became markup: %s", bad, drawing)
				}
			}
		})
	}
}
