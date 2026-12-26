package server_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/ingest"
	"preflight/server"
)

// People draw a call through a private endpoint the way the provider's own pictures do: service -> endpoint -> service.
// Both arrows are about one call, and they have to get the answer it would get if it were drawn directly.

// addEndpoint draws an endpoint for a service, finished for the calls of an arrow that is there.
func addEndpoint(t *testing.T, doc core.CanvasDocument, service, arrow string) (core.CanvasDocument, string) {
	t.Helper()
	got, after := plan(t, server.EndpointPlanRequest{Canvas: doc, Service: service, Arrow: arrow})
	i := slices.IndexFunc(got.Change.AddNodes, func(n core.CanvasNode) bool { return n.ServiceID == "aws_vpc_endpoint" })
	if i < 0 {
		t.Fatalf("no endpoint was added: %+v", got.Change)
	}
	return after, got.Change.AddNodes[i].ID
}

func withoutArrow(doc core.CanvasDocument, ids ...string) core.CanvasDocument {
	doc.Edges = slices.DeleteFunc(slices.Clone(doc.Edges), func(e core.CanvasEdge) bool { return slices.Contains(ids, e.ID) })
	return doc
}

func with(doc core.CanvasDocument, kind core.EdgeType, ends ...string) core.CanvasDocument {
	doc.Edges = slices.Clone(doc.Edges)
	link(&doc, kind, ends...)
	return doc
}

// natFor sends the private subnets out through a NAT gateway.
func natFor(t *testing.T, doc core.CanvasDocument) core.CanvasDocument {
	doc.Nodes = append(slices.Clone(doc.Nodes), core.CanvasNode{ID: "nat", Type: core.NodeTypeNetworkBoundary, Label: "NAT gateway", Capability: map[string]string{}, ServiceID: "aws_nat_gateway"})
	drawnNode(t, &doc, "rt_private").Routes = []core.CanvasRoute{{DestinationCIDR: "0.0.0.0/0", Target: "nat"}}
	return with(doc, core.EdgeTypeContainedIn, "nat", "public_a")
}

func checkedIn(t *testing.T, r core.DesignCheck, edge string) core.CheckedConnection {
	t.Helper()
	i := slices.IndexFunc(r.Connections, func(c core.CheckedConnection) bool { return c.EdgeID == edge })
	if i < 0 {
		t.Fatalf("%s was not checked: %+v", edge, r.Connections)
	}
	return r.Connections[i]
}

func drawnTest(t *testing.T, doc core.CanvasDocument) core.DesignCheck {
	return checkDrawn(t, drawnDesign{Canvas: doc})
}

func TestACallDrawnThroughAnEndpoint_HasTheAnswerOfTheCall(t *testing.T) {
	base := with(smallNetwork(), core.EdgeTypeReadsWrites, "orders", "bucket")
	right, ep := addEndpoint(t, base, "aws_s3_bucket", "orders>bucket")
	table := ep + ">rt_private"
	for _, e := range right.Edges {
		if e.From == ep && e.To == "rt_private" {
			table = e.ID
		}
	}
	noNames := right
	noNames.Nodes = slices.Clone(right.Nodes)
	drawnNode(t, &noNames, "vpc").ServiceSettings = nil
	noGroup := withoutArrow(right, "orders>sg")

	for _, c := range []struct {
		name   string
		doc    core.CanvasDocument
		status core.HopStatus
		past   string // what the answer adds about the endpoint, when it does not go through it for certain
	}{
		{"everything is there", right, core.HopWorks, ""},
		{"the VPC says nothing about names", noNames, core.HopNetworkNotChecked, ""},
		{"it is not in the route table of the caller, and there is no other way", with(withoutArrow(right, table), core.EdgeTypeDependsOn, ep, "rt_public"), core.HopNetworkNotChecked, ""},
		{"nobody can tell which route tables it is in", withoutArrow(right, table), core.HopNetworkNotChecked, ""},
		{"the caller has no security group", noGroup, "", ""},
		{"a NAT gateway takes the call", with(withoutArrow(natFor(t, right), table), core.EdgeTypeDependsOn, ep, "rt_public"), core.HopWorks, "The call does not go through " + ep},
		{"a NAT gateway takes the call if nothing else does", withoutArrow(natFor(t, right), table), core.HopWorks, "Whether it goes through " + ep + " is not known: "},
		{"beside a NAT gateway", natFor(t, right), core.HopWorks, ""},
	} {
		direct := checkedIn(t, drawnTest(t, c.doc), "orders>bucket")
		if c.status != "" && direct.Status != c.status {
			t.Fatalf("%s: the call drawn directly is %s: %s", c.name, direct.Status, direct.Reason)
		}
		drawn := with(withoutArrow(c.doc, "orders>bucket"), core.EdgeTypeRoutesTo, "orders", ep, ep, "bucket")
		drawn.Edges[len(drawn.Edges)-1].Type = core.EdgeTypeReadsWrites
		r := drawnTest(t, drawn)
		for _, id := range []string{"orders>" + ep, ep + ">bucket"} {
			got := checkedIn(t, r, id)
			if want := (&core.DrawnCall{From: "orders", To: "bucket", Through: ep}); !reflect.DeepEqual(got.Call, want) {
				t.Errorf("%s: %s is about the call %+v", c.name, id, got.Call)
			}
			if got.Status != direct.Status || got.Network.Answer != direct.Network.Answer || got.Network.Step != direct.Network.Step || !reflect.DeepEqual(got.Check, direct.Check) || !reflect.DeepEqual(got.Gap, direct.Gap) || !reflect.DeepEqual(got.Network.ServiceWay, direct.Network.ServiceWay) {
				t.Errorf("%s: %s is\n%s\nand the call drawn directly is\n%s", c.name, id, asJSON(t, got), asJSON(t, direct))
			}
			if !strings.HasPrefix(got.Network.Reason, strings.TrimSuffix(direct.Network.Reason, ".")) {
				t.Errorf("%s: %s says %q, the call drawn directly %q", c.name, id, got.Network.Reason, direct.Network.Reason)
			}
			if more := strings.TrimPrefix(got.Network.Reason, strings.TrimSuffix(direct.Network.Reason, ".")); (c.past == "") != (strings.Trim(more, ".") == "") || !strings.Contains(more, c.past) {
				t.Errorf("%s: %s says %q", c.name, id, got.Network.Reason)
			}
		}
		// The call is one call, however many arrows show it.
		if n := r.Counts; n.Works+n.NetworkNotChecked+n.Blocked+n.CouldNotCheck != 1 {
			t.Errorf("%s: the one call is counted as %+v", c.name, n)
		}
		if !slices.ContainsFunc(r.Paths, func(p core.CheckedPath) bool {
			return slices.Equal(p.Nodes, []string{"orders", "bucket"}) && p.Status == direct.Status
		}) {
			t.Errorf("%s: the ways through the design are %+v", c.name, r.Paths)
		}
	}
}

