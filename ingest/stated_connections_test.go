package ingest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	awsprovider "preflight/providers/aws"
)

const integrationParts = `
resource "aws_dynamodb_table" "orders" { name = "orders" }
resource "aws_sqs_queue" "jobs" { name = "jobs" }
resource "aws_lambda_function" "worker" { function_name = "worker" }
resource "aws_lambda_alias" "live" {
  name             = "live"
  function_name    = aws_lambda_function.worker.function_name
  function_version = "1"
}
resource "aws_sns_topic" "news" { name = "news" }
resource "aws_s3_bucket" "files" { bucket = "files" }
resource "aws_db_instance" "db" {
  engine    = "mysql"
  multi_az  = true
}
resource "aws_lb" "public" { load_balancer_type = "application" }
resource "aws_kinesis_stream" "clicks" { name = "clicks" }
resource "aws_kinesis_stream_consumer" "fast" {
  name       = "fast"
  stream_arn = aws_kinesis_stream.clicks.arn
}
`

func ingestIntegrations(t *testing.T, hcl string) Result {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(integrationParts+hcl), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	res, err := Ingest(dir, reg, 1)
	if err != nil || res.IR == nil {
		t.Fatalf("%v %+v", err, res.Insufficient)
	}
	return res
}

func statedLines(cs []core.StatedConnection) []string {
	var out []string
	for _, c := range cs {
		service := func(e core.StatedEnd) string {
			if e.Service == nil {
				return "?"
			}
			return e.Service.ID
		}
		line := fmt.Sprintf("%s: %s (%s) -> %s (%s) %s", c.ID, c.From.Name, service(c.From), c.To.Name, service(c.To), c.Purpose)
		if c.Problem != "" {
			line += " ! " + c.Problem
		}
		out = append(out, line)
	}
	return out
}

