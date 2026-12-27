package locallab

// What a local build needs from this computer, asked before anything is started: Docker, OpenTofu,
// and the Floci server the person named. The answer is a list of what is not there, so that a person
// hears "Docker is not running" at once, not after the design has been taken for a broken one.
//
// It only looks. It never starts Docker, and it never takes longer than NeedsTimeout: a tool that has
// not answered by then is either still starting (Docker) or left to the build to find out about.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"preflight/applyerr"
	awsprovider "preflight/providers/aws"
)

// NeedsTimeout is how long the whole check may take.
const NeedsTimeout = 1800 * time.Millisecond

// What can be missing. The docker codes and CodeTofuMissing are also what a build fails with when it
// is the build that finds out.
const (
	CodeDockerMissing  = "docker_missing"   // there is no docker command
	CodeDockerStopped  = "docker_stopped"   // docker is installed, and nothing answers it
	CodeDockerRefused  = "docker_refused"   // docker answers, and does not let this runner in
	CodeDockerNoAnswer = "docker_no_answer" // docker did not answer in time; it may be starting
	CodeDockerUnclear  = "docker_unclear"   // docker failed with words Preflight does not know, so whether it runs is not known
	CodeTofuBroken     = "tofu_broken"      // there is a tofu command, and it does not run
	CodeServerSilent   = "server_silent"    // nothing listens at the Floci address the person named
)

// NeedsRequest says what the build will be.
type NeedsRequest struct {
	// Apps is whether an app is linked to a service. With a Floci server of the person's own, Docker
	// is only needed for the apps.
	Apps             bool   `json:"apps"`
	ExternalEndpoint string `json:"externalEndpoint,omitempty"`
}

// Need is one thing that is not there.
type Need struct {
	Code string `json:"code"`
	// ForApps is set when it is only needed to run the linked apps.
	ForApps bool `json:"forApps,omitempty"`
	// Output is what the tool itself wrote, scrubbed.
	Output string `json:"output,omitempty"`
}

// NeedsResult is the answer. Needs is empty when a build can start.
type NeedsResult struct {
	OS    string `json:"os"` // runtime.GOOS of this computer: what to do differs
	Needs []Need `json:"needs"`
	// EngineOnLinux is only looked at for apps with a Floci server on this computer (func EngineOnLinux).
	EngineOnLinux bool `json:"engineOnLinux,omitempty"`
}

// EngineOnLinux reports whether the apps run with Docker Engine on Linux and not with Docker Desktop: there a container
// does not reach what this computer has on 127.0.0.1. goos is runtime.GOOS. Docker that does not answer is not that.
func EngineOnLinux(ctx context.Context, runner Runner, goos string) bool {
	if goos != "linux" {
		return false // Docker runs in a machine of its own there, whoever made it
	}
	var out bytes.Buffer
	if err := runner.Run(ctx, "", nil, &out, "docker", "info", "--format", "{{.OperatingSystem}}"); err != nil {
		return false
	}
	system := strings.TrimSpace(out.String())
	return system != "" && !strings.Contains(system, "Docker Desktop")
}

// CheckNeeds asks. runner, client and tofuBin may be zero.
func CheckNeeds(ctx context.Context, runner Runner, client *http.Client, tofuBin string, req NeedsRequest) NeedsResult {
	if runner == nil {
		runner = ExecRunner{}
	}
	if client == nil {
		client = &http.Client{Timeout: NeedsTimeout}
	}
	if tofuBin == "" {
		tofuBin = "tofu"
	}
	ctx, cancel := context.WithTimeout(ctx, NeedsTimeout)
	defer cancel()

	external := req.ExternalEndpoint != ""
	checks := []func() *Need{
		func() *Need {
			if external && !req.Apps {
				return nil
			}
			n := dockerNeed(ctx, runner)
			if n != nil {
				n.ForApps = external
			}
			return n
		},
		func() *Need { return tofuNeed(ctx, runner, tofuBin) },
		func() *Need {
			if !external {
				return nil
			}
			return serverNeed(ctx, client, req.ExternalEndpoint)
		},
	}
	engine := make(chan bool, 1)
	go func() {
		engine <- external && req.Apps && awsprovider.FlociEndpointIsLoopback(req.ExternalEndpoint) && EngineOnLinux(ctx, runner, runtime.GOOS)
	}()
	found := make([]chan *Need, len(checks))
	for i, check := range checks {
		found[i] = make(chan *Need, 1)
		go func() { found[i] <- check() }()
	}
	out := NeedsResult{OS: runtime.GOOS, Needs: []Need{}}
	for _, ch := range found {
		if n := <-ch; n != nil {
			out.Needs = append(out.Needs, *n)
		}
	}
	select {
	case out.EngineOnLinux = <-engine:
	case <-ctx.Done():
	}
	return out
}

