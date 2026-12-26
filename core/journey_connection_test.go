package core

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// A journey's hops are judged as connections between the services at both ends, on a drawing and on Terraform alike.

func arrow(ir *IR, t EdgeType, purpose ConnectionPurpose) *IR {
	ir.Edges = append(ir.Edges, Edge{ID: string(t) + ":a:b:" + string(purpose), Type: t, From: "a", To: "b", Purpose: purpose, Resolution: ResolutionKnown, Provenance: NewProvenance(KindStated, DrawnDesignSource)})
	return ir
}

// asDrawing marks every part as taken from a drawing, where a missing arrow means "not connected".
func asDrawing(ir *IR) *IR {
	for i := range ir.Nodes {
		ir.Nodes[i].Provenance.Source = DrawnDesignSource
	}
	return ir
}

func abJourney() DeclaredJourney {
	return DeclaredJourney{ID: "j", Name: "J", Path: []string{"a", "b"}, Protocol: "tcp", Port: 5001}
}

func TestJourney_AHopThatMakesNoSenseStopsTheTraffic(t *testing.T) {
	refused := hopDesign{aService: "lb", aSettings: map[string]string{"kind": "raw"}, bService: "fn", intoB: allIn}
	warned := hopDesign{aService: "db", aSettings: map[string]string{"engine": "alpha"}, bService: "store", intoB: allIn}
	for name, c := range map[string]struct {
		ir      *IR
		verdict ConnectionVerdict
	}{
		"Terraform, no arrow, refused": {refused.ir(), ConnectionNotSupported},
		"Terraform, no arrow, warned":  {warned.ir(), ConnectionNoDocumentedPath},
		"drawn, refused":               {arrow(asDrawing(refused.ir()), EdgeTypeRoutesTo, ""), ConnectionNotSupported},
		"drawn, warned":                {arrow(asDrawing(warned.ir()), EdgeTypeReadsWrites, ""), ConnectionNoDocumentedPath},
	} {
		got := ComputeJourneyFlow(c.ir, inventedCatalogue(), abJourney(), nil)
		if got.Flows || got.NotAssessable || got.BlockedAt != "b" || len(got.Hops) != 1 {
			t.Fatalf("%s: %+v, want one hop stopped at b", name, got)
		}
		h := got.Hops[0]
		if h.Connection == nil || h.Connection.Verdict != c.verdict || h.Step != stepConnection || h.Network != NetworkNotReached {
			t.Errorf("%s: %+v, want %s and the network not reached", name, h, c.verdict)
		}
	}
}

// The arrow's purpose is part of the question, and any of several arrows may carry the request.
func TestJourney_UsesTheArrowsPurpose(t *testing.T) {
	open := func() *IR { return asDrawing(hopDesign{aService: "out", bService: "in", intoB: allIn}.ir()) }
	event := ComputeJourneyFlow(arrow(open(), EdgeTypeRoutesTo, PurposeEvent), openerCatalogue(), abJourney(), nil)
	if event.Flows || event.Hops[0].Network != NetworkBlocked || event.Hops[0].Connection.Opener != OpenerTarget {
		t.Errorf("events are polled, and nothing may enter a: %+v", event.Hops[0])
	}
	both := ComputeJourneyFlow(arrow(arrow(open(), EdgeTypeRoutesTo, PurposeEvent), EdgeTypeRoutesTo, PurposeRequest), openerCatalogue(), abJourney(), nil)
	if !both.Flows || both.Hops[0].Connection.Opener != OpenerSource {
		t.Errorf("the request arrow carries the journey: %+v", both.Hops[0])
	}
}

func TestJourney_ANetworkAnswerIsGivenEvenWhenTheConnectionIsUnknown(t *testing.T) {
	for _, c := range []struct {
		into    []string
		network NetworkAnswer
	}{{allIn, NetworkOpen}, {nil, NetworkBlocked}} {
		got := ComputeJourneyFlow(hopDesign{aService: "bare", bService: "site", intoB: c.into}.ir(), inventedCatalogue(), abJourney(), nil)
		if h := got.Hops[0]; got.Flows || !got.NotAssessable || !h.NotAssessable || h.Network != c.network {
			t.Errorf("want could not be checked with network %s, got %+v", c.network, h)
		}
	}
}

// A hop the fault removed, and one nobody drew, were never asked about the network. Whether the two services connect at
// all is still said, in the same words as in the findings.
func TestJourney_HopsThatWereNotReached(t *testing.T) {
	ir := hopDesign{aService: "fn", bService: "site", intoB: allIn}.ir()
	lost := ComputeJourneyFlow(ir, inventedCatalogue(), abJourney(), map[string]bool{"b": true})
	if h := lost.Hops[0]; h.Network != NetworkNotReached || h.NetworkReason == "" || h.Connection == nil || h.Connection.Verdict != ConnectionPossible || h.Step != "" {
		t.Errorf("lost hop = %+v", h)
	}
	undrawn := ComputeJourneyFlow(asDrawing(ir), inventedCatalogue(), abJourney(), nil)
	if h := undrawn.Hops[0]; h.Allowed || h.Network != NetworkNotReached || h.Connection == nil || h.Connection.Verdict != ConnectionPossible || h.Step != "connection_check" {
		t.Errorf("undrawn hop = %+v", h)
	}
}

