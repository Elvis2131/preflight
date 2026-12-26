// This file is PC-113's ingest-side half: real Terraform Network ACL rule data (both
// aws_network_acl's own inline ingress{}/egress{} blocks, and the standalone
// aws_network_acl_rule resource) merged into the owning NACL node's own
// RawAttributes, mirroring ingest/securitygroups.go's own approach exactly — same
// reasoning, same mechanism (ParsedResource.NestedBlocks, PC-111's own addition), no
// IR schema change needed.
package ingest

import (
	"fmt"
	"strings"

	"preflight/core"
	"preflight/providers"
)

// naclRuleAttrs are the real Terraform attribute names. aws_network_acl_rule's own
// "egress" is a bool (true=egress, false=ingress); its inline block counterpart is
// named by the block type itself ("ingress"/"egress"), matching security groups'
// own shape.
const (
	naclAttrRuleNumber = "rule_number"
	naclAttrProtocol   = "protocol"
	naclAttrFromPort   = "from_port"
	naclAttrToPort     = "to_port"
	naclAttrCIDRBlock  = "cidr_block"
	naclAttrRuleAction = "rule_action" // "allow" | "deny" — real Terraform attribute name, both shapes
	naclAttrEgress     = "egress"      // standalone aws_network_acl_rule's own bool attribute

	// The inline-block names (aws_network_acl / aws_default_network_acl ingress{} and egress{}).
	naclAttrInlineRuleNo = "rule_no"
	naclAttrInlineAction = "action"
)

// normalizeNACLRule builds one rule map. The two Terraform shapes name the same facts differently
// (provider docs, aws_network_acl and aws_network_acl_rule): an inline ingress{}/egress{} block uses
// rule_no and action; the standalone aws_network_acl_rule resource uses rule_number and rule_action.
// Reading the standalone names for both shapes (what this did until PC-158) ingested every inline rule
// with no number and no action.
func normalizeNACLRule(direction string, attrs map[string]any, inline bool) map[string]any {
	numberAttr, actionAttr := naclAttrRuleNumber, naclAttrRuleAction
	if inline {
		numberAttr, actionAttr = naclAttrInlineRuleNo, naclAttrInlineAction
	}
	rule := map[string]any{"direction": direction}
	if v, ok := attrs[numberAttr]; ok {
		rule["number"] = v
	}
	if v, ok := attrs[naclAttrProtocol]; ok {
		rule["protocol"] = v
	}
	if v, ok := attrs[naclAttrFromPort]; ok {
		rule["from_port"] = v
	}
	if v, ok := attrs[naclAttrToPort]; ok {
		rule["to_port"] = v
	}
	if v, ok := attrs[naclAttrCIDRBlock]; ok {
		rule["cidr"] = v
	}
	// Any other word leaves the action out, and core then says that the rule could not be read.
	switch action, _ := attrs[actionAttr].(string); strings.ToLower(action) {
	case "allow":
		rule["allow"] = true
	case "deny":
		rule["allow"] = false
	}
	return rule
}

