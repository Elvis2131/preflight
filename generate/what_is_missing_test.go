package generate_test

import (
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/generate"
)

// An export that lacks something the drawing shows says so, or has it. Each test here is a design whose code looked complete
// and was not.

func arrow(id string, kind core.EdgeType, from, to string, purpose core.ConnectionPurpose) core.CanvasEdge {
	return core.CanvasEdge{ID: id, Type: kind, From: from, To: to, Purpose: purpose}
}

func queuePart(id, label string) core.CanvasNode {
	n := part(id, "aws_sqs_queue", label)
	n.Type = core.NodeTypeQueueStream
	return n
}

func tablePart(id, label string) core.CanvasNode {
	n := part(id, "aws_dynamodb_table", label)
	n.Type = core.NodeTypeManagedDatabase
	return n
}

func variables(b generate.Bundle) string { return squeeze(b.Files["variables.tf"]) }

// "To process Amazon SQS messages with Lambda, configure your queue with the appropriate settings, then create a Lambda event
// source mapping." (AWS Lambda Developer Guide, services-sqs-configure.html)
func TestGenerate_AQueueThatStartsAFunction(t *testing.T) {
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{queuePart("jobs", "Jobs"), part("worker", "aws_lambda_function", "Worker"), part("mail", "aws_lambda_function", "Mail"), part("api", "aws_lambda_function", "Api"),
			part("vm", "aws_instance", "Server"), tablePart("orders", "Orders")},
		Edges: []core.CanvasEdge{
			arrow("a", core.EdgeTypeReadsWrites, "jobs", "worker", core.PurposeEvent), arrow("a2", core.EdgeTypeRoutesTo, "jobs", "worker", ""),
			arrow("b", core.EdgeTypeRoutesTo, "jobs", "mail", ""),
			arrow("c", core.EdgeTypeReadsWrites, "api", "jobs", core.PurposeRequest),
			arrow("d", core.EdgeTypeRoutesTo, "jobs", "vm", core.PurposeEvent), // a server asks for its messages itself
		},
	}
	b := bundleFor(t, doc)
	for _, fn := range []string{"worker", "mail"} {
		want := "event_source_arn = aws_sqs_queue.jobs.arn function_name = aws_lambda_function." + fn + ".arn"
		if got := block(t, b, "aws_lambda_event_source_mapping.jobs_"+fn); got != want {
			t.Errorf("%s: %s, want %s", fn, got, want)
		}
	}
	if got := strings.Count(string(b.Files["main.tf"]), `"aws_lambda_event_source_mapping"`); got != 2 {
		t.Errorf("%d triggers for two functions:\n%s", got, b.Files["main.tf"])
	}
	// Creating a trigger is refused while the role of the function may not read the queue, so the question for the role says it.
	if got := variables(b); !strings.Contains(got, "It has to let the function read Jobs, as the AWS policy AWSLambdaSQSQueueExecutionRole does.") {
		t.Errorf("the question for the role does not say what the role has to allow: %s", got)
	}
	whole := dnsDoc("A", "front") // enough of a design to be answered
	whole.Nodes, whole.Edges = append(whole.Nodes, doc.Nodes[:4]...), append(append(whole.Edges, doc.Edges[:4]...), arrow("f", core.EdgeTypeRoutesTo, "front", "api", core.PurposeRequest))
	sameAnswers(t, whole, awsRegistry(t))
}

// What a stream holds is not in a drawing, so the stream is not written. That is said.
func TestGenerate_ATableThatStartsAFunction(t *testing.T) {
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{tablePart("orders", "Orders"), part("worker", "aws_lambda_function", "Worker"), part("report", "aws_lambda_function", "Report")},
		Edges: []core.CanvasEdge{arrow("a", core.EdgeTypeReadsWrites, "orders", "worker", core.PurposeEvent), arrow("b", core.EdgeTypeReadsWrites, "orders", "report", "")},
	}
	if got := reasons(bundleFor(t, doc).Incomplete)["orders"]; !strings.Contains(got, "a stream, and a trigger that hands its changes to Worker") || strings.Contains(got, "Report") {
		t.Errorf("still needs %q, want the stream for Worker and nothing about Report", got)
	}
}

