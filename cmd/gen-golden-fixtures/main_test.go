package main

// This file encodes the hand-verification of golden/fixtures/*.findings.json as a
// permanent, re-runnable test — the same discipline every other fixture-generating
// command in this project follows (contracts/, golden/aws's own IR fixtures): eyeball
// the first correct run once, then never trust it silently again on every subsequent
// regeneration.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"preflight/core"
)

func loadFindings(t *testing.T, path string) []core.Finding {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v — run `go run ./cmd/gen-golden-fixtures` first", path, err)
	}
	var findings []core.Finding
	if err := json.Unmarshal(data, &findings); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	return findings
}

func findingByID(t *testing.T, findings []core.Finding, id string) core.Finding {
	t.Helper()
	for _, f := range findings {
		if f.ID == id {
			return f
		}
	}
	t.Fatalf("finding %q not found", id)
	return core.Finding{}
}

// TestFixtureFindings_AllValidateAgainstFrozenSchema is the baseline: every generated
// finding, in both bundles, must pass the same frozen-schema validation PC-7/17/18
// established — a fixture that doesn't validate against its own contract is worse
// than no fixture at all.
func TestFixtureFindings_AllValidateAgainstFrozenSchema(t *testing.T) {
	for _, path := range []string{"../../golden/fixtures/aws.findings.json", "../../golden/fixtures/aws-broken.findings.json"} {
		for _, f := range loadFindings(t, path) {
			if err := f.Validate(); err != nil {
				t.Errorf("%s: finding %q failed schema validation: %v", path, f.ID, err)
			}
		}
	}
}

// Losing a zone has a real, hand-worked blast radius in both bundles: every running component the design
// places in one of that zone's three subnets, directly or through a subnet group. golden/aws has a NAT gateway
// in each zone; golden/aws-broken's defect 1 leaves only the one in zone a, and its defect 5 keeps the cluster
// out of zone c. (core/zoneloss_golden_test.go works out each subnet's own contents.)
func TestFixtureFindings_ZoneLoss_IsAssessedForEveryZone(t *testing.T) {
	const db, eks, cache, lb = "aws_db_instance.payments", "aws_eks_cluster.payments", "aws_elasticache_replication_group.payments", "aws_lb.payments"
	for path, zones := range map[string]map[string][]string{
		"../../golden/fixtures/aws.findings.json": {
			"a": {db, eks, cache, lb, "aws_nat_gateway.nat_a"},
			"b": {db, eks, cache, lb, "aws_nat_gateway.nat_b"},
			"c": {db, eks, cache, lb, "aws_nat_gateway.nat_c"},
		},
		"../../golden/fixtures/aws-broken.findings.json": {
			"a": {db, eks, cache, lb, "aws_nat_gateway.nat_a"},
			"b": {db, eks, cache, lb},
			"c": {db, cache, lb},
		},
	} {
		for zone, want := range zones {
			f := findingByID(t, loadFindings(t, path), "finding.zone-kill.eu-west-1"+zone)
			if !reflect.DeepEqual(f.Dimensions.BlastRadius, want) {
				t.Errorf("%s: %s blast radius = %v, want %v", path, f.ID, f.Dimensions.BlastRadius, want)
			}
			if f.Outcome.State != core.AssessmentStateAssessed || f.Outcome.Value != fmt.Sprintf("%d component(s) affected", len(want)) {
				t.Errorf("%s: %s outcome = %+v, want assessed with %d components", path, f.ID, f.Outcome, len(want))
			}
			if f.Dimensions.Impact.State != core.AssessmentStateAssessed {
				t.Errorf("%s: %s impact = %q, want assessed", path, f.ID, f.Dimensions.Impact.State)
			}
		}
	}
}

// Neither bundle's Azure counterpart says where anything runs, so there is no zone to lose and none is named.
func TestFixtureFindings_Azure_ZoneLossIsNotAssessable(t *testing.T) {
	for _, path := range []string{"../../golden/fixtures/azure.findings.json", "../../golden/fixtures/azure-broken.findings.json"} {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(text), "eu-west-1a") {
			t.Errorf("%s mentions an AWS zone", path)
		}
		if f := findingByID(t, loadFindings(t, path), "finding.zone-kill.unknown-zone"); f.Outcome.State != core.AssessmentStateNotAssessable {
			t.Errorf("%s: outcome = %+v, want not_assessable", path, f.Outcome)
		}
	}
}

