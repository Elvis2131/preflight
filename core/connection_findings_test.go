package core

import (
	"encoding/json"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// The catalogue is the invented one of connection_check_test.go: alpha or gamma "db" to "store" is a warning, "lb" of
// kind raw to "fn" is refused, "fn" to "store" is documented, "nobody" has no record.

func svc(id, service string, nodeType NodeType, settings ...string) Node {
	n := Node{ID: id, Type: nodeType, Resolution: ResolutionKnown, Provenance: NewProvenance(KindStated, DrawnDesignSource)}
	if service != "" {
		n.Service = &NodeService{ID: service}
	}
	for i := 0; i+1 < len(settings); i += 2 {
		n.Service.Settings = append(n.Service.Settings, NodeServiceSetting{Key: settings[i], Value: settings[i+1], Provenance: NewProvenance(KindStated, DrawnDesignSource)})
	}
	return n
}

func drawnArrow(id string, t EdgeType, from, to string) Edge {
	return Edge{ID: id, Type: t, From: from, To: to, Resolution: ResolutionKnown, Provenance: NewProvenance(KindStated, DrawnDesignSource)}
}

func drawnDesign(edges ...Edge) *IR {
	return &IR{Nodes: []Node{
		svc("orders", "db", NodeTypeManagedDatabase, "engine", "alpha"),
		svc("table", "store", NodeTypeManagedDatabase),
		svc("api", "fn", NodeTypeCompute),
		svc("entry", "lb", NodeTypeLoadBalancer, "kind", "raw"),
		svc("mystery", "nobody", NodeTypeCompute),
	}, Edges: edges}
}

func inTerraform(ir *IR) *IR {
	for i := range ir.Nodes {
		ir.Nodes[i].Provenance = NewProvenance(KindStated, "main.tf:1:"+ir.Nodes[i].ID)
	}
	return ir
}

func review(ir *IR, w Workload, stated ...StatedConnection) ConnectionReview {
	return ReviewConnections(ir, inventedCatalogue(), w, stated)
}

func findingByID(t *testing.T, fs []Finding, id string) Finding {
	t.Helper()
	for _, f := range fs {
		if f.ID == id {
			if err := f.Validate(); err != nil {
				t.Fatalf("%s: %v", id, err)
			}
			return f
		}
	}
	t.Fatalf("no finding %q in %v", id, findingIDs(fs))
	return Finding{}
}

func findingIDs(fs []Finding) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.ID)
	}
	return out
}

func statusOf(f Finding) string {
	if s, ok := f.Outcome.Value.(string); ok {
		return s
	}
	return "not_assessable"
}

func evidenceText(f Finding) string {
	var lines []string
	for _, e := range f.Evidence {
		lines = append(lines, e.Description)
	}
	return strings.Join(lines, "\n")
}

func TestConnectionFindings_OneSummaryAndOnePerProblem(t *testing.T) {
	for name, c := range map[string]struct {
		edges   []Edge
		status  string
		finding string // the problem finding, if any
		problem string
	}{
		"documented":         {[]Edge{drawnArrow("e1", EdgeTypeReadsWrites, "api", "table")}, "satisfied", "", ""},
		"no documented way":  {[]Edge{drawnArrow("e1", EdgeTypeReadsWrites, "api", "table"), drawnArrow("e2", EdgeTypeReadsWrites, "orders", "table")}, "no_documented_path", "finding.connection.e2", "no_documented_path"},
		"not supported":      {[]Edge{drawnArrow("e1", EdgeTypeRoutesTo, "entry", "api"), drawnArrow("e2", EdgeTypeReadsWrites, "orders", "table")}, "unsatisfied", "finding.connection.e1", "unsatisfied"},
		"could not check":    {[]Edge{drawnArrow("e1", EdgeTypeReadsWrites, "api", "table"), drawnArrow("e2", EdgeTypeReadsWrites, "mystery", "table")}, "not_assessable", "", ""},
		"no traffic at all":  {nil, "not_assessable", "", ""},
		"only a depends on":  {[]Edge{drawnArrow("e1", EdgeTypeDependsOn, "orders", "table")}, "not_assessable", "", ""},
		"a missing end":      {[]Edge{drawnArrow("e1", EdgeTypeReadsWrites, "api", "table"), drawnArrow("e2", EdgeTypeReadsWrites, "api", "gone")}, "not_assessable", "", ""},
		"a hidden bad arrow": {[]Edge{drawnArrow("e1", EdgeTypeReadsWrites, "api", "table"), drawnArrow("e2", EdgeTypeDependsOn, "orders", "table")}, "not_assessable", "", ""},
		"a hidden sign in":   {[]Edge{drawnArrow("e1", EdgeTypeReadsWrites, "api", "table"), drawnArrow("e2", EdgeTypeAuthenticatesVia, "orders", "table")}, "not_assessable", "", ""},
		"nesting as a trick": {[]Edge{drawnArrow("e1", EdgeTypeReadsWrites, "api", "table"), drawnArrow("e2", EdgeTypeContainedIn, "orders", "table")}, "not_assessable", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			fs := review(drawnDesign(c.edges...), Workload{}).Findings()
			if got := statusOf(findingByID(t, fs, ConnectionSummaryFindingID)); got != c.status {
				t.Errorf("summary %s, want %s", got, c.status)
			}
			if c.finding == "" {
				if len(fs) != 1 {
					t.Errorf("findings %v, want only the summary", findingIDs(fs))
				}
				return
			}
			f := findingByID(t, fs, c.finding)
			if got := statusOf(f); got != c.problem {
				t.Errorf("%s: %s, want %s", c.finding, got, c.problem)
			}
			if f.Dimensions.Recommendation == "" {
				t.Error("a problem with no advice")
			}
			cited := false
			for _, e := range f.Evidence {
				if e.EdgeID == nil {
					t.Errorf("evidence with no arrow: %+v", e)
				}
				cited = cited || (e.URL != nil && *e.URL != "" && e.Quote != nil && *e.Quote != "" && e.Checked != nil && *e.Checked != "")
			}
			if !cited {
				t.Error("a problem without the words of the provider's page")
			}
		})
	}
}

