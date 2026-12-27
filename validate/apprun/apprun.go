// Package apprun starts the built app containers next to the local AWS (Floci) and stops them
// again (PC-169). It runs in P3 (ADR-007 section 6). It does the Docker half of wiring: the
// variables each container gets come from generate.PlanWiring, and this package refuses to start
// anything whose environment is not exactly that kind of thing.
//
// What it guarantees:
//
//   - Fail closed before docker: every container's environment is checked first. The only AWS
//     credentials allowed are Floci's dummy ones; AWS_ENDPOINT_URL must point at Floci's alias on
//     the apps' network; nothing may look like a secret; no variable that changes how a process
//     loads code (LD_*, PATH, ...) is passed. One bad container stops the whole start, with
//     nothing created.
//   - Variables travel in a 0600 env-file that is deleted at once, never as -e arguments, so
//     they are not in a process listing.
//   - Containers get no host mounts, no extra privileges, and join one per-run network together
//     with Floci (alias "floci"). A TCP port that the image EXPOSEs is published on 127.0.0.1 with
//     a free port, so that the person can open the app; nothing else is published, and neither
//     Floci nor the fault proxy ever is from here.
//   - Everything it creates carries a preflight.run label and is removed by Stop, which is
//     idempotent and safe after a partial Start.
package apprun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"preflight/applyerr"
	"preflight/core"
	awsprovider "preflight/providers/aws"
	"preflight/validate/appbuild"
	"preflight/validate/command"
)

// FlociAlias is the name apps use for Floci on their network.
const FlociAlias = "floci"

// With Runtime.Proxy set, a Toxiproxy container takes the FlociAlias on the apps' network and the
// real Floci is reachable only to it, under FlociUpstreamAlias (PC-174). The apps' environment is
// the same either way, so they cannot tell.
const (
	FlociUpstreamAlias = "floci-upstream"
	ToxiproxyImage     = "ghcr.io/shopify/toxiproxy:2.9.0"
	flociPort          = "4566"
)

// Phase is a step of an app's life, for the timeline.
type Phase string

const (
	PhaseStarting Phase = "starting"
	PhaseRunning  Phase = "running"
	PhaseStopped  Phase = "stopped"
	PhaseFailed   Phase = "failed"
)

// Event is one update on the stream.
type Event struct {
	Seq       int    `json:"seq"`
	NodeID    string `json:"nodeId,omitempty"`
	Phase     Phase  `json:"phase"`
	Message   string `json:"message"`
	Container string `json:"container,omitempty"`
	// Ports are where a running app can be opened from this computer, the lowest port first.
	Ports []Port `json:"ports,omitempty"`
	// Output is what docker wrote about a failure, scrubbed (PhaseFailed).
	Output string `json:"output,omitempty"`
}

// Port is one port an app's image EXPOSEs, and its address on this computer.
type Port struct {
	Port int    `json:"port"` // inside the container
	URL  string `json:"url"`
}

// maxPorts is how many ports of one app are published. An image can EXPOSE thousands.
const maxPorts = 10

// dockerError is a docker command that failed, with what it wrote.
type dockerError struct {
	verb   string
	err    error
	output string
}

func (e *dockerError) Error() string { return "docker " + e.verb + ": " + e.err.Error() }
func (e *dockerError) Unwrap() error { return e.err }

// App is one container to start: the built image and exactly the environment it gets
// (NAME=VALUE, from generate.AppWiring.ContainerEnv).
type App struct {
	NodeID string
	Label  string
	Image  string
	Env    []string
}

// Started is a running container.
type Started struct {
	NodeID    string
	Container string
}

// Runner runs one external command, capturing its output in out.
type Runner interface {
	Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error
}

// ExecRunner runs commands with os/exec, with exactly the environment given.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	return command.Run(ctx, dir, env, out, out, name, args...)
}

// Runtime runs apps for one run.
type Runtime struct {
	RunID     string
	Runner    Runner
	DockerBin string // default "docker"
	// ExternalEndpoint, when set, is the Floci server the apps talk to (PC-181). It must pass the
	// shared shape rules; the apps' network is not joined by Floci, and the environment guard
	// accepts exactly this address as AWS_ENDPOINT_URL, by the name a container has for it
	// (awsprovider.FlociEndpointForContainers).
	ExternalEndpoint string
	// Proxy puts a Toxiproxy container between the apps and the managed Floci so faults can be
	// injected with no change to the apps. Ignored with an external Floci (the apps then reach it
	// directly and nothing here can sit in front of it).
	Proxy bool
	Emit  func(Event)
	// MkdirTemp makes the directory the env-files live in; nil means os.MkdirTemp.
	MkdirTemp func(dir, pattern string) (string, error)

	mu         sync.Mutex
	seq        int
	network    string
	flociName  string
	proxyName  string
	containers []string
}

