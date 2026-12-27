# Contract changelog

Design §5: "Changes to these require a schema version bump and a migration note.
Everything else in the codebase may churn freely — that asymmetry is the point."

Every entry below states: which schema changed, the version bump, and what a caller
holding a document against the old version needs to do.

Each generated `contracts/*.schema.json` carries its own version in `x-schema-version`,
stamped by `cmd/gen-contracts` — check that field against this file, not the other way
around, since a schema file is regenerated output, not hand-edited.

## No schema change — 2026-12-27 (live traffic, and tests on the local environment)

**`GET /sessions/{id}/local/traffic`** is new. It is a stream of events (`text/event-stream`) about the running local environment: which
arrows carried calls, which part has a problem, and how a test that is under way stands. The first event has everything so far
(`reset`), and the ones after it have what changed.

**`GET /sessions/{id}/journeys/live?version=N`** is new. For each declared path it says what a test would send, into which part, and where
that comes from (`from`: `last`, `sample` or `default`). When the path cannot be tested, `kind` is `none` and `why_not` says why.

**`POST /sessions/{id}/journeys/live`** also sends messages. A `request` can have `messages`, `topic` and `source` where it had `method`,
`path`, `port` and `body`, which work as before. A result has `outcome` (`passed`, `stopped` or `unclear`), `says` (one sentence),
`culprit` (the part that is the cause, with the end of its log) and the `request` that was sent. A hop that the test did not get to has
`notReached: true`. Its `status` is still `failed`, so a client that counts failures has to leave these out. A test sends at most 20 messages
of 64 KB each.

**Migration**: none for a document.

## No schema change — 2026-12-27 (local functions, apps that can be opened, sample code)

**A local run** has `open`: for each app that can be opened, its node and its address on 127.0.0.1, with its other ports in `others`. A
node has `function: true` when its linked code runs as a Lambda function and not in a container of its own.

**`GET /samples`** is new. It lists the code that comes with Preflight for the parts of a template, as links that can be put on them.
The answer has paths of this computer, so only the pages of the workspace may ask for it.

**`POST /sessions/{id}/export/repo` and a local build** write an arrow from an event bus to a queue, a topic or a function as a rule with
its target and permission, and an arrow from a queue to a queue as a redrive policy. Which events, and how many tries, are inputs. A bus
that is fed by a service whose events go only to the default bus of the account has an entry in `omitted` that says so.

**Reading Terraform**: a redrive policy that does not refer directly to a queue in the files is a stated connection that could not be
checked. It was left out without a word before, so the summary finding about connections can change from `satisfied` to `not_assessable`.

**Migration**: none for a document.

## No schema change — 2026-12-26 (more services in a local build and in the export)

**A local run** has `notBuiltWhy` beside `notBuilt`: the reason for each service that the build leaves out, by its ID. A run from
before has none.

**`POST /sessions/{id}/export/repo` and a local build** leave fewer services out. ElastiCache, EKS, WAF, SNS, Secrets Manager,
Cognito, Athena, Kinesis, Firehose, Managed Service for Apache Flink, EventBridge and IoT Core are written now. Many of them have an
entry in `omitted` with `incomplete`, for what the drawing does not say.

**In the code**, resources that had a name made up by the provider ("terraform-" and a number) have one that starts with
`preflight-`.

**Reading such code back.** An arrow of the drawing counts as long as the resource that stands for it does: the association of a web
firewall, a rule of IoT Core, a delivery of Firehose, the trigger of a function. Before, deleting a trigger from an export left its
arrow in the answer. The arrow stays when that resource only gets another name, or reaches the part through a Lambda alias or a
consumer of a stream. A rule of IoT Core or a delivery that leads elsewhere now is listed with the ones that are not checked. An
association or a trigger is read for what it says now, and listed when that cannot be read.

**One result changes for a drawing.** PCI DSS 6.4.2 sees a web firewall that is joined to the load balancer by a request arrow, in
either direction. It saw only `depends_on` from the load balancer, although the canvas proposes the other one. A firewall drawn
with a load balancer that cannot have one, such as a Network Load Balancer, does not count.

**A size with spaces around it** (`CanvasNode.sizing`) is read without them, as the ranges and rules of a drawing are.

**Migration**: none for a document. Applying a new export over an earlier one that is in use **replaces** the resources whose name
changes, databases and buckets among them. ADR-008 says how to keep the old names.

## No schema change — 2026-12-26 (a limit of Preflight is not something to fix; roles without policy documents)

**The test of a design** gives three answers the `gap` kind `preflight` that had `design`: a service whose traffic Preflight does
not follow, a call to a service whose address nobody has reviewed, and a call the provider makes from a place nobody recorded.
Nothing in the design would change them, so a caller that lists what to fix no longer lists them. Where saying what the arrow is
for would settle one of them, the gap is `purpose`. `about` names the service that
cannot be followed, which for the first and the last is the one that makes the call.

**`report.schema.json` stays 1.14.0**: the `Step` of such a hop is `capability_check`, which was `provider_api`. In the answer of
`POST /sessions/{id}/trace`, `component` of that step names the same service. **No verdict changes** there: it was, and is,
`could_not_check`.

**Results change for programs that read.** For a program of yours that reads a Kinesis stream, an Amazon MQ broker, an MSK topic or
a Step Functions activity, the catalogue said that the provider makes the call. It says now that the program does, so its own way
out decides: `works` or `blocked`, where a program that reads a stream was `could_not_check`.

**Results change for roles.** The least-privilege check of an identity whose permissions Preflight cannot read, such as an Azure
role assignment, was `satisfied` without anything having been read. It is `not_assessable`. An identity that is no role at all, such
as a secret, no longer has such a finding.

**Migration**: none for a document. A caller that looked for the step `provider_api` to find what could not be checked reads
`gap.kind` in the test of a design, and `Network` = `could_not_check` in a report.

## No schema change — 2026-12-26 (the export says what it holds; a local build says what this computer lacks)

None of the frozen schemas has these answers in it. Every field below is new beside the old ones, unless it says otherwise.

**`POST /sessions/{id}/export/repo`** takes `planOnly`: the answer has the status `planned` and says what the repository would hold.
Nothing is checked or kept. Every answer has `included` (`node_id`, `service_id`) and `openValues` (`name`, and `what` to put
there). An entry of `omitted` with `not_in_code` beside `incomplete` needs nothing: its `reason` is a sentence about a value of the
drawing that the code does not have. A step has `todo` and `output`. **`detail` of a step is now a sentence for a person**, and
what the tool wrote is in `output`.

**`PUT /sessions/{id}/local/design`** answers 409 `computer_not_ready` when Docker, OpenTofu or the named Floci server is missing,
with `needs`: `code`, `what`, `todo`, `next`, and sometimes `link` and `details`. Nothing is stored then.
`POST /sessions/{id}/local/check` answers the same `needs` and starts nothing.

**The timeline of a local build**: a failure has `next` and `link`, its `raw` is empty when no tool wrote anything, and a service
can be `left_out` or `partly` there. `notBuilt` lists what the build leaves out. A run ends as `stopped`, with a notice, when the
runner was restarted and no longer has the environment, and when Docker was closed or the container was removed. Before, it stayed
`ready`, and the next build could show the end of the one before it. New codes: `docker_unclear` in `needs`, `docker_disk_full` for
a failure.

**The generated code** has more in it for the same design: ADR-008, the amendments of 2026-12-26. An export of before reads as it did.

**Migration**: a caller that showed `detail` of a step as the tool's text reads `output` for it. A caller that starts a local build
handles the 409.

## No schema change — 2026-12-26 (network ACL rules: which one falls short, and what was meant)

None of the frozen schemas has these answers in it.

**`POST /canvas/derive` has `rule_hints`**, always, empty when there is nothing to ask. Each is a question about one field of one
network ACL rule: `node_id`, `rule` (its place in `nacl_rules`, from 0), `field` (`to_port` or `cidr_block`), `typed` (what the
field said when it was asked), `says`, `fix` (a change like those of `problems`, or null), `source` and `provenance`. It is asked
when a TCP or UDP rule from port 0 or 1024 ends between 60000 and 65534, and when an address range cannot be read. A hint is no
problem: it is in no count, and no answer rests on it.

**The `network_acl` problem says something else.** It names the rule that falls short and in what: its last or first port, its
addresses, its protocol, or that it denies. When one allow rule for the same addresses and protocol lacks only ports for the
replies, the repair extends that rule (`Extend rule 100 to port 65535`). It added rules before, and still does when there is no
such rule. No repair widens the addresses of a rule or changes one that denies. The same rule is not added twice when two
connections need it, and rules keep their numbers unless one has to go in front of another and no number is free there.

**The `rule_unreadable` problem** of a network ACL completes an address that lacks its last numbers (`0.0.0/0` becomes
`0.0.0.0/0`). It took the rule out before, and added what was missing without it in the same repair. The rule stays now, so what
the network ACL still stops is a `network_acl` problem of its own beside it.

The reason of a reply that gets through on only a part of its ports names the rule too. **No verdict changes.**

**Migration**: none. A caller that looks for a repair by its label has to read the labels it is sent.

## No schema change — 2026-12-26 (what the problems of a network say)

`problems` in the answers of `POST /canvas/derive` and `POST /sessions/{id}/test` is not one of the frozen schemas. There is one
more code, `zone_unlisted`: a zone that belongs to the region and is not on AWS's list of its zones. It is advice, because AWS may
have added one. A range that AWS takes no network in is a `network_range` problem. In a very large design with hundreds of
problems the last ones may have empty `fixes`.

