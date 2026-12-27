package generate_test

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/generate"
	"preflight/ingest"
	"preflight/providers/catalogue"
)

func bus(id string) core.CanvasNode {
	return of(id, "aws_cloudwatch_event_bus", core.NodeTypeQueueStream, nil)
}

func topicPart(id string) core.CanvasNode {
	return of(id, "aws_sns_topic", core.NodeTypeQueueStream, nil)
}

// openQueue is a queue whose drawing says that it is not encrypted.
func openQueue(id string) core.CanvasNode {
	return of(id, "aws_sqs_queue", core.NodeTypeQueueStream, map[string]string{"server_side_encryption": "false"})
}

func eventDesign() core.CanvasDocument {
	return drawing([]core.CanvasNode{bus("shop"), openQueue("jobs"), topicPart("news"), part("fn", "aws_lambda_function", "Fn"), stream("clicks", nil), dnsPart(), tablePart("store", "Store")},
		line("to-jobs", core.EdgeTypeReadsWrites, "shop", "jobs"), line("to-news", core.EdgeTypeRoutesTo, "shop", "news"),
		arrow("to-fn", core.EdgeTypeRoutesTo, "shop", "fn", core.PurposeEvent), line("again", core.EdgeTypeRoutesTo, "shop", "jobs"),
		line("stores", core.EdgeTypeReadsWrites, "fn", "store"))
}

// Each arrow out of a bus is a rule, what the rule sends to, and what lets it in there.
func TestGenerate_ABusPassesItsEventsOn(t *testing.T) {
	doc := eventDesign()
	b := bundleFor(t, doc)
	const lets = `Effect = "Allow" Principal = { Service = "events.amazonaws.com" } `
	for address, want := range map[string]string{
		"aws_cloudwatch_event_rule.shop_jobs":   `name_prefix = "preflight-shop-jobs-" event_bus_name = aws_cloudwatch_event_bus.shop.name event_pattern = jsonencode(var.aws_cloudwatch_event_bus_shop_sqs_jobs_event_pattern)`,
		"aws_cloudwatch_event_target.shop_jobs": `event_bus_name = aws_cloudwatch_event_bus.shop.name rule = aws_cloudwatch_event_rule.shop_jobs.name arn = aws_sqs_queue.jobs.arn`,
		"aws_cloudwatch_event_target.shop_news": `event_bus_name = aws_cloudwatch_event_bus.shop.name rule = aws_cloudwatch_event_rule.shop_news.name arn = aws_sns_topic.news.arn`,
		"aws_cloudwatch_event_target.shop_fn":   `event_bus_name = aws_cloudwatch_event_bus.shop.name rule = aws_cloudwatch_event_rule.shop_fn.name arn = aws_lambda_function.fn.arn`,
		"aws_lambda_permission.shop_fn":         `action = "lambda:InvokeFunction" function_name = aws_lambda_function.fn.function_name principal = "events.amazonaws.com" source_arn = aws_cloudwatch_event_rule.shop_fn.arn`,
		"aws_sqs_queue_policy.jobs": `queue_url = aws_sqs_queue.jobs.url # A queue has one policy. What else may send to this one goes in here too. policy = jsonencode({ Version = "2012-10-17" Statement = [{ ` +
			lets + `Action = "sqs:SendMessage" Resource = aws_sqs_queue.jobs.arn Condition = { ArnEquals = { "aws:SourceArn" = aws_cloudwatch_event_rule.shop_jobs.arn } } }] })`,
		"aws_sns_topic_policy.news": `arn = aws_sns_topic.news.arn # A topic has one policy. The first part is what AWS gives every topic, and it lets this account use its own. policy = jsonencode({ Version = "2012-10-17" Statement = [{ ` +
			`Effect = "Allow" Principal = { AWS = "*" } Action = ["SNS:GetTopicAttributes", "SNS:SetTopicAttributes", "SNS:AddPermission", "SNS:RemovePermission", "SNS:DeleteTopic", "SNS:Subscribe", "SNS:ListSubscriptionsByTopic", "SNS:Publish"] ` +
			`Resource = aws_sns_topic.news.arn Condition = { StringEquals = { "AWS:SourceAccount" = aws_sns_topic.news.owner } } }, { ` + lets + `Action = "sns:Publish" Resource = aws_sns_topic.news.arn }] })`,
	} {
		if got := block(t, b, address); got != want {
			t.Errorf("%s:\n%s\nwant\n%s", address, got, want)
		}
	}
	if got := strings.Count(string(b.Files["main.tf"]), `"aws_cloudwatch_event_rule"`); got != 3 {
		t.Errorf("%d rules for arrows to three parts", got)
	}
	if want := `Shop: which events go to Jobs, as an event pattern with no quotes around it, such as {\"source\": [\"orders\"]} for the ones that orders sends, or {\"source\": [{\"exists\": true}]} for all of them.`; !strings.Contains(variables(b), want) {
		t.Errorf("the pattern is not asked for in words: %s", variables(b))
	}
	for _, id := range []string{"shop", "jobs"} {
		if got := said(b, id); got != "" {
			t.Errorf("%s still needs %q, and all of it is written", id, got)
		}
	}
	sameAnswers(t, doc, awsRegistry(t))
	sameArrows(t, doc)
	validates(t, b)
}