// The permission a journey names is part of the network's answer, even when something before it is unknown.
func TestJourney_PermissionIsPartOfTheNetworkAnswer(t *testing.T) {
	j := abJourney()
	j.IAMCheck = &JourneyIAMCheck{PrincipalID: "nobody", Action: "s3:GetObject"}
	got := ComputeJourneyFlow(hopDesign{aService: "bare", bService: "site", intoB: allIn}.ir(), inventedCatalogue(), j, nil)
	if h := got.Hops[0]; h.Step != stepConnection || h.Network == NetworkOpen {
		t.Errorf("the network must not read open while the permission is not: %+v", h)
	}
}

// A connection that never made sense is a broken baseline, not something a fault did.
func TestSimulate_ABadConnectionIsBrokenBeforeTheFault(t *testing.T) {
	ir := hopDesign{aService: "lb", aSettings: map[string]string{"kind": "raw"}, bService: "fn", intoB: allIn}.ir()
	w := Workload{Name: "w", Journeys: []DeclaredJourney{abJourney()}}
	for _, faults := range [][]Fault{nil, {{Type: "node_loss", Target: "sgA"}}, {{Type: "node_loss", Target: "b"}}} {
		got := Simulate(ir, inventedCatalogue(), w, faults, NewProvenance(KindDerived, "test"))
		if len(got.Baseline.Journeys) != 1 || got.Baseline.Journeys[0].Status != BaselineAlreadyBlocked {
			t.Errorf("faults %v: baseline = %+v, want already blocked", faults, got.Baseline.Journeys)
			continue
		}
		if b := got.Baseline.Journeys[0]; !strings.Contains(b.BaselineReason, "cannot call a function") {
			t.Errorf("faults %v: reason = %q", faults, b.BaselineReason)
		}
	}
	unknown := Simulate(hopDesign{aService: "bare", bService: "site", intoB: allIn}.ir(), inventedCatalogue(), w, []Fault{{Type: "node_loss", Target: "b"}}, NewProvenance(KindDerived, "test"))
	if s := unknown.Baseline.Journeys[0].Status; s != BaselineNotAssessable {
		t.Errorf("a connection nobody reviewed: baseline = %s, want not assessable, never broken by the fault", s)
	}
}

// Nothing about a journey may read as working when the caller hands over an empty catalogue.
func TestEmptyCatalogue_NothingReadsAsWorking(t *testing.T) {
	ir := hopDesign{aService: "fn", bService: "site", intoB: allIn}.ir()
	rps := 10.0
	j := abJourney()
	j.PeakRPS = &rps
	w := Workload{Name: "w", Journeys: []DeclaredJourney{j}}
	none := ServiceCatalogue{}
	if f := ComputeJourneyFlow(ir, none, j, nil); f.Flows || !f.NotAssessable {
		t.Errorf("journey = %+v", f)
	}
	for _, l := range ComputeComponentLoad(ir, none, w, nil) {
		if l.NodeID == "b" {
			t.Errorf("load is credited to b: %+v", l)
		}
	}
	if s := Simulate(ir, none, w, nil, NewProvenance(KindDerived, "test")).Baseline.Journeys[0].Status; s != BaselineNotAssessable {
		t.Errorf("baseline = %s", s)
	}
}

// A port offered as a suggestion is not something the report's answers rest on, so it is not listed as an assumption.
func TestReport_ASuggestedPortIsNotAnAssumption(t *testing.T) {
	ir := hopDesign{aService: "fn", bService: "db", bSettings: map[string]string{"engine": "alpha"}, intoB: allIn}.ir()
	w := Workload{Name: "w", Journeys: []DeclaredJourney{abJourney()}}
	r := BuildReport("s", 1, "", ir, inventedCatalogue(), w, nil, Scorecard{}, nil, PriceTable{}, nil)
	if ports := r.Traffic.Flows[0].Hops[0].Connection.Ports; len(ports) != 1 || ports[0].Provenance.Kind != KindAssumed {
		t.Fatalf("premise: the hop offers a documented port, got %+v", ports)
	}
	for _, a := range r.Assumptions {
		if strings.Contains(a.Reason, "Documented default port") {
			t.Errorf("listed as an assumption: %+v", a)
		}
	}
}

func TestJourney_ConnectionAnswersAreDeterministic(t *testing.T) {
	ir := arrow(arrow(asDrawing(hopDesign{aService: "out", bService: "in", intoB: allIn}.ir()), EdgeTypeRoutesTo, PurposeEvent), EdgeTypeReadsWrites, PurposeRequest)
	first := ComputeJourneyFlow(ir, openerCatalogue(), abJourney(), nil)
	for range 5 {
		if again := ComputeJourneyFlow(ir, openerCatalogue(), abJourney(), nil); !reflect.DeepEqual(first, again) {
			t.Fatalf("%+v, then %+v", first, again)
		}
	}
}

