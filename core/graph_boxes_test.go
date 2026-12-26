package core_test

import (
	"slices"
	"strings"
	"testing"

	"preflight/core"
)

func drawnIR(nodes []string, edges ...core.Edge) *core.IR {
	ir := &core.IR{Edges: edges}
	for _, id := range nodes {
		ir.Nodes = append(ir.Nodes, core.Node{ID: id, Type: core.NodeTypeCompute, Resolution: core.ResolutionKnown})
	}
	return ir
}

func drawnEdge(from string, t core.EdgeType, to string) core.Edge {
	return core.Edge{ID: from + ">" + to, From: from, Type: t, To: to, Resolution: core.ResolutionKnown}
}

// boxesAround gives the boxes that a part is drawn in, the outermost first.
func boxesAround(t *testing.T, dot, id string) []string {
	t.Helper()
	var open []string
	for line := range strings.SplitSeq(dot, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, `subgraph "cluster_`):
			box := strings.TrimSuffix(strings.TrimPrefix(line, `subgraph "cluster_`), `" {`)
			if box == id {
				return open
			}
			open = append(slices.Clone(open), box)
		case line == "}" && len(open) > 0:
			open = open[:len(open)-1]
		case strings.HasPrefix(line, `"`+id+`" [`):
			return open
		}
	}
	t.Fatalf("%s is not drawn in\n%s", id, dot)
	return nil
}

func labelOf(t *testing.T, dot, id string) string {
	t.Helper()
	for line := range strings.SplitSeq(dot, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), `"`+id+`" [label="`); ok {
			return rest[:strings.Index(rest, `"`)]
		}
	}
	t.Fatalf("%s has no label in\n%s", id, dot)
	return ""
}

const in = core.EdgeTypeContainedIn

// Being inside something is drawn as being inside it, never as an arrow.
func TestRenderDrawing_WhatIsInsideABoxIsDrawnInsideIt(t *testing.T) {
	dot := core.RenderDrawing(drawnIR([]string{"app", "db", "lb", "net", "outside", "zone-a", "zone-b"},
		drawnEdge("zone-a", in, "net"), drawnEdge("zone-b", in, "net"), drawnEdge("app", in, "zone-a"), drawnEdge("app", in, "net"),
		drawnEdge("lb", in, "zone-b"), drawnEdge("lb", in, "zone-a"), drawnEdge("db", in, "group"), drawnEdge("lb", core.EdgeTypeRoutesTo, "app"),
		drawnEdge("app", core.EdgeTypeReadsWrites, "outside")), map[string]string{"zone-a": "Zone A", "zone-b": "Zone B"})
	if strings.Contains(dot, "contained_in") {
		t.Errorf("being inside is still an arrow:\n%s", dot)
	}
	for id, want := range map[string][]string{"net": nil, "outside": nil, "zone-a": {"net"}, "app": {"net", "zone-a"}, "lb": {"net"}} {
		if got := boxesAround(t, dot, id); !slices.Equal(got, want) {
			t.Errorf("%s is drawn in %v, want %v", id, got, want)
		}
	}
	// In two of them it lies beside both, and says which.
	if got, want := labelOf(t, dot, "lb"), `lb\ncompute\nin Zone A, Zone B`; got != want {
		t.Errorf("lb says %q, want %q", got, want)
	}
	if got := labelOf(t, dot, "app"); got != `app\ncompute` {
		t.Errorf("app says %q, though it is drawn in its box", got)
	}
	if !strings.Contains(dot, `"lb" -> "app" [label="routes_to"]`) {
		t.Errorf("the traffic is not drawn:\n%s", dot)
	}
	// The design names a box that is not there. The part says so instead of losing it.
	if got, want := labelOf(t, dot, "db"), `db\ncompute\nin group (unresolved)`; got != want {
		t.Errorf("db says %q, want %q", got, want)
	}
}

func TestRenderDrawing_AnUnresolvedPlaceIsSaidAndNotDrawn(t *testing.T) {
	maybe := drawnEdge("app", in, "net")
	maybe.Resolution = core.ResolutionUnresolved
	dot := core.RenderDrawing(drawnIR([]string{"app", "net"}, maybe), nil)
	if got := boxesAround(t, dot, "app"); len(got) > 0 {
		t.Errorf("app is drawn in %v, but nobody knows that", got)
	}
	if got, want := labelOf(t, dot, "app"), `app\ncompute\nin net (unresolved)`; got != want {
		t.Errorf("app says %q, want %q", got, want)
	}
}

// An arrow of a box itself ends at its edge. One between a box and something in it has no edge to end at.
func TestRenderDrawing_ArrowsOfABoxEndAtTheBox(t *testing.T) {
	dot := core.RenderDrawing(drawnIR([]string{"app", "net", "routes", "rules"}, drawnEdge("app", in, "net"),
		drawnEdge("net", core.EdgeTypeDependsOn, "routes"), drawnEdge("rules", core.EdgeTypeDependsOn, "net"), drawnEdge("app", core.EdgeTypeDependsOn, "net")), nil)
	for _, want := range []string{"compound=true;", `"net" -> "routes" [label="depends_on", ltail="cluster_net"]`, `"rules" -> "net" [label="depends_on", lhead="cluster_net"]`, `"app" -> "net" [label="depends_on"]`} {
		if !strings.Contains(dot, want) {
			t.Errorf("missing %s in\n%s", want, dot)
		}
	}
}

// Boxes that are in each other are a mistake in the design. It is still drawn, with every part once.
func TestRenderDrawing_BoxesThatAreInEachOther(t *testing.T) {
	ir := drawnIR([]string{"a", "app", "b"}, drawnEdge("a", in, "b"), drawnEdge("b", in, "a"), drawnEdge("app", in, "a"), drawnEdge("app", in, "app"))
	dot := core.RenderDrawing(ir, nil)
	for _, id := range []string{"a", "app", "b"} {
		if n := strings.Count(dot, `"`+id+`" [`); n != 1 {
			t.Errorf("%s is drawn %d times in\n%s", id, n, dot)
		}
	}
	slices.Reverse(ir.Nodes)
	slices.Reverse(ir.Edges)
	if core.RenderDrawing(ir, nil) != dot {
		t.Error("the order of the parts changes the drawing")
	}
}
