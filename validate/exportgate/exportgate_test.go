package exportgate

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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
	fr := &fakeRunner{}
	g, _ := Start(context.Background(), export(), Options{Runner: fr, LookPath: found, Apply: okApply, PluginCache: "/cache"})
	wait(t, g)
	for _, c := range fr.calls {
		for _, bad := range []string{"AKIAREAL", "supersecret", "AWS_PROFILE", "AWS_ACCESS_KEY_ID"} {
			if strings.Contains(c, bad) {
				t.Errorf("a credential variable reached a tool: %q in %s", bad, c)
			}
		}
		if !strings.Contains(c, "TF_PLUGIN_CACHE_DIR=/cache") {
			t.Errorf("the shared plugin cache was not used: %s", c)
		}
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
	if s.Status != Failed || !strings.Contains(s.Detail, "undeclared resource") || strings.Contains(s.Detail, "hunter2hunter2") {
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
	if r.Passed || step(r, "tofu-test").Status != Failed || !strings.Contains(step(r, "tofu-test").Detail, "multi_az") {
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

func TestStart_RefusesFileNamesThatEscapeTheWorkingDirectory(t *testing.T) {
	for _, name := range []string{"../evil.tf", "/etc/x.tf", "a/../../b.tf", `a\b.tf`, "", "./x.tf", "a//b.tf"} {
		if _, err := Start(context.Background(), map[string][]byte{name: []byte("x")}, Options{Runner: &fakeRunner{}, LookPath: found, Apply: okApply}); err == nil {
			t.Errorf("%q was accepted", name)
		}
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
