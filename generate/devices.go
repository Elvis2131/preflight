package generate

import (
	"strings"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
)

// AWS IoT Core is there in every account, so there is nothing to make for it. What makes it do something are rules: which
// messages go where. The code has one for each arrow out of it to a service that a rule can be written for.
const (
	iotService = "aws_service:iot-core"
	topicRule  = "aws_iot_topic_rule"
	greengrass = "aws_service:iot-greengrass"
)

// ruleActions are the services a rule can hand a message to without a choice that the drawing leaves open, or with one that is
// asked for: the block of the rule and the argument and attribute that name the target. (AWS IoT Core Developer Guide,
// iot-rule-actions.html, and Terraform AWS provider, aws_iot_topic_rule)
var ruleActions = map[string]struct{ block, argument, attribute string }{
	streamService:   {"kinesis", "stream_name", "name"},
	queueService:    {"sqs", "queue_url", "url"},
	"aws_sns_topic": {"sns", "target_arn", "arn"},
	deliveryService: {"firehose", "delivery_stream_name", "name"},
}

// ruleTargets are the parts that get a rule, and others the ones an arrow leads to that get none. closed are the deliveries that take
// their records from a stream and from nobody else (readsOnly), which is for the delivery to say. A device asks for its messages
// itself, so an arrow to one needs no rule.
func (c *structCtx) ruleTargets(n core.CanvasNode) (targets, others, closed []string) {
	for _, id := range c.sendsTo(n) {
		_, ok := ruleActions[c.nodes[id].ServiceID]
		switch {
		case hasService(c.nodes[id], []string{"", greengrass}):
		case ok && c.readsOnly(id) != "":
			closed = append(closed, id)
		case ok && c.canWrite(id):
			targets = append(targets, id)
		default:
			others = append(others, id)
		}
	}
	return targets, others, closed
}

func devicesWithoutRule(c *structCtx, n core.CanvasNode) string {
	targets, _, closed := c.ruleTargets(n)
	switch {
	case len(targets) > 0:
		return ""
	case len(closed) > 0:
		each := make([]string, len(closed))
		for i, id := range closed {
			each[i] = c.name(id) + ", which takes records only from " + c.name(c.readsOnly(id))
		}
		instead := ". Draw the arrow to that stream"
		if len(closed) > 1 {
			instead = ". Draw each of these arrows to the stream instead"
		}
		return "the drawing has it send to " + strings.Join(each, ", and to ") + instead
	}
	return "AWS IoT Core is there in every account, so there is nothing to make for it but rules that pass its messages on. Preflight can write one to Kinesis, SQS, SNS or Firehose, and the drawing has no arrow to one of those that is in the code"
}

// deviceMessages writes the rules. The first one is the resource of the part itself.
func deviceMessages(c *structCtx, n core.CanvasNode, _ string, res *hclwrite.Body) {
	owner, role := c.addrs[n.ID], c.roleFor(n, "role_arn")
	targets, _, _ := c.ruleTargets(n)
	for i, id := range targets {
		to := ruleActions[c.nodes[id].ServiceID]
		// Two targets of one gateway can have the same name in the code, a queue and a topic for instance.
		_, target, _ := strings.Cut(c.addrs[id], ".")
		target = ruleName(to.block + "_" + target)
		rule := res
		addr := owner
		if i > 0 {
			addr, _ = c.companionFor(topicRule, n.ID, id)
			c.beside[n.ID] = append(c.beside[n.ID], addr)
			rule = c.companionAt(addr)
			rule.SetAttributeRaw("name", hclwrite.TokensForIdentifier(`"${var.`+varName(owner, "name")+`}_`+target+`"`))
		}
		c.saidBy(addr, func(e core.CanvasEdge) bool { return e.From == n.ID && e.To == id && carriesData(e.Type) })
		rule.SetAttributeValue("enabled", cty.True)
		sql := varName(owner, "sql_"+target)
		rule.SetAttributeTraversal("sql", varRef(sql))
		c.declare(sql, "string", owner+": which messages go to "+c.name(id)+", as a statement in the SQL of AWS IoT, such as SELECT * FROM 'sensors/+/data'.")
		// "Although this property is optional, we strongly recommend that you specify the SQL version. The AWS IoT Core console sets
		// this property to 2016-03-23 by default." (AWS IoT Core Developer Guide, iot-create-rule.html, fetched 2026-12-26)
		rule.SetAttributeValue("sql_version", cty.StringVal("2016-03-23"))

		action := rule.AppendNewBlock(to.block, nil).Body()
		action.SetAttributeTraversal(to.argument, attrRef(c.addrs[id], to.attribute))
		action.SetAttributeTraversal("role_arn", role)
		switch to.block {
		case "kinesis":
			// "The partition key used to determine to which shard the data is written." (kinesis-rule-action.html, fetched 2026-12-26)
			key := varName(owner, "partition_key_"+target)
			action.SetAttributeTraversal("partition_key", varRef(key))
			c.declare(key, "string", owner+": what keeps messages in "+c.name(id)+" together and in order, such as $${topic()} for the ones of one topic. The two dollar signs are how Terraform writes one.")
		case "sqs":
			// "Defaults to false." (sqs-rule-action.html, fetched 2026-12-26) The Terraform provider wants it said.
			action.SetAttributeValue("use_base64", cty.False)
		}
	}
}

// devices is what the code of IoT Core still needs. "If a problem occurs when activating an action, the rules engine activates
// an error action, if one is specified for the rule." (AWS IoT Core Developer Guide, rule-error-handling.html, fetched
// 2026-12-26)
func devices(c *structCtx, n core.CanvasNode) string {
	targets, others, _ := c.ruleTargets(n)
	parts := []string{"the devices that may connect, each with a certificate and a policy. The drawing does not name them"}
	if len(others) > 0 {
		parts = append(parts, "what passes messages on to "+c.names(others)+". Preflight cannot write a rule for that yet")
	}
	if len(targets) > 1 {
		parts = append(parts, "a check of its rules. The code has one for each arrow, to "+c.names(targets)+". When one of these gets only the messages that could not be delivered, make it the error action of the rule whose messages those are")
	}
	return sentences(parts)
}
