# ADR-008: HCL ingest accepts Preflight-authored annotations

- **Status:** Accepted
- **Date decided:** 2026-10-13
- **Ratified into this log:** 2026-10-13 (PC-164, epic PC-162 "Local Dev Lab")
- **Provenance:** written against the PC-164 issue record after a spike that hand-wrote
  `serverless-api` as HCL, ran it through `ingest.Ingest` and diffed it against
  `ingest.IngestCanvas`. The round-trip losses named in Context were observed in that
  spike, not inferred.

## Context

PC-164 generates an OpenTofu/Terraform bundle from a canvas design: the same bundle
applies to Floci locally (ADR-007), is exported to the user, and later deploys to the
sandbox. Its acceptance bar is a round trip: export the bundle, re-ingest it through
the ordinary HCL path, and get the same engine output the canvas design produced.

Plain Terraform cannot carry everything a canvas design states:

1. **Edge semantics.** HCL ingest derives edges from references
   (`ingest/build.go` `buildEdges`): `depends_on`, or the target mapping's
   `reference_edge_type` (`contained_in` for a subnet). A canvas `routes_to`
   (DNS → Lambda) or `reads/writes` (Lambda → DynamoDB) has no Terraform reference at
   all, or comes back as `depends_on`. Reachability and simulation read edge types, so
   this changes results, not just labels.
2. **Capability values with no reverse mapping.** `dynamodb.yaml`, `lambda.yaml`,
   `instance.yaml`, `s3.yaml` and `sns.yaml` declared no `source_attribute`s, so a
   canvas-stated `server_side_encryption=true` on a DynamoDB table came back nil.
3. **Design intent with no Terraform attribute.** The network templates record
   unmodelled intent as named `design_*` capability strings (`golden/templates/README.md`).
   No AWS resource argument holds them.
4. **Node identity.** Canvas node IDs come from the UI's `freshID` (`compute-3`), not
   Terraform addresses. HCL ingest names a node by its resource address.

## Decision

### 1. Real Terraform first; annotations only for what Terraform cannot say

The generator expresses everything it can as real resource arguments and references:
placement, CIDRs, security-group, NACL and route rules, sizing, and capability values
that a mapping declares a `source_attribute` for. Item 2 above is fixed by adding the
missing `source_attribute`s to the mapping YAMLs, not by an annotation.

An annotation is used only for the three things in Context that Terraform has no
argument for: an edge's type, a `design_*` intent value, and the canvas node identity
behind a resource address.

### 2. One annotation carrier: a generated `locals` block

All annotations live in one generated file, `preflight.tf`, as a single
`locals { preflight = { ... } }` value with three keys:

- `schema` — `"preflight-bundle/1"`. Ingest reads annotations only when this exact
  value is present, so a hand-written Terraform bundle is never reinterpreted.
- `nodes` — resource address → `{ id, type, label, design }`. `design` holds only the
  canvas capability keys that no mapping can carry as a real argument.
- `edges` — canvas edges, as `{ id, type, from, to }` in resource addresses.

`locals` was chosen over resource tags because it works for every resource type
(`aws_route53_record`, `aws_route_table` and NACL entries take no tags), adds nothing to
real cloud state, and keeps generated-only data out of the resource bodies ingest
already reads. `terraform validate` / `tofu validate` accept it, and apply ignores it.

### 3. Every resource carries its canvas node ID

Each generated resource is preceded by a `# preflight:node <id>` comment and a line with its label, for a human
reading the bundle, and is keyed by address in `local.preflight.nodes`, which is
machine-readable. Apply errors name resource addresses, so that map is how PC-166 turns
an error back into a canvas node. No tag is added: it would only exist on taggable
types, and it would change real resource state.

### 4. How ingest reads annotations

When `local.preflight.schema` is present, `ingest.Ingest`:

- renames each node from its address to its annotated canvas `id`, and every edge
  endpoint with it;
- keeps the mapping's `node_type`. The annotated `type` is a cross-check only: a
  disagreement is ignored and the real resource wins;
- adds annotated `design` values to the node's capability and raw attributes;
- adds each annotated edge. If a reference-derived edge already joins the same two
  nodes, the annotation sets its type. An annotation never removes a relationship a
  real reference creates.

A canvas value is a user statement whichever carrier delivers it, so everything read
from an annotation is provenance `stated`. Annotated edges carry their own provenance,
sourced to `preflight.tf:<line>:<address>`. Design values do not yet: a node has one
provenance for the whole node (the v1 simplification in `core/ir.go`, `Node`), so merged
design values sit under the resource's own source. Per-field sourcing waits for PC-11
(see Consequences).

