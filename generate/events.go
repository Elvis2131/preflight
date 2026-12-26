package generate

import (
	"github.com/hashicorp/hcl/v2/hclwrite"

	"preflight/core"
)

const (
	functionService = "aws_lambda_function"
	queueService    = "aws_sqs_queue"
)

// startsFunction reports whether an arrow out of n says that what is in n starts a function. An arrow that says nothing about
// its purpose does, out of a queue: a function that is drawn to get what stands in one gets it no other way.
func (c *structCtx) startsFunction(n core.CanvasNode, e core.CanvasEdge) bool {
	return e.From == n.ID && carriesData(e.Type) && c.nodes[e.To].ServiceID == functionService &&
		(e.Purpose == core.PurposeEvent || e.Purpose == "" && n.Type == core.NodeTypeQueueStream)
}

// queueTriggers hands the messages of a queue to the functions it has an arrow to. "To process Amazon SQS messages with Lambda,
// configure your queue with the appropriate settings, then create a Lambda event source mapping." (AWS Lambda Developer Guide,
// services-sqs-configure.html, fetched 2026-12-26) A server or a container asks for its messages itself.
func queueTriggers(c *structCtx, n core.CanvasNode, _ string, _ *hclwrite.Body) {
	for _, e := range c.edges {
		if !c.startsFunction(n, e) || c.addrs[e.To] == "" {
			continue
		}
		addr, isNew := c.companionFor("aws_lambda_event_source_mapping", n.ID, e.To)
		if !isNew {
			continue
		}
		m := c.companionAt(addr)
		m.SetAttributeTraversal("event_source_arn", attrRef(c.addrs[n.ID], "arn"))
		m.SetAttributeTraversal("function_name", attrRef(c.addrs[e.To], "arn"))
	}
}

// tableEvents says which functions a table is drawn to start. "If you enable DynamoDB Streams on a table, you can associate the
// stream Amazon Resource Name (ARN) with an AWS Lambda function that you write." (Amazon DynamoDB Developer Guide,
// Streams.Lambda.html, fetched 2026-12-26) What a stream holds is a choice that is not in a drawing, so it is not written.
func tableEvents(c *structCtx, n core.CanvasNode) string {
	var told []string
	for _, e := range c.edges {
		if c.startsFunction(n, e) && !contains(told, c.name(e.To)) {
			told = append(told, c.name(e.To))
		}
	}
	if len(told) == 0 {
		return ""
	}
	return "a stream, and a trigger that hands its changes to " + listOf(told, "and") + ". The drawing does not say what the stream holds: the changed item, the item as it was, or both"
}
