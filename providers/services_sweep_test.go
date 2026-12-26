package providers

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"go.yaml.in/yaml/v3"

	"preflight/core"
)

// The sweeps change the real data in every place they can, one place at a time, so they grow with the data without
// anybody adding cases. They have to stay quick with a hundred records: a change is decoded and checked against its
// own file first, and only a change that means something is asked about.

type sweep struct {
	raw   rawServices
	trees map[string]*yaml.Node
	data  ServiceData
}

// swept is everything the sweeps change: both clouds, and the example in the guide, which uses every part of the format.
func swept(t *testing.T) map[string]sweep {
	t.Helper()
	// Every change loads all the records again and throws them away. With so little kept, the usual collector would run
	// all the time. Letting one gigabyte of it pile up first takes a third off the time.
	percent, limit := debug.SetGCPercent(-1), debug.SetMemoryLimit(1<<30)
	t.Cleanup(func() { debug.SetGCPercent(percent); debug.SetMemoryLimit(limit) })
	return map[string]sweep{"aws": newSweep(t, os.DirFS("aws/services")), "azure": newSweep(t, os.DirFS("azure/services")), "example": newSweep(t, readmeExample(t))}
}

func newSweep(t *testing.T, files fs.FS) sweep {
	t.Helper()
	files = withoutMarks(t, files) // the sweeps make their own, and each one that is there makes every load slower
	s := sweep{trees: map[string]*yaml.Node{}}
	var err error
	if s.raw, err = parseServices(files); err != nil {
		t.Fatal(err)
	}
	if s.data, err = s.raw.build(); err != nil {
		t.Fatal(err)
	}
	names := []string{directoryName}
	if len(s.raw.groups) > 0 {
		names = append(names, groupsName)
	}
	for _, f := range s.raw.files {
		names = append(names, f.file)
	}
	for _, name := range names {
		content, err := fs.ReadFile(files, name)
		if err != nil {
			t.Fatal(err)
		}
		var root yaml.Node
		if err := yaml.Unmarshal(content, &root); err != nil {
			t.Fatal(err)
		}
		plain(&root)
		s.trees[name] = &root
	}
	return s
}

// plain replaces aliases with copies, so a change to one place stays in one place.
func plain(n *yaml.Node) {
	for i, c := range n.Content {
		if c.Kind == yaml.AliasNode {
			n.Content[i] = deepCopy(c.Alias)
		}
		n.Content[i].Anchor = ""
		plain(n.Content[i])
	}
}

func deepCopy(n *yaml.Node) *yaml.Node {
	c := *n
	c.Content = make([]*yaml.Node, len(n.Content))
	for i, child := range n.Content {
		c.Content[i] = deepCopy(child)
	}
	return &c
}

// place is one entry of a mapping or a sequence: the way down from the root of its file, by index.
type place struct {
	file, what string
	path       []int
	inMapping  bool
}

func (s sweep) places() []place {
	var out []place
	for _, file := range slices.Sorted(maps.Keys(s.trees)) {
		var walk func(n *yaml.Node, path []int, what string)
		walk = func(n *yaml.Node, path []int, what string) {
			for i, c := range n.Content {
				here, inMapping := what, n.Kind == yaml.MappingNode
				down := append(slices.Clone(path), i)
				switch {
				case inMapping && i%2 == 1:
					here += "." + n.Content[i-1].Value
				case inMapping:
					out = append(out, place{file, what + "." + c.Value, down, true})
				case n.Kind == yaml.SequenceNode:
					here = fmt.Sprintf("%s[%d]", what, i)
					out = append(out, place{file, here, down, false})
				}
				walk(c, down, here)
			}
		}
		walk(s.trees[file], nil, "")
	}
	return out
}