A design value never overrides a resource argument. If the resource already sets the
argument (for example `multi_az = false` hand-edited after generation), ingest keeps the
real value in both raw attributes and capability, and the annotation's value is ignored.

### 5. Values the design does not state are never invented

Some arguments are required to apply a resource (a Lambda's `runtime`, a DynamoDB
table's `hash_key`) but are not part of the design. The generator emits each as an input
variable with no default (`var.<name>_<argument>`), declared in `variables.tf`. The
deployer, or the Floci tfvars that PC-165 supplies, provides the value. The generator
never writes such a value as a literal: ingest would read a literal as `stated`, and a
guessed `instance_class` would become a cost the user never declared.

### 6. The provider is switched by one variable

`providers.tf` holds one `provider "aws"` block. `var.preflight_target` (`aws` or
`floci`) decides whether it points at the Floci endpoint (ADR-007) with dummy
credentials, path-style S3 and skipped account checks, or at real AWS with the normal
credential chain. Resource code is identical for every destination.

## Rejected alternatives

- **Compare a normalised IR that ignores edge types.** It passes while the re-ingested
  design gives different findings. The bar is identical engine output.
- **Embed the whole canvas document and rebuild from it on re-ingest.** The round trip
  becomes trivially exact and proves nothing: the Terraform that is applied would never
  be what was assessed.
- **Resource tags for node identity and edge types.** Not every type takes tags, and
  tags change real cloud state for metadata only Preflight reads.
- **Comments as the machine-readable carrier.** The HCL parser drops comments.

## Consequences

- HCL ingest is no longer plain-Terraform-only. The gate on `schema` keeps that limited
  to bundles Preflight generated.
- A user who edits the exported bundle and re-ingests it still gets a real assessment
  of the real arguments; a stale annotation can only retype an edge or label a node,
  never override a resource argument.
- The generated bundle is only as faithful as the generator's per-resource emitters.
  The round-trip test (findings and failure output byte-identical to each template's
  checked-in fixtures) is the guard.
- Nodes whose service the registry cannot generate are reported per node and left
  out of the bundle, along with every edge touching them. The round-trip comparison for
  a template with such nodes is against its fixtures with those nodes removed.

## Revisit triggers

- A real Terraform argument or reference appears for something an annotation carries
  today (e.g. a modelled API Gateway integration for DNS → Lambda). Move it to the real
  argument and drop the annotation.
- Ingest needs per-field provenance (PC-11). Annotation-sourced values would then need
  their own provenance, not the node's.
- A second generated-bundle schema version is needed. `schema` is the version switch.

## Amendment 2026-12-25: service settings and connection purposes

**Status:** Accepted. Extends §2 and §4. `schema` stays `"preflight-bundle/1"`: both keys are optional, a bundle
written before them reads exactly as it did, and an older Preflight ignores them.

The canvas can now state settings that change what a service connects to (`service_settings`) and why a
connection exists (`purpose`). §1 still decides where each goes:

- A setting a plain resource argument states is written as that argument (`engine`, `load_balancer_type`), never
  also as an annotation. `vpc_attached = "true"` writes a real `vpc_config` block.
- A setting no single argument states goes into the node's annotation as `settings`, a list of `{key, value}`. This
  includes `vpc_attached`, because the subnets may be input variables, which ingest cannot read back. It is a list,
  not a map, because a design may name a setting with a word Terraform reserves (`for`).
- A connection's `purpose` goes into its annotation. Terraform has no argument for it.

Reading them back:

- A resource argument that can be read wins over the annotation.
- If the argument is there but cannot be read, the annotation supplies the value, unless the annotation says the
  argument is absent. Then the value is recorded as unreadable.
- If the argument is absent and the annotation says it should be there, someone edited the bundle. AWS's documented
  default for an absent argument is recorded, as `assumed`.
- AWS's default is not recorded on an annotated node in any other case. The design did not state it, and the same
  design must read the same whether it was drawn or exported and read back. This includes a value nobody can use,
  such as `vpc_attached = "True"`: it comes back as it was written, never as `false`.
- An unknown purpose is an error that names the connection, and a setting with no name is one that names the
  resource. Neither is dropped or guessed.

## Amendment 2026-12-26: what the drawing already answers is written

**Status:** Accepted. Extends §2, §4 and §5. `schema` stays `"preflight-bundle/1"`: the new key is optional, and an older
Preflight that ignores it reads the role's policy as one the design states.

**Why:** §5 left out every value nobody had typed, including those the drawing shows. A security group in no box asked for
a VPC although every service that uses it stood in one, and a role asked for its policy although an arrow said which service
uses it. The export of an ordinary three-tier network then failed its own test on a policy with no value. A value that
follows from the drawing is `derived`, not guessed, so leaving it out was the less honest answer.

**Decision:** the generator writes a value when the drawing gives exactly one answer.

- **The VPC** of a subnet, a gateway or an endpoint is the box it stands in. A security group, a network ACL, a route table,
  an internet gateway and an endpoint also get it from what uses them, and if that says nothing, from the groups and routes
  they are tied to. Each of them belongs to one VPC: "You can assign a security group to resources created in the same VPC as
  the security group" (docs.aws.amazon.com/vpc/latest/userguide/vpc-security-groups.html, 2026-12-26).
- **The address of a public NAT gateway** is an `aws_eip` written beside it: "You create a public NAT gateway in a public
  subnet and must associate an Elastic IP address with the NAT gateway at creation" (vpc-nat-gateway.html, 2026-12-26). A
  private one gets none.
- **Who may use a role** are the services drawn as using it, by the name AWS has for each in a trust policy. Those names are
  cited data (`trusted_by` in `providers/aws/iam.yaml`). They stand in the role's own file, not in each service's, because
  several services that use roles have no mapping file.
- **A function's role** is the one role it is drawn with.
- **The region** is the default of its variable when every zone and region in the drawing names the same one: "The code for an
  Availability Zone is its Region code followed by a letter identifier" (docs.aws.amazon.com/AWSEC2/latest/UserGuide/
  using-regions-availability-zones.html, 2026-12-26). It stays a variable, because a build may still set another.

