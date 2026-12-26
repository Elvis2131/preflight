package generate_test

// PC-164's round trip: a golden template's canvas is generated into a Terraform
// bundle, the bundle is validated by the real Terraform CLI, re-ingested through the
// HCL path (ingest.Ingest, reading ADR-008's locals.preflight annotations), and the
// findings and failure-mode output derived from that IR must match the template's
// checked-in fixtures byte-for-byte. The bar is findings/failure, not the IR: the IR
// legitimately differs in provenance source, edge IDs and raw HCL attributes.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"preflight/generate"
	"preflight/golden/templates"
	"preflight/ingest"
	awsprovider "preflight/providers/aws"
	"preflight/providers/catalogue"
)

// pluginDir is the AWS provider golden/aws already pins (5.100.0), so validate runs
// offline. terraform stands in for tofu until the OpenTofu install is signed off.
func pluginDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "golden", "aws", ".terraform", "providers"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Skipf("no cached AWS provider at %s (run terraform init in golden/aws): %v", dir, err)
	}
	return dir
}

func terraform(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("terraform", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TF_IN_AUTOMATION=1", "CHECKPOINT_DISABLE=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("terraform %v: %v\n%s", args, err, out)
	}
}

func TestGenerate_ServerlessAPI_RoundTrips(t *testing.T) { roundTrip(t, "serverless-api") }

func TestGenerate_EventDriven_RoundTrips(t *testing.T) { roundTrip(t, "event-driven") }

func TestGenerate_LocalOrdersAPI_RoundTrips(t *testing.T) { roundTrip(t, "local-orders-api") }

func roundTrip(t *testing.T, id string) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not on PATH")
	}
	plugins := pluginDir(t)

	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	tpl, err := templates.Load(id)
	if err != nil {
		t.Fatalf("load %s: %v", id, err)
	}

	bundle, err := generate.Generate(tpl.Canvas, registry)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if len(bundle.Unsupported) != 0 {
		t.Fatalf("%s should generate fully, got unsupported: %+v", id, bundle.Unsupported)
	}
	dir := t.TempDir()
	if err := bundle.WriteDir(dir); err != nil {
		t.Fatalf("write bundle: %v", err)
	}

	terraform(t, dir, "init", "-backend=false", "-input=false", "-plugin-dir="+plugins)
	terraform(t, dir, "validate", "-no-color")
	// init leaves .terraform and a lock file behind; ingest must see only the bundle.
	if err := os.RemoveAll(filepath.Join(dir, ".terraform")); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(dir, ".terraform.lock.hcl"))

	res, err := ingest.Ingest(dir, registry, 1)
	if err != nil {
		t.Fatalf("ingest generated bundle: %v", err)
	}
	if res.IR == nil {
		t.Fatalf("generated bundle is below the Minimum Viable Graph threshold: %+v", res.Insufficient)
	}

	cat, err := catalogue.Load()
	if err != nil {
		t.Fatal(err)
	}
	got, err := templates.DeriveFromIR(id, res.IR, cat, tpl.Workload)
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	for name, gotBytes := range map[string][]byte{"findings": got.Findings, "failure": got.Failure} {
		want, err := templates.Raw(id, name)
		if err != nil {
			t.Fatalf("read fixture %s: %v", name, err)
		}
		if !bytes.Equal(gotBytes, want) {
			t.Errorf("%s/%s.json: round-tripped output differs from the fixture\n--- got ---\n%s\n--- want ---\n%s", id, name, gotBytes, want)
		}
	}
}

// TestGenerate_RawArgs_RoundTrip covers the raw arguments the network templates carry
// but no full round trip can yet (their findings fixtures need the unsupported nodes):
// each re-ingests under the canvas key it was generated from, with the same value.
// HCL ingest types literals, so publicly_accessible returns as bool false where the
// canvas path keeps the string "false"; the value is compared, not the Go type.
func TestGenerate_RawArgs_RoundTrip(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	tpl, err := templates.Load("simple-aws-network")
	if err != nil {
		t.Fatalf("load template: %v", err)
	}
	bundle, err := generate.Generate(tpl.Canvas, registry)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	dir := t.TempDir()
	if err := bundle.WriteDir(dir); err != nil {
		t.Fatalf("write bundle: %v", err)
	}
	res, err := ingest.Ingest(dir, registry, 1)
	if err != nil {
		t.Fatalf("ingest generated bundle: %v", err)
	}
	if res.IR == nil {
		t.Fatalf("generated bundle is below the Minimum Viable Graph threshold: %+v", res.Insufficient)
	}

	for _, tc := range []struct{ node, key string }{
		{"aws_db_instance.simple", "publicly_accessible"},
		{"aws_iam_role.simple_app", "assume_role_policy"},
		{"aws_route53_record.simple", "name"},
		{"aws_route53_record.simple", "type"},
	} {
		var want string
		for _, n := range tpl.Canvas.Nodes {
			if n.ID == tc.node {
				want = n.Capability[tc.key]
			}
		}
		if want == "" {
			t.Fatalf("%s: the template no longer states %s; pick another node", tc.node, tc.key)
		}
		found := false
		for _, n := range res.IR.Nodes {
			if n.ID != tc.node {
				continue
			}
			found = true
			got, ok := n.RawAttributes[tc.key]
			if !ok {
				t.Errorf("%s: %s did not come back from ingest; raw attributes: %v", tc.node, tc.key, n.RawAttributes)
			} else if fmt.Sprint(got) != want {
				t.Errorf("%s: %s round-tripped as %#v, want %q", tc.node, tc.key, got, want)
			}
		}
		if !found {
			t.Errorf("%s: node missing from the re-ingested IR", tc.node)
		}
	}
}
