# ADR-007: Local engine — Floci, hidden OpenTofu, full rebuild on change

- **Status:** Accepted
- **Date decided:** 2026-10-13
- **Ratified into this log:** 2026-10-13 (PC-163, epic PC-162 "Local Dev Lab")
- **Provenance:** written directly against the PC-163 issue record (Card, Conversation,
  Confirmation), before any local-lab code exists. Floci's licence, account model and
  service list were checked against its public project pages (`floci.io`,
  `github.com/floci-io/floci`) on 2026-10-13; nothing in this ADR has yet been verified
  by running Floci against a Preflight bundle. That verification is a stated
  consequence (§1), not a claim.

## Context

Rung 2 of the validation ladder (PRD §ladder, design §4.12) is the emulated control
plane: "is it wired right?", never "how does it perform?". It was specified as
LocalStack. LocalStack ended its Community edition in March 2026: it now requires an
account and an auth token. A Rung 2 that needs a vendor account cannot be a
"~free, self-hosted" rung (stack summary, design §4).

The Local Dev Lab epic (PC-162) also needs Rung 2 to do more than it was originally
specified to do: provision the design a user is editing into a running local
environment, and rebuild it as the design changes. That raises three more questions
beyond "which emulator": how resources get provisioned, with which IaC engine, and
how changes are applied. It also needs ADR-003's process topology to say who owns
it — ADR-003 names Rung 1 and Rung 3 for P3, and is silent on Rung 2.

## Decision

### 1. Floci is the Rung 2 engine, replacing LocalStack

Floci is MIT-licensed, needs no account, auth token or telemetry, listens on
LocalStack's port (4566), and is positioned as a drop-in replacement for LocalStack
Community. It emulates some services in-process (S3, IAM, STS, KMS, …) and runs
others (RDS, ElastiCache, EC2, Lambda, …) as real engine containers on a Docker
plane, so it needs a Docker daemon.

Floci is a young project. That is accepted, with three conditions that are part of
this decision, not follow-ups to it:

- **Pin the version.** The Floci image is referenced by an exact tag *and* digest,
  never `latest`, in whatever file first runs it. Upgrading is a reviewed change.
- **Log the version in CI**, the same discipline as `dot -V` for Graphviz and the
  printed Chromium build in `.github/workflows/ci.yml`: the CI step that starts Floci
  prints the version it actually ran, so the log always records the real version,
  never an unknown one. That step lands with the first code that runs Floci in CI
  (PC-165 or whichever ticket gets there first); there is nothing to install before
  then.
- **Verify fidelity per service, not per emulator.** "Floci supports AWS" is not a
  claim this repo may make. Each AWS resource type a bundle uses is either verified
  against Floci (a round-trip test that applies it and reads it back) or reported as
  **not validated at Rung 2** for that run. It is never silently skipped or assumed to
  work. This matters concretely: the repo's own Terraform uses `aws_lb`,
  `aws_route53_*` and `aws_wafv2_web_acl`, none of which appear in Floci's published
  service list as of this ADR.

### 2. Hidden OpenTofu, not direct AWS API calls

Preflight generates an OpenTofu bundle from the design and applies it to Floci behind
the scenes. The user never has to see or run OpenTofu to use the local lab. The same
generated bundle is what the user exports and what Rung 3 applies to a sandbox
account: **one bundle, three destinations** (local, export, sandbox).

### 3. OpenTofu, not Terraform, as the bundled engine

The engine Preflight ships and invokes is OpenTofu, for its permissive open-source
licence (MPL-2.0, under the Linux Foundation). Terraform has been under the
source-available BSL since 2023, which is a poor fit for a tool that bundles and
invokes its IaC engine on a user's machine. Generated bundles stay plain HCL in the
subset both tools accept, so an **exported repo remains usable with either**
OpenTofu or Terraform. Codegen (PC-164) must not emit OpenTofu-only language
features.

### 4. Full rebuild on every change, not incremental apply

