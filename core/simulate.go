package core

import "strings"

// FaultTypes is every fault type Simulate can apply, in the order they are described to a caller. The API
// description, the MCP tool and the schema each name them all (TestFaultTypes_AreNamedEverywhere).
var FaultTypes = []string{"zone_loss", "region_loss", "node_loss", "nat_gateway_loss", "external_dependency_outage",
	"route_removal", "sg_rule_change", "nacl_rule_change", "target_deregistration", "iam_policy_change"}

// Fault is one declared failure condition for /simulate (PC-82). See Simulate's own doc comment for what each
// type does.
type Fault struct {
	Type   string `json:"type" validate:"required" jsonschema:"required,description=One of: zone_loss; region_loss; node_loss; nat_gateway_loss; external_dependency_outage; route_removal; sg_rule_change; nacl_rule_change; target_deregistration; iam_policy_change. Any other type gives not_assessable."`
	Target string `json:"target" validate:"required" jsonschema:"required,description=What the fault hits. zone_loss: an availability zone that the design's subnets use (e.g. eu-west-1a). region_loss: the workload's region. Every other type: the ID of a component in the design (for iam_policy_change a policy document ID)."`

	// DestinationCIDR is PC-129's own addition — required only for "route_removal":
	// the specific route's own destination_cidr on the named route table (Target).
	// Empty for every other fault type. Not part of any of the six frozen contracts
	// (contracts/CHANGELOG.md), so this is a plain additive field, no version bump.
	DestinationCIDR string `json:"destination_cidr,omitempty" jsonschema:"description=Required only for route_removal — the destination_cidr of the specific route to remove from Target (a route table ID). Empty for every other fault type."`

	// IAMPolicyID/IAMRemoveStatementSid/IAMAddDenyStatement are PC-135's own addition
	// — required only for "iam_policy_change": Target names the policy document
	// (see core/iam_fault.go's own doc comment for the three places a policy ID can
	// come from) to mutate. Exactly one of IAMRemoveStatementSid or
	// IAMAddDenyStatement must be set — the Card's own two named mutations, "remove a
	// statement, add a deny" — never both, never neither.
	IAMRemoveStatementSid string           `json:"iam_remove_statement_sid,omitempty" jsonschema:"description=Required only for iam_policy_change when removing a statement — the Sid of the statement to remove from the policy document named by Target."`
	IAMAddDenyStatement   *PolicyStatement `json:"iam_add_deny_statement,omitempty" jsonschema:"description=Required only for iam_policy_change when adding a deny — a new statement appended to the policy document named by Target. Effect is always forced to Deny regardless of what is supplied here, since this fault only ever injects a new restriction."`

	// SGRuleRemove/SGRuleAdd/NACLRuleRemove/NACLRuleAdd are PC-130's own addition —
	// required only for "sg_rule_change"/"nacl_rule_change": Target names the
	// security-group or NACL node to mutate. Exactly one of the Remove/Add pair for
	// the matching fault type must be set, same "never both, never neither"
	// discipline as IAMRemoveStatementSid/IAMAddDenyStatement above.
	SGRuleRemove   *SGRule   `json:"sg_rule_remove,omitempty" jsonschema:"description=Required only for sg_rule_change when removing a rule — the exact rule (direction, protocol, ports, CIDRs/source SG) to remove from the security group named by Target."`
	SGRuleAdd      *SGRule   `json:"sg_rule_add,omitempty" jsonschema:"description=Required only for sg_rule_change when adding a rule — appended verbatim to the security group named by Target."`
	NACLRuleRemove *NACLRule `json:"nacl_rule_remove,omitempty" jsonschema:"description=Required only for nacl_rule_change when removing a rule — the exact rule to remove from the NACL named by Target."`
	NACLRuleAdd    *NACLRule `json:"nacl_rule_add,omitempty" jsonschema:"description=Required only for nacl_rule_change when adding a rule — appended verbatim to the NACL named by Target."`
	// DeregisterTarget is required only for "target_deregistration": Target names the
	// load balancer, DeregisterTarget the registered target node ID to drop from it.
	DeregisterTarget string `json:"deregister_target,omitempty" jsonschema:"description=Required only for target_deregistration — the node ID of the registered target to drop from the load balancer named by Target."`
}

