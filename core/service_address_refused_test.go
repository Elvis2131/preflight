package core_test

// Private endpoints the provider does not make as they are drawn. A call must not get through one of them, and when only
// one of two can be there the answer holds only if it is the same with either.

import (
	"slices"
	"strings"
	"testing"

	"preflight/core"
)

func TestServiceAddress_EndpointsTheProviderRefuses(t *testing.T) {
	const app, table, queue = "aws_instance.app", "aws_dynamodb_table.orders", "aws_sqs_queue.jobs"
	open, blocked, unknown := core.NetworkOpen, core.NetworkBlocked, core.NetworkCouldNotCheck
	const zone = `availability_zone = "eu-west-1b"`
	noRoute := func(extra string) entry { return entry{"ROUTE_A": "", "ROUTE_B": "", "SUBNET": zone, "EXTRA": extra} }
	withNAT := func(extra string) entry {
		return entry{"ROUTE_A": routeToNAT, "ROUTE_B": routeToNAT, "SUBNET": zone, "EXTRA": extra}
	}
	const secondTable, secondQueue = `"second"`, `"second"`
	const putNothing = `resource "aws_vpc_endpoint_policy" "second" {
  vpc_endpoint_id = aws_vpc_endpoint.second.id
  policy = jsonencode({ Version = "2012-10-17", Statement = [{ Effect = "Allow", Principal = "*", Action = "dynamodb:GetItem", Resource = "*" }] })
}
`
	const shut = `resource "aws_security_group" "shut" {
  vpc_id = aws_vpc.v.id
  ingress {
    from_port   = 22
    to_port     = 22
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }
}
`
	// third is one more subnet of the VPC, in this zone.
	third := func(zone string) string {
		return `resource "aws_subnet" "third" {
  vpc_id            = aws_vpc.v.id
  cidr_block        = "10.0.7.0/24"
  availability_zone = "` + zone + `"
}
`
	}
	const both = "[aws_subnet.b.id, aws_subnet.third.id]"
	putItem := &core.JourneyIAMCheck{Action: "dynamodb:PutItem", ResourceARN: "arn:aws:dynamodb:eu-west-1:1:table/orders"}

	checkAddressCases(t, []addressCase{
		{name: "a gateway endpoint of another VPC, on the caller's route table", from: app, to: table, want: blocked, step: "route_selection", reason: "does not make the VPC endpoint (aws_vpc_endpoint.table) as it is drawn: it is in another VPC than the route table aws_route_table.a",
			over: noRoute(appTable + otherVPC + "\n" + routeEndpoint("aws_vpc.v.id", "aws_vpc.other.id"))},
		{name: "the same, beside a NAT gateway", from: app, to: table, want: open, reason: "aws_nat_gateway.nat",
			over: withNAT(appTable + otherVPC + "\n" + routeEndpoint("aws_vpc.v.id", "aws_vpc.other.id"))},

		{name: "two gateway endpoints in one route table", from: app, to: table, want: open, reason: "aws_vpc_endpoint.table",
			over: noRoute(appTable + routeEndpoint() + routeEndpoint(`"table"`, secondTable))},
		{name: "two gateway endpoints in one route table, and one lets less through", from: app, to: table, allowed: putItem, want: unknown, step: "private_endpoint", reason: "only one of them can be there",
			over: noRoute(appTable + routeEndpoint() + routeEndpoint(`"table"`, secondTable) + putNothing)},
		{name: "two gateway endpoints, each in a route table of its own", from: app, to: table, allowed: putItem, want: open, reason: "aws_vpc_endpoint.table",
			over: noRoute(appTable + routeEndpoint() + routeEndpoint(`"table"`, secondTable, "aws_route_table.a.", "aws_route_table.b.") + putNothing)},

		{name: "two interface endpoints that both take the usual name", from: app, to: queue, edge: core.EdgeTypeRoutesTo, want: open,
			over: noRoute(appQueue + addressEndpoint() + addressEndpoint(`"queue"`, secondQueue))},
		{name: "two interface endpoints that both take the usual name, and one lets nothing in", from: app, to: queue, edge: core.EdgeTypeRoutesTo, want: unknown, step: "private_endpoint", reason: "only one of them can be there",
			over: noRoute(appQueue + shut + addressEndpoint() + addressEndpoint(`"queue"`, secondQueue, "aws_security_group.open", "aws_security_group.shut"))},
		{name: "two interface endpoints, and only one takes the usual name", from: app, to: queue, edge: core.EdgeTypeRoutesTo, want: open, reason: "aws_vpc_endpoint.queue",
			over: noRoute(appQueue + shut + addressEndpoint() + addressEndpoint(`"queue"`, secondQueue, "aws_security_group.open", "aws_security_group.shut", "= true", "= false"))},

		{name: "an interface endpoint with two subnets in one zone", from: app, to: queue, edge: core.EdgeTypeRoutesTo, want: blocked, step: "route_selection",
			reason: "aws_subnet.b and aws_subnet.third are both in eu-west-1b, and it can have only one subnet in each zone",
			over:   noRoute(appQueue + third("eu-west-1b") + addressEndpoint("[aws_subnet.b.id]", both))},
		{name: "the same, beside a NAT gateway", from: app, to: queue, edge: core.EdgeTypeRoutesTo, want: open, reason: "aws_nat_gateway.nat",
			over: withNAT(appQueue + third("eu-west-1b") + addressEndpoint("[aws_subnet.b.id]", both))},
		{name: "two subnets in two zones", from: app, to: queue, edge: core.EdgeTypeRoutesTo, want: open, reason: "aws_vpc_endpoint.queue",
			over: noRoute(appQueue + third("eu-west-1c") + addressEndpoint("[aws_subnet.b.id]", both))},
		{name: "two subnets, and one does not say its zone", from: app, to: queue, edge: core.EdgeTypeRoutesTo, want: open, reason: "aws_vpc_endpoint.queue",
			over: noRoute(appQueue + strings.Replace(third("eu-west-1b"), `  availability_zone = "eu-west-1b"`+"\n", "", 1) + addressEndpoint("[aws_subnet.b.id]", both))},
	})
}

