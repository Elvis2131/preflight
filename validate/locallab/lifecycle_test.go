package locallab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/generate"
	"preflight/golden/templates"
	awsprovider "preflight/providers/aws"
	"preflight/validate"
	"preflight/validate/plugincache"
)

// fakeRunner records every command and answers tofu with canned output.
type fakeRunner struct {
	mu       sync.Mutex
	calls    [][]string
	envs     map[string][]string // tofu subcommand -> env it ran with
	applyOut string
	applyErr error
}

func (f *fakeRunner) Run(_ context.Context, _ string, env []string, stdout io.Writer, name string, args ...string) error {
	f.mu.Lock()
	f.calls = append(f.calls, append([]string{name}, args...))
	if name == "tofu" {
		if f.envs == nil {
			f.envs = map[string][]string{}
		}
		f.envs[args[0]] = env
	}
	f.mu.Unlock()
	if name != "tofu" {
		return nil
	}
	switch args[0] {
	case "version":
		io.WriteString(stdout, `{"terraform_version":"1.13.1"}`)
	case "apply":
		io.WriteString(stdout, f.applyOut)
		return f.applyErr
	case "output":
		io.WriteString(stdout, `{"bucket":{"sensitive":false,"type":"string","value":"assets"}}`)
	}
	return nil
}

func (f *fakeRunner) ran(sub string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c[0] == "tofu" && len(c) > 1 && c[1] == sub {
			return true
		}
	}
	return false
}

func (f *fakeRunner) tofuCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c[0] == "tofu" {
			n++
		}
	}
	return n
}

// fakeFloci answers as the given Floci version and account on a loopback port.
func fakeFloci(t *testing.T, version, account string) int {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_floci/health" {
			fmt.Fprintf(w, `{"version":%q}`, version)
			return
		}
		fmt.Fprintf(w, `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>%s</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`, account)
	}))
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	p, _ := strconv.Atoi(port)
	return p
}

const s3Bundle = `provider "aws" {
  region = "us-east-1"
}

resource "aws_s3_bucket" "assets" {
  bucket = "assets"
}

output "bucket" {
  value = aws_s3_bucket.assets.bucket
}
`

const applyOK = `{"type":"version","terraform":"1.13.1"}
{"type":"apply_start","hook":{"resource":{"addr":"aws_s3_bucket.assets","resource_type":"aws_s3_bucket"}}}
{"type":"apply_complete","hook":{"resource":{"addr":"aws_s3_bucket.assets","resource_type":"aws_s3_bucket"}}}
`

func newTestLab(t *testing.T, r *fakeRunner, port int) (*Lab, *[]Event) {
	var events []Event
	l := NewLab("run-1", func(e Event) { events = append(events, e) })
	l.Runner, l.Port, l.StartTimeout = r, port, 5*time.Second
	return l, &events
}

func testBundle(src string) generate.Bundle {
	return generate.Bundle{
		Files:     map[string][]byte{"main.tf": []byte(src)},
		Addresses: map[string]string{"node-assets": "aws_s3_bucket.assets"},
	}
}

func phases(events []Event) []string {
	var out []string
	for _, e := range events {
		out = append(out, string(e.Phase))
	}
	return out
}

func assertSeq(t *testing.T, events []Event) {
	t.Helper()
	for i, e := range events {
		if e.Seq != i+1 {
			t.Fatalf("event %d has seq %d; want %d (no gaps, no reordering)", i, e.Seq, i+1)
		}
		if e.RunID != "run-1" || e.At.IsZero() || e.Message == "" {
			t.Fatalf("event %d is missing runId/at/message: %+v", i, e)
		}
	}
}

