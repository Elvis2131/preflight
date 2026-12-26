package core_test

// A call to a service at the provider's own address (ADR-012): whether it gets through depends on the caller's way out,
// never on the called service's network. Every case goes through real HCL and the real service records.

import (
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
)

func realCatalogue(t *testing.T) core.ServiceCatalogue {
	t.Helper()
	data, err := awsprovider.LoadServices()
	if err != nil {
		t.Fatal(err)
	}
	return core.NewServiceCatalogue(data.Services)
}

const (
	appTable = `resource "aws_dynamodb_table" "orders" {
  name = "orders"
}
`
	appQueue = `resource "aws_sqs_queue" "jobs" {
  name = "jobs"
}
`
	privateFunction = `resource "aws_lambda_function" "fn" {
  function_name = "fn"
  vpc_config {
    subnet_ids         = [aws_subnet.a.id]
    security_group_ids = [aws_security_group.open.id]
  }
}
`
	plainFunction = `resource "aws_lambda_function" "fn" {
  function_name = "fn"
}
`
	closedGroup = `resource "aws_security_group" "closed" {
  vpc_id = aws_vpc.v.id
  egress {
    from_port   = 5432
    to_port     = 5432
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }
}
`
)

type addressCase struct {
	name     string
	over     entry
	from, to string
	between  [2]string // the services, when from or to is a private endpoint between them
	edge     core.EdgeType
	allowed  *core.JourneyIAMCheck
	want     core.NetworkAnswer
	step     string // the check that decided, unless open
	reason   string // part of the reason
	not      string // no part of the reason
}

func checkAddressCases(t *testing.T, cases []addressCase) {
	t.Helper()
	checkAddressCasesWith(t, realCatalogue(t), cases)
}

func checkAddressCasesWith(t *testing.T, cat core.ServiceCatalogue, cases []addressCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ir := entryIR(t, c.over)
			if c.edge == "" {
				c.edge = core.EdgeTypeReadsWrites
			}
			hop := core.Hop{From: c.from, To: c.to, Edge: c.edge, Protocol: "tcp", Port: 443, Permission: c.allowed}
			if c.between[0] != "" {
				hop.Between = [][2]string{c.between}
			}
			tr := core.CheckHop(ir, cat, hop)
			if tr.Network != c.want {
				t.Fatalf("got %s at %q (%s), want %s", tr.Network, tr.NetworkStep, tr.NetworkReason, c.want)
			}
			if c.step != "" && tr.NetworkStep != c.step {
				t.Errorf("decided by %q (%s), want %q", tr.NetworkStep, tr.NetworkReason, c.step)
			}
			if !strings.Contains(tr.NetworkReason, c.reason) {
				t.Errorf("reason %q does not contain %q", tr.NetworkReason, c.reason)
			}
			if c.not != "" && strings.Contains(tr.NetworkReason, c.not) {
				t.Errorf("reason %q contains %q", tr.NetworkReason, c.not)
			}
			for _, s := range tr.Steps {
				if s.Component == c.to && (strings.Contains(s.Step, "sg_") || strings.Contains(s.Step, "security")) {
					t.Errorf("the called service was judged by a security group: %+v", s)
				}
			}
		})
	}
}

func TestServiceAddress_TheWayOut(t *testing.T) {
	const app, fn, table, queue = "aws_instance.app", "aws_lambda_function.fn", "aws_dynamodb_table.orders", "aws_sqs_queue.jobs"
	open, blocked, unknown := core.NetworkOpen, core.NetworkBlocked, core.NetworkCouldNotCheck
	private := func(extra string) entry { return entry{"ROUTE_A": routeToNAT, "EXTRA": extra} }
	const publicAddress = `associate_public_ip_address = true`

	checkAddressCases(t, []addressCase{
		{name: "through a NAT gateway", from: app, to: table, over: private(appTable), want: open, reason: "aws_nat_gateway.nat"},
		{name: "a queue is never judged by a security group", from: app, to: queue, edge: core.EdgeTypeRoutesTo, over: private(appQueue), want: open, reason: "aws_nat_gateway.nat"},
		{name: "no route out", from: app, to: table, over: entry{"ROUTE_A": "", "EXTRA": appTable}, want: blocked, step: "route_selection", reason: "add a route to a NAT gateway or a private endpoint"},
		{name: "a private NAT gateway is no way out", from: app, to: table, over: entry{"ROUTE_A": routeToNAT, "NAT": `connectivity_type = "private"`, "EXTRA": appTable}, want: blocked},
		{name: "a NAT gateway that may not exist", from: app, to: table, over: entry{"ROUTE_A": routeToNAT, "NAT": `count = var.nat ? 1 : 0`, "EXTRA": appTable}, want: unknown},
		{name: "an internet gateway and a public address", from: app, to: table, over: entry{"INSTANCE": publicAddress, "EXTRA": appTable}, want: open, reason: "aws_internet_gateway.igw"},
		{name: "an internet gateway and no public address", from: app, to: table, over: entry{"SUBNET": `map_public_ip_on_launch = false`, "EXTRA": appTable}, want: blocked, step: "public_address"},
		{name: "a default route to something not modelled", from: app, to: table, over: entry{"ROUTE_A": routeToTGW, "EXTRA": appTable}, want: unknown, step: "route_selection", reason: "transit gateway"},
		{name: "the subnet's route table is not known", from: app, to: table, over: entry{"ASSOCIATIONS": "", "EXTRA": appTable}, want: unknown, step: "route_selection", reason: "main route table"},
		{name: "a module given the VPC may add an endpoint", from: app, to: table, over: entry{"ROUTE_A": "", "EXTRA": appTable + moduleGiven("aws_vpc.v.id")}, want: unknown, step: "route_selection", reason: "module.m"},
		{name: "the caller's security group does not let it out", from: app, to: table, want: blocked,
			over: entry{"ROUTE_A": routeToNAT, "APP_GROUP": "closed", "EXTRA": appTable + closedGroup}, reason: "no outbound security group rule"},

		{name: "a function outside a VPC", from: fn, to: table, over: entry{"ROUTE_A": "", "EXTRA": appTable + plainFunction}, want: open, reason: "in the provider's own network"},
		{name: "a function in a private subnet, with a NAT gateway", from: fn, to: table, over: private(appTable + privateFunction), want: open, reason: "aws_nat_gateway.nat"},
		{name: "a function in a private subnet, with no way out", from: fn, to: table, over: entry{"ROUTE_A": "", "EXTRA": appTable + privateFunction}, want: blocked, step: "route_selection"},
		{name: "a function never gets a public address", from: fn, to: table, over: entry{"SUBNET": `map_public_ip_on_launch = true`, "EXTRA": appTable + privateFunction}, want: blocked, step: "public_address", reason: "NAT gateway"},
		{name: "a function whose subnets cannot be read", from: fn, to: table, want: unknown,
			over: private(appTable + strings.Replace(privateFunction, "[aws_subnet.a.id]", "var.subnets", 1))},

		{name: "an undeclared permission is said, not judged", from: app, to: table, over: private(appTable), want: open, reason: "no permission is given"},
		{name: "a permission that is given is not called missing", from: app, to: table, over: private(appTable), want: open, not: "no permission is given",
			allowed: &core.JourneyIAMCheck{Action: "dynamodb:PutItem"}},
		{name: "from the internet", from: "", to: table, over: private(appTable), want: open, reason: "is public"},
	})
}

