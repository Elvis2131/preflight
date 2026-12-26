// POST /canvas/endpoint-plan: the one question of adding a private endpoint is which service it is for. This works out
// everything else and returns it as one change of the design, which the canvas puts in and can take back. It stores
// nothing, and it checks its own work: the calls of the design are asked for again with the change in it.
package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers"
)

// EndpointPlanRequest is the body of POST /canvas/endpoint-plan.
type EndpointPlanRequest struct {
	Canvas  core.CanvasDocument `json:"canvas"`
	Service string              `json:"service" jsonschema:"required,description=Which service should be reached privately: a service of GET /catalog/endpoints."`
	Kind    string              `json:"kind,omitempty" jsonschema:"enum=route,enum=address,description=Leave it out to get the first kind the service has."`
	// Name is one of the service's names, for an endpoint that is only for that one.
	Name string `json:"name,omitempty" jsonschema:"description=Only this one of the service's names. Leave it out to get an endpoint for each."`
	// In, Arrow and Endpoint say where it was asked for.
	In       string `json:"in,omitempty" jsonschema:"description=The VPC or subnet it is asked for in."`
	Arrow    string `json:"arrow,omitempty" jsonschema:"description=The arrow whose calls should go through it."`
	Endpoint string `json:"endpoint,omitempty" jsonschema:"description=An endpoint of the design to change instead of adding one."`
}

// EndpointPlan is what to change, and what to tell whoever asked.
type EndpointPlan struct {
	Label string `json:"label"` // for the button
	// Fills lists what is filled in, with the reason for what nobody asked for, to be read before. Says is the same as one
	// sentence for afterwards, without the reason.
	Fills  string            `json:"fills"`
	Says   string            `json:"says"`
	Change core.CanvasChange `json:"change"`
	// Notes are what is still missing or worth knowing, one sentence or two each.
	Notes []string `json:"notes"`
	// Network is the VPC it is for. Absent when the design has none.
	Network string `json:"network,omitempty"`
}

// endpointPlan is a plan being made.
type endpointPlan struct {
	req      EndpointPlanRequest
	registry providers.Registry
	cat      core.ServiceCatalogue

	service  core.CatalogueService
	address  *core.ServiceAddress
	resource endpointResource
	kind     string

	doc   core.CanvasDocument // the design as it becomes
	names map[string]string   // of what was there before
	role  map[string]string   // network role by component
	calls []*core.ServiceWay  // to this service, those of the arrow that was asked about first
	vpc   string

	change       core.CanvasChange
	also         string // the service a call needs besides this one, when it can be brought along
	added        map[string]bool
	made         int // endpoints that are new
	fills, notes []string
	why          string // the reason for the last of fills
}

