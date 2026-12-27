// This file reads the resources whose whole job is to join two services (an event source mapping, a topic
// subscription). Which attributes name the two ends is provider data (states_connections in
// providers/<cloud>/*.yaml), so nothing here names a resource type. What comes out is checked by
// core.ReviewConnections and by nothing else: it is no part of the IR.
package ingest

import (
	"fmt"
	"slices"

	"preflight/core"
	"preflight/providers"
)

// connectionReader resolves the ends of the connections resources state.
type connectionReader struct {
	registry providers.Registry
	byKey    map[string]ParsedResource
	nodes    map[string]core.Node // by resource address
}

// read lists the connections r states. An end that cannot be read is a problem on its connection, never a reason to
// drop it: the resource says there is a connection, only not between what.
func (c connectionReader) read(r ParsedResource) []core.StatedConnection {
	mapping, _ := c.registry.Lookup(r.Type)
	var out []core.StatedConnection
	for _, m := range mapping.StatesConnections {
		applies, unsure := onlyWhen(r, m.OnlyWhen)
		if !applies {
			continue
		}
		id := r.Key()
		if m.Name != "" {
			id += "." + m.Name
		}
		one := func(id string, at attributeSource) {
			s := core.StatedConnection{ID: id, Purpose: m.Purpose, Problem: unsure, Provenance: core.NewProvenance(core.KindStated, sourceRef(r))}
			for _, end := range []struct {
				from providers.ConnectionEnd
				into *core.StatedEnd
			}{{m.From, &s.From}, {m.To, &s.To}} {
				var problem string
				*end.into, problem = c.end(r, at, end.from, 0)
				if problem != "" && s.Problem == "" {
					s.Problem = end.from.Attribute + ": " + problem
				}
			}
			out = append(out, s)
		}
		block := m.Block()
		if block == "" {
			one(id, attributeSource{r: r})
			continue
		}
		for i := range r.NestedBlocks[block] {
			one(fmt.Sprintf("%s[%d]", id, i), attributeSource{r: r, nested: &r.NestedBlocks[block][i]})
		}
		if r.DynamicBlocks[block] {
			one(id+"[generated]", attributeSource{r: r, nested: &NestedBlock{}, generated: true})
		}
	}
	return out
}

// target is an attachment to a load balancer's target group that gave no edge.
func (c connectionReader) target(u unplacedTarget) core.StatedConnection {
	end := func(ref *ResourceRef, attribute string) core.StatedEnd {
		if ref == nil {
			return core.StatedEnd{Name: u.attachment.Key() + "." + attribute}
		}
		if n, ok := c.nodes[ref.Key()]; ok {
			return core.StatedEnd{Name: n.ID, Service: n.Service}
		}
		return core.StatedEnd{Name: ref.Key(), Service: &core.NodeService{ID: ref.ResourceType, Provenance: core.NewProvenance(core.KindStated, sourceRef(u.attachment))}}
	}
	return core.StatedConnection{ID: u.attachment.Key(), From: end(u.lb, "target_group_arn"), To: end(u.target, "target_id"),
		Problem: u.problem, Provenance: core.NewProvenance(core.KindStated, sourceRef(u.attachment))}
}

// attributeSource is where the attributes of one connection are read from.
type attributeSource struct {
	r         ParsedResource
	nested    *NestedBlock
	generated bool
}

func (a attributeSource) get(e providers.ConnectionEnd) (info AttrInfo, literal any, declared bool) {
	if e.Block() == "" {
		info, declared = a.r.AttrInfo[e.Attribute]
		return info, a.r.Attributes[e.Attribute], declared
	}
	name := e.Attribute[len(e.Block())+1:]
	info, declared = a.nested.Info[name]
	return info, a.nested.Attributes[name], declared
}

// maxStandIns stops two resources that stand for each other from going round for ever.
const maxStandIns = 4

func (c connectionReader) end(r ParsedResource, at attributeSource, e providers.ConnectionEnd, standIns int) (core.StatedEnd, string) {
	unread := core.StatedEnd{Name: r.Key() + "." + e.Attribute}
	named := func() core.StatedEnd {
		name := e.Service.Name
		if name == "" {
			name = r.Key()
		}
		return core.StatedEnd{Name: name, Service: &core.NodeService{ID: e.Service.ID, Provenance: core.NewProvenance(core.KindStated, sourceRef(r))}}
	}
	if e.Attribute == "" {
		return named(), ""
	}
	if at.generated && e.Block() != "" {
		return unread, "a dynamic block generates it, which ingest cannot expand"
	}
	info, literal, declared := at.get(e)
	if !declared || (info.Shape == ShapeLiteral && literal == nil) { // null is not declared
		if e.Service != nil {
			return named(), ""
		}
		return unread, "it is not declared"
	}
	switch {
	case info.Shape == ShapeLiteral && e.Service != nil && e.Service.Literal != "" && literal == e.Service.Literal:
		return named(), ""
	case info.Shape == ShapeLiteral:
		return unread, "it names something outside this bundle (a literal value, not a reference to a resource in it)"
	case info.Shape != ShapeRefs || len(info.Refs) != 1:
		return unread, "its value is not a static reference (a variable, function or expression)"
	}
	ref := info.Refs[0]
	target, inBundle := c.byKey[ref.Key()]
	if !inBundle {
		return core.StatedEnd{Name: ref.Key(), Service: &core.NodeService{ID: ref.ResourceType, Provenance: core.NewProvenance(core.KindStated, sourceRef(r))}},
			"it references " + ref.Key() + ", which is not in this bundle"
	}
	if attribute, standsFor := e.Through[ref.ResourceType]; standsFor && standIns < maxStandIns {
		return c.end(target, attributeSource{r: target}, providers.ConnectionEnd{Attribute: attribute, Through: e.Through, Service: e.Service}, standIns+1)
	}
	if n, ok := c.nodes[ref.Key()]; ok {
		return core.StatedEnd{Name: n.ID, Service: n.Service}, ""
	}
	mapping, _ := c.registry.Lookup(target.Type)
	return core.StatedEnd{Name: ref.Key(), Service: terraformService(target, mapping)}, ""
}

// onlyWhen reports whether the resource states a connection at all, and why that is not certain.
func onlyWhen(r ParsedResource, w *providers.AttributeIs) (applies bool, unsure string) {
	if w == nil {
		return true, ""
	}
	info, declared := r.AttrInfo[w.Attribute]
	switch {
	case !declared || (info.Shape == ShapeLiteral && r.Attributes[w.Attribute] == nil):
		return false, ""
	case len(w.Values) == 0:
		return true, ""
	case info.Shape != ShapeLiteral:
		return true, w.Attribute + ": its value is not a static value (a variable, function or expression)"
	}
	return slices.Contains(w.Values, fmt.Sprint(r.Attributes[w.Attribute])), ""
}
