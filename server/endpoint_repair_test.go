package server_test

import (
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/server"
)

// drawnEndpoint is what the server says about one endpoint of a design.
func drawnEndpoint(t *testing.T, doc core.CanvasDocument, id string) server.DrawnEndpoint {
	t.Helper()
	derived, err := server.DeriveCanvas(server.DeriveRequest{Canvas: doc}, nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(derived.Endpoints, func(e server.DrawnEndpoint) bool { return e.NodeID == id })
	if i < 0 {
		t.Fatalf("%s is not among %+v", id, derived.Endpoints)
	}
	return derived.Endpoints[i]
}

// One thing at a time goes wrong with an endpoint that worked. It says what, on its card, before anybody tests, and
// where one press can put it right that press does.
func TestDrawnEndpoint_SaysWhatIsWrongAndPutsItRight(t *testing.T) {
	settings := func(id, key, value string) func(*testing.T, *core.CanvasDocument) {
		return func(t *testing.T, d *core.CanvasDocument) { drawnNode(t, d, id).ServiceSettings[key] = value }
	}
	drop := func(d *core.CanvasDocument, kind core.EdgeType, from string) {
		d.Edges = slices.DeleteFunc(d.Edges, func(e core.CanvasEdge) bool { return e.Type == kind && e.From == from })
	}
	otherVPC := func(d *core.CanvasDocument) {
		d.Nodes = append(d.Nodes, core.CanvasNode{ID: "far", Type: core.NodeTypeNetworkBoundary, Label: "Far VPC", ServiceID: "aws_vpc", ServiceSettings: map[string]string{"enable_dns_support": "true", "enable_dns_hostnames": "true"}})
	}
	const bucket, queue = "aws_s3_bucket", "aws_sqs_queue"
	const allowNothing = `{"Statement":[{"Effect":"Deny","Principal":"*","Action":"*","Resource":"*"}]}`
	for _, c := range []struct {
		name    string
		service string
		wrong   func(*testing.T, *core.CanvasDocument)
		says    string
		refused bool
		fix     string // the button; empty when nothing Preflight can press puts it right
		done    string // what it says it did
		answer  core.HopStatus
	}{
		{name: "it is in another VPC than its route table", service: bucket, wrong: func(_ *testing.T, d *core.CanvasDocument) {
			otherVPC(d)
			drop(d, core.EdgeTypeContainedIn, "endpoint-1")
			link(d, core.EdgeTypeContainedIn, "endpoint-1", "far")
		}, says: "AWS refuses it: the route table Private routes is in another VPC.", refused: true, fix: "Put it right", done: "a place in Main VPC", answer: core.HopWorks},
		{name: "two subnets of one zone", service: queue, wrong: func(_ *testing.T, d *core.CanvasDocument) {
			link(d, core.EdgeTypeContainedIn, "endpoint-1", "data_a")
		}, says: "AWS refuses it: Data A and Private A are in one zone, and it can have only one subnet in each.", refused: true, fix: "Put it right", done: "one subnet per zone, without Data A", answer: core.HopWorks},
		{name: "a route table the caller does not use", service: bucket, wrong: func(_ *testing.T, d *core.CanvasDocument) {
			drop(d, core.EdgeTypeDependsOn, "endpoint-1")
			link(d, core.EdgeTypeDependsOn, "endpoint-1", "rt_public")
		}, says: "It is not in the route table of Private A, where Orders calls S3 from.", fix: "Put it right", done: "the route table Private routes", answer: core.HopWorks},
		{name: "everything about it is in another VPC", service: bucket, wrong: func(_ *testing.T, d *core.CanvasDocument) {
			otherVPC(d)
			d.Nodes = append(d.Nodes, core.CanvasNode{ID: "far_routes", Type: core.NodeTypeNetworkBoundary, Label: "Far routes", ServiceID: "aws_route_table"})
			drop(d, core.EdgeTypeContainedIn, "endpoint-1")
			drop(d, core.EdgeTypeDependsOn, "endpoint-1")
			link(d, core.EdgeTypeContainedIn, "endpoint-1", "far", "far_routes", "far")
			link(d, core.EdgeTypeDependsOn, "endpoint-1", "far_routes")
		}, says: "Orders calls S3 from another VPC, and calls from there do not go through it."},
		{name: "names are off in the VPC", service: queue, wrong: settings("vpc", "enable_dns_hostnames", "false"),
			says: "Main VPC does not have the DNS settings on that calls need to find it.", fix: "Put it right", done: "the DNS settings of Main VPC", answer: core.HopWorks},
		{name: "no security group", service: queue, wrong: func(_ *testing.T, d *core.CanvasDocument) { drop(d, core.EdgeTypeDependsOn, "endpoint-1") },
			says: "It has no security group yet, so what it lets in is not known.", fix: "Fill in the rest", done: "a security group that lets Main VPC in on port 443", answer: core.HopWorks},
		{name: "a security group that lets nobody in", service: queue, wrong: func(t *testing.T, d *core.CanvasDocument) {
			drawnNode(t, d, "endpoint-rules-1").SecurityGroupRules[0].FromPort, drawnNode(t, d, "endpoint-rules-1").SecurityGroupRules[0].ToPort = 5432, 5432
		}, says: "Its security group does not let Orders in on port 443.", fix: "Put it right", done: "a way in on port 443 in VPC endpoint rules", answer: core.HopWorks},
		{name: "private DNS is off", service: queue, wrong: settings("endpoint-1", "private_dns_enabled", "false"),
			says: "Private DNS is off, so calls to the usual name of SQS do not go to it."},
		{name: "a policy that lets nothing through", service: bucket, wrong: settings("endpoint-1", "policy", allowNothing), says: "Its policy lets nothing through."},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc := smallNetwork()
			drawnNode(t, &doc, "vpc").ServiceSettings = map[string]string{}
			call := "orders>queue"
			if c.service == bucket {
				call = "orders>bucket"
				link(&doc, core.EdgeTypeReadsWrites, "orders", "bucket")
			} else {
				link(&doc, core.EdgeTypeRoutesTo, "orders", "queue")
			}
			_, doc = plan(t, server.EndpointPlanRequest{Canvas: doc, Service: c.service})
			if a := answerOf(t, doc, call); a.Status != core.HopWorks {
				t.Fatalf("before: %s", a.Reason)
			}
			c.wrong(t, &doc)
			if a := answerOf(t, doc, call); a.Status == core.HopWorks {
				t.Fatalf("it still says it works: %s", a.Reason)
			}
			e := drawnEndpoint(t, doc, "endpoint-1")
			if e.Says != c.says || e.Refused != c.refused || e.Fix != c.fix || e.Unfinished != (c.fix == "Fill in the rest") {
				t.Fatalf("got %+v, want %q", e, c.says)
			}
			if c.fix == "" {
				return
			}
			got, after := plan(t, server.EndpointPlanRequest{Canvas: doc, Service: c.service, Kind: e.Kind, Name: e.Name, Endpoint: "endpoint-1"})
			if !strings.Contains(got.Fills, c.done) {
				t.Errorf("it says it filled in %q, want %q", got.Fills, c.done)
			}
			if a := answerOf(t, after, call); a.Status != c.answer {
				t.Errorf("after: %s: %s", a.Status, a.Reason)
			}
			if e := drawnEndpoint(t, after, "endpoint-1"); e.Says != "Orders uses it." || e.Fix != "" || e.Refused || e.Unfinished {
				t.Errorf("after: %+v", e)
			}
		})
	}
}

