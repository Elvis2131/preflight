package core

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// CheckHop answers two separate questions about one connection: do the two services connect at all (ADR-009), and
// does the design's network let that connection through. In order, stopping at the first refusal:
//
//	both ends are in the design -> the connection is documented -> the end being called takes the protocol ->
//	routes, network ACLs, security groups
//
// A connection that could not be checked does not stop the network check: its answer is worked out and shown, but
// the request as a whole stays "could not be checked".

// NetworkAnswer is what the path checks alone (routes, network ACLs, security groups, permissions) found.
type NetworkAnswer string

const (
	NetworkOpen          NetworkAnswer = "open"
	NetworkBlocked       NetworkAnswer = "blocked"
	NetworkCouldNotCheck NetworkAnswer = "could_not_check"
	// NetworkNotReached: the network was never asked, because an earlier step stopped the request, or because nothing is
	// sent here: a journey passes a DNS name on to what the name leads to.
	NetworkNotReached NetworkAnswer = "not_reached"
)

// The steps CheckHop adds in front of the network ones.
const (
	stepConnection = "connection_documented"
	stepProtocol   = "protocol_accepted"
	// stepDelivery is the one network step of a delivery the provider makes itself.
	stepDelivery = "provider_delivery"
	// stepNameLookup is the one network step of a hop to a DNS record, and of one from a record to what it leads to.
	stepNameLookup = "name_lookup"
	// stepPort: the answer depends on the port, and the design does not state one.
	stepPort = "port"
	// stepOpener: the answer depends on which side opens the connection, and the design does not settle that.
	stepOpener = "connection_opener"
	// stepWays: the same, but stating a purpose would not settle it, because the ways that differ share one.
	stepWays = "connection_ways"
	// stepCapability: whether Preflight knows enough about a service to follow its traffic. Nothing in the design changes it.
	stepCapability = "capability_check"
)

const notCheckedBecause = "not checked, because "

// Hop is one connection to check. Data flows From -> To; who opens the connection is part of the answer.
type Hop struct {
	// From and To are component IDs. JourneyInternetSentinel is the internet; an empty From is too.
	From, To string
	// Edge and Purpose are what the design says about the arrow. An empty Edge means it draws none, which asks
	// whether the two services can exchange traffic at all.
	Edge    EdgeType
	Purpose ConnectionPurpose
	// Between is set when From or To is a part of the network: the pairs of services whose traffic a journey sends
	// through it here. The connection is then judged between them.
	Between [][2]string
	// Through is the private endpoint the design draws this call through. The answer says so when the call goes another way.
	Through string
	// SourceCIDR is the address range a request from the internet comes from.
	SourceCIDR string
	Protocol   string
	Port       int
	// Permission is the permission given for this call, if there is one. It is checked after the network (withIAMStep);
	// here it only decides what a private endpoint's policy lets through.
	Permission *JourneyIAMCheck
}

func (h Hop) question(source, dest Node) ConnectionQuestion {
	return ConnectionQuestionOf(h.edge(), source, dest)
}

func (h Hop) edge() Edge {
	edge := Edge{Type: h.Edge, Purpose: h.Purpose}
	if edge.Type == "" {
		edge.Type = EdgeTypeRoutesTo
	}
	return edge
}