// The happy path, end to end: events in order, seq contiguous, resource events linked to
// the canvas node, and Down removes the container it started.
func TestLab_UpDown_EventOrder(t *testing.T) {
	r := &fakeRunner{applyOut: applyOK}
	l, events := newTestLab(t, r, fakeFloci(t, validate.FlociVersion(), FlociAccount))

	res, err := l.Up(context.Background(), testBundle(s3Bundle))
	if err != nil {
		t.Fatalf("Up: %v", err)
	}
	if err := l.Down(context.Background()); err != nil {
		t.Fatalf("Down: %v", err)
	}
	got := strings.Join(phases(*events), ",")
	want := "preflight,preflight,preflight,preflight,applying,applying,applying,applied,tearing_down,torn_down"
	if got != want {
		t.Fatalf("phases:\n got %s\nwant %s", got, want)
	}
	assertSeq(t, *events)
	created := (*events)[6]
	if created.Resource != "aws_s3_bucket.assets" || created.NodeID != "node-assets" || created.Service != "aws_s3_bucket" {
		t.Errorf("resource event = %+v; want address, node and service set", created)
	}
	if res.TofuVersion != "1.13.1" || res.FlociVersion != validate.FlociVersion() || string(res.Outputs["bucket"]) != `"assets"` {
		t.Errorf("result = %+v", res)
	}
	if r.ran("destroy") {
		t.Error("Down ran tofu destroy on a container that is removed with everything in it")
	}
	var removed bool
	for _, c := range r.calls {
		if c[0] == "docker" && c[1] == "rm" && c[len(c)-1] == ContainerName("run-1") {
			removed = true
		}
	}
	if !removed {
		t.Error("Down did not remove the Floci container")
	}
	// A second Down is a no-op, not a second teardown.
	n := len(*events)
	if err := l.Down(context.Background()); err != nil || len(*events) != n {
		t.Errorf("second Down: err=%v, events %d -> %d", err, n, len(*events))
	}
}

// Floci is published on loopback only, never on every interface.
func TestLab_FlociBoundToLoopback(t *testing.T) {
	r := &fakeRunner{applyOut: applyOK}
	l, _ := newTestLab(t, r, fakeFloci(t, validate.FlociVersion(), FlociAccount))
	if _, err := l.Up(context.Background(), testBundle(s3Bundle)); err != nil {
		t.Fatal(err)
	}
	defer l.Down(context.Background())
	run := r.calls[0]
	if run[0] != "docker" || run[1] != "run" {
		t.Fatalf("first command = %v; want docker run", run)
	}
	joined := strings.Join(run, " ")
	if !strings.Contains(joined, "-p 127.0.0.1:") || !strings.HasSuffix(joined, validate.FlociImage()) {
		t.Errorf("docker run = %q; want a 127.0.0.1-only publish of the pinned image", joined)
	}
	// Without these, Floci asks for a Docker it does not have, for 15 seconds each time: at its start, and for every VPC,
	// instance and database.
	for _, setting := range []string{"-e FLOCI_SERVICES_ECS_MOCK=true", "-e FLOCI_SERVICES_EC2_MOCK=true", "-e FLOCI_SERVICES_RDS_MOCK=true", "-e FLOCI_SERVICES_EKS_MOCK=true"} {
		if !strings.Contains(joined, setting) {
			t.Errorf("docker run = %q; want %s", joined, setting)
		}
	}
}

// Every tofu command gets the guard's environment, never the parent's.
func TestLab_TofuNeverSeesParentCredentials(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIAPLANTEDREALKEY00")
	t.Setenv("AWS_PROFILE", "prod-admin")
	r := &fakeRunner{applyOut: applyOK}
	port := fakeFloci(t, validate.FlociVersion(), FlociAccount)
	l, _ := newTestLab(t, r, port)
	l.ExternalEndpoint = "http://127.0.0.1:" + strconv.Itoa(port) // only there is tofu destroy needed
	if _, err := l.Up(context.Background(), testBundle(s3Bundle)); err != nil {
		t.Fatal(err)
	}
	l.Down(context.Background())
	for sub, env := range r.envs {
		if err := CheckEnv(env); err != nil {
			t.Errorf("tofu %s ran with an env the guard refuses: %v", sub, err)
		}
		if strings.Contains(strings.Join(env, "\n"), "AKIAPLANTED") {
			t.Errorf("tofu %s inherited the parent's access key", sub)
		}
	}
}

