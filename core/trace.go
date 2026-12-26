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

import "fmt"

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

func findNode(ir *IR, id string) (Node, bool) {
	for _, n := range ir.Nodes {
		if n.ID == id {
			return n, true
		}
	}
	return Node{}, false
}

// BuildTrace runs the real, ordered pipeline. sourceID/destID are IR node IDs — PC-114's
// own example: "internet" is not a real IR node (there is no modeled "internet" node),
// so an internet-originated request is represented by passing an empty sourceID with a
// sourceCIDR of 0.0.0.0/0 instead; a resource-to-resource request passes a real
// sourceID and an empty sourceCIDR.
func BuildTrace(ir *IR, sourceID, destID, sourceCIDR, protocol string, port int) Trace {
	prov := NewProvenance(KindDerived, fmt.Sprintf("core/trace:%s->%s:%s/%d", sourceID, destID, protocol, port))
	trace := Trace{Source: sourceID, Destination: destID, Protocol: protocol, Port: port}
	steps := stepList{prov: prov}
	done := func() Trace {
		trace.Steps = steps.steps
		return finalize(trace)
	}

	// 1. resolve_destination (the one side that must be a real IR node)
	destNode, destOK := findNode(ir, destID)
	if !destOK {
		steps.add("resolve_destination", destID, "find the destination in the design", TraceNotAssessable, notInDesign(destID), "")
		return done()
	}
	steps.add("resolve_destination", destID, "find the destination in the design", TraceAllow, "the destination is in the design", "")

	// 2. resolve_source, only when a real source node ID was given (not an internet/CIDR-only source)
	var sourceNode Node
	if sourceID != "" {
		var ok bool
		sourceNode, ok = findNode(ir, sourceID)
		if !ok {
			steps.add("resolve_source", sourceID, "find the source in the design", TraceNotAssessable, notInDesign(sourceID), "")
			return done()
		}
		steps.add("resolve_source", sourceID, "find the source in the design", TraceAllow, "the source is in the design", "")
	}

	// 3. capability gate (PC-107: real per-service capability_level, not a NodeType whitelist)
	if !requestSimulationCapable(destNode) {
		steps.add("capability_check", destID, "check whether this service supports request simulation", TraceNotAssessable, trafficNotModelled(destID), "")
		return done()
	}
	if sourceID != "" && !requestSimulationCapable(sourceNode) {
		steps.add("capability_check", sourceID, "check whether this service supports request simulation", TraceNotAssessable, trafficNotModelled(sourceID), "")
		return done()
	}
	steps.add("capability_check", destID, "check whether this service supports request simulation", TraceAllow, "traffic to and from this service is modelled", "")

	// 4. the way in, for a request from the internet: an internet gateway route and a public address. It has
	// no source subnet, so there is no route to select.
	if sourceID == "" {
		if src, problem := internetSource(sourceCIDR); problem == "" {
			sourceCIDR = src.String() // a bare address becomes a one-address range
		}
		for _, s := range internetEntrySteps(ir, destID, sourceCIDR, prov) {
			steps.steps = append(steps.steps, s)
			if s.Decision != TraceAllow {
				return done()
			}
		}
	}

	// 5. routes, network ACLs and security groups, for every pair of subnets the two ends may use.
	destSubnets, unknown := trafficSubnets(ir, destID)
	if unknown != "" {
		steps.add("route_selection", destID, "find the subnets the destination uses", TraceNotAssessable, unknown, "")
		return done()
	}
	sourceSubnets := []string{""}
	if sourceID != "" {
		if sourceSubnets, unknown = trafficSubnets(ir, sourceID); unknown != "" {
			steps.add("route_selection", sourceID, "find the subnets the source uses", TraceNotAssessable, unknown, "")
			return done()
		}
	}
	h := newHopCheck(ir, sourceID, destID, sourceCIDR, protocol, port, prov)
	var placements []hopPlacement
	for _, src := range sourceSubnets {
		for _, dst := range destSubnets {
			placements = append(placements, hopPlacement{source: src, dest: dst, steps: h.steps(src, dst)})
		}
	}
	steps.steps = append(steps.steps, agreeOnPlacements(placements, sourceID, destID)...)
	if steps.stopped() {
		return done()
	}

	// 7b. LB target registration (PC-130, PC-150): when the source is a load balancer whose
	// targets are modelled (canvas routes_to edges, or HCL attachment resources), the
	// destination must still be one of them. Attachments-only registration can prove a target
	// registered but never that one is not, so an unlisted target is not_assessable there. No
	// modelled registration at all = no claim, never a guessed deny.
	if sourceID != "" && sourceNode.Type == NodeTypeLoadBalancer {
		switch targetRegistration(ir, sourceID, destID) {
		case registrationRegistered:
			steps.add("target_registration", destID, "check the destination is a registered target of the load balancer", TraceAllow, destID+" is registered with "+sourceID, "")
		case registrationDeregistered, registrationAbsent:
			steps.add("target_registration", destID, "check the destination is a registered target of the load balancer", TraceDeny, destID+" is not a registered target of "+sourceID+" (deregistered or never registered)", "LB "+sourceID+" targets")
			return done()
		case registrationNotListed:
			steps.add("target_registration", destID, "check the destination is a registered target of the load balancer", TraceNotAssessable,
				destID+" is not among the targets the design registers with "+sourceID+" through attachment resources, and a target group can also be filled by an Auto Scaling group, an ECS service or a controller, none of which the design shows", "")
			return done()
		}
	}

	// 8. target health — structural completeness only (no live account access, P0):
	// the target resolved to a real, known (not unresolved) node.
	healthDecision := TraceAllow
	healthReason := destID + " could be read in full from the design"
	if destNode.Resolution != ResolutionKnown {
		healthDecision = TraceNotAssessable
		healthReason = destID + " could not be read in full from the design, so whether it can answer is not known"
	}
	steps.add("target_health", destID, "check the destination could be read in full (nothing is contacted, so this is not a live health check)", healthDecision, healthReason, "")

	return done()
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
	t.Allowed = true
	var failing *TraceStep
	for i := range t.Steps {
		if t.Steps[i].Decision != TraceAllow {
			t.Allowed = false
			failing = &t.Steps[i]
			break
		}
	}
	if failing == nil {
		t.Concise = fmt.Sprintf("Allowed: %s -> %s:%d/%s reaches its destination.", labelOr(t.Source, "internet"), t.Destination, t.Port, t.Protocol)
	} else {
		t.Concise = stoppedAt(failing.Component, failing.Decision, failing.Reason)
	}
	return t
}

// stoppedAt is the one-line answer for a request that did not get through at component. "Blocked" is only
// said of a denial; a request that could not be decided was not blocked (I4).
func stoppedAt(component string, decision TraceDecision, reason string) string {
	if decision == TraceNotAssessable {
		return "Could not be checked at " + component + ": " + reason
	}
	return "Blocked at " + component + ": " + reason
}

// stoppedStep is the name of the step that decided a trace: the first that did not allow the request, or ""
// when every one did. The answer's text leaves it out; it is kept beside it as a detail.
func stoppedStep(t Trace) string {
	for _, st := range t.Steps {
		if st.Decision != TraceAllow {
			return st.Step
		}
	}
	return ""
}

func labelOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
