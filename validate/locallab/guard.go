// Package locallab is Rung 2's local lab (PC-179, ADR-007): it applies a generated
// OpenTofu bundle to a pinned Floci instance and tears it down. It runs in P3 only
// (ADR-007 §6); TestP1AndP2HaveZeroCloudSDKOrValidateImports already forbids P1 and P2
// from importing anything under validate/.
//
// This file is the no-real-AWS guard. The local path must never be able to reach real
// AWS, so the guard is three independent layers, each of which refuses on its own and
// each of which fails closed (anything it cannot positively confirm is a refusal):
//
//  1. Credentials: the child process environment is built from scratch, never
//     inherited. It carries Floci's dummy keys and nothing that could resolve to a real
//     identity (no profile, session token, role, web-identity or container creds, and
//     the shared config/credentials files point at the null device).
//  2. Endpoints: the Floci endpoint must be plain HTTP on a loopback address with an
//     explicit port. The bundle's aws provider blocks are checked for anything that
//     could override that (aliases, profiles, assume_role, their own endpoints or keys),
//     and the provider override this package writes pins every service to the endpoint.
//  3. Identity: before any apply, the endpoint must answer as the pinned Floci version
//     (/_floci/health) and STS must report Floci's fixed account, 000000000000. Real AWS
//     can produce neither.
//
// A refusal is a *GuardError whose Code is "guard_refused"; the lifecycle reports it as
// a failed progress event before any applying event (PC-179's agreed event contract).
package locallab

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	awsprovider "preflight/providers/aws"
	"slices"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
)

const (
	// DummyAccessKey and DummySecretKey are the only credentials the local path ever
	// carries. Floci accepts any keys; these are the conventional emulator values.
	DummyAccessKey = "test"
	DummySecretKey = "test"
	// FlociAccount is the account ID Floci 2.2.0 reports from STS GetCallerIdentity
	// (verified against the pinned image, 2026-10-13). No real AWS account has it.
	FlociAccount = "000000000000"

	// CodeGuardRefused is the error code a refusal carries on the progress stream.
	CodeGuardRefused = "guard_refused"
)

// GuardError is a refusal by one guard layer. Reason never contains a credential value.
type GuardError struct {
	Layer  string // "credentials", "endpoint", "bundle" or "identity"
	Reason string
}

func (e *GuardError) Error() string { return "local lab guard refused (" + e.Layer + "): " + e.Reason }

// Code is the stable error code for the progress stream.
func (e *GuardError) Code() string { return CodeGuardRefused }

func refuse(layer, format string, a ...any) error {
	return &GuardError{Layer: layer, Reason: fmt.Sprintf(format, a...)}
}

// IsGuardRefusal reports whether err is (or wraps) a guard refusal.
func IsGuardRefusal(err error) bool {
	var g *GuardError
	return errors.As(err, &g)
}

// ---- Layer 1: credentials --------------------------------------------------------

// passthrough is everything the child inherits from the parent environment. Nothing
// AWS-shaped is on it; tofu needs PATH to find itself and HOME/TMPDIR for its caches.
var passthrough = []string{"PATH", "HOME", "TMPDIR"}