**`/projects` answers fewer pages.** A request with an `Origin` of another host gets 403 `other_origin`. A program that sends no
`Origin`, a page on the same host and one on the same computer are answered as before.

**`GET /catalog/services`**: a setting may have `in_capability` (true). The design states it only among the node's `capability`,
in the field that `capability_field` names, such as whether a database has a standby in another zone.

**Migration**: none for a stored document. A project that was stored with a range AWS refuses can still be opened and saved.

## No schema change — 2026-12-26 (a call drawn through a VPC endpoint; a service in two VPCs)

**Results change** for two kinds of design. The document the canvas sends is the same, and a design with neither reads as before.

- A call drawn as service → VPC endpoint → service was `not_assessable` on both arrows, because no traffic ends at an endpoint.
  When the arrows leave no doubt which service sends to which, both get the answer of the call between the two services, as if
  it were drawn directly. If the call works and takes another way, or may do so, the reason says which. The call is also in
  the paths, the journeys, the traces and the simulations, and in the findings and counts it is one. In doubt the arrows stay
  `not_assessable`, and the reason says which arrow to draw.
- A service in the subnets of two VPCs, where AWS takes those of one, is the problem `two_networks`, with a repair for each VPC.

These answers are not frozen schemas, and each only gained fields. A connection in the answer of `POST /sessions/{id}/test` or
`POST /canvas/derive` can have `call`: the services `from` and `to`, and the endpoint it is drawn `through`. A problem can have
`choose`: nothing in the design says which of its `fixes` is meant, so a person chooses, and `fix_all` is absent until then.

**Migration**: none. A reader that adds up the connections of a test should count those with the same `call` once, or read `counts`.

## No schema change — 2026-12-26 (what is inside a box is drawn inside it; which services are in no subnet)

The document the canvas sends is the same. Being inside a VPC or a subnet still travels as `contained_in` edges; the canvas makes
them from where a service lies, and does not show them as lines.

**The picture in `graph` changes** (an assessment, a stored version and the report in JSON, HTML and PDF). A part is drawn inside
the VPC or subnet it is in, and `contained_in` is no arrow any more. A part in several boxes is drawn in the one that holds them
all and says which they are. The picture is made when it is asked for, so versions stored before have the new one too.

The answer of `GET /catalog/services` is not one of the frozen schemas. A service there may now carry `outside_network`: the pages
that show that the provider runs it outside the design's network, so that it is in no subnet. Without it nothing is claimed. No
answer about a design rests on it. The sentences that name an `aws_vpc_endpoint` now say "VPC endpoint". They said "AWS PrivateLink",
which is now in its `also_called`, because a gateway endpoint does not use PrivateLink.

**Migration**: a reader that took `contained_in` out of the picture should read it from the edges of the design.


## canvas.schema.json 1.13.0 — 2026-12-26 (a drawn VPC endpoint states its policy)

**The shape does not change: one existing field accepts one more key.** On a VPC endpoint (`service_id` `aws_vpc_endpoint`),
`CanvasNode.service_settings` may state `policy`, its endpoint policy as JSON text. It is read like the policy of an endpoint in
Terraform. Text that is no policy document gives `could_not_check` at step `endpoint_policy`. Absent means AWS's default, which
lets everything through. The Terraform export writes VPC endpoints now; they used to be reported as not written.

**Reasons read differently.** A VPC endpoint is called that, with its name behind it: "the VPC endpoint (S3, private)". It was
"the private endpoint" or "the endpoint". The one-line reason of a call that gets through also names what it goes through.

These answers are not frozen schemas, and each only gained fields: `GET /catalog/services` (`searched_as`), a trace
(`service_way`), and `POST /canvas/derive` (`private_ways` for the calls that could go through a VPC endpoint or do, `endpoints`
for what each one is for, with `refused` when the provider does not make it as drawn and `fix` for the press that puts it
right). `GET /catalog/endpoints` and `POST /canvas/endpoint-plan` are new.

**Results change.** These read `open` before and were wrong, or gave no answer:

- An endpoint AWS would refuse is no way: a route table of another VPC, two subnets of one zone. Of two that take the same
  calls only one can be there, so the call is `open` only if it would be through each of them.
- An endpoint policy that lets nothing through blocks the call, also when no permission is declared for it.
- ECR and the repositories of CodeArtifact need a way to S3 as well. With one the call is `open`; it was `could_not_check`.
- An S3 interface endpoint in Terraform with private DNS and no `dns_options` takes no calls from the VPC, because AWS then
  answers its name only for your offices. The export writes the setting.
- A security group rule that covers a part of the range no longer decides when a later rule covers all of it.

**Migration**: none. A 1.12.0 document needs no change. No reason text is part of the contract.

## No schema change — 2026-12-26 (what is wrong with a network, and how it is put right)

**Results change**, in answers that are not one of the frozen schemas and in what the checks of a network say:

- `POST /canvas/derive` and `POST /sessions/{id}/test` have `problems` (what AWS would refuse or what stops traffic, each with
  `fixes`), `fix_all` and the size of every range. A test with a problem of the level `must_fix` has the status
  `problems_found`. `derive` takes an optional `workload`, for the region and the ranges of the project.
- `POST /sessions/{id}/test` no longer refuses a design whose network cannot be built as drawn with 422. It answers with
  `assessment.status` `must_fix_first`, answers the connections all the same and stores no version. `/assess` and
  `/sessions/{id}/canvas` refuse it as before.
- A connection in a subnet whose range cannot be read, lies outside its VPC or overlaps another one was judged by its rules. It
  is now `not_assessable`, and the reason says which range to put right first.
- When every port gets the same answer from the rules, that answer is given without a port being stated. It was `not_assessable`.
- A security group rule that covers all of the traffic counts even if a rule that covers only some of it stands before it.
- Aurora, Amazon DocumentDB, Amazon Neptune, Amazon Redshift, Amazon MemoryDB and ElastiCache Serverless are followed through
  their subnets and security groups, like Amazon RDS. How they fail is not claimed.
- `subnets[].visibility` in the answer of `derive` can be `isolated`: the route table of the subnet is in the design and has no route. It was
  `not_assessable`.

**Migration**: a reader of `visibility` that knows three values has to expect a fourth. A caller that took 422 from the test for
"cannot be built" reads `assessment.status` instead.

## workload.schema.json 1.10.0 and report.schema.json 1.16.0 — 2026-12-26 (what a project is for and whose it is)

Additive. A workload may have `description` and `owner`. A report has `project`: `name`, `description` and `owner`, tagged
`stated`. The printed report shows them at the top. No check reads any of them, so a design whose name,
description or owner alone changed is not a new version; the latest version takes the new words when it is reused. A report of a
project shows the words of now, also for an earlier version.

**Migration**: none. `project` is absent when the workload has no name, and a workload without the new fields is read as before.

## workload.schema.json 1.9.0 — 2026-12-26 (the project's range of addresses)

Additive: `network_ranges`, a list of `{region, cidr}`. It is the range a project takes its networks from in a region. A new
VPC gets the next free part of it, and a VPC outside it is mentioned as advice. No assessment result reads it.

**Migration**: none. A workload without it is read as before.

## No schema change — 2026-12-25 (where a name leads is not traffic; a rule about your own code stays in its cloud)

**Results change.** An arrow from a DNS name to what it leads to (a load balancer, a distribution, a bucket) used to be `open`,
as if the provider delivered traffic there. Whoever looks the name up connects there itself, so the arrow is now:

- in a trace, and in a journey that ends there: `could_not_check` at step `name_lookup`;
- in a journey that goes on: a hop with `Allowed` true and `Network` `not_reached`, whose `NetworkReason` says where the name
  leads. The hops after it are answered as before;
- in the test of a design: in `not_checked_as_traffic`, and not among the connections.

Other answers changed too. A documented rule about your own code, or about any web address, no longer reaches a
service of another cloud: `possible` became `not_assessable`. AWS Batch, Glue, EMR, Athena and Systems Manager run code only as
jobs, so an event starts one only where a page says so. A request over UDP 443 to CloudFront is `could_not_check` and not
refused, because HTTP/3 has to be turned on and a design cannot say so. A VPC or a subnet to S3, CloudWatch Logs or Firehose is
`possible` for the purpose `log_or_export` (flow logs); it was `not_traffic`.

The answer of `GET /catalog/services` is not one of the frozen schemas. A service there may now carry `also_called` (its other
names) and `availability` (that the provider has ended it, will end it or has closed it to new customers, with the pages).

**Migration**: a reader that takes `Network` `not_reached` for a stopped hop should read `Allowed` first.

## No schema change — 2026-12-25 (the printed report has the names of the drawing)

The HTML and PDF report of a drawn design call each part by its `CanvasNode.label`, in the text and in the drawing. Parts that
share a name have their id behind it, and the appendix lists every name with its id. The JSON keeps the ids; the picture in its
`graph` has the names. A design from Terraform keeps its addresses.

A version now also stores the labels, apart from the design: `version_hash` and the answers do not depend on them. Renaming a
part is not a new version; the latest version takes the new names when it is reused. Versions stored before have no names and are shown by id.

**Migration**: none.

## No schema change — 2026-12-25 (a subnet whose range is outside its VPC's)

