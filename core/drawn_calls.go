package core

import (
	"cmp"
	"slices"
	"strings"
)

// A call that goes through a private endpoint is usually drawn as two arrows: service -> endpoint -> service. No traffic
// ends at an endpoint, so both arrows are about the call between the two services. When they leave no doubt which call
// that is, each gets the answer of the call, as if it had been drawn directly. This file finds the calls. It decides
// nothing about them, and the design stays as it is drawn.

// drawnThroughAttr is the RawAttributes key of a call read off such arrows: the endpoint it is drawn through.
const drawnThroughAttr = "drawn_through"

// endpointArrow is what one arrow into an endpoint, or out of one, stands for.
type endpointArrow struct {
	endpoint string
	// calls are the calls it is a part of, each an arrow of its own between the two services. Empty when that is not known.
	calls []Edge
	// question says what is missing to know it. Arrows that lack the same thing say it in the same words.
	question string
	// notFor are the services this arrow leads to, or comes from, that the endpoint is not for, and isFor the one it is for.
	notFor []string
	isFor  string
}

// arrowKey tells arrows apart. Two that agree in all of it say the same.
type arrowKey struct {
	id, from, to string
	kind         EdgeType
	purpose      ConnectionPurpose
}

func keyOf(e Edge) arrowKey { return arrowKey{e.ID, e.From, e.To, e.Type, e.Purpose} }

// drawnCalls are the arrows of a design that lead into a private endpoint or out of one.
type drawnCalls struct {
	arrows map[arrowKey]endpointArrow
	// undrawn are the calls among them that no arrow of the design shows directly, each once.
	undrawn []Edge
}

// callsThroughEndpoints reads the arrows to and from every private endpoint of the design.
func callsThroughEndpoints(ir *IR, cat ServiceCatalogue) drawnCalls {
	out := drawnCalls{arrows: map[arrowKey]endpointArrow{}}
	if cat.empty() {
		return out
	}
	for _, n := range ir.Nodes {
		if n.RawAttributes["network_role"] == NetworkRoleServiceEndpoint {
			endpointEnds{ir: ir, cat: cat, id: n.ID, service: endpointOf(ir, n.ID).service}.read(&out)
		}
	}
	return out
}

// WithDrawnCalls is the design with an arrow of its own for each call that is only drawn through a private endpoint. It is
// for the parts of Preflight that follow the arrows from service to service. Nothing of it is stored or shown.
func WithDrawnCalls(ir *IR, cat ServiceCatalogue) *IR {
	if ir == nil || slices.ContainsFunc(ir.Edges, isDrawnCall) {
		return ir
	}
	calls := callsThroughEndpoints(ir, cat)
	if len(calls.undrawn) == 0 {
		return ir
	}
	out := *ir
	out.Edges = slices.Concat(ir.Edges, calls.undrawn)
	return &out
}

// instead is the design with the calls in place of the arrows they are drawn with.
func (d drawnCalls) instead(ir *IR) *IR {
	if len(d.arrows) == 0 {
		return ir
	}
	out := *ir
	out.Edges = slices.DeleteFunc(slices.Concat(ir.Edges, d.undrawn), func(e Edge) bool { return len(d.arrows[keyOf(e)].calls) > 0 })
	return &out
}

// draws reports whether a call between these two is drawn through an endpoint, and not directly.
func (d drawnCalls) draws(from, to string) bool {
	return slices.ContainsFunc(d.undrawn, func(c Edge) bool { return c.From == from && c.To == to })
}

// isDrawnCall reports whether an arrow is one WithDrawnCalls added.
func isDrawnCall(e Edge) bool { return drawnThrough(e) != "" }

func drawnThrough(e Edge) string {
	endpoint, _ := e.RawAttributes[drawnThroughAttr].(string)
	return endpoint
}

// endpointEnds reads the arrows of one endpoint.
type endpointEnds struct {
	ir      *IR
	cat     ServiceCatalogue
	id      string
	service string // the name it states, or "" when it states none that can be read
	owner   *CatalogueService
}

// drawnPair is one way to pair an arrow into the endpoint with one out of it.
type drawnPair struct{ in, out Edge }

func (p drawnPair) ends() [2]string { return [2]string{p.in.From, p.out.To} }

