package generate

import (
	"cmp"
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
func serverlessCache(_ *structCtx, n core.CanvasNode) string {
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
	case failover && err == nil && nodes < 2:
		return "it is drawn with automatic failover and one node, and AWS asks for a second node that can take over"
	}
	return ""
}

// cache writes a replication group: how big it is, the subnets it stands in and who may reach it. AWS takes the subnets through a
// cache subnet group, by its name. One that is written for it has the name of the cache.
func cache(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
	const group = "aws_elasticache_subnet_group"
	owner := c.addrs[n.ID]
	res.SetAttributeValue("description", cty.StringVal(cmp.Or(strings.Join(strings.Fields(n.Label), " "), name)))
	if blank(n.Sizing["cache_node_type"]) {
		c.input(res, owner, "node_type", "string")
	}
	if blank(n.Sizing["count"]) {
		c.input(res, owner, "num_cache_clusters", "number")
	}
	if to := c.sole(n, core.EdgeTypeContainedIn, group); to != "" {
		c.refAttr(res, owner, "subnet_group_name", to, "name")
	} else if subnets := c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet"); len(subnets) > 0 {
		addr := c.freeAddress(group + "." + name + "_subnets")
		res.SetAttributeTraversal("subnet_group_name", attrRef(addr, "name"))
		g := c.companionAt(addr)
		g.SetAttributeTraversal("name", varRef(varName(owner, "replication_group_id")))
		c.refList(g, addr, "subnet_ids", subnets, true)
	}
	c.refList(res, owner, "security_group_ids", c.outgoing(n, core.EdgeTypeDependsOn, "aws_security_group"), false)
}