// The other way round is drawn when the caller reads: data flows from the service, through the endpoint, to the caller.
func TestACallDrawnThroughAnEndpoint_CanBeDrawnTheWayDataFlows(t *testing.T) {
	doc, ep := addEndpoint(t, with(smallNetwork(), core.EdgeTypeReadsWrites, "orders", "bucket"), "aws_s3_bucket", "orders>bucket")
	doc = withoutArrow(doc, "orders>bucket")
	direct := checkedIn(t, drawnTest(t, with(doc, core.EdgeTypeRoutesTo, "bucket", "orders")), "bucket>orders")
	r := drawnTest(t, with(doc, core.EdgeTypeRoutesTo, "bucket", ep, ep, "orders"))
	for _, id := range []string{"bucket>" + ep, ep + ">orders"} {
		if got := checkedIn(t, r, id); got.Status != direct.Status || got.Call == nil || got.Call.From != "bucket" || got.Call.To != "orders" {
			t.Errorf("%s is %s (%+v), the call drawn directly %s", id, got.Status, got.Call, direct.Status)
		}
	}
}

func TestACallDrawnThroughAnEndpoint_ThatTakesAnotherWay(t *testing.T) {
	t.Run("the endpoint is not in the route table of the caller", func(t *testing.T) {
		doc, ep := addEndpoint(t, with(natFor(t, smallNetwork()), core.EdgeTypeReadsWrites, "orders", "bucket"), "aws_s3_bucket", "orders>bucket")
		doc.Edges = slices.DeleteFunc(doc.Edges, func(e core.CanvasEdge) bool { return e.From == ep && e.Type == core.EdgeTypeDependsOn })
		doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: "rt_other", Type: core.NodeTypeNetworkBoundary, Label: "Data routes", Capability: map[string]string{}, ServiceID: "aws_route_table"})
		doc = with(withoutArrow(doc, "orders>bucket"), core.EdgeTypeRoutesTo, "orders", ep, ep, "bucket")
		doc = with(doc, core.EdgeTypeDependsOn, ep, "rt_other", "data_a", "rt_other")
		takesTheOtherWay(t, doc, ep, "bucket", "nat")
	})
	t.Run("private DNS is off", func(t *testing.T) {
		doc, ep := addEndpoint(t, with(natFor(t, smallNetwork()), core.EdgeTypeRoutesTo, "orders", "queue"), "aws_sqs_queue", "orders>queue")
		drawnNode(t, &doc, ep).ServiceSettings["private_dns_enabled"] = "false"
		doc = with(withoutArrow(doc, "orders>queue"), core.EdgeTypeRoutesTo, "orders", ep, ep, "queue")
		takesTheOtherWay(t, doc, ep, "queue", "nat")
	})
	t.Run("another endpoint is nearer", func(t *testing.T) {
		doc := with(smallNetwork(), core.EdgeTypeReadsWrites, "orders", "bucket")
		_, doc = plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_s3_bucket", Kind: "address", Arrow: "orders>bucket"})
		near := endpointsOf(doc)[0].ID
		_, doc = plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_s3_bucket", Kind: "route", Arrow: "orders>bucket"})
		i := slices.IndexFunc(endpointsOf(doc), func(n core.CanvasNode) bool { return n.ID != near })
		far := endpointsOf(doc)[i].ID
		c := checkedIn(t, drawnTest(t, with(withoutArrow(doc, "orders>bucket"), core.EdgeTypeRoutesTo, "orders", far, far, "bucket")), "orders>"+far)
		if c.Status != core.HopWorks || !strings.Contains(c.Network.Reason, "VPC endpoint ("+near+")") || !strings.Contains(c.Network.Reason, "does not go through "+far) {
			t.Errorf("it is %s: %s", c.Status, c.Network.Reason)
		}
	})
}

// takesTheOtherWay checks that a design says which way a call takes, and has the one press that sends it through ep.
func takesTheOtherWay(t *testing.T, doc core.CanvasDocument, ep, called, other string) {
	t.Helper()
	c := checkedIn(t, drawnTest(t, doc), "orders>"+ep)
	if c.Status != core.HopWorks || !strings.Contains(c.Network.Reason, "through the NAT gateway "+other) && !strings.Contains(c.Network.Reason, "NAT gateway") || !strings.Contains(c.Network.Reason, "does not go through "+ep) {
		t.Fatalf("it is %s: %s", c.Status, c.Network.Reason)
	}
	problems, _ := problemsIn(t, doc)
	p := problemWith(t, problems, "endpoint:"+ep)
	if p.Level != core.ProblemAdvice || len(p.Fixes) != 1 || p.Fixes[0].Label != "Put it right" || !strings.HasPrefix(p.Title, "1 call goes past ") || !slices.Contains(p.Arrows, "orders>"+ep) || !slices.Contains(p.Arrows, ep+">"+called) {
		t.Fatalf("the endpoint: %s", asJSON(t, p))
	}
	after := checkedIn(t, drawnTest(t, applied(t, doc, p.Fixes[0].Change)), "orders>"+ep)
	if after.Status != core.HopWorks || after.Network.ServiceWay == nil || !slices.Equal(after.Network.ServiceWay.Through, []string{ep}) || strings.Contains(after.Network.Reason, "does not go through") {
		t.Errorf("after the repair it is %s: %s", after.Status, after.Network.Reason)
	}
}