// Journey is one entry point and one data store, and what the fault did to the connection between them.
// Every surviving entry point is paired with every data store in the design; Status says whether the
// design connected the two at all, so an unconnected store is never listed as a survivor.
type Journey struct {
	EntryPoint string `json:"entry_point"`
	Target     string `json:"target"`
	// Survives is true only when Status is "survives".
	Survives bool          `json:"survives"`
	Status   JourneyStatus `json:"status" jsonschema:"enum=survives,enum=lost,enum=never_connected,enum=not_assessable,description=survives: connected before the fault and still connected. lost: connected before and no path is left. never_connected: the design draws no path between the two. not_assessable: the design does not say whether the two are connected, or the way there leads over a connection that is not documented or not supported."`
}

// SimulateResponse is /simulate's full response shape (PC-82: "{journeys[], capacity,
// severed_paths[], cascade[], verdict}", PRD §6 — verbatim from the ticket's own
// Confirmation criterion, since the referenced PRD/Design doc pages were unavailable).
type SimulateResponse struct {
	Journeys []Journey `json:"journeys"`
	// Capacity is the declared capacity of the compute and container components still running, added up.
	// not_assessable when one of them declares none, when the design has no such component, or when one of
	// them lost a zone.
	Capacity AssessmentEnvelope `json:"capacity"`
	// SeveredPaths is the data stores the fault cut off from every entry point that reached them. A store
	// no entry point was connected to is never in it.
	SeveredPaths []string `json:"severed_paths"`
	// Cascade is the lost components plus every service no entry point can reach any more.
	Cascade []string `json:"cascade"`

	// Verdict is the STRUCTURAL answer only: over the connections the design draws between services, does a
	// path still lead from an entry point to the data stores it reached before the fault? "unaffected",
	// "degraded" (some stores cut off) or "total_outage" (all of them, or no entry point left). A design
	// with no data store is judged on the services behind its entry points. It knows nothing about ports,
	// security groups, network ACLs or routes, so "unaffected" does not mean traffic still flows: Traffic
	// says that. not_assessable when the design draws no traffic connection to reason over (Terraform),
	// unless the fault removes every entry point or everything, and when a lost service lies outside every
	// path from an entry point, because the design then does not say what relied on it. Also not_assessable when
	// an entry point leads to something only over a connection nobody documents or the provider does not support:
	// traffic does not get past one, so the fault cannot have left it unaffected.
	Verdict AssessmentEnvelope `json:"verdict"`

	// Traffic is what the fault did to the declared journeys, all of which flowed before it:
	// "all_journeys_flow", "some_journeys_broken" (including any left with only its declared fallback) or
	// "all_journeys_broken". Baseline has the result for each one. not_assessable, with the reason, when no
	// journey is declared, when one was already blocked, or when one that could not be decided would change
	// the answer.
	Traffic AssessmentEnvelope `json:"traffic"`

	// FlowDetail is the per-declared-journey flow under the fault, hop by hop, with the security group,
	// network ACL and route decisions Verdict does not look at. A journey that relies on a lost component
	// the flow engine does not model is not_assessable, never "flows". Empty (never nil) when the workload
	// declares no journeys.
	FlowDetail []JourneyFlowResult `json:"flow_detail"`

	// Load is PC-127's own addition — PC-126's real per-component utilization
	// (ComputeComponentLoad/RankBottlenecks) against the SAME fault-mutated IR/killed
	// set FlowDetail already reflects, so a Simulate-mode UI can show "before" and
	// "after" utilization for one fault without a second round-trip or reimplementing
	// the load engine. A component that traffic may reach but could not be followed to is listed last, with
	// an unknown load. Empty (never nil) when the workload declares no journeys.
	Load []ComponentLoad `json:"load"`

	// Latency is PC-128's own addition — Layer 3 latency/saturation under the SAME
	// fault-mutated IR and killed set as FlowDetail/Load, one entry per declared
	// journey: assessed (conditional on the listed declared inputs) or not_assessable
	// naming what is missing. Empty (never nil) when the workload declares no journeys.
	Latency []JourneyLatency `json:"latency"`

	// Baseline (PC-161) is whether the design carried the declared traffic BEFORE the fault, kept
	// separate from the result after it, so a journey that was already broken is never reported as
	// having survived. When a declared journey was already blocked, Verdict and Traffic are
	// not_assessable and say why. With no journeys declared there is nothing to validate and
	// Baseline.Summary says so.
	Baseline BaselineValidity `json:"baseline"`
}

