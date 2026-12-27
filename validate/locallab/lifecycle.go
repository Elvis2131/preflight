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
	"preflight/providers"
	"preflight/validate"
	"preflight/validate/command"
	"preflight/validate/plugincache"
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

// Step is one line of the progress timeline (PC-173): what the user is told Preflight is doing.
// Events carry the step they belong to so the timeline is projected from the stream, never guessed
// from message text. A step that starts running implies every earlier step that was still running
// has finished; only the last step needs an explicit done.
type Step string

const (
	StepCheck   Step = "check_design"     // Checking your design
	StepPrepare Step = "prepare_infra"    // Preparing infrastructure
	StepStart   Step = "start_aws"        // Starting local AWS
	StepCreate  Step = "create_resources" // Creating resources
	StepBuild   Step = "build_apps"       // Building your app
	StepConnect Step = "connect_apps"     // Connecting app to infrastructure
	StepAnalyse Step = "analyse"          // Analysing code and infrastructure
	StepReady   Step = "ready"            // Ready to test
)

// StepStatus is the status an event puts its Step in.
type StepStatus string

const (
	StepRunning StepStatus = "running"
	StepDone    StepStatus = "done"
	StepSkipped StepStatus = "skipped"
)

// Phases the pipeline stages add (PC-173). PhasePlanned says a resource WILL be created, so its
// box can show as waiting before it starts.
const (
	PhasePlanned     Phase = "planned"
	PhaseAppBuilding Phase = "app_building"
	PhaseAppLog      Phase = "app_log"
	PhaseAppBuilt    Phase = "app_built"
	PhaseAppFailed   Phase = "app_failed"
	PhaseAppStarting Phase = "app_starting"
	PhaseAppRunning  Phase = "app_running"
)

// Error codes a failed Event can carry, besides CodeGuardRefused.
const (
	CodeStaticCheckFailed = "static_check_failed"   // the static checks blocked the apply; nothing was started
	CodeFlociUnavailable  = "floci_unavailable"     // Floci did not start or never became healthy
	CodeInitFailed        = "init_failed"           // tofu init failed
	CodeTofuMissing       = "tofu_missing"          // the tofu command was not found
	CodeInputsMissing     = "inputs_missing"        // a required input has no local value; nothing was started
	CodeApplyFailed       = "apply_failed"          // tofu apply failed; BoxErrors says where
	CodeDestroyFailed     = "destroy_failed"        // tofu destroy failed; the container is still removed
	CodeInternal          = "internal"              // anything else (a file could not be written, ...)
	CodeImageDownload     = "image_download_failed" // docker could not fetch the Floci image
	CodeDiskFull          = "disk_full"             // tofu ran out of disk space on this computer
	CodeDockerDiskFull    = "docker_disk_full"      // docker ran out of its own disk space, which on a Mac is not the computer's
)

// EventError is why a failed Event failed. Detail is scrubbed and never carries a
// credential or a sensitive variable value.
type EventError struct {
	Code     string `json:"code"`
	Resource string `json:"resource,omitempty"`
	Detail   string `json:"detail"`
	// Kind narrows the code where what to do depends on it: the guard layer that refused
	// (guard_refused), or KindManaged and KindServer for whose Floci it was.
	Kind string `json:"kind,omitempty"`
	// Output is the tool's own text and nothing of ours; absent when no tool said anything.
	Output string `json:"output,omitempty"`
}

// Whose Floci an error is about: the container this lab started, or the server the person named.
const (
	KindManaged = "managed"
	KindServer  = "server"
)

// MissingInput is one required input without a value: the argument, and the resource and canvas node
// it belongs to. The words for a person are P1's.
type MissingInput struct {
	Variable string `json:"variable"`
	Address  string `json:"address,omitempty"`
	NodeID   string `json:"nodeId,omitempty"`
	Argument string `json:"argument,omitempty"`
}

