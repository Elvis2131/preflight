package exportgate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"preflight/applyerr"
	"preflight/validate/command"
)

// PushOptions configures Push.
type PushOptions struct {
	// Runner runs git; nil means the real one.
	Runner Runner
	// Env is the environment git runs with. It is the PERSON's own (their credential helper, ssh
	// agent, git config): that is how the push is authorised, and nothing is stored or logged. Nil
	// means this process's environment.
	Env []string
	// AllowFileRemotes permits file:// and local-path remotes. Off in the product; tests turn it on.
	AllowFileRemotes bool
}

var (
	branchRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,98}$`)
	scpRe    = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9.-]+:[A-Za-z0-9._/~-]+$`)
)

// ValidRemote reports why a repository address may not be pushed to, or "". Credentials in the
// address are refused: the person's own git setup authorises the push, and an address with a
// password in it would end up in a process list, a shell history and a config file.
func ValidRemote(repo string, allowFile bool) string {
	repo = strings.TrimSpace(repo)
	switch {
	case repo == "" || len(repo) > 300:
		return "give the address of the repository to push to"
	case strings.HasPrefix(repo, "-") || strings.ContainsAny(repo, " \t\r\n\x00"):
		return "that is not a repository address"
	case strings.Contains(strings.ToLower(repo), "::"):
		return "that kind of address (a git remote helper) is not allowed"
	}
	if scpRe.MatchString(repo) {
		return ""
	}
	u, err := url.Parse(repo)
	if err != nil || u.Scheme == "" {
		if allowFile && filepath.IsAbs(repo) {
			return ""
		}
		return "use an https:// or ssh:// address, or git@host:owner/repo"
	}
	switch u.Scheme {
	case "https", "ssh":
		if u.User != nil {
			if _, hasPw := u.User.Password(); hasPw || u.Scheme == "https" {
				return "remove the username and password from the address; Preflight uses your own git credentials"
			}
		}
		if u.Host == "" {
			return "the address has no host"
		}
		return ""
	case "file":
		if allowFile {
			return ""
		}
	}
	return "use an https:// or ssh:// address, or git@host:owner/repo"
}

// ValidBranch reports why a branch name may not be used, or "".
func ValidBranch(b string) string {
	if !branchRe.MatchString(b) || strings.Contains(b, "..") || strings.HasSuffix(b, "/") || strings.HasSuffix(b, ".lock") || strings.Contains(b, "//") {
		return "use letters, digits and . _ - / in the branch name"
	}
	return ""
}

// gitRunner runs git with the person's own credentials, so ssh may ask for a passphrase in the terminal of the runner.
type gitRunner struct{}

func (gitRunner) Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	return command.RunAtTerminal(ctx, dir, env, out, out, name, args...)
}

// Push commits files to a NEW branch of repo and pushes it, with the person's own git credentials.
// It refuses to touch a branch that already exists.
func Push(ctx context.Context, files map[string][]byte, repo, branch, message string, o PushOptions) error {
	if why := ValidRemote(repo, o.AllowFileRemotes); why != "" {
		return errors.New(why)
	}
	if why := ValidBranch(branch); why != "" {
		return errors.New(why)
	}
	for name := range files {
		if !allowedFile(name) {
			return fmt.Errorf("%q is not a usable file name", name)
		}
	}
	if o.Runner == nil {
		o.Runner = gitRunner{}
	}
	if strings.TrimSpace(message) == "" {
		message = "Infrastructure exported from Preflight"
	}
	dir, err := os.MkdirTemp("", "preflight-push-*")
	if err != nil {
		return errors.New("could not create a working directory")
	}
	defer os.RemoveAll(dir)
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil || os.WriteFile(p, data, 0o644) != nil {
			return errors.New("could not write the files")
		}
	}
	env := o.Env
	if env == nil {
		env = os.Environ()
	}
	env = append(append([]string(nil), env...), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=true", "SSH_ASKPASS=true", "GIT_CONFIG_NOSYSTEM=0")
	git := func(args ...string) (string, error) {
		var out bytes.Buffer
		cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		err := o.Runner.Run(cctx, dir, env, &out, "git", args...)
		return applyerr.NewScrubber(nil).Scrub(strings.TrimSpace(out.String())), err
	}
	fail := func(what, out string) error {
		if len(out) > 400 {
			out = out[len(out)-400:]
		}
		return fmt.Errorf("%s failed: %s", what, out)
	}
	if out, err := git("init", "--quiet"); err != nil {
		return fail("git init", out)
	}
	if out, err := git("checkout", "--quiet", "-b", branch); err != nil {
		return fail("creating the branch", out)
	}
	// The person's identity if they have one; otherwise a neutral one, so the commit can be made.
	if out, _ := git("config", "user.email"); out == "" {
		env = append(env, "GIT_AUTHOR_NAME=Preflight", "GIT_AUTHOR_EMAIL=preflight@localhost", "GIT_COMMITTER_NAME=Preflight", "GIT_COMMITTER_EMAIL=preflight@localhost")
	}
	if out, err := git("add", "-A"); err != nil {
		return fail("git add", out)
	}
	if out, err := git("commit", "--quiet", "-m", message); err != nil {
		return fail("git commit", out)
	}
	if out, err := git("remote", "add", "origin", strings.TrimSpace(repo)); err != nil {
		return fail("git remote", out)
	}
	// A new branch only: if the remote already has this one, stop.
	if _, err := git("ls-remote", "--exit-code", "--heads", "origin", branch); err == nil {
		return fmt.Errorf("the branch %q already exists in that repository; choose a new branch name", branch)
	}
	if out, err := git("push", "--quiet", "--set-upstream", "origin", branch); err != nil {
		return fail("git push", out)
	}
	return nil
}