func (e endpointEnds) read(out *drawnCalls) {
	var in, behind []Edge
	for _, a := range e.ir.Edges {
		switch {
		case !arrowCarries(a):
		case a.To == e.id && e.isEnd(a.From):
			in = append(in, a)
		case a.From == e.id && e.isEnd(a.To):
			behind = append(behind, a)
		}
	}
	if len(in)+len(behind) == 0 {
		return
	}
	if e.owner = e.cat.ownerOf(e.service); e.service != "" && e.owner == nil {
		return // an endpoint for something else, such as a service somebody offers: what is behind it is not known
	}

	var pairs []drawnPair // nothing sends to itself, so a service on both sides is no call
	told := map[string]bool{}
	for _, a := range in {
		for _, b := range behind {
			if a.From != b.To {
				pairs = append(pairs, drawnPair{a, b})
				if len(e.direct(a.From, b.To)) > 0 {
					told[a.From], told[b.To] = true, true
				}
			}
		}
	}
	fits := func(p drawnPair) bool { return slices.ContainsFunc(e.called(p.in.From, p.out.To), e.isFor) }
	// A pair that cannot be a call through this endpoint counts only for a service that is in no pair that can: something
	// is drawn to it all the same, and nobody knows from where.
	all := slices.Clone(pairs)
	pairs = slices.DeleteFunc(pairs, func(p drawnPair) bool {
		return !fits(p) && slices.ContainsFunc(all, func(q drawnPair) bool { return fits(q) && q.in.From == p.in.From }) &&
			slices.ContainsFunc(all, func(q drawnPair) bool { return fits(q) && q.out.To == p.out.To })
	})
	// Two ends that both have a call drawn directly as well are spoken for.
	pairs = slices.DeleteFunc(pairs, func(p drawnPair) bool {
		return told[p.in.From] && told[p.out.To] && len(e.direct(p.in.From, p.out.To)) == 0
	})
	alone := func(p drawnPair, shares func(q drawnPair) bool) bool {
		return !slices.ContainsFunc(pairs, func(q drawnPair) bool { return q.ends() != p.ends() && shares(q) })
	}
	sure := func(p drawnPair) bool {
		return len(e.direct(p.in.From, p.out.To)) > 0 ||
			alone(p, func(q drawnPair) bool { return q.in.From == p.in.From }) || alone(p, func(q drawnPair) bool { return q.out.To == p.out.To })
	}
	var from, to []string // the services nobody can pair
	for _, p := range pairs {
		if !sure(p) {
			from, to = append(from, p.in.From), append(to, p.out.To)
		}
	}
	doubt := joinWith(sortedUnique(from), "and") + " go through " + e.id + " to " + joinWith(sortedUnique(to), "and") +
		", and the arrows do not say which sends to which. Draw an arrow straight from each of them to the one it sends to."

	stands := func(a Edge, isPartOf func(drawnPair) bool) {
		var parts []drawnPair
		for _, p := range pairs {
			if isPartOf(p) {
				parts = append(parts, p)
			}
		}
		if len(parts) == 0 {
			out.arrows[keyOf(a)] = e.half(a, len(in) > 0 && len(behind) > 0, out)
			return
		}
		arrow := endpointArrow{endpoint: e.id}
		for _, p := range parts {
			switch {
			case !fits(p):
			case sure(p):
				arrow.calls = append(arrow.calls, e.call(p, out))
			default:
				arrow.question = doubt
			}
		}
		if arrow.question != "" {
			arrow.calls = nil
		} else if len(arrow.calls) == 0 {
			if arrow.notFor = e.wrongEnds(parts); len(arrow.notFor) == 0 {
				return
			}
			arrow.isFor, arrow.question = e.owner.ID, e.isNotFor(arrow.notFor)
		}
		out.arrows[keyOf(a)] = arrow
	}
	for _, a := range in {
		stands(a, func(p drawnPair) bool { return keyOf(p.in) == keyOf(a) })
	}
	for _, b := range behind {
		stands(b, func(p drawnPair) bool { return keyOf(p.out) == keyOf(b) })
	}
}

