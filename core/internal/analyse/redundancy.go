// NAT gateway redundancy: does each subnet that reaches the internet through a NAT gateway use one in its own
// availability zone?
//
// Amazon VPC User Guide, "NAT gateway basics": "If you have resources in multiple Availability Zones and they
// share one NAT gateway, and if the NAT gateway's Availability Zone is down, resources in the other
// Availability Zones lose internet access. To improve resiliency, create a NAT gateway in each Availability
// Zone, and configure your routing to ensure that resources use the NAT gateway in the same Availability Zone."
// (docs.aws.amazon.com/vpc/latest/userguide/nat-gateway-basics.html, fetched 2026-12-25)
//
// This detects golden/aws-broken's defect 1 (network.tf: one NAT gateway serves subnets in three zones) as a
// ComplianceStatus-shaped finding a delta can rank (PC-28).
//
// Same package rule as everywhere else here: no dependency on preflight/core.
package analyse

import (
	"fmt"
	"strings"
)

// NATUse is one subnet whose internet traffic leaves through a NAT gateway.
type NATUse struct {
	Subnet, SubnetZone   string
	Gateway, GatewayZone string // GatewayZone is "" for a gateway that runs in every zone
}

// NATGatewayRedundancyCheck is satisfied when every use stays in its own zone and unsatisfied when one does
// not. unknown says what could not be worked out: it leaves the answer open unless a use is already known to
// cross zones. uses must be in a stable order.
func NATGatewayRedundancyCheck(uses []NATUse, unknown []string) (status string, rationale string) {
	var crossing []string
	for _, u := range uses {
		if u.GatewayZone != "" && u.GatewayZone != u.SubnetZone {
			crossing = append(crossing, fmt.Sprintf("%s (%s) uses %s in %s", u.Subnet, u.SubnetZone, u.Gateway, u.GatewayZone))
		}
	}
	switch {
	case len(crossing) > 0:
		return "unsatisfied", "losing one availability zone also cuts off internet access for subnets in another: " + strings.Join(crossing, "; ") +
			". Put a NAT gateway in each zone and route each subnet to the one in its own zone"
	case len(unknown) > 0:
		return "not_assessable", "whether each subnet uses a NAT gateway in its own zone could not be worked out: " + strings.Join(unknown, "; ")
	case len(uses) == 0:
		return "not_assessable", "no subnet in this design sends its internet traffic through a NAT gateway, so there is nothing to check"
	}
	return "satisfied", fmt.Sprintf("losing one availability zone does not cut off internet access for subnets in another: the %d subnet(s) that use a NAT gateway each use one in their own zone", len(uses))
}
