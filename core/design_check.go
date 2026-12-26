package core

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// CheckDesign tests everything a design draws in one go: every connection, every path through them, and every declared
// journey. It decides nothing itself. A connection has CheckHop's answer and a journey ComputeJourneyFlow's, so a
// connection reads the same here, in a trace and in a simulation.

// DesignStatus is the one answer for the whole design.
type DesignStatus string

const (
	DesignProblemsFound DesignStatus = "problems_found"
	// DesignNotAllChecked: no problem was found, and something was not checked. That is not a pass.
	DesignNotAllChecked DesignStatus = "could_not_check_everything"
	DesignAllWork       DesignStatus = "all_connections_work"
)

// HopStatus is the one answer for one connection.
type HopStatus string

const (
	HopWorks HopStatus = "works"
	// HopNetworkNotChecked: the two services do connect, and whether the design's network lets them is not known.
	HopNetworkNotChecked HopStatus = "makes_sense_network_not_checked"
	HopBlocked           HopStatus = "blocked"
	HopNoDocumentedWay   HopStatus = "no_documented_way"
	HopNotSupported      HopStatus = "not_supported"
	HopCouldNotCheck     HopStatus = "could_not_check"
)

// rank orders the answers from best to worst. Two arrows between the same components are as good as the better one,
// two declared uses of one arrow as bad as the worse one.
func (s HopStatus) rank() int {
	return slices.Index([]HopStatus{HopWorks, HopNetworkNotChecked, HopCouldNotCheck, HopBlocked, HopNoDocumentedWay, HopNotSupported}, s)
}

// refused reports whether traffic is known to stop there.
func (s HopStatus) refused() bool { return s.rank() >= HopBlocked.rank() }

// HopCounts is how many connections have each answer.
type HopCounts struct {
	Works             int `json:"works"`
	NetworkNotChecked int `json:"makes_sense_network_not_checked"`
	Blocked           int `json:"blocked"`
	NoDocumentedWay   int `json:"no_documented_way"`
	NotSupported      int `json:"not_supported"`
	CouldNotCheck     int `json:"could_not_check"`
}

func (c *HopCounts) add(s HopStatus) {
	switch s {
	case HopWorks:
		c.Works++
	case HopNetworkNotChecked:
		c.NetworkNotChecked++
	case HopBlocked:
		c.Blocked++
	case HopNoDocumentedWay:
		c.NoDocumentedWay++
	case HopNotSupported:
		c.NotSupported++
	default:
		c.CouldNotCheck++
	}
}

// PortSource says where the port of a connection comes from.
type PortSource string

const (
	PortStated  PortSource = "stated"
	PortAssumed PortSource = "assumed"
	PortUnknown PortSource = "unknown"
)

// CheckedPort is the port a connection was checked with.
type CheckedPort struct {
	Number   int        `json:"number,omitempty"`
	Protocol string     `json:"protocol,omitempty"`
	Source   PortSource `json:"source" jsonschema:"enum=stated,enum=assumed,enum=unknown,description=stated: a declared journey uses it. assumed: nobody states one and this is the only default the provider documents (evidence has the page). unknown: neither."`
	// Evidence is where the provider documents an assumed port.
	Evidence []ConnectionEvidence `json:"evidence,omitempty"`
	// MissingSettings are the settings that decide which default port an unknown one is. Stating them gives the port.
	MissingSettings []MissingSetting `json:"missing_settings,omitempty"`
	// Suggestions are ports to offer when it is unknown, the most likely first. Nothing was checked with them.
	Suggestions []SuggestedPort `json:"suggestions,omitempty"`
	Provenance  Provenance      `json:"provenance"`
}

// CheckedNetwork is what the design's own network says about a connection.
type CheckedNetwork struct {
	Answer NetworkAnswer `json:"answer" jsonschema:"enum=open,enum=blocked,enum=could_not_check,enum=not_reached"`
	// Step names the check that decided it, when one did.
	Step string `json:"step,omitempty"`
	// At is the component where it was found to be blocked, or could not be checked.
	At     string `json:"at,omitempty"`
	Reason string `json:"reason"`
	// ServiceWay is there when code in the design's own subnets calls a service at an address the provider runs, and says
	// what the call goes through.
	ServiceWay *ServiceWay `json:"service_way,omitempty"`
}