When the design changes, the local environment is destroyed and rebuilt from the new
bundle. It is never updated in place with an incremental `apply`. Floci is local and
fast, so the cost of a rebuild is small. In return, a whole class of bugs disappears:
update ordering, resources replaced in the wrong order, state drift between the
running environment and the bundle. Each environment is exactly "this bundle, applied
from empty".

**The last working environment stays running until the new one is ready.** A rebuild
builds the new environment alongside the old one and switches only once the new one
has applied successfully. A failed rebuild leaves the user on the last good
environment, with the error, never on nothing. Running two environments at once means
they cannot both own the same Floci endpoint (port 4566) and state; isolating them
(separate Floci instances, ports and state directories) is PC-165's design problem.
This ADR only requires that they are isolated.

### 5. Local results are `functional` (I5)

Every result produced against Floci is typed `functional` and is schema-rejected from
performance and resilience fields, exactly as Rung 2 already was (I5, NFR-4). Floci
changes nothing here. Its RDS is a real Postgres or MySQL container on the host, with
none of RDS's failover machinery. Its latencies come from the host's hardware, not
from the architecture. The local lab answers "is it wired right?" and nothing else.

### 6. Where it runs: P3 (`cmd/runnerd`)

**P3, the experiment runner, owns Floci's lifecycle, every OpenTofu invocation and
every Docker build** for the local lab. P1 (`cmd/assessd`) keeps its guarantees:
it stays pure and makes no external calls, and it may *request* a local build and
*read* its typed results, but it never drives Docker, OpenTofu or Floci itself.
P2 is not involved.

Reasoning, against ADR-003:

- **ADR-003 is silent on Rung 2, not contradictory.** Its diagram gives P3
  "`validate/` Rung 1 + Rung 3". But `validate/` (the package P3 is the only caller
  of) already declares itself home to all three rungs (`validate/doc.go`), and
  CLAUDE.md's layout puts Rung 2 under `validate/` too. Assigning Rung 2 to P3 is the
  only reading consistent with both. This ADR records that assignment explicitly
  rather than leaving it implied.
- **No AWS credentials are involved.** Floci accepts dummy credentials. ADR-003's
  rule that P3 is the only process that holds credentials is therefore not what puts
  this in P3, in the same way it wasn't for ADR-006's pricing fetcher. What puts it
  in P3 is everything else ADR-003 keeps out of P1: process spawning, the Docker
  socket, an AWS SDK and provider plugins in the dependency graph, and long-running
  external state.
  `TestP1AndP2HaveZeroCloudSDKOrValidateImports` already forbids P1 and P2 from
  depending on `validate/`, so this boundary is enforced from day one, not added
  later.
- **The dummy credentials stay in P3 too.** They are fake, but if they lived in P1
  they would make it normal for P1 to have AWS-shaped configuration and an AWS
  client. P3 is still the only process that sees anything credential-shaped.
- **No fourth process.** Floci and its Docker plane are external containers that P3
  manages, the same way Rung 1's kind/Toxiproxy topology is. They are not Preflight
  processes. ADR-003's revisit trigger (a fourth process needs a recorded, observed
  failure domain) is not tripped.

## Rejected alternatives

- **Keep LocalStack.** Rejected: since March 2026 the Community edition requires an
  account and an auth token. A free, self-hosted rung that needs a vendor sign-up is
  neither.
- **Moto in server mode.** Rejected: it records resources as metadata. It has no
  Docker plane, so an "RDS instance" never becomes a database the app tier can
  actually connect to, and the local lab could not run the user's design end to end.
- **Per-service emulators** (MinIO, DynamoDB Local, ElasticMQ, …). Rejected: there is
  no single endpoint, so it means one provider-endpoint mapping per service and
  several emulators to manage and pin, for less coverage than one Floci.
- **No Rung 2 at all; go straight from Rung 1 to Rung 3.** Rejected: Rung 3 costs real
  money on every run and needs real credentials. It cannot be the inner loop for
  "is my design wired right?".
