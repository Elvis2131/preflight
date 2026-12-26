package generate

import (
	"strings"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
)

const (
	loadBalancerService = "aws_lb"
	defaultAction       = "default_action"
)

// webFirewall writes a web ACL and puts it in front of the load balancers that are drawn with it.
func webFirewall(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
	owner := c.addrs[n.ID]
	fronts := c.incoming(n, core.EdgeTypeDependsOn, loadBalancerService)
	switch scope := strings.TrimSpace(n.Capability["scope"]); {
	case scope == "" && len(fronts) > 0:
		// "Specifies whether this is for a global resource type, such as a Amazon CloudFront distribution." (AWS WAF API Reference,
		// CreateWebACL, Scope, fetched 2026-12-26) The other value is REGIONAL, and a load balancer is in one Region.
		res.SetAttributeValue("scope", cty.StringVal("REGIONAL"))
		c.derived[n.ID] = map[string]string{"scope": "REGIONAL"}
	case scope == "":
		c.input(res, owner, "scope", "string")
	case scope != "REGIONAL" && len(fronts) > 0:
		c.stillNeeds(n, "the scope REGIONAL. The drawing has it protect "+c.names(fronts)+", and gives it the scope "+scope)
		fronts = nil
	}

	comment(res, "What happens with a request that no rule is about.")
	action := "allow"
	if passes(n) == "block" {
		action = "block"
	}
	res.AppendNewBlock(defaultAction, nil).Body().AppendNewBlock(action, nil)
	comment(res, "AWS asks whether to count requests and keep samples of them. Both are on, so that you can see what it stops.")
	see := res.AppendNewBlock("visibility_config", nil).Body()
	see.SetAttributeValue("cloudwatch_metrics_enabled", cty.True)
	see.SetAttributeValue("metric_name", cty.StringVal(nameOf(name, 128)))
	see.SetAttributeValue("sampled_requests_enabled", cty.True)

	for _, front := range fronts {
		lb := c.nodes[front]
		if c.addrs[front] == "" {
			continue // the load balancer says why it is not there
		}
		if kind := strings.TrimSpace(lb.Sizing["load_balancer_type"]); kind != "" && kind != "application" {
			// "You can protect the following resource types: [...] Application Load Balancer" (AWS WAF Developer Guide,
			// waf-chapter.html, fetched 2026-12-26)
			c.stillNeeds(n, "an Application Load Balancer to protect. "+c.name(front)+" is one of the type "+kind+", and AWS WAF does not work with those")
			continue
		}
		// "You can associate each AWS resource with only one protection pack (web ACL)." (web-acl-associating-aws-resource.html,
		// fetched 2026-12-26)
		if acls := c.outgoing(lb, core.EdgeTypeDependsOn, n.ServiceID); len(acls) > 1 {
			c.stillNeeds(n, "one web firewall for "+c.name(front)+". The drawing gives it "+c.names(acls)+", and AWS lets it have one")
			continue
		}
		addr, _ := c.companionFor("aws_wafv2_web_acl_association", front, n.ID)
		link := c.companionAt(addr)
		link.SetAttributeTraversal("resource_arn", attrRef(c.addrs[front], "arn"))
		link.SetAttributeTraversal("web_acl_arn", attrRef(owner, "arn"))
	}
}

// passes is what the drawing says about a request that no rule is about: allow, block, or "" when it says nothing.
func passes(n core.CanvasNode) string {
	return strings.ToLower(strings.TrimSpace(n.Capability[defaultAction]))
}

// firewallRules: "The action to perform if none of the Rules contained in the WebACL match." (AWS WAF API Reference, CreateWebACL,
// DefaultAction, fetched 2026-12-26) What the rules are is not in a drawing.
func firewallRules(_ *structCtx, n core.CanvasNode) string {
	if passes(n) == "block" {
		return "rules. The drawing does not say what it should let through, so it stops every request"
	}
	return "rules. The drawing does not say what it should stop, so it lets every request through"
}
