// Package plugincache runs `tofu init` and `terraform init` without fetching the AWS provider (about
// 650 MB unpacked) again for every working folder. It runs in P3, for the local lab and the export check.
//
// The tools have a shared plugin folder (TF_PLUGIN_CACHE_DIR), but trust a package in it only when the
// working folder's lock file already has its checksum. A new folder has no lock file, so they fetch the
// package again to verify it. Init therefore also keeps the lock file of an earlier successful init and
// puts it in first. The tool still checks the package against that checksum. The setting that skips the
// check (TF_PLUGIN_CACHE_MAY_BREAK_DEPENDENCY_LOCK_FILE) is not used.
//
// The cache may only ever cost time. When an init with it fails, the folder is cleaned and a plain init
// runs, once, as if there were no cache. A cache that turned out to be bad is emptied, so that the next
// build fills it again.
//
// A working folder links into the cache for as long as it exists. So the init that fetches packages, which
// can fail or be stopped half way, writes them to a folder of its own. Only whole packages come into the
// cache, and none that is there already is written again.
//
// A lock file is kept per tool, version of the tool, platform and provider constraints. A newer provider
// that the constraints also allow is therefore picked up when one of those changes, or when the folder
// is deleted.
package plugincache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
)

// EnvVar is the one variable this package adds, and only to an init.
const EnvVar = "TF_PLUGIN_CACHE_DIR"

const (
	lockFile = ".terraform.lock.hcl"
	workDir  = ".terraform"
	// maxWait is how long an init waits for another process to finish with the cache before it goes without.
	maxWait = 2 * time.Minute
)

// registryOf is the folder of the cache that each tool fills: they fetch from different registries.
var registryOf = map[string]string{"tofu": "registry.opentofu.org", "terraform": "registry.terraform.io"}

// Runner runs one command with exactly env.
type Runner interface {
	Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error
}

// DefaultDir is the shared plugin folder in the user's cache directory, or "" when there is none.
func DefaultDir() string {
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "preflight", "plugin-cache")
}

// Version is the version that bin reports, or "" when it does not say.
func Version(ctx context.Context, r Runner, dir string, env []string, bin string) string {
	var out bytes.Buffer
	if r.Run(ctx, dir, env, &out, bin, "version", "-json") != nil {
		return ""
	}
	var v struct {
		Version string `json:"terraform_version"` // OpenTofu uses the same name
	}
	_ = json.Unmarshal(out.Bytes(), &v)
	return v.Version
}

// Init runs `bin init args...` in dir. cache is the shared plugin folder ("" for none) and version what
// Version reported; without either it is a plain init. out gets the text of the last attempt only.
// A folder that brings its own lock file keeps it: that file is part of what is being checked.
func Init(ctx context.Context, r Runner, cache, dir string, env []string, out io.Writer, bin, version string, args ...string) error {
	args = append([]string{"init"}, args...)
	env = without(env, EnvVar)
	plain := func() error { return r.Run(ctx, dir, env, out, bin, args...) }

	key, ok := lockKey(dir, bin, version)
	if cache == "" || !ok || exists(filepath.Join(dir, lockFile)) || os.MkdirAll(cache, 0o755) != nil {
		return plain()
	}
	release, ok := hold(ctx, cache)
	if !ok {
		return plain()
	}
	defer release()

	kept := filepath.Join(cache+"-locks", key+".hcl")
	var said bytes.Buffer
	from := func(cache string) error {
		said.Reset()
		return r.Run(ctx, dir, append(env[:len(env):len(env)], EnvVar+"="+cache), &said, bin, args...)
	}
	var err error
	seeded := copyFile(kept, filepath.Join(dir, lockFile)) == nil
	if !seeded {
		if err = fetch(cache, from); err == nil {
			seeded = true
			_ = copyFile(filepath.Join(dir, lockFile), kept)
		}
		_ = os.RemoveAll(filepath.Join(dir, workDir)) // it links to the folder the packages came in
	}
	if seeded {
		err = from(cache)
	}
	if err == nil || ctx.Err() != nil {
		_, _ = out.Write(said.Bytes())
		return err
	}
	if errors.Is(err, exec.ErrNotFound) {
		return err
	}
	_ = os.RemoveAll(filepath.Join(dir, workDir))
	_ = os.Remove(filepath.Join(dir, lockFile))
	if err := plain(); err != nil {
		return err
	}
	if seeded { // it works without the cache, so the cache was the reason
		_ = os.Remove(kept)
		empty(cache, bin)
	}
	return nil
}