- **Preflight calls AWS APIs itself** (an AWS SDK provisioning resources directly
  against Floci). Rejected: it creates a second provisioning path that drifts from the
  exported repo, and it means reimplementing dependency ordering, waits for
  eventual-consistency and cleanup — the core of what an IaC engine already does,
  done again and less well. What passed locally would no longer be what the user
  exports.
- **Generate CloudFormation and apply it to Floci's CloudFormation emulation.**
  Rejected: a different artefact from the HCL bundle that is exported and applied at
  Rung 3, so it breaks "one bundle, three destinations" in the same way.
- **Terraform as the bundled engine.** Rejected on licence (BSL). Not rejected for the
  user: exported bundles stay Terraform-compatible (§3).
- **Incremental `apply` on change.** Rejected: it brings back update-ordering and
  drift bugs, and a failed partial apply leaves the user on a half-updated
  environment. That is the opposite of keeping the last working environment running.
- **Tear down first, then rebuild.** Rejected: the user has no working environment
  while the rebuild runs, and none at all if it fails.
- **Run Floci, OpenTofu and Docker builds from P1.** Rejected: it gives P1 process
  spawning, the Docker socket, an AWS client and external state, and that breaks I1
  and NFR-15 directly.
- **A new fourth "lab" process.** Rejected under ADR-003's own trigger: no failure
  domain has been observed that P3 doesn't already cover.

## Consequences

- Design §4.12 (Rung 2) and the §2.4 ladder diagram now name Floci, not LocalStack, as
  does `validate/doc.go`. Other mentions of LocalStack (the design doc's stack summary,
  the PRD rung table, CLAUDE.md, `core/provenance.go` comments) are stale and are
  updated as the epic's tickets touch them. PC-163 deliberately did not rewrite them.
- ADR-003's diagram still reads "Rung 1 + Rung 3" for P3. This ADR is the record that
  P3 also owns Rung 2. ADR-003 is not edited here.
- Rung 3's design text still says `terraform apply`. Under §2–§3 the sandbox applies
  the same bundle with the bundled engine, OpenTofu. That text is updated when Rung 3
  next changes (PC-25 line), not here.
- Codegen (PC-164) must emit HCL that both OpenTofu and Terraform accept, and must
  round-trip against the golden fixtures.
- Fidelity is per resource type and is recorded: the local-lab result for a design
  lists which resource types were verified at Rung 2 and which were not validated.
- The Floci image is pinned by tag and digest in `validate/floci.ref`, read by
  `validate.FlociImage()` and by CI's "start pinned floci" step, which starts that exact
  image and prints the version Floci reports (PC-163). First pin: `2.2.0`.

## Revisit triggers

- **Floci stalls or changes licence**: no release for six months, an unpatched
  security issue, or any move away from MIT or toward accounts/tokens. That is the
  same failure that removed LocalStack; reopen §1.
- **Fidelity gaps dominate**: if the resource types the golden bundles actually use
  are mostly "not validated at Rung 2", Floci is not earning its place. Reopen §1
  against the alternatives above.
- **Rebuild time becomes a product complaint**: a measured full rebuild of a golden
  bundle that is slow enough to break the edit loop. Reopen §4. The likely answer is
  caching images or plugins, not incremental apply.
- **OpenTofu and Terraform HCL diverge** so that a common subset can no longer express
  what codegen needs. Reopen §3's "usable with either" promise.
- **Anything in P1 needs to drive Docker, OpenTofu or Floci directly.** That is a
  request to reopen §6 and ADR-003, never a routine implementation choice.

## Amendment 2026-10-14 (PC-181): a Floci server the user names

**Status:** Accepted. Amends §4 (one environment, swapped) and the local-lab guard's
endpoint layer. Everything else in this ADR stands.

### Context

§1 assumes Floci runs on the machine Preflight runs on, as a container Preflight starts
and removes. A user may want to run it elsewhere: a shared box, a bigger machine, a host
with a Docker socket the laptop does not expose. The local-lab guard (PC-179) holds the
endpoint to loopback, so that is not possible today.

