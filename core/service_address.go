package core

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Some services are called at an address the provider runs, outside every design (ADR-012). The question is then not
// whether the design lets the call in, but whether the caller has a way out to that address:
//
//	the caller runs in the provider's own network -> it has one
//	it runs in a subnet -> a private endpoint for the service, or a default route to a NAT or internet gateway
//
// and whether the network ACLs and security groups let the call leave. The called service has no security group.
// Which services these are, and which private endpoints each has, is provider data.

// ServiceAddress is how the API of a service is reached. It is nil on a record nobody wrote one for.
type ServiceAddress struct {
	// Port is the port of the public address.
	Port  DocumentedPort
	Names []ServiceAddressName
	// OtherNames are names for a part of the service, or for a special address of it, that nobody worked out. An endpoint
	// for one may be the way this design uses.
	OtherNames []string
	Rules      ServiceAddressRules
	Endpoint   ServiceEndpointWords
	// Unconfirmed says why nobody can rely on this at the moment, or "". So do the two below, for one name and one place.
	Unconfirmed string
}

// hasEndpoint reports whether a private endpoint that states this name is one for the service.
func (a ServiceAddress) hasEndpoint(name string) bool {
	return name != "" && slices.ContainsFunc(a.Names, func(n ServiceAddressName) bool { return n.Name == name })
}

// ServiceAddressName is one name the API answers to. A service with several uses each for a part of its calls.
type ServiceAddressName struct {
	Name string // as a private endpoint states it
	// OnlyFor lists the mechanisms whose calls go to this name and no other. Empty means every other call.
	OnlyFor []string
	// RouteEndpoint: there is an endpoint that is a route in a route table. AddressEndpoint: there is one that is an
	// address in a subnet.
	RouteEndpoint, AddressEndpoint bool
	// OwnNameOnly: the endpoint in a subnet never takes calls to the usual name, only calls to its own.
	OwnNameOnly bool
	// NotEnough says what else a call needs besides an endpoint for this name. Needs is the ID of the service it also
	// calls, and NeedsKind the kind of endpoint the provider asks for there; both are empty when nobody worked that out.
	NotEnough        string
	Needs, NeedsKind string
	Evidence         []ConnectionEvidence
	Unconfirmed      string
}

// ServiceEndpointWords is what people read about the private endpoints of a provider. No answer rests on it.
type ServiceEndpointWords struct {
	Called         string // such as "VPC endpoint"; empty reads as "private endpoint"
	Route, Address ServiceEndpointKind
}

// ServiceEndpointKind is one kind of them: what it is and costs, and what it cannot do.
type ServiceEndpointKind struct {
	Called, Says, But string
	Evidence          []ConnectionEvidence
}

func (a ServiceAddress) endpointWord() string { return cmp.Or(a.Endpoint.Called, "private endpoint") }

func (a ServiceAddress) kindCalled(kind string) string {
	words := map[string]string{EndpointKindRoute: a.Endpoint.Route.Called, EndpointKindAddress: a.Endpoint.Address.Called}
	return cmp.Or(words[kind], a.endpointWord())
}

// ServiceWay is how code in the design's own subnets gets to a service that is called at an address the provider runs.
type ServiceWay struct {
	Caller  string `json:"caller"`
	Service string `json:"service"`
	// Subnets are those the call may start in.
	Subnets []string `json:"subnets"`
	// Through are the private endpoints and gateways the call goes through. Empty when it finds no way, or none that is
	// known.
	Through []string `json:"through,omitempty"`
	// Answer and Step say how this call fares by itself, and which check decided it. A connection that can also work in
	// another way has an answer of its own.
	Answer NetworkAnswer `json:"answer" jsonschema:"enum=open,enum=blocked,enum=could_not_check"`
	Step   string        `json:"step,omitempty"`

	// At is the component that check was about. It is for the parts of Preflight that put this into words.
	At string `json:"-"`

	words string // what it goes through, for a sentence
	// maybe are the endpoints it may go through instead, each with what is not known. It gets there either way.
	maybe map[string]string
}

// MayGoThrough reports whether the call may go through this endpoint although Through does not have it.
func (w ServiceWay) MayGoThrough(endpoint string) bool { return w.maybe[endpoint] != "" }

// ServiceAddressRules are the provider's own words for each way to the address.
type ServiceAddressRules struct {
	Public, WayOut, RouteEndpoint, AddressEndpoint, OwnName, NameLookup, Policy []ConnectionEvidence
	// OnePerTable and OnePerZone say how many endpoints for a service, and how many subnets of one, the provider takes.
	OnePerTable, OnePerZone []ConnectionEvidence
}

// CallerPlace says where a service's own code runs, for one combination of its settings.
type CallerPlace struct {
	When SettingMatch
	// OwnSubnets is false when it runs in the provider's network, which has internet access.
	OwnSubnets bool
	// NoPublicAddress: in a subnet it never holds a public address, so an internet gateway does not serve it.
	NoPublicAddress bool
	Evidence        []ConnectionEvidence
	Unconfirmed     string
}

const (
	stepServiceAddress = "provider_api"
	stepEndpoint       = "private_endpoint"
	stepEndpointPolicy = "endpoint_policy"
)

// NetworkRoleServiceEndpoint marks a private endpoint for a service of the provider. What it is for is in
// ServiceEndpointAttr, which ingest writes: {service, kind, usual_name}. kind is "" when it could not be read, and the
// provider's own word when it is none of the two below. A fact ingest could not read is in the unresolved inputs
// (AffectsServiceEndpoint).
const (
	NetworkRoleServiceEndpoint = "service_endpoint"
	ServiceEndpointAttr        = "service_endpoint"

	EndpointKindRoute   = "route"
	EndpointKindAddress = "address"
)