// with loads the folder with one place changed.
func (s sweep) with(p place, change func(parent *yaml.Node, i int)) (ServiceData, error) {
	root := deepCopy(s.trees[p.file])
	parent, last := root, len(p.path)-1
	for _, i := range p.path[:last] {
		parent = parent.Content[i]
	}
	change(parent, p.path[last])
	content, err := yaml.Marshal(root)
	if err != nil {
		return ServiceData{}, err
	}
	raw := s.raw
	switch p.file {
	case directoryName:
		raw.directory = directoryFile{}
		err = decodeStrict(content, &raw.directory)
	case groupsName:
		var g groupsFile
		err = decodeStrict(content, &g)
		raw.groups = g.Groups
	default:
		i := slices.IndexFunc(raw.files, func(f serviceFile) bool { return f.file == p.file })
		raw.files = slices.Clone(raw.files)
		raw.files[i] = serviceFile{file: p.file}
		if err = decodeStrict(content, &raw.files[i]); err == nil {
			// Its own file refuses most changes. The rest of the folder need not be read for that.
			b := raw.prepare()
			b.record(&raw.files[i])
			if len(b.problems) > 0 {
				return ServiceData{}, b.problems[0]
			}
		}
	}
	if err != nil {
		return ServiceData{}, err
	}
	return raw.build()
}

func drop(parent *yaml.Node, i int) {
	width := 1
	if parent.Kind == yaml.MappingNode {
		width = 2
	}
	parent.Content = slices.Delete(parent.Content, i, i+width)
}

func misspell(parent *yaml.Node, i int) { parent.Content[i].Value += "x" }

func inParallel(n int, do func(i int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
				do(i)
			}
		})
	}
	wg.Wait()
}

// ends lists every reviewed identity with every full set of settings. Settings left open need no question of their
// own in the sweeps: "possible" and "not supported" are only said when every full set agrees.
func (s sweep) ends() []core.ConnectionEnd { return reviewedEnds(s.data.Services) }

// refs lists every other end a record writes about.
func refs(r *core.ServiceRecord) []core.ServiceRef {
	var out []core.ServiceRef
	for _, c := range r.Connections {
		out = append(out, slices.Concat(c.To, c.From, c.MaybeAlso)...)
	}
	for _, n := range r.NotSupported {
		out = append(out, slices.Concat(n.To, n.From)...)
	}
	for _, l := range r.ClosedLists {
		out = append(out, l.Items...)
	}
	return out
}

// kind describes an end to a service that neither names it nor is named by it: all that is left is what it takes,
// whether it runs code, its rules about kinds of service, its complete lists and its surveys.
func kind(s core.CatalogueService, settings map[string]string) string {
	s = bones(s)
	r := *s.Record
	general := func(in []core.ServiceRef) []core.ServiceRef {
		return slices.DeleteFunc(slices.Clone(in), func(r core.ServiceRef) bool { return r.ID != "" })
	}
	r.ID, r.Settings = "", nil
	var connections []core.DocumentedConnection
	for _, c := range r.Connections {
		c.To, c.From, c.MaybeAlso, c.Mechanism, c.Summary = general(c.To), general(c.From), general(c.MaybeAlso), "", ""
		if len(c.To)+len(c.From)+len(c.MaybeAlso) > 0 {
			connections = append(connections, c)
		}
	}
	r.Connections = connections
	for i, l := range r.ClosedLists {
		r.ClosedLists[i].Items, r.ClosedLists[i].Mechanisms, r.ClosedLists[i].Summary = general(l.Items), nil, ""
	}
	r.NotSupported = slices.DeleteFunc(r.NotSupported, func(n core.UnsupportedConnection) bool {
		return len(general(n.To))+len(general(n.From)) == 0
	})
	out, err := json.Marshal([]any{s.Provider, s.Role, settings, r})
	if err != nil {
		panic(err)
	}
	return string(out)
}

