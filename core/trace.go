// This file is PC-114: per-request simulation with an explainable, ordered trace,
// combining PC-111 (routes), PC-112 (SG), and PC-113 (NACL) into one pipeline — never
// reimplementing any of their own evaluation logic, only sequencing calls into them.
// Pipeline shape, per the Card's own named reference model: resolve source -> resolve
// destination -> route selection -> NACL (source subnet, outbound) -> NACL (dest
// subnet, inbound) -> SG (dest ENI inbound) -> target health -> response path (NACL
// return rules; SG statefulness is automatic and produces no separate step, per
// PC-112's own engine).
//
// CAPABILITY GATE: PC-107 landed after this file was first written. The gate below
// now reads a node's REAL, per-service capability_level (RawAttributes["capability_level"],
// stamped by ingest/build.go from providers/*'s own registry entry — see
// core/capability.go) rather than a static NodeType whitelist. A node with no
// resolvable capability_level (a hand-built canvas/test IR that never went through a
// registry, or a genuinely unmapped service) is honestly not_assessable, never
// guessed capable.
package core

import (
	"cmp"
	"fmt"
	"iter"
	"slices"
	"strings"
)

type TraceDecision string

const (
	TraceAllow         TraceDecision = "allow"
	TraceDeny          TraceDecision = "deny"
	TraceNotAssessable TraceDecision = "not_assessable"
)

// TraceStep is one provenance-tagged step of a request trace — PC-114's own
// acceptance criterion, verbatim: "Each step is a provenance-tagged record: step,
// component, operation, decision (allow / deny / not_assessable), reason, AWS rule
// citation."
type TraceStep struct {
	Step       string        `json:"step"`
	Component  string        `json:"component"`
	Operation  string        `json:"operation"`
	Decision   TraceDecision `json:"decision"`
	Reason     string        `json:"reason"`
	RuleCited  string        `json:"rule_cited,omitempty"`
	Reached    bool          `json:"reached"`
	Provenance Provenance    `json:"provenance"`
}

// Trace is the full result — both presentations the Card asks for share this one
// underlying structure ("Two presentations of the same trace ... Same data, not two
// computations"): Concise is derived FROM Steps, not computed separately.
type Trace struct {
	Source      string      `json:"source"`
	Destination string      `json:"destination"`
	Protocol    string      `json:"protocol"`
	Port        int         `json:"port"`
	Allowed     bool        `json:"allowed"`
	Concise     string      `json:"concise"`
	Steps       []TraceStep `json:"steps"`

	// Connection says whether the two services connect at all. Absent when the internet or a component the design
	// does not have is at one end.
	Connection *ConnectionCheck `json:"connection,omitempty"`
	// ConnectionFrom and ConnectionTo are the two services Connection is about, when the request goes through a part of
	// the network and they are not Source and Destination.
	ConnectionFrom string `json:"connection_from,omitempty"`
	ConnectionTo   string `json:"connection_to,omitempty"`
	// Network is what the path checks alone found. It is a separate answer: a sensible connection can have a
	// network nobody could check, and open rules do not make a connection sensible.
	Network       NetworkAnswer `json:"network" jsonschema:"enum=open,enum=blocked,enum=could_not_check,enum=not_reached"`
	NetworkReason string        `json:"network_reason"`
	// NetworkStep names the check that decided Network, when one did.
	NetworkStep string `json:"network_step,omitempty"`
	// ServiceWay is there when code in the design's own subnets calls a service at an address the provider runs.
	ServiceWay *ServiceWay `json:"service_way,omitempty"`

	opener ConnectionOpener // who opened the connection the network was checked for, for Concise
}

// requestSimulationCapable reads a node's real, registry-declared capability_level
// (PC-107) and reports whether it reaches CapabilityRequestSimulation. A node with no
// resolvable capability_level (never ingested through a registry mapping at all) is
// honestly reported not capable, never guessed either way — see this file's own
// package doc comment.
func requestSimulationCapable(n Node) bool {
	raw, ok := n.RawAttributes["capability_level"].(string)
	if !ok {
		return false
	}
	return CapabilityLevel(raw).AtLeast(CapabilityRequestSimulation)
}

