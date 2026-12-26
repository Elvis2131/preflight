// This file is PC-125: structural traffic flow — which components carry each
// declared journey, and whether/where it stops under a declared fault. Structural
// only, per the Card's own instruction: paths, not quantities (PC-126 owns load).
//
// Reuses PC-114's BuildTrace for every hop's own SG/NACL/route evaluation — never
// reimplemented here — and PC-14's own containment-closure/reachability functions
// (core.ContainmentBlastRadius, core.SimulateLoss) for the CALLER to compute the
// "killed" set a fault produces; this file only consumes that set, per the Card's own
// "do not duplicate it."
//
// PARALLEL PATHS (added under PC-125/126's own follow-up, after the ticket's initial
// pass shipped without them): a single Path element may name more than one node ID,
// joined by "|" (JourneyParallelSeparator) — e.g. Path: {"internet", "alb",
// "app1|app2|app3", "db"} declares that the app tier's three instances are parallel
// alternatives at that position, not three separate journeys. This is deliberately
// additive to the wire shape (Path stays []string, no contracts/workload.schema.json
// version bump needed) — a Path with no "|" anywhere behaves identically to before
// this change, verified by every pre-existing test in this package still passing
// unchanged. This does NOT lift the underlying IR limitation this file's own earlier
// version documented (a real multi-AZ Terraform resource still ingests as one IR
// node) — it gives an architect a way to EXPLICITLY declare known-redundant
// components (e.g. three separately-modelled replica nodes) as parallel members of
// one journey position, which the engine then evaluates and load-divides across for
// real, rather than requiring a real per-AZ-instance IR redesign to do it.
package core

import "sort"

// JourneyInternetSentinel is DeclaredJourney.Path's own reserved first-hop value for
// an internet-originated journey (the Card's own example: "checkout: internet → WAF →
// ALB → ...") — mirrors BuildTrace's own documented convention (empty sourceID, a
// real sourceCIDR) for "internet," which is not a real IR node.
const JourneyInternetSentinel = "internet"

// JourneyParallelSeparator splits one Path element into its parallel member node
// IDs — see this file's own package doc comment.
const JourneyParallelSeparator = "|"

// splitJourneyHopGroup parses one Path element into its member node IDs, trimmed and
// deduplicated. A hop with no separator returns a single-element slice — the
// singleton case every pre-existing caller and test already exercises.
func splitJourneyHopGroup(hop string) []string {
	var out []string
	seen := map[string]bool{}
	start := 0
	for i := 0; i <= len(hop); i++ {
		if i == len(hop) || hop[i:i+1] == JourneyParallelSeparator {
			member := trimSpace(hop[start:i])
			if member != "" && !seen[member] {
				seen[member] = true
				out = append(out, member)
			}
			start = i + 1
		}
	}
	return out
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t') {
		end--
	}
	return s[start:end]
}

func sortedStrings(in []string) []string {
	out := make([]string, len(in))
	copy(out, in)
	sort.Strings(out)
	return out
}

