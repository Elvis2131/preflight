package locallab

// This file is the local lab's lifecycle (PC-179): start the pinned Floci, pass the
// guard, apply the bundle with OpenTofu, and tear it all down, reporting each step as a
// progress Event.
//
// Event contract (agreed with canvas and QA on PC-179/PC-166):
//
//   - Seq starts at 1 and increases by exactly 1 per event within a run, so a consumer
//     can order events and detect gaps.
//   - Up emits preflight events, then either applying... applied, or one failed event.
//     A guard refusal is a failed event with Error.Code "guard_refused", and it always
//     comes before any applying event: no tofu command runs until the guard passes.
//   - Down emits tearing_down, then torn_down (or failed with "destroy_failed" and then
//     torn_down: the container and working directory are removed either way).
//
// Up never tears down on failure. The caller always calls Down, which is safe after a
// partial or failed Up and safe to call twice. That keeps one teardown path, and lets
// PC-165 keep a failed environment around for inspection if it ever needs to.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"preflight/applyerr"
	"preflight/generate"
	"preflight/validate"
)

// Phase is one step of the lifecycle, as the canvas shows it.
type Phase string

const (
	PhasePreflight   Phase = "preflight"
	PhaseApplying    Phase = "applying"
	PhaseApplied     Phase = "applied"
	PhaseFailed      Phase = "failed"
	PhaseTearingDown Phase = "tearing_down"
	PhaseTornDown    Phase = "torn_down"
)

// Error codes a failed Event can carry, besides CodeGuardRefused.
const (
	CodeFlociUnavailable = "floci_unavailable" // Floci did not start or never became healthy
	CodeInitFailed       = "init_failed"       // tofu init failed
	CodeApplyFailed      = "apply_failed"      // tofu apply failed; BoxErrors says where
	CodeDestroyFailed    = "destroy_failed"    // tofu destroy failed; the container is still removed
	CodeInternal         = "internal"          // anything else (a file could not be written, ...)
)

// EventError is why a failed Event failed. Detail is scrubbed and never carries a
// credential or a sensitive variable value.
type EventError struct {
	Code     string `json:"code"`
	Resource string `json:"resource,omitempty"`
	Detail   string `json:"detail"`
}

// Event is one progress update on the local lab's stream.
type Event struct {
	RunID string    `json:"runId"`
	Seq   int       `json:"seq"`
	At    time.Time `json:"at"`
	Phase Phase     `json:"phase"`
	// Service is the OpenTofu resource type (aws_s3_bucket, ...) when the event is about
	// one resource.
	Service string `json:"service,omitempty"`
	// Resource is the resource address (aws_s3_bucket.assets) when the event is about one
	// resource; NodeID is the canvas node it was generated from, when there is one.
	Resource string      `json:"resource,omitempty"`
	NodeID   string      `json:"nodeId,omitempty"`
	Message  string      `json:"message"`
	Error    *EventError `json:"error,omitempty"`
	// BoxErrors is set on an apply_failed event: every apply error, linked to its canvas
	// node where the generator's address map allows (applyerr.Map, PC-166).
	BoxErrors []applyerr.BoxError `json:"boxErrors,omitempty"`
}

// Result is what a successful Up produced.
type Result struct {
	Endpoint     string                     // the Floci endpoint the bundle was applied to
	FlociVersion string                     // the version Floci reported; equals the pin
	TofuVersion  string                     // the OpenTofu version that ran the apply
	Outputs      map[string]json.RawMessage // `tofu output -json`, values only
}

// Runner runs one external command. Tests replace it; production uses ExecRunner.
type Runner interface {
	Run(ctx context.Context, dir string, env []string, stdout io.Writer, name string, args ...string) error
}

// ExecRunner runs commands with os/exec. A nil env means the parent's environment;
// that is only ever used for docker, never for tofu.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, dir string, env []string, stdout io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = stdout
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return &CommandError{Name: name, Err: err, Stderr: stderr.String()}
	}
	return nil
}

// CommandError is a failed external command. Stderr is raw; scrub it before showing it.
type CommandError struct {
	Name   string
	Err    error
	Stderr string
}