// NameLookupAttr is the RawAttributes key ingest writes on a network (role vpc) where names may not lead to a private
// endpoint: {resolution, hostnames}, each only when it is not on, as one of the values below.
const (
	NameLookupAttr       = "name_lookup"
	NameLookupResolution = "resolution"
	NameLookupHostnames  = "hostnames"

	NameLookupOff          = "off"
	NameLookupOffByDefault = "off_by_default" // the design leaves it out
	NameLookupUnread       = "unread"
	NameLookupNotStated    = "not_stated"
	NameLookupContradicted = "contradicted" // the design states it twice, differently
)

// addressCall is one call to a service's address from code that runs in subnets of the design.
type addressCall struct {
	ir              *IR
	caller          Node
	service         string // its name, for the reasons
	address         ServiceAddress
	noPublicAddress []ConnectionEvidence
	permission      *JourneyIAMCheck
	prov            Provenance
	sg              SGProfile
	cat             ServiceCatalogue
}

// wayOut is one checked way to the address: its steps up to the first that stopped it, and what it goes through.
type wayOut struct {
	steps   []TraceStep
	via     []string
	through []string // the IDs in via
	maybe   map[string]string
}

func (w wayOut) decision() TraceDecision { return w.steps[len(w.steps)-1].Decision }
func (w wayOut) reason() string          { return w.steps[len(w.steps)-1].Reason }

// callsProvider reports whether calls to this service go to an address the provider runs.
func (r hopRun) callsProvider(n Node) bool {
	return r.serviceAddress(n) != nil || r.providerAPI(n)
}

func (r hopRun) serviceAddress(n Node) *ServiceAddress {
	if n.Service == nil {
		return nil
	}
	if s, ok := r.cat.Service(n.Service.ID); ok && s.Record != nil {
		return s.Record.Address
	}
	return nil
}

// callService checks the caller has a way to the callee's address.
func (r hopRun) callService(l *stepList, opener ConnectionOpener, caller, callee Node) {
	const operation = "find how the design reaches this service"
	add := func(decision TraceDecision, reason string, evidence []ConnectionEvidence) {
		l.add(stepServiceAddress, callee.ID, operation, decision, reason, firstURL(evidence))
	}
	// notFollowed is for what Preflight does not know about a service. Nothing in the design would change it.
	notFollowed := func(id, reason string) {
		l.add(stepCapability, id, operation, TraceNotAssessable, reason, "")
	}
	address := r.serviceAddress(callee)
	if address == nil {
		notFollowed(callee.ID, "calls to "+callee.ID+" go to an address the provider runs, not to a place in this design, and Preflight has not reviewed the ways there")
		return
	}
	service, _ := r.cat.Service(callee.Service.ID)
	names := address.namesFor(r.mechanisms(opener))
	unconfirmed := address.Unconfirmed
	for _, n := range names {
		unconfirmed = cmp.Or(unconfirmed, n.Unconfirmed)
	}
	notConfirmed := func() {
		notFollowed(callee.ID, "how calls reach "+callee.ID+" is not known at the moment. "+strings.TrimSuffix(unconfirmed, "."))
	}
	if caller.ID == "" {
		if unconfirmed != "" {
			notConfirmed()
			return
		}
		add(TraceAllow, "the address of "+service.Name+" is public, so the internet can reach it"+r.permissionNote(""), address.Rules.Public)
		readInFull(l, callee)
		return
	}
	place, unknown := r.callerPlace(opener, caller, callee)
	switch {
	case unknown != "" && place.notFollowed:
		notFollowed(caller.ID, unknown)
		return
	case unknown != "":
		add(TraceNotAssessable, unknown, nil)
		return
	case unconfirmed != "" && !place.byProvider: // the provider finds its own services without any of this
		notConfirmed()
		return
	case !place.OwnSubnets:
		who := caller.ID + " runs"
		if place.byProvider {
			who = "the provider makes this call for " + caller.ID
		}
		add(TraceAllow, who+" in the provider's own network, which reaches the public address of "+service.Name+r.permissionNote(caller.ID), place.Evidence)
		readInFull(l, callee)
		return
	}

	call := addressCall{ir: r.ir, caller: caller, service: service.Name, address: *address, permission: r.hop.Permission, prov: l.prov,
		sg: SecurityGroupProfile(r.ir.Nodes, r.ir.Edges, caller.ID), cat: r.cat}
	if place.NoPublicAddress {
		call.noPublicAddress = place.Evidence
	}
	subnets, unknown := trafficSubnets(r.ir, caller.ID)
	if unknown != "" {
		l.add("route_selection", caller.ID, "find the subnets the caller uses", TraceNotAssessable, unknown, "")
		return
	}
	l.way = &ServiceWay{Caller: caller.ID, Service: callee.ID, Subnets: subnets}
	steps, via, through, maybe := call.everyName(subnets, names)
	l.steps = append(l.steps, steps...)
	if l.refused() && r.madeByService(opener) {
		last := &l.steps[len(l.steps)-1]
		last.Decision = TraceNotAssessable
		last.Reason = "code in " + caller.ID + " cannot reach it: " + last.Reason + ". But the provider also makes calls to " + service.Name + " for " + caller.ID + " by itself, and Preflight has no record of where it makes them from"
	}
	if l.stopped() {
		return
	}
	l.way.Through, l.way.words, l.way.maybe = through, joinWith(via, "and"), maybe
	add(TraceAllow, fmt.Sprintf("%s reaches the address of %s through %s, on port %d%s", caller.ID, service.Name, l.way.words, address.Port.Number, r.permissionNote(caller.ID)), address.Rules.Public)
	readInFull(l, callee)
}