**Results change.** A request that got through is now `could_not_check`, at step `route_selection`, when a subnet on its way
states a range that is not inside the range its VPC states. The subnet of a NAT gateway on the way counts too. The reason names
both. The VPC may have a second range, which one drawn field cannot say, so this is never a refusal; a request refused for
another reason stays refused. Where Terraform adds a range to the VPC (`aws_vpc_ipv4_cidr_block_association`), or gives the VPC
to a module that may, nothing is remarked.

**Migration**: none.

## No schema change — 2026-12-25 (a service that always encrypts what it stores)

**Results change.** The storage encryption answers of a DynamoDB table are `satisfied` also when the design says nothing about
encryption, or `enabled = false`: AWS encrypts every table and nobody can turn that off, so the setting only chooses the key.
The evidence carries AWS's page and its words. The fact is data in the capability mapping (`always_encrypted`), and the node in
the stored design carries it. Which key is used is another question, and this does not answer it.

**Migration**: none.

## report.schema.json 1.15.0 — 2026-12-25 (parts the provider does not charge for)

**Additive change to `report.schema.json` only.** `ComponentCost.Decision` has a third value, `no_charge`: the provider's own
page says that the part costs nothing by itself (a VPC, a security group, an internet gateway). `ComponentCost.SourceURL` is
that page, and `Reason` has its words. The list is data with a citation for each entry, `pricing/no_charge.yaml`.

**Results change.** Those parts were `cost_unknown` and counted in `UnpricedCount`. They no longer are, so a design whose
other parts all have a price can now meet a budget. A part nobody can price still leaves the budget open. In `cost_delta`,
no charge counts as a price of zero, so a part that moves to it from `cost_unknown` reads `became_priced`.

Three kinds of parts were counted as less than they are, or not at all, and are now `cost_unknown`:

- A part of the Terraform that was not read (a resource type outside the vocabulary, a module) is in `Components` under its
  Terraform address and in `UnpricedCount`. Such a design does not meet a budget. A part that AWS bills as part of another
  one, such as a listener, is left out.
- A part declared with `count` or `for_each` has no price: how many there are is not known. It was priced as one.
- A cache whose number of nodes is not stated has no price. It was priced as one node.

The disclaimer and the sentence of a met budget now say that public IPv4 addresses are not included.

**Migration**: a reader that treats every `Decision` other than `priced` as unknown should add `no_charge`.

## No schema change — 2026-12-25 (a reason starts with what its status says)

`Reason`, `BlockedReason`, `baseline_reason` and `after_fault_reason` started with `Blocked at X: ` for every request that
did not get through, also when the network had not stopped it. They now say what the status says: `Blocked at X: `,
`No documented way to X: `, `Not supported: ` or `Couldn't check X: ` (before: `Could not be checked at X: `). A trace, the
test of a design, a simulation, the findings and the report all use the same line.

A connection that can work in several ways is `could_not_check` at step `connection_opener` when they get different answers
and stating a purpose would settle it. When the ways share a purpose, the step is now `connection_ways` and the reason tells
them apart by what they do; when only one of them could not be checked, the answer is that one's step and reason.

The answer of `POST /sessions/{id}/test` is not one of the frozen schemas. A port nobody states now also carries
`missing_settings`, the settings its default depends on (for example the engine of a database), with the end they belong to.

**Migration**: none. No reason text is part of the contract: read the fields, show the text.

## canvas.schema.json 1.12.0 — 2026-12-25 (a drawn VPC states its DNS settings)

**The shape does not change: one existing field accepts two more keys.** On a VPC (`service_id` `aws_vpc`),
`CanvasNode.service_settings` may state `enable_dns_hostnames` and `enable_dns_support` (`true` or `false`), under the
names Terraform has for them. `GET /catalog/services` lists both with their labels, and the Terraform export writes them as
arguments. The description also says that `vpc_attached` is read for an OpenSearch domain, not only for a function.

**Results change.** A call whose only way out is an interface endpoint used to be `open` with a note when the VPC said
nothing about these two. It is now `could_not_check` and names them. A gateway endpoint or a NAT gateway still gives `open`.

**Migration**: a 1.11.0 document needs no change. The two may still be in `sizing` or `capability`, where they were read or
exported before; a value in `service_settings` wins over one in `capability`.

## canvas.schema.json 1.11.0 — 2026-12-25 (private endpoints; calls to a provider's service are checked)

**Additive change to `canvas.schema.json` only: one existing field accepts more keys.** On a private endpoint
(`service_id` `aws_vpc_endpoint`), `CanvasNode.service_settings` may state `service_name` (the service it is for, such as
`dynamodb`), `vpc_endpoint_type` (`Gateway` or `Interface`) and `private_dns_enabled` (`true` or `false`). `GET
/catalog/services` lists them with their values. The route tables of a gateway endpoint are `depends_on` edges to them;
the subnets and security groups of an interface endpoint are the edges any component has.

**`report.schema.json` stays 1.14.0**, but a plain-string field has new values: a hop's `Step` can now also be
`private_endpoint` or `endpoint_policy`.

**Results change (ADR-012).** A hop to a service that is called at an address the provider runs (a queue, a table, a
bucket) used to be `could_not_check` at `provider_api`, whatever the design said. It is now `open` or `blocked` from the
caller's way out: the provider's own network, a NAT or internet gateway, or a private endpoint. A journey can now read
`blocked` where it read "could not be checked". The step `provider_api` can be an allow.

**Migration**: none for a 1.10.0 document. Without these settings, a drawn private endpoint leaves the calls it might take
as "could not be checked", unless they get through in another way.

## canvas.schema.json 1.10.0 — 2026-12-25 (service settings: how Kafka clients sign in, and the engine of a cache or a broker)

**The shape does not change: `CanvasNode.service_settings` was always string to string.** Its description now names
every key in use:

- `client_authentication` (new): how the callers in the design sign in to a Kafka cluster, `iam`, `scram`, `tls` or
  `plaintext`. It decides the documented default port.
- `engine` is now read for a cache too (`valkey`, `redis` or `memcached`), as it already was for a database and a
  message broker.

**Results change.** A cache whose `engine` is not stated no longer gets 6379 as its assumed port, because Memcached
uses another. The answer then names the engine as what decides it. In `ir.schema.json` (no change of shape) a Terraform
`aws_elasticache_replication_group` now also has the setting `engine`: as written, or `redis`, tagged `assumed`, when
it is left out.

**Migration**: a 1.9.0 document needs no change.

## workload.schema.json 1.8.0 — 2026-12-25 (a journey's criticality may be left out)

**Change to `workload.schema.json` only: one field relaxed.** `journeys[].criticality` is optional. No check has ever
read it, and requiring it made people write down a value they had not decided before their traffic could be checked.
The workload's own `criticality`, which impact is worked out from, is unchanged.

**Migration**: a document written against 1.7.0 needs no change. A reader must accept a journey without the field.
Results do not change.

## report.schema.json 1.14.0 — 2026-12-25 (each hop answers two questions: does the connection make sense, and is the network open)

**Additive change to `report.schema.json` only.** Each hop in `traffic.flows[].Hops` gains:

- `Connection` (optional): the full answer to "can these two services connect at all" (ADR-009). `verdict` is
  `possible`, `no_documented_path`, `not_supported`, `not_assessable` or `not_traffic`, with the reason, the provider's
  own words (`evidence`), who opens the connection, the settings that would settle it and documented default ports.
  Absent when the internet, or a component the design does not have, is at one end. A port in `ports` (`number`,
  `protocol`, its source) is an offer tagged `assumed`; nothing in the report rests on it.
- `ConnectionFrom` and `ConnectionTo` (optional): the two services `Connection` is about, when the hop goes through a
  part of the network such as a gateway. The service before that part is judged with the one after it, as in the findings.
- `Network`: `open`, `blocked`, `could_not_check` or `not_reached`. What the routes, network ACLs, security groups and
  permissions say, whatever `Connection` says.
- `NetworkReason`: why, in words.

`Step` can now also be `connection_documented`, `protocol_accepted`, `provider_api`, `provider_delivery`,
`connection_opener`, `name_lookup` or `port`.

**Results change.** Results now read `Node.service` and `Edge.purpose`, which until now were only recorded
(ir.schema.json 1.5.0). `Allowed` needs both answers and a protocol the destination takes. A journey that flowed before
can stop where two services do not connect, or read "could not be checked" where nobody has reviewed one of them. The
traffic is checked from the side that opens the connection, which is not always the side the arrow starts at.

A journey that ends at a DNS record read as one that flows, with no hop. It now has a hop that could not be checked: a
name is only looked up there, and nothing says that the traffic arrives anywhere.

**Fixed**: `Hops` is always a list. A journey with no hop gave `null`, which this schema never allowed.

**Migration**: a 1.13.0 reader must accept the new fields. To tell "blocked" from "makes no sense", read
`Connection.verdict` before `Reason`. A report made before this has no `Network`; do not read that as open.

## finding.schema.json 1.3.0 and report.schema.json 1.13.0 — 2026-12-25 (findings about connections; citations; accepted warnings)

**Additive change to both schemas.**

- `EvidenceRef.url`, `quote` and `checked` (optional, all three together): the provider page a piece of evidence cites,
  the provider's own words on it, and the day somebody last read them there.
- `report.failure_modes.accepted_risks` (optional): the findings a person accepted, each with `accepted_by`, `reason`,
  `accepted_at`, an optional `expires_at`, and `status`, the warning it still is. The findings themselves do not change.
- `DeltaEntry.reason` may now also be there when `kind` is not `not_assessable`. It says what became of a connection.

New values, in fields that were always plain strings:

