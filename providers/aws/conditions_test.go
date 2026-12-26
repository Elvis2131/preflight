package aws

import (
	"slices"
	"strings"
	"testing"

	"preflight/core"
)

// One feature often covers several services: an event source mapping reads queues, tables and streams. The answer to one
// arrow lists what that arrow needs, and nothing about the other services.
func TestCheckConnection_ConditionsFitThePair(t *testing.T) {
	catalogue := core.NewServiceCatalogue(loadServices(t).Services)
	const mapping, role = "Create an event source mapping for the function.", "The function's execution role must allow reading from the source."
	const separateTask = "It does not reach a service that is already running."
	cases := []struct {
		from, to string
		purpose  core.ConnectionPurpose
		has, not []string
	}{
		{"aws_sqs_queue", "aws_lambda_function", "", []string{mapping, role}, []string{"stream", "DynamoDB", "DocumentDB"}},
		{"aws_kinesis_stream", "aws_lambda_function", "", []string{mapping, role}, []string{"Turn on", "DynamoDB", "DocumentDB"}},
		{"aws_dynamodb_table", "aws_lambda_function", "", []string{mapping, role, "Turn on the table's stream."}, []string{"cluster", "DocumentDB"}},
		{"aws_docdb_cluster", "aws_lambda_function", "", []string{mapping, role, "Turn on the cluster's change stream."}, []string{"table", "DynamoDB"}},
		{"aws_cloudwatch_event_bus", "aws_sqs_queue", core.PurposeEvent, nil, []string{"ECS", "SNS", "Lambda", separateTask}},
		{"aws_cloudwatch_event_bus", "aws_ecs_service", core.PurposeEvent, []string{separateTask}, []string{"SNS", "Lambda"}},
		{"aws_s3_bucket", "aws_lambda_function", core.PurposeEvent, nil, []string{"FIFO"}},
		{"aws_s3_bucket", "aws_sqs_queue", core.PurposeEvent, []string{"The queue must be a standard one, not FIFO."}, []string{"topic"}},
		{"aws_api_gateway_rest_api", "aws_dynamodb_table", "", []string{"An HTTP API can call only a few services, and not this one."}, []string{"SQS", "EventBridge"}},
		{"aws_api_gateway_rest_api", "aws_sqs_queue", "", nil, []string{"HTTP API", "Kinesis"}},
		{"aws_sns_topic", "aws_lambda_function", "", []string{"The topic must be a standard one."}, nil},
		{"aws_sns_topic", "aws_sqs_queue", "", nil, []string{"FIFO"}},
	}
	for _, c := range cases {
		check := core.CheckConnection(catalogue, core.ConnectionQuestion{Edge: core.EdgeTypeRoutesTo, Purpose: string(c.purpose),
			Source: core.ConnectionEnd{ServiceID: c.from}, Target: core.ConnectionEnd{ServiceID: c.to}})
		var all []string
		for _, w := range check.Ways {
			all = append(all, w.Conditions...)
		}
		text := strings.Join(all, " ")
		if check.Verdict != core.ConnectionPossible {
			t.Errorf("%s to %s is %s", c.from, c.to, check.Verdict)
		}
		for _, want := range c.has {
			if !slices.ContainsFunc(all, func(s string) bool { return strings.Contains(s, want) }) {
				t.Errorf("%s to %s does not say %q: %q", c.from, c.to, want, all)
			}
		}
		for _, other := range c.not {
			if strings.Contains(text, other) {
				t.Errorf("%s to %s says something about %q, which is not about this pair: %q", c.from, c.to, other, all)
			}
		}
	}
}
