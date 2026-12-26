package generate

import (
	"strings"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
)

// dnsRecord writes what a name answers with. "To route domain traffic to an ELB load balancer, use Amazon Route 53 to create an
// alias record that points to your load balancer." "Record type Choose A – IPv4 address." (Route 53 Developer Guide,
// routing-to-elb-load-balancer.html, fetched 2026-12-26) So the arrow to a load balancer gives the answer and, when the design
// states none, the type. Everything else a name can lead to is asked for.
func dnsRecord(c *structCtx, n core.CanvasNode, _ string, res *hclwrite.Body) {
	owner, stated := c.addrs[n.ID], n.Capability["type"]
	balancers := c.outgoing(n, core.EdgeTypeRoutesTo, "aws_lb")
	balancer := ""
	if len(balancers) == 1 {
		balancer = c.addrs[balancers[0]]
	}
	if len(balancers) > 1 {
		c.stillNeeds(n, "one load balancer. The drawing leads it to "+c.names(balancers)+", and one record leads to one. For several, AWS takes a record for each, and a rule that chooses between them")
	}
	kind := strings.ToUpper(strings.TrimSpace(stated))
	switch {
	case balancer != "" && (kind == "" || kind == "A" || kind == "AAAA"):
		if stated == "" {
			res.SetAttributeValue("type", cty.StringVal("A"))
			c.derived[n.ID] = map[string]string{"type": "A"}
		}
		alias := res.FirstMatchingBlock("alias", nil) // the drawing may state one argument of it
		if alias == nil {
			alias = res.AppendNewBlock("alias", nil)
		}
		alias.Body().SetAttributeTraversal("name", attrRef(balancer, "dns_name"))
		alias.Body().SetAttributeTraversal("zone_id", attrRef(balancer, "zone_id"))
		if alias.Body().GetAttribute("evaluate_target_health") == nil {
			c.input(alias.Body(), owner, "evaluate_target_health", "bool")
		}
	case balancer != "" && kind == "CNAME":
		c.input(res, owner, "ttl", "number")
		res.SetAttributeRaw("records", hclwrite.TokensForTuple([]hclwrite.Tokens{hclwrite.TokensForTraversal(attrRef(balancer, "dns_name"))}))
	default:
		if stated == "" {
			c.input(res, owner, "type", "string")
		}
		c.input(res, owner, "ttl", "number")
		c.input(res, owner, "records", "list(string)")
	}
}
