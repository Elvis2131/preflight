package generate

import (
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
	"preflight/providers"
)

// structCtx is what a structural emitter needs beyond its own node: the generated
// address of every other node, the canvas edges, and the variables file for references
// that cannot be resolved inside the bundle.
type structCtx struct {
	registry providers.Registry

	addrs map[string]string // canvas node ID -> generated resource address
	nodes map[string]core.CanvasNode
	edges []core.CanvasEdge // sorted by ID
	main  *hclwrite.Body
	vars  *hclwrite.Body

	// canWrite reports whether the code has a node, also before every node has its address.
	canWrite func(id string) bool

	declared map[string]string // variable name -> what it was declared for
	err      error             // first variable declared twice
	// writing is the part whose resource is being written.
	writing core.CanvasNode
	// needs lists what the resource being written lacks because the drawing does not say it, or says it twice.
	needs []Unsupported
	// severalVPCs names, by node ID, the VPCs of a part that can be in only one and is drawn in more.
	severalVPCs map[string]string
	// derived holds, by node ID, the arguments whose value was worked out from the drawing and reads like a statement.
	derived map[string]map[string]string
	// wrote holds, by node ID and then by capability key, the arguments a stated value was written as, when none of them reads back
	// under that key: when the code says something else later, the statement no longer counts.
	wrote map[string]map[string]map[string]string
	// beside holds, by node ID, the resources written for a part that belong to it and that nothing reads as a part of their own.
	beside map[string][]string
	// readsBack holds, by node ID, the sizes that ingest reads from a resource written beside a part, so the annotation leaves them out.
	readsBack map[string][]string
	// by holds, by edge ID, the resource that says in Terraform what an arrow says. The arrow counts as long as that resource does.
	by map[string]string
	// companions are the addresses of the resources written beside the nodes (companionFor), and taken every address in use.
	companions map[string]string
	taken      map[string]bool
}

// stillNeeds records that n is written, and what the drawing leaves open about it.
func (c *structCtx) stillNeeds(n core.CanvasNode, what string) {
	c.needs = append(c.needs, Unsupported{NodeID: n.ID, ServiceID: n.ServiceID, Reason: what, Incomplete: true})
}

// notInCode records that the code of n has not taken a value of the drawing, and needs nothing. why is the whole sentence.
func (c *structCtx) notInCode(n core.CanvasNode, why string) {
	c.needs = append(c.needs, Unsupported{NodeID: n.ID, ServiceID: n.ServiceID, Reason: why, Incomplete: true, NotInCode: true})
}

// saidBy records that the resource at this address says what these arrows say.
func (c *structCtx) saidBy(addr string, is func(core.CanvasEdge) bool) {
	for _, e := range c.edges {
		if is(e) && c.by[e.ID] == "" {
			c.by[e.ID] = addr
		}
	}
}

// onOff is a setting the canvas keeps as true or false, as a person says it.
func onOff(stated string) string {
	switch stated {
	case "true":
		return "on"
	case "false":
		return "off"
	}
	return stated
}

// structure writes a node's relationships and structured fields (cidr, routes, rules)
// into its resource, and appends any companion resources (associations, rules) to
// main.tf. name is the node's resource name.
type structure func(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body)

// ref sets arg to targetID's .id when that node is generated, and otherwise to a
// deploy-time variable (ADR-008 §5): the design names a target the bundle cannot hold.
func (c *structCtx) ref(res *hclwrite.Body, owner, arg, targetID string) {
	c.refAttr(res, owner, arg, targetID, "id")
}

// refAttr is ref for a target referenced by another attribute (a subnet group's .name).
func (c *structCtx) refAttr(res *hclwrite.Body, owner, arg, targetID, attr string) {
	if addr, ok := c.addrs[targetID]; ok {
		res.SetAttributeTraversal(arg, attrRef(addr, attr))
		return
	}
	c.input(res, owner, arg, "string")
}

// refList sets arg to a list of the generated targets' .id, or, when none are and the
// argument is required, to a deploy-time list variable.
func (c *structCtx) refList(res *hclwrite.Body, owner, arg string, targets []string, required bool) {
	var ids []hclwrite.Tokens
	for _, t := range targets {
		if addr, ok := c.addrs[t]; ok {
			ids = append(ids, hclwrite.TokensForTraversal(idRef(addr)))
		}
	}
	switch {
	case len(ids) > 0:
		res.SetAttributeRaw(arg, hclwrite.TokensForTuple(ids))
	case required:
		c.input(res, owner, arg, "list(string)")
	}
}

