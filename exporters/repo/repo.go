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
//   - Services the generator cannot yet emit are listed under "Not included", what a written one still needs (a load balancer
//     without a target) under "Still to add", and a value of the drawing that no argument takes under a heading of its own.
package repo

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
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
	// Omitted is everything the repo lacks, by node ID: the nodes the generator could not emit, what the ones it did emit
	// still need (Incomplete), and the values of the drawing their code does not have (NotInCode).
	Omitted []generate.Unsupported
	// Open lists the values the design does not state, which a person has to supply.
	Open []OpenValue
	// Checks lists, in words, what the generated tests assert.
	Checks []string
}

// OpenValue is an input variable without a default, and the sentence that says which part it is for and what to put there.
type OpenValue struct {
	Name string `json:"name"`
	What string `json:"what"`
}

// ErrNothingToExport is returned for a design that generated no resources.
var ErrNothingToExport = errors.New("repo: the design generated no resources, so there is nothing to export")

// block is one part of the design in the code: the address and type of its resource, and the text up to the next part.
type block struct {
	addr, typ string
	text      string
}

var resourceLine = regexp.MustCompile(`^resource "([^"]+)" "([^"]+)" \{`)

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
			cur = &block{}
		} else if m := resourceLine.FindStringSubmatch(l); m != nil && cur != nil && cur.addr == "" {
			cur.typ, cur.addr = m[1], m[1]+"."+m[2]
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
	fileOf := map[string]string{} // by the address of a part
	byFile := map[string][]string{}
	if preamble != "" {
		byFile["main.tf"] = append(byFile["main.tf"], preamble)
	}
	for _, bl := range blocks {
		f := concernOf(bl.typ)
		byFile[f] = append(byFile[f], bl.text)
		fileOf[bl.addr] = f
	}
	for f, texts := range byFile {
		files[f] = []byte(strings.Join(texts, "\n\n") + "\n")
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
	files["tests/design.tftest.hcl"] = planTest(blocks, vars, asserts)
	files[".tflint.hcl"] = []byte(tflintConfig)
	files[".gitignore"] = []byte(gitignore)
	files[".github/workflows/ci.yml"] = []byte(ciWorkflow)
	files["terraform.tfvars.example"] = tfvarsExample(vars)

	omitted := append(append([]generate.Unsupported(nil), b.Unsupported...), b.Incomplete...)
	sort.SliceStable(omitted, func(i, j int) bool { return omitted[i].NodeID < omitted[j].NodeID })
	r := Repo{Files: files, Omitted: omitted}
	for _, v := range vars {
		r.Open = append(r.Open, OpenValue{Name: v.name, What: v.sentence()})
	}
	called := map[string]string{} // the label of a part, by its address
	for _, n := range doc.Nodes {
		called[b.Addresses[n.ID]] = strings.Join(strings.Fields(n.Label), " ")
	}
	for _, a := range asserts {
		r.Checks = append(r.Checks, firstNonEmpty(called[a.addr], a.addr)+": "+a.says)
	}
	files["README.md"] = readme(doc, m, r, vars, b.Addresses, fileOf)
	return r, nil
}

// ---- variables and tests ---------------------------------------------------------------------

type variable struct {
	name, typ, description string
	sensitive              bool
}

func (v variable) sentence() string { return firstNonEmpty(v.description, v.name) }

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

// assertion is one check of the exported tests. message is for the person who runs them and sees one fail; says is what it
// checks in the words of the drawing, for one who does not read code.
type assertion struct {
	cond, message string
	addr, says    string
}

// keyAttrs are the arguments worth asserting, when the design states them as a literal, and what each one says when it is true
// and when it is false. A number stands where %d is.
var keyAttrs = []struct{ name, on, off string }{
	{"storage_encrypted", "its storage is encrypted", "its storage is not encrypted"},
	{"multi_az", "it has a standby in another zone", "it has no standby in another zone"},
	{"publicly_accessible", "it has a public address", "it has no public address"},
	{"deletion_protection", "it is protected against deletion", "it is not protected against deletion"},
	{"backup_retention_period", "its backups are kept this many days: %d", ""},
	{"enable_dns_support", "DNS works in it", "DNS does not work in it"},
	{"enable_dns_hostnames", "what stands in it can get a DNS name", "what stands in it gets no DNS name"},
	{"map_public_ip_on_launch", "what starts in it gets a public address", "what starts in it gets no public address"},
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
			for _, k := range keyAttrs {
				name := k.name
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
					says := k.off
					if val.True() {
						says = k.on
					}
					out = append(out, assertion{
						addr: addr, says: says,
						cond:    fmt.Sprintf("%s.%s == %t", addr, name, val.True()),
						message: fmt.Sprintf("%s: %s is %t in the design", addr, name, val.True()),
					})
				case cty.Number:
					n, _ := val.AsBigFloat().Int64()
					out = append(out, assertion{
						addr: addr, says: fmt.Sprintf(k.on, n),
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
						says := "its setting for encryption is off"
						if val.True() {
							says = "its setting for encryption is on"
						}
						out = append(out, assertion{
							addr: addr, says: says,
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
func planTest(blocks []block, vars []variable, asserts []assertion) []byte {
	var b bytes.Buffer
	b.WriteString("# Plan-mode checks, generated by Preflight. They run against a mocked AWS provider, so they\n")
	b.WriteString("# need no credentials and create nothing. They check that the code still states what the\n")
	b.WriteString("# design stated; they do not prove a deployment works.\n")
	b.WriteString(mockedProvider(blocks))
	if len(vars) > 0 {
		b.WriteString("variables {\n")
		for _, v := range vars {
			fmt.Fprintf(&b, "  %s = %s\n", v.name, testValue(v))
		}
		b.WriteString("}\n\n")
	}
	b.WriteString("run \"design_holds\" {\n  command = plan\n")
	for _, a := range asserts {
		fmt.Fprintf(&b, "\n  assert {\n    condition     = %s\n    error_message = %q\n  }\n", a.cond, a.message)
	}
	b.WriteString("}\n")
	return hclwrite.Format(b.Bytes())
}

// tfvarsExample lists every value a person has to supply, each with the sentence of its variable. It assigns nothing.
func tfvarsExample(vars []variable) []byte {
	var b bytes.Buffer
	if len(vars) == 0 {
		return []byte("# The design states every value that is needed. variables.tf has what you can still change, such as the region.\n")
	}
	b.WriteString("# The values the design does not state. Copy this file to terraform.tfvars, take away the # and fill them in.\n")
	b.WriteString("# Text stands in quotes, a number stands alone, and a list stands in brackets: [\"one\", \"two\"].\n")
	b.WriteString("# Git ignores terraform.tfvars. A password is better set in your shell than written in a file.\n\n")
	for _, v := range vars {
		if v.sensitive {
			fmt.Fprintf(&b, "# %s\n# The name of that variable is TF_VAR_%s.\n\n", v.sentence(), v.name)
			continue
		}
		fmt.Fprintf(&b, "# %s\n# %s = ...\n\n", v.sentence(), v.name)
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

func readme(doc core.CanvasDocument, m Meta, r Repo, vars []variable, addresses, fileOf map[string]string) []byte {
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

	type part struct{ file, name, addr string }
	parts, code := []part{}, map[string]string{} // code is what a part is called beside its name
	names := map[string]string{}
	for _, n := range doc.Nodes {
		names[n.ID] = strings.Join(strings.Fields(firstNonEmpty(n.Label, n.ID)), " ")
		code[n.ID] = firstNonEmpty(addresses[n.ID], n.ServiceID)
		if addr := addresses[n.ID]; addr != "" {
			parts = append(parts, part{fileOf[addr], names[n.ID], addr})
		}
	}
	sort.Slice(parts, func(i, j int) bool {
		if parts[i].file != parts[j].file {
			return parts[i].file < parts[j].file
		}
		if parts[i].name != parts[j].name {
			return parts[i].name < parts[j].name
		}
		return parts[i].addr < parts[j].addr
	})
	b.WriteString("## The architecture\n\n")
	b.WriteString("| Component | In the code | File |\n|---|---|---|\n")
	for _, p := range parts {
		fmt.Fprintf(&b, "| %s | `%s` | `%s` |\n", mdEscape(p.name), p.addr, p.file)
	}
	b.WriteString("\nA component can take more than one resource. The others stand right under it in the same file.\n\n")
	b.WriteString("`variables.tf` lists what the design does not state and you must supply; `outputs.tf` the values it exposes; `preflight.tf` holds Preflight's design annotations, which Terraform ignores.\n\n")

	for _, section := range []struct {
		heading, intro string
		has            func(generate.Unsupported) bool
	}{
		{"Not included", "These parts of the design are not in this repository:", func(o generate.Unsupported) bool { return !o.Incomplete }},
		{"Still to add", "These parts are in the code, and each still needs what is said here:", func(o generate.Unsupported) bool { return o.Incomplete && !o.NotInCode }},
		{"In the drawing, and not in the code", "", func(o generate.Unsupported) bool { return o.NotInCode }},
	} {
		var lines []string
		for _, o := range r.Omitted {
			if !section.has(o) {
				continue
			}
			line := "- " + mdEscape(names[o.NodeID])
			if c := code[o.NodeID]; c != "" {
				line += " (`" + c + "`)"
			}
			lines = append(lines, line+": "+strings.TrimSuffix(mdEscape(o.Reason), ".")+".\n")
		}
		if len(lines) == 0 {
			continue
		}
		b.WriteString("## " + section.heading + "\n\n")
		if section.intro != "" {
			b.WriteString(section.intro + "\n\n")
		}
		b.WriteString(strings.Join(lines, "") + "\n")
	}

	b.WriteString("## Deploying\n\n")
	b.WriteString("1. Give your shell AWS credentials the way you normally do (`AWS_PROFILE`, an SSO session, or access key variables). They are never stored in this repository.\n")
	switch len(vars) {
	case 0:
		b.WriteString("2. The design states every value that is needed. `variables.tf` has what you can still change, such as the region.\n")
	case 1:
		b.WriteString("2. Copy `terraform.tfvars.example` to `terraform.tfvars` and fill in the one value it asks for.\n")
	default:
		fmt.Fprintf(&b, "2. Copy `terraform.tfvars.example` to `terraform.tfvars` and fill in the %d values it asks for. Supply passwords as `TF_VAR_<name>` environment variables instead of writing them down.\n", len(vars))
	}
	b.WriteString("3. Run `tofu init && tofu plan` (or `terraform init && terraform plan`), read the plan, then `apply`.\n")
	b.WriteString("4. Commit `.terraform.lock.hcl`, which `init` writes, so that everyone works with the same provider.\n\n")
	b.WriteString("The state is a file on your computer until you configure a backend. Do that before a second person or a pipeline applies this code.\n\n")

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
	b.WriteString("## Provenance\n\nThe resource definitions are exactly the ones Preflight builds with on its local AWS emulator. The provider configuration differs: this repository uses the real AWS provider alone. The local build also lays a few settings of its own over the code, which are not in this repository: it switches off the triggers of functions, whose code is not there, and the protection that would keep a throwaway copy from being deleted. Whether that local build was run for this export is not recorded here: Preflight says it when it hands the export over.\n")
	return b.Bytes()
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func mdEscape(s string) string { return strings.NewReplacer("|", "\\|", "\n", " ").Replace(s) }