// One caller or one service behind it leaves no doubt.
func TestACallDrawnThroughAnEndpoint_WhoSendsToWhich(t *testing.T) {
	base, ep := addEndpoint(t, with(smallNetwork(), core.EdgeTypeReadsWrites, "orders", "bucket"), "aws_s3_bucket", "orders>bucket")
	base = withoutArrow(base, "orders>bucket")
	base.Nodes = append(base.Nodes, core.CanvasNode{ID: "archive", Type: core.NodeTypeObjectStore, Label: "Archive", ServiceID: "aws_s3_bucket"})

	oneCaller := drawnTest(t, with(base, core.EdgeTypeRoutesTo, "orders", ep, ep, "bucket", ep, "archive"))
	for id, to := range map[string]string{ep + ">bucket": "bucket", ep + ">archive": "archive"} {
		if c := checkedIn(t, oneCaller, id); c.Status != core.HopWorks || c.Call == nil || c.Call.From != "orders" || c.Call.To != to {
			t.Errorf("one caller, %s: %s", id, asJSON(t, c))
		}
	}
	if oneCaller.Counts.Works != 2 {
		t.Errorf("two calls are counted as %+v", oneCaller.Counts)
	}

	// The second caller is in a subnet the endpoint does not serve, so its call finds no way. The arrow behind the
	// endpoint is about both calls, and it is as bad as the worse one.
	oneService := with(base, core.EdgeTypeRoutesTo, "orders", ep, "mail", ep, ep, "bucket")
	oneService = withoutArrow(oneService, "private_b>rt_private")
	r := drawnTest(t, with(oneService, core.EdgeTypeDependsOn, "private_b", "rt_public"))
	if a, b, behind := checkedIn(t, r, "orders>"+ep), checkedIn(t, r, "mail>"+ep), checkedIn(t, r, ep+">bucket"); a.Status != core.HopWorks || b.Status != core.HopNetworkNotChecked || behind.Status != core.HopNetworkNotChecked || behind.Call.From != "mail" {
		t.Errorf("one service: %s, %s, %s", asJSON(t, a), asJSON(t, b), asJSON(t, behind))
	}

	both := with(base, core.EdgeTypeRoutesTo, "orders", ep, "mail", ep, ep, "bucket", ep, "archive")
	r = drawnTest(t, both)
	reasons := map[string]bool{}
	for _, id := range []string{"orders>" + ep, "mail>" + ep, ep + ">bucket", ep + ">archive"} {
		c := checkedIn(t, r, id)
		if c.Status != core.HopCouldNotCheck || c.Call != nil || c.Gap == nil || c.Gap.Kind != core.GapDesign || !slices.Equal(c.Gap.About, []string{ep}) {
			t.Fatalf("in doubt, %s: %s", id, asJSON(t, c))
		}
		reasons[c.Gap.Reason] = true
	}
	want := "mail and orders go through " + ep + " to archive and bucket, and the arrows do not say which sends to which. Draw an arrow straight from each of them to the one it sends to."
	if len(reasons) != 1 || !reasons[want] {
		t.Errorf("in doubt it says %v, want %q", reasons, want)
	}
	// What it asks for is what it needs.
	r = drawnTest(t, with(both, core.EdgeTypeRoutesTo, "orders", "bucket", "mail", "archive"))
	for _, id := range []string{"orders>" + ep, "mail>" + ep, ep + ">bucket", ep + ">archive", "orders>bucket", "mail>archive"} {
		if c := checkedIn(t, r, id); c.Status != core.HopWorks {
			t.Errorf("told, %s: %s", id, asJSON(t, c))
		}
	}
	if r.Counts != (core.HopCounts{Works: 2}) {
		t.Errorf("told, the two calls are counted as %+v", r.Counts)
	}
}

// Only one side of the endpoint is drawn. There is no call yet, and one sentence says which arrow is missing.
func TestHalfACallThroughAnEndpoint_SaysWhichArrowIsMissing(t *testing.T) {
	base, ep := addEndpoint(t, with(smallNetwork(), core.EdgeTypeReadsWrites, "orders", "bucket"), "aws_s3_bucket", "orders>bucket")
	alone := withoutArrow(base, "orders>bucket")
	for id, want := range map[string]string{
		"orders>" + ep: "No traffic is drawn from " + ep + " to another service. Draw an arrow from it to the service this traffic goes to.",
		ep + ">bucket": "No traffic is drawn from another service to " + ep + ". Draw an arrow to it from the service this traffic comes from.",
	} {
		from, to, _ := strings.Cut(id, ">")
		if c := checkedIn(t, drawnTest(t, with(alone, core.EdgeTypeRoutesTo, from, to)), id); c.Status != core.HopCouldNotCheck || c.Gap == nil || c.Gap.Kind != core.GapDesign || c.Gap.Reason != want {
			t.Errorf("%s: %s", id, asJSON(t, c))
		}
		// With the call drawn directly as well, it is known.
		if c := checkedIn(t, drawnTest(t, with(base, core.EdgeTypeRoutesTo, from, to)), id); c.Status != core.HopWorks || c.Call == nil || c.Call.From != "orders" || c.Call.To != "bucket" {
			t.Errorf("%s beside the call drawn directly: %s", id, asJSON(t, c))
		}
	}
}

