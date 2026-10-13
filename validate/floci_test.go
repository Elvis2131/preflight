package validate

import (
	"regexp"
	"strings"
	"testing"
)

// ADR-007 §1: the Floci image is pinned by exact tag and digest, never `latest`. This
// guards floci.ref itself; CI's "start pinned floci" step proves the pin actually runs.
func TestFlociImage_PinnedByTagAndDigest(t *testing.T) {
	ref := FlociImage()
	pinned := regexp.MustCompile(`^floci/floci:(\d+\.\d+\.\d+)@sha256:[0-9a-f]{64}$`)
	if !pinned.MatchString(ref) {
		t.Fatalf("floci.ref = %q; want floci/floci:<semver>@sha256:<64 hex>", ref)
	}
	if strings.Contains(ref, "latest") || strings.Contains(ref, "nightly") {
		t.Fatalf("floci.ref = %q; a moving tag is not a pin", ref)
	}
}

// Negative control: the pattern above must reject the refs it exists to keep out.
func TestFlociImage_PatternRejectsUnpinned(t *testing.T) {
	pinned := regexp.MustCompile(`^floci/floci:(\d+\.\d+\.\d+)@sha256:[0-9a-f]{64}$`)
	for _, bad := range []string{
		"floci/floci:latest",
		"floci/floci:2.2.0",
		"floci/floci@sha256:e97cd0c1dc2aa14e7697fb5ef5018404c4d6345169dbd276315f0bed2c7b0520",
		"floci/floci:nightly@sha256:e97cd0c1dc2aa14e7697fb5ef5018404c4d6345169dbd276315f0bed2c7b0520",
	} {
		if pinned.MatchString(bad) {
			t.Errorf("pattern accepted unpinned ref %q", bad)
		}
	}
}