// PlanEndpoint works out a private endpoint for a service.
func PlanEndpoint(req EndpointPlanRequest) (EndpointPlan, error) {
	if err := refuseServiceFacts(req.Canvas); err != nil {
		return EndpointPlan{}, err
	}
	registry, err := loadMergedRegistry()
	if err != nil {
		return EndpointPlan{}, err
	}
	cat, err := serviceCatalogue()
	if err != nil {
		return EndpointPlan{}, err
	}
	p := &endpointPlan{req: req, registry: registry, cat: cat, names: labelsOnDrawing(req.Canvas), role: map[string]string{}, added: map[string]bool{},
		doc:    core.CanvasDocument{Nodes: slices.Clone(req.Canvas.Nodes), Edges: slices.Clone(req.Canvas.Edges)},
		change: core.CanvasChange{ReplaceNodes: []core.CanvasNode{}, AddNodes: []core.CanvasNode{}, AddEdges: []core.CanvasEdge{}, RemoveEdges: []string{}}, notes: []string{}}
	names, err := p.chooseKind()
	if err != nil {
		return EndpointPlan{}, err
	}
	ir := p.read()
	for _, id := range []string{req.In, req.Endpoint} {
		if _, ok := irNode(ir, id); id != "" && !ok {
			return EndpointPlan{}, newAPIError(http.StatusUnprocessableEntity, "unknown_component", "server: %q is not a component of this canvas", id)
		}
	}
	if req.Endpoint != "" && !isEndpoint(ir, req.Endpoint) {
		return EndpointPlan{}, newAPIError(http.StatusUnprocessableEntity, "unknown_component", "server: %q is not a private endpoint", req.Endpoint)
	}
	if req.Arrow != "" && !slices.ContainsFunc(req.Canvas.Edges, func(e core.CanvasEdge) bool { return e.ID == req.Arrow }) {
		return EndpointPlan{}, newAPIError(http.StatusUnprocessableEntity, "unknown_component", "server: %q is not an arrow of this canvas", req.Arrow)
	}
	p.findCalls(ir)
	p.findNetwork()
	if own := p.networkOf(req.Endpoint); own != "" && own != p.vpc {
		p.fills = append(p.fills, "a place in "+p.name(p.vpc))
	}

	var endpoints []string
	for _, name := range names {
		endpoints = append(endpoints, p.endpoint(ir, name.Name, name.OwnNameOnly))
	}
	switch {
	case p.vpc == "" && p.subnetAskedFor() == "":
		p.notes = append(p.notes, "The design has no VPC. Draw one and put the endpoint on it.")
	case p.kind == core.EndpointKindRoute:
		p.routeTables(ir, endpoints)
	default:
		p.subnets(ir, endpoints)
		p.securityGroup(ir, endpoints)
		if !names[0].OwnNameOnly {
			p.fills = append(p.fills, p.privateNames(endpoints)...)
		}
	}
	p.nameLookup()
	brings, because := p.bringAlong(ir, names)
	open := p.checkCalls(endpoints)
	if brings != "" {
		p.fills = append(p.fills, brings)
	}
	for i, n := range names {
		if n.OwnNameOnly && p.kind == core.EndpointKindAddress && i == 0 {
			p.notes = append(p.notes, ownNameOnly(p.service))
		}
		if note := "It is not enough by itself: " + n.NotEnough + "."; n.NotEnough != "" && !(because && open) && !slices.Contains(p.notes, note) {
			p.notes = append(p.notes, note)
		}
	}
	return p.done(len(names)), nil
}

// chooseKind finds the service, the kind of endpoint and the names to make one for.
func (p *endpointPlan) chooseKind() ([]core.ServiceAddressName, error) {
	refuse := func(format string, args ...any) error {
		return newAPIError(http.StatusUnprocessableEntity, "no_endpoint", format, args...)
	}
	p.service, p.address = addressOf(p.cat, p.req.Service)
	if p.address == nil {
		return nil, refuse("server: Preflight knows no private endpoint for %q", p.req.Service)
	}
	p.resource = endpointResources(p.registry, p.cat)[p.service.Provider]
	kinds := kindsOf(p.service, p.address, p.resource)
	if i := slices.IndexFunc(kinds, func(k EndpointKindOption) bool { return p.req.Kind == "" || p.req.Kind == k.Kind }); i >= 0 {
		p.kind = kinds[i].Kind
	} else {
		return nil, refuse("server: %s has no private endpoint of this kind", p.service.Name)
	}
	names := endpointNames(p.address, p.kind)
	if p.req.Name != "" {
		names = slices.DeleteFunc(slices.Clone(p.address.Names), func(n core.ServiceAddressName) bool { return n.Name != p.req.Name || !hasEndpoint(n, p.kind) })
	}
	if len(names) == 0 {
		return nil, refuse("server: %s has no private endpoint of this kind for the name %q", p.service.Name, p.req.Name)
	}
	if p.req.Endpoint != "" { // one endpoint is for one name
		names = names[:1]
	}
	return names, nil
}

// read gives the design as it is now to the engine.
func (p *endpointPlan) read() *core.IR {
	ir := ingest.DeriveCanvasIR(p.doc, p.registry)
	for _, n := range ir.Nodes {
		p.role[n.ID], _ = n.RawAttributes["network_role"].(string)
	}
	return ir
}

func (p *endpointPlan) serviceCalls(ir *core.IR) (out []core.CheckedConnection) {
	for _, c := range core.CallsToServices(ir, p.cat) {
		if n, _ := irNode(ir, c.Network.ServiceWay.Service); n.Service != nil {
			if s, _ := addressOf(p.cat, n.Service.ID); s.ID == p.service.ID {
				out = append(out, c)
			}
		}
	}
	return out
}

func (p *endpointPlan) findCalls(ir *core.IR) {
	var others []*core.ServiceWay
	for _, c := range p.serviceCalls(ir) {
		if c.EdgeID == p.req.Arrow {
			p.calls = append(p.calls, c.Network.ServiceWay)
		} else {
			others = append(others, c.Network.ServiceWay)
		}
	}
	p.calls = append(p.calls, others...)
}

