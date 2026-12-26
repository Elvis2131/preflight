package core

import (
	"cmp"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// hopDesign is two parts, "a" and "b", each in its own subnet of one VPC behind its own security group. Everything
// may leave a security group; what may enter is up to the test.
type hopDesign struct {
	aService, bService   string
	aSettings, bSettings map[string]string
	intoA, intoB         []string // protocols the security group lets in on every port
}

func (d hopDesign) ir() *IR {
	prov := NewProvenance(KindStated, "hop_check_test")
	service := func(id string, settings map[string]string) *NodeService {
		if id == "" {
			return nil
		}
		s := &NodeService{ID: id, Provenance: prov}
		for _, k := range sortedKeys(settings) {
			p := prov
			if settings[k] == "" {
				p = p.WithReason(k + ": its value is a variable")
			}
			s.Settings = append(s.Settings, NodeServiceSetting{Key: k, Value: settings[k], Provenance: p})
		}
		return s
	}
	node := func(id string, t NodeType, attrs map[string]any) Node {
		return Node{ID: id, Type: t, Resolution: ResolutionKnown, Provenance: prov, RawAttributes: attrs}
	}
	rules := func(in []string) map[string]any {
		out := []map[string]any{{"direction": "egress", "protocol": "-1", "from_port": 0, "to_port": 0, "cidr_blocks": []any{"0.0.0.0/0"}}}
		for _, p := range in { // "tcp" is every port of it, "tcp:80" one
			from, to := 0, 65535
			protocol, port, one := strings.Cut(p, ":")
			if one {
				from, _ = strconv.Atoi(port)
				to = from
			}
			out = append(out, map[string]any{"direction": "ingress", "protocol": protocol, "from_port": from, "to_port": to, "cidr_blocks": []any{"0.0.0.0/0"}})
		}
		return map[string]any{"security_group_rules": out}
	}
	capable := map[string]any{"capability_level": string(CapabilityRequestSimulation)}
	a, b := node("a", NodeTypeCompute, capable), node("b", NodeTypeCompute, capable)
	a.Service, b.Service = service(d.aService, d.aSettings), service(d.bService, d.bSettings)
	subnet := func(id, cidr string) Node {
		return node(id, NodeTypeNetworkBoundary, map[string]any{"network_role": "subnet", "cidr_block": cidr})
	}
	edge := func(t EdgeType, from, to string) Edge {
		return Edge{ID: string(t) + ":" + from + ":" + to, Type: t, From: from, To: to, Resolution: ResolutionKnown, Provenance: prov}
	}
	return &IR{SchemaVersion: "1.0.0", VersionNumber: 1, VersionHash: "h",
		Nodes: []Node{a, b, subnet("netA", "10.0.1.0/24"), subnet("netB", "10.0.2.0/24"),
			node("vpc", NodeTypeNetworkBoundary, map[string]any{"network_role": "vpc"}),
			node("sgA", NodeTypeNetworkBoundary, rules(d.intoA)), node("sgB", NodeTypeNetworkBoundary, rules(d.intoB))},
		Edges: []Edge{edge(EdgeTypeContainedIn, "a", "netA"), edge(EdgeTypeContainedIn, "b", "netB"),
			edge(EdgeTypeContainedIn, "netA", "vpc"), edge(EdgeTypeContainedIn, "netB", "vpc"),
			edge(EdgeTypeDependsOn, "a", "sgA"), edge(EdgeTypeDependsOn, "b", "sgB")}}
}

func stepNamed(t Trace, name string) (TraceStep, bool) {
	i := slices.IndexFunc(t.Steps, func(s TraceStep) bool { return s.Step == name })
	if i < 0 {
		return TraceStep{}, false
	}
	return t.Steps[i], true
}

var allIn = []string{"tcp", "udp"}

func TestCheckHop_TwoAnswers(t *testing.T) {
	cat := inventedCatalogue()
	cases := []struct {
		name       string
		design     hopDesign
		purpose    ConnectionPurpose
		protocol   string
		allowed    bool
		undecided  bool // could not be checked, as opposed to refused
		connection ConnectionVerdict
		network    NetworkAnswer
		step       string // the step that stopped it
		at         string // where that was, when it is not b
		says       string // part of the answer
		networkSay string // part of the network's own answer
	}{
		{name: "both fine", design: hopDesign{aService: "fn", bService: "site", intoB: allIn}, protocol: "tcp",
			allowed: true, connection: ConnectionPossible, network: NetworkOpen},
		{name: "a sensible connection the firewall stops", design: hopDesign{aService: "fn", bService: "site"}, protocol: "tcp",
			connection: ConnectionPossible, network: NetworkBlocked, step: "sg_dest_ingress", says: "no inbound security group rule"},
		{name: "open rules do not make an undocumented connection work",
			design:   hopDesign{aService: "db", aSettings: map[string]string{"engine": "alpha"}, bService: "store", intoB: allIn},
			protocol: "tcp", connection: ConnectionNoDocumentedPath, network: NetworkNotReached, step: stepConnection, says: "We found no documented way"},
		{name: "nor a refused one", design: hopDesign{aService: "lb", aSettings: map[string]string{"kind": "raw"}, bService: "fn", intoB: allIn},
			protocol: "tcp", connection: ConnectionNotSupported, network: NetworkNotReached, step: stepConnection, says: "cannot call a function"},
		{name: "nobody reviewed the sender: the network is still checked", design: hopDesign{aService: "bare", bService: "site", intoB: allIn},
			protocol: "tcp", undecided: true, connection: ConnectionNotAssessable, network: NetworkOpen, step: stepConnection, says: "has not reviewed", networkSay: "if a opens the connection"},
		{name: "and a block there is still shown", design: hopDesign{aService: "bare", bService: "site"},
			protocol: "tcp", undecided: true, connection: ConnectionNotAssessable, network: NetworkBlocked, step: stepConnection, networkSay: "no inbound security group rule"},
		{name: "a part with no service", design: hopDesign{bService: "site", intoB: allIn},
			protocol: "tcp", undecided: true, connection: ConnectionNotAssessable, network: NetworkOpen, step: stepConnection, says: "names no service"},
		{name: "a setting that could not be read says why", design: hopDesign{aService: "db", aSettings: map[string]string{"engine": ""}, bService: "fn", intoB: allIn},
			protocol: "tcp", undecided: true, connection: ConnectionNotAssessable, network: NetworkCouldNotCheck, step: stepConnection, says: "engine: its value is a variable"},

		{name: "UDP into a web balancer is refused, whatever the firewall says", design: hopDesign{aService: "fn", bService: "lb", bSettings: map[string]string{"kind": "web"}, intoB: allIn},
			protocol: "udp", connection: ConnectionPossible, network: NetworkNotReached, step: stepProtocol, says: "Balancer takes HTTP requests, not UDP"},
		{name: "TCP into it is not", design: hopDesign{aService: "fn", bService: "lb", bSettings: map[string]string{"kind": "web"}, intoB: allIn},
			protocol: "tcp", allowed: true, connection: ConnectionPossible, network: NetworkOpen},
		{name: "code you run may listen for anything", design: hopDesign{aService: "fn", bService: "fn", intoB: allIn},
			protocol: "udp", undecided: true, connection: ConnectionPossible, network: NetworkCouldNotCheck, step: stepProtocol, says: "depends on the code"},
		{name: "a protocol nobody modelled", design: hopDesign{aService: "fn", bService: "site", intoB: allIn},
			protocol: "sctp", undecided: true, connection: ConnectionPossible, network: NetworkBlocked, step: stepProtocol},

		{name: "a call to the provider's own API: sensible, network not checked", design: hopDesign{aService: "fn", bService: "store", intoB: allIn},
			protocol: "tcp", undecided: true, connection: ConnectionPossible, network: NetworkCouldNotCheck, step: "provider_api", says: "an address the provider runs"},
		{name: "the target polls the source, so the source's firewall decides", design: hopDesign{aService: "store", bService: "fn"},
			protocol: "tcp", undecided: true, connection: ConnectionPossible, network: NetworkCouldNotCheck, step: "provider_api", at: "a", says: "calls to a go to"},
		{name: "the provider delivers it: the design's firewall plays no part", purpose: PurposeReplication,
			design:   hopDesign{aService: "db", aSettings: map[string]string{"engine": "alpha"}, bService: "db", bSettings: map[string]string{"engine": "alpha"}},
			protocol: "tcp", allowed: true, connection: ConnectionPossible, network: NetworkOpen, networkSay: "on its own network"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := CheckHop(c.design.ir(), cat, Hop{From: "a", To: "b", Purpose: c.purpose, Protocol: c.protocol, Port: 5001})
			if got.Allowed != c.allowed || (!c.allowed && traceUndecidable(got) != c.undecided) {
				t.Fatalf("allowed=%v undecided=%v, want %v and %v: %s", got.Allowed, traceUndecidable(got), c.allowed, c.undecided, got.Concise)
			}
			if got.Connection == nil || got.Connection.Verdict != c.connection {
				t.Errorf("connection = %+v, want %s", got.Connection, c.connection)
			}
			if got.Network != c.network {
				t.Errorf("network = %s (%s), want %s", got.Network, got.NetworkReason, c.network)
			}
			if stoppedStep(got) != c.step {
				t.Errorf("stopped at step %q, want %q", stoppedStep(got), c.step)
			}
			if !strings.Contains(got.Concise, c.says) {
				t.Errorf("answer %q does not say %q", got.Concise, c.says)
			}
			at := cmp.Or(c.at, "b")
			if start := map[HopStatus]string{HopWorks: "Allowed: ", HopBlocked: "Blocked at " + at + ": ", HopNoDocumentedWay: "No documented way to b: ", HopNotSupported: "Not supported: ",
				HopCouldNotCheck: "Couldn't check " + at + ": ", HopNetworkNotChecked: "Couldn't check " + at + ": "}[hopStatus(got)]; !strings.HasPrefix(got.Concise, start) {
				t.Errorf("the answer is %s and reads %q, want it to start with %q", hopStatus(got), got.Concise, start)
			}
			if got.NetworkReason == "" || !strings.Contains(got.NetworkReason, c.networkSay) {
				t.Errorf("network reason %q does not say %q", got.NetworkReason, c.networkSay)
			}
		})
	}
}

