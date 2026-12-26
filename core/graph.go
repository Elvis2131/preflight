package core

import (
	"cmp"
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// RenderDOT (PC-81) converts an IR into Graphviz DOT source — deterministic, pure,
// no I/O: the same *IR always produces byte-identical DOT text, which is what makes
// the eventual SVG determinism guarantee (NFR-1) possible at all. This is a STRING,
// not a rendered image — invoking the actual `dot` binary is real subprocess I/O and
// deliberately lives outside core/ (see render.SVG, the render/ package) per I1: core/
// must do no I/O of any kind.
//
// Determinism, stated explicitly since Go gives none of this for free: Nodes/Edges are
// sorted by ID before iteration (an *IR's own slice order is not trusted as stable,
// since nothing in this package's own contract requires a caller to hand them in
// sorted order) — this is the same "sort before any traversal that feeds output
// ordering" discipline CLAUDE.md's own NFR-1 names for exactly this reason (Go maps
// have deliberately randomized iteration order; this function uses none, but sorts
// anyway so it never depends on a caller's own incidental ordering either).
//
// Stable node IDs across versions (this ticket's own second acceptance criterion):
// each DOT node's identifier is the real Node.ID itself (a Terraform resource address,
// or a canvas-authored ID) — never an arbitrary counter — so the same real-world
// resource renders under the identical DOT/SVG node ID in every version that contains
// it, which is what makes a version-to-version diff comparable at all (PC-91's own
// eventual job, not reimplemented here).
func RenderDOT(ir *IR) string { return RenderDrawing(ir, nil) }

// RenderDrawing is RenderDOT with the names of the parts (NamesOfParts) in place of their ids. A part keeps its id as the
// identifier in the DOT source, and one without a name is labelled with it. What is inside a part is drawn inside it
// (boxesOf), so being inside is never an arrow.
func RenderDrawing(ir *IR, names map[string]string) string {
	nodes := make([]Node, len(ir.Nodes))
	copy(nodes, ir.Nodes)
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })

	edges := make([]Edge, len(ir.Edges))
	copy(edges, ir.Edges)
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].From != edges[j].From {
			return edges[i].From < edges[j].From
		}
		if edges[i].To != edges[j].To {
			return edges[i].To < edges[j].To
		}
		return edges[i].ID < edges[j].ID
	})

	boxes := boxesOf(ir, names)
	var b strings.Builder
	b.WriteString("digraph preflight {\n")
	b.WriteString("  rankdir=LR;\n")
	b.WriteString("  compound=true;\n") // an arrow can end at a box
	b.WriteString("  node [shape=box, fontname=\"Helvetica\", fontsize=10];\n")
	b.WriteString("  edge [fontname=\"Helvetica\", fontsize=9];\n")

	byID := make(map[string]Node, len(nodes))
	for _, n := range nodes {
		byID[n.ID] = n
	}
	var draw func(n Node, indent string)
	draw = func(n Node, indent string) {
		lines, style := append([]string{dotText(cmp.Or(names[n.ID], n.ID)), dotEscape(string(n.Type))}, boxes.place(n.ID)...), dotStyle(n.Resolution)
		if len(boxes.holds[n.ID]) == 0 {
			fmt.Fprintf(&b, "%s%s [label=%s%s];\n", indent, dotQuoteID(n.ID), dotQuote(strings.Join(lines, `\n`)), style)
			return
		}
		fmt.Fprintf(&b, "%ssubgraph %s {\n", indent, dotQuoteID(boxID(n.ID)))
		fmt.Fprintf(&b, "%s  graph [label=%s, labeljust=l, fontname=\"Helvetica\", fontsize=10%s];\n", indent, dotQuote(strings.Join(lines, `\l`)+`\l`), cmp.Or(style, ", color=\"#94a3b8\""))
		// Graphviz has no arrows between boxes, so the box also has a point that they lead to.
		fmt.Fprintf(&b, "%s  %s [label=\"\", shape=point, style=invis];\n", indent, dotQuoteID(n.ID))
		for _, id := range boxes.holds[n.ID] {
			draw(byID[id], indent+"  ")
		}
		b.WriteString(indent + "}\n")
	}
	for _, n := range nodes {
		if boxes.in[n.ID] == "" {
			draw(n, "  ")
		}
	}

	for _, e := range edges {
		if e.Type == EdgeTypeContainedIn {
			continue // drawn by the boxes
		}
		ends := ""
		if len(boxes.holds[e.From]) > 0 && !boxes.inside(e.To, e.From) {
			ends += ", ltail=" + dotQuoteID(boxID(e.From))
		}
		if len(boxes.holds[e.To]) > 0 && !boxes.inside(e.From, e.To) {
			ends += ", lhead=" + dotQuoteID(boxID(e.To))
		}
		fmt.Fprintf(&b, "  %s -> %s [label=%s%s%s];\n",
			dotQuoteID(e.From), dotQuoteID(e.To), dotQuote(dotEscape(string(e.Type))), ends, dotStyle(e.Resolution))
	}

	b.WriteString("}\n")
	return b.String()
}

// boxID names the box of a part. Graphviz draws a subgraph as a box when its name begins with "cluster".
func boxID(id string) string { return "cluster_" + id }

func dotStyle(r ResolutionState) string {
	if r == ResolutionUnresolved {
		return ", style=dashed, color=\"#b91c1c\""
	}
	return ""
}

// dotText is a name in a label. Graphviz reads "&amp;" there as "&". A person who typed it meant what it says.
func dotText(name string) string { return dotEscape(strings.ReplaceAll(name, "&", "&amp;")) }

// dotQuoteID renders a node identifier as a DOT-safe quoted ID literal — node IDs are
// real-world strings (Terraform addresses like "aws_db_instance.payments", or canvas
// IDs like "managed_database-3") that can contain characters DOT's own unquoted
// identifier grammar does not allow (., -, /), so every node ID is always quoted,
// never emitted bare.
func dotQuoteID(id string) string { return dotQuote(dotEscape(id)) }

// dotEscape escapes the two characters DOT's quoted-string grammar treats specially
// (backslash, double-quote) — verified against Graphviz's own documented string
// literal escaping (only \" and \\ need escaping inside a quoted ID), not guessed. A character that cannot be drawn, such
// as one that was pasted along, would end the text there or make a picture nothing can open, so it is shown as one.
func dotEscape(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF {
			return unicode.ReplacementChar
		}
		return r
	}, s)
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

func dotQuote(s string) string { return `"` + s + `"` }