// half is what an arrow stands for that has nothing on the other side of the endpoint, or only its own end again (twice).
// The call is known when it is drawn directly as well.
func (e endpointEnds) half(a Edge, twice bool, out *drawnCalls) endpointArrow {
	arrow, from := endpointArrow{endpoint: e.id}, map[string]bool{}
	for _, d := range e.ir.Edges {
		if mine := d.From == a.From || d.To == a.To; mine && arrowCarries(d) && !isDrawnCall(d) && e.isEnd(d.From) && e.isEnd(d.To) && slices.ContainsFunc(e.called(d.From, d.To), e.canTake) {
			from[d.From] = true
			arrow.calls = append(arrow.calls, e.call(drawnPair{d, d}, out))
		}
	}
	into, own, other := a.To == e.id, a.To, "another service"
	if into {
		own = a.From
	}
	if twice {
		other = "a service other than " + own
	}
	switch {
	case into && len(from) == 0:
		arrow.question = "No traffic is drawn from " + e.id + " to " + other + ". Draw an arrow from it to the service this traffic goes to."
	case !into && len(from) != 1: // with more of them, nobody says whose call it is
		arrow.calls, arrow.question = nil, "No traffic is drawn from "+other+" to "+e.id+". Draw an arrow to it from the service this traffic comes from."
	}
	return arrow
}

// call is the call of a pair as one arrow. The arrow that draws it directly says what it is, if there is one.
func (e endpointEnds) call(p drawnPair, out *drawnCalls) Edge {
	c := Edge{ID: p.in.ID, Type: p.in.Type, Purpose: cmp.Or(p.in.Purpose, p.out.Purpose), From: p.in.From, To: p.out.To, Resolution: p.in.Resolution,
		Provenance: NewProvenance(KindDerived, "core/drawn_calls:"+e.id), RawAttributes: map[string]any{drawnThroughAttr: e.id}}
	if c.Type == EdgeTypeRoutesTo && p.in.Purpose == "" {
		c.Type = p.out.Type
	}
	if c.Resolution == ResolutionKnown {
		c.Resolution = p.out.Resolution
	}
	if drawn := e.direct(c.From, c.To); len(drawn) > 0 {
		same := drawn[max(slices.IndexFunc(drawn, func(d Edge) bool { return d.Purpose == c.Purpose }), 0)]
		c.ID, c.Type, c.Purpose = same.ID, same.Type, same.Purpose
		return c
	}
	if !slices.ContainsFunc(out.undrawn, func(u Edge) bool {
		return u.From == c.From && u.To == c.To && u.Type == c.Type && u.Purpose == c.Purpose
	}) {
		out.undrawn = append(out.undrawn, c)
	}
	return c
}

// direct are the arrows the design draws for traffic straight from one component to another.
func (e endpointEnds) direct(from, to string) (out []Edge) {
	for _, a := range e.ir.Edges {
		if a.From == from && a.To == to && arrowCarries(a) && !isDrawnCall(a) {
			out = append(out, a)
		}
	}
	return out
}

// isEnd reports whether a component of the design can be an end of traffic.
func (e endpointEnds) isEnd(id string) bool {
	n, ok := findNode(e.ir, id)
	return ok && !e.cat.passesOn(n) && sharedID(e.ir, id) == ""
}

// ownerOf is the service an endpoint of this name is for, or nil when nobody has reviewed one.
func (c ServiceCatalogue) ownerOf(name string) *CatalogueService {
	if name == "" {
		return nil
	}
	var first *CatalogueService // by id, without sorting them all: every endpoint of a design asks
	for id, s := range c.services {
		if (first == nil || id < first.ID) && s.Record != nil && s.Record.Address.takes(name) {
			first = &s
		}
	}
	return first
}

// takes reports whether an endpoint of this name is one for the service, or for a part of it.
func (a *ServiceAddress) takes(name string) bool {
	return a != nil && (a.hasEndpoint(name) || slices.Contains(a.OtherNames, name))
}

// isFor reports whether calls to this component can go through the endpoint. One that does not say what it is for may be
// for anything.
func (e endpointEnds) isFor(id string) bool {
	n, _ := findNode(e.ir, id)
	return e.service == "" || hopRun{cat: e.cat}.serviceAddress(n).takes(e.service)
}