// openerCatalogue has two services with several ways to connect: a call the source makes, a poll the target makes,
// and a delivery the provider makes.
func openerCatalogue() ServiceCatalogue {
	way := func(name, purpose string, opener ConnectionOpener) DocumentedConnection {
		return DocumentedConnection{Mechanism: name, Summary: "Way " + name + ".", To: []ServiceRef{{ID: "in"}}, Purposes: []string{purpose},
			Opener: opener, Sender: SenderService, Evidence: cite(name)}
	}
	out := &ServiceRecord{ID: "out", Accepts: []AcceptedTraffic{{Kind: TrafficTCP, Evidence: cite("out takes tcp")}},
		Connections: []DocumentedConnection{way("call", useRequest, OpenerSource), way("poll", useEvent, OpenerTarget), way("deliver", useLogOrExport, OpenerServiceSide)}}
	in := &ServiceRecord{ID: "in", Accepts: []AcceptedTraffic{{Kind: TrafficTCP, Evidence: cite("in takes tcp")}}}
	return NewServiceCatalogue([]CatalogueService{{ID: "out", Name: "Out", Provider: "cloud", Record: out}, {ID: "in", Name: "In", Provider: "cloud", Record: in}})
}

// The network is checked from the side that opens the connection, never from the side the arrow starts at.
func TestCheckHop_TheOpenerDecidesWhoseFirewallCounts(t *testing.T) {
	cat := openerCatalogue()
	design := func(intoA, intoB []string) *IR {
		return hopDesign{aService: "out", bService: "in", intoA: intoA, intoB: intoB}.ir()
	}
	for _, c := range []struct {
		name         string
		purpose      ConnectionPurpose
		intoA, intoB []string
		network      NetworkAnswer
		says         []string
	}{
		{"the source calls: only the way into b counts", PurposeRequest, nil, allIn, NetworkOpen, nil},
		{"the source calls and b is shut", PurposeRequest, allIn, nil, NetworkBlocked, nil},
		{"the target polls: only the way into a counts", PurposeEvent, allIn, nil, NetworkOpen, nil},
		{"the target polls and a is shut", PurposeEvent, nil, allIn, NetworkBlocked, nil},
		{"the provider delivers: neither counts", PurposeLogOrExport, nil, nil, NetworkOpen, []string{"on its own network"}},
		{"not stated, and every way is open", "", allIn, allIn, NetworkOpen, nil},
		{"not stated, and the ways differ", "", nil, allIn, NetworkCouldNotCheck,
			[]string{"for requests, it gets through", "for events, it is blocked", "for logs or exports, it gets through", "Say what the connection is for"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := CheckHop(design(c.intoA, c.intoB), cat, Hop{From: "a", To: "b", Purpose: c.purpose, Protocol: "tcp", Port: 5001})
			if got.Network != c.network || got.Allowed != (c.network == NetworkOpen) {
				t.Fatalf("network = %s allowed = %v (%s), want %s", got.Network, got.Allowed, got.NetworkReason, c.network)
			}
			for _, w := range c.says {
				if !strings.Contains(got.NetworkReason, w) {
					t.Errorf("reason %q does not say %q", got.NetworkReason, w)
				}
			}
		})
	}
	// The delivery cites where the provider says it.
	got := CheckHop(design(nil, nil), cat, Hop{From: "a", To: "b", Purpose: PurposeLogOrExport, Protocol: "tcp", Port: 5001})
	if s, ok := stepNamed(got, stepDelivery); !ok || s.RuleCited != "https://docs.example.test/deliver" {
		t.Errorf("delivery step = %+v, want the citation of that way", s)
	}
}