// Env returns the complete environment for every child process on the local path
// (tofu, and anything it spawns). It is built from scratch: the parent's AWS_*
// variables, profiles and session tokens are never copied, whatever is set. Preflight adds
// one variable itself, to `tofu init` only: the shared plugin folder (validate/plugincache).
func Env(region string) []string {
	env := make([]string, 0, len(passthrough)+8)
	for _, k := range passthrough {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return append(env,
		"AWS_ACCESS_KEY_ID="+DummyAccessKey,
		"AWS_SECRET_ACCESS_KEY="+DummySecretKey,
		"AWS_REGION="+region,
		"AWS_DEFAULT_REGION="+region,
		"AWS_EC2_METADATA_DISABLED=true",
		"AWS_CONFIG_FILE="+os.DevNull,
		"AWS_SHARED_CREDENTIALS_FILE="+os.DevNull,
		"TF_IN_AUTOMATION=1",
	)
}

// allowedAWSVars is every AWS_* variable CheckEnv accepts, with the value it must have
// ("" means any non-empty value).
var allowedAWSVars = map[string]string{
	"AWS_ACCESS_KEY_ID":           DummyAccessKey,
	"AWS_SECRET_ACCESS_KEY":       DummySecretKey,
	"AWS_REGION":                  "",
	"AWS_DEFAULT_REGION":          "",
	"AWS_EC2_METADATA_DISABLED":   "true",
	"AWS_CONFIG_FILE":             os.DevNull,
	"AWS_SHARED_CREDENTIALS_FILE": os.DevNull,
}

// CheckEnv refuses any environment that could resolve to a real AWS identity. It is an
// allowlist: an AWS_* variable it does not know is a refusal, not a pass. Refusal
// messages name the variable, never its value.
func CheckEnv(env []string) error {
	seen := map[string]bool{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(k, "AWS_") {
			continue
		}
		want, ok := allowedAWSVars[k]
		if !ok {
			return refuse("credentials", "%s is set; the local path carries only Floci's dummy credentials", k)
		}
		if want != "" && v != want {
			return refuse("credentials", "%s does not have the local-lab value", k)
		}
		if v == "" {
			return refuse("credentials", "%s is empty", k)
		}
		seen[k] = true
	}
	for _, k := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_REGION", "AWS_EC2_METADATA_DISABLED", "AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE"} {
		if !seen[k] {
			return refuse("credentials", "%s is not set; without it the SDK could fall back to a real credential source", k)
		}
	}
	return nil
}

// ---- Layer 2: endpoints ----------------------------------------------------------

// CheckEndpoint accepts only http://<loopback>:<port> with nothing else in the URL.
// Hostnames other than "localhost" are refused even if they resolve to loopback today:
// DNS can change, an IP literal cannot. This is the rule for the Floci Preflight starts itself.
func CheckEndpoint(raw string) (*url.URL, error) { return CheckEndpointFor(raw, false) }

// CheckEndpointFor is CheckEndpoint, or, with external set, the rule for a Floci server the user
// named (PC-181): the shared shape rules in providers/aws (http or https, host and port only, no
// credentials, never an AWS hostname or the metadata range). External addresses are NOT held to
// loopback; what makes them safe to use is VerifyIdentity, which always follows, because only
// the pinned Floci answers it.
func CheckEndpointFor(raw string, external bool) (*url.URL, error) {
	if external {
		norm, err := awsprovider.NormalizeFlociEndpoint(raw)
		if err != nil {
			return nil, refuse("endpoint", "%s", err.Error())
		}
		u, _ := url.Parse(norm)
		return &url.URL{Scheme: u.Scheme, Host: u.Host}, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, refuse("endpoint", "endpoint is not a URL")
	}
	if u.Scheme != "http" {
		return nil, refuse("endpoint", "endpoint scheme %q is not http; Floci listens on plain HTTP on loopback", u.Scheme)
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, refuse("endpoint", "endpoint must be scheme://host:port only")
	}
	host, port := u.Hostname(), u.Port()
	if port == "" {
		return nil, refuse("endpoint", "endpoint has no explicit port")
	}
	if host != "localhost" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return nil, refuse("endpoint", "endpoint host %q is not a loopback address", host)
		}
	}
	return &url.URL{Scheme: "http", Host: u.Host}, nil
}

// endpointServices is every aws-provider endpoints key the override pins. Keys are the
// hashicorp/aws v5 provider's names. A resource whose service is missing here would
// fall back to the provider's real-AWS default, so this list leans wide, and CheckBundle
// refuses a bundle that names a service it does not have. Per-service coverage of what
// Floci actually emulates is PC-178.
var endpointServices = []string{
	"acm", "apigateway", "apigatewayv2", "appsync", "athena", "autoscaling",
	"cloudformation", "cloudfront", "cloudwatch", "cognitoidp", "dynamodb", "ec2", "ecr",
	"ecs", "efs", "eks", "elasticache", "elb", "elbv2", "es", "events", "firehose", "glue",
	"iam", "iot", "kafka", "kinesis", "kinesisanalyticsv2", "kms", "lambda", "logs", "memorydb", "mq", "opensearch",
	"rds", "redshift", "route53", "s3", "scheduler", "secretsmanager",
	"servicediscovery", "ses", "sfn", "sns", "sqs", "ssm", "sts", "wafv2",
}

