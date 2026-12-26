package core

import "net/netip"

// NetworkFacts is what a provider says about the network of a design, as plain values: the rules in this package are
// about ranges, zones and parts, and the numbers, names and pages come from providers/.
type NetworkFacts struct {
	// Provider is what people call the provider.
	Provider string
	Regions  []Region
	// RegionSource is the page that lists the regions.
	RegionSource ConnectionEvidence
	// Parts says what a service is in a network, by service id. A service that is not in it is no part of one.
	Parts map[string]NetworkPart
	// NetworkSize and SubnetSize are the ranges the provider takes.
	NetworkSize, SubnetSize RangeLimits
	// Refused are the ranges no network can have, and Avoided those the provider advises against. Nobody is offered either.
	Refused, Avoided []netip.Prefix
	// KeptAddresses is how many addresses of each subnet the provider keeps for itself.
	KeptAddresses int
	// Places say where a service stands, the first one that fits counts.
	Places []NetworkPlace
	// InOneNetwork are the services whose subnets all have to be in one network.
	InOneNetwork []OneNetworkRule
	// Rules are the provider's own words for what a problem is about, by the key a problem asks for.
	Rules map[string]ConnectionEvidence
}

// NetworkTier is a row of subnets with the same way out.
type NetworkTier string

const (
	TierPublic  NetworkTier = "public"  // with a route to an internet gateway
	TierPrivate NetworkTier = "private" // with none
	TierData    NetworkTier = "data"    // private, and best with no way out at all
)

// NetworkPlace is where one service stands in a network.
type NetworkPlace struct {
	Service string
	// When are the settings this is about. None means it always holds.
	When map[string]string
	Tier NetworkTier
	// Everywhere: it stands in a subnet of every zone, and not in the one where it is put.
	Everywhere bool
	// Zones is in how many zones its subnets have to be, and OnePerZone that it takes one subnet in each.
	Zones      int
	OnePerZone bool
	// Needed: it cannot run outside a subnet.
	Needed bool
	// ZonesRule and NeededRule are the pages for the two, empty when there is nothing to show.
	ZonesRule, NeededRule ConnectionEvidence
}

// OneNetworkRule says that all the subnets of a service have to be in one network.
type OneNetworkRule struct {
	Service string
	// When are the settings this is about. None means it always holds.
	When map[string]string
	Rule ConnectionEvidence
}

// place is where a drawn service stands, if the provider's facts say so.
func (f NetworkFacts) place(n CanvasNode) (NetworkPlace, bool) {
	for _, p := range f.Places {
		if p.Service == n.ServiceID && n.is(p.When) {
			return p, true
		}
	}
	return NetworkPlace{}, false
}

// oneNetwork is the page that says all the subnets of a drawn service have to be in one network, if there is one.
func (f NetworkFacts) oneNetwork(n CanvasNode) (ConnectionEvidence, bool) {
	for _, r := range f.InOneNetwork {
		if r.Service == n.ServiceID && n.is(r.When) {
			return r.Rule, true
		}
	}
	return ConnectionEvidence{}, false
}

// is reports whether a part has all of these settings.
func (n CanvasNode) is(settings map[string]string) bool {
	for key, value := range settings {
		if n.Sizing[key] != value && n.ServiceSettings[key] != value {
			return false
		}
	}
	return true
}

// NetworkPart is what a service is in a network.
type NetworkPart string

const (
	PartNetwork         NetworkPart = "network"
	PartSubnet          NetworkPart = "subnet"
	PartRouteTable      NetworkPart = "route_table"
	PartInternetGateway NetworkPart = "internet_gateway"
	PartAddressGateway  NetworkPart = "address_gateway" // lends its public address to what has none
	PartSecurityGroup   NetworkPart = "security_group"
	PartNetworkACL      NetworkPart = "network_acl"
	PartNetworkHub      NetworkPart = "network_hub" // joins any number of networks
)

// RangeLimits are the shortest and the longest prefix a range may have: 16 is larger than 28.
type RangeLimits struct{ Largest, Smallest int }

// Region is one region of a provider, with the zones to choose from in it.
type Region struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Zones []string `json:"zones"`
	// ZonesNote says what the provider does not say about these zones. Empty when it names them.
	ZonesNote string `json:"zones_note"`
}

// NetworkRange is the range of addresses a project uses in one region.
type NetworkRange struct {
	Region string `json:"region" yaml:"region" validate:"required" jsonschema:"required,minLength=1"`
	CIDR   string `json:"cidr" yaml:"cidr" validate:"required" jsonschema:"required,minLength=1,description=The range its networks are taken from, such as 10.0.0.0/12."`
}

func (f NetworkFacts) region(id string) (Region, bool) {
	for _, r := range f.Regions {
		if r.ID == id {
			return r, true
		}
	}
	return Region{}, false
}

// serviceOf is the service id that is a part of this kind, or "" when the provider has none.
func (f NetworkFacts) serviceOf(part NetworkPart) string {
	found := ""
	for id, p := range f.Parts { // the last id, so that the order of the map plays no part
		if p == part && id > found {
			found = id
		}
	}
	return found
}
