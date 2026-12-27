# ADR-012: Calls to a provider's own address

- **Status:** Accepted
- **Date written:** 2026-12-25
- **Date decided:** 2026-12-27
- **Ratified into this log:** 2026-12-27
- **Provenance:** written by the implementer. It applies the owner's decisions D1 to D9 (ADR-009, ADR-010) to services
  that have no place in the design's network. The owner asked for the check. The choices below are the implementer's,
  and the owner accepted them on 2026-12-27.

## Context

A queue, a table or a bucket is not in anybody's subnet. Code calls it at an address AWS runs. Until now a network check
of such a call stopped at "could not be checked", whatever the design said, although most designs state what decides it.

Asking the usual question ("does the destination's security group let this in?") would be worse than no answer: these
services have no security group.

## Decision

### 1. The question is the caller's way out

| Where the call comes from | It gets through when |
|---|---|
| The provider's own network: a function outside a VPC, or a call the provider makes itself, such as Lambda reading a queue | Always. That network reaches public addresses |
| A subnet | The subnet has one of the ways below, and the caller's network ACL and security group let the call leave |
| The internet | Always. The address is public |

From a subnet, the ways are tried in the order a call takes them:

1. An interface endpoint in the same VPC that answers to the service's usual name (private DNS on). The endpoint's own
   security group and network ACL then decide. A NAT gateway does not help if they refuse, because the name no longer
   leads there.
2. A gateway endpoint in the subnet's route table. It wins over the default route.
3. The default route: a public NAT gateway, or an internet gateway if the caller has a public address. The network ACL of
   the NAT gateway's own subnet has to let the call out and the answer back.

An endpoint of either kind takes calls to the service's usual name only when the VPC has DNS hostnames and DNS
resolution on. For a gateway endpoint AWS writes: "If you're using the Amazon DNS servers, you must enable both DNS
hostnames and DNS resolution for your VPC." When a setting is off, or a design does not say whether it is on, the answer
is "could not be checked" and names the setting, unless the call also gets through a NAT or internet gateway. On the
canvas a VPC and an endpoint state all this as service settings. In Terraform, what is left out is the provider's
default, and DNS hostnames are off by default. (Until 2026-12-25 a gateway endpoint read "open" with a note. The owner
decided that AWS's words count for both kinds.)

A drawn design states the two settings in the VPC's service settings. Designs from before those existed state them
among the VPC's capabilities, and that still counts. A design that says on in one place and off in the other is not
decided for the user: the answer is "could not be checked" with that reason, the settings editor asks which one it is,
and an export leaves the argument out and says so.

If an endpoint has a policy of its own, it has to let the call through. AWS gives full access when there is none. A
policy that allows nothing, or denies everything to everybody, blocks the call whatever permission it needs.

An endpoint that AWS does not make as it is drawn is no way at all, and the answer says why:

- Its route table is in another VPC than the endpoint.
- It names two subnets of one zone: "You can't select multiple subnets from the same Availability Zone."
- Another endpoint has the same calls already: "You can't have multiple endpoint routes to the same service (Amazon S3 or
  DynamoDB) in a single route table." Two interface endpoints with private DNS for one service in one VPC conflict in the
  same way. Nobody knows which of the two is there, so the call works only if it would through each of them.

A few services need a way to a second one. Pulling an image from ECR reads its layers from S3, through a gateway
endpoint. The call works only when that way is there too.

### 2. The called service is never asked for a security group

Nor for a subnet or a route. Its only network rule is the port of its address.

### 3. Permission is said, not judged

With a declared permission (`iam_check`), the permission check runs after the network, as before. The same permission
decides an endpoint's policy. Without one, the answer is about the network only and its reason says so.

### 4. "Blocked" needs a complete picture