func TestAnEndpointInFrontOfAnotherService_IsPutRight(t *testing.T) {
	doc, ep := addEndpoint(t, with(smallNetwork(), core.EdgeTypeRoutesTo, "orders", "queue"), "aws_sqs_queue", "orders>queue")
	doc = with(withoutArrow(doc, "orders>queue"), core.EdgeTypeRoutesTo, "orders", ep, ep, "bucket")
	for _, id := range []string{"orders>" + ep, ep + ">bucket"} {
		if c := checkedIn(t, drawnTest(t, doc), id); c.Status != core.HopCouldNotCheck || c.Gap == nil || c.Gap.Kind != core.GapDesign || c.Gap.Reason != ep+" is for Amazon SQS, and bucket is Amazon S3." {
			t.Errorf("%s: %s", id, asJSON(t, c))
		}
	}
	problems, all := problemsIn(t, doc)
	p := problemWith(t, problems, "endpoint_service:"+ep)
	if p.Level != core.ProblemMustFix || p.Title != "SQS, private is not the way to Invoices" || p.Why != "It is a VPC endpoint for SQS, and Invoices is S3." || !slices.Equal(p.Arrows, []string{ep + ">bucket", "orders>" + ep}) || len(p.Fixes) != 1 || p.Fixes[0].Label != "Make it an endpoint for S3" || all == nil {
		t.Fatalf("the problem: %s, fix all %v", asJSON(t, p), all != nil)
	}
	after := applied(t, doc, p.Fixes[0].Change)
	if c := checkedIn(t, drawnTest(t, after), "orders>"+ep); c.Status != core.HopWorks || !slices.Equal(c.Network.ServiceWay.Through, []string{ep}) {
		t.Errorf("after: %s", asJSON(t, c))
	}
	if left, _ := problemsIn(t, after); len(left) != 0 {
		t.Errorf("left: %v", titles(left))
	}

	t.Run("somebody else needs it as it is", func(t *testing.T) {
		// Then it is made one for S3 only together with another one that takes the calls it takes now.
		doc := with(doc, core.EdgeTypeRoutesTo, "mail", "queue")
		if c := checkedIn(t, drawnTest(t, doc), "mail>queue"); c.Status != core.HopWorks {
			t.Fatalf("before: %s", asJSON(t, c))
		}
		problems, _ := problemsIn(t, doc)
		p := problemWith(t, problems, "endpoint_service:"+ep)
		if len(p.Fixes) != 1 {
			t.Fatalf("it is offered %v", labels(p))
		}
		r := drawnTest(t, applied(t, doc, p.Fixes[0].Change))
		for id, through := range map[string]string{"orders>" + ep: ep, "mail>queue": "endpoint-2"} {
			if c := checkedIn(t, r, id); c.Status != core.HopWorks || !slices.Equal(c.Network.ServiceWay.Through, []string{through}) {
				t.Errorf("after %q: %s", p.Fixes[0].Label, asJSON(t, c))
			}
		}
	})
	t.Run("the service behind it has no endpoint", func(t *testing.T) {
		doc := withoutArrow(doc, ep+">bucket")
		doc.Nodes = append(slices.Clone(doc.Nodes), core.CanvasNode{ID: "db", Type: core.NodeTypeManagedDatabase, Label: "Orders DB", ServiceID: "aws_db_instance"})
		problems, _ := problemsIn(t, with(doc, core.EdgeTypeRoutesTo, ep, "db"))
		p := problemWith(t, problems, "endpoint_service:"+ep)
		if p.Title != "SQS, private is not the way to Orders DB" || !strings.HasSuffix(p.Why, "Draw the arrow straight from Orders to Orders DB.") || len(p.Fixes) != 0 {
			t.Errorf("the problem: %s", asJSON(t, p))
		}
	})
	t.Run("one of two is right", func(t *testing.T) {
		r := drawnTest(t, with(doc, core.EdgeTypeRoutesTo, ep, "queue"))
		if right, wrong := checkedIn(t, r, ep+">queue"), checkedIn(t, r, ep+">bucket"); right.Status != core.HopWorks || wrong.Status != core.HopCouldNotCheck {
			t.Errorf("%s, %s", asJSON(t, right), asJSON(t, wrong))
		}
	})
}

// An endpoint for something Preflight does not know, such as a service somebody else offers, is no fault.
func TestAnEndpointForAnUnknownService_IsNoFault(t *testing.T) {
	doc, ep := addEndpoint(t, with(smallNetwork(), core.EdgeTypeRoutesTo, "orders", "queue"), "aws_sqs_queue", "orders>queue")
	drawnNode(t, &doc, ep).ServiceSettings["service_name"] = "com.amazonaws.vpce.eu-west-1.vpce-svc-0123456789abcdef0"
	doc = with(withoutArrow(doc, "orders>queue"), core.EdgeTypeRoutesTo, "orders", ep, ep, "bucket")
	if c := checkedIn(t, drawnTest(t, doc), "orders>"+ep); c.Status != core.HopCouldNotCheck || c.Call != nil {
		t.Errorf("%s", asJSON(t, c))
	}
	problems, _ := problemsIn(t, doc)
	for _, p := range problems {
		if p.Code == "endpoint_service" {
			t.Errorf("a fault: %s", asJSON(t, p))
		}
	}
}

// Drawn directly and through the endpoint, it is one call: one line in the findings, and no two answers.
func TestTheSameCallDrawnTwice_IsOneCall(t *testing.T) {
	base, ep := addEndpoint(t, with(smallNetwork(), core.EdgeTypeReadsWrites, "orders", "bucket"), "aws_s3_bucket", "orders>bucket")
	for name, doc := range map[string]core.CanvasDocument{
		"directly": base,
		"through":  with(withoutArrow(base, "orders>bucket"), core.EdgeTypeRoutesTo, "orders", ep, ep, "bucket"),
		"twice":    with(base, core.EdgeTypeRoutesTo, "orders", ep, ep, "bucket"),
	} {
		r := drawnTest(t, doc)
		if r.Counts != (core.HopCounts{Works: 1}) || r.Status != core.DesignAllWork {
			t.Errorf("%s: %s, %+v", name, r.Status, r.Counts)
		}
		registry, services := drawingFacts()
		findings := core.ReviewConnections(ingest.DeriveCanvasIR(doc, registry), services, core.Workload{}, nil).Findings()
		summary := findings[len(findings)-1]
		if summary.Outcome.Value != "satisfied" || !strings.Contains(summary.Evidence[0].Description, "1 connection declared: 1 documented.") {
			t.Errorf("%s: the findings say %s", name, asJSON(t, summary))
		}
	}
}

// Two arrows for one call, and a third one straight to the bucket: an endpoint that stops it stops one connection.
func TestAnEndpointThatStopsACall_CountsItOnce(t *testing.T) {
	base, ep := addEndpoint(t, with(smallNetwork(), core.EdgeTypeReadsWrites, "orders", "bucket"), "aws_s3_bucket", "orders>bucket")
	base.Edges = slices.DeleteFunc(slices.Clone(base.Edges), func(e core.CanvasEdge) bool { return e.From == ep && e.Type == core.EdgeTypeDependsOn })
	for _, doc := range []core.CanvasDocument{base, with(withoutArrow(base, "orders>bucket"), core.EdgeTypeRoutesTo, "orders", ep, ep, "bucket"), with(base, core.EdgeTypeRoutesTo, "orders", ep, ep, "bucket")} {
		problems, _ := problemsIn(t, doc)
		if p := problemWith(t, problems, "endpoint:"+ep); !strings.HasSuffix(p.Title, " stops 1 connection") {
			t.Errorf("it says %q about %v", p.Title, p.Arrows)
		}
	}
}