func TestStatedConnections(t *testing.T) {
	for name, c := range map[string]struct {
		hcl  string
		want []string
	}{
		"event source mapping": {`
resource "aws_lambda_event_source_mapping" "m" {
  event_source_arn = aws_sqs_queue.jobs.arn
  function_name    = aws_lambda_function.worker.arn
}`, []string{"aws_lambda_event_source_mapping.m: aws_sqs_queue.jobs (aws_sqs_queue) -> aws_lambda_function.worker (aws_lambda_function) event"}},
		"through an alias and a stream consumer": {`
resource "aws_lambda_event_source_mapping" "m" {
  event_source_arn = aws_kinesis_stream_consumer.fast.arn
  function_name    = aws_lambda_alias.live.arn
}`, []string{"aws_lambda_event_source_mapping.m: aws_kinesis_stream.clicks (aws_kinesis_stream) -> aws_lambda_function.worker (aws_lambda_function) event"}},
		"an end that is a variable": {`
resource "aws_lambda_event_source_mapping" "m" {
  event_source_arn = var.queue
  function_name    = aws_lambda_function.worker.arn
}`, []string{"aws_lambda_event_source_mapping.m: aws_lambda_event_source_mapping.m.event_source_arn (?) -> aws_lambda_function.worker (aws_lambda_function) event ! event_source_arn: its value is not a static reference (a variable, function or expression)"}},
		"an end outside the bundle": {`
resource "aws_lambda_event_source_mapping" "m" {
  event_source_arn = "arn:aws:sqs:eu-west-1:111122223333:other"
  function_name    = aws_lambda_function.missing.arn
}`, []string{"aws_lambda_event_source_mapping.m: aws_lambda_event_source_mapping.m.event_source_arn (?) -> aws_lambda_function.missing (aws_lambda_function) event ! event_source_arn: it names something outside this bundle (a literal value, not a reference to a resource in it)"}},
		"a self-managed source": {`
resource "aws_lambda_event_source_mapping" "m" {
  function_name = aws_lambda_function.worker.arn
}`, []string{"aws_lambda_event_source_mapping.m: aws_lambda_event_source_mapping.m.event_source_arn (?) -> aws_lambda_function.worker (aws_lambda_function) event ! event_source_arn: it is not declared"}},
		"topic subscriptions": {`
resource "aws_sns_topic_subscription" "queue" {
  topic_arn = aws_sns_topic.news.arn
  protocol  = "sqs"
  endpoint  = aws_sqs_queue.jobs.arn
}
resource "aws_sns_topic_subscription" "mail" {
  topic_arn = aws_sns_topic.news.arn
  protocol  = "email"
  endpoint  = "ops@example.com"
}
resource "aws_sns_topic_subscription" "unsure" {
  topic_arn = aws_sns_topic.news.arn
  protocol  = var.protocol
  endpoint  = aws_sqs_queue.jobs.arn
}`, []string{
			"aws_sns_topic_subscription.queue: aws_sns_topic.news (aws_sns_topic) -> aws_sqs_queue.jobs (aws_sqs_queue) event",
			"aws_sns_topic_subscription.unsure: aws_sns_topic.news (aws_sns_topic) -> aws_sqs_queue.jobs (aws_sqs_queue) event ! protocol: its value is not a static value (a variable, function or expression)"}},
		"bucket notifications": {`
resource "aws_s3_bucket_notification" "n" {
  bucket      = aws_s3_bucket.files.id
  eventbridge = true
  lambda_function {
    lambda_function_arn = aws_lambda_function.worker.arn
    events              = ["s3:ObjectCreated:*"]
  }
  queue {
    queue_arn = aws_sqs_queue.jobs.arn
    events    = ["s3:ObjectCreated:*"]
  }
  queue {
    queue_arn = var.other
    events    = ["s3:ObjectCreated:*"]
  }
  dynamic "topic" {
    for_each = var.topics
    content {
      topic_arn = topic.value
      events    = ["s3:ObjectCreated:*"]
    }
  }
}`, []string{
			"aws_s3_bucket_notification.n.eventbridge: aws_s3_bucket.files (aws_s3_bucket) -> Amazon EventBridge (aws_cloudwatch_event_bus) event",
			"aws_s3_bucket_notification.n.lambda_function[0]: aws_s3_bucket.files (aws_s3_bucket) -> aws_lambda_function.worker (aws_lambda_function) event",
			"aws_s3_bucket_notification.n.queue[0]: aws_s3_bucket.files (aws_s3_bucket) -> aws_sqs_queue.jobs (aws_sqs_queue) event",
			"aws_s3_bucket_notification.n.queue[1]: aws_s3_bucket.files (aws_s3_bucket) -> aws_s3_bucket_notification.n.queue.queue_arn (?) event ! queue.queue_arn: its value is not a static reference (a variable, function or expression)",
			"aws_s3_bucket_notification.n.topic[generated]: aws_s3_bucket.files (aws_s3_bucket) -> aws_s3_bucket_notification.n.topic.topic_arn (?) event ! topic.topic_arn: a dynamic block generates it, which ingest cannot expand"}},
		"event bus targets": {`
resource "aws_cloudwatch_event_bus" "shop" { name = "shop" }
resource "aws_cloudwatch_event_target" "own" {
  event_bus_name = aws_cloudwatch_event_bus.shop.name
  rule           = "r"
  arn            = aws_sqs_queue.jobs.arn
}
resource "aws_cloudwatch_event_target" "standard" {
  rule = "r"
  arn  = aws_lambda_function.worker.arn
}
resource "aws_cloudwatch_event_target" "named" {
  event_bus_name = "default"
  rule           = "r"
  arn            = aws_lambda_function.worker.arn
}
resource "aws_cloudwatch_event_rule" "orders" {
  event_bus_name = aws_cloudwatch_event_bus.shop.name
  event_pattern  = jsonencode({ source = ["orders"] })
}
resource "aws_cloudwatch_event_target" "of_a_rule" {
  event_bus_name = aws_cloudwatch_event_rule.orders.event_bus_name
  rule           = aws_cloudwatch_event_rule.orders.name
  arn            = aws_sns_topic.news.arn
}
resource "aws_cloudwatch_event_rule" "nightly" { schedule_expression = "rate(1 day)" }
resource "aws_cloudwatch_event_target" "of_a_standard_rule" {
  event_bus_name = aws_cloudwatch_event_rule.nightly.event_bus_name
  rule           = aws_cloudwatch_event_rule.nightly.name
  arn            = aws_sns_topic.news.arn
}`, []string{
			"aws_cloudwatch_event_target.named: the default event bus (aws_cloudwatch_event_bus) -> aws_lambda_function.worker (aws_lambda_function) event",
			"aws_cloudwatch_event_target.of_a_rule: aws_cloudwatch_event_bus.shop (aws_cloudwatch_event_bus) -> aws_sns_topic.news (aws_sns_topic) event",
			"aws_cloudwatch_event_target.of_a_standard_rule: the default event bus (aws_cloudwatch_event_bus) -> aws_sns_topic.news (aws_sns_topic) event",
			"aws_cloudwatch_event_target.own: aws_cloudwatch_event_bus.shop (aws_cloudwatch_event_bus) -> aws_sqs_queue.jobs (aws_sqs_queue) event",
			"aws_cloudwatch_event_target.standard: the default event bus (aws_cloudwatch_event_bus) -> aws_lambda_function.worker (aws_lambda_function) event"}},
		"pipes": {`
resource "aws_pipes_pipe" "p" {
  source     = aws_sqs_queue.jobs.arn
  enrichment = aws_lambda_function.worker.arn
  target     = aws_sns_topic.news.arn
}
resource "aws_pipes_pipe" "plain" {
  source = aws_dynamodb_table.orders.stream_arn
  target = aws_sqs_queue.jobs.arn
}`, []string{
			"aws_pipes_pipe.p.enrichment: aws_pipes_pipe.p (aws_cloudwatch_event_bus) -> aws_lambda_function.worker (aws_lambda_function) request",
			"aws_pipes_pipe.p.source: aws_sqs_queue.jobs (aws_sqs_queue) -> aws_pipes_pipe.p (aws_cloudwatch_event_bus) event",
			"aws_pipes_pipe.p.target: aws_pipes_pipe.p (aws_cloudwatch_event_bus) -> aws_sns_topic.news (aws_sns_topic) event",
			"aws_pipes_pipe.plain.source: aws_dynamodb_table.orders (aws_dynamodb_table) -> aws_pipes_pipe.plain (aws_cloudwatch_event_bus) event",
			"aws_pipes_pipe.plain.target: aws_pipes_pipe.plain (aws_cloudwatch_event_bus) -> aws_sqs_queue.jobs (aws_sqs_queue) event"}},
		// The target group's own type and the listener decide whether an attachment becomes an arrow. These do not.
		"load balancer targets that give no arrow": {`
resource "aws_lb_target_group" "g" { target_type = "lambda" }
resource "aws_lb_listener" "l" {
  load_balancer_arn = aws_lb.public.arn
  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.g.arn
  }
}
resource "aws_lb_target_group" "lonely" {}
resource "aws_lb_target_group_attachment" "alias" {
  target_group_arn = aws_lb_target_group.g.arn
  target_id        = aws_lambda_alias.live.arn
}
resource "aws_lb_target_group_attachment" "address" {
  target_group_arn = aws_lb_target_group.g.arn
  target_id        = "10.0.0.5"
}
resource "aws_lb_target_group_attachment" "kind" {
  target_group_arn = aws_lb_target_group.g.arn
  target_id        = aws_sqs_queue.jobs.arn
}
resource "aws_lb_target_group_attachment" "no_listener" {
  target_group_arn = aws_lb_target_group.lonely.arn
  target_id        = aws_instance.missing.id
}`, []string{
			"aws_lb_target_group_attachment.address: aws_lb.public (aws_lb) -> aws_lb_target_group_attachment.address.target_id (?)  ! target_id: it names no component of this design (an IP address, a variable or an expression)",
			"aws_lb_target_group_attachment.alias: aws_lb.public (aws_lb) -> aws_lambda_function.worker (aws_lambda_function) ",
			`aws_lb_target_group_attachment.kind: aws_lb.public (aws_lb) -> aws_sqs_queue.jobs (aws_sqs_queue)  ! target_id: aws_lb_target_group.g takes targets of type "lambda", and aws_sqs_queue.jobs is not known to be one`,
			"aws_lb_target_group_attachment.no_listener: aws_lb_target_group_attachment.no_listener.target_group_arn (?) -> aws_instance.missing (aws_instance)  ! target_id: aws_instance.missing is not in this bundle"}},
		// A policy that refers to a queue of the bundle is an arrow. One that is empty moves nothing.
		"queues for failed messages": {`
resource "aws_sqs_queue" "read" {
  redrive_policy = jsonencode({ deadLetterTargetArn = aws_sqs_queue.jobs.arn, maxReceiveCount = var.tries })
}
resource "aws_sqs_queue" "missing" {
  redrive_policy = jsonencode({ deadLetterTargetArn = aws_sqs_queue.elsewhere.arn, maxReceiveCount = 5 })
}
resource "aws_sqs_queue" "none" { redrive_policy = null }
resource "aws_sqs_queue" "empty" { redrive_policy = "" }
resource "aws_sqs_queue" "no_target" { redrive_policy = jsonencode({}) }
resource "aws_sqs_queue" "from_local" {
  redrive_policy = jsonencode({ deadLetterTargetArn = local.dlq, maxReceiveCount = aws_ssm_parameter.tries.value })
}
resource "aws_sqs_queue" "by_arn" {
  redrive_policy = jsonencode({ deadLetterTargetArn = "arn:aws:sqs:eu-west-1:111122223333:dlq", maxReceiveCount = 5 })
}
resource "aws_sqs_queue" "fetched" {
  redrive_policy = jsonencode({ deadLetterTargetArn = data.aws_sqs_queue.dlq.arn, maxReceiveCount = 5 })
}
resource "aws_sqs_queue" "whole" { redrive_policy = var.policy }`, []string{
			"aws_sqs_queue.by_arn.redrive_policy: aws_sqs_queue.by_arn (aws_sqs_queue) -> aws_sqs_queue.by_arn.redrive_policy (?) event ! redrive_policy: it does not refer directly to a queue in these files, so which queue gets the messages that keep failing is not known",
			"aws_sqs_queue.fetched.redrive_policy: aws_sqs_queue.fetched (aws_sqs_queue) -> aws_sqs_queue.fetched.redrive_policy (?) event ! redrive_policy: it does not refer directly to a queue in these files, so which queue gets the messages that keep failing is not known",
			"aws_sqs_queue.from_local.redrive_policy: aws_sqs_queue.from_local (aws_sqs_queue) -> aws_sqs_queue.from_local.redrive_policy (?) event ! redrive_policy: it does not refer directly to a queue in these files, so which queue gets the messages that keep failing is not known",
			"aws_sqs_queue.missing.redrive_policy: aws_sqs_queue.missing (aws_sqs_queue) -> aws_sqs_queue.missing.redrive_policy (?) event ! redrive_policy: it does not refer directly to a queue in these files, so which queue gets the messages that keep failing is not known",
			"aws_sqs_queue.whole.redrive_policy: aws_sqs_queue.whole (aws_sqs_queue) -> aws_sqs_queue.whole.redrive_policy (?) event ! redrive_policy: it does not refer directly to a queue in these files, so which queue gets the messages that keep failing is not known"}},
		"nothing that joins services": {"", nil},
	} {
		t.Run(name, func(t *testing.T) {
			if got := statedLines(ingestIntegrations(t, c.hcl).StatedConnections); !slices.Equal(got, c.want) {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"))
			}
		})
	}
}

