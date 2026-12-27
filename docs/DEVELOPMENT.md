# Working on Preflight

Notes for people who change the code: where things are, and what to know about each part. The rules and the checks to run
are in [CONTRIBUTING](../CONTRIBUTING.md); what exists and how it was checked is in [the build log](STATUS.md).

## Layout

```
preflight/
├── CLAUDE.md        what the product is, its rules, and how to work on it
├── docs/            product brief, technical design, IR note, predicted vs. observed; docs/adr/ has the decisions
├── contracts/       the seven frozen JSON schemas (generated) and their changelog
├── contracts_test/  checks the schemas against sample documents
│
├── core/            the engine: every verdict comes from here. No I/O, no provider names
├── ingest/          turns Terraform files or a canvas drawing into the model core reads
├── providers/       what AWS and Azure services do, as data with a citation: mappings, service records, connections
├── pricing/         stored AWS price snapshots, and what AWS says is free. No network code
├── render/          draws the graph (Graphviz) and prints the PDF (headless Chromium)
├── server/          HTTP API, MCP tools and the SQLite store
├── cmd/             the three programs (assessd, reasond, runnerd), the generators and the checking tools
│
├── canvas/          the main screen: draw a design, test it, see what breaks (React)
├── viewer/          a small read-only page for the versions of a session (React)
├── ui/              a doc.go only
│
├── reason/          language-model explanations, added after an assessment and never part of it
├── llmendpoint/     which language-model address and key name a person may set
├── codeanalysis/    suspected risks in the user's own app code, by a language model; a local test decides
├── codeprivacy/     consent, removal of secrets and the log of what was sent, before any code leaves
│
├── generate/        turns a canvas design into an OpenTofu bundle
├── applyerr/        ties an error of an OpenTofu apply to the box on the canvas it is about
├── exporters/       chaos experiments (FIS, Litmus), a CALM document, and a repository to download
├── validate/        real runs: local stand-ins (rung 1), the local AWS emulator Floci (rung 2), a real account (rung 3)
├── samples/         code to try Preflight with: small order apps, the fleet tracking sample, a Floci that can run functions
│
├── golden/          the reference architecture, clean and deliberately broken, for both clouds; templates; expected results
├── demo/            recorded agent runs and the exported region-loss experiment
├── tests/           AWS conformance tests, the value-mutation sweep, the check of the container image, helpers for other tests
├── Dockerfile       one image with the canvas and the programs; compose.yaml runs it (docs/DOCKER.md)
└── reasond          a compiled copy of cmd/reasond; nothing in the repository uses it
```

## When to reopen a decision

Conditions that reopen a settled decision. Recorded here, outside the decision log, so
they are findable by someone who is not already reading the ADR they belong to.

- **ADR-002 (SQLite, not a graph DB)** — reopen if live-account discovery moves from
  speculative to committed scope, **or** if estates routinely exceed a comfortable
  in-memory graph size.
- **ADR-003 (three processes)** — a fourth process requires a *recorded, observed*
  failure domain. "An observed need, never anticipated."
- **ADR-005 (NVIDIA, no SDK)** — reopen if free-tier rate limiting becomes a product
  complaint rather than an occasional gap; if `reason/` is ever proposed to do more than
  annotate (this would violate invariant I3); or if the OpenAI-compatible request shape
  stops being a reliable common denominator.

## Working on the Go skeleton

```bash
go build ./...
go test ./...
go vet ./...
```

Three entry points exist and each is independently runnable:

```bash
go run ./cmd/assessd    # P1 — pure assessment engine, HTTP :8080 (PREFLIGHT_ASSESSD_PORT to override)
go run ./cmd/reasond    # P2 — LLM explanations, optional; without a key it answers 503
go run ./cmd/runnerd    # P3 — experiment runner and local runs, the only process ever permitted credentials
```

`golangci-lint run` checks the second half of I1 (`.golangci.yml`), and CI runs it. The
compiler half is proven by `core/boundary_test.go`.

## Working on the contract schemas

```bash
go run ./cmd/gen-contracts   # regenerates contracts/*.schema.json from core/'s Go structs
go test ./contracts_test/... # validates the generated schemas against contracts/samples/
```

The schemas are generated output, not hand-edited — if a schema looks wrong, fix the Go
struct in `core/` (its tags) and regenerate, never edit the `.schema.json` file directly.
See `contracts/CHANGELOG.md` for the versioning convention. One named gap remains in
the freeze (IR provenance is node-level, not the fully general per-field granularity
PRD §4 describes); `Finding.Dimensions`, the other original gap, was resolved by PC-17
(`finding.schema.json` 1.1.0).

## Working on the parser

```bash
go test ./ingest/...   # includes a real round-trip test against golden/aws
```

