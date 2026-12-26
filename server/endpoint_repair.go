// What is wrong with a private endpoint that is drawn, in words for its card, and the parts of a plan that put it right.
// core.TroubleOfEndpoint finds what the provider refuses; the checked calls say the rest.
package server

import (
	"slices"
	"strconv"
	"strings"

	"preflight/core"
	"preflight/providers"
)

// The two buttons: something is missing, or something is there that has to change.
const (
	fixFill  = "Fill in the rest"
	fixRight = "Put it right"
)

// endpointFacts is what the words about one endpoint are made of.
type endpointFacts struct {
	node    core.Node
	ir      *core.IR
	cat     core.ServiceCatalogue
	address *core.ServiceAddress // of the service it is for, or nil when Preflight knows none of this name
	calls   []core.CheckedConnection
	names   map[string]string
}

// sayState finds the first thing that is wrong with an endpoint, or says who uses it.
func (e *DrawnEndpoint) sayState(f endpointFacts) {
	unfinished := func(says string) {
		e.Unfinished, e.Says = true, says
		if e.Service != "" {
			e.Fix = fixFill
		}
	}
	label := func(id string) string { return inWords(namesOf(f.names, []string{id})) }
	trouble := core.TroubleOfEndpoint(f.ir, e.NodeID)
	switch {
	case e.Name == "":
		unfinished("Choose which service it is for.")
	case e.Kind == "":
		unfinished("Choose which kind of endpoint it is.")
	case f.address != nil && !f.offered(e.Name, e.Kind):
		unfinished("There is no endpoint of this kind for this service. Choose the other kind.")
	case e.Kind == core.EndpointKindRoute && len(f.leads(core.EdgeTypeDependsOn, e.NodeID, "route_table")) == 0:
		unfinished("It is in no route table yet, so no call goes to it.")
	case e.Kind == core.EndpointKindAddress && len(f.leads(core.EdgeTypeContainedIn, e.NodeID, "subnet")) == 0:
		unfinished("It is in no subnet yet, so it has no address.")
	case trouble.Kind == core.TroubleOtherNetwork:
		e.Refused, e.Fix, e.Says = true, fixRight, f.provider()+" refuses it: the route table "+label(trouble.Of[0])+" is in another VPC."
	case trouble.Kind == core.TroubleOneZone:
		e.Refused, e.Fix, e.Says = true, fixRight, f.provider()+" refuses it: "+inWords(namesOf(f.names, trouble.Of))+" are in one zone, and it can have only one subnet in each."
	case trouble.Kind == core.TroubleSameCalls:
		e.Refused, e.Says = true, label(trouble.Of[0])+" takes the same calls, and "+f.provider()+" allows only one of them. Delete one."
	case trouble.Kind == core.TroubleNothing:
		e.Says = "Its policy lets nothing through."
	case len(e.UsedBy) == 1:
		e.Says = label(e.UsedBy[0]) + " uses it."
	case len(e.UsedBy) > 1:
		e.Says = inWords(namesOf(f.names, e.UsedBy)) + " use it."
	case trouble.Kind == core.TroubleNames:
		e.Fix, e.Says = fixRight, label(trouble.Of[0])+" does not have the DNS settings on that calls need to find it."
	default:
		e.sayWhyUnused(f, unfinished)
	}
}