// The rest is said, and only the rest.
func TestGenerate_WhatABusCannotPassOnIsSaid(t *testing.T) {
	const writes = ". Preflight can write one to a queue (SQS), a topic (SNS) or a function that is in the code"
	fifo := of("orders", "aws_sqs_queue", core.NodeTypeQueueStream, map[string]string{"fifo_queue": "true"})
	doc := eventDesign()
	doc.Nodes = append(doc.Nodes, fifo)
	for name, tc := range map[string]struct {
		arrows []core.CanvasEdge
		said   string
	}{
		"to a stream too":         {append(slices.Clone(doc.Edges), line("s", core.EdgeTypeReadsWrites, "shop", "clicks")), "a rule that passes events on to Clicks" + writes},
		"to a queue with no code": {append(slices.Clone(doc.Edges), line("o", core.EdgeTypeReadsWrites, "shop", "orders")), "a rule that passes events on to Orders" + writes},
		"to nothing":              {[]core.CanvasEdge{line("d", core.EdgeTypeDependsOn, "shop", "jobs")}, "a rule that sends its events on. The drawing has no arrow out of it"},
	} {
		b := bundleFor(t, core.CanvasDocument{Nodes: doc.Nodes, Edges: tc.arrows})
		if got := said(b, "shop"); got != tc.said {
			t.Errorf("%s: %q, want %q", name, got, tc.said)
		}
		if got := strings.Contains(string(b.Files["main.tf"]), `"aws_sqs_queue_policy"`); got != (name != "to nothing") {
			t.Errorf("%s: the queue has a policy = %v", name, got)
		}
	}
}

