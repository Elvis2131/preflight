package core

import (
	"fmt"
	"strings"
)

// StarterNetwork is a network to begin with: public and private subnets in two or three zones, and database subnets if
// asked for, with their routes, gateways and one security group for each kind of service. Nothing in it is a problem.
type StarterNetwork struct {
	Region string `json:"region"`
	// Range is the project's range. The network takes the first part of it.
	Range           string `json:"range"`
	Zones           int    `json:"zones" jsonschema:"enum=2,enum=3"`
	DatabaseSubnets bool   `json:"database_subnets"`
}

// starterNetworkID is the network, and starterGroups its security group for the services of each tier.
const starterNetworkID = "vpc"

var starterGroups = map[NetworkTier]string{TierPublic: "public-group", TierPrivate: "private-group", TierData: "database-group"}

// starterTier is one row of subnets.
type starterTier struct{ id, name string }

// Canvas draws it. It fails only for a region nobody knows or a range that cannot be used.
func (s StarterNetwork) Canvas(f NetworkFacts) (CanvasDocument, error) {
	region, ok := f.region(s.Region)
	if !ok {
		return CanvasDocument{}, fmt.Errorf("choose a region from the list: %q is not in it", s.Region)
	}
	if s.Zones < 2 || s.Zones > 3 || s.Zones > len(region.Zones) {
		return CanvasDocument{}, fmt.Errorf("choose 2 or 3 zones")
	}
	doc := CanvasDocument{Nodes: []CanvasNode{}, Edges: []CanvasEdge{}}
	workload := Workload{Regions: []string{s.Region}}
	if s.Range != "" {
		workload.NetworkRanges = []NetworkRange{{Region: s.Region, CIDR: s.Range}}
	}
	add := func(id, label string, part NetworkPart, set func(*CanvasNode)) {
		n := CanvasNode{ID: id, Type: NodeTypeNetworkBoundary, Label: label, Capability: map[string]string{}, ServiceID: f.serviceOf(part)}
		if set != nil {
			set(&n)
		}
		doc.Nodes = append(doc.Nodes, n)
	}
	join := func(t EdgeType, setting, from, to string) {
		doc.Edges = append(doc.Edges, CanvasEdge{ID: strings.Join([]string{"setting", setting, from, to}, ":"), Type: t, From: from, To: to})
	}

	const network, gateway = starterNetworkID, "internet-gateway"
	where := NextNetworkRange(f, doc, workload, s.Region)
	if where.CIDR == "" {
		return CanvasDocument{}, fmt.Errorf("%s", where.Says)
	}
	add(network, "VPC", PartNetwork, func(n *CanvasNode) { n.CIDRBlock = where.CIDR })
	add(gateway, "Internet gateway", PartInternetGateway, nil)
	join(EdgeTypeContainedIn, "internet_gateway", gateway, network)
	add("public-routes", "Public routes", PartRouteTable, func(n *CanvasNode) {
		n.Routes = []CanvasRoute{{DestinationCIDR: anyAddress, Target: gateway}}
	})

	tiers := []starterTier{{"public", "Public"}, {"private", "Private"}}
	if s.DatabaseSubnets {
		tiers = append(tiers, starterTier{"database", "Database"})
	}
	for _, tier := range tiers {
		for _, zone := range region.Zones[:s.Zones] {
			letter := strings.TrimPrefix(zone, s.Region)
			id := tier.id + "-" + letter
			next := NextSubnetRange(f, doc, workload, network, s.Region)
			if next.CIDR == "" {
				return CanvasDocument{}, fmt.Errorf("%s", next.Says)
			}
			add(id, tier.name+" "+strings.ToUpper(letter), PartSubnet, func(n *CanvasNode) { n.CIDRBlock, n.AvailabilityZone = next.CIDR, zone })
			join(EdgeTypeContainedIn, "vpc", id, network)
			switch tier.id {
			case "public":
				join(EdgeTypeDependsOn, "route_table", id, "public-routes")
				nat := "nat-gateway-" + letter
				add(nat, "NAT gateway "+strings.ToUpper(letter), PartAddressGateway, nil)
				join(EdgeTypeContainedIn, "subnets", nat, id)
				add("private-routes-"+letter, "Private routes "+strings.ToUpper(letter), PartRouteTable, func(n *CanvasNode) {
					n.Routes = []CanvasRoute{{DestinationCIDR: anyAddress, Target: nat}}
				})
			case "private":
				join(EdgeTypeDependsOn, "route_table", id, "private-routes-"+letter)
			}
		}
	}
	if s.DatabaseSubnets {
		add("database-routes", "Database routes", PartRouteTable, nil)
		for _, zone := range region.Zones[:s.Zones] {
			join(EdgeTypeDependsOn, "route_table", "database-"+strings.TrimPrefix(zone, s.Region), "database-routes")
		}
	}

	// Who calls whom: the internet calls the load balancers, those the servers, and those the databases.
	group := func(tier NetworkTier, label string, in ...CanvasSecurityGroupRule) {
		add(starterGroups[tier], label, PartSecurityGroup, func(n *CanvasNode) { n.SecurityGroupRules = append(in, everythingOut()) })
	}
	fromInternet := func(port int) CanvasSecurityGroupRule {
		return CanvasSecurityGroupRule{Direction: "ingress", Protocol: "tcp", FromPort: port, ToPort: port, CIDRBlocks: []string{anyAddress}}
	}
	fromTier := func(tier NetworkTier) CanvasSecurityGroupRule {
		return CanvasSecurityGroupRule{Direction: "ingress", Protocol: "tcp", ToPort: 65535, SourceSecurityGroup: starterGroups[tier]}
	}
	group(TierPublic, "Load balancer group", fromInternet(80), fromInternet(443))
	group(TierPrivate, "Server group", fromTier(TierPublic))
	group(TierData, "Database group", fromTier(TierPrivate))
	return doc, nil
}