// Simulate applies a declared fault set against an IR + Workload, reusing PC-14's
// existing fault-injection engines (SimulateLoss for forward reachability from entry
// points, SurvivingCapacity for the declared-capacity check) rather than duplicating
// them — PC-82's own acceptance criterion, verbatim: "reuses PC-14's existing
// fault-injection logic ... rather than duplicating it — this is the same engine, a
// different entry point."
//
// SCOPE: the types in FaultTypes, and nothing else.
//
// "zone_loss": Target is an availability zone that the design's subnets use. Everything
// placed only in that zone is lost together (core/zone_loss.go), and what is also placed in
// another zone keeps running there. How much capacity went with the zone is never in the
// design, so a capacity, load or latency figure for a component that lost one of its zones
// is not_assessable. So is any answer that depends on a component whose zone the design
// does not settle.
//
// "region_loss": region is not a modeled containment level in the IR — no node
// carries a "region" attribute; AWS subnets carry availability_zone, one level below
// region, and Azure has no per-node AZ attribute at all (see golden/azure/README.md).
// So this answers the only version of "region loss" the IR can honestly support
// today: if the declared workload names EXACTLY the target region and has no OTHER
// declared region, the entire graph is treated as killed — there is no secondary
// region for anything to fail over into, which is a real, correct answer for a
// single-region workload (golden/workload.yaml declares exactly one region), not an
// approximation of a partial regional kill this IR cannot actually compute.
//
// "node_loss" (PC-88): kills exactly the named node ID, nothing else — added when the
// canvas's "click a node and kill it" interaction needed a fault type /simulate could
// honestly answer at that granularity, one that region_loss's whole-graph semantics
// can't provide. Reuses the identical SimulateLoss/SurvivingCapacity engine below —
// killedNodesForFaults only decides WHICH node IDs are in the killed set, never how
// reachability or capacity is computed from that set, so this is genuinely "the same
// engine, a different entry point," not new simulation logic layered on top of it.
//
// "nat_gateway_loss" (PC-129): kills the named NAT gateway node — a real, distinct IR
// node, so this reuses the identical node_loss mechanism (a NAT gateway failing is
// honestly "this node is gone," the same fact node_loss already expresses), not a new
// kind of kill.
//
// "route_removal" (PC-129): Target names a route table, DestinationCIDR names the
// specific route on it — this is an EDGE mutation, not a node kill, so it cannot be
// expressed via the killed-node-set mechanism at all. core.WithRouteRemoved produces
// a mutated COPY of ir (the specific route retargeted to a sentinel that resolves to
// nothing — see that function's own doc comment for why retargeting, not deletion);
// Simulate runs its entire pipeline against that mutated copy instead of the original.
//
// Every fault type also populates FlowDetail (PC-125's real per-journey
// structural flow, itself built on PC-114's request engine) — this is computed for
// EVERY fault type, not specially cased, since it is strictly more precise than the
// pre-existing entryPoint×statefulNode Journey cross-product (which only sees generic
// graph connectivity, not real SG/NACL/route decisions).
//
// Any other fault type, a zone_loss in a design that gives no subnet a zone or does not
// use the named one, a region_loss target that doesn't match the workload's own
// declared region(s), a node_loss/nat_gateway_loss target that doesn't exist in the
// IR, or a route_removal target route table that doesn't exist, returns
// not_assessable with a stated reason rather than guessing — never a fabricated
// partial result.
func Simulate(ir *IR, cat ServiceCatalogue, workload Workload, faults []Fault, prov Provenance) SimulateResponse {
	ir = WithDrawnCalls(ir, cat)
	baselineIR := ir // the design as drawn, before any fault (resolveFaults may return a mutated copy)
	effect, ok, reason := resolveFaults(ir, workload, faults)
	if !ok {
		na := NotAssessable[any](reason, prov).ToEnvelope()
		return SimulateResponse{Journeys: make([]Journey, 0), SeveredPaths: make([]string, 0), Cascade: make([]string, 0), FlowDetail: make([]JourneyFlowResult, 0), Load: make([]ComponentLoad, 0), Latency: make([]JourneyLatency, 0), Capacity: na, Verdict: na, Traffic: na,
			Baseline: BaselineValidity{Summary: na, Journeys: make([]JourneyBaseline, 0)}}
	}
	ir = effect.after
	killed, zone := effect.killed, effect.zone
	// The same faults with every component that may be in a lost zone gone too. An answer is given only when
	// it is the same either way.
	worstIR, worstKilled := ir, killed
	if len(zone.unknown) > 0 {
		worstKilled = zone.allLost(killed)
		worstIR = withGatewaysLost(ir, worstKilled)
	}

	stops := connectionsThatStopTraffic(baselineIR, cat)
	structure := structuralImpact(baselineIR, ir, stops, killed, prov)
	if len(zone.unknown) > 0 {
		structure = zone.settleStructure(baselineIR, structure, structuralImpact(baselineIR, worstIR, stops, worstKilled, prov), prov)
	}

	capValue, capOK, capReason := survivingAppCapacity(ir, workload, killed)
	var capacity AssessmentEnvelope
	if !capOK {
		capacity = NotAssessable[any](capReason, prov).ToEnvelope()
	} else {
		capacity = Assessed[any](capValue, prov).ToEnvelope()
	}
	capacity = zone.settleCapacity(ir, capacity, killed, prov)

	verdict := structure.verdict

	// Per-journey flow against the faulted design, for every fault type.
	flowDetail := make([]JourneyFlowResult, 0)
	load := make([]ComponentLoad, 0)
	latency := make([]JourneyLatency, 0)
	if len(workload.Journeys) > 0 {
		flowDetail = journeyFlowsUnderFault(effect.placed, ir, cat, workload, killed)
		if len(zone.unknown) > 0 {
			zone.settleFlows(effect.placed, workload, killed, flowDetail, journeyFlowsUnderFault(effect.placed, worstIR, cat, workload, worstKilled))
		}
		cases := []faultedDesign{{ir, killed}}
		if len(zone.unknown) > 0 {
			cases = append(cases, faultedDesign{worstIR, worstKilled})
		}
		componentLoad, unknownLoad := componentLoads(ir, cat, workload, killed)
		if len(faults) > 0 {
			keepCertainLoad(effect.placed, cat, cases, workload, flowDetail, componentLoad)
			zone.settleLoad(componentLoad)
			for i := range unknownLoad {
				if zone.touched(unknownLoad[i].NodeID) {
					unknownLoad[i].Capacity = nil // it was declared for what ran before the loss
				}
			}
		}
		latency = latencyUnderLoad(ir, workload, componentLoad, flowDetail, prov)
		// Never nil: a JSON null here is not a list (every slice in this response is kept non-nil).
		load = append(load, RankBottlenecks(componentLoad)...)
		load = append(load, unknownLoad...) // last: nothing is known to compare them by
	}

	// PC-161: validate the baseline first. The same flow engine, on the design as drawn and with no fault.
	baseline := ComputeBaselineValidity(workload, ComputeAllJourneyFlows(baselineIR, cat, workload, nil), flowDetail, prov)
	if sum, ok := baseline.Summary.Value.(string); ok && sum == BaselineSomeDeclaredJourneysBlocked {
		verdict = NotAssessable[any](baselineBlockedReason(baseline), prov).ToEnvelope()
	}

	return SimulateResponse{
		Journeys:     structure.journeys,
		Capacity:     capacity,
		SeveredPaths: structure.severed,
		Cascade:      structure.cascade,
		Verdict:      verdict,
		Traffic:      TrafficOutcome(workload, baseline, prov),
		FlowDetail:   flowDetail,
		Load:         load,
		Latency:      latency,
		Baseline:     baseline,
	}
}

