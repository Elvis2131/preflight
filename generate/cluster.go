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

	lastCopy(c, n, res)
	c.databaseRole(n)

	// The drawing does not say how many instances there are, also when it has the cluster in two zones: "The DB subnet group that
	// you choose for the DB cluster must cover at least two Availability Zones." (Aurora.CreateInstance.html, fetched 2026-12-26)
	// So the number is asked for. Each instance is paid for.
	count := varName(owner, "instance_count")
	c.declare(count, "number", fmt.Sprintf("%s: how many instances the cluster has (not stated by the design — supplied at deploy time)", owner))
	one := c.companionAt(c.freeAddress(typ + "." + name))
	one.SetAttributeTraversal("count", varRef(count))
	one.SetAttributeTraversal("cluster_identifier", idRef(owner))
	one.SetAttributeTraversal("engine", attrRef(owner, "engine"))
	if class := n.Sizing["instance_class"]; !blank(class) {
		one.SetAttributeValue("instance_class", cty.StringVal(class))
	} else {
		class := varName(owner, "instance_class")
		one.SetAttributeTraversal("instance_class", varRef(class))
		c.declare(class, "string", fmt.Sprintf("%s: instance_class of its instances (not stated by the design — supplied at deploy time)", owner))
	}
	if grouped { // "This must match the db_subnet_group_name of the attached aws_rds_cluster" (provider docs)
		one.SetAttributeTraversal("db_subnet_group_name", attrRef(owner, "db_subnet_group_name"))
	}
	// They go to the zones the cluster is drawn in, one after the other, so that a second one is not beside the first.
	var zones []hclwrite.Tokens
	for _, subnet := range c.zonesOf(n) {
		zones = append(zones, hclwrite.TokensForTraversal(attrRef(c.addrs[subnet], "availability_zone")))
	}
	switch len(zones) {
	case 0:
	case 1:
		one.SetAttributeRaw("availability_zone", zones[0])
	default:
		one.SetAttributeRaw("availability_zone", hclwrite.TokensForFunctionCall("element", hclwrite.TokensForTuple(zones), hclwrite.TokensForIdentifier("count.index")))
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