func dnsDoc(typ string, balancers ...string) core.CanvasDocument {
	name := part("name", "aws_route53_record", "Shop name")
	name.Type = core.NodeTypeDNS
	if typ != "" {
		name.Capability["type"] = typ
	}
	doc := newWebDoc(name, tablePart("orders", "Orders"))
	for _, id := range balancers {
		doc.Nodes = append(doc.Nodes, part(id, "aws_lb", strings.ToUpper(id)))
		doc.join(core.EdgeTypeRoutesTo, "name", id).join(core.EdgeTypeContainedIn, id, "pub-a", "pub-b")
	}
	return doc.CanvasDocument
}

// "To route domain traffic to an ELB load balancer, use Amazon Route 53 to create an alias record that points to your load
// balancer." (Route 53 Developer Guide, routing-to-elb-load-balancer.html)
func TestGenerate_ANameForALoadBalancer(t *testing.T) {
	const alias = "alias { name = aws_lb.front.dns_name zone_id = aws_lb.front.zone_id evaluate_target_health = var.aws_route53_record_name_evaluate_target_health }"
	for _, c := range []struct {
		typ        string
		has, asks  []string
		never, not []string // in the record, and among the questions
	}{
		{"", []string{`type = "A"`, alias}, []string{"zone_id", "name", "evaluate_target_health"}, []string{"ttl", "records"}, []string{"type", "ttl", "records"}},
		{"A", []string{`type = "A"`, alias}, []string{"evaluate_target_health"}, []string{"ttl", "records"}, []string{"type", "ttl", "records"}},
		{"AAAA", []string{`type = "AAAA"`, alias}, []string{"evaluate_target_health"}, []string{"ttl", "records"}, []string{"type"}},
		{"CNAME", []string{`type = "CNAME"`, "records = [aws_lb.front.dns_name]"}, []string{"ttl"}, []string{"alias"}, []string{"type", "records", "evaluate_target_health"}},
	} {
		doc := dnsDoc(c.typ, "front")
		b := bundleFor(t, doc)
		got, vars := block(t, b, "aws_route53_record.name"), variables(b)
		for _, w := range c.has {
			if !strings.Contains(got, w) {
				t.Errorf("type %q: no %s in %s", c.typ, w, got)
			}
		}
		for _, w := range c.never {
			if strings.Contains(got, w+" ") {
				t.Errorf("type %q: %s in %s", c.typ, w, got)
			}
		}
		for _, w := range c.asks {
			if !strings.Contains(vars, `"aws_route53_record_name_`+w+`"`) {
				t.Errorf("type %q: %s is not asked for: %s", c.typ, w, vars)
			}
		}
		for _, w := range c.not {
			if strings.Contains(vars, `"aws_route53_record_name_`+w+`"`) {
				t.Errorf("type %q: %s is asked for, and the drawing says it: %s", c.typ, w, vars)
			}
		}
		if len(reasons(b.Incomplete)["name"]) != 0 {
			t.Errorf("type %q: still needs %+v", c.typ, b.Incomplete)
		}
		sameAnswers(t, doc, awsRegistry(t))
	}

	// What the drawing states about the health of the target is one argument of the same block.
	doc := dnsDoc("A", "front")
	doc.Nodes[slices.IndexFunc(doc.Nodes, func(n core.CanvasNode) bool { return n.ID == "name" })].Capability["evaluate_target_health"] = "true"
	b := bundleFor(t, doc)
	if got := block(t, b, "aws_route53_record.name"); strings.Count(got, "alias {") != 1 || !strings.Contains(got, "evaluate_target_health = true") || !strings.Contains(got, "name = aws_lb.front.dns_name") {
		t.Errorf("the alias is not one block: %s", got)
	}
	if strings.Contains(variables(b), "evaluate_target_health") {
		t.Error("what the drawing states is asked for")
	}

	// Two load balancers are two answers. A name that leads to something else is still asked for.
	b = bundleFor(t, dnsDoc("", "front", "back"))
	if got := reasons(b.Incomplete)["name"]; !strings.Contains(got, "one place to lead to") || !strings.Contains(got, "BACK and FRONT") && !strings.Contains(got, "FRONT and BACK") {
		t.Errorf("still needs %q", got)
	}
	if got := block(t, b, "aws_route53_record.name"); strings.Contains(got, "alias") || !strings.Contains(got, "records = var.") {
		t.Errorf("one of two load balancers was picked: %s", got)
	}
}

