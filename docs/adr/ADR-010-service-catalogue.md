# ADR-010: A service catalogue on the server

- **Status:** Accepted
- **Date decided:** 2026-12-25, by the project owner
- **Ratified into this log:** 2026-12-25
- **Provenance:** written from the owner's recorded decisions D1 to D9, together with ADR-009.

## Context

The canvas palette offers about 270 AWS services. The server knew about 30 of them, the ones with a Terraform mapping.
The rest were names in the browser: a design could contain them, but the server could not say what they were. ADR-009
needs facts about services, and those facts need a home that is not the browser and not Go code.

There is also a rule to square this with. CLAUDE.md §8 says nothing enters the model unless one of the six golden
failure scenarios needs it, and the catalogue is far wider than those scenarios.

## Decision

### 1. Three separate claims

| Claim | Where it lives | What it allows |
|---|---|---|
| **Listed** | `providers/<cloud>/services/_directory.yaml` | The server knows the name. Every question about it answers "Preflight has not reviewed this" |
| **Reviewed** | `providers/<cloud>/services/<service>.yaml` | Questions about its connections can be answered from cited facts |
| **Simulated** | `providers/<cloud>/<resource>.yaml` | Preflight can predict what happens when it fails |

None implies the next. A reviewed service is not a simulated one. Any count shown to users reports the three
separately.

### 2. Facts are data, one file per service

A record says what a service accepts, which cited mechanisms connect it to others, what the provider refuses, which
lists the provider calls complete, and what was surveyed. `providers/README.md` tells an author how to write one.
Core receives the catalogue as plain values. It never loads a file and never names a provider or a service.

### 3. A wrong record should be hard to write

The loader refuses, among other things: a misspelled key, an unknown service, a fact without a source and date, a
refusal whose quote does not refuse, a refusal of something another entry says works, a list whose items do not match
its count, a survey that omits a connection the same file records, a fact that does not say which settings it is for,
a connection between two databases that does not say whether their engines must match, and two files that contradict
each other.

Two sweeps run over the real data in CI. Every ordered pair of services, with every connection type and purpose, has
to give one complete answer. And deleting any one thing from any file may never turn an answer into "possible" or into
"not supported". It can still turn one amber: a survey that misses a feature looks the same as a feature that does not
exist. That is why a survey needs a second reader.

After a deletion, the second sweep asks only about the services that the deletion can matter to. For some deletions in
every part of the format it asks about the others too, and fails if one of their answers changed.

### 4. How this meets "scenario-driven minimalism"

That rule governs the **model** (the IR): what a failure scenario needs to be simulated. It still does. No scenario
gained a field from this decision, and a review adds nothing to a simulation.

The catalogue answers a different question, put by the traffic epic (PC-98, built on the request engine of PC-97):
can this design's traffic flow at all?
Its own test for growth is: **does an answer about a connection a user can draw need this fact?** A field or a record
no such answer reads does not go in. The loader enforces part of it: a setting value or a group that no fact uses is
refused.

### 5. Upkeep

New candidates come from AWS's Apache-2.0 repositories (botocore, aws/api-models-aws, the SAM connector profiles). A
candidate is never a fact until a person has read the documentation page and quoted it. The documentation site is not
crawled.

`cmd/check-service-quotes` fetches only the pages already cited and reports quotes that are gone and complete lists
that changed. It can check one file while somebody is writing it. When a list has changed, whoever sees it removes the
list's `stated_by`, so that it refuses nothing until a person has read the page again.

*Changed on 2026-12-25 by [ADR-011](ADR-011-knowledge-upkeep.md): a weekly job now marks what has gone as
`unconfirmed`, and proposes that as a pull request. The mark takes the place of removing `stated_by` by hand.*

### 6. Services that end

*Added on 2026-12-25.* A service that the provider has ended, will end or has closed to new customers stays listed, so
that old designs open. `_directory.yaml` says so with a quote, like every other fact, and `GET /catalog/services` passes
it on in words that are true on any day. Nothing here asks what day it is: whether an end was over is decided by the day
somebody read the page.

No answer about a design rests on this, so core is not handed it. An arrow to an ended service gets the answer it always
got.

## Rejected alternatives

- **Keep the facts in the browser.** The browser never decides a verdict, and agents calling the API would get no
  answer.
- **Go code per service.** CLAUDE.md §18: provider behaviour is data.
- **Extend the Terraform mapping files.** They answer "how does this resource fail", only exist for simulated
  resources, and most listed services have none.
- **Generate the records from SDK models or IAM action lists.** They show which calls exist, not which service makes
  them, or whether a connection is supported.
- **Review everything before shipping any of it.** Unreviewed is an honest answer, so services can be added one at a
  time.

## Consequences

- The first reviewed services were RDS, DynamoDB, Lambda, SQS, Elastic Load Balancing, S3, CloudWatch and WAF. On
  2026-12-25, 271 AWS identities are listed, 232 reviewed and 26 simulated; for Azure it is 40, 12 and 8.
  `GET /catalog/coverage` gives the counts as they are now.
- Adding settings to a service makes every file that names it say which settings it means. Those files fail to load
  until they do. That is deliberate.
- Facts go stale. Each carries the date it was read, and answers show the oldest one they rest on.
- Everything that says something about a connection uses the catalogue: assessments, drawings, traces, simulations,
  checked flows, reports and the MCP tools. A test holds their answers against each other.

## Revisit triggers

- Records or fields appear that no connection answer reads.
- Keeping quotes current costs more time than the answers save, or the checker reports changes faster than people can
  read them.
- A provider's documentation terms stop allowing short quotations with a link.
- A second cloud's services do not fit the format.