`ingest.Ingest(dir, registry, versionNumber)` parses a directory of `.tf` files,
maps resources through `providers/aws`'s registry, runs the Minimum Viable Graph check,
and returns either a real `core.IR` or a structured `InsufficientModel`. A relationship
expressed via a separate "association" resource (e.g. `aws_wafv2_web_acl_association`)
is handled by `providers.EdgeMapping` — declared as data, not a parser special case
— and consumed by `buildMappedEdge` in `ingest/build.go`.

## Working on Layer 1 structural analysis

```bash
go test ./core/internal/analyse/...   # hand-verified, core-independent (no preflight/core import at all)
go test ./core/... -run "SPOF|ZoneKill|RTORPO"   # end-to-end against the real golden bundles
```

`core/internal/analyse` has zero dependency on `preflight/core` by design — every
function takes/returns plain Go types, and `core/assess.go` is the only place results
get wrapped into `core.Assessment[T]`/`core.Provenance`. This is a hard architectural
rule, not a style preference: `core` is the sole public surface onto its own internal
packages (I1), and `core/internal/analyse` importing `core` back would be a real import
cycle — found the hard way while building this.

**PC-78 closed the substrate gap** SPOF/zone-kill were originally blocked on: VPC,
subnet (with real AZ placement), NAT gateway, and security group are now mapped
(`providers/aws/{vpc,subnet,nat_gateway,security_group}.yaml`) with real
`contained_in` edges. `core.ContainmentBlastRadius` (a reverse-reachability query,
distinct from `SimulateLoss` — see its own doc comment for why the two are genuinely
different graph problems) now reports real, hand-verified losses against the golden
bundle — verified as the COMPLETE expected set per AZ (`reflect.DeepEqual`, not just
"contains the node I expected"), across 4 distinct AZ scenarios in both bundles:

- `aws_subnet.public_a` → exactly `[aws_lb.payments, aws_nat_gateway.nat_a]`
- `aws_subnet.private_a` → exactly `[aws_eks_cluster.payments]`
- `aws_subnet.public_b`, clean vs broken → the case that actually shows defect 1
  through zone-kill (broken loses only the ALB placement; nat_b is already gone)