// What fails with the service that is called fails with it when it is drawn through an endpoint.
func TestACallDrawnThroughAnEndpoint_BreaksWithItsService(t *testing.T) {
	doc, ep := addEndpoint(t, with(smallNetwork(), core.EdgeTypeReadsWrites, "orders", "bucket"), "aws_s3_bucket", "orders>bucket")
	doc = with(withoutArrow(doc, "orders>bucket"), core.EdgeTypeRoutesTo, "orders", ep, ep, "bucket")
	registry, services := drawingFacts()
	ir := ingest.DeriveCanvasIR(doc, registry)
	for target, want := range map[string]core.JourneyBaselineStatus{"bucket": core.BaselineBrokenByFault, "orders": core.BaselineBrokenByFault, "mail": core.BaselineFlowsBeforeAndAfter} {
		got := core.ConnectionsUnderFault(ir, services, core.Workload{}, []core.Fault{{Type: "node_loss", Target: target}})
		if len(got) != 2 {
			t.Fatalf("%d connections: %+v", len(got), got)
		}
		for _, c := range got {
			if c.Status != want {
				t.Errorf("without %s, %s is %s: %s", target, c.EdgeID, c.Status, c.Reason)
			}
		}
	}
	// A journey may name the endpoint on its way or leave it out.
	for _, path := range [][]string{{"orders", "bucket"}, {"orders", ep, "bucket"}} {
		w := core.Workload{Journeys: []core.DeclaredJourney{{ID: "j", Name: "Save", Path: path, Protocol: "tcp", Port: 443, Criticality: "tier1"}}}
		if r := core.CheckDesign(ir, services, w); !r.Journeys[0].Flows {
			t.Errorf("the journey %v: %s", path, r.Journeys[0].BlockedReason)
		}
	}
}

func TestACallDrawnThroughAnEndpoint_CanBePickedAsAFlow(t *testing.T) {
	doc, ep := addEndpoint(t, with(smallNetwork(), core.EdgeTypeReadsWrites, "orders", "bucket"), "aws_s3_bucket", "orders>bucket")
	doc = with(withoutArrow(doc, "orders>bucket"), core.EdgeTypeRoutesTo, "orders", ep, ep, "bucket")
	doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: "entry", Type: core.NodeTypeLoadBalancer, Label: "Entry", Capability: map[string]string{}, ServiceID: "aws_lb"})
	for i := range doc.Nodes {
		if doc.Nodes[i].Capability == nil {
			doc.Nodes[i].Capability = map[string]string{}
		}
	}
	store := memoryStore(t)
	if _, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "s", Canvas: doc, Workload: &core.Workload{SchemaVersion: "0.1.0", Name: "shop", Regions: []string{"eu-west-1"}}}); err != nil {
		t.Fatal(err)
	}
	found, err := store.FlowPaths("s", server.FlowPathsRequest{VersionNumber: 1, Start: "orders", End: "bucket"})
	if err != nil || len(found.Paths) != 1 || !slices.Equal(found.Paths[0].Nodes, []string{"orders", "bucket"}) {
		t.Fatalf("the paths are %+v, %v", found, err)
	}
	got, err := store.FlowCheck("s", server.FlowCheckRequest{VersionNumber: 1, Path: []string{"orders", "bucket"}, Protocol: "tcp"})
	if err != nil || !got.Flow.Flows {
		t.Errorf("the checked flow is %+v, %v", got.Flow, err)
	}
}

// A warning about a call is accepted once, for the call. Both of its arrows then say so, and neither asks again.
func TestACallDrawnThroughAnEndpoint_IsAcceptedOnce(t *testing.T) {
	doc := smallNetwork()
	doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: "sqs", Type: core.NodeTypeNetworkBoundary, Label: "SQS, private", ServiceID: "aws_vpc_endpoint", ServiceSettings: map[string]string{"service_name": "sqs", "vpc_endpoint_type": "Interface"}},
		core.CanvasNode{ID: "pg", Type: core.NodeTypeManagedDatabase, Label: "Orders DB", ServiceID: "aws_db_instance", ServiceSettings: map[string]string{"engine": "postgres"}},
		core.CanvasNode{ID: "entry", Type: core.NodeTypeLoadBalancer, Label: "Entry", ServiceID: "aws_lb"})
	for i := range doc.Nodes {
		doc.Nodes[i].Capability = map[string]string{}
	}
	for _, c := range []struct {
		name string
		doc  core.CanvasDocument
		line string
	}{
		{"only through the endpoint", with(doc, core.EdgeTypeRoutesTo, "pg", "sqs", "sqs", "queue"), "pg>sqs"},
		{"directly as well", with(doc, core.EdgeTypeRoutesTo, "pg", "sqs", "sqs", "queue", "pg", "queue"), "pg>queue"},
	} {
		store := memoryStore(t)
		assessDrawn(t, store, "s", c.doc)
		derived := func() (warned []server.DerivedConnection) {
			resp, err := server.DeriveCanvas(server.DeriveRequest{SessionID: "s", Canvas: c.doc}, store)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range resp.Connections {
				if a.Check.Verdict == core.ConnectionNoDocumentedPath {
					warned = append(warned, a)
				}
			}
			if len(warned) < 2 {
				t.Fatalf("%s: only %+v are warnings", c.name, warned)
			}
			return warned
		}
		for _, a := range derived() {
			if a.FindingID != core.ConnectionFindingPrefix+c.line || a.Accepted != nil {
				t.Errorf("%s: %s is in %s, accepted %+v", c.name, a.EdgeID, a.FindingID, a.Accepted)
			}
		}
		if _, err := server.AcceptRisk(store, "s", server.AcceptRiskRequest{FindingID: core.ConnectionFindingPrefix + c.line, AcceptedBy: "Ada", Reason: "A job of ours copies them."}); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		for _, a := range derived() {
			if a.Accepted == nil {
				t.Errorf("%s: %s does not say that the warning is accepted", c.name, a.EdgeID)
			}
		}
	}
}