// "By default, users and roles have no permissions." A role in the code says who may use it, and the drawing says what for.
func TestGenerate_ARoleSaysWhatItStillHasToAllow(t *testing.T) {
	fn := part("fn", "aws_lambda_function", "Orders")
	fn.ServiceSettings = map[string]string{"vpc_attached": "true"}
	bucket := part("files", "aws_s3_bucket", "Invoices")
	bucket.Type = core.NodeTypeObjectStore
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{part("role", "aws_iam_role", "App role"), part("idle", "aws_iam_role", "Idle"), fn, part("vm", "aws_instance", "Server"), part("quiet", "aws_instance", "Quiet"),
			tablePart("orders", "Order table"), queuePart("jobs", "Jobs"), bucket},
		Edges: []core.CanvasEdge{
			line("r1", core.EdgeTypeAuthenticatesVia, "fn", "role"), line("r2", core.EdgeTypeAuthenticatesVia, "vm", "role"), line("r3", core.EdgeTypeAuthenticatesVia, "quiet", "idle"),
			line("a", core.EdgeTypeReadsWrites, "fn", "orders"), line("b", core.EdgeTypeReadsWrites, "vm", "orders"),
			arrow("c", core.EdgeTypeRoutesTo, "jobs", "fn", core.PurposeEvent), line("d", core.EdgeTypeReadsWrites, "vm", "files"),
		},
	}
	got := reasons(bundleFor(t, doc).Incomplete)
	for _, want := range []string{"permissions", "Orders uses Order table", "Server uses Order table and Invoices", "Orders stands in a network", "AWSLambdaVPCAccessExecutionRole", "Orders reads Jobs", "AWSLambdaSQSQueueExecutionRole",
		"Do this before you apply, and make the function and the trigger wait for it"} {
		if !strings.Contains(got["role"], want) {
			t.Errorf("the role still needs %q; no %q in it", got["role"], want)
		}
	}
	if got["idle"] != "" {
		t.Errorf("nothing AWS guards with a role is used through this one, and it is said to need %q", got["idle"])
	}

	stated := doc
	stated.Nodes = slices.Clone(doc.Nodes)
	stated.Nodes[0].Capability = map[string]string{"assume_role_policy": `{"Version":"2012-10-17","Statement":[]}`}
	if got := reasons(bundleFor(t, stated).Incomplete)["role"]; !strings.Contains(got, "Orders uses Order table") {
		t.Errorf("a role whose trust policy is stated says nothing about its permissions: %q", got)
	}
}

func TestGenerate_ARoleOfADatabaseIsNotSilentlyLeftOut(t *testing.T) {
	db, cluster := part("db", "aws_db_instance", "Shop"), part("cluster", "aws_rds_cluster", "Orders")
	db.Type, cluster.Type = core.NodeTypeManagedDatabase, core.NodeTypeManagedDatabase
	got := reasons(bundleFor(t, core.CanvasDocument{
		Nodes: []core.CanvasNode{db, cluster, part("role", "aws_iam_role", "Loader")},
		Edges: []core.CanvasEdge{line("a", core.EdgeTypeAuthenticatesVia, "db", "role"), line("b", core.EdgeTypeAuthenticatesVia, "cluster", "role")},
	}).Incomplete)
	for _, id := range []string{"db", "cluster"} {
		if !strings.Contains(got[id], "the link to its role Loader") {
			t.Errorf("%s still needs %q", id, got[id])
		}
	}
}

// "RDS Cluster final_snapshot_identifier is required when skip_final_snapshot is false": without an answer the code cannot be
// taken down again. Which answer is the choice of the person.
func TestGenerate_ADatabaseAsksWhetherToKeepALastCopy(t *testing.T) {
	db, cluster := part("db", "aws_db_instance", "Shop"), part("cluster", "aws_rds_cluster", "Orders")
	db.Type, cluster.Type = core.NodeTypeManagedDatabase, core.NodeTypeManagedDatabase
	b := bundleFor(t, core.CanvasDocument{Nodes: []core.CanvasNode{db, cluster}})
	for address, v := range map[string]string{"aws_db_instance.db": "aws_db_instance_db_final_snapshot_identifier", "aws_rds_cluster.cluster": "aws_rds_cluster_cluster_final_snapshot_identifier"} {
		want := `skip_final_snapshot = var.` + v + ` == "" final_snapshot_identifier = var.` + v + ` == "" ? null : var.` + v
		if got := block(t, b, address); !strings.Contains(got, want) {
			t.Errorf("%s: %s, want %s", address, got, want)
		}
		if vars := variables(b); !strings.Contains(vars, `variable "`+v+`" { type = string description = `) || !strings.Contains(vars, "the name of the last copy") {
			t.Errorf("%s is not asked for: %s", v, vars)
		}
	}
}

