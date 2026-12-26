package server_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/server"
)

// These tests use the real service records: which connections make sense, and the default ports AWS documents.

// realCanvas is a function that reads a database and a table, a bucket that sends events to it, and a database drawn
// writing to the table, which no PostgreSQL database does by itself.
func realCanvas() core.CanvasDocument {
	node := func(id string, kind core.NodeType, service string, settings map[string]string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: kind, Label: id, Capability: map[string]string{}, ServiceID: service, ServiceSettings: settings}
	}
	edge := func(from, to string, kind core.EdgeType) core.CanvasEdge {
		return core.CanvasEdge{ID: from + "-" + to, Type: kind, From: from, To: to}
	}
	balancer := node("lb", core.NodeTypeLoadBalancer, "aws_lb", nil)
	balancer.Sizing = map[string]string{"load_balancer_type": "application"}
	network := func(id, service, zone, cidr string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: core.NodeTypeNetworkBoundary, Label: id, Capability: map[string]string{}, ServiceID: service, AvailabilityZone: zone, CIDRBlock: cidr}
	}
	return core.CanvasDocument{
		Nodes: []core.CanvasNode{
			node("caller", core.NodeTypeCompute, "aws_lambda_function", nil),
			balancer,
			node("fn", core.NodeTypeCompute, "aws_lambda_function", nil),
			node("orders", core.NodeTypeManagedDatabase, "aws_db_instance", map[string]string{"engine": "postgres"}),
			node("unnamed", core.NodeTypeManagedDatabase, "aws_db_instance", nil),
			node("table", core.NodeTypeManagedDatabase, "aws_dynamodb_table", nil),
			node("uploads", core.NodeTypeObjectStore, "aws_s3_bucket", nil),
			network("vpc", "aws_vpc", "", "10.0.0.0/16"),
			network("subnet_a", "aws_subnet", "eu-west-1a", "10.0.0.0/24"),
			network("subnet_b", "aws_subnet", "eu-west-1b", "10.0.1.0/24"),
		},
		Edges: []core.CanvasEdge{
			edge("subnet_a", "vpc", core.EdgeTypeContainedIn),
			edge("subnet_b", "vpc", core.EdgeTypeContainedIn),
			edge("lb", "subnet_a", core.EdgeTypeContainedIn),
			edge("lb", "subnet_b", core.EdgeTypeContainedIn),
			edge("caller", "lb", core.EdgeTypeRoutesTo),
			edge("lb", "fn", core.EdgeTypeRoutesTo),
			edge("fn", "orders", core.EdgeTypeReadsWrites),
			edge("fn", "unnamed", core.EdgeTypeReadsWrites),
			edge("fn", "table", core.EdgeTypeReadsWrites),
			edge("uploads", "fn", core.EdgeTypeRoutesTo),
			edge("orders", "table", core.EdgeTypeReadsWrites),
			edge("table", "orders", core.EdgeTypeReadsWrites),
		},
	}
}

// withOpenPorts adds an instance that calls a database and a cache whose engines nobody states. All three are in a
// subnet and let everything in, so the port is all that is missing.
func withOpenPorts(canvas core.CanvasDocument) core.CanvasDocument {
	open := core.CanvasNode{ID: "open", Type: core.NodeTypeNetworkBoundary, Label: "open", Capability: map[string]string{}, ServiceID: "aws_security_group"}
	open.SecurityGroupRules = []core.CanvasSecurityGroupRule{{Direction: "egress", Protocol: "-1", CIDRBlocks: []string{"0.0.0.0/0"}}, {Direction: "ingress", Protocol: "tcp", FromPort: 1521, ToPort: 6379, CIDRBlocks: []string{"0.0.0.0/0"}}}
	canvas.Nodes = append(canvas.Nodes, open)
	edge := func(from, to string, kind core.EdgeType) {
		canvas.Edges = append(canvas.Edges, core.CanvasEdge{ID: from + "-" + to, Type: kind, From: from, To: to})
	}
	for id, service := range map[string]string{"app": "aws_instance", "stock": "aws_db_instance", "Cache": "aws_elasticache_replication_group"} {
		kind := map[string]core.NodeType{"app": core.NodeTypeCompute, "stock": core.NodeTypeManagedDatabase, "Cache": core.NodeTypeCache}[id]
		canvas.Nodes = append(canvas.Nodes, core.CanvasNode{ID: id, Type: kind, Label: id, Capability: map[string]string{}, ServiceID: service})
		edge(id, "subnet_a", core.EdgeTypeContainedIn)
		edge(id, "open", core.EdgeTypeDependsOn)
	}
	edge("app", "stock", core.EdgeTypeReadsWrites)
	edge("app", "Cache", core.EdgeTypeReadsWrites)
	return canvas
}

