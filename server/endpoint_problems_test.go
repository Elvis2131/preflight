package server_test

import (
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/server"
)

func problemsIn(t *testing.T, doc core.CanvasDocument) ([]core.DesignProblem, *core.DesignFix) {
	t.Helper()
	got := deriveOK(t, server.DeriveRequest{Canvas: doc, Workload: &core.Workload{Regions: []string{"eu-west-1"}}}, nil)
	return got.Problems, got.FixAll
}

func problemWith(t *testing.T, problems []core.DesignProblem, id string) core.DesignProblem {
	t.Helper()
	i := slices.IndexFunc(problems, func(p core.DesignProblem) bool { return p.ID == id })
	if i < 0 {
		t.Fatalf("%s is not among %v", id, titles(problems))
	}
	return problems[i]
}

// A call that finds no way out can go through a private endpoint as well as through a gateway. Both are offered with the
// problem, and each works.
func TestProblems_ACallWithNoWayOutCanGoThroughAnEndpoint(t *testing.T) {
	for _, c := range []struct {
		name    string
		change  func(*core.CanvasDocument)
		problem string
		arrows  []string
		offers  []string
	}{
		{name: "no gateway yet: the endpoint first, it is enough", change: func(d *core.CanvasDocument) { link(d, core.EdgeTypeReadsWrites, "orders", "bucket") },
			problem: "no_way_out:private_a", arrows: []string{"orders>bucket"}, offers: []string{"Reach S3 privately", "Add a NAT gateway for Private A"}},
		{name: "there is a gateway: the way everything else goes first", change: func(d *core.CanvasDocument) {
			d.Nodes = append(d.Nodes, core.CanvasNode{ID: "nat", Type: core.NodeTypeNetworkBoundary, Label: "NAT gateway A", Capability: map[string]string{}, ServiceID: "aws_nat_gateway"})
			link(d, core.EdgeTypeContainedIn, "nat", "public_a")
			link(d, core.EdgeTypeRoutesTo, "orders", "queue")
		}, problem: "no_way_out:private_a", arrows: []string{"orders>queue"}, offers: []string{"Send it through NAT gateway A", "Reach SQS privately"}},
		{name: "several services: one gateway serves them all", change: func(d *core.CanvasDocument) {
			link(d, core.EdgeTypeReadsWrites, "orders", "bucket")
			link(d, core.EdgeTypeRoutesTo, "orders", "queue")
		}, problem: "no_way_out:private_a", arrows: []string{"orders>bucket", "orders>queue"}, offers: []string{"Add a NAT gateway for Private A", "Reach S3 and SQS privately"}},
		{name: "an endpoint for another service is no way out", change: func(d *core.CanvasDocument) {
			_, *d = plan(t, server.EndpointPlanRequest{Canvas: *d, Service: "aws_s3_bucket"})
			link(d, core.EdgeTypeRoutesTo, "mail", "queue")
		}, problem: "no_way_out:private_b", arrows: []string{"mail>queue"}, offers: []string{"Reach SQS privately", "Add a NAT gateway for Private B"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc := smallNetwork()
			c.change(&doc)
			problems, all := problemsIn(t, doc)
			p := problemWith(t, problems, c.problem)
			if !slices.Equal(p.Arrows, c.arrows) || !slices.Equal(labels(p), c.offers) || p.Level != core.ProblemMustFix {
				t.Fatalf("got %v for %v, want %v for %v", labels(p), p.Arrows, c.offers, c.arrows)
			}
			for _, f := range append(p.Fixes, *all) {
				after := applied(t, doc, f.Change)
				for _, arrow := range c.arrows {
					if a := answerOf(t, after, arrow); a.Status != core.HopWorks {
						t.Errorf("after %q %s is %s: %s", f.Label, arrow, a.Status, a.Reason)
					}
				}
				if left, _ := problemsIn(t, after); len(mustFix(left)) > 0 {
					t.Errorf("after %q there is still %v", f.Label, titles(mustFix(left)))
				}
			}
		})
	}
}

