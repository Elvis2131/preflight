// Package repo turns a generated Terraform bundle into a repository a person can take into their
// own pipeline (PC-177): organised by concern, with tests, a CI workflow and a README.
//
// The rule that matters: the export IS the bundle that ran on the local lab. Every resource block
// is carried over byte for byte (TestResourceBlocksAreByteIdentical); the files are only split by
// concern, and the provider configuration is the one thing that differs: the lab's provider block
// switches between the local AWS and the real one, the export keeps only the real one and takes its
// credentials from the user's environment. No credential is ever written into the repository
// (TestNoCredentialsAnywhere), and none is accepted as input.
//
// Honest limits, written into the generated README as well:
//   - Resources are organised into files per concern, not nested modules: nesting would change
//     resource addresses and references, so what ran locally would no longer be what is handed over.
//   - The tests run in plan mode against a mocked provider (so they need no credentials) and check
//     the properties the design states: encryption, Multi-AZ, public access. They do not prove the
//     deployment works on AWS; applying the same code to the local AWS does that, as far as the
//     local AWS goes (the export gate).
//   - Services the generator cannot yet emit, and what a written one still needs (a load balancer without a target), are
//     listed under "Not included".
package repo

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
	"preflight/generate"
)

// Meta says where the export came from.
type Meta struct {
	// Name is the design's name, for the README.
	Name string
	// SessionID and Version identify the Preflight report the design was assessed in.
	SessionID string
	Version   int
}

// Repo is the exported repository.
type Repo struct {
	// Files maps a repo-relative path (forward slashes) to its contents.
	Files map[string][]byte
	// Omitted is everything the repo lacks, by node ID: the nodes the generator could not emit, and what the ones it
	// did emit still need (Incomplete).
	Omitted []generate.Unsupported
	// Checks lists, in words, what the generated tests assert.
	Checks []string
	// Concerns maps each file to the resource addresses it holds.
	Concerns map[string][]string
}

// ErrNothingToExport is returned for a design that generated no resources.
var ErrNothingToExport = errors.New("repo: the design generated no resources, so there is nothing to export")

type block struct {
	addr, typ string
	text      string
}

const nodeMarker = "# preflight:node "

// splitMain cuts main.tf at its "# preflight:node" markers. Each block's text is kept exactly.
func splitMain(src []byte) (preamble string, blocks []block) {
	lines := strings.SplitAfter(string(src), "\n")
	var cur *block
	var buf strings.Builder
	flush := func() {
		if cur != nil {
			cur.text = strings.TrimSpace(buf.String())
			blocks = append(blocks, *cur)
		} else {
			preamble = strings.TrimSpace(buf.String())
		}
		buf.Reset()
	}
	for _, l := range lines {
		if strings.HasPrefix(l, nodeMarker) {
			flush()
			addr := strings.TrimSpace(strings.TrimPrefix(l, nodeMarker))
			typ, _, _ := strings.Cut(addr, ".")
			cur = &block{addr: addr, typ: typ}
		}
		buf.WriteString(l)
	}
	flush()
	return preamble, blocks
}

// concernOf names the file a resource type belongs in.
func concernOf(typ string) string {
	switch {
	case strings.HasPrefix(typ, "aws_route53"):
		return "dns.tf"
	case strings.HasPrefix(typ, "aws_iam"):
		return "identity.tf"
	case strings.HasPrefix(typ, "aws_lambda") || strings.HasPrefix(typ, "aws_lb") || typ == "aws_instance" || strings.HasPrefix(typ, "aws_eks") || typ == "aws_ecs_service":
		return "compute.tf"
	case typ == "aws_db_instance" || typ == "aws_db_subnet_group" || strings.HasPrefix(typ, "aws_rds_cluster") || typ == "aws_dynamodb_table" || strings.HasPrefix(typ, "aws_elasticache") || typ == "aws_s3_bucket":
		return "data.tf"
	case typ == "aws_sqs_queue" || typ == "aws_sns_topic":
		return "messaging.tf"
	case typ == "aws_vpc" || typ == "aws_subnet" || typ == "aws_internet_gateway" || typ == "aws_nat_gateway" || typ == "aws_eip" || strings.HasPrefix(typ, "aws_vpc_endpoint") ||
		strings.HasPrefix(typ, "aws_route_table") || strings.HasPrefix(typ, "aws_security_group") || strings.HasPrefix(typ, "aws_network_acl") || strings.HasPrefix(typ, "aws_default_"):
		return "network.tf"
	}
	return "main.tf"
}