// ProviderOverride returns the contents of an OpenTofu override file
// (zz_preflight_locallab_override.tf) that pins the bundle's aws provider to endpoint.
// It refuses an endpoint CheckEndpoint would refuse.
func ProviderOverride(endpoint, region string) ([]byte, error) {
	return ProviderOverrideFor(endpoint, region, false)
}

// ProviderOverrideFor is ProviderOverride for an external Floci server when external is set.
func ProviderOverrideFor(endpoint, region string, external bool) ([]byte, error) {
	u, err := CheckEndpointFor(endpoint, external)
	if err != nil {
		return nil, err
	}
	ep := u.String()
	var b strings.Builder
	b.WriteString("# Written by Preflight's local lab (PC-179). Pins every AWS call to Floci.\n")
	b.WriteString("provider \"aws\" {\n")
	fmt.Fprintf(&b, "  region                      = %q\n", region)
	fmt.Fprintf(&b, "  access_key                  = %q\n", DummyAccessKey)
	fmt.Fprintf(&b, "  secret_key                  = %q\n", DummySecretKey)
	b.WriteString("  skip_credentials_validation = true\n")
	b.WriteString("  skip_requesting_account_id  = true\n")
	b.WriteString("  skip_metadata_api_check     = true\n")
	b.WriteString("  s3_use_path_style           = true\n\n")
	b.WriteString("  endpoints {\n")
	for _, s := range endpointServices {
		fmt.Fprintf(&b, "    %-16s = %q\n", s, ep)
	}
	b.WriteString("  }\n}\n")
	return []byte(b.String()), nil
}

// OverrideFileName is where the lifecycle writes ProviderOverride's output in the bundle.
const OverrideFileName = "zz_preflight_locallab_override.tf"

// forbiddenProviderSettings are aws provider arguments and blocks a bundle may not set
// itself: each one could route around the override or bring in a real identity.
var forbiddenProviderSettings = []string{
	"alias", "profile", "shared_config_files", "shared_credentials_files", "access_key",
	"secret_key", "token", "assume_role", "assume_role_with_web_identity", "endpoints",
	"sts_region", "use_fips_endpoint", "use_dualstack_endpoint", "custom_ca_bundle",
	"http_proxy", "https_proxy", "ec2_metadata_service_endpoint",
}

// generatedGatedAttrs are the only provider arguments from forbiddenProviderSettings a
// bundle may set, and only with these exact expressions: the generator's provider block
// (generate.providersTF), which is null unless var.preflight_target is "floci".
var generatedGatedAttrs = map[string]string{
	"access_key": `var.preflight_target == "floci" ? var.floci_access_key : null`,
	"secret_key": `var.preflight_target == "floci" ? var.floci_secret_key : null`,
}

// generatedEndpointsFor is the generator's dynamic "endpoints" block for_each.
const generatedEndpointsFor = `var.preflight_target == "floci" ? [var.floci_endpoint] : []`

// exprText is expr's source text with whitespace collapsed.
func exprText(src []byte, expr hcl.Expression) string {
	r := expr.Range()
	if r.Start.Byte < 0 || r.End.Byte > len(src) || r.Start.Byte > r.End.Byte {
		return ""
	}
	return strings.Join(strings.Fields(string(src[r.Start.Byte:r.End.Byte])), " ")
}