// faultEffect is a fault set applied to a design.
type faultEffect struct {
	// placed is the design before the fault, except that after the loss of a zone what keeps running is placed
	// only in the subnets that are left.
	placed *IR
	// after is placed with the fault's changes to routes, rules, policies and registrations.
	after  *IR
	killed map[string]bool
	zone   zoneImpact // empty unless a zone is lost
}

// resolveFaults is killedNodesForFaults, extended (PC-129) to also produce a mutated
// IR copy for edge-level faults (route_removal) that cannot be expressed as a killed
// node set at all. Every pre-existing fault type's own behavior is unchanged — this
// only adds two new cases and threads the (possibly mutated) IR through.
func resolveFaults(ir *IR, workload Workload, faults []Fault) (effect faultEffect, ok bool, reason string) {
	refuse := func(reason string) (faultEffect, bool, string) { return faultEffect{}, false, reason }
	// Zones first, all together: a component in two zones survives the loss of either and not of both.
	var zones []string
	for _, f := range faults {
		if f.Type == "zone_loss" {
			zones = append(zones, f.Target)
		}
	}
	effect.placed = ir
	if len(zones) > 0 {
		zone, ok, reason := placementOf(ir).lose(zones)
		if !ok {
			return refuse(reason)
		}
		effect.zone, effect.placed = zone, zone.withoutLostSubnets(ir)
	}
	mutatedIR := effect.placed
	for _, f := range faults {
		switch f.Type {
		case "route_removal":
			if !nodeExists(mutatedIR, f.Target) {
				return refuse(missingFromDesign("the route table", f.Target))
			}
			if f.DestinationCIDR == "" {
				return refuse("route_removal needs destination_cidr, to say which route of " + f.Target + " is removed")
			}
			mutatedIR = WithRouteRemoved(mutatedIR, f.Target, f.DestinationCIDR)
		case "iam_policy_change":
			hasRemove := f.IAMRemoveStatementSid != ""
			hasAdd := f.IAMAddDenyStatement != nil
			if hasRemove == hasAdd {
				return refuse("iam_policy_change needs one of iam_remove_statement_sid and iam_add_deny_statement, not both and not neither")
			}
			var mutated *IR
			var ok bool
			if hasRemove {
				mutated, ok = WithIAMStatementRemoved(mutatedIR, f.Target, f.IAMRemoveStatementSid)
				if !ok {
					return refuse("the design has no policy " + f.Target + " with a statement \"" + f.IAMRemoveStatementSid + "\", so the statement could not be removed")
				}
			} else {
				mutated, ok = WithIAMDenyStatementAdded(mutatedIR, f.Target, *f.IAMAddDenyStatement)
				if !ok {
					return refuse(missingFromDesign("the policy", f.Target))
				}
			}
			mutatedIR = mutated
		case "sg_rule_change":
			hasRemove := f.SGRuleRemove != nil
			hasAdd := f.SGRuleAdd != nil
			if hasRemove == hasAdd {
				return refuse("sg_rule_change needs one of sg_rule_remove and sg_rule_add, not both and not neither")
			}
			var mutated *IR
			var ok bool
			if hasRemove {
				mutated, ok = WithSGRuleRemoved(mutatedIR, f.Target, *f.SGRuleRemove)
				if !ok {
					return refuse("the design has no security group " + f.Target + " with exactly this rule, so the rule could not be removed")
				}
			} else {
				rule, problem := sgRuleToAdd(*f.SGRuleAdd)
				if problem != "" {
					return refuse("the security group rule to add could not be read: " + problem)
				}
				mutated, ok = WithSGRuleAdded(mutatedIR, f.Target, rule)
				if !ok {
					return refuse(missingFromDesign("the security group", f.Target))
				}
			}
			mutatedIR = mutated
		case "target_deregistration":
			mutated, ok := WithTargetDeregistered(mutatedIR, f.Target, f.DeregisterTarget)
			if !ok {
				return refuse("the design does not show " + f.DeregisterTarget + " registered as a target of " + f.Target + ", so it could not be deregistered. Targets that an Auto Scaling group, a container service or a controller registers are not visible in a design")
			}
			mutatedIR = mutated
		case "nacl_rule_change":
			hasRemove := f.NACLRuleRemove != nil
			hasAdd := f.NACLRuleAdd != nil
			if hasRemove == hasAdd {
				return refuse("nacl_rule_change needs one of nacl_rule_remove and nacl_rule_add, not both and not neither")
			}
			var mutated *IR
			var ok bool
			if hasRemove {
				mutated, ok = WithNACLRuleRemoved(mutatedIR, f.Target, *f.NACLRuleRemove)
				if !ok {
					return refuse("the design has no network ACL " + f.Target + " with exactly this rule, so the rule could not be removed")
				}
			} else {
				rule, problem := naclRuleToAdd(*f.NACLRuleAdd)
				if problem != "" {
					return refuse("the network ACL rule to add could not be read: " + problem)
				}
				mutated, ok = WithNACLRuleAdded(mutatedIR, f.Target, rule)
				if !ok {
					return refuse(missingFromDesign("the network ACL", f.Target))
				}
			}
			mutatedIR = mutated
		case "nat_gateway_loss", "node_loss":
			// A lost gateway stays the target of the routes that name it, and those routes lead nowhere.
			mutatedIR = withGatewaysLost(mutatedIR, map[string]bool{f.Target: true})
		}
	}
	killed, ok, reason := killedNodesForFaults(mutatedIR, workload, faults)
	if !ok {
		return refuse(reason)
	}
	if len(zones) > 0 {
		for id := range effect.zone.stops {
			killed[id] = true
		}
		mutatedIR = withGatewaysLost(mutatedIR, effect.zone.stops)
	}
	effect.after, effect.killed = mutatedIR, killed
	// Another fault may settle what the zone left open.
	for id := range killed {
		delete(effect.zone.unknown, id)
		delete(effect.zone.reduced, id)
	}
	return effect, true, ""
}