// CheckedConnection is the answer for one arrow that carries traffic.
type CheckedConnection struct {
	EdgeID  string            `json:"edge_id"`
	From    string            `json:"from"`
	To      string            `json:"to"`
	Purpose ConnectionPurpose `json:"purpose,omitempty"`
	Status  HopStatus         `json:"status" jsonschema:"enum=works,enum=makes_sense_network_not_checked,enum=blocked,enum=no_documented_way,enum=not_supported,enum=could_not_check"`
	// Reason says why, in words.
	Reason string `json:"reason"`
	// Call is there when the arrow leads into a private endpoint or out of one and it is known which call it is a part of.
	// The answer is the answer of that call. Several arrows may be about the same one.
	Call *DrawnCall `json:"call,omitempty"`
	// Check says whether the two services connect at all. Absent when the design does not have one of them.
	Check   *ConnectionCheck `json:"check,omitempty"`
	Network CheckedNetwork   `json:"network"`
	// Port is absent when no port plays a part in the answer.
	Port *CheckedPort `json:"port,omitempty"`
	// Gap is what is missing for an answer. Absent when there is one.
	Gap *ConnectionGap `json:"gap,omitempty"`
	// Accepted is who chose to live with a no_documented_way answer. The answer stays what it is.
	Accepted   *Waiver    `json:"accepted,omitempty"`
	Provenance Provenance `json:"provenance"`

	calls []Edge // all the calls an arrow to or from a private endpoint is a part of
}

// DrawnCall is a call that is drawn through a private endpoint.
type DrawnCall struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Through string `json:"through"`
}

// UncheckedArrow is an arrow between two components that does not say that traffic flows along it.
type UncheckedArrow struct {
	EdgeID string   `json:"edge_id"`
	From   string   `json:"from"`
	To     string   `json:"to"`
	Type   EdgeType `json:"type"`
	Reason string   `json:"reason"`
}

// DesignCheck is the result.
type DesignCheck struct {
	Status      DesignStatus        `json:"status" jsonschema:"enum=problems_found,enum=could_not_check_everything,enum=all_connections_work,description=all_connections_work is only said when every connection and every declared journey was checked and works. An accepted warning is still a problem."`
	Counts      HopCounts           `json:"counts"`
	Connections []CheckedConnection `json:"connections"`
	// Paths are the ways through the design, from each component nothing leads to, to each one that leads nowhere.
	Paths          []CheckedPath `json:"paths"`
	PathsTruncated *PathsCut     `json:"paths_truncated,omitempty"`
	// NotCheckedAsTraffic are arrows such as "depends on". A connection may hide behind one, so none of them is a pass.
	NotCheckedAsTraffic []UncheckedArrow `json:"not_checked_as_traffic"`
	// Unconnected are the components no arrow joins to another one.
	Unconnected []string `json:"unconnected"`
	// Journeys are the declared ones, in declared order.
	Journeys []JourneyFlowResult `json:"journeys"`
	// Fallbacks are the other paths that journeys declare for when their own one fails, each checked like a journey.
	Fallbacks []JourneyFlowResult `json:"journey_fallbacks,omitempty"`
	// JourneyNotes say what the answer of a journey leaves out.
	JourneyNotes []JourneyNote `json:"journey_notes,omitempty" jsonschema:"description=Journeys that end at a DNS name. A name is only looked up there and nothing is sent to it so there is no traffic to check. Each could not be checked."`
	Provenance   Provenance    `json:"provenance"`
}

// JourneyNote is about one declared journey, or its fallback.
type JourneyNote struct {
	JourneyID string `json:"journey_id"`
	Fallback  bool   `json:"fallback,omitempty"`
	Reason    string `json:"reason"`
}

// onlyLookedUp is said of a path or a journey whose last component is a DNS name.
const onlyLookedUp = "this step only looks up a name, so no traffic was checked there"

