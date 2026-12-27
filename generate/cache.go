package generate

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
)

// serverlessCache says why a cache cannot be written: it is another resource than the one the code would have, or AWS makes none
// like it. "If AutomaticFailoverEnabled is true, the value of this parameter must be at least 2." (Amazon ElastiCache API
// Reference, CreateReplicationGroup, NumCacheClusters, fetched 2026-12-26) The Terraform AWS provider asks for
// automatic_failover_enabled when multi_az_enabled is true.
//
// A cache whose subnets the code does not have is left out too. Without a subnet group it would come to stand somewhere else.
func serverlessCache(c *structCtx, n core.CanvasNode) string {
	stated := func(setting string) string { return strings.ToLower(strings.TrimSpace(n.ServiceSettings[setting])) }
	failover := n.Capability["automatic_failover_enabled"] == "true"
	nodes, err := strconv.Atoi(strings.TrimSpace(n.Sizing["count"]))
	switch {
	case stated("deployment") == "serverless":
		return "it is drawn as a serverless cache, and Preflight can write only one with nodes yet"
	case stated("engine") == "memcached":
		return "it is drawn with Memcached, and Preflight can write only a cache with Valkey or Redis OSS yet"
	case n.Capability["multi_az_enabled"] == "true" && !failover:
		return "it is drawn with copies in several zones (Multi-AZ) and without automatic failover, and AWS makes none like that"
	case failover && err == nil && nodes == 1:
		return "it is drawn with automatic failover and one node, and AWS asks for a second node that can take over"
	}
	groups, subnets := c.cachePlace(n)
	switch place := c.names(append(slices.Clone(groups), subnets...)); {
	case len(groups) > 1:
		return "the drawing puts it in the subnet groups " + c.names(groups) + ", and it can stand in only one"
	case place != "" && !slices.ContainsFunc(append(groups, subnets...), c.canWrite):
		return "it stands in " + place + ", which is not in the code"
	}
	return ""
}

const cacheSubnets = "aws_elasticache_subnet_group"

// cachePlace is where a cache is drawn: its subnet groups and its subnets.
func (c *structCtx) cachePlace(n core.CanvasNode) (groups, subnets []string) {
	return c.outgoing(n, core.EdgeTypeContainedIn, cacheSubnets), c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet")
}

// cache writes a replication group: how big it is, the subnets it stands in and who may reach it. AWS takes the subnets through a
// cache subnet group, by its name. One that is written for it has the name of the cache.
func cache(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
	owner := c.addrs[n.ID]
	res.SetAttributeValue("description", cty.StringVal(cmp.Or(strings.Join(strings.Fields(n.Label), " "), name)))
	if blank(n.Sizing["cache_node_type"]) {
		c.input(res, owner, "node_type", "string")
	}
	if limit, ok := c.registry[n.ServiceID].SizingLimit("count"); blank(n.Sizing["count"]) || ok && !limit.Accepts(n.Sizing["count"]) {
		c.input(res, owner, "num_cache_clusters", "number")
	}
	groups, subnets := c.cachePlace(n)
	switch {
	case len(groups) == 1 && c.addrs[groups[0]] != "":
		res.SetAttributeTraversal("subnet_group_name", attrRef(c.addrs[groups[0]], "name"))
	case len(subnets) == 0:
		// "a default subnet group will be available or you can choose to create a new one" (Amazon ElastiCache User Guide,
		// SubnetGroups.Creating.html, fetched 2026-12-27)
		c.stillNeeds(n, "a subnet. The drawing has it in none, and AWS then uses the default subnet group of the account")
	default:
		addr := c.freeAddress(cacheSubnets + "." + name + "_subnets")
		res.SetAttributeTraversal("subnet_group_name", attrRef(addr, "name"))
		g := c.companionAt(addr)
		g.SetAttributeTraversal("name", varRef(varName(owner, "replication_group_id")))
		c.refList(g, addr, "subnet_ids", subnets, true)
	}
	c.refList(res, owner, "security_group_ids", c.outgoing(n, core.EdgeTypeDependsOn, "aws_security_group"), false)
}