func isServiceEndpoint(ir *IR, id string) bool {
	n, _ := findNode(ir, id)
	return n.RawAttributes["network_role"] == NetworkRoleServiceEndpoint
}

// throughEndpoint checks a hop to or from a private endpoint, which a design may draw as a stop on the way to a service.
// The question is still about the call between the two services, and whether it goes that way.
func (r hopRun) throughEndpoint(l *stepList, opener ConnectionOpener, endpoint Node) {
	const operation = "check the call goes through the private endpoint"
	caller, callee := r.pair.from, r.pair.to
	if opener == OpenerTarget {
		caller, callee = callee, caller
	}
	if arrow, _ := arrowOf(r.ir, r.cat, r.hop); arrow.question != "" {
		l.add(stepEndpoint, endpoint.ID, operation, TraceNotAssessable, arrow.question, "")
		return
	}
	if caller.ID == "" || caller.ID == endpoint.ID || callee.ID == endpoint.ID || !r.callsProvider(callee) {
		l.add(stepEndpoint, endpoint.ID, operation, TraceNotAssessable,
			endpoint.ID+" is a way to a service, not a place traffic ends. Check the call from its caller to the service itself: that says whether it goes through "+endpoint.ID, "")
		return
	}
	r.callService(l, opener, caller, callee)
	goesThere := slices.ContainsFunc(l.steps, func(s TraceStep) bool { return s.Step == stepEndpoint && s.Component == endpoint.ID })
	if !l.stopped() && !goesThere {
		l.add(stepEndpoint, endpoint.ID, operation, TraceNotAssessable,
			"the call from "+caller.ID+" to "+callee.ID+" gets through, but not through "+endpoint.ID+": "+l.steps[len(l.steps)-2].Reason, "")
	}
}

// permissionNote says what the network answer leaves out. A call to a provider's service is also decided by permissions.
func (r hopRun) permissionNote(caller string) string {
	if r.hop.Permission != nil {
		return ""
	}
	return ". Whether " + cmp.Or(caller, "a caller") + " may use it is not checked, because no permission is given for this call"
}

// namesFor picks the names the calls of these mechanisms go to.
func (a ServiceAddress) namesFor(mechanisms []string) []ServiceAddressName {
	var special, usual []ServiceAddressName
	for _, n := range a.Names {
		switch {
		case len(n.OnlyFor) == 0:
			usual = append(usual, n)
		case len(mechanisms) > 0 && !slices.ContainsFunc(mechanisms, func(m string) bool { return !slices.Contains(n.OnlyFor, m) }):
			special = append(special, n)
		}
	}
	if len(special) > 0 {
		return special
	}
	return usual
}

// mechanisms are the documented ways in which this side opens the connection.
func (r hopRun) mechanisms(opener ConnectionOpener) []string {
	var out []string
	for _, w := range r.ways {
		if w.Opener == opener {
			out = append(out, w.Mechanism)
		}
	}
	return out
}

// foundPlace is where one call comes from.
type foundPlace struct {
	CallerPlace
	byProvider  bool // the provider makes the call, not code in the component
	notFollowed bool // where it comes from is not known, because Preflight does not know enough about the caller
}

// callerPlace says where the call comes from, or why that is not known. A call the provider makes from its own network
// needs nothing from the design, so it is enough when it is one of the documented ways.
func (r hopRun) callerPlace(opener ConnectionOpener, caller, callee Node) (foundPlace, string) {
	service, custom := false, false
	for _, w := range r.ways {
		if w.Opener != opener {
			continue
		}
		if evidence := r.fromProvider(w, caller, callee); evidence != nil {
			return foundPlace{CallerPlace: CallerPlace{Evidence: evidence}, byProvider: true}, ""
		}
		service, custom = service || w.Sender == SenderService, custom || w.Sender == SenderCustomerCode
	}
	if service && !custom {
		return foundPlace{notFollowed: true}, callFromNowhereKnown(caller.ID) + ", so whether it reaches " + callee.ID + " is not known"
	}
	placed, unknown := placedSubnets(r.ir, caller.ID)
	if caller.Service != nil {
		if s, ok := r.cat.Service(caller.Service.ID); ok && s.Record != nil && len(s.Record.CallsFrom) > 0 {
			return r.statedPlace(caller, s, placed, unknown)
		}
	}
	if !requestSimulationCapable(caller) {
		return foundPlace{notFollowed: true}, trafficNotModelled(caller.ID)
	}
	return foundPlace{CallerPlace: CallerPlace{OwnSubnets: true}}, ""
}

func callFromNowhereKnown(id string) string {
	return "the provider makes this call for " + id + ", and Preflight has no record of where it makes it from"
}

// madeByService reports whether the provider makes one of the documented calls by itself, from a place nobody recorded.
func (r hopRun) madeByService(opener ConnectionOpener) bool {
	return slices.ContainsFunc(r.ways, func(w ConnectionWay) bool { return w.Opener == opener && w.Sender == SenderService })
}

// fromProvider is the provider saying it makes this kind of call from its own network, or nil.
func (r hopRun) fromProvider(w ConnectionWay, ends ...Node) []ConnectionEvidence {
	for _, n := range ends {
		if n.Service == nil {
			continue
		}
		s, ok := r.cat.Service(n.Service.ID)
		if !ok || s.Record == nil {
			continue
		}
		for _, c := range s.Record.Connections {
			if c.Mechanism == w.Mechanism && len(c.FromProvider) > 0 {
				return c.FromProvider
			}
		}
	}
	return nil
}