// Event is one progress update on the local lab's stream.
type Event struct {
	RunID string `json:"runId"`
	Seq   int    `json:"seq"`
	// Generation is which build of the design this event belongs to (PC-180); 0 for a
	// bare Lab, which only ever makes one.
	Generation int       `json:"generation,omitempty"`
	At         time.Time `json:"at"`
	Phase      Phase     `json:"phase"`
	// Service is the OpenTofu resource type (aws_s3_bucket, ...) when the event is about
	// one resource.
	Service string `json:"service,omitempty"`
	// Resource is the resource address (aws_s3_bucket.assets) when the event is about one
	// resource; NodeID is the canvas node it was generated from, when there is one.
	Resource string      `json:"resource,omitempty"`
	NodeID   string      `json:"nodeId,omitempty"`
	Message  string      `json:"message"`
	Error    *EventError `json:"error,omitempty"`
	// Total and Done are resource counts during apply: Total is how many resources the
	// plan will change (0 when OpenTofu did not report a plan), Done how many have been
	// created so far. ElapsedMs is how long the resource took, as OpenTofu measured it.
	Total     int   `json:"total,omitempty"`
	Done      int   `json:"done,omitempty"`
	ElapsedMs int64 `json:"elapsedMs,omitempty"`
	// Step and StepStatus place the event on the progress timeline (PC-173).
	Step       Step       `json:"step,omitempty"`
	StepStatus StepStatus `json:"stepStatus,omitempty"`
	// Image is the tag of a built app image (app_built); LogTail the scrubbed last lines of a
	// failed app build, shown on the box it belongs to.
	Image   string   `json:"image,omitempty"`
	LogTail []string `json:"logTail,omitempty"`
	// BoxErrors is set on an apply_failed event: every apply error, linked to its canvas
	// node where the generator's address map allows (applyerr.Map, PC-166).
	BoxErrors []applyerr.BoxError `json:"boxErrors,omitempty"`
	// Missing is set on an inputs_missing event: every input without a value, in name order.
	Missing []MissingInput `json:"missing,omitempty"`
	// Ports is set on the app_running event of an app that can be opened from this computer, the port
	// to open first.
	Ports []AppPort `json:"ports,omitempty"`
}

// AppPort is a port of an app, and its address on this computer. It has the fields of apprun.Port.
type AppPort struct {
	Port int    `json:"port"`
	URL  string `json:"url"`
}

// Result is what a successful Up produced.
type Result struct {
	Endpoint     string                     // the Floci endpoint the bundle was applied to
	FlociVersion string                     // the version Floci reported; equals the pin
	TofuVersion  string                     // the OpenTofu version that ran the apply
	Outputs      map[string]json.RawMessage // `tofu output -json`, values only
	// Inputs are the placeholder values the lab supplied for variables the design does not
	// state (ADR-008 section 5), each tagged assumed. Sensitive values are hidden.
	Inputs []FilledInput
	// LeftOut are the parts of the design that the local AWS did not create, of types nobody has created there yet.
	LeftOut []LeftOut
}

// Runner runs one external command. Tests replace it; production uses ExecRunner.
type Runner interface {
	Run(ctx context.Context, dir string, env []string, stdout io.Writer, name string, args ...string) error
}

