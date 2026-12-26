package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/server"
)

// smallNetwork has one VPC in two zones, each with a public, a private and a database subnet, and a function in each
// private one. The functions may send anything out. Nothing leads out of the private subnets.
func smallNetwork() core.CanvasDocument {
	part := func(id, label, service string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: core.NodeTypeNetworkBoundary, Label: label, Capability: map[string]string{}, ServiceID: service}
	}
	subnet := func(id, label, zone, cidr string) core.CanvasNode {
		n := part(id, label, "aws_subnet")
		n.AvailabilityZone, n.CIDRBlock = zone, cidr
		return n
	}
	function := func(id, label string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: core.NodeTypeCompute, Label: label, ServiceID: "aws_lambda_function", ServiceSettings: map[string]string{"vpc_attached": "true"}}
	}
	vpc, open, table := part("vpc", "Main VPC", "aws_vpc"), part("sg", "App rules", "aws_security_group"), part("rt_public", "Public routes", "aws_route_table")
	vpc.CIDRBlock = "10.0.0.0/16"
	open.SecurityGroupRules = []core.CanvasSecurityGroupRule{{Direction: "egress", Protocol: "-1", CIDRBlocks: []string{"0.0.0.0/0"}}}
	table.Routes = []core.CanvasRoute{{DestinationCIDR: "0.0.0.0/0", Target: "igw"}}
	doc := core.CanvasDocument{Nodes: []core.CanvasNode{vpc, open, table, part("rt_private", "Private routes", "aws_route_table"), part("igw", "Internet gateway", "aws_internet_gateway"),
		subnet("public_a", "Public A", "eu-west-1a", "10.0.0.0/24"), subnet("private_a", "Private A", "eu-west-1a", "10.0.1.0/24"), subnet("data_a", "Data A", "eu-west-1a", "10.0.2.0/24"),
		subnet("public_b", "Public B", "eu-west-1b", "10.0.3.0/24"), subnet("data_b", "Data B", "eu-west-1b", "10.0.4.0/24"), subnet("private_b", "Private B", "eu-west-1b", "10.0.5.0/24"),
		function("orders", "Orders"), function("mail", "Mail"),
		{ID: "bucket", Type: core.NodeTypeObjectStore, Label: "Invoices", ServiceID: "aws_s3_bucket"}, {ID: "queue", Type: core.NodeTypeQueueStream, Label: "Jobs", ServiceID: "aws_sqs_queue"},
		{ID: "table", Type: core.NodeTypeManagedDatabase, Label: "Orders table", ServiceID: "aws_dynamodb_table"},
	}}
	link(&doc, core.EdgeTypeContainedIn, "igw", "vpc", "public_a", "vpc", "private_a", "vpc", "data_a", "vpc", "public_b", "vpc", "data_b", "vpc", "private_b", "vpc", "orders", "private_a", "mail", "private_b")
	link(&doc, core.EdgeTypeDependsOn, "public_a", "rt_public", "public_b", "rt_public", "private_a", "rt_private", "private_b", "rt_private", "orders", "sg", "mail", "sg")
	return doc
}

// link adds an arrow for each pair, called "from>to".
func link(doc *core.CanvasDocument, kind core.EdgeType, ends ...string) {
	for i := 0; i < len(ends); i += 2 {
		doc.Edges = append(doc.Edges, core.CanvasEdge{ID: ends[i] + ">" + ends[i+1], Type: kind, From: ends[i], To: ends[i+1]})
	}
}

func drawnNode(t *testing.T, doc *core.CanvasDocument, id string) *core.CanvasNode {
	t.Helper()
	i := slices.IndexFunc(doc.Nodes, func(n core.CanvasNode) bool { return n.ID == id })
	if i < 0 {
		t.Fatalf("%s is not in the design", id)
	}
	return &doc.Nodes[i]
}

// applied is what the browser makes of a change.
func applied(t *testing.T, doc core.CanvasDocument, c core.CanvasChange) core.CanvasDocument {
	t.Helper()
	out := core.CanvasDocument{Nodes: slices.Clone(doc.Nodes), Edges: slices.Clone(doc.Edges)}
	for _, n := range c.ReplaceNodes {
		*drawnNode(t, &out, n.ID) = n
	}
	out.Nodes = append(out.Nodes, c.AddNodes...)
	out.Edges = append(slices.DeleteFunc(out.Edges, func(e core.CanvasEdge) bool { return slices.Contains(c.RemoveEdges, e.ID) }), c.AddEdges...)
	seen := map[string]bool{}
	for _, n := range out.Nodes {
		if seen[n.ID] {
			t.Errorf("two components are called %s", n.ID)
		}
		seen[n.ID] = true
	}
	for _, e := range out.Edges {
		if seen["edge "+e.ID] || !seen[e.From] || !seen[e.To] {
			t.Errorf("the arrow %+v is there twice, or leads nowhere", e)
		}
		seen["edge "+e.ID] = true
	}
	return out
}