// An endpoint nothing uses yet says what to draw, because "nothing uses it" by itself leaves a person with a card and
// no idea what to do with it.
func TestDrawnEndpoint_SaysWhatToDrawWhenNothingCallsTheService(t *testing.T) {
	doc := smallNetwork()
	_, doc = plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_s3_bucket"})
	if e := drawnEndpoint(t, doc, "endpoint-1"); e.Says != "Nothing uses it yet. Draw an arrow from a service in this VPC to Invoices." || e.Fix != "" {
		t.Errorf("with the bucket drawn: %+v", e)
	}
	doc.Nodes = slices.DeleteFunc(doc.Nodes, func(n core.CanvasNode) bool { return n.ID == "bucket" })
	if e := drawnEndpoint(t, doc, "endpoint-1"); e.Says != "Nothing uses it yet. Add Amazon S3 to the drawing, and an arrow to it from a service in this VPC." || e.Fix != "" {
		t.Errorf("without a bucket: %+v", e)
	}
}

// Two endpoints for the same calls. AWS makes only one of them, and somebody has to say which goes.
func TestDrawnEndpoint_SaysWhenAnotherTakesTheSameCalls(t *testing.T) {
	for _, c := range []struct{ service, first, second string }{
		{"aws_s3_bucket", "S3, private", "Copy"},
		{"aws_sqs_queue", "SQS, private", "Copy"},
	} {
		doc := smallNetwork()
		_, doc = plan(t, server.EndpointPlanRequest{Canvas: doc, Service: c.service})
		copied := *drawnNode(t, &doc, "endpoint-1")
		copied.ID, copied.Label = "copy", c.second
		doc.Nodes = append(doc.Nodes, copied)
		for _, e := range slices.Clone(doc.Edges) {
			if e.From == "endpoint-1" {
				link(&doc, e.Type, "copy", e.To)
			}
		}
		for id, other := range map[string]string{"endpoint-1": c.second, "copy": c.first} {
			if e := drawnEndpoint(t, doc, id); !e.Refused || e.Fix != "" || e.Says != other+" takes the same calls, and AWS allows only one of them. Delete one." {
				t.Errorf("%s: %s: %+v", c.service, id, e)
			}
		}
	}
}

