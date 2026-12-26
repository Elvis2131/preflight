package core

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// drawing is a design made of parts, each in a subnet of its own in one VPC, behind a security group of its own that
// lets everything in and out until shut is called.
type drawing struct{ ir *IR }

func newDrawing() *drawing {
	d := &drawing{&IR{SchemaVersion: "1.5.0", VersionNumber: 1, VersionHash: "h"}}
	d.node("vpc", NodeTypeNetworkBoundary, map[string]any{"network_role": "vpc"})
	return d
}

func (d *drawing) node(id string, t NodeType, attrs map[string]any) *Node {
	d.ir.Nodes = append(d.ir.Nodes, Node{ID: id, Type: t, Resolution: ResolutionKnown, RawAttributes: attrs, Provenance: NewProvenance(KindStated, DrawnDesignSource)})
	return &d.ir.Nodes[len(d.ir.Nodes)-1]
}

func (d *drawing) edge(t EdgeType, from, to string, purpose ConnectionPurpose) *drawing {
	id := fmt.Sprintf("%s:%s>%s:%s", t, from, to, purpose)
	d.ir.Edges = append(d.ir.Edges, Edge{ID: id, Type: t, From: from, To: to, Purpose: purpose, Resolution: ResolutionKnown, Provenance: NewProvenance(KindStated, DrawnDesignSource)})
	return d
}

func openRule(direction string) map[string]any {
	return map[string]any{"direction": direction, "protocol": "-1", "from_port": 0, "to_port": 0, "cidr_blocks": []any{"0.0.0.0/0"}}
}

// part adds a component of a service. settings are key, value pairs.
func (d *drawing) part(id, service string, settings ...string) *drawing {
	n := d.node(id, NodeTypeCompute, map[string]any{"capability_level": string(CapabilityRequestSimulation)})
	if service != "" {
		n.Service = &NodeService{ID: service, Provenance: n.Provenance}
		for i := 0; i < len(settings); i += 2 {
			n.Service.Settings = append(n.Service.Settings, NodeServiceSetting{Key: settings[i], Value: settings[i+1], Provenance: n.Provenance})
		}
	}
	d.node("net_"+id, NodeTypeNetworkBoundary, map[string]any{"network_role": "subnet", "cidr_block": fmt.Sprintf("10.0.%d.0/24", len(d.ir.Nodes))})
	d.node("sg_"+id, NodeTypeNetworkBoundary, map[string]any{"security_group_rules": []map[string]any{openRule("ingress"), openRule("egress")}})
	return d.edge(EdgeTypeContainedIn, id, "net_"+id, "").edge(EdgeTypeContainedIn, "net_"+id, "vpc", "").edge(EdgeTypeDependsOn, id, "sg_"+id, "")
}

// record adds a DNS record: a name is looked up there.
func (d *drawing) record(id string) *drawing {
	d.node(id, NodeTypeDNS, map[string]any{"network_role": NetworkRoleNameResolution, "capability_level": string(CapabilityRequestSimulation)})
	return d
}

// arrow draws "a>b" as traffic that says nothing about its purpose.
func (d *drawing) arrow(pairs ...string) *drawing {
	for _, p := range pairs {
		from, to, _ := strings.Cut(p, ">")
		d.edge(EdgeTypeRoutesTo, from, to, "")
	}
	return d
}

// shut lets nothing into a component any more.
func (d *drawing) shut(id string) *drawing {
	for i := range d.ir.Nodes {
		if d.ir.Nodes[i].ID == "sg_"+id {
			d.ir.Nodes[i].RawAttributes = map[string]any{"security_group_rules": []map[string]any{openRule("egress")}}
		}
	}
	return d
}

// only lets TCP into a component on one port and nothing else.
func (d *drawing) only(id string, port int) *drawing {
	d.shut(id)
	for i := range d.ir.Nodes {
		if d.ir.Nodes[i].ID == "sg_"+id {
			d.ir.Nodes[i].RawAttributes = map[string]any{"security_group_rules": []map[string]any{openRule("egress"),
				{"direction": "ingress", "protocol": "tcp", "from_port": port, "to_port": port, "cidr_blocks": []any{"0.0.0.0/0"}}}}
		}
	}
	return d
}

// public gives a component a public address and its subnet a route to an internet gateway.
func (d *drawing) public(id string) *drawing {
	for i := range d.ir.Nodes {
		if n := &d.ir.Nodes[i]; n.ID == id {
			n.RawAttributes["public_address_model"], n.RawAttributes["associate_public_ip_address"] = "launch_attribute", true
		}
	}
	d.node("gateway_"+id, NodeTypeNetworkBoundary, map[string]any{"network_role": "internet_gateway"})
	d.node("table_"+id, NodeTypeNetworkBoundary, map[string]any{"network_role": "route_table"})
	d.edge(EdgeTypeContainedIn, "gateway_"+id, "vpc", "").edge(EdgeTypeContainedIn, "table_"+id, "vpc", "").
		edge(EdgeTypeDependsOn, "net_"+id, "table_"+id, "").edge(EdgeTypeRoutesTo, "table_"+id, "gateway_"+id, "")
	d.ir.Edges[len(d.ir.Edges)-1].RawAttributes = map[string]any{"destination_cidr": "0.0.0.0/0", "target_kind": "internet_gateway"}
	return d
}

func (d *drawing) check(journeys ...DeclaredJourney) DesignCheck {
	return CheckDesign(d.ir, inventedCatalogue(), Workload{Journeys: journeys})
}

func (r DesignCheck) between(t *testing.T, from, to string) CheckedConnection {
	t.Helper()
	i := slices.IndexFunc(r.Connections, func(c CheckedConnection) bool { return c.From == from && c.To == to })
	if i < 0 {
		t.Fatalf("no connection from %s to %s in %+v", from, to, r.Connections)
	}
	return r.Connections[i]
}

func journeyOver(id, protocol string, port int, path ...string) DeclaredJourney {
	return DeclaredJourney{ID: id, Name: "Journey " + id, Path: path, Protocol: protocol, Port: port, Criticality: "tier1"}
}

// everyKind has one connection for each answer there is.
func everyKind() *drawing {
	return newDrawing().
		part("app", "fn").part("open", "db", "engine", "alpha").part("closed", "db", "engine", "beta").part("table", "store").
		part("raw", "lb", "kind", "raw").part("new", "bare").part("page", "site").
		shut("closed").
		arrow("app>open", "app>closed", "app>table", "open>table", "raw>app", "new>page")
}

func TestCheckDesign_OneAnswerPerConnection(t *testing.T) {
	got := everyKind().check()
	for _, c := range []struct {
		from, to string
		status   HopStatus
		network  NetworkAnswer
		says     string
	}{
		{"app", "open", HopWorks, NetworkOpen, "reaches its destination"},
		{"app", "closed", HopBlocked, NetworkBlocked, "no inbound security group rule"},
		{"app", "table", HopNetworkNotChecked, NetworkCouldNotCheck, "an address the provider runs"},
		{"open", "table", HopNoDocumentedWay, NetworkNotReached, "We found no documented way"},
		{"raw", "app", HopNotSupported, NetworkNotReached, "cannot call a function"},
		{"new", "page", HopCouldNotCheck, NetworkOpen, "has not reviewed"},
	} {
		h := got.between(t, c.from, c.to)
		if h.Status != c.status || h.Network.Answer != c.network || h.Network.Reason == "" || !strings.Contains(h.Reason, c.says) {
			t.Errorf("%s -> %s: %s, network %s (%s): %q\nwant %s, network %s, saying %q", c.from, c.to, h.Status, h.Network.Answer, h.Network.Reason, h.Reason, c.status, c.network, c.says)
		}
		if h.Check == nil || h.EdgeID == "" || h.Provenance.Kind != KindDerived {
			t.Errorf("%s -> %s: not a complete answer: %+v", c.from, c.to, h)
		}
	}
	if open, closed := got.between(t, "app", "open").Network.At, got.between(t, "app", "closed").Network.At; open != "" || closed != "closed" {
		t.Errorf("decided at %q and %q, want nowhere for what is open and the part that lets nothing in", open, closed)
	}
	if want := (HopCounts{Works: 1, NetworkNotChecked: 1, Blocked: 1, NoDocumentedWay: 1, NotSupported: 1, CouldNotCheck: 1}); got.Counts != want || len(got.Connections) != 6 {
		t.Errorf("counts = %+v of %d, want one of each", got.Counts, len(got.Connections))
	}
	if got.Status != DesignProblemsFound {
		t.Errorf("status = %s", got.Status)
	}
}