// The shared plugin folder is the one variable that Preflight adds, to init only: for the design and for
// the stand-ins. The parent's own setting never gets through.
func TestLab_OnlyInitGetsThePluginFolder_AndItIsPreflightsOwn(t *testing.T) {
	t.Setenv(plugincache.EnvVar, "/planted/plugins")
	r := &fakeRunner{applyOut: applyOK}
	port := fakeFloci(t, validate.FlociVersion(), FlociAccount)
	l, _ := newTestLab(t, r, port)
	l.ExternalEndpoint = "http://127.0.0.1:" + strconv.Itoa(port) // only there is tofu destroy needed
	l.PluginCache = filepath.Join(t.TempDir(), "plugins")
	if _, err := l.Up(context.Background(), testBundle(s3Bundle)); err != nil {
		t.Fatal(err)
	}
	l.Down(context.Background())
	for _, sub := range []string{"version", "init", "apply", "output", "destroy"} {
		env, ok := r.envs[sub]
		if !ok {
			t.Fatalf("tofu %s did not run", sub)
		}
		want := Env("us-east-1")
		if sub == "init" {
			want = append(want, plugincache.EnvVar+"="+l.PluginCache)
		}
		if !slices.Equal(env, want) {
			t.Errorf("tofu %s ran with %v; want %v", sub, env, want)
		}
	}
}

// Tests that replace the runner must never reach the cache of the person who runs them.
func TestLab_TheUsersOwnPluginFolderIsForTheRealRunnerOnly(t *testing.T) {
	fake, real := &Lab{Runner: &fakeRunner{}}, &Lab{}
	fake.defaults()
	real.defaults()
	if fake.PluginCache != "" || real.PluginCache != plugincache.DefaultDir() {
		t.Errorf("fake %q, real %q", fake.PluginCache, real.PluginCache)
	}
}

// A guard refusal is a failed guard_refused event before any applying event, and no
// tofu command runs at all. Covers the identity layer (wrong Floci, real account) and
// the bundle layer (an aliased provider).
func TestLab_GuardRefusalStopsBeforeTofu(t *testing.T) {
	aliased := s3Bundle + "\nprovider \"aws\" {\n  alias  = \"prod\"\n  region = \"us-east-1\"\n}\n"
	cases := []struct {
		name, version, account, src string
	}{
		{"wrong floci version", "9.9.9", FlociAccount, s3Bundle},
		{"real account", validate.FlociVersion(), "123456789012", s3Bundle},
		{"aliased provider", validate.FlociVersion(), FlociAccount, aliased},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := &fakeRunner{applyOut: applyOK}
			l, events := newTestLab(t, r, fakeFloci(t, c.version, c.account))
			_, err := l.Up(context.Background(), testBundle(c.src))
			if !IsGuardRefusal(err) {
				t.Fatalf("Up = %v; want a guard refusal", err)
			}
			if n := r.tofuCalls(); n != 0 {
				t.Fatalf("%d tofu commands ran after a guard refusal", n)
			}
			last := (*events)[len(*events)-1]
			if last.Phase != PhaseFailed || last.Error == nil || last.Error.Code != CodeGuardRefused {
				t.Fatalf("last event = %+v; want failed/guard_refused", last)
			}
			for _, e := range *events {
				if e.Phase == PhaseApplying {
					t.Fatal("an applying event was emitted despite the refusal")
				}
			}
			if err := l.Down(context.Background()); err != nil {
				t.Fatalf("Down after refusal: %v", err)
			}
			if r.ran("destroy") {
				t.Error("Down ran tofu destroy although nothing was applied")
			}
			assertSeq(t, *events)
		})
	}
}