// partners picks the ends worth asking about when a service changes: every end that it names, that names it or that
// shares its record, and one of each kind of all the others. standsFor says which end answers for each one left out.
func (s sweep) partners(ends []core.ConnectionEnd) (partners map[string][]int, standsFor map[string]map[int]int) {
	services := map[string]core.CatalogueService{}
	named := map[string]map[string]bool{}
	for _, service := range s.data.Services {
		services[service.ID] = service
		if service.Record != nil {
			named[service.ID] = map[string]bool{service.ID: true}
			for _, r := range refs(service.Record) {
				named[service.ID][r.ID] = true
			}
		}
	}
	kinds := make([]string, len(ends))
	for i, end := range ends {
		kinds[i] = kind(services[end.ServiceID], end.Settings)
	}
	partners, standsFor = map[string][]int{}, map[string]map[int]int{}
	for id := range named {
		standsFor[id] = map[int]int{}
		first := map[string]int{}
		for i, end := range ends {
			related := named[id][end.ServiceID] || named[end.ServiceID][id] || services[id].Record.ID == services[end.ServiceID].Record.ID
			if one, ok := first[kinds[i]]; ok && !related {
				standsFor[id][i] = one
				continue
			}
			if !related {
				first[kinds[i]] = i
			}
			partners[id] = append(partners[id], i)
		}
	}
	return partners, standsFor
}

// everyUse is every way an arrow that can carry traffic can be drawn, and what a resource that is a connection can state.
func everyUse() []core.ConnectionQuestion {
	out := []core.ConnectionQuestion{{Edge: core.EdgeTypeReplicatesTo}}
	for _, edge := range []core.EdgeType{core.EdgeTypeRoutesTo, core.EdgeTypeAuthenticatesVia} {
		for _, purpose := range append([]string{""}, core.ConnectionUses()...) {
			out = append(out, core.ConnectionQuestion{Edge: edge, Purpose: purpose})
		}
	}
	for _, purpose := range core.ConnectionUses() {
		out = append(out, core.ConnectionQuestion{Edge: core.EdgeTypeRoutesTo, Purpose: purpose, ByResource: true})
	}
	return out
}

// bones is what a verdict can depend on: a service without its citations and its wording.
func bones(s core.CatalogueService) core.CatalogueService {
	if s.Record == nil {
		return s
	}
	r := *s.Record
	r.RunsCustomerCode = core.CitedAnswer{Yes: r.RunsCustomerCode.Yes}
	r.Accepts = slices.Clone(r.Accepts)
	for i := range r.Accepts {
		r.Accepts[i].Conditions, r.Accepts[i].Evidence, r.Accepts[i].Port = nil, nil, nil
	}
	r.Connections = slices.Clone(r.Connections)
	for i := range r.Connections {
		r.Connections[i].Conditions, r.Connections[i].Evidence = nil, nil
	}
	r.NotSupported = slices.Clone(r.NotSupported)
	for i := range r.NotSupported {
		r.NotSupported[i].Evidence = nil
	}
	r.ClosedLists = slices.Clone(r.ClosedLists)
	for i := range r.ClosedLists {
		r.ClosedLists[i].Evidence = nil
	}
	survey := func(s *core.ServiceSurvey) *core.ServiceSurvey {
		if s == nil {
			return nil
		}
		c := *s
		c.Evidence, c.Fix, c.Exceptions = nil, "", slices.Clone(c.Exceptions)
		for i := range c.Exceptions {
			c.Exceptions[i].Evidence = nil
		}
		return &c
	}
	r.Outbound, r.Inbound = survey(r.Outbound), survey(r.Inbound)
	s.Record = &r
	return s
}