// Requests from people do not go to the port an administrator signs in on.
func TestGenerate_AnAdministrationPortIsNotThePortOfTheTargets(t *testing.T) {
	design := func(kind string, port int, from string) generate.Bundle {
		return bundleFor(t, newWebDoc(webPart("lb", "aws_lb", core.NodeTypeLoadBalancer, map[string]string{"load_balancer_type": kind}), server("vm", nil), rules("front", open(80, "0.0.0.0/0")), rules("back", open(port, from))).
			join(core.EdgeTypeContainedIn, "lb", "pub-a", "pub-b").join(core.EdgeTypeContainedIn, "vm", "priv-a").
			join(core.EdgeTypeRoutesTo, "lb", "vm").join(core.EdgeTypeDependsOn, "lb", "front").join(core.EdgeTypeDependsOn, "vm", "back").CanvasDocument)
	}
	for _, from := range []string{"10.0.0.0/16", "front"} {
		for port, says := range map[int]string{22: "port 22, which is for signing in with SSH", 3389: "port 3389, which is for signing in with Remote Desktop"} {
			b := design("application", port, from)
			if got := resource(b, "aws_lb_target_group.lb"); !strings.Contains(got, "port = var.aws_lb_lb_target_port") || !strings.Contains(variables(b), says) {
				t.Errorf("port %d from %s: %s\n%s", port, from, got, variables(b))
			}
		}
	}
	// A Network Load Balancer passes on any TCP connection, SSH too.
	if got := resource(design("network", 22, "front"), "aws_lb_target_group.lb"); !strings.Contains(got, "port = 22 ") {
		t.Errorf("network load balancer: %s", got)
	}
}

// With two ports open the person picks one, and has to know that the other has no listener.
func TestGenerate_OneListenerForTwoOpenPorts(t *testing.T) {
	b := bundleFor(t, newWebDoc(webPart("lb", "aws_lb", core.NodeTypeLoadBalancer, nil), server("vm", nil), rules("front", open(80, "0.0.0.0/0"), open(443, "0.0.0.0/0"))).
		join(core.EdgeTypeContainedIn, "vm", "priv-a").join(core.EdgeTypeRoutesTo, "lb", "vm").join(core.EdgeTypeDependsOn, "lb", "front").CanvasDocument)
	if vars := variables(b); !strings.Contains(vars, "lets in ports 80 and 443. The code has one listener, so add one for each other port you use.") {
		t.Errorf("nothing says that one port has no listener: %s", vars)
	}
}

// "A subnet can only be associated with one route table at a time" (Amazon VPC User Guide, subnet-route-tables.html).
func TestGenerate_ASubnetWithTwoRouteTables(t *testing.T) {
	doc := newWebDoc(webPart("one", "aws_route_table", core.NodeTypeNetworkBoundary, nil), webPart("two", "aws_route_table", core.NodeTypeNetworkBoundary, nil)).
		join(core.EdgeTypeDependsOn, "pub-a", "one", "two").join(core.EdgeTypeDependsOn, "pub-b", "one")
	b := bundleFor(t, doc.CanvasDocument)
	if got := reasons(b.Incomplete)["pub-a"]; !strings.Contains(got, "one route table. The drawing gives it One and Two") {
		t.Errorf("still needs %q", got)
	}
	if got := strings.Count(string(b.Files["main.tf"]), `"aws_route_table_association"`); got != 1 {
		t.Errorf("%d associations, want the one of the subnet with one table", got)
	}
}

// A label is one line wherever it is written: a second line of a comment would be code.
func TestGenerate_ALabelWithALineBreak(t *testing.T) {
	doc := newWebDoc(webPart("lb", "aws_lb", core.NodeTypeLoadBalancer, nil), server("vm", nil)).join(core.EdgeTypeContainedIn, "vm", "priv-a").join(core.EdgeTypeRoutesTo, "lb", "vm")
	for i := range doc.Nodes {
		if doc.Nodes[i].ID == "vm" {
			doc.Nodes[i].Label = "Shop\nserver"
		}
	}
	if vars := string(bundleFor(t, doc.CanvasDocument).Files["variables.tf"]); strings.Contains(vars, `Shop\nserver`) || !strings.Contains(vars, "Shop server lets it in") {
		t.Errorf("the label keeps its line break:\n%s", vars)
	}
}