func (r *Runtime) defaults() {
	if r.Runner == nil {
		r.Runner = ExecRunner{}
	}
	if r.DockerBin == "" {
		r.DockerBin = "docker"
	}
	if r.MkdirTemp == nil {
		r.MkdirTemp = os.MkdirTemp
	}
}

func (r *Runtime) emit(e Event) {
	r.mu.Lock()
	r.seq++
	e.Seq = r.seq
	emit := r.Emit
	r.mu.Unlock()
	if emit != nil {
		emit(e)
	}
}

var (
	envNameRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	nameSafeRe = regexp.MustCompile(`[^a-z0-9_.-]+`)
)

// CheckEnv returns why env may not be given to a container, or nil. It is the guard that runs
// before any docker command. AWS_ENDPOINT_URL must be Floci's alias on the apps' network.
func CheckEnv(env []string) error { return CheckEnvFor(env, "") }

// CheckEnvFor is CheckEnv for a run against a Floci server the user named (PC-181): then
// AWS_ENDPOINT_URL must be exactly that server (externalEndpoint, normalised, scheme://host:port)
// and no other address. A server on this computer has another name inside a container, and then that
// name is the one address that passes. With externalEndpoint "" the managed rule applies.
func CheckEnvFor(env []string, externalEndpoint string) error {
	scrub := applyerr.NewScrubber(nil)
	seen := map[string]bool{}
	for _, kv := range env {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || !envNameRe.MatchString(name) {
			return fmt.Errorf("apprun: %q is not a NAME=VALUE variable", name)
		}
		if seen[name] {
			return fmt.Errorf("apprun: %s is set twice", name)
		}
		seen[name] = true
		if strings.ContainsAny(value, "\r\n\x00") {
			return fmt.Errorf("apprun: %s has a newline or NUL in its value", name)
		}
		switch strings.ToUpper(name) {
		case "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY":
			if value != "test" {
				return fmt.Errorf("apprun: %s must be Floci's dummy value; a real credential is never passed to an app", name)
			}
		case "AWS_SESSION_TOKEN", "AWS_SECURITY_TOKEN", "AWS_PROFILE", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "AWS_ROLE_ARN", "AWS_WEB_IDENTITY_TOKEN_FILE":
			return fmt.Errorf("apprun: %s is never passed to an app; the local environment needs no real identity", name)
		case "AWS_ENDPOINT_URL":
			u, err := url.Parse(value)
			if externalEndpoint != "" {
				if err != nil || u.Scheme+"://"+u.Host != awsprovider.FlociEndpointForContainers(externalEndpoint) || (u.Path != "" && u.Path != "/") {
					return errors.New("apprun: AWS_ENDPOINT_URL must be the Floci server you configured, and no other address")
				}
			} else if err != nil || u.Scheme != "http" || u.Hostname() != FlociAlias {
				return fmt.Errorf("apprun: AWS_ENDPOINT_URL must be the local Floci (http://%s:...), not %q", FlociAlias, "a different address")
			}
		}
		if core.ReservedEnvName(name) && !strings.HasPrefix(strings.ToUpper(name), "AWS_") && !strings.HasPrefix(strings.ToUpper(name), "PREFLIGHT_") {
			return fmt.Errorf("apprun: %s changes how a process starts and is never passed to an app", name)
		}
		if _, counts := scrub.ScrubCounted(value); len(counts) > 0 {
			return fmt.Errorf("apprun: the value of %s looks like a secret; nothing is started", name)
		}
	}
	return nil
}

func (r *Runtime) containerName(nodeID string) string {
	safe := strings.Trim(nameSafeRe.ReplaceAllString(strings.ToLower(nodeID), "-"), "-._")
	if safe == "" {
		safe = "app"
	}
	run := strings.Trim(nameSafeRe.ReplaceAllString(strings.ToLower(r.RunID), "-"), "-._")
	return "preflight-app-" + run + "-" + safe
}