// "All connections work" is only said when every one was checked and works.
func TestCheckDesign_NeverWorksWhileSomethingIsWrongOrUnchecked(t *testing.T) {
	good := func() *drawing {
		return newDrawing().part("app", "fn").part("db", "db", "engine", "alpha").arrow("app>db")
	}
	bad := func(d *drawing) *drawing { return d.part("t", "store").arrow("db>t") }
	withFallback := func(path ...string) []DeclaredJourney {
		j := journeyOver("j", "tcp", 5001, "app", "db")
		j.Fallback = &JourneyFallback{Description: "the other way", Path: path}
		return []DeclaredJourney{j}
	}
	unchecked := func(d *drawing) *drawing { return d.part("new", "bare").arrow("new>db") }
	cases := []struct {
		name     string
		design   *drawing
		journeys []DeclaredJourney
		want     DesignStatus
	}{
		{"every connection works", good(), nil, DesignAllWork},
		{"one is undocumented", bad(good()), nil, DesignProblemsFound},
		{"one could not be checked", unchecked(good()), nil, DesignNotAllChecked},
		{"one of each", unchecked(bad(good())), nil, DesignProblemsFound},
		{"one makes sense but its network was not checked", good().part("t", "store").arrow("app>t"), nil, DesignNotAllChecked},
		{"one is blocked", good().shut("db"), nil, DesignProblemsFound},
		{"an arrow that says nothing about traffic", good().part("other", "site").edge(EdgeTypeDependsOn, "app", "other", ""), nil, DesignNotAllChecked},
		{"nothing is connected", newDrawing().part("app", "fn").part("db", "db"), nil, DesignNotAllChecked},
		{"nothing is drawn", &drawing{&IR{}}, nil, DesignNotAllChecked},
		{"a journey that works", good(), []DeclaredJourney{journeyOver("j", "tcp", 5001, "app", "db")}, DesignAllWork},
		{"a journey over a connection nobody drew", good().part("page", "site"), []DeclaredJourney{journeyOver("j", "tcp", 80, "app", "page")}, DesignProblemsFound},
		{"a journey that could not be checked", good(), []DeclaredJourney{journeyOver("j", "sctp", 1, "app", "db"), journeyOver("k", "tcp", 5001, "app", "db")}, DesignNotAllChecked},
		{"a connection to something the design does not have", good().arrow("app>gone"), nil, DesignNotAllChecked},
		{"an arrow with no start", good().public("app").arrow(">app"), nil, DesignNotAllChecked},
		{"an arrow with no end", good().arrow("app>"), nil, DesignNotAllChecked},
		{"an arrow that does not say what it is", good().edge("", "app", "db", ""), nil, DesignNotAllChecked},
		{"a journey to two parts that both work", good().part("db2", "db", "engine", "alpha").arrow("app>db2"),
			[]DeclaredJourney{journeyOver("j", "tcp", 5001, "app", "db|db2")}, DesignAllWork},
		{"a journey to two parts, one of them not connected", good().part("db2", "db", "engine", "alpha"),
			[]DeclaredJourney{journeyOver("j", "tcp", 5001, "app", "db|db2")}, DesignProblemsFound},
		{"a journey to two parts, one of them not in the design", good(), []DeclaredJourney{journeyOver("j", "tcp", 5001, "app", "db|gone")}, DesignNotAllChecked},
		{"a journey from two parts, one of them not in the design", good(), []DeclaredJourney{journeyOver("j", "tcp", 5001, "app|gone", "db")}, DesignNotAllChecked},
		{"a journey to two parts, one joined by \"depends on\" only", good().part("db2", "db", "engine", "alpha").edge(EdgeTypeDependsOn, "app", "db2", ""),
			[]DeclaredJourney{journeyOver("j", "tcp", 5001, "app", "db|db2")}, DesignNotAllChecked},
		{"a journey with another way that works too", good().part("db2", "db", "engine", "alpha").arrow("app>db2"), withFallback("app", "db2"), DesignAllWork},
		{"a journey whose other way is shut", good().part("db2", "db", "engine", "alpha").shut("db2"), withFallback("app", "db2"), DesignProblemsFound},
		{"a journey whose other way is not in the design", good(), withFallback("app", "gone"), DesignNotAllChecked},
		{"a journey whose other way leads to two parts, one of them not in the design", good(), withFallback("app", "db|gone"), DesignNotAllChecked},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.design.check(c.journeys...); got.Status != c.want {
				t.Errorf("status = %s, want %s: %+v", got.Status, c.want, got.Counts)
			}
		})
	}
	shut := good().part("db2", "db", "engine", "alpha").shut("db2").check(append([]DeclaredJourney{journeyOver("k", "tcp", 5001, "app", "db")}, withFallback("app", "db2")...)...)
	if len(shut.Journeys) != 2 || !shut.Journeys[1].Flows || len(shut.Fallbacks) != 1 || shut.Fallbacks[0].JourneyID != "j" || shut.Fallbacks[0].BlockedAt != "db2" || shut.Fallbacks[0].BlockedReason == "" {
		t.Errorf("the answer does not say what is wrong with the other way: %+v", shut.Fallbacks)
	}
	if got := CheckDesign(good().ir, ServiceCatalogue{}, Workload{}); got.Status != DesignNotAllChecked || got.Counts.CouldNotCheck != 1 {
		t.Errorf("with nothing known about any service: %s, %+v", got.Status, got.Counts)
	}
}

