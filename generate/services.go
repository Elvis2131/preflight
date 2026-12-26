package generate

import (
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
)

// serviceStructure covers the load balancer, database and identity tiers that sit on
// the network primitives: their placement and security groups come from canvas edges,
// the same way network.go's do.
var serviceStructure = map[string]structure{
	"aws_lb": loadBalancer,
	"aws_db_subnet_group": func(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
		c.refList(res, c.addrs[n.ID], "subnet_ids", c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet"), true)
	},
	"aws_elasticache_subnet_group": func(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
		c.refList(res, c.addrs[n.ID], "subnet_ids", c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet"), true)
	},
	"aws_db_instance": func(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
		// The canvas states size only when the user entered it; otherwise it is the
		// deployer's choice, not a guessed instance class.
		if blank(n.Sizing["instance_class"]) {
			c.input(res, c.addrs[n.ID], "instance_class", "string")
		}
		if blank(n.Sizing["allocated_storage_gb"]) {
			c.input(res, c.addrs[n.ID], "allocated_storage", "number")
		}
		c.databaseSubnets(n, name, res)
		c.refList(res, c.addrs[n.ID], "vpc_security_group_ids", c.outgoing(n, core.EdgeTypeDependsOn, "aws_security_group"), false)
		lastCopy(c, n, res)
		c.databaseRole(n)
	},
	"aws_lambda_function": func(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
		if role := c.sole(n, core.EdgeTypeAuthenticatesVia, roleService); c.addrs[role] != "" {
			c.refAttr(res, c.addrs[n.ID], "role", role, "arn")
		} else {
			c.input(res, c.addrs[n.ID], "role", "string").SetAttributeValue("description", cty.StringVal(c.calledInCode(n)+": "+whatToPut[functionService+".role"]+c.forTheRole(n)))
			if roles := c.outgoing(n, core.EdgeTypeAuthenticatesVia, roleService); len(roles) > 1 {
				c.stillNeeds(n, "one role. The drawing gives it "+c.names(roles)+", and a function runs with only one")
			}
		}
		if n.ServiceSettings["vpc_attached"] != "true" {
			return
		}
		vpc, owner := res.AppendNewBlock("vpc_config", nil).Body(), c.addrs[n.ID]+".vpc_config"
		c.refList(vpc, owner, "subnet_ids", c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet"), true)
		c.refList(vpc, owner, "security_group_ids", c.outgoing(n, core.EdgeTypeDependsOn, "aws_security_group"), true)
	},
	"aws_iam_role": iamRole,
}
