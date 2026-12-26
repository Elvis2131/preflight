package providers

import (
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"go.yaml.in/yaml/v3"

	"preflight/core"
)

const lostOn = "2030-01-01"

var aMark = regexp.MustCompile(`unconfirmed: \d{4}-\d\d-\d\d(, |\n *)`)

// withoutMarks is a copy of the records as they were before the weekly check marked anything.
func withoutMarks(t *testing.T, files fs.FS) fstest.MapFS {
	t.Helper()
	out := fstest.MapFS{}
	names, err := fs.Glob(files, "*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		content, err := fs.ReadFile(files, name)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = &fstest.MapFile{Data: aMark.ReplaceAll(content, nil)}
	}
	return out
}

// markLost writes the mark into the entry at i, where the check writes it too.
func markLost(parent *yaml.Node, i int) {
	mark := []*yaml.Node{{Kind: yaml.ScalarNode, Value: "unconfirmed"}, {Kind: yaml.ScalarNode, Value: lostOn}}
	parent.Content = slices.Insert(parent.Content, i, mark...)
}

// Marking any one citation, list or list item as unconfirmed always loads. Every answer that changes becomes "could
// not check", every answer that holds without the lost words stays, and none still quotes them.
func TestServices_AnUnconfirmedFactOnlyEverGivesCouldNotCheck(t *testing.T) {
	type answer struct {
		verdict core.ConnectionVerdict
		ways    []string
	}
	shorten := func(c core.ConnectionCheck) answer {
		out := answer{verdict: c.Verdict}
		for _, w := range c.Ways {
			out.ways = append(out.ways, w.Mechanism)
		}
		return out
	}
	// "Possible" in ways that nobody had given before is another answer.
	same := func(a, b answer) bool {
		return a.verdict == b.verdict && (len(a.ways)+len(b.ways) == 0 || slices.ContainsFunc(a.ways, func(w string) bool { return slices.Contains(b.ways, w) }))
	}
	for cloud, s := range swept(t) {
		full := core.NewServiceCatalogue(s.data.Services)
		stated, uses := len(s.ends()), everyUse()
		ends := append(s.ends(), openEnds(s.data.Services)...) // what these get rests on the answers for each setting
		crowd := s.crowd(ends)
		before := s.standing()
		was := make([][]answer, len(ends))
		inParallel(len(ends), func(from int) {
			for to := range ends {
				for _, q := range uses {
					q.Source, q.Target = ends[from], ends[to]
					was[from] = append(was[from], shorten(core.CheckConnectionWithoutHint(full, q)))
				}
			}
		})

		var changedAnswers atomic.Int64
		places := s.markable()
		proof := proofs(places)
		inParallel(len(places), func(i int) {
			var gone core.ConnectionEvidence
			data, _, err := s.quickly(places[i], func(parent *yaml.Node, at int) {
				gone = evidenceAt(parent)
				markLost(parent, at)
			})
			if err == nil && proof[i] {
				err = s.sameAsWith(places[i], markLost, data, err)
			}
			if err != nil {
				t.Errorf("%s: marking %s: %v", places[i].file, places[i].what, err)
				return
			}
			withoutIt := slices.Clone(data.Services) // the records as if nobody had ever written the marked words
			for j := range withoutIt {
				withoutIt[j].Unconfirmed = nil
			}
			cat, rest := core.NewServiceCatalogue(data.Services), core.NewServiceCatalogue(withoutIt)
			// A changed list may name any service, and without its page nobody knows what a setting can be.
			wide := strings.HasPrefix(places[i].what, ".closed_lists") || strings.HasPrefix(places[i].what, ".settings")
			crowd.pairs(before.changes(data.Services), proof[i], func(from, to int, concerned bool) bool {
				for use, q := range uses {
					q.Source, q.Target = ends[from], ends[to]
					was, check := was[from][to*len(uses)+use], core.CheckConnectionWithoutHint(cat, q)
					is, problem := shorten(check), ""
					switch {
					case is.verdict != core.ConnectionNotAssessable && !same(was, is):
						problem = "it may only become could not check"
					case gone.URL != "" && slices.Contains(check.Evidence, gone):
						problem = "it still quotes the lost words"
					case !concerned && (is.verdict != was.verdict || !same(was, is)):
						problem = "the sweep would not have asked"
					case is.verdict != was.verdict && !wide && from < stated && to < stated && same(was, shorten(core.CheckConnectionWithoutHint(rest, q))):
						problem = "it did not rest on the lost words"
					case is.verdict != was.verdict:
						changedAnswers.Add(1)
					case q.Edge == core.EdgeTypeAuthenticatesVia && q.Purpose == "" && is.verdict == core.ConnectionNotTraffic:
						return true // no purpose stated takes any, so there is nothing for the others either
					}
					if problem != "" {
						t.Errorf("%s: with %s unconfirmed, %+v was %v and is %v: %s\n%s", places[i].file, places[i].what, q, was, is, check.Reason, problem)
						return false
					}
				}
				return true
			})
		})
		t.Logf("%s: %d marks, %d answers became could not check", cloud, len(places), changedAnswers.Load())
		if cloud == "aws" && (len(places) < 1000 || changedAnswers.Load() < 10000) {
			t.Errorf("the sweep is not reaching the data")
		}
	}
}

