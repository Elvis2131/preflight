package server

// The words of the local environment. The runner (P3) reports codes and what its tools wrote; this file
// says what a person reads: what happened, what to do, and what helps next. A tool's own text goes under
// "Details" (StepFailure.Raw) and is never a sentence of the page. The words for a missing value are data
// of the provider (providers/aws/localwords).

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"preflight/providers"
	awsprovider "preflight/providers/aws"
)

// What helps next after a failure. The panel makes it its main button.
const (
	NextRetry    = "retry"    // build again; nothing in the design has to change
	NextDesign   = "design"   // change the service the failure belongs to
	NextSettings = "settings" // change the Floci server in Settings
)

type failureWords struct{ Explanation, Fix, Next string }

// HelpLink is a page of the maker of a tool that is missing.
type HelpLink struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

var (
	getDocker   = &HelpLink{"Get Docker", "https://docs.docker.com/get-docker/"}
	getOpenTofu = &HelpLink{"Get OpenTofu", "https://opentofu.org/docs/intro/install/"}
)

const tryAgain = "press Build locally"

// runnerNotSet is a Preflight that was given no address of a runner. Starting a runner does not help it. To callers it is the
// same runner_unavailable; only the words differ.
const runnerNotSet = "runner_not_set"

// needWords are the words for something a build needs and this computer does not have. system is the
// runner's (Go's names); "" when it is not known.
func needWords(code, system string) (failureWords, *HelpLink) {
	desktop := system == "darwin" || system == "windows"
	switch code {
	case "docker_missing":
		if desktop {
			return failureWords{"Docker is not installed on this computer.", "Install Docker Desktop and open it. Wait until it says it is running, then " + tryAgain + ".", NextRetry}, getDocker
		}
		return failureWords{"Docker is not installed on this computer.", "Install Docker and start it, then " + tryAgain + ".", NextRetry}, getDocker
	case "docker_stopped":
		if desktop {
			return failureWords{"Docker is not running on this computer.", "Open Docker Desktop, wait until it says it is running, then " + tryAgain + ".", NextRetry}, nil
		}
		return failureWords{"Docker is not running on this computer.", "Start Docker, then " + tryAgain + ".", NextRetry}, nil
	case "docker_refused":
		if desktop {
			return failureWords{"Docker is running, but it refused Preflight.", "Open Docker Desktop and see whether it is paused or asks for something, then " + tryAgain + ".", NextRetry}, nil
		}
		return failureWords{"Docker is running, but it refused Preflight.", "Allow your user to use Docker, sign out and in again, then " + tryAgain + ".", NextRetry},
			&HelpLink{"How to allow it", "https://docs.docker.com/engine/install/linux-postinstall/"}
	case "docker_unclear":
		return failureWords{"Docker did not give an answer that Preflight understands.", "Open Docker and see whether it is running. The details are what it answered. Then " + tryAgain + ".", NextRetry}, nil
	case "docker_disk_full":
		return failureWords{"Docker has no disk space left.", "Remove images and containers you no longer use, or give Docker more space in its settings. Then " + tryAgain + ".", NextRetry},
			&HelpLink{"How to free space in Docker", "https://docs.docker.com/engine/manage-resources/pruning/"}
	case "docker_no_answer":
		return failureWords{"Docker does not answer. It may still be starting.", "Wait until Docker says it is running, then " + tryAgain + ".", NextRetry}, nil
	case "tofu_missing":
		return failureWords{"OpenTofu is not installed on this computer.", "Install OpenTofu, then " + tryAgain + ". If Preflight still does not find it, restart Preflight.", NextRetry}, getOpenTofu
	case "tofu_broken":
		return failureWords{"OpenTofu is on this computer, but it does not start.", "Install OpenTofu again, then " + tryAgain + ".", NextRetry}, getOpenTofu
	case "server_silent":
		return failureWords{"Nothing answers at the address of your Floci server.", "Start that server, or correct the address in Settings. Then " + tryAgain + ".", NextSettings}, nil
	case runnerNotSet:
		return failureWords{"This Preflight was started without the part that builds the local environment.", "Start the runner (go run ./cmd/runnerd in the Preflight folder). Then start Preflight again with the runner's address in PREFLIGHT_RUNNERD_URL. In Docker that address is http://host.docker.internal:8097; docs/DOCKER.md has the whole command.", NextRetry}, nil
	case "runner_unavailable":
		return failureWords{"The part of Preflight that builds the local environment is not running.", "Start the runner (go run ./cmd/runnerd in the Preflight folder), then " + tryAgain + ".", NextRetry}, nil
	}
	return failureWords{}, nil
}