// Only what a load balancer passes on goes to its registered targets. Its own logs do not, however the arrow is drawn, and
// an arrow that says data flows there is no proof that a target is not registered.
func TestCheckHop_WhatIsNotARegisteredTarget(t *testing.T) {
	ir := hopDesign{aService: "out", bService: "in", intoB: allIn}.ir()
	ir.Nodes[0].Type = NodeTypeLoadBalancer
	arrow := func(kind EdgeType, to string) Edge {
		return Edge{ID: string(kind) + " " + to, Type: kind, From: "a", To: to, Resolution: ResolutionKnown, Provenance: NewProvenance(KindStated, DrawnDesignSource)}
	}
	drawn := ir.Edges
	for name, c := range map[string]struct {
		arrows    []Edge
		purpose   ConnectionPurpose
		allowed   bool
		mentioned bool
	}{
		"logs, drawn as data":                   {[]Edge{arrow(EdgeTypeRoutesTo, "other"), arrow(EdgeTypeReadsWrites, "b")}, PurposeLogOrExport, true, false},
		"logs, drawn as traffic":                {[]Edge{arrow(EdgeTypeRoutesTo, "other"), arrow(EdgeTypeRoutesTo, "b")}, PurposeLogOrExport, true, false},
		"requests, drawn as data":               {[]Edge{arrow(EdgeTypeRoutesTo, "other"), arrow(EdgeTypeReadsWrites, "b")}, PurposeRequest, true, false},
		"requests to a target":                  {[]Edge{arrow(EdgeTypeRoutesTo, "b")}, PurposeRequest, true, true},
		"requests nobody drew":                  {[]Edge{arrow(EdgeTypeRoutesTo, "other")}, PurposeRequest, false, true},
		"requests to a target a fault took out": {[]Edge{arrow(EdgeTypeRoutesTo, removedRouteTargetPrefix+"b"), arrow(EdgeTypeReadsWrites, "b")}, PurposeRequest, false, true},
	} {
		ir.Edges = append(slices.Clone(drawn), c.arrows...)
		got := CheckHop(ir, openerCatalogue(), Hop{From: "a", To: "b", Purpose: c.purpose, Protocol: "tcp", Port: 5001})
		if _, mentioned := stepNamed(got, "target_registration"); got.Allowed != c.allowed || mentioned != c.mentioned {
			t.Errorf("%s: %s, and registration is mentioned: %v", name, got.Concise, mentioned)
		}
	}
}

