package locallab

// Floci's tfvars (ADR-008 section 5, PC-179). The generator never invents a value the
// design does not state: it declares each as an input variable with no default and
// leaves the deployer, or the local lab, to supply it. This file is the local lab's
// supplier. Every value it supplies is a Floci-only placeholder, reported on the Result
// as `assumed` (CLAUDE.md section 9) so nothing downstream mistakes one for a design
// statement, and none of them is ever read back by the assessment.
//
// A variable this file has no value for is not guessed: the run stops before any
// container starts, naming the variable and the canvas node it belongs to
// (CodeInputsMissing), instead of handing tofu a wall of "No value for required variable".

import (
	"archive/zip"
	"bytes"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"preflight/generate"
)

// StubZipName is the placeholder Lambda package the lab writes next to the bundle. It is
// a stub that answers 200; the real app arrives as a container (PC-168).
const StubZipName = "preflight-local-stub.zip"

// localRoleARN is a role ARN in Floci's account. Floci does not check that it exists.
const localRoleARN = "arn:aws:iam::" + FlociAccount + ":role/preflight-local"

// localCertificateARN has the form of a certificate in Floci's account. There is none behind it.
const localCertificateARN = "arn:aws:acm:us-east-1:" + FlociAccount + ":certificate/00000000-0000-0000-0000-000000000000"

// localKeyARN has the form of a KMS key in Floci's account. There is none behind it.
const localKeyARN = "arn:aws:kms:us-east-1:" + FlociAccount + ":key/00000000-0000-0000-0000-000000000000"

// FilledInput is one input variable the lab supplied, for the Result and the report.
type FilledInput struct {
	Variable string `json:"variable"`
	Address  string `json:"address,omitempty"`
	NodeID   string `json:"nodeId,omitempty"`
	Argument string `json:"argument"`
	// Value is the HCL literal supplied; "(hidden)" for a sensitive variable.
	Value string `json:"value"`
	// Provenance is always "assumed": a local placeholder the design never stated.
	Provenance string `json:"provenance"`
}

// localInput is one placeholder rule: the argument it fills, optionally limited to one
// resource type, and a function from the resource name to the HCL literal.
type localInput struct {
	resourceType string // "" matches any resource type
	argument     string
	value        func(name string) string
	sensitive    bool
}

func str(s string) func(string) string { return func(string) string { return fmt.Sprintf("%q", s) } }
func num(n int) func(string) string    { return func(string) string { return fmt.Sprint(n) } }
func named(prefix string) func(string) string {
	return func(name string) string { return fmt.Sprintf("%q", prefix+strings.ReplaceAll(name, "_", "-")) }
}