// JourneyHopFlow is one evaluated (source, destination) pair belonging to one
// transition in a journey's declared Path, and whether it actually flows. GroupIndex
// is the destination's own position in Path (1-indexed from the journey's start,
// e.g. 1 for the first transition's destination) — core.ComputeComponentLoad uses it
// to find how many parallel members of that same position were actually reached, to
// divide load across them (PC-126's own LoadDivisionAssumption, now exercised for
// real). For a singleton (non-"|") Path, exactly one JourneyHopFlow is recorded per
// transition, identical to this file's pre-parallel-paths behaviour.
type JourneyHopFlow struct {
	From       string
	To         string
	Allowed    bool
	Reason     string
	GroupIndex int

	// NotAssessable (PC-161) marks a hop that is not allowed because the engine could not DECIDE
	// (an unreadable or unmodelled input), as opposed to a real deny. Allowed is false either way;
	// before this field the two read identically.
	NotAssessable bool `json:",omitempty"`

	// Step is the name of the check that stopped the hop (connection_documented, protocol_accepted,
	// route_selection, sg_dest_ingress, iam_check, ...), empty when it is allowed or the fault removed one of its
	// ends. Reason leaves it out: it is a detail for whoever looks the check up, not part of the answer.
	Step string `json:",omitempty"`

	// Connection says whether the two services connect at all (ADR-009), and Network what the path checks alone
	// found (routes, network ACLs, security groups, permissions). They are two answers: Allowed needs both.
	// Connection is absent when the internet or a component the design does not have is at one end.
	Connection *ConnectionCheck `json:",omitempty"`
	// ConnectionFrom and ConnectionTo are the two services Connection is about, when this hop goes through a part of the
	// network: the service before that part and the one after it.
	ConnectionFrom string        `json:",omitempty"`
	ConnectionTo   string        `json:",omitempty"`
	Network        NetworkAnswer `jsonschema:"enum=open,enum=blocked,enum=could_not_check,enum=not_reached,description=What the routes, network ACLs, security groups and permissions say about this hop, whatever Connection says. not_reached: an earlier step stopped it or the step only follows a DNS name to what it leads to."`
	NetworkReason  string        `jsonschema:"description=Why, in words."`
}

// hopFlow is what a journey records of one checked hop.
func hopFlow(from, to string, group int, t Trace) JourneyHopFlow {
	return JourneyHopFlow{From: from, To: to, Allowed: t.Allowed, Reason: t.Concise, GroupIndex: group,
		NotAssessable: !t.Allowed && traceUndecidable(t), Step: stoppedStep(t),
		Connection: t.Connection, ConnectionFrom: t.ConnectionFrom, ConnectionTo: t.ConnectionTo, Network: t.Network, NetworkReason: t.NetworkReason}
}

// lostInFault is the reason given for a component the fault removes.
func lostInFault(id string) string {
	return stoppedAt(id, HopBlocked, "it is lost in this fault")
}

// JourneyFlowResult is one journey's full structural flow outcome. ReachedByGroup
// mirrors Path position-for-position (len(ReachedByGroup) == len(Path) whenever the
// journey's own start is reachable at all): ReachedByGroup[i] is the sorted list of
// Path[i]'s own declared members that were actually reached, given SG/NACL/route
// evaluation and the caller-supplied killed set. A singleton Path element that is
// reached always appears as a single-element slice here.
type JourneyFlowResult struct {
	JourneyID      string
	Flows          bool
	Hops           []JourneyHopFlow
	ReachedByGroup [][]string
	BlockedAt      string // empty when Flows is true
	BlockedReason  string // empty when Flows is true

	// Degraded is PC-131's own addition: the primary path does not flow (Flows is
	// false, BlockedAt/BlockedReason still describe why) BUT the journey declared a
	// Fallback and that fallback path really does flow under the same fault.
	// DegradedVia is that fallback's own declared description. Never set for a
	// journey with no declared fallback — graceful degradation is never assumed.
	// Load (ComputeComponentLoad) credits only primary-path flow, so a degraded
	// journey's fallback path carries no modelled load — a stated limit, not a claim.
	Degraded    bool   `json:",omitempty"`
	DegradedVia string `json:",omitempty"`

	// NotAssessable (PC-161): the hop this journey stopped at was undecidable, not denied. A journey
	// that stopped there is "could not be checked", never "blocked".
	NotAssessable bool `json:",omitempty"`
}

// traceUndecidable reports whether the step that decided the trace was not_assessable rather than a deny.
func traceUndecidable(t Trace) bool {
	s := decidingStep(t.Steps, t.Protocol)
	return s != nil && s.Decision == TraceNotAssessable
}