// CheckDesign tests the design ir. cat is what is known about each service; with an empty one every connection "could
// not be checked".
func CheckDesign(ir *IR, cat ServiceCatalogue, w Workload) DesignCheck {
	d := newDesignRun(ir, cat, w)
	ir = d.ir // with the calls that are drawn through a private endpoint
	out := DesignCheck{Connections: []CheckedConnection{}, Paths: []CheckedPath{}, NotCheckedAsTraffic: []UncheckedArrow{}, Unconnected: []string{},
		Journeys: append([]JourneyFlowResult{}, ComputeAllJourneyFlows(ir, cat, w, nil)...), Provenance: NewProvenance(KindDerived, "core/design_check")}

	for _, e := range ir.Edges {
		if _, isRoute := e.RawAttributes["destination_cidr"]; isRoute || e.Type == EdgeTypeContainedIn {
			continue // a route table entry, or where something is placed
		}
		if isDrawnCall(e) {
			d.between[[2]string{e.From, e.To}] = d.better(d.connection(e))
			continue // the arrows it is drawn with are listed
		}
		if why := d.noTraffic(e); why != "" {
			if d.joinsComponents(e) || drawnAsTraffic(e) {
				out.NotCheckedAsTraffic = append(out.NotCheckedAsTraffic, UncheckedArrow{EdgeID: e.ID, From: e.From, To: e.To, Type: e.Type, Reason: why})
			}
			continue
		}
		out.Connections = append(out.Connections, d.connection(e))
	}
	slices.SortStableFunc(out.Connections, func(a, b CheckedConnection) int {
		return cmp.Or(cmp.Compare(a.EdgeID, b.EdgeID), cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To), cmp.Compare(a.Purpose, b.Purpose))
	})
	for _, c := range out.Connections {
		d.between[[2]string{c.From, c.To}] = d.better(c)
	}
	out.Counts = countOf(out.Connections)
	// Traffic between the two was drawn and checked, or a name leads there, so an arrow that says something else about them
	// hides nothing.
	out.NotCheckedAsTraffic = slices.DeleteFunc(out.NotCheckedAsTraffic, func(a UncheckedArrow) bool {
		pair := [2]string{a.From, a.To}
		_, checked := d.between[pair]
		return checked || (d.leads[pair] && !drawnAsTraffic(Edge{Type: a.Type}))
	})
	slices.SortStableFunc(out.NotCheckedAsTraffic, func(a, b UncheckedArrow) int {
		return cmp.Or(cmp.Compare(a.EdgeID, b.EdgeID), cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
	})

	joined := map[string]bool{}
	for _, c := range out.Connections {
		joined[c.From], joined[c.To] = true, true
	}
	for _, a := range out.NotCheckedAsTraffic {
		joined[a.From], joined[a.To] = true, true
	}
	for _, n := range ir.Nodes {
		if takesPart(n) && !joined[n.ID] {
			out.Unconnected = append(out.Unconnected, n.ID)
		}
	}
	out.Unconnected = append([]string{}, sortedUnique(out.Unconnected)...)

	drawn, cut := designPaths(ir)
	for _, nodes := range drawn {
		out.Paths = append(out.Paths, d.path(nodes))
	}
	out.PathsTruncated = cut
	note := func(j DeclaredJourney, path []string, fallback bool) {
		if last := splitJourneyHopGroup(path[len(path)-1]); allNameResolution(ir, last, nil) {
			out.JourneyNotes = append(out.JourneyNotes, JourneyNote{JourneyID: j.ID, Fallback: fallback,
				Reason: "The last step is " + joinWith(last, "and") + ": " + onlyLookedUp + ". Add what the name leads to as the next step to check it."})
		}
	}
	for _, j := range w.Journeys {
		note(j, j.Path, false)
		if j.Fallback != nil {
			note(j, j.Fallback.Path, true)
			out.Fallbacks = append(out.Fallbacks, fallbackFlow(ir, cat, j, nil))
		}
	}
	out.Status = d.overall(out, w.Journeys)
	return out
}

