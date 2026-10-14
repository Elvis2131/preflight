package core

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// App-link validation (PC-168). Everything here is about shape: whether a folder or repo
// really exists is the builder's call (validate/appbuild), at build time. What is checked here
// is that nothing in a design can be a credential, a shell injection or a path out of the
// source root, and that no message ever repeats a value it rejected (the value might BE the
// credential).

// Rules for ValidateCanvasAppLinks, in PlacementViolation.Rule.
const (
	AppLinkNode     = "APPLINK-NODE"     // only compute and container boxes can carry an app
	AppLinkSource   = "APPLINK-SOURCE"   // the source is missing or malformed
	AppLinkPath     = "APPLINK-PATH"     // dockerfile / context / folder path is unsafe
	AppLinkSecret   = "APPLINK-SECRET"   // a value looks like a credential
	AppLinkTokenEnv = "APPLINK-TOKENENV" // token_env is not an environment variable name
	AppLinkEnvMap   = "APPLINK-ENVMAP"   // env_map renames something it may not
)

var (
	appLinkEnvName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	appLinkRepo    = regexp.MustCompile(`^(https://github\.com/)?[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+?(\.git)?/?$`)
	// appLinkRef is a git branch or tag name: no leading dash (so it can never read as a flag),
	// no whitespace or shell-significant characters.
	appLinkRef = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]*$`)
	// Credential shapes, kept in step with the canvas UI (canvas/src/appLink.ts) and the
	// scrubber (applyerr), which core may not import.
	appLinkMapKey  = regexp.MustCompile(`^PREFLIGHT_[A-Z0-9_]+$`)
	appLinkMapName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	appLinkSecrets = []*regexp.Regexp{
		regexp.MustCompile(`ghp_[A-Za-z0-9]{10,}`), regexp.MustCompile(`github_pat_[A-Za-z0-9_]{10,}`),
		regexp.MustCompile(`gh[ousr]_[A-Za-z0-9]{10,}`), regexp.MustCompile(`//[^/\s@]+:[^/\s@]+@`),
		regexp.MustCompile(`//[^/\s@]{20,}@`), regexp.MustCompile(`AKIA[A-Z0-9]{16}`),
		regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]{10,}`),
	}
)

func appLinkLooksSecret(s string) bool {
	for _, re := range appLinkSecrets {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

// SafeRelPath reports why p cannot be used as a path inside the source root, or "". It is the
// same rule the builder applies again when it resolves the path on disk.
func SafeRelPath(p string) string {
	switch {
	case p == "":
		return "is empty"
	case strings.ContainsAny(p, "\x00\r\n"):
		return "contains a control character"
	case strings.Contains(p, "\\"):
		return "must use forward slashes"
	case strings.HasPrefix(p, "/") || (len(p) > 1 && p[1] == ':'):
		return "must be relative to the source root, not absolute"
	case strings.HasPrefix(p, "-"):
		return "must not start with a dash"
	}
	c := path.Clean(p)
	if c == ".." || strings.HasPrefix(c, "../") {
		return "must stay inside the source root"
	}
	return ""
}

// ValidateCanvasAppLinks returns every problem with the app links in doc, sorted by node then
// rule, or nil. No message contains a rejected value.
func ValidateCanvasAppLinks(doc CanvasDocument) []PlacementViolation {
	var out []PlacementViolation
	for _, n := range doc.Nodes {
		l := n.AppLink
		if l == nil {
			continue
		}
		add := func(rule, msg string) {
			out = append(out, PlacementViolation{Rule: rule, ResourceID: n.ID, Message: msg, Source: "well-formedness"})
		}
		if n.Type != NodeTypeCompute && n.Type != NodeTypeContainerWorkload {
			add(AppLinkNode, fmt.Sprintf("a %s box cannot run an app; link a compute or container box", n.Type))
			continue
		}
		switch l.Source.Kind {
		case "local":
			if strings.TrimSpace(l.Source.Path) == "" {
				add(AppLinkSource, "the local folder is empty")
			} else if appLinkLooksSecret(l.Source.Path) {
				add(AppLinkSecret, "the folder looks like a credential, not a path")
			} else if strings.ContainsAny(l.Source.Path, "\x00\r\n") {
				add(AppLinkPath, "the folder contains a control character")
			}
			if l.Source.Repo != "" || l.Source.Ref != "" || l.Source.TokenEnv != "" {
				add(AppLinkSource, "a local source cannot also carry a repo, ref or token variable")
			}
		case "github":
			switch repo := strings.TrimSpace(l.Source.Repo); {
			case repo == "":
				add(AppLinkSource, "the GitHub repository is empty")
			case appLinkLooksSecret(repo):
				add(AppLinkSecret, "the repository looks like it carries a credential; private repos use an environment variable name instead")
			case !appLinkRepo.MatchString(repo):
				add(AppLinkSource, "the repository must be owner/name or an https://github.com/ URL")
			}
			if l.Source.Ref != "" {
				if appLinkLooksSecret(l.Source.Ref) {
					add(AppLinkSecret, "the ref looks like a credential")
				} else if !appLinkRef.MatchString(l.Source.Ref) || strings.Contains(l.Source.Ref, "..") {
					add(AppLinkSource, "the ref is not a valid branch or tag name")
				}
			}
			if l.Source.TokenEnv != "" {
				if appLinkLooksSecret(l.Source.TokenEnv) {
					add(AppLinkSecret, "token_env looks like a token; give the NAME of the environment variable that holds it")
				} else if !appLinkEnvName.MatchString(l.Source.TokenEnv) {
					add(AppLinkTokenEnv, "token_env must be an environment variable name such as GITHUB_TOKEN")
				}
			}
			if l.Source.Path != "" {
				add(AppLinkSource, "a GitHub source cannot also carry a local folder")
			}
		default:
			add(AppLinkSource, `the source kind must be "local" or "github"`)
		}
		if len(l.EnvMap) > 0 {
			keys := make([]string, 0, len(l.EnvMap))
			for k := range l.EnvMap {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			seen := map[string]bool{}
			for _, k := range keys {
				v := l.EnvMap[k]
				switch {
				case !appLinkMapKey.MatchString(k):
					add(AppLinkEnvMap, "env_map keys must be Preflight variable names such as PREFLIGHT_QUEUE_JOBS_URL")
				case appLinkLooksSecret(v) || appLinkLooksSecret(k):
					add(AppLinkSecret, "an env_map entry looks like a credential; env_map holds variable names only")
				case !appLinkMapName.MatchString(v):
					add(AppLinkEnvMap, "env_map values must be environment variable names such as JOBS_QUEUE_URL")
				case ReservedEnvName(v):
					add(AppLinkEnvMap, "env_map cannot rename onto a name Preflight reserves (AWS_*, PREFLIGHT_*, PATH, HOME, LD_*, DYLD_*)")
				case seen[v]:
					add(AppLinkEnvMap, "two env_map entries rename onto the same name")
				}
				seen[v] = true
			}
		}
		if r := SafeRelPath(l.Dockerfile); r != "" {
			add(AppLinkPath, "the Dockerfile path "+r)
		}
		if l.Context != "" {
			if r := SafeRelPath(l.Context); r != "" {
				add(AppLinkPath, "the build context "+r)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ResourceID != out[j].ResourceID {
			return out[i].ResourceID < out[j].ResourceID
		}
		return out[i].Rule < out[j].Rule
	})
	return out
}

// ReservedEnvName reports whether an app's own variable name is one Preflight (or the
// platform) owns: the AWS_* set carrying the local endpoint and dummy credentials, anything
// starting PREFLIGHT_, and the variables that change how a process loads or finds things.
func ReservedEnvName(n string) bool {
	u := strings.ToUpper(n)
	return strings.HasPrefix(u, "AWS_") || strings.HasPrefix(u, "PREFLIGHT_") || strings.HasPrefix(u, "LD_") ||
		strings.HasPrefix(u, "DYLD_") || u == "PATH" || u == "HOME" || u == "SHELL" || u == "USER"
}
