package locallab

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/hcl/v2/hclparse"

	"preflight/golden/templates"
	"preflight/validate"
)

// Layer 1: whatever real credentials the parent process holds, Env never passes them on.
func TestEnv_NeverInheritsRealCredentials(t *testing.T) {
	planted := map[string]string{
		"AWS_ACCESS_KEY_ID":                  "AKIAPLANTEDREALKEY00",
		"AWS_SECRET_ACCESS_KEY":              "planted-real-secret-value",
		"AWS_SESSION_TOKEN":                  "planted-session-token",
		"AWS_PROFILE":                        "prod-admin",
		"AWS_ROLE_ARN":                       "arn:aws:iam::123456789012:role/admin",
		"AWS_WEB_IDENTITY_TOKEN_FILE":        "/var/run/token",
		"AWS_CONTAINER_CREDENTIALS_FULL_URI": "http://169.254.170.2/creds",
		"AWS_ENDPOINT_URL":                   "https://sts.amazonaws.com",
		// Not a credential, but it would let somebody else's folder say what the provider is.
		"TF_PLUGIN_CACHE_DIR":                            "/planted/plugins",
		"TF_PLUGIN_CACHE_MAY_BREAK_DEPENDENCY_LOCK_FILE": "planted-1",
		"TF_CLI_CONFIG_FILE":                             "/planted/tofurc",
	}
	for k, v := range planted {
		t.Setenv(k, v)
	}
	env := Env("us-east-1")
	joined := strings.Join(env, "\n")
	for k, v := range planted {
		if strings.Contains(joined, v) {
			t.Errorf("Env leaked the parent's %s value", k)
		}
	}
	if err := CheckEnv(env); err != nil {
		t.Fatalf("CheckEnv(Env()) = %v; Env must always pass its own check", err)
	}
}

func TestCheckEnv_RefusesAnythingThatCouldBeReal(t *testing.T) {
	base := Env("us-east-1")
	cases := map[string][]string{
		"real access key":      replace(base, "AWS_ACCESS_KEY_ID=AKIAREALKEY000000000"),
		"real secret":          replace(base, "AWS_SECRET_ACCESS_KEY=notdummy"),
		"session token":        append(clone(base), "AWS_SESSION_TOKEN=x"),
		"profile":              append(clone(base), "AWS_PROFILE=default"),
		"role":                 append(clone(base), "AWS_ROLE_ARN=arn:aws:iam::1:role/r"),
		"web identity":         append(clone(base), "AWS_WEB_IDENTITY_TOKEN_FILE=/t"),
		"container creds":      append(clone(base), "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI=/c"),
		"endpoint override":    append(clone(base), "AWS_ENDPOINT_URL=https://sts.amazonaws.com"),
		"unknown AWS_ var":     append(clone(base), "AWS_SOMETHING_NEW=1"),
		"real config file":     replace(base, "AWS_CONFIG_FILE=/home/u/.aws/config"),
		"real creds file":      replace(base, "AWS_SHARED_CREDENTIALS_FILE=/home/u/.aws/credentials"),
		"metadata enabled":     replace(base, "AWS_EC2_METADATA_DISABLED=false"),
		"no keys at all":       remove(base, "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"),
		"creds file unset":     remove(base, "AWS_SHARED_CREDENTIALS_FILE"),
		"metadata not blocked": remove(base, "AWS_EC2_METADATA_DISABLED"),
	}
	for name, env := range cases {
		err := CheckEnv(env)
		if !IsGuardRefusal(err) {
			t.Errorf("%s: CheckEnv = %v; want a guard refusal", name, err)
			continue
		}
		if strings.Contains(err.Error(), "AKIAREALKEY") || strings.Contains(err.Error(), "notdummy") {
			t.Errorf("%s: refusal message leaks the value: %v", name, err)
		}
	}
}

// Layer 2: only plain http on a loopback IP (or "localhost") with an explicit port.
func TestCheckEndpoint(t *testing.T) {
	for _, ok := range []string{"http://127.0.0.1:4566", "http://localhost:4566", "http://[::1]:4566", "http://127.0.0.1:4566/"} {
		if _, err := CheckEndpoint(ok); err != nil {
			t.Errorf("CheckEndpoint(%q) = %v; want accepted", ok, err)
		}
	}
	for _, bad := range []string{
		"https://sts.amazonaws.com",
		"http://s3.us-east-1.amazonaws.com:80",
		"http://localhost.amazonaws.com:4566",
		"http://127.0.0.1.nip.io:4566",
		"http://10.0.0.5:4566",
		"http://0.0.0.0:4566",
		"https://127.0.0.1:4566",
		"http://127.0.0.1",
		"http://user:pw@127.0.0.1:4566",
		"http://127.0.0.1:4566/redirect?to=amazonaws.com",
		"127.0.0.1:4566",
		"",
	} {
		if _, err := CheckEndpoint(bad); !IsGuardRefusal(err) {
			t.Errorf("CheckEndpoint(%q) = %v; want a guard refusal", bad, err)
		}
	}
}