// TestFixtureFindings_RDSEncryption_DiffersByBundle hand-verifies the one thing that
// MUST differ between the two bundles' fixtures: golden/aws-broken's defect 2.
func TestFixtureFindings_RDSEncryption_DiffersByBundle(t *testing.T) {
	clean := findingByID(t, loadFindings(t, "../../golden/fixtures/aws.findings.json"),
		"finding.compliance.rds-storage-encryption.aws_db_instance.payments")
	broken := findingByID(t, loadFindings(t, "../../golden/fixtures/aws-broken.findings.json"),
		"finding.compliance.rds-storage-encryption.aws_db_instance.payments")

	if clean.Outcome.Value != "satisfied" {
		t.Errorf("clean bundle: Outcome.Value = %v, want \"satisfied\"", clean.Outcome.Value)
	}
	if broken.Outcome.Value != "unsatisfied" {
		t.Errorf("broken bundle: Outcome.Value = %v, want \"unsatisfied\" (defect 2)", broken.Outcome.Value)
	}
}

// firstDifference returns the 1-indexed line where two files differ, with both lines.
func firstDifference(want, got []byte) (line int, w, g string) {
	wl, gl := bytes.Split(want, []byte("\n")), bytes.Split(got, []byte("\n"))
	for i := 0; i < len(wl) || i < len(gl); i++ {
		w, g = "", ""
		if i < len(wl) {
			w = string(wl[i])
		}
		if i < len(gl) {
			g = string(gl[i])
		}
		if w != g {
			return i + 1, w, g
		}
	}
	return 0, "", ""
}

// Every file in golden/fixtures is exactly what the generator writes today, IR files included, and
// nothing else is in the folder. A change to ingest, core or the bundles that alters one byte of an
// expected result fails here until the fixture is regenerated and the change is read.
func TestFixtures_AreByteIdenticalToTheGenerator(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
	files, err := generate()
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{"README.md": true}
	for _, f := range files {
		known[f.name] = true
		committed, err := os.ReadFile(filepath.Join(fixtureDir, f.name))
		if err != nil {
			t.Errorf("%s: %v", f.name, err)
			continue
		}
		if !bytes.Equal(committed, f.data) {
			n, w, g := firstDifference(committed, f.data)
			t.Errorf("%s differs from the generator at line %d:\n committed: %s\n generated: %s\nrun `go run ./cmd/gen-golden-fixtures` and read the diff", f.name, n, w, g)
		}
	}
	entries, err := os.ReadDir(fixtureDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !known[e.Name()] {
			t.Errorf("golden/fixtures/%s is not produced by the generator, so nothing checks it", e.Name())
		}
	}
}

// The comparison bites on a single changed byte.
func TestFixtures_OneChangedByteIsDetected(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
	files, err := generate()
	if err != nil {
		t.Fatal(err)
	}
	if files[0].name != "aws.ir.json" {
		t.Fatalf("first fixture = %s, want aws.ir.json", files[0].name)
	}
	changed := bytes.Clone(files[0].data)
	changed[len(changed)/2] ^= 1
	if bytes.Equal(changed, files[0].data) {
		t.Fatal("a flipped byte must not compare equal")
	}
	if n, _, _ := firstDifference(files[0].data, changed); n == 0 {
		t.Fatal("firstDifference found nothing")
	}
}

// Home directories on macOS, Linux and Windows, plus macOS's private temp folder.
var machinePathRE = regexp.MustCompile(`/Users/[^/"\s]+/|/home/[^/"\s]+/|[A-Za-z]:\\+Users\\|/private/tmp/|/private/var/`)

// No committed golden file carries a path from the machine that generated it.
func TestGolden_NoMachineSpecificPaths(t *testing.T) {
	err := filepath.WalkDir(filepath.Join("..", "..", "golden"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".json" && filepath.Ext(path) != ".html" {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if m := machinePathRE.Find(data); m != nil {
			t.Errorf("%s contains a machine-specific path (%s...)", path, m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
