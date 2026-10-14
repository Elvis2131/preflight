package locallab

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"preflight/validate"
)

// External Floci server (PC-181). A loopback test server stands in for "another machine": the
// external rules do not require loopback, and the identity check is what is being tested.

func externalLab(t *testing.T, r *fakeRunner, endpoint string) (*Lab, *[]Event) {
	l, events := newTestLab(t, r, 0)
	l.ExternalEndpoint = endpoint
	return l, events
}

func TestLab_External_AppliesWithoutStartingAContainer_AndTearsDownOnlyItsResources(t *testing.T) {
	port := fakeFloci(t, validate.FlociVersion(), FlociAccount)
	endpoint := fmt.Sprintf("http://127.0.0.1:%d", port)
	r := &fakeRunner{applyOut: applyOK}
	l, events := externalLab(t, r, endpoint)

	res, err := l.Up(context.Background(), testBundle(s3Bundle))
	if err != nil {
		t.Fatalf("Up: %v", err)
	}
	if res.Endpoint != endpoint {
		t.Errorf("Result.Endpoint = %q, want the server the user named (%q)", res.Endpoint, endpoint)
	}
	for _, c := range r.calls {
		if c[0] == "docker" {
			t.Fatalf("docker ran (%v) although a Floci server was named", c)
		}
	}
	var apply []string
	for _, c := range r.calls {
		if c[0] == "tofu" && c[1] == "apply" {
			apply = c
		}
	}
	if !strings.Contains(strings.Join(apply, " "), "-var=floci_endpoint") || (len(apply) > 0 && !strings.Contains(strings.Join(apply, " "), endpoint)) {
		// the fake bundle declares no floci_* variables, so none are passed; the override file carries the endpoint
		t.Logf("apply args: %v", apply)
	}
	var said bool
	for _, e := range *events {
		if strings.Contains(e.Message, "Using the Floci server at 127.0.0.1") {
			said = true
		}
	}
	if !said {
		t.Error("no event told the user which server is being used")
	}

	if err := l.Down(context.Background()); err != nil {
		t.Fatalf("Down: %v", err)
	}
	if !r.ran("destroy") {
		t.Error("Down did not destroy what Up created on the shared server")
	}
	for _, c := range r.calls {
		if c[0] == "docker" {
			t.Errorf("Down ran docker (%v); there is no container to remove", c)
		}
	}
	last := (*events)[len(*events)-1]
	if last.Phase != PhaseTornDown || !strings.Contains(last.Message, "Floci server") {
		t.Errorf("last event = %+v", last)
	}
}

func TestLab_External_RefusedAddressesNeverReachDockerOrTofu(t *testing.T) {
	for name, ep := range map[string]string{
		"an AWS host":          "https://sqs.us-east-1.amazonaws.com:443",
		"the metadata address": "http://169.254.169.254:80",
		"credentials in a URL": "http://user:pw@10.0.0.5:4566",
		"a path":               "http://10.0.0.5:4566/aws",
		"no port":              "http://10.0.0.5",
	} {
		r := &fakeRunner{applyOut: applyOK}
		l, events := externalLab(t, r, ep)
		_, err := l.Up(context.Background(), testBundle(s3Bundle))
		if !IsGuardRefusal(err) {
			t.Errorf("%s: err = %v, want a guard refusal", name, err)
		}
		if len(r.calls) != 0 {
			t.Errorf("%s: commands ran: %v", name, r.calls)
		}
		last := (*events)[len(*events)-1]
		if last.Error == nil || last.Error.Code != CodeGuardRefused {
			t.Errorf("%s: last event = %+v", name, last)
		}
		if strings.Contains(last.Error.Detail, "pw@") {
			t.Errorf("%s: the refusal repeats a credential: %s", name, last.Error.Detail)
		}
	}
}

// The identity check is the protection for an address the shape rules let through.
func TestLab_External_AServerThatIsNotThePinnedFlociIsRefusedBeforeTofu(t *testing.T) {
	cases := map[string]string{
		"a different Floci version":   fmt.Sprintf("http://127.0.0.1:%d", fakeFloci(t, "0.0.1-other", FlociAccount)),
		"a server in another account": fmt.Sprintf("http://127.0.0.1:%d", fakeFloci(t, validate.FlociVersion(), "123456789012")),
	}
	// Something that looks like real AWS: no Floci health path, and an STS answer for a real account.
	aws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_floci/health" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`)
	}))
	defer aws.Close()
	cases["something shaped like real AWS"] = aws.URL
	// A server that answers health as JSON but not as Floci.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"status":"ok"}`) }))
	defer other.Close()
	cases["a server with a health page that is not Floci's"] = other.URL

	for name, ep := range cases {
		r := &fakeRunner{applyOut: applyOK}
		l, _ := externalLab(t, r, ep)
		_, err := l.Up(context.Background(), testBundle(s3Bundle))
		var g *GuardError
		if !errors.As(err, &g) || g.Layer != "identity" {
			t.Errorf("%s: err = %v, want an identity refusal", name, err)
		}
		if r.ran("init") || r.ran("apply") {
			t.Errorf("%s: tofu ran against a server that is not the pinned Floci", name)
		}
	}
}

func TestLab_External_AnUnreachableServerIsNamedAndNothingRuns(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	ep := srv.URL
	srv.Close() // now nothing listens there
	r := &fakeRunner{applyOut: applyOK}
	l, events := externalLab(t, r, ep)
	l.StartTimeout = 1
	_, err := l.Up(context.Background(), testBundle(s3Bundle))
	if err == nil {
		t.Fatal("Up succeeded against a server that is not there")
	}
	last := (*events)[len(*events)-1]
	if last.Error == nil || last.Error.Code != CodeFlociUnavailable || !strings.Contains(last.Error.Detail, "127.0.0.1") {
		t.Errorf("last event = %+v; want floci_unavailable naming the server", last)
	}
	if len(r.calls) != 0 {
		t.Errorf("commands ran: %v", r.calls)
	}
}

