// Package command runs the external tools of P3 (docker, git, OpenTofu), so that a tool that is stopped is really over.
//
// A tool starts others: git fetches through git-remote-https, OpenTofu works through its providers. Killing the tool alone
// leaves those running, and whoever reads their output waits for them for as long as a connection hangs.
package command

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"time"
)

// drain is how long Run waits, once the tool has ended, for output of what it left running.
var drain = 3 * time.Second

// Run runs one tool with exactly env. When ctx ends, the tool and everything it started are killed, and Run returns.
func Run(ctx context.Context, dir string, env []string, stdout, stderr io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	killAll(cmd)
	return run(cmd, dir, env, stdout, stderr)
}

// RunAtTerminal is Run for a tool that may ask the person something in the terminal, as ssh asks for the passphrase of a key.
// Only a process of the terminal's own group can do that, so when ctx ends what the tool started is not killed. Run returns all the same.
func RunAtTerminal(ctx context.Context, dir string, env []string, stdout, stderr io.Writer, name string, args ...string) error {
	return run(exec.CommandContext(ctx, name, args...), dir, env, stdout, stderr)
}

func run(cmd *exec.Cmd, dir string, env []string, stdout, stderr io.Writer) error {
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = dir, env, stdout, stderr, drain
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) { // the tool itself ended well; ssh can leave a shared connection open behind it
		return nil
	}
	return err
}