// statedPlace reads the caller's place from its settings. Being drawn in a subnet says as much as a setting does, and a
// design that says both ways contradicts itself.
func (r hopRun) statedPlace(caller Node, s CatalogueService, placed []string, unread string) (foundPlace, string) {
	e := connectionEvaluation{src: s, choices: settingChoices("source", s, connectionEndOf(caller).Settings)}
	var places []CallerPlace
	for _, w := range e.worlds() {
		for _, p := range s.Record.CallsFrom {
			if p.When.holds(e.settings(w, "source")) {
				places = append(places, p)
			}
		}
	}
	if len(places) > 1 && len(placed) > 0 {
		places = slices.DeleteFunc(places, func(p CallerPlace) bool { return !p.OwnSubnets })
	}
	var labels []string
	for _, c := range e.choices {
		labels = append(labels, "the "+c.setting.Label)
		if why := unreadSetting(caller, c.setting.Key); why != "" {
			return foundPlace{}, "where " + caller.ID + " runs is not known: the " + c.setting.Label + " could not be read: " + why
		}
	}
	switch {
	case unread != "":
		return foundPlace{}, unread
	case len(places) != 1:
		return foundPlace{}, "where " + caller.ID + " runs is not known: the design does not state " + joinWith(labels, "and") + ". Outside a VPC it reaches public addresses; inside one it needs a way out"
	case !places[0].OwnSubnets && len(placed) > 0:
		return foundPlace{}, caller.ID + " is placed in " + joinWith(placed, "and") + ", but " + joinWith(labels, "and") + " says it is not, so where it runs is not known"
	case places[0].Unconfirmed != "":
		return foundPlace{notFollowed: true}, "where " + caller.ID + " runs is not known at the moment. " + strings.TrimSuffix(places[0].Unconfirmed, ".")
	}
	return foundPlace{CallerPlace: places[0]}, ""
}

// everyName checks the way to each name the call may go to, from each subnet it may start in.
func (c addressCall) everyName(subnets []string, names []ServiceAddressName) (steps []TraceStep, via, through []string, maybe map[string]string) {
	maybe = map[string]string{}
	byDecision := map[TraceDecision][]string{}
	stopped := map[TraceDecision][]TraceStep{}
	for _, name := range names {
		var placements []hopPlacement
		for _, s := range subnets {
			w := c.from(s, name)
			via, through = append(via, w.via...), append(through, w.through...)
			maps.Copy(maybe, w.maybe)
			placements = append(placements, hopPlacement{source: s, steps: w.steps})
		}
		merged := agreeOnPlacements(placements, c.caller.ID, "")
		decision := merged[len(merged)-1].Decision
		byDecision[decision] = append(byDecision[decision], name.Name)
		if decision != TraceAllow {
			if stopped[decision] == nil {
				stopped[decision] = merged
			}
			continue
		}
		for _, s := range merged {
			if !slices.Contains(steps, s) {
				steps = append(steps, s)
			}
		}
	}
	via = sortedUnique(via)
	switch {
	case len(byDecision[TraceAllow]) == len(names):
		return steps, via, sortedUnique(through), maybe
	case len(byDecision[TraceDeny]) == len(names):
		return stopped[TraceDeny], nil, nil, nil
	}
	for _, d := range []TraceDecision{TraceNotAssessable, TraceDeny} {
		if bad := stopped[d]; bad != nil {
			if len(names) == 1 || (d == TraceNotAssessable && len(byDecision[d]) == len(names)) {
				return bad, nil, nil, nil
			}
			p := hopPlacement{steps: bad}
			return p.undecided(fmt.Sprintf("%s has several addresses, and which of them this call uses is not stated. For %s: %s", c.service, joinWith(byDecision[d], "and"), p.last().Reason)), nil, nil, nil
		}
	}
	return steps, via, sortedUnique(through), maybe
}

const endpointLost = "it is lost"

// serviceEndpoint is one private endpoint of the design that is for a name, or may be.
type serviceEndpoint struct {
	node Node
	kind string
	// doubt is why the endpoint may not exist, or may not be for this name.
	doubt string
	// unusable is why it takes none of these calls.
	unusable string
	// refused is why the provider does not make it as it is drawn, so that no call can go through it.
	refused         string
	refusedEvidence []ConnectionEvidence
	// lost: a simulated fault took it away.
	lost bool
}

// withEndpointsLost marks the lost private endpoints. Like a lost gateway, one stays where it was in the design.
func withEndpointsLost(nodes []Node, lost map[string]bool) []Node {
	out := slices.Clone(nodes)
	for i, n := range out {
		facts, ok := n.RawAttributes[ServiceEndpointAttr].(map[string]any)
		if !ok || !lost[n.ID] {
			continue
		}
		facts = maps.Clone(facts)
		facts["lost"] = true
		out[i].RawAttributes = maps.Clone(n.RawAttributes)
		out[i].RawAttributes[ServiceEndpointAttr] = facts
	}
	return out
}

// endpointVPC is the VPC a private endpoint is in: the one the design states, or else the one all its subnets are in.
func endpointVPC(ir *IR, id string) (string, bool) {
	if vpc, known := containingVPC(ir, id); known {
		return vpc, true
	}
	subnets, unknown := placedSubnets(ir, id)
	if unknown != "" || len(subnets) == 0 {
		return "", false
	}
	vpc, known := containingVPC(ir, subnets[0])
	return vpc, known && !slices.ContainsFunc(subnets, func(s string) bool { own, _ := containingVPC(ir, s); return own != vpc })
}

