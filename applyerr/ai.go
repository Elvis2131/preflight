package applyerr

import (
	"sort"
	"strings"
)

// NeedsAI reports whether e should get an AI explanation (PC-167): only an error with no
// built-in explanation (PC-166) and none already attached. A recognised error is never
// sent to a model; the built-in text is authoritative for it.
func NeedsAI(e BoxError) bool {
	return e.Class == ClassUnknown && e.Explanation == "" && e.AIExplanation == "" && strings.TrimSpace(e.Raw) != ""
}

// WithAIExplanation returns e with the AI-written explanation attached. It is purely
// additive: NodeID, Address, Class, the built-in Explanation and the raw error are
// returned exactly as they were, so an AI explanation can follow the raw error and the
// highlighted box but never replace either (PC-167, I3). text is labelled by the caller.
func WithAIExplanation(e BoxError, text string) BoxError {
	e.AIExplanation = text
	return e
}

// ResourceConfig returns the generated HCL block for the resource at address
// ("aws_subnet.app"), searched across files in sorted file order, or "" if no such block
// exists. It is what an explanation may be built from: the generator's own output for
// that one resource, never the user's app code. Sensitive values must be scrubbed by the
// caller (the explainer scrubs again).
func ResourceConfig(files map[string][]byte, address string) string {
	typ, name, ok := strings.Cut(address, ".")
	if !ok || typ == "" || name == "" {
		return ""
	}
	header := `resource "` + typ + `" "` + name + `"`
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		src := string(files[n])
		i := strings.Index(src, header)
		if i < 0 {
			continue
		}
		open := strings.Index(src[i:], "{")
		if open < 0 {
			continue
		}
		depth, inString := 0, false
		for j := i + open; j < len(src); j++ {
			switch c := src[j]; {
			case c == '\\' && inString:
				j++
			case c == '"':
				inString = !inString
			case inString:
			case c == '{':
				depth++
			case c == '}':
				depth--
				if depth == 0 {
					return src[i : j+1]
				}
			}
		}
	}
	return ""
}
