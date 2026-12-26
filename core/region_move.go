package core

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// RegionMove is what changing the region of a project means for the parts that are drawn in the old one.
type RegionMove struct {
	// Says is what stands in the old region, or "" when nothing does.
	Says string `json:"says"`
	// Stays says for each part why the change leaves it where it is.
	Stays []string `json:"stays"`
	// Change moves the rest to the same place in the new region.
	Change CanvasChange `json:"change"`
}

// MoveRegion works out what a change of region touches. A zone is its region and a letter, so a subnet goes to the same
// letter; when the new region has no such zone to choose from, it stays. What names the region itself names the new one.
func MoveRegion(facts NetworkFacts, doc CanvasDocument, from, to string) RegionMove {
	out := RegionMove{Stays: []string{}, Change: CanvasChange{ReplaceNodes: []CanvasNode{}, AddNodes: []CanvasNode{}, AddEdges: []CanvasEdge{}, RemoveEdges: []string{}}}
	if from == "" || to == "" || from == to {
		return out
	}
	region, known := facts.region(to)
	subnets, others := 0, 0
	for _, n := range doc.Nodes {
		moved := false
		if letter, ok := strings.CutPrefix(n.AvailabilityZone, from); ok && zoneLetter(letter) {
			subnets++
			if known && !slices.Contains(region.Zones, to+letter) {
				out.Stays = append(out.Stays, fmt.Sprintf("%s stays in %s, because %s has no zone with this letter to choose from.", nameOf(n), n.AvailabilityZone, region.Name))
			} else {
				n.AvailabilityZone, moved = to+letter, true
			}
		}
		sizing, inSizing := namingRegion(n.Sizing, from, to)
		settings, inSettings := namingRegion(n.ServiceSettings, from, to)
		if inSizing || inSettings {
			n.Sizing, n.ServiceSettings, moved = sizing, settings, true
			others++
		}
		if moved {
			out.Change.ReplaceNodes = append(out.Change.ReplaceNodes, n)
		}
	}
	switch {
	case subnets > 0 && others > 0:
		out.Says = fmt.Sprintf("%s of %s, and %s it.", inZones(subnets), from, partsName(others, "other "))
	case subnets > 0:
		out.Says = fmt.Sprintf("%s of %s.", inZones(subnets), from)
	case others > 0:
		out.Says = fmt.Sprintf("%s %s.", partsName(others, ""), from)
	}
	return out
}

func zoneLetter(s string) bool { return len(s) == 1 && s[0] >= 'a' && s[0] <= 'z' }

func nameOf(n CanvasNode) string {
	if n.Label != "" {
		return n.Label
	}
	return n.ID
}

func inZones(n int) string {
	if n == 1 {
		return "1 subnet is in a zone"
	}
	return fmt.Sprintf("%d subnets are in zones", n)
}

func partsName(n int, other string) string {
	if n == 1 {
		return "1 " + other + "part names"
	}
	return fmt.Sprintf("%d %sparts name", n, other)
}

// namingRegion is values with the new region wherever one names the old one, as a whole or as a piece between dots.
func namingRegion(values map[string]string, from, to string) (map[string]string, bool) {
	var out map[string]string
	for key, value := range values {
		pieces := strings.Split(value, ".")
		if !slices.Contains(pieces, from) {
			continue
		}
		for i, p := range pieces {
			if p == from {
				pieces[i] = to
			}
		}
		if out == nil {
			out = maps.Clone(values)
		}
		out[key] = strings.Join(pieces, ".")
	}
	if out == nil {
		return values, false
	}
	return out, true
}