func TestCheckDesign_WhereThePortComesFrom(t *testing.T) {
	design := func() *drawing {
		return newDrawing().part("app", "fn").part("job", "fn").part("other", "fn").part("db", "db", "engine", "alpha").part("page", "site").part("table", "store").
			part("unnamed", "db").arrow("app>db", "job>db", "app>page", "app>table", "other>page", "app>unnamed").
			only("db", 5001).only("page", 80).only("unnamed", 5001) // so that the answers depend on the port
	}
	cases := []struct {
		name     string
		journeys []DeclaredJourney
		from, to string
		source   PortSource
		number   int
		says     string // in the port's reason
	}{
		{"nobody states one: the documented default", nil, "app", "db", PortAssumed, 5001, "Documented default port"},
		{"a journey over this connection states it", []DeclaredJourney{journeyOver("j", "tcp", 6000, "app", "db")}, "app", "db", PortStated, 6000, "Journey j"},
		{"a journey to the same component states it", []DeclaredJourney{journeyOver("j", "tcp", 6000, "app", "db")}, "job", "db", PortStated, 6000, "Journey j"},
		{"its own journey wins over another one", []DeclaredJourney{journeyOver("j", "tcp", 6000, "app", "db"), journeyOver("k", "tcp", 7000, "job", "db")}, "job", "db", PortStated, 7000, "Journey k"},
		{"journeys that disagree settle nothing", []DeclaredJourney{journeyOver("j", "tcp", 80, "app", "page"), journeyOver("k", "tcp", 81, "job", "page")}, "other", "page", PortUnknown, 0, "80, 81"},
		{"nor does the default then", []DeclaredJourney{journeyOver("j", "tcp", 6000, "app", "db"), journeyOver("k", "tcp", 7000, "other", "db")}, "job", "db", PortUnknown, 0, "6000, 7000"},
		{"no journey and no default", nil, "app", "page", PortUnknown, 0, "no default"},
		{"the default depends on a setting nobody states", nil, "app", "unnamed", PortUnknown, 0, "Which port? The provider uses 5001 for Alpha and Gamma and 5002 for Beta. Say which database engine unnamed runs."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := design().check(c.journeys...).between(t, c.from, c.to)
			if got.Port == nil || got.Port.Source != c.source || got.Port.Number != c.number || !strings.Contains(got.Port.Provenance.Reason, c.says) {
				t.Fatalf("port = %+v, want %s %d saying %q", got.Port, c.source, c.number, c.says)
			}
			if kind := map[PortSource]Kind{PortStated: KindStated, PortAssumed: KindAssumed, PortUnknown: KindDerived}[c.source]; got.Port.Provenance.Kind != kind {
				t.Errorf("provenance = %s, want %s", got.Port.Provenance.Kind, kind)
			}
			if cited := len(got.Port.Evidence) > 0; cited != (c.source == PortAssumed) {
				t.Errorf("evidence = %+v", got.Port.Evidence)
			}
		})
	}

	// The setting that decides is listed, so that it can be stated where the port is asked for.
	p := design().check().between(t, "app", "unnamed").Port
	if len(p.MissingSettings) != 1 || p.MissingSettings[0].End != "target" || p.MissingSettings[0].Key != "engine" || p.MissingSettings[0].Label != "database engine" || len(p.MissingSettings[0].Values) != 3 {
		t.Errorf("settings that decide the port = %+v", p.MissingSettings)
	}
	for _, id := range []string{"db", "page"} {
		if p := design().check().between(t, "app", id).Port; len(p.MissingSettings) != 0 {
			t.Errorf("%s: no setting decides the port, and %+v is listed", id, p.MissingSettings)
		}
	}

	got := design().check()
	if h := got.between(t, "app", "page"); h.Status != HopNetworkNotChecked || h.Network.Answer != NetworkCouldNotCheck ||
		!strings.HasPrefix(h.Network.Reason, "Which port? ") || !strings.Contains(h.Reason, "no port is known") {
		t.Errorf("no port is known: %+v", h)
	}
	if h := got.between(t, "app", "table"); h.Port != nil || h.Status != HopNetworkNotChecked {
		t.Errorf("no port is checked on a call to the provider's API: %+v", h.Port)
	}
	// An answer that rests on a port nobody stated says so.
	if h := design().shut("db").check().between(t, "app", "db"); h.Status != HopBlocked || !strings.Contains(h.Reason, "5001") || !strings.Contains(h.Reason, "was not stated") {
		t.Errorf("blocked on an assumed port: %s, %q", h.Status, h.Reason)
	}
}

// A port is asked for only when stating one would settle the answer. Otherwise the answer names what stands in the way.
func TestCheckDesign_APortIsAskedForOnlyWhenItWouldSettleTheAnswer(t *testing.T) {
	loose := func(d *drawing, id string) *drawing { // id is in no subnet
		d.ir.Edges = slices.DeleteFunc(d.ir.Edges, func(e Edge) bool { return e.Type == EdgeTypeContainedIn && e.From == id })
		return d
	}
	bare := func(d *drawing, id string) *drawing { // id has no security group
		d.ir.Edges = slices.DeleteFunc(d.ir.Edges, func(e Edge) bool { return e.Type == EdgeTypeDependsOn && e.From == id })
		return d
	}
	halfOpen := func(d *drawing, id string) *drawing { // whether the caller's address is let in is not known, on any port
		d.shut(id)
		for i := range d.ir.Nodes {
			if d.ir.Nodes[i].ID == "sg_"+id {
				d.ir.Nodes[i].RawAttributes = map[string]any{"security_group_rules": []map[string]any{openRule("egress"),
					{"direction": "ingress", "protocol": "-1", "from_port": 0, "to_port": 0, "cidr_blocks": []any{"10.0.2.0/25"}}}}
			}
		}
		return d
	}
	base := func(to ...string) *drawing {
		return newDrawing().part("app", "fn").part("x", to[0], to[1:]...).arrow("app>x")
	}
	cases := []struct {
		name     string
		d        *drawing
		asks     bool
		says, no string // in the network reason
	}{
		{"it is all that is missing", base("db").only("x", 5002), true, "Which port? The provider uses", ""},
		{"no default is documented", base("site").only("x", 5001), true, "no default port is documented for x", ""},
		{"nobody knows where one end runs", loose(base("db"), "x"), false, "x", "port"},
		{"nobody knows what lets the traffic in", bare(base("db"), "x"), false, "the design shows no security group with rules for x", "port"},
		{"whether the caller is let in is not known on any port", halfOpen(base("db"), "x"), false, "only part of", "port"},
		{"nobody knows whether the two connect", base("nobody_reviewed_this").only("x", 80), false, "Stating one would not settle whether this works", "Which port?"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.d.check().between(t, "app", "x")
			if asks := got.Port != nil && got.Port.Source == PortUnknown; asks != c.asks {
				t.Errorf("asks for a port = %v, want %v: %+v", asks, c.asks, got)
			}
			if !strings.Contains(got.Network.Reason, c.says) || (c.no != "" && strings.Contains(got.Network.Reason, c.no)) {
				t.Errorf("network reason %q, want %q and not %q", got.Network.Reason, c.says, c.no)
			}
			if got.Status != HopNetworkNotChecked && got.Status != HopCouldNotCheck {
				t.Errorf("status = %s", got.Status)
			}
			known := PortForConnection(c.d.ir, inventedCatalogue(), "app", "x", nil)
			if (known.WouldNotSettle == "") != c.asks || !known.Needed {
				t.Errorf("PortForConnection: %+v, want it asked for: %v", known, c.asks)
			}
			if !c.asks {
				return
			}
			// It is asked for because some port gets an answer.
			settled := false
			for _, port := range []int{5001, 5002} {
				s := c.d.check(journeyOver("j", "tcp", port, "app", "x")).between(t, "app", "x").Status
				settled = settled || s == HopWorks || s == HopBlocked
			}
			if !settled {
				t.Error("neither port gets an answer, so why ask")
			}
		})
	}
}

// callingCatalogue has code, a queue that code collects from (the code opens the connection) and that can also call code
// itself, and the names of a DNS service.
func callingCatalogue() ServiceCatalogue {
	toCode := []ServiceRef{{RunsCustomerCode: true}}
	return NewServiceCatalogue([]CatalogueService{
		{ID: "code", Name: "Code", Provider: "cloud", Record: &ServiceRecord{ID: "code", RunsCustomerCode: CitedAnswer{Yes: true, Evidence: cite("runs your code")},
			Accepts: []AcceptedTraffic{{Kind: TrafficHTTP, Evidence: cite("a web server")}}}},
		{ID: "queue", Name: "Queue", Provider: "cloud", Record: &ServiceRecord{ID: "queue",
			Accepts: []AcceptedTraffic{{Kind: TrafficTCP, Port: &DocumentedPort{Number: 5671, Evidence: cite("port 5671")}, Evidence: cite("connect to the queue")}},
			Connections: []DocumentedConnection{
				{Mechanism: "collect", Summary: "Code collects messages.", To: toCode, Purposes: []string{useEvent}, Opener: OpenerTarget, Sender: SenderCustomerCode, Evidence: cite("collect messages")},
				{Mechanism: "push", Summary: "The queue calls code.", To: toCode, Purposes: []string{useRequest}, Opener: OpenerSource, Sender: SenderService, Evidence: cite("push messages")}}}},
		{ID: "names", Name: "Names", Provider: "cloud", Record: &ServiceRecord{ID: "names", Connections: []DocumentedConnection{
			{Mechanism: "answer", Summary: "The name service answers with the address.", To: toCode, Purposes: []string{useRequest}, Opener: OpenerServiceSide, OnlyLookup: true, Sender: SenderService, Evidence: cite("answers a lookup")},
			{Mechanism: "sign", Summary: "The name service signs its answers with your queue.", To: []ServiceRef{{ID: "queue"}}, Purposes: []string{useRequest}, Opener: OpenerServiceSide, Sender: SenderService, Evidence: cite("signs its answers")}}}},
	})
}

