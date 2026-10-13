package applyerr

import (
	"regexp"
	"sort"
	"strings"
)

const redacted = "[redacted]"

// Scrubber removes secrets from apply output before it is shown or logged (NFR-18).
type Scrubber struct {
	values []string
}

// NewScrubber returns a scrubber that also removes each given sensitive value verbatim.
func NewScrubber(sensitive []string) *Scrubber {
	var vs []string
	for _, v := range sensitive {
		if v != "" {
			vs = append(vs, v)
		}
	}
	// Longest first, so a value that contains another is removed whole.
	sort.Slice(vs, func(i, j int) bool { return len(vs[i]) > len(vs[j]) })
	return &Scrubber{values: vs}
}

var patterns = []struct {
	re   *regexp.Regexp
	repl string
}{
	// AWS access key IDs (long-term and STS).
	{regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`), redacted},
	// Labelled secrets: secret key, session token, password, generic token/secret.
	{regexp.MustCompile(`(?i)\b(aws_secret_access_key|secret_access_key|SecretAccessKey|aws_session_token|session_token|SessionToken|password|passwd|secret|token|api_key|apikey)(["']?\s*[:=]\s*["']?)[^\s"',}]+`), "${1}${2}" + redacted},
	// HTTP bearer tokens.
	{regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+`), "Bearer " + redacted},
}

// Scrub returns s with known secret shapes and sensitive values replaced.
func (s *Scrubber) Scrub(in string) string {
	for _, v := range s.values {
		in = strings.ReplaceAll(in, v, redacted)
	}
	for _, p := range patterns {
		in = p.re.ReplaceAllString(in, p.repl)
	}
	return in
}