// An arrow that does not say what it is for is application traffic when the two services exchange any. A way that only
// copies data or administers the service does not get a say in who opens it, and alone it can never prove a block.
func TestCheckHop_AnArrowWithoutAPurposeIsApplicationTraffic(t *testing.T) {
	copyOnly := DocumentedConnection{Mechanism: "copy", Summary: "In copies Out's data.", To: []ServiceRef{{ID: "in"}}, Purposes: []string{useReplication},
		Opener: OpenerTarget, Sender: SenderService, Evidence: cite("copy")}
	call := DocumentedConnection{Mechanism: "call", Summary: "Out calls In.", To: []ServiceRef{{ID: "in"}}, Purposes: []string{useRequest},
		Opener: OpenerSource, Sender: SenderService, Evidence: cite("call")}
	check := func(purpose ConnectionPurpose, intoA []string, ways ...DocumentedConnection) Trace {
		tcp := []AcceptedTraffic{{Kind: TrafficTCP, Evidence: cite("tcp")}}
		cat := NewServiceCatalogue([]CatalogueService{{ID: "out", Name: "Out", Provider: "cloud", Record: &ServiceRecord{ID: "out", Accepts: tcp, Connections: ways}},
			{ID: "in", Name: "In", Provider: "cloud", Record: &ServiceRecord{ID: "in", Accepts: tcp}}})
		return CheckHop(hopDesign{aService: "out", bService: "in", intoA: intoA, intoB: allIn}.ir(), cat, Hop{From: "a", To: "b", Purpose: purpose, Protocol: "tcp", Port: 5001})
	}
	if got := check("", nil, call, copyOnly); !got.Allowed || !strings.Contains(got.NetworkReason, "taken as application traffic") {
		t.Errorf("a call and a copy: %s, want the call to decide and the answer to say so", got.NetworkReason)
	}
	if got := check(PurposeReplication, nil, call, copyOnly); got.Network != NetworkBlocked {
		t.Errorf("stated as replication: network = %s, want blocked, because b opens it and nothing may enter a", got.Network)
	}
	if got := check("", nil, copyOnly); got.Network != NetworkCouldNotCheck || !traceUndecidable(got) || !strings.Contains(got.NetworkReason, "only for replication") {
		t.Errorf("only a copy is documented: %s (%s), want could not be checked", got.Network, got.NetworkReason)
	}
	if got := check("", allIn, copyOnly); !got.Allowed {
		t.Errorf("only a copy is documented, and it gets through: %s", got.NetworkReason)
	}
}

// Two ways for the same purpose cannot be told apart by stating it, so the answer never asks for a purpose then. It names
// the fact that is missing about the way that could not be checked, or tells the ways apart by what they do.
func TestCheckHop_WaysThatShareAPurpose(t *testing.T) {
	way := func(name string, opener ConnectionOpener) DocumentedConnection {
		return DocumentedConnection{Mechanism: name, Summary: "Out does " + name + ".", To: []ServiceRef{{ID: "in"}}, Purposes: []string{useRequest},
			Opener: opener, Sender: SenderService, Evidence: cite(name)}
	}
	tcp := []AcceptedTraffic{{Kind: TrafficTCP, Evidence: cite("tcp")}}
	cat := NewServiceCatalogue([]CatalogueService{
		{ID: "out", Name: "Out", Provider: "cloud", Record: &ServiceRecord{ID: "out", Accepts: tcp, Connections: []DocumentedConnection{way("lookups", OpenerServiceSide), way("health checks", OpenerSource)}}},
		{ID: "in", Name: "In", Provider: "cloud", Record: &ServiceRecord{ID: "in", Accepts: tcp}}})
	for _, purpose := range []ConnectionPurpose{"", PurposeRequest} {
		check := func(intoB []string, port int) Trace {
			return CheckHop(hopDesign{aService: "out", bService: "in", intoB: intoB}.ir(), cat, Hop{From: "a", To: "b", Purpose: purpose, Protocol: "tcp", Port: port})
		}
		if got := check([]string{"tcp:5001"}, 0); got.Network != NetworkCouldNotCheck || got.NetworkStep != stepPort || strings.Contains(got.NetworkReason, "more than one way") {
			t.Errorf("purpose %q, one way open and one without a port: %s at %q (%s), want the port asked for", purpose, got.Network, got.NetworkStep, got.NetworkReason)
		}
		got := check(nil, 5001)
		if got.Network != NetworkCouldNotCheck || got.NetworkStep != stepWays || strings.Contains(got.NetworkReason, "Say what the connection is for") {
			t.Errorf("purpose %q, one way open and one blocked: %s at %q (%s)", purpose, got.Network, got.NetworkStep, got.NetworkReason)
		}
		for _, want := range []string{"for requests (Out does lookups), it gets through", "for requests (Out does health checks), it is blocked"} {
			if !strings.Contains(got.NetworkReason, want) {
				t.Errorf("reason %q does not say %q", got.NetworkReason, want)
			}
		}
	}
}