// A port belongs to the component being called. When the target collects from the source, that is the source: the port
// other traffic to the target uses says nothing about it.
func TestCheckDesign_APortBelongsToTheEndBeingCalled(t *testing.T) {
	design := func() *drawing {
		return newDrawing().part("front", "code").part("app", "code").part("jobs", "queue").part("other", "code").only("app", 8080).only("jobs", 5671).
			arrow("front>app").edge(EdgeTypeRoutesTo, "jobs", "app", PurposeEvent)
	}
	check := func(d *drawing, from, to string, journeys ...DeclaredJourney) CheckedConnection {
		t.Helper()
		return CheckDesign(d.ir, callingCatalogue(), Workload{Journeys: journeys}).between(t, from, to)
	}
	web, collect := journeyOver("web", "tcp", 8080, "front", "app"), journeyOver("collect", "tcp", 5671, "jobs", "app")
	if c := check(design(), "jobs", "app", web); c.Status != HopWorks || c.Port == nil || c.Port.Source != PortAssumed || c.Port.Number != 5671 {
		t.Errorf("the port of the web traffic to app was used to collect from jobs: %s on %+v: %s", c.Status, c.Port, c.Reason)
	}
	if c := check(design(), "front", "app", collect); c.Status != HopNetworkNotChecked || c.Port == nil || c.Port.Source != PortUnknown {
		t.Errorf("the port of jobs was used for the web traffic to app: %s on %+v: %s", c.Status, c.Port, c.Reason)
	}
	if c := check(design().arrow("other>jobs"), "jobs", "app", journeyOver("send", "tcp", 6000, "other", "jobs")); c.Status != HopBlocked || c.Port.Source != PortStated || c.Port.Number != 6000 {
		t.Errorf("a journey states the port of jobs, and app calls jobs: %s on %+v: %s", c.Status, c.Port, c.Reason)
	}
	if c := check(design(), "jobs", "app", collect); c.Status != HopWorks || c.Port.Source != PortStated {
		t.Errorf("a journey over this very connection: %s on %+v: %s", c.Status, c.Port, c.Reason)
	}

	// Two arrows between the same two: the journey is carried by the one its port works for, and says nothing of the other.
	both := design().edge(EdgeTypeRoutesTo, "jobs", "app", PurposeRequest)
	got := CheckDesign(both.ir, callingCatalogue(), Workload{Journeys: []DeclaredJourney{web, journeyOver("push", "tcp", 8080, "jobs", "app")}})
	for _, c := range got.Connections {
		if want := map[ConnectionPurpose]int{"": 8080, PurposeRequest: 8080, PurposeEvent: 5671}[c.Purpose]; c.Status != HopWorks || c.Port.Number != want {
			t.Errorf("%s -> %s for %q: %s on %+v, want port %d: %s", c.From, c.To, c.Purpose, c.Status, c.Port, want, c.Reason)
		}
	}
	if got.Status != DesignAllWork {
		t.Errorf("overall %s", got.Status)
	}
}

// Rules that treat every port alike have an answer without one, so nobody is asked.
func TestCheckDesign_WhenEveryPortGetsTheSameAnswerNoneIsAskedFor(t *testing.T) {
	design := func() *drawing { return newDrawing().part("app", "fn").part("page", "site").arrow("app>page") }
	for name, c := range map[string]struct {
		d      *drawing
		status HopStatus
		says   string
	}{
		"every one gets through": {design(), HopWorks, "app -> page on every TCP port reaches its destination"},
		"none does":              {design().shut("page"), HopBlocked, "no inbound security group rule"},
	} {
		if got := c.d.check().between(t, "app", "page"); got.Status != c.status || got.Port != nil || !strings.Contains(got.Reason, c.says) {
			t.Errorf("%s: %s on %+v: %q", name, got.Status, got.Port, got.Reason)
		}
	}
}

// Two journeys can use one connection differently. It works only when it works for both.
func TestCheckDesign_EveryDeclaredUseOfAConnectionCounts(t *testing.T) {
	d := newDrawing().part("app", "fn").part("db", "db", "engine", "alpha").arrow("app>db")
	for i := range d.ir.Nodes {
		if d.ir.Nodes[i].ID == "sg_db" {
			d.ir.Nodes[i].RawAttributes = map[string]any{"security_group_rules": []map[string]any{openRule("egress"),
				{"direction": "ingress", "protocol": "tcp", "from_port": 5001, "to_port": 5001, "cidr_blocks": []any{"0.0.0.0/0"}}}}
		}
	}
	good, bad := journeyOver("good", "tcp", 5001, "app", "db"), journeyOver("bad", "tcp", 6001, "app", "db")
	if got := d.check(good).between(t, "app", "db"); got.Status != HopWorks {
		t.Fatalf("%+v", got)
	}
	for _, order := range [][]DeclaredJourney{{good, bad}, {bad, good}} {
		if got := d.check(order...).between(t, "app", "db"); got.Status != HopBlocked || got.Port.Number != 6001 {
			t.Errorf("status = %s on port %d, want the one that is blocked", got.Status, got.Port.Number)
		}
	}
}

// Nobody said TCP, so a service that only takes UDP does not refuse it.
func TestCheckDesign_AnUnstatedProtocolIsNeverRefused(t *testing.T) {
	cat := NewServiceCatalogue([]CatalogueService{
		{ID: "code", Name: "Code", Provider: "cloud", Record: &ServiceRecord{ID: "code", RunsCustomerCode: CitedAnswer{Yes: true, Evidence: cite("runs your code")}}},
		{ID: "game", Name: "Game", Provider: "cloud", Record: &ServiceRecord{ID: "game", Accepts: []AcceptedTraffic{{Kind: TrafficUDP, Evidence: cite("takes udp")}}}},
	})
	d := newDrawing().part("a", "code").part("b", "game").arrow("a>b")
	if got := CheckDesign(d.ir, cat, Workload{}).between(t, "a", "b"); got.Status != HopWorks || !strings.Contains(got.Reason, "UDP") {
		t.Errorf("%s: %s", got.Status, got.Reason)
	}
	stated := Workload{Journeys: []DeclaredJourney{journeyOver("j", "tcp", 9, "a", "b")}}
	if got := CheckDesign(d.ir, cat, stated).between(t, "a", "b"); got.Status != HopBlocked {
		t.Errorf("a stated TCP is refused: %s: %s", got.Status, got.Reason)
	}
}

