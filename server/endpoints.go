// Private endpoints for people who draw: which services have one and of which kind, which calls of a design could go
// through one, and what an endpoint that is drawn is for. core/service_address.go decides how a call gets there; this
// file only puts it into the shape and words the canvas shows (ADR-012). endpoint_plan.go adds one to a design.
package server

import (
	"cmp"
	"maps"
	"net/http"
	"slices"
	"strings"

	"preflight/core"

	"preflight/providers"
)

// EndpointService is a service that can be reached without the internet.
type EndpointService struct {
	Service   string `json:"service"` // as a design names it
	Name      string `json:"name"`
	ShortName string `json:"short_name"`
	// Names are the names its endpoints state. Each needs an endpoint of its own.
	Names []string `json:"names"`
	// Kinds are the kinds of endpoint it has. The first is the one Preflight takes when nobody chooses.
	Kinds []EndpointKindOption `json:"kinds"`
}

// EndpointKindOption is one kind of endpoint, in words for whoever has to choose.
type EndpointKindOption struct {
	Kind string `json:"kind" jsonschema:"enum=route,enum=address"`
	// Value is what an endpoint of this kind states in its service_settings.
	Value string `json:"value"`
	Name  string `json:"name"`
	Says  string `json:"says"`
	// But is what it cannot do. Absent when there is nothing to warn about.
	But     string                    `json:"but,omitempty"`
	Sources []core.ConnectionEvidence `json:"sources"`
}

// PrivateWayState says how a call to a service gets there now.
type PrivateWayState string

const (
	PrivateWayNone     PrivateWayState = "no_way_out"
	PrivateWayGateway  PrivateWayState = "instead_of_gateway"
	PrivateWayInUse    PrivateWayState = "in_use"
	PrivateWayNotKnown PrivateWayState = "not_known"
)

// PrivateWay is one arrow whose call goes from the design's own subnets to a service that has a private endpoint.
type PrivateWay struct {
	EdgeID  string          `json:"edge_id"`
	Service string          `json:"service"`
	Name    string          `json:"name"` // the short one
	State   PrivateWayState `json:"state" jsonschema:"enum=no_way_out,enum=instead_of_gateway,enum=in_use,enum=not_known"`
	Through []string        `json:"through,omitempty"`
	Says    string          `json:"says"`
}

// DrawnEndpoint is what a private endpoint of the design is for.
type DrawnEndpoint struct {
	NodeID   string `json:"node_id"`
	Service  string `json:"service,omitempty"`
	Name     string `json:"name,omitempty"` // as the endpoint states it
	Kind     string `json:"kind,omitempty" jsonschema:"enum=route,enum=address"`
	KindName string `json:"kind_name,omitempty"`
	// UsedBy are the components whose calls go through it.
	UsedBy []string `json:"used_by"`
	// Unfinished is true while something is missing without which no call goes through it, and Refused when the provider
	// does not make it as it is drawn. Says names the first thing that is wrong.
	Unfinished bool   `json:"unfinished"`
	Refused    bool   `json:"refused,omitempty"`
	Says       string `json:"says"`
	// Fix is the button for POST /canvas/endpoint-plan, asked for this endpoint. Absent when it would change nothing about
	// what Says says.
	Fix string `json:"fix,omitempty"`
	// PolicyProblem says why its policy cannot be read. Absent when it can, or has none.
	PolicyProblem string `json:"policy_problem,omitempty"`
}

// endpointResource is how one cloud draws a private endpoint.
type endpointResource struct {
	id string
	*providers.ServiceEndpointMapping
}

// endpointResources finds them by their role, by cloud.
func endpointResources(registry providers.Registry, cat core.ServiceCatalogue) map[string]endpointResource {
	out := map[string]endpointResource{}
	for _, id := range slices.Sorted(maps.Keys(registry)) {
		m := registry[id]
		if s, ok := cat.Service(id); ok && m.ServiceEndpoint != nil && !m.IngestOnly {
			out[s.Provider] = endpointResource{id, m.ServiceEndpoint}
		}
	}
	return out
}

// value is the cloud's own word for a kind.
func (r endpointResource) value(kind string) string {
	for _, word := range slices.Sorted(maps.Keys(r.Kind.Values)) {
		if r.Kind.Values[word] == kind {
			return word
		}
	}
	return ""
}

// addressOf is the reviewed service behind an id, when calls to it go to an address its cloud runs.
func addressOf(cat core.ServiceCatalogue, id string) (core.CatalogueService, *core.ServiceAddress) {
	s, ok := cat.Service(id)
	if !ok || s.Record == nil || s.Record.Address == nil {
		return s, nil
	}
	if owner, ok := cat.Service(s.Record.ID); ok { // a variant of a service shares its record
		s = owner
	}
	return s, s.Record.Address
}