// Pulling an image also reads from S3, so one press brings both, and the call then works.
func TestPlanEndpoint_BringsWhatTheServiceAlsoNeeds(t *testing.T) {
	doc := smallNetwork()
	doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: "images", Type: core.NodeTypeObjectStore, Label: "Images", ServiceID: "aws_ecr_repository"})
	link(&doc, core.EdgeTypeReadsWrites, "orders", "images")
	got, after := plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_ecr_repository", Arrow: "orders>images"})
	var labels []string
	for _, n := range endpointsOf(after) {
		labels = append(labels, n.Label)
	}
	if !slices.Equal(labels, []string{"ECR (ecr.api), private", "ECR (ecr.dkr), private", "S3, private"}) {
		t.Fatalf("endpoints: %q", labels)
	}
	// The reason is read before it is pressed. The line afterwards only says what came.
	const brings, why = " and a gateway endpoint for S3 in the route table Private routes", ": pulling an image also reads its layers from Amazon S3, which needs a way of its own"
	if !strings.HasSuffix(got.Fills, brings+why) || len(got.Notes) != 0 || !strings.HasPrefix(got.Says, "2 VPC endpoints for ECR added to Main VPC.") || !strings.HasSuffix(got.Says, brings+".") {
		t.Errorf("it says %q, %q, %q", got.Says, got.Fills, got.Notes)
	}
	if a := answerOf(t, after, "orders>images"); a.Status != core.HopWorks {
		t.Errorf("after: %s: %s", a.Status, a.Reason)
	}
	if derived, err := server.DeriveCanvas(server.DeriveRequest{Canvas: after}, nil); err != nil || len(derived.PrivateWays) != 1 || derived.PrivateWays[0].Says != "Calls from Orders to ECR go through the VPC endpoints: ECR (ecr.api), private; ECR (ecr.dkr), private; S3, private." {
		t.Errorf("the arrow: %+v, %v", derived.PrivateWays, err)
	}
	for _, n := range endpointsOf(after) {
		if e := drawnEndpoint(t, after, n.ID); e.Says != "Orders uses it." {
			t.Errorf("%s: %+v", n.Label, e)
		}
	}
	if again, _ := plan(t, server.EndpointPlanRequest{Canvas: after, Service: "aws_ecr_repository"}); !again.Change.Empty() || len(again.Notes) != 0 {
		t.Errorf("asking again: %+v", again)
	}

	// Without the one for S3 the endpoints for ECR say what is missing, and one press brings it.
	s3 := endpointsOf(after)[2].ID
	after.Nodes = slices.DeleteFunc(after.Nodes, func(n core.CanvasNode) bool { return n.ID == s3 })
	after.Edges = slices.DeleteFunc(after.Edges, func(e core.CanvasEdge) bool { return e.From == s3 })
	e := drawnEndpoint(t, after, endpointsOf(after)[0].ID)
	if e.Says != "It is not enough by itself: pulling an image also reads its layers from Amazon S3, which needs a way of its own." || e.Fix != "Fill in the rest" || !e.Unfinished {
		t.Errorf("without S3: %+v", e)
	}
	_, after = plan(t, server.EndpointPlanRequest{Canvas: after, Service: e.Service, Kind: e.Kind, Name: e.Name, Endpoint: e.NodeID})
	if a := answerOf(t, after, "orders>images"); a.Status != core.HopWorks {
		t.Errorf("after the press: %s: %s", a.Status, a.Reason)
	}

	// The caller's security group may let nothing out, or only to the VPC. S3 is outside it.
	for _, rule := range []core.CanvasSecurityGroupRule{{Direction: "egress", Protocol: "tcp", FromPort: 5432, ToPort: 5432, CIDRBlocks: []string{"10.0.0.0/16"}}, {Direction: "egress", Protocol: "tcp", FromPort: 443, ToPort: 443, CIDRBlocks: []string{"10.0.0.0/16"}}} {
		drawnNode(t, &doc, "sg").SecurityGroupRules = []core.CanvasSecurityGroupRule{rule}
		got, after := plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_ecr_repository"})
		if a := answerOf(t, after, "orders>images"); a.Status != core.HopWorks || !strings.Contains(got.Fills, "a way out on port 443 in App rules") {
			t.Errorf("%+v: %s: %s; filled in %q", rule, a.Status, a.Reason, got.Fills)
		}
	}
}

// Two endpoints of one service are two parts of a drawing, so they have two names.
func TestPlanEndpoint_GivesEachItsOwnName(t *testing.T) {
	doc := smallNetwork()
	_, doc = plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_s3_bucket"})
	_, doc = plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_s3_bucket", Kind: "address"})
	ends := endpointsOf(doc)
	if len(ends) != 2 || ends[0].Label != "S3, private" || ends[1].Label != "S3, private 2" {
		t.Fatalf("got %+v", ends)
	}
	_, doc = plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_sqs_queue", Endpoint: ends[1].ID})
	if l := drawnNode(t, &doc, ends[1].ID).Label; l != "SQS, private" {
		t.Errorf("a name Preflight gave does not follow the service: %q", l)
	}
}
