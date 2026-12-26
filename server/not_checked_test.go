package server_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"preflight/core"
	"preflight/server"
)

// What the Terraform files hold and no check reads must be said. A design is not fine because nobody looked at part of it.
func TestAssess_ResourcesNobodyChecksAreNamed(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	resp, err := server.Assess(store, server.AssessRequest{SessionID: "s", BundleDir: "testdata/unknown-resources", WorkloadPath: "../golden/workload.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	var found *core.Finding
	for i, f := range resp.Findings {
		if f.ID == core.ResourcesNotCheckedID {
			found = &resp.Findings[i]
		}
	}
	if found == nil {
		t.Fatal("no finding names the resources that nothing checks")
	}
	if found.Outcome.State != core.AssessmentStateNotAssessable {
		t.Errorf("outcome %+v", found.Outcome)
	}
	if want := "4 resources in these files are of kinds Preflight does not check, so nothing here is about them: aws_kinesis_stream, google_compute_instance, module"; found.Outcome.Reason != want {
		t.Errorf("reason %q", found.Outcome.Reason)
	}
	if err := found.Validate(); err != nil {
		t.Errorf("not a valid finding: %v", err)
	}
	var said []string
	for _, e := range found.Evidence {
		said = append(said, e.Description)
	}
	want := []string{
		"aws_kinesis_stream: audit, clicks",
		"google_compute_instance: batch",
		"module: search. What is inside a module is not read",
	}
	if got := strings.Join(said, "\n"); got != strings.Join(want, "\n") {
		t.Errorf("evidence:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
	for _, e := range resp.Scorecard.Entries {
		if e.FindingID == core.ResourcesNotCheckedID && e.Status != "not_assessable" {
			t.Errorf("scorecard says %q", e.Status)
		}
	}
}

// Files that hold only such parts are told so, not only that an entry point is missing.
func TestAssess_ATooSmallDesignNamesWhatDidNotCount(t *testing.T) {
	dir := t.TempDir()
	tf := "resource \"aws_ecs_service\" \"web\" {}\nresource \"aws_rds_cluster\" \"orders\" {}\nresource \"aws_ecs_service\" \"jobs\" {}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(tf), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, err = server.Assess(store, server.AssessRequest{SessionID: "s", BundleDir: dir, WorkloadPath: "../golden/workload.yaml"})
	if err == nil || !strings.Contains(err.Error(), "they did not count: aws_ecs_service, aws_rds_cluster.") {
		t.Errorf("%v", err)
	}
}