// Without a catalogue nothing about a connection is known, so nothing may read as "flows".
func TestCheckHop_AnEmptyCatalogueNeverSaysItFlows(t *testing.T) {
	ir := hopDesign{aService: "fn", bService: "site", intoB: allIn}.ir()
	for _, from := range []string{"a", "", JourneyInternetSentinel} {
		got := CheckHop(ir, ServiceCatalogue{}, Hop{From: from, To: "b", SourceCIDR: "0.0.0.0/0", Protocol: "tcp", Port: 443})
		if got.Allowed || !traceUndecidable(got) || stoppedStep(got) != stepConnection {
			t.Errorf("from %q: allowed=%v at %q (%s), want could not be checked at the connection", from, got.Allowed, stoppedStep(got), got.Concise)
		}
	}
	if got := CheckHop(ir, ServiceCatalogue{}, Hop{From: "a", To: JourneyInternetSentinel, Protocol: "tcp", Port: 443}); got.Allowed {
		t.Error("a hop out to the internet reads as flowing with an empty catalogue")
	}
	if got := CheckHop(ir, ServiceCatalogue{}, Hop{From: "a", To: "b", Protocol: "tcp", Port: 443}); got.Network != NetworkOpen {
		t.Errorf("the network answer is still worked out: got %s", got.Network)
	}
}

// The internet is not a service: there is no connection answer, but the protocol still has to be one the entry takes.
func TestCheckHop_FromTheInternet(t *testing.T) {
	ir := hopDesign{bService: "lb", bSettings: map[string]string{"kind": "web"}, intoB: allIn}.ir()
	udp := CheckHop(ir, inventedCatalogue(), Hop{To: "b", SourceCIDR: "0.0.0.0/0", Protocol: "udp", Port: 443})
	if udp.Connection != nil || udp.Allowed || stoppedStep(udp) != stepProtocol || udp.Network != NetworkNotReached {
		t.Errorf("UDP from the internet to a web balancer = %+v, want refused at the protocol", udp)
	}
	open := hopDesign{bService: "lb", intoB: allIn}.ir() // the balancer's type is not stated
	got := CheckHop(open, inventedCatalogue(), Hop{To: "b", SourceCIDR: "0.0.0.0/0", Protocol: "udp", Port: 443})
	if got.Allowed || stoppedStep(got) != stepProtocol || strings.Contains(got.Concise, "balancer type") {
		t.Errorf("neither type takes UDP, so the type does not matter: %s", got.Concise)
	}
}

// boxRecord takes HTTP in one mode and UDP in the other.
func boxRecord() *ServiceRecord {
	return &ServiceRecord{ID: "box", Settings: []ServiceSetting{{Key: "mode", Label: "listener mode", Values: []SettingValue{{Value: "web", Label: "Web"}, {Value: "datagram", Label: "Datagram"}}}},
		Accepts: []AcceptedTraffic{{Kind: TrafficHTTP, When: SettingMatch{"mode": {"web"}}, Evidence: cite("web mode")}, {Kind: TrafficUDP, When: SettingMatch{"mode": {"datagram"}}, Evidence: cite("datagram mode")}}}
}

// A setting the design leaves open is named when it decides whether the protocol is taken, with why it could not be read.
func TestCheckHop_AProtocolThatDependsOnASettingNamesIt(t *testing.T) {
	cat := NewServiceCatalogue([]CatalogueService{{ID: "box", Name: "Box", Provider: "cloud", Record: boxRecord()}})
	ask := func(settings map[string]string) Trace {
		return CheckHop(hopDesign{bService: "box", bSettings: settings, intoB: allIn}.ir(), cat, Hop{To: "b", SourceCIDR: "0.0.0.0/0", Protocol: "udp", Port: 53})
	}
	if got := ask(nil); !traceUndecidable(got) || !strings.Contains(got.Concise, "the design does not state the listener mode of b") {
		t.Errorf("mode not stated: %s", got.Concise)
	}
	if got := ask(map[string]string{"mode": ""}); !strings.Contains(got.Concise, "could not be read: mode: its value is a variable") {
		t.Errorf("mode not readable: %s", got.Concise)
	}
	if got := ask(map[string]string{"mode": "carrier pigeon"}); !traceUndecidable(got) || stoppedStep(got) != stepProtocol || !strings.Contains(got.Concise, `"carrier pigeon"`) {
		t.Errorf("mode nobody reviewed: %s", got.Concise)
	}
	if got := ask(map[string]string{"mode": "web"}); traceUndecidable(got) || stoppedStep(got) != stepProtocol {
		t.Errorf("a web box refuses UDP: %s", got.Concise)
	}
}

