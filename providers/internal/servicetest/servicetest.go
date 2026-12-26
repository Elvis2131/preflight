// Package servicetest holds the checks that the service records of every cloud go through. Each cloud's own tests
// call them with its data and its documentation site.
package servicetest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"preflight/core"
	"preflight/providers"
)

// Cloud is one cloud's records. Docs is how the address of every page they cite starts.
type Cloud struct {
	Data providers.ServiceData
	Docs string
}

// TrafficEdges are the arrows that can carry data.
var TrafficEdges = []core.EdgeType{core.EdgeTypeRoutesTo, core.EdgeTypeReadsWrites, core.EdgeTypeAuthenticatesVia, core.EdgeTypeReplicatesTo}

var everyEdge = append([]core.EdgeType{core.EdgeTypeDependsOn, core.EdgeTypeContainedIn}, TrafficEdges...)
var everyPurpose = append([]string{""}, core.ConnectionUses()...)

// CitationsAreNotFromTheFuture fails for a page "read" on a day that has not come yet.
func CitationsAreNotFromTheFuture(t *testing.T, c Cloud) {
	t.Helper()
	today := time.Now().UTC().AddDate(0, 0, 1).Format(time.DateOnly) // a day of slack for time zones
	for _, c := range c.Data.Citations {
		if c.Checked > today {
			t.Errorf("%s: %s: checked %s", c.File, c.Fact, c.Checked)
		}
	}
}

// answerProblem says what an answer lacks, or "".
func answerProblem(c core.ConnectionCheck, docs string) string {
	switch c.Verdict {
	case core.ConnectionNoDocumentedPath, core.ConnectionNotSupported:
		if c.Fix == "" || c.Checked == "" || len(c.Evidence) == 0 {
			return "a warning or refusal without a fix, a date or a source"
		}
	case core.ConnectionPossible:
		if len(c.Ways) == 0 || len(c.Evidence) == 0 {
			return "a possible answer without a documented way"
		}
	case core.ConnectionNotAssessable, core.ConnectionNotTraffic:
	default:
		return fmt.Sprintf("unknown verdict %q", c.Verdict)
	}
	for _, e := range c.Evidence {
		if !strings.HasPrefix(e.URL, docs) || e.Quote == "" || e.Checked == "" {
			return "evidence without a url, quote or date"
		}
	}
	if c.Reason == "" || c.Provenance.Kind != core.KindDerived {
		return "no reason or no provenance"
	}
	return ""
}

// EveryPairHasOneCompleteAnswer asks about every pair in the directory, for every arrow and purpose.
func EveryPairHasOneCompleteAnswer(t *testing.T, c Cloud) {
	t.Helper()
	cat := core.NewServiceCatalogue(c.Data.Services)
	ids := cat.IDs()
	inParallel(len(ids), func(i int) {
		for _, to := range ids {
			for _, edge := range everyEdge {
				for _, purpose := range everyPurpose {
					q := core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: ids[i]}, Target: core.ConnectionEnd{ServiceID: to}, Edge: edge, Purpose: purpose}
					if problem := answerProblem(core.CheckConnection(cat, q), c.Docs); problem != "" {
						t.Errorf("%s -> %s %s %q: %s", ids[i], to, edge, purpose, problem)
					}
				}
			}
		}
	})
}

func inParallel(n int, do func(i int)) {
	next := make(chan int)
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for i := range next {
				do(i)
			}
		})
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
}

// reviewed lists one identity per record, with every combination of its settings including "not stated".
func reviewed(cat core.ServiceCatalogue) []core.ConnectionEnd {
	var ends []core.ConnectionEnd
	for _, id := range cat.IDs() {
		s, _ := cat.Service(id)
		if s.Record == nil {
			continue
		}
		combos := []map[string]string{{}}
		for _, setting := range s.Record.Settings {
			for _, c := range slices.Clone(combos) {
				for _, v := range setting.Values {
					with := map[string]string{setting.Key: v.Value}
					for k, other := range c {
						with[k] = other
					}
					combos = append(combos, with)
				}
			}
		}
		for _, c := range combos {
			ends = append(ends, core.ConnectionEnd{ServiceID: id, Settings: c})
		}
	}
	return ends
}