// sayWhyUnused is for an endpoint with nothing wrong in itself that no call gets through.
func (e *DrawnEndpoint) sayWhyUnused(f endpointFacts, unfinished func(string)) {
	facts, _ := f.node.RawAttributes[core.ServiceEndpointAttr].(map[string]any)
	if e.Service != "" && e.Kind == core.EndpointKindAddress && facts["usual_name"] != "yes" {
		s, _ := f.cat.Service(e.Service)
		if e.Says = "Private DNS is off, so calls to the usual name of " + providers.ShortName(s.Name) + " do not go to it."; f.name(e.Name).OwnNameOnly {
			e.Says = ownNameOnly(s)
		} else if slices.ContainsFunc(f.calls, func(c core.CheckedConnection) bool { return goesPast(c, e.NodeID) || findsNoWay(c, e.NodeID) }) {
			e.Fix = fixRight // somebody drew a call through it, so it is meant to take calls to that name
		}
		return
	}
	e.Says = "No call in this design goes through it yet."
	called := false
	var shut, far, others, subnets []string // callers its rules or its place keep out, and the subnets of the last ones
	for _, c := range f.calls {
		way := c.Network.ServiceWay
		target, _ := irNode(f.ir, way.Service)
		if s, _ := addressOf(f.cat, target.Service.ID); s.ID != e.Service {
			continue
		}
		called = true
		own, home := f.leads(core.EdgeTypeDependsOn, e.NodeID, "route_table"), f.networkOf(e.NodeID)
		for _, s := range way.Subnets {
			switch {
			case home != "" && f.networkOf(s) != "" && f.networkOf(s) != home:
				far = append(far, way.Caller)
			case e.Kind == core.EndpointKindRoute && !slices.ContainsFunc(f.leads(core.EdgeTypeDependsOn, s, "route_table"), func(t string) bool { return slices.Contains(own, t) }):
				others, subnets = append(others, way.Caller), append(subnets, s)
			}
		}
		switch {
		case way.At == e.NodeID && way.Step == "sg_dest_ingress" && way.Answer == core.NetworkCouldNotCheck:
			unfinished("It has no security group yet, so what it lets in is not known.")
			return
		case way.At == e.NodeID && way.Step == "sg_dest_ingress" && !slices.Contains(shut, way.Caller):
			shut = append(shut, way.Caller)
		case way.Step == "private_endpoint" && way.Answer == core.NetworkCouldNotCheck && f.name(e.Name).NotEnough != "" && f.isFor(way.At, e.Service):
			unfinished("It is not enough by itself: " + f.name(e.Name).NotEnough + ".")
			return
		}
	}
	if !called && e.Service != "" {
		e.Says = "Nothing uses it yet. " + f.whatToDraw(e.Service)
		return
	}
	s, _ := f.cat.Service(e.Service)
	calls := func(who []string) string {
		slices.Sort(who)
		who = slices.Compact(who)
		return inWords(namesOf(f.names, who)) + map[bool]string{true: " calls ", false: " call "}[len(who) == 1] + providers.ShortName(s.Name)
	}
	switch {
	case len(shut) > 0:
		e.Fix, e.Says = fixRight, "Its security group does not let "+inWords(namesOf(f.names, shut))+" in on port "+strconv.Itoa(f.address.Port.Number)+"."
	case len(others) > 0:
		slices.Sort(subnets)
		subnets = slices.Compact(subnets)
		e.Fix, e.Says = fixRight, "It is not in "+plural("the route table", len(subnets))+" of "+inWords(namesOf(f.names, subnets))+", where "+calls(others)+" from."
	case len(far) > 0:
		e.Says = calls(far) + " from another VPC, and calls from there do not go through it."
	}
}

// whatToDraw is what gives an endpoint something to do: an arrow to its service, which may not be on the drawing yet.
func (f endpointFacts) whatToDraw(service string) string {
	for _, n := range f.ir.Nodes {
		if s, _ := addressOf(f.cat, n.Service.ID); s.ID == service {
			return "Draw an arrow from a service in this VPC to " + inWords(namesOf(f.names, []string{n.ID})) + "."
		}
	}
	s, _ := f.cat.Service(service)
	return "Add " + s.Name + " to the drawing, and an arrow to it from a service in this VPC."
}

// leads lists what a component has an arrow of this kind to, with this network role.
func (f endpointFacts) leads(t core.EdgeType, id, role string) (out []string) {
	for _, edge := range f.ir.Edges {
		if to, _ := irNode(f.ir, edge.To); edge.Type == t && edge.From == id && to.RawAttributes["network_role"] == role {
			out = append(out, edge.To)
		}
	}
	return out
}

