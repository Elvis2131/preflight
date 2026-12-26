package exportgate

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/validate"
	"preflight/validate/locallab"
)

type fakeRunner struct {
	mu    sync.Mutex
	calls []string
	files map[string]string // what was in the working directory at the first call
	fail  map[string]string // "tool arg" -> output; the command fails with that output
}

func (f *fakeRunner) Run(_ context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	key := name + " " + strings.Join(args, " ")
	f.mu.Lock()
	f.calls = append(f.calls, key+"|env="+strings.Join(env, ","))
	if f.files == nil {
		f.files = map[string]string{}
		filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() {
				b, _ := os.ReadFile(p)
				rel, _ := filepath.Rel(dir, p)
				f.files[filepath.ToSlash(rel)] = string(b)
			}
			return nil
		})
	}
	f.mu.Unlock()
	if strings.HasSuffix(key, " version -json") {
		io.WriteString(out, `{"terraform_version":"1.13.1"}`)
	}
	for sub, text := range f.fail {
		if strings.Contains(key, sub) {
			io.WriteString(out, text)
			return errors.New("exit 1")
		}
	}
	return nil
}

func found(string) (string, error) { return "/bin/x", nil }

func lookup(missing ...string) func(string) (string, error) {
	return func(t string) (string, error) {
		for _, m := range missing {
			if m == t {
				return "", errors.New("not found")
			}
		}
		return "/bin/" + t, nil
	}
}

func okApply(context.Context, map[string][]byte, Options) (string, string, error) { return "", "", nil }