// subnetCIDR returns a subnet node's own declared cidr_block — ingest/build.go's
// buildNode captures every literal Terraform attribute onto RawAttributes
// unconditionally, aws_subnet included (providers/aws/subnet.yaml's own doc comment),
// so this is real per-resource data, not a guess. Used as the traffic-address stand-in
// for a resource whose own individual IP the IR does not model at all (there is no
// per-resource IP field) — the closest real fact available is which subnet, and
// therefore which CIDR range, it lives in.
func subnetCIDR(ir *IR, subnetID string) (string, bool) {
	n, ok := findNode(ir, subnetID)
	if !ok {
		return "", false
	}
	cidr, ok := n.RawAttributes["cidr_block"].(string)
	if !ok || cidr == "" {
		return "", false
	}
	return cidr, true
}

// notInDesign is the reason given for a component the request names and the design does not have. That is a
// gap in what was declared: nothing in the design refuses the traffic, so it is never a denial.
func notInDesign(id string) string {
	return id + " is not in the design. Add it, or name a component the design has"
}

// trafficNotModelled is the reason given for a service whose mapping does not say how its traffic is decided.
func trafficNotModelled(id string) string {
	return "the network traffic of " + id + " is not modelled"
}

func findNode(ir *IR, id string) (Node, bool) { return nodeIn(ir.Nodes, id) }

// outgoing lists the connections of one type that start at from, in the design's order, without copying the others.
func outgoing(edges []Edge, t EdgeType, from string) iter.Seq[*Edge] {
	return func(yield func(*Edge) bool) {
		for i := range edges {
			if e := &edges[i]; e.Type == t && e.From == from && !yield(e) {
				return
			}
		}
	}
}

// nodeIn looks a node up without copying the others: a big design is searched many times per hop.
func nodeIn(nodes []Node, id string) (Node, bool) {
	for i := range nodes {
		if nodes[i].ID == id {
			return nodes[i], true
		}
	}
	return Node{}, false
}

// BuildTrace checks one request between two components. sourceID and destID are IR node IDs. "internet" is not a
// node: a request from it has an empty sourceID (with the address range it comes from in sourceCIDR), and one to it
// has JourneyInternetSentinel as destID.
//
// The connection is judged as the design draws it. A pair with no arrow can be asked about too: that is a "what if"
// question, judged with no purpose. cat is what is known about each service.
func BuildTrace(ir *IR, cat ServiceCatalogue, sourceID, destID, sourceCIDR, protocol string, port int) Trace {
	return checkAsDrawn(WithDrawnCalls(ir, cat), cat, nil, Hop{From: sourceID, To: destID, SourceCIDR: sourceCIDR, Protocol: protocol, Port: port})
}

// checkAsDrawn checks a hop with the type and purpose of the arrow the design draws for it. lookups are the DNS
// records resolved on the way: a record's own arrow says where its name leads. When several arrows join the two
// components, the request may use any of them, so the one with the best answer speaks for the hop. Between equal ones,
// the one whose connection is known best does.
func checkAsDrawn(ir *IR, cat ServiceCatalogue, lookups []string, hop Hop) Trace {
	var best Trace
	bestRank := -1
	for _, h := range asDrawn(ir, lookups, hop) {
		t := CheckHop(ir, cat, h)
		rank := 1
		switch {
		case t.Allowed:
			rank = 4
		case t.Connection != nil && t.Connection.Verdict == ConnectionNotTraffic:
			rank = 0 // an arrow about signing in does not make up for the one that carries the traffic
		case traceUndecidable(t):
			rank = 3
		case t.Connection != nil && t.Connection.Verdict != ConnectionNotSupported:
			rank = 2
		}
		if rank > bestRank || (rank == bestRank && connectionRank(t) > connectionRank(best)) {
			best, bestRank = t, rank
		}
	}
	return best
}

func connectionRank(t Trace) int {
	if t.Connection == nil {
		return -1
	}
	return verdictRank(t.Connection.Verdict)
}