// Whoever draws an arrow between a service and an endpoint means traffic, so that comes first in the list. An arrow that
// attaches the endpoint to a route table or a security group does not.
func TestACallDrawnThroughAnEndpoint_IsOfferedAsTraffic(t *testing.T) {
	doc, ep := addEndpoint(t, with(smallNetwork(), core.EdgeTypeReadsWrites, "orders", "bucket"), "aws_s3_bucket", "orders>bucket")
	doc = with(withoutArrow(doc, "orders>bucket"), core.EdgeTypeRoutesTo, "orders", ep, ep, "bucket")
	for ends, first := range map[[2]string]core.EdgeType{{"orders", ep}: core.EdgeTypeRoutesTo, {ep, "bucket"}: core.EdgeTypeRoutesTo, {"bucket", ep}: core.EdgeTypeRoutesTo,
		{ep, "rt_private"}: core.EdgeTypeDependsOn, {ep, "sg"}: core.EdgeTypeDependsOn, {ep, "igw"}: core.EdgeTypeDependsOn} {
		resp, err := server.DeriveCanvas(server.DeriveRequest{SessionID: "s", Canvas: doc, Candidate: &server.DeriveCandidate{From: ends[0], To: ends[1]}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := resp.Options[0]; got.EdgeType != first || got.Purpose != "" || got.Recommended {
			t.Errorf("%v: the first choice is %+v, want %s", ends, got, first)
		}
		for _, c := range resp.Connections {
			if isCall := c.From == ep && c.To == "bucket" || c.To == ep; isCall != (c.Call != nil) {
				t.Errorf("%s says it is about the call %+v", c.EdgeID, c.Call)
			}
		}
	}
}

// gapOf is the reason an arrow has no answer, when the design is what lacks something.
func gapOf(t *testing.T, r core.DesignCheck, edge string) string {
	t.Helper()
	c := checkedIn(t, r, edge)
	if c.Status != core.HopCouldNotCheck || c.Gap == nil || c.Gap.Kind != core.GapDesign {
		t.Fatalf("%s: %s", edge, asJSON(t, c))
	}
	return c.Gap.Reason
}

// noneIsMisplaced checks that no endpoint is said to stand in front of the wrong service.
func noneIsMisplaced(t *testing.T, doc core.CanvasDocument) {
	t.Helper()
	problems, _ := problemsIn(t, doc)
	for _, p := range problems {
		if p.Code == "endpoint_service" {
			t.Errorf("a fault that is none: %s", asJSON(t, p))
		}
	}
}

// A service that stands on both sides of an endpoint does not send to itself through it.
func TestAServiceOnBothSidesOfAnEndpoint_IsNoCall(t *testing.T) {
	base, ep := addEndpoint(t, with(smallNetwork(), core.EdgeTypeReadsWrites, "orders", "bucket"), "aws_s3_bucket", "orders>bucket")
	base = withoutArrow(base, "orders>bucket")
	into, out := "No traffic is drawn from "+ep+" to a service other than orders. Draw an arrow from it to the service this traffic goes to.",
		"No traffic is drawn from a service other than orders to "+ep+". Draw an arrow to it from the service this traffic comes from."

	loop := with(base, core.EdgeTypeRoutesTo, "orders", ep, ep, "orders")
	r := drawnTest(t, loop)
	if a, b := gapOf(t, r, "orders>"+ep), gapOf(t, r, ep+">orders"); a != into || b != out {
		t.Errorf("only the loop: %q and %q", a, b)
	}
	noneIsMisplaced(t, loop)

	// The answer drawn back is no reason to doubt the call.
	answered := with(base, core.EdgeTypeRoutesTo, "orders", ep, ep, "bucket", ep, "orders")
	r = drawnTest(t, answered)
	for _, id := range []string{"orders>" + ep, ep + ">bucket"} {
		if c := checkedIn(t, r, id); c.Status != core.HopWorks || c.Call == nil || c.Call.To != "bucket" {
			t.Errorf("with the answer drawn back, %s: %s", id, asJSON(t, c))
		}
	}
	if got := gapOf(t, r, ep+">orders"); got != out {
		t.Errorf("the arrow back: %q", got)
	}
	noneIsMisplaced(t, answered)

	// Drawn both ways in full, it is two calls.
	r = drawnTest(t, with(answered, core.EdgeTypeRoutesTo, "bucket", ep))
	for _, id := range []string{"orders>" + ep, ep + ">bucket", "bucket>" + ep, ep + ">orders"} {
		if c := checkedIn(t, r, id); c.Status != core.HopWorks {
			t.Errorf("both ways, %s: %s", id, asJSON(t, c))
		}
	}
}

// Two endpoints in a row are no way to a service. What is said about them has to be true of the drawing.
func TestTwoEndpointsInARow_SayWhichArrowIsMissing(t *testing.T) {
	base, near := addEndpoint(t, with(smallNetwork(), core.EdgeTypeReadsWrites, "orders", "bucket"), "aws_s3_bucket", "orders>bucket")
	base = withoutArrow(base, "orders>bucket")
	base.Nodes = append(base.Nodes, core.CanvasNode{ID: "far", Type: core.NodeTypeNetworkBoundary, Label: "S3, far", Capability: map[string]string{}, ServiceID: "aws_vpc_endpoint", ServiceSettings: map[string]string{"service_name": "s3", "vpc_endpoint_type": "Gateway"}})
	r := drawnTest(t, with(base, core.EdgeTypeRoutesTo, "orders", near, near, "far", "far", "bucket"))
	if got := gapOf(t, r, "orders>"+near); got != "No traffic is drawn from "+near+" to another service. Draw an arrow from it to the service this traffic goes to." {
		t.Errorf("into the first: %q", got)
	}
	if got := gapOf(t, r, "far>bucket"); got != "No traffic is drawn from another service to far. Draw an arrow to it from the service this traffic comes from." {
		t.Errorf("out of the second: %q", got)
	}
}

// Two callers, and behind the endpoint one service it is for and one it is not for: nobody knows which caller means which,
// so no call is made up. The wrong service is wrong whoever calls it.
func TestTheWrongServiceBehindAnEndpoint_DoesNotSettleWhoSendsToTheRightOne(t *testing.T) {
	base, ep := addEndpoint(t, with(smallNetwork(), core.EdgeTypeReadsWrites, "orders", "bucket"), "aws_s3_bucket", "orders>bucket")
	doc := with(withoutArrow(base, "orders>bucket"), core.EdgeTypeRoutesTo, "orders", ep, "mail", ep, ep, "bucket", ep, "queue")
	r := drawnTest(t, doc)
	want := "mail and orders go through " + ep + " to bucket and queue, and the arrows do not say which sends to which. Draw an arrow straight from each of them to the one it sends to."
	for _, id := range []string{"orders>" + ep, "mail>" + ep, ep + ">bucket"} {
		if got := gapOf(t, r, id); got != want {
			t.Errorf("%s says %q", id, got)
		}
	}
	if len(r.Paths) > 0 && slices.ContainsFunc(r.Paths, func(p core.CheckedPath) bool { return p.Status == core.HopWorks }) {
		t.Errorf("a way through that nobody drew: %+v", r.Paths)
	}
	if got := gapOf(t, r, ep+">queue"); !strings.Contains(got, "queue is Amazon SQS") {
		t.Errorf("the queue: %q", got)
	}
	problems, _ := problemsIn(t, doc)
	p := problemWith(t, problems, "endpoint_service:"+ep)
	if p.Title != "S3, private is not the way to Jobs" || p.Why != "It is a VPC endpoint for S3, and Jobs is SQS. Jobs needs an endpoint of its own." || len(p.Fixes) != 0 {
		t.Errorf("the queue: %s", asJSON(t, p))
	}

	// Told who sends to which, both have their answer.
	r = drawnTest(t, with(doc, core.EdgeTypeRoutesTo, "orders", "bucket", "mail", "queue"))
	if c := checkedIn(t, r, "orders>"+ep); c.Status != core.HopWorks || c.Call == nil || c.Call.To != "bucket" {
		t.Errorf("told, the first: %s", asJSON(t, c))
	}
	if got := gapOf(t, r, "mail>"+ep); !strings.Contains(got, "queue is Amazon SQS") {
		t.Errorf("told, the second: %q", got)
	}
}

// Whether a call takes the endpoint it is drawn through is not always known, although it works either way. Then it is not
// said that it goes past it.
func TestACallDrawnThroughAnEndpoint_ThatMayTakeAnotherWay(t *testing.T) {
	doc, ep := addEndpoint(t, with(natFor(t, smallNetwork()), core.EdgeTypeRoutesTo, "orders", "queue"), "aws_sqs_queue", "orders>queue")
	doc = with(withoutArrow(doc, "orders>queue"), core.EdgeTypeRoutesTo, "orders", ep, ep, "queue")
	drawnNode(t, &doc, "vpc").ServiceSettings = nil
	c := checkedIn(t, drawnTest(t, doc), "orders>"+ep)
	if c.Status != core.HopWorks || strings.Contains(c.Network.Reason, "does not go through") || !strings.Contains(c.Network.Reason, "Whether it goes through "+ep+" is not known: calls go to it only with DNS hostnames and DNS resolution on") {
		t.Errorf("it is %s: %s", c.Status, c.Network.Reason)
	}
	problems, _ := problemsIn(t, doc)
	p := problemWith(t, problems, "endpoint:"+ep)
	if p.Level != core.ProblemAdvice || p.Title != "1 call may go past SQS, private" || len(p.Fixes) != 1 {
		t.Fatalf("the endpoint: %s", asJSON(t, p))
	}
	if after := checkedIn(t, drawnTest(t, applied(t, doc, p.Fixes[0].Change)), "orders>"+ep); after.Status != core.HopWorks || !slices.Equal(after.Network.ServiceWay.Through, []string{ep}) {
		t.Errorf("after the repair: %s", asJSON(t, after))
	}
}

// With private DNS off no call to the usual name finds the endpoint. Somebody drew one through it, so turning it on is what
// they want, whether or not the call has another way.
func TestACallDrawnThroughAnEndpoint_ThatNoNameLeadsTo(t *testing.T) {
	doc, ep := addEndpoint(t, with(smallNetwork(), core.EdgeTypeRoutesTo, "orders", "queue"), "aws_sqs_queue", "orders>queue")
	drawnNode(t, &doc, ep).ServiceSettings["private_dns_enabled"] = "false"
	doc = with(withoutArrow(doc, "orders>queue"), core.EdgeTypeRoutesTo, "orders", ep, ep, "queue")
	problems, _ := problemsIn(t, doc)
	p := problemWith(t, problems, "endpoint:"+ep)
	if p.Level != core.ProblemMustFix || p.Title != "SQS, private stops 1 connection" || p.Why != "Private DNS is off, so calls to the usual name of SQS do not go to it." || len(p.Fixes) != 1 {
		t.Fatalf("the endpoint: %s", asJSON(t, p))
	}
	if after := checkedIn(t, drawnTest(t, applied(t, doc, p.Fixes[0].Change)), "orders>"+ep); after.Status != core.HopWorks || !slices.Equal(after.Network.ServiceWay.Through, []string{ep}) {
		t.Errorf("after the repair: %s", asJSON(t, after))
	}
}

// Another endpoint takes the call, and what stops it stands there. The one it is drawn through stops nothing.
func TestAnEndpointThatAnotherOneStandsInFor_StopsNothing(t *testing.T) {
	doc := with(smallNetwork(), core.EdgeTypeRoutesTo, "orders", "bucket")
	_, doc = plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_s3_bucket", Kind: "address", Arrow: "orders>bucket"})
	drawn := endpointsOf(doc)[0].ID
	drawnNode(t, &doc, drawn).ServiceSettings["private_dns_enabled"] = "false"
	_, doc = plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_s3_bucket", Kind: "route", Arrow: "orders>bucket"})
	i := slices.IndexFunc(endpointsOf(doc), func(n core.CanvasNode) bool { return n.ID != drawn })
	drawnNode(t, &doc, endpointsOf(doc)[i].ID).ServiceSettings["policy"] = `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"s3:GetObject","Resource":"*"}]}`
	doc = with(withoutArrow(doc, "orders>bucket"), core.EdgeTypeRoutesTo, "orders", drawn, drawn, "bucket")
	unnamed := withoutArrow(doc, "orders>sg") // what the caller lets out is not known, whichever way it takes
	unnamed.Nodes = slices.Clone(doc.Nodes)
	drawnNode(t, &unnamed, drawn).ServiceSettings = map[string]string{"vpc_endpoint_type": "Interface"}
	for name, doc := range map[string]core.CanvasDocument{"private DNS is off": doc, "it does not say what it is for": unnamed} {
		if c := checkedIn(t, drawnTest(t, doc), "orders>"+drawn); c.Status == core.HopWorks {
			t.Fatalf("%s, and nothing stops it: %s", name, asJSON(t, c))
		}
		problems, _ := problemsIn(t, doc)
		for _, p := range problems {
			if slices.Contains(p.About, drawn) && p.Level == core.ProblemMustFix {
				t.Errorf("%s: a fault of the wrong endpoint: %s", name, asJSON(t, p))
			}
		}
	}
}

// Drawn the way the data flows, the answer also says that the call goes through the endpoint.
func TestACallDrawnThroughAnEndpoint_TheWayDataFlows_SaysWhichWayItTakes(t *testing.T) {
	doc, ep := addEndpoint(t, with(smallNetwork(), core.EdgeTypeReadsWrites, "orders", "bucket"), "aws_s3_bucket", "orders>bucket")
	doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: "reader", Type: core.NodeTypeCompute, Label: "Reader", Capability: map[string]string{}, ServiceID: "aws_instance"})
	doc = with(with(withoutArrow(doc, "orders>bucket"), core.EdgeTypeContainedIn, "reader", "private_a"), core.EdgeTypeDependsOn, "reader", "sg")
	doc = with(doc, core.EdgeTypeRoutesTo, "bucket", ep, ep, "reader")
	if c := checkedIn(t, drawnTest(t, doc), "bucket>"+ep); c.Status != core.HopWorks || !strings.Contains(c.Reason, "The call goes through "+ep+".") {
		t.Errorf("it is %s: %s", c.Status, c.Reason)
	}
}

