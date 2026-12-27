package locallab

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"preflight/generate"
	"preflight/golden/templates"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
	"preflight/validate"
)

const varsTF = `variable "region" { type = string }
variable "aws_db_instance_db_password" {
  type      = string
  sensitive = true
}
variable "aws_db_instance_db_engine" { type = string }
variable "aws_lambda_function_fn_filename" { type = string }
variable "aws_sqs_queue_jobs_name" { type = string }
variable "already_defaulted" {
  type    = string
  default = "x"
}
`

var varsAddrs = map[string]string{
	"n-db":   "aws_db_instance.db",
	"n-fn":   "aws_lambda_function.fn",
	"n-jobs": "aws_sqs_queue.jobs",
}

func dirWith(t *testing.T, files map[string]string) string {
	t.Helper()
	d := t.TempDir()
	for n, c := range files {
		if err := os.WriteFile(filepath.Join(d, n), []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func TestBuildInputs_FillsAssumedAndHidesSecrets(t *testing.T) {
	tfv, filled, missing, _, err := BuildInputs(dirWith(t, map[string]string{"variables.tf": varsTF}), "us-east-1", varsAddrs)
	if err != nil || len(missing) != 0 {
		t.Fatalf("err=%v missing=%v", err, missing)
	}
	for _, want := range []string{`region = "us-east-1"`, `aws_db_instance_db_engine = "postgres"`, `aws_sqs_queue_jobs_name = "preflight-jobs"`,
		`aws_lambda_function_fn_filename = "` + StubZipName + `"`} {
		if !strings.Contains(string(tfv), want) {
			t.Errorf("tfvars lacks %q:\n%s", want, tfv)
		}
	}
	if strings.Contains(string(tfv), "already_defaulted") {
		t.Error("a variable that has a default was overridden")
	}
	for _, f := range filled {
		if f.Provenance != "assumed" {
			t.Errorf("%s provenance = %q, want assumed", f.Variable, f.Provenance)
		}
		if f.Argument == "password" && f.Value != "(hidden)" {
			t.Errorf("sensitive value leaked into the report: %q", f.Value)
		}
	}
	if len(filled) != 5 {
		t.Errorf("filled %d inputs, want 5", len(filled))
	}
	again, _, _, _, _ := BuildInputs(dirWith(t, map[string]string{"variables.tf": varsTF}), "us-east-1", varsAddrs)
	if !bytes.Equal(tfv, again) {
		t.Error("BuildInputs is not deterministic")
	}
}

// A variable with no placeholder is reported against its node, never guessed.
// "A name cannot end with a hyphen or contain two consecutive hyphens." The name in the code can have anything in it.
func TestShortNamesAreNamesThatAWSTakes(t *testing.T) {
	taken := map[string]string{}
	for _, name := range []string{"live_map", "cache__live_", "cache_live", "Cache_", "_____", "______", strings.Repeat("a", 60), strings.Repeat("a", 61)} {
		for sep, room := range map[string]int{"-": 40, "_": 64} {
			got, err := strconv.Unquote(short(room, sep)(name))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) > room || strings.Contains(got, sep+sep) || strings.HasSuffix(got, sep) || !strings.HasPrefix(got, "preflight"+sep) {
				t.Errorf("%q becomes %q", name, got)
			}
			if other, ok := taken[got]; ok {
				t.Errorf("%q and %q both become %q", name, other, got)
			}
			taken[got] = name
		}
	}
	if got := short(40, "-")("live_map"); got != `"preflight-live-map"` {
		t.Errorf("a name that fits is %s", got)
	}
}

func TestBuildInputs_UnknownVariableIsMissingNotGuessed(t *testing.T) {
	src := varsTF + `variable "aws_sqs_queue_jobs_exotic_setting" { type = string }` + "\n" + `variable "orphan_thing" { type = string }` + "\n"
	_, _, missing, _, err := BuildInputs(dirWith(t, map[string]string{"variables.tf": src}), "us-east-1", varsAddrs)
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 2 || missing[0].Variable != "aws_sqs_queue_jobs_exotic_setting" || missing[0].NodeID != "n-jobs" || missing[1].Variable != "orphan_thing" || missing[1].Address != "" {
		t.Errorf("missing = %+v", missing)
	}
}

func TestLab_MissingInputsStopsBeforeFloci(t *testing.T) {
	r := &fakeRunner{applyOut: applyOK}
	l, events := newTestLab(t, r, fakeFloci(t, validate.FlociVersion(), FlociAccount))
	b := generate.Bundle{
		Files:     map[string][]byte{"main.tf": []byte(s3Bundle), "variables.tf": []byte(`variable "aws_s3_bucket_assets_mystery" { type = string }`)},
		Addresses: map[string]string{"node-assets": "aws_s3_bucket.assets"},
	}
	if _, err := l.Up(context.Background(), b); err == nil {
		t.Fatal("Up succeeded with an input it could not supply")
	}
	if len(r.calls) != 0 {
		t.Errorf("commands ran before inputs were resolved: %v", r.calls)
	}
	last := (*events)[len(*events)-1]
	if last.Error == nil || last.Error.Code != CodeInputsMissing || last.NodeID != "node-assets" || !strings.Contains(last.Error.Detail, "aws_s3_bucket_assets_mystery") {
		t.Errorf("last event = %+v", last)
	}
}

func TestStubZip_IsDeterministicAndHoldsHandler(t *testing.T) {
	a, err := stubZip()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := stubZip()
	if !bytes.Equal(a, b) {
		t.Error("stub zip bytes differ between calls")
	}
	zr, err := zip.NewReader(bytes.NewReader(a), int64(len(a)))
	if err != nil || len(zr.File) != 1 || zr.File[0].Name != "index.py" {
		t.Fatalf("zip = %v, %v", zr, err)
	}
}

const fixtureVarsTF = `variable "aws_nat_gateway_a_allocation_id" { type = string }
variable "aws_nat_gateway_b_allocation_id" { type = string }
variable "aws_route53_record_www_zone_id" { type = string }
`

var fixtureAddrs = map[string]string{"n-a": "aws_nat_gateway.a", "n-b": "aws_nat_gateway.b", "n-www": "aws_route53_record.www"}

func TestBuildInputs_NamesTheStandInsItNeeds(t *testing.T) {
	tfv, filled, missing, fx, err := BuildInputs(dirWith(t, map[string]string{"variables.tf": fixtureVarsTF}), "us-east-1", fixtureAddrs)
	if err != nil || len(missing) != 0 {
		t.Fatalf("err=%v missing=%v", err, missing)
	}
	if !fx.Zone || fx.EIPs != 2 {
		t.Errorf("fixtures = %+v; want a zone and 2 Elastic IPs", fx)
	}
	out := string(substituteFixtures(tfv, fx, map[string]string{"zone": "Z123", "eip_0": "eipalloc-aaa", "eip_1": "eipalloc-bbb"}))
	for _, want := range []string{`aws_nat_gateway_a_allocation_id = "eipalloc-aaa"`, `aws_nat_gateway_b_allocation_id = "eipalloc-bbb"`, `aws_route53_record_www_zone_id = "Z123"`} {
		if !strings.Contains(out, want) {
			t.Errorf("substituted tfvars lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "fixture:") {
		t.Errorf("a placeholder token survived substitution:\n%s", out)
	}
	for _, f := range filled {
		if strings.Contains(f.Value, "fixture:") || f.Provenance != "assumed" {
			t.Errorf("report entry %+v leaks a token or lacks the assumed tag", f)
		}
	}
	hcl := string(fx.HCL())
	for _, want := range []string{`resource "aws_route53_zone" "zone"`, `resource "aws_eip" "eip_1"`, `output "eip_0"`} {
		if !strings.Contains(hcl, want) {
			t.Errorf("fixtures HCL lacks %q", want)
		}
	}
}

// fixtureRunner answers `tofu output` with stand-in IDs when run in the stand-ins directory.
type fixtureRunner struct {
	fakeRunner
	fixtureRuns []string
}

func (f *fixtureRunner) Run(ctx context.Context, dir string, env []string, stdout io.Writer, name string, args ...string) error {
	if name == "tofu" && strings.Contains(dir, "fixtures") {
		f.mu.Lock()
		f.fixtureRuns = append(f.fixtureRuns, args[0])
		f.calls = append(f.calls, append([]string{name}, args...))
		f.mu.Unlock()
		if args[0] == "output" {
			io.WriteString(stdout, `{"zone":{"value":"Z123"},"eip_0":{"value":"eipalloc-aaa"}}`)
		}
		return nil
	}
	return f.fakeRunner.Run(ctx, dir, env, stdout, name, args...)
}

func TestLab_StandInsAppliedBeforeBundleAndDestroyedAfter(t *testing.T) {
	r := &fixtureRunner{fakeRunner: fakeRunner{applyOut: applyOK}}
	l, _ := newTestLab(t, &r.fakeRunner, fakeFloci(t, validate.FlociVersion(), FlociAccount))
	l.Runner = r
	b := generate.Bundle{
		Files: map[string][]byte{"main.tf": []byte(s3Bundle), "variables.tf": []byte(
			"variable \"aws_nat_gateway_a_allocation_id\" { type = string }\nvariable \"aws_route53_record_www_zone_id\" { type = string }\n")},
		Addresses: map[string]string{"n-a": "aws_nat_gateway.a", "n-www": "aws_route53_record.www"},
	}
	res, err := l.Up(context.Background(), b)
	if err != nil {
		t.Fatalf("Up: %v", err)
	}
	if got := strings.Join(r.fixtureRuns, ","); got != "init,apply,output" {
		t.Errorf("stand-in commands = %s, want init,apply,output", got)
	}
	var sawZone bool
	for _, in := range res.Inputs {
		if in.Argument == "zone_id" && in.Value == "(local stand-in)" && in.Provenance == "assumed" {
			sawZone = true
		}
	}
	if !sawZone {
		t.Errorf("Result.Inputs does not report the zone stand-in as assumed: %+v", res.Inputs)
	}
	if err := l.Down(context.Background()); err != nil {
		t.Fatalf("Down: %v", err)
	}
	if got := strings.Join(r.fixtureRuns, ","); got != "init,apply,output" {
		t.Errorf("after Down, stand-in commands = %s; they go with the container", got)
	}
}

// Test traffic fills a bucket, and AWS removes only an empty one.
func TestTeardownOverrides_ABucketGoesWithWhatIsInIt(t *testing.T) {
	ov, entries := teardownOverrides(map[string]string{"n-lake": "aws_s3_bucket.lake"})
	if !strings.Contains(string(ov), "resource \"aws_s3_bucket\" \"lake\" {\n  force_destroy = true\n}") || len(entries) != 1 || entries[0].Provenance != "assumed" {
		t.Errorf("override = %s, entries = %+v", ov, entries)
	}
}

func TestTeardownOverrides_OnlyDatabasesAndOnlyLocally(t *testing.T) {
	ov, entries := teardownOverrides(map[string]string{"n-db": "aws_db_instance.prod", "n-q": "aws_sqs_queue.jobs"})
	if !strings.Contains(string(ov), `resource "aws_db_instance" "prod"`) || !strings.Contains(string(ov), "skip_final_snapshot = true") || strings.Contains(string(ov), "aws_sqs_queue") {
		t.Errorf("override = %s", ov)
	}
	if !strings.Contains(string(ov), "deletion_protection = false") {
		t.Errorf("override does not lift deletion protection: %s", ov)
	}
	if len(entries) != 2 || entries[0].Provenance != "assumed" || entries[0].NodeID != "n-db" {
		t.Errorf("entries = %+v; want two assumed entries for the database", entries)
	}
	if ov, entries := teardownOverrides(map[string]string{"n-q": "aws_sqs_queue.jobs"}); ov != nil || entries != nil {
		t.Errorf("a bundle without a database got an override: %s", ov)
	}
}

// A bundle that does not declare the generator's target variables gets no -var for them
// (tofu rejects an undeclared variable); one that does gets all four.
func TestTargetVars_OnlyDeclared(t *testing.T) {
	if got := targetVars("http://127.0.0.1:1", map[string]bool{"region": true}); len(got) != 0 {
		t.Errorf("undeclared variables were passed: %v", got)
	}
	all := map[string]bool{"preflight_target": true, "floci_endpoint": true, "floci_access_key": true, "floci_secret_key": true}
	got := strings.Join(targetVars("http://127.0.0.1:1", all), " ")
	for _, want := range []string{"-var=preflight_target=floci", "-var=floci_endpoint=http://127.0.0.1:1", "-var=floci_access_key=" + DummyAccessKey} {
		if !strings.Contains(got, want) {
			t.Errorf("targetVars lacks %q: %s", want, got)
		}
	}
}

// The starter designs with a function have to come up locally: every input their Terraform asks for has a local value, and
// the local AWS takes every kind of resource in them. The live test applies them; this one needs no Docker.
func TestBuildInputs_SuppliesTheStarterDesignsThatRunLocally(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"local-orders-api", "event-driven", "serverless-api"} {
		tpl, err := templates.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		bundle, err := generate.Generate(tpl.Canvas, registry)
		if err != nil || len(bundle.Unsupported) != 0 {
			t.Fatalf("%s: err=%v unsupported=%v", id, err, bundle.Unsupported)
		}
		dir := t.TempDir()
		if err := bundle.WriteDir(dir); err != nil {
			t.Fatal(err)
		}
		_, _, missing, fx, err := BuildInputs(dir, "us-east-1", bundle.Addresses)
		if err != nil || len(missing) != 0 || !fx.Zone {
			t.Errorf("%s: err=%v missing=%+v stand-ins=%+v", id, err, missing, fx)
		}
		for node, addr := range bundle.Addresses {
			typ, _, _ := strings.Cut(addr, ".")
			if c := registry[typ].LocalCoverage; c != providers.LocalAPIOnly && c != providers.LocalRealBackend {
				t.Errorf("%s: %s is %q in the local AWS", id, node, c)
			}
		}
	}
}