// Two aliases that name each other must not hang the reader.
func TestStatedConnections_StandInsThatGoRound(t *testing.T) {
	res := ingestIntegrations(t, `
resource "aws_lambda_alias" "a" { function_name = aws_lambda_alias.b.function_name }
resource "aws_lambda_alias" "b" { function_name = aws_lambda_alias.a.function_name }
resource "aws_lambda_event_source_mapping" "m" {
  event_source_arn = aws_sqs_queue.jobs.arn
  function_name    = aws_lambda_alias.a.arn
}`)
	if len(res.StatedConnections) != 1 || res.StatedConnections[0].To.Service.ID != "aws_lambda_alias" {
		t.Errorf("%v", statedLines(res.StatedConnections))
	}
}

// They are checked and nothing else: the design, and so every simulation of it, is the same without them.
func TestStatedConnections_AreNoPartOfTheDesign(t *testing.T) {
	joined := `
resource "aws_lambda_event_source_mapping" "m" {
  event_source_arn = aws_sqs_queue.jobs.arn
  function_name    = aws_lambda_function.worker.arn
}
resource "aws_cloudwatch_event_target" "t" {
  rule = "r"
  arn  = aws_sqs_queue.jobs.arn
}`
	with, without := ingestIntegrations(t, joined), ingestIntegrations(t, "")
	for _, res := range []*Result{&with, &without} {
		for i := range res.IR.Nodes {
			res.IR.Nodes[i].Provenance = core.Provenance{} // the two temporary folders
			res.IR.Nodes[i].Service.Provenance = core.Provenance{}
			res.IR.Nodes[i].Service.Settings = nil
		}
		res.IR.VersionHash = ""
	}
	a, _ := json.Marshal(with.IR.Nodes)
	b, _ := json.Marshal(without.IR.Nodes)
	if string(a) != string(b) || len(with.IR.Edges) != len(without.IR.Edges) {
		t.Errorf("the joining resources changed the design:\n%s\n%s", a, b)
	}
	for _, o := range with.OutOfVocabulary {
		if o.ResourceType == "aws_lambda_event_source_mapping" || o.ResourceType == "aws_cloudwatch_event_target" {
			t.Errorf("%s is read, so it is not outside the vocabulary", o.ResourceType)
		}
	}
	if len(with.EdgeOnlyResources) != 2 || !with.EdgeOnlyResources[0].Produced {
		t.Errorf("%+v", with.EdgeOnlyResources)
	}
}