// An arrow with no start is not one from the internet, whatever the components it touches would let in.
func TestCheckDesign_ArrowsWithoutAnEndOrAType(t *testing.T) {
	d := newDrawing().part("app", "code").part("db", "queue").public("app").arrow("app>db", ">app", "app>", "internet>app", "app>internet").edge("", "app", "db", PurposeEvent)
	got := CheckDesign(d.ir, callingCatalogue(), Workload{Journeys: []DeclaredJourney{journeyOver("in", "tcp", 80, JourneyInternetSentinel, "app")}})
	if !got.Journeys[0].Flows {
		t.Fatalf("app is not open to the internet, so this proves nothing: %+v", got.Journeys[0])
	}
	says := map[string]string{">app": "no start", "app>": "no end", "internet>app": "Declare a journey", "app>internet": "Declare a journey", "app>db": "does not know the connection type"}
	for _, c := range got.Connections {
		if c.From == "app" && c.To == "db" && c.Purpose == "" {
			continue
		}
		if c.Status != HopCouldNotCheck || c.Network.Answer != NetworkCouldNotCheck || !strings.Contains(c.Reason, says[c.From+">"+c.To]) || strings.Contains(c.Reason, "at :") {
			t.Errorf("%q -> %q: %s (network %s): %s", c.From, c.To, c.Status, c.Network.Answer, c.Reason)
		}
	}
	if want := (HopCounts{Works: 1, CouldNotCheck: 5}); got.Counts != want || got.Status != DesignNotAllChecked {
		t.Errorf("%s, %+v, want %+v", got.Status, got.Counts, want)
	}
}

func TestCheckDesign_ArrowsThatSayNothingAboutTraffic(t *testing.T) {
	d := newDrawing().part("app", "fn").part("db", "db", "engine", "alpha").part("page", "site").part("alone", "fn").part("role", "who").
		record("name").
		edge(EdgeTypeDependsOn, "app", "db", "").arrow("app>db").
		edge(EdgeTypeDependsOn, "app", "page", "").
		edge(EdgeTypeAuthenticatesVia, "app", "role", "").
		edge(EdgeTypeAuthenticatesVia, "app", "page", "").
		arrow("app>name", "name>page")
	for i := range d.ir.Nodes {
		if d.ir.Nodes[i].ID == "role" {
			d.ir.Nodes[i].Type = NodeTypeIdentity
		}
	}
	got := d.check()
	var listed []string
	for _, a := range got.NotCheckedAsTraffic {
		listed = append(listed, fmt.Sprintf("%s %s>%s", a.Type, a.From, a.To))
		if a.EdgeID == "" || a.Reason == "" {
			t.Errorf("%+v is not complete", a)
		}
	}
	// Not listed: what attaches a component to its security group, an arrow to a role, and a dependency between two
	// components that are also drawn as talking to each other.
	if want := []string{"authenticates_via app>page", "depends_on app>page", "routes_to app>name"}; !slices.Equal(listed, want) {
		t.Errorf("listed %v, want %v", listed, want)
	}
	if !slices.Equal(got.Unconnected, []string{"alone"}) {
		t.Errorf("unconnected = %v, want the one part with no arrow to another", got.Unconnected)
	}
	if len(got.Connections) != 2 { // app>db and name>page
		t.Errorf("connections = %+v", got.Connections)
	}
}

// Traffic drawn to a part of the network is still traffic somebody expects to flow, and nobody checked it.
func TestCheckDesign_TrafficIntoTheNetwork(t *testing.T) {
	d := newDrawing().part("app", "fn").part("db", "db", "engine", "alpha").arrow("app>db", "app>gateway")
	d.node("gateway", NodeTypeNetworkBoundary, nil).Service = &NodeService{ID: "net"}
	got := d.check()
	if h := got.between(t, "app", "gateway"); h.Status != HopCouldNotCheck || got.Status != DesignNotAllChecked {
		t.Errorf("%s (%s), overall %s", h.Status, h.Reason, got.Status)
	}
}

func pathsOf(r DesignCheck) []string {
	var out []string
	for _, p := range r.Paths {
		out = append(out, strings.Join(p.Nodes, ">"))
	}
	return out
}

func TestCheckDesign_Paths(t *testing.T) {
	parts := func(ids ...string) *drawing {
		d := newDrawing()
		for _, id := range ids {
			d.part(id, "site")
		}
		return d
	}
	for _, c := range []struct {
		name   string
		design *drawing
		want   []string
	}{
		{"two starts and two ends", parts("a", "b", "mid", "x", "y").arrow("a>mid", "b>mid", "mid>x", "mid>y"), []string{"a>mid>x", "a>mid>y", "b>mid>x", "b>mid>y"}},
		{"an answer drawn as an arrow back is not a way on", parts("a", "app", "db", "cache").arrow("a>app", "app>db", "db>app", "app>cache", "cache>app"),
			[]string{"a>app>cache", "a>app>db"}},
		{"a loop nothing leads into", parts("a", "b", "c").arrow("a>b", "b>c", "c>a"), []string{"a>b>c"}},
		{"the first arrow of a loop is the balancer's", func() *drawing {
			d := parts("app", "front").arrow("app>front", "front>app")
			for i := range d.ir.Nodes {
				if d.ir.Nodes[i].ID == "front" {
					d.ir.Nodes[i].Type = NodeTypeLoadBalancer
				}
			}
			return d
		}(), []string{"front>app"}},
		{"an arrow to itself", parts("a", "b").arrow("a>b", "b>b"), []string{"a>b"}},
		{"a shortcut", parts("a", "b", "c").arrow("a>b", "b>c", "a>c"), []string{"a>c", "a>b>c"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := c.design.check()
			if !slices.Equal(pathsOf(got), c.want) || got.PathsTruncated != nil {
				t.Errorf("paths = %v (cut: %+v), want %v", pathsOf(got), got.PathsTruncated, c.want)
			}
		})
	}
}

func TestCheckDesign_SaysWhenPathsAreLeftOut(t *testing.T) {
	between := func(middles int) *drawing {
		d := newDrawing().part("a", "site").part("z", "site")
		for i := range middles {
			id := fmt.Sprintf("m%d", i)
			d.part(id, "site").arrow("a>"+id, id+">z")
		}
		return d
	}
	if got := between(5).check(); len(got.Paths) != 5 || got.PathsTruncated != nil {
		t.Errorf("five paths: %d listed, cut = %+v", len(got.Paths), got.PathsTruncated)
	}
	got := between(6).check()
	if len(got.Paths) != 5 || got.PathsTruncated == nil || got.PathsTruncated.Shown != 5 || got.PathsTruncated.Limit != MaxFlowPaths ||
		!strings.Contains(got.PathsTruncated.Reason, "from a to z") {
		t.Errorf("a sixth path: %d listed, cut = %+v", len(got.Paths), got.PathsTruncated)
	}
	if len(got.Connections) != 12 {
		t.Errorf("%d connections were checked, want all 12 whatever is listed", len(got.Connections))
	}

	many := newDrawing()
	for i := range 25 {
		many.part(fmt.Sprintf("a%02d", i), "site").part(fmt.Sprintf("z%02d", i), "site")
	}
	for i := range 25 {
		for j := range 25 {
			many.arrow(fmt.Sprintf("a%02d>z%02d", i, j))
		}
	}
	got = many.check()
	if len(got.Paths) != maxDesignPaths || got.PathsTruncated == nil || got.PathsTruncated.Shown != maxDesignPaths || got.PathsTruncated.Limit != maxDesignPaths {
		t.Errorf("625 paths: %d listed, cut = %+v", len(got.Paths), got.PathsTruncated)
	}

	// The limit is reached inside the last pair of ends: what is left out there is left out all the same.
	last := newDrawing().part("last", "site").part("lastend", "site")
	for i := range maxDesignPaths - 2 {
		last.part(fmt.Sprintf("a%02d", i), "site").part(fmt.Sprintf("b%02d", i), "site").arrow(fmt.Sprintf("a%02d>b%02d", i, i))
	}
	for i := range 3 {
		id := fmt.Sprintf("m%d", i)
		last.part(id, "site").arrow("last>"+id, id+">lastend")
	}
	got = last.check()
	if len(got.Paths) != maxDesignPaths || got.PathsTruncated == nil || got.PathsTruncated.Limit != maxDesignPaths {
		t.Errorf("one path more than the limit: %d listed, cut = %+v", len(got.Paths), got.PathsTruncated)
	}

	long := newDrawing()
	for i := range MaxFlowHops + 1 {
		long.part(fmt.Sprintf("n%02d", i), "site")
		if i > 0 {
			long.arrow(fmt.Sprintf("n%02d>n%02d", i-1, i))
		}
	}
	if got = long.check(); len(got.Paths) != 0 || got.PathsTruncated == nil || !strings.Contains(got.PathsTruncated.Reason, "12") {
		t.Errorf("a path of 13: %v listed, cut = %+v", pathsOf(got), got.PathsTruncated)
	}
}