const whichStockPort = "AWS uses 5432 for PostgreSQL, 3306 for MySQL and MariaDB, 1521 for Oracle, 1433 for SQL Server and 50000 for Db2. Say which database engine stock runs"
const whichCachePort = "AWS uses 6379 for Valkey and Redis OSS and 11211 for Memcached. Say which cache engine Cache runs"

// realServices is realCanvas, assessed.
func realServices(t *testing.T, journeys ...core.DeclaredJourney) (*server.Store, string, int) {
	t.Helper()
	return assessed(t, realCanvas(), journeys...)
}

func assessed(t *testing.T, canvas core.CanvasDocument, journeys ...core.DeclaredJourney) (*server.Store, string, int) {
	t.Helper()
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	w := baseInlineWorkload(nil)
	w.Journeys = journeys
	resp, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "real", Workload: &w, Canvas: canvas})
	if err != nil {
		t.Fatal(err)
	}
	return store, "real", resp.VersionNumber
}

func onlyHop(t *testing.T, store *server.Store, sid string, v int, from, to string) server.FlowHop {
	t.Helper()
	got, err := store.FlowPaths(sid, server.FlowPathsRequest{VersionNumber: v, Start: from, End: to})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range got.Paths {
		if len(p.Hops) == 1 {
			return p.Hops[0]
		}
	}
	t.Fatalf("%s -> %s: no direct path in %+v", from, to, got.Paths)
	return server.FlowHop{}
}

func TestFlowPaths_SuggestsTheDocumentedDefaultPort(t *testing.T) {
	store, sid, v := assessed(t, withOpenPorts(realCanvas()))
	h := onlyHop(t, store, sid, v, "fn", "orders")
	if !h.NeedsPort || h.SuggestedPort != 5432 || h.SuggestedSource != core.KindAssumed || h.SuggestedFrom != "" {
		t.Errorf("a PostgreSQL database: %+v, want 5432 suggested and tagged assumed", h)
	}
	if len(h.DefaultPorts) != 1 || h.DefaultPorts[0].Protocol != "tcp" || h.DefaultPorts[0].Provenance.Kind != core.KindAssumed ||
		len(h.DefaultPorts[0].Evidence) == 0 || !strings.HasPrefix(h.DefaultPorts[0].Evidence[0].URL, "https://docs.aws.amazon.com/") {
		t.Errorf("default ports = %+v, want one, cited", h.DefaultPorts)
	}
	if h := onlyHop(t, store, sid, v, "app", "stock"); !h.NeedsPort || h.SuggestedPort != 0 || h.SuggestedSource != "" || h.PortQuestion != "Which port? "+whichStockPort+"." {
		t.Errorf("a database whose engine nobody stated: %+v, want no suggestion", h)
	}
	if h := onlyHop(t, store, sid, v, "app", "Cache"); h.PortQuestion != "Which port? "+whichCachePort+"." {
		t.Errorf("a cache whose engine nobody stated: %q", h.PortQuestion)
	}
	// Nobody knows what lets traffic out of the function, so a port would not get an answer.
	if h := onlyHop(t, store, sid, v, "fn", "unnamed"); h.NeedsPort || h.PortQuestion != "" || !strings.HasPrefix(h.NoPortReason, "a port would not settle this: ") {
		t.Errorf("a connection no port settles: %+v", h)
	}
}

func TestFlowPaths_AJourneysOwnPortWinsOverTheDefault(t *testing.T) {
	store, sid, v := realServices(t, core.DeclaredJourney{ID: "j", Name: "Orders", Criticality: "tier1", Path: []string{"fn", "orders"}, Protocol: "tcp", Port: 6000})
	if h := onlyHop(t, store, sid, v, "fn", "orders"); h.SuggestedPort != 6000 || h.SuggestedFrom != "Orders" || h.SuggestedSource != core.KindStated {
		t.Errorf("%+v, want the port the journey states", h)
	}
}