// ComputeJourneyFlow walks j's declared Path hop group by hop group. killed may be
// nil (no fault currently applied); any node ID present in it is treated as
// unreachable — a hop candidate touching one stops there without even consulting
// BuildTrace (an unreachable component has no meaningful SG/NACL/route decision left
// to make). Otherwise each hop's flow is exactly BuildTrace's own Allowed/Concise
// result, reused verbatim, never recomputed independently. A parallel group (see
// this file's own package doc comment) is fully evaluated — every reached member of
// the previous position against every declared member of the current one — and Flows
// as a whole only stops once an ENTIRE position's group has zero reached members.
func ComputeJourneyFlow(ir *IR, cat ServiceCatalogue, j DeclaredJourney, killed map[string]bool) JourneyFlowResult {
	result := computeJourneyPathFlow(ir, cat, j, killed, true)
	if result.Flows || j.Fallback == nil {
		return result
	}
	if fallbackFlow(ir, cat, j, killed).Flows {
		result.Degraded = true
		result.DegradedVia = j.Fallback.Description
	}
	return result
}

// fallbackFlow walks j's declared fallback path with the same checks and the same fault as its main one. The
// journey's own IAMCheck is kept on it, which can only make "degraded" harder to claim, never easier (I4: when in
// doubt, fail rather than overclaim). Its hops need no drawn connection: a fallback is often a manual or standby
// route the diagram leaves out.
func fallbackFlow(ir *IR, cat ServiceCatalogue, j DeclaredJourney, killed map[string]bool) JourneyFlowResult {
	j.Path, j.Fallback = j.Fallback.Path, nil
	return computeJourneyPathFlow(ir, cat, j, killed, false)
}

// NetworkRoleNameResolution marks a node that is DNS data only (a record): it is looked up, never sent
// traffic, and has no network interface. It is stamped from the provider mapping's network_role, so
// core never needs a provider name. A DNS node without it (a resolver endpoint) is a real endpoint.
const NetworkRoleNameResolution = "name_resolution"

func resolvesNamesOnly(n Node) bool {
	return n.RawAttributes["network_role"] == NetworkRoleNameResolution
}

// allNameResolution reports whether every member of a hop group is a live name-resolution node.
func allNameResolution(ir *IR, members []string, killed map[string]bool) bool {
	if len(members) == 0 {
		return false
	}
	for _, m := range members {
		n, ok := findNode(ir, m)
		if !ok || killed[m] || !resolvesNamesOnly(n) {
			return false
		}
	}
	return true
}

// anyAddress is where a journey that starts at the internet comes from.
const anyAddress = "0.0.0.0/0"

// permissionFor is the permission a journey states for the step from path[i] to the next one: only its last call has one,
// which may be drawn through a private endpoint.
func (j DeclaredJourney) permissionFor(ir *IR, path []string, i int) *JourneyIAMCheck {
	if i+2 == len(path) || (i+3 == len(path) && isServiceEndpoint(ir, path[i+1])) {
		return j.IAMCheck
	}
	return nil
}

