package generate

import (
	"slices"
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
)

// ruleActions are the services a rule can hand a message to without a choice that the drawing leaves open, or with one that is
// asked for: the block of the rule and the argument and attribute that name the target. (AWS IoT Core Developer Guide,
// iot-rule-actions.html, and Terraform AWS provider, aws_iot_topic_rule)
var ruleActions = map[string]struct{ block, argument, attribute string }{
	streamService:                          {"kinesis", "stream_name", "name"},
	queueService:                           {"sqs", "queue_url", "url"},
	"aws_sns_topic":                        {"sns", "target_arn", "arn"},
	"aws_kinesis_firehose_delivery_stream": {"firehose", "delivery_stream_name", "name"},
}

// ruleTargets are the parts that get a rule, and others the ones an arrow leads to that get none.
func (c *structCtx) ruleTargets(n core.CanvasNode) (targets, others []string) {
	for _, id := range c.sendsTo(n) {
		if _, ok := ruleActions[c.nodes[id].ServiceID]; ok && c.canWrite(id) {
			targets = append(targets, id)
		} else {
			others = append(others, id)
		}
	}
	return targets, others
}

func devicesWithoutRule(c *structCtx, n core.CanvasNode) string {
	if targets, _ := c.ruleTargets(n); len(targets) > 0 {
		return ""
	}
	return "AWS IoT Core is there in every account, so there is nothing to make for it but rules that pass its messages on. Preflight can write one to Kinesis, SQS, SNS or Firehose, and the drawing has no arrow to one of those that is in the code"
}

// deviceMessages writes the rules. The first one is the resource of the part itself.
func deviceMessages(c *structCtx, n core.CanvasNode, _ string, res *hclwrite.Body) {
	owner, role := c.addrs[n.ID], c.roleFor(n, "role_arn")
	targets, _ := c.ruleTargets(n)
	for i, id := range targets {
		_, target, _ := strings.Cut(c.addrs[id], ".")
		rule := res
		if i > 0 {
			addr, _ := c.companionFor(topicRule, n.ID, id)
			c.beside[n.ID] = append(c.beside[n.ID], addr)
			rule = c.companionAt(addr)
			rule.SetAttributeRaw("name", hclwrite.TokensForIdentifier(`"${var.`+varName(owner, "name")+`}_`+target+`"`))
		}
		rule.SetAttributeValue("enabled", cty.True)
		sql := varName(owner, "sql_"+target)
		rule.SetAttributeTraversal("sql", varRef(sql))
		c.declare(sql, "string", owner+": which messages go to "+c.name(id)+", as a statement in the SQL of AWS IoT, such as SELECT * FROM 'sensors/+/data'.")
		// "Although this property is optional, we strongly recommend that you specify the SQL version. The AWS IoT Core console sets
		// this property to 2016-03-23 by default." (AWS IoT Core Developer Guide, iot-create-rule.html, fetched 2026-12-26)
		rule.SetAttributeValue("sql_version", cty.StringVal("2016-03-23"))

		to := ruleActions[c.nodes[id].ServiceID]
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
	targets, others := c.ruleTargets(n)
	parts := []string{"the devices that may connect, each with a certificate and a policy. The drawing does not name them"}
	// A device asks for its messages itself, so an arrow to one needs no rule.
	others = slices.DeleteFunc(others, func(id string) bool { return hasService(c.nodes[id], []string{"", "aws_service:iot-greengrass"}) })
	if len(others) > 0 {
		parts = append(parts, "what passes messages on to "+c.names(others)+". Preflight cannot write a rule for that yet")
	}
	if len(targets) > 1 {
		parts = append(parts, "a check of its rules. The code has one for each arrow, to "+c.names(targets)+". When one of these gets only the messages that could not be delivered, make it the error action of the other rule")
	}
	return sentences(parts)
}