// An apply error is a failed apply_failed event carrying per-box errors linked to the
// canvas node, and Down still removes everything.
func TestLab_ApplyFailureCarriesBoxErrors(t *testing.T) {
	r := &fakeRunner{
		applyOut: applyOK[:strings.Index(applyOK, "{\"type\":\"apply_complete")] +
			`{"type":"diagnostic","diagnostic":{"severity":"error","summary":"creating S3 Bucket (assets): BucketAlreadyExists","detail":"","address":"aws_s3_bucket.assets"}}` + "\n",
		applyErr: fmt.Errorf("exit status 1"),
	}
	l, events := newTestLab(t, r, fakeFloci(t, validate.FlociVersion(), FlociAccount))
	if _, err := l.Up(context.Background(), testBundle(s3Bundle)); err == nil {
		t.Fatal("Up succeeded despite a failed apply")
	}
	last := (*events)[len(*events)-1]
	if last.Phase != PhaseFailed || last.Error.Code != CodeApplyFailed {
		t.Fatalf("last event = %+v; want failed/apply_failed", last)
	}
	if len(last.BoxErrors) != 1 || last.BoxErrors[0].NodeID != "node-assets" || last.NodeID != "node-assets" {
		t.Fatalf("box errors = %+v; want one, linked to node-assets", last.BoxErrors)
	}
	l.Down(context.Background())
	if last := r.calls[len(r.calls)-1]; !slices.Equal(last, []string{"docker", "rm", "-f", "-v", ContainerName("run-1")}) {
		t.Errorf("last command = %v; Down did not remove the container after a partial apply", last)
	}
	if p := phases(*events); p[len(p)-1] != string(PhaseTornDown) {
		t.Errorf("phases %v do not end torn_down", p)
	}
	assertSeq(t, *events)
}

// An apply that stops without an error of its own still says what the tool wrote.
func TestLab_ApplyThatDiesCarriesTheToolsWords(t *testing.T) {
	r := &fakeRunner{applyErr: &CommandError{Name: "tofu apply", Err: errors.New("exit status 1"), Stderr: "Error acquiring the state lock"}}
	l, events := newTestLab(t, r, fakeFloci(t, validate.FlociVersion(), FlociAccount))
	if _, err := l.Up(context.Background(), testBundle(s3Bundle)); err == nil {
		t.Fatal("Up succeeded despite a failed apply")
	}
	last := (*events)[len(*events)-1]
	if last.Error == nil || last.Error.Code != CodeApplyFailed || !strings.Contains(last.Error.Output, "state lock") {
		t.Errorf("last event = %+v; want apply_failed with the tool's own words", last)
	}
	l.Down(context.Background())
}

// Floci that never becomes healthy is floci_unavailable, and the guard never runs.
func TestLab_FlociNeverHealthy(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close() // nothing listening
	r := &fakeRunner{}
	l, events := newTestLab(t, r, port)
	l.StartTimeout = time.Second
	if _, err := l.Up(context.Background(), testBundle(s3Bundle)); err == nil {
		t.Fatal("Up succeeded with no Floci")
	}
	last := (*events)[len(*events)-1]
	if last.Error == nil || last.Error.Code != CodeFlociUnavailable {
		t.Fatalf("last event = %+v; want floci_unavailable", last)
	}
	l.Down(context.Background())
}

// Bundle file names come from the generator, but a path in one must never escape the
// working directory.
func TestLab_RefusesPathInBundleFileName(t *testing.T) {
	r := &fakeRunner{}
	l, _ := newTestLab(t, r, 1)
	b := generate.Bundle{Files: map[string][]byte{"../escape.tf": []byte("")}}
	if _, err := l.Up(context.Background(), b); err == nil {
		t.Fatal("Up accepted a bundle file name with a path")
	}
	l.Down(context.Background())
	if len(r.calls) != 0 {
		t.Errorf("commands ran for a refused bundle: %v", r.calls)
	}
}