// CheckHop checks one connection. cat is what is known about each service; an empty one leaves every connection
// "could not be checked".
func CheckHop(ir *IR, cat ServiceCatalogue, hop Hop) Trace {
	if t, ok := checkDrawnCall(ir, cat, hop); ok {
		return t
	}
	hop.Protocol = strings.ToLower(strings.TrimSpace(hop.Protocol))
	if hop.From == JourneyInternetSentinel {
		hop.From = ""
	}
	inbound, outbound := hop.From == "", hop.To == JourneyInternetSentinel
	if !inbound {
		hop.SourceCIDR = "" // a component's own address comes from its subnet
	}
	trace := Trace{Source: hop.From, Destination: hop.To, Protocol: hop.Protocol, Port: hop.Port}
	steps := stepList{prov: NewProvenance(KindDerived, fmt.Sprintf("core/trace:%s->%s:%s/%d", hop.From, hop.To, hop.Protocol, hop.Port))}
	done := func() Trace {
		trace.Steps = steps.steps
		return finalize(trace).drawnThrough(ir, hop.Through)
	}

	if inbound && outbound {
		const reason = "both ends are the internet, which is not in the design, so there is nothing to check"
		steps.add("resolve_source", JourneyInternetSentinel, "find the source in the design", TraceNotAssessable, reason, "")
		trace.Network, trace.NetworkReason, trace.NetworkStep = NetworkCouldNotCheck, reason, "resolve_source"
		return done()
	}

	var source, dest Node
	resolve := func(step, id, what string) (Node, bool) {
		n, ok := findNode(ir, id)
		if !ok {
			steps.add(step, id, "find the "+what+" in the design", TraceNotAssessable, notInDesign(id), "")
			trace.Network, trace.NetworkReason, trace.NetworkStep = NetworkCouldNotCheck, notInDesign(id), step
			return n, false
		}
		if sharedID(ir, id) != "" {
			reason := strings.TrimSuffix(sharedIDReason(id), ".")
			steps.add(step, id, "find the "+what+" in the design", TraceNotAssessable, reason, "")
			trace.Network, trace.NetworkReason, trace.NetworkStep = NetworkCouldNotCheck, reason, step
			return n, false
		}
		steps.add(step, id, "find the "+what+" in the design", TraceAllow, "the "+what+" is in the design", "")
		return n, true
	}
	ok := true
	if !outbound {
		dest, ok = resolve("resolve_destination", hop.To, "destination")
	}
	if ok && !inbound {
		source, ok = resolve("resolve_source", hop.From, "source")
	}
	if !ok {
		if shared := sharedID(ir, hop.From, hop.To); shared != "" && !inbound && !outbound && !cat.empty() {
			source, fromOK := findNode(ir, hop.From)
			dest, toOK := findNode(ir, hop.To)
			if fromOK && toOK {
				check := answerConnection(cat, hop.edge(), source, dest, shared)
				trace.Connection = &check
			}
		}
		return done()
	}

	possible := false  // the connection is documented, so its opener is known
	onNetwork := false // one end is a part of the network
	var judged *judgedPair
	var last func() // a step that comes after the network ones
	const operation = "check whether the two services can connect"
	switch {
	case cat.empty():
		steps.add(stepConnection, hop.To, operation, TraceNotAssessable, "Preflight has no information about any service here, so it cannot say whether this connection makes sense", "")
	case !inbound && !outbound:
		pair := judgedPair{from: source, to: dest, hop: hop, check: answerConnection(cat, hop.edge(), source, dest, "")}
		if pair.check.Verdict == ConnectionNotTraffic {
			onNetwork = true
			pair = throughNetwork(ir, cat, pair)
			if pair.from.ID != source.ID || pair.to.ID != dest.ID {
				trace.ConnectionFrom, trace.ConnectionTo = pair.from.ID, pair.to.ID
			}
		}
		check := pair.check
		judged = &pair
		trace.Connection = &check
		decision, reason := connectionDecision(check, pair.from, pair.to)
		judge := func() {
			steps.addAs(check.Provenance, stepConnection, hop.To, operation, decision, reason, firstURL(check.Evidence))
		}
		if onNetwork && decision == TraceNotAssessable {
			last = judge // a part of the network is no service to connect to: what the network says about it comes first
		} else {
			judge()
		}
		if decision == TraceDeny {
			trace.Network, trace.NetworkReason = NetworkNotReached, notCheckedBecause+"the connection itself is the problem"
			return done()
		}
		possible = check.Verdict == ConnectionPossible
	}

	run := hopRun{ir: ir, cat: cat, hop: hop, source: source, dest: dest, prov: steps.prov, documented: possible, onNetwork: onNetwork}
	if judged != nil {
		run.pair = *judged
	}
	chosen, note := run.way(OpenerSource), ""
	if possible {
		var documented []ConnectionWay
		documented, note = waysToCheck(trace.Connection.Ways, run.pair.hop)
		run.ways = documented
		if onlyALookup(documented) {
			if note = ""; !resolvesNamesOnly(dest) { // a name that leads to a name is only looked up once more, as chosen says
				chosen = run.nameLeads()
			}
		} else if chosen, documented = run.leavingOutDeliveries(documented); len(documented) > 0 {
			chosen = run.agree(documented)
		}
	}
	steps.steps = append(steps.steps, chosen.steps...)
	if last != nil {
		last()
	}
	trace.Network, trace.NetworkReason, trace.NetworkStep = chosen.answer()
	if chosen.opener != "" { // with no single opener, the reason already lists what the pair is documented for
		trace.NetworkReason += note
	}
	trace.opener, trace.ServiceWay = chosen.opener, chosen.way
	if trace.Connection != nil && !possible {
		trace.NetworkReason = "if " + hop.From + " opens the connection: " + trace.NetworkReason
	}
	return done()
}