// Deleting any one thing from the data either stops the catalogue loading or leaves every answer no bolder than it
// was. A gap may hide a "possible" or a refusal; it must never create one.
func TestServices_AGapNeverMakesAnAnswerBolder(t *testing.T) {
	for cloud, s := range swept(t) {
		full := core.NewServiceCatalogue(s.data.Services)
		ends, uses := s.ends(), everyUse()
		ask := func(cat core.ServiceCatalogue, from, to, use int) (core.ConnectionQuestion, core.ConnectionCheck) {
			q := uses[use]
			q.Source, q.Target = ends[from], ends[to]
			return q, core.CheckConnection(cat, q)
		}
		was := make([][]core.ConnectionVerdict, len(ends))
		inParallel(len(ends), func(from int) {
			for to := range ends {
				for use := range uses {
					_, got := ask(full, from, to, use)
					was[from] = append(was[from], got.Verdict)
				}
			}
		})
		answers := func(from, to int) []core.ConnectionVerdict { return was[from][to*len(uses) : (to+1)*len(uses)] }

		// One end may answer for another only if the two really do get the same answers.
		partners, standsFor := s.partners(ends)
		for a := range ends {
			for b, one := range standsFor[ends[a].ServiceID] {
				if !slices.Equal(answers(a, b), answers(a, one)) || !slices.Equal(answers(b, a), answers(one, a)) {
					t.Fatalf("%s: %v does not stand for %v next to %v", cloud, ends[one], ends[b], ends[a])
				}
			}
		}

		before := map[string]core.CatalogueService{}
		for _, service := range s.data.Services {
			before[service.ID] = bones(service)
		}
		places := s.places()
		var loaded, asked atomic.Int64
		inParallel(len(places), func(i int) {
			data, err := s.with(places[i], drop)
			if err != nil {
				return
			}
			loaded.Add(1)
			cat := core.NewServiceCatalogue(data.Services)
			changed := map[string]bool{}
			for _, id := range full.IDs() {
				if after, ok := cat.Service(id); !ok || !reflect.DeepEqual(bones(after), before[id]) {
					changed[id] = true
				}
			}
			check := func(from, to int) bool {
				for use := range uses {
					asked.Add(1)
					q, got := ask(cat, from, to, use)
					before := answers(from, to)[use]
					if bold := got.Verdict == core.ConnectionPossible || got.Verdict == core.ConnectionNotSupported; bold && got.Verdict != before {
						t.Errorf("%s without %s: %+v was %s and became %s: %s", places[i].file, places[i].what, q, before, got.Verdict, got.Reason)
						return false
					}
				}
				return true
			}
			for a := range ends {
				if !changed[ends[a].ServiceID] {
					continue
				}
				for _, b := range partners[ends[a].ServiceID] {
					if !check(a, b) || !check(b, a) {
						return
					}
				}
			}
		})
		t.Logf("%s: %d deletions, %d still loaded, %d questions", cloud, len(places), loaded.Load(), asked.Load())
		if cloud == "aws" && (len(places) < 3000 || loaded.Load() < 100 || asked.Load() < 10000) ||
			cloud == "azure" && (len(places) < 1000 || loaded.Load() < 100 || asked.Load() < 10000) {
			t.Errorf("the sweep is not reaching the data")
		}
	}
}

// A misspelled key is refused wherever it is.
func TestServices_MisspelledKeysAreRefused(t *testing.T) {
	for cloud, s := range swept(t) {
		places := slices.DeleteFunc(s.places(), func(p place) bool { return !p.inMapping })
		inParallel(len(places), func(i int) {
			if _, err := s.with(places[i], misspell); err == nil {
				t.Errorf("%s: misspelling %s was accepted", places[i].file, places[i].what)
			}
		})
		if cloud == "aws" && len(places) < 1000 || cloud == "azure" && len(places) < 500 {
			t.Errorf("the sweep is not reaching the data: %d keys", len(places))
		}
	}
}

// The sweeps are only worth something if a change really is made and really is noticed.
func TestSweep_NoticesAChange(t *testing.T) {
	s := newSweep(t, os.DirFS("aws/services"))
	i := slices.IndexFunc(s.places(), func(p place) bool { return strings.HasSuffix(p.what, ".maybe_also[0]") })
	if i < 0 {
		t.Fatal("no maybe_also to delete")
	}
	data, err := s.with(s.places()[i], drop)
	if err != nil {
		t.Fatal(err)
	}
	for j, service := range data.Services {
		if !reflect.DeepEqual(bones(service), bones(s.data.Services[j])) {
			return
		}
	}
	t.Errorf("deleting %s changed nothing", s.places()[i].what)
}