// overall is never "all connections work" while anything is wrong or was not checked.
func (d designRun) overall(r DesignCheck, journeys []DeclaredJourney) DesignStatus {
	problem := false
	unchecked := len(r.Connections) == 0 || len(r.JourneyNotes) > 0
	add := func(s HopStatus) {
		problem = problem || s.refused()
		unchecked = unchecked || s != HopWorks
	}
	for _, c := range r.Connections {
		add(c.Status)
		if d.isName(c.From) {
			add(d.wayIn([]string{c.From}, c.To).Status) // also when the path it starts is not among those listed
		}
	}
	for _, a := range r.NotCheckedAsTraffic {
		if d.leads[[2]string{a.From, a.To}] {
			add(d.wayIn([]string{a.From}, a.To).Status) // where a name leads is checked from whoever looks it up
		} else {
			unchecked = true
		}
	}
	for _, p := range r.Paths {
		add(p.Status)
	}
	declared := func(path []string, r JourneyFlowResult) {
		switch {
		case r.NotAssessable:
			unchecked = true
		case !r.Flows:
			problem = true
		default:
			for _, s := range d.partsNotReached(path, r) {
				add(s)
			}
		}
	}
	fallbacks := r.Fallbacks
	for i, j := range journeys {
		declared(j.Path, r.Journeys[i])
		if j.Fallback != nil {
			declared(j.Fallback.Path, fallbacks[0])
			fallbacks = fallbacks[1:]
		}
	}
	switch {
	case problem:
		return DesignProblemsFound
	case unchecked:
		return DesignNotAllChecked
	}
	return DesignAllWork
}

// better is the better answer of a connection and the one known already between the same two components.
func (d designRun) better(c CheckedConnection) CheckedConnection {
	if best, seen := d.between[[2]string{c.From, c.To}]; seen && best.Status.rank() <= c.Status.rank() {
		return best
	}
	return c
}

// countOf counts every connection once. The arrows of a call that is drawn through a private endpoint are one, and none
// when the call is drawn directly as well.
func countOf(connections []CheckedConnection) (n HopCounts) {
	counted := map[[2]string]bool{}
	for _, c := range connections {
		if c.Call == nil {
			n.add(c.Status)
			counted[[2]string{c.From, c.To}] = true
		}
	}
	for _, c := range connections {
		if c.Call == nil {
			continue
		}
		if call := [2]string{c.Call.From, c.Call.To}; !counted[call] {
			n.add(c.Status)
			counted[call] = true
		}
	}
	return n
}

// partsNotReached looks behind a journey that flows. It does as soon as one of several parallel parts gets the traffic,
// and the others were declared too.
func (d designRun) partsNotReached(path []string, r JourneyFlowResult) (out []HopStatus) {
	for i, step := range path {
		for _, part := range splitJourneyHopGroup(step) {
			switch {
			case part == JourneyInternetSentinel:
			case d.copies[part] != 1:
				out = append(out, HopCouldNotCheck)
			case i < len(r.ReachedByGroup) && slices.Contains(r.ReachedByGroup[i], part):
			case slices.ContainsFunc(r.Hops, func(h JourneyHopFlow) bool { return h.GroupIndex == i && h.To == part && h.NotAssessable }):
				out = append(out, HopCouldNotCheck)
			default:
				out = append(out, HopBlocked)
			}
		}
	}
	return out
}

// CallsToServices checks the arrows over which code in the design's own subnets calls a service at an address the provider
// runs, and no others. Each answer is the one CheckDesign gives when no journey states a port. A call that is drawn through
// a private endpoint is there once, with the arrow that leads into it.
func CallsToServices(ir *IR, cat ServiceCatalogue) []CheckedConnection {
	d := newDesignRun(ir, cat.remembering(), Workload{})
	called := func(id string) bool {
		n, _ := findNode(d.ir, id)
		return hopRun{cat: d.cat}.serviceAddress(n) != nil
	}
	var out []CheckedConnection
	for _, e := range d.ir.Edges {
		if !drawnAsTraffic(e) || (!called(e.From) && !called(e.To)) || d.noTraffic(e) != "" {
			continue
		}
		if c := d.connection(e); c.Network.ServiceWay != nil {
			out = append(out, c)
		}
	}
	return out
}

// takesPart reports whether a component can be an end of traffic. Parts of the network and identities are not: the
// routing and permission checks judge them.
func takesPart(n Node) bool { return n.Type != NodeTypeNetworkBoundary && n.Type != NodeTypeIdentity }

// designRun is one test of one design.
type designRun struct {
	ir     *IR
	cat    ServiceCatalogue
	ports  journeyPorts
	copies map[string]int // how many components have each ID
	calls  drawnCalls
	// leads has the pairs, from -> to, with an arrow that only shows where a DNS name leads.
	leads map[[2]string]bool
	// between has the best answer among the arrows from one component to another.
	between map[[2]string]CheckedConnection
}

