package generate

import (
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers"
)

// vpcEndpoint writes a private endpoint (ADR-012). The design states what it is for under the names Terraform has for it.
// What it leaves out becomes a variable: Terraform's own default would be an answer nobody gave.
func vpcEndpoint(c *structCtx, n core.CanvasNode, _ string, res *hclwrite.Body) {
	m := c.registry[n.ServiceID]
	e, owner := m.ServiceEndpoint, c.addrs[n.ID]
	stated := ingest.CanvasServiceSettings(n, m)

	if vpc := c.vpcOf(n); vpc != "" {
		c.ref(res, owner, "vpc_id", vpc)
	} else {
		c.input(res, owner, "vpc_id", "string")
	}

	service, region := stated[e.Service.Attribute], stated[e.OtherRegion]
	switch {
	case service == "":
		c.input(res, owner, e.Service.Attribute, "string")
	case strings.Contains(service, e.Service.Prefix):
		res.SetAttributeValue(e.Service.Attribute, cty.StringVal(service))
	case region != "":
		res.SetAttributeValue(e.Service.Attribute, cty.StringVal(e.Service.Prefix+region+"."+service))
	default:
		res.SetAttributeRaw(e.Service.Attribute, inThisRegion(e.Service.Prefix, "."+service))
	}
	if region != "" {
		res.SetAttributeValue(e.OtherRegion, cty.StringVal(region))
	}

	kind := stated[e.Kind.Attribute]
	if kind == "" {
		c.input(res, owner, e.Kind.Attribute, "string")
	} else {
		res.SetAttributeValue(e.Kind.Attribute, cty.StringVal(kind))
	}
	c.refList(res, owner, "route_table_ids", c.outgoing(n, core.EdgeTypeDependsOn, "aws_route_table"), false)
	c.refList(res, owner, "subnet_ids", c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet"), false)
	c.refList(res, owner, "security_group_ids", c.outgoing(n, core.EdgeTypeDependsOn, "aws_security_group"), false)
	if e.Kind.Values[kind] == core.EndpointKindAddress {
		switch usual := stated[e.UsualName.Attribute]; usual {
		case "true", "false":
			res.SetAttributeValue(e.UsualName.Attribute, literal(usual))
			outside := slices.ContainsFunc(e.UsualName.OutsideOnlyUnlessStated, func(s string) bool { return service == s || strings.HasSuffix(service, "."+s) })
			if usual == "true" && outside { // the drawing has it for the calls of the VPC
				block, name, _ := strings.Cut(e.UsualName.OutsideOnly, ".")
				res.AppendNewBlock(block, nil).Body().SetAttributeValue(name, cty.False)
			}
		default:
			c.input(res, owner, e.UsualName.Attribute, "bool")
		}
	}
	if policy := stated[e.Policy]; policy != "" {
		res.SetAttributeValue(e.Policy, cty.StringVal(policy))
	}
}

// endpointSettings are the settings vpcEndpoint writes as arguments, so preflight.tf does not repeat them.
func endpointSettings(e *providers.ServiceEndpointMapping) []string {
	if e == nil {
		return nil
	}
	return []string{e.Service.Attribute, e.Kind.Attribute, e.UsualName.Attribute, e.OtherRegion, e.Policy}
}

// vpcOf is the VPC a component is drawn in, or the one all its subnets are in.
func (c *structCtx) vpcOf(n core.CanvasNode) string {
	if vpc := c.sole(n, core.EdgeTypeContainedIn, "aws_vpc"); vpc != "" {
		return vpc
	}
	var found []string
	for _, subnet := range c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet") {
		if vpc := c.sole(c.nodes[subnet], core.EdgeTypeContainedIn, "aws_vpc"); !slices.Contains(found, vpc) {
			found = append(found, vpc)
		}
	}
	if len(found) != 1 {
		return ""
	}
	return found[0]
}

// inThisRegion is the text before, the region the bundle is applied in, and the text after.
func inThisRegion(before, after string) hclwrite.Tokens {
	text := func(s string) hclwrite.Tokens { // without its quotes
		quoted := hclwrite.TokensForValue(cty.StringVal(s))
		return quoted[1 : len(quoted)-1]
	}
	mark := func(t hclsyntax.TokenType, s string) hclwrite.Tokens {
		return hclwrite.Tokens{{Type: t, Bytes: []byte(s)}}
	}
	return slices.Concat(mark(hclsyntax.TokenOQuote, `"`), text(before), mark(hclsyntax.TokenTemplateInterp, "${"),
		hclwrite.TokensForTraversal(varRef("region")), mark(hclsyntax.TokenTemplateSeqEnd, "}"), text(after), mark(hclsyntax.TokenCQuote, `"`))
}

// wayThroughEndpoint is what an endpoint lacks before a call goes through it.
func wayThroughEndpoint(c *structCtx, n core.CanvasNode) string {
	e := c.registry[n.ServiceID].ServiceEndpoint
	switch e.Kind.Values[strings.TrimSpace(n.ServiceSettings[e.Kind.Attribute])] {
	case core.EndpointKindRoute:
		if len(c.outgoing(n, core.EdgeTypeDependsOn, "aws_route_table")) == 0 {
			return "a route table. It is in none, so no call goes through it"
		}
	case core.EndpointKindAddress:
		if len(c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet")) == 0 {
			return "a subnet. It is in none, so it has no address and no call goes through it"
		}
	}
	return ""
}