### Decision

1. **Two modes, chosen in Settings, stored by P1.** *Managed* (the default and unchanged):
   Preflight starts and removes its own container. *External*: Preflight applies to a Floci
   server at an address the user gives and never starts a Floci of its own.
2. **The guard's endpoint layer differs by mode; the others do not.**
   - Managed keeps the strict loopback rule.
   - External is held to one shared set of shape rules (`providers/aws.NormalizeFlociEndpoint`),
     applied by P1 when the address is saved and again by P3 whenever it is used: `http` or
     `https`, `host:port` only, no username, password, path or query, and never an AWS
     hostname (`*.amazonaws.com[.cn]`, `*.api.aws`, `*.aws`, `*.aws.dev`), a link-local or
     instance-metadata address, an unspecified or a multicast address. A hostname is accepted
     here although the managed rule refuses one: the managed rule exists because DNS can
     change under a loopback promise, and an external address makes no such promise.
   - **The identity layer is mandatory and is what actually protects against real AWS.** The
     endpoint must report the pinned Floci version at `/_floci/health` and STS must return
     Floci's account `000000000000`. Real AWS cannot pass both. The shape rules refuse what
     should never be asked; the identity check decides what may be used.
   - The credentials layer (dummy keys only, no AWS_* from the parent) and the bundle layer
     (nothing in a design can name its own endpoint or identity) are unchanged.
3. **A shared server holds one environment at a time.** §4's "build the new one alongside the
   old, then swap" needs two isolated environments, and on one server they would create the
   same resource names in the same place. With an external server the manager removes the
   previous environment first (after the design has passed its static checks, so a design that
   fails them costs nothing), says so, and a failed rebuild leaves nothing running. There is no
   last-good fallback in this mode. This is a stated loss of §4's guarantee, not a bug.
4. **Apps reach the same server.** The wiring plan gives apps the configured address as
   `AWS_ENDPOINT_URL`, the container guard accepts exactly that address and no other, and the
   managed-network join is skipped. An address on this machine is flagged: inside a container,
   `localhost` is the container.
5. **The connection test runs in P3.** P1 makes no external calls (ADR-003). P3 gains one
   loopback-only HTTP route, `POST /v1/floci/check`, that runs the shape rules, one reachability
   probe and the identity check, and sends nothing from any design. Because a web page can post
   to a localhost port, the route requires `Content-Type: application/json` and a custom header
   and sends no CORS headers, so a browser cannot call it cross-origin.

### Consequences

- The local-coverage record (PC-178, `validate/locallab/probe/coverage.json`) describes the
  Floci Preflight starts, with no Docker socket. A different server may support more (a host
  that gives Floci Docker runs RDS as a real database) or less. The UI says so; coverage for an
  external server is not probed and is not claimed.
- Nothing about an external server's own security is checked. It is a Floci that answers as
  the pinned version, nothing more. Preflight sends it only dummy credentials.
- Resources from a failed teardown can remain on a shared server, and the failure says so.
- `https` addresses use the system's certificate trust; a self-signed certificate is not
  accepted, and nothing here adds a way to skip verification.

### Revisit trigger

- **Two people share one server.** One environment at a time then becomes a conflict between
  users, not just between builds. The answer is per-run isolation on the server (separate
  accounts or namespaces), which Floci would have to offer; reopen decision 3 then.

## Amendment 2026-12-26: what a build needs is looked for before the build

A person pressed "Build locally" on a computer where Docker was not running. The panel found that out
late, after other errors, and showed it as a raw error. It read as if the design were at fault.

### Decision

1. **The runner looks first.** `POST /v1/local/needs` (P3, loopback, the same header rules as the
   connection test) asks `docker version` and `tofu version`, and for a server of the person's own
   whether anything listens at its address. It answers within 1.8 seconds with what is missing. It
   starts nothing, Docker included, and changes nothing.
