package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"preflight/core"
	"preflight/server"
)

// hopAnswer is what a caller learns about one connection.
type hopAnswer struct {
	allowed bool
	verdict core.ConnectionVerdict
	network core.NetworkAnswer
	step    string
}

func (a hopAnswer) String() string {
	return fmt.Sprintf("allowed=%v connection=%s network=%s stopped by=%q", a.allowed, a.verdict, a.network, a.step)
}

func ofHop(h core.JourneyHopFlow) hopAnswer {
	a := hopAnswer{allowed: h.Allowed, network: h.Network, step: h.Step}
	if h.Connection != nil {
		a.verdict = h.Connection.Verdict
	}
	return a
}

func ofTrace(t core.Trace) hopAnswer {
	a := hopAnswer{allowed: t.Allowed, network: t.Network}
	if t.Connection != nil {
		a.verdict = t.Connection.Verdict
	}
	for _, s := range t.Steps {
		if s.Decision != core.TraceAllow {
			a.step = s.Step
			break
		}
	}
	return a
}

// ofConnection reads a connection of a tested design. The test names the step only when the network was asked.
func ofConnection(c core.CheckedConnection, stoppedBefore string) hopAnswer {
	a := hopAnswer{allowed: c.Status == core.HopWorks, network: c.Network.Answer, step: c.Network.Step}
	if a.allowed {
		a.step = "" // it is the step that stopped the connection
	}
	if c.Check != nil {
		a.verdict = c.Check.Verdict
	}
	if c.Network.Answer == core.NetworkNotReached && a.step == "" {
		a.step = stoppedBefore
	}
	return a
}

// The trace, the same trace over MCP, a checked flow, a simulation, a simulation over MCP, the report and the test of the
// whole design all ask the same engine, so one connection gets one answer everywhere.
func TestOneConnection_OneAnswerEverywhere(t *testing.T) {
	oneAnswerEverywhere(t, realCanvas(), []oneConnection{
		{"a PostgreSQL database cannot write to a table by itself", "orders", "table", "tcp", 443,
			hopAnswer{verdict: core.ConnectionNoDocumentedPath, network: core.NetworkNotReached, step: "connection_documented"}},
		{"an Application Load Balancer does not take UDP", "caller", "lb", "udp", 443,
			hopAnswer{verdict: core.ConnectionPossible, network: core.NetworkNotReached, step: "protocol_accepted"}},
		{"a function calls a table, and the design does not say where the function runs", "fn", "table", "tcp", 443,
			hopAnswer{verdict: core.ConnectionPossible, network: core.NetworkCouldNotCheck, step: "provider_api"}},
	})
}

// The same for calls to an address the provider runs, where the caller's way out decides (ADR-012).
func TestOneConnection_ToAnAddressTheProviderRuns(t *testing.T) {
	works := hopAnswer{allowed: true, verdict: core.ConnectionPossible, network: core.NetworkOpen}
	oneAnswerEverywhere(t, addressCanvas(), []oneConnection{
		{"a function outside a VPC calls a queue", "free", "queue", "tcp", 443, works},
		{"a function behind a NAT gateway calls a queue", "out", "queue", "tcp", 443, works},
		{"a function with no way out calls a table", "lost", "table", "tcp", 443, hopAnswer{verdict: core.ConnectionPossible, network: core.NetworkBlocked, step: "route_selection"}},
		{"another one calls it through a private endpoint", "shut", "table", "tcp", 443, works},
	})
}

