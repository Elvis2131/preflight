//go:build !unix

package command

import "os/exec"

// killAll has nothing to add where there are no process groups: the tool itself is killed.
func killAll(*exec.Cmd) {}
