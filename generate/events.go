package generate

import (
	"slices"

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

// queue writes what goes in and out of a queue. It hands its messages to the functions it has an arrow to: "To process Amazon SQS
// messages with Lambda, configure your queue with the appropriate settings, then create a Lambda event source mapping." (AWS Lambda
// Developer Guide, services-sqs-configure.html, fetched 2026-12-26) A server or a container asks for its messages itself.
func queue(c *structCtx, n core.CanvasNode, _ string, res *hclwrite.Body) {
	c.redrive(n, res)
	queueSenders(c, n)
	c.triggers(n, func(*hclwrite.Body) {})
}

// triggers writes an event source mapping for each function that n starts, with what more adds to it. It reports whether it wrote one.
func (c *structCtx) triggers(n core.CanvasNode, more func(*hclwrite.Body)) (written bool) {
	for _, e := range c.edges {
		if !c.startsFunction(n, e) || c.addrs[e.To] == "" {
			continue
		}
		addr, isNew := c.companionFor("aws_lambda_event_source_mapping", n.ID, e.To)
		c.by[e.ID] = addr
		if !isNew {
			continue
		}
		written = true
		m := c.companionAt(addr)
		m.SetAttributeTraversal("event_source_arn", attrRef(c.addrs[n.ID], "arn"))
		m.SetAttributeTraversal("function_name", attrRef(c.addrs[e.To], "arn"))
		more(m)
	}
	return written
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
	var parts []string
	if len(told) > 0 {
		parts = append(parts, "a stream, and a trigger that hands its changes to "+listOf(told, "and")+". The drawing does not say what the stream holds: the changed item, the item as it was, or both")
	}
	if on := c.passedOn(n); on != "" {
		parts = append(parts, on)
	}
	return sentences(parts)
}

// passedOn names the parts that a table or a stream is drawn to send its records to and that never ask for them. For each of these
// somebody has to turn that on in AWS (providers/aws/services/dynamodb.yaml and kinesis_data_streams.yaml). A delivery that reads a
// stream asks for the records itself.
func (c *structCtx) passedOn(n core.CanvasNode) string {
	var to []string
	for _, id := range c.sendsTo(n) {
		switch t := c.nodes[id]; {
		case c.addrs[id] == "" || t.ServiceID == deliveryService && n.ServiceID == streamService:
		case t.Type == core.NodeTypeQueueStream, t.ServiceID == bucketService:
			to = append(to, id)
		}
	}
	if len(to) == 0 {
		return ""
	}
	return "what passes its records on to " + c.names(to) + ". AWS does that only after it is set up, and the code does not do that"
}

// failedQueues are the queues that a queue is drawn to pass its failing messages to. A queue passes messages to another one in no
// other way of its own (providers/aws/services/sqs.yaml).
func (c *structCtx) failedQueues(id string) []string {
	return slices.DeleteFunc(c.sendsTo(c.nodes[id]), func(to string) bool { return c.nodes[to].ServiceID != queueService })
}

// roundTrip reports whether the failing messages of a queue come back to it, when each queue on the way has one for them. No code
// can make that: each queue would have to be there before the other.
func (c *structCtx) roundTrip(id string) bool {
	seen := map[string]bool{}
	for next := c.failedQueues(id); len(next) == 1 && !seen[next[0]]; next = c.failedQueues(next[0]) {
		if next[0] == id {
			return true
		}
		seen[next[0]] = true
	}
	return false
}

// redrive moves the messages that keep failing to the queue that is drawn for them. "Use a redrive policy to specify the
// maxReceiveCount. The maxReceiveCount is the number of times a consumer can receive a message from a source queue before it is
// moved to a dead-letter queue." (Amazon SQS Developer Guide, sqs-dead-letter-queues.html, fetched 2026-12-26) That number is not in
// a drawing, so it is asked for.
//
// "The dead-letter queue of a FIFO queue must also be a FIFO queue. Similarly, the dead-letter queue of a standard queue must also be
// a standard queue." (Amazon SQS API Reference, SetQueueAttributes, fetched 2026-12-27) Every queue in the code is a standard one: a
// drawing that says fifo_queue is a queue that Preflight does not write.
func (c *structCtx) redrive(n core.CanvasNode, res *hclwrite.Body) {
	owner, to := c.addrs[n.ID], c.failedQueues(n.ID)
	if len(to) != 1 || c.addrs[to[0]] == "" || c.roundTrip(n.ID) {
		return
	}
	tries := varName(owner, "max_receive_count")
	res.SetAttributeRaw("redrive_policy", hclwrite.TokensForFunctionCall("jsonencode", object(
		field("deadLetterTargetArn", tokensOf(c.addrs[to[0]], "arn")), field("maxReceiveCount", hclwrite.TokensForTraversal(varRef(tries))),
	)))
	says := owner + ": how many times a message is received before it moves to " + c.name(to[0]) + ", such as 5."
	if slices.ContainsFunc(c.edges, func(e core.CanvasEdge) bool { return c.startsFunction(n, e) && c.addrs[e.To] != "" }) {
		// "We recommend setting the maxReceiveCount on your source queue's redrive policy to at least 5. This gives Lambda a few chances
		// to retry before sending failed messages directly to the dead-letter queue." (AWS Lambda Developer Guide,
		// services-sqs-configure.html, fetched 2026-12-27)
		says += " AWS recommends at least 5 for a queue that starts a function."
	}
	c.declare(tries, "number", says)
	c.saidBy(owner, func(e core.CanvasEdge) bool { return e.From == n.ID && e.To == to[0] && carriesData(e.Type) })
}

// failedMessages says what redrive could not write.
func failedMessages(c *structCtx, n core.CanvasNode) string {
	const moves = "a redrive policy that moves the messages that keep failing to "
	switch to := c.failedQueues(n.ID); {
	case len(to) == 0:
		return ""
	case len(to) > 1:
		// A redrive policy has one deadLetterTargetArn: "The Amazon Resource Name (ARN) of the dead-letter queue to which Amazon SQS
		// moves messages after the value of maxReceiveCount is exceeded." (SetQueueAttributes, fetched 2026-12-27)
		return "one queue for the messages that keep failing. The drawing gives it " + c.names(to) + ", and a queue can have one"
	case c.addrs[to[0]] == "":
		return moves + c.names(to) + ", which is not in the code"
	case c.roundTrip(n.ID):
		return moves + c.names(to) + ". The drawing leads them from there back to this one, and then no queue can be made before the others"
	}
	return ""
}