// A queue is read by the service itself, from the provider's network: a function in a private subnet needs no way out
// for that.
func TestServiceAddress_TheProviderReadsTheQueue(t *testing.T) {
	checkAddressCases(t, []addressCase{
		{name: "queue to a function in a private subnet", from: "aws_sqs_queue.jobs", to: "aws_lambda_function.fn", edge: core.EdgeTypeRoutesTo,
			over: entry{"ROUTE_A": "", "EXTRA": appQueue + privateFunction}, want: core.NetworkOpen, reason: "the provider makes this call for aws_lambda_function.fn"},
	})
}

// When the words behind an address are no longer on their page, exactly the calls that rested on them cannot be checked.
func TestServiceAddress_APageThatHasChanged(t *testing.T) {
	const app, fn, table, queue = "aws_instance.app", "aws_lambda_function.fn", "aws_dynamodb_table.orders", "aws_sqs_queue.jobs"
	const changed = "nobody has read it again yet"
	inside := entry{"ROUTE_A": routeToNAT, "EXTRA": appTable + appQueue + privateFunction}
	outside := entry{"ROUTE_A": "", "EXTRA": appTable + appQueue + plainFunction}
	for name, c := range map[string]struct {
		words string // the line of _addresses.yaml that starts with these is marked
		lost  []string
	}{
		"nothing":               {"", nil},
		"what an address is":    {"    quote: Most AWS services offer public Regional endpoints", []string{"app to table", "app to queue", "inside", "outside", "internet"}},
		"one name":              {"        public_address: sqs.us-east-2.amazonaws.com", []string{"app to queue", "outside"}},
		"where a function runs": {"        quote: When you connect a function to a VPC, all outbound requests go through the VPC.", []string{"inside"}},
		"who reads the queue":   {"        quote: Event source mappings are Lambda resources created and managed within the Lambda service.", []string{"queue to function"}},
	} {
		files := fstest.MapFS{}
		real := os.DirFS("../providers/aws/services")
		names, err := fs.Glob(real, "*.yaml")
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range names {
			content, err := fs.ReadFile(real, file)
			if err != nil {
				t.Fatal(err)
			}
			if file == "_addresses.yaml" && c.words != "" {
				if strings.Count(string(content), c.words+"\n") != 1 {
					t.Fatalf("%s: %q is not in the file exactly once", name, c.words)
				}
				indent := c.words[:len(c.words)-len(strings.TrimLeft(c.words, " "))]
				content = []byte(strings.Replace(string(content), c.words+"\n", c.words+"\n"+indent+"unconfirmed: 2030-01-01\n", 1))
			}
			files[file] = &fstest.MapFile{Data: content}
		}
		data, err := providers.LoadServices(files)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		cases := []addressCase{
			{name: "app to table", from: app, to: table, over: inside, want: core.NetworkOpen},
			{name: "app to queue", from: app, to: queue, over: inside, want: core.NetworkOpen},
			{name: "inside", from: fn, to: table, over: inside, want: core.NetworkOpen},
			{name: "outside", from: fn, to: queue, over: outside, want: core.NetworkOpen},
			{name: "internet", from: "", to: table, over: inside, want: core.NetworkOpen},
			{name: "queue to function", from: queue, to: fn, over: inside, want: core.NetworkOpen},
		}
		for i := range cases {
			if slices.Contains(c.lost, cases[i].name) {
				cases[i].want, cases[i].reason = core.NetworkCouldNotCheck, changed
			}
			if name == "who reads the queue" && cases[i].name == "queue to function" {
				cases[i].reason = "no record of where it makes it from"
			}
			cases[i].name = name + "/" + cases[i].name
		}
		checkAddressCasesWith(t, core.NewServiceCatalogue(data.Services), cases)
	}
}

// routeEndpoint is a gateway endpoint for the table service. over replaces parts of it.
func routeEndpoint(over ...string) string {
	return strings.NewReplacer(over...).Replace(`resource "aws_vpc_endpoint" "table" {
  vpc_id          = aws_vpc.v.id
  service_name    = "com.amazonaws.eu-west-1.dynamodb"
  route_table_ids = [aws_route_table.a.id]
}
`)
}

// addressEndpoint is an interface endpoint for the queue service, in the other subnet.
func addressEndpoint(over ...string) string {
	return strings.NewReplacer(over...).Replace(`resource "aws_vpc_endpoint" "queue" {
  vpc_id              = aws_vpc.v.id
  service_name        = "com.amazonaws.eu-west-1.sqs"
  vpc_endpoint_type   = "Interface"
  private_dns_enabled = true
  subnet_ids          = [aws_subnet.b.id]
  security_group_ids  = [aws_security_group.open.id]
}
`)
}

