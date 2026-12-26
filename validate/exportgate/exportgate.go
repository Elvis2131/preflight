// Package exportgate checks an exported repository before it is handed over (PC-177). It runs in
// P3. The export is the bundle that ran on the local lab; the gate proves that what is about to be
// given away still passes its own steps:
//
//  1. under OpenTofu and under Terraform (when installed): fmt -check, init, validate, test;
//  2. tflint (when installed);
//  3. applied to a fresh Floci, the local AWS, through the same lab the design was built with.
//
// A failed step blocks the export. A step that could not run at all (a tool is not installed, the
// design cannot be applied locally) is reported as such, "not verified", and is never counted as a
// pass; the person decides whether to export knowing that. No cloud credentials are used or needed:
// the offline steps run with a minimal environment and a mocked provider, and the apply step talks
// only to the local AWS, guarded as the lab always is.
package exportgate

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"preflight/applyerr"
	"preflight/generate"
	"preflight/validate/locallab"
	"preflight/validate/plugincache"
)

// Status of one step.
type Status string

const (
	Running     Status = "running"
	Passed      Status = "passed"
	Failed      Status = "failed"
	NotVerified Status = "not_verified" // the step could not run; nothing is claimed
)

// Step is one check and what happened.
type Step struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Tool   string `json:"tool,omitempty"`
	Status Status `json:"status"`
	// Detail is why a step failed or was not verified, in one sentence, and Todo what to do about a failure.
	Detail string `json:"detail,omitempty"`
	Todo   string `json:"todo,omitempty"`
	// Output is what the tool itself wrote, trimmed and scrubbed.
	Output     string `json:"output,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
}

// Result is the gate so far.
type Result struct {
	Done  bool   `json:"done"`
	Steps []Step `json:"steps"`
	// Passed: every step that ran passed and none failed. Unverified lists the steps that could not
	// run; the export needs the person's acknowledgement of those.
	Passed     bool     `json:"passed"`
	Unverified []string `json:"unverified"`
}

// Runner runs one external command with exactly env.
type Runner interface {
	Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error
}

// Options configures a run.
type Options struct {
	// Runner runs tofu, terraform and tflint; nil means the real ones.
	Runner Runner
	// LookPath finds a tool; nil means exec.LookPath.
	LookPath func(string) (string, error)
	// Apply replaces the apply-to-Floci step in tests; nil means the real lab. It returns the lab's
	// error code ("" when none) and detail along with the error.
	Apply func(ctx context.Context, files map[string][]byte, o Options) (code, detail string, err error)
	// Addresses maps canvas node IDs to resource addresses (for the lab's error reporting).
	Addresses map[string]string
	// Labels are the names the person gave to those nodes.
	Labels map[string]string
	// ExternalEndpoint, if set, is the Floci server to apply to instead of a container.
	ExternalEndpoint string
	// PluginCache is the shared plugin folder (validate/plugincache), so that the AWS provider is not
	// fetched again for every check; "" means none.
	PluginCache string
	// RunID names the lab's container.
	RunID string
}

type execRunner struct{}

func (execRunner) Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, out, out
	return cmd.Run()
}

// Gate runs the steps in the background and can be read while it works.
type Gate struct {
	mu   sync.Mutex
	res  Result
	stop context.CancelFunc
	done chan struct{} // closed when everything it started is gone
}

// Snapshot returns the gate as it stands.
func (g *Gate) Snapshot() Result {
	g.mu.Lock()
	defer g.mu.Unlock()
	r := g.res
	r.Steps = append([]Step(nil), g.res.Steps...)
	r.Unverified = append([]string(nil), g.res.Unverified...)
	return r
}

func (g *Gate) begin(s Step) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	s.Status = Running
	g.res.Steps = append(g.res.Steps, s)
	return len(g.res.Steps) - 1
}

func (g *Gate) end(i int, st Status, detail string, took time.Duration) {
	g.endWith(i, Step{Status: st, Detail: detail}, took)
}

// endWith ends a step with what is said about it in s.
func (g *Gate) endWith(i int, s Step, took time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	is := &g.res.Steps[i]
	is.Status, is.Detail, is.Todo, is.Output, is.DurationMs = s.Status, s.Detail, s.Todo, s.Output, took.Milliseconds()
}

// failed ends a step that a tool did not pass.
func (g *Gate) failed(i int, o Options, tool, id, output string, took time.Duration) {
	what, todo := failure(tool, id, o.partNamed(output))
	g.endWith(i, Step{Status: Failed, Detail: what, Todo: todo, Output: trimmed(output)}, took)
}

func (g *Gate) finish() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.res.Done, g.res.Passed, g.res.Unverified = true, true, []string{}
	for _, s := range g.res.Steps {
		switch s.Status {
		case Failed, Running:
			g.res.Passed = false
		case NotVerified:
			g.res.Unverified = append(g.res.Unverified, s.Label)
		}
	}
}

// allowedFile reports whether an export file may be written to the gate's working directory.
func allowedFile(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || path.Clean(name) != name || strings.HasPrefix(name, "..") {
		return false
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." || seg == "." || seg == "" {
			return false
		}
	}
	return true
}

// Start runs the gate on files in the background.
func Start(parent context.Context, files map[string][]byte, o Options) (*Gate, error) {
	for name := range files {
		if !allowedFile(name) {
			return nil, fmt.Errorf("exportgate: %q is not a usable file name", name)
		}
	}
	if o.Runner == nil {
		o.Runner = execRunner{}
	}
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.RunID == "" {
		o.RunID = fmt.Sprintf("export-%d", time.Now().UnixNano())
	}
	ctx, stop := context.WithCancel(context.WithoutCancel(parent))
	g := &Gate{stop: stop, done: make(chan struct{})}
	cp := make(map[string][]byte, len(files))
	for k, v := range files {
		cp[k] = append([]byte(nil), v...)
	}
	go func() {
		defer close(g.done)
		defer stop()
		defer g.finish()
		g.run(ctx, cp, o)
	}()
	return g, nil
}

func toolEnv(dir string) []string {
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TF_IN_AUTOMATION=1", "TF_INPUT=0", "CHECKPOINT_DISABLE=1", "AWS_EC2_METADATA_DISABLED=true"}
}

func trimmed(s string) string {
	s = strings.TrimSpace(applyerr.NewScrubber(nil).Scrub(s))
	lines := strings.Split(s, "\n")
	if len(lines) > 12 {
		lines = lines[len(lines)-12:]
	}
	s = strings.Join(lines, "\n")
	if len(s) > 1500 {
		s = s[len(s)-1500:]
	}
	return s
}

var noWorkingCopy = Step{Status: Failed, Detail: "Preflight could not write the files it wants to check.", Todo: "Make sure that this computer has free disk space, then check again."}

func (g *Gate) run(ctx context.Context, files map[string][]byte, o Options) {
	dir, err := os.MkdirTemp("", "preflight-exportgate-*")
	if err != nil {
		i := g.begin(Step{ID: "prepare", Label: "A copy of the files to check"})
		g.endWith(i, noWorkingCopy, 0)
		return
	}
	defer os.RemoveAll(dir)
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil || os.WriteFile(p, data, 0o644) != nil {
			i := g.begin(Step{ID: "prepare", Label: "A copy of the files to check"})
			g.endWith(i, noWorkingCopy, 0)
			return
		}
	}
	env := toolEnv(dir)

	// 1. Each tool through the same four steps.
	for _, tool := range []string{"tofu", "terraform"} {
		display := map[string]string{"tofu": "OpenTofu", "terraform": "Terraform"}[tool]
		if _, err := o.LookPath(tool); err != nil {
			for _, st := range []string{"fmt", "init", "validate", "test"} {
				i := g.begin(Step{ID: tool + "-" + st, Label: stepLabel(display, st), Tool: tool})
				g.end(i, NotVerified, notInstalled(display), 0)
			}
			continue
		}
		steps := []struct {
			id   string
			args []string
		}{
			{"fmt", []string{"fmt", "-check", "-recursive", "-no-color"}},
			{"init", []string{"init", "-backend=false", "-input=false", "-no-color"}},
			{"validate", []string{"validate", "-no-color"}},
			{"test", []string{"test", "-no-color"}},
		}
		failed := false
		for _, st := range steps {
			i := g.begin(Step{ID: tool + "-" + st.id, Label: stepLabel(display, st.id), Tool: tool})
			if failed { // a failed init makes the rest meaningless
				g.end(i, NotVerified, display+" has no AWS provider, so this could not run.", 0)
				continue
			}
			var out bytes.Buffer
			began := time.Now()
			run := func() error { return o.Runner.Run(ctx, dir, env, &out, tool, st.args...) }
			if st.id == "init" {
				run = func() error {
					freshFolder(dir, files)
					return plugincache.Init(ctx, o.Runner, o.PluginCache, dir, env, &out, tool, plugincache.Version(ctx, o.Runner, dir, env, tool), st.args[1:]...)
				}
			}
			if err := run(); err != nil {
				g.failed(i, o, display, st.id, out.String(), time.Since(began))
				if st.id == "init" {
					failed = true // validate and test need an initialised directory
				}
				continue
			}
			g.end(i, Passed, "", time.Since(began))
		}
	}

	// 2. Lint.
	i := g.begin(Step{ID: "tflint", Label: lintLabel, Tool: "tflint"})
	if _, err := o.LookPath("tflint"); err != nil {
		g.end(i, NotVerified, notInstalled("tflint"), 0)
	} else {
		var out bytes.Buffer
		began := time.Now()
		if err := o.Runner.Run(ctx, dir, env, &out, "tflint", "--no-color"); err != nil {
			g.failed(i, o, "tflint", "tflint", out.String(), time.Since(began))
		} else {
			g.end(i, Passed, "", time.Since(began))
		}
	}

	// 3. A fresh Floci.
	g.applyToFloci(ctx, files, o)
}

// freshFolder removes what the tool before this one left in the working copy. The two tools fetch from
// different registries, so nothing of it is of use, and a lock file of the export itself stays.
func freshFolder(dir string, files map[string][]byte) {
	_ = os.RemoveAll(filepath.Join(dir, ".terraform"))
	if _, own := files[".terraform.lock.hcl"]; !own {
		_ = os.Remove(filepath.Join(dir, ".terraform.lock.hcl"))
	}
}

// labApply applies the export's resource code to a fresh local AWS through the lab.
func labApply(ctx context.Context, files map[string][]byte, o Options) (string, string, error) {
	root := map[string][]byte{}
	for name, data := range files {
		if !strings.Contains(name, "/") && strings.HasSuffix(name, ".tf") {
			root[name] = data
		}
	}
	var lastErr *locallab.EventError
	var mu sync.Mutex
	lab := locallab.NewLab(o.RunID, func(e locallab.Event) {
		if e.Error != nil {
			mu.Lock()
			lastErr = e.Error
			mu.Unlock()
		}
	})
	lab.ExternalEndpoint = o.ExternalEndpoint
	res, err := lab.Up(ctx, generate.Bundle{Files: root, Addresses: o.Addresses})
	mu.Lock()
	why := lastErr // of the build: clearing up says its own errors, and they are not about the code
	mu.Unlock()
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer cancel()
	_ = lab.Down(bg) // Down is safe after a failed Up and removes the container either way
	if err == nil && len(res.LeftOut) > 0 {
		return locallab.CodeLeftOut, leftOut(res.LeftOut), nil
	}
	if err == nil {
		return "", "", nil
	}
	if why != nil {
		return why.Code, cmp.Or(why.Output, why.Detail), err
	}
	return "", err.Error(), err
}

func (g *Gate) applyToFloci(ctx context.Context, files map[string][]byte, o Options) {
	i := g.begin(Step{ID: "floci-apply", Label: applyLabel, Tool: "floci"})
	began := time.Now()
	apply := o.Apply
	if apply == nil {
		apply = labApply
	}
	code, detail, err := apply(ctx, files, o)
	if err == nil && code == locallab.CodeLeftOut {
		// The rest was built, so nothing failed. What the local AWS did not create was not checked either.
		said, answers, _ := strings.Cut(detail, "\n\n")
		g.endWith(i, Step{Status: NotVerified, Detail: said, Output: trimmed(answers)}, time.Since(began))
		return
	}
	if err == nil {
		g.end(i, Passed, "", time.Since(began))
		return
	}
	switch code {
	case locallab.CodeApplyFailed:
		g.failed(i, o, "", "apply", detail, time.Since(began))
	case locallab.CodeInitFailed:
		g.failed(i, o, "OpenTofu", "init", detail, time.Since(began))
	default:
		g.endWith(i, Step{Status: NotVerified, Detail: notBuilt(code, detail), Output: trimmed(detail)}, time.Since(began))
	}
}

// Registry holds recent gates by id.
type Registry struct {
	mu    sync.Mutex
	gates map[string]*Gate
	order []string
	n     int
	// closed: Preflight is being stopped, and nothing new starts.
	closed bool
}

// Close stops every check that is running, with the tool and the container it started, and waits for that until ctx ends.
func (r *Registry) Close(ctx context.Context) error {
	r.mu.Lock()
	r.closed = true
	gates := make([]*Gate, 0, len(r.order))
	for _, id := range r.order {
		gates = append(gates, r.gates[id])
	}
	r.mu.Unlock()
	for _, g := range gates {
		g.stop()
	}
	for _, g := range gates {
		select {
		case <-g.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// Begin starts a gate and files it under a new id; the oldest are forgotten after 8.
func (r *Registry) Begin(ctx context.Context, files map[string][]byte, o Options) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return "", errors.New("Preflight is being stopped")
	}
	if r.gates == nil {
		r.gates = map[string]*Gate{}
	}
	for _, id := range r.order {
		if s := r.gates[id].Snapshot(); !s.Done {
			return "", errors.New("another export check is running; wait for it to finish")
		}
	}
	// Whoever holds an id asks for it again after this process was started anew. It must not find another check under it.
	var random [8]byte
	_, _ = rand.Read(random[:])
	id := "eg" + hex.EncodeToString(random[:])
	// The names on this computer do count from 1 again: what a killed process left there has the name of a later check, and is replaced by it.
	r.n++
	o.RunID = fmt.Sprintf("export-%d", r.n)
	g, err := Start(ctx, files, o)
	if err != nil {
		return "", err
	}
	r.gates[id] = g
	r.order = append(r.order, id)
	for len(r.order) > 8 {
		delete(r.gates, r.order[0])
		r.order = r.order[1:]
	}
	return id, nil
}

// Get returns a gate's state.
func (r *Registry) Get(id string) (Result, bool) {
	r.mu.Lock()
	g := r.gates[id]
	r.mu.Unlock()
	if g == nil {
		return Result{}, false
	}
	return g.Snapshot(), true
}

// SortedFiles lists file names in a stable order (for callers that zip them).
func SortedFiles(files map[string][]byte) []string {
	out := make([]string, 0, len(files))
	for k := range files {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
