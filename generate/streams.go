package generate

import (
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
)

const (
	streamService   = "aws_kinesis_stream"
	deliveryService = "aws_kinesis_firehose_delivery_stream"
	bucketService   = "aws_s3_bucket"
)

// dataStream writes how a Kinesis stream encrypts, and hands its records to the functions it has an arrow to. The key is the one
// AWS keeps for that: "Master key owned by Kinesis Data Streams: alias/aws/kinesis" (Kinesis Data Streams API Reference,
// StartStreamEncryption, fetched 2026-12-26). A server, a container or Flink reads the stream itself.
func dataStream(c *structCtx, n core.CanvasNode, _ string, res *hclwrite.Body) {
	kind := map[string]string{"true": "KMS", "false": "NONE"}[n.Capability[bucketEncryption]]
	switch {
	case kind != "":
		res.SetAttributeValue("encryption_type", cty.StringVal(kind))
		if kind == "KMS" {
			res.SetAttributeValue("kms_key_id", cty.StringVal("alias/aws/kinesis"))
		}
		c.wrote[n.ID] = map[string]map[string]string{bucketEncryption: {"encryption_type": kind}}
	case !blank(n.Capability[bucketEncryption]):
		c.notInCode(n, "Its encryption, "+n.Capability[bucketEncryption]+" in the drawing, is not in the code. Preflight can write that it is on or off")
	}

	// "StartingPosition: The position in a stream from which to start reading. Required for Amazon Kinesis and Amazon DynamoDB
	// Stream event sources." (AWS Lambda API Reference, CreateEventSourceMapping, fetched 2026-12-26)
	start := varName(c.addrs[n.ID], "starting_position")
	written := c.triggers(n, func(m *hclwrite.Body) { m.SetAttributeTraversal("starting_position", varRef(start)) })
	if written {
		c.declare(start, "string", c.addrs[n.ID]+": starting_position"+notStated)
	}
}

// deliversTo is where a delivery takes its records. A function is not one of those: "Amazon Data Firehose can invoke your Lambda
// function to transform incoming source data and deliver the transformed data to destinations." (Amazon Data Firehose Developer
// Guide, data-transformation.html, fetched 2026-12-27)
func (c *structCtx) deliversTo(n core.CanvasNode) (destinations, functions []string) {
	for _, id := range c.sendsTo(n) {
		if c.nodes[id].ServiceID == functionService {
			functions = append(functions, id)
		} else {
			destinations = append(destinations, id)
		}
	}
	return destinations, functions
}

// writersOf lists what has an arrow to a delivery that carries data: the streams it is drawn to read, and the rest.
func (c *structCtx) writersOf(id string) (streams, others []string) {
	for _, e := range c.edges {
		switch {
		case e.To != id || !carriesData(e.Type):
		case c.nodes[e.From].ServiceID != streamService:
			if !contains(others, e.From) {
				others = append(others, e.From)
			}
		case !contains(streams, e.From):
			streams = append(streams, e.From)
		}
	}
	return streams, others
}

// readsOnly is the stream that a delivery takes its records from, or "" when it takes them from who sends them. "When you configure
// a Kinesis data stream as the source of a Firehose stream, the Amazon Data Firehose PutRecord and PutRecordBatch operations are
// disabled." (Amazon Data Firehose Developer Guide, writing-with-kinesis-streams.html, fetched 2026-12-27)
func (c *structCtx) readsOnly(id string) string {
	if c.nodes[id].ServiceID != deliveryService {
		return ""
	}
	if streams, _ := c.writersOf(id); len(streams) == 1 && c.canWrite(streams[0]) {
		return streams[0]
	}
	return ""
}

// deliversElsewhere says why a delivery cannot be written. "You can specify only one destination." (Amazon Data Firehose API
// Reference, CreateDeliveryStream, fetched 2026-12-26) Each kind of destination has settings of its own, and only a bucket needs
// nothing that a drawing leaves out.
func deliversElsewhere(c *structCtx, n core.CanvasNode) string {
	to, _ := c.deliversTo(n)
	switch {
	case len(to) == 0:
		return "nothing in the drawing says where it delivers to, and AWS makes none without that"
	case len(to) > 1:
		return "the drawing has it deliver to " + c.names(to) + ", and AWS lets it deliver to one"
	case c.nodes[to[0]].ServiceID != bucketService:
		return "Preflight can write a delivery to a bucket (S3), and not yet one to " + c.name(to[0])
	case !c.canWrite(to[0]):
		return "the drawing has it deliver to " + c.name(to[0]) + ", which is not in the code"
	}
	return ""
}

// delivery writes the bucket a Firehose delivers to, and the stream it reads.
func delivery(c *structCtx, n core.CanvasNode, _ string, res *hclwrite.Body) {
	owner, role := c.addrs[n.ID], c.roleFor(n, "role_arn")
	res.SetAttributeValue("destination", cty.StringVal("extended_s3"))
	streams, others := c.writersOf(n.ID)
	source := c.readsOnly(n.ID)
	switch {
	case len(streams) > 1:
		c.stillNeeds(n, "one stream to read. The drawing has it read "+c.names(streams)+", and it reads one")
	case source != "":
		from := res.AppendNewBlock("kinesis_source_configuration", nil).Body()
		from.SetAttributeTraversal("kinesis_stream_arn", attrRef(c.addrs[source], "arn"))
		from.SetAttributeTraversal("role_arn", role)
		if len(others) > 0 {
			c.stillNeeds(n, "one place its records come from. It reads "+c.name(source)+", and then AWS lets nobody send to it. The drawing also has "+c.names(others)+" do that. Have them write to "+c.name(source)+" instead")
		}
	}
	to, functions := c.deliversTo(n)
	bucket := res.AppendNewBlock("extended_s3_configuration", nil).Body()
	bucket.SetAttributeTraversal("bucket_arn", attrRef(c.addrs[to[0]], "arn"))
	bucket.SetAttributeTraversal("role_arn", role)
	c.saidBy(owner, func(e core.CanvasEdge) bool {
		return carriesData(e.Type) && (e.From == n.ID && e.To == to[0] || e.From == source && e.To == n.ID)
	})
	if len(functions) > 0 {
		c.stillNeeds(n, "the step that hands its records to "+c.names(functions)+" before it delivers them")
	}
}

func flink(c *structCtx, n core.CanvasNode, _ string, res *hclwrite.Body) {
	res.SetAttributeTraversal("service_execution_role", c.roleFor(n, "service_execution_role"))
}

// flinkNeeds: an application is made without its program, and then does not run. AWS takes its place in a network as a part of
// the same settings as the program (Terraform AWS provider, aws_kinesisanalyticsv2_application, application_configuration, where
// application_code_configuration is required).
func flinkNeeds(c *structCtx, n core.CanvasNode) string {
	const program = "its program. The drawing does not have the code that it runs, so AWS makes it and does not start it"
	if subnets := c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet"); len(subnets) > 0 {
		return program + ". Its place in " + c.names(subnets) + " goes in together with the program"
	}
	return program
}