func TestServiceAddress_PrivateEndpoints(t *testing.T) {
	const app, fn, table, queue = "aws_instance.app", "aws_lambda_function.fn", "aws_dynamodb_table.orders", "aws_sqs_queue.jobs"
	open, blocked, unknown := core.NetworkOpen, core.NetworkBlocked, core.NetworkCouldNotCheck
	noRoute := func(extra string) entry { return entry{"ROUTE_A": "", "ROUTE_B": "", "EXTRA": extra} }
	withNAT := func(extra string) entry { return entry{"ROUTE_A": routeToNAT, "ROUTE_B": routeToNAT, "EXTRA": extra} }
	const noIngress = `resource "aws_security_group" "shut" {
  vpc_id = aws_vpc.v.id
  ingress {
    from_port   = 22
    to_port     = 22
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }
}
`
	const lateRoute = `resource "aws_vpc_endpoint_route_table_association" "late" {
  vpc_endpoint_id = aws_vpc_endpoint.table.id
  route_table_id  = aws_route_table.a.id
}
`
	policy := func(statement string) string {
		return `resource "aws_vpc_endpoint_policy" "table" {
  vpc_endpoint_id = aws_vpc_endpoint.table.id
  policy = jsonencode({ Version = "2012-10-17", Statement = [` + statement + `] })
}
`
	}
	putItem := &core.JourneyIAMCheck{Action: "dynamodb:PutItem", ResourceARN: "arn:aws:dynamodb:eu-west-1:1:table/orders"}
	const onlyReads = `{ Effect = "Allow", Principal = "*", Action = "dynamodb:GetItem", Resource = "*" }`

	checkAddressCases(t, []addressCase{
		{name: "gateway endpoint in the caller's route table", from: app, to: table, over: noRoute(appTable + routeEndpoint()), want: open, reason: "aws_vpc_endpoint.table"},
		{name: "a function uses it too", from: fn, to: table, over: noRoute(appTable + privateFunction + routeEndpoint()), want: open, reason: "aws_vpc_endpoint.table"},
		{name: "added to the table by a resource of its own", from: app, to: table, want: open, reason: "aws_vpc_endpoint.table",
			over: noRoute(appTable + routeEndpoint("  route_table_ids = [aws_route_table.a.id]\n", "") + lateRoute)},
		{name: "gateway endpoint in another route table", from: app, to: table, over: noRoute(appTable + routeEndpoint("aws_route_table.a.", "aws_route_table.b.")), want: blocked, step: "route_selection", reason: "no private endpoint for Amazon DynamoDB there"},
		{name: "gateway endpoint in no route table", from: app, to: table, over: noRoute(appTable + routeEndpoint("  route_table_ids = [aws_route_table.a.id]\n", "")), want: blocked},
		{name: "gateway endpoint for another service", from: app, to: table, over: noRoute(appTable + routeEndpoint(".dynamodb", ".s3")), want: blocked},
		{name: "gateway endpoint in route tables that cannot be read", from: app, to: table, over: noRoute(appTable + routeEndpoint("[aws_route_table.a.id]", "var.tables")), want: unknown, reason: "aws_vpc_endpoint.table"},
		{name: "an association that cannot be read", from: app, to: table, want: unknown,
			over: noRoute(appTable + routeEndpoint("  route_table_ids = [aws_route_table.a.id]\n", "") + strings.Replace(lateRoute, "aws_route_table.a.id", "var.table", 1))},
		{name: "the region is a variable", from: app, to: table, over: noRoute(appTable + routeEndpoint("eu-west-1", "${var.region}")), want: open},
		{name: "the service is a variable", from: app, to: table, over: noRoute(appTable + routeEndpoint("eu-west-1.dynamodb", "eu-west-1.${var.service}")), want: unknown, reason: "service_name"},
		{name: "an endpoint that may not exist", from: app, to: table, over: noRoute(appTable + routeEndpoint("  vpc_id ", "  count = var.on ? 1 : 0\n  vpc_id ")), want: unknown, reason: "count or for_each"},
		{name: "an endpoint that may not exist, beside a NAT gateway", from: app, to: table, over: withNAT(appTable + routeEndpoint("  vpc_id ", "  count = var.on ? 1 : 0\n  vpc_id ")), want: open},
		{name: "a security group that does not let the call out", from: app, to: table, over: entry{"ROUTE_A": "", "APP_GROUP": "closed", "EXTRA": appTable + closedGroup + routeEndpoint()}, want: blocked, reason: "no outbound security group rule"},

		{name: "the endpoint's policy lets the call through", from: app, to: table, over: noRoute(appTable + routeEndpoint() + policy(strings.Replace(onlyReads, "GetItem", "*", 1))), allowed: putItem, want: open},
		{name: "the endpoint's policy does not", from: app, to: table, over: withNAT(appTable + routeEndpoint() + policy(onlyReads)), allowed: putItem, want: blocked, step: "endpoint_policy", reason: "dynamodb:PutItem"},
		{name: "a policy and no permission to check it against", from: app, to: table, over: noRoute(appTable + routeEndpoint() + policy(onlyReads)), want: unknown, step: "endpoint_policy", reason: "no permission is given"},
		{name: "a policy that limits nothing", from: app, to: table, over: noRoute(appTable + routeEndpoint() + policy(`{ Effect = "Allow", Principal = "*", Action = "*", Resource = "*" }`)), want: open},
		{name: "a policy that cannot be read", from: app, to: table, over: noRoute(appTable + routeEndpoint("  vpc_id ", "  policy = var.policy\n  vpc_id ")), allowed: putItem, want: unknown, step: "endpoint_policy"},

		{name: "drawn as a stop", from: app, to: "aws_vpc_endpoint.table", between: [2]string{app, table}, over: noRoute(appTable + routeEndpoint()), want: open, reason: "aws_vpc_endpoint.table"},
		{name: "drawn as a stop, the second half", from: "aws_vpc_endpoint.table", to: table, between: [2]string{app, table}, over: noRoute(appTable + routeEndpoint()), want: open, reason: "aws_vpc_endpoint.table"},
		{name: "drawn as a stop the call does not pass", from: app, to: "aws_vpc_endpoint.table", between: [2]string{app, table}, want: unknown, step: "private_endpoint", reason: "not through aws_vpc_endpoint.table",
			over: withNAT(appTable + routeEndpoint("aws_route_table.a.", "aws_route_table.b."))},
		{name: "asked about on its own", from: app, to: "aws_vpc_endpoint.table", over: noRoute(appTable + routeEndpoint()), want: unknown, step: "private_endpoint", reason: "Check the call from its caller to the service"},

		{name: "interface endpoint", from: app, to: queue, edge: core.EdgeTypeRoutesTo, over: noRoute(appQueue + addressEndpoint()), want: open, reason: "aws_vpc_endpoint.queue"},
		{name: "interface endpoint whose security group lets nothing in", from: app, to: queue, edge: core.EdgeTypeRoutesTo,
			over: noRoute(appQueue + noIngress + addressEndpoint("aws_security_group.open", "aws_security_group.shut")), want: blocked, step: "sg_dest_ingress"},
		{name: "a NAT gateway does not help then: the name leads to the endpoint", from: app, to: queue, edge: core.EdgeTypeRoutesTo,
			over: withNAT(appQueue + noIngress + addressEndpoint("aws_security_group.open", "aws_security_group.shut")), want: blocked, step: "sg_dest_ingress"},
		{name: "interface endpoint without the usual name", from: app, to: queue, edge: core.EdgeTypeRoutesTo, over: noRoute(appQueue + addressEndpoint("= true", "= false")), want: unknown, reason: "usual name"},
		{name: "the same, undeclared", from: app, to: queue, edge: core.EdgeTypeRoutesTo, over: noRoute(appQueue + addressEndpoint("  private_dns_enabled = true\n", "")), want: unknown, reason: "usual name"},
		{name: "the same, beside a NAT gateway", from: app, to: queue, edge: core.EdgeTypeRoutesTo, over: withNAT(appQueue + addressEndpoint("= true", "= false")), want: open, reason: "aws_nat_gateway.nat"},
		{name: "a security group that is not stated is the VPC's own", from: app, to: queue, edge: core.EdgeTypeRoutesTo, over: noRoute(appQueue + addressEndpoint("  security_group_ids  = [aws_security_group.open.id]\n", "")), want: unknown},
		{name: "in another VPC", from: app, to: queue, edge: core.EdgeTypeRoutesTo, want: blocked, step: "route_selection",
			over: noRoute(appQueue + otherVPC + `
resource "aws_subnet" "far" {
  vpc_id     = aws_vpc.other.id
  cidr_block = "10.8.1.0/24"
}
` + addressEndpoint("aws_vpc.v.id", "aws_vpc.other.id", "aws_subnet.b.", "aws_subnet.far."))},
		{name: "the table's interface endpoint never takes the usual name", from: app, to: table,
			over: noRoute(appTable + addressEndpoint(".sqs", ".dynamodb")), want: unknown, reason: "usual name"},
	})
}