// isGeneratedEndpoints reports whether body is exactly the generator's dynamic
// "endpoints" block: for_each gated on var.preflight_target, and a content block whose
// every argument is endpoints.value. Anything else could name its own URL.
//
// It also names the services of the block the override would leave on real AWS.
func isGeneratedEndpoints(src []byte, body hcl.Body) (generated bool, unpinned []string) {
	c, _, _ := body.PartialContent(&hcl.BodySchema{
		Attributes: []hcl.AttributeSchema{{Name: "for_each"}},
		Blocks:     []hcl.BlockHeaderSchema{{Type: "content"}},
	})
	fe, ok := c.Attributes["for_each"]
	if !ok || exprText(src, fe.Expr) != generatedEndpointsFor || len(c.Blocks) != 1 {
		return false, nil
	}
	attrs, diags := c.Blocks[0].Body.JustAttributes()
	if diags.HasErrors() || len(attrs) == 0 {
		return false, nil
	}
	for _, a := range attrs {
		if exprText(src, a.Expr) != "endpoints.value" {
			return false, nil
		}
		if !slices.Contains(endpointServices, a.Name) {
			unpinned = append(unpinned, a.Name)
		}
	}
	sort.Strings(unpinned)
	return true, unpinned
}

// CheckBundle refuses a bundle whose aws provider configuration could escape the
// override: an aliased provider (overrides merge only into the matching block, so an
// alias would be left on real AWS), or any setting that names its own identity or
// endpoint. Files that do not parse are refused, not skipped. The override file itself
// is excluded.
func CheckBundle(dir string) error {
	files, err := filepath.Glob(filepath.Join(dir, "*.tf"))
	if err != nil {
		return refuse("bundle", "cannot list bundle files")
	}
	if len(files) == 0 {
		return refuse("bundle", "bundle has no .tf files")
	}
	sort.Strings(files)
	p := hclparse.NewParser()
	providerSchema := &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "provider", LabelNames: []string{"name"}}}}
	for _, f := range files {
		name := filepath.Base(f)
		if name == OverrideFileName {
			continue
		}
		file, diags := p.ParseHCLFile(f)
		if diags.HasErrors() {
			return refuse("bundle", "%s does not parse", name)
		}
		src := file.Bytes
		content, _, _ := file.Body.PartialContent(providerSchema)
		for _, blk := range content.Blocks {
			if blk.Labels[0] != "aws" {
				continue
			}
			attrs, _ := blk.Body.JustAttributes()
			for _, setting := range forbiddenProviderSettings {
				a, ok := attrs[setting]
				if !ok {
					continue
				}
				// The generator's own provider block (ADR-008 section 6) gates the
				// dummy keys on var.preflight_target. Exactly that expression is
				// accepted; the lab forces the variables on the command line and the
				// override file replaces the setting regardless.
				if want, gated := generatedGatedAttrs[setting]; gated && exprText(src, a.Expr) == want {
					continue
				}
				return refuse("bundle", "%s: provider \"aws\" sets %q; the local lab owns that setting", name, setting)
			}
			inner, _, _ := blk.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
				{Type: "assume_role"}, {Type: "assume_role_with_web_identity"}, {Type: "endpoints"},
				{Type: "dynamic", LabelNames: []string{"type"}},
			}})
			for _, ib := range inner.Blocks {
				if ib.Type == "dynamic" && len(ib.Labels) == 1 && ib.Labels[0] == "endpoints" {
					generated, unpinned := isGeneratedEndpoints(src, ib.Body)
					if len(unpinned) > 0 {
						return refuse("bundle", "%s: the local lab has no local address for %s", name, strings.Join(unpinned, ", "))
					}
					if generated {
						continue
					}
				}
				return refuse("bundle", "%s: provider \"aws\" has a %q block; the local lab owns that setting", name, ib.Type)
			}
		}
	}
	return nil
}

// ---- Layer 3: identity -----------------------------------------------------------

// noRedirects is the HTTP client policy for identity checks: a redirect from the
// endpoint is a refusal, never followed (it could point anywhere).
func noRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// VerifyIdentity confirms the endpoint is the pinned Floci and nothing else. Both
// checks must pass: /_floci/health must report wantVersion, and STS GetCallerIdentity
// must return FlociAccount.
func VerifyIdentity(ctx context.Context, client *http.Client, endpoint, wantVersion string) error {
	return VerifyIdentityFor(ctx, client, endpoint, wantVersion, false)
}