// A generated bundle's nodes go by their canvas names; the ends follow them.
func TestStatedConnections_FollowTheNamesOfAGeneratedBundle(t *testing.T) {
	res := ingestIntegrations(t, `
locals {
  preflight = {
    schema = "preflight-bundle/1"
    nodes = {
      "aws_sqs_queue.jobs" = { id = "canvas-queue" }
    }
    edges = []
  }
}
resource "aws_lambda_event_source_mapping" "m" {
  event_source_arn = aws_sqs_queue.jobs.arn
  function_name    = aws_lambda_function.worker.arn
}`)
	if len(res.StatedConnections) != 1 || res.StatedConnections[0].From.Name != "canvas-queue" {
		t.Errorf("%v", statedLines(res.StatedConnections))
	}
}

// A resource that mentions one of the joining resources must not get an arrow to something that is no node.
func TestStatedConnections_AreNeverTheEndOfAnArrow(t *testing.T) {
	res := ingestIntegrations(t, `
resource "aws_lambda_event_source_mapping" "m" {
  event_source_arn = aws_sqs_queue.jobs.arn
  function_name    = aws_lambda_function.worker.arn
}
resource "aws_lambda_function" "watcher" {
  function_name = "watcher"
  description   = aws_lambda_event_source_mapping.m.uuid
}`)
	for _, e := range res.IR.Edges {
		if strings.Contains(e.To, "event_source_mapping") {
			t.Errorf("arrow to %s", e.To)
		}
	}
}