// fetch runs an init that fetches its packages into an empty folder, and moves the ones the cache does not have there.
func fetch(cache string, initFrom func(cache string) error) error {
	stale, _ := filepath.Glob(filepath.Join(cache+"-locks", "new-*")) // of a Preflight that was killed: only one fetches at a time
	for _, dir := range stale {
		_ = os.RemoveAll(dir)
	}
	fresh, err := os.MkdirTemp(cache+"-locks", "new-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(fresh) }()
	if err := initFrom(fresh); err != nil {
		return err
	}
	packages, err := filepath.Glob(filepath.Join(fresh, "*", "*", "*", "*", "*")) // registry, owner, name, version, platform
	if err != nil {
		return err
	}
	for _, p := range packages {
		name, err := filepath.Rel(fresh, p)
		if err != nil {
			return err
		}
		to := filepath.Join(cache, name)
		if exists(to) {
			continue
		}
		if err := errors.Join(os.MkdirAll(filepath.Dir(to), 0o755), os.Rename(p, to)); err != nil {
			return err
		}
	}
	return nil
}

// Reinit is a plain init of a folder that was initialised before.
func Reinit(ctx context.Context, r Runner, dir string, env []string, bin string, args ...string) error {
	_ = os.RemoveAll(filepath.Join(dir, workDir))
	return r.Run(ctx, dir, without(env, EnvVar), io.Discard, bin, append([]string{"init"}, args...)...)
}

// Missing reports whether dir was initialised from a cache that has been emptied since.
func Missing(dir string) bool {
	links, _ := filepath.Glob(filepath.Join(dir, workDir, "providers", "*", "*", "*", "*", "*"))
	for _, l := range links {
		if !exists(l) {
			return true
		}
	}
	return false
}

// empty removes what bin put in the cache. It is moved away first, so that nobody meets half of it.
func empty(cache, bin string) {
	host, ok := registryOf[filepath.Base(bin)]
	if !ok {
		return
	}
	bad, err := os.MkdirTemp(cache+"-locks", "bad-*")
	if err != nil {
		return
	}
	_ = os.Rename(filepath.Join(cache, host), filepath.Join(bad, host))
	_ = os.RemoveAll(bad)
}

// lockKey names the lock file for what dir asks for. Two folders with the same key accept the same
// providers; a key that is wrong all the same only costs a plain init.
func lockKey(dir, bin, version string) (string, bool) {
	files, err := filepath.Glob(filepath.Join(dir, "*.tf"))
	if err != nil || len(files) == 0 || version == "" {
		return "", false
	}
	var wants []string
	p := hclparse.NewParser()
	for _, f := range files {
		file, diags := p.ParseHCLFile(f)
		if diags.HasErrors() {
			return "", false
		}
		top, _, _ := file.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "terraform"}}})
		for _, tf := range top.Blocks {
			req, _, _ := tf.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "required_providers"}}})
			for _, b := range req.Blocks {
				attrs, _ := b.Body.JustAttributes()
				for name, a := range attrs {
					wants = append(wants, name+"="+strings.Join(strings.Fields(string(a.Expr.Range().SliceBytes(file.Bytes))), " "))
				}
			}
		}
	}
	sort.Strings(wants)
	sum := sha256.Sum256([]byte(strings.Join(append([]string{filepath.Base(bin), version, runtime.GOOS, runtime.GOARCH}, wants...), "\n")))
	return hex.EncodeToString(sum[:12]), true
}

var (
	holdMu  sync.Mutex
	holders = map[string]chan struct{}{}
)

// hold makes this the only init that uses the cache, in this process and, where the system can, between
// processes. It gives up when ctx ends or after maxWait.
func hold(ctx context.Context, cache string) (release func(), ok bool) {
	locks := cache + "-locks"
	if os.MkdirAll(locks, 0o755) != nil {
		return nil, false
	}
	holdMu.Lock()
	turn := holders[cache]
	if turn == nil {
		turn = make(chan struct{}, 1)
		holders[cache] = turn
	}
	holdMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, maxWait)
	defer cancel()
	select {
	case turn <- struct{}{}:
	case <-ctx.Done():
		return nil, false
	}
	f, err := os.OpenFile(filepath.Join(locks, "in-use"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		<-turn
		return nil, false
	}
	for !tryLock(f) {
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			_ = f.Close()
			<-turn
			return nil, false
		}
	}
	return func() { _ = f.Close(); <-turn }, true // closing the file gives the lock back
}

// copyFile writes a copy of from at to, by rename: there is never half a file at to.
func copyFile(from, to string) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(to), ".new-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(data)
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), to)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func without(env []string, name string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, name+"=") {
			out = append(out, kv)
		}
	}
	return out
}