func TestConnectionFindings_NothingToSayAboutOneService(t *testing.T) {
	ir := &IR{Nodes: []Node{svc("api", "fn", NodeTypeCompute), svc("vpc", "net", NodeTypeNetworkBoundary), svc("role", "people", NodeTypeIdentity)}}
	if fs := review(ir, Workload{}).Findings(); len(fs) != 0 {
		t.Errorf("findings %v", findingIDs(fs))
	}
}

func TestConnectionFindings_EmptyCatalogueNeverPasses(t *testing.T) {
	ir := drawnDesign(drawnArrow("e1", EdgeTypeReadsWrites, "api", "table"))
	fs := ReviewConnections(ir, ServiceCatalogue{}, Workload{}, nil).Findings()
	if got := statusOf(findingByID(t, fs, ConnectionSummaryFindingID)); got != "not_assessable" {
		t.Errorf("with no catalogue the summary is %s", got)
	}
}

// What was not checked is named, one line each, so a design cannot look clean by leaving something out.
func TestConnectionSummary_NamesWhatWasNotChecked(t *testing.T) {
	ir := drawnDesign(drawnArrow("e1", EdgeTypeReadsWrites, "api", "table"), drawnArrow("e2", EdgeTypeReadsWrites, "mystery", "table"), drawnArrow("e3", EdgeTypeDependsOn, "orders", "table"))
	f := findingByID(t, review(ir, Workload{}).Findings(), ConnectionSummaryFindingID)
	text := evidenceText(f)
	for _, want := range []string{
		"2 connections declared: 1 documented, 1 could not be checked. 1 more arrow is not checked as traffic.",
		"mystery to table could not be checked.", "orders to table is not checked as traffic.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the summary does not say %q:\n%s", want, text)
		}
	}
	if want := []string{"mystery", "orders", "table"}; !reflect.DeepEqual(f.Dimensions.AffectedComponents, want) {
		t.Errorf("affected %v, want %v", f.Dimensions.AffectedComponents, want)
	}
}

// The same two services joined by an arrow that is checked: the "depends on" beside it hides nothing.
func TestConnectionSummary_DependsOnBesideACheckedArrow(t *testing.T) {
	ir := drawnDesign(drawnArrow("e1", EdgeTypeReadsWrites, "api", "table"), drawnArrow("e2", EdgeTypeDependsOn, "api", "table"))
	if got := statusOf(findingByID(t, review(ir, Workload{}).Findings(), ConnectionSummaryFindingID)); got != "satisfied" {
		t.Errorf("summary %s, want satisfied", got)
	}
	ir = drawnDesign(drawnArrow("e1", EdgeTypeReadsWrites, "api", "table"), drawnArrow("e2", EdgeTypeDependsOn, "table", "api"))
	if got := statusOf(findingByID(t, review(ir, Workload{}).Findings(), ConnectionSummaryFindingID)); got != "not_assessable" {
		t.Errorf("the other direction was not checked, but the summary is %s", got)
	}
}

