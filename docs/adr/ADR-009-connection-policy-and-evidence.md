# ADR-009: Which connections make sense, and what counts as evidence

- **Status:** Accepted
- **Date decided:** 2026-12-25, by the project owner
- **Ratified into this log:** 2026-12-25
- **Provenance:** written from the owner's recorded decisions D1 to D9, after a review of an earlier prototype. The
  false refusals named in Context were found in that review, not imagined.

## Context

Preflight could tell whether the network lets traffic through between two components, but not whether the two
components can talk to each other at all. A database wired straight to a DynamoDB table with open security groups
"flowed". An architect was told that a design works when no such feature exists.

The obvious fix, a table of allowed pairs, is dangerous. A prototype of it refused or warned about connections AWS
does document: RDS to CloudWatch, Neptune to SNS, MemoryDB to S3, WAF with Bedrock AgentCore and others. It treated
"we have no record" as "it cannot be done". A tool that calls a real design wrong loses the user's trust faster than
one that says it does not know.

Two more things made pairs the wrong unit. The same pair can be right for logs and wrong for requests. And the end
that opens the connection is often not the end the data leaves: Lambda polls SQS, but every architect draws the arrow
from the queue to the function.

## Decision

### 1. One evaluator, five answers

`core.CheckConnection` is the only place that decides this. It is a pure function over a catalogue the caller passes
in (ADR-010), so the canvas, assessments, traces and agents cannot disagree. Its answers:

| Answer | Meaning |
|---|---|
| `possible` | Documented. May carry conditions: what has to be configured |
| `no_documented_path` | Amber. We looked everywhere the evidence rule asks and found nothing |
| `not_supported` | Red. The provider says no |
| `not_assessable` | We do not know. This is the default for anything missing, unread or unreviewed |
| `not_traffic` | The arrow is about dependency, containment, routing or permissions, which other checks judge |

"Needs configuration" is not a separate answer. It is `possible` with conditions.

### 2. The evidence standard

Every fact behind `possible`, amber or red carries a URL on the provider's documentation site, the exact words, and
the day somebody read them.

- **Red** needs the provider saying no in words, or a complete list for one exact feature when the design states
  that feature by its purpose. For the list, the other end must also have been surveyed: until it is, it may have a way
  of its own that nobody has written down. A list never refuses a sender that runs the customer's own code. A list with
  "any web address" on it refuses only services that take no application traffic.
- A refusal covers the purposes the provider's sentence is about. If the design does not say what the arrow is for, a
  refusal of one purpose makes it red only when the record says why the arrow can mean nothing else.
- **Amber** needs a dated survey of the sender covering requests, logs, events, notifications, backup and export, and
  machine learning. It also needs a survey of what the receiver brings in by itself, because many documented
  connections are described only on the receiver's side. If the question is about replication, the sender's survey
  must cover that too.
- A mismatch of protocols (HTTP into a database) explains an amber answer. It is never a refusal by itself.
- A sender that runs the customer's own code is never warned about. It can call anything that accepts calls. Only the
  provider's own words refusing that pair can make it red.
- A setting value nobody has reviewed (a custom engine, say) makes the answer `not_assessable`, also for facts that
  hold for every reviewed value.
- When a setting the design leaves open changes the answer, the answer is `not_assessable` and names the setting. The
  one exception is a survey exception marked as unusual: the amber answer stays and names it, for example "no
  documented way, unless the database engine is Oracle, SQL Server or Db2".

Every amber and red answer carries a reason, a fix, a source and the date.

### 3. Arrows show where data flows

The evaluator reports who opens the connection: the source, the target, or the provider on its own network. Network
checks run from the opener. An arrow drawn with the data is never called backwards. When only the opposite direction
is documented, that is a hint next to the answer, never the answer, and only from a specific record.

### 4. Purpose

A connection may state what it is for: request, event, log or export, replication, or administration. If it does not,
every purpose is tried and any match counts. If it does, only that purpose counts, and a hint names the others that
are documented.

### 5. What users can do about a warning

Anything can be drawn. Nothing is refused at ingest. Traffic does not continue past an amber or red connection.

An amber answer can be accepted by a person, with their name and reason. It stays visible as accepted and never
becomes a pass. A red answer cannot be accepted this way.

### 6. Suggested ports

A documented default port may be offered as a suggestion, tagged `assumed` with its citation, visible and editable.
This replaces the earlier rule that a port is never
suggested at all. Nothing else about a port is assumed.

### 7. Terraform

A Terraform bundle that does not declare its traffic connections gets `not_assessable` for these questions.
Connections are never inferred from security groups or references.

## Rejected alternatives

- **A matrix of allowed and denied pairs.** It cannot express purpose, settings or direction, and an empty cell reads
  as a refusal.
- **Deny by default.** It turns every gap in our reading into a false statement about the provider.
- **Two separate answers, "makes sense" and "needs configuration".** Almost everything needs some configuration, so
  the line between them was arbitrary.
- **"Reversed" as an answer.** It told users that a correctly drawn SQS to Lambda arrow was wrong.
- **Letting a language model decide the unclear cases.** ADR-005 and invariant I3: it annotates, it never decides.

## Consequences

- At first most pairs answer "could not check". That is accurate, and it shrinks as services are reviewed.
- Amber is stricter to earn than red looks. A survey is hours of reading per service.
- Three risks are accepted. A provider can add a feature after we read the page, so an amber or red answer can become
  wrong until somebody checks again; the date is shown for that reason. A quote can be real and still be misread by
  its author, and a survey can miss a feature that only one engine has; the loader cannot catch either, only a second
  reader can. And "could not check" will sometimes hide a
  connection an expert knows is nonsense.
- No accuracy figure may be quoted until somebody other than the data's author has built a test set without seeing
  the data.

## Revisit triggers

- One confirmed false red, or a pattern of false ambers, in a design a user really drew.
- The provider publishes a machine-readable, complete list of its service integrations.
- Users routinely accept the same amber warning. The data or the rule is wrong, not the users.
- A sixth purpose turns out to be needed to tell two mechanisms apart.