// endpoints lists the private endpoints that may take a call from subnetID to name, those in a subnet first: a name
// that leads to an address in the VPC is never sent to a gateway.
func (c addressCall) endpoints(subnetID, tableID string, name ServiceAddressName) []serviceEndpoint {
	vpc, vpcKnown := containingVPC(c.ir, subnetID)
	names := c.names(subnetID)
	var out []serviceEndpoint
	for _, n := range c.ir.Nodes {
		if n.RawAttributes["network_role"] != NetworkRoleServiceEndpoint {
			continue
		}
		facts, _ := n.RawAttributes[ServiceEndpointAttr].(map[string]any)
		service, _ := facts["service"].(string)
		kind, _ := facts["kind"].(string)
		if kind != "" && kind != EndpointKindRoute && kind != EndpointKindAddress {
			continue // for something else than a service's address
		}
		unread := UnresolvedInputs(n, AffectsServiceEndpoint)
		ep := serviceEndpoint{node: n, kind: kind}
		doubts := slices.Clone(unread)

		// Is it where this call would find it?
		switch kind {
		case EndpointKindRoute:
			inTable := slices.ContainsFunc(c.ir.Edges, func(e Edge) bool {
				return e.Type == EdgeTypeDependsOn && e.From == n.ID && e.To == tableID && e.Resolution == ResolutionKnown
			})
			if !inTable && len(unread) == 0 {
				continue
			}
			if own, known := endpointVPC(c.ir, n.ID); known && vpcKnown && own != vpc && len(unread) == 0 {
				ep.refused = "it is in another VPC than the route table " + tableID + ". Put it in " + vpc
				ep.refusedEvidence = c.address.Rules.RouteEndpoint
			}
		default:
			own, known := endpointVPC(c.ir, n.ID)
			switch {
			case known && vpcKnown && own != vpc:
				continue
			case !known || !vpcKnown:
				doubts = append(doubts, "whether it is in the VPC of "+subnetID+" is not known")
			}
			if twice := subnetsInOneZone(c.ir, n.ID); twice != nil && kind == EndpointKindAddress {
				ep.refused = twice[0] + " and " + twice[1] + " are both in " + zoneOf(c.ir, twice[0]) + ", and it can have only one subnet in each zone. Take one of them off"
				ep.refusedEvidence = c.address.Rules.OnePerZone
			}
		}

		// Is it for this service, and does it take calls to the usual name?
		offered := kind == "" || (kind == EndpointKindRoute && name.RouteEndpoint) || (kind == EndpointKindAddress && name.AddressEndpoint)
		switch {
		case slices.Contains(c.address.OtherNames, service):
			ep.unusable = n.ID + " is a " + c.address.endpointWord() + " for another address of " + c.service + " (" + service + "), and whether this call uses that one is not known"
		case service != "" && service != name.Name:
			continue
		case service == "" && len(unread) == 0:
			doubts = append(doubts, "it does not say which service it is for")
		case !offered:
			ep.unusable = n.ID + " is a " + c.address.endpointWord() + " of a kind that " + c.service + " does not offer, as far as Preflight knows"
		case kind == EndpointKindAddress && (name.OwnNameOnly || (facts["usual_name"] != "yes" && len(unread) == 0)):
			ep.unusable = n.ID + " is a " + c.address.endpointWord() + " for " + c.service + ". Calls to the usual name of the service do not go to it, only calls to the endpoint's own name"
		}
		if trouble := cmp.Or(names.trouble, names.unstated); trouble != "" && ep.unusable == "" { // AWS asks for both settings with either kind
			doubts = append(doubts, "calls go to it only with DNS hostnames and DNS resolution on in the VPC, and "+trouble)
		}
		if ep.lost, _ = facts["lost"].(bool); ep.lost {
			doubts = append(doubts, endpointLost)
		}
		if declaredInCopies(c.ir, n.ID) {
			doubts = append(doubts, "it is declared with count or for_each, so whether the design creates it is not known")
		}
		ep.doubt = strings.Join(doubts, "; ")
		out = append(out, ep)
	}
	slices.SortStableFunc(out, func(a, b serviceEndpoint) int {
		return cmp.Or(cmp.Compare(boolInt(a.kind == EndpointKindRoute), boolInt(b.kind == EndpointKindRoute)), cmp.Compare(boolInt(a.doubt == ""), boolInt(b.doubt == "")), cmp.Compare(a.node.ID, b.node.ID))
	})
	return c.onlyOneCanBeThere(out)
}

