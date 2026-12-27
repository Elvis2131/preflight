package generate

import (
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
)

const (
	loadBalancerService = "aws_lb"
	firewallService     = "aws_wafv2_web_acl"
	defaultAction       = "default_action"
)

// firewallProtects are the services Preflight can put a web ACL in front of. "You can protect the following resource types" (AWS WAF
// Developer Guide, what-is-aws-waf.html, fetched 2026-12-25) names more, and those are not in the code.
var firewallProtects = []string{loadBalancerService, "aws_cognito_user_pool"}

// joinedByFirewall lists the parts that an arrow joins a web ACL with so that it protects them, or the web ACLs of such a part.
func (c *structCtx) joinedByFirewall(n core.CanvasNode) []string {
	var joined []string
	for _, e := range c.edges {
		other := e.To
		if e.To == n.ID {
			other = e.From
		} else if e.From != n.ID {
			continue
		}
		if c.attachesFirewall(e) && !contains(joined, other) {
			joined = append(joined, other)
		}
	}
	return joined
}

// attachesFirewall reports whether an arrow says that a web ACL protects what is at its other end.
func (c *structCtx) attachesFirewall(e core.CanvasEdge) bool {
	from, to := c.nodes[e.From].ServiceID == firewallService, c.nodes[e.To].ServiceID == firewallService
	return from != to && core.AttachesFirewall(e.Type, e.Purpose, from) && !(from && hasService(c.nodes[e.To], firewallLogs))
}

// firewallLogs are the services that take the logs of a web ACL, and an arrow from one to these is for nothing else. "You can send
// protection pack (web ACL) logs to an Amazon CloudWatch Logs log group, an Amazon Simple Storage Service (Amazon S3) bucket, or an
// Amazon Data Firehose delivery stream." (AWS WAF Developer Guide, logging.html, checked in providers/aws/services/waf.yaml)
var firewallLogs = []string{"aws_service:cloudwatch", bucketService, deliveryService}

// webFirewall writes a web ACL and puts it in front of the parts that are drawn with it.
func webFirewall(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
	owner := c.addrs[n.ID]
	var fronts, others []string
	for _, id := range c.joinedByFirewall(n) {
		if hasService(c.nodes[id], firewallProtects) && c.addrs[id] != "" {
			fronts = append(fronts, id)
		} else {
			others = append(others, id)
		}
	}
	switch scope := strings.TrimSpace(n.Capability["scope"]); {
	case scope == "" && len(fronts) > 0:
		// "Specifies whether this is for a global resource type, such as a Amazon CloudFront distribution." (AWS WAF API Reference,
		// CreateWebACL, Scope, fetched 2026-12-26) The other value is REGIONAL, and what is protected here is in one Region.
		res.SetAttributeValue("scope", cty.StringVal("REGIONAL"))
		c.derived[n.ID] = map[string]string{"scope": "REGIONAL"}
	case scope == "":
		c.input(res, owner, "scope", "string")
	case scope != "REGIONAL" && len(fronts) > 0:
		c.stillNeeds(n, "the scope REGIONAL. The drawing has it protect "+c.names(fronts)+", and gives it the scope "+scope)
		others, fronts = nil, nil
	case scope == "CLOUDFRONT":
		// "To work with CloudFront, you must also specify the Region US East (N. Virginia)" (same page, fetched 2026-12-27)
		if in := c.drawnRegion(); in != "" && in != "us-east-1" {
			c.stillNeeds(n, "the region us-east-1. AWS makes a web ACL with the scope CLOUDFRONT only there, and the drawing is in "+in)
		}
	}

	comment(res, "What happens with a request that no rule is about.")
	action := "allow"
	if passes(n) == "block" {
		action = "block"
	}
	res.AppendNewBlock(defaultAction, nil).Body().AppendNewBlock(action, nil)
	switch stated := passes(n); stated {
	case "":
	case action:
		c.wrote[n.ID] = map[string]map[string]string{defaultAction: {defaultAction + "." + action + " {}": "{}"}}
	default:
		c.notInCode(n, "What it does with a request that no rule is about, "+stated+" in the drawing, is not in the code. AWS takes allow or block")
	}
	comment(res, "AWS asks whether to count requests and keep samples of them. Both are on, so that you can see what it stops.")
	see := res.AppendNewBlock("visibility_config", nil).Body()
	see.SetAttributeValue("cloudwatch_metrics_enabled", cty.True)
	see.SetAttributeValue("metric_name", cty.StringVal(nameOf(name, 128)))
	see.SetAttributeValue("sampled_requests_enabled", cty.True)

	for _, front := range fronts {
		if kind := c.balancerType(c.nodes[front]); c.nodes[front].ServiceID == loadBalancerService && kind != "application" {
			// "You can protect the following resource types: [...] Application Load Balancer" (AWS WAF Developer Guide,
			// waf-chapter.html, fetched 2026-12-26)
			c.stillNeeds(n, "an Application Load Balancer to protect. "+c.name(front)+" is one of the type "+kind+", and AWS WAF does not work with those")
			continue
		}
		// "You can associate each AWS resource with only one protection pack (web ACL)." (web-acl-associating-aws-resource.html,
		// fetched 2026-12-26)
		if acls := c.joinedByFirewall(c.nodes[front]); len(acls) > 1 {
			c.stillNeeds(n, "one web firewall for "+c.name(front)+". The drawing gives it "+c.names(acls)+", and AWS lets it have one")
			continue
		}
		addr, _ := c.companionFor("aws_wafv2_web_acl_association", front, n.ID)
		link := c.companionAt(addr)
		link.SetAttributeTraversal("resource_arn", attrRef(c.addrs[front], "arn"))
		link.SetAttributeTraversal("web_acl_arn", attrRef(owner, "arn"))
		c.saidBy(addr, func(e core.CanvasEdge) bool {
			return c.attachesFirewall(e) && (e.From == front && e.To == n.ID || e.From == n.ID && e.To == front)
		})
	}
	switch {
	case len(others) > 0:
		c.stillNeeds(n, "what joins it with "+c.names(others)+". Preflight can write that for a load balancer or a user pool that is in the code")
	case len(fronts) == 0 && len(c.joinedByFirewall(n)) == 0:
		c.stillNeeds(n, "something to protect. The drawing does not say what that is")
	}
}

// passes is what the drawing says about a request that no rule is about: allow, block, or "" when it says nothing.
func passes(n core.CanvasNode) string {
	return strings.ToLower(strings.TrimSpace(n.Capability[defaultAction]))
}

// firewallRules: "The action to perform if none of the Rules contained in the WebACL match." (AWS WAF API Reference, CreateWebACL,
// DefaultAction, fetched 2026-12-26) What the rules are is not in a drawing.
func firewallRules(c *structCtx, n core.CanvasNode) string {
	needs := []string{"rules. The drawing does not say what it should stop, so it lets every request through"}
	if passes(n) == "block" {
		needs[0] = "rules. The drawing does not say what it should let through, so it stops every request"
	}
	logs := slices.DeleteFunc(c.sendsTo(n), func(id string) bool { return !hasService(c.nodes[id], firewallLogs) })
	if len(logs) > 0 {
		needs = append(needs, "its logging turned on, to "+c.names(logs)+". The code does not do that")
	}
	return sentences(needs)
}
