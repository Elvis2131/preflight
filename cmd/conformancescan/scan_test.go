package conformancescan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScan_EveryConformanceCaseHasASource(t *testing.T) {
	entries, err := Scan(filepath.Join("..", "..", "tests", "aws-conformance"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no conformance cases found")
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Source, "https://docs.aws.amazon.com/") {
			t.Errorf("%s (%s/%s) has source %q, want an AWS documentation page", e.ID, e.Area, e.File, e.Source)
		}
	}
}

// A source this scan cannot read must not become an empty link in the report.
func TestScan_SourceThatIsNotPlainTextIsAnError(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "elb")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := "package elb\n\nconst page = \"https://docs.aws.amazon.com/x\"\n\nvar _ = harness.Spec{ID: \"ELB-1\", Rule: \"r\", Source: page}\n"
	if err := os.WriteFile(filepath.Join(dir, "x_test.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(filepath.Dir(dir)); err == nil || !strings.Contains(err.Error(), "ELB-1") || !strings.Contains(err.Error(), "x_test.go") {
		t.Errorf("err = %v, want one naming the case and its file", err)
	}
}