// One page often carries several quotes, so the weekly job marks many facts at once. The rule stays the same.
func TestServices_ManyUnconfirmedFacts(t *testing.T) {
	s := newSweep(t, os.DirFS("aws/services"))
	full, places := core.NewServiceCatalogue(s.data.Services), s.markable()
	ends, uses := append(s.ends(), openEnds(s.data.Services)...), everyUse()
	was := make([][]core.ConnectionVerdict, len(ends))
	inParallel(len(ends), func(from int) {
		for _, to := range ends {
			for _, q := range uses {
				q.Source, q.Target = ends[from], to
				was[from] = append(was[from], core.CheckConnectionWithoutHint(full, q).Verdict)
			}
		}
	})
	for _, every := range []int{2, 7, 40, 200} {
		var marked []place
		for i := 0; i < len(places); i += every {
			marked = append(marked, places[i])
		}
		cat := core.NewServiceCatalogue(s.allMarked(t, marked).Services)
		var changed atomic.Int64
		inParallel(len(ends), func(from int) {
			for to := range ends {
				for use, q := range uses {
					q.Source, q.Target = ends[from], ends[to]
					was, is := was[from][to*len(uses)+use], core.CheckConnectionWithoutHint(cat, q)
					if is.Verdict == was {
						continue
					}
					if changed.Add(1); is.Verdict != core.ConnectionNotAssessable {
						t.Errorf("%d marks: %+v was %s and is %s: %s", len(marked), q, was, is.Verdict, is.Reason)
						return
					}
				}
			}
		})
		t.Logf("%d marks: %d answers became could not check", len(marked), changed.Load())
		if changed.Load() == 0 {
			t.Errorf("%d marks changed no answer", len(marked))
		}
	}
}

// When the page about a setting has changed, the setting can have any value. What another change at the same moment takes
// back has to be asked with the setting left open, because that is how a design that does not state it is read.
func TestUnconfirmed_ASettingAndAnotherFactAtOnce(t *testing.T) {
	s := newSweep(t, os.DirFS("aws/services"))
	find := func(file, what string) place {
		for _, p := range s.places() {
			if p.file == file && p.what == what {
				return p
			}
		}
		t.Fatalf("%s has no %s", file, what)
		return place{}
	}
	namedCallers, setting := find("connect_talent.yaml", ".accepts_from_named_callers[0].sources[0].checked"), find("lambda.yaml", ".settings[0].sources[0].checked")
	q := core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: "aws_lambda_function"}, Target: core.ConnectionEnd{ServiceID: "aws_service:connect-talent"}, Edge: core.EdgeTypeRoutesTo}
	for name, marked := range map[string][]place{"nothing": nil, "the callers": {namedCallers}, "the setting": {setting}, "both": {namedCallers, setting}} {
		if got := core.CheckConnection(core.NewServiceCatalogue(s.allMarked(t, marked).Services), q); got.Verdict != core.ConnectionNotAssessable {
			t.Errorf("with %s marked: got %s, want not_assessable: %s", name, got.Verdict, got.Reason)
		}
	}
}

