package core

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

// boxes says where each part of a drawing goes. A part that is inside one other part is drawn in it. One that is inside
// several, such as a load balancer in two subnets, is drawn in the box that holds them all, and says which they are.
type boxes struct {
	in    map[string]string   // the box a part is drawn in, by part
	holds map[string][]string // the parts drawn in a box, sorted
	says  map[string][]string // the places a part has in words, because it is not drawn in them
}

func boxesOf(ir *IR, names map[string]string) boxes {
	b := boxes{in: map[string]string{}, holds: map[string][]string{}, says: map[string][]string{}}
	parts, places := map[string]bool{}, map[string]map[string]bool{}
	for _, n := range ir.Nodes {
		parts[n.ID] = true
	}
	for _, e := range ir.Edges {
		switch name := cmp.Or(names[e.To], e.To); {
		case e.Type != EdgeTypeContainedIn || e.From == e.To:
		case e.Resolution == ResolutionUnresolved || !parts[e.To]:
			b.says[e.From] = append(b.says[e.From], name+" (unresolved)")
		default:
			if places[e.From] == nil {
				places[e.From] = map[string]bool{}
			}
			places[e.From][e.To] = true
		}
	}

	say := func(id string, paths [][]string) {
		for _, p := range paths {
			b.says[id] = append(b.says[id], cmp.Or(names[p[len(p)-1]], p[len(p)-1]))
		}
	}
	// around is the boxes a part is in, the outermost first. A part that is in itself by way of others is in none.
	known, asking := map[string][]string{}, map[string]bool{}
	var around func(id string) []string
	around = func(id string) []string {
		if path, ok := known[id]; ok || asking[id] {
			return path
		}
		asking[id] = true
		var paths [][]string
		for _, place := range slices.Sorted(maps.Keys(places[id])) {
			paths = append(paths, append(slices.Clone(around(place)), place))
		}
		// A place that holds another place of the part says nothing more.
		paths = slices.DeleteFunc(paths, func(p []string) bool {
			return slices.ContainsFunc(paths, func(q []string) bool { return len(q) > len(p) && slices.Contains(q, p[len(p)-1]) })
		})
		var path []string // what all of them have in common
		for i, p := range paths {
			if i == 0 {
				path = p
			}
			n := 0
			for n < min(len(path), len(p)) && p[n] == path[n] {
				n++
			}
			path = path[:n]
		}
		if slices.Contains(path, id) {
			path = nil
		}
		if len(paths) > 1 || len(path) == 0 {
			say(id, paths)
		}
		known[id] = path
		return path
	}
	for _, id := range slices.Sorted(maps.Keys(parts)) {
		if path := around(id); len(path) > 0 {
			box := path[len(path)-1]
			b.in[id], b.holds[box] = box, append(b.holds[box], id)
		}
		slices.Sort(b.says[id])
	}
	return b
}

// inside reports whether a part is drawn in a box, or is it.
func (b boxes) inside(id, box string) bool {
	for ; id != "" && id != box; id = b.in[id] {
	}
	return id == box
}

// place is the line about where a part is that its label needs, or none.
func (b boxes) place(id string) []string {
	if len(b.says[id]) == 0 {
		return nil
	}
	return []string{"in " + dotText(strings.Join(slices.Compact(b.says[id]), ", "))}
}