// VerifyIdentityFor is VerifyIdentity for an external Floci server when external is set. For
// an external address this check IS the protection against real AWS: a different server, a
// different version, or AWS itself cannot pass both parts.
func VerifyIdentityFor(ctx context.Context, client *http.Client, endpoint, wantVersion string, external bool) error {
	u, err := CheckEndpointFor(endpoint, external)
	if err != nil {
		return err
	}
	c := *client
	c.CheckRedirect = noRedirects

	// Floci health. Real AWS has no such path.
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String()+"/_floci/health", nil)
	resp, err := c.Do(req)
	if err != nil {
		return refuse("identity", "%s", unreachableReason(u.Host, err))
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return refuse("identity", "Floci health check returned HTTP %d", resp.StatusCode)
	}
	var health struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(body, &health) != nil || health.Version == "" {
		return refuse("identity", "endpoint's health response is not Floci's")
	}
	if health.Version != wantVersion {
		return refuse("identity", "endpoint runs Floci %s; the pinned version is %s", health.Version, wantVersion)
	}

	// STS identity, signed with the dummy key id so the response can only be Floci's.
	form := url.Values{"Action": {"GetCallerIdentity"}, "Version": {"2011-06-15"}}
	req, _ = http.NewRequestWithContext(ctx, http.MethodPost, u.String()+"/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+DummyAccessKey+"/20000101/us-east-1/sts/aws4_request, SignedHeaders=host, Signature=0")
	resp, err = c.Do(req)
	if err != nil {
		return refuse("identity", "the server stopped answering during the identity check (%s)", netReason(err))
	}
	body, _ = io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return refuse("identity", "STS GetCallerIdentity returned HTTP %d", resp.StatusCode)
	}
	var who struct {
		Account string `xml:"GetCallerIdentityResult>Account"`
	}
	if xml.Unmarshal(body, &who) != nil {
		return refuse("identity", "STS response did not parse")
	}
	if who.Account != FlociAccount {
		return refuse("identity", "STS reports an account other than Floci's %s", FlociAccount)
	}
	return nil
}

// ---- All layers ------------------------------------------------------------------

// GuardInput is everything Check needs about one planned apply.
type GuardInput struct {
	Endpoint     string   // Floci endpoint, e.g. http://127.0.0.1:4566
	Env          []string // the exact environment the tofu child will get
	BundleDir    string   // the generated bundle, before the override is written
	FlociVersion string   // the pinned version, from validate.FlociVersion()
	// External is set when the endpoint is a Floci server the user named (PC-181), not the
	// managed loopback one. The environment, bundle and identity layers apply either way.
	External bool
}

// Check runs every guard layer, cheapest first, and returns the first refusal. It must
// pass before the lifecycle runs any tofu command.
func Check(ctx context.Context, client *http.Client, in GuardInput) error {
	if err := CheckEnv(in.Env); err != nil {
		return err
	}
	if _, err := CheckEndpointFor(in.Endpoint, in.External); err != nil {
		return err
	}
	if err := CheckBundle(in.BundleDir); err != nil {
		return err
	}
	return VerifyIdentityFor(ctx, client, in.Endpoint, in.FlociVersion, in.External)
}

// netReason names why a connection failed, in words for the settings screen, without echoing the
// error's own text (which can include internals).
func netReason(err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timed out"
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "the name could not be found"
	}
	var op *net.OpError
	if errors.As(err, &op) {
		if strings.Contains(op.Error(), "refused") {
			return "connection refused"
		}
		return "no route to the server"
	}
	if strings.Contains(err.Error(), "tls") || strings.Contains(err.Error(), "certificate") {
		return "the TLS certificate was not accepted"
	}
	return "no answer"
}

// unreachableReason is the identity layer's message when the first request fails.
func unreachableReason(host string, err error) string {
	return "could not reach " + host + " (" + netReason(err) + "); is Floci running there and the address and port right?"
}