// findNetwork takes the VPC it was asked for in, else the one the calls come from, else the first one drawn.
func (p *endpointPlan) findNetwork() {
	from := []string{p.req.In}
	if p.req.Endpoint != "" { // its route tables say more about where it belongs than the box it was drawn in
		from = append(from, p.leadsTo(core.EdgeTypeDependsOn, p.req.Endpoint, "route_table")...)
		from = append(from, p.req.Endpoint)
	}
	for _, c := range p.calls {
		from = append(from, c.Subnets...)
	}
	for _, n := range p.doc.Nodes {
		if p.role[n.ID] == "vpc" {
			from = append(from, n.ID)
		}
	}
	for _, id := range from {
		if vpc := p.networkOf(id); vpc != "" {
			p.vpc = vpc
			return
		}
	}
}

// networkOf is the VPC a component is in, directly or through what it is in. A route table that is drawn in none is where
// the subnets are that use it.
func (p *endpointPlan) networkOf(id string) string {
	seen := map[string]bool{}
	for queue := []string{id}; len(queue) > 0; queue = queue[1:] {
		at := queue[0]
		if p.role[at] == "vpc" {
			return at
		}
		if at != "" && !seen[at] {
			seen[at] = true
			queue = append(queue, p.leadsTo(core.EdgeTypeContainedIn, at, "")...)
			for _, e := range p.doc.Edges {
				if p.role[at] == "route_table" && e.Type == core.EdgeTypeDependsOn && e.To == at && p.role[e.From] == "subnet" {
					queue = append(queue, e.From)
				}
			}
		}
	}
	return ""
}

// leadsTo lists what a component has an arrow of this type to, with this network role if one is given.
func (p *endpointPlan) leadsTo(t core.EdgeType, from, role string) (out []string) {
	for _, e := range p.doc.Edges {
		if e.Type == t && e.From == from && (role == "" || p.role[e.To] == role) {
			out = append(out, e.To)
		}
	}
	return out
}

func (p *endpointPlan) node(id string) *core.CanvasNode {
	i := slices.IndexFunc(p.doc.Nodes, func(n core.CanvasNode) bool { return n.ID == id })
	if i < 0 {
		return &core.CanvasNode{} // an arrow can lead to something that is not there any more
	}
	return &p.doc.Nodes[i]
}

func (p *endpointPlan) name(id string) string {
	if n, ok := p.names[id]; ok {
		return n
	}
	return p.node(id).Label
}

func (p *endpointPlan) namesOf(ids []string) string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = p.name(id)
	}
	return inWords(out)
}

// add puts a new part of the network into the design and returns its ID.
func (p *endpointPlan) add(prefix, label, service, role string) string {
	id := ""
	for i := 1; id == "" || slices.ContainsFunc(p.doc.Nodes, func(n core.CanvasNode) bool { return n.ID == id }); i++ {
		id = prefix + "-" + strconv.Itoa(i)
	}
	p.doc.Nodes = append(p.doc.Nodes, core.CanvasNode{ID: id, Type: core.NodeTypeNetworkBoundary, Label: label, Capability: map[string]string{}, ServiceID: service})
	p.added[id], p.role[id] = true, role
	return id
}

// link adds an arrow, unless it is there already.
func (p *endpointPlan) link(t core.EdgeType, from, to string) bool {
	if slices.Contains(p.leadsTo(t, from, ""), to) {
		return false
	}
	id := ""
	taken := slices.Concat(p.req.Canvas.Edges, p.doc.Edges)
	for i := 1; id == "" || slices.ContainsFunc(taken, func(e core.CanvasEdge) bool { return e.ID == id }); i++ {
		id = "endpoint-link-" + strconv.Itoa(i)
	}
	p.doc.Edges = append(p.doc.Edges, core.CanvasEdge{ID: id, Type: t, From: from, To: to})
	return true
}

// label is a name for the endpoint of this ID, or for a new one, that no other part of the design has.
func (p *endpointPlan) label(id, name string) string {
	label := providers.ShortName(p.service.Name)
	if several := endpointNames(p.address, p.kind); len(several) > 1 || several[0].Name != name {
		label += " (" + name + ")"
	}
	label += ", private"
	free := label
	for i := 2; slices.ContainsFunc(p.doc.Nodes, func(n core.CanvasNode) bool { return n.ID != id && n.Label == free }); i++ {
		free = label + " " + strconv.Itoa(i)
	}
	return free
}

