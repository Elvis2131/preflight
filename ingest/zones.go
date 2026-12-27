package ingest

// Zone facts, for the loss of one availability zone: which zone each subnet is in, and which services run in
// several zones.

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"preflight/core"
	"preflight/providers"
)

const zoneAttr = "availability_zone"

// resolveZoneLocals reads a subnet's availability_zone when it is written as local.x and local.x is a literal
// in the bundle, the usual way to keep zone names in one place. Every other expression stays unreadable. No
// other attribute is resolved through locals.
func resolveZoneLocals(dir string, parsed []ParsedResource, registry providers.Registry) error {
	var literals map[string]any
	for _, r := range parsed {
		expr, declared := r.Exprs[zoneAttr]
		if m, ok := registry.Lookup(r.Type); !ok || m.NetworkRole != "subnet" || !declared || !r.NonLiteralAttributes[zoneAttr] {
			continue
		}
		name, ok := localName(expr)
		if !ok {
			continue
		}
		if literals == nil {
			blocks, err := topLevelBlocks(dir, "locals")
			if err != nil {
				return err
			}
			literals = map[string]any{}
			for _, block := range blocks {
				for n, attr := range block.Body.Attributes {
					if v, ok := literalValue(attr.Expr); ok {
						literals[n] = v
					}
				}
			}
		}
		if zone, ok := literals[name].(string); ok {
			r.Attributes[zoneAttr] = zone
			r.AttrInfo[zoneAttr] = AttrInfo{Shape: ShapeLiteral}
			delete(r.NonLiteralAttributes, zoneAttr)
		}
	}
	return nil
}

// localName returns x when expr is exactly local.x.
func localName(expr hcl.Expression) (string, bool) {
	trav, diags := hcl.AbsTraversalForExpr(expr)
	if diags.HasErrors() || len(trav) != 2 || trav.RootName() != "local" {
		return "", false
	}
	attr, ok := trav[1].(hcl.TraverseAttr)
	return attr.Name, ok
}

// withAlwaysEncrypted stamps the provider's statement that this service always encrypts what it stores.
func withAlwaysEncrypted(raw map[string]any, mapping providers.ResourceMapping) map[string]any {
	delete(raw, core.AlwaysEncryptedAttr) // ours to write, never the design's
	a := mapping.AlwaysEncrypted
	if a == nil {
		return raw
	}
	if raw == nil {
		raw = make(map[string]any, 1)
	}
	raw[core.AlwaysEncryptedAttr] = map[string]any{"url": a.URL, "quote": a.Quote, "checked": a.Checked}
	return raw
}

// withZoneSpread stamps whether the component runs in one zone or in several, where the provider data and the
// design settle it. The canvas may state it under the provider's attribute name or the canonical one. Nothing
// is stamped when it is not stated, is not exactly true or false, or is stated two ways that disagree.
func withZoneSpread(raw map[string]any, mapping providers.ResourceMapping) map[string]any {
	delete(raw, core.ZoneSpreadAttr) // ours to write, never the design's
	delete(raw, core.ZoneSpreadReasonAttr)
	spread := mapping.ZoneSpread
	if spread == nil {
		return raw
	}
	value := ""
	switch {
	case spread.Always && !spread.UnlessInSubnets:
		value = core.ZoneSpreadRegional
	case spread.Always:
		value = core.ZoneSpreadMulti
	case spread.Single:
		value = core.ZoneSpreadSingle
	default:
		stated := map[string]bool{}
		for _, name := range []string{spread.WhenAttribute, "multi_az_implementation"} {
			if v, ok := raw[name]; ok && v != "" {
				stated[fmt.Sprint(v)] = true
			}
		}
		switch {
		case len(stated) == 1 && stated["true"]:
			value = core.ZoneSpreadMulti
		case len(stated) == 1 && stated["false"]:
			value = core.ZoneSpreadSingle
		}
	}
	if value == "" {
		return raw
	}
	if raw == nil {
		raw = make(map[string]any, 1)
	}
	raw[core.ZoneSpreadAttr] = value
	if spread.InClasses != nil {
		if class, ok := raw[spread.InClasses.Attribute]; ok && class != "" {
			if problem := oneZoneClass(*spread.InClasses, fmt.Sprint(class)); problem != "" {
				withoutZoneSpread(raw, "its data may be kept in one zone: "+problem)
			}
		}
	}
	return raw
}

// stampMoreRanges records what else in the bundle may give a network another address range than the one it states: a
// resource that adds one, to this network or to one that cannot be read, or a module that is given the network.
func stampMoreRanges(dir string, nodes []core.Node, addresses []string, mappings []providers.ResourceMapping, parsed []ParsedResource, byKey map[string]ParsedResource) error {
	for i, n := range nodes {
		delete(n.RawAttributes, core.MoreRangesAttr) // ours to write, never the design's
		more := mappings[i].MoreRanges
		if more == nil {
			continue
		}
		owner := byKey[addresses[i]]
		var by []string
		for _, r := range parsed {
			if r.Type == more.ResourceType {
				if ours, known := belongsTo(r, more.OwnerAttribute, owner, byKey); ours || !known {
					by = append(by, r.Key())
				}
			}
		}
		modules, err := topLevelBlocks(dir, "module")
		if err != nil {
			return err
		}
		for _, m := range modules {
			if len(m.Labels) == 1 && isGiven(m, owner) {
				by = append(by, "module."+m.Labels[0])
			}
		}
		if len(by) > 0 {
			slices.Sort(by)
			nodes[i].RawAttributes = withRaw(n.RawAttributes, core.MoreRangesAttr, by)
		}
	}
	return nil
}