func newDesignRun(ir *IR, cat ServiceCatalogue, w Workload) designRun {
	calls := callsThroughEndpoints(ir, cat)
	ir = WithDrawnCalls(ir, cat)
	d := designRun{ir: ir, cat: cat, ports: portsOfJourneys(ir, cat, w.Journeys), copies: map[string]int{}, calls: calls, leads: map[[2]string]bool{}, between: map[[2]string]CheckedConnection{}}
	for _, n := range ir.Nodes {
		d.copies[n.ID]++
	}
	return d
}

// trafficArrows are the arrows that are checked as traffic. A call that is drawn through a private endpoint is one of them,
// and the arrows it is drawn with are not.
func (d designRun) trafficArrows() (out []Edge) {
	for _, e := range d.ir.Edges {
		if _, isRoute := e.RawAttributes["destination_cidr"]; !isRoute && e.Type != EdgeTypeContainedIn && len(d.calls.arrows[keyOf(e)].calls) == 0 && d.noTraffic(e) == "" {
			out = append(out, e)
		}
	}
	return out
}

// joinsComponents reports whether both ends of an arrow can be an end of traffic. One the design does not have might be.
func (d designRun) joinsComponents(e Edge) bool {
	part := func(id string) bool {
		n, ok := findNode(d.ir, id)
		return !ok || takesPart(n)
	}
	return part(e.From) && part(e.To)
}

func drawnAsTraffic(e Edge) bool {
	return e.Type == EdgeTypeRoutesTo || e.Type == EdgeTypeReadsWrites || e.Type == EdgeTypeReplicatesTo
}

// noTraffic is why an arrow is not checked as traffic, or "" when it is.
func (d designRun) noTraffic(e Edge) string {
	source, _ := findNode(d.ir, e.From)
	dest, _ := findNode(d.ir, e.To)
	switch e.Type {
	case EdgeTypeRoutesTo, EdgeTypeReadsWrites, EdgeTypeReplicatesTo:
		if isNameResolution(dest) && !d.warned(e, source, dest) {
			return "a name is looked up at " + e.To + ", and no traffic is sent to it"
		}
		if d.copies[e.From] == 1 && d.copies[e.To] == 1 && d.onlyLeads(e, source, dest) {
			d.leads[[2]string{e.From, e.To}] = true
			return nameLeadsTo(dest)
		}
		return ""
	case EdgeTypeDependsOn:
		return dependsOnSaysNothing
	}
	if check := CheckConnection(d.cat, ConnectionQuestionOf(e, source, dest)); check.Verdict == ConnectionNotTraffic {
		return check.Reason
	}
	return ""
}

// onlyLeads reports whether an arrow only shows where a DNS name leads.
func (d designRun) onlyLeads(e Edge, source, dest Node) bool {
	ways, _ := waysToCheck(CheckConnection(d.cat, ConnectionQuestionOf(e, source, dest)).Ways, Hop{Edge: e.Type, Purpose: e.Purpose})
	return onlyALookup(ways)
}

// warned reports whether what is known about the two services already speaks against the arrow. That is an answer for an
// arrow into a name too, and the findings give it.
func (d designRun) warned(e Edge, source, dest Node) bool {
	v := CheckConnection(d.cat, ConnectionQuestionOf(e, source, dest)).Verdict
	return v == ConnectionNoDocumentedPath || v == ConnectionNotSupported
}

