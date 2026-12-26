//go:build unix

package command

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func init() { drain = 300 * time.Millisecond }

type tool func(ctx context.Context, dir string, env []string, name string, args ...string) (string, error)

func output(run func(context.Context, string, []string, *bytes.Buffer, string, ...string) error) tool {
	return func(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
		var out bytes.Buffer
		err := run(ctx, dir, env, &out, name, args...)
		return strings.TrimSpace(out.String()), err
	}
}

var (
	plain = output(func(ctx context.Context, dir string, env []string, out *bytes.Buffer, name string, args ...string) error {
		return Run(ctx, dir, env, out, out, name, args...)
	})
	atTerminal = output(func(ctx context.Context, dir string, env []string, out *bytes.Buffer, name string, args ...string) error {
		return RunAtTerminal(ctx, dir, env, out, out, name, args...)
	})
)

// child is a tool that waits for a child of its own, as git waits for the one that fetches.
const child = `sleep 60 & echo $!; wait`

func TestRun_StoppingAToolStopsWhatItStarted(t *testing.T) {
	for name, run := range map[string]tool{"Run": plain, "RunAtTerminal": atTerminal} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			start := time.Now()
			out, err := run(ctx, t.TempDir(), nil, "/bin/sh", "-c", child)
			if err == nil {
				t.Error("a tool that was stopped ended well")
			}
			if d := time.Since(start); d > drain+2*time.Second {
				t.Errorf("it came back after %s", d)
			}
			pid, perr := strconv.Atoi(out)
			if perr != nil {
				t.Fatalf("output %q", out)
			}
			if name == "RunAtTerminal" {
				_ = syscall.Kill(pid, syscall.SIGKILL) // it says that it leaves this one
				return
			}
			for end := time.Now().Add(2 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(end) {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					t.Fatal("what the tool started is still running")
				}
			}
		})
	}
}

func TestRun_WhatAToolLeavesRunningDoesNotMakeItAFailure(t *testing.T) {
	out, err := atTerminal(context.Background(), t.TempDir(), nil, "/bin/sh", "-c", "sleep 60 & echo $!")
	if err != nil {
		t.Errorf("the tool ended well, and Run says %v", err)
	}
	if pid, _ := strconv.Atoi(out); pid > 0 {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

func TestRun_PassesTheFolderTheEnvironmentAndTheExitStatus(t *testing.T) {
	dir, err := os.MkdirTemp("", "command")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if out, err := plain(context.Background(), dir, []string{"A=1"}, "/bin/sh", "-c", "echo $A; pwd -P; env | grep -c HOME; exit 3"); err == nil || !strings.HasPrefix(out, "1\n") || !strings.HasSuffix(out, "\n0") || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("%q, %v", out, err)
	}
}

func TestRemoval_HasTimeAlsoWhenNoneIsLeft(t *testing.T) {
	over, cancel := context.WithCancel(context.Background())
	cancel()
	short, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	for name, ctx := range map[string]context.Context{"over": over, "nearly over": short} {
		got, done := Removal(ctx)
		if end, ok := got.Deadline(); got.Err() != nil || !ok || time.Until(end) < removalTime/2 {
			t.Errorf("%s: %v", name, got)
		}
		done()
	}
	if got, done := Removal(context.Background()); got != context.Background() {
		t.Error("a context without an end was replaced")
	} else {
		done()
	}
}