func withRaw(raw map[string]any, key string, value any) map[string]any {
	if raw == nil {
		raw = make(map[string]any, 1)
	}
	raw[key] = value
	return raw
}

// stampWorkerSubnets records where the work of a component runs when other resources decide that (an EKS
// cluster's node groups): the subnets they use, and why there may be more of them. A resource that cannot be
// tied to one component may belong to any, so it leaves every one of them open, and so does a module that is
// given the component, because ingest does not read what a module creates. addresses holds each node's Terraform
// address, which an annotation may have replaced as its ID. A drawn component stands in its subnets with its work, so in the
// code that Preflight made of a drawing that counts as long as no resource there says where the work runs, and none that said
// it has gone.
func stampWorkerSubnets(dir string, nodes []core.Node, addresses []string, mappings []providers.ResourceMapping, parsed []ParsedResource, byKey map[string]ParsedResource, registry providers.Registry, drawn *Annotations) error {
	idOf := make(map[string]string, len(nodes))
	for i, n := range nodes {
		idOf[addresses[i]] = n.ID
	}
	for i, n := range nodes {
		workers := mappings[i].Workers
		if workers == nil {
			continue
		}
		owner := byKey[addresses[i]]
		var open []string
		for _, attr := range workers.Elsewhere {
			if _, declared := owner.AttrInfo[attr]; declared && owner.Attributes[attr] != false {
				open = append(open, attr+" may place worker nodes in subnets the design does not list")
			}
		}
		if owner.HasDynamicBlock {
			open = append(open, "a dynamic block of "+owner.Key()+" could not be read")
		}
		modules, err := topLevelBlocks(dir, "module")
		if err != nil {
			return err
		}
		for _, m := range modules {
			if len(m.Labels) == 1 && isGiven(m, owner) {
				open = append(open, "module."+m.Labels[0]+" is given this cluster and may add worker nodes")
			}
		}
		used := map[string]bool{}
		for _, src := range workers.From {
			for _, r := range parsed {
				if r.Type != src.ResourceType {
					continue
				}
				if src.OwnerAttribute == "" {
					open = append(open, r.Key()+" may run some of its worker nodes")
					continue
				}
				ours, known := belongsTo(r, src.OwnerAttribute, owner, byKey)
				if known && !ours {
					continue
				}
				subnets, readable := subnetReferences(r.AttrInfo[src.SubnetsAttribute], byKey, registry)
				switch {
				case !known:
					open = append(open, r.Key()+" does not say which cluster it belongs to")
				case r.HasCount || r.HasForEach:
					open = append(open, "how many of "+r.Key()+" there are is not known")
				case !readable:
					open = append(open, "the subnets of "+r.Key()+" could not be read")
				default:
					for _, s := range subnets {
						used[idOf[s]] = true
					}
				}
			}
		}
		if len(used) == 0 && len(open) == 0 && drawn.whole(addresses[i], byKey) {
			continue
		}
		subnets := make([]string, 0, len(used))
		for s := range used {
			subnets = append(subnets, s)
		}
		sort.Strings(subnets)
		sort.Strings(open)
		n.RawAttributes[core.WorkerSubnetsAttr] = subnets
		if len(open) > 0 {
			n.RawAttributes[core.WorkerSubnetsOpenAttr] = strings.Join(open, "; ")
		}
	}
	return nil
}

// isGiven says whether a module call has r, or its name in plain text, among its inputs.
func isGiven(module *hclsyntax.Block, r ParsedResource) bool {
	name, named := r.Attributes["name"].(string)
	for input, attr := range module.Body.Attributes {
		if input == "depends_on" { // ordering only
			continue
		}
		if v, ok := literalValue(attr.Expr); ok && named && v == name {
			return true
		}
		for _, trav := range attr.Expr.Variables() {
			if ref, ok := resourceRefFromTraversal(trav); ok && ref.Key() == r.Key() {
				return true
			}
		}
	}
	return false
}

// belongsTo says whether r's owner attribute names owner, by reference or by its literal name, and whether that
// could be read at all.
func belongsTo(r ParsedResource, attribute string, owner ParsedResource, byKey map[string]ParsedResource) (yes, known bool) {
	switch info := r.AttrInfo[attribute]; info.Shape {
	case ShapeRefs:
		if len(info.Refs) != 1 {
			return false, false
		}
		_, inBundle := byKey[info.Refs[0].Key()]
		return info.Refs[0].Key() == owner.Key(), inBundle
	case ShapeLiteral:
		name, ok := owner.Attributes["name"].(string)
		return ok && r.Attributes[attribute] == name, ok
	}
	return false, false
}

// subnetReferences returns the subnets info lists, when it is nothing but references to subnets in the design.
func subnetReferences(info AttrInfo, byKey map[string]ParsedResource, registry providers.Registry) (subnets []string, ok bool) {
	if info.Shape != ShapeRefs || len(info.Refs) == 0 {
		return nil, false
	}
	for _, ref := range info.Refs {
		target, inBundle := byKey[ref.Key()]
		if m, mapped := registry.Lookup(target.Type); !inBundle || !mapped || m.NetworkRole != "subnet" {
			return nil, false
		}
		subnets = append(subnets, ref.Key())
	}
	return subnets, true
}