// asDrawn returns hop once for each different type and purpose among the arrows that carry it, or hop itself when the
// design draws none.
func asDrawn(ir *IR, lookups []string, hop Hop) []Hop {
	var hops []Hop
	if hop.From != "" && hop.From != JourneyInternetSentinel && hop.To != JourneyInternetSentinel {
		for _, from := range append([]string{hop.From}, lookups...) {
			for _, e := range arrowsBetween(ir, from, hop.To, mayCarryData) {
				h := hop
				h.Edge, h.Purpose = e.Type, e.Purpose
				hops = append(hops, h)
			}
		}
	}
	if len(hops) == 0 {
		return []Hop{hop}
	}
	slices.SortFunc(hops, func(a, b Hop) int {
		return cmp.Or(cmp.Compare(a.Edge, b.Edge), cmp.Compare(a.Purpose, b.Purpose))
	})
	return slices.CompactFunc(hops, func(a, b Hop) bool { return a.Edge == b.Edge && a.Purpose == b.Purpose })
}

// hopNetwork runs the network checks of a connection caller opens to callee, up to the first one that does not
// let it through. A zero caller is the internet.
func hopNetwork(l *stepList, ir *IR, caller, callee Node, sourceCIDR, protocol string, port int) {
	const capability = "check whether this service supports request simulation"
	for _, n := range []Node{callee, caller} {
		if n.ID != "" && !requestSimulationCapable(n) {
			l.add("capability_check", n.ID, capability, TraceNotAssessable, trafficNotModelled(n.ID), "")
			return
		}
	}
	l.add("capability_check", callee.ID, capability, TraceAllow, "traffic to and from this service is modelled", "")

	// The way in, for a request from the internet: an internet gateway route and a public address. It has no
	// source subnet, so there is no route to select.
	if caller.ID == "" {
		if src, problem := internetSource(sourceCIDR); problem == "" {
			sourceCIDR = src.String() // a bare address becomes a one-address range
		}
		for _, s := range internetEntrySteps(ir, callee.ID, sourceCIDR, l.prov) {
			l.steps = append(l.steps, s)
			if s.Decision != TraceAllow {
				return
			}
		}
	}

	// Routes, network ACLs and security groups, for every pair of subnets the two ends may use.
	subnetsOf := func(id, what string) []string {
		subnets, unknown := trafficSubnets(ir, id)
		if unknown != "" {
			l.add("route_selection", id, "find the subnets the "+what+" uses", TraceNotAssessable, unknown, "")
			return nil
		}
		return subnets
	}
	calleeSubnets := subnetsOf(callee.ID, "destination")
	if len(calleeSubnets) == 0 {
		return
	}
	callerSubnets := []string{""}
	if caller.ID != "" {
		if callerSubnets = subnetsOf(caller.ID, "source"); len(callerSubnets) == 0 {
			return
		}
	}
	h := newHopCheck(ir, caller.ID, callee.ID, sourceCIDR, protocol, port, l.prov)
	var placements []hopPlacement
	for _, src := range callerSubnets {
		for _, dst := range calleeSubnets {
			placements = append(placements, hopPlacement{source: src, dest: dst, steps: h.steps(src, dst)})
		}
	}
	l.steps = append(l.steps, agreeOnPlacements(placements, caller.ID, callee.ID)...)
}

// naclStepDecision and sgStepDecision map an evaluator's decision to a trace decision: an ambiguous one (an
// address only partly covered by a rule's range) is not_assessable, never a denial (I4).
func naclStepDecision(d NACLDecision) TraceDecision {
	if d.NotAssessable {
		return TraceNotAssessable
	}
	return boolDecision(d.Allowed)
}

func sgStepDecision(d SGDecision) TraceDecision {
	if d.NotAssessable {
		return TraceNotAssessable
	}
	return boolDecision(d.Allowed)
}

func boolDecision(allowed bool) TraceDecision {
	if allowed {
		return TraceAllow
	}
	return TraceDeny
}