// Two subnets without a way out are two problems that one endpoint solves. "Fix all" does not add a gateway as well.
func TestProblems_OneEndpointSolvesItForEverySubnet(t *testing.T) {
	doc := smallNetwork()
	link(&doc, core.EdgeTypeReadsWrites, "orders", "bucket", "mail", "bucket")
	problems, all := problemsIn(t, doc)
	if len(mustFix(problems)) != 2 || all == nil {
		t.Fatalf("got %v and %v", titles(problems), all)
	}
	for _, n := range all.Change.AddNodes {
		if n.ServiceID == "aws_nat_gateway" {
			t.Errorf("it also adds %s", n.Label)
		}
	}
	if n := len(endpointsOf(applied(t, doc, all.Change))); n != 1 {
		t.Errorf("%d endpoints, want 1", n)
	}
}

// What is wrong with a drawn endpoint is one of the problems of the design, with the repair its settings offer.
func TestProblems_IncludeAnEndpointThatDoesNotDoItsJob(t *testing.T) {
	withQueue := func(t *testing.T) core.CanvasDocument {
		doc := smallNetwork()
		link(&doc, core.EdgeTypeRoutesTo, "orders", "queue")
		_, doc = plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_sqs_queue"})
		return doc
	}
	const id = "endpoint:endpoint-1"
	for _, c := range []struct {
		name          string
		wrong         func(*testing.T, *core.CanvasDocument)
		level         core.ProblemLevel
		title, why    string
		arrows, offer []string
	}{
		{name: "the provider refuses it", wrong: func(_ *testing.T, d *core.CanvasDocument) { link(d, core.EdgeTypeContainedIn, "endpoint-1", "data_a") },
			level: core.ProblemMustFix, title: "AWS refuses SQS, private", why: "Data A and Private A are in one zone, and it can have only one subnet in each.", arrows: []string{"orders>queue"}, offer: []string{"Put it right"}},
		{name: "its rules stop the call", wrong: func(t *testing.T, d *core.CanvasDocument) {
			r := &drawnNode(t, d, "endpoint-rules-1").SecurityGroupRules[0]
			r.FromPort, r.ToPort = 5432, 5432
		}, level: core.ProblemMustFix, title: "SQS, private stops 1 connection", why: "Its security group does not let Orders in on port 443.", arrows: []string{"orders>queue"}, offer: []string{"Put it right"}},
		{name: "nobody calls it and it has no subnet", wrong: func(_ *testing.T, d *core.CanvasDocument) {
			d.Edges = slices.DeleteFunc(d.Edges, func(e core.CanvasEdge) bool {
				return e.ID == "orders>queue" || (e.Type == core.EdgeTypeContainedIn && e.From == "endpoint-1")
			})
		}, level: core.ProblemAdvice, title: "SQS, private is not finished", why: "It is in no subnet yet, so it has no address.", arrows: []string{}, offer: []string{"Fill in the rest"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc := withQueue(t)
			if p, _ := problemsIn(t, doc); len(p) > 0 {
				t.Fatalf("before: %v", titles(p))
			}
			c.wrong(t, &doc)
			problems, _ := problemsIn(t, doc)
			p := problemWith(t, problems, id)
			if p.Level != c.level || p.Title != c.title || p.Why != c.why || !slices.Equal(p.Arrows, c.arrows) || !slices.Equal(labels(p), c.offer) {
				t.Fatalf("got %+v", p)
			}
			after := applied(t, doc, p.Fixes[0].Change)
			if left, _ := problemsIn(t, after); len(left) > 0 {
				t.Errorf("after it: %v", titles(left))
			}
			if !strings.HasPrefix(p.Fixes[0].Says, "VPC endpoint for SQS in Main VPC changed.") {
				t.Errorf("it says %q", p.Fixes[0].Says)
			}
		})
	}
}

// Which of two endpoints goes is for a person to say, so there is no button, and nothing claims to fix all.
func TestProblems_TwoEndpointsForTheSameCallsNeedAPerson(t *testing.T) {
	doc := smallNetwork()
	_, doc = plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_s3_bucket"})
	copied := *drawnNode(t, &doc, "endpoint-1")
	copied.ID, copied.Label = "copy", "Copy"
	doc.Nodes = append(doc.Nodes, copied)
	for _, e := range slices.Clone(doc.Edges) {
		if e.From == "endpoint-1" {
			link(&doc, e.Type, "copy", e.To)
		}
	}
	problems, all := problemsIn(t, doc)
	if p := problemWith(t, problems, "endpoint:endpoint-1"); len(p.Fixes) > 0 || all != nil || p.Level != core.ProblemMustFix || !strings.Contains(p.Why, "Delete one.") {
		t.Errorf("got %+v, all: %v", p, all)
	}
}
