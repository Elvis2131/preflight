package aws

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"preflight/core"
)

// pairCase is one connection whose answer a person worked out from the AWS page at URL, before looking at what the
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

func TestCheckConnection_PairFiles(t *testing.T) {
	cat := core.NewServiceCatalogue(loadServices(t).Services)
	verdicts := []core.ConnectionVerdict{core.ConnectionPossible, core.ConnectionNoDocumentedPath, core.ConnectionNotSupported, core.ConnectionNotAssessable, core.ConnectionNotTraffic}
	files, err := filepath.Glob("testdata/pairs/*.yaml")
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
		for i, c := range cases {
			name := filepath.Base(file) + ": " + c.From + " -> " + c.To + " " + c.Purpose
			if (c.Want == "") == (len(c.Never) == 0) || c.Why == "" {
				t.Errorf("%s (row %d): give a reason, and either want or never", name, i+1)
				continue
			}
			if needsPage := c.Want == core.ConnectionPossible || c.Want == core.ConnectionNotSupported || len(c.Never) > 0; needsPage && !strings.HasPrefix(c.URL, "https://docs.aws.amazon.com/") {
				t.Errorf("%s (row %d): give the AWS page", name, i+1)
			}
			for _, v := range append(slices.Clone(c.Never), c.Want) {
				if v != "" && !slices.Contains(verdicts, v) {
					t.Errorf("%s (row %d): unknown answer %q", name, i+1, v)
				}
			}
			for _, id := range []string{c.From, c.To} {
				if _, ok := cat.Service(id); !ok {
					t.Errorf("%s (row %d): %s is not in the directory", name, i+1, id)
				}
			}
			edge := core.EdgeTypeRoutesTo
			if c.Purpose == "replication" {
				edge = core.EdgeTypeReplicatesTo
			}
			got := core.CheckConnection(cat, core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: c.From, Settings: c.With},
				Target: core.ConnectionEnd{ServiceID: c.To, Settings: c.ToWith}, Edge: edge, Purpose: c.Purpose})
			if (c.Want != "" && got.Verdict != c.Want) || slices.Contains(c.Never, got.Verdict) {
				t.Errorf("%s %v %v: got %s: %s\nwant %s, never %v: %s", name, c.With, c.ToWith, got.Verdict, got.Reason, c.Want, c.Never, c.Why)
			}
		}
	}
}