// throughNetwork judges a hop with a part of the network at one end. A journey names the services on either side of it,
// and the connection is then the one between them. An arrow into the network says only what it leads on to.
func throughNetwork(ir *IR, cat ServiceCatalogue, direct judgedPair) judgedPair {
	var best *judgedPair
	for _, b := range direct.hop.Between {
		from, fromOK := findNode(ir, b[0])
		to, toOK := findNode(ir, b[1])
		if !fromOK || !toOK || from.ID == to.ID {
			continue
		}
		p := judgePair(ir, cat, nil, from, to, sharedID(ir, from.ID, to.ID))
		if p.check.Verdict != ConnectionNotTraffic && (best == nil || verdictRank(p.check.Verdict) > verdictRank(best.check.Verdict)) {
			best = &p
		}
	}
	if best != nil {
		return *best
	}
	if arrow, ok := arrowOf(ir, cat, direct.hop); ok && len(arrow.notFor) > 0 {
		direct.check = arrow.wrongService()
		return direct
	}
	drawsIt, judged := false, false
	for _, e := range ir.Edges {
		if e.From == direct.from.ID && e.To == direct.to.ID {
			drawsIt = drawsIt || arrowCarries(e)
			judged = judged || answerConnection(cat, e, direct.from, direct.to, "").Verdict != ConnectionNotTraffic
		}
	}
	// Nobody drew it from this service: an arrow from the network around it may be for any service there. Or another arrow
	// between the two has an answer of its own, and the findings give that one.
	if !drawsIt || judged || cat.passesOn(direct.from) {
		return direct
	}
	reaches := slices.DeleteFunc(slices.Clone(newNetworkWays(ir, cat).beyond(direct.to.ID)), func(to string) bool {
		return to == direct.from.ID || hasArrow(ir, direct.from.ID, to, arrowTypeCarries)
	})
	if len(reaches) > 0 {
		direct.check = goesOnTo(direct.from.ID, reaches)
	}
	return direct
}

func (c ServiceCatalogue) empty() bool { return len(c.services) == 0 }

func firstURL(evidence []ConnectionEvidence) string {
	if len(evidence) == 0 {
		return ""
	}
	return evidence[0].URL
}

// connectionDecision turns the evaluator's answer into a step. Traffic does not go past a connection nobody
// documents, nor past one the provider refuses. The reason also says why a setting that would have settled the
// answer could not be read from the design.
func connectionDecision(check ConnectionCheck, source, dest Node) (TraceDecision, string) {
	reason := strings.TrimSuffix(check.Reason, ".") // it is quoted inside other sentences
	switch check.Verdict {
	case ConnectionPossible:
		return TraceAllow, reason
	case ConnectionNoDocumentedPath, ConnectionNotSupported:
		return TraceDeny, reason
	}
	for _, m := range check.MissingSettings {
		n := source
		if m.End == "target" {
			n = dest
		}
		if why := unreadSetting(n, m.Key); why != "" {
			reason += fmt.Sprintf(". The %s of %s is set, but could not be read: %s.", m.Label, n.ID, why)
		}
	}
	return TraceNotAssessable, reason
}