func TestProviderOverride_PinsEveryServiceToFloci(t *testing.T) {
	src, err := ProviderOverride("http://127.0.0.1:4566", "us-east-1")
	if err != nil {
		t.Fatal(err)
	}
	f, diags := hclparse.NewParser().ParseHCL(src, OverrideFileName)
	if diags.HasErrors() {
		t.Fatalf("override does not parse: %v\n%s", diags, src)
	}
	_ = f
	if strings.Contains(string(src), "amazonaws") {
		t.Fatalf("override mentions amazonaws:\n%s", src)
	}
	for _, s := range []string{"sts", "iam", "s3", "sqs", "rds", "elasticache", "ec2", "lambda", "dynamodb"} {
		if !strings.Contains(string(src), fmt.Sprintf("%-16s = %q", s, "http://127.0.0.1:4566")) {
			t.Errorf("override does not pin %s to the Floci endpoint", s)
		}
	}
	if _, err := ProviderOverride("https://sts.amazonaws.com", "us-east-1"); !IsGuardRefusal(err) {
		t.Fatalf("ProviderOverride accepted a real AWS endpoint: %v", err)
	}
}

func TestCheckBundle(t *testing.T) {
	clean := `provider "aws" {
  region = "us-east-1"
}
resource "aws_s3_bucket" "b" { bucket = "x" }
`
	if err := CheckBundle(bundle(t, clean)); err != nil {
		t.Fatalf("clean bundle refused: %v", err)
	}
	for name, src := range map[string]string{
		"alias":        `provider "aws" { alias = "prod" }`,
		"profile":      `provider "aws" { profile = "prod" }`,
		"keys":         `provider "aws" { access_key = "AKIA" }`,
		"creds files":  `provider "aws" { shared_credentials_files = ["~/.aws/credentials"] }`,
		"assume_role":  "provider \"aws\" {\n  assume_role {\n    role_arn = \"arn:aws:iam::1:role/r\"\n  }\n}",
		"own endpoint": "provider \"aws\" {\n  endpoints {\n    s3 = \"https://s3.amazonaws.com\"\n  }\n}",
		"unparseable":  `provider "aws" {`,
	} {
		if err := CheckBundle(bundle(t, src)); !IsGuardRefusal(err) {
			t.Errorf("%s: CheckBundle = %v; want a guard refusal", name, err)
		}
	}
	if err := CheckBundle(t.TempDir()); !IsGuardRefusal(err) {
		t.Errorf("empty bundle accepted: %v", err)
	}
}

// The generator's own provider block is accepted; any variation on it is not.
func TestCheckBundle_GeneratedProviderShape(t *testing.T) {
	const gen = `provider "aws" {
  region = var.region

  access_key = var.preflight_target == "floci" ? var.floci_access_key : null
  secret_key = var.preflight_target == "floci" ? var.floci_secret_key : null

  dynamic "endpoints" {
    for_each = var.preflight_target == "floci" ? [var.floci_endpoint] : []
    content {
      s3  = endpoints.value
      sqs = endpoints.value
    }
  }
}
`
	if err := CheckBundle(bundle(t, gen)); err != nil {
		t.Fatalf("generator's provider block refused: %v", err)
	}
	for name, src := range map[string]string{
		"key always on":     strings.Replace(gen, `var.preflight_target == "floci" ? var.floci_access_key : null`, `var.floci_access_key`, 1),
		"literal key":       strings.Replace(gen, `var.preflight_target == "floci" ? var.floci_secret_key : null`, `"AKIAREAL"`, 1),
		"ungated for_each":  strings.Replace(gen, `var.preflight_target == "floci" ? [var.floci_endpoint] : []`, `["x"]`, 1),
		"literal url":       strings.Replace(gen, `sqs = endpoints.value`, `sqs = "https://sqs.us-east-1.amazonaws.com"`, 1),
		"service not local": strings.Replace(gen, `sqs = endpoints.value`, `ses2 = endpoints.value`, 1),
		"other dynamic":     strings.Replace(gen, `dynamic "endpoints"`, `dynamic "assume_role"`, 1),
	} {
		if err := CheckBundle(bundle(t, src)); !IsGuardRefusal(err) {
			t.Errorf("%s: CheckBundle = %v; want a guard refusal", name, err)
		}
	}
}

