package core

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The findings, a drawing, a trace and a journey ask about the same arrow in different ways. These tests hold the places
// where they once gave different answers.

func dnsRecord(id string) Node {
	n := svc(id, "", NodeTypeDNS)
	n.RawAttributes = map[string]any{"network_role": NetworkRoleNameResolution}
	return n
}

func alongPath(ir *IR, cat ServiceCatalogue, path ...string) JourneyFlowResult {
	return ComputeJourneyFlow(ir, cat, DeclaredJourney{ID: "j", Path: path, Protocol: "tcp", Port: 443}, nil)
}

// connectionOf returns what the findings say about one pair.
func connectionOf(t *testing.T, r ConnectionReview, from, to string) ReviewedConnection {
	t.Helper()
	i := slices.IndexFunc(r.Connections, func(c ReviewedConnection) bool { return c.From == from && c.To == to })
	if i < 0 {
		t.Fatalf("the findings say nothing about %s to %s: %q", from, to, connectionStatuses(r))
	}
	return r.Connections[i]
}

func TestAnswerArrows_OneAnswerForEachArrowInOrder(t *testing.T) {
	ir := withNetwork(drawnDesign(drawnArrow("z", EdgeTypeReadsWrites, "orders", "table"), drawnArrow("y", EdgeTypeContainedIn, "api", "nat"),
		drawnArrow("x", EdgeTypeRoutesTo, "api", "gone"), drawnArrow("x", EdgeTypeRoutesTo, "gone", "api"), drawnArrow("w", "flies_to", "api", "table"),
		drawnArrow("v", EdgeTypeRoutesTo, "orders", "firewall"), drawnArrow("u", EdgeTypeRoutesTo, "firewall", "mail"), drawnArrow("t", EdgeTypeRoutesTo, "gone", "nat")))
	want := []struct {
		verdict ConnectionVerdict
		says    string
	}{
		{ConnectionNoDocumentedPath, "no documented way"}, {ConnectionNotTraffic, "sits inside another"},
		{ConnectionNotAssessable, `The arrow ends at "gone", which is not in this design.`}, {ConnectionNotAssessable, `The arrow starts at "gone", which is not in this design.`},
		{ConnectionNotAssessable, `"flies_to"`}, {ConnectionNotAssessable, "Traffic goes on from there to mail"}, {ConnectionNotTraffic, "part of the network"}, {ConnectionNotTraffic, "part of the network"},
	}
	got := AnswerArrows(ir, inventedCatalogue())
	if len(got) != len(ir.Edges) {
		t.Fatalf("%d answers for %d arrows", len(got), len(ir.Edges))
	}
	for i, a := range got {
		e := ir.Edges[i]
		if a.EdgeID != e.ID || a.From != e.From || a.To != e.To || a.Check.Verdict != want[i].verdict || !strings.Contains(a.Check.Reason, want[i].says) {
			t.Errorf("arrow %d (%s): %s %s to %s is %s (%s), want %s (%s)", i, e.ID, a.EdgeID, a.From, a.To, a.Check.Verdict, a.Check.Reason, want[i].verdict, want[i].says)
		}
	}
}