// Names lead to a private endpoint only in a VPC with DNS hostnames and DNS resolution on. Terraform leaves the first one
// off.
func TestServiceAddress_NamesInTheVPC(t *testing.T) {
	const app, table, queue = "aws_instance.app", "aws_dynamodb_table.orders", "aws_sqs_queue.jobs"
	open, unknown := core.NetworkOpen, core.NetworkCouldNotCheck
	with := func(vpc, route, extra string) entry { return entry{"VPC": vpc, "ROUTE_A": route, "EXTRA": extra} }
	const noNames, unread = `enable_dns_support = false`, "enable_dns_support = var.dns\n  enable_dns_hostnames = true"
	checkAddressCases(t, []addressCase{
		{name: "interface endpoint, DNS hostnames left out", from: app, to: queue, edge: core.EdgeTypeRoutesTo, over: with("", "", appQueue+addressEndpoint()), want: unknown, reason: "aws_vpc.v does not turn DNS hostnames on, which are off by default"},
		{name: "gateway endpoint, DNS hostnames off", from: app, to: table, over: with(`enable_dns_hostnames = false`, "", appTable+routeEndpoint()), want: unknown, reason: "DNS hostnames are off in aws_vpc.v"},
		{name: "a variable", from: app, to: table, over: with(`enable_dns_hostnames = var.dns`, "", appTable+routeEndpoint()), want: unknown, reason: "whether DNS hostnames are on in aws_vpc.v could not be read"},
		{name: "beside a NAT gateway it makes no difference", from: app, to: table, over: with("", routeToNAT, appTable+routeEndpoint()), want: open, reason: "aws_nat_gateway.nat"},
		{name: "DNS resolution off, over a NAT gateway", from: app, to: table, over: with(noNames, routeToNAT, appTable), want: unknown, reason: "a DNS server of its own"},
		{name: "DNS resolution a variable", from: app, to: table, over: with(unread, routeToNAT, appTable), want: unknown, reason: "could not be read"},
		{name: "DNS resolution off and no way out at all", from: app, to: table, over: with(noNames, "", appTable), want: core.NetworkBlocked, step: "route_selection"},
		{name: "a function outside the VPC does not mind", from: "aws_lambda_function.fn", to: table, over: with(noNames, "", appTable+plainFunction), want: open},
		{name: "both on", from: app, to: queue, edge: core.EdgeTypeRoutesTo, over: with("enable_dns_support = true\n  enable_dns_hostnames = true", "", appQueue+addressEndpoint()), want: open, not: "DNS"},
	})
}