- `aws_subnet.data_a` → **PC-80 closed this gap**: `aws_db_subnet_group`/
  `aws_elasticache_subnet_group` are now mapped (`network_boundary`,
  `reference_edge_type: contained_in` — same pattern `aws_subnet` itself uses),
  giving RDS/ElastiCache real, two-hop containment visibility with zero changes to
  `ingest`/`core/internal/analyse` — both were already generic enough. Exactly
  `[aws_db_instance.payments, aws_db_subnet_group.payments,
  aws_elasticache_replication_group.payments, aws_elasticache_subnet_group.payments]`
  in both bundles (identical — neither bundle's own defects touch subnet placement).

`ContainmentBlastRadius` answers what a lost subnet touches. The `zone_loss` fault and the
`finding.zone-kill.<zone>` findings (`core/zone_loss.go`) lose every subnet in the zone together and
then say, for each component, whether it stops, keeps running in another zone, or cannot be decided:
- the zone comes from the subnet's `availability_zone`, as written or through a literal Terraform local;
- whether a service spreads over zones is provider data with a citation (`zone_spread` in `providers/aws/`);
- an EKS cluster from Terraform is judged by the subnets of its node groups and Fargate profiles (`workers`
  in `providers/aws/eks.yaml`), not by its own, which hold its control plane interfaces;
- an S3 bucket spreads over zones unless the design states a One Zone storage class for it (`in_classes` in
  `providers/aws/s3.yaml`; with no class stated the citation says what is assumed);
- a component that keeps running says nothing about capacity: how much is left is never claimed;
- with no zone information the answer is `not_assessable`.

**Remaining, still-honest gap**: entry-to-critical-node SPOF (dns/lb → database/cache/
queue) still correctly reports "no path" — Terraform doesn't encode application-level
connectivity (which security group rules allow) as a resource reference, and SG-to-SG
permission edges are an explicit, recorded scope exclusion of PC-78's own mapping (see
`providers/aws/security_group.yaml`'s own scope-decision comment). Security groups and
network ACLs are evaluated for each request instead (`core/trace.go`), along the traffic
paths a workload declares. See
`core/spof_golden_test.go`'s doc comment for the full account.

## Working on the four-dimension failure-mode model

```bash
go test ./core/... -run "FailureMode|DetectionState"   # structural + golden-bundle tests
```

`core.FailureMode` (CLAUDE.md §10's FM-xxx record) has four independently
not_assessable-capable dimensions — impact, likelihood, detectability, recoverability —
never combined into one severity number (checked structurally via reflection, not just
by convention). `core.DeriveLikelihood` always returns not_assessable for this analysis
layer — that is the correct, permanent answer per PC-17's own Conversation ("unknown
beats fabricated"), not a gap to fill in later. `Recoverability` reuses PC-14's
`RTOFeasibility`/`RPOFeasibility` directly rather than re-deriving anything.

## Working on the compliance engine

```bash
go test ./core/... -run TestComplianceCheck   # end-to-end against both real golden bundles
```

The rules of PCI DSS 4 and SOC 2 are listed in `core/compliance_pci_dss.go` and
`core/compliance_soc2.go`, each with whether a drawing can show it at all; two checks are
filed under CIS AWS without a CIS number (`core/compliance_cis_aws.go`). The first check,
and the pattern for the others, is
`core.RDSStorageEncryptionCheck` (`storage_encrypted`), verified against both golden
bundles (satisfied on `golden/aws`, unsatisfied on `golden/aws-broken`'s defect 2).
Never a bare pass/fail — `core.ComplianceStatus` is a 5-value enum
(`applicable | satisfied | partial | unsatisfied | not_assessable`). Every finding's
evidence carries resource address, attribute, and rationale (`core.EvidenceRef`,
extended in `finding.schema.json` 1.2.0). 100% deterministic: nothing in the
assessment path calls `reason/`.

**Honestly flagged, not silently decided**: the ticket names "CIS framework," but a
citable CIS AWS Foundations Benchmark control ID for RDS storage encryption was not
found via any accessible source (CIS's own benchmark text is paywalled). Verified
instead via Prowler's public, open-source check metadata, which maps this control to
PCI-DSS/AWS Security Best Practices/NIST/ISO 27001/HIPAA/GDPR — not confirmed CIS. Filed
under the frameworks actually verified rather than an invented CIS control number.

## Working on version diffing and the Assurance Delta

```bash
go test ./core/... -run "ComputeDelta|Scorecard|AssuranceDelta"
```

`core.ComputeDelta` classifies every finding into one of six kinds — never a signed
number or composite score — `improvement | regression | new_risk | unchanged |
not_assessable | resolved_risk` (PC-83 added `resolved_risk`, distinct from
`improvement`: an unknown resolving into known-good, not a known state getting
better), each carrying its own `Provenance`. Scoped deliberately to
compliance-shaped (plain-string) outcomes only: a structural finding's free-form
Outcome (e.g. zone-kill's "2 component(s) affected") has no defined ordering, and
inventing one to force a comparison would be the same fabricated-precision anti-pattern
CLAUDE.md §10 already warns against for severity scoring. All 6 delta kinds are
hand-verified against a small, realistic synthetic scorecard before being run against
the real golden fixtures, which naturally produce only the `improvement` case (both
bundles differ in one consistent direction, not a mixed bag) — `regression`/`new_risk`
are proven correct on the synthetic case, honestly, rather than forced out of two
bundles that don't happen to exercise them simultaneously.

The delta is worked out when a version is made, against the one before it, and is returned
with the answer. The versions are stored, the delta is not (`server/assess.go`).

## Working on the server

```bash
go test ./server/...
go run ./cmd/assessd   # HTTP :8080 — /healthz, POST /assess, MCP at /mcp (streamable HTTP)
```

`server.Assess` is the ONE implementation both `server.AssessHandler` (HTTP) and the
MCP `assess` tool call — proven by a test that exercises both entry points end to end
against independent stores and compares real output, not by reading the source and
trusting it. SQLite (ADR-002, WAL mode) persists sessions/versions; a session's second
`/assess` call produces Version N+1 with a real `assurance_delta` (PC-19) against N.

**A real bug, caught by actually registering the MCP tool, not by reading the SDK
docs**: `mcp.AddTool`'s generic form reflects the output type's `jsonschema` struct
tags via `google/jsonschema-go`, which parses that tag differently than
`invopop/jsonschema` (used by `cmd/gen-contracts`) does — it panics on the same
`required,minLength=1` syntax invopop treats as entirely valid (confirmed: `contracts/
*.schema.json` correctly has `minLength` applied). Worked around at the time by using
`any` for the MCP tool's output type — PC-93 has since replaced that workaround with
a real fix on all three tools (`assess`, `simulate`, `assess_canvas`): supplying
`Tool.InputSchema`/`OutputSchema` directly, reflected via the same `invopop/jsonschema`
call `cmd/gen-contracts` already uses, so the SDK's own broken reflection path (which,
per its real source, is only invoked when those fields are left `nil`) never runs at
all. `core/`'s frozen contract tags were never weakened.

**Two things named as explicit scope exclusions at the time, not silent gaps**:
- `graph` was always a stub string, never omitted or an error, pending PC-81 — PC-81
  has since landed real, deterministic SVG rendering (see the Status table above).
- `/simulate` was left out of this ticket for want of a specification. PC-82 gave it one
  and built it (`server/simulate.go`).

## Working on the golden architecture

```bash
cd golden/aws          # or golden/aws-broken
terraform init -backend=false
terraform validate
```

Neither variant has been applied to a real account. See [golden/README.md](../golden/README.md)
for the node-type map and the defect inventory.