// networkOf is the VPC a component is in, directly or through its subnets.
func (f endpointFacts) networkOf(id string) string {
	for _, at := range append([]string{id}, f.leads(core.EdgeTypeContainedIn, id, "subnet")...) {
		if vpc := f.leads(core.EdgeTypeContainedIn, at, "vpc"); len(vpc) == 1 {
			return vpc[0]
		}
	}
	return ""
}

func (f endpointFacts) name(name string) core.ServiceAddressName {
	if f.address != nil {
		if i := slices.IndexFunc(f.address.Names, func(n core.ServiceAddressName) bool { return n.Name == name }); i >= 0 {
			return f.address.Names[i]
		}
	}
	return core.ServiceAddressName{}
}

func (f endpointFacts) offered(name, kind string) bool { return hasEndpoint(f.name(name), kind) }

// isFor reports whether a component is an endpoint for this service.
func (f endpointFacts) isFor(id, service string) bool {
	n, _ := irNode(f.ir, id)
	facts, _ := n.RawAttributes[core.ServiceEndpointAttr].(map[string]any)
	name, _ := facts["service"].(string)
	_, address := addressOf(f.cat, service)
	return address != nil && slices.ContainsFunc(address.Names, func(n core.ServiceAddressName) bool { return n.Name == name })
}

// provider is the name of the cloud the endpoint belongs to.
func (f endpointFacts) provider() string {
	if f.node.Service != nil {
		if s, ok := f.cat.Service(f.node.Service.ID); ok && s.ProviderName != "" {
			return s.ProviderName
		}
	}
	return "The provider"
}

// bringAlong adds the endpoint for the other service a call needs, such as the one a registry keeps its images in, to the
// route tables of the same subnets. text is what it filled in, and done whether it did or found it there.
func (p *endpointPlan) bringAlong(ir *core.IR, names []core.ServiceAddressName) (text string, done bool) {
	i := slices.IndexFunc(names, func(n core.ServiceAddressName) bool { return n.Needs != "" })
	if i < 0 || names[i].NeedsKind != core.EndpointKindRoute || p.vpc == "" {
		return "", false
	}
	q := *p
	q.req.Service, q.req.Kind, q.req.Name, q.req.Endpoint = names[i].Needs, names[i].NeedsKind, "", ""
	q.fills, q.notes = nil, nil
	others, err := q.chooseKind()
	if err != nil {
		return "", false
	}
	var endpoints []string
	for _, n := range others {
		endpoints = append(endpoints, q.endpoint(ir, n.Name, n.OwnNameOnly))
	}
	q.routeTables(ir, endpoints)
	p.doc, p.also = q.doc, names[i].Needs
	if len(q.fills) == 0 {
		return "", true
	}
	p.why = names[i].NotEnough
	kind := kindsOf(q.service, q.address, q.resource)[0].Name
	return "a " + kind + " for " + providers.ShortName(q.service.Name) + " in " + strings.Replace(inWords(q.fills), "a route table for", "a new route table for", 1), true
}

// oneSubnetPerZone takes the subnets off an endpoint that are one too many in their zone, the least likely first, and
// says which went.
func (p *endpointPlan) oneSubnetPerZone(id string, likely []string) {
	has := p.leadsTo(core.EdgeTypeContainedIn, id, "subnet")
	slices.SortStableFunc(has, func(a, b string) int { return slices.Index(likely, a) - slices.Index(likely, b) })
	taken, off := map[string]bool{}, []string{}
	for _, s := range has {
		zone := p.node(s).AvailabilityZone
		if zone != "" && taken[zone] {
			off = append(off, s)
		}
		taken[zone] = true
	}
	if len(off) == 0 {
		return
	}
	p.doc.Edges = slices.DeleteFunc(p.doc.Edges, func(e core.CanvasEdge) bool {
		return e.Type == core.EdgeTypeContainedIn && e.From == id && slices.Contains(off, e.To)
	})
	p.fills = append(p.fills, "one subnet per zone, without "+p.namesOf(off))
}