// addressCanvas has a function for every kind of way out: none needed, a NAT gateway, a private endpoint and none at all.
func addressCanvas() core.CanvasDocument {
	node := func(id string, kind core.NodeType, service string, settings map[string]string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: kind, Label: id, Capability: map[string]string{}, ServiceID: service, ServiceSettings: settings}
	}
	network := func(id, service, cidr string, routes ...core.CanvasRoute) core.CanvasNode {
		n := node(id, core.NodeTypeNetworkBoundary, service, nil)
		n.CIDRBlock, n.Routes = cidr, routes
		return n
	}
	fn := func(id, vpc string) core.CanvasNode {
		return node(id, core.NodeTypeCompute, "aws_lambda_function", map[string]string{"vpc_attached": vpc})
	}
	open := network("sg", "aws_security_group", "")
	open.SecurityGroupRules = []core.CanvasSecurityGroupRule{{Direction: "egress", Protocol: "-1", CIDRBlocks: []string{"0.0.0.0/0"}}, {Direction: "ingress", Protocol: "-1", CIDRBlocks: []string{"0.0.0.0/0"}}}
	named := network("vpc", "aws_vpc", "10.0.0.0/16")
	named.Sizing = map[string]string{"enable_dns_support": "true", "enable_dns_hostnames": "true"}
	canvas := core.CanvasDocument{Nodes: []core.CanvasNode{
		named, open, network("igw", "aws_internet_gateway", ""), network("nat", "aws_nat_gateway", ""),
		network("public", "aws_subnet", "10.0.0.0/24"), network("private", "aws_subnet", "10.0.1.0/24"), network("closed", "aws_subnet", "10.0.2.0/24"), network("cut", "aws_subnet", "10.0.3.0/24"),
		network("rt_public", "aws_route_table", "", core.CanvasRoute{DestinationCIDR: "0.0.0.0/0", Target: "igw"}),
		network("rt_private", "aws_route_table", "", core.CanvasRoute{DestinationCIDR: "0.0.0.0/0", Target: "nat"}), network("rt_closed", "aws_route_table", ""), network("rt_cut", "aws_route_table", ""),
		node("endpoint", core.NodeTypeNetworkBoundary, "aws_vpc_endpoint", map[string]string{"service_name": "com.amazonaws.eu-west-1.dynamodb", "vpc_endpoint_type": "Gateway"}),
		node("lb", core.NodeTypeLoadBalancer, "aws_lb", nil), fn("free", "false"), fn("out", "true"), fn("shut", "true"), fn("lost", "true"),
		node("queue", core.NodeTypeQueueStream, "aws_sqs_queue", nil), node("table", core.NodeTypeManagedDatabase, "aws_dynamodb_table", nil),
	}}
	for _, e := range []struct {
		from, to string
		kind     core.EdgeType
	}{
		{"igw", "vpc", core.EdgeTypeContainedIn}, {"public", "vpc", core.EdgeTypeContainedIn}, {"private", "vpc", core.EdgeTypeContainedIn}, {"closed", "vpc", core.EdgeTypeContainedIn},
		{"cut", "vpc", core.EdgeTypeContainedIn}, {"lost", "cut", core.EdgeTypeContainedIn}, {"cut", "rt_cut", core.EdgeTypeDependsOn}, {"lost", "sg", core.EdgeTypeDependsOn},
		{"nat", "public", core.EdgeTypeContainedIn}, {"endpoint", "vpc", core.EdgeTypeContainedIn}, {"out", "private", core.EdgeTypeContainedIn}, {"shut", "closed", core.EdgeTypeContainedIn},
		{"public", "rt_public", core.EdgeTypeDependsOn}, {"private", "rt_private", core.EdgeTypeDependsOn}, {"closed", "rt_closed", core.EdgeTypeDependsOn}, {"endpoint", "rt_closed", core.EdgeTypeDependsOn},
		{"out", "sg", core.EdgeTypeDependsOn}, {"shut", "sg", core.EdgeTypeDependsOn},
		{"free", "queue", core.EdgeTypeRoutesTo}, {"out", "queue", core.EdgeTypeRoutesTo}, {"lost", "table", core.EdgeTypeReadsWrites}, {"shut", "table", core.EdgeTypeReadsWrites},
	} {
		canvas.Edges = append(canvas.Edges, core.CanvasEdge{ID: e.from + "-" + e.to, Type: e.kind, From: e.from, To: e.to})
	}
	return canvas
}

