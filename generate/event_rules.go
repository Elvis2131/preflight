package generate

import (
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
)

// What an event bus passes on. "A rule specifies which events to send to which targets for processing." (Amazon EventBridge User
// Guide, eb-rules.html, fetched 2026-12-26) The code has a rule of its own for each arrow, although one rule can have several
// targets: "If more than one target needs to receive the same set of events, we recommend duplicating the rule to deliver the same
// events to different targets." (eb-rules-best-practices.html, fetched 2026-12-27)
const (
	busService   = "aws_cloudwatch_event_bus"
	topicService = "aws_sns_topic"
	eventRule    = "aws_cloudwatch_event_rule"
	// eventBridge is EventBridge in a policy. (eb-use-resource-based.html, fetched 2026-12-27)
	eventBridge = "events.amazonaws.com"
)

// eventTargets are the services that let a rule in by a policy of their own, and what each is called in the name of an input. "For
// Lambda, Amazon SNS, and Amazon SQS resources, EventBridge can use either an IAM execution role or a resource-based policy. For
// Kinesis streams, EventBridge uses identity-based policies." (same page) So the others need a role that a drawing does not have.
var eventTargets = map[string]string{queueService: "sqs", topicService: "sns", functionService: "lambda"}

// passesOn reports whether an arrow out of a bus, or into one, says that it passes events on. A bus does nothing else for the parts
// it leads to (providers/aws/services/eventbridge.yaml), and an arrow that says nothing about its purpose means that.
func passesOn(e core.CanvasEdge) bool {
	return carriesData(e.Type) && (e.Purpose == core.PurposeEvent || e.Purpose == "")
}

// ruledTo are the parts of the code that a bus gets a rule for. others are the ones it is drawn to pass events on to that get none,
// and besides the ones it has an arrow to that is for something else.
func (c *structCtx) ruledTo(bus string) (targets, others, besides []string) {
	for _, id := range c.sendsTo(c.nodes[bus]) {
		switch {
		case !slices.ContainsFunc(c.edges, func(e core.CanvasEdge) bool { return e.From == bus && e.To == id && passesOn(e) }):
			besides = append(besides, id)
		case eventTargets[c.nodes[id].ServiceID] != "" && c.addrs[id] != "":
			targets = append(targets, id)
		default:
			others = append(others, id)
		}
	}
	return targets, others, besides
}

// ruleFor is the address of the rule that passes the events of a bus on to a target. The rules of a bus get their names all at once
// and in the order of its arrows, because the policy of a queue may ask for one of them before the bus is written.
func (c *structCtx) ruleFor(bus, target string) string {
	targets, _, _ := c.ruledTo(bus)
	for _, id := range targets {
		c.companionFor(eventRule, bus, id)
	}
	addr, _ := c.companionFor(eventRule, bus, target)
	return addr
}

// rulesInto are the addresses of the rules that send to n, whichever bus they are on.
func (c *structCtx) rulesInto(n core.CanvasNode) []string {
	var rules []string
	for _, e := range c.edges {
		if e.To != n.ID || !passesOn(e) || c.nodes[e.From].ServiceID != busService || c.addrs[e.From] == "" {
			continue
		}
		if rule := c.ruleFor(e.From, n.ID); !contains(rules, rule) {
			rules = append(rules, rule)
		}
	}
	return rules
}