**Two answers are no answer.** A group used in two VPCs is written with an input variable, and the export names both. It never
picks one. With no answer at all the export says so. A role that nothing uses, with no policy stated, is left out with a
sentence: a role has to name who may use it, and there is no one to name.

**Reading it back.** A reference such as `aws_vpc.main.id` states nothing a drawing does not. A role's policy does: read as an
argument it would be `stated`, and the exported design would pass a check the drawing leaves `not_assessable`. So the node's
annotation gets `derived`, a map from argument to the value the generator wrote. While the argument still has that value, ingest
treats it as absent. Once someone changes it, the argument is theirs and is read like any other.
## Amendment 2026-12-26: a service that is several resources

**Status:** Accepted. Extends §1, §3, §4 and §5. `schema` stays `"preflight-bundle/1"`: the new key is optional.

**Why:** one box is not always one resource. An instance takes its role through an instance profile, an Aurora cluster has no
compute without instances, and a load balancer passes nothing on without a listener and a target group. The generator wrote
one resource for each box, so an ordinary web design came out as code that applies and does nothing, or was left out.

**Decision:** the generator also writes the resources that stand between two boxes, or that one box needs to do its work. They
are written under the `# preflight:node` line of the box they belong to, and have no entry in `nodes`: they are not in the
drawing.

- **What the drawing says is written.** An arrow from a load balancer to an instance is one attachment. A listener and a target group get their port from the inbound rules of the
  security groups when those give exactly one, and are inputs when they do not. A load balancer and its targets in security
  groups that open two ports have two answers, so neither is written.
- **What it does not say is an input, or is not written at all.** The image of an instance and the engine of a database are
  inputs. The certificate of a listener that speaks HTTPS is an input too. When the protocol itself is an input, the
  certificate may stay empty, because only some protocols need one. A health check is never written, because AWS has a default
  for each part of it.
- **A default of AWS that is known to be a bad one is not taken silently.** A listener that code makes without a TLS policy gets
  `ELBSecurityPolicy-2016-08`, which still accepts TLS 1.0 (Elastic Load Balancing, describe-ssl-policies.html). So the policy is
  a variable, its default is the one AWS recommends, and its description says that the design does not state it. The name is
  cited data (`load_balancing.security_policy` in `providers/aws/alb.yaml`). This is the only such value. A new one needs the
  same two things: AWS's own words for the recommendation, and a variable that shows it.
- **An order that no argument says is written.** A load balancer on the internet and a public NAT gateway wait for the internet
  gateway of their VPC, and a new target group is made before the old one goes. Without that, an apply, the next change or a
  destroy can fail halfway on the order.
- **What the code of a part does not have is said, and is no task.** A size the service does not take is listed with
  `not_in_code`, apart from what a part still needs.
- **What one target group cannot hold is said, by name.** Targets of two kinds, or in another VPC, are not split over groups
  the drawing does not have.