// endpointNames are the names of a service that have an endpoint of this kind: those its usual calls go to, or all of
// them when it has no usual one.
func endpointNames(a *core.ServiceAddress, kind string) []core.ServiceAddressName {
	offered := func(usual bool) []core.ServiceAddressName {
		return slices.DeleteFunc(slices.Clone(a.Names), func(n core.ServiceAddressName) bool {
			return (usual && len(n.OnlyFor) > 0) || !hasEndpoint(n, kind)
		})
	}
	if names := offered(true); len(names) > 0 {
		return names
	}
	return offered(false)
}

func hasEndpoint(n core.ServiceAddressName, kind string) bool {
	return (kind == core.EndpointKindRoute && n.RouteEndpoint) || (kind == core.EndpointKindAddress && n.AddressEndpoint)
}

// kindsOf lists the kinds a service has, the one to take first.
func kindsOf(s core.CatalogueService, a *core.ServiceAddress, r endpointResource) []EndpointKindOption {
	out := []EndpointKindOption{}
	for _, k := range []struct {
		kind  string
		words core.ServiceEndpointKind
	}{{core.EndpointKindRoute, a.Endpoint.Route}, {core.EndpointKindAddress, a.Endpoint.Address}} {
		names := endpointNames(a, k.kind)
		if len(names) == 0 || r.value(k.kind) == "" {
			continue
		}
		o := EndpointKindOption{Kind: k.kind, Value: r.value(k.kind), Name: k.words.Called, Says: k.words.Says, But: k.words.But, Sources: slices.Clone(k.words.Evidence)}
		if k.kind == core.EndpointKindAddress && names[0].OwnNameOnly {
			o.But = strings.TrimSpace(o.But + " " + ownNameOnly(s))
			o.Sources = append(o.Sources, names[0].Evidence...)
		}
		out = append(out, o)
	}
	return out
}

func ownNameOnly(s core.CatalogueService) string {
	return "Calls to the usual name of " + s.Name + " do not go to it: your code has to call the address of the endpoint."
}

// EndpointServices lists the services that have a private endpoint, by name.
func EndpointServices(registry providers.Registry, cat core.ServiceCatalogue) []EndpointService {
	resources := endpointResources(registry, cat)
	out := []EndpointService{}
	for _, id := range cat.IDs() {
		s, address := addressOf(cat, id)
		if address == nil || s.ID != id {
			continue
		}
		e := EndpointService{Service: id, Name: s.Name, ShortName: providers.ShortName(s.Name), Kinds: kindsOf(s, address, resources[s.Provider])}
		for _, n := range address.Names {
			if n.RouteEndpoint || n.AddressEndpoint {
				e.Names = append(e.Names, n.Name)
			}
		}
		if len(e.Kinds) > 0 {
			out = append(out, e)
		}
	}
	slices.SortStableFunc(out, func(a, b EndpointService) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.ShortName), strings.ToLower(b.ShortName)), strings.Compare(a.Service, b.Service))
	})
	return out
}

// privateWays says how each call to such a service gets there now.
func privateWays(calls []core.CheckedConnection, ir *core.IR, cat core.ServiceCatalogue, registry providers.Registry, names map[string]string) []PrivateWay {
	resources := endpointResources(registry, cat)
	out := []PrivateWay{}
	for _, c := range calls {
		way := c.Network.ServiceWay
		called, _ := irNode(ir, way.Service)
		s, address := addressOf(cat, called.Service.ID)
		if len(kindsOf(s, address, resources[s.Provider])) == 0 {
			continue
		}
		w := PrivateWay{EdgeID: c.EdgeID, Service: s.ID, Name: providers.ShortName(s.Name), Through: way.Through}
		caller := names[way.Caller]
		private := !slices.ContainsFunc(way.Through, func(id string) bool { return !isEndpoint(ir, id) })
		switch {
		case len(way.Through) > 0 && private:
			w.State, w.Says = PrivateWayInUse, "Calls from "+caller+" to "+w.Name+" go through the "+throughWords(address, namesOf(names, way.Through))+"."
		case len(way.Through) > 0:
			w.State, w.Says = PrivateWayGateway, "Calls from "+caller+" to "+w.Name+" go out through "+inWords(namesOf(names, way.Through))+"."
		case way.Answer == core.NetworkBlocked && (way.Step == "route_selection" || way.Step == "public_address"):
			w.State, w.Says = PrivateWayNone, caller+" has no way out to "+w.Name+"."
		case way.Answer == core.NetworkCouldNotCheck:
			w.State, w.Says = PrivateWayNotKnown, "How calls from "+caller+" get to "+w.Name+" is not known yet."
		default:
			continue // a rule stops it, and an endpoint does not change that
		}
		out = append(out, w)
	}
	slices.SortStableFunc(out, func(a, b PrivateWay) int { return strings.Compare(a.EdgeID, b.EdgeID) })
	return out
}