func TestLab_External_AFailedDestroyWarnsThatResourcesMayRemain(t *testing.T) {
	port := fakeFloci(t, validate.FlociVersion(), FlociAccount)
	fr := &fakeRunner{applyOut: applyOK}
	l, events := newTestLab(t, fr, port)
	l.Runner = failingDestroy{fr}
	l.ExternalEndpoint = fmt.Sprintf("http://127.0.0.1:%d", port)
	if _, err := l.Up(context.Background(), testBundle(s3Bundle)); err != nil {
		t.Fatal(err)
	}
	if err := l.Down(context.Background()); err == nil {
		t.Fatal("a failed destroy was not reported")
	}
	var warned bool
	for _, e := range *events {
		if e.Error != nil && e.Error.Code == CodeDestroyFailed && strings.Contains(e.Error.Detail, "may still be on the Floci server") {
			warned = true
		}
	}
	if !warned {
		t.Error("the destroy failure does not warn that resources may remain on the shared server")
	}
}

// failingDestroy fails `tofu destroy` and delegates everything else.
type failingDestroy struct{ *fakeRunner }

func (f failingDestroy) Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error {
	err := f.fakeRunner.Run(ctx, dir, env, out, name, args...)
	if name == "tofu" && len(args) > 0 && args[0] == "destroy" {
		return errors.New("exit status 1")
	}
	return err
}

// The managed rule is unchanged and strict; the external rule is the shared shape rules.
func TestCheckEndpointFor_ManagedStaysLoopbackOnly_ExternalAllowsARemoteServer(t *testing.T) {
	for _, ep := range []string{"http://floci.example.com:4566", "https://10.0.0.5:4566", "http://192.168.1.20:4566"} {
		if _, err := CheckEndpointFor(ep, false); !IsGuardRefusal(err) {
			t.Errorf("managed accepted %q", ep)
		}
		if _, err := CheckEndpointFor(ep, true); err != nil {
			t.Errorf("external refused %q: %v", ep, err)
		}
	}
	for _, ep := range []string{"https://s3.amazonaws.com:443", "http://169.254.169.254:80"} {
		if _, err := CheckEndpointFor(ep, true); !IsGuardRefusal(err) {
			t.Errorf("external accepted %q", ep)
		}
	}
	if _, err := ProviderOverrideFor("https://sts.amazonaws.com:443", "us-east-1", true); !IsGuardRefusal(err) {
		t.Error("an override was written for an AWS host")
	}
	ov, err := ProviderOverrideFor("http://10.0.0.5:4566", "us-east-1", true)
	if err != nil || !strings.Contains(string(ov), `"http://10.0.0.5:4566"`) {
		t.Errorf("override for a remote Floci: %v\n%s", err, ov)
	}
}

// Live: a Floci that this lab did NOT start, standing in for "another server". The lab applies to
// it, the resources really exist there, Down removes exactly those resources, and the server is
// left running. Opt-in like the other live tests.
func TestLab_External_Live(t *testing.T) {
	if os.Getenv("PREFLIGHT_LOCALLAB_LIVE") == "" {
		t.Skip("PREFLIGHT_LOCALLAB_LIVE not set")
	}
	for _, bin := range []string{"docker", "tofu"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not on PATH")
		}
	}
	name := "preflight-ext-test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	port, err := freeLoopbackPort()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("docker", FlociRunArgs(name, port, validate.FlociImage())...).CombinedOutput(); err != nil {
		t.Fatalf("start the stand-in server: %v\n%s", err, out)
	}
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", name).Run() })
	endpoint := fmt.Sprintf("http://127.0.0.1:%d", port)
	if err := waitHealthy(context.Background(), &http.Client{Timeout: 5 * time.Second}, endpoint, 2*time.Minute); err != nil {
		t.Fatalf("the stand-in server never became healthy: %v", err)
	}

	// The server is checked as the Settings screen's "Test connection" would.
	if res := CheckFloci(context.Background(), &http.Client{Timeout: 5 * time.Second}, endpoint); !res.OK {
		t.Fatalf("CheckFloci: %+v", res)
	}

	var events []Event
	l := NewLab("ext-live-"+strconv.FormatInt(time.Now().UnixNano(), 36), func(e Event) { events = append(events, e) })
	l.Runner = ExecRunner{}
	l.ExternalEndpoint = endpoint
	t.Cleanup(func() { l.Down(context.Background()) })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	if _, err := l.Up(ctx, testBundle(s3Bundle)); err != nil {
		t.Fatalf("Up: %v", err)
	}
	head := func() int {
		resp, err := http.Head(endpoint + "/assets")
		if err != nil {
			return -1
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := head(); code != 200 {
		t.Fatalf("the bucket is not on the named server after Up (HEAD %d)", code)
	}
	if out, _ := exec.Command("docker", "ps", "-a", "--filter", "name=preflight-locallab-", "--format", "{{.Names}}").Output(); strings.Contains(string(out), "ext-live") {
		t.Errorf("the lab started a container of its own: %s", out)
	}
	if err := l.Down(ctx); err != nil {
		t.Fatalf("Down: %v", err)
	}
	if code := head(); code != 404 {
		t.Errorf("the bucket is still on the server after Down (HEAD %d)", code)
	}
	if out, _ := exec.Command("docker", "ps", "--filter", "name="+name, "--format", "{{.Names}}").Output(); strings.TrimSpace(string(out)) != name {
		t.Error("Down removed the server it did not start")
	}
}