// onlyOneCanBeThere puts a doubt on all but the last of the endpoints that take the same calls. The provider makes the
// first one it is asked for and refuses the others, and a design does not say which is first: so the call gets through
// only if it does so with each of them. A route table takes one per service (OnePerTable), and one VPC has each usual
// name once: "creating a second interface VPC endpoint for the same service with PrivateDNS turned on causes the
// conflicting DNS domain error" (repost.aws/knowledge-center/vpc-interface-endpoint-domain-conflict, fetched 2026-12-26).
func (c addressCall) onlyOneCanBeThere(endpoints []serviceEndpoint) []serviceEndpoint {
	last := map[string]string{} // by kind
	for i := len(endpoints) - 1; i >= 0; i-- {
		ep := &endpoints[i]
		if ep.unusable != "" || ep.refused != "" || ep.kind == "" {
			continue
		}
		if other := last[ep.kind]; other != "" && ep.doubt == "" {
			ep.doubt = other + " takes the same calls, and only one of them can be there"
		}
		last[ep.kind] = cmp.Or(last[ep.kind], ep.node.ID)
	}
	return endpoints
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// from checks the way out of one subnet for calls to one name.
func (c addressCall) from(subnetID string, name ServiceAddressName) wayOut {
	tableID, unknown := subnetRouteTable(c.ir, subnetID)
	all := c.endpoints(subnetID, tableID, name)
	usable := slices.DeleteFunc(slices.Clone(all), func(e serviceEndpoint) bool { return e.unusable != "" || e.refused != "" })
	if unknown != "" && !slices.ContainsFunc(usable, func(e serviceEndpoint) bool { return e.kind == EndpointKindAddress && e.doubt == "" }) {
		return c.stop("route_selection", subnetID, TraceNotAssessable, unknown, nil)
	}
	w := c.first(usable, subnetID, tableID, name, func() wayOut { return c.byDefaultRoute(subnetID, tableID, name, all) })
	if names := c.names(subnetID); names.none != "" && w.decision() == TraceAllow {
		return c.stop(stepServiceAddress, names.vpc, TraceNotAssessable, names.none+", so "+c.caller.ID+" finds the address of "+c.service+" only with a DNS server of its own, which the design does not show", c.address.Rules.NameLookup)
	}
	return w
}

// vpcNames is what a VPC's own settings do to names: trouble keeps them from leading to a private endpoint, none from
// leading anywhere. unstated names the settings the design says nothing about.
type vpcNames struct{ vpc, trouble, none, unstated string }

func (c addressCall) names(subnetID string) vpcNames {
	vpc, known := containingVPC(c.ir, subnetID)
	out := namesIn(c.ir, vpc, known)
	if !known {
		out.unstated = "which VPC " + subnetID + " is in is not known"
	}
	return out
}

func namesIn(ir *IR, vpc string, known bool) vpcNames {
	out := vpcNames{vpc: vpc}
	var unstated []string
	n, _ := findNode(ir, vpc)
	facts, _ := n.RawAttributes[NameLookupAttr].(map[string]any)
	for _, f := range []struct{ key, words, are string }{{NameLookupHostnames, "DNS hostnames", " are"}, {NameLookupResolution, "DNS resolution", " is"}} {
		says := ""
		switch facts[f.key] {
		case NameLookupOff:
			says = f.words + f.are + " off in " + vpc
		case NameLookupOffByDefault:
			says = vpc + " does not turn " + f.words + " on, which" + f.are + " off by default"
		case NameLookupUnread:
			says = "whether " + f.words + f.are + " on in " + vpc + " could not be read"
		case NameLookupContradicted:
			says = "the design gives two different answers to whether " + f.words + f.are + " on in " + vpc
		case NameLookupNotStated:
			unstated = append(unstated, f.words)
		}
		if says != "" {
			out.trouble = says
			if f.key == NameLookupResolution {
				out.none = says
			}
		}
	}
	switch {
	case !known:
	case len(unstated) == 1 && unstated[0] == "DNS resolution":
		out.unstated = "the design does not say whether DNS resolution is on in " + vpc
	case len(unstated) > 0:
		out.unstated = "the design does not say whether " + joinWith(unstated, "and") + " are on in " + vpc
	}
	return out
}

// first follows the order in which a call takes the ways it has. An endpoint that may not be there leaves the answer
// open unless it makes no difference.
func (c addressCall) first(endpoints []serviceEndpoint, subnetID, tableID string, name ServiceAddressName, otherwise func() wayOut) wayOut {
	if len(endpoints) == 0 {
		return otherwise()
	}
	ep := endpoints[0]
	with := c.through(ep, subnetID, tableID, name)
	if ep.doubt == "" {
		return with
	}
	without := c.first(endpoints[1:], subnetID, tableID, name, otherwise)
	if with.decision() == without.decision() {
		if ep.lost || with.decision() == TraceDeny { // what is wrong with the endpoint says more than that nothing else is there
			return with
		}
		if with.decision() == TraceAllow {
			maybe := map[string]string{ep.node.ID: ep.doubt}
			maps.Copy(maybe, without.maybe)
			without.maybe = maybe
		}
		return without
	}
	says := map[TraceDecision]string{TraceAllow: "the call gets through", TraceDeny: "it does not"}
	if ep.doubt == endpointLost {
		return c.stop(stepEndpoint, ep.node.ID, TraceNotAssessable, "calls to "+c.service+" go to the "+c.endpoint(ep.node.ID)+", and it is lost. Whether they then go another way is not known", nil)
	}
	reason := ep.node.ID + " may take the calls to " + c.service + ", but " + ep.doubt
	if a, b := says[with.decision()], says[without.decision()]; a != "" && b != "" {
		reason += ". With it " + a + ", and without it " + b
	}
	return c.stop(stepEndpoint, ep.node.ID, TraceNotAssessable, reason, nil)
}

// endpoint names one private endpoint in a sentence, after "the".
func (c addressCall) endpoint(id string) string {
	return c.address.endpointWord() + " (" + id + ")"
}

func (c addressCall) stop(step, component string, decision TraceDecision, reason string, evidence []ConnectionEvidence) wayOut {
	l := stepList{prov: c.prov}
	l.add(step, component, "find a way from the caller's subnet to the service's address", decision, reason, firstURL(evidence))
	return wayOut{steps: l.steps}
}

// through checks the way through one private endpoint.
func (c addressCall) through(ep serviceEndpoint, subnetID, tableID string, name ServiceAddressName) wayOut {
	l := stepList{prov: c.prov}
	const operation = "find a way from the caller's subnet to the service's address"
	id := ep.node.ID
	if ep.lost {
		return c.stop(stepEndpoint, id, TraceDeny, id+" is lost, and "+subnetID+" has no other way to "+c.service, nil)
	}
	switch ep.kind {
	case EndpointKindRoute:
		l.add(stepEndpoint, id, operation, TraceAllow, tableID+", the route table of "+subnetID+", sends calls to "+c.service+" to the "+c.endpoint(id), firstURL(c.address.Rules.RouteEndpoint))
		leaveSubnet(&l, c.ir, c.caller.ID, subnetID, c.sg, "tcp", c.address.Port.Number)
	case EndpointKindAddress:
		l.add(stepEndpoint, id, operation, TraceAllow, "in the VPC of "+subnetID+", calls to "+c.service+" go to the "+c.endpoint(id), firstURL(c.address.Rules.AddressEndpoint))
		subnets, unknown := trafficSubnets(c.ir, id)
		if unknown != "" {
			l.add("route_selection", id, "find the subnets the endpoint uses", TraceNotAssessable, unknown, "")
			break
		}
		h := newHopCheck(c.ir, c.caller.ID, id, "", "tcp", c.address.Port.Number, c.prov)
		var placements []hopPlacement
		for _, s := range subnets {
			placements = append(placements, hopPlacement{source: subnetID, dest: s, steps: h.steps(subnetID, s)})
		}
		l.steps = append(l.steps, agreeOnPlacements(placements, c.caller.ID, id)...)
	default:
		return c.stop(stepEndpoint, id, TraceNotAssessable, id+" may take the calls to "+c.service+", but "+cmp.Or(ep.doubt, "what kind of endpoint it is, is not known"), nil)
	}
	if !l.stopped() {
		c.endpointPolicy(&l, ep.node)
	}
	w := wayOut{via: []string{"the " + c.endpoint(id)}, through: []string{id}}
	if !l.stopped() && name.NotEnough != "" {
		rest, there, why := c.rest(subnetID, name)
		if !there {
			l.add(stepEndpoint, id, operation, TraceNotAssessable, id+" is not enough by itself: "+name.NotEnough+why, firstURL(name.Evidence))
		} else {
			l.steps = append(l.steps, rest.steps...)
			w.via, w.through = append(w.via, rest.via...), append(w.through, rest.through...)
		}
	}
	w.steps = l.steps
	return w
}

// rest checks the way to the service a call to this name also needs. there is false when it finds none, and why goes on
// from what NotEnough says when more is known than that.
func (c addressCall) rest(subnetID string, name ServiceAddressName) (w wayOut, there bool, why string) {
	s, ok := c.cat.Service(name.Needs)
	if !ok || s.Record == nil || s.Record.Address == nil || s.Record.Address.Unconfirmed != "" {
		return w, false, ""
	}
	// The permission of this call says nothing about the other service.
	c.service, c.address, c.permission = s.Name, *s.Record.Address, nil
	for _, n := range c.address.namesFor(nil) {
		if n.Unconfirmed != "" || n.NotEnough != "" {
			return w, false, ""
		}
		way := c.from(subnetID, n)
		if way.decision() != TraceAllow {
			return w, false, ": " + way.reason()
		}
		for _, id := range way.through {
			ep, _ := findNode(c.ir, id)
			if facts, ok := ep.RawAttributes[ServiceEndpointAttr].(map[string]any); ok && facts["kind"] != name.NeedsKind {
				return w, false, ": the provider asks for a " + c.address.kindCalled(name.NeedsKind) + " for " + c.service + ", and the calls go through the " + c.endpoint(id) + ", which is another kind"
			}
		}
		w.steps, w.via, w.through = append(w.steps, way.steps...), append(w.via, way.via...), append(w.through, way.through...)
	}
	return w, true, ""
}

// endpointPolicy checks what an endpoint's own policy lets through. An endpoint without one lets everything through.
func (c addressCall) endpointPolicy(l *stepList, endpoint Node) {
	const operation = "check the policy of the private endpoint"
	cite := firstURL(c.address.Rules.Policy)
	if unread := UnresolvedInputs(endpoint, AffectsResourcePolicy); len(unread) > 0 {
		l.add(stepEndpointPolicy, endpoint.ID, operation, TraceNotAssessable, "the policy of "+endpoint.ID+" could not be read: "+strings.Join(unread, "; "), cite)
		return
	}
	policy := endpoint.IAMResourcePolicy
	if policy == nil {
		return // full access, the provider's default
	}
	if PolicyLetsEverythingThrough(*policy) {
		l.add(stepEndpointPolicy, endpoint.ID, operation, TraceAllow, "the policy of "+endpoint.ID+" lets everything through", cite)
		return
	}
	if PolicyLetsNothingThrough(*policy) {
		l.add(stepEndpointPolicy, endpoint.ID, operation, TraceDeny, "the policy of "+endpoint.ID+" lets nothing through", cite)
		return
	}
	if c.permission == nil {
		l.add(stepEndpointPolicy, endpoint.ID, operation, TraceNotAssessable,
			endpoint.ID+" has a policy that limits what may go through it, and no permission is given for this call to check it against", cite)
		return
	}
	result := EvaluateEndpointPolicy(*policy, *c.permission, c.prov)
	decision := map[IAMDecision]TraceDecision{IAMDecisionAllow: TraceAllow, IAMDecisionDeny: TraceDeny}[result.Decision]
	l.add(stepEndpointPolicy, endpoint.ID, operation, cmp.Or(decision, TraceNotAssessable), "the policy of "+endpoint.ID+", for "+c.permission.Action+": "+joinReasoning(result.Reasoning), cite)
}

// byDefaultRoute checks the way over the subnet's default route: a NAT gateway, or an internet gateway.
func (c addressCall) byDefaultRoute(subnetID, tableID string, name ServiceAddressName, endpoints []serviceEndpoint) wayOut {
	what := "the address of " + c.service
	whole, part := publicRoutes(c.ir, tableID)
	if _, unmodelled := defaultRoute(c.ir, tableID); whole == nil && unmodelled != nil {
		return c.stop("route_selection", subnetID, TraceNotAssessable, unmodelled.mayCover(tableID, what), nil)
	}

	var w wayOut
	why := "" // the refusal without its advice
	switch {
	case whole == nil || whole.gone:
		why = tableID + ", the route table of " + subnetID + ", has no route to the internet"
		if whole != nil {
			why = "the internet route in " + tableID + " points at " + whole.target + ", which no longer exists"
		}
		w = c.stop("route_selection", subnetID, TraceDeny, why+", and the design has no "+c.address.endpointWord()+" for "+c.service+" there. Calls to it go to a public address, so add a route to a NAT gateway or a "+c.address.endpointWord(), c.address.Rules.WayOut)
	case whole.kind == "internet_gateway" && c.noPublicAddress != nil:
		why = tableID + " leads to " + whole.target + ", but " + c.caller.ID + " never gets a public address, which an internet gateway needs"
		w = c.stop("public_address", c.caller.ID, TraceDeny, why+". Send it to a NAT gateway instead, or add a "+c.address.endpointWord()+" for "+c.service, c.noPublicAddress)
	default:
		w = wayOut{steps: outboundSteps(c.ir, c.caller.ID, subnetID, c.sg, "tcp", c.address.Port.Number, c.prov), via: []string{whole.target}, through: []string{whole.target}}
		if whole.kind == "nat_gateway" {
			w.via = []string{"NAT gateway " + whole.target}
			subnets, _ := placedSubnets(c.ir, whole.target) // outboundSteps has read them
			for _, s := range subnets {
				if table, unknown := subnetRouteTable(c.ir, s); part == nil && unknown == "" {
					tableID = table
					_, part = publicRoutes(c.ir, table)
				}
			}
		}
		why = w.reason()
	}

	// Another route may take the service's address: it does not matter when the call cannot leave the subnet at all.
	last := w.steps[len(w.steps)-1]
	noRoute := last.Decision == TraceDeny && (last.Step == "route_selection" || last.Step == "public_address")
	switch {
	case part != nil && (last.Decision == TraceAllow || (noRoute && !part.gone)):
		return c.stop("route_selection", subnetID, TraceNotAssessable, part.covers(tableID, what), nil)
	case last.Decision != TraceDeny:
		return w
	}
	// It is a refusal only when nothing the design leaves open could still be a way.
	open, evidence := "", []ConnectionEvidence(nil)
	if i := slices.IndexFunc(endpoints, func(e serviceEndpoint) bool { return e.unusable != "" && e.refused == "" }); i >= 0 {
		open, evidence = endpoints[i].unusable, c.address.Rules.OwnName
	} else if noRoute {
		open = c.unseenWay(subnetID, tableID, name)
	}
	if open == "" {
		if i := slices.IndexFunc(endpoints, func(e serviceEndpoint) bool { return e.refused != "" }); i >= 0 && noRoute {
			last.Reason, last.RuleCited = why+", and the provider does not make the "+c.endpoint(endpoints[i].node.ID)+" as it is drawn: "+endpoints[i].refused, firstURL(endpoints[i].refusedEvidence)
			w.steps = append(slices.Clone(w.steps[:len(w.steps)-1]), last)
		}
		return w
	}
	last.Decision, last.Reason, last.RuleCited = TraceNotAssessable, why+". But "+open, firstURL(evidence)
	return wayOut{steps: append(slices.Clone(w.steps[:len(w.steps)-1]), last)}
}

// unseenWay says how a call could leave a subnet although the design shows no way out of it, or "". A private endpoint
// may also be shared from another network: "Centralized access to VPC private endpoints" (docs.aws.amazon.com/
// whitepapers/latest/building-scalable-secure-multi-vpc-network-infrastructure/centralized-access-to-vpc-private-endpoints.html).
func (c addressCall) unseenWay(subnetID, tableID string, name ServiceAddressName) string {
	vpc, known := containingVPC(c.ir, subnetID)
	if !known {
		return "which VPC " + subnetID + " is in is not known, so it may have a " + c.address.endpointWord() + " for " + c.service + " that the design does not show"
	}
	if module := unreadModuleIn(c.ir, vpc); module != "" {
		return module + " is given " + vpc + " and may add a " + c.address.endpointWord() + " for " + c.service + ", and what it contains is not read"
	}
	if name.AddressEndpoint {
		for _, r := range tableRoutes(c.ir, tableID) {
			if r.private() && r.kind != "internet_gateway" && !r.gone {
				return tableID + " has a route to " + kindWords(r.kind) + ", and the network behind it may have a " + c.address.endpointWord() + " for " + c.service
			}
		}
	}
	return unfollowedRoutes(c.ir, tableID, "the call")
}

// unreadModuleIn names something the VPC was handed to that ingest does not read, or "".
func unreadModuleIn(ir *IR, vpcID string) string {
	n, _ := findNode(ir, vpcID)
	for _, l := range rawRuleMaps(n.RawAttributes[UnmodelledLinksAttr]) {
		if name, _ := l["resource"].(string); l["module"] == true {
			return name
		}
	}
	return ""
}
