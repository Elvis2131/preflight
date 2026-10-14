package exportgate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidRemote_OnlyAddressesTheProductPushesTo_AndNeverOnesCarryingCredentials(t *testing.T) {
	for _, ok := range []string{"https://github.com/owner/repo.git", "ssh://git@github.com/owner/repo.git", "git@github.com:owner/repo.git"} {
		if why := ValidRemote(ok, false); why != "" {
			t.Errorf("%s refused: %s", ok, why)
		}
	}
	for name, bad := range map[string]string{
		"a token in the address": "https://x:ghp_abc123@github.com/o/r.git",
		"a username in https":    "https://alice@github.com/o/r.git",
		"a password over ssh":    "ssh://alice:secret@host/o/r.git",
		"a remote helper":        "ext::sh -c 'echo pwned'",
		"an option":              "--upload-pack=evil",
		"a local path":           "/tmp/some/repo",
		"a file URL":             "file:///tmp/repo",
		"plain http":             "http://example.com/o/r.git",
		"a space":                "https://github.com/o/r .git",
		"empty":                  "",
	} {
		if ValidRemote(bad, false) == "" {
			t.Errorf("%s was accepted", name)
		}
	}
	if ValidRemote("/tmp/some/repo", true) != "" || ValidRemote("file:///tmp/repo", true) != "" {
		t.Error("local remotes should be allowed only when the flag is on")
	}
}

func TestValidBranch(t *testing.T) {
	for _, ok := range []string{"preflight-export", "feature/infra-1", "export_2026.10"} {
		if ValidBranch(ok) != "" {
			t.Errorf("%s refused", ok)
		}
	}
	for _, bad := range []string{"", "-delete", "a..b", "x.lock", "a b", "/abs", "end/", "a//b", "bad;rm"} {
		if ValidBranch(bad) == "" {
			t.Errorf("%q accepted", bad)
		}
	}
}

func gitAvailable(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
}

func TestPush_CommitsToANewBranchOfARemote_AndRefusesAnExistingOne(t *testing.T) {
	gitAvailable(t)
	remote := filepath.Join(t.TempDir(), "remote.git")
	if out, err := exec.Command("git", "init", "--bare", "--quiet", remote).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	home := t.TempDir()
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}
	files := map[string][]byte{"main.tf": []byte("resource {}\n"), "tests/design.tftest.hcl": []byte("run {}\n")}
	o := PushOptions{Env: env, AllowFileRemotes: true}
	if err := Push(context.Background(), files, remote, "preflight-export", "Export", o); err != nil {
		t.Fatalf("push: %v", err)
	}
	out, err := exec.Command("git", "--git-dir", remote, "ls-tree", "-r", "--name-only", "preflight-export").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "tests/design.tftest.hcl") || !strings.Contains(string(out), "main.tf") {
		t.Fatalf("the branch holds: %v %s", err, out)
	}
	// A second push to the same branch name must not overwrite it.
	err = Push(context.Background(), files, remote, "preflight-export", "Export", o)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("a second push: %v", err)
	}
	// Another new branch is fine.
	if err := Push(context.Background(), files, remote, "preflight-export-2", "Export", o); err != nil {
		t.Errorf("second branch: %v", err)
	}
}

func TestPush_ARefusedAddressRunsNoGitAtAll(t *testing.T) {
	fr := &fakeRunner{}
	err := Push(context.Background(), export(), "https://x:tok@github.com/o/r.git", "b", "", PushOptions{Runner: fr})
	if err == nil || len(fr.calls) != 0 {
		t.Errorf("err=%v git calls=%d", err, len(fr.calls))
	}
	err = Push(context.Background(), map[string][]byte{"../x": []byte("x")}, "https://github.com/o/r.git", "b", "", PushOptions{Runner: fr})
	if err == nil || len(fr.calls) != 0 {
		t.Errorf("a path-escaping file: err=%v calls=%d", err, len(fr.calls))
	}
}

func TestPush_NeverPromptsAndNeverPutsCredentialsInTheCommands(t *testing.T) {
	fr := &fakeRunner{}
	_ = Push(context.Background(), export(), "https://github.com/o/r.git", "b", "", PushOptions{Runner: fr, Env: []string{"PATH=/bin", "HOME=/home/me"}})
	if len(fr.calls) == 0 {
		t.Fatal("git never ran")
	}
	for _, c := range fr.calls {
		if !strings.Contains(c, "GIT_TERMINAL_PROMPT=0") {
			t.Errorf("git could prompt: %s", c)
		}
		if strings.Contains(c, "@github.com") || strings.Contains(c, "password") {
			t.Errorf("credentials in a command: %s", c)
		}
	}
}