// "No way out" is a refusal only when nothing the design leaves open could be one.
func TestServiceAddress_WaysTheDesignLeavesOpen(t *testing.T) {
	const app, fn, table, queue = "aws_instance.app", "aws_lambda_function.fn", "aws_dynamodb_table.orders", "aws_sqs_queue.jobs"
	blocked, unknown := core.NetworkBlocked, core.NetworkCouldNotCheck
	table1 := func(route, extra string) entry { return entry{"ROUTE_A": route, "EXTRA": appTable + extra} }
	queue1 := func(route, extra string) entry { return entry{"ROUTE_A": route, "EXTRA": appQueue + extra} }
	to := func(destination, target string) string {
		return "route {\n    " + destination + "\n    " + target + "\n  }\n  "
	}
	const nat, tgw, igw = `nat_gateway_id = aws_nat_gateway.nat.id`, `transit_gateway_id = "tgw-0123"`, `gateway_id = aws_internet_gateway.igw.id`
	const allV6, ownRange, awsRange = `ipv6_cidr_block = "::/0"`, `cidr_block = "10.0.0.0/8"`, `cidr_block = "52.94.0.0/16"`
	const privateNAT, noAddress = `connectivity_type = "private"`, `associate_public_ip_address = false`
	const lateIPv6 = `resource "aws_route" "v6" {
  route_table_id              = aws_route_table.a.id
  destination_ipv6_cidr_block = "::/0"
  egress_only_gateway_id      = "eigw-1"
}
`
	unplaced := func(e entry) entry {
		// The subnets are in a VPC that is not in the bundle.
		e["LB_SUBNETS"] = bothSubnets
		e["ASSOCIATIONS"] = strings.ReplaceAll(bothAssociated, "aws_subnet.a.", "aws_subnet.elsewhere.")
		e["EXTRA"] += `resource "aws_subnet" "elsewhere" {
  vpc_id     = var.vpc
  cidr_block = "10.3.1.0/24"
}
resource "aws_instance" "far" {
  subnet_id              = aws_subnet.elsewhere.id
  vpc_security_group_ids = [aws_security_group.open.id]
}
`
		return e
	}
	checkAddressCases(t, []addressCase{
		{name: "an egress-only gateway for IPv6", from: app, to: table, over: table1(to(allV6, `egress_only_gateway_id = "eigw-1"`), ""), want: unknown, step: "route_selection", reason: "IPv6"},
		{name: "the same as a separate resource", from: app, to: table, over: table1("", lateIPv6), want: unknown, reason: "IPv6"},
		{name: "IPv6 to a NAT gateway", from: app, to: table, over: table1(to(`ipv6_cidr_block = "64:ff9b::/96"`, nat), ""), want: unknown, reason: "IPv6"},
		{name: "a private IPv6 range is no way out", from: app, to: table, over: table1(to(`ipv6_cidr_block = "fd00::/8"`, `egress_only_gateway_id = "eigw-1"`), ""), want: blocked},
		{name: "a public subnet with IPv6 and no public IPv4 address", from: app, to: table, want: unknown, step: "public_address", reason: "IPv6",
			over: entry{"ROUTE_A": routeToIGW + "\n  " + to(allV6, igw), "INSTANCE": noAddress, "EXTRA": appTable}},
		{name: "the same for a function", from: fn, to: table, over: table1(routeToIGW+"\n  "+to(allV6, igw), privateFunction), want: unknown, step: "public_address", reason: "IPv6"},
		{name: "a public subnet without a public address", from: app, to: table, over: entry{"INSTANCE": noAddress, "EXTRA": appTable}, want: blocked, step: "public_address"},

		{name: "only part of the internet is routed", from: app, to: table, over: table1(to(awsRange, nat), ""), want: unknown, step: "route_selection", reason: "52.94.0.0/16"},
		{name: "half of the internet is routed", from: app, to: table, over: table1(to(`cidr_block = "0.0.0.0/1"`, nat), ""), want: unknown, step: "route_selection", reason: "0.0.0.0/1"},
		{name: "a part of it goes elsewhere", from: app, to: table, over: table1(routeToNAT+"\n  "+to(awsRange, tgw), ""), want: unknown, step: "route_selection", reason: "sends 52.94.0.0/16 to a transit gateway"},
		{name: "a range nobody can read goes elsewhere", from: app, to: table, over: table1(routeToNAT+"\n  "+to(`destination_prefix_list_id = "pl-1"`, tgw), ""), want: unknown, reason: "whose address range is not known"},
		{name: "a part of it goes elsewhere behind the NAT gateway", from: app, to: table, over: entry{"ROUTE_A": routeToNAT, "ROUTE_EDGE": routeToIGW + "\n  " + to(awsRange, tgw), "EXTRA": appTable}, want: unknown, reason: "aws_route_table.edge sends 52.94.0.0/16"},
		{name: "a private range elsewhere changes nothing", from: app, to: table, over: table1(routeToNAT+"\n  "+to(ownRange, tgw), ""), want: core.NetworkOpen},
		{name: "nor does a part of it when nothing may leave", from: app, to: table, want: blocked, reason: "no outbound security group rule",
			over: entry{"ROUTE_A": routeToNAT + "\n  " + to(awsRange, tgw), "APP_GROUP": "closed", "EXTRA": appTable + closedGroup}},

		{name: "another network may share its endpoint", from: app, to: queue, edge: core.EdgeTypeRoutesTo, over: queue1(to(ownRange, tgw), ""), want: unknown, step: "route_selection", reason: "a transit gateway, and the network behind it may have a private endpoint"},
		{name: "routes learned from a VPN gateway", from: app, to: table, over: table1(`propagating_vgws = ["vgw-1"]`, ""), want: unknown, reason: "a VPN gateway, which adds them by itself"},
		{name: "a private NAT gateway that leads to a transit gateway", from: app, to: table, over: entry{"ROUTE_A": routeToNAT, "ROUTE_EDGE": routeToTGW, "NAT": privateNAT, "EXTRA": appTable}, want: unknown, reason: "is private"},
		{name: "a private NAT gateway that leads nowhere else", from: app, to: table, over: entry{"ROUTE_A": routeToNAT, "ROUTE_EDGE": routeToIGW, "NAT": privateNAT, "EXTRA": appTable}, want: blocked, reason: "is private"},
		{name: "a VPC that is not in the design", from: "aws_instance.far", to: queue, edge: core.EdgeTypeRoutesTo, over: unplaced(queue1("", "")), want: unknown, step: "route_selection", reason: "which VPC aws_subnet.elsewhere is in is not known"},

		{name: "a function in a public subnet, and an endpoint with a name of its own", from: fn, to: queue, edge: core.EdgeTypeRoutesTo, want: unknown, reason: "usual name",
			over: entry{"EXTRA": appQueue + privateFunction + addressEndpoint("= true", "= false")}},
		{name: "a function in a public subnet, and a module given the VPC", from: fn, to: queue, edge: core.EdgeTypeRoutesTo, want: unknown, reason: "module.m",
			over: entry{"EXTRA": appQueue + privateFunction + moduleGiven("aws_vpc.v.id")}},
		{name: "an endpoint for the service in another region", from: app, to: queue, edge: core.EdgeTypeRoutesTo, want: unknown, reason: "service_region",
			over: queue1("", addressEndpoint("  vpc_id ", "  service_region = \"us-east-1\"\n  vpc_id "))},
	})
}

// The traffic crosses the network ACL of the NAT gateway's own subnet too, on the way out and on the way back.
func TestServiceAddress_TheNATGatewaysOwnSubnet(t *testing.T) {
	const app, table = "aws_instance.app", "aws_dynamodb_table.orders"
	rule := func(way, number, action, cidr, from, to string) string {
		return way + " {\n    rule_no = " + number + "\n    protocol = \"tcp\"\n    action = \"" + action + "\"\n    cidr_block = \"" + cidr + "\"\n    from_port = " + from + "\n    to_port = " + to + "\n  }\n  "
	}
	acl := func(rules ...string) entry {
		return entry{"ROUTE_A": routeToNAT, "EXTRA": appTable + `resource "aws_network_acl" "edge" {
  vpc_id     = aws_vpc.v.id
  subnet_ids = [aws_subnet.edge.id]
  ` + strings.Join(rules, "") + `
}
`}
	}
	const all, inside = "0.0.0.0/0", "10.0.0.0/16"
	in, out := rule("ingress", "100", "allow", inside, "443", "443"), rule("egress", "100", "allow", all, "443", "443")
	answerIn, answerOut := rule("ingress", "110", "allow", all, "1024", "65535"), rule("egress", "110", "allow", inside, "1024", "65535")
	const step = "nacl_nat_subnet"
	checkAddressCases(t, []addressCase{
		{name: "everything it needs", from: app, to: table, over: acl(in, out, answerIn, answerOut), want: core.NetworkOpen, reason: "aws_nat_gateway.nat"},
		{name: "nothing gets in from the caller's subnet", from: app, to: table, over: acl(out, answerIn, answerOut), want: core.NetworkBlocked, step: step, reason: "aws_subnet.edge"},
		{name: "nothing gets out to the internet", from: app, to: table, over: acl(in, answerIn, answerOut), want: core.NetworkBlocked, step: step},
		{name: "the answer cannot come in", from: app, to: table, over: acl(in, out, answerOut), want: core.NetworkBlocked, step: step},
		{name: "the answer cannot go back to the caller", from: app, to: table, over: acl(in, out, answerIn), want: core.NetworkBlocked, step: step},
		{name: "part of the answer's ports", from: app, to: table, over: acl(in, out, rule("ingress", "110", "allow", all, "32768", "65535"), answerOut), want: core.NetworkCouldNotCheck, step: step, reason: "only a part of the ports 1024-65535"},
		{name: "the caller's own subnet lets part of them in", from: app, to: table, want: core.NetworkCouldNotCheck, step: "nacl_response_path", reason: "only a part of the ports 1024-65535",
			over: entry{"ROUTE_A": routeToNAT, "EXTRA": appTable + `resource "aws_network_acl" "own" {
  vpc_id     = aws_vpc.v.id
  subnet_ids = [aws_subnet.a.id]
  ` + out + rule("ingress", "110", "allow", all, "32768", "65535") + `
}
`}},
		{name: "a rule that cannot be read", from: app, to: table, over: acl(strings.Replace(in, "443", "var.port", 1), out, answerIn, answerOut), want: core.NetworkCouldNotCheck, step: step},
		{name: "a journey to the internet crosses it too", from: app, to: core.JourneyInternetSentinel, edge: core.EdgeTypeRoutesTo, over: acl(in, out, answerOut), want: core.NetworkBlocked, step: step},
	})
}