// realProviders is the export's provider configuration: the real AWS only. Region comes from a
// variable; credentials come from the user's environment (AWS_PROFILE, AWS_ACCESS_KEY_ID, an SSO
// session, an instance role...) and appear nowhere in the repository.
const realProviders = `# Provider configuration for deploying to AWS.
#
# Credentials are NOT set here and never should be: Terraform and OpenTofu read them from your
# environment (AWS_PROFILE, AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY, an SSO session, or the role
# of the machine that runs this).
terraform {
  required_version = ">= 1.8.0"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.0"
    }
  }
}

provider "aws" {
  region = var.region
}
`

// Build assembles the repository for a design whose bundle is b.
func Build(doc core.CanvasDocument, b generate.Bundle, m Meta) (Repo, error) {
	mainSrc, ok := b.Files["main.tf"]
	if !ok {
		return Repo{}, ErrNothingToExport
	}
	preamble, blocks := splitMain(mainSrc)
	if len(blocks) == 0 && preamble == "" {
		return Repo{}, ErrNothingToExport
	}
	files := map[string][]byte{}
	concerns := map[string][]string{}
	byFile := map[string][]string{}
	if preamble != "" {
		byFile["main.tf"] = append(byFile["main.tf"], preamble)
	}
	for _, bl := range blocks {
		f := concernOf(bl.typ)
		byFile[f] = append(byFile[f], bl.text)
		concerns[f] = append(concerns[f], bl.addr)
	}
	for f, texts := range byFile {
		files[f] = []byte(strings.Join(texts, "\n\n") + "\n")
		sort.Strings(concerns[f])
	}

	// Carried over unchanged: the variables, the outputs and Preflight's design annotations.
	for _, name := range []string{"variables.tf", "outputs.tf", "preflight.tf"} {
		if data, ok := b.Files[name]; ok {
			files[name] = append([]byte(nil), data...)
		}
	}
	files["providers.tf"] = []byte(realProviders)

	vars, err := requiredVariables(files["variables.tf"])
	if err != nil {
		return Repo{}, err
	}
	asserts := keyAssertions(blocks)
	testFile, err := planTest(vars, asserts)
	if err != nil {
		return Repo{}, err
	}
	files["tests/design.tftest.hcl"] = testFile
	files[".tflint.hcl"] = []byte(tflintConfig)
	files[".gitignore"] = []byte(gitignore)
	files[".github/workflows/ci.yml"] = []byte(ciWorkflow)
	files["terraform.tfvars.example"] = tfvarsExample(vars)

	omitted := append(append([]generate.Unsupported(nil), b.Unsupported...), b.Incomplete...)
	sort.SliceStable(omitted, func(i, j int) bool { return omitted[i].NodeID < omitted[j].NodeID })
	r := Repo{Files: files, Omitted: omitted, Concerns: concerns}
	for _, a := range asserts {
		r.Checks = append(r.Checks, a.message)
	}
	files["README.md"] = readme(doc, m, r, vars)
	return r, nil
}

// ---- variables and tests ---------------------------------------------------------------------

type variable struct {
	name, typ, description string
	sensitive              bool
}