// missingFromDesign is why a fault that names something the design does not have is not simulated.
func missingFromDesign(what, id string) string {
	return what + " " + id + " is not in the design, so this fault could not be simulated"
}

// killedNodesForFaults resolves a fault list into the concrete set of killed node
// IDs. See Simulate's own doc comment for the full scope statement.
func killedNodesForFaults(ir *IR, workload Workload, faults []Fault) (killed map[string]bool, ok bool, reason string) {
	killed = map[string]bool{}
	for _, f := range faults {
		switch f.Type {
		case "region_loss":
			if len(workload.Regions) != 1 || workload.Regions[0] != f.Target {
				return nil, false, "the loss of a region can only be worked out for a workload that declares that one region. Region " + f.Target + " is not the only one declared, and the design does not say which region each component is in"
			}
			for _, n := range ir.Nodes {
				killed[n.ID] = true
			}
		case "node_loss":
			if !nodeExists(ir, f.Target) {
				return nil, false, missingFromDesign("the component", f.Target)
			}
			killed[f.Target] = true
		case "external_dependency_outage":
			// PC-131: take an external_dependency node (payment rail, identity
			// provider, third-party API) down. Only a node that really IS an
			// external_dependency is accepted — refusing to guess, same as every other
			// fault here, since "outage" of an ordinary component is node_loss.
			n, found := nodeByID(ir, f.Target)
			if !found {
				return nil, false, missingFromDesign("the external service", f.Target)
			}
			if n.Type != NodeTypeExternalDependency {
				return nil, false, f.Target + " is part of the design, not an external service. Choose the loss of a component instead"
			}
			killed[f.Target] = true
		case "nat_gateway_loss":
			if !nodeExists(ir, f.Target) {
				return nil, false, missingFromDesign("the NAT gateway", f.Target)
			}
			killed[f.Target] = true
		case "zone_loss", "route_removal", "iam_policy_change", "sg_rule_change", "nacl_rule_change", "target_deregistration":
			// Already applied as an IR mutation by resolveFaults, before ir (this
			// function's own parameter) was even built — nothing to add to the
			// killed-node set for any of these; ir already reflects the change.
		default:
			return nil, false, "fault type \"" + f.Type + "\" is not supported. The fault types are " + strings.Join(FaultTypes, ", ")
		}
	}
	return killed, true, ""
}

func nodeByID(ir *IR, id string) (Node, bool) {
	for _, n := range ir.Nodes {
		if n.ID == id {
			return n, true
		}
	}
	return Node{}, false
}

func nodeExists(ir *IR, id string) bool {
	for _, n := range ir.Nodes {
		if n.ID == id {
			return true
		}
	}
	return false
}