// A security group, a route table or an internet gateway stands in no zone. One that nothing uses, and whose VPC is therefore
// a question, must not take away what is known about losing a zone.
func TestGenerate_AnUnusedPartChangesNoAnswerAboutZones(t *testing.T) {
	for _, service := range []string{"aws_security_group", "aws_route_table", "aws_internet_gateway"} {
		doc := webTiers(t)
		doc.Nodes = append(doc.Nodes, part("unused", service, "Unused"))
		sameAnswers(t, doc, awsRegistry(t))
	}
}

// An arrow into a function or a server from a function is a call to it. The one that is called needs no right to call back.
func TestGenerate_ACalledPartDoesNotUseItsCaller(t *testing.T) {
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{part("checkout", "aws_lambda_function", "Checkout"), part("receipts", "aws_lambda_function", "Receipts"), part("report", "aws_lambda_function", "Report"),
			part("vm", "aws_instance", "Server"), part("r1", "aws_iam_role", "Receipts role"), part("r2", "aws_iam_role", "Server role"), tablePart("orders", "Orders")},
		Edges: []core.CanvasEdge{
			arrow("a", core.EdgeTypeRoutesTo, "checkout", "receipts", core.PurposeRequest), arrow("b", core.EdgeTypeRoutesTo, "checkout", "report", ""), arrow("c", core.EdgeTypeRoutesTo, "checkout", "vm", core.PurposeRequest),
			line("d", core.EdgeTypeAuthenticatesVia, "receipts", "r1"), line("e", core.EdgeTypeAuthenticatesVia, "vm", "r2"), line("f", core.EdgeTypeReadsWrites, "orders", "receipts"),
		},
	}
	b := bundleFor(t, doc)
	got := reasons(b.Incomplete)
	if !strings.Contains(got["r1"], "Receipts uses Orders") || strings.Contains(got["r1"], "Checkout") || got["r2"] != "" {
		t.Errorf("the roles still need %q and %q, want only the table for Receipts", got["r1"], got["r2"])
	}
	if vars := variables(b); strings.Contains(vars, "use Checkout") || !strings.Contains(vars, "It has to let the function use Receipts and Report.") {
		t.Errorf("the questions for the roles: %s", vars)
	}
}

// "a subnet can be associated with only one network ACL at a time. When you associate a network ACL with a subnet, the previous
// association is removed." (Amazon VPC User Guide, vpc-network-acls.html)
func TestGenerate_ASubnetWithTwoNetworkACLs(t *testing.T) {
	acl := func(id string) core.CanvasNode {
		n := webPart(id, "aws_network_acl", core.NodeTypeNetworkBoundary, nil)
		n.NACLRules = []core.CanvasNACLRule{{Direction: "ingress", Number: 100, Protocol: "tcp", Action: "allow", CIDRBlock: "0.0.0.0/0", FromPort: 443, ToPort: 443}}
		return n
	}
	doc := newWebDoc(acl("one"), acl("two"), tablePart("orders", "Orders"), webPart("lb", "aws_lb", core.NodeTypeLoadBalancer, nil), server("vm", nil)).
		join(core.EdgeTypeContainedIn, "vm", "priv-a").join(core.EdgeTypeRoutesTo, "lb", "vm").
		join(core.EdgeTypeDependsOn, "pub-a", "one", "two").join(core.EdgeTypeDependsOn, "pub-b", "one").join(core.EdgeTypeContainedIn, "lb", "pub-a", "pub-b")
	b := bundleFor(t, doc.CanvasDocument)
	if got := reasons(b.Incomplete)["pub-a"]; !strings.Contains(got, "one network ACL. The drawing gives it One and Two") {
		t.Errorf("still needs %q", got)
	}
	one, two := resource(b, "aws_network_acl.one"), resource(b, "aws_network_acl.two")
	if !strings.Contains(one, "subnet_ids = [aws_subnet.pub_b.id]") || strings.Contains(two, "subnet_ids") {
		t.Errorf("one of two network ACLs was picked for the subnet:\n%s\n%s", one, two)
	}
	sameAnswers(t, doc.CanvasDocument, awsRegistry(t))
}