// A path has the answer of the first connection that stops it, and only works when all of them do.
func TestCheckDesign_ThePathsAnswer(t *testing.T) {
	d := newDrawing().part("new", "bare").part("app", "fn").part("db", "db", "engine", "alpha").part("table", "store").part("end", "store")
	path := func(d *drawing) CheckedPath {
		t.Helper()
		got := d.check()
		if len(got.Paths) != 1 {
			t.Fatalf("paths = %v", pathsOf(got))
		}
		return got.Paths[0]
	}
	d.arrow("app>db")
	if p := path(d); p.Status != HopWorks || p.StoppedAt != "" || p.Reason != "" {
		t.Errorf("%+v, want one that works", p)
	}
	d.arrow("new>app")
	if p := path(d); p.Status != HopCouldNotCheck || p.StoppedAt != "app" || !strings.Contains(p.Reason, "has not reviewed") {
		t.Errorf("%+v, want one that could not be checked", p)
	}
	d.arrow("db>table")
	if p := path(d); p.Status != HopNoDocumentedWay || p.StoppedAt != "table" {
		t.Errorf("%+v, want the refusal further on, not the first doubt", p)
	}
	d.shut("db")
	if p := path(d); p.Status != HopBlocked || p.StoppedAt != "db" || !strings.Contains(p.Reason, "db") {
		t.Errorf("%+v, want the first of two refusals: nothing gets as far as the second", p)
	}
}

// A name is only looked up. The request goes from the component before it to the one its arrow leads to, and that is
// what a path is checked for, as a journey is.
func TestCheckDesign_APathThroughAName(t *testing.T) {
	d := newDrawing().part("app", "fn").part("db", "db", "engine", "alpha").record("name").arrow("app>name", "name>db").shut("db")
	got := d.check()
	if len(got.Paths) != 1 || got.Paths[0].Status != HopBlocked || got.Paths[0].StoppedAt != "db" || got.Status != DesignProblemsFound {
		t.Fatalf("paths = %+v, overall %s, want the call behind the name blocked", got.Paths, got.Status)
	}
	flow := ComputeJourneyFlow(d.ir, inventedCatalogue(), journeyOver("j", "tcp", 5001, "app", "name", "db"), nil)
	if flow.Flows || flow.NotAssessable {
		t.Errorf("a journey says otherwise: %+v", flow)
	}
	lookup := newDrawing().part("app", "fn").record("name").arrow("app>name").check()
	if len(lookup.Paths) != 1 || lookup.Paths[0].Status != HopCouldNotCheck || lookup.Status != DesignNotAllChecked {
		t.Errorf("a name that leads nowhere: %+v, overall %s", lookup.Paths, lookup.Status)
	}
	if p := lookup.Paths[0]; p.StoppedAt != "name" || !strings.Contains(p.Reason, "looks up a name") || !strings.Contains(p.Reason, "no traffic was checked") {
		t.Errorf("a path that ends at a name must say that this is a lookup and not checked traffic: %+v", p)
	}
}

// "Only looked up" must not hide a warning that the findings of the same design give about the arrow.
func TestCheckDesign_AWarningAboutAnArrowIntoANameIsNotHidden(t *testing.T) {
	names := CatalogueService{ID: "names", Name: "Names", Provider: "cloud", Record: &ServiceRecord{ID: "names"}}
	feed := CatalogueService{ID: "feed", Name: "Feed", Provider: "cloud", Record: &ServiceRecord{ID: "feed",
		NotSupported: []UnsupportedConnection{{Statement: "Feed cannot send to names.", To: []ServiceRef{{ID: "names"}}, CoversUnstated: true, Evidence: cite("not to names")}}}}
	cat := NewServiceCatalogue([]CatalogueService{names, feed})
	d := newDrawing().part("feed", "feed").record("name").arrow("feed>name")
	d.ir.Nodes[len(d.ir.Nodes)-1].Service = &NodeService{ID: "names", Provenance: NewProvenance(KindStated, DrawnDesignSource)}
	got := CheckDesign(d.ir, cat, Workload{})
	if len(got.Connections) != 1 || got.Connections[0].Status != HopNotSupported || got.Status != DesignProblemsFound || len(got.NotCheckedAsTraffic) != 0 {
		t.Errorf("connections %+v, not checked %+v, overall %s", got.Connections, got.NotCheckedAsTraffic, got.Status)
	}
}

// A firewall is no end of traffic, but an arrow drawn as traffic is never left out without a word.
func TestCheckDesign_EveryTrafficArrowIsInOneOfTheLists(t *testing.T) {
	d := newDrawing().record("name")
	d.node("wall", NodeTypeNetworkBoundary, nil)
	got := d.arrow("wall>name").check()
	if len(got.Connections)+len(got.NotCheckedAsTraffic) != 1 || got.Status == DesignAllWork {
		t.Errorf("connections %+v, not checked %+v, overall %s", got.Connections, got.NotCheckedAsTraffic, got.Status)
	}
}

// A journey may end at a name. It "flows", because a lookup sends nothing through the network, and that must not read as
// checked traffic.
func TestCheckDesign_AJourneyThatEndsAtANameIsNoCheckedTraffic(t *testing.T) {
	d := newDrawing().part("app", "fn").part("db", "db", "engine", "alpha").record("name").record("other").arrow("app>db")
	over := func(path ...string) DeclaredJourney { return journeyOver("j", "tcp", 5001, path...) }
	degraded := over("app", "db")
	degraded.Fallback = &JourneyFallback{Description: "ask for the name", Path: []string{"app", "name"}}
	for _, c := range []struct {
		what    string
		journey DeclaredJourney
		at      string // the last name, or "" when the journey ends in traffic
		back    bool
	}{
		{"it ends in traffic", over("app", "db"), "", false},
		{"it only looks up a name", over("app", "name"), "name", false},
		{"traffic, and then a name", over("app", "db", "name"), "name", false},
		{"two names in a row", over("app", "name", "other"), "other", false},
		{"its fallback only looks up a name", degraded, "name", true},
	} {
		got := d.check(c.journey)
		if c.at == "" {
			if len(got.JourneyNotes) != 0 || got.Status != DesignAllWork {
				t.Errorf("%s: notes = %+v, overall %s, want none and all of it working", c.what, got.JourneyNotes, got.Status)
			}
			continue
		}
		if len(got.JourneyNotes) != 1 {
			t.Errorf("%s: notes = %+v, want one", c.what, got.JourneyNotes)
			continue
		}
		n := got.JourneyNotes[0]
		if n.JourneyID != "j" || n.Fallback != c.back || !strings.Contains(n.Reason, c.at) || !strings.Contains(n.Reason, "looks up a name") || !strings.Contains(n.Reason, "no traffic was checked") {
			t.Errorf("%s: %+v", c.what, n)
		}
		if got.Status != DesignNotAllChecked {
			t.Errorf("%s: overall %s, and a lookup is no checked traffic", c.what, got.Status)
		}
	}
}