// passesEventsOn writes the rules of a bus and what each sends to. What lets a rule into a function is written here too. A queue
// and a topic have one policy each, which is written with them.
func passesEventsOn(c *structCtx, n core.CanvasNode, _ string, _ *hclwrite.Body) {
	owner := c.addrs[n.ID]
	targets, _, _ := c.ruledTo(n.ID)
	for _, id := range targets {
		service := c.nodes[id].ServiceID
		_, name, _ := strings.Cut(c.addrs[id], ".")
		rule := c.ruleFor(n.ID, id)
		r := c.companionAt(rule)
		r.SetAttributeTraversal("event_bus_name", attrRef(owner, "name"))
		// A queue and a topic can have the same name in the code, so the input says which of the two it is.
		pattern := varName(owner, eventTargets[service]+"_"+name+"_event_pattern")
		r.SetAttributeRaw("event_pattern", hclwrite.TokensForFunctionCall("jsonencode", hclwrite.TokensForTraversal(varRef(pattern))))
		c.declare(pattern, "any", owner+": which events go to "+c.name(id)+`, as an event pattern with no quotes around it, such as {"source": ["orders"]} for the ones that orders sends, or `+EveryEvent+` for all of them.`)

		target, _ := c.companionFor("aws_cloudwatch_event_target", n.ID, id)
		t := c.companionAt(target)
		t.SetAttributeTraversal("event_bus_name", attrRef(owner, "name"))
		t.SetAttributeTraversal("rule", attrRef(rule, "name"))
		t.SetAttributeTraversal("arn", attrRef(c.addrs[id], "arn"))
		// The target names the bus and what the events go to, so it is what the arrow says. The rest belongs to the bus.
		c.saidBy(target, func(e core.CanvasEdge) bool { return e.From == n.ID && e.To == id && passesOn(e) })
		c.beside[n.ID] = append(c.beside[n.ID], rule)

		if service == functionService {
			// "Action": "lambda:InvokeFunction", with the ARN of the rule as the source. (eb-use-resource-based.html, AWS Lambda
			// permissions, fetched 2026-12-27)
			permission, _ := c.companionFor("aws_lambda_permission", n.ID, id)
			p := c.companionAt(permission)
			p.SetAttributeValue("action", cty.StringVal("lambda:InvokeFunction"))
			p.SetAttributeTraversal("function_name", attrRef(c.addrs[id], "function_name"))
			p.SetAttributeValue("principal", cty.StringVal(eventBridge))
			p.SetAttributeTraversal("source_arn", attrRef(rule, "arn"))
			c.beside[n.ID] = append(c.beside[n.ID], permission)
		}
	}
}

// EveryEvent is a pattern that all events match. AWS has no words for one, and these two together make it: events "all have a
// similar structure, and the same top-level fields" (eb-events.html), of which source is one, and "Exists matching works on the
// presence or absence of a field in the JSON of the event." (eb-create-pattern-operators.html, both fetched 2026-12-27)
const EveryEvent = `{"source": [{"exists": true}]}`

// eventRules is what a bus still needs.
func eventRules(c *structCtx, n core.CanvasNode) string {
	targets, others, besides := c.ruledTo(n.ID)
	var needs []string
	if len(others) > 0 {
		needs = append(needs, "a rule that passes events on to "+c.names(others)+". Preflight can write one to a queue (SQS), a topic (SNS) or a function that is in the code")
	}
	if len(besides) > 0 {
		needs = append(needs, "what the drawing has it use "+c.names(besides)+" for. A bus passes events on, and that arrow is for something else")
	}
	if len(targets)+len(needs) == 0 {
		needs = append(needs, "a rule that sends its events on. The drawing has no arrow out of it")
	}
	// "On the sender event bus, set up one or more rules that have the receiver event bus as the target and create an IAM role."
	// (eb-bus-to-bus.html, fetched 2026-12-27)
	if from := c.onlyOnDefaultBus(n.ID); len(from) > 0 {
		needs = append(needs, "a rule on the default bus of the account that passes the events of "+c.names(from)+" on to this bus, and a role for that rule. AWS services send their own events only to the default bus")
	}
	return sentences(needs)
}