// allMarked builds the records with all these marks at once.
func (s sweep) allMarked(t *testing.T, marked []place) ServiceData {
	t.Helper()
	trees := map[string]*yaml.Node{}
	var parents []*yaml.Node
	var at []int
	for _, p := range marked {
		if trees[p.file] == nil {
			trees[p.file] = deepCopy(s.trees[p.file])
		}
		parent, last := trees[p.file], len(p.path)-1
		for _, down := range p.path[:last] {
			parent = parent.Content[down]
		}
		parents, at = append(parents, parent), append(at, p.path[last])
	}
	for i := range parents { // only now, because a mark moves what stands behind it
		markLost(parents[i], at[i])
	}
	raw := s.raw
	raw.files = slices.Clone(raw.files)
	for i, f := range raw.files {
		if trees[f.file] == nil {
			continue
		}
		content, err := yaml.Marshal(trees[f.file])
		if err != nil {
			t.Fatal(err)
		}
		raw.files[i] = serviceFile{file: f.file}
		if err := decodeStrict(content, &raw.files[i]); err != nil {
			t.Fatal(err)
		}
	}
	data, err := raw.build()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// openEnds lists the reviewed identities that have settings, without stating any.
func openEnds(services []core.CatalogueService) []core.ConnectionEnd {
	var ends []core.ConnectionEnd
	for _, service := range services {
		if service.Record != nil && len(service.Record.Settings) > 0 {
			ends = append(ends, core.ConnectionEnd{ServiceID: service.ID})
		}
	}
	return ends
}

// markable lists the places where a mark can stand: a source is found by its date, a list by its count and an item by
// its text. The loader takes back every fact that cites the marked words, so one place stands for all with the same
// words, and one source stands for all the sources of a fact.
func (s sweep) markable() []place {
	seen := map[core.ConnectionEvidence]bool{}
	return slices.DeleteFunc(s.places(), func(p place) bool {
		if !strings.HasSuffix(p.what, ".sources[0].checked") {
			return !strings.HasSuffix(p.what, "].count") && !strings.HasSuffix(p.what, "].text")
		}
		parent := s.trees[p.file]
		for _, i := range p.path[:len(p.path)-1] {
			parent = parent.Content[i]
		}
		words := evidenceAt(parent)
		defer func() { seen[words] = true }()
		return seen[words]
	})
}

func evidenceAt(entry *yaml.Node) core.ConnectionEvidence {
	value := func(key string) string {
		for k := 0; k < len(entry.Content); k += 2 {
			if entry.Content[k].Value == key {
				return entry.Content[k+1].Value
			}
		}
		return ""
	}
	return core.ConnectionEvidence{URL: value("url"), Quote: value("quote"), Checked: value("checked")}
}

// A page's list that is no longer the one in the record may have any service on it. So nobody is warned about, or
// refused, for what the list is about, whether or not the record says stated_by.
func TestUnconfirmed_AChangedListMayNameAnyService(t *testing.T) {
	s := newSweep(t, os.DirFS("aws/services"))
	full := core.NewServiceCatalogue(s.data.Services)
	warnings := map[string]int{}
	for _, p := range s.places() {
		if !strings.HasSuffix(p.what, "].count") {
			continue
		}
		data, err := s.with(p, func(parent *yaml.Node, at int) { markLost(parent, at) })
		if err != nil {
			t.Fatal(err)
		}
		cat := core.NewServiceCatalogue(data.Services)
		f := s.raw.files[slices.IndexFunc(s.raw.files, func(f serviceFile) bool { return f.file == p.file })]
		var n int
		if _, err := fmt.Sscanf(p.what, ".closed_lists[%d].count", &n); err != nil {
			t.Fatal(err)
		}
		purposes := []string{""}
		for _, c := range f.Connections {
			if slices.Contains(f.ClosedLists[n].Mechanisms, c.Mechanism) {
				purposes = append(purposes, c.Purpose...)
			}
		}
		for _, own := range s.ends() {
			if !slices.Contains(f.ids(), own.ServiceID) {
				continue
			}
			for _, other := range s.ends() {
				for _, limits := range f.ClosedLists[n].Limits {
					for _, purpose := range purposes {
						q := core.ConnectionQuestion{Source: own, Target: other, Edge: core.EdgeTypeRoutesTo, Purpose: purpose}
						if limits == "from" {
							q.Source, q.Target = other, own
						}
						if core.CheckConnection(full, q).Verdict == core.ConnectionNoDocumentedPath {
							warnings[p.file]++
						}
						if got := core.CheckConnection(cat, q); got.Verdict == core.ConnectionNoDocumentedPath {
							t.Errorf("%s: %+v still warns: %s", p.file, q, got.Reason)
						}
					}
				}
			}
		}
	}
	for _, file := range []string{"s3.yaml", "lambda.yaml"} { // the second one has no stated_by
		if warnings[file] == 0 {
			t.Errorf("%s warns about nothing, so this test shows nothing", file)
		}
	}
}

func TestUnconfirmed_ExactlyThatFact(t *testing.T) {
	ask := func(files fstest.MapFS, from, fromDeployment, to, purpose string) core.ConnectionCheck {
		t.Helper()
		data, err := LoadServices(files)
		if err != nil {
			t.Fatal(err)
		}
		q := core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: from}, Target: core.ConnectionEnd{ServiceID: to}, Edge: core.EdgeTypeRoutesTo, Purpose: purpose}
		if fromDeployment != "" {
			q.Source.Settings = map[string]string{"deployment": fromDeployment}
		}
		if to == "example_database" {
			q.Target.Settings = map[string]string{"deployment": "node_based"}
		}
		return core.CheckConnection(core.NewServiceCatalogue(data.Services), q)
	}
	type question struct{ from, deployment, to, purpose string }
	metrics := question{"example_database", "node_based", "example_metrics", "event"}
	refused := question{"example_function", "", "example_database", "request"}
	offList := question{"example_database", "node_based", "example_database", "event"}
	noWay := question{"example_database", "node_based", "example_database", "log_or_export"}
	standing := map[question]core.ConnectionVerdict{metrics: core.ConnectionPossible, refused: core.ConnectionNotSupported,
		offList: core.ConnectionNotSupported, noWay: core.ConnectionNoDocumentedPath}

	const mark = ", unconfirmed: 2026-02-01}"
	for name, c := range map[string]struct {
		old, new string
		lose     []question
	}{
		"nothing":      {"", "", nil},
		"a connection": {"quote: Example Metrics polls the change stream for new records., checked: 2026-01-15}", "quote: Example Metrics polls the change stream for new records., checked: 2026-01-15" + mark, []question{metrics}},
		"a refusal":    {"quote: Connections from Example Function are not supported., checked: 2026-01-15}", "quote: Connections from Example Function are not supported., checked: 2026-01-15" + mark, []question{refused}},
		"a list":       {"    count: 2 ", "    unconfirmed: 2026-02-01\n    count: 2 ", []question{offList}},
		"a list item":  {"{text: Example Metrics dashboards,", "{unconfirmed: 2026-02-01, text: Example Metrics dashboards,", []question{metrics, offList}},
		"a survey":     {"quote: This table lists every feature by version., checked: 2026-01-15}", "quote: This table lists every feature by version., checked: 2026-01-15" + mark, []question{noWay}},
	} {
		t.Run(name, func(t *testing.T) {
			files := readmeExample(t)
			db := string(files["example_database.yaml"].Data)
			if c.old != "" && strings.Count(db, c.old) != 1 {
				t.Fatalf("%q is in the example %d times, want once", c.old, strings.Count(db, c.old))
			}
			files["example_database.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(db, c.old, c.new, 1))}
			for q, want := range standing {
				if slices.Contains(c.lose, q) {
					want = core.ConnectionNotAssessable
				}
				if got := ask(files, q.from, q.deployment, q.to, q.purpose); got.Verdict != want {
					t.Errorf("%+v: got %s, want %s: %s", q, got.Verdict, want, got.Reason)
				}
			}
		})
	}
}

func TestUnconfirmed_ReadingAgainRemovesTheMark(t *testing.T) {
	const quote = "quote: The firewall inspects requests for your resources., checked: 2026-01-15"
	for mark, says := range map[string]string{
		"2026-01-14": "Remove unconfirmed",
		"last week":  "unconfirmed must be the day",
		"2026-01-15": "",
	} {
		files := readmeExample(t)
		fw := string(files["example_firewall.yaml"].Data)
		files["example_firewall.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(fw, quote, fmt.Sprintf("%s, unconfirmed: %s", quote, mark), 1))}
		_, err := LoadServices(files)
		if says == "" && err != nil || says != "" && (err == nil || !strings.Contains(err.Error(), says)) {
			t.Errorf("%s: got %v, want %q", mark, err, says)
		}
	}
}