// The event JSON uses the field names the canvas wires against.
func TestEvent_JSONFieldNames(t *testing.T) {
	b, _ := json.Marshal(Event{RunID: "r", Seq: 1, Phase: PhaseFailed, Resource: "a.b", NodeID: "n", Service: "s", Message: "m",
		Error: &EventError{Code: CodeGuardRefused, Resource: "a.b", Detail: "d"}})
	for _, k := range []string{`"runId"`, `"seq"`, `"at"`, `"phase"`, `"service"`, `"resource"`, `"nodeId"`, `"message"`, `"error"`, `"code"`, `"detail"`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("event JSON %s lacks %s", b, k)
		}
	}
}

// Live: the whole lifecycle against the real pinned Floci and a real OpenTofu. Opt-in
// (PREFLIGHT_LOCALLAB_LIVE=1) because tofu init downloads the aws provider.
func TestLab_Live(t *testing.T) {
	if os.Getenv("PREFLIGHT_LOCALLAB_LIVE") == "" {
		t.Skip("PREFLIGHT_LOCALLAB_LIVE not set")
	}
	for _, bin := range []string{"docker", "tofu"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not on PATH")
		}
	}
	var events []Event
	l := NewLab("live-"+strconv.FormatInt(time.Now().UnixNano(), 36), func(e Event) {
		events = append(events, e)
		t.Logf("%d %-12s %-28s %s", e.Seq, e.Phase, e.Resource, e.Message)
	})
	l.Runner = ExecRunner{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	t.Cleanup(func() { l.Down(context.Background()) })

	res, err := l.Up(ctx, testBundle(s3Bundle))
	if err != nil {
		t.Fatalf("Up: %v (last event %+v)", err, events[len(events)-1])
	}
	t.Logf("floci %s, tofu %s, endpoint %s", res.FlociVersion, res.TofuVersion, res.Endpoint)
	if string(res.Outputs["bucket"]) != `"assets"` {
		t.Errorf("outputs = %s", res.Outputs)
	}
	if err := l.Down(ctx); err != nil {
		t.Fatalf("Down: %v", err)
	}
	assertSeqLive(t, events)
	if p := phases(events); p[len(p)-1] != string(PhaseTornDown) {
		t.Errorf("phases %v do not end torn_down", p)
	}
	if out, _ := exec.Command("docker", "ps", "-aq", "--filter", "name="+ContainerName(l.RunID)).Output(); len(strings.TrimSpace(string(out))) > 0 {
		t.Errorf("container %s still exists after Down", ContainerName(l.RunID))
	}
}

func assertSeqLive(t *testing.T, events []Event) {
	t.Helper()
	for i, e := range events {
		if e.Seq != i+1 {
			t.Fatalf("event %d has seq %d", i, e.Seq)
		}
	}
}

// The static checks are the first gate: when they fail, no container is started, no
// bundle is written and no tofu command runs.
func TestLab_StaticCheckBlocksEverything(t *testing.T) {
	r := &fakeRunner{applyOut: applyOK}
	l, events := newTestLab(t, r, fakeFloci(t, validate.FlociVersion(), FlociAccount))
	l.StaticCheck = func(context.Context) error { return fmt.Errorf("2 hard requirements unsatisfied") }

	if _, err := l.Up(context.Background(), testBundle(s3Bundle)); err == nil {
		t.Fatal("Up succeeded although the static checks failed")
	}
	if len(r.calls) != 0 {
		t.Errorf("commands ran after a failed static check: %v", r.calls)
	}
	last := (*events)[len(*events)-1]
	if last.Phase != PhaseFailed || last.Error == nil || last.Error.Code != CodeStaticCheckFailed ||
		!strings.Contains(last.Error.Detail, "2 hard requirements unsatisfied") {
		t.Errorf("last event = %+v; want failed/static_check_failed carrying the reason", last)
	}
	for _, e := range *events {
		if e.Phase == PhaseApplying {
			t.Errorf("applying event emitted after a failed static check: %+v", e)
		}
	}
}