// A record gives out an address, and somebody who is not in the design connects to it. Whether they get in is only known
// when a journey says who they are.
func TestCheckDesign_WhoLooksANameUp(t *testing.T) {
	design := func() *drawing {
		d := newDrawing().part("front", "code").part("jobs", "queue").public("front").record("name").arrow("name>front", "front>jobs")
		for i := range d.ir.Nodes {
			if n := &d.ir.Nodes[i]; n.ID == "name" {
				n.Service = &NodeService{ID: "names", Provenance: n.Provenance}
			}
		}
		return d
	}
	check := func(d *drawing, journeys ...DeclaredJourney) DesignCheck {
		return CheckDesign(d.ir, callingCatalogue(), Workload{Journeys: journeys})
	}
	in := journeyOver("in", "tcp", 443, JourneyInternetSentinel, "name", "front")
	for _, c := range []struct {
		name   string
		got    DesignCheck
		path   HopStatus
		says   string
		design DesignStatus
	}{
		{"nobody says who calls", check(design()), HopNetworkNotChecked, "Declare a journey", DesignNotAllChecked},
		{"and the way in is shut", check(design().shut("front")), HopNetworkNotChecked, "Declare a journey", DesignNotAllChecked},
		{"a journey comes in that way", check(design(), in), HopWorks, "", DesignAllWork},
		{"a journey that leaves the lookup out", check(design(), journeyOver("in", "tcp", 443, JourneyInternetSentinel, "front")), HopWorks, "", DesignAllWork},
		{"a journey that does not get in", check(design().shut("front"), in), HopBlocked, "front", DesignProblemsFound},
		{"a refusal further on still counts", check(design().shut("jobs")), HopBlocked, "jobs", DesignProblemsFound},
	} {
		if len(c.got.Paths) != 1 || c.got.Paths[0].Status != c.path || !strings.Contains(c.got.Paths[0].Reason, c.says) || c.got.Status != c.design {
			t.Errorf("%s: %+v, overall %s, want the path %s and overall %s", c.name, c.got.Paths, c.got.Status, c.path, c.design)
		}
		// The name sends nothing itself, so its arrow is no connection that works.
		if u := c.got.NotCheckedAsTraffic; len(u) != 1 || u[0].From != "name" || u[0].To != "front" || !strings.Contains(u[0].Reason, "the name leads to front") || strings.Contains(u[0].Reason, "deliver") {
			t.Errorf("%s: not checked as traffic: %+v, want what the name leads to", c.name, u)
		}
		if len(c.got.Connections) != 1 || c.got.Connections[0].From != "front" || len(c.got.Unconnected) != 0 {
			t.Errorf("%s: connections %+v, not connected %v, want only what front sends", c.name, c.got.Connections, c.got.Unconnected)
		}
	}

	// It counts whether or not the path is among those listed.
	many := design()
	for i := range 10 {
		many.part(fmt.Sprintf("a%d", i), "code").part(fmt.Sprintf("b%d", i), "queue")
	}
	for i := range maxDesignPaths {
		many.arrow(fmt.Sprintf("a%d>b%d", i/10, i%10))
	}
	got := check(many)
	if len(got.Paths) != maxDesignPaths || got.Counts.Works != len(got.Connections) || got.Status != DesignNotAllChecked {
		t.Errorf("the path from the name is not listed: %d paths, %+v, overall %s", len(got.Paths), got.Counts, got.Status)
	}
}

// The provider does not carry traffic from a name to what it leads to: whoever looks it up connects there. So a trace or a
// journey that stops there has checked nothing, and one that goes on is about what comes after.
func TestANameSendsNothingToWhatItLeadsTo(t *testing.T) {
	cat := callingCatalogue()
	d := newDrawing().part("front", "code").part("jobs", "queue").public("front").record("name").arrow("name>front", "front>jobs")
	for i := range d.ir.Nodes {
		if n := &d.ir.Nodes[i]; n.ID == "name" {
			n.Service = &NodeService{ID: "names", Provenance: n.Provenance}
		}
	}
	says := func(what, reason string) {
		t.Helper()
		if !strings.Contains(reason, "the name leads to front") || strings.Contains(reason, "deliver") || strings.Contains(reason, "reaches its destination") {
			t.Errorf("%s says %q, want where the name leads", what, reason)
		}
	}
	for _, protocol := range []string{"tcp", "udp"} {
		tr := BuildTrace(d.ir, cat, "name", "front", "", protocol, 443)
		if tr.Allowed || tr.Network != NetworkCouldNotCheck || tr.NetworkStep != stepNameLookup || tr.Connection.Verdict != ConnectionPossible {
			t.Errorf("a trace over %s: %+v, want no traffic checked", protocol, tr)
		}
		says("a trace", tr.Concise)
		says("its network answer", tr.NetworkReason)
	}
	ends := ComputeJourneyFlow(d.ir, cat, journeyOver("j", "tcp", 443, "name", "front"), nil)
	if ends.Flows || !ends.NotAssessable || ends.BlockedAt != "front" {
		t.Errorf("a journey that ends there: %+v, want could not check", ends)
	}
	says("a journey that ends there", ends.BlockedReason)

	on := journeyOver("j", "tcp", 443, "name", "front", "jobs")
	flow := ComputeJourneyFlow(d.ir, cat, on, nil)
	if !flow.Flows || len(flow.Hops) != 2 || !flow.Hops[0].Allowed || flow.Hops[0].NotAssessable || flow.Hops[0].Step != "" || flow.Hops[0].Network != NetworkNotReached {
		t.Fatalf("a journey that goes on: %+v, want it to flow, and nothing checked on the first step", flow)
	}
	says("its first step", flow.Hops[0].Reason)
	says("the network answer of its first step", flow.Hops[0].NetworkReason)
	if lost := ComputeJourneyFlow(d.ir, cat, on, map[string]bool{"front": true}); lost.Flows || lost.BlockedAt != "front" {
		t.Errorf("without what the name leads to: %+v", lost)
	}
	if port := PortForConnection(d.ir, cat, "name", "front", nil); port.Needed || strings.Contains(port.WhyNot, "deliver") || !strings.Contains(port.WhyNot, "name leads to front") {
		t.Errorf("its port: %+v", port)
	}
}