- A finding's outcome may be `no_documented_path`: a connection for which nobody has found the provider documenting a
  way (ADR-009). It is a warning, ranked between `unsatisfied` and `partial`. A scorecard entry for one a person
  accepted reads `accepted`, which is never a pass. `executive_summary.scorecard_status_counts` counts both on their own.
- Every design with two or more services now has one finding `finding.connections.summary`, and one
  `finding.connection.<id>` for each connection with a problem. `<id>` is the arrow's ID, `from->to` for a hop of a
  journey, or the resource that states the connection. When a design uses one ID for two arrows, the second gets `#2`.

These findings are the first results that read `Node.service` and `Edge.purpose` (`ir.schema.json` 1.5.0).

**Migration**: a 1.2.0 finding or a 1.12.0 report needs no change. A reader that treats an outcome it does not know as a
pass must be fixed: `no_documented_path` and `accepted` are not passes. In the first assessment after a version saved
before this change, the delta reads `not_assessable` for the new findings, because the older version never looked.

## canvas.schema.json 1.9.0 — 2026-12-25 (any service can be named; service settings; a purpose for a connection)

**Additive change to `canvas.schema.json` only: one field accepts more, two optional fields are new.**

- `CanvasNode.service_id` may now also be a directory identity such as `aws_service:athena`: a service the palette
  lists that has no Terraform resource type of its own. Before, the canvas left the field out for 175 of the
  directory's services, so the server could not tell Athena from a third-party provider. Naming a service claims
  nothing about it: one with no provider mapping still has no `capability_level`.
- `CanvasNode.service_settings` (optional, string to string): design facts that change what a service can connect to.
  The keys in use are `engine`, `deployment` (`node_based` or `serverless`) and `vpc_attached` (`true` or `false`).
  A blank or absent value means not stated. A load balancer's type is still stated once, in
  `sizing.load_balancer_type`; it is read as the setting `load_balancer_type` and wins over a value given here.
- `CanvasEdge.purpose` (optional): `request`, `event`, `log_or_export`, `replication` or `administration`. Absent
  means not stated.

The server refuses an unknown purpose, a setting with no name, and settings on a node with no `service_id`, with 422
`error_code: invalid_service_facts`, naming the connection or node.

**Migration**: a 1.8.0 document needs no change and gives the same results. A reader that checks documents strictly
must accept the two new fields.

## ir.schema.json 1.5.0 — 2026-12-25 (Node.service and Edge.purpose added)

**Additive change to `ir.schema.json` only: two optional fields.**

- `Node.service`: `{id, settings, provenance}`. `id` is the canvas `service_id` as sent, or the Terraform resource
  type. `settings` is a list of `{key, value, provenance}` sorted by key, left out when there are none. Which
  Terraform attribute states a setting is provider data (`service_settings` in `providers/<cloud>/*.yaml`).
  - A setting the design does not state is absent.
  - One it declares but that could not be read (a variable, a function) has an empty `value` and a
    `provenance.reason`. Do not read it as a value, or as absent.
  - Terraform only: a value the provider documents for a resource that leaves the attribute out is `assumed`, and
    one that follows from the resource type itself is `derived`, both with the citation as the reason. A drawing
    that says nothing has not stated the setting, and neither has the Terraform Preflight writes for that drawing
    (ADR-008, amendment of 2026-12-25).
- `Edge.purpose`: the same values as the canvas field.

No finding, trace, simulation or cost reads either field, so results do not change. `version_hash` does, for every
design that names a service, because it covers the nodes.

**Migration**: a 1.4.0 document (a stored version) needs no change; treat an absent `service` as "the design does
not name one". A reader must not take `service` as a sign that Preflight models the service.

## report.schema.json 1.12.0 — 2026-12-25 (a stopped hop names its check in `Step`; reasons are plain sentences)

**Additive change to `report.schema.json` only.** Each hop in `traffic.flows[].Hops` may carry an optional `Step`: the
name of the check that stopped it (`route_selection`, `nacl_dest_ingress`, `sg_dest_ingress`, `target_registration`,
`iam_check`, `connection_check` and so on). It is absent for an allowed hop, and for one the fault itself removed.

The name used to be inside the text: `Blocked at db (sg_dest_ingress): no rule matched`. `Reason` and
`BlockedReason` now leave it out and say `Blocked at db: no inbound security group rule allows it`, or
`Could not be checked at db: ...` when the answer is not known (`NotAssessable`), which was never a block.

**Migration**: none for a stored document; a report written against 1.11.0 validates unchanged. A reader that looked for
a step name in `Reason` or `BlockedReason` must read `Step`. No reason text is part of the contract: read the
fields, show the text.

## workload.schema.json 1.7.0 — 2026-12-25 (per-component capacity; only a name and a region are required; numbers are checked)

**Change to `workload.schema.json` only: one new field, some fields relaxed, some values tightened.**

Added: optional `node_capacity_rps`, a map from a component ID to the requests per second that component can
carry. A component's capacity is now found the same way everywhere (surviving capacity, utilisation, latency):
its `node_capacity_rps` entry, then `capacity["<type>_rps"]`, then `capacity["app_node_rps"]` for compute and
container components, otherwise unknown. An entry for a component the design does not have is refused by the
server (422 `invalid_workload`), because a typo would otherwise fall back to the type's value unnoticed.

Relaxed: `criticality`, `data_classification`, `compliance_profiles` and `requirements` may be left out, and a
preference no longer needs a `rank`. With no criticality, a finding's impact is `not_assessable`.

Tightened: every `capacity` value must be greater than 0 (0 and negative values used to produce an empty
answer); `peak_rps`, `steady_rps`, `avg_request_bytes` and `avg_response_bytes` must be 0 or more. The server also
refuses `.inf`/`.nan` anywhere YAML allows them, a negative `service_time_ms`, `rpo_seconds`, `rto_seconds`,
`availability.target` or `monthly_cost_budget_usd`, a capacity below 1e-9 or any of these amounts above 1e15 (the
arithmetic would stop giving a number), and a journey step that names no component (such as `"|"`).

**Migration**: a document written against 1.6.0 needs no change unless it declares a capacity of 0 or less (delete
the entry: absent means unknown) or another value listed above. A reader must accept the four optional fields
being absent. Three results change for an unchanged document:
- `app_node_rps` alone now also gives utilisation and latency for the app tier, and surviving capacity now counts
  compute components (EC2, Lambda) as well as containers and uses each one's own value.
- `rpo_seconds` missed as a `preference` is reported as `trade_off`, not `unsatisfied`.
- `rpo_seconds`, `rto_seconds`, `availability.target` and `monthly_cost_budget_usd` written as text (`"60"`,
  `"60s"`) are reported as not a number. They are still accepted and never parsed; send a number.

## report.schema.json 1.11.0 — 2026-12-25 (scenario results gain traffic; faults gain zone_loss; a component load may have no capacity or utilisation)

**Change to `report.schema.json` only: one new required field, two fields relaxed.**

`ScenarioResult` gains a required `traffic`: what the scenario does to the declared journeys, as an
assessment envelope. Its assessed value is `all_journeys_flow`, `some_journeys_broken` (including a journey
left with only its declared fallback) or `all_journeys_broken`. It is `not_assessable`, with the reason, when
no journey is declared, when a journey was already blocked, or when one that could not be decided would change
the answer.

`verdict` keeps its values and its place, but it now has a stated meaning: the drawn connections between
services only. It does not look at ports, security groups, network ACLs or routes, so `unaffected` never
meant "traffic still flows"; read `traffic` for that. It is `not_assessable` for a design that draws no
traffic connection (Terraform), unless the fault removes every entry point or everything. Before, containment
and security-group links counted as connections, so such a design could read `unaffected` or `degraded` with
nothing to base it on. It is also `not_assessable` when a lost service lies outside every path from an entry
point, such as a function drawn as reading from a queue: the design does not say what relied on it.
`severed_paths` no longer lists a store that nothing was connected to, and `cascade` no longer lists subnets,
route tables and the like that were only "reachable" through those links. `unchecked_journeys` also names a
journey that flowed before the fault when what happens to it under the fault could not be decided; such a
journey used to be in `failed_journeys`.

`Fault.type` accepts `zone_loss`, with `target` naming an availability zone the design's subnets use. Everything
placed only in that zone is lost together; a component also placed in another zone keeps running, and how much
capacity it has left is reported as not known. So does a service its provider runs across zones, wherever it is
drawn. A design whose subnets state no zone gets `not_assessable`.
`Fault.type` and `Fault.target` now carry descriptions listing what they accept; both are still plain strings.

Finding IDs changed (no schema change): `finding.zone-kill.public-a` and `finding.zone-kill.data-a`, which each
lost one subnet, are replaced by one `finding.zone-kill.<zone>` for each zone the subnets use, for example
`finding.zone-kill.eu-west-1a`. A design with no zone, or with a subnet whose zone is not stated, also gets
`finding.zone-kill.unknown-zone`, which is `not_assessable`. Comparing a stored version from before this change
with a new one lists the two old IDs as gone and the new ones as added.

In `traffic.load`, `Capacity` and `Utilization` may be `null`. The list now also contains components that
receive traffic but could not be assessed, after the assessed ones, each with `NotAssessableReason`. Before, they were left out, so a component with no declared capacity looked as if
nothing reached it. `Capacity` can be a number while `Utilization` is `null`: more traffic may arrive than could be
counted (it could not be followed, it took a fallback path, or its journey declares no `peak_rps`), and `OfferedRPS`
is then the part that is certain. DNS records are not listed: they are looked up, not sent the request.