2. **The states are kept apart**: Docker is not installed, is installed and does not run, runs and
   refuses, or gives no answer in time; OpenTofu is not there, or does not start; nothing listens at the
   address. Each has its own sentence and what to do about it, by operating system.
3. **Docker is only asked for when it is used.** With a server of the person's own (the amendment
   above), a design needs Docker only when an app is linked to one of its services.
4. **P1 asks before it records anything.** A build that cannot start is no run: the answer is 409
   `computer_not_ready` with the list, no check, no event, and no mark on a service. The page asks the
   same question when the panel opens (`POST /sessions/{id}/local/check`) and again while something is
   missing.
5. **The words are P1's.** P3 sends codes and what the tool wrote. The table is in `server/localwords.go`;
   the words for a value the design does not have are data of the provider
   (`providers/aws/localwords/arguments.yaml`). A tool's own text is only ever shown under "Details".

### Consequences

- Docker can still stop between the look and the build. Then the build fails with the same codes and the
  sentence says that Docker was not running when the build needed it.
- A runner that cannot answer the question does not stop a build. The build then finds out by itself.
- A runner that was restarted has forgotten its environments and counts its events from 1 again. P1 asks before a build whether the
  runner still knows the session. If not, it ends the stored run, so that the new one is followed from its first event.
  P1 also asks when somebody opens a project whose environment was there, because P1 may have been restarted as well.
- An environment can end without anybody asking for it: Docker is closed, or its container is removed. The container has no
  restart policy and does not come back. P3 looks every three seconds, on this computer only. After two refused connections in
  a row it says `lost`, and P1 stops showing the environment. A Docker that is paused or slow is not a lost environment. A
  server of the person's own is not watched.
- A runner that is told to stop removes its environments first, for up to two minutes; a second signal ends it at once. One that
  is killed leaves its container. A later build that needs the same name replaces it.
- Docker's disk is not the computer's: on a Mac its images are in one file with a maximum size
  (docs.docker.com/desktop/troubleshoot-and-support/faqs/macfaqs/, fetched 2026-12-26). So `docker_disk_full` is not `disk_full`.
  A docker error without known words is `docker_unclear`, and never the claim that Docker runs.

## Amendment 2026-12-26: a type nobody has tried there does not end the build

**Status:** Accepted. Extends §1.

**Why:** the generator now writes instances, Aurora clusters and the parts of a load balancer (ADR-008). Whether the pinned Floci
creates them is not known: no run has asked it. Before, the first refusal ended the build, so one unknown service would have
cost a person the whole local environment, for a reason that is not in their design.

**Decision:**

1. The provider data lists the resource types the generator writes and nobody has created in Floci yet (`untried_locally` in
   `providers/aws`, each with what is known). Being on the list claims nothing.
2. The lab applies everything. If the only refusals are of listed types, it applies again without those and without what needs
   them (`-exclude`, OpenTofu 1.9 or later). The build is then ready, and every service that is missing, or is there without
   one of its parts, is named with the label the person gave it. It never shows as running.
3. A refusal of any other type, or an error in the code itself, ends the build as before. This is not a way to hide a defect.
4. The export check counts such a build as not verified, never as passed.
5. CI asks the pinned Floci for every type with a recorded answer, builds three designs in it, and puts what was created on the page
   of the run. That job does not block. When a build has created a type, its answer is recorded in `coverage.json` and its entry
   goes away.

6. The trigger of a function is on the list too. In the local copy it is always off (`enabled = false`): the function there is a
   stand-in that answers and does nothing, and it would take the messages that the person's own app is to read.

**First answers (2026-12-26, GitHub run 51993316718, Floci 2.2.0):** the web design was built with nothing refused: two instances
with a shared role, an Aurora cluster with its instance, and a load balancer with an HTTPS listener, its target group and both
targets. The next run (51996359343) built the event-driven template, with the trigger of a function and the permission a load
balancer needs to call one. So the list is empty, and any refusal ends the build again (3). The list stays for the next type the
generator learns to write.