**Reading it back.** Ingest joins an instance to its role through the profile, and puts the class of the cluster's instances on
the cluster, for any Terraform and not only for a bundle of its own. The other companions add nothing to the graph: the arrow
that they came from is in `edges`. A size the design states and no argument can carry goes into the node's annotation as
`sizing`, a list of `{key, value}` like `settings`. An argument wins over it.

## Amendment 2026-12-26: what a check of the generated code found

**Status:** Accepted. Extends §4 and §5, and changes one rule of the amendment above. `schema` stays `"preflight-bundle/1"`.

**Why:** the generated code was read by someone who only had the drawing and AWS's pages. It applied, and in some places it did
less than the drawing says without saying so, or it had a value nobody gave.

**What changed:** the amendment above said that an Aurora cluster drawn in two zones has one instance in each. The drawing says in
which zones the cluster may stand. It does not say how many instances it has, and each one costs money and decides what happens when
a zone is lost. So the number is an input. The code spreads the instances over the drawn zones.

**Decision:**

- **An arrow from a queue to a function is the trigger**, an `aws_lambda_event_source_mapping`. For a table the trigger reads a
  stream that the drawing does not have, so the export says that it is missing.
- **A DNS name drawn to one load balancer is an alias to it.** Its type "A" is `derived`: the load balancer answers on IPv4 in every
  drawing. A record of type CNAME gets the name of the load balancer instead. A name drawn to a load balancer and to anything else
  leads to neither.
- **A function drawn in subnets and with a security group stands in them.** Whether it is attached to a VPC is a setting of its own.
  Where the design leaves it open, the drawing answers it, so the attachment is `derived` as well. With only one of the two drawn
  it is not written, and the export says that the function is then outside the network.
- **What a role lacks is said.** The arrows of a function show which services it calls, and not what it may do there. That is no
  policy, so none is written. The export names the services, and AWS's own managed policies where AWS has one for the job. The
  names are cited data (`role_permissions` in `providers/aws/iam.yaml`).
- **The last copy of a database is asked for.** Without a name for it, AWS refuses to delete the database, and Terraform stops
  halfway through a destroy. An empty answer means that no copy is kept. Neither is a choice for Preflight.
- **A port for signing in to a machine is not where a load balancer sends its visitors.** Port 22 and port 3389 are not taken
  as the answer when the load balancer speaks HTTP.
- **One place for one thing.** A subnet drawn with two route tables gets neither, and the export names both. The same holds for two
  network ACLs.
- **What the provider refuses and the code cannot show is said.** A part with subnets in too few zones is valid code, and a local AWS
  builds it. The export takes this from the design's own list of problems.

**Reading it back:** a security group, a route table or an internet gateway that nothing uses may have no VPC. That makes answers about
the network unknown (`affects: network`), and no longer answers about zones, which do not depend on it.

## Amendment 2026-12-26: names start with `preflight-`

**Status:** Accepted. Extends §5. `schema` stays `"preflight-bundle/1"`.

**Why:** §5 asks for the name of a resource that needs one. A bucket, a database, a security group, a load balancer, a role and
the groups around them do not need one: without it the Terraform provider makes up "terraform-" or "tf-lb-" and a number. In a
list of resources that says nothing about the design or the part.

**Decision:** the code gives these the start of a name, `preflight-` and the name of the part in the code, through the argument
the provider has for it (`name_prefix`, `bucket_prefix`, `identifier_prefix`, `cluster_identifier_prefix`). The number the
provider puts after it stays, so a second copy of the design in one account still gets names of its own.

- **The name in the code is used, not the label.** AWS cannot rename most of these. A label is changed freely, and that must
  not replace a bucket.
- **A load balancer and a target group get a whole name.** The provider takes at most 6 characters as the start of theirs. The
  name ends in a code made of what AWS cannot change in one that exists, such as the VPC and the port. So the resource that
  replaces another has another name, and a new target group can be made before the old one goes.
  A drawing without a VPC gets a `terraform_data` resource called `copy`. It holds nothing, and its ID is another one in each copy
  of the design, so the name is made with that.
- **It is no statement of the design.** No check reads a name.

**Consequence:** code that was exported before this and applied has other names. Applying the new code there **replaces** those
resources, databases and buckets with it. Someone who has applied such code keeps the old names by leaving these arguments out.

## Amendment 2026-12-26: services the provider data does not map

**Status:** Accepted. Extends §1, §2 and §4. `schema` stays `"preflight-bundle/1"`. The new keys are optional.