func (d designRun) connection(e Edge) CheckedConnection {
	if arrow := d.calls.arrows[keyOf(e)]; len(arrow.calls) > 0 {
		return d.worstOf(e, arrow)
	}
	var c CheckedConnection
	if why := d.unfinished(e); why != "" {
		c = CheckedConnection{From: e.From, To: e.To, Status: HopCouldNotCheck, Reason: stoppedAt(e.To, HopCouldNotCheck, why),
			Network: CheckedNetwork{Answer: NetworkCouldNotCheck, Reason: notCheckedBecause + why}}
	} else {
		c = d.hop(Hop{From: e.From, To: e.To, Edge: e.Type, Purpose: e.Purpose, Through: drawnThrough(e)})
	}
	if arrow := d.calls.arrows[keyOf(e)]; arrow.question != "" {
		c.Gap = &ConnectionGap{Kind: GapDesign, About: []string{arrow.endpoint}, Reason: arrow.question}
	}
	if isDrawnCall(e) {
		c.Call = &DrawnCall{From: e.From, To: e.To, Through: drawnThrough(e)}
	}
	if c.Gap == nil && c.Status.undecided() {
		c.Gap = &ConnectionGap{Kind: GapDesign, About: sortedUnique([]string{e.From, e.To}), Reason: strings.TrimPrefix(c.Network.Reason, notCheckedBecause)}
	}
	c.EdgeID, c.Purpose, c.Provenance = e.ID, e.Purpose, NewProvenance(KindDerived, "core/design_check:"+e.ID)
	return c
}

// worstOf is the answer of an arrow into a private endpoint, or out of one: that of the call it is a part of. With
// several it has to carry them all, so the worst counts.
func (d designRun) worstOf(e Edge, arrow endpointArrow) CheckedConnection {
	var worst CheckedConnection
	for i, call := range arrow.calls {
		if c := d.connection(call); i == 0 || c.Status.rank() > worst.Status.rank() {
			worst = c
		}
	}
	worst.calls = arrow.calls
	worst.EdgeID, worst.From, worst.To, worst.Purpose, worst.Provenance = e.ID, e.From, e.To, e.Purpose, NewProvenance(KindDerived, "core/design_check:"+e.ID)
	return worst
}

// unfinished is why an arrow cannot be put to CheckHop, or "". There an end that is not named, or is called "internet",
// means the internet, and no type means "is there any way at all". An arrow that lacks them says neither.
func (d designRun) unfinished(e Edge) string {
	const internet = "the internet is not a component of a design. Declare a journey that starts or ends there to check the way in or out"
	switch {
	case e.From == "":
		return "the arrow has no start"
	case e.To == "":
		return "the arrow has no end"
	case e.From == JourneyInternetSentinel, e.To == JourneyInternetSentinel:
		return internet
	case e.Type == "":
		source, _ := findNode(d.ir, e.From)
		dest, _ := findNode(d.ir, e.To)
		return strings.TrimSuffix(CheckConnection(d.cat, ConnectionQuestionOf(e, source, dest)).Reason, ".")
	}
	return ""
}

// hop checks one connection. A declared journey over it states its protocol and port; when several do, the worst answer
// counts, because the design has to carry all of them.
func (d designRun) hop(hop Hop) CheckedConnection {
	for _, id := range []string{hop.From, hop.To} {
		if d.copies[id] > 1 {
			reason := "more than one component of the design has the ID " + id + ", so it is not clear which one this is about"
			return CheckedConnection{From: hop.From, To: hop.To, Status: HopCouldNotCheck, Reason: stoppedAt(id, HopCouldNotCheck, reason),
				Network: CheckedNetwork{Answer: NetworkCouldNotCheck, Reason: reason}}
		}
	}
	var worst CheckedConnection
	for _, u := range d.ports.over[[2]string{hop.From, hop.To}] {
		port := u.checked("the journey " + strconv.Quote(u.journey) + " uses it for this connection")
		hop.Permission = u.permission
		c := d.withPort(hop, port)
		if c.Status != HopWorks && d.anotherCarries(hop, port) {
			continue // the journey goes by another arrow, and says nothing about this one
		}
		if worst.Status == "" || c.Status.rank() > worst.Status.rank() {
			worst = c
		}
	}
	if worst.Status == "" {
		hop.Permission = nil
		return d.unstated(hop)
	}
	return worst
}

// anotherCarries reports whether a journey on this port gets through by another arrow between the same two components.
func (d designRun) anotherCarries(hop Hop, port CheckedPort) bool {
	return slices.ContainsFunc(asDrawn(d.ir, nil, hop), func(h Hop) bool {
		return (h.Edge != hop.Edge || h.Purpose != hop.Purpose) && d.withPort(h, port).Status == HopWorks
	})
}

