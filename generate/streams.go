package generate

import (
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
)

const (
	streamService = "aws_kinesis_stream"
	bucketService = "aws_s3_bucket"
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

// deliversElsewhere says why a delivery cannot be written. "You can specify only one destination." (Amazon Data Firehose API
// Reference, CreateDeliveryStream, fetched 2026-12-26) Each kind of destination has settings of its own, and only a bucket needs
// nothing that a drawing leaves out.
func deliversElsewhere(c *structCtx, n core.CanvasNode) string {
	to := c.sendsTo(n)
	switch {
	case len(to) == 0:
		return "nothing in the drawing says where it delivers to, and AWS makes none without that"
	case len(to) > 1:
		return "the drawing has it deliver to " + c.names(to) + ", and AWS lets it deliver to one"
	case c.nodes[to[0]].ServiceID != bucketService:
		return "Preflight can write a delivery to a bucket (S3), and not yet one to " + c.name(to[0])
	}
	return ""
}

// delivery writes the bucket a Firehose delivers to, and the stream it reads.
func delivery(c *structCtx, n core.CanvasNode, _ string, res *hclwrite.Body) {
	owner, role := c.addrs[n.ID], c.roleFor(n, "role_arn")
	res.SetAttributeValue("destination", cty.StringVal("extended_s3"))
	var streams []string
	for _, e := range c.edges {
		if e.To == n.ID && carriesData(e.Type) && c.nodes[e.From].ServiceID == streamService && !contains(streams, e.From) {
			streams = append(streams, e.From)
		}
	}
	switch {
	case len(streams) > 1:
		c.stillNeeds(n, "one stream to read. The drawing has it read "+c.names(streams)+", and it reads one")
	case len(streams) == 1 && c.addrs[streams[0]] != "":
		source := res.AppendNewBlock("kinesis_source_configuration", nil).Body()
		source.SetAttributeTraversal("kinesis_stream_arn", attrRef(c.addrs[streams[0]], "arn"))
		source.SetAttributeTraversal("role_arn", role)
	}
	bucket := res.AppendNewBlock("extended_s3_configuration", nil).Body()
	c.refAttr(bucket, owner, "bucket_arn", c.sendsTo(n)[0], "arn")
	bucket.SetAttributeTraversal("role_arn", role)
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