// queueSenders writes the policy of a queue, which lets the rules that send to it do that. "If the SQS queue already has a policy,
// you need to copy the original policy and combine it with a new statement" (eb-use-resource-based.html, Amazon SQS permissions,
// fetched 2026-12-27): a queue has one policy, so everything that may send to this one has to stand in it, and nothing else in
// this package writes one.
func queueSenders(c *structCtx, n core.CanvasNode) {
	rules := c.rulesInto(n)
	if len(rules) == 0 {
		return
	}
	owner := c.addrs[n.ID]
	arns := make([]hclwrite.Tokens, len(rules))
	for i, rule := range rules {
		arns[i] = tokensOf(rule, "arn")
	}
	source := arns[0]
	if len(arns) > 1 {
		source = hclwrite.TokensForTuple(arns)
	}
	c.policyOf(n, "aws_sqs_queue_policy", "queue_url", "url", "A queue has one policy. What else may send to this one goes in here too.", object(
		text("Effect", "Allow"), field("Principal", object(text("Service", eventBridge))), text("Action", "sqs:SendMessage"), field("Resource", tokensOf(owner, "arn")),
		field("Condition", object(field("ArnEquals", object(field("aws:SourceArn", source))))),
	))
	// "If your Amazon SQS queue is encrypted, you must create a customer-managed KMS key and include the following permission section
	// in your KMS key policy." (eb-troubleshooting.html, fetched 2026-12-27) One that says nothing about it is encrypted as well:
	// "The default SSE option is only effective when you create a queue without specifying encryption attributes." (Amazon SQS
	// Developer Guide, sqs-configure-sqs-sse-queue.html, fetched 2026-12-27)
	if !strings.EqualFold(strings.TrimSpace(n.Capability["server_side_encryption"]), "false") {
		c.stillNeeds(n, "a KMS key of your own that EventBridge may use. AWS asks for one on an encrypted queue that an event bus sends to, and this queue is encrypted with the key that SQS manages")
	}
}

// topicSenders writes the policy of a topic that a rule sends to. AWS gives every topic one that lets the account that owns it do
// everything, and to set another is to lose that. So AWS says to add to it: "Add the string you created in the previous step to the
// "Statement" collection inside the "Policy" attribute." (eb-use-resource-based.html, Amazon SNS permissions, fetched 2026-12-27)
// The first statement here is the one it had, and the second is the one of that page, which has no condition.
func topicSenders(c *structCtx, n core.CanvasNode, _ string, _ *hclwrite.Body) {
	if len(c.rulesInto(n)) == 0 {
		return
	}
	owner := c.addrs[n.ID]
	var may []hclwrite.Tokens
	for _, action := range []string{"GetTopicAttributes", "SetTopicAttributes", "AddPermission", "RemovePermission", "DeleteTopic", "Subscribe", "ListSubscriptionsByTopic", "Publish"} {
		may = append(may, hclwrite.TokensForValue(cty.StringVal("SNS:"+action)))
	}
	c.policyOf(n, "aws_sns_topic_policy", "arn", "arn", "A topic has one policy. The first part is what AWS gives every topic, and it lets this account use its own.",
		object(text("Effect", "Allow"), field("Principal", object(text("AWS", "*"))), field("Action", hclwrite.TokensForTuple(may)), field("Resource", tokensOf(owner, "arn")),
			field("Condition", object(field("StringEquals", object(field("AWS:SourceAccount", tokensOf(owner, "owner"))))))),
		object(text("Effect", "Allow"), field("Principal", object(text("Service", eventBridge))), text("Action", "sns:Publish"), field("Resource", tokensOf(owner, "arn"))),
	)
}

// policyOf writes the one policy of n: a resource that names n in an argument by one of its attributes, and the statements.
func (c *structCtx) policyOf(n core.CanvasNode, typ, argument, attribute, says string, statements ...hclwrite.Tokens) {
	addr, _ := c.companionFor(typ, n.ID)
	c.beside[n.ID] = append(c.beside[n.ID], addr)
	res := c.companionAt(addr)
	res.SetAttributeTraversal(argument, attrRef(c.addrs[n.ID], attribute))
	comment(res, says)
	res.SetAttributeRaw("policy", hclwrite.TokensForFunctionCall("jsonencode", object(text("Version", "2012-10-17"), field("Statement", hclwrite.TokensForTuple(statements)))))
}

// tokensOf is an attribute of a resource as an expression.
func tokensOf(addr, attribute string) hclwrite.Tokens {
	return hclwrite.TokensForTraversal(attrRef(addr, attribute))
}

func object(fields ...hclwrite.ObjectAttrTokens) hclwrite.Tokens {
	return hclwrite.TokensForObject(fields)
}

func field(name string, value hclwrite.Tokens) hclwrite.ObjectAttrTokens {
	key := hclwrite.TokensForValue(cty.StringVal(name))
	if hclsyntax.ValidIdentifier(name) {
		key = hclwrite.TokensForIdentifier(name)
	}
	return hclwrite.ObjectAttrTokens{Name: key, Value: value}
}

func text(name, value string) hclwrite.ObjectAttrTokens {
	return field(name, hclwrite.TokensForValue(cty.StringVal(value)))
}