func wait(t *testing.T, g *Gate) Result {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r := g.Snapshot(); r.Done {
			return r
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the gate did not finish")
	return Result{}
}

func export() map[string][]byte {
	return map[string][]byte{"main.tf": []byte("x"), "variables.tf": []byte("y"), "tests/design.tftest.hcl": []byte("z")}
}

func step(r Result, id string) Step {
	for _, s := range r.Steps {
		if s.ID == id {
			return s
		}
	}
	return Step{ID: "MISSING"}
}

func TestGate_EveryStepRunsUnderBothTools_AndAllPassingMeansPassed(t *testing.T) {
	fr := &fakeRunner{}
	g, err := Start(context.Background(), export(), Options{Runner: fr, LookPath: found, Apply: okApply})
	if err != nil {
		t.Fatal(err)
	}
	r := wait(t, g)
	if !r.Passed || len(r.Unverified) != 0 {
		t.Fatalf("result = %+v", r)
	}
	for _, id := range []string{"tofu-fmt", "tofu-init", "tofu-validate", "tofu-test", "terraform-fmt", "terraform-init", "terraform-validate", "terraform-test", "tflint", "floci-apply"} {
		if step(r, id).Status != Passed {
			t.Errorf("step %s = %+v", id, step(r, id))
		}
	}
	all := strings.Join(fr.calls, "\n")
	for _, want := range []string{"tofu fmt -check -recursive", "terraform init -backend=false", "tofu test", "terraform validate"} {
		if !strings.Contains(all, want) {
			t.Errorf("commands lack %q", want)
		}
	}
	if fr.files["tests/design.tftest.hcl"] != "z" || fr.files["main.tf"] != "x" {
		t.Errorf("the working copy did not hold the exported files: %v", fr.files)
	}
}

func TestGate_NoCloudCredentialsReachAnyTool(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIAREALLOOKINGKEY123")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "supersecret")
	t.Setenv("AWS_PROFILE", "prod")
	t.Setenv("TF_PLUGIN_CACHE_DIR", "/somebody/elses")
	cache := filepath.Join(t.TempDir(), "cache")
	files := export()
	for name := range files {
		files[name] = nil // readable as HCL, so that the check knows which provider is asked for
	}
	fr := &fakeRunner{}
	g, _ := Start(context.Background(), files, Options{Runner: fr, LookPath: found, Apply: okApply, PluginCache: cache})
	wait(t, g)
	for _, c := range fr.calls {
		for _, bad := range []string{"AKIAREAL", "supersecret", "AWS_PROFILE", "AWS_ACCESS_KEY_ID"} {
			if strings.Contains(c, bad) {
				t.Errorf("a credential variable reached a tool: %q in %s", bad, c)
			}
		}
		// The shared plugin folder is Preflight's own, and only an init gets it.
		if init := strings.Contains(c, " init "); init != strings.Contains(c, "TF_PLUGIN_CACHE_DIR="+cache) || strings.Contains(c, "/somebody/elses") {
			t.Errorf("the shared plugin folder is not as it should be: %s", c)
		}
	}
}

// What the local AWS did not create was not checked. That is not a failure of the code, and it is not a pass.
func TestGate_WhatTheLocalAWSLeavesOutIsNotVerified(t *testing.T) {
	parts := []locallab.LeftOut{
		{Message: "Orders is not in the local environment. The local AWS did not create it.", Detail: "InvalidAction: CreateDBCluster"},
		{Message: "Shop is not in the local environment, because Orders is not there."},
	}
	g, _ := Start(context.Background(), export(), Options{Runner: &fakeRunner{}, LookPath: found, Apply: func(context.Context, map[string][]byte, Options) (string, string, error) {
		return locallab.CodeLeftOut, leftOut(parts), nil
	}})
	r := wait(t, g)
	s := step(r, "floci-apply")
	if !r.Passed || len(r.Unverified) != 1 || s.Status != NotVerified {
		t.Fatalf("result = %+v, want one step that is not verified", r)
	}
	if want := "The code was built in a local AWS, but not all of it. " + parts[0].Message + " " + parts[1].Message; s.Detail != want || s.Output != parts[0].Detail {
		t.Errorf("the step says %q with %q, want %q with %q", s.Detail, s.Output, want, parts[0].Detail)
	}
}

func TestGate_AFailedStepBlocksTheExport_WithTheToolsOwnWords(t *testing.T) {
	fr := &fakeRunner{fail: map[string]string{"terraform validate": "Error: Reference to undeclared resource\n  on main.tf line 3\npassword=hunter2hunter2"}}
	g, _ := Start(context.Background(), export(), Options{Runner: fr, LookPath: found, Apply: okApply})
	r := wait(t, g)
	if r.Passed {
		t.Fatal("a failed validate still passed the gate")
	}
	s := step(r, "terraform-validate")
	if s.Status != Failed || !strings.Contains(s.Output, "undeclared resource") || strings.Contains(s.Output, "hunter2hunter2") {
		t.Errorf("failed step = %+v", s)
	}
	if step(r, "tofu-validate").Status != Passed {
		t.Error("the other tool's steps should still have run and passed")
	}
}

func TestGate_AFailedInitSkipsTheStepsThatNeedIt_ButNeverCallsThemPassed(t *testing.T) {
	fr := &fakeRunner{fail: map[string]string{"tofu init": "Error: Failed to install provider"}}
	g, _ := Start(context.Background(), export(), Options{Runner: fr, LookPath: found, Apply: okApply})
	r := wait(t, g)
	if r.Passed || step(r, "tofu-init").Status != Failed || step(r, "tofu-validate").Status != NotVerified || step(r, "tofu-test").Status != NotVerified {
		t.Errorf("steps = %+v", r.Steps)
	}
}

func TestGate_ATestThatFailsFailsTheGate(t *testing.T) {
	fr := &fakeRunner{fail: map[string]string{"tofu test": "run \"design_holds\"... fail\n  aws_db_instance.x: multi_az is true in the design"}}
	g, _ := Start(context.Background(), export(), Options{Runner: fr, LookPath: found, Apply: okApply})
	r := wait(t, g)
	if r.Passed || step(r, "tofu-test").Status != Failed || !strings.Contains(step(r, "tofu-test").Output, "multi_az") {
		t.Errorf("result = %+v", r)
	}
}

func TestGate_AMissingToolIsNotVerified_NeverPassed(t *testing.T) {
	g, _ := Start(context.Background(), export(), Options{Runner: &fakeRunner{}, LookPath: lookup("terraform", "tflint"), Apply: okApply})
	r := wait(t, g)
	if !r.Passed {
		t.Errorf("nothing failed, so the gate passes: %+v", r)
	}
	if len(r.Unverified) != 5 {
		t.Errorf("unverified = %v; want terraform's four steps and tflint", r.Unverified)
	}
	for _, id := range []string{"terraform-fmt", "terraform-test", "tflint"} {
		if s := step(r, id); s.Status != NotVerified || !strings.Contains(s.Detail, "not installed") {
			t.Errorf("%s = %+v", id, s)
		}
	}
}

func TestGate_TheLocalApplyDecidesBetweenFailedAndNotVerified(t *testing.T) {
	for _, tc := range []struct {
		code string
		want Status
	}{
		{locallab.CodeApplyFailed, Failed},
		{locallab.CodeInitFailed, Failed},
		{locallab.CodeTofuMissing, NotVerified},
		{locallab.CodeInputsMissing, NotVerified},
		{locallab.CodeFlociUnavailable, NotVerified},
		{locallab.CodeStaticCheckFailed, NotVerified},
		{"something_new", NotVerified},
	} {
		apply := func(context.Context, map[string][]byte, Options) (string, string, error) {
			return tc.code, "detail for " + tc.code, errors.New("boom")
		}
		g, _ := Start(context.Background(), export(), Options{Runner: &fakeRunner{}, LookPath: found, Apply: apply})
		r := wait(t, g)
		s := step(r, "floci-apply")
		if s.Status != tc.want {
			t.Errorf("%s: %+v, want %s", tc.code, s, tc.want)
		}
		if (tc.want == Failed) == r.Passed {
			t.Errorf("%s: gate passed=%v", tc.code, r.Passed)
		}
		if tc.want == NotVerified && len(r.Unverified) == 0 {
			t.Errorf("%s: not listed as unverified", tc.code)
		}
	}
}

// The local AWS refuses a part, and then the clearing up goes wrong too. The first is about the code, and is what counts.
func TestGate_ARefusedBuildStaysAFailure_WhenClearingUpFailsToo(t *testing.T) {
	bin := t.TempDir()
	refused := `{"type":"apply_errored","hook":{"resource":{"addr":"aws_vpc.main"}}}
{"@level":"error","type":"diagnostic","diagnostic":{"severity":"error","summary":"creating EC2 VPC: InvalidVpcRange","detail":"","address":"aws_vpc.main"}}`
	script := "#!/bin/sh\ncase \"$1\" in\n  version) echo '{\"terraform_version\":\"1.13.1\"}' ;;\n  apply) cat <<'EOF'\n" + refused + "\nEOF\n    exit 1 ;;\n  destroy) echo 'Error: it cannot be removed'; exit 1 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "tofu"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	_, pinned, _ := strings.Cut(validate.FlociImage(), ":")
	pinned, _, _ = strings.Cut(pinned, "@")
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			io.WriteString(w, `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>`+locallab.FlociAccount+`</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`)
			return
		}
		io.WriteString(w, `{"version":"`+pinned+`"}`)
	}))
	defer local.Close()
	files := map[string][]byte{"main.tf": []byte("resource \"aws_vpc\" \"main\" {\n  cidr_block = \"10.0.0.0/8\"\n}\n"), "providers.tf": []byte("provider \"aws\" {\n  region = \"us-east-1\"\n}\n")}
	g, err := Start(context.Background(), files, Options{Runner: &fakeRunner{}, LookPath: found, ExternalEndpoint: local.URL, Addresses: map[string]string{"vpc": "aws_vpc.main"}})
	if err != nil {
		t.Fatal(err)
	}
	r := Result{}
	for deadline := time.Now().Add(30 * time.Second); !r.Done && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		r = g.Snapshot()
	}
	if s := step(r, "floci-apply"); r.Passed || s.Status != Failed || !strings.Contains(s.Output, "InvalidVpcRange") {
		t.Errorf("passed = %v, step = %+v; want a failure with the answer of the local AWS", r.Passed, s)
	}
}

