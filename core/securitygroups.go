// This file is PC-112's final core-level wrapper: real IR nodes (their own
// RawAttributes["security_group_rules"], populated by ingest/securitygroups.go) ->
// core/internal/analyse's real SGRule/SGProfile/EvaluateConnection engine — the same
// "internal/analyse stays pure and provider-agnostic; core/ resolves real IR data into
// it" split PC-111's routing.go already established.
package core

import "preflight/core/internal/analyse"

// SGRule and SGProfile are core's public mirrors of the internal engine's own types —
// I1 (core/internal/* is compiler-enforced private) means the internal shapes aren't
// visible to a caller like tests/aws-conformance/networking, which needs to construct
// profiles directly to exercise the engine as conformance tests.
type SGRule = analyse.SGRule
type SGProfile = analyse.SGProfile
type SGDecision = analyse.SGDecision

// EvaluateConnection is the public entry point to PC-112's real, stateful SG
// evaluation — see core/internal/analyse/securitygroup2.go's own doc comment for the
// full AWS citation and design reasoning.
func EvaluateConnection(initiator, responder SGProfile, initiatorCIDR, responderCIDR, protocol string, port int) (allowed bool, initiatorDecision, responderDecision SGDecision) {
	return analyse.EvaluateConnection(initiator, responder, initiatorCIDR, responderCIDR, protocol, port)
}

// SecurityGroupProfile builds a real SGProfile for one resource from its own attached
// security groups' RawAttributes["security_group_rules"] (ingest/securitygroups.go's
// own output shape) — the SG IDs a resource is attached to are found via its own
// depends_on edges to nodes carrying that key, the same structural-lookup discipline
// core/routing.go's EffectiveRouteTableID already established (a node's ROLE is found
// by what it structurally IS in the graph, never by a provider-specific ID check).
func SecurityGroupProfile(nodes []Node, edges []Edge, resourceID string) SGProfile {
	var sgIDs []string
	var unresolved []string
	if self, ok := nodeIn(nodes, resourceID); ok {
		for _, u := range UnresolvedInputs(self, AffectsSecurityGroups) {
			unresolved = append(unresolved, resourceID+": "+u)
		}
	}
	for e := range outgoing(edges, EdgeTypeDependsOn, resourceID) {
		if n, ok := nodeIn(nodes, e.To); ok {
			_, hasRules := n.RawAttributes["security_group_rules"]
			if hasRules || len(UnresolvedInputs(n, AffectsSGRules)) > 0 {
				sgIDs = append(sgIDs, n.ID)
			}
		}
	}

	profile := SGProfile{SGIDs: sgIDs, Unresolved: unresolved}
	for _, sgID := range sgIDs {
		node, _ := nodeIn(nodes, sgID)
		rules, problems := readSGRules(node.RawAttributes["security_group_rules"])
		profile.Rules = append(profile.Rules, rules...)
		// What could not be read in the files is the reason, not what the rule then lacks.
		if unread := UnresolvedInputs(node, AffectsSGRules); len(unread) > 0 {
			problems = unread
		}
		for _, p := range problems {
			profile.Unresolved = append(profile.Unresolved, sgID+": "+p)
		}
	}
	return profile
}