**Migration**: scenario results are computed when a report is requested and never stored, so there is no
stored document to convert. A reader that validates a saved 1.10.0 report with scenarios against 1.11.0 must
add `traffic`; a reader that only displays reports can treat a missing `traffic` as "not reported". A reader
must also handle `null` in `Capacity` and `Utilization`, and must not treat it as 0.

## report.schema.json 1.10.0 — 2026-10-14 (PC-176: Report.local_run added)

**Additive change to `report.schema.json` only.** `Report` gains optional `local_run`: the local lab's
results as their own section. It carries a `disclaimer` ("Measured on your machine — not an AWS performance
figure ...") and `tier: "functional"`, an `as_of` note (the results are the session's, not pinned to this
version of the design), and: `build` (steps, failures with built-in and AI explanations kept apart and the AI
one labelled, boxes ready/failed), `journeys` (live and static answers per hop with any disagreement flagged),
`hypotheses` (every AI code hypothesis with its citations and status — untested ones are listed, never
dropped — and the evidence record that decided it), `faults`, `load_tests` (with the generator self-check:
`claim_timing` and the reasons when not), `not_tested_locally` (what the local lab cannot exercise, with the
reason and a pointer to the sandbox), `privacy` (whether code analysis was enabled, and the sent-code log by
reference, never the code), and `records` (every stored record the section draws on, by ID: each item's
`record_id` / `evidence_record_id` must appear there). Omitted when the session never ran locally.

**Migration**: none. A report written against 1.9.0 validates unchanged, and a reader that does not know
`local_run` can ignore it. The section is projection-only: it adds no verdict and no number the lab had not
already computed and stored.

## canvas.schema.json 1.8.0 — 2026-10-14 (PC-169: `app_link.env_map`)

**Additive change to `canvas.schema.json` only.** An `app_link` may now carry an optional `env_map`:
`{"PREFLIGHT_QUEUE_JOBS_URL": "JOBS_QUEUE_URL", ...}`, naming the variable an app already reads for each
variable Preflight injects into its container. The app receives both names. Keys must be `PREFLIGHT_*`
names; values must be plain variable names and may not be one Preflight reserves (`AWS_*`, `PREFLIGHT_*`,
`PATH`, `HOME`, `LD_*`, `DYLD_*`); two entries may not rename onto the same name. The map holds names only,
so the server rejects (422 `invalid_app_link`, never repeating the value) any entry that looks like a
credential. A caller holding a document written against 1.7.0 needs to do nothing: the field is optional, and
absent means the app gets the Preflight names only. As with `app_link` itself, it is not an IR fact:
assessment is identical with or without it.

## canvas.schema.json 1.7.0 — 2026-10-14 (PC-168: a canvas node may carry an `app_link`)

**Additive change to `canvas.schema.json` only.** A node may now carry an optional `app_link`: which Dockerfile
builds the service that runs in that compute or container box. Its shape is `{source, dockerfile, context?}`,
where `source` is `{kind: "local", path}` or `{kind: "github", repo, ref?, token_env?}`. `dockerfile` and
`context` are paths relative to the source root. `token_env` is the NAME of an environment variable holding a
private-repo token; a design never carries the token itself, and the server rejects (422 `invalid_app_link`,
naming the box and the rule but never the value) any link whose values look like a credential, a path outside
the source root, or a repo that is not on github.com.

An `app_link` is not an IR fact: assessment, findings and generated bundles are identical with or without it
(tested). A caller holding a document written against 1.6.0 needs to do nothing: the field is optional and
absent means "no app attached", which is a valid state and not an error. A caller that wants to preserve links
must round-trip the field; one that ignores it loses only the link, never a result.

## report.schema.json 1.9.0 — 2026-10-03 (PC-161: scenario results gain already_blocked_journeys and unchecked_journeys)

**Additive change to `report.schema.json` only.** Each saved-scenario result in the report's `scenarios`
section gains `already_blocked_journeys` (declared journeys that did not flow BEFORE the fault) and
`unchecked_journeys` (journeys whose pre-fault flow the engine could not decide). Both are required arrays,
empty when no journeys are declared. Behaviour change worth knowing: `failed_journeys` now lists only
journeys that flowed before the fault and not after, and `degraded_journeys` only those that flowed before and
now run on a declared fallback. Before, any journey that did not flow was listed as failed, including one that
never worked, so a design that was already broken read as having been broken by the scenario. A scenario's
`verdict` is `not_assessable` (with the reason) when a declared journey was already blocked. A caller holding a
report written against 1.8.0 needs to treat a missing array as empty; the old documents validate against the
old schema unchanged.

Also in this version (found when the schema was regenerated; the engine change that caused it, PC-161's
first commit, had not regenerated the contract): the journey flow results in the report's traffic section gain
an optional `NotAssessable` boolean on both the hop and the journey. It is true when the hop the journey stopped at
could not be DECIDED (an unreadable or unmodelled input) rather than denied; before, the two read identically
("Blocked at ..."). Absent means false, so a 1.8.0 document validates unchanged.

## report.schema.json 1.8.0 — 2026-10-02 (PC-154: Report.narratives added)

**Additive change to `report.schema.json` only.** `Report` gains optional `narratives`: the
LLM-written explanations of the version's findings (`status` complete/degraded, `reason`,
`model`, `annotations[]` each with `finding_id`, `narrative`, `cited_evidence[]` and
`llm_reasoned` provenance, `rejected[]`, and a `notice` saying it was written by a language
model). It is a separate section, never merged into the findings (I3), and omitted when no
narratives are stored. A report written against 1.7.0 validates unchanged.

## workload.schema.json 1.6.0 — 2026-10-02 (PC-128: Workload.service_time_scv added)

**Additive change to `workload.schema.json` only.** `Workload` gains optional
`service_time_scv`: a map, keyed like `capacity`, from a component type to the squared
coefficient of variation of its service time (1 = exponential, 0 = perfectly regular; must be
>= 0). Declared, the latency model uses the Pollaczek-Khinchine M/G/1 mean for that component
type and withholds its p95. Absent, behaviour is exactly as before (M/M/1, stated as an
assumption). Never defaulted from the component type. Driven by the Rung 1 comparison recorded
in `docs/PREDICTED_VS_OBSERVED.md`. A document written against 1.5.0 validates unchanged.

## workload.schema.json 1.5.0 — 2026-10-02 (PC-152: DeclaredJourney.hop_ports added)

**Additive change to `workload.schema.json` only.** A declared journey gains optional
`hop_ports`: a map from a hop's destination (the exact `path` element) to the port that hop
uses, so a multi-tier path can declare internet → ALB on 443, ALB → workload on 8080 and
workload → database on 5432. A hop with no entry uses the journey's `port`, never a port
guessed from security group rules. Keys must be a hop destination on that journey's path
(not its start, not an element the path repeats) and values 1–65535; `Workload.Validate`
rejects anything else rather than silently falling back. A document written against 1.4.0
validates unchanged and behaves exactly as before. The document's own `schema_version`
field is unaffected.

## ir.schema.json 1.4.0 — 2026-10-01 (PC-110: Sizing.region added)

**Additive change to `ir.schema.json` only.** `Sizing` gains optional `region` — the AWS region
code (e.g. `eu-west-1`) a component runs in, stated by the architect. It is the first step of
the per-component region resolution (`core.ResolveComponentRegion`, PC-110): the component's
own region; otherwise the workload's region ONLY if exactly one is declared; otherwise no
region resolves and the component is `cost_unknown` naming `region` — the first of several
is never picked. The canvas sets it through the existing free-form `sizing` map (key
`region`), so `canvas.schema.json` is unchanged. A reader of a 1.3.0 document treats absence
as "no component region". Regenerated golden/template IR fixtures differ only in
`schema_version`.

## report.schema.json 1.7.0 — 2026-10-02 (PC-130: Fault.deregister_target added)

**Additive change to `report.schema.json` only.** The embedded `Fault` gains the optional
`deregister_target` (the target node ID dropped from the load balancer named by `target`),
used only by the new `target_deregistration` fault type. No existing field changes; older
documents validate unchanged. Migration: none required.

## report.schema.json 1.6.0 — 2026-10-01 (PC-110: cost components record their region)

**Additive change to `report.schema.json` only.** Each cost component gains optional
`Region` and `RegionSource` (`component` | `workload`): the region it was priced in and which
resolution step supplied it. Absent when no region resolved (the component is then
`cost_unknown`, reason naming region) or the node type is not priced.

## canvas.schema.json 1.6.0 — 2026-10-01 (PC-113: nacl_rules[].number bounded to 1-32766)

**Tightening of one field in `canvas.schema.json`** (introduced in 1.5.0 the same day, so no
document in the wild can be affected): `CanvasNACLRule.number` now has `minimum: 1` and
`maximum: 32766`. Source: the EC2 API reference for CreateNetworkAclEntry — "Positive integer
from 1 to 32766. The range 32767 to 65535 is reserved for internal use." The catch-all deny
lives in that reserved range and is engine-owned: it can be neither authored nor deleted, so
no canvas document carries it. The server rejects an out-of-range number with HTTP 422
`error_code: invalid_nacl_rule_number` (distinct from `invalid_network_controls`).

## canvas.schema.json 1.5.0 — 2026-10-01 (PC-138/PC-139: CanvasNode.routes and nacl_rules added)

