package repo_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"go.yaml.in/yaml/v3"

	"preflight/applyerr"
	"preflight/core"
	"preflight/exporters/repo"
	"preflight/generate"
	"preflight/golden/templates"
	awsprovider "preflight/providers/aws"
)

type built struct {
	id     string
	bundle generate.Bundle
	repo   repo.Repo
}

func buildAll(t *testing.T) []built {
	t.Helper()
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	ids, err := templates.IDs()
	if err != nil {
		t.Fatal(err)
	}
	var out []built
	for _, id := range ids {
		tpl, err := templates.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		b, err := generate.Generate(tpl.Canvas, reg)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		r, err := repo.Build(tpl.Canvas, b, repo.Meta{Name: tpl.Meta.Name, SessionID: "sess-1", Version: 3})
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		out = append(out, built{id, b, r})
	}
	if len(out) < 6 {
		t.Fatalf("only %d golden templates", len(out))
	}
	return out
}

// blocks returns every "# preflight:node" block's text in src, trimmed.
func blocks(src string) []string {
	var out []string
	for _, part := range strings.Split("\n"+src, "\n# preflight:node ")[1:] {
		out = append(out, strings.TrimSpace("# preflight:node "+part))
	}
	return out
}

func TestResourceBlocksAreByteIdentical_ToWhatRanLocally(t *testing.T) {
	for _, b := range buildAll(t) {
		want := blocks(string(b.bundle.Files["main.tf"]))
		var got []string
		for name, data := range b.repo.Files {
			if strings.HasSuffix(name, ".tf") && !strings.Contains(name, "/") && name != "variables.tf" && name != "outputs.tf" && name != "preflight.tf" && name != "providers.tf" {
				got = append(got, blocks(string(data))...)
			}
		}
		sort.Strings(want)
		sort.Strings(got)
		if len(want) == 0 || strings.Join(want, "\x00") != strings.Join(got, "\x00") {
			t.Errorf("%s: the exported resource blocks differ from the bundle's (%d vs %d blocks)", b.id, len(got), len(want))
		}
		for _, name := range []string{"variables.tf", "outputs.tf", "preflight.tf"} {
			if orig, ok := b.bundle.Files[name]; ok && !bytes.Equal(orig, b.repo.Files[name]) {
				t.Errorf("%s: %s was changed in the export", b.id, name)
			}
		}
	}
}

func TestOnlyTheProviderConfigurationDiffers_AndItIsTheRealAWSAlone(t *testing.T) {
	for _, b := range buildAll(t) {
		p := string(b.repo.Files["providers.tf"])
		if !strings.Contains(p, `provider "aws"`) || !strings.Contains(p, "region = var.region") {
			t.Errorf("%s: providers.tf = %s", b.id, p)
		}
		for name, data := range b.repo.Files {
			s := strings.ToLower(string(data))
			for _, leak := range []string{"floci", "preflight_target", "access_key", "secret_key", "endpoints", "skip_credentials_validation", "localhost", "127.0.0.1"} {
				// The README and comments may talk about the local emulator; no .tf or CI file may configure it.
				if strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".hcl") {
					if strings.Contains(s, leak) && !(leak == "access_key" && strings.Contains(s, "aws_access_key_id")) {
						t.Errorf("%s: %s mentions %q; the local lab's settings must not reach the export", b.id, name, leak)
					}
				}
			}
		}
	}
}

func TestNoCredentialsAnywhere(t *testing.T) {
	scrub := applyerr.NewScrubber(nil)
	for _, b := range buildAll(t) {
		for name, data := range b.repo.Files {
			if _, counts := scrub.ScrubCounted(benign(string(data))); len(counts) > 0 {
				t.Errorf("%s: %s contains secret-shaped content: %v", b.id, name, counts)
			}
		}
		// The example variables file assigns nothing: every line is a comment or blank.
		for _, line := range strings.Split(string(b.repo.Files["terraform.tfvars.example"]), "\n") {
			if l := strings.TrimSpace(line); l != "" && !strings.HasPrefix(l, "#") {
				t.Errorf("%s: terraform.tfvars.example assigns a value: %q", b.id, line)
			}
		}
		if !strings.Contains(string(b.repo.Files[".gitignore"]), "*.tfvars") {
			t.Errorf("%s: tfvars files are not git-ignored", b.id)
		}
	}
}

func TestEveryTerraformFileParses_AndIsCanonicallyFormatted(t *testing.T) {
	for _, b := range buildAll(t) {
		for name, data := range b.repo.Files {
			if !strings.HasSuffix(name, ".tf") && !strings.HasSuffix(name, ".tftest.hcl") && !strings.HasSuffix(name, ".hcl") {
				continue
			}
			if _, d := hclsyntax.ParseConfig(data, name, hcl.InitialPos); d.HasErrors() {
				t.Errorf("%s: %s does not parse: %s", b.id, name, d.Error())
			}
			if !bytes.Equal(hclwrite.Format(data), data) {
				t.Errorf("%s: %s is not canonically formatted (tofu fmt -check would fail)", b.id, name)
			}
		}
	}
}