// EverySettingHasOneCompleteAnswer asks about every pair of reviewed services in every setting, twice.
func EverySettingHasOneCompleteAnswer(t *testing.T, c Cloud) {
	t.Helper()
	cat := core.NewServiceCatalogue(c.Data.Services)
	ends := reviewed(cat)
	if len(ends) == 0 {
		t.Fatal("no service is reviewed, so this test checks nothing")
	}
	inParallel(len(ends), func(i int) {
		for _, to := range ends {
			for _, edge := range TrafficEdges {
				for _, purpose := range everyPurpose {
					q := core.ConnectionQuestion{Source: ends[i], Target: to, Edge: edge, Purpose: purpose}
					got := core.CheckConnection(cat, q)
					if problem := answerProblem(got, c.Docs); problem != "" {
						t.Errorf("%+v: %s", q, problem)
					}
					if again := core.CheckConnection(cat, q); !reflect.DeepEqual(got, again) {
						t.Errorf("%+v: two different answers", q)
					}
					got.Hint = ""
					if short := core.CheckConnectionWithoutHint(cat, q); !reflect.DeepEqual(got, short) {
						t.Errorf("%+v: another answer without its hint", q)
					}
				}
			}
		}
	})
}

// pairCase is one connection whose answer a person worked out from the page at URL, before looking at what the
// data says. Exactly one of Want (the answer) and Never (answers that would be wrong) is set.
type pairCase struct {
	From    string                   `yaml:"from"`
	With    map[string]string        `yaml:"with,omitempty"`
	To      string                   `yaml:"to"`
	ToWith  map[string]string        `yaml:"to_with,omitempty"`
	Purpose string                   `yaml:"purpose,omitempty"`
	Want    core.ConnectionVerdict   `yaml:"want,omitempty"`
	Never   []core.ConnectionVerdict `yaml:"never,omitempty"`
	URL     string                   `yaml:"url,omitempty"`
	Why     string                   `yaml:"why"`
}

// PairFiles compares every row of the files in dir with the answer the data gives.
func PairFiles(t *testing.T, c Cloud, dir string) {
	t.Helper()
	cat := core.NewServiceCatalogue(c.Data.AsWritten)
	verdicts := []core.ConnectionVerdict{core.ConnectionPossible, core.ConnectionNoDocumentedPath, core.ConnectionNotSupported, core.ConnectionNotAssessable, core.ConnectionNotTraffic}
	files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no pair files: %v", err)
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var cases []pairCase
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		if err := dec.Decode(&cases); err != nil && !errors.Is(err, io.EOF) {
			t.Fatalf("%s: %v", file, err)
		}
		for i, p := range cases {
			name := filepath.Base(file) + ": " + p.From + " -> " + p.To + " " + p.Purpose
			if (p.Want == "") == (len(p.Never) == 0) || p.Why == "" {
				t.Errorf("%s (row %d): give a reason, and either want or never", name, i+1)
				continue
			}
			if needsPage := p.Want == core.ConnectionPossible || p.Want == core.ConnectionNotSupported || len(p.Never) > 0; needsPage && !strings.HasPrefix(p.URL, c.Docs) {
				t.Errorf("%s (row %d): give the page, on %s", name, i+1, c.Docs)
			}
			for _, v := range append(slices.Clone(p.Never), p.Want) {
				if v != "" && !slices.Contains(verdicts, v) {
					t.Errorf("%s (row %d): unknown answer %q", name, i+1, v)
				}
			}
			for _, id := range []string{p.From, p.To} {
				if _, ok := cat.Service(id); !ok {
					t.Errorf("%s (row %d): %s is not in the directory", name, i+1, id)
				}
			}
			edge := core.EdgeTypeRoutesTo
			if p.Purpose == "replication" {
				edge = core.EdgeTypeReplicatesTo
			}
			got := core.CheckConnection(cat, core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: p.From, Settings: p.With},
				Target: core.ConnectionEnd{ServiceID: p.To, Settings: p.ToWith}, Edge: edge, Purpose: p.Purpose})
			if (p.Want != "" && got.Verdict != p.Want) || slices.Contains(p.Never, got.Verdict) {
				t.Errorf("%s %v %v: got %s: %s\nwant %s, never %v: %s", name, p.With, p.ToWith, got.Verdict, got.Reason, p.Want, p.Never, p.Why)
			}
		}
	}
}

// NeverWarns fails if any of these connections draws a warning or a refusal, whichever arrow it is drawn with.
func NeverWarns(t *testing.T, c Cloud, pairs [][2]string) {
	t.Helper()
	cat := core.NewServiceCatalogue(c.Data.Services)
	for _, pair := range pairs {
		for _, id := range pair {
			if _, ok := cat.Service(id); !ok {
				t.Errorf("%s is not in the directory", id)
			}
		}
		for _, edge := range TrafficEdges {
			got := core.CheckConnection(cat, core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: pair[0]}, Target: core.ConnectionEnd{ServiceID: pair[1]}, Edge: edge})
			if got.Verdict == core.ConnectionNoDocumentedPath || got.Verdict == core.ConnectionNotSupported {
				t.Errorf("%s -> %s %s: %s: %s", pair[0], pair[1], edge, got.Verdict, got.Reason)
			}
		}
	}
}