// Every service of every sample has a local address. Without one its calls would go to the real AWS.
func TestCheckBundle_TakesEverySample(t *testing.T) {
	ids, err := templates.IDs()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		dir := t.TempDir()
		if err := bundleOf(t, "../../golden/templates/"+id+"/canvas.json", nil).WriteDir(dir); err != nil {
			t.Fatal(err)
		}
		if err := CheckBundle(dir); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
}

// Layer 3: only an endpoint that answers as the pinned Floci passes.
func TestVerifyIdentity(t *testing.T) {
	want := validate.FlociVersion()
	cases := []struct {
		name     string
		health   func(w http.ResponseWriter)
		account  string
		accepted bool
	}{
		{"pinned floci", healthOK(want), FlociAccount, true},
		{"other floci version", healthOK("9.9.9"), FlociAccount, false},
		{"no floci health (real AWS)", func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) }, FlociAccount, false},
		{"health not floci-shaped", func(w http.ResponseWriter) { w.Write([]byte("<html>")) }, FlociAccount, false},
		{"real account id", healthOK(want), "123456789012", false},
		{"redirect", func(w http.ResponseWriter) {
			w.Header().Set("Location", "https://sts.amazonaws.com/")
			w.WriteHeader(http.StatusFound)
		}, FlociAccount, false},
	}
	for _, c := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/_floci/health" {
				c.health(w)
				return
			}
			fmt.Fprintf(w, `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>%s</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`, c.account)
		}))
		err := VerifyIdentity(context.Background(), srv.Client(), srv.URL, want)
		srv.Close()
		if c.accepted && err != nil {
			t.Errorf("%s: refused: %v", c.name, err)
		}
		if !c.accepted && !IsGuardRefusal(err) {
			t.Errorf("%s: VerifyIdentity = %v; want a guard refusal", c.name, err)
		}
	}
	// Nothing listening is a refusal too.
	if err := VerifyIdentity(context.Background(), http.DefaultClient, "http://127.0.0.1:1", want); !IsGuardRefusal(err) {
		t.Errorf("unreachable endpoint: %v; want a guard refusal", err)
	}
}

func TestCheck_RefusalCarriesGuardCode(t *testing.T) {
	err := Check(context.Background(), http.DefaultClient, GuardInput{
		Endpoint: "https://sts.amazonaws.com", Env: Env("us-east-1"),
		BundleDir: t.TempDir(), FlociVersion: validate.FlociVersion(),
	})
	g, ok := err.(*GuardError)
	if !ok || g.Code() != CodeGuardRefused || g.Layer != "endpoint" {
		t.Fatalf("Check = %#v; want an endpoint-layer guard_refused", err)
	}
}

// Live: the real pinned Floci passes layer 3. Set PREFLIGHT_FLOCI_ENDPOINT to a running
// instance of validate.FlociImage() (CI's "start pinned floci" step provides one).
func TestVerifyIdentity_LiveFloci(t *testing.T) {
	ep := os.Getenv("PREFLIGHT_FLOCI_ENDPOINT")
	if ep == "" {
		t.Skip("PREFLIGHT_FLOCI_ENDPOINT not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := VerifyIdentity(ctx, http.DefaultClient, ep, validate.FlociVersion()); err != nil {
		t.Fatalf("pinned Floci at %s refused: %v", ep, err)
	}
	if err := VerifyIdentity(ctx, http.DefaultClient, ep, "0.0.0"); !IsGuardRefusal(err) {
		t.Fatalf("version mismatch against live Floci not refused: %v", err)
	}
}

func healthOK(version string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { fmt.Fprintf(w, `{"version":%q,"edition":"community"}`, version) }
}

func bundle(t *testing.T, src string) string {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func clone(env []string) []string { return append([]string(nil), env...) }

func replace(env []string, kv string) []string {
	k, _, _ := strings.Cut(kv, "=")
	out := clone(env)
	for i, e := range out {
		if strings.HasPrefix(e, k+"=") {
			out[i] = kv
		}
	}
	return out
}

func remove(env []string, keys ...string) []string {
	var out []string
	for _, e := range env {
		k, _, _ := strings.Cut(e, "=")
		drop := false
		for _, r := range keys {
			drop = drop || k == r
		}
		if !drop {
			out = append(out, e)
		}
	}
	return out
}