func TestTheTestFile_MocksTheProvider_FillsEveryOpenVariable_AndAssertsWhatTheDesignStates(t *testing.T) {
	sawAssert := false
	for _, b := range buildAll(t) {
		tf := string(b.repo.Files["tests/design.tftest.hcl"])
		if !strings.Contains(tf, `mock_provider "aws" {`) || !strings.Contains(tf, `command = plan`) {
			t.Errorf("%s: tests are not mocked plan-mode runs:\n%s", b.id, tf)
		}
		f, _ := hclsyntax.ParseConfig(b.repo.Files["variables.tf"], "variables.tf", hcl.InitialPos)
		for _, blk := range f.Body.(*hclsyntax.Body).Blocks {
			if blk.Type == "variable" {
				if _, hasDefault := blk.Body.Attributes["default"]; !hasDefault && !strings.Contains(tf, blk.Labels[0]+" ") && !strings.Contains(tf, blk.Labels[0]+"=") {
					t.Errorf("%s: the tests give no value to required variable %s", b.id, blk.Labels[0])
				}
			}
		}
		if strings.Contains(tf, "assert {") {
			sawAssert = true
		}
		if len(b.repo.Checks) > 0 && !strings.Contains(string(b.repo.Files["README.md"]), b.repo.Checks[0]) {
			t.Errorf("%s: the README does not say what the tests check", b.id)
		}
	}
	if !sawAssert {
		t.Error("no golden template produced a single assertion; the encryption/Multi-AZ/public-access checks are not wired")
	}
}

func TestCIWorkflow_RunsBothToolsThroughFormatInitValidateLintAndTest(t *testing.T) {
	for _, b := range buildAll(t) {
		var wf struct {
			Jobs map[string]struct {
				Strategy struct {
					Matrix struct {
						Tool []string `yaml:"tool"`
					} `yaml:"matrix"`
				} `yaml:"strategy"`
				Steps []map[string]any `yaml:"steps"`
			} `yaml:"jobs"`
		}
		if err := yaml.Unmarshal(b.repo.Files[".github/workflows/ci.yml"], &wf); err != nil {
			t.Fatalf("%s: workflow is not YAML: %v", b.id, err)
		}
		job := wf.Jobs["check"]
		if strings.Join(job.Strategy.Matrix.Tool, ",") != "opentofu,terraform" {
			t.Errorf("%s: matrix = %v", b.id, job.Strategy.Matrix.Tool)
		}
		var runs []string
		for _, s := range job.Steps {
			if r, ok := s["run"].(string); ok {
				runs = append(runs, r)
			}
		}
		all := strings.Join(runs, "\n")
		for _, want := range []string{"fmt -check -recursive", "init -backend=false", "validate", "tflint", "test"} {
			if !strings.Contains(all, want) {
				t.Errorf("%s: CI lacks a %q step: %v", b.id, want, runs)
			}
		}
	}
}

func TestREADME_SaysWhatItIs_WhereItCameFrom_AndWhatIsMissing(t *testing.T) {
	for _, b := range buildAll(t) {
		r := string(b.repo.Files["README.md"])
		for _, want := range []string{"## The architecture", "## Deploying", "## What the tests check", "OpenTofu", "Terraform", "session `sess-1`", "report version 3", "never stored in this repository"} {
			if !strings.Contains(r, want) {
				t.Errorf("%s: README lacks %q", b.id, want)
			}
		}
		for _, o := range b.repo.Omitted {
			heading := "## Not included"
			if o.Incomplete {
				heading = "## Still to add"
			}
			if _, below, found := strings.Cut(r, heading); !found || !strings.Contains(below, o.Reason) {
				t.Errorf("%s: the README does not say under %q that %s: %s", b.id, heading, o.NodeID, o.Reason)
			}
		}
	}
}

