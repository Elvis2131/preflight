package ingest

import (
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsyntax"

	"preflight/core"
	"preflight/providers"
)

// A service that runs in several zones by itself may still keep some data in one zone only, when the design
// puts it in a storage class for that (S3 One Zone-IA). Which classes those are is provider data.

// withoutZoneSpread withdraws the claim that a component runs in several zones, and says why.
func withoutZoneSpread(raw map[string]any, reason string) {
	delete(raw, core.ZoneSpreadAttr)
	raw[core.ZoneSpreadReasonAttr] = reason
}

// oneZoneClass says why data in a class may be kept in one zone, "" when the class is known to be kept in several.
// Case, spaces and punctuation do not matter, because the canvas takes the class as free text.
func oneZoneClass(classes providers.ZoneClasses, class string) string {
	plain := func(s string) string {
		return strings.Map(func(r rune) rune {
			if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
				return r
			}
			return -1
		}, strings.ToUpper(s))
	}
	if slices.ContainsFunc(classes.SeveralZones, func(known string) bool { return plain(known) == plain(class) }) {
		return ""
	}
	return fmt.Sprintf("storage class %q is not one of those known to keep data in several zones", class)
}

// stampZoneClasses reads the classes the design's own resources put a component's data in, wherever they are
// nested. One that cannot be tied to a component may concern any of them.
func stampZoneClasses(dir string, nodes []core.Node, addresses []string, mappings []providers.ResourceMapping, byKey map[string]ParsedResource) error {
	var resources []*hclsyntax.Block
	for i, n := range nodes {
		spread := mappings[i].ZoneSpread
		if spread == nil || spread.InClasses == nil || n.RawAttributes[core.ZoneSpreadAttr] == nil {
			continue
		}
		if resources == nil {
			var err error
			if resources, err = topLevelBlocks(dir, "resource"); err != nil {
				return err
			}
		}
		classes, owner := *spread.InClasses, byKey[addresses[i]]
		for _, block := range resources {
			if len(block.Labels) != 2 {
				continue
			}
			key := block.Labels[0] + "." + block.Labels[1]
			body := block.Body
			switch {
			case key == owner.Key(), slices.Contains(classes.From, block.Labels[0]):
			case block.Labels[0] == owner.Type:
				// Another of the same kind. The name at its top is its own, but a block inside may name this one (replicas).
				body = &hclsyntax.Body{Blocks: body.Blocks}
			default:
				continue
			}
			if problem := classIn(body, classes, owner, key == owner.Key(), nil, byKey); problem != "" {
				withoutZoneSpread(n.RawAttributes, "some of its data may be kept in one zone: "+problem+" ("+key+")")
				break
			}
		}
	}
	return nil
}

// classIn returns the first class in body, at any depth, that may leave owner's data in one zone. ownedBy is
// the nearest attribute around it that says whose data it is.
func classIn(body *hclsyntax.Body, classes providers.ZoneClasses, owner ParsedResource, isOwner bool, ownedBy *hclsyntax.Attribute, byKey map[string]ParsedResource) string {
	if a, ok := body.Attributes[classes.OwnerAttribute]; ok {
		ownedBy = a
	}
	if a, ok := body.Attributes[classes.Attribute]; ok && concerns(ownedBy, classes.OwnerAttribute, owner, isOwner, byKey) {
		if v, readable := literalValue(a.Expr); !readable {
			return "its " + classes.Attribute + " could not be read"
		} else if problem := oneZoneClass(classes, fmt.Sprint(v)); problem != "" {
			return problem
		}
	}
	for _, nested := range body.Blocks {
		if problem := classIn(nested.Body, classes, owner, isOwner, ownedBy, byKey); problem != "" {
			return problem
		}
	}
	return ""
}

// concerns reports whether a block's owner attribute names, or may name, owner.
func concerns(ownedBy *hclsyntax.Attribute, attribute string, owner ParsedResource, isOwner bool, byKey map[string]ParsedResource) bool {
	if ownedBy == nil {
		return isOwner
	}
	if v, ok := literalValue(ownedBy.Expr); ok {
		name, named := owner.Attributes[attribute].(string)
		return named && (v == name || strings.HasSuffix(fmt.Sprint(v), ":"+name)) || // its name, or an ID that ends in it
			owner.NonLiteralAttributes[attribute]
	}
	info := classifyAttr(ownedBy.Expr)
	if info.Shape != ShapeRefs || len(info.Refs) != 1 {
		return true
	}
	_, inBundle := byKey[info.Refs[0].Key()]
	return !inBundle || info.Refs[0].Key() == owner.Key()
}