// "When an AWS service in your account sends an event to EventBridge, it goes to your account's default event bus." A rule on another
// bus never sees it.
func TestGenerate_ABusDoesNotGetTheEventsOfAWSServicesByItself(t *testing.T) {
	const nothingOut = "a rule that sends its events on. The drawing has no arrow out of it"
	needs := func(names string) string {
		return "a rule on the default bus of the account that passes the events of " + names + " on to this bus, and a role for that rule. AWS services send their own events only to the default bus"
	}
	nodes := []core.CanvasNode{bus("shop"), bus("stock"), openQueue("jobs"), openQueue("mail"), stream("clicks", nil), bucketPart("files"), tablePart("store", "Store"), part("fn", "aws_lambda_function", "Fn"),
		of("db", "aws_db_instance", core.NodeTypeManagedDatabase, nil), of("orders", "aws_rds_cluster", core.NodeTypeManagedDatabase, nil), of("areas", "aws_service:location-service", core.NodeTypeExternalDependency, nil),
		of("flow", "aws_sfn_state_machine", core.NodeTypeCompute, nil), of("api", "aws_api_gateway_rest_api", core.NodeTypeLoadBalancer, nil)}
	out := line("out", core.EdgeTypeReadsWrites, "shop", "jobs")
	into := func(from string) core.CanvasEdge { return line("from-"+from, core.EdgeTypeReadsWrites, from, "shop") }
	for name, tc := range map[string]struct {
		arrows []core.CanvasEdge
		said   string
	}{
		"a bucket":              {[]core.CanvasEdge{into("files"), out}, needs("Files")},
		"a database":            {[]core.CanvasEdge{arrow("e", core.EdgeTypeReadsWrites, "db", "shop", core.PurposeEvent), out}, needs("Db")},
		"a database cluster":    {[]core.CanvasEdge{into("orders"), out}, needs("Orders")},
		"a part without code":   {[]core.CanvasEdge{into("areas"), out}, needs("Areas")},
		"several, one twice":    {[]core.CanvasEdge{line("a", core.EdgeTypeRoutesTo, "files", "shop"), line("b", core.EdgeTypeReadsWrites, "files", "shop"), line("c", core.EdgeTypeRoutesTo, "db", "shop"), out}, needs("Files and Db")},
		"and no arrow out":      {[]core.CanvasEdge{into("files")}, nothingOut + ". It also needs " + needs("Files")},
		"an arrow for its logs": {[]core.CanvasEdge{arrow("l", core.EdgeTypeReadsWrites, "files", "shop", core.PurposeLogOrExport), out}, ""},
		"only needs it":         {[]core.CanvasEdge{line("d", core.EdgeTypeDependsOn, "files", "shop"), out}, ""},
		// These can send to a bus by its name, or a pipe brings what they hold there.
		"code of the person":    {[]core.CanvasEdge{into("fn"), out}, ""},
		"a table":               {[]core.CanvasEdge{into("store"), out}, ""},
		"a queue":               {[]core.CanvasEdge{into("mail"), out}, ""},
		"a stream":              {[]core.CanvasEdge{into("clicks"), out}, ""},
		"a workflow and an API": {[]core.CanvasEdge{into("flow"), into("api"), out}, ""},
		"another bus":           {[]core.CanvasEdge{into("stock"), out}, ""},
	} {
		if got := said(bundleFor(t, core.CanvasDocument{Nodes: nodes, Edges: tc.arrows}), "shop"); got != tc.said {
			t.Errorf("%s: %q, want %q", name, got, tc.said)
		}
	}
}

// The list names services as a drawing does, and none that runs code of the person: such code can send to any bus.
func TestSendsToDefaultBus_NamesServicesThatSendOnlyTheirOwnEvents(t *testing.T) {
	services, err := catalogue.Load()
	if err != nil {
		t.Fatal(err)
	}
	for id, page := range generate.SendsToDefaultBus {
		service, known := services.Service(id)
		if !known || service.Record == nil {
			t.Errorf("%s: no design can name it, or nobody has reviewed it", id)
			continue
		}
		if service.Record.RunsCustomerCode.Yes {
			t.Errorf("%s runs code of the person", id)
		}
		if !strings.HasSuffix(page, ".html") {
			t.Errorf("%s has no page that says it", id)
		}
	}
}