func (e *CommandError) Error() string { return e.Name + ": " + e.Err.Error() }
func (e *CommandError) Unwrap() error { return e.Err }

// Lab is one local-lab environment: one Floci container, one working directory, one
// OpenTofu state. Two Labs never share any of them (ADR-007 §4 needs two side by side).
type Lab struct {
	RunID        string
	Region       string        // default us-east-1
	Port         int           // loopback port Floci is published on; 0 picks a free one
	StartTimeout time.Duration // how long Floci may take to become healthy; default 2m
	TofuBin      string        // default "tofu"
	FlociImage   string        // default validate.FlociImage()
	FlociVersion string        // default validate.FlociVersion()
	Runner       Runner        // default ExecRunner{}
	HTTP         *http.Client  // default a client with a 5s timeout
	Emit         func(Event)   // receives every event, in Seq order; may be nil
	Now          func() time.Time

	mu        sync.Mutex
	seq       int
	dir       string
	container string
	endpoint  string
	attempted bool // an apply ran, so there may be something for tofu to destroy
}

// NewLab returns a Lab with production defaults.
func NewLab(runID string, emit func(Event)) *Lab {
	return &Lab{RunID: runID, Emit: emit}
}

func (l *Lab) defaults() {
	if l.Region == "" {
		l.Region = "us-east-1"
	}
	if l.StartTimeout == 0 {
		l.StartTimeout = 2 * time.Minute
	}
	if l.TofuBin == "" {
		l.TofuBin = "tofu"
	}
	if l.FlociImage == "" {
		l.FlociImage = validate.FlociImage()
	}
	if l.FlociVersion == "" {
		l.FlociVersion = validate.FlociVersion()
	}
	if l.Runner == nil {
		l.Runner = ExecRunner{}
	}
	if l.HTTP == nil {
		l.HTTP = &http.Client{Timeout: 5 * time.Second}
	}
	if l.Now == nil {
		l.Now = time.Now
	}
}

func (l *Lab) emit(e Event) {
	l.mu.Lock()
	l.seq++
	e.RunID, e.Seq, e.At = l.RunID, l.seq, l.Now().UTC()
	emit := l.Emit
	l.mu.Unlock()
	if emit != nil {
		emit(e)
	}
}

// fail emits a failed event and returns err, so call sites stay one line.
func (l *Lab) fail(code, resource, detail string, err error) error {
	l.emit(Event{Phase: PhaseFailed, Resource: resource, Message: detail, Error: &EventError{Code: code, Resource: resource, Detail: detail}})
	return err
}

// ContainerName is the Floci container's name for a run. It is derived only from the
// run ID, so Down can always find it.
func ContainerName(runID string) string { return "preflight-locallab-" + safeName(runID) }

