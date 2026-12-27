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
	// Only the calls that Floci 2.2.0 makes for a function: these it makes for services that are off here, or never.
	for path, method := range map[string]string{"/v1.44/events": "GET", "/v1.44/networks": "GET", "/v1.44/containers/x/stats": "GET", "/v1.44/build": "POST",
		"/v1.44/networks/create": "POST", "/v1.44/containers/x/attach": "POST", "/v1.44/containers/prune": "POST", "/v1.44/networks/x": "DELETE", "/v1.44/images/x": "DELETE"} {
		if filterAllows(t, filter, method, path) {
			t.Errorf("the filter lets %s %s through", method, path)
		}
	}
	for path, method := range map[string]string{"/_ping": "GET", "/v1.44/info": "GET", "/v1.44/images/sha256:ab/json": "GET", "/images/create": "POST", "/v1.44/containers/create": "POST",
		"/v1.44/containers/x/start": "POST", "/v1.44/containers/x/wait": "POST", "/v1.44/containers/x/logs": "GET", "/v1.44/containers/x/archive": "PUT", "/v1.44/containers/x": "DELETE"} {
		if !filterAllows(t, filter, method, path) {
			t.Errorf("the filter refuses %s %s, which Floci needs for a function", method, path)
		}
	}
	// The services that would start containers of their own. Some of them open a port to the whole network (Floci 2.2.0,
	// ContainerBuilder.withDynamicPort). A new Floci may have more of them.
	for _, off := range []string{"AMAZONMQ_MOCK: \"true", "ATHENA_MOCK: \"true", "DOCDB_MOCK: \"true", "EC2_MOCK: \"true", "ECS_MOCK: \"true", "EKS_MOCK: \"true",
		"KINESIS_ANALYTICS_MOCK: \"true", "MEMORYDB_MOCK: \"true", "MSK_MOCK: \"true", "MWAA_MOCK: \"true", "OPENSEARCH_MOCK: \"true", "RDS_MOCK: \"true",
		"TIMESTREAM_INFLUXDB_MOCK: \"true", "APPSYNC_ENABLED: \"false", "BATCH_ENABLED: \"false", "CODEARTIFACT_ENABLED: \"false", "CODEBUILD_ENABLED: \"false",
		"ECR_ENABLED: \"false", "NEPTUNE_ENABLED: \"false", "REDSHIFT_ENABLED: \"false", "SAGEMAKER_ENABLED: \"false", "UI_ENABLED: \"false",
		"VERIFIEDPERMISSIONS_ENABLED: \"false", "DUCK_URL: http://localhost:"} {
		if !strings.Contains(floci, "\n      FLOCI_SERVICES_"+off) {
			t.Errorf("FLOCI_SERVICES_%s is not set", strings.ReplaceAll(off, "\"", ""))
		}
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

// filterAllows says whether the filter of samples/floci passes a call on: "`^` and `$` are added automatically to the start and end of
// the pattern", around no group, so an alternative that stands outside one would open more (README of wollomatic/socket-proxy, 2026-12-27).
func filterAllows(t *testing.T, compose, method, path string) bool {
	t.Helper()
	for _, m := range regexp.MustCompile(`(?m)^ +- -allow`+method+`=(.*)$`).FindAllStringSubmatch(compose, -1) {
		if regexp.MustCompile("^" + m[1] + "$").MatchString(path) {
			return true
		}
	}
	return false
}