// input makes arg a required deploy-time variable. owner is the Terraform address of
// the resource (or nested block) that takes it.
func (c *structCtx) input(res *hclwrite.Body, owner, arg, typ string) *hclwrite.Body {
	v := varName(owner, arg)
	res.SetAttributeTraversal(arg, varRef(v))
	return c.declare(v, typ, fmt.Sprintf("%s: %s"+notStated, owner, arg))
}

// varName qualifies a variable by its owner's full address, type included: resource
// names are unique only per type, so aws_lb.main and aws_db_instance.main must not
// share main_<arg>.
func varName(owner, arg string) string {
	return strings.ReplaceAll(owner, ".", "_") + "_" + arg
}

// declare appends a variable with its sentence (describe), recording the first name declared twice: Terraform
// rejects the duplicate, so Generate fails rather than write a bundle that cannot
// validate.
func (c *structCtx) declare(name, typ, description string) *hclwrite.Body {
	if prev, ok := c.declared[name]; ok && c.err == nil {
		c.err = fmt.Errorf("generate: variable %q would be declared twice (%q and %q)", name, prev, description)
	}
	c.declared[name] = description
	return appendVariable(c.vars, name, typ, c.describe(name, description))
}

// sole returns the one target of n's outgoing edge of type t whose service is in
// services, or "" when there is none or more than one. Here and below, a second edge to the same node (drawn for
// another purpose) is not a second target.
func (c *structCtx) sole(n core.CanvasNode, t core.EdgeType, services ...string) string {
	var found []string
	for _, e := range c.edges {
		if e.From == n.ID && e.Type == t && hasService(c.nodes[e.To], services) && !contains(found, e.To) {
			found = append(found, e.To)
		}
	}
	if len(found) != 1 {
		return ""
	}
	return found[0]
}

// outgoing lists the targets of n's edges of type t to nodes of service, in edge order.
func (c *structCtx) outgoing(n core.CanvasNode, t core.EdgeType, service string) []string {
	var to []string
	for _, e := range c.edges {
		if e.From == n.ID && e.Type == t && c.nodes[e.To].ServiceID == service && !contains(to, e.To) {
			to = append(to, e.To)
		}
	}
	return to
}

// incoming lists the sources of edges of type t into n from nodes of service, in edge order.
func (c *structCtx) incoming(n core.CanvasNode, t core.EdgeType, service string) []string {
	var from []string
	for _, e := range c.edges {
		if e.To == n.ID && e.Type == t && c.nodes[e.From].ServiceID == service && !contains(from, e.From) {
			from = append(from, e.From)
		}
	}
	return from
}

// companion appends a resource block after the current one in main.tf.
func (c *structCtx) companion(typ, name string) *hclwrite.Body {
	c.main.AppendNewline()
	res := c.main.AppendNewBlock("resource", []string{typ, name}).Body()
	startName(res, typ, name)
	return res
}

// comment appends an empty line and one of comment, for the reader of the code.
func comment(res *hclwrite.Body, text string) {
	res.AppendNewline()
	res.AppendUnstructuredTokens(hclwrite.Tokens{{Type: hclsyntax.TokenComment, Bytes: []byte("# " + text + "\n")}})
}