// unreadSetting is why a setting the design declares could not be read, or "" when it was read or never declared.
func unreadSetting(n Node, key string) string {
	if n.Service == nil {
		return ""
	}
	for _, s := range n.Service.Settings {
		if s.Key == key && strings.TrimSpace(s.Value) == "" {
			return cmp.Or(s.Provenance.Reason, "no reason was recorded")
		}
	}
	return ""
}

// waysToCheck picks the documented ways that decide who opens the connection. An arrow that does not say what it is
// for is taken as application traffic when the two services exchange any: a way that only copies data or administers
// the service is then left out, and the note says so.
func waysToCheck(ways []ConnectionWay, hop Hop) (picked []ConnectionWay, note string) {
	if hop.purposeStated() {
		return ways, ""
	}
	var asideOpeners []ConnectionOpener
	var asideUses []string
	for _, w := range ways {
		if sharePurpose(w.Purposes, applicationUses) {
			picked = append(picked, w)
		} else {
			asideOpeners, asideUses = append(asideOpeners, w.Opener), append(asideUses, w.Purposes...)
		}
	}
	if len(picked) == 0 {
		return ways, "; the design does not say what this is for. It is documented only for " + usesWords(asideUses, "and") + ", so this is the answer for that use alone"
	}
	used := openersOf(picked)
	if slices.ContainsFunc(asideOpeners, func(o ConnectionOpener) bool { return !slices.Contains(used, o) }) {
		note = "; this is taken as application traffic. If it is for " + usesWords(asideUses, "or") + ", say so on the arrow, because that is opened differently"
	}
	return picked, note
}

// purposeStated reports whether the design says what the arrow is for.
func (h Hop) purposeStated() bool { return h.Purpose != "" || h.Edge == EdgeTypeReplicatesTo }

func usesWords(uses []string, last string) string {
	var words []string
	for _, u := range sortedUnique(uses) {
		words = append(words, useWords(u))
	}
	return joinWith(words, last)
}

// openersOf lists who may open a documented connection, each once, in a fixed order.
func openersOf(ways []ConnectionWay) []ConnectionOpener {
	var out []ConnectionOpener
	for _, o := range []ConnectionOpener{OpenerSource, OpenerTarget, OpenerServiceSide} {
		if slices.ContainsFunc(ways, func(w ConnectionWay) bool { return w.Opener == o }) {
			out = append(out, o)
		}
	}
	return out
}

// hopRun is one hop whose connection was not refused.
type hopRun struct {
	ir           *IR
	cat          ServiceCatalogue
	hop          Hop
	source, dest Node
	prov         Provenance
	pair         judgedPair // the two services the connection is between: source and dest, unless one is part of the network
	documented   bool
	ways         []ConnectionWay // the documented ones being checked
	onNetwork    bool            // one end is part of the network, so there is no protocol to ask it about
}

// leavingOutDeliveries drops the ways the provider delivers itself when the hop is through a part of the network: such
// traffic does not pass there. With nothing left, chosen says so.
func (r hopRun) leavingOutDeliveries(documented []ConnectionWay) (chosen hopWay, rest []ConnectionWay) {
	if !r.onNetwork {
		return hopWay{}, documented
	}
	rest = slices.DeleteFunc(slices.Clone(documented), func(w ConnectionWay) bool { return w.Opener == OpenerServiceSide })
	if len(rest) > 0 {
		return hopWay{}, rest
	}
	l := stepList{prov: r.prov}
	l.add(stepDelivery, r.hop.To, "find who carries this traffic", TraceNotAssessable,
		"the provider delivers this on its own network, so it does not pass the parts of the network this path names", r.deliveryRule())
	return hopWay{steps: l.steps}, nil
}

// hopWay is the protocol and network steps of a hop when one given side opens the connection.
type hopWay struct {
	opener ConnectionOpener
	steps  []TraceStep
	way    *ServiceWay
}