// failureText is the table for what goes wrong during a build, by code or by code and kind.
var failureText = map[string]failureWords{
	"static_check_failed":    {"The design did not pass its checks.", "Correct it, then " + tryAgain + ".", NextDesign},
	"guard_refused":          {"Preflight stopped, because this build could have reached real AWS.", "Open Settings and check the address of your Floci server.", NextSettings},
	"guard_refused/identity": {"The server that Preflight was about to use is not the local AWS it works with.", "Open Settings and press Test connection. It says what answers at that address.", NextSettings},
	"guard_refused/endpoint": {"The address of your Floci server cannot be used.", "Open Settings and correct it. Preflight builds on a local server only, never on real AWS.", NextSettings},
	"guard_refused/credentials": {"Preflight stopped, because this build could have reached real AWS.",
		"This is a fault in Preflight, not in your design. The details say what it found.", NextRetry},
	"guard_refused/bundle": {"Preflight stopped, because this build could have reached real AWS.",
		"This is a fault in Preflight, not in your design. The details say what it found.", NextRetry},
	"floci_unavailable":         {"Preflight could not reach the local AWS.", "Check that Docker is running, then " + tryAgain + ".", NextRetry},
	"floci_unavailable/managed": {"The local AWS did not start.", "Press Build locally to try again. If it happens again, restart Docker.", NextRetry},
	"floci_unavailable/server":  {"Nothing answers at the address of your Floci server.", "Start that server, or correct the address in Settings. Then " + tryAgain + ".", NextSettings},
	"image_download_failed":     {"Docker could not download the local AWS.", "Check your internet connection, then " + tryAgain + ". It is downloaded only once.", NextRetry},
	"disk_full":                 {"This computer has no disk space left.", "Free some space, then " + tryAgain + ".", NextRetry},
	"init_failed": {"OpenTofu could not get ready.",
		"The first time, it downloads what it needs for AWS. Check your internet connection, then " + tryAgain + ".", NextRetry},
	"inputs_missing": {"A value is missing that the design does not have.", "Look at the details, complete the design, then " + tryAgain + ".", NextDesign},
	"apply_failed":   {"The local AWS did not create everything.", "Press Build locally to try again. The details say where it stopped.", NextRetry},
	"internal":       {"Preflight itself ran into a problem. Your design is not the cause.", "Press Build locally to try again.", NextRetry},
	"invalid_link":   {"The link to the app is not complete.", "Open its settings and check the folder, the Dockerfile and the build context.", NextDesign},
	"source_missing": {"The folder of the app was not found.", "Open its settings and correct the folder.", NextDesign},
	"token_missing": {"The token for the app's repository is not set.",
		"Set that variable where Preflight is started, restart Preflight, then " + tryAgain + ".", NextRetry},
	"clone_failed": {"The app's repository could not be fetched.",
		"Open its settings and check the repository and the branch. A private repository needs a token as well.", NextDesign},
	"path_escape":        {"The link points to something outside the app's folder.", "Open its settings and use a Dockerfile and a build context inside that folder.", NextDesign},
	"dockerfile_missing": {"The Dockerfile was not found.", "Open its settings and correct the Dockerfile and the build context.", NextDesign},
	// Docker answered before the build, and not when the build needed it. needWords has the words for now.
	"docker_unavailable": {"Docker was not running when the build needed it.", "Start Docker, then " + tryAgain + ".", NextRetry},
	"docker_stopped":     {"Docker was not running when the build needed it.", "Start Docker, then " + tryAgain + ".", NextRetry},
	"docker_missing":     {"Docker was not there when the build needed it.", "Install Docker and start it, then " + tryAgain + ".", NextRetry},
	"docker_refused":     {"Docker refused Preflight during the build.", "See whether Docker is paused or asks for something, then " + tryAgain + ".", NextRetry},
	"build_failed":       {"Docker could not build the app.", "The details are the end of the build log. Correct the app, then " + tryAgain + ".", NextRetry},
	"start_failed":       {"The app was built, but it did not start.", "Look at the details, correct the app, then " + tryAgain + ".", NextRetry},
	"function_failed": {"The app was built, but your Floci server could not set it up as a function.",
		"Press Build locally to try again. The details are what the server answered.", NextRetry},
}

// refusedByLocalAWS is an apply error without words of its own.
var refusedByLocalAWS = failureWords{"The local AWS did not accept it.", "Open its settings and check the values. The details are what the local AWS answered.", NextDesign}

// ownWords are the codes whose detail is a sentence of Preflight about this very case, and not a tool's
// text: it is the better explanation, and no detail.
var ownWords = map[string]bool{"source_missing": true, "token_missing": true, "dockerfile_missing": true}