// A name that is drawn to a load balancer and to something else has two answers as well, whatever the other one is.
func TestGenerate_ANameForALoadBalancerAndSomethingElse(t *testing.T) {
	doc := dnsDoc("A", "front")
	doc.Nodes = append(doc.Nodes, server("vm", nil))
	alone := core.CanvasDocument{Nodes: doc.Nodes, Edges: slices.DeleteFunc(slices.Clone(doc.Edges), func(e core.CanvasEdge) bool { return e.From == "name" })}
	arrowToServer := arrow("to-vm", core.EdgeTypeRoutesTo, "name", "vm", core.PurposeRequest)
	doc.Edges, alone.Edges = append(doc.Edges, arrowToServer), append(alone.Edges, arrowToServer)
	label := doc.Nodes[len(doc.Nodes)-1].Label

	b := bundleFor(t, doc)
	if got := reasons(b.Incomplete)["name"]; !strings.Contains(got, "one place to lead to") || !strings.Contains(got, "FRONT") || !strings.Contains(got, label) {
		t.Errorf("still needs %q", got)
	}
	if got := block(t, b, "aws_route53_record.name"); strings.Contains(got, "alias") || !strings.Contains(got, "records = var.") {
		t.Errorf("one of two places was picked: %s", got)
	}
	sameAnswers(t, doc, awsRegistry(t))

	// The question for the answer says where the drawing leads the name.
	if vars := variables(bundleFor(t, alone)); !strings.Contains(vars, "such as 192.0.2.10. The drawing leads it to "+label+".") {
		t.Errorf("the question does not say what the name is drawn to: %s", vars)
	}
}

// Following the health of the target is a part of an alias. A record that is none does not take it, and an alias block with only
// that in it is code nobody can use.
func TestGenerate_ANameThatIsNoAliasFollowsNoHealth(t *testing.T) {
	for _, doc := range []core.CanvasDocument{dnsDoc("CNAME", "front"), dnsDoc("A"), dnsDoc("A", "front", "back")} {
		doc.Nodes[slices.IndexFunc(doc.Nodes, func(n core.CanvasNode) bool { return n.ID == "name" })].Capability["evaluate_target_health"] = "true"
		b := bundleFor(t, doc)
		if got := block(t, b, "aws_route53_record.name"); strings.Contains(got, "alias") || !strings.Contains(got, "ttl = ") {
			t.Errorf("an alias beside an answer: %s", got)
		}
		if !slices.ContainsFunc(b.Incomplete, func(u generate.Unsupported) bool {
			return u.NodeID == "name" && u.NotInCode && strings.Contains(u.Reason, "the health of what it leads to, true, is not in the code")
		}) {
			t.Errorf("nothing says that it is left out: %+v", b.Incomplete)
		}
	}
}

// A function drawn in subnets and with a security group stands in the network, whether or not the question about it was answered.
func TestGenerate_AFunctionDrawnInSubnetsStandsInThem(t *testing.T) {
	design := func(attached string, subnets, group bool) core.CanvasDocument {
		fn := part("fn", "aws_lambda_function", "Worker")
		if attached != "" {
			fn.ServiceSettings = map[string]string{"vpc_attached": attached}
		}
		doc := newWebDoc(fn, part("role", "aws_iam_role", "Worker role"), webPart("lb", "aws_lb", core.NodeTypeLoadBalancer, nil), tablePart("orders", "Orders"), rules("back", open(443, "10.0.0.0/16"))).
			join(core.EdgeTypeAuthenticatesVia, "fn", "role").join(core.EdgeTypeRoutesTo, "lb", "fn").join(core.EdgeTypeContainedIn, "lb", "pub-a", "pub-b")
		if subnets {
			doc.join(core.EdgeTypeContainedIn, "fn", "priv-a", "priv-b")
		}
		if group {
			doc.join(core.EdgeTypeDependsOn, "fn", "back")
		}
		return doc.CanvasDocument
	}
	for _, c := range []struct {
		name, attached string
		subnets, group bool
		written        bool
		says           string
	}{
		{"as drawn", "", true, true, true, ""},
		{"as drawn and as stated", "true", true, true, true, ""},
		{"nothing drawn", "", false, false, false, ""},
		{"no security group", "", true, false, false, "a security group. The drawing puts it in "},
		{"no subnet", "", false, true, false, "subnets. The drawing gives it "},
		{"stated the other way", "false", true, true, false, "one answer to where it stands"},
	} {
		doc := design(c.attached, c.subnets, c.group)
		b := bundleFor(t, doc)
		got, needs := resource(b, "aws_lambda_function.fn"), reasons(b.Incomplete)
		if want := "vpc_config { subnet_ids = [aws_subnet.priv_a.id, aws_subnet.priv_b.id] security_group_ids = [aws_security_group.back.id] }"; strings.Contains(got, want) != c.written || !c.written && strings.Contains(got, "vpc_config") {
			t.Errorf("%s: %s", c.name, got)
		}
		if c.says == "" && needs["fn"] != "" || !strings.Contains(needs["fn"], c.says) {
			t.Errorf("%s: still needs %q, want %q", c.name, needs["fn"], c.says)
		}
		if strings.Contains(needs["role"], "AWSLambdaVPCAccessExecutionRole") != c.written {
			t.Errorf("%s: the role still needs %q", c.name, needs["role"])
		}
		sameAnswers(t, doc, awsRegistry(t))
	}
}