// answer is what the network steps found, why, and which step decided it.
func (w hopWay) answer() (NetworkAnswer, string, string) {
	assumed, reached := "", ""
	for _, s := range w.steps {
		switch {
		case s.Step == stepProtocol && s.Decision == TraceDeny:
			return NetworkNotReached, notCheckedBecause + s.Reason, ""
		case s.Step == stepProtocol && s.Provenance.Kind == KindAssumed:
			assumed = "; " + s.Reason
		case s.Step == stepProtocol:
		case s.Decision == TraceDeny:
			return NetworkBlocked, s.Reason, s.Step
		case s.Decision == TraceNotAssessable:
			return NetworkCouldNotCheck, s.Reason, s.Step
		case s.Step == stepDelivery:
			return NetworkOpen, s.Reason, s.Step
		case s.Step == stepServiceAddress:
			reached = s.Reason
		}
	}
	if reached != "" {
		return NetworkOpen, reached, stepServiceAddress
	}
	return NetworkOpen, "the routes, network ACLs and security groups in the design let it through" + assumed, ""
}

// decision is the way's own outcome.
func (r hopRun) decision(w hopWay) TraceDecision {
	if s := decidingStep(w.steps, r.hop.Protocol); s != nil {
		return s.Decision
	}
	return TraceAllow
}

// way checks the hop with the connection opened from one side. The return path is part of each check, so only
// the side that opens it changes.
func (r hopRun) way(opener ConnectionOpener) hopWay {
	l := stepList{prov: r.prov}
	if opener == OpenerServiceSide {
		l.add(stepDelivery, r.hop.To, "find who carries this traffic", TraceAllow,
			"the provider delivers this on its own network, so the routes, network ACLs and security groups in the design play no part", r.deliveryRule())
		if slices.ContainsFunc(r.deliveries(), func(w ConnectionWay) bool { return slices.Contains(w.Purposes, useRequest) }) {
			r.registration(&l) // a load balancer's own logs and events do not go to its targets
		}
		return hopWay{opener: opener, steps: l.steps, way: l.way}
	}
	if resolvesNamesOnly(r.dest) {
		l.add(stepNameLookup, r.dest.ID, "find where the name leads", TraceNotAssessable,
			"a DNS record is only looked up, and no traffic is sent to it. Check the traffic to what the name leads to", "")
		return hopWay{opener: opener, steps: l.steps, way: l.way}
	}
	caller, callee := r.source, r.dest
	if opener == OpenerTarget {
		caller, callee = callee, caller
	}
	if r.hop.To != JourneyInternetSentinel && !r.onNetwork {
		l.steps = append(l.steps, r.protocol(callee))
	}
	if !l.refused() {
		r.network(&l, opener, caller, callee)
	}
	w := hopWay{opener: opener, steps: l.steps, way: l.way}
	if w.way != nil {
		w.way.Answer, _, w.way.Step = w.answer()
		w.way.At = w.steps[len(w.steps)-1].Component
	}
	return w
}

// onlyALookup reports whether what joins the two ends is that a DNS name leads there. The logs of a name, or the key it
// signs with, are a delivery like any other.
func onlyALookup(ways []ConnectionWay) bool {
	return slices.ContainsFunc(ways, func(w ConnectionWay) bool { return w.onlyLookup })
}

// nameLeadsTo is all there is to say about the way from a DNS name to a component.
func nameLeadsTo(n Node) string {
	if n.Type == NodeTypeDNS {
		return "the name leads to another name, " + n.ID + ", and no traffic is sent to a name"
	}
	return "the name leads to " + n.ID + ". Whoever looks it up connects there itself, so the name sends no traffic that could be checked"
}

func (r hopRun) nameLeads() hopWay {
	l := stepList{prov: r.prov}
	l.add(stepNameLookup, r.hop.To, "find where the name leads", TraceNotAssessable, nameLeadsTo(r.pair.to), r.deliveryRule())
	return hopWay{opener: OpenerServiceSide, steps: l.steps}
}

