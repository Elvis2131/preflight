package codeprivacy

import (
	"errors"
	"unicode/utf8"

	"preflight/applyerr"
)

// ErrScrubFailed means a snippet could not be shown to be free of secrets. The caller
// must send nothing and record a SentRun with CodeScrubberFailed.
var ErrScrubFailed = errors.New("secret scrubbing failed")

// Scrub removes secrets from one snippet before it may be sent, reusing the apply-output
// scrubber (NFR-18) so both paths recognise the same secret shapes. It fails closed:
// with no scrubber, on text that is not valid UTF-8 (the patterns cannot be trusted to
// see through it), or if a second pass over the result still finds a secret.
func Scrub(s *applyerr.Scrubber, content string) (string, map[string]int, error) {
	if s == nil {
		return "", nil, ErrScrubFailed
	}
	if !utf8.ValidString(content) {
		return "", nil, ErrScrubFailed
	}
	out, counts := s.ScrubCounted(content)
	if _, again := s.ScrubCounted(out); len(again) > 0 {
		return "", nil, ErrScrubFailed
	}
	if len(counts) == 0 {
		counts = nil
	}
	return out, counts, nil
}
