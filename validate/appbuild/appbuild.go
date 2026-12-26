// Package appbuild builds the image for each canvas box that is linked to app code (PC-168):
// resolve the source (a local folder, or a GitHub repo cloned shallowly), check the Dockerfile
// and context really are inside it, and run `docker build`. It runs in P3 (ADR-007 section 6:
// P3 owns every Docker build); nothing about the code leaves the machine here. Any AI use of
// code is governed by PC-170/171, not by this package.
//
// Rules this package holds:
//
//   - A private repo's token is read from the runner's environment by NAME (the link carries
//     only the name) and reaches git only through environment variables, never argv, so it is
//     not in a process listing. It is scrubbed from every line this package emits, and a
//     failure's text, whatever git or docker printed.
//   - A path in a link is resolved on disk and refused if it leaves the source root, symlinks
//     included, even though the link was shape-checked earlier.
//   - Build output is streamed line by line as it happens, scrubbed, and the last lines are
//     kept so a failed build can show its log on the box it belongs to.
//   - A build that fails is reported against its canvas node and never stops the others.
package appbuild

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"preflight/applyerr"
	"preflight/core"
)

// Phase is one step of a build, as the timeline shows it.
type Phase string

const (
	PhaseResolving Phase = "resolving" // finding and checking the source
	PhaseCloning   Phase = "cloning"   // fetching a GitHub repo
	PhaseBuilding  Phase = "building"  // docker build started
	PhaseLog       Phase = "log"       // one line of build output
	PhaseBuilt     Phase = "built"     // the image exists
	PhaseFailed    Phase = "failed"    // this box's build failed; see Error and LogTail
)

// Codes a failed Event carries.
const (
	CodeInvalidLink       = "invalid_link"
	CodeSourceMissing     = "source_missing"
	CodeTokenMissing      = "token_missing"
	CodeCloneFailed       = "clone_failed"
	CodePathEscape        = "path_escape"
	CodeDockerfileMissing = "dockerfile_missing"
	CodeDockerUnavailable = "docker_unavailable"
	CodeBuildFailed       = "build_failed"
)

// EventError is why a build failed. Detail is scrubbed.
type EventError struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// Event is one update on the build stream, for the progress timeline (PC-173).
type Event struct {
	Seq    int    `json:"seq"`
	NodeID string `json:"nodeId"`
	Label  string `json:"label,omitempty"`
	Phase  Phase  `json:"phase"`
	// Message is a plain-language step description, or one scrubbed line of build output.
	Message string `json:"message"`
	// Image is the tag of the built image (PhaseBuilt).
	Image string      `json:"image,omitempty"`
	Error *EventError `json:"error,omitempty"`
	// LogTail is the last lines of build output, scrubbed (PhaseFailed): the log shown on the box.
	LogTail []string `json:"logTail,omitempty"`
}

// Spec is one box to build.
type Spec struct {
	NodeID string
	Label  string
	Link   core.CanvasAppLink
}

// Result is the outcome of one box.
type Result struct {
	NodeID string
	Image  string
	Err    error
}

// Runner runs one external command, streaming its combined stdout and stderr to out. Tests
// replace it; production uses ExecRunner.
type Runner interface {
	Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error
}

// ExecRunner runs commands with os/exec.
type ExecRunner struct{}

// Run runs the command with exactly env (nothing inherited) and streams both output streams.
func (ExecRunner) Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdout, cmd.Stderr = out, out
	return cmd.Run()
}

// Builder builds app images.
type Builder struct {
	Runner Runner
	// Getenv reads a token variable by name; nil means os.Getenv. It is the only way a token enters.
	Getenv func(string) string
	// Emit receives every event, in Seq order; may be nil.
	Emit func(Event)
	// MkdirTemp makes a clone directory; nil means os.MkdirTemp.
	MkdirTemp func(dir, pattern string) (string, error)
	DockerBin string // default "docker"
	GitBin    string // default "git"

	mu  sync.Mutex
	seq int
}