// A MySQL server on an instance copies from the database, so it calls the database. The port other traffic to that instance
// uses says nothing about it.
func TestFlowPaths_APortOfTheOtherEndIsNotSuggested(t *testing.T) {
	canvas := realCanvas()
	canvas.Nodes = append(canvas.Nodes,
		core.CanvasNode{ID: "copy", Type: core.NodeTypeCompute, Label: "copy", Capability: map[string]string{}, ServiceID: "aws_instance"},
		core.CanvasNode{ID: "shop", Type: core.NodeTypeManagedDatabase, Label: "shop", Capability: map[string]string{}, ServiceID: "aws_db_instance", ServiceSettings: map[string]string{"engine": "mysql"}})
	canvas.Edges = append(canvas.Edges,
		core.CanvasEdge{ID: "lb-copy", Type: core.EdgeTypeRoutesTo, From: "lb", To: "copy"},
		core.CanvasEdge{ID: "shop-copy", Type: core.EdgeTypeRoutesTo, From: "shop", To: "copy", Purpose: core.PurposeLogOrExport})
	store := memoryStore(t)
	got := tested(t, store, canvas, workloadWith(checkedJourney("web", "tcp", 8080, "lb", "copy")))
	h := onlyHop(t, store, "s", got.VersionNumber, "shop", "copy")
	if !h.NeedsPort || h.SuggestedPort != 3306 || h.SuggestedSource != core.KindAssumed || h.SuggestedFrom != "" {
		t.Errorf("%+v, want the default port of MySQL", h)
	}
	if h := onlyHop(t, store, "s", got.VersionNumber, "lb", "copy"); h.SuggestedPort != 8080 || h.SuggestedSource != core.KindStated {
		t.Errorf("%+v, want the port the journey states", h)
	}
	for _, c := range got.Connections {
		if c.EdgeID == "shop-copy" && (c.Port == nil || c.Port.Number != 3306 || c.Port.Source != core.PortAssumed) {
			t.Errorf("the test of the whole design used %+v: %s", c.Port, c.Reason)
		}
	}
}

// Two journeys use two ports of one instance. The path over one of those connections gets the port of its own journey,
// as the test of the whole design does.
func TestFlowPaths_AJourneyOverTheSameHopWins(t *testing.T) {
	canvas := realCanvas()
	canvas.Nodes = append(canvas.Nodes,
		core.CanvasNode{ID: "web", Type: core.NodeTypeCompute, Label: "web", Capability: map[string]string{}, ServiceID: "aws_instance"},
		core.CanvasNode{ID: "admin", Type: core.NodeTypeCompute, Label: "admin", Capability: map[string]string{}, ServiceID: "aws_instance"})
	canvas.Edges = append(canvas.Edges,
		core.CanvasEdge{ID: "lb-web", Type: core.EdgeTypeRoutesTo, From: "lb", To: "web"},
		core.CanvasEdge{ID: "admin-web", Type: core.EdgeTypeRoutesTo, From: "admin", To: "web"})
	store := memoryStore(t)
	got := tested(t, store, canvas, workloadWith(checkedJourney("shop", "tcp", 8080, "lb", "web"), checkedJourney("manage", "tcp", 9090, "admin", "web")))
	for from, want := range map[string]int{"lb": 8080, "admin": 9090} {
		if h := onlyHop(t, store, "s", got.VersionNumber, from, "web"); h.SuggestedPort != want || h.SuggestedSource != core.KindStated {
			t.Errorf("%s: %+v, want %d", from, h, want)
		}
		for _, c := range got.Connections {
			if c.From == from && c.To == "web" && (c.Port == nil || c.Port.Number != want) {
				t.Errorf("%s: the test of the whole design used %+v", from, c.Port)
			}
		}
	}
}

func TestFlowPaths_NoPortIsAskedForWhenNoneIsChecked(t *testing.T) {
	store, sid, v := realServices(t)
	for _, c := range []struct{ from, to, why string }{
		{"fn", "table", "an address the provider runs"},
		{"uploads", "fn", "the provider delivers this"},
		{"table", "orders", "the connection itself is the problem"},
	} {
		h := onlyHop(t, store, sid, v, c.from, c.to)
		if h.NeedsPort || h.NameLookup || !strings.Contains(h.NoPortReason, c.why) {
			t.Errorf("%s -> %s: %+v, want no port because %q", c.from, c.to, h, c.why)
		}
	}
}

func TestFlowCheck_UsesADefaultPortOnlyWhileSayingSo(t *testing.T) {
	store, sid, v := assessed(t, withOpenPorts(realCanvas()))
	from := "fn"
	check := func(to, protocol string, ports map[string]int) (server.FlowCheckResponse, error) {
		return store.FlowCheck(sid, server.FlowCheckRequest{VersionNumber: v, Path: []string{from, to}, Protocol: protocol, Ports: ports})
	}
	got, err := check("orders", "tcp", nil)
	if err != nil {
		t.Fatal(err)
	}
	p := got.PortSources["orders"]
	if got.Ports["orders"] != 5432 || p.Number != 5432 || p.Protocol != "tcp" || p.Source != core.KindAssumed || p.Provenance.Kind != core.KindAssumed || len(p.Evidence) == 0 {
		t.Errorf("port = %+v, want the documented default, tagged assumed and cited", p)
	}
	if got.PortsProvenance.Kind != core.KindAssumed {
		t.Errorf("ports provenance = %s, want assumed: one of them is", got.PortsProvenance.Kind)
	}
	if len(got.Assumptions) != 1 || !strings.Contains(got.Assumptions[0], "5432") || !strings.Contains(got.Assumptions[0], "default") {
		t.Errorf("assumptions = %q, want the port named", got.Assumptions)
	}

	got, err = check("orders", "tcp", map[string]int{"orders": 5432})
	if err != nil {
		t.Fatal(err)
	}
	if p := got.PortSources["orders"]; p.Source != core.KindStated || len(p.Evidence) != 0 || len(got.Assumptions) != 0 || got.PortsProvenance.Kind != core.KindStated {
		t.Errorf("a port the caller gives is stated, even when it is the default: %+v, %q", p, got.Assumptions)
	}

	// No port gets an answer here, so none is asked for and the answer says what stands in the way.
	if got, err := check("unnamed", "tcp", nil); err != nil || !got.Flow.NotAssessable || len(got.Ports) != 0 || strings.Contains(got.Flow.BlockedReason, "port") {
		t.Errorf("a connection no port settles: %v, %+v", err, got)
	}

	for name, c := range map[string]struct{ from, to, protocol, says string }{
		"an engine nobody stated":           {"app", "stock", "tcp", "Which port? " + whichStockPort + ", or enter the port for stock yourself."},
		"UDP, which the default is not for": {"fn", "orders", "udp", "no documented default"},
	} {
		from = c.from
		_, err := check(c.to, c.protocol, nil)
		var apiErr *server.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != "port_required" || strings.Contains(err.Error(), "never assumed") || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: err = %v, want port_required saying %q", name, err, c.says)
		}
	}
}