// An endpoint that does not say what it is for.
func TestAnEndpointThatDoesNotSayWhatItIsFor(t *testing.T) {
	doc := smallNetwork()
	doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: "ep", Type: core.NodeTypeNetworkBoundary, Label: "Endpoint", Capability: map[string]string{}, ServiceID: "aws_vpc_endpoint"},
		core.CanvasNode{ID: "db", Type: core.NodeTypeManagedDatabase, Label: "Orders DB", Capability: map[string]string{}, ServiceID: "aws_db_instance"})
	doc = with(doc, core.EdgeTypeRoutesTo, "orders", "ep")

	t.Run("the caller is what it could be for", func(t *testing.T) {
		doc := with(doc, core.EdgeTypeRoutesTo, "ep", "bucket")
		doc.Nodes = slices.Clone(doc.Nodes)
		drawnNode(t, &doc, "ep").ServiceSettings = map[string]string{"service_name": "lambda", "vpc_endpoint_type": "Interface", "private_dns_enabled": "true"}
		problems, _ := problemsIn(t, doc)
		if p := problemWith(t, problems, "endpoint_service:ep"); p.Title != "Endpoint is not the way to Invoices" {
			t.Errorf("an endpoint for Lambda in front of a bucket: %s", asJSON(t, p))
		}
	})
	t.Run("a call to a database does not go through one", func(t *testing.T) {
		if c := checkedIn(t, drawnTest(t, with(doc, core.EdgeTypeRoutesTo, "orders", "db")), "orders>ep"); c.Call != nil || c.Gap == nil || !strings.HasPrefix(c.Gap.Reason, "No traffic is drawn from ep") {
			t.Errorf("%s", asJSON(t, c))
		}
	})
	t.Run("what stands behind it says what it is for", func(t *testing.T) {
		doc := with(doc, core.EdgeTypeRoutesTo, "ep", "queue")
		problems, _ := problemsIn(t, doc)
		p := problemWith(t, problems, "endpoint:ep")
		if p.Level != core.ProblemMustFix || p.Title != "Endpoint stops 1 connection" || len(p.Fixes) != 1 || p.Fixes[0].Label != "Make it an endpoint for SQS" || !slices.Equal(p.Arrows, []string{"ep>queue", "orders>ep"}) {
			t.Fatalf("%s", asJSON(t, p))
		}
		if after := checkedIn(t, drawnTest(t, applied(t, doc, p.Fixes[0].Change)), "orders>ep"); after.Status != core.HopWorks || !slices.Equal(after.Network.ServiceWay.Through, []string{"ep"}) {
			t.Errorf("after: %s", asJSON(t, after))
		}
	})
	t.Run("a call that gets there anyhow is not stopped", func(t *testing.T) {
		doc := with(with(natFor(t, doc), core.EdgeTypeRoutesTo, "ep", "bucket"), core.EdgeTypeDependsOn, "ep", "rt_private")
		drawnNode(t, &doc, "ep").ServiceSettings = map[string]string{"vpc_endpoint_type": "Gateway"}
		problems, _ := problemsIn(t, doc)
		p := problemWith(t, problems, "endpoint:ep")
		if p.Level != core.ProblemAdvice || p.Title != "Endpoint is not finished" || len(p.Fixes) != 1 || !slices.Equal(p.Arrows, []string{"ep>bucket", "orders>ep"}) {
			t.Fatalf("%s", asJSON(t, p))
		}
	})
	t.Run("two kinds of service behind it do not", func(t *testing.T) {
		problems, _ := problemsIn(t, with(doc, core.EdgeTypeRoutesTo, "ep", "queue", "ep", "bucket"))
		if p := problemWith(t, problems, "endpoint:ep"); len(p.Fixes) != 0 {
			t.Errorf("a guess: %s", asJSON(t, p))
		}
	})
}

