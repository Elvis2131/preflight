package generate

import (
	"fmt"
	"strings"

	"github.com/hashicorp/hcl/v2/hclwrite"

	"preflight/core"
)

// instance writes an EC2 instance: the subnet and the security groups it is drawn with, and the role it uses. The image
// is never in a drawing, so it is always an input.
func instance(c *structCtx, n core.CanvasNode, _ string, res *hclwrite.Body) {
	owner := c.addrs[n.ID]
	if blank(n.Sizing["instance_type"]) {
		c.input(res, owner, "instance_type", "string")
	}
	if subnet := c.sole(n, core.EdgeTypeContainedIn, "aws_subnet"); subnet != "" {
		c.ref(res, owner, "subnet_id", subnet)
	} else if len(c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet")) > 1 {
		c.input(res, owner, "subnet_id", "string")
	}
	c.refList(res, owner, "vpc_security_group_ids", c.outgoing(n, core.EdgeTypeDependsOn, "aws_security_group"), false)
	c.instanceProfile(n, res)
}

// instanceProfile passes the role an instance uses to it. "Amazon EC2 uses an instance profile as a container for an IAM
// role", and "You can include an IAM role in multiple instance profiles" (Amazon EC2 User Guide,
// iam-roles-for-amazon-ec2.html, fetched 2026-12-26), so instances with the same role share one profile.
func (c *structCtx) instanceProfile(n core.CanvasNode, res *hclwrite.Body) {
	const typ, arg = "aws_iam_instance_profile", "iam_instance_profile"
	role := c.sole(n, core.EdgeTypeAuthenticatesVia, "aws_iam_role")
	if role == "" {
		if len(c.outgoing(n, core.EdgeTypeAuthenticatesVia, "aws_iam_role")) > 1 {
			c.input(res, c.addrs[n.ID], arg, "string")
		}
		return
	}
	addr, ok := c.addrs[role]
	if !ok {
		c.input(res, c.addrs[n.ID], arg, "string")
		return
	}
	profile, isNew := c.companionFor(typ, role)
	res.SetAttributeTraversal(arg, attrRef(profile, "name"))
	if isNew {
		c.companionAt(profile).SetAttributeTraversal("role", attrRef(addr, "name"))
	}
}

// instanceNeeds is what the drawing leaves open for an instance: two answers where it can have one, or no place.
func instanceNeeds(c *structCtx, n core.CanvasNode) string {
	var parts []string
	switch subnets := c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet"); {
	case len(subnets) == 0:
		// "If you don't specify a subnet ID, we choose a default subnet from your default VPC for you." (Amazon EC2 API
		// Reference, RunInstances, fetched 2026-12-26)
		parts = append(parts, "a subnet. The drawing has it in none, and AWS then puts it in the default VPC of the account")
	case len(subnets) > 1:
		parts = append(parts, fmt.Sprintf("one subnet. The drawing has it in %s, and an instance is in one", c.labels(subnets, "and")))
	}
	if roles := c.outgoing(n, core.EdgeTypeAuthenticatesVia, "aws_iam_role"); len(roles) > 1 {
		// "An instance profile can contain only one IAM role." (Amazon EC2 User Guide, same page)
		parts = append(parts, fmt.Sprintf("one role. The drawing gives it %s, and an instance uses one", c.labels(roles, "and")))
	}
	return sentences(parts)
}

// labels are the names of nodes as the person reads them, the last one after the word last.
func (c *structCtx) labels(ids []string, last string) string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = c.label(id)
	}
	return listOf(names, last)
}

func (c *structCtx) label(id string) string {
	if l := c.nodes[id].Label; !blank(l) {
		return l
	}
	return id
}

// companionFor is the address of the companion of type typ that belongs to the nodes of key, and whether it still has to
// be written. Its name is made of theirs, and is never one that is taken.
func (c *structCtx) companionFor(typ string, key ...string) (addr string, isNew bool) {
	id := typ + "\x00" + strings.Join(key, "\x00")
	if addr, ok := c.companions[id]; ok {
		return addr, false
	}
	names := make([]string, len(key))
	for i, k := range key {
		if _, name, ok := strings.Cut(c.addrs[k], "."); ok {
			names[i] = name
		} else {
			names[i] = resourceName(k, c.nodes[k].ServiceID)
		}
	}
	if c.companions == nil {
		c.companions = map[string]string{}
	}
	c.companions[id] = c.freeAddress(typ + "." + strings.Join(names, "_"))
	return c.companions[id], true
}

// freeAddress is the address itself, or with a number when another resource has it. It then counts as taken.
func (c *structCtx) freeAddress(addr string) string {
	if c.taken == nil {
		c.taken = map[string]bool{}
		for _, a := range c.addrs {
			c.taken[a] = true
		}
	}
	free := addr
	for i := 2; c.taken[free]; i++ {
		free = fmt.Sprintf("%s_%d", addr, i)
	}
	c.taken[free] = true
	return free
}

// companionAt appends the companion with this address to main.tf.
func (c *structCtx) companionAt(addr string) *hclwrite.Body {
	typ, name, _ := strings.Cut(addr, ".")
	return c.companion(typ, name)
}

// listOf is "a, b and c".
func listOf(names []string, last string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	end := len(names) - 1
	return strings.Join(names[:end], ", ") + " " + last + " " + names[end]
}

// sentences joins several things a component still needs.
func sentences(parts []string) string { return strings.Join(parts, ". It also needs ") }