**Additive change to `canvas.schema.json` only.** `CanvasNode` gains two optional fields.
`routes` (`destination_cidr`, `target`) on a route-table node: each becomes a `routes_to`
edge from that node to the target with `destination_cidr`/`target_kind` in its
RawAttributes — the same edge `ingest/routes.go` builds for a Terraform route; only
internet-gateway and NAT-gateway targets are modelled. `nacl_rules` (`direction`, `number`,
`protocol`, `from_port`, `to_port`, `cidr_block`, `action`) on a network-ACL node: stamped
onto `RawAttributes["nacl_rules"]` in the shape `ingest/nacl.go` produces. A subnet attaches
to either by a `depends_on` edge, as in Terraform ingest. `POST /sessions/{id}/canvas` now
rejects an unmodelled route target or a malformed CIDR with HTTP 422
`error_code: invalid_network_controls`. A 1.4.0 document needs no change.

## report.schema.json 1.5.0 — 2026-10-01 (PC-131: Report.scenarios added)

**Additive change to `report.schema.json` only.** `Report` gains `scenarios`: the session's
saved Failure Lab scenarios, each evaluated against THIS report's version at report time
(`name`, `faults`, the simulate `verdict`, `severed_paths`, `cascade`, `failed_journeys`,
`degraded_journeys`). Always an array, `[]` when none are saved. Saved scenarios are
definitions only; no result is ever stored, so a report always reflects the current design.
A reader of a 1.4.0 document treats absence as "no scenarios".

## canvas.schema.json 1.4.0 — 2026-10-01 (PC-105: CanvasNode.availability_zone and cidr_block added)