// passesOn turns the answer of a DNS name into a step that a journey goes on from: the name leads there, and nothing was
// checked on the way. Any other trace stays as it is.
func (t Trace) passesOn() Trace {
	if t.opener != OpenerServiceSide || t.NetworkStep != stepNameLookup {
		return t
	}
	t.Steps = slices.Clone(t.Steps)
	t.Steps[len(t.Steps)-1].Decision = TraceAllow
	t.Allowed, t.Concise, t.Network, t.NetworkStep = true, t.NetworkReason, NetworkNotReached, ""
	return t
}

// refused reports whether the last step is a denial.
func (l *stepList) refused() bool {
	return len(l.steps) > 0 && l.steps[len(l.steps)-1].Decision == TraceDeny
}

// deliveries lists the documented ways between the two services that the provider carries out itself.
func (r hopRun) deliveries() []ConnectionWay {
	return slices.DeleteFunc(slices.Clone(CheckConnection(r.cat, r.pair.hop.question(r.pair.from, r.pair.to)).Ways),
		func(w ConnectionWay) bool { return w.Opener != OpenerServiceSide })
}

// deliveryRule is where the provider says so.
func (r hopRun) deliveryRule() string {
	if ways := r.deliveries(); len(ways) > 0 {
		return firstURL(ways[0].Evidence)
	}
	return ""
}

// network checks the design's own network for a connection caller opens to callee, up to the first step that does
// not let it through. A protocol step that could not be decided does not stop it.
func (r hopRun) network(l *stepList, opener ConnectionOpener, caller, callee Node) {
	for _, n := range []Node{r.source, r.dest} {
		if n.RawAttributes["network_role"] == NetworkRoleServiceEndpoint {
			r.throughEndpoint(l, opener, n)
			return
		}
	}
	if r.hop.To != JourneyInternetSentinel && r.callsProvider(callee) {
		r.callService(l, opener, caller, callee)
		return
	}
	if p := r.hop.Port; portBased(r.hop.Protocol) && (p < 1 || p > 65535) {
		steps, settles := r.onAnyPort(caller, callee)
		l.steps = append(l.steps, steps...)
		if settles {
			l.add(stepPort, cmp.Or(callee.ID, r.hop.To), "find the port this connection uses", TraceNotAssessable, "the port this connection uses is not stated", "")
		}
		return
	}
	r.onPort(l, caller, callee, r.hop.Port)
}

// onAnyPort is the network check when nobody states the port. settles reports whether a port would get an answer the
// design does not give yet, so that it is worth asking for. When every port gets the same one, steps has that answer.
func (r hopRun) onAnyPort(caller, callee Node) (steps []TraceStep, settles bool) {
	var tried []hopPlacement
	var stop TraceStep
	for i, port := range r.portsToTry(caller, callee) {
		l := stepList{prov: r.prov}
		r.onPort(&l, caller, callee, port)
		last := len(l.steps) - 1
		if last < 0 || (i > 0 && l.steps[last].Decision != stop.Decision) {
			return nil, true
		}
		tried = append(tried, hopPlacement{steps: l.steps})
		if i == 0 {
			steps, stop = l.steps[:last], l.steps[last]
			continue
		}
		same := 0
		for same < min(len(steps), last) && steps[same] == l.steps[same] {
			same++
		}
		steps = steps[:same] // a rule that is about some ports only says nothing here
	}
	if stop.Decision == TraceAllow {
		return everyStep(tried), false
	}
	return append(steps, stop), false
}