// mergeNetworkACLRules mirrors mergeSecurityGroupRules exactly — walks every parsed
// resource, attaches real NACL rule data onto each aws_network_acl node's
// RawAttributes["nacl_rules"].
func mergeNetworkACLRules(nodes []core.Node, parsed []ParsedResource) {
	rulesByNACL := map[string][]map[string]any{}

	for _, r := range parsed {
		if r.Type == "aws_network_acl" || r.Type == "aws_default_network_acl" {
			// A NACL with no rule blocks is still a NACL carrying ZERO rules (a custom
			// NACL denies everything; AWS VPC User Guide, "Custom network ACLs"), which
			// is different from "no NACL known" — so the key is always present.
			if _, ok := rulesByNACL[r.Key()]; !ok {
				rulesByNACL[r.Key()] = []map[string]any{}
			}
			for _, direction := range []string{"ingress", "egress"} {
				for _, nb := range r.NestedBlocks[direction] {
					rulesByNACL[r.Key()] = append(rulesByNACL[r.Key()], normalizeNACLRule(direction, nb.Attributes, true))
				}
			}
			continue
		}
		if r.Type == "aws_network_acl_rule" {
			owner, ok := r.AttributeReferences["network_acl_id"]
			if !ok || len(owner) == 0 {
				continue
			}
			direction := "ingress"
			if strings.EqualFold(fmt.Sprint(r.Attributes[naclAttrEgress]), "true") { // Terraform also takes "true" as text
				direction = "egress"
			}
			rulesByNACL[owner[0].Key()] = append(rulesByNACL[owner[0].Key()], normalizeNACLRule(direction, r.Attributes, false))
		}
	}

	for i := range nodes {
		if rules, ok := rulesByNACL[nodes[i].ID]; ok {
			if nodes[i].RawAttributes == nil {
				nodes[i].RawAttributes = map[string]any{}
			}
			nodes[i].RawAttributes["nacl_rules"] = rules
		}
	}
	// PC-149: mark the VPC default NACL so core can find it for unassociated subnets.
	defaults := map[string]bool{}
	for _, r := range parsed {
		if r.Type == "aws_default_network_acl" {
			defaults[r.Key()] = true
		}
	}
	for i := range nodes {
		if defaults[nodes[i].ID] {
			if nodes[i].RawAttributes == nil {
				nodes[i].RawAttributes = map[string]any{}
			}
			nodes[i].RawAttributes["default_nacl"] = true
		}
	}
}

// buildNACLAssociationEdges turns an aws_network_acl's inline subnet_ids into the subnet -> NACL
// depends_on edge core reads (the same shape aws_network_acl_association produces). Without it the generic
// reference walker produced a contained_in edge FROM the NACL TO each subnet, the association was never
// recognised, and a subnet then resolved to the assumed allow-all default NACL: a NACL that denies everything
// read as allowing everything (PC-158). The refs are marked owned so the walker does not also emit that edge.
func buildNACLAssociationEdges(parsed []ParsedResource, byKey map[string]ParsedResource, registry providers.Registry) ([]core.Edge, map[string]bool) {
	var edges []core.Edge
	owned := map[string]bool{}
	for _, r := range parsed {
		if r.Type != "aws_network_acl" {
			continue
		}
		info, declared := r.AttrInfo["subnet_ids"]
		if !declared || info.Shape != ShapeRefs {
			continue // unreadable or literal ids: recorded by stampNACL, not turned into edges
		}
		for _, ref := range info.Refs {
			if !nodeWillExist(ref, byKey, registry) {
				continue
			}
			edges = append(edges, core.Edge{
				ID:         fmt.Sprintf("%s-subnet-association->%s", ref.Key(), r.Key()),
				Type:       core.EdgeTypeDependsOn,
				From:       ref.Key(),
				To:         r.Key(),
				Resolution: core.ResolutionKnown,
				Provenance: core.NewProvenance(core.KindStated, sourceRef(r)),
			})
			owned[r.Key()+"\x00"+ref.Key()] = true
		}
	}
	return edges, owned
}

// stampCanvasNACLsWithoutRules records that nobody has written rules for a network ACL on the canvas yet, so what it lets
// through is not known. Without that a subnet with such an ACL read as one with none, which has AWS's default ACL and lets
// everything through. A default network ACL without rules is AWS's own, and stays that (PC-153).
func stampCanvasNACLsWithoutRules(nodes []core.Node, doc core.CanvasDocument) {
	s := newUnresolvedStamper(nodes, nil, nil)
	for _, n := range doc.Nodes {
		if n.ServiceID == "aws_network_acl" && len(n.NACLRules) == 0 {
			s.add(n.ID, core.AffectsNACL, "it has no rules in the design yet")
		}
	}
}