func (b *Builder) defaults() {
	if b.Runner == nil {
		b.Runner = ExecRunner{}
	}
	if b.Getenv == nil {
		b.Getenv = os.Getenv
	}
	if b.MkdirTemp == nil {
		b.MkdirTemp = os.MkdirTemp
	}
	if b.DockerBin == "" {
		b.DockerBin = "docker"
	}
	if b.GitBin == "" {
		b.GitBin = "git"
	}
}

func (b *Builder) emit(e Event) {
	b.mu.Lock()
	b.seq++
	e.Seq = b.seq
	emit := b.Emit
	b.mu.Unlock()
	if emit != nil {
		emit(e)
	}
}

// BuildAll builds every spec in node-ID order. A failed box does not stop the rest; each
// outcome is in the returned slice, in the same order.
func (b *Builder) BuildAll(ctx context.Context, specs []Spec) []Result {
	sorted := append([]Spec(nil), specs...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].NodeID < sorted[j].NodeID })
	out := make([]Result, 0, len(sorted))
	for _, s := range sorted {
		img, err := b.Build(ctx, s)
		out = append(out, Result{NodeID: s.NodeID, Image: img, Err: err})
	}
	return out
}

// ImageTag is the deterministic local tag for a box's image. It changes when the link changes,
// so a rebuilt design never reuses another link's image by accident.
func ImageTag(nodeID string, l core.CanvasAppLink) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s|%s|%s", l.Source.Kind, l.Source.Path, l.Source.Repo, l.Source.Ref, l.Dockerfile, l.Context)))
	safe := regexp.MustCompile(`[^a-z0-9_.-]+`).ReplaceAllString(strings.ToLower(nodeID), "-")
	safe = strings.Trim(safe, "-._")
	if safe == "" {
		safe = "app"
	}
	if len(safe) > 40 {
		safe = safe[:40]
	}
	return "preflight-app-" + safe + ":" + hex.EncodeToString(sum[:])[:12]
}

// Build builds one box's image and returns its tag. A non-nil error has already been emitted as
// a failed event for the box.
func (b *Builder) Build(ctx context.Context, spec Spec) (string, error) {
	b.defaults()
	tail := &tailBuffer{max: 200}
	token := ""
	if spec.Link.Source.Kind == "github" && spec.Link.Source.TokenEnv != "" {
		token = b.Getenv(spec.Link.Source.TokenEnv)
	}
	// Everything shown passes through a scrubber that also knows this run's token and the
	// encoded form git is given, in case a tool echoes either.
	sensitive := []string{}
	if token != "" {
		sensitive = append(sensitive, token, authHeaderValue(token), base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)))
	}
	scrub := applyerr.NewScrubber(sensitive)

	fail := func(code, detail string) (string, error) {
		detail = scrub.Scrub(detail)
		b.emit(Event{NodeID: spec.NodeID, Label: spec.Label, Phase: PhaseFailed, Message: spec.label() + ": build failed",
			Error: &EventError{Code: code, Detail: detail}, LogTail: tail.lines()})
		return "", &BuildError{NodeID: spec.NodeID, Code: code, Detail: detail}
	}
	step := func(p Phase, msg string) {
		b.emit(Event{NodeID: spec.NodeID, Label: spec.Label, Phase: p, Message: scrub.Scrub(msg)})
	}

	// 1. The link, checked again here: this package is also a trust boundary.
	step(PhaseResolving, "Checking the link to "+spec.label())
	if v := core.ValidateCanvasAppLinks(core.CanvasDocument{Nodes: []core.CanvasNode{{ID: spec.NodeID, Type: core.NodeTypeCompute, Label: spec.Label, AppLink: &spec.Link}}}); len(v) > 0 {
		return fail(CodeInvalidLink, v[0].Message)
	}

	// 2. The source root.
	root, cleanup, code, detail := b.resolveSource(ctx, spec, token, scrub, tail, step)
	if cleanup != nil {
		defer cleanup()
	}
	if code != "" {
		return fail(code, detail)
	}

	// 3. The Dockerfile and context, on disk, inside the root.
	dockerfile, code, detail := resolveInside(root, spec.Link.Dockerfile, false)
	if code != "" {
		return fail(code, "the Dockerfile "+detail)
	}
	ctxRel := spec.Link.Context
	if ctxRel == "" {
		ctxRel = "."
	}
	buildCtx, code, detail := resolveInside(root, ctxRel, true)
	if code != "" {
		return fail(code, "the build context "+detail)
	}

	// 4. docker build, streamed.
	tag := ImageTag(spec.NodeID, spec.Link)
	step(PhaseBuilding, "Building the image for "+spec.label())
	lw := &lineWriter{scrub: scrub, tail: tail, onLine: func(line string) {
		b.emit(Event{NodeID: spec.NodeID, Label: spec.Label, Phase: PhaseLog, Message: line})
	}}
	err := b.Runner.Run(ctx, buildCtx, buildEnv(), lw, b.DockerBin,
		"build", "--progress=plain", "--tag", tag, "--label", "preflight.node="+spec.NodeID, "--file", dockerfile, buildCtx)
	lw.flush()
	if err != nil {
		if ctx.Err() != nil {
			return fail(CodeBuildFailed, "the build was cancelled")
		}
		if t := strings.Join(tail.lines(), "\n"); noDocker.MatchString(t) || errors.Is(err, exec.ErrNotFound) {
			return fail(CodeDockerUnavailable, "Docker is not running or not installed")
		}
		return fail(CodeBuildFailed, "docker build did not succeed; the build log is on the box")
	}
	b.emit(Event{NodeID: spec.NodeID, Label: spec.Label, Phase: PhaseBuilt, Message: spec.label() + ": image built", Image: tag})
	return tag, nil
}