// portsToTry is one port for each group of ports the security groups and network ACLs at the two ends treat alike.
func (r hopRun) portsToTry(caller, callee Node) []int {
	ports := []int{1}
	rule := func(from, to int) { ports = append(ports, from, to+1) }
	for _, n := range []Node{caller, callee} {
		if n.ID == "" {
			continue
		}
		for _, s := range SecurityGroupProfile(r.ir.Nodes, r.ir.Edges, n.ID).Rules {
			rule(s.FromPort, s.ToPort)
		}
		subnets, _ := trafficSubnets(r.ir, n.ID)
		for _, s := range subnets {
			acl, _ := ResolveSubnetNACL(r.ir.Nodes, r.ir.Edges, s)
			for _, a := range acl.Profile.Rules {
				rule(a.FromPort, a.ToPort)
			}
		}
	}
	slices.Sort(ports)
	return slices.DeleteFunc(slices.Compact(ports), func(p int) bool { return p < 1 || p > 65535 })
}

// onPort runs the design's own network checks for one port.
func (r hopRun) onPort(l *stepList, caller, callee Node, port int) {
	before := len(l.steps)
	stopped := func() bool { return len(l.steps) > before && l.stopped() }
	if r.hop.To == JourneyInternetSentinel {
		outboundNetwork(l, r.ir, caller, r.hop.Protocol, port)
		return
	}
	hopNetwork(l, r.ir, caller, callee, r.hop.SourceCIDR, r.hop.Protocol, port)
	if stopped() {
		return
	}
	if caller.ID == r.source.ID {
		r.registration(l)
	}
	if !stopped() {
		readInFull(l, callee)
	}
}

func portBased(protocol string) bool { return protocol == "tcp" || protocol == "udp" }

// registration checks a load balancer still sends to the destination (PC-130, PC-150). Its targets are modelled
// by canvas arrows or by attachment resources. Attachments alone can prove a target registered but never that one
// is not, so an unlisted target is not_assessable there. With no modelled registration nothing is claimed.
func (r hopRun) registration(l *stepList) {
	if r.source.ID == "" || r.source.Type != NodeTypeLoadBalancer {
		return
	}
	const operation = "check the destination is a registered target of the load balancer"
	lb, target := r.source.ID, r.dest.ID
	switch targetRegistration(r.ir, lb, target) {
	case registrationRegistered:
		l.add("target_registration", target, operation, TraceAllow, target+" is registered with "+lb, "")
	case registrationDeregistered, registrationAbsent:
		l.add("target_registration", target, operation, TraceDeny, target+" is not a registered target of "+lb+" (deregistered or never registered)", "LB "+lb+" targets")
	case registrationNotListed:
		l.add("target_registration", target, operation, TraceNotAssessable,
			target+" is not among the targets the design registers with "+lb+" through attachment resources, and a target group can also be filled by an Auto Scaling group, a container service or a controller, none of which the design shows", "")
	}
}

// readInFull is the last step: structural completeness only, since nothing is contacted.
func readInFull(l *stepList, callee Node) {
	decision, reason := TraceAllow, callee.ID+" could be read in full from the design"
	if callee.Resolution != ResolutionKnown {
		decision, reason = TraceNotAssessable, callee.ID+" could not be read in full from the design, so whether it can answer is not known"
	}
	l.add("target_health", callee.ID, "check the destination could be read in full (nothing is contacted, so this is not a live health check)", decision, reason, "")
}

