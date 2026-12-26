# Reference-architecture templates (PC-108)

Seven starting points the workspace can load in one action. A template is **data**: a
checked-in canvas document, an inline workload, and a UI-only layout. Loading one puts it
in the same canvas state a hand-drawn design lives in; assessing it goes through the
ordinary `POST /sessions/{id}/canvas` path. There is no "assess template" endpoint and no
template-specific code path (`TestTemplates_AssessThroughTheOrdinaryCanvasPipeline` proves
the ordinary path returns the checked-in findings byte for byte).

| Template | What it is | Honest limits |
|---|---|---|
| `three-tier-vpc` | DNS → ALB across two AZs → app cluster → Multi-AZ database + Multi-AZ cache, in a VPC with public/private/data subnets in two AZs, a NAT per AZ, an internet gateway, public and private route tables, an allow-all NACL, and SG rules (443 from the internet → 8080 from the LB SG → 5432 and 6379 from the app SG). Four declared journeys (web, api, data, cache) **flow end to end** through every SG, NACL and route step. | Only claims what is declared: storage encrypted, multi-AZ. The number of cache replicas is not stated. The NACL is an explicit allow-all (the default-NACL behaviour made visible), not a hardened policy. |
| `serverless-api` | DNS → ALB in two public subnets → Lambda → DynamoDB. One declared journey. | **No API Gateway** — it has no Terraform mapping, so the template does not claim it. The function states that it runs outside a VPC, from where it reaches the table's public address. Whether it is permitted to is not checked. |
| `event-driven` | DNS → ALB → producer → SQS → consumer → DynamoDB. Two declared journeys: taking in a job, and working on it. | An arrow shows where data goes: Lambda polls the queue, and the messages go to the consumer. Losing the consumer leaves the producer→queue path intact. Both functions state that they run outside a VPC, from where they reach the queue's and the table's public addresses. Whether they are permitted to is not checked. |
| `local-orders-api` | DNS → ALB → orders API (Lambda) → SQS queue and DynamoDB table. Two declared journeys. Made to be tried in the local environment with `samples/orders-api`. | Locally the queue and the table really run. The DNS record, the VPC, the load balancer and the Lambda shell are accepted by the local AWS and carry no traffic, so a local journey calls the app directly. |
| `simple-aws-network` | One VPC with two-AZ public/app/data subnets, private EC2, HTTPS ALB, Single-AZ private RDS, one NAT, explicit routing/SG/NACL configuration and an EC2 trust role. | App/NAT/database failure points are intentional. EC2 request simulation and local-only database routing remain unmodelled. |
| `enterprise-aws-network` | Production, non-production and shared-services VPCs; segmented TGW policy; two hybrid VPNs; hybrid Resolver DNS; private workloads; isolated Multi-AZ RDS; four AZ-local NATs; log-archive intent. | TGW/VPN/Resolver enforcement, TLS handshakes, IAM permissions and logging delivery are not assessed. Local-only data routing remains unknown. |
| `fleet-tracking` | A distributed system: vehicles over IoT Core into one Kinesis stream with four independent readers, an event bus with alerts, commands back to the vehicles through a queue, and a web app on EKS across two zones. 28 services, eight declared journeys. | Five journeys flow. Three cannot be followed to the end, because the network side of Flink, Firehose, Athena and Location is not modelled. One Region. Monitoring, keys and IAM roles are not drawn. |

See [FLEET-TRACKING.md](FLEET-TRACKING.md) for how the fleet tracking platform is put together, what stops when a part of it
fails, and its AWS sources.

See [NETWORK-DESIGNS.md](NETWORK-DESIGNS.md) for the complete network designs, CIDR and
routing tables, traffic permissions, deployment choices, failure cases and AWS sources.
The new network templates preserve unmodelled design intent as explicitly named
`design_*` capability strings. This does not promote those services' capability levels.

## A starter design passes its own tool

`starter_designs_test.go` tests every template the way **Test design** does. None may have a connection that is
blocked, has no documented way, or is not supported, and none may hide one behind an arrow that carries no traffic.
What could not be checked has to name a limit of Preflight, not a fact the template forgot to state, and the test may not
list it as something to fix. `GET /templates`
labels such a design "partly checkable", worked out from the same test, not from a list.