// A journey through a gateway is about the services on either side of it, in the findings and along the journey alike.
func TestJourney_ThroughAPartOfTheNetworkIsJudgedBetweenTheServices(t *testing.T) {
	ir := withNetwork(drawnDesign(drawnArrow("e1", EdgeTypeRoutesTo, "orders", "nat"), drawnArrow("e2", EdgeTypeRoutesTo, "nat", "table"), drawnArrow("e3", EdgeTypeRoutesTo, "api", "nat")))
	for _, from := range []string{"orders", "api"} {
		path := []string{from, "nat", "table"}
		said := connectionOf(t, review(ir, Workload{Journeys: []DeclaredJourney{{ID: "j", Path: path}}}), from, "table")
		h := alongPath(ir, inventedCatalogue(), path...).Hops[0]
		if h.Connection == nil || !reflect.DeepEqual(*h.Connection, said.Check) || h.ConnectionFrom != from || h.ConnectionTo != "table" {
			t.Errorf("%s: the hop says %+v about %s to %s, the findings %+v", from, h.Connection, h.ConnectionFrom, h.ConnectionTo, said.Check)
		}
		if refused := said.Check.Verdict == ConnectionNoDocumentedPath; refused != (from == "orders") || refused != (h.Network == NetworkNotReached) {
			t.Errorf("%s: %s, and the network is %s", from, said.Check.Verdict, h.Network)
		}
	}
	// The hop alone does not say which service the traffic is for, unless nothing is drawn beyond the gateway.
	if got := CheckHop(ir, inventedCatalogue(), Hop{From: "orders", To: "nat", Edge: EdgeTypeRoutesTo, Protocol: "tcp", Port: 443}); got.Connection.Verdict != ConnectionNotAssessable || !strings.Contains(got.Connection.Reason, "goes on from there to table") {
		t.Errorf("%+v", got.Connection)
	}
	if got := CheckHop(ir, inventedCatalogue(), Hop{From: "orders", To: "firewall", Protocol: "tcp", Port: 443}); got.Connection.Verdict != ConnectionNotTraffic {
		t.Errorf("%+v", got.Connection)
	}
}

// What the provider delivers on its own network does not pass a gateway the design draws.
func TestJourney_AProviderDeliveryDoesNotPassAPartOfTheNetwork(t *testing.T) {
	ir := &IR{Nodes: []Node{svc("a", "out", NodeTypeCompute), svc("gate", "net", NodeTypeNetworkBoundary), svc("b", "in", NodeTypeCompute)},
		Edges: []Edge{drawnArrow("e", EdgeTypeRoutesTo, "a", "gate"), drawnArrow("f", EdgeTypeRoutesTo, "gate", "b"), drawnArrow("g", EdgeTypeRoutesTo, "a", "b")}}
	cat := openerCatalogue()
	out, _ := cat.Service("out")
	in, _ := cat.Service("in")
	cat = NewServiceCatalogue([]CatalogueService{out, in, {ID: "net", Name: "Gateway", Provider: "cloud", Role: RoleNetworkPart}})
	ir.Edges[2].Purpose = PurposeLogOrExport
	h := alongPath(ir, cat, "a", "gate", "b").Hops[0]
	if h.Connection == nil || h.Connection.Verdict != ConnectionPossible || h.Allowed || !h.NotAssessable || h.Network != NetworkCouldNotCheck || !strings.Contains(h.NetworkReason, "does not pass the parts of the network") {
		t.Errorf("%+v", h)
	}
}

