package generate

import (
	"github.com/hashicorp/hcl/v2/hclwrite"

	"preflight/core"
)

// lastCopy asks whether AWS keeps a copy of a database when it is deleted. "If SkipFinalSnapshot is disabled, you must specify a
// value for the FinalDBSnapshotIdentifier parameter." (Amazon RDS API Reference, DeleteDBCluster, fetched 2026-12-26) Without an
// answer the code can be applied and never be taken down again. Both answers cost something, data or money, so neither is written
// as if the design had given it: one value holds both.
func lastCopy(c *structCtx, n core.CanvasNode, res *hclwrite.Body) {
	const arg = "final_snapshot_identifier"
	owner := c.addrs[n.ID]
	v := varName(owner, arg)
	c.input(res, owner, arg, "string")
	none := "var." + v + ` == ""`
	res.SetAttributeRaw("skip_final_snapshot", hclwrite.TokensForIdentifier(none))
	res.RemoveAttribute(arg)
	res.SetAttributeRaw(arg, hclwrite.TokensForIdentifier(none+" ? null : var."+v))
}

// databaseRole says that a role is drawn on a database and is not attached to it. AWS wants to know what for: "FeatureName The
// name of the feature for the DB instance that the IAM role is to be associated with." (Amazon RDS API Reference,
// AddRoleToDBInstance, where it is required, and AddRoleToDBCluster, fetched 2026-12-26)
func (c *structCtx) databaseRole(n core.CanvasNode) {
	if roles := c.outgoing(n, core.EdgeTypeAuthenticatesVia, roleService); len(roles) > 0 {
		c.stillNeeds(n, "the link to its role "+c.names(roles)+". AWS attaches a role to a database for one feature, such as loading files from a bucket, and the drawing does not say which")
	}
}
