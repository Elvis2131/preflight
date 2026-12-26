package generate

import (
	"fmt"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
)

// databaseCluster writes an Aurora cluster: where it is, who may reach it, and the instances that do its work. "An Amazon
// Aurora DB cluster consists of one or more DB instances and a cluster volume that manages the data for those DB
// instances" (Aurora User Guide, Aurora.Overview.html, fetched 2026-12-26), so a cluster without an instance answers no
// query.
func databaseCluster(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
	const typ = "aws_rds_cluster_instance"
	owner := c.addrs[n.ID]
	grouped := c.databaseSubnets(n, name, res)
	c.refList(res, owner, "vpc_security_group_ids", c.outgoing(n, core.EdgeTypeDependsOn, "aws_security_group"), false)

	write := func(suffix string) *hclwrite.Body {
		one := c.companionAt(c.freeAddress(typ + "." + name + suffix))
		one.SetAttributeTraversal("cluster_identifier", idRef(owner))
		one.SetAttributeTraversal("engine", attrRef(owner, "engine"))
		if class := n.Sizing["instance_class"]; !blank(class) {
			one.SetAttributeValue("instance_class", cty.StringVal(class))
		} else {
			one.SetAttributeTraversal("instance_class", varRef(varName(owner, "instance_class")))
		}
		if grouped { // "This must match the db_subnet_group_name of the attached aws_rds_cluster" (provider docs)
			one.SetAttributeTraversal("db_subnet_group_name", attrRef(owner, "db_subnet_group_name"))
		}
		return one
	}
	if blank(n.Sizing["instance_class"]) {
		c.declare(varName(owner, "instance_class"), "string", fmt.Sprintf("%s: instance_class of its instances (not stated by the design — supplied at deploy time)", owner))
	}
	places := c.zonesOf(n)
	if len(places) == 0 {
		// The drawing does not say how many. A number is not made up for it.
		count := varName(owner, "instance_count")
		c.declare(count, "number", fmt.Sprintf("%s: how many instances the cluster has (not stated by the design — supplied at deploy time)", owner))
		write("").SetAttributeTraversal("count", varRef(count))
		return
	}
	// The drawing puts the cluster in these zones: one instance in each. The first is the writer, and a reader in another
	// zone takes over from it.
	for i, subnet := range places {
		write(fmt.Sprintf("_%d", i+1)).SetAttributeTraversal("availability_zone", attrRef(c.addrs[subnet], "availability_zone"))
	}
}

// zonesOf is one subnet for each availability zone a node is drawn in, in the order of the zones. It is empty when the
// drawing does not say the zone of every subnet, because then it does not say how many there are.
func (c *structCtx) zonesOf(n core.CanvasNode) []string {
	subnets := c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet")
	for _, group := range c.outgoing(n, core.EdgeTypeContainedIn, "aws_db_subnet_group") {
		subnets = append(subnets, c.outgoing(c.nodes[group], core.EdgeTypeContainedIn, "aws_subnet")...)
	}
	in := map[string]string{} // zone -> the first subnet in it
	for _, id := range subnets {
		zone := c.nodes[id].AvailabilityZone
		if blank(zone) || c.addrs[id] == "" {
			return nil
		}
		if in[zone] == "" {
			in[zone] = id
		}
	}
	var out []string
	for _, zone := range sortedKeys(in) {
		out = append(out, in[zone])
	}
	return out
}

// databaseSubnets places a database. AWS takes the subnets of one through a DB subnet group, by its name: the one of the
// design, or one that is written for the subnets the database is drawn in. It reports whether the code has a group.
func (c *structCtx) databaseSubnets(n core.CanvasNode, name string, res *hclwrite.Body) bool {
	if to := c.sole(n, core.EdgeTypeContainedIn, "aws_db_subnet_group"); to != "" {
		c.refAttr(res, c.addrs[n.ID], "db_subnet_group_name", to, "name")
		return true
	}
	subnets := c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet")
	if len(subnets) == 0 {
		return false
	}
	group := c.freeAddress("aws_db_subnet_group." + name + "_subnets")
	res.SetAttributeTraversal("db_subnet_group_name", attrRef(group, "name"))
	c.refList(c.companionAt(group), group, "subnet_ids", subnets, true)
	return true
}