// short is such a name for a service that takes at most room characters, and only words with one sep between them: "A name cannot
// end with a hyphen or contain two consecutive hyphens." (Amazon ElastiCache API Reference, CreateReplicationGroup, fetched
// 2026-12-27) One that lost something on the way ends in a code of the whole, so that two of them stay apart.
func short(room int, sep string) func(string) string {
	return func(name string) string {
		words := strings.FieldsFunc(name, func(r rune) bool { return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') })
		full := strings.Join(append([]string{"preflight"}, words...), sep)
		if len(full) > room || strings.Join(words, "_") != name {
			full = fmt.Sprintf("%s%s%08x", strings.TrimRight(full[:min(len(full), room-9)], sep), sep, crc32.ChecksumIEEE([]byte(name)))
		}
		return fmt.Sprintf("%q", full)
	}
}

// localInputs is the whole table, in match order. Names are derived from the resource
// name so two resources of one type never collide.
var localInputs = []localInput{
	{"aws_db_instance", "engine", str("postgres"), false},
	{"aws_db_instance", "username", str("preflight"), false},
	{"aws_db_instance", "password", str("preflight-local-only"), true},
	{"aws_db_instance", "instance_class", str("db.t3.micro"), false},
	{"aws_db_instance", "allocated_storage", num(20), false},
	{"aws_db_instance", "final_snapshot_identifier", str(""), false}, // the local copy is thrown away
	{"aws_rds_cluster", "engine", str("aurora-postgresql"), false},
	{"aws_rds_cluster", "master_username", str("preflight"), false},
	{"aws_rds_cluster", "master_password", str("preflight-local-only"), true},
	{"aws_rds_cluster", "instance_class", str("db.t3.medium"), false},
	{"aws_rds_cluster", "instance_count", num(1), false},
	{"aws_rds_cluster", "final_snapshot_identifier", str(""), false},
	{"aws_instance", "ami", str("ami-12345678"), false}, // the image the probe starts (validate/locallab/probe)
	{"aws_instance", "instance_type", str("t3.micro"), false},
	{"aws_lb", "certificate_arn", str(localCertificateARN), false},
	{"aws_lb", "listener_port", num(80), false},
	{"aws_lb", "target_port", num(80), false},
	{"aws_lb", "listener_protocol", str("HTTP"), false}, // BuildInputs asks a Network Load Balancer for TCP
	{"aws_lb", "target_protocol", str("HTTP"), false},
	{"aws_nat_gateway", "allocation_id", str(fixtureEIPPrefix), false}, // BuildInputs substitutes the indexed token
	{"aws_route53_record", "zone_id", str(fixtureZone), false},
	{"aws_elasticache_subnet_group", "name", named("preflight-"), false},
	{"aws_route53_record", "name", str("app.preflight.local"), false},
	{"aws_route53_record", "type", str("A"), false},
	{"aws_route53_record", "ttl", num(60), false},
	{"aws_route53_record", "records", func(string) string { return `["192.0.2.1"]` }, false},
	{"aws_route53_record", "evaluate_target_health", func(string) string { return "false" }, false},
	{"aws_dynamodb_table", "name", named("preflight-"), false},
	{"aws_dynamodb_table", "hash_key", str("id"), false},
	{"aws_dynamodb_table", "billing_mode", str("PAY_PER_REQUEST"), false},
	{"aws_dynamodb_table", "attribute_type", str("S"), false},
	{"aws_lambda_function", "function_name", named("preflight-"), false},
	{"aws_lambda_function", "role", str(localRoleARN), false},
	{"aws_lambda_function", "filename", str(StubZipName), false},
	{"aws_lambda_function", "handler", str("index.handler"), false},
	{"aws_lambda_function", "runtime", str("python3.12"), false},
	{"aws_sqs_queue", "name", named("preflight-"), false},
	{"aws_sqs_queue", "max_receive_count", num(3), false}, // small, so that a person sees a message move without a long wait
	{"aws_elasticache_replication_group", "replication_group_id", short(40, "-"), false},
	{"aws_elasticache_replication_group", "node_type", str("cache.t3.micro"), false},
	{"aws_elasticache_replication_group", "num_cache_clusters", num(2), false},
	{"aws_eks_cluster", "name", named("preflight-"), false},
	{"aws_eks_cluster", "role_arn", str(localRoleARN), false},
	{"aws_eks_cluster", "machines_role", str(localRoleARN), false},
	{"aws_eks_cluster", "ami_type", str("AL2023_x86_64_STANDARD"), false},
	{"aws_eks_cluster", "secrets_key_arn", str(localKeyARN), false},
	{"aws_wafv2_web_acl", "scope", str("REGIONAL"), false},
	{"aws_cognito_user_pool", "name", named("preflight-"), false},
	{"aws_athena_workgroup", "name", named("preflight-"), false},
	{"aws_cloudwatch_event_bus", "name", named("preflight-"), false},
	{"aws_cloudwatch_event_bus", "*_event_pattern", func(string) string { return generate.EveryEvent }, false},
	{"aws_kinesis_stream", "name", named("preflight-"), false},
	{"aws_kinesis_stream", "stream_mode_details_stream_mode", str("ON_DEMAND"), false},
	{"aws_kinesis_stream", "starting_position", str("TRIM_HORIZON"), false},
	{"aws_kinesis_firehose_delivery_stream", "name", short(64, "-"), false},
	{"aws_kinesis_firehose_delivery_stream", "role_arn", str(localRoleARN), false},
	{"aws_kinesisanalyticsv2_application", "name", named("preflight-"), false},
	{"aws_kinesisanalyticsv2_application", "runtime_environment", str("FLINK-1_20"), false},
	{"aws_kinesisanalyticsv2_application", "service_execution_role", str(localRoleARN), false},
	{"aws_iot_topic_rule", "name", short(64, "_"), false},
	{"aws_iot_topic_rule", "role_arn", str(localRoleARN), false},
	{"aws_iot_topic_rule", "sql_*", str("SELECT * FROM '#'"), false}, // every message: the person's app has topics of its own
	{"aws_iot_topic_rule", "partition_key_*", str("$${topic()}"), false},
}

// answers reports whether the rule is about this argument of this type. An argument that ends in * is the start of several, and one
// that starts with * the end of several.
func (r localInput) answers(resourceType, argument string) bool {
	if r.resourceType != "" && r.resourceType != resourceType {
		return false
	}
	start, startsSeveral := strings.CutSuffix(r.argument, "*")
	end, endsSeveral := strings.CutPrefix(r.argument, "*")
	return r.argument == argument || startsSeveral && strings.HasPrefix(argument, start) || endsSeveral && strings.HasSuffix(argument, end)
}

// Stand-ins (fixtures): a few inputs name a resource that must already exist (a
// Route 53 record's hosted zone, a NAT gateway's Elastic IP) and the design states none.
// The lab provisions them first, with OpenTofu on the same Floci, so there is still one
// provisioning path, and substitutes their real IDs. A placeholder token stands in until
// that stage has run.
const (
	fixtureZone      = "fixture:zone"
	fixtureEIPPrefix = "fixture:eip:"
	fixtureZoneName  = "preflight.local"
)

// Fixtures describes the stand-ins a bundle needs.
type Fixtures struct {
	Zone bool
	EIPs int
}

// Any reports whether any stand-in is needed.
func (f Fixtures) Any() bool { return f.Zone || f.EIPs > 0 }

// HCL returns the stand-in configuration: plain resources and one output per ID.
func (f Fixtures) HCL() []byte {
	var b bytes.Buffer
	b.WriteString("# Written by Preflight's local lab (PC-179). Local stand-ins the design does not state.\n")
	// The same provider as the design's own bundle; without this, OpenTofu fetches the newest one as well.
	b.WriteString("terraform {\n  required_providers {\n    aws = {\n      source  = \"hashicorp/aws\"\n      version = \"~> 5.0\"\n    }\n  }\n}\n\n")
	if f.Zone {
		fmt.Fprintf(&b, "resource \"aws_route53_zone\" \"zone\" {\n  name = %q\n}\n\noutput \"zone\" {\n  value = aws_route53_zone.zone.zone_id\n}\n\n", fixtureZoneName)
	}
	for i := 0; i < f.EIPs; i++ {
		fmt.Fprintf(&b, "resource \"aws_eip\" \"eip_%d\" {\n  domain = \"vpc\"\n}\n\noutput \"eip_%d\" {\n  value = aws_eip.eip_%d.allocation_id\n}\n\n", i, i, i)
	}
	return b.Bytes()
}

// substituteFixtures replaces the placeholder tokens in tfvars with the stand-ins' real
// IDs (outputs: "zone", "eip_<n>").
func substituteFixtures(tfvars []byte, f Fixtures, outputs map[string]string) []byte {
	out := string(tfvars)
	if f.Zone {
		out = strings.ReplaceAll(out, `"`+fixtureZone+`"`, fmt.Sprintf("%q", outputs["zone"]))
	}
	for i := 0; i < f.EIPs; i++ {
		out = strings.ReplaceAll(out, fmt.Sprintf(`"%s%d"`, fixtureEIPPrefix, i), fmt.Sprintf("%q", outputs[fmt.Sprintf("eip_%d", i)]))
	}
	return []byte(out)
}

// declaredVariables returns the name of every variable the bundle declares, defaulted
// or not.
func declaredVariables(dir string) (map[string]bool, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.tf"))
	if err != nil {
		return nil, err
	}
	p := hclparse.NewParser()
	out := map[string]bool{}
	for _, f := range files {
		file, diags := p.ParseHCLFile(f)
		if diags.HasErrors() {
			return nil, fmt.Errorf("%s does not parse", filepath.Base(f))
		}
		if body, ok := file.Body.(*hclsyntax.Body); ok {
			for _, blk := range body.Blocks {
				if blk.Type == "variable" && len(blk.Labels) == 1 {
					out[blk.Labels[0]] = true
				}
			}
		}
	}
	return out, nil
}

// declaredInput is a variable block with no default.
type declaredInput struct {
	name string
	typ  string
}

// requiredInputs parses the bundle's .tf files and returns every variable without a
// default, sorted by name. A file that does not parse is an error, not a skip.
func requiredInputs(dir string) ([]declaredInput, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.tf"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	p := hclparse.NewParser()
	var out []declaredInput
	for _, f := range files {
		file, diags := p.ParseHCLFile(f)
		if diags.HasErrors() {
			return nil, fmt.Errorf("%s does not parse", filepath.Base(f))
		}
		body, ok := file.Body.(*hclsyntax.Body)
		if !ok {
			continue
		}
		for _, blk := range body.Blocks {
			if blk.Type != "variable" || len(blk.Labels) != 1 {
				continue
			}
			if _, hasDefault := blk.Body.Attributes["default"]; hasDefault {
				continue
			}
			typ := ""
			if a, ok := blk.Body.Attributes["type"]; ok {
				typ = strings.TrimSpace(string(a.Expr.Range().SliceBytes(file.Bytes)))
			}
			out = append(out, declaredInput{name: blk.Labels[0], typ: typ})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// networkLoadBalancers are the addresses of the load balancers that pass on TCP connections, and speak no HTTP.
func networkLoadBalancers(dir string) (map[string]bool, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.tf"))
	if err != nil {
		return nil, err
	}
	p := hclparse.NewParser()
	out := map[string]bool{}
	for _, f := range files {
		file, diags := p.ParseHCLFile(f)
		if diags.HasErrors() {
			return nil, fmt.Errorf("%s does not parse", filepath.Base(f))
		}
		body, ok := file.Body.(*hclsyntax.Body)
		if !ok {
			continue
		}
		for _, blk := range body.Blocks {
			if a := blk.Body.Attributes["load_balancer_type"]; a != nil && blk.Type == "resource" && len(blk.Labels) == 2 {
				if v, diags := a.Expr.Value(nil); !diags.HasErrors() && v.RawEquals(cty.StringVal("network")) {
					out[blk.Labels[0]+"."+blk.Labels[1]] = true
				}
			}
		}
	}
	return out, nil
}

// BuildInputs decides a value for every required input the bundle declares. addresses is
// the generator's node ID -> resource address map; it links each variable back to its
// canvas node. It returns the .auto.tfvars contents, what was filled, and the variables
// it had no value for. Pure: no I/O beyond reading the bundle directory.
func BuildInputs(dir, region string, addresses map[string]string) (tfvars []byte, filled []FilledInput, missing []FilledInput, fx Fixtures, err error) {
	inputs, err := requiredInputs(dir)
	if err != nil {
		return nil, nil, nil, fx, err
	}
	network, err := networkLoadBalancers(dir)
	if err != nil {
		return nil, nil, nil, fx, err
	}
	type owner struct{ prefix, resType, name, addr, node string }
	var owners []owner
	for node, addr := range addresses {
		t, n, ok := strings.Cut(addr, ".")
		if ok {
			owners = append(owners, owner{prefix: t + "_" + n + "_", resType: t, name: n, addr: addr, node: node})
		}
	}
	// Longest prefix first, so aws_db_instance_db_x_ is not shadowed by aws_db_instance_db_.
	sort.Slice(owners, func(i, j int) bool {
		if len(owners[i].prefix) != len(owners[j].prefix) {
			return len(owners[i].prefix) > len(owners[j].prefix)
		}
		return owners[i].prefix < owners[j].prefix
	})

	var b bytes.Buffer
	b.WriteString("# Written by Preflight's local lab (PC-179). Floci-only placeholders; none is a design statement.\n")
	for _, in := range inputs {
		if in.name == "region" {
			fmt.Fprintf(&b, "region = %q\n", region)
			filled = append(filled, FilledInput{Variable: in.name, Argument: "region", Value: fmt.Sprintf("%q", region), Provenance: "assumed"})
			continue
		}
		var o *owner
		for i := range owners {
			if strings.HasPrefix(in.name, owners[i].prefix) {
				o = &owners[i]
				break
			}
		}
		if o == nil {
			missing = append(missing, FilledInput{Variable: in.name, Provenance: "assumed"})
			continue
		}
		arg := strings.TrimPrefix(in.name, o.prefix)
		fi := FilledInput{Variable: in.name, Address: o.addr, NodeID: o.node, Argument: arg, Provenance: "assumed"}
		var rule *localInput
		for i := range localInputs {
			if localInputs[i].answers(o.resType, arg) {
				rule = &localInputs[i]
				break
			}
		}
		if rule == nil {
			missing = append(missing, fi)
			continue
		}
		var lit string
		switch {
		case o.resType == "aws_nat_gateway" && arg == "allocation_id":
			lit = fmt.Sprintf("%q", fmt.Sprintf("%s%d", fixtureEIPPrefix, fx.EIPs))
			fx.EIPs++
		case arg == "zone_id" && o.resType == "aws_route53_record":
			lit = fmt.Sprintf("%q", fixtureZone)
			fx.Zone = true
		case strings.HasSuffix(arg, "_protocol") && network[o.addr]:
			lit = `"TCP"`
		default:
			lit = rule.value(o.name)
		}
		fmt.Fprintf(&b, "%s = %s\n", in.name, lit)
		fi.Value = lit
		if strings.Contains(lit, "fixture:") {
			fi.Value = "(local stand-in)"
		}
		if rule.sensitive {
			fi.Value = "(hidden)"
		}
		filled = append(filled, fi)
	}
	sort.Slice(missing, func(i, j int) bool { return missing[i].Variable < missing[j].Variable })
	return b.Bytes(), filled, missing, fx, nil
}

// stubZip is the placeholder Lambda package: one Python file answering 200.
func stubZip() ([]byte, error) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.CreateHeader(&zip.FileHeader{Name: "index.py", Method: zip.Deflate}) // zero Modified: deterministic bytes
	if err != nil {
		return nil, err
	}
	if _, err := f.Write([]byte("def handler(event, context):\n    return {\"statusCode\": 200}\n")); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// inputsFileName is where the lab writes its tfvars. `.auto.tfvars` files load after
// terraform.tfvars, so the lab's values win over anything the bundle itself ships.
const inputsFileName = "zz_preflight_locallab.auto.tfvars"

// writeInputs writes the tfvars and, when a Lambda needs it, the stub package.
func writeInputs(dir string, tfvars []byte) error {
	if err := os.WriteFile(filepath.Join(dir, inputsFileName), tfvars, 0o600); err != nil {
		return err
	}
	if bytes.Contains(tfvars, []byte(StubZipName)) {
		z, err := stubZip()
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, StubZipName), z, 0o600)
	}
	return nil
}

// teardownOverrideFileName holds the lab-only resource overrides below.
const teardownOverrideFileName = "zz_preflight_locallab_teardown_override.tf"

// teardownSettings are the arguments the lab turns off in its throwaway copy so that
// `tofu destroy` can finish, by resource type. A database keeps AWS's default
// skip_final_snapshot = false (destroy fails without a snapshot name) and may state
// deletion_protection; a load balancer and a DynamoDB table may state their own
// deletion protection; a bucket goes only when it is empty, and test traffic fills it.
// Floci is thrown away, so the local run turns them off.
var teardownSettings = map[string][][2]string{
	"aws_db_instance":    {{"skip_final_snapshot", "true"}, {"deletion_protection", "false"}},
	"aws_rds_cluster":    {{"skip_final_snapshot", "true"}, {"deletion_protection", "false"}},
	"aws_lb":             {{"enable_deletion_protection", "false"}},
	"aws_dynamodb_table": {{"deletion_protection_enabled", "false"}},
	"aws_s3_bucket":      {{"force_destroy", "true"}},
}

// teardownOverrides returns an OpenTofu override file that makes the local copy of the
// design destroyable, and the entries to report (each tagged assumed). The override
// lives only in the lab's working directory: the bundle, and so any export, is
// untouched, and the safety defaults in an exported repo are not the lab's to change.
// Nil when no resource needs one.
func teardownOverrides(addresses map[string]string) ([]byte, []FilledInput) {
	type target struct{ node, addr string }
	var targets []target
	for node, addr := range addresses {
		typ, _, _ := strings.Cut(addr, ".")
		if _, ok := teardownSettings[typ]; ok {
			targets = append(targets, target{node, addr})
		}
	}
	if len(targets) == 0 {
		return nil, nil
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].addr < targets[j].addr })
	var b bytes.Buffer
	b.WriteString("# Written by Preflight's local lab (PC-179). Local-only: lets the throwaway environment be destroyed.\n")
	var filled []FilledInput
	for _, t := range targets {
		typ, name, _ := strings.Cut(t.addr, ".")
		fmt.Fprintf(&b, "resource %q %q {\n", typ, name)
		for _, kv := range teardownSettings[typ] {
			fmt.Fprintf(&b, "  %s = %s\n", kv[0], kv[1])
			filled = append(filled, FilledInput{Variable: "(local override)", Address: t.addr, NodeID: t.node,
				Argument: kv[0], Value: kv[1], Provenance: "assumed"})
		}
		b.WriteString("}\n\n")
	}
	return b.Bytes(), filled
}
