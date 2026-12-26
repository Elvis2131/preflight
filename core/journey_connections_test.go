package core_test

// A journey follows the connections a design draws, in the direction they are drawn. Every case goes
// through the real canvas ingest and the shipped three-tier design, so the facts are the user's own.

import (
	"reflect"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/ingest"
	awsprovider "preflight/providers/aws"
	"preflight/tests/openservices"
)

const (
	ttLB     = "aws_lb.web"
	ttApp    = "aws_eks_cluster.app"
	ttDB     = "aws_db_instance.db"
	ttRecord = "aws_route53_record.app"
)

// threeTierDoc is a private copy of the shipped three-tier design a test may change.
func threeTierDoc(t *testing.T) core.CanvasDocument {
	t.Helper()
	tpl, err := templates.Load("three-tier-vpc")
	if err != nil {
		t.Fatal(err)
	}
	doc := tpl.Canvas
	doc.Nodes = append([]core.CanvasNode(nil), doc.Nodes...)
	doc.Edges = append([]core.CanvasEdge(nil), doc.Edges...)
	return doc
}

func canvasIR(t *testing.T, doc core.CanvasDocument) *core.IR {
	t.Helper()
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	res, err := ingest.IngestCanvas(doc, reg, 1)
	if err != nil {
		t.Fatal(err)
	}
	if res.Insufficient != nil {
		t.Fatalf("insufficient model: %+v", res.Insufficient)
	}
	return res.IR
}

func withoutArrow(doc core.CanvasDocument, from, to string) core.CanvasDocument {
	var kept []core.CanvasEdge
	for _, e := range doc.Edges {
		if e.From != from || e.To != to {
			kept = append(kept, e)
		}
	}
	doc.Edges = kept
	return doc
}

func withArrow(doc core.CanvasDocument, typ core.EdgeType, from, to string) core.CanvasDocument {
	doc.Edges = append(doc.Edges, core.CanvasEdge{ID: string(typ) + ":" + from + "->" + to, Type: typ, From: from, To: to})
	return doc
}

// withSecondApp adds another app cluster placed and secured like the first, with no traffic arrows.
func withSecondApp(doc core.CanvasDocument, id string) core.CanvasDocument {
	for _, n := range doc.Nodes {
		if n.ID == ttApp {
			n.ID = id
			doc.Nodes = append(doc.Nodes, n)
			break
		}
	}
	for _, e := range doc.Edges {
		if e.From == ttApp && (e.Type == core.EdgeTypeContainedIn || e.Type == core.EdgeTypeDependsOn) {
			doc = withArrow(doc, e.Type, id, e.To)
		}
	}
	return doc
}

func journeyOver(port int, path ...string) core.DeclaredJourney {
	return core.DeclaredJourney{ID: "j", Name: "j", Path: path, Protocol: "tcp", Port: port, Criticality: "tier1"}
}

func TestJourney_FollowsADrawnArrow(t *testing.T) {
	flow := openservices.ComputeJourneyFlow(canvasIR(t, threeTierDoc(t)), journeyOver(5432, ttApp, ttDB), nil)
	if !flow.Flows {
		t.Fatalf("app -> database is drawn and open, got blocked: %s", flow.BlockedReason)
	}
}

func TestJourney_AgainstTheArrowIsDenied(t *testing.T) {
	flow := openservices.ComputeJourneyFlow(canvasIR(t, threeTierDoc(t)), journeyOver(8080, ttDB, ttApp), nil)
	if flow.Flows || flow.NotAssessable {
		t.Fatalf("got %+v, want a deny", flow)
	}
	if flow.BlockedAt != ttApp {
		t.Errorf("BlockedAt = %q, want %q", flow.BlockedAt, ttApp)
	}
	for _, want := range []string{"no connection is drawn from " + ttDB + " to " + ttApp, "drawn from " + ttApp + " to " + ttDB} {
		if !strings.Contains(flow.BlockedReason, want) {
			t.Errorf("reason %q does not contain %q", flow.BlockedReason, want)
		}
	}
	if stoppedStep(flow) != "connection_check" {
		t.Errorf("got %+v, want it stopped at connection_check", flow)
	}
	// An arrow shows where data flows; it is never called wrong or backwards.
	for _, never := range []string{"backward", "reversed", "wrong way"} {
		if strings.Contains(flow.BlockedReason, never) {
			t.Errorf("reason %q calls the arrow %q", flow.BlockedReason, never)
		}
	}
}

func TestJourney_OverALineNeverDrawnIsDenied(t *testing.T) {
	flow := openservices.ComputeJourneyFlow(canvasIR(t, withoutArrow(threeTierDoc(t), ttApp, ttDB)), journeyOver(5432, ttApp, ttDB), nil)
	if flow.Flows || flow.NotAssessable || !strings.Contains(flow.BlockedReason, "no connection is drawn from "+ttApp+" to "+ttDB) {
		t.Fatalf("got %+v, want a deny naming the missing connection", flow)
	}
	if len(flow.Hops) != 1 || flow.Hops[0].From != ttApp || flow.Hops[0].To != ttDB || flow.Hops[0].Allowed {
		t.Errorf("hops = %+v, want one denied app -> database hop", flow.Hops)
	}
}

// "Depends on" says one service needs another. It does not say traffic flows, so it proves neither.
func TestJourney_OverADependsOnArrowIsNotAssessable(t *testing.T) {
	doc := withArrow(withoutArrow(threeTierDoc(t), ttApp, ttDB), core.EdgeTypeDependsOn, ttApp, ttDB)
	flow := openservices.ComputeJourneyFlow(canvasIR(t, doc), journeyOver(5432, ttApp, ttDB), nil)
	if flow.Flows || !flow.NotAssessable || !strings.Contains(flow.BlockedReason, "Depends on") {
		t.Fatalf("got %+v, want not assessable, naming the Depends on connection", flow)
	}
}