// Two separate answers: the connection makes sense, and its network was not checked.
func TestFlowCheck_ConnectionAndNetworkAreSeparateAnswers(t *testing.T) {
	store, sid, v := realServices(t)
	check := func(path ...string) core.JourneyHopFlow {
		got, err := store.FlowCheck(sid, server.FlowCheckRequest{VersionNumber: v, Path: path, Protocol: "tcp"})
		if err != nil {
			t.Fatalf("%v: %v", path, err)
		}
		if len(got.Flow.Hops) != 1 || got.Flow.Flows != got.Flow.Hops[0].Allowed {
			t.Fatalf("%v: %+v", path, got.Flow)
		}
		return got.Flow.Hops[0]
	}
	if h := check("fn", "table"); h.Connection == nil || h.Connection.Verdict != core.ConnectionPossible || h.Network != core.NetworkCouldNotCheck || !h.NotAssessable || h.Allowed {
		t.Errorf("function to table: %+v, want a connection that makes sense and a network not checked", h)
	}
	if h := check("orders", "table"); h.Connection == nil || h.Connection.Verdict != core.ConnectionNoDocumentedPath || h.Network != core.NetworkNotReached || h.NotAssessable || h.Allowed || h.Step != "connection_documented" {
		t.Errorf("database to table: %+v, want it stopped at the connection", h)
	}
}

func TestFlowPaths_SaysWhenMorePathsExist(t *testing.T) {
	mids := []string{"m1", "m2", "m3", "m4", "m5", "m6"}
	paths := func(n int) server.FlowPathsResponse {
		store, err := server.OpenStore(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Close() })
		canvas := core.CanvasDocument{Nodes: []core.CanvasNode{
			{ID: "start", Type: core.NodeTypeLoadBalancer, Label: "Start", Capability: map[string]string{}},
			{ID: "end", Type: core.NodeTypeManagedDatabase, Label: "End", Capability: map[string]string{}}}}
		for _, m := range mids[:n] {
			canvas.Nodes = append(canvas.Nodes, core.CanvasNode{ID: m, Type: core.NodeTypeCompute, Label: m, Capability: map[string]string{}})
			canvas.Edges = append(canvas.Edges, core.CanvasEdge{ID: "a" + m, Type: core.EdgeTypeRoutesTo, From: "start", To: m}, core.CanvasEdge{ID: "b" + m, Type: core.EdgeTypeReadsWrites, From: m, To: "end"})
		}
		w := baseInlineWorkload(nil)
		resp, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "many", Workload: &w, Canvas: canvas})
		if err != nil {
			t.Fatal(err)
		}
		got, err := store.FlowPaths("many", server.FlowPathsRequest{VersionNumber: resp.VersionNumber, Start: "start", End: "end"})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := paths(5); len(got.Paths) != 5 || got.PathsTruncated != nil {
		t.Errorf("five paths: %d, notice %+v, want all five and no notice", len(got.Paths), got.PathsTruncated)
	}
	got := paths(6)
	if len(got.Paths) != 5 || got.PathsTruncated == nil || got.PathsTruncated.Shown != 5 || got.PathsTruncated.Limit != core.MaxFlowPaths {
		t.Errorf("six paths: %d, notice %+v, want five and a notice", len(got.Paths), got.PathsTruncated)
	}
	if !slices.ContainsFunc(got.Paths, func(p server.FlowPath) bool { return len(p.Nodes) == 3 }) {
		t.Errorf("paths = %+v", got.Paths)
	}
}
