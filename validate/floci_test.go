package validate

import (
	"os"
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

// samples/floci is a Floci of the person's own that may use Docker. Preflight refuses another version than the pinned one, and what
// keeps Docker's door narrow is a few lines that are easily lost: no socket for Floci, no folder of the computer, no open port.
func TestSampleFloci_SameVersionAndNarrow(t *testing.T) {
	raw, err := os.ReadFile("../samples/floci/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	compose := string(raw)
	if !strings.Contains(compose, "image: "+FlociImage()+"\n") {
		t.Errorf("samples/floci/compose.yaml does not run %s", FlociImage())
	}
	filter, floci, ok := strings.Cut(compose, "\n  floci:\n")
	if !ok {
		t.Fatal("no service floci")
	}
	if strings.Contains(floci, "docker.sock") || !strings.Contains(floci, "tcp://docker-filter:2375") {
		t.Error("Floci has to reach Docker through the filter, never through the socket")
	}
	if !strings.Contains(filter, "-allowbindmountfrom=/none") || !strings.Contains(filter, "-allowfrom=floci\n") {
		t.Error("the filter has to refuse folders of the computer, and callers other than Floci")
	}
	if strings.Contains(filter, "ports:") || !strings.Contains(compose, "    internal: true") {
		t.Error("the filter must not be reachable from outside its network")
	}
	if strings.Contains(compose, "privileged") {
		t.Error("nothing here runs with full rights")
	}
	for _, m := range regexp.MustCompile(`ports: \["([^"]*)"`).FindAllStringSubmatch(floci, -1) {
		if !strings.HasPrefix(m[1], "127.0.0.1:") {
			t.Errorf("port %s is open to more than this computer", m[1])
		}
	}
	if images := regexp.MustCompile(`(?m)^ +image: (.*)$`).FindAllStringSubmatch(compose, -1); len(images) != 3 {
		t.Errorf("%d images, want 3", len(images))
	} else {
		for _, m := range images {
			if !regexp.MustCompile(`:\d+\.\d+\.\d+@sha256:[0-9a-f]{64}$`).MatchString(m[1]) {
				t.Errorf("%s is not pinned", m[1])
			}
		}
	}
}