**Revisit trigger:** the generator writes a new type, or a new Floci is pinned.

## Amendment 2026-12-26: a local build does not repeat what it already has

**Status:** Accepted. Extends §4. Every change is still a full rebuild from empty.

**Why:** `tofu init` in a fresh folder fetched and unpacked the AWS provider (650 MB) for every build, and once more when the design
needs stand-ins. That was 10 to 35 s of each build on a laptop, and none of it was about the design.

**Decision:**

1. The provider comes from a plugin folder that Preflight keeps in the user's cache directory (`validate/plugincache`). The lock file
   of an earlier successful init goes into the new folder first, so OpenTofu checks the package against its known checksum. The
   setting that skips that check is not used. The export check does the same, for each of its two tools.
2. The cache may only cost time. An init that fails with it is done once more without it, and a cache that was the reason is emptied.
3. The child's environment is still built from scratch. `TF_PLUGIN_CACHE_DIR` is set by Preflight, for `init` only, never inherited.
4. The images of linked apps are built while the infrastructure is being created. That starts only after the guard has passed, and is
   shown in its place in the steps, after the resources.
5. A rebuild is ready when the new environment has taken over. The old one is removed after that, not before.
6. The first build starts at once. Only a change to a running environment waits until the person pauses.
7. Floci is told that it has no Docker for ECS, EC2, RDS and EKS (`FLOCI_SERVICES_ECS_MOCK`, `FLOCI_SERVICES_EC2_MOCK`,
   `FLOCI_SERVICES_RDS_MOCK`, `FLOCI_SERVICES_EKS_MOCK`). It never had one here (§1), but it asked while it started and for every
   VPC, instance, database and Kubernetes cluster.
   A question that fails is asked six times with growing pauses, 15.5 s in all. A VPC asked five times: in the GitHub run
   51996359343 it took 88 s, 10 of them the provider's own, and in 52001306463, with EC2 and RDS told, 10 s. A server of the
   person's own is not ours to configure.
8. An environment in our own container is removed by removing the container. `tofu destroy` ran before that, and only emptied, for
   minutes, what was thrown away next. On a server of the person's own it still runs, because there it is what removes anything.

**Consequence:** a newer provider that the constraint also allows is picked up when OpenTofu or the constraint changes, or when the
folder is deleted.

**Revisit trigger:** a local result that differs from the export's because of the version of the provider.

## Amendment 2026-12-26: a service without a local address ends the build before it starts

**Status:** Accepted. Extends §6.

**Why:** the lab writes the provider's `endpoints` block itself, from a list of its own. IoT Core and Managed Service for Apache
Flink were not on that list when the generator learned to write them. The provider then called these two at their real addresses,
with the dummy keys of the lab. AWS refused the keys, so nothing was read or made. But the promise is that a local build cannot
reach AWS, and here it did.

**Decision:**

1. The generated `providers.tf` names every service that its resources call, also those of the resources written beside a service.
   A test holds the list against every resource type in the generator.
2. The guard compares that block with its own list before anything runs. A service without a local address is a refusal.

## Amendment 2026-12-27: linked code runs as a function where the server can run functions

**Status:** Accepted on 2026-12-27. Changes point 6 of the amendment about types nobody has created there yet.

**Why:** code that a person linked to a Lambda function ran in a container beside a stand-in, and no queue or stream ever started it. So
the one thing such a design is about, a message that starts code, could not be tried. Floci runs a function in a container of its own,
from the image of the code, when it has access to Docker.

**Decision:**

1. In the local copy, a function with linked code is made from the image of that code (`package_type = "Image"`, timeout 30 s, 512 MB).
   The export stays as it is. A function without code is still the stand-in.