func TestConnectionFindings_UnreadableSettingShowsItsReason(t *testing.T) {
	ir := inTerraform(drawnDesign(drawnArrow("e1", EdgeTypeRoutesTo, "entry", "api")))
	for i := range ir.Nodes {
		if ir.Nodes[i].ID == "entry" {
			ir.Nodes[i].Service.Settings[0] = NodeServiceSetting{Key: "kind", Provenance: NewProvenance(KindStated, "main.tf:3").WithReason("load_balancer_type: its value is not a static value")}
		}
	}
	f := findingByID(t, review(ir, Workload{}).Findings(), ConnectionSummaryFindingID)
	if got := statusOf(f); got != "not_assessable" {
		t.Fatalf("summary %s, want not_assessable", got)
	}
	i := slices.IndexFunc(f.Evidence, func(e EvidenceRef) bool {
		return strings.Contains(e.Description, "load_balancer_type: its value is not a static value")
	})
	if i < 0 || f.Evidence[i].NodeID == nil || *f.Evidence[i].NodeID != "entry" || *f.Evidence[i].Attribute != "kind" {
		t.Errorf("the node's own reason is not next to the answer:\n%s", evidenceText(f))
	}
}

func TestConnectionFindings_JourneyHops(t *testing.T) {
	journeys := Workload{Journeys: []DeclaredJourney{
		{ID: "checkout", Path: []string{JourneyInternetSentinel, "entry", "orders|api", "table"}},
		{ID: "refund", Path: []string{"orders", "table"}, Fallback: &JourneyFallback{Path: []string{"api", "table"}}},
	}}
	ir := inTerraform(drawnDesign(drawnArrow("orders->table", EdgeTypeDependsOn, "orders", "table")))
	r := review(ir, journeys)
	if !r.DeclaresTraffic {
		t.Error("journeys declare traffic")
	}
	fs := r.Findings()
	if want := []string{"finding.connection.entry->api", "finding.connection.orders->table", ConnectionSummaryFindingID}; !slices.Equal(sortedUnique(findingIDs(fs)), want) {
		t.Fatalf("findings %v, want %v", findingIDs(fs), want)
	}
	f := findingByID(t, fs, "finding.connection.orders->table")
	if text := evidenceText(f); !strings.Contains(text, "2 journeys: checkout, refund") {
		t.Errorf("the finding does not name its journeys:\n%s", text)
	}
	if text := evidenceText(findingByID(t, fs, ConnectionSummaryFindingID)); strings.Contains(text, "not checked as traffic") {
		t.Errorf("a pair the journeys cover is not hidden:\n%s", text)
	}

	// The same hop drawn as an arrow is one connection, not two.
	ir = drawnDesign(drawnArrow("e1", EdgeTypeReadsWrites, "orders", "table"))
	if fs := review(ir, Workload{Journeys: []DeclaredJourney{{ID: "refund", Path: []string{"orders", "table"}}}}).Findings(); len(fs) != 2 {
		t.Errorf("findings %v, want the arrow's and the summary", findingIDs(fs))
	}
}

// Terraform mentions other resources all the time. Without declared traffic that says nothing about connections.
func TestConnectionFindings_TerraformWithoutTraffic(t *testing.T) {
	ir := inTerraform(drawnDesign(drawnArrow("orders->table", EdgeTypeDependsOn, "orders", "table")))
	r := review(ir, Workload{})
	fs := r.Findings()
	if len(fs) != 1 || statusOf(fs[0]) != "not_assessable" || !strings.Contains(fs[0].Outcome.Reason, "does not say which services send traffic to which") {
		t.Fatalf("%+v", fs)
	}
	if len(r.Facts) != 0 || len(r.NotCheckedAsTraffic) != 0 || r.DeclaresTraffic {
		t.Errorf("a design without declared traffic says more than that: %+v", r)
	}
}