// The provider also makes some calls by itself for a component. Nobody recorded where those come from, so what is known
// about the component's own code does not refuse the arrow.
func TestServiceAddress_CallsTheProviderAlsoMakes(t *testing.T) {
	for _, c := range []struct {
		caller string
		route  string
		want   core.NetworkAnswer
		reason string
	}{
		{"aws_ecs_service", "", core.NetworkCouldNotCheck, "code in aws_instance.app cannot reach it"},
		{"aws_ecs_service", routeToNAT, core.NetworkOpen, "aws_nat_gateway.nat"},
		{"aws_instance", "", core.NetworkBlocked, "no route to the internet"},
	} {
		ir := entryIR(t, entry{"ROUTE_A": c.route, "EXTRA": appQueue})
		for i, n := range ir.Nodes { // Terraform ingest reads neither service
			if service := map[string]string{"aws_instance.app": c.caller, "aws_sqs_queue.jobs": "aws_ecr_repository"}[n.ID]; service != "" {
				ir.Nodes[i].Service = &core.NodeService{ID: service, Provenance: n.Provenance}
			}
		}
		tr := core.CheckHop(ir, realCatalogue(t), core.Hop{From: "aws_instance.app", To: "aws_sqs_queue.jobs", Edge: core.EdgeTypeRoutesTo, Purpose: "request", Protocol: "tcp", Port: 443})
		if tr.Network != c.want || !strings.Contains(tr.NetworkReason, c.reason) {
			t.Errorf("%s with %q: got %s (%s), want %s because %q", c.caller, c.route, tr.Network, tr.NetworkReason, c.want, c.reason)
		}
	}
}

// A visitor's HTTP/3 request goes to CloudFront over UDP 443, but only if the distribution has it turned on. No design says so.
func TestCloudFront_HTTP3IsNeitherRefusedNorPromised(t *testing.T) {
	ir := entryIR(t, entry{"EXTRA": appQueue})
	for i, n := range ir.Nodes {
		if n.ID == "aws_sqs_queue.jobs" {
			ir.Nodes[i].Service = &core.NodeService{ID: "aws_cloudfront_distribution", Provenance: n.Provenance}
		}
	}
	for _, c := range []struct {
		protocol string
		port     int
		want     core.TraceDecision
		reason   string
	}{
		{"udp", 443, core.TraceNotAssessable, "turned on for the distribution, and the design does not say"},
		{"udp", 53, core.TraceDeny, "Amazon CloudFront takes HTTP requests or HTTPS requests, not UDP"},
		{"tcp", 443, core.TraceAllow, "takes TCP"},
	} {
		tr := core.CheckHop(ir, realCatalogue(t), core.Hop{To: "aws_sqs_queue.jobs", SourceCIDR: "0.0.0.0/0", Protocol: c.protocol, Port: c.port})
		i := slices.IndexFunc(tr.Steps, func(s core.TraceStep) bool { return s.Step == "protocol_accepted" })
		if i < 0 || tr.Steps[i].Decision != c.want || !strings.Contains(tr.Steps[i].Reason, c.reason) {
			t.Errorf("%s %d: %+v, want %s because %q", c.protocol, c.port, tr.Steps, c.want, c.reason)
		}
	}
}

// A journey's permission decides what a private endpoint lets through, so the test of the whole design uses it too: the
// drawn connection and the journey over it have one answer.
func TestServiceAddress_AConnectionAndItsJourneyAgree(t *testing.T) {
	policy := func(action string) string {
		return `resource "aws_vpc_endpoint_policy" "table" {
  vpc_endpoint_id = aws_vpc_endpoint.table.id
  policy = jsonencode({ Version = "2012-10-17", Statement = [{ Effect = "Allow", Principal = "*", Action = "` + action + `", Resource = "*" }] })
}
`
	}
	const app, table = "aws_instance.app", "aws_dynamodb_table.orders"
	for _, c := range []struct {
		name, lets string
		asks       []string // the action of each journey, "" for a journey without a permission
		want       core.NetworkAnswer
	}{
		{"the policy lets the call through", "dynamodb:PutItem", []string{"dynamodb:PutItem"}, core.NetworkOpen},
		{"the policy does not", "dynamodb:GetItem", []string{"dynamodb:PutItem"}, core.NetworkBlocked},
		{"one journey says what it does, the other does not", "dynamodb:PutItem", []string{"dynamodb:PutItem", ""}, core.NetworkCouldNotCheck},
		{"the design has to carry both", "dynamodb:PutItem", []string{"dynamodb:PutItem", "dynamodb:Scan"}, core.NetworkBlocked},
	} {
		t.Run(c.name, func(t *testing.T) {
			ir := entryIR(t, entry{"ROUTE_A": "", "EXTRA": appTable + routeEndpoint() + policy(c.lets)})
			ir.Edges = append(ir.Edges, core.Edge{ID: "call", Type: core.EdgeTypeReadsWrites, From: app, To: table, Resolution: core.ResolutionKnown, Provenance: ir.Nodes[0].Provenance})
			var w core.Workload
			for i, action := range c.asks {
				j := core.DeclaredJourney{ID: string(rune('a' + i)), Name: "j", Path: []string{app, table}, Protocol: "tcp", Port: 443}
				if action != "" {
					j.IAMCheck = &core.JourneyIAMCheck{PrincipalID: "aws_iam_role.r", Action: action, ResourceARN: "arn:aws:dynamodb:eu-west-1:1:table/orders"}
				}
				w.Journeys = append(w.Journeys, j)
			}
			got := core.CheckDesign(ir, realCatalogue(t), w)
			i := slices.IndexFunc(got.Connections, func(c core.CheckedConnection) bool { return c.EdgeID == "call" })
			if i < 0 || got.Connections[i].Network.Answer != c.want {
				t.Fatalf("the connection: got %+v, want %s", got.Connections, c.want)
			}
			if len(c.asks) == 1 && c.want == core.NetworkBlocked && got.Journeys[0].Hops[0].Network != c.want {
				t.Errorf("its journey: got %+v, want %s", got.Journeys[0].Hops[0], c.want)
			}
		})
	}
}

