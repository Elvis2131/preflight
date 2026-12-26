package plugincache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func folder(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	src := fmt.Sprintf("terraform {\n  required_providers {\n    aws = {\n      source  = \"hashicorp/aws\"\n      version = %q\n    }\n  }\n}\n", version)
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// tool stands in for OpenTofu. do decides about each init: whether it had the cache and a lock file.
type tool struct {
	mu      sync.Mutex
	runs    []string
	do      func(cached, locked bool) error
	fetches string // the version of the provider it puts in its cache folder when there is no lock file
}

func (f *tool) Run(_ context.Context, dir string, env []string, out io.Writer, _ string, args ...string) error {
	_, err := os.Stat(filepath.Join(dir, lockFile))
	locked, cached := err == nil, strings.Contains(strings.Join(env, "\n"), EnvVar+"=")
	f.mu.Lock()
	f.runs = append(f.runs, fmt.Sprintf("%s cached=%t locked=%t", args[0], cached, locked))
	f.mu.Unlock()
	fmt.Fprintf(out, "attempt cached=%t", cached)
	if cache := cacheOf(env); f.fetches != "" && cache != "" && !locked {
		p := filepath.Join(cache, "registry.opentofu.org", "hashicorp", "aws", f.fetches, "darwin_arm64")
		_ = os.MkdirAll(p, 0o755)
		_ = os.WriteFile(filepath.Join(p, "provider"), []byte("fetched"), 0o600)
	}
	if f.do != nil {
		if err := f.do(cached, locked); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, lockFile), []byte("checksums"), 0o600)
}

func cacheOf(env []string) string {
	for _, kv := range env {
		if dir, ok := strings.CutPrefix(kv, EnvVar+"="); ok {
			return dir
		}
	}
	return ""
}

func (f *tool) said() string { return strings.Join(f.runs, "; ") }

func newCache(t *testing.T) string { return filepath.Join(t.TempDir(), "plugin-cache") }

func fill(t *testing.T, cache string) string {
	t.Helper()
	p := filepath.Join(cache, "registry.opentofu.org", "hashicorp", "aws")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestInit_KeepsTheLockFileOfASuccess_AndPutsItInFirstTheNextTime(t *testing.T) {
	cache, f := newCache(t), &tool{}
	for range 2 {
		var out bytes.Buffer
		if err := Init(context.Background(), f, cache, folder(t, "~> 5.0"), []string{"PATH=x"}, &out, "tofu", "1.13.1", "-input=false"); err != nil || out.String() != "attempt cached=true" {
			t.Fatalf("err=%v out=%q", err, out.String())
		}
	}
	const first, later = "init cached=true locked=false; init cached=true locked=true", "init cached=true locked=true"
	if got := f.said(); got != first+"; "+later {
		t.Errorf("runs = %s", got)
	}
	// Another version of the tool, another tool or another constraint has a lock file of its own.
	for _, c := range [][3]string{{"tofu", "1.14.0", "~> 5.0"}, {"terraform", "1.13.1", "~> 5.0"}, {"tofu", "1.13.1", "~> 6.0"}} {
		f.runs = nil
		if err := Init(context.Background(), f, cache, folder(t, c[2]), nil, io.Discard, c[0], c[1]); err != nil || f.said() != first {
			t.Errorf("%v: err=%v runs = %s", c, err, f.said())
		}
	}
}

func TestInit_NothingOfAFailedInitIsKept(t *testing.T) {
	cache, f := newCache(t), &tool{do: func(bool, bool) error { return errors.New("exit status 1") }}
	if err := Init(context.Background(), f, cache, folder(t, "~> 5.0"), nil, io.Discard, "tofu", "1.13.1"); err == nil {
		t.Fatal("want the error of the plain init")
	}
	if got := f.said(); got != "init cached=true locked=false; init cached=false locked=false" {
		t.Errorf("runs = %s; want one plain init after the failure and no more", got)
	}
	if kept, _ := filepath.Glob(cache + "-locks/*.hcl"); len(kept) != 0 {
		t.Errorf("a lock file was kept after a failure: %v", kept)
	}
}

func TestInit_ABadCacheFallsBackToAPlainInit_AndIsEmptied(t *testing.T) {
	cache, f := newCache(t), &tool{}
	if err := Init(context.Background(), f, cache, folder(t, "~> 5.0"), nil, io.Discard, "tofu", "1.13.1"); err != nil {
		t.Fatal(err)
	}
	bad := fill(t, cache)
	other := filepath.Join(cache, "registry.terraform.io")
	_ = os.MkdirAll(other, 0o755)
	f.runs, f.do = nil, func(cached, _ bool) error {
		if cached {
			return errors.New("does not match the content of the downloaded package")
		}
		return nil
	}
	var out bytes.Buffer
	if err := Init(context.Background(), f, cache, folder(t, "~> 5.0"), nil, &out, "tofu", "1.13.1"); err != nil {
		t.Fatalf("a bad cache broke the build: %v", err)
	}
	if got := f.said(); got != "init cached=true locked=true; init cached=false locked=false" || out.String() != "attempt cached=false" {
		t.Errorf("runs = %s, out = %q", got, out.String())
	}
	if exists(bad) || !exists(other) {
		t.Error("want the bad packages gone, and those of the other tool left alone")
	}
	f.runs, f.do = nil, nil
	if err := Init(context.Background(), f, cache, folder(t, "~> 5.0"), nil, io.Discard, "tofu", "1.13.1"); err != nil || f.said() != "init cached=true locked=false; init cached=true locked=true" {
		t.Errorf("the next build must fill the cache again: err=%v runs = %s", err, f.said())
	}
}

func TestInit_ADamagedLockFileOnlyCostsAPlainInit(t *testing.T) {
	cache, f := newCache(t), &tool{}
	dir := folder(t, "~> 5.0")
	key, _ := lockKey(dir, "tofu", "1.13.1")
	_ = os.MkdirAll(cache+"-locks", 0o755)
	_ = os.WriteFile(filepath.Join(cache+"-locks", key+".hcl"), []byte("{{{"), 0o600)
	f.do = func(_, locked bool) error {
		if locked {
			return errors.New("unreadable lock file")
		}
		return nil
	}
	if err := Init(context.Background(), f, cache, dir, nil, io.Discard, "tofu", "1.13.1"); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(cache+"-locks", key+".hcl")) {
		t.Error("the damaged lock file is still there")
	}
}