// Start creates the run's network, joins Floci to it, and starts every app. flociContainer is the
// name of the running Floci container. On any failure everything created so far is removed.
func (r *Runtime) Start(ctx context.Context, flociContainer string, apps []App) ([]Started, error) {
	r.defaults()
	// 1. The guard, for every app, before anything exists.
	external := ""
	if r.ExternalEndpoint != "" {
		norm, err := awsprovider.NormalizeFlociEndpoint(r.ExternalEndpoint)
		if err != nil {
			return nil, fmt.Errorf("apprun: %w", err)
		}
		external = norm
	}
	for _, a := range apps {
		if strings.TrimSpace(a.Image) == "" || strings.HasPrefix(a.Image, "-") {
			return nil, fmt.Errorf("apprun: %s has no usable image", a.NodeID)
		}
		if err := CheckEnvFor(a.Env, external); err != nil {
			return nil, fmt.Errorf("%s: %w", a.NodeID, err)
		}
	}
	docker := func(args ...string) error {
		var out bytes.Buffer
		if err := r.Runner.Run(ctx, "", appbuild.DockerEnv(), &out, r.DockerBin, args...); err != nil {
			return &dockerError{verb: args[0], err: err, output: applyerr.NewScrubber(nil).Scrub(strings.TrimSpace(out.String()))}
		}
		return nil
	}
	failing := "" // the app that is being started
	fail := func(err error) ([]Started, error) {
		ev := Event{NodeID: failing, Phase: PhaseFailed, Message: "Could not start the apps: " + err.Error()}
		var de *dockerError
		if errors.As(err, &de) {
			ev.Output = de.output
		}
		r.emit(ev)
		_ = r.Stop(context.WithoutCancel(ctx))
		return nil, err
	}

	// 2. The network, with Floci on it.
	net := "preflight-net-" + strings.Trim(nameSafeRe.ReplaceAllString(strings.ToLower(r.RunID), "-"), "-._")
	r.mu.Lock()
	r.network, r.flociName = net, flociContainer
	if external != "" {
		r.flociName = "" // not ours to detach
	}
	r.mu.Unlock()
	if err := docker("network", "create", "--label", "preflight.run="+r.RunID, net); err != nil {
		return fail(err)
	}
	if external == "" {
		alias := FlociAlias
		if r.Proxy {
			alias = FlociUpstreamAlias
		}
		if err := docker("network", "connect", "--alias", alias, net, flociContainer); err != nil {
			return fail(err)
		}
		if r.Proxy {
			if err := r.startProxy(ctx, net, docker); err != nil {
				return fail(err)
			}
		}
	}

	// 3. The apps.
	dir, err := r.MkdirTemp("", "preflight-appenv-*")
	if err != nil {
		return fail(errors.New("could not create a directory for the environment files"))
	}
	defer os.RemoveAll(dir)
	var started []Started
	for _, a := range apps {
		name := r.containerName(a.NodeID)
		failing = a.NodeID
		r.emit(Event{NodeID: a.NodeID, Phase: PhaseStarting, Message: "Starting " + labelOf(a), Container: name})
		envFile := filepath.Join(dir, strings.ReplaceAll(name, "/", "_")+".env")
		if err := os.WriteFile(envFile, []byte(strings.Join(a.Env, "\n")+"\n"), 0o600); err != nil {
			return fail(errors.New("could not write the environment file"))
		}
		args := []string{"run", "-d", "--name", name, "--network", net,
			"--label", "preflight.run=" + r.RunID, "--label", "preflight.node=" + a.NodeID,
			"--security-opt", "no-new-privileges", "--env-file", envFile}
		if strings.Contains(awsprovider.FlociEndpointForContainers(external), "//"+awsprovider.ContainerHost+":") {
			args = append(args, "--add-host", awsprovider.ContainerHost+":host-gateway")
		}
		ports := r.exposedPorts(ctx, a.Image)
		for _, p := range ports {
			args = append(args, "-p", "127.0.0.1::"+strconv.Itoa(p))
		}
		args = append(args, a.Image)
		r.mu.Lock()
		r.containers = append(r.containers, name)
		r.mu.Unlock()
		err := docker(args...)
		_ = os.Remove(envFile) // the values do not stay on disk
		if err != nil {
			return fail(fmt.Errorf("%s: %w", labelOf(a), err))
		}
		r.emit(Event{NodeID: a.NodeID, Phase: PhaseRunning, Message: labelOf(a) + " is running", Container: name, Ports: r.published(ctx, name, ports)})
		started = append(started, Started{NodeID: a.NodeID, Container: name})
	}
	return started, nil
}

func labelOf(a App) string {
	if a.Label != "" {
		return a.Label
	}
	return a.NodeID
}

// ask runs a docker command that only tells something, and gives back its lines. One that fails tells nothing: what is
// wrong is said by the command that starts the app.
func (r *Runtime) ask(ctx context.Context, args ...string) []string {
	var out bytes.Buffer
	if err := r.Runner.Run(ctx, "", appbuild.DockerEnv(), &out, r.DockerBin, args...); err != nil {
		return nil
	}
	return strings.Split(strings.TrimSpace(out.String()), "\n")
}

// exposedPorts are the TCP ports the image EXPOSEs, the lowest first.
func (r *Runtime) exposedPorts(ctx context.Context, image string) []int {
	var out []int
	for _, line := range r.ask(ctx, "image", "inspect", "--format", "{{json .Config.ExposedPorts}}", image) {
		var named map[string]struct{}
		if json.Unmarshal([]byte(line), &named) != nil {
			continue
		}
		for name := range named {
			port, tcp := strings.CutSuffix(name, "/tcp")
			if n, err := strconv.Atoi(port); tcp && err == nil && n > 0 && n < 65536 {
				out = append(out, n)
			}
		}
	}
	slices.Sort(out)
	return out[:min(len(out), maxPorts)]
}