// Losing what the call goes through is losing the call, though neither a gateway nor an endpoint is drawn on the journey.
func TestServiceAddress_LosingTheWayOut(t *testing.T) {
	const zoneA, zoneB = "  availability_zone = \"eu-west-1a\"\n", "  availability_zone = \"eu-west-1b\"\n"
	const app, table, queue = "aws_instance.app", "aws_dynamodb_table.orders", "aws_sqs_queue.jobs"
	noRoute := func(extra string) entry { return entry{"ROUTE_A": "", "ROUTE_B": "", "EXTRA": extra} }
	withNAT := func(extra string) entry { return entry{"ROUTE_A": routeToNAT, "ROUTE_B": routeToNAT, "EXTRA": extra} }
	ownZone := `resource "aws_subnet" "c" {
  vpc_id     = aws_vpc.v.id
  cidr_block = "10.0.3.0/24"
` + zoneB + `}
`
	for _, c := range []struct {
		name, to string
		over     entry
		fault    core.Fault
		want     string // flows, blocked or unknown
		reason   string
	}{
		{"the NAT gateway, the only way", table, withNAT(appTable), core.Fault{Type: "nat_gateway_loss", Target: "aws_nat_gateway.nat"}, "blocked", "aws_nat_gateway.nat"},
		{"the NAT gateway, beside a gateway endpoint", table, withNAT(appTable + routeEndpoint()), core.Fault{Type: "nat_gateway_loss", Target: "aws_nat_gateway.nat"}, "flows", ""},
		{"the gateway endpoint, the only way", table, noRoute(appTable + routeEndpoint()), core.Fault{Type: "node_loss", Target: "aws_vpc_endpoint.table"}, "blocked", "aws_vpc_endpoint.table is lost"},
		{"the interface endpoint, the only way", queue, noRoute(appQueue + addressEndpoint()), core.Fault{Type: "node_loss", Target: "aws_vpc_endpoint.queue"}, "blocked", "aws_vpc_endpoint.queue is lost"},
		{"the endpoint, beside a NAT gateway", table, withNAT(appTable + routeEndpoint()), core.Fault{Type: "node_loss", Target: "aws_vpc_endpoint.table"}, "unknown", "calls to Amazon DynamoDB go to the private endpoint aws_vpc_endpoint.table, and it is lost"},
		{"the internet gateway behind the NAT gateway", table, withNAT(appTable), core.Fault{Type: "node_loss", Target: "aws_internet_gateway.igw"}, "blocked", "no route to an internet gateway"},
		{"the internet gateway, beside a gateway endpoint", table, withNAT(appTable + routeEndpoint()), core.Fault{Type: "node_loss", Target: "aws_internet_gateway.igw"}, "flows", ""},
		{"an endpoint this call does not use", table, noRoute(appTable + appQueue + routeEndpoint() + addressEndpoint()), core.Fault{Type: "node_loss", Target: "aws_vpc_endpoint.queue"}, "flows", ""},
		{"the zone of the endpoint's only subnet", queue, noRoute(appQueue + ownZone + addressEndpoint("aws_subnet.b.", "aws_subnet.c.")), core.Fault{Type: "zone_loss", Target: "eu-west-1b"}, "blocked", "aws_vpc_endpoint.queue is lost"},
		{"the zone of one of the endpoint's subnets", queue, noRoute(appQueue + ownZone + addressEndpoint("[aws_subnet.b.id]", "[aws_subnet.a.id, aws_subnet.c.id]")), core.Fault{Type: "zone_loss", Target: "eu-west-1b"}, "flows", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.fault.Type == "zone_loss" {
				c.over["SUBNET"] = zoneA
			}
			ir := entryIR(t, c.over)
			w := core.Workload{Journeys: []core.DeclaredJourney{{ID: "j", Name: "j", Path: []string{app, c.to}, Protocol: "tcp", Port: 443}}}
			res := core.Simulate(ir, realCatalogue(t), w, []core.Fault{c.fault}, core.NewProvenance(core.KindDerived, "test"))
			if len(res.FlowDetail) != 1 {
				t.Fatalf("got %+v", res)
			}
			f := res.FlowDetail[0]
			got := "blocked"
			if f.Flows {
				got = "flows"
			} else if f.NotAssessable {
				got = "unknown"
			}
			if got != c.want || !strings.Contains(f.BlockedReason, c.reason) {
				t.Errorf("got %s at %q (%s), want %s because %q", got, f.BlockedAt, f.BlockedReason, c.want, c.reason)
			}
			if before := res.Baseline.Journeys[0].BaselineReason; before != "" {
				t.Errorf("before the fault: %s", before)
			}
		})
	}
}

// An endpoint for a part of a service, or for a special address of it, may be the way a call uses. A refusal that says
// there is no endpoint would be wrong.
func TestServiceAddress_NamesForAPartOfAService(t *testing.T) {
	for _, c := range []struct {
		service  string
		endpoint []string
		want     core.NetworkAnswer
		reason   string
	}{
		{"aws_secretsmanager_secret", []string{"secretsmanager"}, core.NetworkOpen, "the private endpoint aws_vpc_endpoint.queue"},
		{"aws_secretsmanager_secret", []string{"secretsmanager-fips"}, core.NetworkCouldNotCheck, "another address of AWS Secrets Manager (secretsmanager-fips)"},
		{"aws_ecr_repository", []string{"ecr-fips.api"}, core.NetworkCouldNotCheck, "(ecr-fips.api)"},
		{"aws_glue_job", []string{"glue.sessions"}, core.NetworkCouldNotCheck, "(glue.sessions)"},
		{"aws_kinesis_stream", []string{"kinesis-queues"}, core.NetworkCouldNotCheck, "(kinesis-queues)"},
		{"aws_service:bedrock", []string{"bedrock-runtime-fips"}, core.NetworkCouldNotCheck, "(bedrock-runtime-fips)"},
		// The classic event bus and the newer one each have their own address, and the design does not say which it draws.
		{"aws_cloudwatch_event_bus", []string{"events"}, core.NetworkCouldNotCheck, "several addresses"},
		{"aws_cloudwatch_event_bus", []string{"eventsv2"}, core.NetworkCouldNotCheck, "several addresses"},
		{"aws_cloudwatch_event_bus", []string{"events", "eventsv2"}, core.NetworkOpen, "aws_vpc_endpoint.second"},
		{"aws_cloudwatch_event_bus", nil, core.NetworkBlocked, "no private endpoint for Amazon EventBridge there"},
		{"aws_secretsmanager_secret", []string{"events-fips"}, core.NetworkBlocked, "no private endpoint for AWS Secrets Manager there"},
	} {
		t.Run(c.service+" "+strings.Join(c.endpoint, " and "), func(t *testing.T) {
			extra := appQueue
			for i, name := range c.endpoint {
				extra += addressEndpoint(".sqs", "."+name, `"queue"`, []string{`"queue"`, `"second"`}[i])
			}
			ir := entryIR(t, entry{"ROUTE_A": "", "EXTRA": extra})
			for i, n := range ir.Nodes {
				if n.ID == "aws_sqs_queue.jobs" {
					ir.Nodes[i].Service = &core.NodeService{ID: c.service, Provenance: n.Provenance}
				}
			}
			tr := core.CheckHop(ir, realCatalogue(t), core.Hop{From: "aws_instance.app", To: "aws_sqs_queue.jobs", Edge: core.EdgeTypeRoutesTo, Purpose: "request", Protocol: "tcp", Port: 443})
			if tr.Network != c.want || !strings.Contains(tr.NetworkReason, c.reason) {
				t.Errorf("got %s (%s), want %s because %q", tr.Network, tr.NetworkReason, c.want, c.reason)
			}
		})
	}
}