func plan(t *testing.T, req server.EndpointPlanRequest) (server.EndpointPlan, core.CanvasDocument) {
	t.Helper()
	got, err := server.PlanEndpoint(req)
	if err != nil {
		t.Fatal(err)
	}
	return got, applied(t, req.Canvas, got.Change)
}

func endpointsOf(doc core.CanvasDocument) (out []core.CanvasNode) {
	for _, n := range doc.Nodes {
		if n.ServiceID == "aws_vpc_endpoint" {
			out = append(out, n)
		}
	}
	return out
}

// leads lists the labels of what a component has an arrow of this kind to.
func leads(doc core.CanvasDocument, kind core.EdgeType, from string) []string {
	out := []string{}
	for _, e := range doc.Edges {
		if e.Type == kind && e.From == from {
			for _, n := range doc.Nodes {
				if n.ID == e.To {
					out = append(out, n.Label)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

func answerOf(t *testing.T, doc core.CanvasDocument, edge string) core.CheckedConnection {
	t.Helper()
	got := tested(t, memoryStore(t), doc, workloadWith())
	for _, c := range got.Connections {
		if c.EdgeID == edge {
			return c
		}
	}
	t.Fatalf("%s was not checked: %+v", edge, got.Connections)
	return core.CheckedConnection{}
}

// From an arrow that finds no way out to one that works, with nothing else to do.
func TestPlanEndpoint_ReachesS3PrivatelyFromAnArrow(t *testing.T) {
	doc := smallNetwork()
	link(&doc, core.EdgeTypeReadsWrites, "orders", "bucket")
	if c := answerOf(t, doc, "orders>bucket"); c.Status == core.HopWorks {
		t.Fatalf("before: %+v", c)
	}
	got, after := plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_s3_bucket", Arrow: "orders>bucket"})

	ends := endpointsOf(after)
	if len(ends) != 1 || ends[0].Label != "S3, private" || !reflect.DeepEqual(ends[0].ServiceSettings, map[string]string{"service_name": "s3", "vpc_endpoint_type": "Gateway"}) {
		t.Fatalf("endpoints: %+v", ends)
	}
	if in, on := leads(after, core.EdgeTypeContainedIn, ends[0].ID), leads(after, core.EdgeTypeDependsOn, ends[0].ID); !slices.Equal(in, []string{"Main VPC"}) || !slices.Equal(on, []string{"Private routes"}) {
		t.Errorf("it is in %v and on %v", in, on)
	}
	if s := drawnNode(t, &after, "vpc").ServiceSettings; s["enable_dns_support"] != "true" || s["enable_dns_hostnames"] != "true" {
		t.Errorf("names in the VPC: %v", s)
	}
	c := answerOf(t, after, "orders>bucket")
	if c.Status != core.HopWorks || !strings.Contains(c.Reason, "through the VPC endpoint (S3, private)") {
		t.Errorf("after: %s: %s", c.Status, c.Reason)
	}
	if got.Label != "Reach S3 privately" || got.Fills != "the route table Private routes and the DNS settings of Main VPC that it needs" || got.Says != "VPC endpoint for S3 added to Main VPC. Filled in: "+got.Fills+"." || len(got.Notes) != 0 {
		t.Errorf("it says %q, %q, %q, %q", got.Label, got.Fills, got.Says, got.Notes)
	}
}

// One subnet per zone: the ones the calls start in, then one like them, not the first one drawn. A security group lets the VPC in on 443.
func TestPlanEndpoint_ReachesAQueuePrivately(t *testing.T) {
	doc := smallNetwork()
	link(&doc, core.EdgeTypeRoutesTo, "orders", "queue")
	got, after := plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_sqs_queue", Arrow: "orders>queue"})
	ends := endpointsOf(after)
	if len(ends) != 1 || !reflect.DeepEqual(ends[0].ServiceSettings, map[string]string{"service_name": "sqs", "vpc_endpoint_type": "Interface", "private_dns_enabled": "true"}) {
		t.Fatalf("endpoints: %+v", ends)
	}
	if in := leads(after, core.EdgeTypeContainedIn, ends[0].ID); !slices.Equal(in, []string{"Private A", "Private B"}) {
		t.Errorf("it is in %v", in)
	}
	on := leads(after, core.EdgeTypeDependsOn, ends[0].ID)
	if len(on) != 1 {
		t.Fatalf("it is on %v", on)
	}
	i := slices.IndexFunc(got.Change.AddNodes, func(n core.CanvasNode) bool { return n.ServiceID == "aws_security_group" })
	want := []core.CanvasSecurityGroupRule{{Direction: "ingress", Protocol: "tcp", FromPort: 443, ToPort: 443, CIDRBlocks: []string{"10.0.0.0/16"}}}
	if i < 0 || !reflect.DeepEqual(got.Change.AddNodes[i].SecurityGroupRules, want) {
		t.Errorf("the security group: %+v", got.Change.AddNodes)
	}
	if c := answerOf(t, after, "orders>queue"); c.Status != core.HopWorks || !strings.Contains(c.Reason, "through the VPC endpoint (SQS, private)") {
		t.Errorf("after: %s: %s", c.Status, c.Reason)
	}
	if want := "an address in Private A and Private B, a security group that lets Main VPC in on port 443, private DNS and the DNS settings of Main VPC that it needs"; got.Fills != want {
		t.Errorf("filled in %q, want %q", got.Fills, want)
	}

	// The next one shares the security group, and what is already right is left alone.
	doc = after
	link(&doc, core.EdgeTypeRoutesTo, "mail", "queue")
	next, after := plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_secretsmanager_secret", In: "private_b"})
	if len(next.Change.AddNodes) != 1 || len(next.Change.ReplaceNodes) != 0 {
		t.Errorf("the second one changes %+v", next.Change)
	}
	id := next.Change.AddNodes[0].ID
	if in, on := leads(after, core.EdgeTypeContainedIn, id), leads(after, core.EdgeTypeDependsOn, id); !slices.Equal(in, []string{"Private A", "Private B"}) || len(on) != 1 {
		t.Errorf("the second one is in %v and on %v", in, on)
	}
}

func TestPlanEndpoint_FitsTheDesignItFinds(t *testing.T) {
	without := func(doc *core.CanvasDocument, ids ...string) {
		doc.Nodes = slices.DeleteFunc(doc.Nodes, func(n core.CanvasNode) bool { return slices.Contains(ids, n.ID) })
		doc.Edges = slices.DeleteFunc(doc.Edges, func(e core.CanvasEdge) bool { return slices.Contains(ids, e.From) || slices.Contains(ids, e.To) })
	}
	for _, c := range []struct {
		name        string
		change      func(*core.CanvasDocument)
		req         server.EndpointPlanRequest
		labels      []string
		in, on      []string // of the first
		note        string   // a part of a note; empty wants none
		works       string   // an arrow that works afterwards
		fills       string   // a part of what was filled in
		notReplaced string
	}{
		{name: "from the library, in the only VPC, for the calls there are", change: func(d *core.CanvasDocument) { link(d, core.EdgeTypeReadsWrites, "orders", "table") },
			req: server.EndpointPlanRequest{Service: "aws_dynamodb_table"}, labels: []string{"DynamoDB, private"}, in: []string{"Main VPC"}, on: []string{"Private routes"}, works: "orders>table"},
		{name: "before anything calls the service: the subnets with no route to the internet", req: server.EndpointPlanRequest{Service: "aws_s3_bucket", In: "vpc"},
			change: func(d *core.CanvasDocument) {
				link(d, core.EdgeTypeDependsOn, "data_a", "rt_private", "data_b", "rt_private")
			},
			labels: []string{"S3, private"}, in: []string{"Main VPC"}, on: []string{"Private routes"}},
		{name: "a subnet without a route table gets one", change: func(d *core.CanvasDocument) {
			without(d, "rt_private")
			link(d, core.EdgeTypeReadsWrites, "orders", "bucket")
		}, req: server.EndpointPlanRequest{Service: "aws_s3_bucket", Arrow: "orders>bucket"}, labels: []string{"S3, private"}, in: []string{"Main VPC"}, on: []string{"Private A routes"}, works: "orders>bucket",
			fills: "a route table for Private A"},
		{name: "asked for in a subnet", req: server.EndpointPlanRequest{Service: "aws_s3_bucket", In: "private_b"}, labels: []string{"S3, private"}, in: []string{"Main VPC"}, on: []string{"Private routes"}},
		{name: "asked for in a subnet of its own choice", req: server.EndpointPlanRequest{Service: "aws_sqs_queue", In: "data_b"}, labels: []string{"SQS, private"}, in: []string{"Data B", "Private A"}, on: []string{"VPC endpoint rules"}},
		{name: "a service with two names gets an endpoint for each", change: func(d *core.CanvasDocument) {
			d.Nodes = append(d.Nodes, core.CanvasNode{ID: "watch", Type: core.NodeTypeExternalDependency, Label: "Metrics", ServiceID: "aws_service:cloudwatch"})
			link(d, core.EdgeTypeRoutesTo, "orders", "watch")
		}, req: server.EndpointPlanRequest{Service: "aws_service:cloudwatch"}, labels: []string{"CloudWatch (monitoring), private", "CloudWatch (logs), private"}, in: []string{"Private A", "Private B"}, on: []string{"VPC endpoint rules"}, works: "orders>watch"},
		{name: "images also need a way to S3", req: server.EndpointPlanRequest{Service: "aws_ecr_repository"}, labels: []string{"ECR (ecr.api), private", "ECR (ecr.dkr), private", "S3, private"},
			in: []string{"Private A", "Private B"}, on: []string{"VPC endpoint rules"}, fills: "a gateway endpoint for S3 in the route table Private routes: pulling an image also reads its layers from Amazon S3", change: func(d *core.CanvasDocument) {}},
		{name: "DynamoDB at an address of its own", req: server.EndpointPlanRequest{Service: "aws_dynamodb_table", Kind: "address"}, labels: []string{"DynamoDB, private"}, in: []string{"Private A", "Private B"}, on: []string{"VPC endpoint rules"},
			change: func(d *core.CanvasDocument) { without(d, "data_a", "data_b", "public_a", "public_b") }, note: "Calls to the usual name of Amazon DynamoDB do not go to it"},
		{name: "no zone is stated", change: func(d *core.CanvasDocument) {
			for i := range d.Nodes {
				d.Nodes[i].AvailabilityZone = ""
			}
			link(d, core.EdgeTypeRoutesTo, "orders", "queue")
		}, req: server.EndpointPlanRequest{Service: "aws_sqs_queue"}, labels: []string{"SQS, private"}, in: []string{"Private A"}, on: []string{"VPC endpoint rules"}, note: "which zone", works: "orders>queue"},
		{name: "no VPC", change: func(d *core.CanvasDocument) {
			*d = core.CanvasDocument{Nodes: []core.CanvasNode{*drawnNode(t, d, "orders"), *drawnNode(t, d, "bucket")}}
		}, req: server.EndpointPlanRequest{Service: "aws_s3_bucket"}, labels: []string{"S3, private"}, in: []string{}, on: []string{}, note: "no VPC"},
		{name: "a VPC without subnets", change: func(d *core.CanvasDocument) {
			*d = core.CanvasDocument{Nodes: []core.CanvasNode{*drawnNode(t, d, "vpc")}}
		},
			req: server.EndpointPlanRequest{Service: "aws_sqs_queue"}, labels: []string{"SQS, private"}, in: []string{"Main VPC"}, on: []string{"VPC endpoint rules"}, note: "no subnet"},
		{name: "a VPC whose range nobody stated", change: func(d *core.CanvasDocument) {
			drawnNode(t, d, "vpc").CIDRBlock = ""
			link(d, core.EdgeTypeRoutesTo, "orders", "queue")
		}, req: server.EndpointPlanRequest{Service: "aws_sqs_queue"}, labels: []string{"SQS, private"}, in: []string{"Private A", "Private B"}, on: []string{"VPC endpoint rules"}, works: "orders>queue"},
		{name: "the older place for the settings of a VPC says no", change: func(d *core.CanvasDocument) {
			drawnNode(t, d, "vpc").Capability = map[string]string{"enable_dns_support": "false", "failover": "x"}
			link(d, core.EdgeTypeReadsWrites, "orders", "bucket")
		}, req: server.EndpointPlanRequest{Service: "aws_s3_bucket"}, labels: []string{"S3, private"}, in: []string{"Main VPC"}, on: []string{"Private routes"}, works: "orders>bucket"},
		{name: "names are on already", change: func(d *core.CanvasDocument) {
			drawnNode(t, d, "vpc").Capability = map[string]string{"enable_dns_support": "true", "enable_dns_hostnames": "true"}
			link(d, core.EdgeTypeReadsWrites, "orders", "bucket")
		}, req: server.EndpointPlanRequest{Service: "aws_s3_bucket"}, labels: []string{"S3, private"}, in: []string{"Main VPC"}, on: []string{"Private routes"}, works: "orders>bucket", notReplaced: "vpc"},
		{name: "the caller's security group lets nothing out", change: func(d *core.CanvasDocument) {
			drawnNode(t, d, "sg").SecurityGroupRules = []core.CanvasSecurityGroupRule{{Direction: "egress", Protocol: "tcp", FromPort: 5432, ToPort: 5432, CIDRBlocks: []string{"10.0.0.0/16"}}}
			link(d, core.EdgeTypeRoutesTo, "orders", "queue")
		}, req: server.EndpointPlanRequest{Service: "aws_sqs_queue"}, labels: []string{"SQS, private"}, in: []string{"Private A", "Private B"}, on: []string{"VPC endpoint rules"}, works: "orders>queue", fills: "a way out on port 443 in App rules"},
		{name: "the security group of the endpoint before it lets only one address in", change: func(d *core.CanvasDocument) {
			d.Nodes = append(d.Nodes, core.CanvasNode{ID: "old", Type: core.NodeTypeNetworkBoundary, Label: "Old", ServiceID: "aws_vpc_endpoint", ServiceSettings: map[string]string{"service_name": "kms", "vpc_endpoint_type": "Interface", "private_dns_enabled": "true"}},
				core.CanvasNode{ID: "narrow", Type: core.NodeTypeNetworkBoundary, Label: "Narrow rules", ServiceID: "aws_security_group", SecurityGroupRules: []core.CanvasSecurityGroupRule{{Direction: "ingress", Protocol: "tcp", FromPort: 443, ToPort: 443, CIDRBlocks: []string{"10.0.4.7/32"}}}})
			link(d, core.EdgeTypeContainedIn, "old", "private_a")
			link(d, core.EdgeTypeDependsOn, "old", "narrow")
			link(d, core.EdgeTypeRoutesTo, "orders", "queue")
		}, req: server.EndpointPlanRequest{Service: "aws_sqs_queue"}, labels: []string{"Old", "SQS, private"}, in: []string{"Private A"}, on: []string{"Narrow rules"}, works: "orders>queue", fills: "a way in on port 443 in Narrow rules"},
		{name: "something else still stands in the way", change: func(d *core.CanvasDocument) {
			d.Edges = slices.DeleteFunc(d.Edges, func(e core.CanvasEdge) bool { return e.ID == "orders>sg" })
			link(d, core.EdgeTypeReadsWrites, "orders", "bucket")
		}, req: server.EndpointPlanRequest{Service: "aws_s3_bucket"}, labels: []string{"S3, private"}, in: []string{"Main VPC"}, on: []string{"Private routes"}, note: "Whether Orders reaches S3 is not settled yet"},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc := smallNetwork()
			if c.change != nil {
				c.change(&doc)
			}
			c.req.Canvas = doc
			got, after := plan(t, c.req)
			var labels []string
			for _, n := range endpointsOf(after) {
				labels = append(labels, n.Label)
			}
			if !slices.Equal(labels, c.labels) {
				t.Fatalf("got %q, want %q", labels, c.labels)
			}
			id := endpointsOf(after)[0].ID
			if in, on := leads(after, core.EdgeTypeContainedIn, id), leads(after, core.EdgeTypeDependsOn, id); !slices.Equal(in, c.in) || !slices.Equal(on, c.on) {
				t.Errorf("it is in %q and on %q, want %q and %q", in, on, c.in, c.on)
			}
			if notes := strings.Join(got.Notes, " "); (c.note == "") != (notes == "") || !strings.Contains(notes, c.note) {
				t.Errorf("notes: %q, want %q", notes, c.note)
			}
			if !strings.Contains(got.Fills, c.fills) || strings.Contains(got.Says, "vpc") || strings.Contains(got.Says, "_") {
				t.Errorf("filled in %q, and it says %q", got.Fills, got.Says)
			}
			if c.works != "" {
				if a := answerOf(t, after, c.works); a.Status != core.HopWorks {
					t.Errorf("%s: %s: %s", c.works, a.Status, a.Reason)
				}
			}
			if slices.ContainsFunc(got.Change.ReplaceNodes, func(n core.CanvasNode) bool { return n.ID == c.notReplaced }) {
				t.Errorf("%s was fine and is changed", c.notReplaced)
			}
			if vpc := slices.IndexFunc(after.Nodes, func(n core.CanvasNode) bool { return n.ID == "vpc" }); c.name == "the older place for the settings of a VPC says no" && !reflect.DeepEqual(after.Nodes[vpc].Capability, map[string]string{"failover": "x"}) {
				t.Errorf("the VPC still says it twice: %v", after.Nodes[vpc].Capability)
			}
			again, _ := plan(t, c.req)
			if !reflect.DeepEqual(got, again) {
				t.Error("the same question gets two answers")
			}
		})
	}
}

// One endpoint of each kind is enough: asking again, or from another subnet, widens the one there is.
func TestPlanEndpoint_WidensTheOneThereIs(t *testing.T) {
	doc := smallNetwork()
	other := core.CanvasNode{ID: "rt_b", Type: core.NodeTypeNetworkBoundary, Label: "Routes of B", ServiceID: "aws_route_table"}
	doc.Nodes = append(doc.Nodes, other)
	doc.Edges = slices.DeleteFunc(doc.Edges, func(e core.CanvasEdge) bool { return e.ID == "private_b>rt_private" })
	link(&doc, core.EdgeTypeDependsOn, "private_b", "rt_b")
	link(&doc, core.EdgeTypeReadsWrites, "orders", "bucket")
	_, doc = plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_s3_bucket"})
	link(&doc, core.EdgeTypeReadsWrites, "mail", "bucket")
	got, after := plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_s3_bucket", Arrow: "mail>bucket"})
	if n := len(endpointsOf(after)); n != 1 || len(got.Change.AddNodes) != 0 {
		t.Errorf("%d endpoints, %+v", n, got.Change)
	}
	if got.Says != "VPC endpoint for S3 in Main VPC changed. Filled in: the route table Routes of B." {
		t.Errorf("it says %q", got.Says)
	}
	for _, edge := range []string{"orders>bucket", "mail>bucket"} {
		if a := answerOf(t, after, edge); a.Status != core.HopWorks {
			t.Errorf("%s: %s", edge, a.Reason)
		}
	}
	if again, _ := plan(t, server.EndpointPlanRequest{Canvas: after, Service: "aws_s3_bucket", Arrow: "mail>bucket"}); !again.Change.Empty() || again.Says != "The VPC endpoint for S3 in Main VPC has everything it needs." {
		t.Errorf("asking a third time: %+v", again)
	}
}

// Changing the service or the kind of an endpoint in its settings brings what belongs to it along.
func TestPlanEndpoint_FitsAnEndpointAgain(t *testing.T) {
	doc := smallNetwork()
	link(&doc, core.EdgeTypeReadsWrites, "orders", "bucket")
	first, doc := plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_s3_bucket"})
	id := first.Change.AddNodes[0].ID

	_, asAddress := plan(t, server.EndpointPlanRequest{Canvas: doc, Endpoint: id, Service: "aws_s3_bucket", Kind: "address"})
	e := *drawnNode(t, &asAddress, id)
	if e.ServiceSettings["vpc_endpoint_type"] != "Interface" || e.ServiceSettings["private_dns_enabled"] != "true" ||
		!slices.Equal(leads(asAddress, core.EdgeTypeContainedIn, id), []string{"Private A", "Private B"}) || !slices.Equal(leads(asAddress, core.EdgeTypeDependsOn, id), []string{"VPC endpoint rules"}) {
		t.Errorf("as an address: %+v, in %v, on %v", e, leads(asAddress, core.EdgeTypeContainedIn, id), leads(asAddress, core.EdgeTypeDependsOn, id))
	}
	if a := answerOf(t, asAddress, "orders>bucket"); a.Status != core.HopWorks {
		t.Errorf("as an address: %s", a.Reason)
	}

	got, forTable := plan(t, server.EndpointPlanRequest{Canvas: doc, Endpoint: id, Service: "aws_dynamodb_table"})
	e = *drawnNode(t, &forTable, id)
	if e.Label != "DynamoDB, private" || e.ServiceSettings["service_name"] != "dynamodb" || len(got.Change.AddNodes) != 0 || !slices.Equal(leads(forTable, core.EdgeTypeDependsOn, id), []string{"Private routes"}) {
		t.Errorf("for DynamoDB: %+v, %+v", e, got.Change)
	}

	drawnNode(t, &doc, id).Label = "The door to our invoices"
	_, renamed := plan(t, server.EndpointPlanRequest{Canvas: doc, Endpoint: id, Service: "aws_dynamodb_table"})
	if e := drawnNode(t, &renamed, id); e.Label != "The door to our invoices" {
		t.Errorf("a name somebody gave became %q", e.Label)
	}
	// One of several names of a service, chosen in the settings.
	_, named := plan(t, server.EndpointPlanRequest{Canvas: doc, Endpoint: id, Service: "aws_service:cloudwatch", Name: "logs"})
	if all := endpointsOf(named); len(all) != 1 || all[0].ServiceSettings["service_name"] != "logs" {
		t.Errorf("for the logs of CloudWatch: %+v", all)
	}
}

func TestPlanEndpoint_RefusesWhatDoesNotExist(t *testing.T) {
	doc := smallNetwork()
	for _, c := range []struct {
		code string
		req  server.EndpointPlanRequest
	}{
		{"no_endpoint", server.EndpointPlanRequest{Service: "aws_db_instance"}},
		{"no_endpoint", server.EndpointPlanRequest{Service: "nothing"}},
		{"no_endpoint", server.EndpointPlanRequest{Service: "aws_sqs_queue", Kind: "route"}},
		{"no_endpoint", server.EndpointPlanRequest{Service: "aws_sqs_queue", Name: "s3"}},
		{"unknown_component", server.EndpointPlanRequest{Service: "aws_sqs_queue", In: "nowhere"}},
		{"unknown_component", server.EndpointPlanRequest{Service: "aws_sqs_queue", Arrow: "nothing"}},
		{"unknown_component", server.EndpointPlanRequest{Service: "aws_sqs_queue", Endpoint: "bucket"}},
	} {
		c.req.Canvas = doc
		_, err := server.PlanEndpoint(c.req)
		wantCode(t, err, c.code)
	}
}

// While drawing, every arrow to such a service says how the call gets there, and every endpoint what it is for.
func TestDeriveCanvas_SaysWhichCallsCanBePrivate(t *testing.T) {
	doc := smallNetwork()
	nat := core.CanvasNode{ID: "nat", Type: core.NodeTypeNetworkBoundary, Label: "NAT", ServiceID: "aws_nat_gateway"}
	doc.Nodes = append(doc.Nodes, nat, core.CanvasNode{ID: "rt_b", Type: core.NodeTypeNetworkBoundary, Label: "Routes of B", ServiceID: "aws_route_table", Routes: []core.CanvasRoute{{DestinationCIDR: "0.0.0.0/0", Target: "nat"}}})
	doc.Edges = slices.DeleteFunc(doc.Edges, func(e core.CanvasEdge) bool { return e.ID == "private_b>rt_private" })
	link(&doc, core.EdgeTypeDependsOn, "private_b", "rt_b")
	link(&doc, core.EdgeTypeContainedIn, "nat", "public_b")
	link(&doc, core.EdgeTypeReadsWrites, "orders", "bucket", "mail", "bucket", "orders", "table")
	link(&doc, core.EdgeTypeRoutesTo, "orders", "mail")
	_, doc = plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_dynamodb_table"})

	derived, err := server.DeriveCanvas(server.DeriveRequest{Canvas: doc}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ways := map[string]server.PrivateWay{}
	for _, w := range derived.PrivateWays {
		ways[w.EdgeID] = w
	}
	if len(ways) != 4 { // a function can be called privately too

		t.Fatalf("got %+v", derived.PrivateWays)
	}
	for edge, want := range map[string]struct{ state, says, service string }{
		"orders>bucket": {"no_way_out", "Orders has no way out to S3.", "aws_s3_bucket"},
		"mail>bucket":   {"instead_of_gateway", "Calls from Mail to S3 go out through NAT.", "aws_s3_bucket"},
		"orders>table":  {"in_use", "Calls from Orders to DynamoDB go through the VPC endpoint (DynamoDB, private).", "aws_dynamodb_table"},
	} {
		if w := ways[edge]; string(w.State) != want.state || w.Says != want.says || w.Service != want.service {
			t.Errorf("%s: got %+v, want %+v", edge, w, want)
		}
	}
	if len(derived.Endpoints) != 1 || derived.Endpoints[0].NodeID != ways["orders>table"].Through[0] {
		t.Fatalf("got %+v", derived.Endpoints)
	}
	if e := derived.Endpoints[0]; e.Service != "aws_dynamodb_table" || e.Name != "dynamodb" || e.Kind != "route" || e.KindName != "gateway endpoint" || e.Says != "Orders uses it." || e.Unfinished || !slices.Equal(e.UsedBy, []string{"orders"}) {
		t.Errorf("the one for DynamoDB: %+v", e)
	}
}

// An endpoint that is not finished says what comes next, one thing at a time.
func TestDeriveCanvas_SaysWhatAnEndpointLacks(t *testing.T) {
	for _, c := range []struct {
		settings map[string]string
		says     string
	}{
		{nil, "Choose which service it is for."},
		{map[string]string{"service_name": "s3"}, "Choose which kind of endpoint it is."},
		{map[string]string{"service_name": "s3", "vpc_endpoint_type": "Gateway"}, "It is in no route table yet, so no call goes to it."},
		{map[string]string{"service_name": "sqs", "vpc_endpoint_type": "Gateway"}, "There is no endpoint of this kind for this service. Choose the other kind."},
		{map[string]string{"service_name": "com.amazonaws.eu-west-1.sqs", "vpc_endpoint_type": "Interface"}, "It is in no subnet yet, so it has no address."},
	} {
		doc := smallNetwork()
		doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: "new", Type: core.NodeTypeNetworkBoundary, Label: "New", ServiceID: "aws_vpc_endpoint", ServiceSettings: c.settings})
		got, err := server.DeriveCanvas(server.DeriveRequest{Canvas: doc}, nil)
		if err != nil || len(got.Endpoints) != 1 || got.Endpoints[0].Says != c.says || !got.Endpoints[0].Unfinished {
			t.Errorf("%v: got %+v, %v, want %q", c.settings, got.Endpoints, err, c.says)
		}
	}
}

// Nobody can check what a policy lets through that is no policy. An endpoint that says so is finished all the same.
// "Shop app" has the ID of another component in it, two subnets have one name, and the VPC has none.
func TestEndpointSentences_UseTheNamesOnTheCards(t *testing.T) {
	doc := smallNetwork()
	drawnNode(t, &doc, "orders").Label = "My orders bucket"
	drawnNode(t, &doc, "bucket").Label = "orders"
	for i := range doc.Nodes {
		switch doc.Nodes[i].ServiceID {
		case "aws_subnet":
			doc.Nodes[i].Label = "Private"
		case "aws_vpc":
			doc.Nodes[i].Label = " "
		}
	}
	link(&doc, core.EdgeTypeReadsWrites, "orders", "bucket")
	derived, err := server.DeriveCanvas(server.DeriveRequest{Canvas: doc}, nil)
	if err != nil || len(derived.PrivateWays) != 1 || derived.PrivateWays[0].Says != "My orders bucket has no way out to S3." {
		t.Errorf("got %+v, %v", derived.PrivateWays, err)
	}
	got, _ := plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_sqs_queue"})
	if !strings.Contains(got.Says, "added to a part without a name. Filled in: an address in Private") {
		t.Errorf("got %q", got.Says)
	}
}

func TestDeriveCanvas_SaysWhenAPolicyCannotBeRead(t *testing.T) {
	doc := smallNetwork()
	link(&doc, core.EdgeTypeReadsWrites, "orders", "bucket")
	got, doc := plan(t, server.EndpointPlanRequest{Canvas: doc, Service: "aws_s3_bucket"})
	id := got.Change.AddNodes[0].ID
	for policy, want := range map[string]string{
		"": "", `{"Statement":[{"Effect":"Allow","Principal":"*","Action":"*","Resource":"*"}]}`: "",
		"only reads": "This is not a policy in JSON, so Preflight cannot check what it lets through.",
	} {
		drawnNode(t, &doc, id).ServiceSettings["policy"] = policy
		derived, err := server.DeriveCanvas(server.DeriveRequest{Canvas: doc}, nil)
		if err != nil || len(derived.Endpoints) != 1 || derived.Endpoints[0].PolicyProblem != want || derived.Endpoints[0].Unfinished {
			t.Errorf("%q: got %+v, %v", policy, derived.Endpoints, err)
		}
	}
}

func TestEndpointHandlers(t *testing.T) {
	rec := httptest.NewRecorder()
	server.ListEndpointServicesHandler()(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	var services []server.EndpointService
	if err := json.Unmarshal(rec.Body.Bytes(), &services); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status %d: %v", rec.Code, err)
	}
	if !slices.IsSortedFunc(services, func(a, b server.EndpointService) int {
		return strings.Compare(strings.ToLower(a.ShortName), strings.ToLower(b.ShortName))
	}) {
		t.Error("the services are not in the order people look names up in")
	}
	by := map[string]server.EndpointService{}
	for _, s := range services {
		if _, twice := by[s.Service]; twice || len(s.Kinds) == 0 || len(s.Names) == 0 {
			t.Errorf("%+v", s)
		}
		by[s.Service] = s
	}
	kinds := func(id string) (out []string) {
		for _, k := range by[id].Kinds {
			out = append(out, k.Name)
			if k.Says == "" || len(k.Sources) == 0 {
				t.Errorf("%s: %+v gives no reason", id, k)
			}
		}
		return out
	}
	for id, want := range map[string][]string{"aws_s3_bucket": {"gateway endpoint", "interface endpoint"}, "aws_dynamodb_table": {"gateway endpoint", "interface endpoint"}, "aws_sqs_queue": {"interface endpoint"}, "aws_secretsmanager_secret": {"interface endpoint"}} {
		if got := kinds(id); !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", id, got, want)
		}
	}
	if s := by["aws_s3_bucket"]; s.Name != "Amazon S3" || s.ShortName != "S3" || !strings.Contains(s.Kinds[0].Says, "does not charge") || !strings.Contains(s.Kinds[1].Says, "charges by the hour") {
		t.Errorf("S3: %+v", s)
	}
	if k := by["aws_dynamodb_table"].Kinds[1]; !strings.Contains(k.But, "usual name") {
		t.Errorf("DynamoDB, at an address: %+v", k)
	}

	body, _ := json.Marshal(server.EndpointPlanRequest{Canvas: smallNetwork(), Service: "aws_s3_bucket"})
	rec = httptest.NewRecorder()
	server.PlanEndpointHandler()(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(body))))
	var got server.EndpointPlan
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || len(got.Change.AddNodes) != 1 {
		t.Errorf("status %d: %v: %s", rec.Code, err, rec.Body)
	}
	rec = httptest.NewRecorder()
	server.PlanEndpointHandler()(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{")))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("a broken body: status %d", rec.Code)
	}
}