2. **The Floci that Preflight starts still gets no access to Docker** (§1). That access is access to the whole computer. It stays a
   decision of the person, for a server of their own. Preflight does not ask its own Floci, because the answer is known.
   `samples/floci` is a setup for such a server. Floci has no socket there: a filter passes on the calls that running a function takes,
   and the services that would start other containers are mocks or off. That lowers the risk and does not remove it, as its README says.
3. A server of the person's own is asked in each build, for each image: a function that is made for it, with a command that names a
   handler that does not exist, is called once and removed with its log, also when the build is cancelled. An answer that is not known is
   no yes. A program that ends at that call may only have missed its variables, which are not known yet. It is asked once more with them,
   when the infrastructure is there and before any app runs. When it ends again, it does not run as a function.
4. Where it runs, the function gets the image by its ID (Floci keeps the first image it found under a tag) and the variables of an app,
   without those of AWS, which Floci sets. Its queues and streams are switched on last, when every app is there. A stream hands over up to
   100 records at once, as on AWS. Without that number Floci takes 10, and one batch a second.
5. Where it does not run, nothing changes: the code runs in a container, its trigger stays off, and one sentence says why. The rule of an
   event bus is on from the start, and an app can call the function. So the person's own server is told to start none for it
   (`PutFunctionConcurrency` with 0), also when it could not start one for the question: that may have been about one image. Without that,
   Floci could run the same image a second time, beside the container and without its variables. If the server refuses this, the run says
   so.
6. One function that cannot be set up fails the build on its box. What was switched on is switched off again.

**Consequences:** a queue with such a function empties itself, so a test journey no longer takes an empty queue for a failure. A fault or
a load test needs a container and says that a function has none. A server that cannot run functions takes 15 s to say so; that runs beside
the creation of the resources. An image without an `ENTRYPOINT` counts as no Lambda image. In one whose entry point is the person's own
program (Go, Rust), the question reaches their code, with an empty batch of records: once, or a second time with its variables. What the
code does at its start, it then does in the local copy too. A program that gives no answer in 20 seconds makes the build that much
longer. It does not run as a function, also when it is only slow to start, and the sentence says no more than that.

**Tried on 2026-12-27** with `samples/floci` in Docker Desktop on macOS. Code from a linked folder ran as a function and was started by a
queue, a stream and an event bus. New code replaced the old in a second build. A program that ends when its variables are missing ran
after the second question. A message that a function could not read moved to the queue for failed ones after 3 tries. The fleet tracking
sample passed all 13 steps of its own check. After Stop no function, trigger or container was left. The live tests are in
`validate/pipeline/functions_live_test.go` (`PREFLIGHT_FLOCI_WITH_DOCKER`); CI does not run them. **Not tried:** Docker Engine on Linux.

**Revisit trigger:** Floci says directly whether it can run functions, or can run them without access to Docker.

## Amendment 2026-12-27: the runner passes on the calls of linked code, so that it knows who made them

**Status:** Accepted on 2026-12-27. Extends §6 and point 4 of the amendment about a Floci server the user names.

**Why:** a person who tests traffic on the local environment wants to see it move on the drawing and, when something is wrong, to be told
which service is the cause. Until now all linked code called the local AWS at the same address. What came in there could not be put down
to one box, so the most that could be said was that a queue or a table held more than before.

**Decision:**

1. **The runner (P3) stands between linked code and the local AWS.** The code of each part gets its own address for the local AWS, as
   `AWS_ENDPOINT_URL` and in the addresses of its queues. It leads to a listener in the runner, which passes the call on as it is and notes
   it. In an answer it changes one thing: the address of a queue. Floci gives that with a host of its own, to which the SDK for JavaScript
   then sends the messages, so it is made to lead back here.
   Who made a call follows from the address that it came in on. It is known and never guessed. A function gets this address by IP: the
   S3 clients of the SDKs put the bucket in front of a name, and nothing finds `bucket.host.docker.internal`. Code in a container gets the
   name, as before, and has to ask its S3 client for path-style addresses. A program that is started next to the apps must not use the
   address of one of them. It finds the local AWS itself in the label `preflight.aws` of their containers.