// A passing static check changes nothing about the run.
func TestLab_StaticCheckPassesThrough(t *testing.T) {
	r := &fakeRunner{applyOut: applyOK}
	l, _ := newTestLab(t, r, fakeFloci(t, validate.FlociVersion(), FlociAccount))
	called := false
	l.StaticCheck = func(context.Context) error { called = true; return nil }
	if _, err := l.Up(context.Background(), testBundle(s3Bundle)); err != nil {
		t.Fatalf("Up: %v", err)
	}
	if !called || !r.ran("apply") {
		t.Errorf("static check called=%v, apply ran=%v", called, r.ran("apply"))
	}
}

// Resource counts and timings come from OpenTofu's own -json stream, never invented.
func TestLab_ApplyEventsCarryCountsAndTimings(t *testing.T) {
	out := `{"type":"planned_change","change":{"action":"create","resource":{"addr":"aws_s3_bucket.a"}}}
{"type":"planned_change","change":{"action":"create","resource":{"addr":"aws_s3_bucket.b"}}}
{"type":"planned_change","change":{"action":"noop","resource":{"addr":"aws_s3_bucket.c"}}}
{"type":"apply_start","hook":{"resource":{"addr":"aws_s3_bucket.a","resource_type":"aws_s3_bucket"}}}
{"type":"apply_complete","hook":{"resource":{"addr":"aws_s3_bucket.a","resource_type":"aws_s3_bucket"},"elapsed_seconds":1.5}}
{"type":"apply_start","hook":{"resource":{"addr":"aws_s3_bucket.b","resource_type":"aws_s3_bucket"}}}
{"type":"apply_complete","hook":{"resource":{"addr":"aws_s3_bucket.b","resource_type":"aws_s3_bucket"},"elapsed_seconds":0.25}}
`
	r := &fakeRunner{applyOut: out}
	l, events := newTestLab(t, r, fakeFloci(t, validate.FlociVersion(), FlociAccount))
	if _, err := l.Up(context.Background(), testBundle(s3Bundle)); err != nil {
		t.Fatalf("Up: %v", err)
	}
	var created []Event
	for _, e := range *events {
		if strings.HasPrefix(e.Message, "Created ") {
			created = append(created, e)
		}
	}
	if len(created) != 2 {
		t.Fatalf("created events = %d, want 2", len(created))
	}
	if created[0].Total != 2 || created[0].Done != 1 || created[0].ElapsedMs != 1500 {
		t.Errorf("first = total %d done %d elapsed %d; want 2/1/1500 (noop plan entries are not counted)", created[0].Total, created[0].Done, created[0].ElapsedMs)
	}
	if created[1].Total != 2 || created[1].Done != 2 || created[1].ElapsedMs != 250 {
		t.Errorf("second = total %d done %d elapsed %d; want 2/2/250", created[1].Total, created[1].Done, created[1].ElapsedMs)
	}
}

