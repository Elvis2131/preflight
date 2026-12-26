package core

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Ways a connection could drop out of the answer without being checked, found in review.

func withNetwork(ir *IR) *IR {
	ir.Nodes = append(ir.Nodes, svc("nat", "net", NodeTypeNetworkBoundary), svc("firewall", "net", NodeTypeNetworkBoundary), svc("mail", "mailer", NodeTypeQueueStream))
	return ir
}

// connectionStatuses leaves out the arrows of the network itself: the scorecard keeps them for the next version only.
func connectionStatuses(r ConnectionReview) []string {
	var out []string
	r.PartOfNetwork = nil
	for _, c := range r.Statuses() {
		if c.Provenance.Kind == "" {
			out = append(out, "no provenance on "+c.FindingID)
		}
		out = append(out, strings.TrimPrefix(c.FindingID, ConnectionFindingPrefix)+" "+c.Status)
	}
	return out
}

// Drawing a bad link by way of a part of the network does not make it go away. The arrows do not say which sender
// talks to which receiver, so it cannot be judged either.
func TestConnectionReview_TrafficThroughThePartsOfTheNetwork(t *testing.T) {
	good := drawnArrow("ok", EdgeTypeReadsWrites, "api", "table")
	r := review(withNetwork(drawnDesign(good, drawnArrow("e1", EdgeTypeRoutesTo, "orders", "nat"), drawnArrow("e2", EdgeTypeRoutesTo, "nat", "firewall"),
		drawnArrow("e3", EdgeTypeRoutesTo, "firewall", "nat"), drawnArrow("e4", EdgeTypeRoutesTo, "firewall", "table"))), Workload{})
	if got, want := connectionStatuses(r), []string{"e1 not_assessable", "ok satisfied"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	f := findingByID(t, r.Findings(), ConnectionSummaryFindingID)
	if text := evidenceText(f); statusOf(f) != "not_assessable" || !strings.Contains(text, "orders to nat could not be checked. Traffic goes on from there to table, and") {
		t.Errorf("summary %s\n%s", statusOf(f), text)
	}

	// The bad link was there, and is now drawn round a corner: the problem was not fixed.
	older := scorecardOf(1, withNetwork(drawnDesign(good, drawnArrow("e9", EdgeTypeReadsWrites, "orders", "table"))))
	newer := scorecardOf(2, withNetwork(drawnDesign(good, drawnArrow("e1", EdgeTypeRoutesTo, "orders", "nat"), drawnArrow("e2", EdgeTypeRoutesTo, "nat", "table"))))
	if got := deltaFor(t, older, newer, "finding.connection.e9"); got.Kind != DeltaNotAssessable {
		t.Errorf("%+v", got)
	}
	if got := deltaFor(t, newer, older, "finding.connection.e9"); got.Kind != DeltaNewRisk || got.OldStatus != "not_assessable" {
		t.Errorf("the other way round: %+v", got)
	}

	// An arrow that goes no further, one that only comes out of the network, and a pair drawn directly add nothing.
	for name, edges := range map[string][]Edge{
		"ends there":           {good, drawnArrow("e1", EdgeTypeRoutesTo, "orders", "nat")},
		"starts there":         {good, drawnArrow("e2", EdgeTypeRoutesTo, "nat", "table")},
		"also drawn directly":  {good, drawnArrow("e1", EdgeTypeRoutesTo, "api", "nat"), drawnArrow("e2", EdgeTypeRoutesTo, "nat", "table")},
		"there and back again": {good, drawnArrow("e1", EdgeTypeRoutesTo, "api", "nat"), drawnArrow("e2", EdgeTypeRoutesTo, "nat", "api")},
	} {
		if got := connectionStatuses(review(withNetwork(drawnDesign(edges...)), Workload{})); !slices.Equal(got, []string{"ok satisfied"}) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// A journey settles one of the services behind a gateway and not the other. The arrow into the gateway keeps the answer a
// drawing and a trace give it, which know nothing about journeys.
func TestConnectionReview_AJourneySettlesPartOfWhatLiesBehind(t *testing.T) {
	ir := withNetwork(drawnDesign(drawnArrow("e1", EdgeTypeRoutesTo, "orders", "nat"), drawnArrow("e2", EdgeTypeRoutesTo, "nat", "table"), drawnArrow("e3", EdgeTypeRoutesTo, "nat", "mystery")))
	through := func(path ...string) DeclaredJourney { return DeclaredJourney{ID: strings.Join(path, " "), Path: path} }
	want := AnswerArrows(ir, inventedCatalogue())[0].Check
	if got := connectionOf(t, review(ir, Workload{Journeys: []DeclaredJourney{through("orders", "nat", "table")}}), "orders", "nat").Check; !reflect.DeepEqual(got, want) {
		t.Errorf("the findings say %q, the drawing %q", got.Reason, want.Reason)
	}
	all := review(ir, Workload{Journeys: []DeclaredJourney{through("orders", "nat", "table"), through("orders", "nat", "mystery")}})
	if got, want := connectionStatuses(all), []string{"orders->mystery not_assessable", "orders->table no_documented_path"}; !slices.Equal(got, want) {
		t.Errorf("with every pair named: got %q, want %q", got, want)
	}
}

// A journey does say who talks to whom, also when it names the parts of the network on the way.
func TestConnectionReview_JourneyThroughThePartsOfTheNetwork(t *testing.T) {
	for name, c := range map[string]struct {
		path []string
		want []string
	}{
		"one part":             {[]string{"orders", "nat", "table"}, []string{"orders->table no_documented_path"}},
		"two parts":            {[]string{"orders", "nat", "firewall", "table"}, []string{"orders->table no_documented_path"}},
		"beside a service":     {[]string{"orders", "nat|api", "table"}, []string{"api->table satisfied", "orders->api satisfied", "orders->table no_documented_path"}},
		"from the internet":    {[]string{JourneyInternetSentinel, "nat", "api", "table"}, []string{"api->table satisfied"}},
		"from the network":     {[]string{"nat", "table"}, nil},
		"back to itself":       {[]string{"api", "nat", "api"}, nil},
		"a component is gone":  {[]string{"api", "gone", "table"}, []string{"api->gone not_assessable", "gone->table not_assessable"}},
		"the gone one is last": {[]string{"api", "table", "gone"}, []string{"api->table satisfied", "table->gone not_assessable"}},
	} {
		ir := withNetwork(drawnDesign())
		r := review(ir, Workload{Journeys: []DeclaredJourney{{ID: "j", Path: c.path}}})
		got := connectionStatuses(r)
		slices.Sort(got)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
		f := findingByID(t, r.Findings(), ConnectionSummaryFindingID)
		if strings.Contains(name, "gone") && (statusOf(f) != "not_assessable" || !strings.Contains(evidenceText(f), `names "gone", which is not in this design`)) {
			t.Errorf("%s: %s\n%s", name, statusOf(f), evidenceText(f))
		}
	}
}

// Two arrows with the same ID are two connections: an answer about one, or a person accepting one, is not about both.
func TestConnectionReview_TwoArrowsWithOneID(t *testing.T) {
	first, second := drawnArrow("e1", EdgeTypeReadsWrites, "orders", "table"), drawnArrow("e1", EdgeTypeReplicatesTo, "orders", "table")
	sc := scorecardOf(1, drawnDesign(first, second, drawnArrow("e1#2", EdgeTypeReadsWrites, "api", "table")))
	ids := map[string]int{}
	for _, c := range sc.Connections {
		ids[c.FindingID]++
	}
	if len(ids) != 3 {
		t.Fatalf("IDs %v, want three", ids)
	}
	if other := scorecardOf(1, drawnDesign(second, drawnArrow("e1#2", EdgeTypeReadsWrites, "api", "table"), first)); !slices.EqualFunc(sc.Connections, other.Connections, func(a, b ConnectionStatus) bool { return a.FindingID == b.FindingID && a.Reason == b.Reason }) {
		t.Error("which one gets the ID depends on the order of the design")
	}
	risk, problem := AcceptConnectionRisk(sc, waive("finding.connection.e1"))
	if problem != "" {
		t.Fatal(problem)
	}
	accepted := 0
	for _, e := range ApplyAcceptedRisks(sc, []AcceptedRisk{risk}, now2026).Entries {
		if e.Status == StatusAccepted {
			accepted++
		}
	}
	if accepted != 1 {
		t.Errorf("one warning was accepted, and %d are marked", accepted)
	}
}

// Agents number their arrows by position. A new number is not a repair, and the arrow that got the old number says
// nothing about the connection that had it.
func TestScorecardDelta_ArrowsThatGotNewNumbers(t *testing.T) {
	bad := func(id string) Edge { return drawnArrow(id, EdgeTypeReadsWrites, "orders", "table") }
	good := func(id string) Edge { return drawnArrow(id, EdgeTypeReadsWrites, "api", "table") }
	older, newer := scorecardOf(1, drawnDesign(bad("e1"), good("e2"))), scorecardOf(2, drawnDesign(good("e1"), bad("e2")))
	for _, id := range []string{"finding.connection.e1", "finding.connection.e2"} {
		if got := deltaFor(t, older, newer, id); got.Kind != DeltaUnchanged || got.OldStatus != "no_documented_path" || got.NewStatus != "no_documented_path" || !strings.Contains(got.Reason, "same two components") {
			t.Errorf("%s: %+v", id, got)
		}
	}

	// The old number went to another arrow and the bad connection is gone: that is a repair, and it says what the
	// arrow with that ID is now.
	fixed := scorecardOf(2, drawnDesign(good("e1")))
	if got := deltaFor(t, older, fixed, "finding.connection.e1"); got.Kind != DeltaResolvedRisk || !strings.Contains(got.Reason, "api to table") {
		t.Errorf("%+v", got)
	}
	// A problem before and after under one ID, between other components: the reason says it is another connection.
	moved := scorecardOf(2, drawnDesign(drawnArrow("e1", EdgeTypeRoutesTo, "entry", "api")))
	if got := deltaFor(t, older, moved, "finding.connection.e1"); got.Kind != DeltaRegression || !strings.Contains(got.Reason, "orders to table") || !strings.Contains(got.Reason, "entry to api") {
		t.Errorf("%+v", got)
	}
}

// "Nothing to check" is only true when nothing is there.
func TestConnectionSummary_NeverSaysNothingWhenSomethingWasNotChecked(t *testing.T) {
	const nothing = "nothing to check"
	for name, c := range map[string]struct {
		edges  []Edge
		status string
		reason string
	}{
		"an arrow to something missing":     {[]Edge{drawnArrow("e1", EdgeTypeReadsWrites, "api", "gone")}, "not_assessable", "1 connection could not be checked"},
		"an arrow type nobody knows":        {[]Edge{drawnArrow("e1", "flies_to", "api", "table")}, "not_assessable", "1 connection could not be checked"},
		"replication with no documentation": {[]Edge{drawnArrow("e1", EdgeTypeReplicatesTo, "orders", "table")}, "no_documented_path", ""},
		"only a depends on":                 {[]Edge{drawnArrow("e1", EdgeTypeDependsOn, "orders", "table")}, "not_assessable", "1 arrow between services is not checked as traffic"},
	} {
		f := findingByID(t, review(drawnDesign(c.edges...), Workload{}).Findings(), ConnectionSummaryFindingID)
		text := f.Outcome.Reason + "\n" + evidenceText(f)
		if statusOf(f) != c.status || !strings.Contains(f.Outcome.Reason, c.reason) || strings.Contains(text, nothing) || strings.Contains(text, "more arrow") {
			t.Errorf("%s: %s\n%s", name, statusOf(f), text)
		}
	}
	f := findingByID(t, review(drawnDesign(), Workload{}).Findings(), ConnectionSummaryFindingID)
	if !strings.Contains(f.Outcome.Reason, nothing) {
		t.Errorf("an empty drawing: %s", f.Outcome.Reason)
	}
	f = findingByID(t, review(drawnDesign(drawnArrow("e1", EdgeTypeReadsWrites, "api", "gone")), Workload{}).Findings(), ConnectionSummaryFindingID)
	if want := []string{"api"}; !slices.Equal(f.Dimensions.AffectedComponents, want) {
		t.Errorf("affected %v, want %v: only what the design has", f.Dimensions.AffectedComponents, want)
	}
	if !strings.Contains(evidenceText(f), `"gone", which is not in this design`) {
		t.Errorf("it does not say what is missing:\n%s", evidenceText(f))
	}
}

// An arrow between a part of the network and something the design does not have. On a drawing it is on the page and says
// it could not be checked, so the findings say so too. In Terraform it is a reference its own checks cover.
func TestConnectionReview_ANetworkPartThatNamesNothing(t *testing.T) {
	design := func() *IR {
		ir := drawnDesign(drawnArrow("fine", EdgeTypeReadsWrites, "api", "table"), drawnArrow("out", EdgeTypeRoutesTo, "waf", "gone"), drawnArrow("in", EdgeTypeRoutesTo, "gone", "waf"))
		ir.Nodes = append(ir.Nodes, svc("waf", "", NodeTypeNetworkBoundary))
		return ir
	}
	r := review(design(), Workload{})
	if got, want := connectionStatuses(r), []string{"fine satisfied", "in not_assessable", "out not_assessable"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if f := findingByID(t, r.Findings(), ConnectionSummaryFindingID); statusOf(f) != "not_assessable" {
		t.Errorf("the summary is %s", statusOf(f))
	}
	if got, want := connectionStatuses(review(inTerraform(design()), Workload{})), []string{"fine satisfied"}; !slices.Equal(got, want) {
		t.Errorf("in Terraform: got %q, want %q", got, want)
	}
}

// "Only one service is connected" is a claim about every arrow, not only the ones that carry traffic.
func TestDesignFacts_AQueueWithASecondArrow(t *testing.T) {
	says := func(edges ...Edge) bool {
		for _, f := range review(withNetwork(drawnDesign(edges...)), Workload{}).Facts {
			if f.Kind == FactOneSidedQueue {
				return true
			}
		}
		return false
	}
	send := drawnArrow("e1", EdgeTypeRoutesTo, "api", "mail")
	if !says(send) || !says(send, drawnArrow("e2", EdgeTypeReadsWrites, "mail", "api")) {
		t.Error("a queue only one service touches is not mentioned")
	}
	if says(send, drawnArrow("e2", EdgeTypeDependsOn, "orders", "mail")) {
		t.Error("a second service has an arrow to it")
	}
}

// A name somebody can read is required, and nothing in it may change how the text around it reads.
func TestAcceptConnectionRisk_NameAndReasonCanBeRead(t *testing.T) {
	sc := scorecardOf(1, drawnDesign(drawnArrow("e2", EdgeTypeReadsWrites, "orders", "table")))
	try := func(by, why string) (AcceptedRisk, string) {
		w := waive("finding.connection.e2")
		w.AcceptedBy, w.Reason = by, why
		return AcceptConnectionRisk(sc, w)
	}
	for _, c := range [][2]string{{"\u200b", "ok"}, {"-", "ok"}, {"\u202e", "ok"}, {"42", "ok"}, {"Ada", "\u200b"}, {"Ada", "..."}} {
		if _, problem := try(c[0], c[1]); problem == "" {
			t.Errorf("accepted %q", c)
		}
	}
	for _, name := range []string{"Ada", "José", "王伟", "أمينة"} {
		if r, problem := try(name, "17"); problem != "" || r.AcceptedBy != name {
			t.Errorf("%s: %q %q", name, r.AcceptedBy, problem)
		}
	}
	r, problem := try("Ada\nLovelace", "We copy\r\nthe rows.\u202e")
	if problem != "" || r.AcceptedBy != "Ada Lovelace" || r.Reason != "We copy  the rows." {
		t.Errorf("%q %q %s", r.AcceptedBy, r.Reason, problem)
	}
}

// Every service of a hub sends through it and receives through it. That is one line for each arrow, not for each pair.
func TestConnectionReview_AHubDoesNotMultiply(t *testing.T) {
	ir := &IR{Nodes: []Node{svc("hub", "net", NodeTypeNetworkBoundary)}}
	const n = 400
	for i := range n {
		id := fmt.Sprintf("s%03d", i)
		ir.Nodes = append(ir.Nodes, svc(id, "fn", NodeTypeCompute))
		ir.Edges = append(ir.Edges, drawnArrow("in"+id, EdgeTypeRoutesTo, id, "hub"), drawnArrow("out"+id, EdgeTypeRoutesTo, "hub", id))
	}
	r := review(ir, Workload{})
	if len(r.Connections) != n {
		t.Fatalf("%d connections, want %d", len(r.Connections), n)
	}
	if got := r.Connections[0].Check.Reason; !strings.Contains(got, "s001, s002, s003, s004, s005 and 394 more") {
		t.Errorf("%s", got)
	}
}

// Two components with one ID: judging the arrow against either of them could hide what is wrong with the other.
func TestConnectionReview_TwoComponentsWithOneID(t *testing.T) {
	ir := drawnDesign(drawnArrow("e1", EdgeTypeReadsWrites, "orders", "table"), drawnArrow("e2", EdgeTypeReadsWrites, "api", "table"))
	for _, second := range []string{"fn", "db"} {
		ir.Nodes = append(ir.Nodes, svc("orders", second, NodeTypeCompute))
		r := review(ir, Workload{Journeys: []DeclaredJourney{{ID: "j", Path: []string{"orders", "api"}}}})
		if got, want := connectionStatuses(r), []string{"e1 not_assessable", "e2 satisfied", "orders->api not_assessable"}; !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
		if text := evidenceText(findingByID(t, r.Findings(), ConnectionSummaryFindingID)); !strings.Contains(text, `More than one component of this design has the ID "orders"`) {
			t.Errorf("%s", text)
		}
	}
}
