package core

import (
	"fmt"
	"net/netip"
	"reflect"
	"slices"
	"strings"

	"preflight/core/internal/analyse"
)

// sketch is a drawn design being repaired. Its nodes and edges are its own: a repair never changes the design it was
// made from.
type sketch struct {
	CanvasDocument
	facts NetworkFacts
}

func sketchOf(doc CanvasDocument, facts NetworkFacts) *sketch {
	return &sketch{CanvasDocument: CanvasDocument{Nodes: slices.Clone(doc.Nodes), Edges: slices.Clone(doc.Edges)}, facts: facts}
}

func (d *sketch) copy() *sketch { return sketchOf(d.CanvasDocument, d.facts) }

// node is the part with this id, or nil.
func (d *sketch) node(id string) *CanvasNode {
	for i := range d.Nodes {
		if d.Nodes[i].ID == id {
			return &d.Nodes[i]
		}
	}
	return nil
}

func (d *sketch) part(id string) NetworkPart {
	if n := d.node(id); n != nil {
		return d.facts.Parts[n.ServiceID]
	}
	return ""
}

// name is what the drawing calls a part.
func (d *sketch) name(id string) string {
	if n := d.node(id); n != nil && n.Label != "" {
		return n.Label
	}
	return id
}

func (d *sketch) names(ids []string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = d.name(id)
	}
	return out
}

// all are the ids of every part of one kind, in the order they were drawn.
func (d *sketch) all(kind NetworkPart) (ids []string) {
	for _, n := range d.Nodes {
		if d.facts.Parts[n.ServiceID] == kind {
			ids = append(ids, n.ID)
		}
	}
	return ids
}

// joined are the parts of one kind that edges of this type lead to from id. inside are those that lead to it.
func (d *sketch) joined(id string, t EdgeType, kind NetworkPart) (ids []string) {
	for _, e := range d.Edges {
		if e.Type == t && e.From == id && d.part(e.To) == kind && !slices.Contains(ids, e.To) {
			ids = append(ids, e.To)
		}
	}
	return ids
}

func (d *sketch) inside(id string, kind NetworkPart) (ids []string) {
	for _, n := range d.all(kind) {
		if slices.Contains(d.joined(n, EdgeTypeContainedIn, d.part(id)), id) {
			ids = append(ids, n)
		}
	}
	return ids
}

// networkOf is the network a part is in, directly or through its subnets, or "" when that is none or more than one.
func (d *sketch) networkOf(id string) string {
	if d.part(id) == PartNetwork {
		return id
	}
	found := map[string]bool{}
	seen := map[string]bool{id: true}
	for queue := []string{id}; len(queue) > 0; queue = queue[1:] {
		for _, e := range d.Edges {
			if e.Type != EdgeTypeContainedIn || e.From != queue[0] || seen[e.To] {
				continue
			}
			if seen[e.To] = true; d.part(e.To) == PartNetwork {
				found[e.To] = true
			} else {
				queue = append(queue, e.To)
			}
		}
	}
	if len(found) != 1 {
		return ""
	}
	return sortedKeys(found)[0]
}

func (d *sketch) join(t EdgeType, setting, from, to string) {
	if slices.ContainsFunc(d.Edges, func(e CanvasEdge) bool { return e.Type == t && e.From == from && e.To == to }) {
		return
	}
	d.Edges = append(d.Edges, CanvasEdge{ID: strings.Join([]string{"setting", setting, from, to}, ":"), Type: t, From: from, To: to})
}

// unjoin removes the edges of this type from one part to another.
func (d *sketch) unjoin(t EdgeType, from, to string) {
	d.Edges = slices.DeleteFunc(d.Edges, func(e CanvasEdge) bool { return e.Type == t && e.From == from && e.To == to })
}

// named reports whether a part has this id, or whether something still points at one that had it: a new part with that id
// would get what belonged to the old one.
func (d *sketch) named(id string) bool {
	return d.node(id) != nil || slices.ContainsFunc(d.Edges, func(e CanvasEdge) bool { return e.From == id || e.To == id }) ||
		slices.ContainsFunc(d.Nodes, func(n CanvasNode) bool {
			return slices.ContainsFunc(n.Routes, func(r CanvasRoute) bool { return r.Target == id }) ||
				slices.ContainsFunc(n.SecurityGroupRules, func(r CanvasSecurityGroupRule) bool { return r.SourceSecurityGroup == id })
		})
}

// add draws a new part of the network. Its id is wanted, or the next free one like it.
func (d *sketch) add(wanted, label string, kind NetworkPart, set func(*CanvasNode)) string {
	id := wanted
	for i := 2; d.named(id); i++ {
		id = fmt.Sprintf("%s-%d", wanted, i)
	}
	n := CanvasNode{ID: id, Type: NodeTypeNetworkBoundary, Label: label, Capability: map[string]string{}, ServiceID: d.facts.serviceOf(kind)}
	if set != nil {
		set(&n)
	}
	d.Nodes = append(d.Nodes, n)
	return id
}

// rangeOf is the range a part states, from its first address on. It is no range when it cannot be read.
func (d *sketch) rangeOf(id string) (netip.Prefix, bool) {
	n := d.node(id)
	if n == nil {
		return netip.Prefix{}, false
	}
	p, ok := analyse.ParseRange(n.CIDRBlock)
	return p.Masked(), ok
}

// changeTo is what turns one design into another. Parts are only ever changed or added, never taken away.
func changeTo(before, after CanvasDocument) CanvasChange {
	change := CanvasChange{ReplaceNodes: []CanvasNode{}, AddNodes: []CanvasNode{}, AddEdges: []CanvasEdge{}, RemoveEdges: []string{}}
	nodes := make(map[string]*CanvasNode, len(before.Nodes))
	for i := range before.Nodes {
		nodes[before.Nodes[i].ID] = &before.Nodes[i]
	}
	for i := range after.Nodes {
		if n := &after.Nodes[i]; nodes[n.ID] == nil {
			change.AddNodes = append(change.AddNodes, *n)
		} else if !reflect.DeepEqual(nodes[n.ID], n) {
			change.ReplaceNodes = append(change.ReplaceNodes, *n)
		}
	}
	if slices.Equal(before.Edges, after.Edges) {
		return change
	}
	had, has, taken := map[CanvasEdge]bool{}, map[CanvasEdge]bool{}, map[string]bool{}
	for _, e := range slices.Concat(before.Edges, after.Edges) {
		taken[e.ID] = true
	}
	for _, e := range before.Edges {
		had[e] = true
	}
	for _, e := range after.Edges {
		if has[e] = true; !had[e] {
			// Two steps can give a new arrow the id of one that the step before took away.
			for id, i := e.ID, 2; slices.ContainsFunc(before.Edges, func(old CanvasEdge) bool { return old.ID == e.ID }); i++ {
				if next := fmt.Sprintf("%s-%d", id, i); !taken[next] {
					e.ID, taken[next] = next, true
				}
			}
			change.AddEdges = append(change.AddEdges, e)
		}
	}
	for _, e := range before.Edges {
		if !has[e] {
			change.RemoveEdges = append(change.RemoveEdges, e.ID)
		}
	}
	return change
}

// Empty reports whether there is nothing to do.
func (c CanvasChange) Empty() bool {
	return len(c.ReplaceNodes)+len(c.AddNodes)+len(c.AddEdges)+len(c.RemoveEdges) == 0
}
