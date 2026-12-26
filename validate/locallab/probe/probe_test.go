package probe_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"preflight/providers"
	awsprovider "preflight/providers/aws"
	azureprovider "preflight/providers/azure"
	"preflight/validate"
	"preflight/validate/locallab"
	"preflight/validate/locallab/probe"
)

const coveragePath = "coverage.json"

func registries(t *testing.T) (aws, azure providers.Registry) {
	t.Helper()
	aws, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	azure, err = azureprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	return aws, azure
}

func nodeMappings(r providers.Registry) map[string]providers.ResourceMapping {
	out := map[string]providers.ResourceMapping{}
	for k, m := range r {
		if !m.IsEdgeMapping() {
			out[k] = m
		}
	}
	return out
}

// companions are the types the generator writes beside a service. They are no service on the canvas, so the registry has no
// mapping for them, and what is recorded for them is used by nobody but the next run of the probes.
var companions = []string{"aws_iam_instance_profile", "aws_lambda_event_source_mapping", "aws_lambda_permission", "aws_lb_listener", "aws_lb_target_group", "aws_lb_target_group_attachment", "aws_rds_cluster_instance"}

// The registry's local_coverage is exactly what the probes last observed: no service is
// claimed beyond a recorded observation, and no observation is left unused.
func TestRegistryLocalCoverageEqualsRecordedObservations(t *testing.T) {
	cov, err := probe.Load(coveragePath)
	if err != nil {
		t.Fatal(err)
	}
	aws, _ := registries(t)
	nodes := nodeMappings(aws)
	for rt, m := range nodes {
		obs, ok := cov.Services[rt]
		if m.LocalCoverageUnprobed != "" {
			if ok {
				t.Errorf("%s says no probe has seen it, but the probe recorded %q: write that as its local_coverage", rt, obs.Level)
			}
			continue
		}
		if !ok {
			t.Errorf("%s has local_coverage %q but no recorded probe observation", rt, m.LocalCoverage)
			continue
		}
		if obs.Level != m.LocalCoverage {
			t.Errorf("%s: registry says %q, the probe recorded %q (%s)", rt, m.LocalCoverage, obs.Level, obs.Evidence)
		}
	}
	for rt := range cov.Services {
		if _, ok := nodes[rt]; !ok && !slices.Contains(companions, rt) {
			t.Errorf("coverage.json records %s, which is not an AWS node mapping in the registry", rt)
		}
	}
}

// Every AWS node mapping has a probe, unless it says that nothing was observed, and no probe names an unknown service.
func TestEveryRegistryServiceHasExactlyOneProbe(t *testing.T) {
	aws, _ := registries(t)
	seen := map[string]string{}
	for _, p := range probe.All() {
		for _, rt := range p.ResourceTypes {
			if prev, dup := seen[rt]; dup {
				t.Errorf("%s is covered by both the %s and %s probes", rt, prev, p.Name)
			}
			seen[rt] = p.Name
		}
	}
	for rt, m := range nodeMappings(aws) {
		if _, ok := seen[rt]; !ok && m.LocalCoverageUnprobed == "" {
			t.Errorf("registry service %s has no probe; add one to probe.All() before claiming any local coverage", rt)
		}
	}
	for rt, name := range seen {
		if _, ok := aws[rt]; !ok && !slices.Contains(companions, rt) {
			t.Errorf("probe %s names %s, which is not in the AWS registry", name, rt)
		}
	}
}

// Floci is an AWS emulator: every Azure service is not_emulated, by construction.
func TestAzureServicesAreNotEmulated(t *testing.T) {
	_, azure := registries(t)
	for rt, m := range nodeMappings(azure) {
		if m.LocalCoverage != providers.LocalNotEmulated {
			t.Errorf("%s has local_coverage %q; Floci emulates AWS only", rt, m.LocalCoverage)
		}
	}
}

// The recorded observations belong to the pinned Floci. When the pin changes, this fails
// until the probes are re-run and the coverage diff reviewed.
func TestRecordedCoverageIsForThePinnedFloci(t *testing.T) {
	cov, err := probe.Load(coveragePath)
	if err != nil {
		t.Fatal(err)
	}
	if cov.FlociImage != validate.FlociImage() {
		t.Fatalf("coverage.json was recorded for %q but validate/floci.ref pins %q.\n"+
			"Re-run the probes and review the coverage diff:\n  PREFLIGHT_LOCALLAB_LIVE=1 PREFLIGHT_PROBE_UPDATE=1 go test ./validate/locallab/probe -run TestProbe_Live -v\n"+
			"then update providers/*/*.yaml local_coverage to match.", cov.FlociImage, validate.FlociImage())
	}
}

// api_only and not_emulated never allow a live pass or fail; only real_backend does.
func TestWeakCoverageNeverAllowsALiveVerdict(t *testing.T) {
	aws, azure := registries(t)
	var weak, strong int
	for _, reg := range []providers.Registry{aws, azure} {
		for rt, m := range nodeMappings(reg) {
			got := reg.AllowsLiveVerdict(rt)
			if want := m.LocalCoverage == providers.LocalRealBackend; got != want {
				t.Errorf("%s (%s): AllowsLiveVerdict = %v, want %v", rt, m.LocalCoverage, got, want)
			}
			if got {
				strong++
			} else {
				weak++
			}
		}
	}
	if weak == 0 || strong == 0 {
		t.Errorf("the registry has %d weak and %d strong services; the test is vacuous unless both exist", weak, strong)
	}
	if aws.AllowsLiveVerdict("aws_not_a_service") {
		t.Error("an unknown resource type was allowed a live verdict")
	}
	if aws.AllowsLiveVerdict("aws_route_table_association") {
		t.Error("an edge mapping was allowed a live verdict")
	}
}