// unstated checks a connection no declared journey takes.
func (d designRun) unstated(hop Hop) CheckedConnection {
	source, _ := findNode(d.ir, hop.From)
	dest, _ := findNode(d.ir, hop.To)
	known := portOfHop(d.ir, d.cat, hop, source, dest)
	if !known.Needed {
		return d.answer(hop, onAnyProtocol(d.ir, d.cat, hop), nil)
	}
	var elsewhere []statedPort // what journeys over other connections say about the end being called
	callee := known.Callee()
	if callee != "" {
		elsewhere = d.ports.into[callee]
	}
	switch {
	case len(elsewhere) == 1:
		return d.withPort(hop, elsewhere[0].checked("the journey "+strconv.Quote(elsewhere[0].journey)+" uses it for "+callee))
	case len(elsewhere) == 0 && len(known.Defaults) == 1:
		p := known.Defaults[0]
		return d.withPort(hop, CheckedPort{Number: p.Number, Protocol: p.Protocol, Source: PortAssumed, Evidence: p.Evidence, Provenance: p.Provenance})
	}
	c := d.answer(hop, onAnyProtocol(d.ir, d.cat, hop), nil)
	if c.Status != HopNetworkNotChecked || c.Network.Step != stepPort {
		if c.Network.Step == stepPort {
			c.Network.Reason = notCheckedBecause + "no port is known. Stating one would not settle whether this works"
		}
		return c
	}
	// The port is all that is missing, so ask for it.
	at := cmp.Or(callee, hop.To)
	why := "No declared journey uses this connection, and no default port is documented for " + at
	var settings []MissingSetting
	switch {
	case len(elsewhere) == 0 && known.DependsOn != "":
		why, settings = known.DependsOn, known.Settings
	case len(elsewhere) > 1:
		why = "The declared journeys use more than one for " + callee + " (" + numbersOf(elsewhere) + "), and none of them takes this connection"
	case len(known.Defaults) > 1:
		var numbers []string
		for _, p := range known.Defaults {
			numbers = append(numbers, fmt.Sprintf("%d over %s", p.Number, strings.ToUpper(p.Protocol)))
		}
		why = "More than one default is documented: " + joinWith(numbers, "and")
	}
	question := "Which port? " + why + "."
	var ways []ConnectionWay
	if c.Check != nil {
		ways = c.Check.Ways
	}
	c.Port = &CheckedPort{Source: PortUnknown, MissingSettings: settings, Suggestions: d.suggestedPorts(hop, at, known.Defaults, elsewhere, ways),
		Provenance: NewProvenance(KindDerived, "core/design_check:port").WithReason(question)}
	c.Network.Reason, c.Reason = question, stoppedAt(at, HopNetworkNotChecked, "no port is known. "+why+".")
	c.Gap = &ConnectionGap{Kind: GapPort, About: []string{at}, Reason: why + "."}
	if len(settings) > 0 {
		c.Gap.Kind = GapSetting
	}
	return c
}

// onAnyProtocol checks a connection whose protocol nobody stated. TCP is tried first. A destination that does not take it
// has refused nothing the design asks for, so UDP is tried then.
func onAnyProtocol(ir *IR, cat ServiceCatalogue, hop Hop) Trace {
	hop.Protocol = "tcp"
	t := CheckHop(ir, cat, hop)
	if s := decidingStep(t.Steps, t.Protocol); s != nil && s.Step == stepProtocol && s.Decision == TraceDeny {
		hop.Protocol = "udp"
		return CheckHop(ir, cat, hop)
	}
	return t
}

func (d designRun) withPort(hop Hop, port CheckedPort) CheckedConnection {
	hop.Protocol, hop.Port = port.Protocol, port.Number
	c := d.answer(hop, CheckHop(d.ir, d.cat, hop), &port)
	if port.Source == PortAssumed && (c.Status == HopWorks || c.Status == HopBlocked) {
		assumed := fmt.Sprintf(". Port %d was not stated. %s", port.Number, port.Provenance.Reason)
		c.Reason = strings.TrimSuffix(c.Reason, ".") + assumed
		c.Network.Reason = strings.TrimSuffix(c.Network.Reason, ".") + assumed
	}
	return c
}