// Other working folders link to the packages in the cache for as long as they exist, so an init that is stopped or fails takes
// none away and writes over none. What it fetched itself may be half a package, and never gets into the cache.
func TestInit_AStoppedBuildDoesNotTryAgain_AndLeavesTheCacheAsItWas(t *testing.T) {
	for name, stopped := range map[string]bool{"stopped": true, "failed": false} {
		cache := newCache(t)
		inUse := filepath.Join(fill(t, cache), "5.1.0", "darwin_arm64")
		_ = os.MkdirAll(inUse, 0o755)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		f := &tool{do: func(cached, _ bool) error {
			if stopped {
				cancel()
			}
			return errors.New("signal: killed")
		}, fetches: "5.2.0"}
		if err := Init(ctx, f, cache, folder(t, "~> 5.0"), nil, io.Discard, "tofu", "1.13.1"); err == nil || stopped && len(f.runs) != 1 {
			t.Errorf("%s: err=%v runs = %s", name, err, f.said())
		}
		if !exists(inUse) {
			t.Errorf("%s: a package that another folder uses is gone", name)
		}
		if exists(filepath.Join(cache, "registry.opentofu.org", "hashicorp", "aws", "5.2.0")) {
			t.Errorf("%s: a package that may be half written is in the cache", name)
		}
		if left, _ := filepath.Glob(cache + "-locks/new-*"); len(left) != 0 {
			t.Errorf("%s: left behind: %v", name, left)
		}
	}
}

func TestInit_AFetchedPackageGetsIntoTheCacheOnce(t *testing.T) {
	cache := newCache(t)
	there := filepath.Join(fill(t, cache), "5.1.0", "darwin_arm64")
	_ = os.MkdirAll(there, 0o755)
	_ = os.WriteFile(filepath.Join(there, "provider"), []byte("in use"), 0o600)
	for _, version := range []string{"5.1.0", "5.2.0"} {
		f := &tool{fetches: version}
		if err := Init(context.Background(), f, cache, folder(t, "~> "+version), nil, io.Discard, "tofu", "1.13.1"); err != nil {
			t.Fatal(err)
		}
	}
	for version, want := range map[string]string{"5.1.0": "in use", "5.2.0": "fetched"} {
		got, _ := os.ReadFile(filepath.Join(cache, "registry.opentofu.org", "hashicorp", "aws", version, "darwin_arm64", "provider"))
		if string(got) != want {
			t.Errorf("%s in the cache is %q, want %q", version, got, want)
		}
	}
}

func TestInit_WithoutAUsableCacheItIsAPlainInit(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "file")
	_ = os.WriteFile(blocked, nil, 0o600)
	own := folder(t, "~> 5.0")
	_ = os.WriteFile(filepath.Join(own, lockFile), []byte("of the export"), 0o600)
	for name, c := range map[string]struct{ cache, dir, version string }{
		"no cache folder":         {"", folder(t, "~> 5.0"), "1.13.1"},
		"cannot be made":          {filepath.Join(blocked, "plugin-cache"), folder(t, "~> 5.0"), "1.13.1"},
		"unknown version":         {newCache(t), folder(t, "~> 5.0"), ""},
		"a lock file of its own":  {newCache(t), own, "1.13.1"},
		"nothing to say what for": {newCache(t), t.TempDir(), "1.13.1"},
	} {
		f := &tool{}
		// The parent's own setting never gets through, whichever way it goes.
		if err := Init(context.Background(), f, c.cache, c.dir, []string{EnvVar + "=/somebody/elses"}, io.Discard, "tofu", c.version); err != nil || len(f.runs) != 1 || !strings.Contains(f.runs[0], "cached=false") {
			t.Errorf("%s: err=%v runs = %s", name, err, f.said())
		}
	}
}

