package main

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"preflight/pricing"
	"preflight/providers"
)

// networkFolder is how a citation of LoadNetwork begins the name of its file.
const networkFolder = "network/"

// downgrade marks every finding as unconfirmed in its file under root, and returns the files it changed. It changes
// all of them or, if anything is wrong, none.
func (r report) downgrade(root, day string) ([]string, error) {
	changed, read := map[string]int{}, map[string]int{} // pages of each site
	counted := map[string]bool{}
	for _, f := range r.gone {
		if !counted[f.URL] {
			counted[f.URL] = true
			changed[site(f.URL)]++
		}
	}
	for _, page := range r.read {
		read[site(page)]++
	}
	for _, s := range slices.Sorted(maps.Keys(changed)) {
		if changed[s] > 10 && changed[s]*10 > read[s] {
			return nil, fmt.Errorf("%d of %d pages of %s changed at once. That is more likely the site or this check than the facts, so nothing was marked", changed[s], read[s], s)
		}
	}

	before, after := map[string][]byte{}, map[string][]byte{}
	for _, f := range r.gone {
		cloud, name, _ := strings.Cut(f.File, "/")
		path := filepath.Join(root, "providers", cloud, "services", name)
		if strings.HasPrefix(name, networkFolder) {
			path = filepath.Join(root, "providers", cloud, name)
		}
		if f.File == pricingFacts {
			path = filepath.Join(root, filepath.FromSlash(pricingFacts))
		}
		if before[path] == nil {
			content, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			before[path], after[path] = content, content
		}
		marked, err := mark(after[path], f, day)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", f.File, f.Fact, err)
		}
		after[path] = marked
	}

	files := slices.Sorted(maps.Keys(after))
	folders := map[string]bool{}
	for _, path := range files {
		if path != filepath.Join(root, filepath.FromSlash(pricingFacts)) {
			folders[filepath.Dir(path)] = true
		}
	}
	write := func(contents map[string][]byte) (err error) {
		for _, path := range files {
			err = errors.Join(err, os.WriteFile(path, contents[path], 0o644))
		}
		return err
	}
	err := write(after)
	if facts, ok := after[filepath.Join(root, filepath.FromSlash(pricingFacts))]; ok && err == nil {
		_, err = pricing.ParseNoCharge(facts)
	}
	for folder := range folders {
		switch {
		case err != nil:
		case filepath.Base(folder)+"/" == networkFolder:
			_, err = providers.LoadNetwork(os.DirFS(folder))
		default:
			_, err = providers.LoadServices(os.DirFS(folder))
		}
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("the marked files do not load, so nothing was marked: %w", err), write(before))
	}
	return files, nil
}

func site(page string) string {
	_, rest, _ := strings.Cut(page, "://")
	host, _, _ := strings.Cut(rest, "/")
	return host
}