// Some traffic is taken only after somebody turned it on, and no setting of a design says whether that is so.
func TestCheckHop_AProtocolThatHasToBeTurnedOn(t *testing.T) {
	const because = "The box takes datagrams only when that is turned on, and the design does not say."
	box := boxRecord()
	box.MayAccept = []OptionalTraffic{{Kind: TrafficUDP, When: SettingMatch{"mode": {"web"}}, Port: 443, Because: because, Evidence: cite("turn on datagrams")}}
	cat := NewServiceCatalogue([]CatalogueService{{ID: "box", Name: "Box", Provider: "cloud", Record: box}})
	web := map[string]string{"mode": "web"}
	for _, c := range []struct {
		name     string
		settings map[string]string
		protocol string
		port     int
		want     TraceDecision
		says     string
	}{
		{"on its port", web, "udp", 443, TraceNotAssessable, strings.TrimSuffix(because, ".")},
		{"the port is not stated, so it may be that one", web, "udp", 0, TraceNotAssessable, strings.TrimSuffix(because, ".")},
		{"on another port", web, "udp", 53, TraceDeny, "Box takes HTTP requests, not UDP"},
		{"TCP is not asked about", web, "tcp", 443, TraceAllow, "Box takes TCP"},
		{"in the mode that takes it anyway", map[string]string{"mode": "datagram"}, "udp", 443, TraceAllow, "Box takes UDP"},
		{"the mode is not stated", nil, "udp", 443, TraceNotAssessable, "the design does not state the listener mode of b"},
	} {
		got := CheckHop(hopDesign{bService: "box", bSettings: c.settings, intoB: allIn}.ir(), cat, Hop{To: "b", SourceCIDR: "0.0.0.0/0", Protocol: c.protocol, Port: c.port})
		step, ok := stepNamed(got, stepProtocol)
		if !ok || step.Decision != c.want || !strings.Contains(step.Reason, c.says) || (c.want == TraceNotAssessable && (!traceUndecidable(got) || stoppedStep(got) != stepProtocol)) {
			t.Errorf("%s: got %s (%s), want %s because %q: %s", c.name, step.Decision, step.Reason, c.want, c.says, got.Concise)
		}
	}
}

// A port nobody stated is not a port: no rule may be matched against it.
func TestCheckHop_WithoutAPortTheNetworkCannotBeChecked(t *testing.T) {
	ir := hopDesign{aService: "fn", bService: "site", intoB: []string{"tcp:80"}}.ir()
	got := CheckHop(ir, inventedCatalogue(), Hop{From: "a", To: "b", Protocol: "tcp"})
	if got.Allowed || got.Network != NetworkCouldNotCheck || got.NetworkStep != "port" || got.Connection.Verdict != ConnectionPossible {
		t.Errorf("no port: network = %s at %q, connection = %s", got.Network, got.NetworkStep, got.Connection.Verdict)
	}
}

// Stating a port would not help when Preflight does not work out the traffic of one end at all, so that is what is said.
func TestCheckHop_ANetworkThatIsNotModelledIsSaidBeforeAMissingPort(t *testing.T) {
	for _, unmodelled := range []string{"a", "b"} {
		ir := hopDesign{aService: "fn", bService: "site", intoB: allIn}.ir()
		for i := range ir.Nodes {
			if ir.Nodes[i].ID == unmodelled {
				ir.Nodes[i].RawAttributes = map[string]any{"capability_level": string(CapabilityMetadataOnly)}
			}
		}
		got := CheckHop(ir, inventedCatalogue(), Hop{From: "a", To: "b", Protocol: "tcp"})
		if got.Allowed || got.Network != NetworkCouldNotCheck || got.NetworkStep != "capability_check" || !strings.Contains(got.NetworkReason, trafficNotModelled(unmodelled)) {
			t.Errorf("%s not modelled, no port: allowed=%v network=%s at %s: %s", unmodelled, got.Allowed, got.Network, got.NetworkStep, got.NetworkReason)
		}
	}
}

func TestCheckHop_MissingComponents(t *testing.T) {
	ir := hopDesign{aService: "fn", bService: "site", intoB: allIn}.ir()
	for _, h := range []Hop{{From: "a", To: "gone"}, {From: "gone", To: "b"}, {From: "gone", To: JourneyInternetSentinel}, {From: JourneyInternetSentinel, To: JourneyInternetSentinel}} {
		h.Protocol, h.Port = "tcp", 443
		got := CheckHop(ir, inventedCatalogue(), h)
		if got.Allowed || !traceUndecidable(got) || got.Connection != nil || got.Network != NetworkCouldNotCheck || !strings.Contains(got.NetworkReason, "is not in the design") {
			t.Errorf("%s -> %s = %+v, want could not be checked with no connection answer", h.From, h.To, got)
		}
	}
}

func TestCheckHop_SameAnswerEveryTimeAndInAnyOrder(t *testing.T) {
	for _, purpose := range []ConnectionPurpose{"", PurposeEvent} {
		ir := hopDesign{aService: "out", bService: "in", intoB: allIn}.ir()
		h := Hop{From: "a", To: "b", Purpose: purpose, Protocol: "tcp", Port: 5001}
		first := CheckHop(ir, openerCatalogue(), h)
		slices.Reverse(ir.Nodes)
		slices.Reverse(ir.Edges)
		if again := CheckHop(ir, openerCatalogue(), h); !reflect.DeepEqual(first, again) {
			t.Errorf("purpose %q: %+v, then %+v", purpose, first, again)
		}
	}
}

// Every assertion CheckHop makes says where it comes from.
func TestCheckHop_EveryStepHasProvenance(t *testing.T) {
	ir := hopDesign{aService: "out", bService: "in", intoB: allIn}.ir()
	for _, cat := range []ServiceCatalogue{openerCatalogue(), {}} {
		for _, s := range CheckHop(ir, cat, Hop{From: "a", To: "b", Protocol: "tcp", Port: 5001}).Steps {
			if s.Provenance.Kind == "" || s.Provenance.Source == "" {
				t.Errorf("step %s has no provenance", s.Step)
			}
		}
	}
}