// endpoint finds or makes the endpoint for one name, and settles what it says about itself.
func (p *endpointPlan) endpoint(ir *core.IR, name string, ownNameOnly bool) string {
	r := p.resource
	id := p.req.Endpoint
	for _, n := range ir.Nodes {
		facts, _ := n.RawAttributes[core.ServiceEndpointAttr].(map[string]any)
		if id == "" && facts["service"] == name && facts["kind"] == p.kind && p.networkOf(n.ID) == p.vpc {
			id = n.ID
		}
	}
	if id == "" {
		id = p.add("endpoint", p.label("", name), r.id, core.NetworkRoleServiceEndpoint)
		p.made++
	}
	n := p.node(id)
	before, _ := irNode(ir, id)
	facts, _ := before.RawAttributes[core.ServiceEndpointAttr].(map[string]any)
	settings := maps.Clone(n.ServiceSettings)
	if settings == nil {
		settings = map[string]string{}
	}
	if facts["service"] != name {
		settings[r.Service.Attribute] = name
		if was, _ := facts["service"].(string); p.madeLabel(n.Label, was) {
			n.Label = p.label(id, name)
		}
		if settings[r.Policy] != "" {
			delete(settings, r.Policy)
			p.notes = append(p.notes, "Its policy was written for another service, so it was taken off.")
		}
	}
	settings[r.Kind.Attribute] = r.value(p.kind)
	delete(settings, r.UsualName.Attribute)
	if p.kind == core.EndpointKindAddress {
		settings[r.UsualName.Attribute] = strconv.FormatBool(!ownNameOnly)
	}
	n.ServiceSettings = settings

	// What belongs to the other kind goes.
	fits := func(e core.CanvasEdge) bool {
		switch {
		case e.From != id:
			return true
		case p.vpc != "" && slices.Contains([]string{"vpc", "subnet", "route_table"}, p.role[e.To]) && p.networkOf(e.To) != "" && p.networkOf(e.To) != p.vpc:
			return false // the provider takes parts of one VPC only
		case e.Type == core.EdgeTypeContainedIn && p.role[e.To] == "vpc", e.Type == core.EdgeTypeDependsOn && p.role[e.To] == "route_table":
			return p.kind == core.EndpointKindRoute
		case e.Type == core.EdgeTypeContainedIn && p.role[e.To] == "subnet", e.Type == core.EdgeTypeDependsOn && p.node(e.To).ServiceID == r.MadeWith.SecurityGroup:
			return p.kind == core.EndpointKindAddress
		}
		return true
	}
	p.doc.Edges = slices.DeleteFunc(p.doc.Edges, func(e core.CanvasEdge) bool { return !fits(e) })
	return id
}

// madeLabel reports whether a label is one Preflight or the library gave, so that it may follow the service.
func (p *endpointPlan) madeLabel(label, name string) bool {
	if s, ok := p.cat.Service(p.resource.id); ok && strings.HasPrefix(label, s.Name) {
		return true
	}
	return name != "" && strings.HasSuffix(strings.TrimRight(label, " 0123456789"), ", private")
}

func (p *endpointPlan) subnetAskedFor() string {
	if p.role[p.req.In] == "subnet" {
		return p.req.In
	}
	return ""
}