// The README of the owner's design, made anonymous: every part by its name and where its code is, nothing said to be missing
// from a repository that has everything, and the one size AWS does not take under a heading that says so.
func TestREADME_OfACompleteDesign(t *testing.T) {
	var doc core.CanvasDocument
	data, err := os.ReadFile(filepath.Join("..", "..", "golden", "designs", "web-tiers", "canvas.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc.Nodes[1].Label = "Public   A" // as someone types it
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate.Generate(doc, reg)
	if err != nil {
		t.Fatal(err)
	}
	r, err := repo.Build(doc, b, repo.Meta{Name: "Web"})
	if err != nil {
		t.Fatal(err)
	}
	readme := string(r.Files["README.md"])
	for _, want := range []string{
		"| Component | In the code | File |\n|---|---|---|\n| Front | `aws_lb.load_balancer_13` | `compute.tf` |\n| Server A | `aws_instance.compute_15` | `compute.tf` |\n",
		"| Public A | `aws_subnet.network_boundary_2` | `network.tf` |",
		"## In the drawing, and not in the code\n\n- Orders (`aws_rds_cluster.managed_database_19`): Its allocated storage (GB), 100, is not in the code. The storage of Aurora grows with the data in it, and AWS takes no size for it.\n",
		"The state is a file on your computer until you configure a backend",
		".terraform.lock.hcl",
	} {
		if !strings.Contains(readme, want) {
			t.Errorf("the README has no\n%s\n%s", want, readme)
		}
	}
	if want := []string{"Network: DNS works in it", "Network: what stands in it can get a DNS name"}; !slices.Equal(r.Checks, want) {
		t.Errorf("what its tests check is said as %q, want %q", r.Checks, want)
	}
	if rows := strings.Count(readme, "| `aws_"); rows != len(doc.Nodes) {
		t.Errorf("%d parts in the table, want the %d that are drawn", rows, len(doc.Nodes))
	}
	for _, not := range []string{"## Not included", "## Still to add", "still needs"} {
		if strings.Contains(readme, not) {
			t.Errorf("everything is in the code, and the README has %q:\n%s", not, readme)
		}
	}
}

// A load balancer with an arrow to a function or an instance is exported with everything it needs to pass a request on, next to
// it in the same file. One without an arrow, or with an arrow to something Preflight cannot attach, passes none on, and the
// export has to say so.
func TestExport_ALoadBalancerIsComplete_OrTheREADMESaysWhatItNeeds(t *testing.T) {
	complete, lacking := 0, 0
	for _, b := range append(buildAll(t), withoutTargets(t, "local-orders-api")) {
		for node, addr := range b.bundle.Addresses {
			name, isLB := strings.CutPrefix(addr, "aws_lb.")
			if !isLB {
				continue
			}
			compute, r := string(b.repo.Files["compute.tf"]), string(b.repo.Files["README.md"])
			if !strings.Contains(r, "| `"+addr+"` |") {
				t.Errorf("%s: the load balancer itself is exported, and the README's list of the architecture leaves it out", b.id)
			}
			i := slices.IndexFunc(b.repo.Omitted, func(o generate.Unsupported) bool { return o.NodeID == node })
			if i < 0 {
				complete++
				for _, part := range []string{`"aws_lb_listener" "` + name, `"aws_lb_target_group" "` + name, `"aws_lb_target_group_attachment" "` + name} {
					if !strings.Contains(compute, "resource "+part) {
						t.Errorf("%s: %s is said to be complete, and compute.tf has no %s", b.id, node, part)
					}
				}
				continue
			}
			lacking++
			o := b.repo.Omitted[i]
			if !o.Incomplete || !strings.Contains(o.Reason, "listener") || !strings.Contains(o.Reason, "target group") {
				t.Errorf("%s: %s is listed as %+v", b.id, node, o)
			}
			if strings.Contains(compute, `"aws_lb_listener" "`+name) {
				t.Errorf("%s: %s has a listener, and is listed without one", b.id, node)
			}
			if !strings.Contains(r, o.Reason) || !strings.Contains(r, "## Still to add") {
				t.Errorf("%s: the README does not say what %s still needs", b.id, node)
			}
		}
	}
	if complete < 4 || lacking < 3 {
		t.Fatalf("only %d complete and %d incomplete load balancers in the templates", complete, lacking)
	}
}

// withoutTargets is a template whose load balancers have lost their arrows.
func withoutTargets(t *testing.T, id string) built {
	t.Helper()
	tpl, err := templates.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	service := map[string]string{}
	for _, n := range tpl.Canvas.Nodes {
		service[n.ID] = n.ServiceID
	}
	tpl.Canvas.Edges = slices.DeleteFunc(tpl.Canvas.Edges, func(e core.CanvasEdge) bool {
		return service[e.From] == "aws_lb" && e.Type == core.EdgeTypeRoutesTo
	})
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate.Generate(tpl.Canvas, reg)
	if err != nil {
		t.Fatal(err)
	}
	r, err := repo.Build(tpl.Canvas, b, repo.Meta{Name: tpl.Meta.Name})
	if err != nil {
		t.Fatal(err)
	}
	return built{id + " without targets", b, r}
}

func TestBuildIsDeterministic_AndRefusesAnEmptyDesign(t *testing.T) {
	a, b := buildAll(t), buildAll(t)
	for i := range a {
		for name, data := range a[i].repo.Files {
			if !bytes.Equal(data, b[i].repo.Files[name]) {
				t.Errorf("%s: %s differs between two builds", a[i].id, name)
			}
		}
	}
	if _, err := repo.Build(core.CanvasDocument{}, generate.Bundle{}, repo.Meta{}); err == nil {
		t.Error("an empty bundle produced a repository")
	}
}

// Live: the exported repositories pass their own steps under both tools. Needs tofu, terraform and
// tflint on the PATH and the network; set PREFLIGHT_EXPORT_LIVE=1.
func TestLive_ExportsPassTheirOwnStepsUnderBothTools(t *testing.T) {
	if os.Getenv("PREFLIGHT_EXPORT_LIVE") != "1" {
		t.Skip("set PREFLIGHT_EXPORT_LIVE=1 to run the exports under tofu and terraform")
	}
	cache := filepath.Join(os.TempDir(), "preflight-export-plugin-cache")
	_ = os.MkdirAll(cache, 0o755)
	for _, b := range append(buildAll(t), buildOpen(t)...) {
		dir := t.TempDir()
		for name, data := range b.repo.Files {
			p := filepath.Join(dir, filepath.FromSlash(name))
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for _, tool := range []string{"tofu", "terraform"} {
			if _, err := exec.LookPath(tool); err != nil {
				t.Fatalf("%s is not installed", tool)
			}
			for _, step := range [][]string{{"fmt", "-check", "-recursive"}, {"init", "-backend=false", "-input=false"}, {"validate"}, {"test"}} {
				cmd := exec.Command(tool, append(step, "-no-color")[0:len(step)]...)
				if step[0] == "fmt" {
					cmd = exec.Command(tool, step...)
				}
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "TF_PLUGIN_CACHE_DIR="+cache, "TF_IN_AUTOMATION=1", "AWS_EC2_METADATA_DISABLED=true")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("%s: %s %s failed: %v\n%s", b.id, tool, strings.Join(step, " "), err, tail(string(out)))
				}
			}
		}
		if _, err := exec.LookPath("tflint"); err == nil {
			cmd := exec.Command("tflint")
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s: tflint failed: %v\n%s", b.id, err, tail(string(out)))
			}
		}
	}
}