// A gateway or a VPN is part of the network, not a service to connect to. What the network checks say about it comes
// first, and an open network still does not make it a connection that works.
func TestCheckHop_APartOfTheNetwork(t *testing.T) {
	ir := hopDesign{aService: "fn", bService: "net", intoB: allIn}.ir()
	hop := Hop{From: "a", To: "b", Edge: EdgeTypeRoutesTo, Protocol: "tcp", Port: 443}
	open := CheckHop(ir, inventedCatalogue(), hop)
	if open.Allowed || !traceUndecidable(open) || open.Network != NetworkOpen || !strings.Contains(open.Concise, "part of the network") {
		t.Errorf("open network: allowed=%v network=%s %q", open.Allowed, open.Network, open.Concise)
	}
	for i := range ir.Nodes {
		if ir.Nodes[i].ID == "b" {
			ir.Nodes[i].RawAttributes = nil // its traffic is not modelled
		}
	}
	unmodelled := CheckHop(ir, inventedCatalogue(), hop)
	if unmodelled.Allowed || !traceUndecidable(unmodelled) || !strings.Contains(unmodelled.Concise, "the network traffic of b is not modelled") {
		t.Errorf("not modelled: allowed=%v %q", unmodelled.Allowed, unmodelled.Concise)
	}
	if s, ok := stepNamed(unmodelled, stepConnection); !ok || s.Decision != TraceNotAssessable {
		t.Errorf("the connection step must stay in the list: %+v", unmodelled.Steps)
	}
}

// The answer names the port of the end that is called, and no port at all when nobody checked one.
func TestCheckHop_AnAllowedAnswerSaysOnlyWhatWasChecked(t *testing.T) {
	ir := hopDesign{aService: "out", bService: "in", intoA: allIn, intoB: allIn}.ir()
	say := func(p ConnectionPurpose) string {
		got := CheckHop(ir, openerCatalogue(), Hop{From: "a", To: "b", Purpose: p, Protocol: "tcp", Port: 5001})
		if !got.Allowed {
			t.Fatalf("purpose %q: %s", p, got.Concise)
		}
		return got.Concise
	}
	if got := say(PurposeRequest); got != "Allowed: a -> b:5001/tcp reaches its destination." {
		t.Errorf("a calls b: %q", got)
	}
	if got := say(PurposeEvent); got != "Allowed: a -> b reaches its destination. b opens the connection, to a:5001/tcp." {
		t.Errorf("b polls a: %q", got)
	}
	if got := say(PurposeLogOrExport); got != "Allowed: a -> b reaches its destination, delivered by the provider." {
		t.Errorf("the provider delivers: %q", got)
	}
}

// When the network refuses the request, it does not matter that nobody knows which protocols the service takes.
func TestCheckHop_ABlockedNetworkDecidesOverAnUnknownProtocol(t *testing.T) {
	call := DocumentedConnection{Mechanism: "call", Summary: "Out calls Box.", To: []ServiceRef{{ID: "box"}}, Purposes: []string{useRequest},
		Opener: OpenerSource, Sender: SenderService, Evidence: cite("call")}
	cat := NewServiceCatalogue([]CatalogueService{{ID: "out", Name: "Out", Provider: "cloud", Record: &ServiceRecord{ID: "out", Connections: []DocumentedConnection{call}}},
		{ID: "box", Name: "Box", Provider: "cloud", Record: boxRecord()}})
	got := CheckHop(hopDesign{aService: "out", bService: "box"}.ir(), cat, Hop{From: "a", To: "b", Protocol: "udp", Port: 443})
	if s, ok := stepNamed(got, stepProtocol); !ok || s.Decision != TraceNotAssessable || got.Network != NetworkBlocked {
		t.Fatalf("premise: the protocol is unknown and the network blocks it, got %+v", got)
	}
	if traceUndecidable(got) || stoppedStep(got) != got.NetworkStep || !strings.HasPrefix(got.Concise, "Blocked at ") || !strings.Contains(got.Concise, got.NetworkReason) {
		t.Errorf("answer = %q at %q, want the network's refusal", got.Concise, stoppedStep(got))
	}
	// A connection nobody could judge is still not a refusal, whatever the network says.
	got = CheckHop(hopDesign{aService: "bare", bService: "bare"}.ir(), inventedCatalogue(), Hop{From: "a", To: "b", Protocol: "tcp", Port: 443})
	if got.Network != NetworkBlocked || !traceUndecidable(got) || stoppedStep(got) != stepConnection {
		t.Errorf("unknown connection: %q at %q", got.Concise, stoppedStep(got))
	}
}

// The answer for a pair that is only documented for copying data is about that use, and says so.
func TestCheckHop_AnAnswerForACopyOnlyPairSaysSo(t *testing.T) {
	copyOnly := DocumentedConnection{Mechanism: "copy", Summary: "In copies Out's data.", To: []ServiceRef{{ID: "in"}}, Purposes: []string{useReplication},
		Opener: OpenerTarget, Sender: SenderService, Evidence: cite("copy")}
	tcp := []AcceptedTraffic{{Kind: TrafficTCP, Evidence: cite("tcp")}}
	cat := NewServiceCatalogue([]CatalogueService{{ID: "out", Name: "Out", Provider: "cloud", Record: &ServiceRecord{ID: "out", Accepts: tcp, Connections: []DocumentedConnection{copyOnly}}},
		{ID: "in", Name: "In", Provider: "cloud", Record: &ServiceRecord{ID: "in", Accepts: tcp}}})
	ir := hopDesign{aService: "out", bService: "in", intoA: allIn, intoB: allIn}.ir()
	hop := Hop{From: "a", To: "b", Protocol: "tcp", Port: 5001}
	if got := CheckHop(ir, cat, hop); !got.Allowed || !strings.Contains(got.NetworkReason, "documented only for replication") {
		t.Errorf("not stated: %q", got.NetworkReason)
	}
	hop.Purpose = PurposeReplication
	if got := CheckHop(ir, cat, hop); !got.Allowed || strings.Contains(got.NetworkReason, "documented only for") {
		t.Errorf("stated as replication: %q", got.NetworkReason)
	}
}