func TestDiffNamesLevelChangesAndRegressions(t *testing.T) {
	before := probe.Coverage{FlociImage: "f:1", Services: map[string]probe.Observation{
		"a": {Level: providers.LocalRealBackend, Evidence: "x"}, "b": {Level: providers.LocalAPIOnly, Evidence: "y"}, "gone": {Level: providers.LocalAPIOnly},
	}}
	after := probe.Coverage{FlociImage: "f:2", Services: map[string]probe.Observation{
		"a": {Level: providers.LocalAPIOnly, Evidence: "x2"}, "b": {Level: providers.LocalAPIOnly, Evidence: "y2"}, "new": {Level: providers.LocalRealBackend, Evidence: "z"},
	}}
	var lines []string
	for _, ch := range probe.Diff(before, after) {
		lines = append(lines, ch.String())
	}
	got := strings.Join(lines, "\n")
	for _, want := range []string{"(floci image)", "~ a: real_backend -> api_only", "evidence changed", "+ new: real_backend", "- gone: was api_only"} {
		if !strings.Contains(got, want) {
			t.Errorf("diff lacks %q:\n%s", want, got)
		}
	}
	if len(probe.Diff(before, before)) != 0 {
		t.Error("identical coverage produced a diff")
	}
}

// liveFloci starts the pinned Floci exactly as the lab does, or takes the one that is named, and skips without the opt-in.
func liveFloci(t *testing.T) (string, func(context.Context, string) error) {
	t.Helper()
	if os.Getenv("PREFLIGHT_LOCALLAB_LIVE") == "" {
		t.Skip("PREFLIGHT_LOCALLAB_LIVE not set")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not on PATH")
	}
	endpoint, container := os.Getenv("PREFLIGHT_PROBE_ENDPOINT"), os.Getenv("PREFLIGHT_PROBE_CONTAINER")
	if endpoint == "" {
		container = fmt.Sprintf("preflight-probe-%d", time.Now().UnixNano())
		port := 45000 + int(time.Now().UnixNano()%1000)
		if out, err := exec.Command("docker", locallab.FlociRunArgs(container, port, validate.FlociImage())...).CombinedOutput(); err != nil {
			t.Fatalf("start Floci: %v\n%s", err, out)
		}
		t.Cleanup(func() { exec.Command("docker", "rm", "-f", container).Run() })
		endpoint = fmt.Sprintf("http://127.0.0.1:%d", port)
		waitHealthy(t, endpoint)
	}
	var execFn func(context.Context, string) error
	if container != "" {
		execFn = func(ctx context.Context, script string) error {
			return exec.CommandContext(ctx, "docker", "run", "--rm", "--network", "container:"+container, "ubuntu:24.04", "bash", "-c", script).Run()
		}
	}
	return endpoint, execFn
}

// Live: start the pinned Floci exactly as the lab does and run every probe. Opt-in.
// PREFLIGHT_PROBE_ENDPOINT / PREFLIGHT_PROBE_CONTAINER point at a Floci you already run
// (a development shortcut); PREFLIGHT_PROBE_UPDATE=1 rewrites coverage.json.
func TestProbe_Live(t *testing.T) {
	endpoint, execFn := liveFloci(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	got := probe.Coverage{FlociImage: validate.FlociImage(), Lab: probe.LabConfig{DockerSocket: false}, Services: probe.RunAll(ctx, probe.NewClient(endpoint, execFn), probe.All())}

	var incomplete []string
	for rt, o := range got.Services {
		t.Logf("%-36s %-12s %s", rt, o.Level, o.Evidence)
		if strings.Contains(o.Evidence, "did not complete") {
			incomplete = append(incomplete, rt+": "+o.Evidence)
		}
	}
	sort.Strings(incomplete)
	if len(incomplete) > 0 {
		t.Fatalf("probes did not complete (a probe bug is never recorded as coverage):\n%s", strings.Join(incomplete, "\n"))
	}

	want, loadErr := probe.Load(coveragePath)
	changes := probe.Diff(want, got)
	for _, ch := range changes {
		t.Log("coverage diff: " + ch.String())
	}
	if os.Getenv("PREFLIGHT_PROBE_UPDATE") != "" {
		b, err := probe.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(".", coveragePath), b, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("rewrote %s (%d changes); update providers/*/*.yaml local_coverage to match", coveragePath, len(changes))
		return
	}
	if loadErr != nil {
		t.Fatalf("no recorded coverage to compare with: %v", loadErr)
	}
	if len(changes) > 0 {
		t.Fatalf("observed coverage differs from coverage.json (%d changes, listed above). If Floci or the lab changed on purpose, re-run with PREFLIGHT_PROBE_UPDATE=1 and review.", len(changes))
	}
}

func waitHealthy(t *testing.T, endpoint string) {
	t.Helper()
	for i := 0; i < 60; i++ {
		out, err := exec.Command("curl", "-sf", endpoint+"/_floci/health").Output()
		var v map[string]any
		if err == nil && json.Unmarshal(out, &v) == nil {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatal("Floci did not become healthy")
}
