package exportgate

// What a person reads about a check: its name, and when it did not pass, one sentence on what happened and one on what to do.
// What the tool itself wrote is kept apart (Step.Output).

import (
	"cmp"
	"regexp"
	"strings"

	"preflight/validate/locallab"
)

func stepLabel(tool, id string) string {
	return tool + ": " + map[string]string{"fmt": "layout of the files", "init": "download of the AWS provider", "validate": "the code is valid", "test": "the tests of the code"}[id]
}

const (
	lintLabel  = "Common mistakes (tflint)"
	applyLabel = "A build in a local AWS (Floci)"

	tryAgain = "Make sure that this computer is online, then check again."
)

func notInstalled(tool string) string {
	return tool + " is not installed on this computer. The repository has a GitHub workflow that runs this check."
}

// failure says what a failed step means. id is fmt, init, validate, test, tflint or apply, and part the name the person gave
// to the part of the design that the tool names, or "" when it names none.
func failure(tool, id, part string) (what, todo string) {
	if id == "init" {
		return tool + " could not download the AWS provider, which the other checks need.", tryAgain
	}
	of := ""
	if part != "" {
		of = " for " + part
	}
	what = map[string]string{
		"fmt":      "The files are not laid out the way " + tool + " writes them.",
		"validate": tool + " does not accept the code" + of + ".",
		"test":     "The code" + of + " did not pass its own tests in " + tool + ".",
		"tflint":   "tflint found a mistake in the code" + of + ".",
		"apply":    "The local AWS refused the code" + of + ".",
	}[id]
	if part == "" {
		return what, "The fault is in the code that Preflight writes, not in your design. The details say what has to be repaired."
	}
	return what, "Open the settings of " + part + " and look at what is filled in. If that is right, the fault is in the code that Preflight writes, not in your design."
}

var addressInText = regexp.MustCompile(`\b(aws_[a-z0-9_]+)\.([A-Za-z0-9_-]+)`)

// partNamed is the label of the first part of the design that a tool names. A resource written beside a part has the part's
// name at the start of its own.
func (o Options) partNamed(output string) string {
	for _, m := range addressInText.FindAllStringSubmatch(output, -1) {
		best, id := "", ""
		for node, addr := range o.Addresses {
			_, name, _ := strings.Cut(addr, ".")
			switch {
			case addr == m[0]:
				return o.label(node)
			case (m[2] == name || strings.HasPrefix(m[2], name+"_")) && (len(name) > len(best) || len(name) == len(best) && node < id):
				best, id = name, node
			}
		}
		if id != "" {
			return o.label(id)
		}
	}
	return ""
}

func (o Options) label(node string) string {
	return strings.Join(strings.Fields(o.Labels[node]), " ")
}

// notBuilt says why there was no build in a local AWS. raw is what the lab reported.
func notBuilt(code, raw string) string {
	switch cmp.Or(locallab.DockerProblemIn(raw), code) {
	case locallab.CodeDockerMissing:
		return "Docker is not installed on this computer, and the local AWS runs in it."
	case locallab.CodeDockerStopped:
		return "Docker is not running on this computer, and the local AWS runs in it. Start Docker and check again."
	case locallab.CodeDockerRefused:
		return "Docker is running on this computer, and it refused Preflight. The local AWS runs in Docker."
	case locallab.CodeImageDownload:
		return "Docker could not download the image of the local AWS. " + tryAgain
	case locallab.CodeDiskFull:
		return "This computer has no disk space left for a build."
	case locallab.CodeDockerDiskFull:
		return "Docker has no disk space left for a build. Remove images and containers you no longer use, or give Docker more space in its settings."
	case locallab.CodeTofuMissing:
		return "OpenTofu is not installed on this computer, and Preflight builds with it."
	case locallab.CodeInputsMissing:
		return "Preflight has no value to try out for something the design leaves open."
	case locallab.CodeGuardRefused:
		return "The local AWS named in the settings is not one that Preflight can safely build in."
	case locallab.CodeFlociUnavailable:
		return "The local AWS did not start or did not answer."
	}
	return "The build did not get to an end."
}

// leftOut is what a build in a local AWS went on without: the sentences for a person, an empty line, and what the local AWS
// answered.
func leftOut(parts []locallab.LeftOut) string {
	said := []string{"The code was built in a local AWS, but not all of it."}
	var answers []string
	for _, p := range parts {
		said = append(said, p.Message)
		if p.Detail != "" {
			answers = append(answers, p.Detail)
		}
	}
	return strings.Join(said, " ") + "\n\n" + strings.Join(answers, "\n\n")
}