func TestConnectionFindings_StatedByAResource(t *testing.T) {
	end := func(id, service string, settings ...NodeServiceSetting) StatedEnd {
		return StatedEnd{Name: id, Service: &NodeService{ID: service, Settings: settings}}
	}
	prov := NewProvenance(KindStated, "main.tf:9:link.x")
	good := StatedConnection{ID: "link.good", From: end("table", "store"), To: end("api", "fn"), Purpose: PurposeEvent, Provenance: prov}
	bad := StatedConnection{ID: "link.bad", From: end("orders", "db", NodeServiceSetting{Key: "engine", Value: "gamma"}), To: end("table", "store"), Provenance: prov}
	unread := StatedConnection{ID: "link.unread", From: end("var.source", ""), To: end("api", "fn"), Problem: "source: its value is not a static reference", Provenance: prov}

	ir := inTerraform(drawnDesign())
	before, _ := json.Marshal(ir)
	r := review(ir, Workload{}, good)
	if r.DeclaresTraffic {
		t.Error("a resource that joins two services does not declare the design's traffic")
	}
	f := findingByID(t, r.Findings(), ConnectionSummaryFindingID)
	if statusOf(f) != "not_assessable" || !strings.Contains(evidenceText(f), "1 connection declared: 1 documented.") || !strings.Contains(f.Outcome.Reason, "Only the connections its resources state were checked") {
		t.Errorf("%s: %s\n%s", statusOf(f), f.Outcome.Reason, evidenceText(f))
	}

	fs := review(ir, Workload{}, good, bad, unread).Findings()
	f = findingByID(t, fs, "finding.connection.link.bad")
	if statusOf(f) != "no_documented_path" || !strings.Contains(evidenceText(f), "link.bad") {
		t.Errorf("%s\n%s", statusOf(f), evidenceText(f))
	}
	f = findingByID(t, fs, ConnectionSummaryFindingID)
	if statusOf(f) != "no_documented_path" || !strings.Contains(evidenceText(f), "source: its value is not a static reference.") {
		t.Errorf("%s\n%s", statusOf(f), evidenceText(f))
	}
	if after, _ := json.Marshal(ir); string(after) != string(before) {
		t.Error("the review changed the design")
	}
}