**Additive change to `canvas.schema.json` only.** `CanvasNode` gains two optional
fields, `availability_zone` (a subnet's one zone — a subnet cannot span zones) and
`cidr_block` (a VPC's or subnet's IPv4 range), stamped by `ingest/canvas.go` onto
`RawAttributes["availability_zone"]` / `["cidr_block"]`: the same keys the Terraform path
already uses, so both producers yield one IR shape. Region ⊃ VPC ⊃ AZ ⊃ Subnet ⊃ resource
nesting is carried by existing `contained_in` edges plus these attributes — an AZ is an
attribute of a subnet (as in Terraform), not a node. A document against 1.3.0 needs no
change. Behaviour change worth knowing: `POST /sessions/{id}/canvas` now rejects invalid
placement with HTTP 422 `error_code: invalid_placement` (see `core/canvas_placement.go`).

## workload.schema.json 1.4.0 — 2026-10-01 (PC-131: DeclaredJourney.fallback added)

**Additive change to `workload.schema.json` only** — the other six schemas are
untouched and remain at their current versions.

`DeclaredJourney` gains one new, optional field: `fallback` (`description`, `path`) —
a journey's DECLARED degraded mode, e.g. a queue buffering payment requests while the
payment rail is down. `path` uses the same vocabulary as `DeclaredJourney.path` and is
evaluated by the same flow engine under the same fault. A journey with no `fallback`
that does not flow simply fails: graceful degradation is never assumed (PC-131's own
rule). A caller holding a document against 1.3.0 needs to do nothing — the field is
optional and absence means "no fallback declared", exactly the prior behaviour.

## report.schema.json 1.4.0 — 2026-10-01 (PC-131: JourneyFlowResult.Degraded/DegradedVia added)

**Additive change to `report.schema.json` only** (consequential to workload 1.4.0
above: the report embeds journeys and per-journey flow results). `JourneyFlowResult`
gains two optional fields, `Degraded` and `DegradedVia`: set only when the primary
path does not flow but the journey's declared `fallback` does. Both are `omitempty`,
so a document from before this change is still valid and a reader should treat absence
as `Degraded: false`.

## canvas.schema.json 1.3.0 — 2026-09-26 (PC-137: CanvasNode.security_group_rules added)

**Additive change to `canvas.schema.json` only** — the other six schemas are
untouched and remain at their current versions.

Found during PC-136: once canvas nodes resolved their capability level, every
canvas-built journey moved past the capability gate and immediately stopped at the
Security Group check, because the canvas had no way to author SG rules at all —
Terraform-loaded designs work because `ingest/securitygroups.go` reads real
`aws_security_group`/`aws_security_group_rule` resources; the canvas had no
equivalent. `CanvasNode` gains `security_group_rules`, a list of the new
`CanvasSecurityGroupRule` (`direction`, `protocol`, `from_port`, `to_port`,
`cidr_blocks`, `source_security_group`) — a structured list, not a string map like
`capability`/`sizing`, since one rule is itself a small record (the same shape
`ingest/securitygroups.go`'s own `normalizeSGRule` already produces, so
`ingest/canvas.go` can stamp it onto `RawAttributes["security_group_rules"]`
unchanged and `core.SecurityGroupProfile` reads it back identically regardless of
which producer built the IR). A component attaches to a security group via the
existing `depends_on` edge type — no new edge type, no new attachment mechanism,
exactly mirroring how the Terraform path already represents SG attachment.

Alongside this contract change, `core/trace.go`'s `sg_dest_ingress` step was
corrected: a resource with genuinely zero attached security groups (no `depends_on`
edge to any node carrying `security_group_rules` at all) now yields `not_assessable`
— missing data, not a computed implicit deny — matching `nacl_check`'s own existing
convention for an unresolvable NACL. A real SG that IS attached but whose own
authored rules simply don't match stays exactly what it always was: a genuine,
computed deny.

## report.schema.json 1.3.0 — 2026-09-26 (PC-125/126: parallel-path fields added)

**Additive change to `report.schema.json` only** — the other six schemas are
untouched and remain at their current versions.

Filed after PC-136 surfaced that PC-125/126's own stated "parallel paths" scope gap
blocked the Card's own named example ("2 of 3 app nodes lost, survivors at 150% of
declared capacity") from ever being built or tested. `core/journey_flow.go` gained
support for a `DeclaredJourney.Path` element naming more than one node ID, joined by
`"|"` — deliberately NOT a `workload.schema.json` change (`Path` stays `[]string`,
no version bump needed there; a `Path` with no `"|"` behaves identically to before).
`JourneyFlowResult` gains `ReachedByGroup` (which of each `Path` position's own
declared members were actually reached, position-for-position) and `JourneyHopFlow`
gains `GroupIndex` (the destination's own position) — together letting a caller see
which parallel members carried a journey and which didn't, under a fault. `ComponentLoad`
gains `LoadDivisionNote`, populated with the real even-split assumption text ONLY for
a component that is actually a member of a currently-reached parallel group of more
than one — PC-126's own "even-split rule tagged assumed and visible in output"
criterion, now genuinely exercised rather than recorded-but-dormant.

## canvas.schema.json 1.2.0 — 2026-09-26 (PC-136: CanvasNode.service_id added)

**Additive change to `canvas.schema.json` only** — the other six schemas are
untouched and remain at their current versions.

`CanvasNode` gains one new, optional field: `service_id` — the real provider
Terraform resource_type string (e.g. `aws_db_instance`, `aws_lambda_function`), the
same key `providers.Registry` is keyed by for the Terraform ingest path. Found during
PC-127 live verification: a canvas-authored node carried no way to identify which
specific AWS/Azure service it represents (`CanvasNode.Type` is a structural category —
`compute` cannot distinguish EC2 from Lambda, which carry different PC-107 capability
levels), so `core/trace.go`'s own capability gate correctly, but uselessly, marked
every canvas-built journey `not_assessable` at its first hop. `ingest/canvas.go`
resolves `service_id` through the exact same `providers.Registry.Lookup` the
Terraform path already uses — no second lookup implementation — stamping
`capability_level` onto `RawAttributes` identically to `ingest/build.go`'s own
`withCapabilityLevel`. Absent, unknown, or mismatched (a `service_id` whose registry
entry's own `NodeType` disagrees with this node's declared `Type`) all leave
`capability_level` unresolved — never guessed, never defaulted (I4) — surfaced by the
same existing `not_assessable` capability-check path a real out-of-vocabulary
Terraform resource already produces.

## report.schema.json 1.2.0 — 2026-09-26 (PC-122: Report.graph added)

**Additive change to `report.schema.json` only** — the other six schemas are
untouched and remain at their current versions.

`Report` gains one new, required field: `graph` (the PC-81 SVG diagram, or a real
failure message — never fabricated, same discipline `AssessResponse.Graph` already
established). Required because the HTML/PDF renderer (PC-122) embeds it directly,
per the Card's own explicit instruction ("Embeds the PC-81 SVG diagram directly, no
re-layout") — a report with no diagram string at all would leave that renderer with
nothing to embed. `core.BuildReport`'s own signature gained a `graphSVG string`
parameter (the caller renders it — core/ cannot do the subprocess I/O `render.SVG`
needs, I1), mirroring how `priceTable PriceTable` already threads pricing data the
pure engine cannot fetch itself into the same function.

## canvas.schema.json 1.1.0 — 2026-09-26 (PC-110: CanvasNode.sizing added)

**Additive change to `canvas.schema.json` only** — the other six schemas are
untouched and remain at their current versions.

`CanvasNode` gains one new, optional field: `sizing` (a free-form string map, same
shape and "untyped at this contract version" discipline as the existing `capability`
field). Keys are `core.Sizing`'s own canonical field names (`instance_type`, `count`,
`instance_class`, `allocated_storage_gb`, `storage_type`, `cache_node_type`,
`load_balancer_type`, `task_cpu`, `task_memory`) — never a Terraform attribute name.
`ingest/canvas.go`'s new `buildCanvasSizing` translates it into a typed `core.Sizing`
exactly the way `buildCanvasCapability` already translates `capability` into a typed
`core.CapabilityModel`. A key absent or blank leaves that `Sizing` field nil —
`cost_unknown` for that dimension, never a guessed default (PC-110's own explicit
acceptance criterion).

## report.schema.json 1.1.0 — 2026-09-26 (PC-132: ReportCostSection.usage_based_charges added)

**Additive change to `report.schema.json` only** — the other six schemas are
untouched and remain at their current versions.

`ReportCostSection` gains one new field: `usage_based_charges` (an array of
`UsageBasedCostEntry` — NAT gateway data processing, internet egress, cross-AZ
transfer, and LB data-processed LCU charges computed from declared traffic, PC-132).
Always present (never omitted/null, same "no null in JSON" discipline as
`Inventory`/`Delta`/`Assumptions`) — empty when no journeys are declared or no price
table was available, both distinguishable elsewhere in the same report (`Traffic.
Available`, `Cost.Available`), so no separate `unavailable_reason` is duplicated on
this field itself.

## workload.schema.json 1.3.0 — 2026-09-26 (PC-132: DeclaredJourney payload sizes added)

**Additive change to `workload.schema.json` only** — the other six schemas are
untouched and remain at their current versions.

`DeclaredJourney` gains two new, optional fields: `avg_request_bytes` and
`avg_response_bytes` (average payload size per request/response) — needed only for
byte-based usage cost (NAT gateway data processing, data transfer, LB data-processed
LCUs, PC-132). Never inferred, per the Card's own explicit instruction: a journey
missing either produces a real `not_assessable` usage-cost result naming the missing
field, not a guessed payload size.

## report.schema.json 1.0.0 — 2026-09-26 (PC-120: seventh frozen contract, new)

New contract, generated from `core.Report` — the report assembly endpoint's own root
type (`GET /sessions/{id}/versions/{n}/report`). No migration note applies to a new
contract's first version; recorded here so its own future changes have a starting
point to diff against.

**Why this contract exists at all, despite Design §5's own earlier v6 forward-note
guess** ("most likely no new contract for the report itself... a pure projection of
results the other five/six contracts already govern," `docs/preflight-technical-
design.md` §5): "projection" describes the report's own VERDICT logic — it invents no
new pass/fail/score, every value traces to an existing engine's own finding/control/
cost record by ID. It does NOT mean the report's own wire shape needs no schema: a
real, structured response spanning six other engines' output (findings, PC-121's three
compliance catalogs, PC-125/126's traffic/load, PC-117's cost, NFR conformance, an
assumptions appendix) is exactly the kind of "genuine new producer" `canvas.schema.
json`'s own precedent already established earns a contract. Design §5 and CLAUDE.md
§8's contract counts are updated in this same change (six frozen contracts → seven).

## workload.schema.json 1.2.0 — 2026-09-25 (PC-135: DeclaredJourney.iam_check added)

**Additive change to `workload.schema.json` only** — the other five schemas are
untouched and remain at their current versions.

`DeclaredJourney` gains one new, optional field: `iam_check` (a new `JourneyIAMCheck`
object — `principal_id`, `action`, and optional `resource_arn`). A caller holding a
pre-1.2.0 workload document is unaffected: the field is `omitempty`, so a document
without it parses exactly as before, and `core.ComputeJourneyFlow` treats a nil
`IAMCheck` exactly as it did before this field existed — network-only structural flow.

**Scope, stated explicitly:** the IAM check applies only to a journey's own FINAL hop
(its ultimate target), not per intermediate hop — see `DeclaredJourney.IAMCheck`'s own
doc comment (`core/workload.go`) for why: the Card's own named examples (Lambda → S3,
ECS task → Secrets Manager) are both end-to-end service calls, and a per-hop version
would need a principal/action/resource declared for every intermediate hop, real,
separate, larger scope this ticket does not attempt.

## workload.schema.json 1.1.0 — 2026-09-25 (PC-124: DeclaredJourney, service_time_ms added)

**Additive change to `workload.schema.json` only** — the other five schemas are
untouched and remain at their current versions.

`core.Workload` gains two new, optional fields: `journeys` (a new `DeclaredJourney`
array — id, name, ordered component `path` (IR Node.IDs, minimum 2), protocol, port,
criticality, and pointer `peak_rps`/`steady_rps`) and `service_time_ms` (a per-node-type
latency budget map, same shape and "absence means unknown" discipline as the existing
`capacity` map). A caller holding a pre-1.1.0 workload document is unaffected: both
fields are `omitempty`, so a document without them parses exactly as before.

**Why this was necessary, not scope creep:** journeys were already a real concept in
this codebase (PC-14/82's own `core.Journey` computes per-journey reachability), but
there was no first-class, architect-declared version of one with load attached — the
Card's own words, "make it explicit." Named `DeclaredJourney` here, deliberately
distinct from the pre-existing `core.Journey` (`core/simulate.go`) — that type is a
*computed* `/simulate` response fact ("did this entry-point-to-target path survive"),
a different concept that happens to share the English word; a real Go name collision,
resolved by not reusing the same identifier for two different things.

**No second capacity concept, per the Card's own explicit instruction:**
`DeclaredJourney` carries no capacity field of its own — per-component capacity is
still `Workload.Capacity` (unchanged, pre-existing), looked up via a new, GENERAL key
convention this ticket establishes and records (`core.JourneyCapacityKey`: a node's
own `NodeType` string, suffixed `_rps` — e.g. `"managed_database_rps"`). This is a new
convention, not a pre-existing GENERAL one being reused — `core/simulate.go`'s own
`SurvivingCapacity` call already reads this same map, but via one single hardcoded
key (`"app_node_rps"`, scoped only to its own PC-82 container_workload capacity
check), not a scheme any caller can resolve for any component's own node type. That
pre-existing key is left exactly as it was (renaming or removing it would break
`core/simulate_golden_test.go`, which depends on it being declared) — the new
convention is additive, living alongside it.

`core.EvaluateJourneyLoadReadiness` (`core/journey.go`) is the acceptance criterion
made real: a journey missing `peak_rps`, `steady_rps`, referencing an unknown IR
component, or missing a capacity declaration (by the new convention) for any real
component's node type is honestly `not_assessable`, naming the specific gap —
structural flow (PC-125) still works regardless; only *load* results are gated on
this. Full load distribution and bottleneck detection remain PC-125/126's own job;
this is the readiness gate those tickets build on.

`golden/workload.yaml` updated: `app_node_rps: 500` is kept, unchanged (load-bearing
for the pre-existing `/simulate` capacity check), with new keys
(`container_workload_rps`/`managed_database_rps`/`load_balancer_rps`/`dns_rps`) added
alongside it. A `checkout` journey (DNS → ALB → EKS → RDS, fully declared, matching
every new capacity key above) and a `settlement` journey (EKS → SQS) deliberately left
without `peak_rps`/`steady_rps` — a real, checked `not_assessable` case, the same
"golden fixtures include a checked not_assessable case" discipline PC-15's own
findings fixtures already established.

## ir.schema.json 1.3.0 — 2026-09-25 (PC-133: IAM policy model added)

**Additive change to `ir.schema.json` only** — the other five schemas are untouched
and remain at their current versions.

`core.Node` gains three new, optional fields: `iam_identity_policies` (a new
`PolicyDocument` array), `iam_trust_policy`, and `iam_resource_policy` (both single,
optional `PolicyDocument`s). `PolicyDocument` is a new type: `{id, version, statements,
provenance}`, where each `PolicyStatement` is `{sid, effect, principal, action,
not_action, resource, not_resource, condition}` — the real AWS IAM policy JSON shape,
field for field. `principal` and `condition` are untyped (`any`/free-form object):
AWS's own real JSON allows several genuinely different shapes for each (a bare
string, `"*"`, or an object with `AWS`/`Service`/`Federated` keys for `principal`; an
arbitrarily nested object for `condition`) — normalizing them into one fixed shape
would mean silently discarding whichever shape didn't fit, exactly what "wildcards
and conditions must be represented faithfully" (this ticket's own acceptance
criterion) forbids.

A caller holding a pre-1.3.0 IR document is unaffected: all three fields are
`omitempty`, so a document without them parses exactly as before.

**Why this was necessary, not scope creep:** identity nodes (`NodeTypeIdentity`) have
existed since PC-13/78, but only as a structural fact ("this role exists") — no
engine could answer "can this role read this bucket/table/secret" without the actual
policy documents in hand. PC-134 (policy evaluation) and PC-135 (integration into
traces/failure-lab/compliance) both need this data to exist in the IR first.

**Modelled scope**, stated directly (this ticket's own acceptance criterion): a
principal (role, already modelled), identity policies (inline `aws_iam_role_policy`
and managed `aws_iam_policy` + `aws_iam_role_policy_attachment`), a trust policy
(`aws_iam_role`'s own `assume_role_policy`), and a resource-based policy (e.g.
`aws_s3_bucket_policy`). **Not modelled**: policy variables (`${aws:username}`),
permission boundaries, service control policies (org-level, outside any single
Terraform bundle), IAM Access Analyzer findings, and condition *evaluation* beyond
verbatim storage (PC-134's own job — every condition key is preserved here regardless
of whether PC-134 ever learns to evaluate it, so that engine can report an
unsupported one as `not_assessable` rather than silently ignoring it).

Terraform ingest populates this from real resource attributes: `assume_role_policy`
(hand-verified against the golden AWS bundle's own real trust policies — 3 real
roles, `golden/aws/iam.tf`), and a new, dedicated synthetic fixture
(`ingest/testdata/iam-fixture/`, since golden/aws has none of the other three
resource types at all) for inline/managed identity policies and a resource-based
bucket policy — real JSON heredoc strings (never `jsonencode()`, a Terraform function
call this project's own static-literal ingest scope, CLAUDE.md §15, cannot capture at
all), exercising both the bare-string and array shapes of `Action`/`Resource` AWS
itself allows.

## ir.schema.json 1.2.0 — 2026-09-25 (PC-115: Node.Sizing added)

**Additive change to `ir.schema.json` only** — the other five schemas are untouched
and remain at their current versions (`canvas.schema.json` deliberately not bumped;
same reasoning as PC-111's own entry below — sizing authoring in the canvas UI is
separate, not-yet-built work).

`core.Node` gains one new, optional field: `sizing` (a new `Sizing` struct, entirely
`omitempty` at both the field and the struct-field level — mirroring
`CapabilityModel`'s own "every field a pointer, absence means not known, never a
default" discipline). A caller holding a pre-1.2.0 IR document is unaffected: every
node that existed before this ticket simply carries no `sizing`, exactly as if the
field had always been absent-and-optional.

**Why this was necessary, not scope creep:** the IR deliberately never carried sizing
before this — no failure scenario needed it (scenario-driven minimalism, CLAUDE.md §8).
The cost engine (PC-116/117) does: computing a real per-component cost estimate needs
to know what an architect actually declared (instance type/class, count, storage),
never a "typical" assumed size. `Node.RawAttributes` could not honestly serve this
role — it is a provider-specific, verbatim, untyped bag; `Sizing` is canonical,
cross-provider vocabulary the same way `CapabilityModel` already is.

**Region is deliberately NOT part of `Sizing`**: `Workload.Regions` (unversioned,
`workload.schema.json`, unchanged) already declares it — no per-node region field
exists anywhere in the IR (`core/simulate.go`'s own `region_loss` doc comment already
states this), so adding one to `Sizing` would duplicate, not reuse, the real source of
truth.

**Count is a sizing fact, not a capacity fact** — `Workload.Capacity` (PRD §4's own
capacity semantics) remains the only source of truth for capacity; `core/sizing_test.go`
structurally proves nothing in `core/simulate.go`'s capacity-handling code reads
`Sizing` at all.

Terraform ingest populates `Sizing` from real resource attributes on the golden
AWS bundle: `instance_class`/`allocated_storage`/`storage_type` (RDS),
`node_type`/`num_cache_clusters` (ElastiCache), `load_balancer_type` (ALB), and
`instance_types[0]`/`scaling_config.desired_size` merged from a companion
`aws_eks_node_group` resource onto its owning EKS cluster node (`ingest/sizing.go`).
Golden fixtures regenerated; diff is `sizing` additions plus `version_hash` and
`schema_version` only, hand-verified.

## ir.schema.json 1.1.0 — 2026-09-25 (PC-111: routes, IGW, NAT — Edge.RawAttributes added)

**Additive change to `ir.schema.json` only** — the other five schemas are untouched
and remain at their current versions (`canvas.schema.json` deliberately not bumped;
see below).

`core.Edge` gains one new, optional field: `raw_attributes` (an untyped object,
`omitempty` — mirroring `core.Node.RawAttributes`, already frozen since v1). A caller
holding a pre-1.1.0 IR document is unaffected: every edge that existed before this
ticket (`contained_in`, `depends_on`, etc.) simply carries no `raw_attributes`, exactly
as if the field had always been absent-and-optional.

**Why this was necessary, not cosmetic:** a `routes_to` edge (route table -> IGW/NAT)
needs to carry its destination CIDR — `core/internal/analyse`'s longest-prefix-match
route selection (AWS VPC User Guide, "How route priority works," verified 2026-09-25)
needs the real CIDR, not just "a route exists to this target." A plain `(From, To,
Type)` triple cannot express that; `Node.RawAttributes` already established the exact
precedent (real per-element data a fixed field set can't anticipate) this reuses on
the edge side.

**`canvas.schema.json` NOT bumped, a stated decision, not an oversight:** PC-111's own
Card asks for a canvas schema bump "if the canvas can author routes." It cannot yet —
the Architect Workspace's route/IGW/NAT authoring UI is separate, not-yet-built work
under the PC-96 epic. When it lands, `canvas.schema.json` gets its own version bump and
migration note at that point, on the same "extended when a genuine new producer earns
one" standard `canvas.schema.json` was itself added under.

## canvas.schema.json 1.0.0 — 2026-09-22 (PC-86 groundwork: sixth frozen contract)

**New contract, not a change to the existing five.** `core.CanvasDocument` (nodes +
edges the canvas UI produces, PC-85) is frozen the same way the original five were —
decided explicitly before PC-86's own ingestion logic was built, not left implicit as
"whatever `canvas/src/serialize.ts` currently happens to emit." Without this, a later
change to the canvas (PC-87 adding real capability structure, for instance) could
silently drift from what the Go-side parser expects — the same class of
producer/consumer mismatch already caught and fixed twice elsewhere in this codebase
(the `FailoverMechanismNone` sentinel mismatch, PC-14; the `BuildScorecard`/
`ComputeDelta` `not_assessable` exclusion, PC-83).

`canvas/src/types.ts`'s own `CanvasDocument` is now the mirror of this Go struct — the
same relationship `core/ir.go`'s `NodeType`/`EdgeType` already has with
`canvas/src/goldenVocabulary.ts` (one source of truth, mirrored deliberately, not
independently redefined on the TypeScript side).

## finding.schema.json 1.2.0 — 2026-09-20 (PC-18: EvidenceRef.Attribute added)

**Additive change to `finding.schema.json` only** — the other four schemas are
untouched and remain at their current versions.

`EvidenceRef` gains one new, optional field: `attribute` (the specific field a
compliance check evaluated, e.g. `storage_encrypted`). `node_id` already served as the
"resource address" and `description` already served as the "rationale" — PC-18's own
acceptance criterion ("every finding includes resource address, attribute, and
rationale") needed only this one genuinely new field, not a redesigned evidence shape.

**Migration**: additive and optional (`omitempty`) — every document valid against 1.1.0
remains valid against 1.2.0 unchanged. No migration action required for existing
documents; new compliance findings should populate `attribute` going forward.

## finding.schema.json 1.1.0 — 2026-09-20 (PC-17: Dimensions typed)

**Breaking change to `finding.schema.json` only** — `ir`, `provenance`, `workload`, and
`adr` are untouched and remain at 1.0.0 (per-contract independent versioning; see
`cmd/gen-contracts`, itself corrected in this same change to actually support that
rather than stamping one global version on all five).

`Finding.Dimensions` changes from the 1.0.0 placeholder (`map[string]any`) to
`core.FailureMode` — CLAUDE.md §10's FM-xxx record, real dimensions: `impact`,
`likelihood`, `detectability`, `recoverability`, each independently
not_assessable-capable, plus `trigger`/`affected_components`/`blast_radius`/
`detection`/`existing_mitigation`/`gap`/`recommendation`.

**Migration**: any document holding the old `dimensions: {}` placeholder shape does not
validate against 1.1.0 — there is no backward-compatible reading of an untyped map as
the new typed structure. No documents existed in production against 1.0.0 (this is the
schema's first real use), so no live migration is required; regenerate any document
from source instead of attempting to reshape one that predates this change.

**Also corrected in this pass**: `Finding.Detection` (top-level) is retired. An earlier
draft had a same-named field with an entirely different, invented enum (`structural |
compliance_rule | simulation | live_observation`, guessed before CLAUDE.md §10's real
text was available) answering a different question ("how was this finding computed").
That guess was never released in a schema version anyone depended on (it existed only
inside 1.0.0's development, not a tagged freeze), so this is not tracked as its own
breaking change — but is recorded here for the same reason every other correction in
this log is: so the history of what was guessed versus grounded stays visible.

## 1.0.0 — 2026-09-20 (initial freeze)

All five schemas frozen for the first time: `ir`, `provenance`, `workload`, `finding`,
`adr`. No migration — this is the baseline every future entry diffs against.

Known gaps in this baseline, carried forward rather than silently fixed later without a
record of why they existed:

- **`finding.schema.json`: `Dimensions` is an untyped placeholder.** Design §5 calls for
  a "four-dimension failure model" but no source text available at freeze time named the
  four dimensions. PC-17 owns replacing this field's type — that will be a breaking
  change to `finding.schema.json` (a typed object replacing `map[string]any`), version
  bump required, this file updated then.
- **`ir.schema.json`: `Node.Provenance` is one Provenance per node, not per field.**
  PRD §4 states the general principle as per-field ("every field in every response
  carries a source tag"); this baseline applies it at node granularity as a stated
  simplification. PC-11's full IR design may need per-field provenance, which would be
  a breaking change to `ir.schema.json`'s `Node` shape.
- **`workload.schema.json`: `Requirement.Value` and `Finding.Outcome.Value` are untyped
  (`any`).** PRD §4 does not constrain a requirement's value to one type (a duration, a
  percentage, and a string are all valid requirement values in the examples given), so
  this is a considered choice, not a placeholder — unlike the two gaps above, no future
  PC is expected to "fix" this one away. (`Finding.Dimensions` itself was untyped at
  1.0.0 too, but that one WAS a placeholder — see the 1.1.0 entry above, where PC-17
  replaced it.)