// called are the ends of a connection that may be the one that is called. Arrows show where data flows, so that can be the
// one an arrow starts at. When nobody knows who calls, or the provider delivers it all by itself, it is both.
func (e endpointEnds) called(from, to string) (ends []string) {
	source, _ := findNode(e.ir, from)
	dest, _ := findNode(e.ir, to)
	ways, _ := waysToCheck(CheckConnection(e.cat, Hop{}.question(source, dest)).Ways, Hop{})
	openers := openersOf(ways)
	alone := len(openers) == 0 || slices.Equal(openers, []ConnectionOpener{OpenerServiceSide})
	if alone || slices.Contains(openers, OpenerTarget) {
		ends = append(ends, from)
	}
	if alone || !slices.Equal(openers, []ConnectionOpener{OpenerTarget}) {
		ends = append(ends, to)
	}
	return ends
}

// canTake is isFor for a call that nobody drew through the endpoint: one that does not say what it is for takes only calls
// to an address the provider runs.
func (e endpointEnds) canTake(id string) bool {
	n, _ := findNode(e.ir, id)
	return e.isFor(id) && hopRun{cat: e.cat}.serviceAddress(n) != nil
}

// wrongEnds are the services that are called in these pairs and that the endpoint is not for. It is empty when Preflight
// cannot tell.
func (e endpointEnds) wrongEnds(pairs []drawnPair) (wrong []string) {
	var callers, called []string
	for _, p := range pairs {
		callers, called = append(callers, p.in.From), append(called, p.out.To)
	}
	if slices.Equal(e.called(callers[0], called[0]), callers[:1]) {
		called = callers
	}
	for _, id := range sortedUnique(called) {
		n, _ := findNode(e.ir, id)
		if n.Service == nil {
			return nil
		}
		if s, _ := e.cat.Service(n.Service.ID); s.Record == nil || e.isFor(id) || e.helps(s) {
			return nil
		}
		wrong = append(wrong, id)
	}
	return wrong
}

// helps reports whether calls to a service need an endpoint of this name besides their own.
func (e endpointEnds) helps(s CatalogueService) bool {
	return s.Record.Address != nil && slices.ContainsFunc(s.Record.Address.Names, func(n ServiceAddressName) bool {
		other, ok := e.cat.Service(n.Needs)
		return ok && other.Record != nil && other.Record.Address.takes(e.service)
	})
}

func (e endpointEnds) isNotFor(wrong []string) string {
	says := make([]string, len(wrong))
	for i, id := range wrong {
		n, _ := findNode(e.ir, id)
		s, _ := e.cat.Service(n.Service.ID)
		says[i] = id + " is " + s.Name
	}
	return e.id + " is for " + e.owner.Name + ", and " + joinWith(says, "and") + "."
}

// arrowOf is what the arrow of a hop into an endpoint, or out of one, stands for.
func arrowOf(ir *IR, cat ServiceCatalogue, hop Hop) (endpointArrow, bool) {
	if len(hop.Between) > 0 || (!isServiceEndpoint(ir, hop.From) && !isServiceEndpoint(ir, hop.To)) {
		return endpointArrow{}, false // a journey says by itself whose traffic it is
	}
	arrows := callsThroughEndpoints(ir, cat).arrows
	for _, e := range ir.Edges {
		if a, ok := arrows[keyOf(e)]; ok && e.From == hop.From && e.To == hop.To && e.Type == hop.Edge && e.Purpose == hop.Purpose {
			return a, true
		}
	}
	return endpointArrow{}, false
}

// checkDrawnCall checks a hop to or from a private endpoint as the call the drawn arrow is a part of. An arrow that is a
// part of several has to carry them all, so the worst answer counts.
func checkDrawnCall(ir *IR, cat ServiceCatalogue, hop Hop) (worst Trace, ok bool) {
	arrow, _ := arrowOf(ir, cat, hop)
	for i, c := range arrow.calls {
		h := hop
		h.From, h.To, h.Edge, h.Purpose, h.Through = c.From, c.To, c.Type, c.Purpose, arrow.endpoint
		if t := CheckHop(ir, cat, h); i == 0 || hopStatus(t).rank() > hopStatus(worst).rank() {
			worst = t
		}
	}
	if len(arrow.calls) == 0 {
		return Trace{}, false
	}
	worst.ConnectionFrom, worst.ConnectionTo = worst.Source, worst.Destination
	worst.Source, worst.Destination = hop.From, hop.To
	return worst, true
}

