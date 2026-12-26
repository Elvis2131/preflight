package generate

import (
	"slices"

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
		c.functionNetwork(n, res)
	},
	"aws_iam_role": iamRole,
}

// functionNetwork puts a function in the network. Whether it stands in one is a setting of its own (vpc_attached), and a
// person who draws it in subnets, with a security group, has answered it: that is derived. "You can give your Lambda function
// access to resources hosted in an Amazon VPC by attaching your function to the VPC through the private subnets that contain
// the resources." (AWS Lambda Developer Guide, configuration-vpc.html, fetched 2026-12-26) Half an answer writes nothing, and
// the export says that the function is then outside.
func (c *structCtx) functionNetwork(n core.CanvasNode, res *hclwrite.Body) {
	subnets, groups := c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet"), c.outgoing(n, core.EdgeTypeDependsOn, "aws_security_group")
	if !c.inNetwork(n) {
		const outside = ". Until then the code leaves it outside the network"
		switch {
		case len(subnets) == 0 && len(groups) == 0:
		case !blank(n.ServiceSettings["vpc_attached"]):
			if len(subnets) > 0 {
				c.stillNeeds(n, "one answer to where it stands. The drawing puts it in "+c.names(subnets)+", and its VPC setting says that it is not attached. The code leaves it outside the network")
			}
		case len(groups) == 0:
			c.stillNeeds(n, "a security group. The drawing puts it in "+c.names(subnets)+", and a function in a network has one"+outside)
		default:
			c.stillNeeds(n, "subnets. The drawing gives it "+c.names(groups)+", which counts only in a network, and puts it in no subnet that is in the code"+outside)
		}
		return
	}
	if n.ServiceSettings["vpc_attached"] != "true" {
		c.derived[n.ID] = map[string]string{"vpc_attached": "true"}
	}
	vpc, owner := res.AppendNewBlock("vpc_config", nil).Body(), c.addrs[n.ID]+".vpc_config"
	c.refList(vpc, owner, "subnet_ids", subnets, true)
	c.refList(vpc, owner, "security_group_ids", groups, true)
}

// inNetwork reports whether the code puts a function in a network: the design says so, or draws it in a subnet with a
// security group.
func (c *structCtx) inNetwork(n core.CanvasNode) bool {
	if stated := n.ServiceSettings["vpc_attached"]; !blank(stated) {
		return stated == "true"
	}
	inCode := func(id string) bool { return c.addrs[id] != "" }
	return slices.ContainsFunc(c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet"), inCode) &&
		slices.ContainsFunc(c.outgoing(n, core.EdgeTypeDependsOn, "aws_security_group"), inCode)
}