// Pulling an image reads its layers from Amazon S3, so the endpoints for the registry are only half of the way. The other
// half is checked as any call to Amazon S3 from the same subnet is.
func TestServiceAddress_AServiceThatNeedsAnother(t *testing.T) {
	const s3 = ".s3"
	registry := addressEndpoint(".sqs", ".ecr.api") + addressEndpoint(".sqs", ".ecr.dkr", `"queue"`, `"second"`)
	limited := `resource "aws_vpc_endpoint_policy" "table" {
  vpc_endpoint_id = aws_vpc_endpoint.table.id
  policy = jsonencode({ Version = "2012-10-17", Statement = [{ Effect = "Allow", Principal = "*", Action = "s3:GetObject", Resource = "arn:aws:s3:::mine/*" }] })
}
`
	open, unknown := core.NetworkOpen, core.NetworkCouldNotCheck
	for _, c := range []struct {
		name, route, extra string
		want               core.NetworkAnswer
		reason             string
		through            []string
	}{
		{"with the gateway endpoint for S3", "", registry + routeEndpoint(".dynamodb", s3), open, "aws_vpc_endpoint.table", []string{"aws_vpc_endpoint.queue", "aws_vpc_endpoint.second", "aws_vpc_endpoint.table"}},
		{"with nothing for S3", "", registry, unknown, "is not enough by itself: pulling an image also reads its layers from Amazon S3, which needs a way of its own: aws_route_table.a, the route table of aws_subnet.a, has no route to the internet", nil},
		{"with one that serves other subnets", "", registry + routeEndpoint(".dynamodb", s3, "aws_route_table.a.", "aws_route_table.b."), unknown, "no VPC endpoint for Amazon S3 there", nil},
		{"with the other kind of endpoint for S3", "", registry + addressEndpoint(".sqs", s3, `"queue"`, `"store"`, "= true\n", "= true\n  dns_options {\n    private_dns_only_for_inbound_resolver_endpoint = false\n  }\n"), unknown, "a gateway endpoint for Amazon S3, and the calls go through the VPC endpoint (aws_vpc_endpoint.store), which is another kind", nil},
		{"with one that lets only some of it through", "", registry + routeEndpoint(".dynamodb", s3) + limited, unknown, "has a policy that limits what may go through it", nil},
		{"with a NAT gateway for the rest", routeToNAT, registry, open, "NAT gateway aws_nat_gateway.nat", []string{"aws_nat_gateway.nat", "aws_vpc_endpoint.queue", "aws_vpc_endpoint.second"}},
		{"with only the one for S3", "", routeEndpoint(".dynamodb", s3), core.NetworkBlocked, "no VPC endpoint for Amazon ECR there", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			ir := entryIR(t, entry{"ROUTE_A": c.route, "EXTRA": appQueue + c.extra})
			for i, n := range ir.Nodes {
				if n.ID == "aws_sqs_queue.jobs" {
					ir.Nodes[i].Service = &core.NodeService{ID: "aws_ecr_repository", Provenance: n.Provenance}
				}
			}
			tr := core.CheckHop(ir, realCatalogue(t), core.Hop{From: "aws_instance.app", To: "aws_sqs_queue.jobs", Edge: core.EdgeTypeRoutesTo, Purpose: "request", Protocol: "tcp", Port: 443})
			if tr.Network != c.want || !strings.Contains(tr.NetworkReason, c.reason) {
				t.Errorf("got %s (%s), want %s because %q", tr.Network, tr.NetworkReason, c.want, c.reason)
			}
			if tr.ServiceWay == nil || !slices.Equal(tr.ServiceWay.Through, c.through) {
				t.Errorf("it goes through %+v, want %q", tr.ServiceWay, c.through)
			}
		})
	}
}

