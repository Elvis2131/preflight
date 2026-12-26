package generate

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hclwrite"

	"preflight/core"
)

// serviceStructure covers the load balancer, database and identity tiers that sit on
// the network primitives: their placement and security groups come from canvas edges,
// the same way network.go's do.
var serviceStructure = map[string]structure{
	"aws_lb": func(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
		c.refList(res, c.addrs[n.ID], "subnets", c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet"), true)
		c.refList(res, c.addrs[n.ID], "security_groups", c.outgoing(n, core.EdgeTypeDependsOn, "aws_security_group"), false)
	},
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
		// RDS references its subnet group by name (golden/aws/rds.tf), not by ID.
		if to := c.sole(n, core.EdgeTypeContainedIn, "aws_db_subnet_group"); to != "" {
			c.refAttr(res, c.addrs[n.ID], "db_subnet_group_name", to, "name")
		} else if subnets := c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet"); len(subnets) > 0 {
			// A database that lies in subnets on the drawing. AWS takes them through a group, so it gets one.
			group := name + "_subnets"
			for slices.Contains(slices.Collect(maps.Values(c.addrs)), "aws_db_subnet_group."+group) {
				group += "_2"
			}
			res.SetAttributeTraversal("db_subnet_group_name", attrRef("aws_db_subnet_group."+group, "name"))
			c.refList(c.companion("aws_db_subnet_group", group), "aws_db_subnet_group."+group, "subnet_ids", subnets, true)
		}
		c.refList(res, c.addrs[n.ID], "vpc_security_group_ids", c.outgoing(n, core.EdgeTypeDependsOn, "aws_security_group"), false)
	},
	"aws_lambda_function": func(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
		if role := c.sole(n, core.EdgeTypeAuthenticatesVia, roleService); c.addrs[role] != "" {
			c.refAttr(res, c.addrs[n.ID], "role", role, "arn")
		} else {
			c.input(res, c.addrs[n.ID], "role", "string")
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

// listenerAndTargets is what a load balancer needs before it passes a request on. The design does not state any of it,
// and nothing here writes it. "If your load balancer has no listeners, it can't receive traffic from clients"
// (Elastic Load Balancing, load-balancer-listeners.html, for application and network load balancers).
func listenerAndTargets(c *structCtx, n core.CanvasNode) string {
	parts := []string{"its listener", "its target group", "the targets attached to it"}
	for _, id := range c.outgoing(n, core.EdgeTypeRoutesTo, "aws_lambda_function") {
		parts = append(parts, "the permission to call "+cmp.Or(c.nodes[id].Label, id))
	}
	last := len(parts) - 1
	return strings.Join(parts[:last], ", ") + " and " + parts[last] + ". The design does not state them, and a load balancer without a listener receives no traffic. Add them before you deploy"
}