No template states a request rate: that is for the person who starts from it.

What the three designs with a function rest on, read in the AWS documentation on 2026-12-25:

| Fact | Page | Words |
|---|---|---|
| A DNS name can lead to a load balancer. No page says it can lead to a function, but the list is open | Route 53 Developer Guide, `resource-record-sets-choosing-alias-non-alias.html` | "An alias record can only redirect queries to selected AWS resources, including but not limited to the following"; "This includes Application Load Balancer, Classic Load Balancer and, Network Load Balancer" |
| A load balancer can call a function | Application Load Balancers, `lambda-functions.html` | "You can register your Lambda functions as targets and configure a listener rule to forward requests to the target group for your Lambda function" |
| Its security group needs no outbound rule for that | same page | "The load balancer invokes the Lambda function directly instead of using a network connection. Therefore, there are no requirements for the outbound rules of the Application Load Balancer security groups" |
| It needs subnets in two zones | Application Load Balancers, `application-load-balancers.html` | "You must select at least two Availability Zone subnets" |
| Outside a VPC a function reaches the queue and the table | Lambda Developer Guide, `configuration-vpc-internet.html` | "By default, Lambda functions run in a Lambda-managed VPC that has internet access." |
| Lambda fetches the queue's messages for the consumer | Lambda Developer Guide, `with-sqs.html` | "With Amazon SQS event source mappings, Lambda polls the queue and invokes your function synchronously with an event" |

And the cache of `three-tier-vpc`:

| Fact | Page | Words |
|---|---|---|
| Port 6379 | ElastiCache User Guide, `set-up.html` | "ElastiCache node-based clusters use port 6379 for Valkey and Redis OSS commands" |
| Its security group has to let the app in | same page | "your security group must allow access to these ports as needed" |
| Multi-AZ keeps a copy in another zone | ElastiCache User Guide, `AutoFailover.html` | "When you enable Multi-AZ, ElastiCache distributes your replicas across different Availability Zones and enables automatic failover"; "Multi-AZ requires at least one replica in a different Availability Zone from the primary" |

The Terraform generated from these designs has a listener, a target group and the permission to invoke the function for
each load balancer with an arrow to one. The ports are not on the arrow, so what the security groups do not settle is an
input. A load balancer without an arrow to a target has none of them: the export says so in the list of what is not in the
repository, which has to be acknowledged, and in the repository's README.

## Fixtures

`ir.json`, `findings.json` and `failure.json` beside each template are **derived**, never
hand-written (PC-15's rule): `go run ./cmd/gen-template-fixtures`. `go test
./golden/templates` re-derives them and byte-compares. If that fails, hand-verify the change
against the template before regenerating — the files are checked-in output, not a cache.
`failure.json` is the `/simulate` result for one declared fault per template
(`failureTargets` in `derive.go`); a template without a failure-mode result does not ship.

## Known engine behaviour visible in the fixtures (not template bugs)

- `core.BuildFindings` still names golden's own subnet IDs for its NAT-coverage finding.
  `three-tier-vpc` uses golden-style IDs so it applies; in the other templates it reads
  `not_assessable` with its stated reason.
- There is one zone-loss finding for each availability zone the subnets use. A design with no
  subnets has a single one, `finding.zone-kill.unknown-zone`, which reads `not_assessable`.
- A zone-loss finding counts a node placed in several zones (the ALB) as affected by the loss of
  any one. Its evidence says which components stop and which keep running in another zone.
- Only `fleet-tracking` declares `rpo_seconds`. Without it, RPO feasibility is `not_assessable`.

## Layout

`layout.json` is UI placement only (id → x, y, optional width/height for containers). It is
not part of `canvas.schema.json` and never an input to any verdict.
Optional `service_x` / `service_y` values provide a separate clean service-view layout, and `network_x` / `network_y` one with
the network shown. The canvas uses the second only when every part it draws has one, and arranges the network view itself otherwise.
