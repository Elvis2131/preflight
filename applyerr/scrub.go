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
	kind string
	re   *regexp.Regexp
	repl string
	// valueGroup is the submatch holding the secret itself when the pattern keeps a
	// label around it (0 = the whole match is the secret).
	valueGroup int
}{
	// PEM private keys, header to footer.
	{"private_key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`), redacted, 0},
	// AWS access key IDs (long-term and STS).
	{"aws_access_key", regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`), redacted, 0},
	// Labelled secrets: secret key, session token, password, generic token/secret. The label
	// may carry a prefix (master_password, db-password, api_token): PC-167 found that a
	// plain \b before the label word misses those, because "_" is a word character.
	{"", regexp.MustCompile(`(?i)\b((?:[a-z0-9]+[_-])*(?:aws_secret_access_key|secret_access_key|SecretAccessKey|aws_session_token|session_token|SessionToken|password|passwd|secret|token|api_key|apikey))(["']?\s*[:=]\s*["']?)([^\s"',}]+)`), "${1}${2}" + redacted, 3},
	// HTTP bearer tokens.
	{"bearer_token", regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+`), "Bearer " + redacted, 0},
	// Connection strings: the password in scheme://user:password@host (postgres, mysql, amqp,
	// redis, https with userinfo). The rest of the URL is kept; it is what the code is about.
	{"connection_string", regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^\s:/@"']+:)([^\s@/"']+)(@)`), "${1}" + redacted + "${3}", 2},
	// Tokens with a well-known prefix, found in source where no label names them (PC-170):
	// GitHub, Slack, Google API keys, sk-/nvapi- style API keys, and JSON web tokens.
	{"github_token", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{30,}\b`), redacted, 0},
	{"slack_token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`), redacted, 0},
	{"google_api_key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`), redacted, 0},
	{"api_key", regexp.MustCompile(`\b(?:sk|nvapi)-[A-Za-z0-9_-]{20,}`), redacted, 0},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\b`), redacted, 0},
}

// labelKind names what a labelled secret was, from its label, for redaction counts.
func labelKind(label string) string {
	l := strings.ToLower(label)
	switch {
	case strings.HasSuffix(l, "secret_access_key") || strings.HasSuffix(l, "secretaccesskey"):
		return "aws_secret_key"
	case strings.HasSuffix(l, "session_token") || strings.HasSuffix(l, "sessiontoken"):
		return "aws_session_token"
	case strings.HasSuffix(l, "password") || strings.HasSuffix(l, "passwd"):
		return "password"
	case strings.HasSuffix(l, "api_key") || strings.HasSuffix(l, "apikey"):
		return "api_key"
	case strings.HasSuffix(l, "secret"):
		return "secret"
	default:
		return "token"
	}
}

// Scrub returns s with known secret shapes and sensitive values replaced.
func (s *Scrubber) Scrub(in string) string {
	out, _ := s.ScrubCounted(in)
	return out
}

// ScrubCounted is Scrub that also reports how many secrets of each kind it removed.
// The counts never carry the values. Text already reading "[redacted]" is not
// counted again, so scrubbing scrubbed text reports nothing.
func (s *Scrubber) ScrubCounted(in string) (string, map[string]int) {
	counts := map[string]int{}
	for _, v := range s.values {
		if n := strings.Count(in, v); n > 0 {
			counts["sensitive_value"] += n
			in = strings.ReplaceAll(in, v, redacted)
		}
	}
	for _, p := range patterns {
		in = p.re.ReplaceAllStringFunc(in, func(m string) string {
			sub := p.re.FindStringSubmatch(m)
			if sub[p.valueGroup] == redacted {
				return m
			}
			kind := p.kind
			if kind == "" {
				kind = labelKind(sub[1])
			}
			counts[kind]++
			return p.re.ReplaceAllString(m, p.repl)
		})
	}
	return in, counts
}
