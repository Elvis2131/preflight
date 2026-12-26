// This file is PC-112's ingest-side half: real Terraform Security Group rule data
// (both aws_security_group's own inline ingress{}/egress{} blocks, repeated correctly
// via ParsedResource.NestedBlocks — PC-111's own mechanism, reused here — and the
// standalone aws_security_group_rule resource) merged into the owning SG node's own
// RawAttributes, as a list of normalized rule maps under "security_group_rules". No IR
// schema change needed: Node.RawAttributes is already untyped (map[string]any),
// exactly the same "real per-element data a fixed field set can't anticipate" fit
// Edge.RawAttributes (PC-111) formalized for edges. core/securitygroups.go reads this
// same shape back out into core/internal/analyse's real SGRule/SGProfile types.
package ingest

import "preflight/core"

// sgRuleAttrs are the real Terraform attribute names, identical across both real
// shapes (an inline ingress/egress block and a standalone aws_security_group_rule),
// that this function reads.
const (
	sgAttrProtocol   = "protocol"
	sgAttrFromPort   = "from_port"
	sgAttrToPort     = "to_port"
	sgAttrCIDRBlocks = "cidr_blocks"
	sgAttrSourceSGs  = "security_groups"          // inline block's own list-of-refs attribute
	sgAttrSourceSG1  = "source_security_group_id" // aws_security_group_rule's own single-ref attribute
	sgAttrSelf       = "self"                     // the group itself is a source

	// aws_vpc_security_group_ingress_rule and aws_vpc_security_group_egress_rule
	sgAttrIPProtocol   = "ip_protocol"
	sgAttrCIDRIPv4     = "cidr_ipv4"
	sgAttrReferencedSG = "referenced_security_group_id"
)

// sgRuleResources are the resources that hold one rule of a security group each, with the direction of the rule, or ""
// when an attribute of the resource states it. "Using aws_vpc_security_group_egress_rule and
// aws_vpc_security_group_ingress_rule resources is the current best practice" (AWS provider documentation,
// vpc_security_group_ingress_rule, fetched 2026-12-25).
var sgRuleResources = map[string]string{
	"aws_security_group_rule":             "",
	"aws_vpc_security_group_ingress_rule": "ingress",
	"aws_vpc_security_group_egress_rule":  "egress",
}

// normalizeSGRules builds the rule maps of one written rule, whichever of the shapes it has, so there is exactly one place
// that decides what a "rule" looks like. A written rule that names several sources becomes one rule for each,
// because any of them is enough. owner is the group the
// rule belongs to, which "self" stands for.
func normalizeSGRules(direction, owner string, attrs map[string]any, info map[string]AttrInfo) []map[string]any {
	rule := func(source string, value any) map[string]any {
		out := map[string]any{"direction": direction}
		for _, name := range []string{sgAttrProtocol, sgAttrIPProtocol} {
			if v, ok := attrs[name]; ok {
				out["protocol"] = v
			}
		}
		if v, ok := attrs[sgAttrFromPort]; ok {
			out["from_port"] = v
		}
		if v, ok := attrs[sgAttrToPort]; ok {
			out["to_port"] = v
		}
		if source != "" {
			out[source] = value
		}
		return out
	}
	var out []map[string]any
	if v, ok := attrs[sgAttrCIDRBlocks]; ok && !saysNothing(v) {
		out = append(out, rule("cidr_blocks", v))
	}
	if v, ok := attrs[sgAttrCIDRIPv4]; ok {
		out = append(out, rule("cidr_blocks", []any{v}))
	}
	for _, name := range []string{sgAttrSourceSGs, sgAttrSourceSG1, sgAttrReferencedSG} {
		for _, ref := range info[name].Refs {
			out = append(out, rule("source_security_group", ref.Key()))
		}
	}
	if self, _ := attrs[sgAttrSelf].(bool); self {
		out = append(out, rule("source_security_group", owner))
	}
	if len(out) == 0 {
		return []map[string]any{rule("", nil)}
	}
	return out
}

// saysNothing reports a value that states no source at all: false, an empty list, or null.
func saysNothing(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case bool:
		return !v
	case []any:
		return len(v) == 0
	}
	return false
}

// mergeSecurityGroupRules walks every parsed resource and attaches real SG rule data
// onto each aws_security_group node's RawAttributes["security_group_rules"] — called
// after nodes are built (buildNode), mutating the already-built node slice in place by
// ID, the same "post-process onto already-built nodes" shape buildRouteEdges uses for
// routes elsewhere in this package.
func mergeSecurityGroupRules(nodes []core.Node, parsed []ParsedResource) {
	rulesBySG := map[string][]map[string]any{}

	for _, r := range parsed {
		if r.Type == "aws_security_group" {
			for _, direction := range []string{"ingress", "egress"} {
				for _, nb := range r.NestedBlocks[direction] {
					rulesBySG[r.Key()] = append(rulesBySG[r.Key()], normalizeSGRules(direction, r.Key(), nb.Attributes, nb.Info)...)
				}
			}
			continue
		}
		if direction, ok := sgRuleResources[r.Type]; ok {
			owner, ok := r.AttributeReferences["security_group_id"]
			if !ok || len(owner) == 0 {
				continue // no resolvable owner — nothing to attach this rule to
			}
			if direction == "" {
				direction, _ = r.Attributes["type"].(string) // real attribute: "ingress" | "egress"
			}
			if direction == "" {
				continue
			}
			rulesBySG[owner[0].Key()] = append(rulesBySG[owner[0].Key()], normalizeSGRules(direction, owner[0].Key(), r.Attributes, r.AttrInfo)...)
		}
	}

	for i := range nodes {
		if rules, ok := rulesBySG[nodes[i].ID]; ok {
			if nodes[i].RawAttributes == nil {
				nodes[i].RawAttributes = map[string]any{}
			}
			nodes[i].RawAttributes["security_group_rules"] = rules
		}
	}
}
