package generate

import (
	"strings"

	"github.com/hashicorp/hcl/v2"

	"preflight/core"
)

// Services of which the code has little more than the name, and what each still needs before it does its work. The provider data
// maps none of them, so Preflight reads them back by the annotation (ADR-008, amendment of 2026-12-26).

// roleFor is the role that a part works with: the one it is drawn with, or one that the person who deploys gives it.
func (c *structCtx) roleFor(n core.CanvasNode, arg string) hcl.Traversal {
	roles := c.outgoing(n, core.EdgeTypeAuthenticatesVia, roleService)
	if len(roles) == 1 && c.addrs[roles[0]] != "" {
		return attrRef(c.addrs[roles[0]], "arn")
	}
	if len(roles) > 1 {
		c.stillNeeds(n, "one role. The drawing gives it "+c.names(roles)+", and it works with only one")
	}
	v := varName(c.addrs[n.ID], arg)
	c.declare(v, "string", c.addrs[n.ID]+": "+arg+notStated)
	return varRef(v)
}

// sendsTo lists the parts that n has an arrow to that carries data, in the order of the arrows.
func (c *structCtx) sendsTo(n core.CanvasNode) []string {
	var to []string
	for _, e := range c.edges {
		if e.From == n.ID && carriesData(e.Type) && !contains(to, e.To) {
			to = append(to, e.To)
		}
	}
	return to
}

// secretValue: the value of a secret is never in a drawing, and never in the code.
func secretValue(*structCtx, core.CanvasNode) string {
	return "its value. Set it in AWS after you deploy, so that it stands in no file"
}

// signIns is what a user pool needs before anyone can sign in. For a load balancer that asks people to sign in: "Create a user pool
// client. You must configure the client to generate a client secret" and "Create a user pool domain." (Elastic Load Balancing,
// listener-authenticate-users.html, fetched 2026-12-26)
func signIns(c *structCtx, n core.CanvasNode) string {
	var fronts []string
	for _, e := range c.edges {
		if e.To == n.ID && c.nodes[e.From].ServiceID == loadBalancerService && !contains(fronts, c.name(e.From)) {
			fronts = append(fronts, c.name(e.From))
		}
	}
	if len(fronts) == 0 {
		return "an app client. That is what an app signs people in through, and the drawing does not describe one"
	}
	return "an app client with a secret, a domain for its sign-in page, and a step in the listener of " + listOf(fronts, "and") + " that sends people there. The drawing does not describe them"
}

// queryResults: "query result location that you can specify in Amazon S3" (Amazon Athena User Guide, querying.html, fetched
// 2026-12-26).
//
// An arrow to a bucket can be for the results, or for the data that it reads when it says so.
func queryResults(c *structCtx, n core.CanvasNode) string {
	var buckets []string
	for _, e := range c.edges {
		if e.From == n.ID && carriesData(e.Type) && c.nodes[e.To].ServiceID == bucketService && e.Purpose != core.PurposeRequest && !contains(buckets, e.To) {
			buckets = append(buckets, e.To)
		}
	}
	if len(buckets) > 0 {
		return "a place for the results of its queries. If that is " + listOf(c.each(buckets), "or") + ", set it as the output location of the workgroup"
	}
	return "a place for the results of its queries. The drawing does not say where they go"
}

// each is what the person called several parts.
func (c *structCtx) each(ids []string) []string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = c.name(id)
	}
	return names
}

// eventRules: "A rule specifies which events to send to which targets for processing." (Amazon EventBridge User Guide,
// eb-rules.html, fetched 2026-12-26) An arrow gives the target and not the events.
func eventRules(c *structCtx, n core.CanvasNode) string {
	to := c.sendsTo(n)
	if len(to) == 0 {
		return "a rule that sends its events on. The drawing has no arrow out of it"
	}
	return "a rule for the events that go to " + c.names(to) + ". The drawing does not say which events those are"
}

// subscriptions: "To receive messages published to a topic, you must subscribe an endpoint to the topic." (Amazon SNS Developer
// Guide, sns-create-subscribe-endpoint-to-topic.html, fetched 2026-12-26)
func subscriptions(c *structCtx, n core.CanvasNode) string {
	to := c.sendsTo(n)
	if len(to) == 0 {
		return "a subscription for whoever gets its messages. The drawing does not say who that is"
	}
	return strings.TrimSpace("a subscription for " + c.names(to) + ", and the permission that lets it send there")
}