func (d designRun) answer(hop Hop, t Trace, port *CheckedPort) CheckedConnection {
	c := CheckedConnection{From: hop.From, To: hop.To, Status: hopStatus(t), Reason: t.Concise, Check: t.Connection,
		Network: CheckedNetwork{Answer: t.Network, Step: t.NetworkStep, Reason: t.NetworkReason, ServiceWay: t.ServiceWay}, Port: port}
	if c.Network.Answer == NetworkBlocked || c.Network.Answer == NetworkCouldNotCheck {
		if s := decidingStep(t.Steps, t.Protocol); s != nil && d.copies[s.Component] == 1 {
			c.Network.At = s.Component
		}
	}
	c.Gap = d.gap(hop, c)
	return c
}

func hopStatus(t Trace) HopStatus {
	verdict := ConnectionNotAssessable
	if t.Connection != nil {
		verdict = t.Connection.Verdict
	}
	switch {
	case t.Allowed:
		return HopWorks
	case verdict == ConnectionNotSupported:
		return HopNotSupported
	case verdict == ConnectionNoDocumentedPath:
		return HopNoDocumentedWay
	case !traceUndecidable(t):
		return HopBlocked
	case verdict == ConnectionPossible && t.Network == NetworkCouldNotCheck:
		return HopNetworkNotChecked
	}
	return HopCouldNotCheck
}

// statedPort is a port and protocol a declared journey uses, and the permission it states for the call.
type statedPort struct {
	protocol   string
	number     int
	permission *JourneyIAMCheck
	journey    string // the name of the first journey that uses it
}

func (p statedPort) same(q statedPort) bool {
	return p.protocol == q.protocol && p.number == q.number &&
		(p.permission == q.permission || (p.permission != nil && q.permission != nil && *p.permission == *q.permission))
}

func (p statedPort) checked(reason string) CheckedPort {
	return CheckedPort{Number: p.number, Protocol: p.protocol, Source: PortStated, Provenance: NewProvenance(KindStated, "workload.journeys").WithReason(reason)}
}

// numbersOf lists the ports, sorted, each once.
func numbersOf(ports []statedPort) string {
	var numbers []int
	for _, p := range ports {
		numbers = append(numbers, p.number)
	}
	sort.Ints(numbers)
	var words []string
	for _, n := range slices.Compact(numbers) {
		words = append(words, strconv.Itoa(n))
	}
	return strings.Join(words, ", ")
}

// journeyPorts is what the declared journeys say about ports: over one connection, and of one component, whoever calls
// it. through is who comes to a component after looking up a name: name, component -> callers.
type journeyPorts struct {
	over    map[[2]string][]statedPort
	into    map[string][]statedPort
	through map[[2]string][]string
}

func portsOfJourneys(ir *IR, cat ServiceCatalogue, journeys []DeclaredJourney) journeyPorts {
	out := journeyPorts{over: map[[2]string][]statedPort{}, into: map[string][]statedPort{}, through: map[[2]string][]string{}}
	add := func(list []statedPort, p statedPort) []statedPort {
		if slices.ContainsFunc(list, p.same) {
			return list
		}
		return append(list, p)
	}
	for _, j := range journeys {
		paths := [][]string{j.Path}
		if j.Fallback != nil {
			paths = append(paths, j.Fallback.Path)
		}
		for _, path := range paths {
			var before, lookups []string // who sends to this step: a name looked up on the way sends nothing
			for i, step := range path {
				members := splitJourneyHopGroup(step)
				if i > 0 && allNameResolution(ir, members, nil) {
					lookups = append(lookups, members...)
					continue
				}
				if i > 0 {
					p := statedPort{protocol: strings.ToLower(strings.TrimSpace(j.Protocol)), number: j.PortForHop(step), journey: j.Name}
					for _, to := range members {
						for _, from := range before {
							pair := [2]string{from, to}
							p.permission = j.permissionFor(ir, path, i-1)
							out.over[pair] = add(out.over[pair], p)
							p.permission = nil // it is about this connection only
							if callee := PortForConnection(ir, cat, from, to, lookups).Callee(); callee != "" {
								out.into[callee] = add(out.into[callee], p)
							}
							for _, name := range lookups {
								out.through[[2]string{name, to}] = append(out.through[[2]string{name, to}], from)
							}
						}
					}
				}
				before, lookups = members, nil
			}
		}
	}
	return out
}