// A denied permission stops the request whatever the unknown protocol would have been.
func TestJourney_ADeniedPermissionDecidesOverAnUnknownProtocol(t *testing.T) {
	unknown := stepOf(stepProtocol, TraceNotAssessable)
	denied := finalize(Trace{Steps: []TraceStep{stepOf(stepConnection, TraceAllow), unknown, stepOf("sg_dest_ingress", TraceAllow), stepOf(stepPermission, TraceDeny)}, Protocol: "udp"})
	if traceUndecidable(denied) || stoppedStep(denied) != stepPermission || !strings.HasPrefix(denied.Concise, "Blocked at ") {
		t.Errorf("%q at %q, want refused by the permission", denied.Concise, stoppedStep(denied))
	}
	// Behind a network nobody could check, the permission was never evaluated: its step is no denial.
	skipped := finalize(Trace{Steps: []TraceStep{unknown, stepOf("route_selection", TraceNotAssessable), stepOf(stepPermission, TraceDeny)}, Protocol: "udp"})
	if !traceUndecidable(skipped) || stoppedStep(skipped) != stepProtocol {
		t.Errorf("%q at %q, want could not be checked", skipped.Concise, stoppedStep(skipped))
	}
}

func stepOf(name string, d TraceDecision) TraceStep {
	return TraceStep{Step: name, Component: "b", Decision: d, Reason: name, Reached: true, Provenance: NewProvenance(KindDerived, "test")}
}

// A fallback is often a route the drawing leaves out. One that could not be checked may still work, so the fault
// did not break the journey, and the components on it may carry load.
func TestSimulate_AnUndrawnFallbackThatCannotBeChecked(t *testing.T) {
	ir := asDrawing(hopDesign{aService: "fn", bService: "site", intoB: allIn}.ir())
	arrow(ir, EdgeTypeRoutesTo, "")
	other, _ := findNode(ir, "b")
	other.ID, other.Service = "standby", &NodeService{ID: "bare", Provenance: other.Provenance}
	ir.Nodes = append(ir.Nodes, other)
	ir.Edges = append(ir.Edges, Edge{ID: "p", Type: EdgeTypeContainedIn, From: "standby", To: "netB", Resolution: ResolutionKnown, Provenance: other.Provenance},
		Edge{ID: "g", Type: EdgeTypeDependsOn, From: "standby", To: "sgB", Resolution: ResolutionKnown, Provenance: other.Provenance})
	rps := 10.0
	j := abJourney()
	j.PeakRPS, j.Fallback = &rps, &JourneyFallback{Path: []string{"a", "standby"}, Description: "the standby"}
	w := Workload{Name: "w", Journeys: []DeclaredJourney{j}}
	if f := ComputeJourneyFlow(ir, inventedCatalogue(), j, nil); !f.Flows {
		t.Fatalf("premise: the main path works, got %s", f.BlockedReason)
	}
	got := Simulate(ir, inventedCatalogue(), w, []Fault{{Type: "node_loss", Target: "b"}}, NewProvenance(KindDerived, "test")).Baseline.Journeys[0]
	if got.Status != BaselineNotAssessable || !strings.Contains(got.AfterFaultReason, "whether its fallback gets through could not be decided") {
		t.Errorf("after the fault: %+v, want could not be decided", got)
	}
	_, unconfirmed := componentLoads(ir, inventedCatalogue(), w, map[string]bool{"b": true})
	if !slices.ContainsFunc(unconfirmed, func(l ComponentLoad) bool { return l.NodeID == "standby" }) {
		t.Errorf("the standby may carry this load, so its load is unknown: %+v", unconfirmed)
	}
}

// Traffic that could not be checked still has a cost. Leaving the hop out would make the bill look complete.
func TestUsageCost_AHopThatCouldNotBeCheckedHasAnUnknownCost(t *testing.T) {
	one := 1.0
	j := abJourney()
	j.SteadyRPS, j.AvgRequestBytes, j.AvgResponseBytes = &one, &one, &one
	w := Workload{Name: "w", Journeys: []DeclaredJourney{j}}
	cost := func(from string, killed map[string]bool) []UsageBasedCostEntry {
		return ComputeUsageBasedCost(hopDesign{aService: from, bService: "site", intoB: allIn}.ir(), inventedCatalogue(), w, PriceTable{SnapshotID: "s"}, killed)
	}
	for _, e := range cost("fn", nil) {
		if strings.Contains(e.Reason, "gets through") {
			t.Errorf("premise: a hop that flows has no such gap: %+v", e)
		}
	}
	got := cost("bare", nil)
	if len(got) != 1 || got[0].Decision != CostUnknown || got[0].HopFrom != "a" || got[0].HopTo != "b" || got[0].Provenance.Kind == "" ||
		!strings.Contains(got[0].Reason, "whether the traffic from a to b gets through could not be checked") {
		t.Errorf("unchecked hop: %+v, want one unknown cost", got)
	}
	if got := cost("bare", map[string]bool{"b": true}); len(got) != 0 {
		t.Errorf("a hop the fault removed carries nothing: %+v", got)
	}
}