// "If the SQS queue already has a policy, you need to copy the original policy and combine it with a new statement": two rules on
// two buses are in one policy, or the second one would put out the first.
func TestGenerate_AQueueHasOnePolicyForAllItsRules(t *testing.T) {
	long := strings.Repeat("a_very_long_name_", 5)
	doc := drawing([]core.CanvasNode{bus("shop"), bus("stock"), openQueue("aws_sqs_queue.jobs"), topicPart("aws_sns_topic.jobs"), openQueue("aws_sqs_queue." + long), dnsPart(), tablePart("store", "Store")},
		line("a", core.EdgeTypeReadsWrites, "shop", "aws_sqs_queue.jobs"), line("b", core.EdgeTypeReadsWrites, "stock", "aws_sqs_queue.jobs"),
		line("c", core.EdgeTypeReadsWrites, "stock", "aws_sns_topic.jobs"), line("d", core.EdgeTypeReadsWrites, "shop", "aws_sqs_queue."+long))
	b := bundleFor(t, doc)
	if got := strings.Count(string(b.Files["main.tf"]), `"aws_sqs_queue_policy" "jobs`); got != 1 {
		t.Errorf("the queue has %d policies", got)
	}
	if got, want := block(t, b, "aws_sqs_queue_policy.jobs"), `"aws:SourceArn" = [aws_cloudwatch_event_rule.shop_jobs.arn, aws_cloudwatch_event_rule.stock_jobs.arn]`; !strings.Contains(got, want) {
		t.Errorf("no %s in %s", want, got)
	}
	// The queue and the topic have the same name in the code, so the second rule of that name has a number, and so has its target.
	for name, arn := range map[string]string{"stock_jobs": "aws_sqs_queue.jobs.arn", "stock_jobs_2": "aws_sns_topic.jobs.arn"} {
		if got, want := block(t, b, "aws_cloudwatch_event_target."+name), "rule = aws_cloudwatch_event_rule."+name+".name arn = "+arn; !strings.Contains(got, want) {
			t.Errorf("%s: no %s in %s", name, want, got)
		}
	}
	if got := regexp.MustCompile(`name_prefix = "([^"]*)"`).FindStringSubmatch(resource(b, "aws_cloudwatch_event_rule.shop_"+long)); len(got) != 2 || len(got[1]) > 64-26 {
		t.Errorf("the start of the name of a rule is %q, and there is room for 38 characters", got)
	}
	sameAnswers(t, doc, awsRegistry(t))
	sameArrows(t, doc)
	validates(t, b)
}

// "If your Amazon SQS queue is encrypted, you must create a customer-managed KMS key": a queue that says nothing about it is
// encrypted too.
func TestGenerate_AnEncryptedQueueNeedsAKeyThatEventBridgeMayUse(t *testing.T) {
	const key = "a KMS key of your own that EventBridge may use"
	for encryption, needed := range map[string]bool{"true": true, "": true, "false": false} {
		q := queuePart("jobs", "Jobs")
		if encryption != "" {
			q.Capability["server_side_encryption"] = encryption
		}
		b := bundleFor(t, drawing([]core.CanvasNode{bus("shop"), q}, line("a", core.EdgeTypeReadsWrites, "shop", "jobs")))
		if got := said(b, "jobs"); strings.HasPrefix(got, key) != needed || !needed && got != "" {
			t.Errorf("encryption %q: still needs %q", encryption, got)
		}
		alone := bundleFor(t, drawing([]core.CanvasNode{bus("shop"), q}))
		if got := said(alone, "jobs"); got != "" {
			t.Errorf("encryption %q, and no bus sends to it: still needs %q", encryption, got)
		}
	}
}

func failing(arrows ...core.CanvasEdge) core.CanvasDocument {
	return drawing([]core.CanvasNode{openQueue("jobs"), openQueue("failed"), openQueue("other"), part("worker", "aws_lambda_function", "Worker"), dnsPart(), tablePart("store", "Store")}, arrows...)
}

// "Use a redrive policy to specify the maxReceiveCount."
func TestGenerate_AQueueForFailedMessages(t *testing.T) {
	const tries = `variable "aws_sqs_queue_jobs_max_receive_count" { type = number description = "Jobs: how many times a message is received before it moves to Failed, such as 5.`
	doc := failing(arrow("a", core.EdgeTypeReadsWrites, "jobs", "failed", core.PurposeEvent), line("again", core.EdgeTypeRoutesTo, "jobs", "failed"), line("b", core.EdgeTypeReadsWrites, "failed", "other"))
	b := bundleFor(t, doc)
	if got, want := block(t, b, "aws_sqs_queue.jobs"), `redrive_policy = jsonencode({ deadLetterTargetArn = aws_sqs_queue.failed.arn maxReceiveCount = var.aws_sqs_queue_jobs_max_receive_count })`; !strings.Contains(got, want) {
		t.Errorf("no %s in %s", want, got)
	}
	if got := variables(b); !strings.Contains(got, tries+`" }`) {
		t.Errorf("nobody is asked after how many tries: %s", got)
	}
	if len(b.Incomplete) != 0 {
		t.Errorf("still needs %+v", b.Incomplete)
	}
	sameAnswers(t, doc, awsRegistry(t))
	sameArrows(t, doc)
	validates(t, b)

	// AWS has a number for a queue that a function reads.
	doc.Edges = append(doc.Edges, line("starts", core.EdgeTypeRoutesTo, "jobs", "worker"))
	if got := variables(bundleFor(t, doc)); !strings.Contains(got, tries+` AWS recommends at least 5 for a queue that starts a function." }`) {
		t.Errorf("the question says nothing about the function: %s", got)
	}
}