// benign blanks the lines that name a secret-looking argument but hold no secret: a reference to a
// variable, the test placeholder, or the "..." of the example file. Anything else is left for the
// scrubber to judge, so a real value written next to a name like "password" is still caught.
func benign(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "#"))
		if i := strings.Index(t, "="); i >= 0 {
			v := strings.TrimSpace(t[i+1:])
			if strings.HasPrefix(v, "var.") || v == `"placeholder"` || v == "..." {
				continue
			}
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

func TestTheCredentialCheckStillCatchesARealSecret(t *testing.T) {
	scrub := applyerr.NewScrubber(nil)
	if _, counts := scrub.ScrubCounted(benign("password = \"hunter2hunter2\"\nAKIAIOSFODNN7EXAMPLE")); len(counts) == 0 {
		t.Error("a real-looking secret passed the credential check")
	}
	if _, counts := scrub.ScrubCounted(benign("password = var.db_password\n  x_password = \"placeholder\"\n# y_password = ...")); len(counts) != 0 {
		t.Errorf("benign lines were flagged: %v", counts)
	}
}

func tail(s string) string {
	if len(s) > 1500 {
		return s[len(s)-1500:]
	}
	return s
}

// The exported tests can fail: weakening a property the design states makes `tofu test` fail.
func TestLive_AWeakenedPropertyFailsTheExportedTests(t *testing.T) {
	if os.Getenv("PREFLIGHT_EXPORT_LIVE") != "1" {
		t.Skip("set PREFLIGHT_EXPORT_LIVE=1")
	}
	cache := filepath.Join(os.TempDir(), "preflight-export-plugin-cache")
	_ = os.MkdirAll(cache, 0o755)
	for _, b := range buildAll(t) {
		if b.id != "simple-aws-network" {
			continue
		}
		dir := t.TempDir()
		for name, data := range b.repo.Files {
			p := filepath.Join(dir, filepath.FromSlash(name))
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			if strings.HasSuffix(name, "data.tf") {
				data = []byte(strings.Replace(string(data), "storage_encrypted       = true", "storage_encrypted       = false", 1))
			}
			if err := os.WriteFile(p, data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		run := func(args ...string) ([]byte, error) {
			cmd := exec.Command("tofu", args...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "TF_PLUGIN_CACHE_DIR="+cache, "TF_IN_AUTOMATION=1")
			return cmd.CombinedOutput()
		}
		if out, err := run("init", "-backend=false", "-input=false"); err != nil {
			t.Fatalf("init: %v\n%s", err, tail(string(out)))
		}
		out, err := run("test", "-no-color")
		if err == nil || !strings.Contains(string(out), "storage_encrypted is true in the design") {
			t.Errorf("a weakened design passed its own tests (err=%v):\n%s", err, tail(string(out)))
		}
	}
}