// A service with several addresses: an endpoint for one of them is not a way to the others.
func TestServiceAddress_SeveralAddresses(t *testing.T) {
	metrics := addressEndpoint(".sqs", ".monitoring")
	logs := addressEndpoint(".sqs", ".logs", `"queue"`, `"logs"`)
	for _, c := range []struct {
		name, endpoints string
		want            core.NetworkAnswer
		reason          string
	}{
		{"both", metrics + logs, core.NetworkOpen, "aws_vpc_endpoint.logs and the private endpoint aws_vpc_endpoint.queue"},
		{"one of them", metrics, core.NetworkCouldNotCheck, "several addresses"},
		{"neither", "", core.NetworkBlocked, "no private endpoint for Amazon CloudWatch there"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ir := entryIR(t, entry{"ROUTE_A": "", "EXTRA": appQueue + c.endpoints})
			for i, n := range ir.Nodes {
				if n.ID == "aws_sqs_queue.jobs" { // Terraform has no resource for the service as a whole
					ir.Nodes[i].Service = &core.NodeService{ID: "aws_service:cloudwatch", Provenance: n.Provenance}
				}
			}
			tr := core.CheckHop(ir, realCatalogue(t), core.Hop{From: "aws_instance.app", To: "aws_sqs_queue.jobs", Edge: core.EdgeTypeRoutesTo, Purpose: "request", Protocol: "tcp", Port: 443})
			if tr.Network != c.want || !strings.Contains(tr.NetworkReason, c.reason) {
				t.Errorf("got %s (%s), want %s because %q", tr.Network, tr.NetworkReason, c.want, c.reason)
			}
		})
	}
}

// The same questions about a drawn design, which states a private endpoint in its service settings.
func TestServiceAddress_DrawnDesign(t *testing.T) {
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	node := func(id, service string, kind core.NodeType, settings map[string]string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: kind, Label: id, ServiceID: service, ServiceSettings: settings}
	}
	const network = core.NodeTypeNetworkBoundary
	endpoint := func(service string) *core.CanvasNode {
		n := node("endpoint", "aws_vpc_endpoint", network, map[string]string{"service_name": service, "vpc_endpoint_type": "Gateway"})
		return &n
	}
	named := map[string]string{"enable_dns_hostnames": "true", "enable_dns_support": "true"}
	for _, c := range []struct {
		name, from, attached string
		endpoint             *core.CanvasNode
		want                 core.NetworkAnswer
		reason               string
		vpc                  map[string]string
	}{
		{"private app, no way out", "app", "", nil, core.NetworkBlocked, "no route to the internet", nil},
		{"private app, gateway endpoint", "app", "", endpoint("dynamodb"), core.NetworkOpen, "endpoint", named},
		{"private app, gateway endpoint, a VPC that says nothing about names", "app", "", endpoint("dynamodb"), core.NetworkCouldNotCheck, "does not say whether DNS hostnames and DNS resolution are on in vpc", nil},
		{"private app, endpoint for another service", "app", "", endpoint("s3"), core.NetworkBlocked, "no private endpoint for Amazon DynamoDB there", nil},
		{"private app, endpoint nobody described", "app", "", endpoint(""), core.NetworkCouldNotCheck, "the design does not say which service it is for", nil},
		{"function outside a VPC", "fn", "false", nil, core.NetworkOpen, "in the provider's own network", nil},
		{"function in a private subnet", "fn", "true", nil, core.NetworkBlocked, "no route to the internet", nil},
		{"function that does not say", "fn", "", nil, core.NetworkCouldNotCheck, "does not state the VPC attachment", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			open := node("sg", "aws_security_group", network, nil)
			open.SecurityGroupRules = []core.CanvasSecurityGroupRule{{Direction: "egress", Protocol: "-1", CIDRBlocks: []string{"0.0.0.0/0"}}}
			doc := core.CanvasDocument{
				Nodes: []core.CanvasNode{node("vpc", "aws_vpc", network, c.vpc), node("subnet", "aws_subnet", network, nil), node("rt", "aws_route_table", network, nil), open,
					node("app", "aws_instance", core.NodeTypeCompute, nil), node("fn", "aws_lambda_function", core.NodeTypeCompute, map[string]string{"vpc_attached": c.attached}),
					node("table", "aws_dynamodb_table", core.NodeTypeManagedDatabase, nil)},
				Edges: []core.CanvasEdge{
					{ID: "1", Type: core.EdgeTypeContainedIn, From: "subnet", To: "vpc"}, {ID: "2", Type: core.EdgeTypeDependsOn, From: "subnet", To: "rt"},
					{ID: "3", Type: core.EdgeTypeContainedIn, From: "app", To: "subnet"}, {ID: "4", Type: core.EdgeTypeDependsOn, From: "app", To: "sg"},
					{ID: "5", Type: core.EdgeTypeReadsWrites, From: c.from, To: "table"},
				},
			}
			if c.attached == "true" {
				doc.Edges = append(doc.Edges, core.CanvasEdge{ID: "6", Type: core.EdgeTypeContainedIn, From: "fn", To: "subnet"}, core.CanvasEdge{ID: "7", Type: core.EdgeTypeDependsOn, From: "fn", To: "sg"})
			}
			if c.endpoint != nil {
				doc.Nodes = append(doc.Nodes, *c.endpoint)
				doc.Edges = append(doc.Edges, core.CanvasEdge{ID: "8", Type: core.EdgeTypeDependsOn, From: "endpoint", To: "rt"})
			}
			tr := core.CheckHop(ingest.DeriveCanvasIR(doc, reg), realCatalogue(t), core.Hop{From: c.from, To: "table", Edge: core.EdgeTypeReadsWrites, Protocol: "tcp", Port: 443})
			if tr.Network != c.want || !strings.Contains(tr.NetworkReason, c.reason) {
				t.Errorf("got %s at %q (%s), want %s because %q", tr.Network, tr.NetworkStep, tr.NetworkReason, c.want, c.reason)
			}
		})
	}
}
