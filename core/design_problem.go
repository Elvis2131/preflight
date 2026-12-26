package core

import "slices"

// A DesignProblem is something in a drawn design that the provider would refuse, or that stops traffic it is meant to
// carry, with the ways to put it right. ProblemFinder finds them; drawing and testing give the same list.

// ProblemLevel says how much a problem matters.
type ProblemLevel string

const (
	// ProblemMustFix: the provider refuses it, or traffic stops there.
	ProblemMustFix ProblemLevel = "must_fix"
	// ProblemAdvice: it works, and something about it is worth knowing.
	ProblemAdvice ProblemLevel = "advice"
)

// ProblemTooFewZones is the code of a service whose subnets are in too few zones, or not one in each.
const ProblemTooFewZones = "too_few_zones"

// DesignProblem is one problem of a drawn design.
type DesignProblem struct {
	// ID names this problem in this design. It stays the same while the problem does.
	ID    string       `json:"id"`
	Code  string       `json:"code" jsonschema:"description=What kind of problem it is."`
	Level ProblemLevel `json:"level" jsonschema:"enum=must_fix,enum=advice"`
	// About are the parts it is about, the one to look at first in front. Arrows are the connections it stops.
	About  []string `json:"about"`
	Arrows []string `json:"arrows"`
	Title  string   `json:"title"`
	Why    string   `json:"why"`
	// Parts says what is wrong with each part, for the place where it is set. Absent when the problem is about one part.
	Parts []ProblemPart `json:"parts,omitempty"`
	// Source is the provider's own page, or null when no page is about this.
	Source *ConnectionEvidence `json:"source" jsonschema:"nullable"`
	// Fixes put it right, the best one first. Empty when only a person can decide.
	Fixes []DesignFix `json:"fixes"`
	// Choose: nothing in the design says which of the fixes is meant, so a person has to choose. "Fix all" waits for it.
	Choose     bool       `json:"choose,omitempty" jsonschema:"description=Nothing in the design says which of the fixes is meant: a person has to choose."`
	Provenance Provenance `json:"provenance"`
}

// ProblemPart is what is wrong with one of the parts a problem is about.
type ProblemPart struct {
	ID   string `json:"id"`
	Says string `json:"says"`
}

// DesignFix is one way to put a problem right, ready to apply.
type DesignFix struct {
	Label  string       `json:"label" jsonschema:"description=The words for the button."`
	Says   string       `json:"says" jsonschema:"description=What it will do in one sentence."`
	Change CanvasChange `json:"change"`
}

// CanvasChange is a change of a drawn design. A replaced node keeps its id and its arrows.
type CanvasChange struct {
	ReplaceNodes []CanvasNode `json:"replace_nodes"`
	AddNodes     []CanvasNode `json:"add_nodes"`
	AddEdges     []CanvasEdge `json:"add_edges"`
	RemoveEdges  []string     `json:"remove_edges"`
}

// ApplyTo returns the design with the change made. doc itself stays as it is. What a change adds and the design has
// already is not added again, so that a change made twice is the same as made once.
func (c CanvasChange) ApplyTo(doc CanvasDocument) CanvasDocument {
	replaced := map[string]CanvasNode{}
	for _, n := range c.ReplaceNodes {
		replaced[n.ID] = n
	}
	removed := map[string]bool{}
	for _, id := range c.RemoveEdges {
		removed[id] = true
	}
	out := CanvasDocument{Nodes: make([]CanvasNode, 0, len(doc.Nodes)+len(c.AddNodes)), Edges: make([]CanvasEdge, 0, len(doc.Edges)+len(c.AddEdges))}
	for _, n := range doc.Nodes {
		if r, ok := replaced[n.ID]; ok {
			n = r
		}
		out.Nodes = append(out.Nodes, n)
	}
	for _, n := range c.AddNodes {
		if !slices.ContainsFunc(doc.Nodes, func(had CanvasNode) bool { return had.ID == n.ID }) {
			out.Nodes = append(out.Nodes, n)
		}
	}
	for _, e := range doc.Edges {
		if !removed[e.ID] {
			out.Edges = append(out.Edges, e)
		}
	}
	for _, e := range c.AddEdges {
		if !slices.ContainsFunc(doc.Edges, func(had CanvasEdge) bool { return had.ID == e.ID && !removed[had.ID] }) {
			out.Edges = append(out.Edges, e)
		}
	}
	return out
}
