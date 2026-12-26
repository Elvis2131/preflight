package core

// PC-138/PC-139: server-side validation of canvas-authored network controls (route
// tables and NACLs). Like placement, the browser may highlight a problem but the server
// decides. Violations reuse PlacementViolation (rule, resource, message, source).
//
// What is checked is engine scope, plain well-formedness, and the one AWS-documented
// limit on a NACL rule number (1-32766, cited from the EC2 API reference — the VPC user
// guide page states the evaluation order but no range, which is why this was first left
// unenforced; PC-113's decision comment supersedes that).

import (
	"fmt"
	"net/netip"
	"sort"
)

const (
	NetCtlRouteTarget = "NETCTL-ROUTE-TARGET"
	NetCtlRouteCIDR   = "NETCTL-ROUTE-CIDR"
	NetCtlNACLCIDR    = "NETCTL-NACL-CIDR"
	NetCtlNACLRange   = "NETCTL-NACL-RANGE"

	// NACLRuleNumberMin/Max are the authorable rule numbers, from AWS's own EC2 API
	// reference for CreateNetworkAclEntry: "Positive integer from 1 to 32766. The range
	// 32767 to 65535 is reserved for internal use." The catch-all deny lives in that
	// reserved range and is ENGINE-OWNED (NACLCatchAll): it can be neither authored nor
	// deleted, so it is outside what any canvas document may carry.
	NACLRuleNumberMin = 1
	NACLRuleNumberMax = 32766
	naclRangeSource   = "https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_CreateNetworkAclEntry.html"

	engineScopeSource = "preflight: engine scope (PC-111 models only internet-gateway and NAT-gateway route targets)"
)

// routeTargetKind maps a route target node's service to the target_kind Terraform ingest
// stamps on a routes_to edge. ok is false for any target this engine does not model.
func routeTargetKind(serviceID string) (string, bool) {
	switch serviceID {
	case "aws_internet_gateway":
		return "internet_gateway", true
	case "aws_nat_gateway":
		return "nat_gateway", true
	}
	return "", false
}

// RouteTargetKind is the exported form, for ingest.
func RouteTargetKind(serviceID string) (string, bool) { return routeTargetKind(serviceID) }

// ValidateCanvasNetworkControls returns every problem with the routes and NACL rules in
// doc, sorted by rule then resource (NFR-1), or nil.
func ValidateCanvasNetworkControls(doc CanvasDocument) []PlacementViolation {
	byID := make(map[string]CanvasNode, len(doc.Nodes))
	for _, n := range doc.Nodes {
		byID[n.ID] = n
	}
	var out []PlacementViolation
	add := func(rule, id, msg, src string) {
		out = append(out, PlacementViolation{Rule: rule, ResourceID: id, Message: msg, Source: src})
	}
	for _, n := range doc.Nodes {
		for i, r := range n.Routes {
			if _, err := netip.ParsePrefix(r.DestinationCIDR); err != nil {
				add(NetCtlRouteCIDR, n.ID, fmt.Sprintf("route %d has the destination %q, which is not a range of addresses such as 0.0.0.0/0", i+1, r.DestinationCIDR), "well-formedness")
			}
			target, ok := byID[r.Target]
			if !ok {
				msg := fmt.Sprintf("route %d goes to %q, which is not in this design", i+1, r.Target)
				if r.Target == "" {
					msg = fmt.Sprintf("route %d does not say which gateway it goes to", i+1)
				}
				add(NetCtlRouteTarget, n.ID, msg, engineScopeSource)
				continue
			}
			if _, supported := routeTargetKind(target.ServiceID); !supported {
				add(NetCtlRouteTarget, n.ID, fmt.Sprintf("route %d goes to %q, and Preflight can only follow a route to an internet gateway or a NAT gateway", i+1, r.Target), engineScopeSource)
			}
		}
		for i, r := range n.NACLRules {
			if r.Number < NACLRuleNumberMin || r.Number > NACLRuleNumberMax {
				add(NetCtlNACLRange, n.ID, fmt.Sprintf("network ACL rule %d has the number %d, and a rule number is from %d to %d", i+1, r.Number, NACLRuleNumberMin, NACLRuleNumberMax), naclRangeSource)
			}
			if _, err := netip.ParsePrefix(r.CIDRBlock); err != nil {
				add(NetCtlNACLCIDR, n.ID, fmt.Sprintf("network ACL rule %d (number %d) has the IP range %q, which is not one such as 0.0.0.0/0", i+1, r.Number, r.CIDRBlock), "well-formedness")
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Rule != out[j].Rule {
			return out[i].Rule < out[j].Rule
		}
		return out[i].ResourceID < out[j].ResourceID
	})
	return out
}
