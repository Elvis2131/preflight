package core

import (
	"slices"

	"preflight/core/internal/analyse"
)

const natRedundancyTitle = "NAT gateway redundancy across availability zones"

// natGatewayRedundancy answers whether losing one zone cuts off internet access for subnets in another, from
// the routes and the placement the design declares. subnets are those that use a NAT gateway.
func natGatewayRedundancy(ir *IR, prov Provenance) (result ComplianceResult, rationale string, subnets []string) {
	var uses []analyse.NATUse
	var unknown []string
	p := placementOf(ir)
	for _, subnet := range sortedKeys(p.zoneOf) {
		gateways, problem := natGatewaysOf(ir, subnet)
		if problem != "" {
			unknown = append(unknown, problem)
		}
		if len(gateways) == 0 {
			continue
		}
		subnets = append(subnets, subnet)
		if p.zoneOf[subnet] == "" {
			unknown = append(unknown, p.noZone(subnet))
			continue
		}
		for _, gateway := range gateways {
			if declaredInCopies(ir, gateway) {
				unknown = append(unknown, gateway+" is declared with count or for_each, so whether the design creates it is not known")
				continue
			}
			use := analyse.NATUse{Subnet: subnet, SubnetZone: p.zoneOf[subnet], Gateway: gateway}
			if n, ok := findNode(ir, gateway); !ok || n.RawAttributes[ZoneSpreadAttr] != ZoneSpreadRegional {
				if use.GatewayZone, problem = p.onlyZone(gateway); problem != "" {
					unknown = append(unknown, problem)
					continue
				}
			}
			uses = append(uses, use)
		}
	}
	status, rationale := analyse.NATGatewayRedundancyCheck(uses, unknown)
	return ComplianceResult{Status: ComplianceStatus(status), Provenance: prov}, rationale, subnets
}

// natGatewaysOf returns the NAT gateways a subnet's internet traffic leaves through, in ID order, and why there may
// be others. A route to part of the internet counts: that part is lost with its gateway. A subnet the design gives
// no route table uses none that the design shows.
func natGatewaysOf(ir *IR, subnetID string) (gateways []string, unknown string) {
	tableID, unknown := subnetRouteTable(ir, subnetID)
	if unknown != "" {
		if hasNoStatedRouteTable(ir, subnetID) {
			return nil, ""
		}
		return nil, unknown
	}
	if _, unmodelled := defaultRoute(ir, tableID); unmodelled != nil {
		unknown = unmodelled.mayCover(tableID, "the internet traffic of "+subnetID)
	}
	for _, r := range tableRoutes(ir, tableID) {
		if !r.modelled || r.kind != "nat_gateway" || r.dest.Addr().IsPrivate() || slices.Contains(gateways, r.target) {
			continue
		}
		n, _ := findNode(ir, r.target)
		private, unread := noInternetAccess(n)
		if unread != "" {
			unknown = unread
		}
		if private == "" {
			gateways = append(gateways, r.target)
		}
	}
	slices.Sort(gateways)
	return gateways, unknown
}

// hasNoStatedRouteTable reports that the design neither associates the subnet with a route table nor declares
// a main one.
func hasNoStatedRouteTable(ir *IR, subnetID string) bool {
	if n, ok := findNode(ir, subnetID); !ok || len(UnresolvedInputs(n, AffectsRouting)) > 0 || hasExplicitRouteTableAssociation(ir, subnetID) {
		return false
	}
	return !slices.ContainsFunc(ir.Nodes, func(n Node) bool { return n.RawAttributes["main_route_table"] == true })
}