func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// Up starts Floci, runs the guard, and applies b. On any failure it emits one failed
// event and returns the error; call Down afterwards either way.
func (l *Lab) Up(ctx context.Context, b generate.Bundle) (*Result, error) {
	l.defaults()
	scrub := applyerr.NewScrubber(nil)

	// 1. Bundle on disk, in a directory this run owns.
	l.emit(Event{Phase: PhasePreflight, Message: "Writing the generated bundle"})
	dir, err := os.MkdirTemp("", "preflight-locallab-*")
	if err != nil {
		return nil, l.fail(CodeInternal, "", "could not create a working directory", err)
	}
	l.mu.Lock()
	l.dir = dir
	l.mu.Unlock()
	for name, data := range b.Files {
		if name != filepath.Base(name) || !strings.HasSuffix(name, ".tf") && !strings.HasSuffix(name, ".tfvars") || name == OverrideFileName {
			return nil, l.fail(CodeInternal, "", fmt.Sprintf("bundle file name %q is not allowed", name), errors.New("locallab: bad bundle file name"))
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			return nil, l.fail(CodeInternal, "", "could not write the bundle", err)
		}
	}

	// 2. Floci, published on loopback only.
	l.emit(Event{Phase: PhasePreflight, Message: "Starting Floci " + l.FlociVersion})
	port := l.Port
	if port == 0 {
		if port, err = freeLoopbackPort(); err != nil {
			return nil, l.fail(CodeFlociUnavailable, "", "no free loopback port for Floci", err)
		}
	}
	endpoint := "http://127.0.0.1:" + strconv.Itoa(port)
	name := ContainerName(l.RunID)
	l.mu.Lock()
	l.container, l.endpoint = name, endpoint
	l.mu.Unlock()
	if err := l.Runner.Run(ctx, "", nil, io.Discard, "docker", "run", "-d", "--name", name,
		"-p", "127.0.0.1:"+strconv.Itoa(port)+":4566", l.FlociImage); err != nil {
		return nil, l.fail(CodeFlociUnavailable, "", "Floci did not start: "+scrub.Scrub(stderrOf(err)), err)
	}
	if err := waitHealthy(ctx, l.HTTP, endpoint, l.StartTimeout); err != nil {
		return nil, l.fail(CodeFlociUnavailable, "", "Floci did not become healthy within "+l.StartTimeout.String(), err)
	}

	// 3. The guard. Nothing below this line runs unless every layer passes.
	l.emit(Event{Phase: PhasePreflight, Message: "Checking that this run can only reach the local Floci"})
	env := Env(l.Region)
	if err := Check(ctx, l.HTTP, GuardInput{Endpoint: endpoint, Env: env, BundleDir: dir, FlociVersion: l.FlociVersion}); err != nil {
		return nil, l.fail(CodeGuardRefused, "", err.Error(), err)
	}
	override, err := ProviderOverride(endpoint, l.Region)
	if err != nil {
		return nil, l.fail(CodeGuardRefused, "", err.Error(), err)
	}
	if err := os.WriteFile(filepath.Join(dir, OverrideFileName), override, 0o600); err != nil {
		return nil, l.fail(CodeInternal, "", "could not write the provider override", err)
	}

	// 4. OpenTofu: record the version, init, apply.
	res := &Result{Endpoint: endpoint, FlociVersion: l.FlociVersion}
	var ver bytes.Buffer
	if err := l.Runner.Run(ctx, dir, env, &ver, l.TofuBin, "version", "-json"); err == nil {
		var v struct {
			Version string `json:"terraform_version"`
		}
		_ = json.Unmarshal(ver.Bytes(), &v)
		res.TofuVersion = v.Version
	}
	l.emit(Event{Phase: PhasePreflight, Message: "Preparing OpenTofu " + res.TofuVersion})
	if err := l.Runner.Run(ctx, dir, env, io.Discard, l.TofuBin, "init", "-input=false", "-no-color"); err != nil {
		return nil, l.fail(CodeInitFailed, "", "OpenTofu init failed: "+scrub.Scrub(lastLines(stderrOf(err), 5)), err)
	}

	l.emit(Event{Phase: PhaseApplying, Message: "Applying the bundle to Floci"})
	l.mu.Lock()
	l.attempted = true
	l.mu.Unlock()
	nodeByAddr := make(map[string]string, len(b.Addresses))
	for node, addr := range b.Addresses {
		nodeByAddr[addr] = node
	}
	var log bytes.Buffer
	pr, pw := io.Pipe()
	streamed := make(chan struct{})
	go func() {
		defer close(streamed)
		l.streamApply(io.TeeReader(pr, &log), nodeByAddr)
	}()
	applyErr := l.Runner.Run(ctx, dir, env, pw, l.TofuBin, "apply", "-json", "-auto-approve", "-input=false")
	pw.Close()
	<-streamed
	if applyErr != nil {
		boxes, _ := applyerr.Map(bytes.NewReader(log.Bytes()), b.Addresses, nil)
		resource, detail := "", "OpenTofu apply failed"
		if len(boxes) > 0 {
			resource, detail = boxes[0].Address, boxes[0].Raw
		}
		l.emit(Event{Phase: PhaseFailed, Resource: resource, NodeID: nodeByAddr[resource], Message: "Apply failed",
			Error: &EventError{Code: CodeApplyFailed, Resource: resource, Detail: detail}, BoxErrors: boxes})
		return nil, applyErr
	}

	// 5. Outputs, values only.
	var out bytes.Buffer
	if err := l.Runner.Run(ctx, dir, env, &out, l.TofuBin, "output", "-json"); err == nil && out.Len() > 0 {
		var raw map[string]struct {
			Value json.RawMessage `json:"value"`
		}
		if json.Unmarshal(out.Bytes(), &raw) == nil {
			res.Outputs = make(map[string]json.RawMessage, len(raw))
			for k, v := range raw {
				res.Outputs[k] = v.Value
			}
		}
	}
	l.emit(Event{Phase: PhaseApplied, Message: "Applied to Floci " + l.FlociVersion})
	return res, nil
}