// callSubnets are the subnets of this VPC the calls start in, the one that was asked for first.
func (p *endpointPlan) callSubnets() (out []string) {
	if s := p.subnetAskedFor(); s != "" {
		out = append(out, s)
	}
	for _, c := range p.calls {
		for _, s := range c.Subnets {
			if p.networkOf(s) == p.vpc && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

// likely lists the subnets of the VPC, those the calls start in or are most likely to start in first: then the ones that
// share a route table with them or hold something that runs code, then the ones with no route to the internet gateway.
func (p *endpointPlan) likely(ir *core.IR) (subnets []string, rank map[string]int) {
	calls := p.callSubnets()
	var tables []string
	for _, s := range calls {
		tables = append(tables, p.leadsTo(core.EdgeTypeDependsOn, s, "route_table")...)
	}
	runs := map[string]bool{}
	for _, e := range p.doc.Edges {
		if n, _ := irNode(ir, e.From); e.Type == core.EdgeTypeContainedIn && (n.Type == core.NodeTypeCompute || n.Type == core.NodeTypeContainerWorkload) {
			runs[e.To] = true
		}
	}
	rank = map[string]int{}
	for _, n := range p.doc.Nodes {
		if p.role[n.ID] != "subnet" || (p.networkOf(n.ID) != p.vpc && n.ID != p.req.In) {
			continue
		}
		subnets = append(subnets, n.ID)
		public, _ := core.IsPublicSubnetIR(ir, n.ID)
		shares := slices.ContainsFunc(p.leadsTo(core.EdgeTypeDependsOn, n.ID, "route_table"), func(t string) bool { return slices.Contains(tables, t) })
		switch {
		case n.ID == p.req.In:
		case slices.Contains(calls, n.ID):
			rank[n.ID] = 1
		case public:
			rank[n.ID] = 4
		case shares || runs[n.ID]:
			rank[n.ID] = 2
		default:
			rank[n.ID] = 3
		}
	}
	slices.SortStableFunc(subnets, func(a, b string) int { return rank[a] - rank[b] })
	return subnets, rank
}

// routeTables puts the endpoints into the route tables of the subnets that call the service. AWS adds the route itself.
// A subnet that has none of its own gets one: it would use the VPC's main table, which the design does not show, and
// "By default, when you create a nondefault VPC, the main route table contains only a local route"
// (docs.aws.amazon.com/vpc/latest/userguide/subnet-route-tables.html, fetched 2026-12-26), as an empty one does.
func (p *endpointPlan) routeTables(ir *core.IR, endpoints []string) {
	calling := p.callSubnets()
	guessed := len(calling) == 0
	if guessed { // nothing calls it yet
		all, rank := p.likely(ir)
		for _, s := range all {
			if rank[s] == rank[all[0]] {
				calling = append(calling, s)
			}
		}
	}
	var tables, without []string
	for _, s := range calling {
		own := p.leadsTo(core.EdgeTypeDependsOn, s, "route_table")
		if len(own) == 0 {
			without = append(without, s)
		}
		tables = append(tables, own...)
	}
	var there []string
	for _, id := range endpoints {
		if p.vpc != "" {
			p.link(core.EdgeTypeContainedIn, id, p.vpc)
		}
		for _, t := range tables {
			if p.link(core.EdgeTypeDependsOn, id, t) && !slices.Contains(there, t) {
				there = append(there, t)
			}
		}
	}
	if len(there) > 0 {
		p.fills = append(p.fills, plural("the route table", len(there))+" "+p.namesOf(there))
	}
	if len(without) > 0 && (!guessed || len(tables) == 0) {
		table := p.add("endpoint-routes", p.name(without[0])+" routes", p.resource.MadeWith.RouteTable, "route_table")
		if p.vpc != "" {
			p.link(core.EdgeTypeContainedIn, table, p.vpc)
		}
		for _, s := range without {
			p.link(core.EdgeTypeDependsOn, s, table)
		}
		for _, id := range endpoints {
			p.link(core.EdgeTypeDependsOn, id, table)
		}
		p.fills = append(p.fills, "a route table for "+p.namesOf(without))
	}
	if len(calling) == 0 {
		p.notes = append(p.notes, p.name(p.vpc)+" has no subnet yet. Add one, and ask again to put the endpoint into its route table.")
	}
}

// subnets gives each endpoint an address in one subnet per zone. AWS takes no more than one in each.
func (p *endpointPlan) subnets(ir *core.IR, endpoints []string) {
	all, _ := p.likely(ir)
	var chosen []string
	for _, id := range endpoints {
		p.oneSubnetPerZone(id, all)
		has := p.leadsTo(core.EdgeTypeContainedIn, id, "subnet")
		zones := map[string]bool{}
		for _, s := range has {
			zones[p.node(s).AvailabilityZone] = true
		}
		wanted := all
		if len(has) > 0 { // it answers the whole VPC already, so only the subnet somebody asks for is added
			wanted = nil
			if s := p.subnetAskedFor(); s != "" {
				wanted = []string{s}
			}
		}
		stated := slices.ContainsFunc(wanted, func(s string) bool { return p.node(s).AvailabilityZone != "" })
		var picked []string
		for _, s := range wanted {
			zone := p.node(s).AvailabilityZone
			if zones[zone] || (zone == "" && stated) {
				continue
			}
			zones[zone] = true
			picked = append(picked, s)
		}
		slices.SortStableFunc(picked, func(a, b string) int { return strings.Compare(p.node(a).AvailabilityZone, p.node(b).AvailabilityZone) })
		for _, s := range picked {
			if p.link(core.EdgeTypeContainedIn, id, s) && !slices.Contains(chosen, s) {
				chosen = append(chosen, s)
			}
		}
		if len(has) == 0 && len(picked) == 0 && p.vpc != "" {
			p.link(core.EdgeTypeContainedIn, id, p.vpc)
		}
	}
	switch {
	case len(chosen) > 0:
		p.fills = append(p.fills, "an address in "+p.namesOf(chosen))
		if len(chosen) == 1 && p.node(chosen[0]).AvailabilityZone == "" && len(all) > 1 {
			p.notes = append(p.notes, "The subnets do not say which zone they are in, so it has an address in one of them. Choose a zone for each to get one per zone.")
		}
	case len(all) == 0:
		p.notes = append(p.notes, p.name(p.vpc)+" has no subnet yet. Add one and put the endpoint on it.")
	}
}

// securityGroup gives the endpoints one that lets the VPC in. Another endpoint's serves this one as well.
func (p *endpointPlan) securityGroup(ir *core.IR, endpoints []string) {
	var without []string
	group := ""
	for _, n := range p.doc.Nodes {
		if p.role[n.ID] != core.NetworkRoleServiceEndpoint || p.networkOf(n.ID) != p.vpc {
			continue
		}
		if groups := p.groupsOf(n.ID); group == "" && len(groups) > 0 {
			group = groups[0]
		}
	}
	for _, id := range endpoints {
		if len(p.groupsOf(id)) == 0 {
			without = append(without, id)
		}
	}
	if len(without) == 0 {
		return
	}
	if group != "" {
		p.fills = append(p.fills, "the security group "+p.name(group))
	} else {
		group = p.add("endpoint-rules", endpointWord(p.address)+" rules", p.resource.MadeWith.SecurityGroup, "")
		ranges, whose := p.ranges()
		port := p.address.Port.Number
		if len(ranges) > 0 {
			p.node(group).SecurityGroupRules = []core.CanvasSecurityGroupRule{{Direction: "ingress", Protocol: "tcp", FromPort: port, ToPort: port, CIDRBlocks: ranges}}
			p.fills = append(p.fills, fmt.Sprintf("a security group that lets %s in on port %d", whose, port))
		} else {
			p.notes = append(p.notes, "The VPC does not say which addresses it has, so the security group of the endpoint lets nothing in yet. Give the VPC a range, then add a rule for port "+strconv.Itoa(port)+".")
		}
	}
	for _, id := range without {
		p.link(core.EdgeTypeDependsOn, id, group)
	}
}

// ranges are the addresses of the VPC, or those of its subnets when it does not say.
func (p *endpointPlan) ranges() (out []string, whose string) {
	readable := func(cidr string) bool { r, err := netip.ParsePrefix(cidr); return err == nil && r.Addr().Is4() }
	if p.vpc != "" && readable(p.node(p.vpc).CIDRBlock) {
		return []string{p.node(p.vpc).CIDRBlock}, p.name(p.vpc)
	}
	for _, n := range p.doc.Nodes {
		if p.role[n.ID] == "subnet" && (p.networkOf(n.ID) == p.vpc || n.ID == p.req.In) && readable(n.CIDRBlock) {
			out = append(out, n.CIDRBlock)
		}
	}
	return out, "its subnets"
}

// privateNames says that the usual name of the service leads to the endpoints, when that is new.
func (p *endpointPlan) privateNames(endpoints []string) []string {
	key := p.resource.UsualName.Attribute
	for _, id := range endpoints {
		i := slices.IndexFunc(p.req.Canvas.Nodes, func(n core.CanvasNode) bool { return n.ID == id })
		if i < 0 || p.req.Canvas.Nodes[i].ServiceSettings[key] != p.node(id).ServiceSettings[key] {
			return []string{"private DNS"}
		}
	}
	return nil
}

// nameLookup turns on what the VPC needs before names in it lead to an endpoint, and says it in one place only.
func (p *endpointPlan) nameLookup() {
	if p.vpc == "" {
		return
	}
	n := p.node(p.vpc)
	mapping, _ := p.registry.Lookup(n.ServiceID)
	if mapping.NameLookup == nil {
		return
	}
	changed := false
	for _, s := range mapping.NameLookup.Settings() {
		if slices.Equal(ingest.StatedNameSetting(*n, s.Attribute), []string{"true"}) {
			continue
		}
		changed = true
		n.ServiceSettings, n.Sizing, n.Capability = maps.Clone(n.ServiceSettings), maps.Clone(n.Sizing), maps.Clone(n.Capability)
		if n.ServiceSettings == nil {
			n.ServiceSettings = map[string]string{}
		}
		n.ServiceSettings[s.Attribute] = "true"
		delete(n.Sizing, s.Attribute)
		delete(n.Capability, s.Attribute)
	}
	if changed {
		p.fills = append(p.fills, "the DNS settings of "+p.name(p.vpc)+" that it needs")
	}
}

// checkCalls asks again how the calls get there, and reports whether every one does. A security group that lets them out
// or in nowhere on this port gets one rule more, when that is all it takes. Whatever else stands in the way is said.
func (p *endpointPlan) checkCalls(endpoints []string) bool {
	calls := p.serviceCalls(p.read())
	port := p.address.Port.Number
	var out, in []string
	for _, c := range calls {
		way := c.Network.ServiceWay
		byRule := way.Answer == core.NetworkBlocked && strings.HasPrefix(way.Step, "sg_")
		onTheRest := p.also != "" && way.Answer == core.NetworkCouldNotCheck && way.Step == "private_endpoint"
		if !(byRule || onTheRest) || !p.inNetwork(way) {
			continue
		}
		ranges, _ := p.ranges()
		from := core.CanvasSecurityGroupRule{Direction: "egress", Protocol: "tcp", FromPort: port, ToPort: port, CIDRBlocks: ranges}
		into := core.CanvasSecurityGroupRule{Direction: "ingress", Protocol: "tcp", FromPort: port, ToPort: port, CIDRBlocks: ranges}
		if p.kind == core.EndpointKindRoute || p.also != "" { // the addresses behind the route are public ones
			from.CIDRBlocks = []string{"0.0.0.0/0"}
		}
		if len(from.CIDRBlocks) == 0 {
			continue
		}
		caller, own := p.groupsOf(way.Caller), p.groupsOf(endpoints[0])
		for _, try := range [][2]bool{{true, false}, {false, true}, {true, true}} {
			if (try[0] && len(caller) == 0) || (try[1] && len(own) == 0) {
				continue
			}
			before := slices.Clone(p.doc.Nodes)
			if try[0] {
				p.allow(caller[0], from)
			}
			if try[1] {
				p.allow(own[0], into)
			}
			after := p.serviceCalls(p.read())
			if !slices.ContainsFunc(after, func(a core.CheckedConnection) bool {
				return a.EdgeID == c.EdgeID && a.Network.ServiceWay.Answer == core.NetworkOpen
			}) {
				p.doc.Nodes = before
				continue
			}
			calls = after
			if try[0] && !slices.Contains(out, caller[0]) {
				out = append(out, caller[0])
			}
			if try[1] && !slices.Contains(in, own[0]) {
				in = append(in, own[0])
			}
			break
		}
	}
	if len(out) > 0 {
		p.fills = append(p.fills, fmt.Sprintf("a way out on port %d in %s", port, p.namesOf(out)))
	}
	if len(in) > 0 {
		p.fills = append(p.fills, fmt.Sprintf("a way in on port %d in %s", port, p.namesOf(in)))
	}
	open, every := map[core.NetworkAnswer][]string{}, true
	for _, c := range calls {
		way := c.Network.ServiceWay
		every = every && (way.Answer == core.NetworkOpen || !p.inNetwork(way))
		if way.Answer == core.NetworkOpen || !p.inNetwork(way) || slices.Contains(open[way.Answer], p.name(way.Caller)) || way.Step == "private_endpoint" {
			continue // what an endpoint itself leaves out is said below
		}
		open[way.Answer] = append(open[way.Answer], p.name(way.Caller))
	}
	service := providers.ShortName(p.service.Name)
	if who := open[core.NetworkBlocked]; len(who) > 0 {
		p.notes = append(p.notes, "Something else still keeps "+inWords(who)+" from "+service+". Test the design to see what.")
	}
	if who := open[core.NetworkCouldNotCheck]; len(who) > 0 {
		verb := " reaches "
		if len(who) > 1 {
			verb = " reach "
		}
		p.notes = append(p.notes, "Whether "+inWords(who)+verb+service+" is not settled yet. Test the design to see what is missing.")
	}
	return every
}

// allow gives a security group one rule more, once.
func (p *endpointPlan) allow(group string, rule core.CanvasSecurityGroupRule) {
	n := p.node(group)
	if !slices.ContainsFunc(n.SecurityGroupRules, func(r core.CanvasSecurityGroupRule) bool { return reflect.DeepEqual(r, rule) }) {
		n.SecurityGroupRules = append(slices.Clone(n.SecurityGroupRules), rule)
	}
}

// groupsOf are the security groups of a component.
func (p *endpointPlan) groupsOf(id string) []string {
	return slices.DeleteFunc(p.leadsTo(core.EdgeTypeDependsOn, id, ""), func(to string) bool { return p.node(to).ServiceID != p.resource.MadeWith.SecurityGroup })
}

func (p *endpointPlan) inNetwork(way *core.ServiceWay) bool {
	return slices.ContainsFunc(way.Subnets, func(s string) bool { return p.networkOf(s) == p.vpc })
}

func plural(noun string, n int) string {
	if n > 1 {
		return noun + "s"
	}
	return noun
}

// done compares the design with what it was and puts the difference into words.
func (p *endpointPlan) done(count int) EndpointPlan {
	was := map[string]core.CanvasNode{}
	for _, n := range p.req.Canvas.Nodes {
		was[n.ID] = n
	}
	for _, n := range p.doc.Nodes {
		if p.added[n.ID] {
			p.change.AddNodes = append(p.change.AddNodes, n)
		} else if !sameNode(was[n.ID], n) {
			p.change.ReplaceNodes = append(p.change.ReplaceNodes, n)
		}
	}
	has := func(edges []core.CanvasEdge, id string) bool {
		return slices.ContainsFunc(edges, func(e core.CanvasEdge) bool { return e.ID == id })
	}
	for _, e := range p.doc.Edges {
		if !has(p.req.Canvas.Edges, e.ID) {
			p.change.AddEdges = append(p.change.AddEdges, e)
		}
	}
	for _, e := range p.req.Canvas.Edges {
		if !has(p.doc.Edges, e.ID) {
			p.change.RemoveEdges = append(p.change.RemoveEdges, e.ID)
		}
	}

	out := EndpointPlan{Fills: inWords(p.fills), Change: p.change, Notes: p.notes, Network: p.vpc}
	short := providers.ShortName(p.service.Name)
	what := capital(endpointWord(p.address)) + " for " + short
	where := ""
	if p.vpc != "" {
		where = " in " + p.name(p.vpc)
	}
	out.Label = "Reach " + short + " privately"
	switch {
	case p.change.Empty():
		out.Says = "The " + endpointWord(p.address) + " for " + short + where + " has everything it needs."
		return out
	case p.made > 0:
		if count > 1 {
			what = strconv.Itoa(count) + " " + endpointWord(p.address) + "s for " + short
		}
		out.Says = what + " added" + strings.Replace(where, " in ", " to ", 1) + "."
	default:
		out.Label, out.Says = "Change the endpoint", what+where+" changed."
	}
	if out.Fills != "" {
		out.Says += " Filled in: " + out.Fills + "."
	}
	if p.why != "" {
		out.Fills += ": " + p.why
	}
	return out
}

func sameNode(a, b core.CanvasNode) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && string(x) == string(y)
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// PlanEndpointHandler serves POST /canvas/endpoint-plan.
func PlanEndpointHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req EndpointPlanRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}
		out, err := PlanEndpoint(req)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, out)
	}
}

func planEndpointAPI() map[string]any {
	return map[string]any{"post": map[string]any{
		"summary": "Add a private endpoint for a service to a design",
		"description": "Say which service should be reached privately. Everything else is worked out from the design: the kind of endpoint, its VPC, a subnet per zone, the route tables of the subnets that call the service, a security group, private DNS and the two DNS settings of the VPC. " +
			"Nothing is stored. change is one change of the design, to be put in as a whole; says is one line to show afterwards; notes are what is still missing. Asked again for the same service, it widens the endpoint that is there. With endpoint it changes that one instead, for example to another service or kind.",
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": reflectSchema(EndpointPlanRequest{})}}},
		"responses": map[string]any{
			"200": jsonAnswer("The change, and what to say about it", reflectSchema(EndpointPlan{})),
			"400": jsonAnswer("Malformed request body (error_code: invalid_request_body)", reflectSchema(errorBody{})),
			"422": jsonAnswer("A service without a private endpoint of that kind or name (error_code: no_endpoint), a component or arrow the canvas does not have (error_code: unknown_component), or a purpose or setting Preflight cannot read (error_code: invalid_service_facts)", reflectSchema(errorBody{})),
		},
	}}
}