// Preflight is stopped in the middle of a check: the tool it runs is stopped, and its folder is gone.
func TestRegistry_CloseStopsWhatRuns(t *testing.T) {
	started, ended := make(chan struct{}), make(chan struct{})
	reg := &Registry{}
	if _, err := reg.Begin(context.Background(), export(), Options{Runner: &fakeRunner{}, LookPath: found, Apply: func(ctx context.Context, _ map[string][]byte, _ Options) (string, string, error) {
		close(started)
		<-ctx.Done()
		close(ended)
		return "", "", ctx.Err()
	}}); err != nil {
		t.Fatal(err)
	}
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := reg.Close(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	default:
		t.Error("the check goes on after Preflight was stopped")
	}
	if _, err := reg.Begin(context.Background(), export(), Options{Runner: &fakeRunner{}, LookPath: found, Apply: okApply}); err == nil {
		t.Error("a new check started while Preflight is being stopped")
	}
}

func TestStart_RefusesFileNamesThatEscapeTheWorkingDirectory(t *testing.T) {
	for _, name := range []string{"../evil.tf", "/etc/x.tf", "a/../../b.tf", `a\b.tf`, "", "./x.tf", "a//b.tf"} {
		if _, err := Start(context.Background(), map[string][]byte{name: []byte("x")}, Options{Runner: &fakeRunner{}, LookPath: found, Apply: okApply}); err == nil {
			t.Errorf("%q was accepted", name)
		}
	}
}