// A private endpoint takes calls only with two settings of its VPC on, and AWS asks for both with a gateway endpoint too.
// A design that does not state them is not a pass, unless another way is there, such as a NAT gateway.
func TestAPrivateEndpointInAVPCThatSaysNothingAboutNames(t *testing.T) {
	const both = "whether DNS hostnames and DNS resolution are on in vpc"
	on := map[string]string{"enable_dns_support": "true", "enable_dns_hostnames": "true"}
	type design struct{ settings, sizing, capability map[string]string }
	endpoint := func(id, service, kind string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: core.NodeTypeNetworkBoundary, Label: id, ServiceID: "aws_vpc_endpoint",
			ServiceSettings: map[string]string{"service_name": service, "vpc_endpoint_type": kind, "private_dns_enabled": map[string]string{"Interface": "true"}[kind]}}
	}
	for _, c := range []struct {
		name        string
		vpc         design
		endpoints   []core.CanvasNode
		to          string // from the function "shut", whose subnet has no route out, or "out", whose has one to a NAT gateway
		from        string
		want        core.NetworkAnswer
		says, never string
	}{
		{"interface endpoint, nothing said", design{}, []core.CanvasNode{endpoint("ep", "sqs", "Interface")}, "queue", "shut", core.NetworkCouldNotCheck, both, ""},
		{"interface endpoint, one said", design{settings: map[string]string{"enable_dns_hostnames": "true"}}, []core.CanvasNode{endpoint("ep", "sqs", "Interface")}, "queue", "shut", core.NetworkCouldNotCheck, "whether DNS resolution is on in vpc", "DNS hostnames are"},
		{"interface endpoint, one said to be off", design{settings: map[string]string{"enable_dns_hostnames": "false"}}, []core.CanvasNode{endpoint("ep", "sqs", "Interface")}, "queue", "shut", core.NetworkCouldNotCheck, "DNS hostnames are off in vpc", ""},
		{"interface endpoint, both on", design{settings: on}, []core.CanvasNode{endpoint("ep", "sqs", "Interface")}, "queue", "shut", core.NetworkOpen, "through the private endpoint ep", "DNS"},
		{"both on, stated as sizing", design{sizing: on}, []core.CanvasNode{endpoint("ep", "sqs", "Interface")}, "queue", "shut", core.NetworkOpen, "through the private endpoint ep", "DNS"},
		{"both on, as a starter design used to state it", design{capability: on}, []core.CanvasNode{endpoint("ep", "sqs", "Interface")}, "queue", "shut", core.NetworkOpen, "through the private endpoint ep", "DNS"},
		{"both on, with capitals", design{capability: map[string]string{"enable_dns_support": "True", "enable_dns_hostnames": " TRUE"}}, []core.CanvasNode{endpoint("ep", "sqs", "Interface")}, "queue", "shut", core.NetworkOpen, "through the private endpoint ep", "DNS"},
		{"one in each place", design{capability: map[string]string{"enable_dns_support": "true"}, settings: map[string]string{"enable_dns_hostnames": "true", "enable_dns_support": " "}}, []core.CanvasNode{endpoint("ep", "sqs", "Interface")}, "queue", "shut", core.NetworkOpen, "through the private endpoint ep", "DNS"},
		{"the older place says on and the setting off", design{capability: on, settings: map[string]string{"enable_dns_hostnames": "false"}}, []core.CanvasNode{endpoint("ep", "sqs", "Interface")}, "queue", "shut", core.NetworkCouldNotCheck, "the design gives two different answers to whether DNS hostnames are on in vpc", "off in vpc"},
		{"the older place says off and the setting on", design{capability: map[string]string{"enable_dns_support": "false"}, settings: on}, nil, "table", "shut", core.NetworkCouldNotCheck, "the design gives two different answers to whether DNS resolution is on in vpc", "off in vpc"},
		{"beside a NAT gateway", design{}, []core.CanvasNode{endpoint("ep", "sqs", "Interface")}, "queue", "out", core.NetworkOpen, "NAT gateway nat", ""},
		{"beside a gateway endpoint", design{}, []core.CanvasNode{endpoint("ep", "s3", "Interface"), endpoint("gw", "s3", "Gateway")}, "bucket", "shut", core.NetworkCouldNotCheck, both, ""},
		{"beside a gateway endpoint, both on", design{settings: on}, []core.CanvasNode{endpoint("ep", "s3", "Interface"), endpoint("gw", "s3", "Gateway")}, "bucket", "shut", core.NetworkOpen, "through the private endpoint", "DNS"},
		{"gateway endpoint, nothing said", design{}, nil, "table", "shut", core.NetworkCouldNotCheck, both, ""},
		{"gateway endpoint, one said", design{settings: map[string]string{"enable_dns_support": "true"}}, nil, "table", "shut", core.NetworkCouldNotCheck, "whether DNS hostnames are on in vpc", ""},
		{"gateway endpoint beside a NAT gateway", design{}, []core.CanvasNode{endpoint("gw", "s3", "Gateway")}, "bucket", "out", core.NetworkOpen, "NAT gateway nat", ""},
		{"gateway endpoint, both on", design{settings: on}, nil, "table", "shut", core.NetworkOpen, "through the private endpoint endpoint", "DNS"},
		{"gateway endpoint, one off", design{settings: map[string]string{"enable_dns_support": "true", "enable_dns_hostnames": "false"}}, nil, "table", "shut", core.NetworkCouldNotCheck, "DNS hostnames are off in vpc", ""},
	} {
		canvas := addressCanvas()
		vpc := &canvas.Nodes[0]
		vpc.ServiceSettings, vpc.Sizing, vpc.Capability = c.vpc.settings, c.vpc.sizing, c.vpc.capability
		canvas.Nodes = append(canvas.Nodes, core.CanvasNode{ID: "bucket", Type: core.NodeTypeObjectStore, Label: "bucket", ServiceID: "aws_s3_bucket"})
		for _, e := range c.endpoints {
			canvas.Nodes = append(canvas.Nodes, e)
			places := map[string][]string{"Interface": {"closed"}, "Gateway": {"vpc"}}[e.ServiceSettings["vpc_endpoint_type"]]
			needs := map[string][]string{"Interface": {"sg"}, "Gateway": {"rt_closed", "rt_private"}}[e.ServiceSettings["vpc_endpoint_type"]]
			for _, in := range places {
				canvas.Edges = append(canvas.Edges, core.CanvasEdge{ID: e.ID + "-" + in, Type: core.EdgeTypeContainedIn, From: e.ID, To: in})
			}
			for _, on := range needs {
				canvas.Edges = append(canvas.Edges, core.CanvasEdge{ID: e.ID + "-" + on, Type: core.EdgeTypeDependsOn, From: e.ID, To: on})
			}
		}
		store, sid, v := assessed(t, canvas)
		got, err := server.Trace(store, server.TraceRequest{SessionID: sid, VersionNumber: v, Source: c.from, Destination: c.to, Protocol: "tcp", Port: 443})
		if err != nil {
			t.Fatal(err)
		}
		if got.Network != c.want || !strings.Contains(got.NetworkReason, c.says) || (c.never != "" && strings.Contains(got.NetworkReason, c.never)) {
			t.Errorf("%s: got %s (%s), want %s and %q, never %q", c.name, got.Network, got.NetworkReason, c.want, c.says, c.never)
		}
	}
}

