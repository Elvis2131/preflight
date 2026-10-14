// Package probe observes, against a running Floci, how much of each AWS service the
// local lab can actually exercise (PC-178). Its output is what providers/aws/*.yaml's
// local_coverage must equal; nothing there is copied from Floci's documentation.
//
// One rule governs every probe: a probe can only prove a service UP. real_backend means
// a probe sent real traffic through the service and got the real behaviour back. A
// service whose API answers but that no probe has shown carrying traffic is api_only.
// Only a refused API is not_emulated. So a probe that cannot run, or a service nobody
// wrote a traffic probe for, can never over-claim.
//
// Probes speak plain unsigned HTTP (Floci accepts it, verified for the query, JSON and
// REST protocols), so the suite adds no AWS SDK to the module.
package probe

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"preflight/providers"
)

// Observation is what one probe saw for one resource type.
type Observation struct {
	Level providers.LocalCoverage `json:"level"`
	// Evidence says what was observed, in words that do not vary between runs (no ids,
	// timestamps or addresses), so the recorded file only changes when behaviour does.
	Evidence string `json:"evidence"`
}

// LabConfig records the Floci configuration the observations hold for. Coverage is a
// property of Floci AS THE LAB RUNS IT, not of Floci in general.
type LabConfig struct {
	// DockerSocket is whether Floci could reach a Docker daemon. False today; flipping it
	// is a security decision (locallab.FlociRunArgs) and changes RDS/ElastiCache/Lambda.
	DockerSocket bool `json:"docker_socket"`
}

// Coverage is the recorded result of a full probe run: coverage.json.
type Coverage struct {
	FlociImage string                 `json:"floci_image"`
	Lab        LabConfig              `json:"lab_config"`
	Services   map[string]Observation `json:"services"`
}

// Client talks to one Floci endpoint.
type Client struct {
	Endpoint string
	HTTP     *http.Client
	// Exec runs a command in a throwaway container sharing Floci's network namespace; it
	// is how a probe reaches an address only Floci can see. Nil means "cannot", and a
	// probe that needs it then reports api_only rather than guess.
	Exec func(ctx context.Context, script string) error
	// suffix makes every name this run creates unique.
	suffix string
}

// NewClient returns a Client for endpoint.
func NewClient(endpoint string, exec func(ctx context.Context, script string) error) *Client {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return &Client{Endpoint: strings.TrimRight(endpoint, "/"), HTTP: &http.Client{Timeout: 4 * time.Minute}, Exec: exec, suffix: hex.EncodeToString(b)}
}

// name returns a unique name for this run.
func (c *Client) name(base string) string { return "pb-" + base + "-" + c.suffix }

func credential(service string) string {
	return "AWS4-HMAC-SHA256 Credential=test/20260101/us-east-1/" + service + "/aws4_request, SignedHeaders=host, Signature=00"
}

// resp is one HTTP answer.
type resp struct {
	Status int
	Body   string
	Header http.Header
}

func (r resp) ok() bool { return r.Status >= 200 && r.Status < 300 }

func (c *Client) do(ctx context.Context, method, path, service string, body []byte, header map[string]string) (resp, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.Endpoint+path, bytes.NewReader(body))
	if err != nil {
		return resp{}, err
	}
	req.Header.Set("Authorization", credential(service))
	for k, v := range header {
		req.Header.Set(k, v)
	}
	r, err := c.HTTP.Do(req)
	if err != nil {
		return resp{}, err
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	return resp{Status: r.StatusCode, Body: string(b), Header: r.Header}, nil
}

