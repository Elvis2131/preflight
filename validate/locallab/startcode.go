package locallab

import (
	"context"
	"io"
	"sort"
	"strings"
)

// startFloci starts the container. A runner that was killed leaves its containers behind, and the next one counts its builds
// from 1 again, so the name can still be taken by a container of an earlier life of this lab: that one goes first.
func (l *Lab) startFloci(ctx context.Context, name string, port int) error {
	run := func() error {
		return l.Runner.Run(ctx, "", nil, io.Discard, "docker", FlociRunArgs(name, port, l.FlociImage)...)
	}
	err := run()
	if err != nil && strings.Contains(stderrOf(err), "is already in use by container") {
		_ = l.Runner.Run(ctx, "", nil, io.Discard, "docker", "rm", "-f", "-v", name)
		err = run()
	}
	return err
}

// startCode is why `docker run` did not start Floci: docker itself, its image, the disk, or the
// container. The words are docker's own.
func startCode(err error) string {
	if code := DockerProblem(err); code != "" {
		return code
	}
	text := strings.ToLower(stderrOf(err))
	switch {
	case diskFull(err):
		return CodeDockerDiskFull
	// Docker says that it has no such image, and then why it could not fetch it.
	case strings.Contains(text, "unable to find image") && strings.Contains(text, "error response from daemon"):
		return CodeImageDownload
	}
	return CodeFlociUnavailable
}

func diskFull(err error) bool {
	return strings.Contains(strings.ToLower(stderrOf(err)), "no space left on device")
}

// missingInputs links every input without a value to its canvas node. An input of a resource that the
// generator wrote next to a node's own (a security group's rule, a route table's association) belongs
// to that node: the companion's name starts with the node's resource name.
func missingInputs(missing []FilledInput, addresses map[string]string) []MissingInput {
	nodes := make([]string, 0, len(addresses))
	for id := range addresses {
		nodes = append(nodes, id)
	}
	sort.Strings(nodes)
	out := make([]MissingInput, 0, len(missing))
	for _, m := range missing {
		in := MissingInput{Variable: m.Variable, Address: m.Address, NodeID: m.NodeID, Argument: m.Argument}
		if in.NodeID == "" {
			longest := 0
			for _, id := range nodes {
				typ, name, _ := strings.Cut(addresses[id], ".")
				_, rest, found := strings.Cut(m.Variable, "_"+name+"_")
				if found && strings.HasPrefix(m.Variable, typ) && len(name) > longest {
					longest, in.NodeID, in.Address, in.Argument = len(name), id, addresses[id], rest
				}
			}
		}
		out = append(out, in)
	}
	return out
}
