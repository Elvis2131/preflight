package appbuild

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"preflight/core"
)

type call struct {
	name string
	args []string
	env  []string
	dir  string
}

// fakeRunner records every command; fn decides what it prints and whether it fails.
type fakeRunner struct {
	mu    sync.Mutex
	calls []call
	fn    func(c call, out io.Writer) error
}

func (f *fakeRunner) Run(_ context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	c := call{name: name, args: append([]string(nil), args...), env: append([]string(nil), env...), dir: dir}
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
	if f.fn != nil {
		return f.fn(c, out)
	}
	return nil
}

func (f *fakeRunner) named(n string) []call {
	var out []call
	for _, c := range f.calls {
		if c.name == n {
			out = append(out, c)
		}
	}
	return out
}

// appDir makes a source folder with a Dockerfile at services/api/Dockerfile and a context.
func appDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if err := os.MkdirAll(filepath.Join(d, "services", "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "services", "api", "Dockerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(d)
	return real
}

func localSpec(root string) Spec {
	return Spec{NodeID: "compute-1", Label: "Payments API", Link: core.CanvasAppLink{
		Source: core.CanvasAppSource{Kind: "local", Path: root}, Dockerfile: "services/api/Dockerfile", Context: "."}}
}

type collector struct {
	mu     sync.Mutex
	events []Event
}

func (c *collector) emit(e Event) { c.mu.Lock(); c.events = append(c.events, e); c.mu.Unlock() }
func (c *collector) phases() []Phase {
	var out []Phase
	for _, e := range c.events {
		out = append(out, e.Phase)
	}
	return out
}

func newBuilder(r Runner, c *collector) *Builder {
	b := &Builder{Runner: r, Emit: c.emit}
	return b
}

func TestBuild_LocalFolder_BuildsWithResolvedPathsAndStreamsLogs(t *testing.T) {
	root := appDir(t)
	r := &fakeRunner{fn: func(c call, out io.Writer) error {
		io.WriteString(out, "#1 [internal] load build definition\n#2 DONE 0.1s\npartial line without newline")
		return nil
	}}
	var col collector
	img, err := newBuilder(r, &col).Build(context.Background(), localSpec(root))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.HasPrefix(img, "preflight-app-compute-1:") {
		t.Errorf("image tag = %q", img)
	}
	docker := r.named("docker")
	if len(docker) != 1 || docker[0].args[0] != "build" {
		t.Fatalf("docker calls = %v", docker)
	}
	a := strings.Join(docker[0].args, " ")
	for _, want := range []string{"--tag " + img, "--file " + filepath.Join(root, "services", "api", "Dockerfile"), "--progress=plain", "preflight.node=compute-1"} {
		if !strings.Contains(a, want) {
			t.Errorf("docker build args %q lack %q", a, want)
		}
	}
	if docker[0].args[len(docker[0].args)-1] != root {
		t.Errorf("build context = %q, want the resolved root %q", docker[0].args[len(docker[0].args)-1], root)
	}
	var logs []string
	for _, e := range col.events {
		if e.Phase == PhaseLog {
			logs = append(logs, e.Message)
		}
	}
	if len(logs) != 3 || logs[2] != "partial line without newline" {
		t.Errorf("log lines = %q; want every line streamed, including the last unterminated one", logs)
	}
	last := col.events[len(col.events)-1]
	if last.Phase != PhaseBuilt || last.Image != img || last.NodeID != "compute-1" {
		t.Errorf("last event = %+v", last)
	}
	for i, e := range col.events {
		if e.Seq != i+1 {
			t.Fatalf("event %d has seq %d", i, e.Seq)
		}
	}
}

// A failed build is reported on the box that owns it, with the log, and never stops the others.
func TestBuild_FailureIsPinnedToTheBoxWithItsLog_AndOthersStillBuild(t *testing.T) {
	good, bad := appDir(t), appDir(t)
	r := &fakeRunner{fn: func(c call, out io.Writer) error {
		if strings.Contains(strings.Join(c.args, " "), bad) {
			io.WriteString(out, "#5 ERROR: failed to compute cache key: \"/missing\": not found\n")
			return errors.New("exit status 1")
		}
		return nil
	}}
	var col collector
	specs := []Spec{
		{NodeID: "b-worker", Label: "Worker", Link: localSpec(bad).Link},
		{NodeID: "a-api", Label: "API", Link: localSpec(good).Link},
	}
	res := newBuilder(r, &col).BuildAll(context.Background(), specs)
	if len(res) != 2 || res[0].NodeID != "a-api" || res[0].Err != nil || res[1].NodeID != "b-worker" || res[1].Err == nil {
		t.Fatalf("results = %+v; want a-api built first, then b-worker failed", res)
	}
	var failed Event
	for _, e := range col.events {
		if e.Phase == PhaseFailed {
			failed = e
		}
	}
	if failed.NodeID != "b-worker" || failed.Error == nil || failed.Error.Code != CodeBuildFailed {
		t.Fatalf("failed event = %+v", failed)
	}
	if len(failed.LogTail) == 0 || !strings.Contains(strings.Join(failed.LogTail, "\n"), "failed to compute cache key") {
		t.Errorf("the failed event does not carry the build log: %v", failed.LogTail)
	}
	var be *BuildError
	if !errors.As(res[1].Err, &be) || be.NodeID != "b-worker" {
		t.Errorf("error = %v, want a BuildError for b-worker", res[1].Err)
	}
}

func TestBuild_RefusesAPathThatLeavesTheRoot_IncludingThroughASymlink(t *testing.T) {
	root := appDir(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "Dockerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "Dockerfile"), filepath.Join(root, "evil.Dockerfile")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "linkdir")); err != nil {
		t.Fatal(err)
	}
	for name, mod := range map[string]func(*Spec){
		"symlinked dockerfile": func(s *Spec) { s.Link.Dockerfile = "evil.Dockerfile" },
		"symlinked directory":  func(s *Spec) { s.Link.Dockerfile = "linkdir/Dockerfile" },
		"symlinked context":    func(s *Spec) { s.Link.Context = "linkdir" },
	} {
		spec := localSpec(root)
		mod(&spec)
		r := &fakeRunner{}
		var col collector
		_, err := newBuilder(r, &col).Build(context.Background(), spec)
		var be *BuildError
		if !errors.As(err, &be) || be.Code != CodePathEscape {
			t.Errorf("%s: err = %v, want path_escape", name, err)
		}
		if len(r.named("docker")) != 0 {
			t.Errorf("%s: docker ran on a path outside the root", name)
		}
	}
}

func TestBuild_ReportsWhatIsMissingInPlainCodes(t *testing.T) {
	root := appDir(t)
	cases := map[string]struct {
		mod  func(*Spec)
		code string
	}{
		"no such folder":     {func(s *Spec) { s.Link.Source.Path = filepath.Join(root, "nope") }, CodeSourceMissing},
		"folder is a file":   {func(s *Spec) { s.Link.Source.Path = filepath.Join(root, "services", "api", "Dockerfile") }, CodeSourceMissing},
		"no such dockerfile": {func(s *Spec) { s.Link.Dockerfile = "services/web/Dockerfile" }, CodeDockerfileMissing},
		"context not a dir":  {func(s *Spec) { s.Link.Context = "services/api/Dockerfile" }, CodeDockerfileMissing},
		"invalid link":       {func(s *Spec) { s.Link.Dockerfile = "../../etc/passwd" }, CodeInvalidLink},
		"credential in link": {func(s *Spec) {
			s.Link.Source = core.CanvasAppSource{Kind: "github", Repo: "https://u:ghp_abcdefghijklmnop1234@github.com/a/b"}
		}, CodeInvalidLink},
	}
	for name, c := range cases {
		spec := localSpec(root)
		c.mod(&spec)
		r := &fakeRunner{}
		_, err := newBuilder(r, &collector{}).Build(context.Background(), spec)
		var be *BuildError
		if !errors.As(err, &be) || be.Code != c.code {
			t.Errorf("%s: err = %v, want %s", name, err, c.code)
		}
		if len(r.calls) != 0 {
			t.Errorf("%s: a command ran although the link could not be used", name)
		}
	}
}

func TestBuild_DockerNotRunningIsItsOwnCode(t *testing.T) {
	for said, want := range map[string]string{
		"ERROR: Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?":                       CodeDockerUnavailable,
		"ERROR: failed to connect to the docker API at unix:///x/docker.sock; check if the path is correct and if the daemon is running": CodeDockerUnavailable,
		"#7 ERROR: process \"/bin/sh -c pip install\" did not complete successfully: exit code: 1":                                       CodeBuildFailed,
	} {
		r := &fakeRunner{fn: func(c call, out io.Writer) error {
			io.WriteString(out, said+"\n")
			return errors.New("exit status 1")
		}}
		_, err := newBuilder(r, &collector{}).Build(context.Background(), localSpec(appDir(t)))
		var be *BuildError
		if !errors.As(err, &be) || be.Code != want {
			t.Errorf("%q: err = %v, want %s", said, err, want)
		}
	}
}

func githubSpec(tokenEnv string) Spec {
	return Spec{NodeID: "svc", Label: "Svc", Link: core.CanvasAppLink{
		Source: core.CanvasAppSource{Kind: "github", Repo: "acme/payments", Ref: "main", TokenEnv: tokenEnv}, Dockerfile: "Dockerfile"}}
}

// A fake "clone" that creates the repo layout, so the build can proceed.
func cloneInto(c call) error {
	repo := c.args[len(c.args)-1]
	if err := os.MkdirAll(repo, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(repo, "Dockerfile"), []byte("FROM scratch\n"), 0o644)
}

func TestBuild_GitHubPublic_ClonesShallowWithNoCredentialsAndNoPrompt(t *testing.T) {
	r := &fakeRunner{fn: func(c call, out io.Writer) error {
		if c.name == "git" {
			return cloneInto(c)
		}
		return nil
	}}
	b := newBuilder(r, &collector{})
	b.MkdirTemp = func(_, _ string) (string, error) { return t.TempDir(), nil }
	if _, err := b.Build(context.Background(), githubSpec("")); err != nil {
		t.Fatalf("Build: %v", err)
	}
	git := r.named("git")
	if len(git) != 1 {
		t.Fatalf("git calls = %d", len(git))
	}
	a := strings.Join(git[0].args, " ")
	for _, want := range []string{"clone --depth 1", "--branch main", "-- https://github.com/acme/payments.git"} {
		if !strings.Contains(a, want) {
			t.Errorf("git args %q lack %q", a, want)
		}
	}
	env := strings.Join(git[0].env, "\n")
	if !strings.Contains(env, "GIT_TERMINAL_PROMPT=0") || !strings.Contains(env, "GIT_CONFIG_NOSYSTEM=1") || strings.Contains(env, "extraheader") {
		t.Errorf("public clone env = %q; want no prompt, no system config and no auth header", env)
	}
}

// The private-repo token: read from the environment by name, passed to git only through the
// environment, absent from every argument, and absent from every event, error and log line even
// when git echoes it back.
func TestBuild_GitHubPrivate_TokenOnlyInGitsEnvironment_NeverInArgsEventsOrErrors(t *testing.T) {
	const token = "ghp_PLANTEDprivateRepoToken0123456789"
	r := &fakeRunner{fn: func(c call, out io.Writer) error {
		if c.name == "git" {
			// git failing and echoing everything it was given
			io.WriteString(out, "fatal: could not read from remote; header was "+strings.Join(c.env, " ")+" token "+token+"\n")
			return errors.New("exit status 128")
		}
		return nil
	}}
	var col collector
	b := newBuilder(r, &col)
	b.Getenv = func(name string) string {
		if name == "MY_GH_TOKEN" {
			return token
		}
		return ""
	}
	b.MkdirTemp = func(_, _ string) (string, error) { return t.TempDir(), nil }
	_, err := b.Build(context.Background(), githubSpec("MY_GH_TOKEN"))
	var be *BuildError
	if !errors.As(err, &be) || be.Code != CodeCloneFailed {
		t.Fatalf("err = %v, want clone_failed", err)
	}
	git := r.named("git")[0]
	if strings.Contains(strings.Join(git.args, " "), token) {
		t.Error("the token is in git's arguments, where a process listing would show it")
	}
	if !strings.Contains(strings.Join(git.env, "\n"), "GIT_CONFIG_KEY_0=http.https://github.com/.extraheader") {
		t.Error("the token was not passed to git through its environment")
	}
	b64 := "eC1hY2Nlc3MtdG9rZW46" // base64 of "x-access-token:" prefix, to catch the encoded form too
	var all strings.Builder
	all.WriteString(err.Error())
	for _, e := range col.events {
		all.WriteString(e.Message + e.Image)
		if e.Error != nil {
			all.WriteString(e.Error.Detail)
		}
		all.WriteString(strings.Join(e.LogTail, "\n"))
	}
	if strings.Contains(all.String(), token) || strings.Contains(all.String(), b64) {
		t.Errorf("the token (or its encoded form) leaked into events or errors:\n%s", all.String())
	}
	if !strings.Contains(all.String(), "[redacted]") {
		t.Error("the echoed token was not redacted in the log")
	}
}

func TestBuild_GitHubPrivate_MissingTokenVariableIsExplicit_AndNothingRuns(t *testing.T) {
	r := &fakeRunner{}
	b := newBuilder(r, &collector{})
	b.Getenv = func(string) string { return "" }
	_, err := b.Build(context.Background(), githubSpec("NOT_SET_TOKEN"))
	var be *BuildError
	if !errors.As(err, &be) || be.Code != CodeTokenMissing || !strings.Contains(be.Detail, "NOT_SET_TOKEN") {
		t.Errorf("err = %v, want token_missing naming the variable", err)
	}
	if len(r.calls) != 0 {
		t.Error("git ran although the token variable is not set")
	}
}

func TestBuild_PublicCloneFailureSuggestsTheTokenVariable(t *testing.T) {
	r := &fakeRunner{fn: func(c call, out io.Writer) error {
		if c.name == "git" {
			io.WriteString(out, "fatal: repository not found\n")
			return errors.New("exit status 128")
		}
		return nil
	}}
	b := newBuilder(r, &collector{})
	b.MkdirTemp = func(_, _ string) (string, error) { return t.TempDir(), nil }
	_, err := b.Build(context.Background(), githubSpec(""))
	var be *BuildError
	if !errors.As(err, &be) || be.Code != CodeClone(be) || !strings.Contains(be.Detail, "token_env") {
		t.Errorf("err = %v; a failed public clone should point at token_env", err)
	}
}

// CodeClone is a helper so the assertion above reads as intent.
func CodeClone(be *BuildError) string { return CodeCloneFailed }

func TestImageTag_IsDeterministicAndChangesWithTheLink(t *testing.T) {
	a := localSpec("/x")
	t1, t2 := ImageTag("Compute 1!", a.Link), ImageTag("Compute 1!", a.Link)
	if t1 != t2 || !strings.HasPrefix(t1, "preflight-app-compute-1:") {
		t.Errorf("tag = %q / %q", t1, t2)
	}
	b := localSpec("/y")
	if ImageTag("Compute 1!", b.Link) == t1 {
		t.Error("two different links share an image tag")
	}
	if tag := ImageTag("!!!", a.Link); !strings.HasPrefix(tag, "preflight-app-app:") {
		t.Errorf("tag for an unusable id = %q", tag)
	}
}

func TestBuildEnv_DropsCredentialLookingVariables(t *testing.T) {
	t.Setenv("MY_SERVICE_TOKEN", "secret-a")
	t.Setenv("AWS_ACCESS_KEY_ID", "secret-b")
	t.Setenv("DB_PASSWORD", "secret-c")
	t.Setenv("PREFLIGHT_HARMLESS", "keep")
	env := strings.Join(buildEnv(), "\n")
	for _, bad := range []string{"secret-a", "secret-b", "secret-c"} {
		if strings.Contains(env, bad) {
			t.Errorf("docker's environment carries %q", bad)
		}
	}
	if !strings.Contains(env, "PREFLIGHT_HARMLESS=keep") || !strings.Contains(env, "PATH=") {
		t.Error("docker lost its ordinary environment")
	}
}

// Live: a real docker build, a real failing build, and a real clone attempt. Opt-in like the
// other live tests (needs Docker, and network for the clone).
func TestBuild_Live(t *testing.T) {
	if os.Getenv("PREFLIGHT_LOCALLAB_LIVE") == "" {
		t.Skip("PREFLIGHT_LOCALLAB_LIVE not set")
	}
	for _, bin := range []string{"docker", "git"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not on PATH")
		}
	}
	good := t.TempDir()
	os.WriteFile(filepath.Join(good, "hello"), []byte("hi"), 0o644)
	os.WriteFile(filepath.Join(good, "Dockerfile"), []byte("FROM scratch\nCOPY hello /hello\n"), 0o644)
	bad := t.TempDir()
	os.WriteFile(filepath.Join(bad, "Dockerfile"), []byte("FROM scratch\nCOPY missing-file /x\n"), 0o644)

	var col collector
	b := newBuilder(ExecRunner{}, &col)
	ctx := context.Background()
	img, err := b.Build(ctx, Spec{NodeID: "live-good", Link: core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "local", Path: good}, Dockerfile: "Dockerfile"}})
	if err != nil {
		t.Fatalf("a valid Dockerfile did not build: %v", err)
	}
	t.Cleanup(func() { exec.Command("docker", "rmi", "-f", img).Run() })
	if out, _ := exec.Command("docker", "image", "inspect", "--format", "{{index .Config.Labels \"preflight.node\"}}", img).Output(); strings.TrimSpace(string(out)) != "live-good" {
		t.Errorf("image %s lacks the preflight.node label: %q", img, out)
	}

	col = collector{}
	_, err = b.Build(ctx, Spec{NodeID: "live-bad", Label: "Bad box", Link: core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "local", Path: bad}, Dockerfile: "Dockerfile"}})
	var be *BuildError
	if !errors.As(err, &be) || be.Code != CodeBuildFailed {
		t.Fatalf("a broken Dockerfile: err = %v, want build_failed", err)
	}
	var failed Event
	for _, e := range col.events {
		if e.Phase == PhaseFailed {
			failed = e
		}
	}
	if failed.NodeID != "live-bad" || !strings.Contains(strings.Join(failed.LogTail, "\n"), "missing-file") {
		t.Errorf("the failed event lacks the real build log: %+v", failed)
	}

	// A repository that does not exist, or is private, with no token: fails fast, no prompt.
	_, err = b.Build(ctx, githubSpec(""))
	if !errors.As(err, &be) || be.Code != CodeCloneFailed {
		t.Errorf("clone of an unreachable repo: err = %v, want clone_failed (and no hang on a credential prompt)", err)
	}
}
