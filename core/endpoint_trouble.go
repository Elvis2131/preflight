package core

import (
	"cmp"
	"slices"
)

// EndpointTrouble is what is wrong with a private endpoint whoever calls it: the provider does not make it as it is
// drawn, or no call finds it. Of are the other components it is about.
type EndpointTrouble struct {
	Kind EndpointTroubleKind
	Of   []string
}

type EndpointTroubleKind string

const (
	// The first three the provider does not make as they are drawn.
	TroubleOtherNetwork EndpointTroubleKind = "other_network" // Of: a route table of another VPC
	TroubleOneZone      EndpointTroubleKind = "one_zone"      // Of: two subnets of one zone
	TroubleSameCalls    EndpointTroubleKind = "same_calls"    // Of: the endpoint that is there for the same calls
	TroubleNames        EndpointTroubleKind = "names"         // Of: the VPC in which names do not lead to it
	TroubleNothing      EndpointTroubleKind = "nothing"       // its policy lets nothing through
)

// TroubleOfEndpoint finds the first trouble of a private endpoint. It is empty when there is none, and when a part that
// decides could not be read: the call that goes through the endpoint says so.
func TroubleOfEndpoint(ir *IR, id string) EndpointTrouble {
	e := endpointOf(ir, id)
	if e.service == "" || len(UnresolvedInputs(e.node, AffectsServiceEndpoint)) > 0 {
		return EndpointTrouble{}
	}
	if t := e.refusal(ir); t.Kind != "" {
		return t
	}
	for _, n := range ir.Nodes {
		other := endpointOf(ir, n.ID)
		if n.ID != id && other.takesTheSameCalls(e) && other.refusal(ir).Kind == "" {
			return EndpointTrouble{Kind: TroubleSameCalls, Of: []string{n.ID}}
		}
	}
	if names := namesIn(ir, e.vpc, true); e.vpc != "" && (e.usualName || e.kind == EndpointKindRoute) && cmp.Or(names.trouble, names.unstated) != "" {
		return EndpointTrouble{Kind: TroubleNames, Of: []string{e.vpc}}
	}
	if p := e.node.IAMResourcePolicy; p != nil && PolicyLetsNothingThrough(*p) {
		return EndpointTrouble{Kind: TroubleNothing}
	}
	return EndpointTrouble{}
}

// drawnEndpoint is what decides whether two endpoints can both be there.
type drawnEndpoint struct {
	node          Node
	service, kind string
	vpc           string
	tables        []string
	usualName     bool
}

func endpointOf(ir *IR, id string) drawnEndpoint {
	e := drawnEndpoint{}
	e.node, _ = findNode(ir, id)
	facts, _ := e.node.RawAttributes[ServiceEndpointAttr].(map[string]any)
	e.service, _ = facts["service"].(string)
	e.kind, _ = facts["kind"].(string)
	e.usualName = facts["usual_name"] == "yes"
	e.vpc, _ = endpointVPC(ir, id)
	for edge := range outgoing(ir.Edges, EdgeTypeDependsOn, id) {
		if to, ok := findNode(ir, edge.To); ok && to.RawAttributes["network_role"] == "route_table" && edge.Resolution == ResolutionKnown {
			e.tables = append(e.tables, edge.To)
		}
	}
	slices.Sort(e.tables)
	return e
}

// refusal is why the provider does not make this endpoint, whatever else there is.
func (e drawnEndpoint) refusal(ir *IR) EndpointTrouble {
	switch e.kind {
	case EndpointKindRoute:
		for _, t := range e.tables {
			if vpc, known := routeTableVPC(ir, t); known && e.vpc != "" && vpc != e.vpc {
				return EndpointTrouble{Kind: TroubleOtherNetwork, Of: []string{t}}
			}
		}
	case EndpointKindAddress:
		if twice := subnetsInOneZone(ir, e.node.ID); twice != nil {
			return EndpointTrouble{Kind: TroubleOneZone, Of: twice}
		}
	}
	return EndpointTrouble{}
}

// takesTheSameCalls: a route table takes one endpoint for a service, and a VPC has each usual name once.
func (e drawnEndpoint) takesTheSameCalls(o drawnEndpoint) bool {
	if e.service == "" || e.service != o.service || e.kind != o.kind || len(UnresolvedInputs(e.node, AffectsServiceEndpoint)) > 0 {
		return false
	}
	if e.kind == EndpointKindRoute {
		return slices.ContainsFunc(e.tables, func(t string) bool { return slices.Contains(o.tables, t) })
	}
	return e.kind == EndpointKindAddress && e.usualName && o.usualName && e.vpc != "" && e.vpc == o.vpc
}

// subnetsInOneZone is the first two subnets of a component that say they are in the same zone, or nil.
func subnetsInOneZone(ir *IR, id string) []string {
	subnets, _ := placedSubnets(ir, id)
	in := map[string]string{}
	for _, s := range subnets {
		zone := zoneOf(ir, s)
		if other := in[zone]; zone != "" && other != "" {
			return []string{other, s}
		}
		in[zone] = s
	}
	return nil
}

func zoneOf(ir *IR, subnetID string) string {
	n, _ := findNode(ir, subnetID)
	zone, _ := n.RawAttributes["availability_zone"].(string)
	return zone
}