// A canvas places an endpoint in a subnet and says no more: the subnet says which VPC it is in.
func TestAPrivateEndpointDrawnInASubnet(t *testing.T) {
	elsewhere := []core.CanvasNode{
		{ID: "other_vpc", Type: core.NodeTypeNetworkBoundary, Label: "other_vpc", ServiceID: "aws_vpc", CIDRBlock: "10.1.0.0/16"},
		{ID: "other_subnet", Type: core.NodeTypeNetworkBoundary, Label: "other_subnet", ServiceID: "aws_subnet", CIDRBlock: "10.1.0.0/24"},
	}
	for _, c := range []struct {
		subnet, reason string
		want           core.NetworkAnswer
	}{
		{"closed", "through the private endpoint queue_endpoint", core.NetworkOpen},
		{"other_subnet", "no private endpoint for Amazon SQS there", core.NetworkBlocked},
	} {
		canvas := addressCanvas()
		canvas.Nodes = append(append(canvas.Nodes, elsewhere...), core.CanvasNode{
			ID: "queue_endpoint", Type: core.NodeTypeNetworkBoundary, Label: "queue_endpoint", ServiceID: "aws_vpc_endpoint",
			ServiceSettings: map[string]string{"service_name": "com.amazonaws.eu-west-1.sqs", "vpc_endpoint_type": "Interface", "private_dns_enabled": "true"},
		})
		for _, e := range [][3]string{
			{"other_subnet", string(core.EdgeTypeContainedIn), "other_vpc"},
			{"queue_endpoint", string(core.EdgeTypeContainedIn), c.subnet}, {"queue_endpoint", string(core.EdgeTypeDependsOn), "sg"}, {"q_reader", string(core.EdgeTypeContainedIn), "closed"}, {"q_reader", string(core.EdgeTypeDependsOn), "sg"},
		} {
			canvas.Edges = append(canvas.Edges, core.CanvasEdge{ID: e[0] + "-" + e[2], Type: core.EdgeType(e[1]), From: e[0], To: e[2]})
		}
		canvas.Nodes = append(canvas.Nodes, core.CanvasNode{ID: "q_reader", Type: core.NodeTypeCompute, Label: "q_reader", ServiceID: "aws_instance"})
		store, sid, v := assessed(t, canvas)
		got, err := server.Trace(store, server.TraceRequest{SessionID: sid, VersionNumber: v, Source: "q_reader", Destination: "queue", Protocol: "tcp", Port: 443})
		if err != nil {
			t.Fatal(err)
		}
		if got.Network != c.want || !strings.Contains(got.NetworkReason, c.reason) {
			t.Errorf("in %s: got %s (%s), want %s because %q", c.subnet, got.Network, got.NetworkReason, c.want, c.reason)
		}
	}
}