func TestDesignFacts(t *testing.T) {
	ir := drawnDesign(drawnArrow("e1", EdgeTypeReadsWrites, "api", "table"), drawnArrow("e2", EdgeTypeReadsWrites, "table", "api"), drawnArrow("e3", EdgeTypeRoutesTo, "orders", "mail"))
	ir.Nodes = append(ir.Nodes, svc("mail", "mailer", NodeTypeQueueStream), svc("vpc", "net", NodeTypeNetworkBoundary), svc("inside", "fn", NodeTypeCompute))
	ir.Edges = append(ir.Edges, drawnArrow("c1", EdgeTypeContainedIn, "inside", "vpc"), drawnArrow("p1", EdgeTypeRoutesTo, "vpc", "table"))
	var got []string
	r := review(ir, Workload{})
	for _, f := range r.Facts {
		got = append(got, f.Text)
	}
	want := []string{
		"No connection is drawn to or from entry.",
		"No connection is drawn to or from mystery.",
		"Only one service is connected to the queue or topic mail: orders.",
		"These services send to each other in a loop: api, table.",
	}
	if !slices.Equal(got, want) {
		t.Errorf("facts\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// Information only: the same design with and without its facts has the same results.
	with, without := r, r
	without.Facts = nil
	f, g := with.Findings(), without.Findings()
	if !reflect.DeepEqual(findingIDs(f), findingIDs(g)) {
		t.Errorf("a fact added a finding: %v and %v", findingIDs(f), findingIDs(g))
	}
	for i := range f {
		if statusOf(f[i]) != statusOf(g[i]) || f[i].Outcome.Reason != g[i].Outcome.Reason {
			t.Errorf("%s: a fact changed the result", f[i].ID)
		}
	}
	if !strings.Contains(evidenceText(findingByID(t, f, ConnectionSummaryFindingID)), want[0]) {
		t.Error("the facts are not shown")
	}
}

func TestConnectionReview_IsDeterministic(t *testing.T) {
	ir := drawnDesign(drawnArrow("e1", EdgeTypeReadsWrites, "api", "table"), drawnArrow("e2", EdgeTypeReadsWrites, "orders", "table"), drawnArrow("e3", EdgeTypeRoutesTo, "entry", "api"), drawnArrow("e4", EdgeTypeReadsWrites, "table", "api"))
	one, _ := json.Marshal(review(ir, Workload{}).Findings())
	slices.Reverse(ir.Nodes)
	slices.Reverse(ir.Edges)
	for range 20 {
		if two, _ := json.Marshal(review(ir, Workload{}).Findings()); string(two) != string(one) {
			t.Fatalf("the order of the design changes the findings:\n%s\n%s", one, two)
		}
	}
}

// scorecardOf assesses one version the way the server does.
func scorecardOf(version int, ir *IR, stated ...StatedConnection) Scorecard {
	r := review(ir, Workload{}, stated...)
	sc := BuildScorecard(r.Findings(), version)
	sc.Connections = r.Statuses()
	return sc
}

func deltaFor(t *testing.T, older, newer Scorecard, id string) DeltaEntry {
	t.Helper()
	for _, e := range ComputeScorecardDelta(older, newer, NewProvenance(KindDerived, "test")) {
		if e.FindingID == id {
			if err := e.Validate(); err != nil {
				t.Fatal(err)
			}
			if e.Kind == DeltaNotAssessable && e.Reason == "" {
				t.Errorf("%s: no reason", id)
			}
			return e
		}
	}
	return DeltaEntry{}
}

func TestScorecardDelta_Connections(t *testing.T) {
	good := drawnArrow("ok", EdgeTypeReadsWrites, "api", "table")
	bad := drawnArrow("e2", EdgeTypeReadsWrites, "orders", "table")
	dependsOn := drawnArrow("e2", EdgeTypeDependsOn, "orders", "table")
	unchecked := drawnArrow("e2", EdgeTypeReadsWrites, "mystery", "table")
	renamed := drawnArrow("e9", EdgeTypeReadsWrites, "orders", "table")
	mended := drawnDesign(good, bad) // the same arrow, whose database can now call out
	mended.Nodes[0].Service.ID = "fn"
	refused := drawnDesign(good, drawnArrow("e2", EdgeTypeRoutesTo, "entry", "api"))
	d := func(edges ...Edge) *IR { return drawnDesign(append([]Edge{good}, edges...)...) }

	for name, c := range map[string]struct {
		before, after *IR
		kind          DeltaKind
		old, new      string
		summary       DeltaKind
	}{
		"fixed":               {d(bad), mended, DeltaResolvedRisk, "no_documented_path", "satisfied", DeltaImprovement},
		"removed":             {d(bad), d(), DeltaResolvedRisk, "no_documented_path", "", DeltaImprovement},
		"new":                 {d(), d(bad), DeltaNewRisk, "", "no_documented_path", DeltaRegression},
		"broken":              {mended, d(bad), DeltaRegression, "satisfied", "no_documented_path", DeltaRegression},
		"worse":               {d(bad), refused, DeltaRegression, "no_documented_path", "unsatisfied", DeltaRegression},
		"better, still bad":   {refused, d(bad), DeltaImprovement, "unsatisfied", "no_documented_path", DeltaImprovement},
		"unchanged":           {d(bad), d(bad), DeltaUnchanged, "no_documented_path", "no_documented_path", DeltaUnchanged},
		"hidden by its type":  {d(bad), d(dependsOn), DeltaNotAssessable, "no_documented_path", "not_checked_as_traffic", DeltaNotAssessable},
		"no longer checkable": {d(bad), d(unchecked), DeltaNotAssessable, "no_documented_path", "not_assessable", DeltaNotAssessable},
		"drawn again":         {d(bad), d(renamed), DeltaUnchanged, "no_documented_path", "no_documented_path", DeltaUnchanged},
		"was not checkable":   {d(unchecked), d(bad), DeltaNewRisk, "not_assessable", "no_documented_path", DeltaNewRisk},
		"was hidden":          {d(dependsOn), d(bad), DeltaNewRisk, "not_checked_as_traffic", "no_documented_path", DeltaNewRisk},
	} {
		t.Run(name, func(t *testing.T) {
			older, newer := scorecardOf(1, c.before), scorecardOf(2, c.after)
			got := deltaFor(t, older, newer, "finding.connection.e2")
			if got.Kind != c.kind || got.OldStatus != c.old || got.NewStatus != c.new {
				t.Errorf("%s (%s -> %s): %s\nwant %s (%s -> %s)", got.Kind, got.OldStatus, got.NewStatus, got.Reason, c.kind, c.old, c.new)
			}
			if got := deltaFor(t, older, newer, ConnectionSummaryFindingID); got.Kind != c.summary {
				t.Errorf("summary %s (%s -> %s): %s, want %s", got.Kind, got.OldStatus, got.NewStatus, got.Reason, c.summary)
			}
		})
	}
}

// Fixing every known problem counts, also when something else was never checkable.
func TestScorecardDelta_FixedWhileSomethingElseIsUnchecked(t *testing.T) {
	other := drawnArrow("e7", EdgeTypeReadsWrites, "mystery", "table")
	older := scorecardOf(1, drawnDesign(drawnArrow("e2", EdgeTypeReadsWrites, "orders", "table"), other))
	newer := scorecardOf(2, drawnDesign(drawnArrow("e3", EdgeTypeReadsWrites, "api", "table"), other))
	if got := deltaFor(t, older, newer, ConnectionSummaryFindingID); got.Kind != DeltaImprovement || got.NewStatus != "not_assessable" || got.Reason == "" {
		t.Errorf("%+v", got)
	}
}

// One end becomes a part of the network, or an identity. The arrow is still drawn, so its problem is not fixed: nobody can
// tell any more.
func TestScorecardDelta_AnEndThatIsNoServiceAnyMore(t *testing.T) {
	arrow := drawnArrow("a", EdgeTypeReadsWrites, "orders", "table")
	before := scorecardOf(1, drawnDesign(arrow))
	for _, end := range []Node{svc("orders", "", NodeTypeIdentity), svc("orders", "net", NodeTypeNetworkBoundary)} {
		ir := drawnDesign(arrow)
		ir.Nodes[0] = end
		after := scorecardOf(2, ir)
		got := deltaFor(t, before, after, "finding.connection.a")
		if got.Kind != DeltaNotAssessable || strings.Contains(got.Reason, "no longer in the design") || got.NewStatus == "" {
			t.Errorf("%s: %+v", end.Type, got)
		}
		if got := deltaFor(t, before, after, ConnectionSummaryFindingID); got.Kind == DeltaImprovement || got.Kind == DeltaResolvedRisk {
			t.Errorf("%s, all connections: %+v", end.Type, got)
		}
	}
}

// "All documented" is about the services. An arrow it leaves out is named beside it.
func TestConnectionSummary_NamesTheArrowsOfTheNetwork(t *testing.T) {
	ir := withNetwork(drawnDesign(drawnArrow("ok", EdgeTypeReadsWrites, "api", "table"), drawnArrow("e1", EdgeTypeRoutesTo, "api", "nat")))
	f := findingByID(t, review(ir, Workload{}).Findings(), ConnectionSummaryFindingID)
	if text := evidenceText(f); !strings.Contains(text, "1 arrow is to or from a part of the network, or an identity, and not in this answer: api to nat.") {
		t.Errorf("%s\n%s", statusOf(f), text)
	}
}

// A version saved before connections were checked knows nothing about them, so nothing in the next one is "new".
func TestScorecardDelta_AfterAVersionThatNeverChecked(t *testing.T) {
	newer := scorecardOf(2, drawnDesign(drawnArrow("e2", EdgeTypeReadsWrites, "orders", "table")))
	older := Scorecard{VersionNumber: 1}
	for _, id := range []string{"finding.connection.e2", ConnectionSummaryFindingID} {
		if got := deltaFor(t, older, newer, id); got.Kind != DeltaNotAssessable || got.Reason != connectionsNotCheckedBefore {
			t.Errorf("%s: %+v", id, got)
		}
	}
	// A saved version that checked and found no connection is not one that never looked.
	stored, _ := json.Marshal(scorecardOf(1, drawnDesign()))
	var back Scorecard
	if err := json.Unmarshal(stored, &back); err != nil {
		t.Fatal(err)
	}
	if got := deltaFor(t, back, newer, "finding.connection.e2"); got.Kind != DeltaNewRisk {
		t.Errorf("%+v", got)
	}
}

var now2026 = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

func waive(finding string) Waiver {
	return Waiver{FindingID: finding, AcceptedBy: " Ada ", Reason: " We tested it. ", AcceptedAt: "2026-05-01T00:00:00Z"}
}

func TestAcceptConnectionRisk_OnlyAWarning(t *testing.T) {
	sc := scorecardOf(3, drawnDesign(drawnArrow("ok", EdgeTypeReadsWrites, "api", "table"), drawnArrow("amber", EdgeTypeReadsWrites, "orders", "table"),
		drawnArrow("red", EdgeTypeRoutesTo, "entry", "api"), drawnArrow("unknown", EdgeTypeReadsWrites, "mystery", "table"), drawnArrow("dep", EdgeTypeDependsOn, "orders", "api")))
	sc.Entries = append(sc.Entries, ScorecardEntry{FindingID: "finding.other", Status: "unsatisfied"})
	for id, want := range map[string]string{
		"finding.connection.ok": "nothing to accept", "finding.connection.red": "does not support", "finding.connection.unknown": "could not be checked",
		"finding.connection.dep": "not drawn as traffic", ConnectionSummaryFindingID: "each connection", "finding.other": "not about a connection", "finding.none": "has no finding",
	} {
		if r, problem := AcceptConnectionRisk(sc, waive(id)); !strings.Contains(problem, want) || r.FindingID != "" {
			t.Errorf("%s: %q, want %q", id, problem, want)
		}
	}
	for _, change := range []func(*Waiver){func(w *Waiver) { w.AcceptedBy = " \t" }, func(w *Waiver) { w.Reason = "" }} {
		w := waive("finding.connection.amber")
		change(&w)
		if _, problem := AcceptConnectionRisk(sc, w); problem == "" {
			t.Errorf("accepted %+v", w)
		}
	}
	r, problem := AcceptConnectionRisk(sc, waive("finding.connection.amber"))
	if problem != "" || r.AcceptedBy != "Ada" || r.Reason != "We tested it." || r.AgainstVersion != 3 || r.From != "orders" || r.To != "table" || r.Basis.FromService != "db" {
		t.Fatalf("%+v %q", r, problem)
	}
	got := ApplyAcceptedRisks(sc, []AcceptedRisk{r}, now2026)
	if s := got.StatusMap(); s["finding.connection.amber"] != "accepted" || s["finding.connection.red"] != "unsatisfied" || s[ConnectionSummaryFindingID] != "unsatisfied" {
		t.Errorf("%v", s)
	}
}

func TestAcceptedRisk_LapsesWhenTheConnectionChanges(t *testing.T) {
	amber := drawnArrow("e2", EdgeTypeReadsWrites, "orders", "table")
	risk, problem := AcceptConnectionRisk(scorecardOf(1, drawnDesign(amber)), waive("finding.connection.e2"))
	if problem != "" {
		t.Fatal(problem)
	}
	change := func(f func(*IR)) *IR {
		ir := drawnDesign(amber)
		f(ir)
		return ir
	}
	for name, c := range map[string]struct {
		ir    *IR
		state RiskState
		why   string
	}{
		"nothing changed":         {drawnDesign(amber), RiskInEffect, ""},
		"another part changed":    {change(func(ir *IR) { ir.Edges = append(ir.Edges, drawnArrow("e5", EdgeTypeReadsWrites, "api", "table")) }), RiskInEffect, ""},
		"a setting changed":       {change(func(ir *IR) { ir.Nodes[0].Service.Settings[0].Value = "gamma" }), RiskLapsed, "a setting"},
		"a setting was taken out": {change(func(ir *IR) { ir.Nodes[0].Service.Settings = nil }), RiskLapsed, "a setting"},
		"a service changed":       {change(func(ir *IR) { ir.Nodes[1].Service.ID = "lb" }), RiskLapsed, "one of its services"},
		"the purpose changed":     {change(func(ir *IR) { ir.Edges[0].Purpose = PurposeEvent }), RiskLapsed, "what it is for"},
		"drawn to something else": {change(func(ir *IR) { ir.Edges[0].To = "entry" }), RiskLapsed, "other components"},
		"drawn to a like component": {change(func(ir *IR) {
			ir.Nodes = append(ir.Nodes, svc("table2", "store", NodeTypeManagedDatabase))
			ir.Edges[0].To = "table2"
		}), RiskLapsed, "other components"},
		"removed": {drawnDesign(), RiskLapsed, "no longer in the design"},
	} {
		sc := scorecardOf(2, c.ir)
		state, why := risk.StateFor(sc.Connections, 2, now2026)
		if state != c.state || !strings.Contains(why, c.why) {
			t.Errorf("%s: %s %q, want %s %q", name, state, why, c.state, c.why)
		}
		if marked := ApplyAcceptedRisks(sc, []AcceptedRisk{risk}, now2026).StatusMap()["finding.connection.e2"] == "accepted"; marked != (c.state == RiskInEffect) {
			t.Errorf("%s: marked accepted is %v", name, marked)
		}
	}
	// Reading the same pages again on another day is the same answer.
	again := scorecardOf(2, drawnDesign(amber))
	cat := inventedCatalogue()
	for id, s := range cat.services {
		if s.Record != nil {
			rec := *s.Record
			redate := func(p *ServiceSurvey) *ServiceSurvey {
				if p == nil {
					return nil
				}
				c := *p
				c.Checked, c.Evidence = "2026-05-30", []ConnectionEvidence{{URL: "u", Quote: "q", Checked: "2026-05-30"}}
				return &c
			}
			rec.Outbound, rec.Inbound = redate(rec.Outbound), redate(rec.Inbound)
			s.Record = &rec
			cat.services[id] = s
		}
	}
	redated := ReviewConnections(drawnDesign(amber), cat, Workload{}, nil).Statuses()
	if redated[0].Reason == again.Connections[0].Reason {
		t.Fatal("the test did not change the date")
	}
	if state, why := risk.StateFor(redated, 2, now2026); state != RiskInEffect {
		t.Errorf("reading the pages again ended the acceptance: %s", why)
	}

	// A drawing that is not assessed yet asks about one arrow, with the question and the answer it has.
	asDrawn := func(ir *IR) *AcceptedRisk {
		q := ConnectionQuestionOf(ir.Edges[0], ir.Nodes[0], ir.Nodes[1])
		c := ReviewedConnection{ID: "e2", EdgeID: "e2", From: ir.Edges[0].From, To: ir.Edges[0].To, Question: q, Check: CheckConnection(inventedCatalogue(), q)}
		return AcceptedRiskFor(c.Status(), []AcceptedRisk{risk}, math.MaxInt, now2026)
	}
	if ir := drawnDesign(amber); ir.Nodes[0].ID != "orders" || ir.Nodes[1].ID != "table" {
		t.Fatalf("test premise: %+v", ir.Nodes[:2])
	}
	if got := asDrawn(drawnDesign(amber)); got == nil || got.AcceptedBy != "Ada" {
		t.Errorf("drawn as it was accepted: %+v", got)
	}
	if got := asDrawn(change(func(ir *IR) { ir.Nodes[0].Service.Settings[0].Value = "gamma" })); got != nil {
		t.Errorf("drawn with another setting: %+v", got)
	}

	past := "2026-05-31T00:00:00Z"
	risk.ExpiresAt = &past
	if state, _ := risk.StateFor(again.Connections, 2, now2026); state != RiskExpired {
		t.Errorf("after its date the acceptance is %s", state)
	}
}

// Accepting a warning is not an improvement, and taking it back is not a regression.
func TestScorecardDelta_IgnoresAcceptance(t *testing.T) {
	raw := scorecardOf(1, drawnDesign(drawnArrow("e2", EdgeTypeReadsWrites, "orders", "table")))
	risk, _ := AcceptConnectionRisk(raw, waive("finding.connection.e2"))
	accepted := ApplyAcceptedRisks(raw, []AcceptedRisk{risk}, now2026)
	if accepted.StatusMap()["finding.connection.e2"] != "accepted" {
		t.Fatal("not accepted")
	}
	for _, pair := range [][2]Scorecard{{raw, accepted}, {accepted, raw}} {
		if got := deltaFor(t, pair[0], pair[1], "finding.connection.e2"); got.Kind != DeltaUnchanged || got.OldStatus != "no_documented_path" || got.NewStatus != "no_documented_path" {
			t.Errorf("%+v", got)
		}
	}
}

func TestReport_ShowsConnectionProblemsAndAcceptance(t *testing.T) {
	ir := drawnDesign(drawnArrow("ok", EdgeTypeReadsWrites, "api", "table"), drawnArrow("e2", EdgeTypeReadsWrites, "orders", "table"), drawnArrow("e3", EdgeTypeReadsWrites, "mystery", "table"))
	findings := review(ir, Workload{}).Findings()
	sc := scorecardOf(1, ir)
	risk, problem := AcceptConnectionRisk(sc, waive("finding.connection.e2"))
	if problem != "" {
		t.Fatal(problem)
	}
	render := func(sc Scorecard) (Report, string) {
		r := BuildReport("s", 1, "<svg/>", ir, inventedCatalogue(), Workload{Name: "w", Regions: []string{"r"}}, findings, sc, nil, PriceTable{}, nil)
		if err := r.Validate(); err != nil {
			t.Fatal(err)
		}
		html, err := RenderReportHTML(r)
		if err != nil {
			t.Fatal(err)
		}
		return r, html
	}
	raw, html := render(sc)
	if len(raw.FailureModes.AcceptedRisks) != 0 || strings.Contains(html, "Accepted by") {
		t.Error("nothing was accepted")
	}
	for _, want := range []string{"No documented way: orders to table", "https://docs.example.test/", "mystery to table could not be checked.", "Put a function or application between them.", "no documented way (warning)"} {
		if !strings.Contains(html, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
	r, html := render(ApplyAcceptedRisks(sc, []AcceptedRisk{risk}, now2026))
	if a := r.FailureModes.AcceptedRisks; len(a) != 1 || a[0].FindingID != "finding.connection.e2" || a[0].AcceptedBy != "Ada" || a[0].Status != StatusNoDocumentedPath {
		t.Fatalf("%+v", a)
	}
	if !strings.Contains(html, "Accepted by Ada on 2026-05-01: We tested it. It is still a warning.") {
		t.Error("the page does not say who accepted the warning, why and when")
	}
	if counts := r.ExecutiveSummary.ScorecardStatusCounts; counts["accepted"] != 1 || counts["satisfied"] != raw.ExecutiveSummary.ScorecardStatusCounts["satisfied"] {
		t.Errorf("counts %v: an accepted warning is not a pass", counts)
	}
	if !reflect.DeepEqual(r.FailureModes.Findings, raw.FailureModes.Findings) {
		t.Error("accepting changed the findings")
	}
}
