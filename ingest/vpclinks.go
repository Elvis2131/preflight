// This file records what may join a VPC to another network. None of it is modelled as a node or an edge,
// but leaving it out silently would make two connected VPCs look isolated, and isolation is a deny.
package ingest

import (
	"slices"

	"preflight/core"
	"preflight/providers"
)

// vpcLinkResource says which attributes of a resource type name the VPC(s) it joins.
type vpcLinkResource struct {
	attrs []string
	// hub: it leads only to other networks joined to a hub as well (a transit gateway, a VPN).
	hub bool
}

var vpcLinkResources = map[string]vpcLinkResource{
	"aws_vpc_peering_connection":                     {attrs: []string{"vpc_id", "peer_vpc_id"}},
	"aws_vpc_endpoint":                               {attrs: []string{"vpc_id"}},
	"aws_vpclattice_service_network_vpc_association": {attrs: []string{"vpc_identifier"}},
	"aws_ec2_transit_gateway_vpc_attachment":         {attrs: []string{"vpc_id"}, hub: true},
	"aws_networkmanager_vpc_attachment":              {attrs: []string{"vpc_arn"}, hub: true},
	"aws_vpn_gateway":                                {attrs: []string{"vpc_id"}, hub: true},
	"aws_vpn_gateway_attachment":                     {attrs: []string{"vpc_id"}, hub: true},
}

// stampVPCLinks records each of them on the VPCs it joins. One whose VPC cannot be read may join any VPC
// in the bundle, so it is recorded on all of them; one that names only a VPC outside the bundle is not.
func stampVPCLinks(nodes []core.Node, parsed []ParsedResource, byKey map[string]ParsedResource, reg providers.Registry) {
	vpcs := map[string]int{}
	var all []string
	for i, n := range nodes {
		if n.RawAttributes["network_role"] == "vpc" {
			vpcs[n.ID] = i
			all = append(all, n.ID)
		}
	}
	s := newUnresolvedStamper(nodes, byKey, reg)
	add := func(vpc string, link map[string]any) {
		attrs := nodes[vpcs[vpc]].RawAttributes
		cur, _ := attrs[core.UnmodelledLinksAttr].([]map[string]any)
		attrs[core.UnmodelledLinksAttr] = append(cur, link)
	}
	for _, r := range parsed {
		kind, ok := vpcLinkResources[r.Type]
		if !ok || (r.Type == "aws_vpc_endpoint" && isGatewayEndpoint(r)) {
			continue
		}
		var joined []string
		unread := false
		for _, attr := range kind.attrs {
			info, declared := r.AttrInfo[attr]
			switch {
			case !declared || info.Shape == ShapeLiteral:
			case s.relationshipProblem(info) != "" || len(info.Refs) != 1 || !slices.Contains(all, info.Refs[0].Key()):
				unread = true
			default:
				joined = append(joined, info.Refs[0].Key())
			}
		}
		link := func(peer string) map[string]any {
			l := map[string]any{"resource": r.Key()}
			if peer != "" {
				l["peer"] = peer
			}
			if kind.hub {
				l["hub"] = true
			}
			return l
		}
		switch {
		case unread && len(joined) == 0:
			for _, v := range all {
				add(v, link(""))
			}
		case len(joined) == 2:
			add(joined[0], link(joined[1]))
			add(joined[1], link(joined[0]))
		case len(joined) == 1 && (unread || len(kind.attrs) == 1):
			add(joined[0], link(""))
		}
	}
}

// isGatewayEndpoint: a gateway endpoint serves only S3 and DynamoDB (AWS PrivateLink Guide, "Gateway
// endpoints"), so it joins no VPCs. It is also the default type (Amazon EC2 API Reference,
// CreateVpcEndpoint, checked 2026-12-25: "VpcEndpointType ... Default: Gateway").
func isGatewayEndpoint(r ParsedResource) bool {
	_, declared := r.AttrInfo["vpc_endpoint_type"]
	return !declared || r.Attributes["vpc_endpoint_type"] == "Gateway"
}