// partOfTheSame adds the arrows that are about the same calls as one of these. A problem that stops a call is about every
// arrow it is drawn with.
func (d drawnCalls) partOfTheSame(ir *IR, arrows []string) []string {
	if len(arrows) == 0 || len(d.arrows) == 0 {
		return arrows
	}
	calls := map[[2]string]bool{}
	add := func(e Edge) { calls[[2]string{e.From, e.To}] = true }
	for _, e := range ir.Edges {
		if slices.Contains(arrows, e.ID) && arrowCarries(e) {
			add(e)
			for _, c := range d.arrows[keyOf(e)].calls {
				add(c)
			}
		}
	}
	out := slices.Clone(arrows)
	for _, e := range ir.Edges {
		if slices.ContainsFunc(d.arrows[keyOf(e)].calls, func(c Edge) bool { return calls[[2]string{c.From, c.To}] }) {
			out = append(out, e.ID)
		}
	}
	return sortedUnique(out)
}

// drawnThrough says what a call that works has to do with the endpoint it is drawn through, unless the answer says it
// already.
func (t Trace) drawnThrough(ir *IR, endpoint string) Trace {
	if endpoint == "" || !t.Allowed {
		return t
	}
	way, says := t.ServiceWay, ". The call does not go through "+endpoint
	switch {
	case way == nil:
	case slices.Contains(way.Through, endpoint):
		if t.opener != OpenerTarget {
			return t
		}
		says = ". The call goes through " + endpoint
	case way.maybe[endpoint] != "":
		says = ". Whether it goes through " + endpoint + " is not known: " + way.maybe[endpoint]
	case inAnotherVPC(ir, endpoint, way.Subnets):
		says += ", which is in another VPC"
	}
	t.Concise, t.NetworkReason = strings.TrimSuffix(t.Concise, ".")+says+".", strings.TrimSuffix(t.NetworkReason, ".")+says
	return t
}

// inAnotherVPC reports whether an endpoint is known to be in another VPC than each of these subnets.
func inAnotherVPC(ir *IR, endpoint string, subnets []string) bool {
	own, known := endpointVPC(ir, endpoint)
	return known && len(subnets) > 0 && !slices.ContainsFunc(subnets, func(s string) bool {
		vpc, known := containingVPC(ir, s)
		return !known || vpc == own
	})
}

// wrongService is the answer about an arrow to a service the endpoint is not for.
func (a endpointArrow) wrongService() ConnectionCheck {
	check := cannotSay(a.question)
	check.Provenance = NewProvenance(KindDerived, "core/drawn_calls:"+a.endpoint)
	return check
}

// EndpointNotFor is a private endpoint that is drawn in front of services it is not for.
type EndpointNotFor struct {
	Endpoint string
	IsFor    string // the ID of the service it is for
	Services []string
	// Shared: a service it is for stands beside them, so it has to stay as it is.
	Shared bool
	// Callers are the services on the other side of it.
	Callers []string
	Arrows  []string
}

// EndpointsNotFor lists them, by endpoint.
func EndpointsNotFor(ir *IR, cat ServiceCatalogue) (out []EndpointNotFor) {
	by := map[string]*EndpointNotFor{}
	for key, a := range callsThroughEndpoints(ir, cat).arrows {
		if len(a.notFor) == 0 {
			continue
		}
		w := by[a.endpoint]
		if w == nil {
			w = &EndpointNotFor{Endpoint: a.endpoint, IsFor: a.isFor}
			by[a.endpoint] = w
		}
		w.Services, w.Arrows = append(w.Services, a.notFor...), append(w.Arrows, key.id)
	}
	for _, w := range by {
		w.Services, w.Arrows = sortedUnique(w.Services), sortedUnique(w.Arrows)
		behind := hasArrow(ir, w.Endpoint, w.Services[0], arrowTypeCarries)
		ends := endpointEnds{ir: ir, cat: cat, service: endpointOf(ir, w.Endpoint).service}
		for _, e := range ir.Edges {
			end := map[string]string{e.From: e.To, e.To: e.From}[w.Endpoint]
			switch {
			case end == "" || !arrowCarries(e):
			case behind == (e.To == w.Endpoint):
				w.Callers = append(w.Callers, end)
			case !slices.Contains(w.Services, end) && ends.isFor(end):
				w.Shared = true
			}
		}
		w.Callers = sortedUnique(w.Callers)
		out = append(out, *w)
	}
	slices.SortFunc(out, func(a, b EndpointNotFor) int { return cmp.Compare(a.Endpoint, b.Endpoint) })
	return out
}