// agree checks the network once for each side that may open the connection. When every side gives the same answer, that
// is the answer. Otherwise it could not be decided, and the step says what would settle it.
func (r hopRun) agree(documented []ConnectionWay) hopWay {
	var ways []hopWay
	for _, opener := range openersOf(documented) {
		ways = append(ways, r.way(opener))
	}
	first, _, _ := ways[0].answer()
	differ := slices.ContainsFunc(ways, func(w hopWay) bool {
		a, _, _ := w.answer()
		return a != first || r.decision(w) != r.decision(ways[0])
	})
	if !differ {
		if r.pair.hop.purposeStated() || slices.ContainsFunc(documented, func(w ConnectionWay) bool { return sharePurpose(w.Purposes, applicationUses) }) {
			return ways[0]
		}
		return r.copyOnly(documented, ways[0])
	}
	settles := !r.pair.hop.purposeStated()
	named := map[string]bool{}
	uses, summaries := make([][]string, len(ways)), make([]string, len(ways))
	for i, w := range ways {
		for _, d := range documented {
			if d.Opener == w.opener {
				uses[i], summaries[i] = append(uses[i], d.Purposes...), cmp.Or(summaries[i], d.Summary)
			}
		}
		for _, u := range sortedUnique(uses[i]) {
			settles = settles && !named[u]
			named[u] = true
		}
	}
	if !settles && !slices.ContainsFunc(ways, func(w hopWay) bool { return r.decision(w) == TraceDeny }) {
		// Every way gets through but one that could not be checked: what is not known about that one is all that is missing.
		return ways[slices.IndexFunc(ways, func(w hopWay) bool { return r.decision(w) == TraceNotAssessable })]
	}
	var parts []string
	for i, w := range ways {
		answer, reason, _ := w.answer()
		says := map[NetworkAnswer]string{NetworkOpen: "it gets through", NetworkBlocked: "it is blocked (" + reason + ")",
			NetworkCouldNotCheck: "it could not be checked (" + reason + ")", NetworkNotReached: "it is refused (" + strings.TrimPrefix(reason, notCheckedBecause) + ")"}[answer]
		what := usesWords(uses[i], "or")
		if !settles && summaries[i] != "" {
			what += " (" + strings.TrimSuffix(summaries[i], ".") + ")" // the purpose alone does not tell them apart
		}
		parts = append(parts, "for "+what+", "+says)
	}
	advice := "The design does not say which one it uses"
	if settles {
		advice = "Say what the connection is for to get one answer"
	}
	way := r.undecided("this connection can work in more than one way, and the network answer differs: " + strings.Join(parts, "; ") + ". " + advice)
	if !settles {
		way.steps[0].Step = stepWays
	}
	if i := slices.IndexFunc(ways, func(w hopWay) bool { return w.way != nil }); i >= 0 {
		way.way = ways[i].way
	}
	return way
}

// copyOnly is the answer for an arrow that does not say what it is for, between two services documented only for copying
// data or for administration. way is the answer for that use, which proves nothing about other traffic: a refusal decides
// nothing, and getting through counts only when a call from the source would get through too, or when the two are known to
// exchange nothing else.
func (r hopRun) copyOnly(documented []ConnectionWay, way hopWay) hopWay {
	var uses []string
	for _, w := range documented {
		uses = append(uses, w.Purposes...)
	}
	only := "this pair is documented only for " + usesWords(uses, "or")
	const advice = ". Say what the connection is for to get an answer"
	switch r.decision(way) {
	case TraceDeny:
		_, reason, _ := way.answer()
		return r.undecided(only + ", and that would not get through (" + strings.TrimPrefix(reason, notCheckedBecause) + ")" + advice)
	case TraceAllow:
		if way.opener == OpenerSource || !r.mayCarryApplicationTraffic() {
			return way
		}
		call := r.way(OpenerSource)
		if r.decision(call) != TraceAllow {
			_, reason, _ := call.answer()
			return r.undecided(only + ". That gets through, but a call from " + r.source.ID + " to " + r.dest.ID + " may not (" + strings.TrimPrefix(reason, notCheckedBecause) + ")" + advice)
		}
	}
	return way
}

// mayCarryApplicationTraffic reports whether nobody can rule out that the two services exchange application traffic.
func (r hopRun) mayCarryApplicationTraffic() bool {
	return slices.ContainsFunc([]ConnectionPurpose{PurposeRequest, PurposeEvent, PurposeLogOrExport}, func(p ConnectionPurpose) bool {
		hop := r.pair.hop
		hop.Purpose = p
		return CheckConnection(r.cat, hop.question(r.pair.from, r.pair.to)).Verdict == ConnectionNotAssessable
	})
}

// undecided is the answer of a hop whose opener is what decides, and is not known.
func (r hopRun) undecided(reason string) hopWay {
	l := stepList{prov: r.prov}
	l.add(stepOpener, r.hop.To, "find who opens this connection", TraceNotAssessable, reason, "")
	return hopWay{steps: l.steps}
}