**Why:** the generator could write only services that have a mapping in `providers/aws`, and a mapping is what Preflight needs to
predict how a service fails (ADR-010). A design with Kinesis, Cognito or IoT Core lost those parts in a local build and in the export.
Writing a resource asks for less: its arguments, and what it needs from the parts beside it.

**Decision:**

- **A service can be written without a mapping.** The generator states its kind of part and its resource type. It is still listed and
  reviewed as before, and not simulated.
- **Its annotation says which part it is.** Ingest cannot know that from the resource type. So a node may have three more keys:
  - `service`: the service, as the canvas names it.
  - `wrote`: for each stated value, the arguments it was written as. Someone may change such an argument later. Then the statement of
    the design no longer holds, and it is dropped. Nothing is read out of the new value. A service with a mapping has it too, for a
    value that none of its arguments gives back: the default action of a web ACL and the encryption of a cluster's secrets.
  - `beside`: the addresses of resources that belong to this part and are read as a part of it, such as the second rule of IoT Core
    or the machines of a cluster. They count as known only while the part itself is in the code.
- **An arrow says which resource stands for it.** An entry of `edges` may have the key `by`, with the address of that resource: the
  association of a web ACL, a rule of IoT Core, a delivery, or the trigger of a function. The arrow counts as long as the resource is
  there and refers to both ends, itself or through one that stands for the part, such as a Lambda alias. When a person gives the
  resource another name, another one of its type that refers to both ends takes its place. When they take it away, the arrow goes too.
  When they point it elsewhere, the arrow goes. Then it is read for what it says now when its type has a mapping, and listed as not
  checked when it has none or cannot be read. An arrow without `by` is kept as before.
- **Without the annotation nothing changes.** In Terraform that Preflight did not write, these types stay outside the vocabulary.
- **A choice the drawing does not have is an input or is said.** The query of an IoT rule, the version of Flink, the capacity of a
  stream and the image of a cluster's machines are inputs. The rules of a firewall, the subscribers of a topic, the value of a
  secret and what an event bus passes on are listed as still needed (the last one is written since the amendment of 2026-12-27). So is what AWS passes on only after somebody turns it on, such as
  the records of a table to a stream.
- **What has more than one form is left out, with the reason.** A serverless cache, a delivery to anything but a bucket, and a cluster
  outside every subnet are not written as something else.

**Consequence:** for such a part, a change in the code to an argument that says neither a stated value nor an arrow is not seen when the code is read
again. That is the price of having no mapping. It goes away for each service that gets one.

## Amendment 2026-12-27: events and failed messages flow on their own

**Status:** Accepted. Extends §5 and the amendment above. `schema` stays `"preflight-bundle/1"`, and there is no new key.

**Why:** an arrow out of an event bus says where events go, and an arrow from a queue to a queue says where failing messages go. The
code left both out, because the drawing does not say which events and after how many tries. That is a value to ask for, and no reason
to leave out the rest.

**Decision:**

- **An arrow from an event bus to a queue, a topic or a function is a rule of its own**, with its target and what lets the rule in
  there. The event pattern is an input. For any other target the export says that a rule is missing. A rule to a Kinesis stream, for
  example, works with a role, and the drawing has none for it.
- **The target stands for the arrow** (`by`), because it names the bus and what the events go to. The rule belongs to the bus
  (`beside`), and so does the permission of a function.
- **A queue and a topic have one policy each, written with them.** AWS keeps one policy for a queue, so two resources would put each
  other out. Whatever else gets to send to a queue later goes into the same policy. The one of a topic keeps the statement that AWS
  gives every topic, because setting another policy takes that one away.
- **An arrow from a queue to a queue is the redrive policy of the first one.** The number of tries is an input. The queue itself stands
  for that arrow. When a person takes the policy away or names another queue in it, the arrow goes, and the queue is read for what it
  says now. When the policy no longer refers to a queue of the bundle itself, but to a variable, a local, an ARN or a queue that is
  not there, the arrow goes too, and the assessment names a connection that could not be checked. This holds for every bundle. It is
  not in the list of resources that were not checked, because the queue itself is read. A drawing with two queues for the failed
  messages of one, or with queues that lead back to each other, gets no redrive policy, and the export says why.
- **The events of AWS services reach only the default bus of the account**, and a bus in the code is another one. When the drawing has
  such a service send its events to it, the export says that a rule on the default bus has to pass them on. `generate/default_bus.go`
  lists these services, with the page of AWS for each. A service that can reach a bus by its name is not on that list.
- **An encrypted queue that a bus sends to still needs a KMS key.** AWS asks for one that its owner manages and that EventBridge may
  use. The drawing does not have it, so it is said.