// oneConnection is one drawn connection and the answer every caller has to give for it.
type oneConnection struct {
	name, from, to, protocol string
	port                     int
	want                     hopAnswer
}

func oneAnswerEverywhere(t *testing.T, canvas core.CanvasDocument, cases []oneConnection) {
	t.Helper()
	var journeys []core.DeclaredJourney
	for i, c := range cases {
		journeys = append(journeys, core.DeclaredJourney{ID: fmt.Sprintf("j%d", i), Name: c.name, Criticality: "tier1", Path: []string{c.from, c.to}, Protocol: c.protocol, Port: c.port})
	}
	store, sid, v := assessed(t, canvas, journeys...)
	client := mcpClient(t, store)
	overMCP := func(tool string, args map[string]any, out any) {
		t.Helper()
		res, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", tool, err, res)
		}
		if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), out); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sessions/{id}/trace", server.TraceHandler(store))

	var sim core.SimulateResponse
	overMCP("simulate", map[string]any{"session_id": sid, "version_number": v, "faults": []any{}}, &sim)
	direct, err := server.Simulate(store, server.SimulateRequest{SessionID: sid, VersionNumber: v, Faults: []core.Fault{}})
	if err != nil {
		t.Fatal(err)
	}
	report, err := server.GetReport(store, sid, v)
	if err != nil {
		t.Fatal(err)
	}

	var designTest server.DesignTestResponse
	overMCP("test_design", map[string]any{"session_id": sid, "canvas": canvas}, &designTest)
	if designTest.VersionNumber != v || !designTest.ReusedVersion {
		t.Errorf("the test of the design is about version %d, want %d again", designTest.VersionNumber, v)
	}
	connection := func(id string) core.CheckedConnection {
		for _, c := range designTest.Connections {
			if c.EdgeID == id {
				return c
			}
		}
		t.Fatalf("the test of the design leaves out %s", id)
		return core.CheckedConnection{}
	}

	for i, c := range cases {
		args := map[string]any{"version_number": v, "source": c.from, "destination": c.to, "protocol": c.protocol, "port": c.port}
		body, _ := json.Marshal(args)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sessions/"+sid+"/trace", bytes.NewReader(body)))
		var overHTTP, traced core.Trace
		if err := json.Unmarshal(rec.Body.Bytes(), &overHTTP); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %v", c.name, rec.Code, err)
		}
		args["session_id"] = sid
		overMCP("trace", args, &traced)
		flow, err := store.FlowCheck(sid, server.FlowCheckRequest{VersionNumber: v, Path: []string{c.from, c.to}, Protocol: c.protocol, Ports: map[string]int{c.to: c.port}})
		if err != nil {
			t.Fatal(err)
		}
		for where, got := range map[string]hopAnswer{
			"trace over HTTP":    ofTrace(overHTTP),
			"trace over MCP":     ofTrace(traced),
			"checked flow":       ofHop(flow.Flow.Hops[0]),
			"simulate":           ofHop(direct.FlowDetail[i].Hops[0]),
			"simulate over MCP":  ofHop(sim.FlowDetail[i].Hops[0]),
			"report":             ofHop(report.Traffic.Flows[i].Hops[0]),
			"test of the design": ofConnection(connection(c.from+"-"+c.to), c.want.step),
			"its journey":        ofHop(designTest.Journeys[i].Hops[0]),
		} {
			if got != c.want {
				t.Errorf("%s, %s:\n got %s\nwant %s", c.name, where, got, c.want)
			}
		}
	}
}