var networkStructure = map[string]structure{
	"aws_vpc": func(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
		placement(c, n, res)
	},
	"aws_subnet": func(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
		vpcID(c, n, res)
		placement(c, n, res)
		if tables := c.outgoing(n, core.EdgeTypeDependsOn, "aws_route_table"); len(tables) > 1 {
			c.stillNeeds(n, "one route table. The drawing gives it "+c.names(tables)+", and a subnet uses one at a time")
		}
		if acls := c.outgoing(n, core.EdgeTypeDependsOn, "aws_network_acl"); len(acls) > 1 {
			c.stillNeeds(n, "one network ACL. The drawing gives it "+c.names(acls)+", and a subnet uses one at a time. Until it has one, it uses the default one of its VPC")
		}
	},
	"aws_internet_gateway": func(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
		vpcID(c, n, res)
	},
	"aws_nat_gateway": natGateway,
	"aws_route_table": func(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
		vpcID(c, n, res)
		for i, r := range n.Routes {
			blk := res.AppendNewBlock("route", nil).Body()
			blk.SetAttributeValue("cidr_block", cty.StringVal(r.DestinationCIDR))
			c.ref(blk, fmt.Sprintf("%s.route_%d", c.addrs[n.ID], i), routeTargetArg[c.nodes[r.Target].ServiceID], r.Target)
		}
		for _, subnet := range c.incoming(n, core.EdgeTypeDependsOn, "aws_subnet") {
			// "A subnet can only be associated with one route table at a time" (Amazon VPC User Guide, subnet-route-tables.html,
			// fetched 2026-12-26). Two are two answers, so neither is written.
			if len(c.outgoing(c.nodes[subnet], core.EdgeTypeDependsOn, "aws_route_table")) > 1 {
				continue
			}
			an := name + "_" + resourceName(subnet, "aws_subnet")
			assoc := c.companion("aws_route_table_association", an)
			c.ref(assoc, "aws_route_table_association."+an, "subnet_id", subnet)
			assoc.SetAttributeTraversal("route_table_id", idRef(c.addrs[n.ID]))
		}
	},
	"aws_security_group": func(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
		vpcID(c, n, res)
		// Every rule is a standalone aws_security_group_rule: the provider documents
		// inline rules and rule resources as conflicting on one group, and inline
		// cross-group references can form cycles.
		for i, r := range n.SecurityGroupRules {
			rn := fmt.Sprintf("%s_%s_%d", name, r.Direction, i)
			rule := c.companion("aws_security_group_rule", rn)
			rule.SetAttributeValue("type", cty.StringVal(r.Direction))
			rule.SetAttributeValue("protocol", cty.StringVal(r.Protocol))
			rule.SetAttributeValue("from_port", cty.NumberIntVal(int64(r.FromPort)))
			rule.SetAttributeValue("to_port", cty.NumberIntVal(int64(r.ToPort)))
			rule.SetAttributeTraversal("security_group_id", idRef(c.addrs[n.ID]))
			if len(r.CIDRBlocks) > 0 {
				rule.SetAttributeValue("cidr_blocks", stringList(r.CIDRBlocks))
			}
			if r.SourceSecurityGroup != "" {
				c.ref(rule, "aws_security_group_rule."+rn, "source_security_group_id", r.SourceSecurityGroup)
			}
		}
	},
	"aws_network_acl": func(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
		vpcID(c, n, res)
		// "a subnet can be associated with only one network ACL at a time. When you associate a network ACL with a subnet, the
		// previous association is removed." (Amazon VPC User Guide, vpc-network-acls.html, fetched 2026-12-26) With two in the
		// drawing, the last one to be made would win, so neither is written.
		subnets := slices.DeleteFunc(c.incoming(n, core.EdgeTypeDependsOn, "aws_subnet"), func(subnet string) bool {
			return len(c.outgoing(c.nodes[subnet], core.EdgeTypeDependsOn, "aws_network_acl")) > 1
		})
		c.refList(res, c.addrs[n.ID], "subnet_ids", subnets, false)
		for _, r := range n.NACLRules {
			blk := res.AppendNewBlock(r.Direction, nil).Body()
			blk.SetAttributeValue("rule_no", cty.NumberIntVal(int64(r.Number)))
			blk.SetAttributeValue("protocol", cty.StringVal(r.Protocol))
			blk.SetAttributeValue("action", cty.StringVal(r.Action))
			blk.SetAttributeValue("cidr_block", cty.StringVal(r.CIDRBlock))
			blk.SetAttributeValue("from_port", cty.NumberIntVal(int64(r.FromPort)))
			blk.SetAttributeValue("to_port", cty.NumberIntVal(int64(r.ToPort)))
		}
	},
}

// routeTargetArg is the aws_route_table route{} argument for each target the generator
// can emit. Routes to anything else make the route table unsupported (planNode).
var routeTargetArg = map[string]string{
	"aws_internet_gateway": "gateway_id",
	"aws_nat_gateway":      "nat_gateway_id",
}

// placement writes cidr_block and availability_zone; a VPC or subnet with no CIDR in
// the design takes it at deploy time rather than a made-up range.
func placement(c *structCtx, n core.CanvasNode, res *hclwrite.Body) {
	if n.CIDRBlock != "" {
		res.SetAttributeValue("cidr_block", cty.StringVal(n.CIDRBlock))
	} else {
		c.input(res, c.addrs[n.ID], "cidr_block", "string")
	}
	if n.AvailabilityZone != "" {
		res.SetAttributeValue("availability_zone", cty.StringVal(n.AvailabilityZone))
	}
}

func idRef(addr string) hcl.Traversal { return attrRef(addr, "id") }

func attrRef(addr, attr string) hcl.Traversal {
	typ, name, _ := strings.Cut(addr, ".")
	return hcl.Traversal{hcl.TraverseRoot{Name: typ}, hcl.TraverseAttr{Name: name}, hcl.TraverseAttr{Name: attr}}
}

func stringList(ss []string) cty.Value {
	vals := make([]cty.Value, len(ss))
	for i, s := range ss {
		vals[i] = cty.StringVal(s)
	}
	return cty.ListVal(vals)
}

func hasService(n core.CanvasNode, services []string) bool {
	for _, s := range services {
		if n.ServiceID == s {
			return true
		}
	}
	return false
}