// A policy that lets nothing through answers without knowing which permission the call needs.
func TestServiceAddress_APolicyThatLetsNothingThrough(t *testing.T) {
	const app, table = "aws_instance.app", "aws_dynamodb_table.orders"
	const all = `{ Effect = "Allow", Principal = "*", Action = "*", Resource = "*" }`
	with := func(statements string) entry {
		return entry{"ROUTE_A": routeToNAT, "EXTRA": appTable + routeEndpoint() + `resource "aws_vpc_endpoint_policy" "table" {
  vpc_endpoint_id = aws_vpc_endpoint.table.id
  policy = jsonencode({ Version = "2012-10-17", Statement = [` + statements + `] })
}
`}
	}
	const why = "the policy of aws_vpc_endpoint.table lets nothing through"
	blocked, unknown := core.NetworkBlocked, core.NetworkCouldNotCheck
	checkAddressCases(t, []addressCase{
		{name: "it allows nothing", from: app, to: table, over: with(`{ Effect = "Deny", Principal = "*", Action = "dynamodb:PutItem", Resource = "*" }`), want: blocked, step: "endpoint_policy", reason: why},
		{name: "it refuses everything", from: app, to: table, over: with(all + `, { Effect = "Deny", Principal = "*", Action = "*", Resource = "*" }`), want: blocked, step: "endpoint_policy", reason: why},
		{name: "it refuses everything on a condition", from: app, to: table, want: unknown, step: "endpoint_policy", reason: "limits what may go through it",
			over: with(all + `, { Effect = "Deny", Principal = "*", Action = "*", Resource = "*", Condition = { StringNotEquals = { "aws:PrincipalOrgID" = "o-1" } } }`)},
		{name: "it refuses everything but some actions", from: app, to: table, over: with(all + `, { Effect = "Deny", Principal = "*", NotAction = "dynamodb:*", Resource = "*" }`), want: unknown, step: "endpoint_policy"},
	})
}