// ask runs a command that only tells its version. A tool that hangs, or left a child that holds its
// output open, does not hold the answer up: late is true then.
func ask(ctx context.Context, runner Runner, name string, args ...string) (err error, late bool) {
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx, "", nil, io.Discard, name, args...) }()
	select {
	case err = <-done:
		// The kill at the deadline looks like a failure of the tool.
		return err, err != nil && ctx.Err() != nil
	case <-ctx.Done():
		return ctx.Err(), true
	}
}

func dockerNeed(ctx context.Context, runner Runner) *Need {
	err, late := ask(ctx, runner, "docker", "version", "--format", "{{.Server.Version}}")
	switch {
	case late:
		return &Need{Code: CodeDockerNoAnswer}
	case err == nil:
		return nil
	}
	code := DockerProblem(err)
	if code == "" { // it answered, and not with its version
		code = CodeDockerUnclear
	}
	return &Need{Code: code, Output: toolOutput(err)}
}

func tofuNeed(ctx context.Context, runner Runner, bin string) *Need {
	err, late := ask(ctx, runner, bin, "version")
	switch {
	case late || err == nil:
		return nil // a slow answer is an answer that is still to come
	case errors.Is(err, exec.ErrNotFound):
		return &Need{Code: CodeTofuMissing}
	}
	return &Need{Code: CodeTofuBroken, Output: toolOutput(err)}
}

// serverNeed reports a named Floci server only when it is certain that nothing is there. What does
// answer at the address is the guard's question, not this one.
func serverNeed(ctx context.Context, client *http.Client, endpoint string) *Need {
	u, err := CheckEndpointFor(endpoint, true)
	if err != nil {
		return nil // the build refuses it with its own reason
	}
	err = reachable(ctx, client, u.String())
	if err == nil || ctx.Err() != nil || netReason(err) == "timed out" {
		return nil
	}
	return &Need{Code: CodeServerSilent, Output: u.Host + ": " + netReason(err)}
}

// DockerProblem tells why a docker command could not do anything at all, or gives "" when docker
// itself was fine and the command was not. The words are the docker command's own.
func DockerProblem(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, exec.ErrNotFound) {
		return CodeDockerMissing
	}
	if errors.Is(err, fs.ErrPermission) {
		return CodeDockerRefused
	}
	return DockerProblemIn(stderrOf(err))
}

// DockerProblemIn is DockerProblem for what the command wrote.
func DockerProblemIn(text string) string {
	text = strings.ToLower(text)
	has := func(parts ...string) bool {
		for _, p := range parts {
			if strings.Contains(text, p) {
				return true
			}
		}
		return false
	}
	switch {
	case has("permission denied while trying to connect", "docker desktop is manually paused"),
		has("client version") && has("is too new", "is too old"):
		return CodeDockerRefused
	case has("cannot connect to the docker daemon", "failed to connect to the docker api", "is the docker daemon running", "error during connect"):
		return CodeDockerStopped
	}
	return ""
}

// toolOutput is what a failed command wrote, scrubbed and short, or "" when it wrote nothing.
func toolOutput(err error) string {
	var ce *CommandError
	if !errors.As(err, &ce) {
		return ""
	}
	return applyerr.NewScrubber(nil).Scrub(lastLines(ce.Stderr, 20))
}

// logsOf reads the last lines of a container's output, for a container that started and never answered.
func logsOf(ctx context.Context, runner Runner, container string) string {
	var out bytes.Buffer
	if err := runner.Run(ctx, "", nil, &out, "docker", "logs", "--tail", "20", container); err != nil {
		return ""
	}
	return applyerr.NewScrubber(nil).Scrub(lastLines(out.String(), 20))
}