// ExecRunner runs commands with os/exec. A nil env means the parent's environment;
// that is only ever used for docker, never for tofu.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, dir string, env []string, stdout io.Writer, name string, args ...string) error {
	var stderr bytes.Buffer
	if err := command.Run(ctx, dir, env, stdout, &stderr, name, args...); err != nil {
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
	PluginCache  string        // shared plugin folder for tofu init; default the user's, with the real Runner only
	HTTP         *http.Client  // default a client with a 5s timeout
	Emit         func(Event)   // receives every event, in Seq order; may be nil
	// ExternalEndpoint, when set, is a Floci server the user named (PC-181): the lab applies to it
	// instead of starting a container, and Down only destroys what Up created. It is held to the
	// shared shape rules and, as always, to the identity check; it is not held to loopback.
	ExternalEndpoint string
	// StaticCheck is the first gate (ADR-007): the existing assessment engine run over
	// the design. A non-nil error blocks the whole run before a bundle is written, a
	// container started or a tofu command run. Floci and apply errors are the second gate.
	StaticCheck func(ctx context.Context) error
	// AfterGuard, when set, is called once the guard has passed, before anything is created. It must not block.
	AfterGuard func()
	Now        func() time.Time
	// FunctionImages are the images of the functions with linked code, by canvas node (functions.go).
	FunctionImages map[string]string
	// Untried are the resource types whose refusal does not end the run (left_out.go); nil means the provider's list.
	Untried map[string]providers.UntriedLocally

	mu        sync.Mutex
	seq       int
	dir       string
	container string
	endpoint  string
	attempted bool            // an apply ran, so there may be something for tofu to destroy
	external  bool            // the endpoint is a Floci server the user named, not a container this lab owns
	fixDir    string          // working directory of the stand-ins stage; "" when none ran
	fixDone   bool            // the stand-ins apply ran, so there may be something to destroy
	declared  map[string]bool // variables the bundle declares; decides which -var flags are passed
	tofu      string          // the version that OpenTofu reported; "" when it did not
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
	// A test's runner never touches the user's own cache.
	if _, real := l.Runner.(ExecRunner); real && l.PluginCache == "" {
		l.PluginCache = plugincache.DefaultDir()
	}
	if l.HTTP == nil {
		l.HTTP = &http.Client{Timeout: 5 * time.Second}
	}
	if l.Now == nil {
		l.Now = time.Now
	}
	if l.Untried == nil {
		l.Untried = untriedTypes()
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

// fail emits a failed event and returns err, so call sites stay one line. What a tool wrote, the guard
// layer and whose Floci it was are read from err and the lab.
func (l *Lab) fail(code, resource, detail string, err error) error {
	return l.failSaying(code, resource, detail, toolOutput(err), err)
}

func (l *Lab) failSaying(code, resource, detail, output string, err error) error {
	e := &EventError{Code: code, Resource: resource, Detail: detail, Output: output}
	var g *GuardError
	switch {
	case errors.As(err, &g):
		e.Kind = g.Layer
	case code == CodeFlociUnavailable || code == CodeDestroyFailed:
		e.Kind = KindManaged
		if l.ExternalEndpoint != "" {
			e.Kind = KindServer
		}
	case code == CodeInternal && output == "" && err != nil:
		e.Output = applyerr.NewScrubber(nil).Scrub(err.Error())
	}
	l.emit(Event{Phase: PhaseFailed, Resource: resource, Message: detail, Error: e})
	return err
}

// FlociRunArgs is the one place the lab's Floci container is configured: the `docker`
// arguments that start image as name, published on loopback only. The coverage probes
// (probe/) start Floci with exactly this, so what they observe is what a lab run gets.
// Floci has no Docker socket here, so services it backs with real containers (RDS,
// ElastiCache, Lambda) are metadata-only; mounting the socket is a security decision
// that would change those probe results, and is not made implicitly.
//
// So Floci is told that it has none for the services that ask Docker while it starts (ECS) and for every VPC, instance,
// database and Kubernetes cluster. A question that fails is asked six times with growing pauses, 15.5 seconds in all (RetryingDockerHttpClient,
// Floci 2.2.0). The start asked once and a VPC five times, and nearly everything else waits for the VPC. What is stored and
// answered is the same.
func FlociRunArgs(name string, port int, image string) []string {
	return []string{"run", "-d", "--name", name, "-p", "127.0.0.1:" + strconv.Itoa(port) + ":4566",
		"-e", "FLOCI_SERVICES_ECS_MOCK=true", "-e", "FLOCI_SERVICES_EC2_MOCK=true", "-e", "FLOCI_SERVICES_RDS_MOCK=true",
		"-e", "FLOCI_SERVICES_EKS_MOCK=true", image}
}

// Endpoint is the Floci that this lab uses, or "" before Up has one. From Lab.AfterGuard on it has passed the guard.
func (l *Lab) Endpoint() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.endpoint
}

// Container returns the name of the Floci container this lab started, or "" when it has none
// (an external server, or Up has not run).
func (l *Lab) Container() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.container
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

	// 0. First gate: the static checks.
	if l.StaticCheck != nil {
		l.emit(Event{Phase: PhasePreflight, Step: StepCheck, StepStatus: StepRunning, Message: "Checking your design"})
		if err := l.StaticCheck(ctx); err != nil {
			return nil, l.fail(CodeStaticCheckFailed, "", "Static checks blocked the build: "+scrub.Scrub(err.Error()), err)
		}
	}

	// 1. Bundle on disk, in a directory this run owns.
	l.emit(Event{Phase: PhasePreflight, Step: StepPrepare, StepStatus: StepRunning, Message: "Writing the generated bundle"})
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

	// 1b. Inputs the design does not state. A variable the lab has no value for stops the
	// run here, before Floci starts, naming the node it belongs to.
	declared, err := declaredVariables(dir)
	if err != nil {
		return nil, l.fail(CodeInternal, "", "could not read the bundle's variables", err)
	}
	l.mu.Lock()
	l.declared = declared
	l.mu.Unlock()
	tfvars, filled, missing, fx, err := BuildInputs(dir, l.Region, b.Addresses)
	if err != nil {
		return nil, l.fail(CodeInternal, "", "could not read the bundle's inputs", err)
	}
	if len(missing) > 0 {
		list := missingInputs(missing, b.Addresses)
		names := make([]string, len(list))
		for i, m := range list {
			names[i] = m.Variable
		}
		first := list[0]
		l.emit(Event{Phase: PhaseFailed, Resource: first.Address, NodeID: first.NodeID, Message: "The local build needs values Preflight cannot supply",
			Error: &EventError{Code: CodeInputsMissing, Resource: first.Address,
				Detail: "No local value for required input(s): " + strings.Join(names, ", ")}, Missing: list})
		return nil, errors.New("locallab: required inputs missing: " + strings.Join(names, ", "))
	}
	// 2. Floci: either the managed container, published on loopback only, or the server the user named.
	external := l.ExternalEndpoint != ""
	var endpoint string
	if external {
		u, err := CheckEndpointFor(l.ExternalEndpoint, true)
		if err != nil {
			return nil, l.fail(CodeGuardRefused, "", err.Error(), err)
		}
		endpoint = u.String()
		l.mu.Lock()
		l.endpoint = endpoint
		l.mu.Unlock()
		l.emit(Event{Phase: PhasePreflight, Step: StepStart, StepStatus: StepRunning, Message: "Using the Floci server at " + u.Host})
		// A server the user named should already be running, so there is nothing to wait for: one
		// probe tells "nothing is there" (floci_unavailable) from "something answered", and the
		// identity check below says precisely what answered if it is not the pinned Floci.
		if err := reachable(ctx, l.HTTP, endpoint); err != nil {
			return nil, l.fail(CodeFlociUnavailable, "", unreachableReason(u.Host, err), err)
		}
	} else {
		l.emit(Event{Phase: PhasePreflight, Step: StepStart, StepStatus: StepRunning, Message: "Starting Floci " + l.FlociVersion})
		port := l.Port
		if port == 0 {
			if port, err = freeLoopbackPort(); err != nil {
				return nil, l.fail(CodeFlociUnavailable, "", "no free loopback port for Floci", err)
			}
		}
		endpoint = "http://127.0.0.1:" + strconv.Itoa(port)
		name := ContainerName(l.RunID)
		l.mu.Lock()
		l.container, l.endpoint = name, endpoint
		l.mu.Unlock()
		if err := l.startFloci(ctx, name, port); err != nil {
			return nil, l.fail(startCode(err), "", "Floci did not start: "+scrub.Scrub(stderrOf(err)), err)
		}
		if err := waitHealthy(ctx, l.HTTP, endpoint, l.StartTimeout); err != nil {
			said := ""
			if ctx.Err() == nil {
				said = logsOf(ctx, l.Runner, name)
			}
			return nil, l.failSaying(CodeFlociUnavailable, "", "Floci did not become healthy within "+l.StartTimeout.String(), said, err)
		}
	}

	// 3. The guard. Nothing below this line runs unless every layer passes.
	l.emit(Event{Phase: PhasePreflight, Message: "Checking that this run can only reach the local Floci"})
	env := Env(l.Region)
	l.mu.Lock()
	l.external = external
	l.mu.Unlock()
	if err := Check(ctx, l.HTTP, GuardInput{Endpoint: endpoint, Env: env, BundleDir: dir, FlociVersion: l.FlociVersion, External: external}); err != nil {
		return nil, l.fail(CodeGuardRefused, "", err.Error(), err)
	}
	override, err := ProviderOverrideFor(endpoint, l.Region, external)
	if err != nil {
		return nil, l.fail(CodeGuardRefused, "", err.Error(), err)
	}
	if err := os.WriteFile(filepath.Join(dir, OverrideFileName), override, 0o600); err != nil {
		return nil, l.fail(CodeInternal, "", "could not write the provider override", err)
	}

	if l.AfterGuard != nil {
		l.AfterGuard()
	}
	l.tofu = plugincache.Version(ctx, l.Runner, dir, env, l.TofuBin)

	// 3b. Stand-ins, then the inputs file (which needs their IDs).
	if fx.Any() {
		ids, err := l.applyFixtures(ctx, fx, override, env, scrub)
		if err != nil {
			return nil, err
		}
		tfvars = substituteFixtures(tfvars, fx, ids)
	}
	if err := writeInputs(dir, tfvars); err != nil {
		return nil, l.fail(CodeInternal, "", "could not write the local inputs", err)
	}
	if ov, entries := teardownOverrides(b.Addresses); ov != nil {
		if err := os.WriteFile(filepath.Join(dir, teardownOverrideFileName), ov, 0o600); err != nil {
			return nil, l.fail(CodeInternal, "", "could not write the local teardown settings", err)
		}
		filled = append(filled, entries...)
	}
	if ov := triggerOverrides(b.Files); ov != nil {
		if err := os.WriteFile(filepath.Join(dir, triggerOverrideFileName), ov, 0o600); err != nil {
			return nil, l.fail(CodeInternal, "", "could not write the local settings of the triggers", err)
		}
	}
	if ov, entries := functionOverrides(l.FunctionImages, b.Addresses); ov != nil {
		if err := os.WriteFile(filepath.Join(dir, functionOverrideFileName), ov, 0o600); err != nil {
			return nil, l.fail(CodeInternal, "", "could not write the local settings of the functions", err)
		}
		filled = append(filled, entries...)
	}
	if ov := patienceOverrides(b.Files); ov != nil {
		if err := os.WriteFile(filepath.Join(dir, patienceOverrideFileName), ov, 0o600); err != nil {
			return nil, l.fail(CodeInternal, "", "could not write how long to wait for the local AWS", err)
		}
	}

	// 4. OpenTofu: init, apply.
	res := &Result{Endpoint: endpoint, FlociVersion: l.FlociVersion, TofuVersion: l.tofu, Inputs: filled}
	l.emit(Event{Phase: PhasePreflight, Message: "Preparing OpenTofu " + res.TofuVersion})
	if err := l.init(ctx, dir, env); err != nil {
		return nil, l.initFailed("OpenTofu init failed: ", err, scrub)
	}

	l.emit(Event{Phase: PhaseApplying, Step: StepCreate, StepStatus: StepRunning, Message: "Applying the bundle to Floci"})
	l.mu.Lock()
	l.attempted = true
	l.mu.Unlock()
	nodeByAddr := make(map[string]string, len(b.Addresses))
	for node, addr := range b.Addresses {
		nodeByAddr[addr] = node
	}
	var log bytes.Buffer
	leftOut, applyErr := l.applyWithout(b, &log, func(done int, without []string) error {
		pr, pw := io.Pipe()
		streamed := make(chan struct{})
		go func() {
			defer close(streamed)
			l.streamApply(io.TeeReader(pr, &log), nodeByAddr, done)
		}()
		args := append([]string{"apply", "-json", "-auto-approve", "-input=false"}, targetVars(endpoint, declared)...)
		for _, addr := range without {
			args = append(args, "-exclude="+addr)
		}
		err := l.Runner.Run(ctx, dir, env, pw, l.TofuBin, args...)
		pw.Close()
		<-streamed
		return err
	})
	if applyErr != nil {
		boxes, _ := applyerr.Map(bytes.NewReader(log.Bytes()), b.Addresses, nil)
		nameOwners(b, boxes, nodeByAddr)
		resource, detail, output := "", "OpenTofu apply failed", ""
		if len(boxes) > 0 {
			resource, detail = boxes[0].Address, boxes[0].Raw
		} else { // it stopped before it could write an error of its own
			output = toolOutput(applyErr)
		}
		l.emit(Event{Phase: PhaseFailed, Resource: resource, NodeID: nodeByAddr[resource], Message: "Apply failed",
			Error: &EventError{Code: CodeApplyFailed, Resource: resource, Detail: detail, Output: output}, BoxErrors: boxes})
		return nil, applyErr
	}
	res.LeftOut = leftOut
	for _, p := range leftOut {
		l.emit(Event{Phase: PhaseLeftOut, NodeID: p.NodeID, Resource: p.Address, Message: p.Message,
			Error: &EventError{Code: p.Code, Resource: p.Address, Detail: p.Detail}})
	}
	for _, say := range []string{triggersOff(b.Files, l.FunctionImages), rulesTakeAll(b.Files, filled), eventsFlow(b.Files, filled, l.FunctionImages)} {
		if say != "" {
			l.emit(Event{Phase: PhaseNotice, Message: say})
		}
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
	l.emit(Event{Phase: PhaseApplied, Step: StepCreate, StepStatus: StepDone, Message: "Applied to Floci " + l.FlociVersion})
	return res, nil
}

// streamApply turns `tofu apply -json` hook lines into applying events, one when a
// resource starts and one when it completes. Everything else is left to applyerr. done is how many an
// earlier apply of the same run created.
func (l *Lab) streamApply(r io.Reader, nodeByAddr map[string]string, done int) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	total := done
	for sc.Scan() {
		var line struct {
			Type   string `json:"type"`
			Change struct {
				Action   string `json:"action"`
				Resource struct {
					Addr         string `json:"addr"`
					ResourceType string `json:"resource_type"`
				} `json:"resource"`
			} `json:"change"`
			Hook struct {
				Resource struct {
					Addr         string `json:"addr"`
					ResourceType string `json:"resource_type"`
				} `json:"resource"`
				ElapsedSeconds float64 `json:"elapsed_seconds"`
			} `json:"hook"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		rs := line.Hook.Resource
		switch line.Type {
		case "planned_change":
			if a := line.Change.Action; a != "noop" && a != "no-op" && a != "read" {
				total++
				addr := line.Change.Resource.Addr
				l.emit(Event{Phase: PhasePlanned, Step: StepCreate, Resource: addr, NodeID: nodeByAddr[addr], Service: line.Change.Resource.ResourceType, Message: "Will create " + addr, Total: total})
			}
		case "apply_start":
			l.emit(Event{Phase: PhaseApplying, Service: rs.ResourceType, Resource: rs.Addr, NodeID: nodeByAddr[rs.Addr], Message: "Creating " + rs.Addr, Total: total, Done: done})
		case "apply_complete":
			done++
			l.emit(Event{Phase: PhaseApplying, Service: rs.ResourceType, Resource: rs.Addr, NodeID: nodeByAddr[rs.Addr], Message: "Created " + rs.Addr,
				Total: total, Done: done, ElapsedMs: int64(line.Hook.ElapsedSeconds * 1000)})
		}
	}
	_, _ = io.Copy(io.Discard, r) // never block the writer
}

// init runs tofu init in dir, with the shared plugin folder when that works. It may reach the registry,
// so it only ever runs after the guard.
func (l *Lab) init(ctx context.Context, dir string, env []string) error {
	return plugincache.Init(ctx, l.Runner, l.PluginCache, dir, env, io.Discard, l.TofuBin, l.tofu, "-input=false", "-no-color")
}

// destroy runs tofu destroy in dir. The provider may be a link into the shared plugin folder, which can
// have been emptied since Up; then it is fetched again first.
func (l *Lab) destroy(ctx context.Context, dir string, env []string, vars ...string) error {
	if plugincache.Missing(dir) {
		if err := plugincache.Reinit(ctx, l.Runner, dir, env, l.TofuBin, "-input=false", "-no-color"); err != nil {
			return err
		}
	}
	return l.Runner.Run(ctx, dir, env, io.Discard, l.TofuBin, append([]string{"destroy", "-auto-approve", "-input=false", "-no-color"}, vars...)...)
}

// Down removes what Up made. The lab's own Floci goes with everything it holds: it has no Docker socket, so nothing it
// created is anywhere else, and tofu destroy would only empty, for minutes, what is thrown away next. On a server the person
// named, OpenTofu destroys what it applied there. Down is safe after a failed Up and safe to call more than once.
func (l *Lab) Down(ctx context.Context) error {
	l.defaults()
	l.mu.Lock()
	dir, container, endpoint, attempted, external := l.dir, l.container, l.endpoint, l.attempted, l.external
	fixDir, fixDone, declared := l.fixDir, l.fixDone, l.declared
	l.dir, l.container, l.attempted, l.fixDir, l.fixDone = "", "", false, "", false
	l.mu.Unlock()
	if dir == "" && container == "" {
		return nil
	}
	l.emit(Event{Phase: PhaseTearingDown, Message: "Tearing down the local environment"})

	var downErr error
	// OpenTofu talks to the server again, so the guard runs again: another one may have taken its place since Up.
	guard := func() error {
		return Check(ctx, l.HTTP, GuardInput{Endpoint: endpoint, Env: Env(l.Region), BundleDir: dir, FlociVersion: l.FlociVersion, External: true})
	}
	notDestroyed := func(what string, err error) error {
		return l.fail(CodeDestroyFailed, "", "OpenTofu destroy failed"+what+": "+applyerr.NewScrubber(nil).Scrub(lastLines(stderrOf(err), 5))+
			" Resources from this environment may still be on the Floci server.", err)
	}
	if external && attempted {
		if err := guard(); err != nil {
			downErr = l.fail(CodeGuardRefused, "", err.Error(), err)
		} else if err := l.destroy(ctx, dir, Env(l.Region), targetVars(endpoint, declared)...); err != nil {
			downErr = notDestroyed("", err)
		}
	}
	// The stand-ins go after the bundle, which may still refer to them.
	if external && fixDone && downErr == nil && guard() == nil {
		if err := l.destroy(ctx, fixDir, Env(l.Region)); err != nil {
			downErr = notDestroyed(" for the local stand-ins", err)
		}
	}
	if container != "" {
		rctx, cancel := command.Removal(ctx)
		err := l.Runner.Run(rctx, "", nil, io.Discard, "docker", "rm", "-f", "-v", container)
		cancel()
		// Without an attempt the container may never have started, and there is nothing to report.
		if err != nil && attempted && !strings.Contains(stderrOf(err), "No such container") {
			downErr = l.fail(CodeDestroyFailed, "", "Docker did not remove the local AWS: "+applyerr.NewScrubber(nil).Scrub(lastLines(stderrOf(err), 5)), err)
		}
	}
	for _, d := range []string{fixDir, dir} {
		if d != "" {
			_ = os.RemoveAll(d)
		}
	}
	done := "Local environment removed"
	if external {
		done = "Environment removed from the Floci server"
	}
	l.emit(Event{Phase: PhaseTornDown, Message: done})
	return downErr
}

// targetVars selects the generated bundle's floci provider branch (ADR-008 section 6).
// They are command-line -var flags, which outrank any .tfvars file in the bundle, and
// carry only the dummy keys and the loopback endpoint CheckEndpoint already accepted.
// Only variables the bundle declares are passed: tofu rejects an undeclared -var, and a
// bundle without them (not from the generator) is pinned by the override file alone.
func targetVars(endpoint string, declared map[string]bool) []string {
	all := [][2]string{
		{"preflight_target", "floci"},
		{"floci_endpoint", endpoint},
		{"floci_access_key", DummyAccessKey},
		{"floci_secret_key", DummySecretKey},
	}
	var out []string
	for _, kv := range all {
		if declared[kv[0]] {
			out = append(out, "-var="+kv[0]+"="+kv[1])
		}
	}
	return out
}

// applyFixtures provisions the stand-ins in their own directory (their own state) on the
// same Floci, and returns their IDs. Their provider block is the lab's override content
// written as a plain file: the lab owns this directory entirely.
func (l *Lab) applyFixtures(ctx context.Context, fx Fixtures, override []byte, env []string, scrub *applyerr.Scrubber) (map[string]string, error) {
	l.emit(Event{Phase: PhasePreflight, Message: "Preparing local stand-ins the design does not state"})
	fixDir, err := os.MkdirTemp("", "preflight-locallab-fixtures-*")
	if err != nil {
		return nil, l.fail(CodeInternal, "", "could not create a working directory for the stand-ins", err)
	}
	l.mu.Lock()
	l.fixDir = fixDir
	l.mu.Unlock()
	if err := os.WriteFile(filepath.Join(fixDir, "provider.tf"), override, 0o600); err != nil {
		return nil, l.fail(CodeInternal, "", "could not write the stand-ins' provider", err)
	}
	if err := os.WriteFile(filepath.Join(fixDir, "fixtures.tf"), fx.HCL(), 0o600); err != nil {
		return nil, l.fail(CodeInternal, "", "could not write the stand-ins", err)
	}
	if err := l.init(ctx, fixDir, env); err != nil {
		return nil, l.initFailed("OpenTofu init failed for the local stand-ins: ", err, scrub)
	}
	l.mu.Lock()
	l.fixDone = true
	l.mu.Unlock()
	if err := l.Runner.Run(ctx, fixDir, env, io.Discard, l.TofuBin, "apply", "-auto-approve", "-input=false", "-no-color"); err != nil {
		return nil, l.fail(CodeApplyFailed, "", "Floci could not create the local stand-ins: "+scrub.Scrub(lastLines(stderrOf(err), 5)), err)
	}
	var out bytes.Buffer
	if err := l.Runner.Run(ctx, fixDir, env, &out, l.TofuBin, "output", "-json"); err != nil {
		return nil, l.fail(CodeApplyFailed, "", "could not read the local stand-ins' IDs", err)
	}
	var raw map[string]struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(out.Bytes(), &raw); err != nil {
		return nil, l.fail(CodeInternal, "", "unreadable stand-in outputs", err)
	}
	ids := make(map[string]string, len(raw))
	for k, v := range raw {
		ids[k] = v.Value
	}
	if (fx.Zone && ids["zone"] == "") || func() bool {
		for i := 0; i < fx.EIPs; i++ {
			if ids[fmt.Sprintf("eip_%d", i)] == "" {
				return true
			}
		}
		return false
	}() {
		return nil, l.fail(CodeApplyFailed, "", "the local stand-ins did not report their IDs", errors.New("locallab: missing fixture outputs"))
	}
	return ids, nil
}

func freeLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// reachable makes one request to the endpoint's health path. Any HTTP answer counts, even a 404:
// it only tells "something is listening" from "nothing is there".
func reachable(ctx context.Context, c *http.Client, endpoint string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/_floci/health", nil)
	if err != nil {
		return err
	}
	cc := *c
	cc.CheckRedirect = noRedirects
	resp, err := cc.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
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
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// initFailed tells a machine without OpenTofu apart from an init that ran and failed.
func (l *Lab) initFailed(what string, err error, scrub *applyerr.Scrubber) error {
	code := CodeInitFailed
	switch {
	case errors.Is(err, exec.ErrNotFound):
		code = CodeTofuMissing
	case diskFull(err):
		code = CodeDiskFull
	}
	return l.fail(code, "", what+scrub.Scrub(lastLines(stderrOf(err), 5)), err)
}

// stderrOf is what a failed command wrote, or the error itself when it wrote nothing.
func stderrOf(err error) string {
	var ce *CommandError
	if errors.As(err, &ce) {
		if s := strings.TrimSpace(ce.Stderr); s != "" {
			return s
		}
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