// drawnEndpoints says what each private endpoint of the design is for, and what is still missing.
func drawnEndpoints(calls []core.CheckedConnection, ir *core.IR, cat core.ServiceCatalogue, names map[string]string) []DrawnEndpoint {
	out := []DrawnEndpoint{}
	for _, n := range ir.Nodes {
		facts, ok := n.RawAttributes[core.ServiceEndpointAttr].(map[string]any)
		if !ok {
			continue
		}
		e := DrawnEndpoint{NodeID: n.ID, UsedBy: []string{}}
		e.Name, _ = facts["service"].(string)
		var address *core.ServiceAddress
		for _, id := range cat.IDs() {
			s, a := addressOf(cat, id)
			if a != nil && e.Name != "" && slices.ContainsFunc(a.Names, func(name core.ServiceAddressName) bool { return name.Name == e.Name }) {
				e.Service, address = s.ID, a
				break
			}
		}
		if kind, _ := facts["kind"].(string); kind == core.EndpointKindRoute || kind == core.EndpointKindAddress {
			e.Kind = kind
		}
		if address != nil {
			e.KindName = map[string]string{core.EndpointKindRoute: address.Endpoint.Route.Called, core.EndpointKindAddress: address.Endpoint.Address.Called}[e.Kind]
		}
		for _, c := range calls {
			if way := c.Network.ServiceWay; slices.Contains(way.Through, n.ID) && !slices.Contains(e.UsedBy, way.Caller) {
				e.UsedBy = append(e.UsedBy, way.Caller)
			}
		}
		slices.Sort(e.UsedBy)
		if len(core.UnresolvedInputs(n, core.AffectsResourcePolicy)) > 0 {
			e.PolicyProblem = "This is not a policy in JSON, so Preflight cannot check what it lets through."
		}
		e.sayState(endpointFacts{node: n, ir: ir, cat: cat, address: address, calls: calls, names: names})
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(a, b DrawnEndpoint) int { return strings.Compare(a.NodeID, b.NodeID) })
	return out
}

// throughWords names one endpoint or several. Their own names may have commas in them.
func throughWords(a *core.ServiceAddress, names []string) string {
	if len(names) == 1 {
		return endpointWord(a) + " (" + names[0] + ")"
	}
	return endpointWord(a) + "s: " + strings.Join(names, "; ")
}

func endpointWord(a *core.ServiceAddress) string {
	return cmp.Or(a.Endpoint.Called, "private endpoint")
}

func irNode(ir *core.IR, id string) (core.Node, bool) {
	i := slices.IndexFunc(ir.Nodes, func(n core.Node) bool { return n.ID == id })
	if i < 0 {
		return core.Node{}, false
	}
	return ir.Nodes[i], true
}

func isEndpoint(ir *core.IR, id string) bool {
	n, _ := irNode(ir, id)
	return n.RawAttributes["network_role"] == core.NetworkRoleServiceEndpoint
}

// labelsOnDrawing gives each component the name that stands on its card. These sentences are shown as they are, so an ID
// is never a name in them.
func labelsOnDrawing(canvas core.CanvasDocument) map[string]string {
	labels := map[string]string{}
	for _, n := range canvas.Nodes {
		labels[n.ID] = cmp.Or(strings.TrimSpace(n.Label), "a part without a name")
	}
	return labels
}

func namesOf(names map[string]string, ids []string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = cmp.Or(names[id], id)
	}
	return out
}

// inWords joins things the way a sentence lists them.
func inWords(things []string) string {
	if len(things) < 2 {
		return strings.Join(things, "")
	}
	return strings.Join(things[:len(things)-1], ", ") + " and " + things[len(things)-1]
}

// addEndpointFacts puts both lists into the answer about a design that is being drawn.
func addEndpointFacts(resp *DeriveResponse, canvas core.CanvasDocument, ir *core.IR, cat core.ServiceCatalogue, registry providers.Registry) {
	calls, names := core.CallsToServices(ir, cat), labelsOnDrawing(canvas)
	resp.PrivateWays, resp.Endpoints = privateWays(calls, ir, cat, registry, names), drawnEndpoints(calls, ir, cat, names)
}

// ListEndpointServicesHandler serves GET /catalog/endpoints.
func ListEndpointServicesHandler() http.HandlerFunc {
	return catalogHandler(func(registry providers.Registry, cat core.ServiceCatalogue) any {
		return EndpointServices(registry, cat)
	})
}

func catalogEndpointsAPI() map[string]any {
	return map[string]any{"get": map[string]any{
		"summary": "The services that have a private endpoint",
		"description": "Every service a design can reach without the internet, by name, with the kinds of endpoint it has. The first kind is the one Preflight takes when nobody chooses, and says why in words, with the provider's pages: " +
			"route is a route in the route tables of the design's subnets, address is an address in the subnets with a security group.",
		"responses": map[string]any{"200": jsonAnswer("The services", reflectSchema([]EndpointService{}))},
	}}
}