// Taking a connection to run over TCP is an assumption, so the answer says it was made.
func TestCheckHop_AnAssumedProtocolIsSaid(t *testing.T) {
	call := DocumentedConnection{Mechanism: "call", Summary: "Out calls Bare.", To: []ServiceRef{{ID: "bare"}}, Purposes: []string{useRequest},
		Opener: OpenerSource, Sender: SenderService, Evidence: cite("call")}
	cat := NewServiceCatalogue([]CatalogueService{{ID: "out", Name: "Out", Provider: "cloud", Record: &ServiceRecord{ID: "out", Connections: []DocumentedConnection{call}}},
		{ID: "bare", Name: "Bare", Provider: "cloud"}})
	got := CheckHop(hopDesign{aService: "out", bService: "bare", intoB: allIn}.ir(), cat, Hop{From: "a", To: "b", Protocol: "tcp", Port: 5001})
	if s, ok := stepNamed(got, stepProtocol); !ok || s.Provenance.Kind != KindAssumed || !got.Allowed {
		t.Fatalf("premise: TCP is assumed and the hop goes through, got %+v", got)
	}
	if !strings.Contains(got.NetworkReason, "taken to run over TCP") {
		t.Errorf("network reason %q does not say the protocol is assumed", got.NetworkReason)
	}
}

func TestCheckHop_ProtocolNamesIgnoreCase(t *testing.T) {
	ir := hopDesign{aService: "fn", bService: "site", intoB: allIn}.ir()
	hop := Hop{From: "a", To: "b", Protocol: "tcp", Port: 443}
	want := CheckHop(ir, inventedCatalogue(), hop)
	hop.Protocol = " TCP "
	if got := CheckHop(ir, inventedCatalogue(), hop); !got.Allowed || !reflect.DeepEqual(got, want) {
		t.Errorf("TCP: %s", got.Concise)
	}
}

func TestCheckHop_TheInternetAtBothEnds(t *testing.T) {
	for _, from := range []string{"", JourneyInternetSentinel} {
		got := CheckHop(hopDesign{}.ir(), inventedCatalogue(), Hop{From: from, To: JourneyInternetSentinel, Protocol: "tcp", Port: 443})
		if got.Allowed || !traceUndecidable(got) || !strings.HasPrefix(got.Concise, "Couldn't check internet: both ends are the internet") {
			t.Errorf("from %q: %q", from, got.Concise)
		}
	}
}

// A pair nobody reviewed for application traffic, documented only for a copy the target opens: the copy getting through
// says nothing about a call from the source, which may be what the arrow means.
func TestCheckHop_ACopyThatGetsThroughDoesNotHideABlockedCall(t *testing.T) {
	copyOnly := DocumentedConnection{Mechanism: "copy", Summary: "In copies Out's data.", To: []ServiceRef{{ID: "in"}}, Purposes: []string{useReplication},
		Opener: OpenerTarget, Sender: SenderService, Evidence: cite("copy")}
	check := func(out ServiceRecord, purpose ConnectionPurpose, intoB []string) Trace {
		tcp := []AcceptedTraffic{{Kind: TrafficTCP, Evidence: cite("tcp")}}
		out.ID, out.Accepts, out.Connections = "out", tcp, []DocumentedConnection{copyOnly}
		cat := NewServiceCatalogue([]CatalogueService{{ID: "out", Name: "Out", Provider: "cloud", Record: &out},
			{ID: "in", Name: "In", Provider: "cloud", Record: &ServiceRecord{ID: "in", Accepts: tcp, Inbound: fullSurvey("what In brings in")}}})
		return CheckHop(hopDesign{aService: "out", bService: "in", intoA: allIn, intoB: intoB}.ir(), cat, Hop{From: "a", To: "b", Purpose: purpose, Protocol: "tcp", Port: 5001})
	}
	unreviewed, surveyed := ServiceRecord{}, ServiceRecord{Outbound: fullSurvey("everything Out sends")}
	got := check(unreviewed, "", nil)
	if got.Allowed || !traceUndecidable(got) || got.Network != NetworkCouldNotCheck || !strings.Contains(got.NetworkReason, "only for replication") ||
		!strings.Contains(got.NetworkReason, "no inbound security group rule") {
		t.Errorf("nothing may enter b: allowed=%v %q, want could not be checked", got.Allowed, got.NetworkReason)
	}
	for name, ok := range map[string]Trace{
		"b is open to calls as well":                       check(unreviewed, "", allIn),
		"stated as replication":                            check(unreviewed, PurposeReplication, nil),
		"nothing else is possible, so it can only be that": check(surveyed, "", nil),
	} {
		if !ok.Allowed {
			t.Errorf("%s: %q, want allowed", name, ok.Concise)
		}
	}
}
