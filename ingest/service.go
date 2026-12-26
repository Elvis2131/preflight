// This file gives every node its service identity (core.NodeService): which service it is, and the settings
// that change what it can connect to. Both producers build the same shape. Which attribute states a setting is
// provider data (service_settings in providers/<cloud>/*.yaml), so nothing here names a resource type.
package ingest

import (
	"fmt"
	"slices"
	"strings"

	"preflight/core"
	"preflight/providers"
)

// terraformService is the identity of a parsed resource: its resource type, and the settings its mapping says
// where to read.
func terraformService(r ParsedResource, mapping providers.ResourceMapping) *core.NodeService {
	svc := &core.NodeService{ID: r.Type, Provenance: core.NewProvenance(core.KindStated, sourceRef(r))}
	for _, m := range mapping.ServiceSettings {
		if s, ok := readServiceSetting(r, m); ok {
			svc.Settings = append(svc.Settings, s)
		}
	}
	sortSettings(svc.Settings)
	return svc
}

// readServiceSetting reads one setting. ok is false when the resource does not state it and the provider
// documents no default: the setting is then "not stated". A setting that is declared but unreadable is
// returned with an empty value and the reason, so it never looks like one that was left out.
func readServiceSetting(r ParsedResource, m providers.ServiceSettingSource) (core.NodeServiceSetting, bool) {
	setting := func(value string, kind core.Kind, reason string) (core.NodeServiceSetting, bool) {
		prov := core.NewProvenance(kind, sourceRef(r))
		if reason != "" {
			prov = prov.WithReason(reason)
		}
		return core.NodeServiceSetting{Key: m.Key, Value: value, Provenance: prov}, true
	}
	if m.Always != "" {
		return setting(m.Always, core.KindDerived, m.Citation)
	}
	notAValue := func() (core.NodeServiceSetting, bool) {
		return setting("", core.KindStated, m.SourceAttribute+": its value is not one this setting can have")
	}
	declared := declarations(r, m.SourceAttribute)
	for _, d := range declared {
		switch {
		case d.generated:
			return setting("", core.KindStated, d.name+": a dynamic block generates it, which ingest cannot expand")
		case d.info.Shape == ShapeLiteral:
		case d.info.Listed && m.TrueWhenListed:
			return setting("true", core.KindStated, "")
		default:
			return setting("", core.KindStated, d.name+": its value is not a static value (a variable, function or expression)")
		}
	}
	if len(declared) > 0 {
		switch v := r.Attributes[m.SourceAttribute].(type) {
		case nil: // Terraform treats null as not declared
		case []any:
			namesNothing := func(item any) bool { s, ok := item.(string); return !ok || blank(s) }
			if !m.TrueWhenListed || slices.ContainsFunc(v, namesNothing) {
				return notAValue()
			}
			return setting(fmt.Sprint(len(v) > 0), core.KindStated, "")
		case map[string]any:
			return notAValue()
		default:
			if s := fmt.Sprint(v); !blank(s) && !m.TrueWhenListed {
				return setting(s, core.KindStated, "")
			}
			return notAValue()
		}
	}
	if block, _, nested := strings.Cut(m.SourceAttribute, "."); nested && declares(r, block) {
		return setting("", core.KindStated, m.SourceAttribute+": "+block+" is there, but does not say it in a way that can be read")
	}
	if m.Default == "" || (m.DefaultUnless != "" && declares(r, m.DefaultUnless)) {
		return core.NodeServiceSetting{}, false
	}
	return setting(m.Default, core.KindAssumed, m.Citation)
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

// declares reports whether r has an argument or a nested block with that name.
func declares(r ParsedResource, name string) bool {
	_, isAttr := r.AttrInfo[name]
	return isAttr || len(r.NestedBlocks[name]) > 0 || r.DynamicBlocks[name]
}

// canvasService is the identity of a drawn node, or nil when no service was chosen.
func canvasService(n core.CanvasNode, registry providers.Registry, prov core.Provenance) *core.NodeService {
	if n.ServiceID == "" {
		return nil
	}
	mapping, _ := canvasServiceMapping(registry, n.ServiceID, n.Type)
	svc := &core.NodeService{ID: n.ServiceID, Provenance: prov}
	for key, value := range CanvasServiceSettings(n, mapping) {
		p := prov
		if other := n.ServiceSettings[key]; !blank(other) && other != value {
			p = p.WithReason(fmt.Sprintf("the design also gives %q as a service setting; the value in its sizing is used", other))
		}
		svc.Settings = append(svc.Settings, core.NodeServiceSetting{Key: key, Value: value, Provenance: p})
	}
	sortSettings(svc.Settings)
	return svc
}

// CanvasServiceSettings is every setting a drawn node states. A blank value is not stated. A fact the canvas
// already takes as sizing (a load balancer's type) is read from there, so it is never asked for twice, and wins.
func CanvasServiceSettings(n core.CanvasNode, mapping providers.ResourceMapping) map[string]string {
	out := map[string]string{}
	for k, v := range n.ServiceSettings {
		if !blank(v) {
			out[k] = v
		}
	}
	for _, m := range mapping.ServiceSettings {
		if v := n.Sizing[m.CanvasSizing]; m.CanvasSizing != "" && !blank(v) {
			out[m.Key] = v
		}
	}
	return out
}

// annotateSettings puts back the settings a generated bundle's design stated (ADR-008). The nodes still carry
// their resource addresses here. What a resource argument states wins over the annotation. A value AWS documents
// as the default was not stated by the design, so it is left out, unless the annotation says the argument should be
// there: then the annotation is stale (someone edited the bundle) and the resource is what counts.
func annotateSettings(nodes []core.Node, mappings []providers.ResourceMapping, a *Annotations) {
	for i := range nodes {
		ann, ok := a.Nodes[nodes[i].ID]
		if !ok || nodes[i].Service == nil {
			continue
		}
		stated := map[string]string{}
		for _, s := range ann.Settings {
			if !blank(s.Value) {
				stated[s.Key] = s.Value
			}
		}
		source := map[string]providers.ServiceSettingSource{}
		for _, m := range mappings[i].ServiceSettings {
			source[m.Key] = m
		}
		var kept []core.NodeServiceSetting
		fromResource := map[string]bool{}
		for _, s := range nodes[i].Service.Settings {
			if s.Value != "" && ann.Derived[s.Key] == s.Value {
				continue // Preflight read it off the drawing, and the design does not state it
			}
			said := stated[s.Key]
			// Whether the annotation says the argument is there. A list is only ever written for "true": any other
			// value leaves no trace in the resource, so the resource cannot contradict it.
			written := said != "" && said != s.Value && said != source[s.Key].Default
			if source[s.Key].TrueWhenListed {
				written = said == "true"
			}
			unstated := s.Provenance.Kind != core.KindStated && !written
			unreadable := s.Provenance.Kind == core.KindStated && s.Value == "" && written
			if unstated || unreadable {
				continue
			}
			fromResource[s.Key] = true
			kept = append(kept, s)
		}
		prov := core.NewProvenance(core.KindStated, fmt.Sprintf("%s:%d:%s", a.sourceFile, a.sourceLine, nodes[i].ID))
		for k, v := range stated {
			if !fromResource[k] {
				kept = append(kept, core.NodeServiceSetting{Key: k, Value: v, Provenance: prov})
			}
		}
		sortSettings(kept)
		nodes[i].Service.Settings = kept
	}
}

func sortSettings(settings []core.NodeServiceSetting) {
	slices.SortFunc(settings, func(a, b core.NodeServiceSetting) int { return strings.Compare(a.Key, b.Key) })
}