var portLine = regexp.MustCompile(`^(\d+)/tcp -> 127\.0\.0\.1:(\d+)$`)

// published says where Docker put the ports of a container on this computer. An app that has ended already has none.
func (r *Runtime) published(ctx context.Context, container string, ports []int) []Port {
	if len(ports) == 0 {
		return nil
	}
	at := map[string]string{}
	for _, line := range r.ask(ctx, "port", container) {
		if m := portLine.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			at[m[1]] = m[2]
		}
	}
	var out []Port
	for _, p := range ports {
		if here := at[strconv.Itoa(p)]; here != "" {
			scheme := "http"
			if p == 443 || p == 8443 { // nothing in an image says which it is; these two are for https
				scheme = "https"
			}
			out = append(out, Port{Port: p, URL: scheme + "://127.0.0.1:" + here})
		}
	}
	return out
}

// startProxy runs Toxiproxy under the Floci alias and creates the one proxy to the real Floci.
func (r *Runtime) startProxy(ctx context.Context, net string, docker func(args ...string) error) error {
	name := "preflight-proxy-" + strings.Trim(nameSafeRe.ReplaceAllString(strings.ToLower(r.RunID), "-"), "-._")
	r.mu.Lock()
	r.containers = append(r.containers, name)
	r.proxyName = name
	r.mu.Unlock()
	if err := docker("run", "-d", "--name", name, "--network", net, "--network-alias", FlociAlias,
		"--label", "preflight.run="+r.RunID, "--security-opt", "no-new-privileges", ToxiproxyImage); err != nil {
		return fmt.Errorf("could not start the fault proxy: %w", err)
	}
	var last error
	for i := 0; i < 40; i++ {
		last = docker("exec", name, "/toxiproxy-cli", "create", "--listen", "0.0.0.0:"+flociPort, "--upstream", FlociUpstreamAlias+":"+flociPort, "floci")
		if last == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return fmt.Errorf("the fault proxy did not become ready: %w", last)
}

// ProxyContainer is the Toxiproxy container's name, or "" when this run has no proxy.
func (r *Runtime) ProxyContainer() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.proxyName
}

// Network is the name of the Docker network this run's apps and Floci share, or "" before Start
// and after Stop. Journeys (PC-172) send their request from a short-lived container on it, so they
// work for an app without a published port too.
func (r *Runtime) Network() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.network
}

// Wait blocks until the container exits and returns its exit code and combined log.
func (r *Runtime) Wait(ctx context.Context, container string) (int, string, error) {
	r.defaults()
	var out bytes.Buffer
	if err := r.Runner.Run(ctx, "", appbuild.DockerEnv(), &out, r.DockerBin, "wait", container); err != nil {
		return 0, "", err
	}
	var code int
	if _, err := fmt.Sscanf(strings.TrimSpace(out.String()), "%d", &code); err != nil {
		return 0, "", fmt.Errorf("apprun: unreadable exit code %q", strings.TrimSpace(out.String()))
	}
	var logs bytes.Buffer
	_ = r.Runner.Run(ctx, "", appbuild.DockerEnv(), &logs, r.DockerBin, "logs", container)
	return code, applyerr.NewScrubber(nil).Scrub(logs.String()), nil
}

// Stop removes every container this run started, detaches Floci and removes the network. It is
// safe to call twice and after a partial Start.
func (r *Runtime) Stop(ctx context.Context) error {
	r.defaults()
	r.mu.Lock()
	containers, net, floci := r.containers, r.network, r.flociName
	r.containers, r.network, r.flociName, r.proxyName = nil, "", "", ""
	r.mu.Unlock()
	ctx, cancel := command.Removal(ctx)
	defer cancel()
	var firstErr error
	for _, c := range containers {
		var out bytes.Buffer
		if err := r.Runner.Run(ctx, "", appbuild.DockerEnv(), &out, r.DockerBin, "rm", "-f", "-v", c); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("apprun: remove %s: %w", c, err)
		}
	}
	if net != "" {
		var out bytes.Buffer
		if floci != "" {
			_ = r.Runner.Run(ctx, "", appbuild.DockerEnv(), &out, r.DockerBin, "network", "disconnect", "--force", net, floci)
		}
		if err := r.Runner.Run(ctx, "", appbuild.DockerEnv(), &out, r.DockerBin, "network", "rm", net); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("apprun: remove network: %w", err)
		}
	}
	if len(containers) > 0 || net != "" {
		r.emit(Event{Phase: PhaseStopped, Message: "App containers and their network removed"})
	}
	return firstErr
}
