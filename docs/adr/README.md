# Decision log

Architecture Decision Records for Preflight. An ADR here is **the** record of a decision:
per CLAUDE.md §23, when a decision has already been made, cite the ADR rather than
re-deriving it, and treat a request to relax one as a request to reopen the ADR rather
than as a routine implementation choice.

| ADR | Decision | Status |
|---|---|---|
| [001](ADR-001-implementation-language-python-superseded.md) | Implementation language: Python | **Superseded by 004** |
| [002](ADR-002-storage-sqlite-not-neo4j.md) | Storage: SQLite (WAL), not a graph database | Accepted |
| [003](ADR-003-deployment-three-processes.md) | Deployment: three processes, split by failure domain | Accepted |
| [004](ADR-004-implementation-language-go-supersedes-adr-001.md) | Implementation language: Go 1.26+ | Accepted |
| [005](ADR-005-llm-provider-nvidia-direct-http-not-sdk.md) | LLM provider: NVIDIA API, direct `net/http`, no SDK | Accepted |
| [006](ADR-006-pricing-source-and-snapshot-model.md) | Pricing source: AWS Bulk Price List API, dated snapshots via `cmd/runnerd` | Accepted |
| [007](ADR-007-floci-local-engine.md) | Local engine: Floci for Rung 2, hidden OpenTofu, full rebuild on change, owned by P3 | Accepted |
| [008](ADR-008-hcl-ingest-preflight-annotations.md) | HCL ingest reads Preflight-authored annotations (`preflight.tf` locals) in generated bundles | Accepted |
| [009](ADR-009-connection-policy-and-evidence.md) | Connection policy: one evaluator, cited evidence, missing data is `not_assessable`, arrows show data flow | Accepted |
| [010](ADR-010-service-catalogue.md) | Service catalogue on the server: listed, reviewed and simulated are three separate claims | Accepted |
| [011](ADR-011-knowledge-upkeep.md) | Keeping the service records true: a machine may only propose to know less, and candidates are never activated | Accepted |
| [012](ADR-012-calls-to-provider-addresses.md) | Calls to a provider's own address: the caller's way out decides, never the called service's security group | Proposed |

Superseded ADRs stay in the log. Deleting one destroys the record of what was known when,
which is the only thing that makes a later reversal auditable rather than arbitrary.

## Revisit triggers, collected

Surfaced here as well as in each ADR, because a trigger nobody can find is not a trigger.

- **ADR-002 (SQLite):** live-account discovery moving from P2 to committed scope, **or**
  estates exceeding a comfortable in-memory graph size.
- **ADR-003 (three processes):** a fourth process requires a *recorded, observed* failure
  domain — "an observed need, never anticipated."
- **ADR-005 (NVIDIA, no SDK):** rate limiting becoming a product complaint; `reason/`
  being proposed to do anything beyond annotation (would violate I3); or the
  OpenAI-compatible shape ceasing to be a reliable common denominator.
- **ADR-007 (Floci / hidden OpenTofu):** Floci stalling or leaving MIT; Rung 2 fidelity
  gaps dominating the golden bundles' resource types; full-rebuild time becoming a
  product complaint; OpenTofu/Terraform HCL diverging; or P1 needing to drive
  Docker/OpenTofu/Floci directly.
- **ADR-008 (Preflight annotations in HCL):** a real Terraform argument appearing for
  something an annotation carries; per-field provenance (PC-11) landing; or a second
  generated-bundle schema version.
- **ADR-009 (connection policy):** a confirmed false red, or a pattern of false ambers, in
  a real design; the provider publishing a complete machine-readable list of its
  integrations; users routinely accepting the same warning; or a sixth purpose being
  needed.
- **ADR-010 (service catalogue):** records or fields that no connection answer reads;
  keeping quotes current costing more than the answers are worth; documentation terms
  that stop allowing short linked quotes; or a second cloud not fitting the format.
- **ADR-011 (keeping records true):** weekly pull requests that are mostly reworded pages
  and get merged or closed unread; a provider publishing a machine-readable list of
  supported connections; a candidate source leaving Apache-2.0; or somebody wanting an
  answer to depend on a candidate.
- **ADR-012 (calls to a provider's address):** a confirmed false "blocked" in a real design; AWS giving another service a
  gateway endpoint, or changing what private DNS covers; or a second cloud whose private endpoints fit neither kind.

## Provenance of this log

**ADR-001 to ADR-005 were reconstituted on 2026-09-20 from the Jira issue record** (PC-8,
PC-9, PC-10, PC-77), not from pre-existing ADR documents. The documents those tickets
cite under `docs/adr/` did not exist in any working tree at that time.

Each of the five states this in its own Provenance line, and each is explicit about what its
source ticket did **not** determine. The most significant gap is in ADR-001: the original
comparative reasoning for why Rust and Go lost to Python is not recovered, and has been
left missing rather than invented.

If any original document is located, replace the corresponding file with it.