// query calls an AWS Query-protocol action (EC2, RDS, SQS, SNS, IAM, ELBv2, ElastiCache).
func (c *Client) query(ctx context.Context, service, version, action string, params map[string]string) (resp, error) {
	v := url.Values{"Action": {action}, "Version": {version}}
	for k, val := range params {
		v.Set(k, val)
	}
	return c.do(ctx, http.MethodPost, "/", service, []byte(v.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
}

// jsonCall calls a JSON-protocol target (DynamoDB, WAFv2).
func (c *Client) jsonCall(ctx context.Context, service, target, contentType string, body any) (resp, error) {
	b, _ := json.Marshal(body)
	return c.do(ctx, http.MethodPost, "/", service, b, map[string]string{"X-Amz-Target": target, "Content-Type": contentType})
}

// xmlBetween returns the text between <tag> and </tag> in s, or "".
func xmlBetween(s, tag string) string {
	a := strings.Index(s, "<"+tag+">")
	if a < 0 {
		return ""
	}
	a += len(tag) + 2
	b := strings.Index(s[a:], "</"+tag+">")
	if b < 0 {
		return ""
	}
	return s[a : a+b]
}

// A Probe observes one or more resource types.
type Probe struct {
	Name          string
	ResourceTypes []string
	Run           func(ctx context.Context, c *Client) Observation
}

// apiOnly and friends keep the probes' return statements short and their evidence uniform.
func realBackend(evidence string) Observation {
	return Observation{Level: providers.LocalRealBackend, Evidence: evidence}
}
func apiOnly(evidence string) Observation {
	return Observation{Level: providers.LocalAPIOnly, Evidence: evidence}
}
func notEmulated(evidence string) Observation {
	return Observation{Level: providers.LocalNotEmulated, Evidence: evidence}
}

// RunAll runs every probe and returns one observation per resource type, sorted by key
// when encoded. A probe that panics or errors is an api_only/not_emulated answer with
// the reason, never a crash and never an over-claim.
func RunAll(ctx context.Context, c *Client, probes []Probe) map[string]Observation {
	out := map[string]Observation{}
	for _, p := range probes {
		o := safeRun(ctx, c, p)
		for _, rt := range p.ResourceTypes {
			out[rt] = o
		}
	}
	return out
}

func safeRun(ctx context.Context, c *Client, p Probe) (o Observation) {
	defer func() {
		if r := recover(); r != nil {
			o = apiOnly(fmt.Sprintf("probe %s did not complete: %v", p.Name, r))
		}
	}()
	return p.Run(ctx, c)
}

// Load reads a recorded Coverage file.
func Load(path string) (Coverage, error) {
	var cov Coverage
	b, err := os.ReadFile(path)
	if err != nil {
		return cov, err
	}
	return cov, json.Unmarshal(b, &cov)
}

// Marshal encodes cov deterministically (map keys sorted by encoding/json) with a final newline.
func Marshal(cov Coverage) ([]byte, error) {
	b, err := json.MarshalIndent(cov, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Change is one line of a coverage diff.
type Change struct {
	ResourceType  string
	Before, After Observation
	Kind          string // "added", "removed", "level", "evidence"
}

func (ch Change) String() string {
	switch ch.Kind {
	case "added":
		return fmt.Sprintf("+ %s: %s (%s)", ch.ResourceType, ch.After.Level, ch.After.Evidence)
	case "removed":
		return fmt.Sprintf("- %s: was %s", ch.ResourceType, ch.Before.Level)
	case "level":
		return fmt.Sprintf("~ %s: %s -> %s (%s)", ch.ResourceType, ch.Before.Level, ch.After.Level, ch.After.Evidence)
	}
	return fmt.Sprintf("~ %s: %s, evidence changed: %q -> %q", ch.ResourceType, ch.After.Level, ch.Before.Evidence, ch.After.Evidence)
}

// Diff compares a recorded Coverage with a fresh one. A change of level is the
// important kind: a regression in Floci itself shows up as real_backend -> api_only.
func Diff(before, after Coverage) []Change {
	var out []Change
	if before.FlociImage != after.FlociImage {
		out = append(out, Change{ResourceType: "(floci image)", Kind: "level",
			Before: Observation{Level: "image", Evidence: before.FlociImage}, After: Observation{Level: "image", Evidence: after.FlociImage}})
	}
	if before.Lab != after.Lab {
		out = append(out, Change{ResourceType: "(lab config)", Kind: "evidence",
			Before: Observation{Evidence: fmt.Sprintf("%+v", before.Lab)}, After: Observation{Evidence: fmt.Sprintf("%+v", after.Lab)}})
	}
	keys := map[string]bool{}
	for k := range before.Services {
		keys[k] = true
	}
	for k := range after.Services {
		keys[k] = true
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	for _, k := range sorted {
		b, hadB := before.Services[k]
		a, hadA := after.Services[k]
		switch {
		case !hadB:
			out = append(out, Change{ResourceType: k, After: a, Kind: "added"})
		case !hadA:
			out = append(out, Change{ResourceType: k, Before: b, Kind: "removed"})
		case b.Level != a.Level:
			out = append(out, Change{ResourceType: k, Before: b, After: a, Kind: "level"})
		case b.Evidence != a.Evidence:
			out = append(out, Change{ResourceType: k, Before: b, After: a, Kind: "evidence"})
		}
	}
	return out
}