func TestJourney_InternetHopsNeedNoArrow(t *testing.T) {
	ir := canvasIR(t, threeTierDoc(t))
	if flow := openservices.ComputeJourneyFlow(ir, journeyOver(443, core.JourneyInternetSentinel, ttLB), nil); !flow.Flows {
		t.Errorf("internet -> load balancer blocked: %s", flow.BlockedReason)
	}
	if flow := openservices.ComputeJourneyFlow(ir, journeyOver(443, ttApp, core.JourneyInternetSentinel), nil); !flow.Flows {
		t.Errorf("app -> internet blocked: %s", flow.BlockedReason)
	}
}

func TestJourney_NameLookupUsesTheRecordsArrow(t *testing.T) {
	path := journeyOver(443, core.JourneyInternetSentinel, ttRecord, ttLB)
	if flow := openservices.ComputeJourneyFlow(canvasIR(t, threeTierDoc(t)), path, nil); !flow.Flows {
		t.Fatalf("the record points at the load balancer, got blocked: %s", flow.BlockedReason)
	}
	flow := openservices.ComputeJourneyFlow(canvasIR(t, withoutArrow(threeTierDoc(t), ttRecord, ttLB)), path, nil)
	if flow.Flows || !strings.Contains(flow.BlockedReason, "no connection is drawn from "+ttRecord+" to "+ttLB) {
		t.Errorf("got %+v, want a deny: the record points nowhere", flow)
	}
}

func TestJourney_ParallelMembersNeedNotAllBeConnected(t *testing.T) {
	const app2 = "aws_eks_cluster.app2"
	doc := withSecondApp(threeTierDoc(t), app2)
	path := journeyOver(8080, ttLB, ttApp+"|"+app2)

	// Only the first member is connected: the journey runs through it, and the other is not reached.
	flow := openservices.ComputeJourneyFlow(canvasIR(t, doc), path, nil)
	if !flow.Flows || !reflect.DeepEqual(flow.ReachedByGroup[1], []string{ttApp}) {
		t.Fatalf("flows=%v reached=%v (%s), want only %s reached", flow.Flows, flow.ReachedByGroup, flow.BlockedReason, ttApp)
	}
	// Losing the connected member must not be hidden by one no arrow reaches.
	if lost := openservices.ComputeJourneyFlow(canvasIR(t, doc), path, map[string]bool{ttApp: true}); lost.Flows {
		t.Error("the journey survived through a member no connection reaches")
	}

	// Both connected from the load balancer, only one on to the database: a pair nobody drew is not a deny.
	both := withArrow(doc, core.EdgeTypeRoutesTo, ttLB, app2)
	full := journeyOver(8080, ttLB, ttApp+"|"+app2, ttDB)
	full.HopPorts = map[string]int{ttDB: 5432}
	if flow := openservices.ComputeJourneyFlow(canvasIR(t, both), full, nil); !flow.Flows {
		t.Errorf("blocked: %s", flow.BlockedReason)
	}
}

// A fallback is a declared alternative, often one the design does not draw.
func TestJourney_FallbackPathNeedsNoArrow(t *testing.T) {
	const app2 = "aws_eks_cluster.app2"
	doc := withSecondApp(threeTierDoc(t), app2)
	j := journeyOver(8080, ttLB, ttApp)
	j.Fallback = &core.JourneyFallback{Path: []string{ttLB, app2}, Description: "standby cluster"}
	// The standby must be a registered target for the load balancer check itself to pass.
	ir := canvasIR(t, withArrow(doc, core.EdgeTypeRoutesTo, ttLB, app2))
	if flow := openservices.ComputeJourneyFlow(ir, j, map[string]bool{ttApp: true}); !flow.Degraded {
		t.Fatalf("got %+v, want degraded via the fallback", flow)
	}
	j.Path, j.Port, j.Fallback.Path = []string{ttDB, ttApp}, 5432, []string{app2, ttDB}
	if flow := openservices.ComputeJourneyFlow(canvasIR(t, doc), j, nil); !flow.Degraded {
		t.Fatalf("got %+v, want the undrawn fallback evaluated by the network checks alone", flow)
	}
}

// A removed target keeps its own explanation: the line was drawn, the target was deregistered.
func TestJourney_DeregisteredTargetIsNotReportedAsUndrawn(t *testing.T) {
	ir, ok := core.WithTargetDeregistered(canvasIR(t, threeTierDoc(t)), ttLB, ttApp)
	if !ok {
		t.Fatal("precondition: the app is a registered target of the load balancer")
	}
	flow := openservices.ComputeJourneyFlow(ir, journeyOver(8080, ttLB, ttApp), nil)
	if flow.Flows || stoppedStep(flow) != "target_registration" {
		t.Fatalf("got %+v, want blocked at target_registration", flow)
	}
}

// Terraform never declares who talks to whom, so a missing arrow there says nothing.
func TestJourney_TerraformIsNotHeldToDrawnArrows(t *testing.T) {
	ir := realGoldenIR(t)
	for _, e := range ir.Edges {
		if e.From == "aws_lb.payments" && e.To == "aws_eks_cluster.payments" {
			t.Fatalf("precondition: the golden Terraform now draws %+v", e)
		}
	}
	if flow := openservices.ComputeJourneyFlow(ir, goldenJourney(t, "checkout"), nil); !flow.Flows {
		t.Fatalf("golden checkout blocked: %s", flow.BlockedReason)
	}
}