// noDetail are the codes whose detail only says the same again.
var noDetail = map[string]bool{"clone_failed": true, "path_escape": true, "docker_unavailable": true, "build_failed": true}

// failureOf puts a runner's error into words.
func failureOf(e *LabEventError) StepFailure {
	var link *HelpLink
	w, known := failureText[e.Code+"/"+e.Kind]
	if !known {
		w, known = failureText[e.Code]
	}
	if !known {
		if w, link = needWords(e.Code, ""); w.Explanation == "" {
			w = failureText["internal"]
		}
	}
	f := StepFailure{Code: e.Code, Explanation: w.Explanation, Fix: w.Fix, Next: w.Next, Link: link, Raw: e.Output}
	switch {
	case ownWords[e.Code]:
		if e.Detail != "" {
			f.Explanation = sentence(e.Detail)
		}
	case f.Raw == "" && !noDetail[e.Code]:
		f.Raw = e.Detail
	}
	return f
}

// missingFailures says, for every service, what the build has no value for. The names of the variables
// are details.
func missingFailures(missing []LabMissingInput) []StepFailure {
	words := argumentWords()
	var out []StepFailure
	at := map[string]int{}
	for _, m := range missing {
		typ, _, _ := strings.Cut(m.Address, ".")
		w := words.Of(typ, m.Argument)
		i, seen := at[m.NodeID]
		if !seen {
			i = len(out)
			at[m.NodeID] = i
			out = append(out, StepFailure{NodeID: m.NodeID, Address: m.Address, Code: "inputs_missing", Next: NextDesign})
		}
		f := &out[i]
		f.Explanation, f.Fix = addSentence(f.Explanation, w.Missing), addSentence(f.Fix, w.Todo)
		f.Raw = strings.TrimPrefix(f.Raw+"\n"+m.Variable, "\n")
	}
	return out
}

// boxFailure puts one apply error into words. The provider's own explanations are two sentences: what
// happened, and what to do.
func boxFailure(nodeID, address, explanation, raw string) StepFailure {
	f := StepFailure{NodeID: nodeID, Address: address, Code: "apply_failed", Raw: raw,
		Explanation: refusedByLocalAWS.Explanation, Fix: refusedByLocalAWS.Fix, Next: refusedByLocalAWS.Next}
	if what, todo, two := strings.Cut(explanation, ". "); two {
		f.Explanation, f.Fix = what+".", todo
	} else if explanation != "" {
		f.Explanation, f.Fix = explanation, ""
	}
	return f
}

var argumentWords = sync.OnceValue(func() providers.ArgumentWords {
	w, err := awsprovider.LoadArgumentWords()
	if err != nil { // it is compiled in, and a test reads it
		w.Else = providers.ArgumentWord{Missing: "It needs a value that the design does not have.", Todo: "Open its settings and complete them."}
	}
	return w
})

func addSentence(text, more string) string {
	if strings.Contains(text, more) {
		return text
	}
	return strings.TrimSpace(text + " " + more)
}

// sentence starts with a capital and ends with a full stop.
func sentence(s string) string {
	if s = strings.TrimSpace(s); s == "" {
		return ""
	}
	first, size := utf8.DecodeRuneInString(s)
	if s = string(unicode.ToUpper(first)) + s[size:]; !strings.ContainsAny(s[len(s)-1:], ".!?") {
		s += "."
	}
	return s
}

// LocalNeed is one thing a build needs from this computer and does not find, in words.
type LocalNeed struct {
	Code string `json:"code"`
	What string `json:"what"`
	Todo string `json:"todo"`
	// Next is what helps: NextRetry once it is there, or NextSettings.
	Next    string    `json:"next"`
	Link    *HelpLink `json:"link,omitempty"`
	Details string    `json:"details,omitempty"` // the tool's own text
}

// localNeed puts a runner's need into words. A code nobody wrote words for is left out: the build itself
// then says what is wrong.
func localNeed(n runnerNeed, system string) (LocalNeed, bool) {
	w, link := needWords(n.Code, system)
	if w.Explanation == "" {
		return LocalNeed{}, false
	}
	if n.ForApps {
		w.Explanation += " The app that is linked to a service needs it."
	}
	return LocalNeed{Code: n.Code, What: w.Explanation, Todo: w.Fix, Next: w.Next, Link: link, Details: n.Output}, true
}

// needsText is the same for a caller that only reads one message.
func needsText(needs []LocalNeed) string {
	var parts []string
	for _, n := range needs {
		parts = append(parts, n.What+" "+n.Todo)
	}
	return cmp.Or(strings.Join(slices.Compact(parts), " "), "This computer is not ready for a local build.")
}