// noDocker is what the docker command writes when nothing answers it, in Docker 29 and before.
var noDocker = regexp.MustCompile(`(?i)cannot connect to the docker daemon|is the docker daemon running|failed to connect to the docker api|permission denied while trying to connect to the docker`)

func (s Spec) label() string {
	if s.Label != "" {
		return s.Label
	}
	return s.NodeID
}

// BuildError is a failed build; the same information is on the box's failed event.
type BuildError struct {
	NodeID string
	Code   string
	Detail string
}

func (e *BuildError) Error() string { return e.NodeID + ": " + e.Code + ": " + e.Detail }

// resolveSource returns the source root. For GitHub it clones into a temp directory and returns
// a cleanup that removes it.
func (b *Builder) resolveSource(ctx context.Context, spec Spec, token string, scrub *applyerr.Scrubber, tail *tailBuffer, step func(Phase, string)) (root string, cleanup func(), code, detail string) {
	src := spec.Link.Source
	if src.Kind == "local" {
		abs, err := filepath.Abs(src.Path)
		if err != nil {
			return "", nil, CodeSourceMissing, "the folder path could not be resolved"
		}
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return "", nil, CodeSourceMissing, "the folder does not exist: " + abs
		}
		if fi, err := os.Stat(real); err != nil || !fi.IsDir() {
			return "", nil, CodeSourceMissing, "the path is not a folder: " + abs
		}
		return real, nil, "", ""
	}

	// GitHub.
	if src.TokenEnv != "" && token == "" {
		return "", nil, CodeTokenMissing, "the environment variable " + src.TokenEnv + ", which holds the token for the repository, is not set"
	}
	dir, err := b.MkdirTemp("", "preflight-app-*")
	if err != nil {
		return "", nil, CodeCloneFailed, "could not create a directory for the clone"
	}
	cleanup = func() { _ = os.RemoveAll(dir) }
	repoDir := filepath.Join(dir, "repo")
	step(PhaseCloning, "Fetching "+RepoURL(src.Repo)+refSuffix(src.Ref))
	args := []string{"clone", "--depth", "1", "--quiet"}
	if src.Ref != "" {
		args = append(args, "--branch", src.Ref)
	}
	args = append(args, "--", RepoURL(src.Repo), repoDir)
	lw := &lineWriter{scrub: scrub, tail: tail}
	if err := b.Runner.Run(ctx, dir, gitEnv(dir, token), lw, b.GitBin, args...); err != nil {
		lw.flush()
		why := "git could not fetch the repository"
		if token == "" {
			why += "; if it is private, set token_env to the name of an environment variable that holds a token"
		}
		return "", cleanup, CodeCloneFailed, why
	}
	// The root must be resolved the same way every path under it is, or a clone under a symlinked
	// temp directory (macOS /var -> /private/var) would look like it escapes itself.
	real, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return "", cleanup, CodeCloneFailed, "the clone did not produce a folder"
	}
	return real, cleanup, "", ""
}

