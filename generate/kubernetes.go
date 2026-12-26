package generate

import (
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
)

const secretsEncryption = "secrets_envelope_encryption"

// clusterOutside says why a cluster cannot be written: AWS makes none outside a network.
func clusterOutside(c *structCtx, n core.CanvasNode) string {
	if len(c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet")) == 0 {
		return "it stands in no subnet, and AWS asks for two when it makes a cluster"
	}
	return ""
}

// kubernetesCluster writes an EKS cluster: its role, its place in the network and, when the drawing says on which machines and on
// how many, the node group its pods run on.
func kubernetesCluster(c *structCtx, n core.CanvasNode, _ string, res *hclwrite.Body) {
	owner := c.addrs[n.ID]
	res.SetAttributeTraversal("role_arn", c.roleFor(n, "role_arn"))
	network := res.FirstMatchingBlock("vpc_config", nil) // the drawing may state who reaches the control plane, which is in it too
	if network == nil {
		network = res.AppendNewBlock("vpc_config", nil)
	}
	subnets := c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet")
	c.refList(network.Body(), owner, "subnet_ids", subnets, true)
	c.refList(network.Body(), owner, "security_group_ids", c.outgoing(n, core.EdgeTypeDependsOn, "aws_security_group"), false)
	if len(subnets) == 1 {
		// "When you create a cluster, you specify a VPC and at least two subnets that are in different Availability Zones."
		// (Amazon EKS User Guide, network-reqs.html, fetched 2026-12-26)
		c.stillNeeds(n, "a second subnet, in another zone. The drawing puts it in "+c.names(subnets)+", and AWS asks for two")
	}
	if n.Capability[secretsEncryption] == "true" {
		key := varName(owner, "secrets_key_arn")
		encryption := res.AppendNewBlock("encryption_config", nil).Body()
		encryption.SetAttributeValue("resources", stringList([]string{"secrets"}))
		encryption.AppendNewBlock("provider", nil).Body().SetAttributeTraversal("key_arn", varRef(key))
		c.declare(key, "string", owner+": secrets_key_arn"+notStated)
	}

	machine := strings.TrimSpace(n.Sizing["instance_type"])
	count, err := strconv.ParseInt(strings.TrimSpace(n.Sizing["count"]), 10, 64)
	if machine != "" && err == nil {
		addr, _ := c.companionFor("aws_eks_node_group", n.ID)
		g := c.companionAt(addr)
		g.SetAttributeTraversal("cluster_name", attrRef(owner, "name"))
		for _, arg := range []string{"node_role_arn", "ami_type"} { // AWS does not say which image it takes when none is named
			v := varName(owner, arg)
			g.SetAttributeTraversal(arg, varRef(v))
			c.declare(v, "string", owner+": "+arg+notStated)
		}
		c.refList(g, owner, "subnet_ids", subnets, false)
		g.SetAttributeValue("instance_types", stringList([]string{machine}))
		size := g.AppendNewBlock("scaling_config", nil).Body()
		for _, arg := range []string{"desired_size", "min_size", "max_size"} {
			size.SetAttributeValue(arg, cty.NumberIntVal(count))
		}
		return
	}
	c.stillNeeds(n, "what its pods run on: a group of machines, Fargate or EKS Auto Mode. The drawing does not say which")
	var sizes []string
	for _, k := range []string{"instance_type", "count", "task_cpu", "task_memory"} {
		if v := strings.TrimSpace(n.Sizing[k]); v != "" {
			sizes = append(sizes, map[string]string{"instance_type": "the machine ", "count": "how many, ", "task_cpu": "the vCPU, ", "task_memory": "the memory, "}[k]+v)
		}
	}
	if len(sizes) > 0 {
		c.notInCode(n, "Its size in the drawing ("+strings.Join(sizes, "; ")+") is not in the code. What runs in a cluster, and with how much, is set up in Kubernetes")
	}
}