// Live, golden: every golden template's generated bundle is applied to the real pinned
// Floci by real OpenTofu, outputs are read, and teardown leaves nothing behind. Opt-in
// like TestLab_Live. A template Floci cannot apply is reported, not skipped silently:
// that is exactly the second gate (ADR-007 section 1) doing its job. three-tier-vpc used
// to stop for a value: no security group was placed in a VPC. The generator now reads the
// VPC off the drawing, and every template builds.
func TestLab_Live_GoldenTemplates(t *testing.T) {
	if os.Getenv("PREFLIGHT_LOCALLAB_LIVE") == "" {
		t.Skip("PREFLIGHT_LOCALLAB_LIVE not set")
	}
	for _, bin := range []string{"docker", "tofu"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not on PATH")
		}
	}
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	ids, err := templates.IDs()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		t.Run(id, func(t *testing.T) {
			tpl, err := templates.Load(id)
			if err != nil {
				t.Fatal(err)
			}
			bundle, err := generate.Generate(tpl.Canvas, registry)
			if err != nil {
				t.Fatalf("generate: %v", err)
			}
			var events []Event
			l := NewLab("golden-"+id+"-"+strconv.FormatInt(time.Now().UnixNano(), 36), func(e Event) { events = append(events, e) })
			l.Runner = ExecRunner{}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
			defer cancel()
			t.Cleanup(func() { l.Down(context.Background()) })

			res, err := l.Up(ctx, bundle)
			last := events[len(events)-1]
			if err != nil {
				for _, be := range last.BoxErrors {
					t.Logf("box error: node=%s addr=%s raw=%s", be.NodeID, be.Address, be.Raw)
				}
				t.Fatalf("Up: %v (last event %+v)", err, last)
			}
			var maxTotal int
			for _, e := range events {
				maxTotal = max(maxTotal, e.Total)
			}
			t.Logf("%s applied: %d outputs, plan total %d", id, len(res.Outputs), maxTotal)
			for _, lo := range res.LeftOut {
				t.Logf("%s, %s: %s (%s)", id, lo.Address, lo.Message, lo.Detail)
			}
			if (id == "event-driven" || id == "serverless-api") && len(res.Outputs) == 0 {
				t.Errorf("%s: no apply outputs, so PC-169 would have nothing to inject", id)
			}
			if id == "event-driven" && !strings.Contains(string(res.Outputs["sqs_queue_jobs_url"]), "000000000000") {
				t.Errorf("sqs url output = %s; want a Floci-account queue URL", res.Outputs["sqs_queue_jobs_url"])
			}
			if err := l.Down(ctx); err != nil {
				for _, e := range events {
					if e.Error != nil {
						t.Logf("error event: %s %s: %s", e.Error.Code, e.Resource, e.Error.Detail)
					}
				}
				t.Fatalf("Down: %v", err)
			}
			if out, _ := exec.Command("docker", "ps", "-aq", "--filter", "name="+ContainerName(l.RunID)).Output(); len(strings.TrimSpace(string(out))) > 0 {
				t.Errorf("container %s still exists after Down", ContainerName(l.RunID))
			}
		})
	}
}

// noTofu is a machine without OpenTofu: the command never starts, so there is no output to show.
type noTofu struct{ fakeRunner }

func (r *noTofu) Run(ctx context.Context, dir string, env []string, stdout io.Writer, name string, args ...string) error {
	if name == "tofu" {
		return ExecRunner{}.Run(ctx, "", env, stdout, "tofu-that-is-not-installed", args...)
	}
	return r.fakeRunner.Run(ctx, dir, env, stdout, name, args...)
}

func TestUp_WithoutOpenTofu_SaysThatItIsMissing(t *testing.T) {
	l, events := newTestLab(t, &fakeRunner{}, fakeFloci(t, validate.FlociVersion(), "000000000000"))
	l.Runner = &noTofu{}
	if _, err := l.Up(context.Background(), testBundle(s3Bundle)); err == nil {
		t.Fatal("want an error")
	}
	last := (*events)[len(*events)-1]
	if last.Error == nil || last.Error.Code != CodeTofuMissing || !strings.Contains(last.Error.Detail, "not found") {
		t.Errorf("last event = %+v; want %s and a reason", last.Error, CodeTofuMissing)
	}
}

func TestStderrOf_IsNeverEmpty(t *testing.T) {
	if got := stderrOf(&CommandError{Name: "tofu", Err: errors.New("exit status 1"), Stderr: " \n"}); got != "tofu: exit status 1" {
		t.Errorf("got %q", got)
	}
}