func refSuffix(ref string) string {
	if ref == "" {
		return ""
	}
	return " @ " + ref
}

// RepoURL normalises owner/name or an https://github.com/ URL to a clone URL with no credentials.
func RepoURL(repo string) string {
	repo = strings.TrimSpace(repo)
	repo = strings.TrimPrefix(repo, "https://github.com/")
	repo = strings.TrimSuffix(strings.TrimSuffix(repo, "/"), ".git")
	return "https://github.com/" + repo + ".git"
}

func authHeaderValue(token string) string {
	return "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
}

// gitEnv is the whole environment git runs with: no user config, no credential helpers, no
// prompt. A token, if any, is passed as an extra HTTP header through GIT_CONFIG_* variables,
// scoped to github.com, so it is never an argument.
func gitEnv(home, token string) []string {
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	if token != "" {
		env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.https://github.com/.extraheader", "GIT_CONFIG_VALUE_0="+authHeaderValue(token))
	}
	return env
}

// DockerEnv is docker's environment: the user's own (docker needs HOME, DOCKER_HOST and friends
// to find the daemon), but no variable that looks like a credential is passed on. Exported so the
// run-time (validate/apprun) starts docker the same way.
func DockerEnv() []string { return buildEnv() }

// buildEnv is docker's environment: the user's own (docker needs HOME, DOCKER_HOST and friends to
// find the daemon), but no variable that looks like a credential is passed on to a build.
func buildEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		u := strings.ToUpper(k)
		if strings.Contains(u, "TOKEN") || strings.Contains(u, "SECRET") || strings.Contains(u, "PASSWORD") || strings.HasPrefix(u, "AWS_") || strings.Contains(u, "API_KEY") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

// resolveInside resolves rel under root on disk and refuses anything that ends up outside it,
// symlinks included. wantDir says whether rel must be a directory (the context) or a regular
// file (the Dockerfile).
func resolveInside(root, rel string, wantDir bool) (abs, code, detail string) {
	joined := filepath.Join(root, filepath.FromSlash(rel))
	real, err := filepath.EvalSymlinks(joined)
	if err != nil {
		return "", CodeDockerfileMissing, "was not found at " + rel
	}
	if real != root && !strings.HasPrefix(real, root+string(filepath.Separator)) {
		return "", CodePathEscape, "is outside the app's folder"
	}
	fi, err := os.Stat(real)
	if err != nil {
		return "", CodeDockerfileMissing, "was not found at " + rel
	}
	if wantDir && !fi.IsDir() {
		return "", CodeDockerfileMissing, rel + " is not a folder"
	}
	if !wantDir && !fi.Mode().IsRegular() {
		return "", CodeDockerfileMissing, rel + " is not a file"
	}
	return real, "", ""
}

// lineWriter turns streamed output into scrubbed lines.
type lineWriter struct {
	scrub  *applyerr.Scrubber
	tail   *tailBuffer
	onLine func(string)
	buf    bytes.Buffer
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf.Write(p)
	for {
		i := bytes.IndexByte(w.buf.Bytes(), '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(w.buf.Next(i+1)), "\r\n")
		w.line(line)
	}
	return len(p), nil
}

func (w *lineWriter) flush() {
	if w.buf.Len() > 0 {
		w.line(strings.TrimRight(w.buf.String(), "\r\n"))
		w.buf.Reset()
	}
}

func (w *lineWriter) line(raw string) {
	if strings.TrimSpace(raw) == "" {
		return
	}
	clean := w.scrub.Scrub(raw)
	w.tail.add(clean)
	if w.onLine != nil {
		w.onLine(clean)
	}
}

// tailBuffer keeps the last max lines.
type tailBuffer struct {
	max int
	l   []string
}

func (t *tailBuffer) add(s string) {
	t.l = append(t.l, s)
	if len(t.l) > t.max {
		t.l = t.l[len(t.l)-t.max:]
	}
}

func (t *tailBuffer) lines() []string { return append([]string(nil), t.l...) }