// The API document and the MCP tools name the two answers, so an agent finds them without reading the code.
func TestTraceAndFlow_AreDescribed(t *testing.T) {
	rec := httptest.NewRecorder()
	server.OpenAPISpecHandler()(rec, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	var spec struct {
		Paths map[string]struct {
			Post struct {
				Description string         `json:"description"`
				RequestBody map[string]any `json:"requestBody"`
				Responses   map[string]any `json:"responses"`
			} `json:"post"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatal(err)
	}
	for path, words := range map[string][]string{
		"/sessions/{id}/trace":      {`"network_reason"`, `"no_documented_path"`},
		"/simulate":                 {`"NetworkReason"`, `"no_documented_path"`},
		"/sessions/{id}/flow/paths": {`"paths_truncated"`, `"default_ports"`, `"no_port_reason"`},
		"/sessions/{id}/flow/check": {`"port_sources"`, `"assumptions"`, `"NetworkReason"`},
		"/sessions/{id}/test":       {`"reused_version"`, `"makes_sense_network_not_checked"`, `"all_connections_work"`, `"paths_truncated"`, `"not_checked_as_traffic"`, `"NetworkReason"`, `"assessment"`, `"too_small"`, `"workload_incomplete"`, `"journey_notes"`},
	} {
		op, ok := spec.Paths[path]
		if !ok || op.Post.Description == "" || op.Post.RequestBody == nil {
			t.Errorf("%s is not described", path)
			continue
		}
		answer, _ := json.Marshal(op.Post.Responses)
		for _, w := range words {
			if !strings.Contains(string(answer), w) {
				t.Errorf("%s: the answer does not mention %s", path, w)
			}
		}
	}

	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	tools, err := mcpClient(t, store).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	described := 0
	for _, tool := range tools.Tools {
		if tool.Name == "test_design" {
			described++
			for _, w := range []string{"makes_sense_network_not_checked", "never a pass", "not_checked_as_traffic", "paths_truncated", "reused_version"} {
				if !strings.Contains(tool.Description, w) {
					t.Errorf("the test_design tool does not explain %q", w)
				}
			}
		}
		if tool.Name != "trace" && tool.Name != "simulate" {
			continue
		}
		described++
		// "unaffected" says nothing about traffic, so the description has to.
		if tool.Name == "simulate" && !strings.Contains(tool.Description, "verdict is about connections only") {
			t.Errorf("the simulate tool does not say what its verdict is about: %s", tool.Description)
		}
		if !strings.Contains(tool.Description, "two answers") {
			t.Errorf("the %s tool does not say it gives two answers: %s", tool.Name, tool.Description)
		}
	}
	if described != 3 {
		t.Errorf("found %d of the three tools", described)
	}
}