// The server asks for a check by its id, also after this process was started again. That id must not lead to another check.
func TestRegistry_AnIDIsNotUsedAgainAfterARestart(t *testing.T) {
	seen := map[string]bool{}
	for range 3 { // three processes, one after the other
		reg := &Registry{}
		id, err := reg.Begin(context.Background(), export(), Options{Runner: &fakeRunner{}, LookPath: found, Apply: okApply})
		if err != nil {
			t.Fatal(err)
		}
		if seen[id] {
			t.Errorf("the id %s was used by the process before", id)
		}
		seen[id] = true
		_ = reg.Close(context.Background())
	}
}

func TestRegistry_OneGateAtATime_AndOldOnesAreForgotten(t *testing.T) {
	slow := func(context.Context, map[string][]byte, Options) (string, string, error) {
		time.Sleep(200 * time.Millisecond)
		return "", "", nil
	}
	reg := &Registry{}
	id, err := reg.Begin(context.Background(), export(), Options{Runner: &fakeRunner{}, LookPath: found, Apply: slow})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Begin(context.Background(), export(), Options{Runner: &fakeRunner{}, LookPath: found, Apply: slow}); err == nil {
		t.Error("two export checks ran at once")
	}
	for i := 0; i < 50; i++ {
		if r, ok := reg.Get(id); ok && r.Done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, ok := reg.Get("nope"); ok {
		t.Error("an unknown gate was found")
	}
}

// Whoever reads a failure learns what did not work, in which part of their design, and what to do. The tool's own words are
// kept apart from that.
func TestGate_AFailureIsSaidInWords_ForThePartOfTheDesign(t *testing.T) {
	policy := `Error: "assume_role_policy" contains an invalid JSON policy: not a JSON object

  with aws_iam_role.config_27,
  on identity.tf line 6, in resource "aws_iam_role" "config_27":
   6:   assume_role_policy = var.aws_iam_role_config_27_assume_role_policy
`
	o := Options{
		Addresses: map[string]string{"config-27": "aws_iam_role.config_27", "config-2": "aws_nat_gateway.config_2", "sg": "aws_security_group.web"},
		Labels:    map[string]string{"config-27": "Compute\n role", "config-2": "NAT", "sg": "Web"},
	}
	const itsSettings = " and look at what is filled in. If that is right, the fault is in the code that Preflight writes, not in your design."
	for _, tc := range []struct{ fails, output, step, detail, todo string }{
		{"tofu test", policy, "tofu-test", "The code for Compute role did not pass its own tests in OpenTofu.", "Open the settings of Compute role" + itsSettings},
		{"terraform validate", "Error in aws_eip.config_2", "terraform-validate", "Terraform does not accept the code for NAT.", "Open the settings of NAT" + itsSettings},
		{"tflint", "main.tf:3 aws_security_group_rule.web_ingress_0", "tflint", "tflint found a mistake in the code for Web.", "Open the settings of Web" + itsSettings},
		{"terraform fmt", "main.tf", "terraform-fmt", "The files are not laid out the way Terraform writes them.", "The fault is in the code that Preflight writes, not in your design. The details say what has to be repaired."},
		{"tofu init", "Error: Failed to query available provider packages", "tofu-init", "OpenTofu could not download the AWS provider, which the other checks need.", "Make sure that this computer is online, then check again."},
	} {
		run := o
		run.Runner, run.LookPath, run.Apply = &fakeRunner{fail: map[string]string{tc.fails: tc.output}}, found, okApply
		g, err := Start(context.Background(), export(), run)
		if err != nil {
			t.Fatal(err)
		}
		s := step(wait(t, g), tc.step)
		if s.Status != Failed || s.Detail != tc.detail || s.Todo != tc.todo || s.Output != strings.TrimSpace(tc.output) {
			t.Errorf("%s:\n got %+v\nwant %s %s", tc.fails, s, tc.detail, tc.todo)
		}
	}
}

// What was not checked says why, in words, and never shows a tool's text as the reason.
func TestGate_WhatWasNotCheckedSaysWhy(t *testing.T) {
	for _, tc := range []struct{ code, raw, why string }{
		{locallab.CodeFlociUnavailable, "Floci did not start: Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?", "Docker is not running on this computer, and the local AWS runs in it. Start Docker and check again."},
		{locallab.CodeDockerStopped, "Floci did not start: error during connect", "Docker is not running on this computer, and the local AWS runs in it. Start Docker and check again."},
		{locallab.CodeDockerMissing, `Floci did not start: exec: "docker": executable file not found in $PATH`, "Docker is not installed on this computer, and the local AWS runs in it."},
		{locallab.CodeDockerRefused, "Floci did not start: permission denied while trying to connect to the Docker daemon", "Docker is running on this computer, and it refused Preflight. The local AWS runs in Docker."},
		{locallab.CodeImageDownload, "Floci did not start: Get \"https://registry-1.docker.io/v2/\": no such host", "Docker could not download the image of the local AWS. Make sure that this computer is online, then check again."},
		{locallab.CodeFlociUnavailable, "Floci did not start: docker: port is already allocated", "The local AWS did not start or did not answer."},
		{locallab.CodeFlociUnavailable, "Floci did not become healthy within 1m0s", "The local AWS did not start or did not answer."},
		{locallab.CodeDiskFull, "no space left on device", "This computer has no disk space left for a build."},
		{locallab.CodeDockerDiskFull, "no space left on device", "Docker has no disk space left for a build. Remove images and containers you no longer use, or give Docker more space in its settings."},
		{locallab.CodeInputsMissing, "No local value for required input(s): aws_lb_x_subnets", "Preflight has no value to try out for something the design leaves open."},
		{locallab.CodeTofuMissing, "", "OpenTofu is not installed on this computer, and Preflight builds with it."},
		{"something_new", "context canceled", "The build did not get to an end."},
	} {
		apply := func(context.Context, map[string][]byte, Options) (string, string, error) {
			return tc.code, tc.raw, errors.New("boom")
		}
		g, _ := Start(context.Background(), export(), Options{Runner: &fakeRunner{}, LookPath: found, Apply: apply})
		s := step(wait(t, g), "floci-apply")
		if s.Status != NotVerified || s.Detail != tc.why || s.Output != tc.raw {
			t.Errorf("%s: %+v, want %s", tc.code, s, tc.why)
		}
	}
}