// The record says which connection only tells a caller where to go. What else the provider does for a name is a delivery like
// any other, and a service that answers lookups does so whether or not its component is marked as a name.
func TestOnlyALookupIsTreatedAsOne(t *testing.T) {
	cat := callingCatalogue()
	signs := newDrawing().part("jobs", "queue").record("name").arrow("name>jobs")
	for i := range signs.ir.Nodes {
		if n := &signs.ir.Nodes[i]; n.ID == "name" {
			n.Service = &NodeService{ID: "names", Provenance: n.Provenance}
		}
	}
	if tr := BuildTrace(signs.ir, cat, "name", "jobs", "", "tcp", 443); !tr.Allowed || tr.NetworkStep != stepDelivery || strings.Contains(tr.Concise, "leads to") {
		t.Errorf("the name service signs with the queue, and the name does not lead there: %+v", tr)
	}
	if c := CheckDesign(signs.ir, cat, Workload{}).between(t, "name", "jobs"); c.Status != HopWorks {
		t.Errorf("signing: %s: %s", c.Status, c.Reason)
	}

	d := newDrawing().part("front", "code").part("jobs", "queue").part("zone", "names").public("front").arrow("zone>front", "front>jobs")
	if tr := BuildTrace(d.ir, cat, "zone", "front", "", "tcp", 443); tr.Allowed || tr.NetworkStep != stepNameLookup || !strings.Contains(tr.Concise, "the name leads to front") {
		t.Errorf("the zone only says where the name leads: %+v", tr)
	}
	d.edge(EdgeTypeDependsOn, "zone", "front", "") // says nothing that the other arrow does not
	in := journeyOver("in", "tcp", 443, JourneyInternetSentinel, "front")
	for _, c := range []struct {
		name     string
		journeys []DeclaredJourney
		path     HopStatus
		design   DesignStatus
	}{
		{"nobody says who looks the name up", nil, HopNetworkNotChecked, DesignNotAllChecked},
		{"a journey comes in from there", []DeclaredJourney{in}, HopWorks, DesignAllWork},
	} {
		got := CheckDesign(d.ir, cat, Workload{Journeys: c.journeys})
		if u := got.NotCheckedAsTraffic; len(u) != 1 || u[0].Type != EdgeTypeRoutesTo || !strings.Contains(u[0].Reason, "the name leads to front") {
			t.Errorf("%s: not checked as traffic: %+v, want only where the zone leads", c.name, u)
		}
		if len(got.Paths) != 1 || got.Paths[0].Status != c.path || got.Status != c.design {
			t.Errorf("%s: %+v, overall %s, want the path %s and overall %s", c.name, got.Paths, got.Status, c.path, c.design)
		}
	}

	// Somebody the design does show looks the name up: the request goes from there to what the name leads to.
	d.part("app", "code").arrow("app>zone").shut("front")
	for _, p := range CheckDesign(d.ir, cat, Workload{Journeys: []DeclaredJourney{journeyOver("call", "tcp", 443, "app", "front")}}).Paths {
		if p.Nodes[0] == "app" && (!p.Status.refused() || p.StoppedAt != "front") {
			t.Errorf("front lets nobody in, and app goes there: %+v", p)
		}
	}
}

// One connection reads the same in the test, in a trace and in a journey.
func TestCheckDesign_AgreesWithTracesAndJourneys(t *testing.T) {
	d, cat := everyKind(), inventedCatalogue()
	var journeys []DeclaredJourney
	for i, e := range d.ir.Edges {
		if e.Type == EdgeTypeRoutesTo {
			journeys = append(journeys, journeyOver(fmt.Sprintf("j%d", i), "tcp", 5001, e.From, e.To))
		}
	}
	got := d.check(journeys...)
	if len(got.Journeys) != len(journeys) || len(got.Connections) != len(journeys) {
		t.Fatalf("%d journeys and %d connections, want %d", len(got.Journeys), len(got.Connections), len(journeys))
	}
	for _, j := range got.Journeys {
		hop := j.Hops[0]
		c := got.between(t, hop.From, hop.To)
		trace := BuildTrace(d.ir, cat, hop.From, hop.To, "", "tcp", 5001)
		if (c.Status == HopWorks) != hop.Allowed || c.Network.Answer != hop.Network || c.Network.Answer != trace.Network || !reflect.DeepEqual(c.Check, hop.Connection) {
			t.Errorf("%s -> %s: test %s (network %s), journey %v (network %s), trace %v (network %s)", c.From, c.To, c.Status, c.Network.Answer, hop.Allowed, hop.Network, trace.Allowed, trace.Network)
		}
	}
}

// Beside the arrow that carries the traffic, one that only says "signs in with" is no way through.
func TestCheckDesign_ASignInArrowDoesNotHideARefusal(t *testing.T) {
	d := newDrawing().part("db", "db", "engine", "alpha").part("table", "store").arrow("db>table").edge(EdgeTypeAuthenticatesVia, "db", "table", "")
	got := d.check(journeyOver("j", "tcp", 443, "db", "table"))
	if c := got.between(t, "db", "table"); c.Status != HopNoDocumentedWay {
		t.Fatalf("%s: %s", c.Status, c.Reason)
	}
	trace := BuildTrace(d.ir, inventedCatalogue(), "db", "table", "", "tcp", 443)
	if trace.Connection.Verdict != ConnectionNoDocumentedPath || traceUndecidable(trace) {
		t.Errorf("the trace says otherwise: %s", trace.Concise)
	}
	if j := got.Journeys[0]; j.Flows || j.NotAssessable {
		t.Errorf("the journey says otherwise: %s", j.BlockedReason)
	}
}

func TestCheckDesign_SharedIDsAreNotChecked(t *testing.T) {
	d := newDrawing().part("app", "fn").part("db", "db", "engine", "alpha").part("db", "store").arrow("app>db")
	if got := d.check().between(t, "app", "db"); got.Status != HopCouldNotCheck || !strings.Contains(got.Reason, "more than one component") {
		t.Errorf("%s: %s", got.Status, got.Reason)
	}
}

func TestCheckDesign_SameAnswerInAnyOrderAndNoNulls(t *testing.T) {
	journeys := []DeclaredJourney{journeyOver("j", "tcp", 5001, "app", "open")}
	asText := func(r DesignCheck) string {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	d := everyKind().record("name").arrow("name>app").edge(EdgeTypeDependsOn, "page", "app", "").
		edge(EdgeTypeRoutesTo, "open", "table", PurposeLogOrExport) // refused as the other arrow is, in other words
	want := asText(d.check(journeys...))
	slices.Reverse(d.ir.Nodes)
	slices.Reverse(d.ir.Edges)
	if got := asText(d.check(journeys...)); got != want {
		t.Errorf("the order the design lists its parts in changed the answer:\n%s\n%s", want, got)
	}
	if empty := asText(CheckDesign(&IR{}, inventedCatalogue(), Workload{})); strings.Contains(empty, "null") {
		t.Errorf("a list with nothing in it must be [], not null: %s", empty)
	}
}

func TestCheckDesign_OfABigDesign(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("checks 5000 connections")
	}
	got := CheckDesign(bigDesign(), inventedCatalogue(), Workload{})
	if len(got.Connections) != 5000 || len(got.Paths) != maxDesignPaths || got.PathsTruncated == nil {
		t.Errorf("%d connections, %d paths, cut = %+v", len(got.Connections), len(got.Paths), got.PathsTruncated)
	}
}

// 450 starts and 450 ends, joined by one chain that is too long to list: 202500 pairs of ends and not one path. Looking
// each pair up from its end took ten seconds.
func TestCheckDesign_ManyEndsAndNoPathToList(t *testing.T) {
	ir := &IR{}
	arrow := func(from, to string) {
		ir.Edges = append(ir.Edges, Edge{ID: from + to, Type: EdgeTypeRoutesTo, From: from, To: to, Resolution: ResolutionKnown})
	}
	const ends, chain = 450, 100
	step := func(i int) string { return fmt.Sprintf("m%03d", i) }
	for i := range chain {
		ir.Nodes = append(ir.Nodes, Node{ID: step(i), Type: NodeTypeCompute})
		if i > 0 {
			arrow(step(i-1), step(i))
		}
	}
	for i := range ends {
		a, z := fmt.Sprintf("a%03d", i), fmt.Sprintf("z%03d", i)
		ir.Nodes = append(ir.Nodes, Node{ID: a, Type: NodeTypeCompute}, Node{ID: z, Type: NodeTypeCompute})
		arrow(a, step(0))
		arrow(step(chain-1), z)
	}
	paths, cut := designPaths(ir)
	if len(paths) != 0 || cut == nil || !strings.Contains(cut.Reason, "from a000 to z000") || !strings.Contains(cut.Reason, "202499 other pairs") {
		t.Errorf("%d paths, cut = %+v", len(paths), cut)
	}
}