// A name is looked up on the way: nothing is sent to it, so the service before it is judged with the one after it.
func TestConnectionReview_ADNSRecordOnTheWayIsOnlyLookedUp(t *testing.T) {
	ir := drawnDesign(drawnArrow("e", EdgeTypeRoutesTo, "name", "table"))
	ir.Nodes = append(ir.Nodes, dnsRecord("name"))
	path := []string{"orders", "name", "table"}
	r := review(ir, Workload{Journeys: []DeclaredJourney{{ID: "j", Path: path}}})
	if got, want := connectionStatuses(r), []string{"e not_assessable", "orders->table no_documented_path"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	flow := alongPath(ir, inventedCatalogue(), path...)
	if len(flow.Hops) != 1 || flow.Hops[0].From != "orders" || flow.Hops[0].To != "table" || flow.Hops[0].Connection == nil {
		t.Fatalf("%+v", flow.Hops)
	}
	if got := *flow.Hops[0].Connection; !reflect.DeepEqual(got, connectionOf(t, r, "orders", "table").Check) {
		t.Errorf("the hop says %+v", got)
	}
	// A journey that ends at a name says no more than the findings do about it. Nobody has to draw the lookup.
	ends := alongPath(ir, inventedCatalogue(), "orders", "name")
	said := connectionOf(t, review(ir, Workload{Journeys: []DeclaredJourney{{ID: "j", Path: []string{"orders", "name"}}}}), "orders", "name").Check
	if len(ends.Hops) != 1 || ends.Hops[0].Connection == nil || !reflect.DeepEqual(*ends.Hops[0].Connection, said) || ends.Flows || !ends.NotAssessable {
		t.Errorf("%+v, the findings say %+v", ends, said)
	}
}

// A sign-in arrow beside one that carries traffic to a part of the network: the one that carries it speaks for both, in its
// own words, and not about what lies beyond.
func TestTrace_ASignInArrowBesideOneIntoTheNetwork(t *testing.T) {
	out := drawnArrow("b", EdgeTypeRoutesTo, "orders", "filter")
	out.Purpose = PurposeEvent
	ir := drawnDesign(drawnArrow("a", EdgeTypeAuthenticatesVia, "orders", "filter"), out, drawnArrow("c", EdgeTypeRoutesTo, "filter", "api"))
	ir.Nodes = append(ir.Nodes, svc("filter", "nobody", NodeTypeNetworkBoundary))
	answers := AnswerArrows(ir, inventedCatalogue())
	if answers[0].Check.Verdict != ConnectionNotTraffic || answers[1].Check.Verdict != ConnectionNotAssessable {
		t.Fatalf("%+v", answers)
	}
	if got := BuildTrace(ir, inventedCatalogue(), "orders", "filter", "", "tcp", 443); got.Connection == nil || !reflect.DeepEqual(*got.Connection, answers[1].Check) {
		t.Errorf("the trace says %+v, the findings %+v", got.Connection, answers[1].Check)
	}
}

// Several arrows can join the same two. When each leaves the hop undecided, the one that is documented speaks for it.
func TestTrace_TheBestKnownOfSeveralArrowsSpeaks(t *testing.T) {
	for _, beside := range []EdgeType{EdgeTypeAuthenticatesVia, "a_type_nobody_knows", EdgeTypeReplicatesTo} {
		ir := drawnDesign(drawnArrow("a", beside, "api", "table"), drawnArrow("b", EdgeTypeRoutesTo, "api", "table"))
		answers := AnswerArrows(ir, inventedCatalogue())
		if answers[1].Check.Verdict != ConnectionPossible || answers[0].Check.Verdict == ConnectionPossible {
			t.Fatalf("%s: %+v", beside, answers)
		}
		got := BuildTrace(ir, inventedCatalogue(), "api", "table", "", "tcp", 443)
		if got.Connection == nil || !reflect.DeepEqual(*got.Connection, answers[1].Check) {
			t.Errorf("beside a %s arrow the trace says %+v", beside, got.Connection)
		}
	}
}

func TestCheckHop_TwoComponentsWithOneID(t *testing.T) {
	ir := drawnDesign(drawnArrow("e1", EdgeTypeReadsWrites, "orders", "table"), drawnArrow("e2", EdgeTypeReadsWrites, "table", "orders"))
	ir.Nodes = append(ir.Nodes, svc("orders", "fn", NodeTypeCompute))
	answers := AnswerArrows(ir, inventedCatalogue())
	for i, e := range ir.Edges {
		got := CheckHop(ir, inventedCatalogue(), Hop{From: e.From, To: e.To, Edge: e.Type, Protocol: "tcp", Port: 443})
		if got.Allowed || got.Network != NetworkCouldNotCheck || got.Connection == nil || !strings.Contains(got.Connection.Reason, `More than one component of this design has the ID "orders"`) || !reflect.DeepEqual(*got.Connection, answers[i].Check) {
			t.Errorf("%s: %+v, the drawing says %+v", e.ID, got.Connection, answers[i].Check)
		}
	}
}

// An arrow of a type nobody knows is asked about like any other, and not passed over as if nothing were drawn.
func TestTrace_AnArrowOfAnUnknownType(t *testing.T) {
	ir := drawnDesign(drawnArrow("e", "flies_to", "api", "table"))
	got := BuildTrace(ir, inventedCatalogue(), "api", "table", "", "tcp", 443)
	if got.Allowed || got.Connection == nil || !reflect.DeepEqual(*got.Connection, AnswerArrows(ir, inventedCatalogue())[0].Check) {
		t.Errorf("%+v", got.Connection)
	}
}