// computeJourneyPathFlow is ComputeJourneyFlow's own original body: one declared Path,
// no fallback logic. followArrows holds each hop to the connections a drawn design shows.
func computeJourneyPathFlow(ir *IR, cat ServiceCatalogue, j DeclaredJourney, killed map[string]bool, followArrows bool) JourneyFlowResult {
	ir = WithDrawnCalls(ir, cat)
	result := JourneyFlowResult{JourneyID: j.ID, Flows: true, Hops: []JourneyHopFlow{}} // a journey with no hop still has a list

	groups := make([][]string, len(j.Path))
	for i, hop := range j.Path {
		groups[i] = splitJourneyHopGroup(hop)
	}

	// Position 0 is the journey's own declared start — trivially "reached" except for
	// a member the caller-supplied fault has already killed (mirrors this file's own
	// pre-parallel-paths behaviour: killed[Path[0]] was already checked on the very
	// first loop iteration below, before this rewrite existed).
	var reached []string
	for _, m := range groups[0] {
		if m == JourneyInternetSentinel || !killed[m] {
			reached = append(reached, m)
		}
	}
	result.ReachedByGroup = append(result.ReachedByGroup, sortedStrings(reached))
	if len(reached) == 0 {
		rep := sortedStrings(groups[0])[0]
		reason := lostInFault(rep)
		result.Flows, result.BlockedAt, result.BlockedReason = false, rep, reason
		return result
	}

	var lookups []string // DNS records resolved since the last network hop
	onward := journeySteps(ir, cat, groups)
	var sending []string // the services whose traffic the parts of the network just reached pass on
	for i := 0; i+1 < len(groups); i++ {
		sources := sortedStrings(reached)
		isFinalTransition := i+2 == len(groups)

		var nextReached []string
		reasonFor := map[string]string{}
		naFor := map[string]bool{}

		// A group made only of name-resolution nodes (a DNS record) is a lookup, not a network hop:
		// the request goes from the previous group straight to the next one, so no trace is run into
		// the record and the sources for the next hop stay what they were. A killed record still
		// stops the journey (the name cannot be resolved), through the normal path below. So does a record
		// at the end: nothing is sent to it, so nobody can say that the traffic arrives.
		if !isFinalTransition && allNameResolution(ir, groups[i+1], killed) {
			result.ReachedByGroup = append(result.ReachedByGroup, sortedStrings(groups[i+1]))
			lookups = append(lookups, sortedStrings(groups[i+1])...)
			continue
		}

		hopPort := j.PortForHop(j.Path[i+1])
		permission := j.permissionFor(ir, j.Path, i)
		check := func(from, to string) Trace {
			return checkAsDrawn(ir, cat, lookups, Hop{From: from, To: to, SourceCIDR: anyAddress, Protocol: j.Protocol, Port: hopPort, Permission: permission,
				Between: servicesBetween(ir, cat, from, to, sending, onward[i+1])})
		}
		checkPermission := isFinalTransition && permission != nil
		for _, d := range sortedStrings(groups[i+1]) {
			if killed[d] {
				reason := lostInFault(d)
				from := ""
				if len(sources) > 0 {
					from = sources[0]
				}
				hop := hopFlow(from, d, i+1, check(from, d)) // the two services still connect, or do not, as before the fault
				hop.Allowed, hop.Reason, hop.NotAssessable, hop.Step = false, reason, false, ""
				hop.Network, hop.NetworkReason = NetworkNotReached, notCheckedBecause+d+" is lost in this fault"
				result.Hops = append(result.Hops, hop)
				reasonFor[d] = reason
				continue
			}
			if len(sources) == 0 {
				reason := stoppedAt(d, HopBlocked, "nothing that sends traffic to it is left")
				result.Hops = append(result.Hops, JourneyHopFlow{From: "", To: d, Allowed: false, Reason: reason, GroupIndex: i + 1,
					Network: NetworkNotReached, NetworkReason: notCheckedBecause + "nothing that sends traffic to " + d + " is left"})
				reasonFor[d] = reason
				continue
			}

			// Only the pairs the design draws are traced. A pair of parallel members nobody drew is not a
			// failure while another drawn pair leads to the same member. Looking a name up needs no arrow.
			lookedUp := allNameResolution(ir, []string{d}, nil)
			var pairs []string
			var undrawn []JourneyHopFlow
			for _, s := range sources {
				decision, reason := TraceAllow, ""
				if followArrows && !lookedUp {
					decision, reason = drawnConnection(ir, append([]string{s}, lookups...), d)
				}
				if decision == TraceAllow {
					pairs = append(pairs, s)
					continue
				}
				hop := hopFlow(s, d, i+1, check(s, d)) // whether they could connect at all is still worth saying
				status := HopBlocked
				if decision == TraceNotAssessable {
					status = HopCouldNotCheck
				}
				hop.Allowed, hop.Reason, hop.NotAssessable, hop.Step = false, stoppedAt(d, status, reason), status == HopCouldNotCheck, "connection_check"
				hop.Network, hop.NetworkReason = NetworkNotReached, notCheckedBecause+"the design does not show traffic between the two"
				undrawn = append(undrawn, hop)
			}
			if len(pairs) == 0 {
				result.Hops = append(result.Hops, undrawn...)
				reasonFor[d], naFor[d] = blockedBy(undrawn)
				continue
			}

			var allowedSource string
			var allowedTrace Trace
			var blocked []JourneyHopFlow
			for _, s := range pairs {
				trace := check(s, d)
				if !isFinalTransition { // a journey may start at a name, and goes on from what the name leads to
					trace = trace.passesOn()
				}
				if checkPermission && !trace.Allowed && trace.Network == NetworkOpen {
					// Something before the network could not be checked. The permission is part of the network's
					// own answer, so that answer is only complete with it.
					trace = withIAMStep(ir, cat, trace, d, j.IAMCheck.PrincipalID, j.IAMCheck.Action, j.IAMCheck.ResourceARN)
				}
				hop := hopFlow(s, d, i+1, trace)
				result.Hops = append(result.Hops, hop)
				if trace.Allowed {
					allowedSource, allowedTrace = s, trace
				} else {
					blocked = append(blocked, hop)
				}
			}
			if allowedSource == "" {
				result.Hops = append(result.Hops, undrawn...)
				reasonFor[d], naFor[d] = blockedBy(append(undrawn, blocked...))
				continue
			}

			// PC-135: the IAM step applies only once every network hop has already
			// passed, and only on the journey's own final hop group (see
			// DeclaredJourney.IAMCheck's own doc comment for why). IAM's own outcome
			// does not depend on which specific source reached d (EvaluateIAMRequest
			// takes no source parameter), so evaluating it once per destination —
			// rather than once per (source, destination) pair — is not a shortcut,
			// it is the actual real answer. It extends the trace of a source that got
			// through, so the network part is never run again with a different answer.
			if checkPermission {
				hop := hopFlow(allowedSource, d, i+1, withIAMStep(ir, cat, allowedTrace, d, j.IAMCheck.PrincipalID, j.IAMCheck.Action, j.IAMCheck.ResourceARN))
				if !hop.Allowed {
					result.Hops = append(result.Hops, hop)
					reasonFor[d], naFor[d] = hop.Reason, hop.NotAssessable
					continue
				}
			}

			nextReached = append(nextReached, d)
		}

		result.ReachedByGroup = append(result.ReachedByGroup, sortedStrings(nextReached))
		if len(nextReached) == 0 {
			// One undecidable member is enough for the journey to possibly run, so it speaks for the group.
			members := sortedStrings(groups[i+1])
			rep := members[0]
			for _, m := range members {
				if naFor[m] {
					rep = m
					break
				}
			}
			result.Flows, result.BlockedAt, result.BlockedReason = false, rep, reasonFor[rep]
			result.NotAssessable = naFor[rep]
			return result
		}
		sending = sendersThrough(ir, cat, sources, sending, nextReached)
		reached, lookups = nextReached, nil
	}
	return result
}

// blockedBy gives the reason a member was not reached: the first source that could not be decided, since
// it might have got through, otherwise the last one tried.
func blockedBy(hops []JourneyHopFlow) (reason string, notAssessable bool) {
	for _, h := range hops {
		if h.NotAssessable {
			return h.Reason, true
		}
	}
	return hops[len(hops)-1].Reason, false
}

// ComputeAllJourneyFlows evaluates every declared journey, in the workload's own
// declared order — deterministic (NFR-1) by construction, since it neither sorts nor
// iterates a map.
func ComputeAllJourneyFlows(ir *IR, cat ServiceCatalogue, workload Workload, killed map[string]bool) []JourneyFlowResult {
	var out []JourneyFlowResult
	for _, j := range workload.Journeys {
		out = append(out, ComputeJourneyFlow(ir, cat, j, killed))
	}
	return out
}