func TestInit_NeverTwoAtTheSameTimeWithOneCache(t *testing.T) {
	cache := newCache(t)
	var now, most atomic.Int32
	f := &tool{do: func(bool, bool) error {
		most.Store(max(most.Load(), now.Add(1)))
		time.Sleep(5 * time.Millisecond)
		now.Add(-1)
		return nil
	}}
	var wg sync.WaitGroup
	for range 6 {
		dir := folder(t, "~> 5.0")
		wg.Go(func() { _ = Init(context.Background(), f, cache, dir, nil, io.Discard, "tofu", "1.13.1") })
	}
	wg.Wait()
	if most.Load() != 1 {
		t.Errorf("%d inits used the cache at the same time", most.Load())
	}
	// Another process holds it: a second handle on the lock file is refused.
	release, ok := hold(context.Background(), cache)
	if !ok {
		t.Fatal("no hold")
	}
	defer release()
	if other, err := os.OpenFile(filepath.Join(cache+"-locks", "in-use"), os.O_RDWR, 0); err != nil || tryLock(other) {
		t.Errorf("err=%v; want the lock refused to another process", err)
	}
}

type realTool struct{}

func (realTool) Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, out, out
	return cmd.Run()
}

// Real OpenTofu, twice in fresh folders: the second init has the checksum and the package, and links it.
// Then the package is damaged, and the build still works. The provider is a small one;
// PREFLIGHT_PLUGINCACHE_AWS=1 takes the AWS provider (650 MB) and shows what a build saves.
func TestInit_RealOpenTofu_SecondInitUsesTheVerifiedPackage(t *testing.T) {
	if _, err := exec.LookPath("tofu"); err != nil {
		t.Skip("tofu is not installed")
	}
	src := "terraform {\n  required_providers {\n    random = {\n      source  = \"hashicorp/random\"\n      version = \"3.6.3\"\n    }\n  }\n}\n"
	if os.Getenv("PREFLIGHT_PLUGINCACHE_AWS") == "1" {
		src = "terraform {\n  required_providers {\n    aws = {\n      source  = \"hashicorp/aws\"\n      version = \"~> 5.0\"\n    }\n  }\n}\n"
	}
	fresh := func() string {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "TF_IN_AUTOMATION=1"}
	ctx, r := context.Background(), realTool{}
	version := Version(ctx, r, t.TempDir(), env, "tofu")
	if version == "" {
		t.Fatal("tofu does not say its version")
	}
	timed := func(what, cache, dir string) {
		t.Helper()
		var out bytes.Buffer
		began := time.Now()
		if err := Init(ctx, r, cache, dir, env, &out, "tofu", version, "-input=false", "-no-color"); err != nil {
			if cache == "" {
				t.Skipf("a plain init does not work here, so there is nothing to compare: %v\n%s", err, out.String())
			}
			t.Fatalf("%s: %v\n%s", what, err, out.String())
		}
		t.Logf("%-22s %s", what, time.Since(began).Round(10*time.Millisecond))
	}
	providers := func(dir string) string {
		t.Helper()
		p, _ := filepath.Glob(filepath.Join(dir, workDir, "providers", "*", "*", "*", "*", "*"))
		p = slices.DeleteFunc(p, func(s string) bool { return strings.HasSuffix(s, ".lock") })
		if len(p) != 1 {
			t.Fatalf("providers = %v; want one", p)
		}
		return p[0]
	}
	cache := newCache(t)
	timed("plain (as before)", "", fresh())
	timed("first with the cache", cache, fresh())
	dir := fresh()
	timed("second with the cache", cache, dir)
	link := providers(dir)
	target, err := os.Readlink(link)
	if err != nil || !strings.HasPrefix(target, cache) {
		t.Fatalf("the provider is %s (%v); want a link into the cache", target, err)
	}
	if Missing(dir) {
		t.Error("Missing says that the provider is gone")
	}

	bins, _ := filepath.Glob(filepath.Join(target, "terraform-provider-*"))
	if len(bins) != 1 {
		t.Fatalf("binaries = %v", bins)
	}
	b, err := os.OpenFile(bins[0], os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = b.WriteAt([]byte("damage"), 1000)
	_ = b.Close()
	damaged := fresh()
	timed("with a damaged package", cache, damaged)
	if fi, err := os.Lstat(providers(damaged)); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		t.Errorf("the provider still comes from the damaged cache (%v)", err)
	}
	if !Missing(dir) {
		t.Error("the damaged package is still in the cache")
	}
	if err := Reinit(ctx, r, dir, env, "tofu", "-input=false", "-no-color"); err != nil || Missing(dir) {
		t.Errorf("a folder whose package was removed cannot be repaired: %v", err)
	}
	timed("filled again", cache, fresh())
}