// An endpoint serves the VPC it stands in. A call from another one goes past it, and what that call lacks is said.
func TestACallDrawnThroughAnEndpointOfAnotherVPC(t *testing.T) {
	far := func(doc core.CanvasDocument) core.CanvasDocument {
		doc.Nodes = append(slices.Clone(doc.Nodes), core.CanvasNode{ID: "tools", Type: core.NodeTypeNetworkBoundary, Label: "Tools VPC", Capability: map[string]string{}, ServiceID: "aws_vpc", CIDRBlock: "10.9.0.0/16", ServiceSettings: map[string]string{"enable_dns_hostnames": "true", "enable_dns_support": "true"}},
			core.CanvasNode{ID: "tools_a", Type: core.NodeTypeNetworkBoundary, Label: "Tools A", Capability: map[string]string{}, ServiceID: "aws_subnet", CIDRBlock: "10.9.1.0/24", AvailabilityZone: "eu-west-1a"},
			core.CanvasNode{ID: "ep", Type: core.NodeTypeNetworkBoundary, Label: "SQS, private", Capability: map[string]string{}, ServiceID: "aws_vpc_endpoint", ServiceSettings: map[string]string{"service_name": "sqs", "vpc_endpoint_type": "Interface", "private_dns_enabled": "true"}})
		doc = with(doc, core.EdgeTypeContainedIn, "tools_a", "tools", "ep", "tools_a")
		return with(with(doc, core.EdgeTypeDependsOn, "ep", "sg"), core.EdgeTypeRoutesTo, "orders", "ep", "ep", "queue")
	}
	if c := checkedIn(t, drawnTest(t, far(natFor(t, smallNetwork()))), "orders>ep"); c.Status != core.HopWorks || !strings.HasSuffix(c.Network.Reason, "The call does not go through ep, which is in another VPC") {
		t.Errorf("past it: %s", asJSON(t, c))
	}

	doc := far(smallNetwork())
	if c := checkedIn(t, drawnTest(t, doc), "orders>ep"); c.Status == core.HopWorks || c.Network.ServiceWay.Answer != core.NetworkBlocked {
		t.Fatalf("with no other way: %s", asJSON(t, c))
	}
	problems, _ := problemsIn(t, doc)
	i := slices.IndexFunc(problems, func(p core.DesignProblem) bool { return p.Code == "no_way_out" })
	if i < 0 || len(problems[i].Fixes) == 0 {
		t.Fatalf("a call that finds no way, and nothing to press: %s", asJSON(t, problems))
	}
	for _, f := range problems[i].Fixes {
		if c := checkedIn(t, drawnTest(t, applied(t, doc, f.Change)), "orders>ep"); c.Status != core.HopWorks {
			t.Errorf("after %q: %s", f.Label, asJSON(t, c))
		}
	}
}