// streamApply turns `tofu apply -json` hook lines into applying events, one when a
// resource starts and one when it completes. Everything else is left to applyerr.
func (l *Lab) streamApply(r io.Reader, nodeByAddr map[string]string) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var line struct {
			Type string `json:"type"`
			Hook struct {
				Resource struct {
					Addr         string `json:"addr"`
					ResourceType string `json:"resource_type"`
				} `json:"resource"`
			} `json:"hook"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		rs := line.Hook.Resource
		switch line.Type {
		case "apply_start":
			l.emit(Event{Phase: PhaseApplying, Service: rs.ResourceType, Resource: rs.Addr, NodeID: nodeByAddr[rs.Addr], Message: "Creating " + rs.Addr})
		case "apply_complete":
			l.emit(Event{Phase: PhaseApplying, Service: rs.ResourceType, Resource: rs.Addr, NodeID: nodeByAddr[rs.Addr], Message: "Created " + rs.Addr})
		}
	}
	_, _ = io.Copy(io.Discard, r) // never block the writer
}

// Down destroys what Up applied and removes the Floci container and working
// directory. It is safe after a failed Up and safe to call more than once.
func (l *Lab) Down(ctx context.Context) error {
	l.defaults()
	l.mu.Lock()
	dir, container, endpoint, attempted := l.dir, l.container, l.endpoint, l.attempted
	l.dir, l.container, l.attempted = "", "", false
	l.mu.Unlock()
	if dir == "" && container == "" {
		return nil
	}
	l.emit(Event{Phase: PhaseTearingDown, Message: "Tearing down the local environment"})

	var destroyErr error
	if attempted {
		// Re-run the guard: destroy talks to the endpoint too, and the container could
		// have been replaced since Up. A refusal skips destroy; removing the container
		// below still removes everything Floci held.
		env := Env(l.Region)
		if err := Check(ctx, l.HTTP, GuardInput{Endpoint: endpoint, Env: env, BundleDir: dir, FlociVersion: l.FlociVersion}); err != nil {
			destroyErr = l.fail(CodeGuardRefused, "", err.Error(), err)
		} else if err := l.Runner.Run(ctx, dir, env, io.Discard, l.TofuBin, "destroy", "-auto-approve", "-input=false", "-no-color"); err != nil {
			destroyErr = l.fail(CodeDestroyFailed, "", "OpenTofu destroy failed: "+applyerr.NewScrubber(nil).Scrub(lastLines(stderrOf(err), 5)), err)
		}
	}
	if container != "" {
		// Removal of a container that never started is not an error worth reporting.
		_ = l.Runner.Run(ctx, "", nil, io.Discard, "docker", "rm", "-f", container)
	}
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
	l.emit(Event{Phase: PhaseTornDown, Message: "Local environment removed"})
	return destroyErr
}

func freeLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// waitHealthy polls Floci's health path until it answers 200 or timeout passes. It only
// waits; VerifyIdentity is what decides whether the answer is acceptable.
func waitHealthy(ctx context.Context, c *http.Client, endpoint string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/_floci/health", nil)
		if resp, err := c.Do(req); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func stderrOf(err error) string {
	var ce *CommandError
	if errors.As(err, &ce) {
		return strings.TrimSpace(ce.Stderr)
	}
	return err.Error()
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