func TestGenerate_AQueueWhoseFailedMessagesHaveNoOnePlace(t *testing.T) {
	const moves = "a redrive policy that moves the messages that keep failing to "
	left := of("orders", "aws_sqs_queue", core.NodeTypeQueueStream, map[string]string{"fifo_queue": "true"})
	for name, tc := range map[string]struct {
		arrows []core.CanvasEdge
		said   map[string]string
		writes int
	}{
		"two queues": {[]core.CanvasEdge{line("a", core.EdgeTypeReadsWrites, "jobs", "failed"), line("b", core.EdgeTypeReadsWrites, "jobs", "other")},
			map[string]string{"jobs": "one queue for the messages that keep failing. The drawing gives it Failed and Other, and a queue can have one"}, 0},
		"there and back": {[]core.CanvasEdge{line("a", core.EdgeTypeReadsWrites, "jobs", "failed"), line("b", core.EdgeTypeReadsWrites, "failed", "jobs"), line("c", core.EdgeTypeReadsWrites, "other", "jobs")},
			map[string]string{
				"jobs":   moves + "Failed. The drawing leads them from there back to this one, and then no queue can be made before the others",
				"failed": moves + "Jobs. The drawing leads them from there back to this one, and then no queue can be made before the others",
			}, 1},
		"a queue with no code": {[]core.CanvasEdge{line("a", core.EdgeTypeReadsWrites, "jobs", "orders")},
			map[string]string{"jobs": moves + "Orders, which is not in the code"}, 0},
		"only needs it": {[]core.CanvasEdge{line("a", core.EdgeTypeDependsOn, "jobs", "failed"), line("s", core.EdgeTypeReadsWrites, "worker", "store")}, nil, 0},
	} {
		doc := failing(tc.arrows...)
		if name == "a queue with no code" {
			doc.Nodes = append(doc.Nodes, left)
		}
		b := bundleFor(t, doc)
		for _, id := range []string{"jobs", "failed", "other"} {
			if got := said(b, id); got != tc.said[id] {
				t.Errorf("%s: %s still needs %q, want %q", name, id, got, tc.said[id])
			}
		}
		if got := strings.Count(string(b.Files["main.tf"]), "redrive_policy"); got != tc.writes {
			t.Errorf("%s: %d redrive policies, want %d", name, got, tc.writes)
		}
		if len(b.Unsupported) == 0 {
			sameAnswers(t, doc, awsRegistry(t))
			sameArrows(t, doc)
			validates(t, b)
		}
	}
}

// sameArrows exports a design and reads it back, and wants the same arrows between the same parts.
func sameArrows(t *testing.T, doc core.CanvasDocument) {
	t.Helper()
	drawn, err := ingest.IngestCanvas(doc, awsRegistry(t), 1)
	if err != nil || drawn.IR == nil {
		t.Fatalf("IngestCanvas = %+v, %v", drawn.Insufficient, err)
	}
	list := func(edges []core.Edge) (out []string) {
		for _, e := range edges {
			out = append(out, strings.Join([]string{e.ID, string(e.Type), e.From, e.To, cmp.Or(string(e.Purpose), "-")}, " "))
		}
		slices.Sort(out)
		return out
	}
	code := reingested(t, doc, awsRegistry(t), nil)
	if want, got := list(drawn.IR.Edges), list(code.IR.Edges); !slices.Equal(want, got) {
		t.Errorf("read back:\n%s\ndrawn:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
