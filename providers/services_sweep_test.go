package providers

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"reflect"
	"regexp"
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
// anybody adding cases. They have to stay quick with hundreds of records: a change is decoded and checked against its
// own file first, only a change that means something is asked about, and only of the services that it can matter to.
// For a part of the changes a sweep takes none of these shortcuts, and must come to the same result.

type sweep struct {
	raw   rawServices
	trees map[string]*yaml.Node
	data  ServiceData
	files []checkedFile // in the order of raw.files
	// ready is the builder before it has checked any file. What it read from the directory and the groups never changes
	// after that, so a change to one record does not read them again.
	ready *serviceBuilder
}

// checkedFile is what the loader made of one file, before it looked at the others.
type checkedFile struct {
	record    core.ServiceRecord
	bones     core.CatalogueService
	usedValue map[string]bool
	usedGroup map[string]bool
}

// swept is everything the sweeps change: both clouds, and the example in the guide, which uses every part of the format.
func swept(t *testing.T) map[string]sweep {
	t.Helper()
	// Every change makes records and answers and throws them away. With so little kept, the usual collector would run all
	// the time, so let one gigabyte of it pile up first.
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
	s.ready = s.raw.prepare()
	for i := range s.raw.files {
		b := s.raw.prepare()
		r := b.record(&s.raw.files[i])
		s.files = append(s.files, checkedFile{*r, bones(core.CatalogueService{Record: r}), b.usedValue, b.usedGroup})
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

// changed is a file with one place changed. Only the way down to that place is copied: nothing writes on the rest.
func (s sweep) changed(p place, change func(parent *yaml.Node, i int)) *yaml.Node {
	own := func(n *yaml.Node) *yaml.Node {
		c := *n
		c.Content = slices.Clone(n.Content)
		return &c
	}
	root := own(s.trees[p.file])
	parent, last := root, len(p.path)-1
	for at, i := range p.path {
		parent.Content[i] = own(parent.Content[i])
		if at < last {
			parent = parent.Content[i]
		}
	}
	change(parent, p.path[last])
	return root
}

// with loads the folder with one place changed.
func (s sweep) with(p place, change func(parent *yaml.Node, i int)) (ServiceData, error) {
	content, err := yaml.Marshal(s.changed(p, change))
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
		raw.files = slices.Clone(raw.files)
		i := slices.IndexFunc(raw.files, func(f serviceFile) bool { return f.file == p.file })
		raw.files[i] = serviceFile{file: p.file}
		err = decodeStrict(content, &raw.files[i])
	}
	if err != nil {
		return ServiceData{}, err
	}
	return raw.build()
}

// builder checks files that review the same services as the real ones.
func (s sweep) builder(files []serviceFile) *serviceBuilder {
	b := *s.ready
	b.outside, b.usedValue, b.usedGroup, b.lost = maps.Clone(b.outside), map[string]bool{}, map[string]bool{}, map[core.ConnectionEvidence]bool{}
	b.citations, b.problems = slices.Clone(b.citations), slices.Clone(b.problems)
	b.owner = make(map[string]*serviceFile, len(s.ready.owner))
	for i := range files {
		b.claimIdentities(&files[i])
	}
	return &b
}

// everyFile stands for "any record may have changed".
const everyFile = -1

// quickly does the same as with for a change that brings in no new key, and leaves out the work that cannot come out
// differently. When the changed file still says the same, for example after a condition is gone, it gives the data as
// it was. It also says which file is the only one whose record can be another, or everyFile.
func (s sweep) quickly(p place, change func(parent *yaml.Node, i int)) (ServiceData, int, error) {
	at := slices.IndexFunc(s.raw.files, func(f serviceFile) bool { return f.file == p.file })
	if at < 0 {
		data, err := s.with(p, change)
		return data, everyFile, err
	}
	raw := s.raw
	raw.files = slices.Clone(raw.files)
	was, is := &s.raw.files[at], &raw.files[at]
	*is = serviceFile{file: p.file}
	if err := s.changed(p, change).Decode(is); err != nil {
		return ServiceData{}, at, err
	}
	sameServices := slices.Equal(was.ids(), is.ids())
	var b *serviceBuilder
	if sameServices {
		b = s.builder(raw.files)
	} else {
		b = raw.prepare()
	}
	r := b.record(is)
	if len(b.problems) > 0 { // its own file refuses most changes
		return ServiceData{}, at, b.problems[0]
	}
	if !sameServices || !reflect.DeepEqual(was.Settings, is.Settings) || !reflect.DeepEqual(was.Also, is.Also) {
		data, err := raw.build() // the other files are checked against these
		return data, everyFile, err
	}
	if !b.marked && reflect.DeepEqual(bones(core.CatalogueService{Record: r}), s.files[at].bones) {
		return s.data, at, nil
	}
	records := make([]*core.ServiceRecord, len(raw.files))
	for i, f := range s.files {
		if i == at {
			records[i] = r
			continue
		}
		f.record.Connections = slices.Clone(f.record.Connections) // finish writes on them
		records[i] = &f.record
		maps.Copy(b.usedValue, f.usedValue)
		maps.Copy(b.usedGroup, f.usedGroup)
	}
	data, err := b.finish(raw, records)
	if b.marked {
		at = everyFile // other records may cite the marked words as well
	}
	return data, at, err
}

// sameAsWith checks that quickly really does the same.
func (s sweep) sameAsWith(p place, change func(parent *yaml.Node, i int), data ServiceData, err error) error {
	all, allErr := s.with(p, change)
	switch {
	case err != nil && allErr == nil:
		return fmt.Errorf("only the quick load refuses it: %w", err)
	case err != nil || allErr != nil && reflect.DeepEqual(data.Services, s.data.Services): // nothing to ask about
		return nil
	case allErr != nil:
		return fmt.Errorf("only a whole load refuses it: %w", allErr)
	}
	for i := range all.Services {
		if !reflect.DeepEqual(bones(all.Services[i]), bones(data.Services[i])) {
			return fmt.Errorf("a whole load has another %s than the quick one", all.Services[i].ID)
		}
	}
	return nil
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

// about is what a record says about one other service, or with "" about kinds of service.
func about(id string, r core.ServiceRecord) (connections []core.DocumentedConnection, refused []core.UnsupportedConnection, lists []core.ClosedList) {
	only := func(in []core.ServiceRef) []core.ServiceRef {
		return slices.DeleteFunc(slices.Clone(in), func(r core.ServiceRef) bool { return r.ID != id })
	}
	for _, c := range r.Connections {
		c.To, c.From, c.MaybeAlso, c.Mechanism, c.Summary = only(c.To), only(c.From), only(c.MaybeAlso), "", ""
		if len(c.To)+len(c.From)+len(c.MaybeAlso) > 0 {
			connections = append(connections, c)
		}
	}
	for _, n := range r.NotSupported {
		n.To, n.From = only(n.To), only(n.From)
		if len(n.To)+len(n.From) > 0 {
			refused = append(refused, n)
		}
	}
	for _, l := range r.ClosedLists {
		// A complete list is also about everybody who is not on it.
		if l.Items, l.Mechanisms, l.Summary = only(l.Items), nil, ""; id == "" || len(l.Items) > 0 {
			lists = append(lists, l)
		}
	}
	return connections, refused, lists
}

func asText(facts ...any) string {
	out, err := json.Marshal(facts)
	if err != nil {
		panic(err)
	}
	return string(out)
}

// kind describes an end to a service that neither names it nor is named by it: all that is left is what it takes,
// whether it runs code, its rules about kinds of service, its complete lists and its surveys.
func kind(s core.CatalogueService, settings map[string]string) string {
	r := *bones(s).Record
	r.ID = ""
	if len(settings) > 0 {
		r.Settings = nil // every one of them is stated
	}
	r.Connections, r.NotSupported, r.ClosedLists = about("", r)
	return asText(s.Provider, s.Role, settings, r)
}

// facts splits the bones of a service by the other service that they are about. Under "" is what matters to everybody.
func facts(s core.CatalogueService) map[string]string {
	if s.Record == nil {
		return map[string]string{"": ""}
	}
	r := *s.Record
	out := map[string]string{}
	for _, ref := range refs(&r) {
		out[ref.ID] = ""
	}
	for id := range out {
		connections, refused, lists := about(id, r)
		out[id] = asText(connections, refused, lists)
	}
	r.Connections, r.NotSupported, r.ClosedLists = about("", r)
	s.Record = &r
	out[""] = asText(s)
	return out
}

// crowd knows which ends are worth asking about when a service changes.
type crowd struct {
	ends  []core.ConnectionEnd
	kinds []string // of every end
	// By service: every end that it names, that names it or that shares its record, and one of each kind of the rest.
	related, others map[string][]int
	standsFor       map[string]map[int]int // which end answers for each one left out
}

func (s sweep) crowd(ends []core.ConnectionEnd) crowd {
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
	c := crowd{ends: ends, related: map[string][]int{}, others: map[string][]int{}, standsFor: map[string]map[int]int{}}
	for _, end := range ends {
		c.kinds = append(c.kinds, kind(services[end.ServiceID], end.Settings))
	}
	for id := range named {
		c.standsFor[id] = map[int]int{}
		first := map[string]int{}
		for i, end := range ends {
			if named[id][end.ServiceID] || named[end.ServiceID][id] || services[id].Record.ID == services[end.ServiceID].Record.ID {
				c.related[id] = append(c.related[id], i)
			} else if one, ok := first[c.kinds[i]]; ok {
				c.standsFor[id][i] = one
			} else {
				first[c.kinds[i]] = i
				c.others[id] = append(c.others[id], i)
			}
		}
	}
	return c
}

// changed says what is no longer the same about a service: something that matters to everybody, or only to some.
type changed struct {
	everybody bool
	services  map[string]bool
}

// standing is what there was before a change, by service.
type standing struct {
	bones map[string]core.CatalogueService
	facts map[string]map[string]string
}

func (s sweep) standing() standing {
	out := standing{map[string]core.CatalogueService{}, map[string]map[string]string{}}
	for _, service := range s.data.Services {
		out.bones[service.ID], out.facts[service.ID] = bones(service), facts(bones(service))
	}
	return out
}

// changesIn compares what quickly gives with what there was before: with only one file changed, just the services it
// reviews. With proof it compares all of them, and has to find the same.
func (s sweep) changesIn(before standing, data ServiceData, file int, proof bool) (map[string]changed, error) {
	if file == everyFile {
		return before.changes(data.Services), nil
	}
	ids := s.raw.files[file].ids()
	own := slices.DeleteFunc(slices.Clone(data.Services), func(c core.CatalogueService) bool { return !slices.Contains(ids, c.ID) })
	if len(own) != len(ids) {
		return nil, fmt.Errorf("%d of the %d services of %s are left", len(own), len(ids), s.raw.files[file].file)
	}
	out := before.changesOf(own, map[string]changed{})
	if proof {
		if all := before.changes(data.Services); !reflect.DeepEqual(all, out) {
			return nil, fmt.Errorf("the sweep would have looked at %d changed services, and there are %d", len(out), len(all))
		}
	}
	return out, nil
}

// changes compares the services with what they were before.
func (before standing) changes(after []core.CatalogueService) map[string]changed {
	out := map[string]changed{}
	for id := range before.facts {
		out[id] = changed{everybody: true} // it is gone, unless it turns up below
	}
	return before.changesOf(after, out)
}

func (before standing) changesOf(after []core.CatalogueService, out map[string]changed) map[string]changed {
	for _, service := range after {
		c := changed{services: map[string]bool{}}
		for _, u := range service.Unconfirmed {
			c.services[u.To] = true
		}
		service.Unconfirmed = nil
		if service = bones(service); !reflect.DeepEqual(service, before.bones[service.ID]) {
			was, is := before.facts[service.ID], facts(service)
			c.everybody = was[""] != is[""]
			for id := range was {
				c.services[id] = c.services[id] || was[id] != is[id]
			}
			for id := range is {
				c.services[id] = c.services[id] || was[id] != is[id]
			}
		} else if len(c.services) == 0 {
			delete(out, service.ID)
			continue
		}
		out[service.ID] = c
	}
	return out
}

var anyIndex = regexp.MustCompile(`\[\d+\]`)

// proofs picks the places where a sweep also does everything that its shortcuts leave out, and has to find nothing
// there: at least ten of each part of the format, or all if there are fewer.
func proofs(places []place) []bool {
	total, seen := map[string]int{}, map[string]int{}
	part := func(p place) string { return anyIndex.ReplaceAllString(p.what, "[]") }
	for _, p := range places {
		total[part(p)]++
	}
	out := make([]bool, len(places))
	for i, p := range places {
		out[i] = seen[part(p)]%max(1, total[part(p)]/10) == 0
		seen[part(p)]++
	}
	return out
}

// pairs asks about the pairs of ends that a change concerns, in both directions. With proof it also asks about pairs
// that it does not, which must all have the same answer as before.
func (c crowd) pairs(changes map[string]changed, proof bool, ask func(a, b int, concerned bool) bool) {
	for a, end := range c.ends {
		change, ok := changes[end.ServiceID]
		if !ok {
			continue
		}
		worthAsking := make([]bool, len(c.ends))
		for _, b := range slices.Concat(c.related[end.ServiceID], c.others[end.ServiceID]) {
			worthAsking[b] = true
		}
		for b, other := range c.ends {
			back, both := changes[other.ServiceID]
			if both && b < a {
				continue // already asked from the other side
			}
			asked := both || worthAsking[b]
			concerned := change.services[other.ServiceID] || back.services[end.ServiceID] || asked && (change.everybody || back.everybody)
			if !concerned && !(asked && proof) {
				continue
			}
			if !ask(a, b, concerned) || a != b && !ask(b, a, concerned) {
				return
			}
		}
	}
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

// bones is what a verdict can depend on: a service without its citations, its wording and its addresses.
func bones(s core.CatalogueService) core.CatalogueService {
	if s.Record == nil {
		return s
	}
	r := *s.Record
	r.RunsCustomerCode = core.CitedAnswer{Yes: r.RunsCustomerCode.Yes, OnlyInJobs: r.RunsCustomerCode.OnlyInJobs}
	r.Address, r.CallsFrom, r.MayAccept = nil, nil, nil // only a trace asks about these
	r.Accepts = slices.Clone(r.Accepts)
	for i := range r.Accepts {
		a := &r.Accepts[i]
		a.Conditions, a.Evidence, a.Port = nil, nil, nil
		if a.NamedCallersOnly != "" {
			a.NamedCallersOnly = "a reason"
		}
	}
	r.Connections = slices.Clone(r.Connections)
	for i := range r.Connections {
		r.Connections[i].Conditions, r.Connections[i].OnlyFor, r.Connections[i].Evidence = nil, nil, nil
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
			return q, core.CheckConnectionWithoutHint(cat, q)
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
		crowd := s.crowd(ends)
		for a := range ends {
			for b, one := range crowd.standsFor[ends[a].ServiceID] {
				if !slices.Equal(answers(a, b), answers(a, one)) || !slices.Equal(answers(b, a), answers(one, a)) {
					t.Fatalf("%s: %v does not stand for %v next to %v", cloud, ends[one], ends[b], ends[a])
				}
			}
		}

		before := s.standing()
		places := s.places()
		proof := proofs(places)
		var loaded, asked, unchanged atomic.Int64
		inParallel(len(places), func(i int) {
			data, file, err := s.quickly(places[i], drop)
			if proof[i] {
				if err := s.sameAsWith(places[i], drop, data, err); err != nil {
					t.Errorf("%s without %s: %v", places[i].file, places[i].what, err)
				}
			}
			if err != nil {
				return
			}
			loaded.Add(1)
			changes, err := s.changesIn(before, data, file, proof[i])
			if err != nil {
				t.Errorf("%s without %s: %v", places[i].file, places[i].what, err)
			}
			if len(changes) == 0 {
				return
			}
			cat := core.NewServiceCatalogue(data.Services)
			crowd.pairs(changes, proof[i], func(from, to int, concerned bool) bool {
				for use := range uses {
					asked.Add(1)
					q, got := ask(cat, from, to, use)
					before := answers(from, to)[use]
					if bold := got.Verdict == core.ConnectionPossible || got.Verdict == core.ConnectionNotSupported; bold && got.Verdict != before {
						t.Errorf("%s without %s: %+v was %s and became %s: %s", places[i].file, places[i].what, q, before, got.Verdict, got.Reason)
						return false
					}
					if concerned {
						continue
					}
					if unchanged.Add(1); got.Verdict != before {
						t.Errorf("%s without %s: %+v was %s and became %s, and the sweep would not have asked", places[i].file, places[i].what, q, before, got.Verdict)
						return false
					}
				}
				return true
			})
		})
		t.Logf("%s: %d deletions, %d still loaded, %d questions, %d of them only to see that nothing changed", cloud, len(places), loaded.Load(), asked.Load(), unchanged.Load())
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
