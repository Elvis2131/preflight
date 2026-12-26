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
	var leadsTo []string
	for _, e := range c.edges {
		if e.From == n.ID && carriesData(e.Type) && !contains(leadsTo, e.To) {
			leadsTo = append(leadsTo, e.To)
		}
	}
	balancer, drawn := "", ""
	if len(leadsTo) == 1 && c.nodes[leadsTo[0]].ServiceID == "aws_lb" {
		balancer = c.addrs[leadsTo[0]]
	}
	if len(leadsTo) > 0 {
		drawn = " The drawing leads it to " + c.names(leadsTo) + "."
	}
	if len(leadsTo) > 1 {
		c.stillNeeds(n, "one place to lead to. The drawing leads it to "+c.names(leadsTo)+", and one record leads to one. For several, AWS takes a record for each, and a rule that chooses between them")
	}
	kind := strings.ToUpper(strings.TrimSpace(stated))
	alias := res.FirstMatchingBlock("alias", nil) // the drawing may state one argument of it
	if balancer != "" && (kind == "" || kind == "A" || kind == "AAAA") {
		if stated == "" {
			res.SetAttributeValue("type", cty.StringVal("A"))
			c.derived[n.ID] = map[string]string{"type": "A"}
		}
		if alias == nil {
			alias = res.AppendNewBlock("alias", nil)
		}
		alias.Body().SetAttributeTraversal("name", attrRef(balancer, "dns_name"))
		alias.Body().SetAttributeTraversal("zone_id", attrRef(balancer, "zone_id"))
		if alias.Body().GetAttribute("evaluate_target_health") == nil {
			c.input(alias.Body(), owner, "evaluate_target_health", "bool")
		}
		return
	}
	if alias != nil {
		// "EvaluateTargetHealth Applies only to alias, [...] failover alias, geolocation alias, latency alias, and weighted alias
		// resource record sets" (Route 53 API Reference, API_AliasTarget.html, fetched 2026-12-26). This record is none.
		res.RemoveBlock(alias)
		c.needs = append(c.needs, Unsupported{NodeID: n.ID, ServiceID: n.ServiceID, Incomplete: true, NotInCode: true,
			Reason: "Its setting to follow the health of what it leads to, " + n.Capability["evaluate_target_health"] + ", is not in the code. AWS takes it only for an alias, and this record is written as one with an answer of its own"})
	}
	if balancer != "" && kind == "CNAME" {
		c.input(res, owner, "ttl", "number")
		res.SetAttributeRaw("records", hclwrite.TokensForTuple([]hclwrite.Tokens{hclwrite.TokensForTraversal(attrRef(balancer, "dns_name"))}))
		return
	}
	if stated == "" {
		c.input(res, owner, "type", "string")
	}
	c.input(res, owner, "ttl", "number")
	c.input(res, owner, "records", "list(string)").SetAttributeValue("description", cty.StringVal(c.calledInCode(n)+": "+whatToPut["aws_route53_record.records"]+drawn))
}