// requiredVariables lists the variables with no default, in file order.
func requiredVariables(src []byte) ([]variable, error) {
	f, diags := hclsyntax.ParseConfig(src, "variables.tf", hcl.InitialPos)
	if diags.HasErrors() {
		return nil, fmt.Errorf("repo: variables.tf does not parse: %s", diags.Error())
	}
	var out []variable
	for _, blk := range f.Body.(*hclsyntax.Body).Blocks {
		if blk.Type != "variable" || len(blk.Labels) != 1 {
			continue
		}
		if _, has := blk.Body.Attributes["default"]; has {
			continue
		}
		v := variable{name: blk.Labels[0]}
		if a, ok := blk.Body.Attributes["type"]; ok {
			v.typ = strings.TrimSpace(string(a.Expr.Range().SliceBytes(src)))
		}
		if a, ok := blk.Body.Attributes["description"]; ok {
			if val, d := a.Expr.Value(nil); !d.HasErrors() && val.Type() == cty.String {
				v.description = val.AsString()
			}
		}
		if a, ok := blk.Body.Attributes["sensitive"]; ok {
			if val, d := a.Expr.Value(nil); !d.HasErrors() && val.Type() == cty.Bool {
				v.sensitive = val.True()
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// namedPlaceholders are values for variables whose provider argument only accepts certain values:
// the provider checks enums and formats even when it is mocked, so "placeholder" would fail the
// plan. They are matched on the variable's name and are for the tests only.
var namedPlaceholders = []struct {
	prefix, suffix, value string
}{
	{"", "region", `"us-east-1"`},
	{"aws_route53_record_", "_type", `"A"`},
	{"aws_route53_record_", "_ttl", `60`},
	{"aws_route53_record_", "_records", `["192.0.2.1"]`},
	{"aws_dynamodb_table_", "_attribute_type", `"S"`},
	{"aws_dynamodb_table_", "_billing_mode", `"PAY_PER_REQUEST"`},
	{"aws_lambda_function_", "_runtime", `"python3.12"`},
	{"aws_lambda_function_", "_role", `"arn:aws:iam::123456789012:role/placeholder"`},
	{"aws_db_instance_", "_engine", `"postgres"`},
	{"aws_db_instance_", "_instance_class", `"db.t3.micro"`},
	{"aws_db_instance_", "_allocated_storage", `20`},
	{"aws_nat_gateway_", "_allocation_id", `"eipalloc-00000000000000000"`},
}

// placeholder is a value that satisfies a variable's name and type, for the tests only.
func placeholder(name, typ string) (string, error) {
	for _, n := range namedPlaceholders {
		if strings.HasPrefix(name, n.prefix) && strings.HasSuffix(name, n.suffix) && (n.prefix != "" || name == n.suffix) {
			return n.value, nil
		}
	}
	return placeholderForType(typ)
}

func placeholderForType(typ string) (string, error) {
	switch typ {
	case "string":
		return `"placeholder"`, nil
	case "number":
		return "1", nil
	case "bool":
		return "false", nil
	case "list(string)":
		return `["placeholder"]`, nil
	case "set(string)":
		return `["placeholder"]`, nil
	case "map(string)":
		return `{ key = "placeholder" }`, nil
	}
	return "", fmt.Errorf("repo: no test value for a variable of type %q", typ)
}

type assertion struct {
	cond, message string
}

// keyAttrs are the arguments worth asserting, when the design states them as a literal.
var keyAttrs = []string{
	"storage_encrypted", "multi_az", "publicly_accessible", "deletion_protection", "backup_retention_period",
	"enable_dns_support", "enable_dns_hostnames", "map_public_ip_on_launch",
}

// keyAssertions finds literal values the design states for the properties that matter. Only literals
// count: an argument that is a variable or a reference is not a statement the design made.
func keyAssertions(blocks []block) []assertion {
	var out []assertion
	for _, bl := range blocks {
		f, diags := hclsyntax.ParseConfig([]byte(bl.text), bl.addr, hcl.InitialPos)
		if diags.HasErrors() {
			continue
		}
		for _, blk := range f.Body.(*hclsyntax.Body).Blocks {
			if blk.Type != "resource" || len(blk.Labels) != 2 {
				continue
			}
			addr := blk.Labels[0] + "." + blk.Labels[1]
			for _, name := range keyAttrs {
				a, ok := blk.Body.Attributes[name]
				if !ok {
					continue
				}
				val, d := a.Expr.Value(nil)
				if d.HasErrors() || val.IsNull() {
					continue
				}
				switch val.Type() {
				case cty.Bool:
					out = append(out, assertion{
						cond:    fmt.Sprintf("%s.%s == %t", addr, name, val.True()),
						message: fmt.Sprintf("%s: %s is %t in the design", addr, name, val.True()),
					})
				case cty.Number:
					n, _ := val.AsBigFloat().Int64()
					out = append(out, assertion{
						cond:    fmt.Sprintf("%s.%s == %d", addr, name, n),
						message: fmt.Sprintf("%s: %s is %d in the design", addr, name, n),
					})
				}
			}
			// Encryption at rest on a table is a nested block.
			for _, nb := range blk.Body.Blocks {
				if nb.Type != "server_side_encryption" {
					continue
				}
				if a, ok := nb.Body.Attributes["enabled"]; ok {
					if val, d := a.Expr.Value(nil); !d.HasErrors() && val.Type() == cty.Bool {
						out = append(out, assertion{
							cond:    fmt.Sprintf("%s.server_side_encryption[0].enabled == %t", addr, val.True()),
							message: fmt.Sprintf("%s: server-side encryption is %t in the design", addr, val.True()),
						})
					}
				}
			}
		}
	}
	return out
}

// planTest writes the test file: a mocked AWS provider, placeholder values for the variables the
// design leaves open, and one run that plans the configuration and asserts what the design states.
func planTest(vars []variable, asserts []assertion) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("# Plan-mode checks, generated by Preflight. They run against a mocked AWS provider, so they\n")
	b.WriteString("# need no credentials and create nothing. They check that the code still states what the\n")
	b.WriteString("# design stated; they do not prove a deployment works.\n")
	b.WriteString("mock_provider \"aws\" {}\n\n")
	if len(vars) > 0 {
		b.WriteString("variables {\n")
		for _, v := range vars {
			val, err := placeholder(v.name, v.typ)
			if err != nil {
				return nil, fmt.Errorf("%w (variable %s)", err, v.name)
			}
			fmt.Fprintf(&b, "  %s = %s\n", v.name, val)
		}
		b.WriteString("}\n\n")
	}
	b.WriteString("run \"design_holds\" {\n  command = plan\n")
	for _, a := range asserts {
		fmt.Fprintf(&b, "\n  assert {\n    condition     = %s\n    error_message = %q\n  }\n", a.cond, a.message)
	}
	b.WriteString("}\n")
	return hclwrite.Format(b.Bytes()), nil
}

func tfvarsExample(vars []variable) []byte {
	var b bytes.Buffer
	b.WriteString("# Copy to terraform.tfvars and fill in. terraform.tfvars is git-ignored; this file holds no values.\n")
	b.WriteString("# Passwords and other secrets are better supplied as TF_VAR_<name> environment variables.\n\n")
	for _, v := range vars {
		d := v.description
		if d == "" {
			d = v.name
		}
		fmt.Fprintf(&b, "# %s\n# type: %s\n# %s = ...\n\n", d, v.typ, v.name)
	}
	return b.Bytes()
}

const tflintConfig = `# Built-in rules only, so tflint needs no plugin download.
plugin "terraform" {
  enabled = true
  preset  = "recommended"
}

# preflight.tf holds Preflight's design annotations in a local value that Terraform itself never reads.
rule "terraform_unused_declarations" {
  enabled = false
}
`

const gitignore = `# State and local files never belong in git.
.terraform/
*.tfstate
*.tfstate.*
crash.log
*.tfvars
*.tfvars.json
!terraform.tfvars.example
`

const ciWorkflow = `name: infrastructure

on:
  push:
  pull_request:

permissions:
  contents: read

jobs:
  check:
    name: ${{ matrix.tool }}
    runs-on: ubuntu-latest
    strategy:
      fail-fast: false
      matrix:
        tool: [opentofu, terraform]
    steps:
      - uses: actions/checkout@v4

      - name: Set up OpenTofu
        if: matrix.tool == 'opentofu'
        uses: opentofu/setup-opentofu@v1

      - name: Set up Terraform
        if: matrix.tool == 'terraform'
        uses: hashicorp/setup-terraform@v3
        with:
          terraform_wrapper: false

      - name: Set up tflint
        uses: terraform-linters/setup-tflint@v4

      - name: Format
        run: ${{ matrix.tool == 'opentofu' && 'tofu' || 'terraform' }} fmt -check -recursive

      - name: Init
        run: ${{ matrix.tool == 'opentofu' && 'tofu' || 'terraform' }} init -backend=false -input=false

      - name: Validate
        run: ${{ matrix.tool == 'opentofu' && 'tofu' || 'terraform' }} validate

      - name: Lint
        run: tflint --init && tflint

      - name: Test
        run: ${{ matrix.tool == 'opentofu' && 'tofu' || 'terraform' }} test
`

// ---- README ------------------------------------------------------------------------------------

func readme(doc core.CanvasDocument, m Meta, r Repo, vars []variable) []byte {
	var b bytes.Buffer
	name := m.Name
	if name == "" {
		name = "Exported design"
	}
	fmt.Fprintf(&b, "# %s\n\n", name)
	b.WriteString("Infrastructure code exported from Preflight. It works with OpenTofu and with Terraform (1.8 or newer).\n\n")
	if m.SessionID != "" {
		fmt.Fprintf(&b, "Generated from Preflight session `%s`", m.SessionID)
		if m.Version > 0 {
			fmt.Fprintf(&b, ", report version %d", m.Version)
		}
		b.WriteString(". Open that version in Preflight's Report mode to see the findings this design was assessed against.\n\n")
	}

	b.WriteString("## The architecture\n\n")
	b.WriteString("| Component | Service |\n|---|---|\n")
	nodes := append([]core.CanvasNode(nil), doc.Nodes...)
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	omitted, names := map[string]bool{}, map[string]string{}
	for _, o := range r.Omitted {
		omitted[o.NodeID] = !o.Incomplete
	}
	for _, n := range nodes {
		names[n.ID] = firstNonEmpty(n.Label, n.ID)
		if omitted[n.ID] {
			continue
		}
		fmt.Fprintf(&b, "| %s | `%s` |\n", mdEscape(firstNonEmpty(n.Label, n.ID)), n.ServiceID)
	}
	b.WriteString("\nThe resources are organised by concern:\n\n")
	files := make([]string, 0, len(r.Concerns))
	for f := range r.Concerns {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		fmt.Fprintf(&b, "- `%s`: %s\n", f, strings.Join(wrapCode(r.Concerns[f]), ", "))
	}
	b.WriteString("\n`variables.tf` lists what the design does not state and you must supply; `outputs.tf` the values it exposes; `preflight.tf` holds Preflight's design annotations, which Terraform ignores.\n\n")

	if len(r.Omitted) > 0 {
		b.WriteString("## Not included\n\nThese parts of the design are NOT in this repository:\n\n")
		for _, o := range r.Omitted {
			fmt.Fprintf(&b, "- %s (`%s`): %s\n", mdEscape(names[o.NodeID]), o.NodeID, mdEscape(o.Reason))
		}
		b.WriteString("\n")
	}

	b.WriteString("## Deploying\n\n")
	b.WriteString("1. Give your shell AWS credentials the way you normally do (`AWS_PROFILE`, an SSO session, or access key variables). They are never stored in this repository.\n")
	b.WriteString("2. Copy `terraform.tfvars.example` to `terraform.tfvars` and fill in the values")
	if len(vars) > 0 {
		fmt.Fprintf(&b, " (%d inputs)", len(vars))
	}
	b.WriteString(". Supply passwords as `TF_VAR_<name>` environment variables instead of writing them down.\n")
	b.WriteString("3. Run `tofu init && tofu plan` (or `terraform init && terraform plan`), read the plan, then `apply`.\n\n")

	b.WriteString("## What the tests check\n\n")
	b.WriteString("`tofu test` / `terraform test` plans the configuration against a mocked AWS provider and asserts what the design stated:\n\n")
	if len(r.Checks) == 0 {
		b.WriteString("- The configuration plans. (The design stated no encryption, Multi-AZ or public-access setting that could be asserted as a literal.)\n")
	}
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "- %s\n", c)
	}
	b.WriteString("\nThe CI workflow (`.github/workflows/ci.yml`) runs, under both OpenTofu and Terraform: `fmt -check`, `init`, `validate`, `tflint` and `test`.\n\n")
	b.WriteString("These checks catch the code drifting from the design. They do not prove the deployment works on AWS, and they say nothing about performance or resilience.\n\n")
	b.WriteString("## Provenance\n\nThe resource definitions are exactly what Preflight applied to its local AWS emulator before exporting. Only the provider configuration differs: this repository uses the real AWS provider alone.\n")
	return b.Bytes()
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func mdEscape(s string) string { return strings.NewReplacer("|", "\\|", "\n", " ").Replace(s) }

func wrapCode(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = "`" + s + "`"
	}
	return out
}