2. **It is part of P3 and no container of its own.** The runner already owns the environment, and without it nothing is built, stopped or
   tested. A container for this would be one more thing that can fail alone, with a life of its own to look after.
3. **It listens on one address of this computer, the one at which its containers reach it, and only while the environment is there.** With
   Docker Desktop that is 127.0.0.1. With Docker Engine on Linux it is the address of Docker's own network. Never on all addresses. Another
   computer can still send something to that address on Linux, with a route that leads here. So a connection is closed at once unless it
   comes from this computer itself or from inside a network of one of its Docker interfaces (`docker0` and `br-*`). That lets in every
   container on this computer, not only those of the environment. The port is a free one, new for each environment.
4. **It passes calls on to one place: the local AWS of that environment**, whose address has passed the guard (§6 and the amendments about it).
   What a call says about where it wants to go changes nothing. It holds no keys, opens no way to anywhere else (`CONNECT` is refused) and
   follows no redirects.
5. **What it keeps:** when a call was made, by which part, about which service, operation and resource, how many items it carried, the
   status, the error as the local AWS said it, and the milliseconds. In memory, for as long as the environment is there. The end of a log
   that belongs to a problem is kept with the result of a test.
6. **What it does not keep:** the bodies of calls and answers, and their keys. The first part of a body is read while it goes through, to
   find out what the call is about, and is then gone. Error texts are scrubbed first.
   What a person sent as a test is something else: P1 keeps it with the result, so that the next test can offer it again.
7. **When containers cannot reach it, the code gets the address of the local AWS as before.** A build asks from a container before it hands
   the address out. The environment then works as it did, and the parts are named as unseen, with the reason. Nothing is said to have worked
   or failed because of that.
8. **What is seen is observed, rung 2 and functional (§5).** The milliseconds are of this computer and say nothing about the design. A part
   without linked code makes no calls of its own, and what the local AWS does by itself, such as a rule that passes a message on, does not
   come by here. A test learns of it only from what arrives.
9. **Where a call can have been missed, a missing one is no failure.** Code can call the local AWS at another address than its own. With the
   Floci that Preflight starts, the runner notices such a call. It cannot tell whose it is, so from then on no part of that environment
   counts as fully seen. With a server of the person's own, code that has the address of that server written into it goes there directly.
   Nobody notices, and a test can then say of a part that it made no call although it did. An answer that the runner
   cannot read, such as the CBOR that the Kinesis client of the SDK for Java 2.x asks for, is noted as unread.

**What can go wrong with it:** the calls of linked code now need the runner. When it stops, they get no answer; it removes its environments
when it is told to stop, so that is the end of the environment as well. One that is killed leaves containers whose code can no longer call
anything. A build replaces them.

**Alternatives that were weighed:**

- **A proxy in a container of its own.** It would sit on the network of the apps and need no address of this computer. But it is one more
  image to fetch, pin and watch, a failure domain of its own, and it would have to report to the runner. Toxiproxy, which stands there for
  the fault tests, passes bytes on and knows nothing of calls.
- **Reading the log of Floci.** For services with the JSON protocol it has a line for each call, with the service and the action
  (`AwsJson11Controller`, Floci 2.2.0). It names neither the caller nor the resource.
- **An app ID in the user agent of the SDKs** (`AWS_SDK_UA_APP_ID`). AWS made it "to identify which source application made a set of calls
  using an AWS account"
  ([AWS](https://docs.aws.amazon.com/sdkref/latest/guide/feature-appid.html), fetched 2026-12-27). Not every client sends one: the same
  page says No for version 1 of the SDKs for Go and Java and version 2 of the one for JavaScript, and code that calls AWS over plain HTTP,
  as `samples/orders-api` does, has no SDK. It also names the caller only, not whether the call worked.

**Revisit trigger:** containers on a common setup cannot reach the runner; the calls of code become noticeably slower by it; or Floci says
itself who made a call and what it was about.