func sgReasonOrDefault(d SGDecision) string {
	if d.Reason != "" {
		return d.Reason
	}
	return "no reason recorded"
}

// finalize computes Allowed and the concise summary FROM Steps — the same
// underlying data both presentations use, per the Card's own instruction.
func finalize(t Trace) Trace {
	failing := decidingStep(t.Steps, t.Protocol)
	t.Allowed = failing == nil
	at := func(id string) string {
		if t.Port == 0 && portBased(t.Protocol) { // nobody stated one, and every one gets through
			return id + " on every " + strings.ToUpper(t.Protocol) + " port"
		}
		return fmt.Sprintf("%s:%d/%s", id, t.Port, t.Protocol)
	}
	switch {
	case failing != nil:
		t.Concise = stoppedAt(failing.Component, hopStatus(t), failing.Reason)
	case t.Destination == JourneyInternetSentinel:
		t.Concise = fmt.Sprintf("Allowed: %s -> %s leaves the design.", t.Source, at("internet"))
	case t.opener == OpenerServiceSide:
		t.Concise = fmt.Sprintf("Allowed: %s -> %s reaches its destination, delivered by the provider.", t.Source, t.Destination)
	case t.NetworkStep == stepServiceAddress && t.opener == OpenerTarget:
		t.Concise = fmt.Sprintf("Allowed: %s -> %s reaches its destination. %s opens the connection, to the address of %s.", t.Source, t.Destination, t.Destination, t.Source)
	case t.NetworkStep == stepServiceAddress && t.ServiceWay != nil:
		t.Concise = fmt.Sprintf("Allowed: %s -> %s reaches its destination through %s, at the address the provider runs.", t.Source, t.Destination, t.ServiceWay.words)
	case t.NetworkStep == stepServiceAddress:
		t.Concise = fmt.Sprintf("Allowed: %s -> %s reaches its destination, at the address the provider runs.", labelOr(t.Source, "internet"), t.Destination)
	case t.opener == OpenerTarget:
		t.Concise = fmt.Sprintf("Allowed: %s -> %s reaches its destination. %s opens the connection, to %s.", t.Source, t.Destination, t.Destination, at(t.Source))
	default:
		t.Concise = fmt.Sprintf("Allowed: %s -> %s reaches its destination.", labelOr(t.Source, "internet"), at(t.Destination))
	}
	return t
}

// decidingStep is the step that settles a trace: the first that did not allow the request, or nil when every one did.
// A TCP or UDP request the network refuses is refused even when nobody knows whether the destination takes that
// protocol, so there the refusal decides.
func decidingStep(steps []TraceStep, protocol string) *TraceStep {
	var unknownProtocol *TraceStep
	for i := range steps {
		switch s := &steps[i]; {
		case s.Decision == TraceAllow:
		case unknownProtocol != nil && s.Decision == TraceDeny:
			return s
		case unknownProtocol != nil:
			return unknownProtocol
		case s.Step == stepProtocol && s.Decision == TraceNotAssessable && portBased(protocol):
			unknownProtocol = s
		default:
			return s
		}
	}
	return unknownProtocol
}

// stoppedAt is the one-line answer for a request that did not get through at component. It starts with what the status
// says. "Blocked" is only said when the design itself stops the request: a way the provider does not document or refuses
// is no block, and neither is what could not be checked (I4).
func stoppedAt(component string, status HopStatus, reason string) string {
	switch status {
	case HopBlocked:
		return "Blocked at " + component + ": " + reason
	case HopNoDocumentedWay:
		return "No documented way to " + component + ": " + reason
	case HopNotSupported:
		return "Not supported: " + reason
	}
	if component == "" {
		return "Couldn't check: " + reason
	}
	return "Couldn't check " + component + ": " + reason
}

// stoppedStep is the name of the step that decided a trace, or "" when every one allowed the request. The answer's
// text leaves it out; it is kept beside it as a detail.
func stoppedStep(t Trace) string {
	if s := decidingStep(t.Steps, t.Protocol); s != nil {
		return s.Step
	}
	return ""
}

func labelOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