// "Use a redrive policy to specify the maxReceiveCount." (Amazon SQS Developer Guide, sqs-dead-letter-queues.html) A drawing says
// where the failing messages go, and not after how many tries.
func TestGenerate_AQueueForFailedMessages(t *testing.T) {
	b := bundleFor(t, core.CanvasDocument{
		Nodes: []core.CanvasNode{queuePart("jobs", "Jobs"), queuePart("failed", "Failed jobs"), part("worker", "aws_lambda_function", "Worker")},
		Edges: []core.CanvasEdge{arrow("a", core.EdgeTypeReadsWrites, "jobs", "failed", core.PurposeEvent), arrow("b", core.EdgeTypeRoutesTo, "jobs", "worker", "")},
	})
	got := reasons(b.Incomplete)
	if !strings.Contains(got["jobs"], "a redrive policy that moves the messages that keep failing to Failed jobs") || got["failed"] != "" {
		t.Errorf("still need %+v", got)
	}
}

// A role whose services only call others can get its permissions at any time. A trigger is not made before the role has them.
func TestGenerate_PermissionsThatComeFirst(t *testing.T) {
	got := reasons(bundleFor(t, core.CanvasDocument{
		Nodes: []core.CanvasNode{queuePart("jobs", "Jobs"), tablePart("orders", "Orders"), part("worker", "aws_lambda_function", "Worker"), part("api", "aws_lambda_function", "Api"),
			part("r1", "aws_iam_role", "Worker role"), part("r2", "aws_iam_role", "Api role")},
		Edges: []core.CanvasEdge{arrow("a", core.EdgeTypeRoutesTo, "jobs", "worker", ""), line("b", core.EdgeTypeReadsWrites, "api", "orders"),
			line("c", core.EdgeTypeAuthenticatesVia, "worker", "r1"), line("d", core.EdgeTypeAuthenticatesVia, "api", "r2")},
	}).Incomplete)
	if !strings.Contains(got["r1"], "Do this before you apply, and make the trigger wait for it with depends_on") {
		t.Errorf("the role of the trigger still needs %q", got["r1"])
	}
	if !strings.Contains(got["r2"], "Api uses Orders") || strings.Contains(got["r2"], "before you apply") {
		t.Errorf("the other role still needs %q", got["r2"])
	}
}

// A server that calls what AWS guards with a role, and is drawn without one, is refused by each of them.
func TestGenerate_AServerWithoutARole(t *testing.T) {
	doc := newWebDoc(server("vm", nil), server("idle", nil), server("two", nil), queuePart("jobs", "Jobs"), tablePart("orders", "Orders"), part("r1", "aws_iam_role", "One"), part("r2", "aws_iam_role", "Two")).
		join(core.EdgeTypeContainedIn, "vm", "priv-a").join(core.EdgeTypeContainedIn, "idle", "priv-a").join(core.EdgeTypeContainedIn, "two", "priv-a").
		join(core.EdgeTypeReadsWrites, "vm", "jobs", "orders").join(core.EdgeTypeReadsWrites, "two", "jobs").join(core.EdgeTypeAuthenticatesVia, "two", "r1", "r2")
	got := reasons(bundleFor(t, doc.CanvasDocument).Incomplete)
	if !strings.Contains(got["vm"], "a role that lets it use Jobs and Orders") {
		t.Errorf("a server with no role still needs %q", got["vm"])
	}
	if got["idle"] != "" || strings.Contains(got["two"], "a role that lets it use") {
		t.Errorf("the others still need %q and %q", got["idle"], got["two"])
	}
}