// mark adds "unconfirmed" to every place in one file that cites the finding, and changes nothing else in it.
func mark(content []byte, f finding, day string) ([]byte, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return nil, err
	}
	type place struct {
		key  *yaml.Node // the mark goes in front of this key
		flow bool       // whether the entry is written as {a: b, c: d}
	}
	var places []place
	found := false
	add := func(entry *yaml.Node, before string) {
		found = true
		if _, marked := field(entry, "unconfirmed"); marked == nil {
			key, _ := field(entry, before)
			places = append(places, place{key, entry.Style&yaml.FlowStyle != 0})
		}
	}
	var visit func(n *yaml.Node)
	visit = func(n *yaml.Node) {
		if n.Kind == yaml.MappingNode {
			_, url := field(n, "url")
			_, quote := field(n, "quote")
			_, items := field(n, "items")
			_, sources := field(n, "sources")
			switch {
			case f.Items == nil && url != nil && quote != nil && url.Value == f.URL && quote.Value == f.Quote:
				add(n, "checked")
			case f.Items != nil && items != nil && slices.Equal(texts(items), f.Items) && stands(sources, f.Citation):
				add(n, "count")
				for _, item := range items.Content {
					if _, text := field(item, "text"); slices.Contains(f.missing, text.Value) {
						add(item, "text")
					}
				}
			}
		}
		for _, c := range n.Content {
			visit(c)
		}
	}
	visit(&root)
	if len(root.Content) > 0 && f.Items == nil {
		addressEntries(root.Content[0], f.Citation, add)
	}
	if !found {
		return nil, errors.New("this citation is not in the file. Is it the file this command was built from?")
	}

	// From the end of the file to the start, so that no mark moves the next place.
	slices.SortFunc(places, func(a, b place) int {
		if a.key.Line != b.key.Line {
			return b.key.Line - a.key.Line
		}
		return b.key.Column - a.key.Column
	})
	lines := strings.SplitAfter(string(content), "\n")
	for _, p := range places {
		line, at := []rune(lines[p.key.Line-1]), p.key.Column-1
		text := "unconfirmed: " + day
		if p.flow {
			text += ", "
		} else {
			text += "\n" + strings.Repeat(" ", at)
		}
		lines[p.key.Line-1] = string(line[:at]) + text + string(line[at:])
	}
	return []byte(strings.Join(lines, "")), nil
}

// addressEntries finds the citation among what _addresses.yaml copies from tables of names. Those have no quote of their
// own: the page and the entry are in the fields that use them.
func addressEntries(root *yaml.Node, c providers.Citation, add func(entry *yaml.Node, before string)) {
	value := func(entry *yaml.Node, name string) string {
		if _, v := field(entry, name); v != nil {
			return v.Value
		}
		return ""
	}
	items := func(entry *yaml.Node, name string) []*yaml.Node {
		if _, v := field(entry, name); v != nil {
			return v.Content
		}
		return nil
	}
	_, table := field(root, "endpoint_names")
	if table == nil {
		return
	}
	page, prefix := value(table, "url"), value(table, "prefix")
	if c.URL == page && c.Quote == prefix {
		add(table, "checked")
	}
	has := func(names []*yaml.Node) bool {
		return slices.ContainsFunc(names, func(n *yaml.Node) bool { return prefix+n.Value == c.Quote })
	}
	for _, service := range items(root, "services") {
		for _, name := range items(service, "names") {
			public := c.URL == value(name, "page") && c.Quote == value(name, "public_address")
			endpoint := c.URL == cmp.Or(value(name, "endpoint_page"), page) && c.Quote == prefix+value(name, "name") && len(items(name, "endpoints")) > 0
			if public || endpoint {
				add(name, "checked")
			}
		}
		if c.URL == page && has(items(service, "other_names")) {
			add(service, "other_names")
		}
		for _, on := range items(service, "other_names_on") {
			if c.URL == value(on, "page") && has(items(on, "names")) {
				add(on, "checked")
			}
		}
	}
}

// stands reports whether a list has the first of its quotes where the citation says.
func stands(sources *yaml.Node, c providers.Citation) bool {
	if sources == nil || len(sources.Content) == 0 {
		return false
	}
	first := meant(sources.Content[0])
	_, url := field(first, "url")
	_, quote := field(first, "quote")
	return url != nil && quote != nil && url.Value == c.URL && quote.Value == c.Quote
}

func texts(items *yaml.Node) []string {
	var out []string
	for _, item := range items.Content {
		if _, text := field(item, "text"); text != nil {
			out = append(out, text.Value)
		}
	}
	return out
}

func field(entry *yaml.Node, name string) (key, value *yaml.Node) {
	for i := 0; i+1 < len(entry.Content) && entry.Kind == yaml.MappingNode; i += 2 {
		if entry.Content[i].Value == name {
			return entry.Content[i], meant(entry.Content[i+1])
		}
	}
	return nil, nil
}

// meant is the entry that an alias stands for, or the entry itself.
func meant(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode {
		return n.Alias
	}
	return n
}