It is said only when the subnet's route table is known, holds no way out, and no endpoint in the design could be one. It
stays "could not be checked", naming the missing fact, when: an endpoint's service, type, route tables or existence
(`count`) is unknown and would change the answer; an endpoint only takes calls made to its own name; an unread module is
given the VPC and could add an endpoint; a policy limits the endpoint and no permission is given; the service has
several addresses and only some are reachable; the subnet's VPC is not in the design; the VPC's DNS settings are not
stated, could not be read, or keep an endpoint from being used; the route table has an IPv6 route, routes that a VPN
gateway adds by itself, or a public route for only a part of the internet; a route leads to another network, which may
hold shared endpoints; or the provider also makes some of these calls itself from a place nobody recorded.

"Open" needs one too. A default route is a way out only if no more specific public route goes elsewhere, and a network
ACL that opens the return ports of only some operating systems decides nothing.

### 5. What core knows, and what is data

Core knows two kinds of private endpoint: a **route** in a route table, and an **address** in a subnet. Which services
are called at the provider's address, under which names, which kinds of endpoint each name has, which exceptions apply,
and where a function's code runs are in `providers/aws/services/_addresses.yaml`, each with its page and quote. It is one
file, not a field in every record, because the rules for the way there are the same for all of them. How Terraform
states an endpoint is in `providers/aws/vpc_endpoint.yaml`.

A reviewed service that is called only through its API must be in that file, as a service or under `not_reviewed` with
the reason. So a new record cannot silently get no answer.

### 6. The model

A private endpoint becomes a node (`network_boundary`, role `service_endpoint`). CLAUDE.md §8 asks which failure
scenario needs it: queue failure and AZ loss, because whether a workload reaches its queue at all depends on it. No field
was added to `ir.schema.json`; the facts are in the node's raw attributes, like a security group's rules.

## Rejected alternatives

- **Treat the service as being in the VPC.** That invents a security group and a subnet, and gives wrong refusals.
- **Say "open" whenever a NAT gateway exists somewhere.** The route table of the caller's own subnet decides, and an
  interface endpoint can take the call away from the NAT gateway.
- **Assume Terraform's defaults for a drawn endpoint.** Nobody chose them there. An unstated type or service is a
  question for the user.
- **Assume a function drawn outside every subnet is outside a VPC.** The VPC attachment decides it, and the design has to
  state it.

## Limits

- One region. A call to another region is not told apart, and a gateway endpoint only serves its own region.
- A DNS server of the VPC's own (DHCP options) is not read. With one, an endpoint may need more than the two settings.
- The newer kind of event bus has its own address, and one identity stands for both kinds. So an endpoint for one of the
  two addresses gives "could not be checked". Terraform's page for its bus does not say which kind it makes either.
- A security group rule that names a prefix list is still "not modelled", so it gives "could not be checked".
- IPv6 routes (an egress-only internet gateway) are not followed. One keeps a refusal at "could not be checked".
- Two routes that each cover half of the internet are read as two partial routes, so they give "could not be checked".
- A bucket policy or key policy that only allows one endpoint (`aws:sourceVpce`) is not compared with the endpoint.
- The conflict between two interface endpoints is in AWS's Knowledge Center (repost.aws), not in its user guides. So it is
  quoted beside the rule in `core/service_address.go`, and `cmd/check-service-quotes` does not read that page again.
- The local lab was never probed for endpoints.
- A missing exception in the data (a name that needs its own endpoint name, or another address of the service) gives an
  answer that is too confident, and no check can find it. A second reader has to.

## Consequences

- Journeys to queues, tables and buckets now read "open" or "blocked". Some that were "could not be checked" become
  "blocked", and then name the missing route or endpoint.
- Losing a NAT gateway or an endpoint in a simulation stops the calls that had no other way. When a call used a lost
  endpoint and could also leave through a NAT gateway, the answer is "could not be checked": the documentation does not
  say that the call moves over by itself.

## Revisit triggers

- A confirmed false "blocked" in a real design.
- AWS giving another service a gateway endpoint, or changing what private DNS covers.
- A second cloud whose private endpoints fit neither kind.
