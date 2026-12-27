package generate

// What the drawing says without anyone having typed it (ADR-008, amendment of 2026-12-26): the VPC a security group,
// network ACL, route table or gateway belongs to, and the services that may use a role. It is read off the drawing, never
// guessed: an answer is written only when the drawing gives exactly one.

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function/stdlib"

	"preflight/core"
)

const (
	vpcService  = "aws_vpc"
	roleService = "aws_iam_role"
)

// vpcID writes the VPC n belongs to. A drawing that names none, or two, leaves it to the person who deploys and says why.
func vpcID(c *structCtx, n core.CanvasNode, res *hclwrite.Body) {
	if vpc := c.vpcOf(n); vpc != "" {
		c.ref(res, c.addrs[n.ID], "vpc_id", vpc)
		return
	}
	c.input(res, c.addrs[n.ID], "vpc_id", "string")
	vpcs := c.vpcsOf(n)
	if len(vpcs) == 0 {
		c.stillNeeds(n, "a VPC. Nothing in the drawing says which one it belongs to")
		return
	}
	c.severalVPCs[n.ID] = c.names(vpcs)
	c.stillNeeds(n, "one VPC. The drawing puts it in "+c.names(vpcs)+", and it can belong to only one")
}

// vpcOf is the one VPC the drawing puts n in, or "" when it names none or several.
func (c *structCtx) vpcOf(n core.CanvasNode) string {
	if vpcs := c.vpcsOf(n); len(vpcs) == 1 {
		return vpcs[0]
	}
	return ""
}

// ofOneVPC are the parts whose place the drawing also shows by what uses them: they are shared, and seldom lie in a box.
var ofOneVPC = []string{"aws_security_group", "aws_network_acl", "aws_route_table", "aws_internet_gateway", "aws_vpc_endpoint"}

// vpcsOf lists the VPCs the drawing puts n in, sorted by ID: the box it stands in and, for a shared part, those of everything
// that uses it. When that says nothing, it asks what the part is tied to by a rule or a route, and goes on until something
// has a place.
//
// A security group, a network ACL and a route table each belong to one VPC. "You can assign a security group to resources
// created in the same VPC as the security group" (docs.aws.amazon.com/vpc/latest/userguide/vpc-security-groups.html). "You
// can use the default network ACL for your VPC, or you can create a custom network ACL for your VPC with rules similar to your
// security group rules." (vpc-network-acls.html) "Custom route table—A route table that you
// create for your VPC" (RouteTables.html). All fetched 2026-12-26. A rule may name a group of another VPC when the two are
// joined, so a rule counts only for a group that has no place of its own.
func (c *structCtx) vpcsOf(n core.CanvasNode) []string {
	found := map[string]bool{}
	seen := map[string]bool{n.ID: true}
	for next := []string{n.ID}; len(next) > 0 && len(found) == 0; {
		var after []string
		for _, id := range next {
			c.vpcsAround(id, found, map[string]bool{})
			if !hasService(c.nodes[id], ofOneVPC) {
				continue
			}
			for _, e := range c.edges {
				if e.To == id && e.Type == core.EdgeTypeDependsOn {
					c.vpcsAround(e.From, found, map[string]bool{})
				}
			}
			for _, tied := range c.tiedTo(id) {
				if !seen[tied] {
					seen[tied] = true
					after = append(after, tied)
				}
			}
		}
		next = after
	}
	return sortedKeys(found)
}

// vpcsAround collects the VPCs whose box id stands in, directly or through the boxes in between.
func (c *structCtx) vpcsAround(id string, found, seen map[string]bool) {
	if seen[id] {
		return
	}
	seen[id] = true
	for _, e := range c.edges {
		if e.From != id || e.Type != core.EdgeTypeContainedIn {
			continue
		}
		if c.nodes[e.To].ServiceID == vpcService {
			found[e.To] = true
		} else {
			c.vpcsAround(e.To, found, seen)
		}
	}
}

// zoneRegion takes the region out of the name of an availability zone: "The code for an Availability Zone is its Region code
// followed by a letter identifier. For example, us-east-1a." (docs.aws.amazon.com/AWSEC2/latest/UserGuide/
// using-regions-availability-zones.html, fetched 2026-12-26)
var zoneRegion = regexp.MustCompile(`^([a-z]+(?:-[a-z]+)+-[0-9]+)[a-z]$`)

// region declares the region to deploy to. A drawing that names one region, by itself or by its availability zones, gives the
// value. It stays a variable, so that the same code can go somewhere else.
func (c *structCtx) region() {
	c.writing = core.CanvasNode{}
	in := c.drawnRegion()
	if in == "" {
		c.declare("region", "string", "The AWS region to deploy to, such as us-east-1.")
		return
	}
	c.declare("region", "string", "The AWS region to deploy to. The design is drawn in this one.").SetAttributeValue("default", cty.StringVal(in))
}

// drawnRegion is the one region the drawing names, or "" when it names none or several.
func (c *structCtx) drawnRegion() string {
	named := map[string]bool{}
	for id := range c.addrs {
		n := c.nodes[id]
		if r := n.Sizing["region"]; !blank(r) {
			named[r] = true
		}
		if m := zoneRegion.FindStringSubmatch(n.AvailabilityZone); m != nil {
			named[m[1]] = true
		}
	}
	if len(named) != 1 {
		return ""
	}
	return sortedKeys(named)[0]
}

// tiedTo lists what a rule or a route joins id to, in either direction, and what an endpoint uses.
func (c *structCtx) tiedTo(id string) []string {
	var out []string
	names := func(n core.CanvasNode, named string) bool {
		return slices.ContainsFunc(n.SecurityGroupRules, func(r core.CanvasSecurityGroupRule) bool { return r.SourceSecurityGroup == named }) ||
			slices.ContainsFunc(n.Routes, func(r core.CanvasRoute) bool { return r.Target == named })
	}
	for _, other := range sortedKeys(c.nodes) {
		if other != id && (names(c.nodes[id], other) || names(c.nodes[other], id)) {
			out = append(out, other)
		}
	}
	if c.nodes[id].ServiceID == "aws_vpc_endpoint" {
		out = append(out, c.outgoing(c.nodes[id], core.EdgeTypeDependsOn, "aws_route_table")...)
		out = append(out, c.outgoing(c.nodes[id], core.EdgeTypeDependsOn, "aws_security_group")...)
	}
	return out
}

// name is what the person called a part, on one line. names lists several, with the address range where two have the same name.
func (c *structCtx) name(id string) string {
	return cmp.Or(strings.Join(strings.Fields(c.nodes[id].Label), " "), id)
}

func (c *structCtx) names(ids []string) string {
	count := map[string]int{}
	for _, id := range ids {
		count[c.name(id)]++
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		name := c.name(id)
		if cidr := c.nodes[id].CIDRBlock; count[name] > 1 && cidr != "" {
			name += " (" + cidr + ")"
		}
		out = append(out, name)
	}
	if len(out) < 2 {
		return strings.Join(out, "")
	}
	return strings.Join(out[:len(out)-1], ", ") + " and " + out[len(out)-1]
}

// natGateway writes the subnet of a gateway and, for a public one, its address. "You create a public NAT gateway in a public
// subnet and must associate an Elastic IP address with the NAT gateway at creation" and "You can't associate an Elastic IP
// address with a private NAT gateway" (docs.aws.amazon.com/vpc/latest/userguide/vpc-nat-gateway.html, fetched 2026-12-26).
// "Defaults to `public`" (Terraform AWS provider, aws_nat_gateway, connectivity_type). So the address follows from the gateway
// that is drawn, and nobody has to supply one.
func natGateway(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
	owner := c.addrs[n.ID]
	switch subnets := c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet"); len(subnets) {
	case 1:
		c.ref(res, owner, "subnet_id", subnets[0])
	case 0:
		c.input(res, owner, "subnet_id", "string")
		c.stillNeeds(n, "a subnet. The drawing puts it in none")
	default:
		c.input(res, owner, "subnet_id", "string")
		c.stillNeeds(n, "one subnet. The drawing puts it in "+c.names(subnets)+", and it can stand in only one")
	}
	if n.Capability["connectivity_type"] == "private" {
		return
	}
	address := "aws_eip." + name
	res.SetAttributeTraversal("allocation_id", idRef(address))
	c.companion("aws_eip", name).SetAttributeValue("domain", cty.StringVal("vpc"))
	// "To ensure proper ordering, it is recommended to add an explicit dependency on the Internet Gateway for the VPC."
	// (Terraform AWS provider, aws_nat_gateway)
	c.waitForInternetGateway(n, res)
}

// waitForInternetGateway writes the order in which a part on the internet and the internet gateway of its VPC are made, when
// the drawing has one. No other argument says it.
func (c *structCtx) waitForInternetGateway(n core.CanvasNode, res *hclwrite.Body) {
	if gateway := c.internetGatewayOf(n); gateway != "" {
		res.SetAttributeRaw("depends_on", hclwrite.TokensForTuple([]hclwrite.Tokens{hclwrite.TokensForTraversal(attrRef(gateway, "id")[:2])}))
	}
}

// internetGatewayOf is the address of the internet gateway in the VPC of n, or "" when there is not exactly one.
func (c *structCtx) internetGatewayOf(n core.CanvasNode) string {
	vpc := c.vpcOf(n)
	if vpc == "" {
		return ""
	}
	var found []string
	for _, id := range sortedKeys(c.nodes) {
		if g := c.nodes[id]; g.ServiceID == "aws_internet_gateway" && c.addrs[id] != "" && c.vpcOf(g) == vpc {
			found = append(found, c.addrs[id])
		}
	}
	if len(found) != 1 {
		return ""
	}
	return found[0]
}

// roleUsers are the parts drawn as using role n: the names AWS has for their services in a trust policy, and the parts whose
// name is not known.
func (c *structCtx) roleUsers(n core.CanvasNode) (principals, unknown []string) {
	trusted := map[string]string{}
	for _, t := range c.registry[roleService].TrustedBy {
		trusted[t.Service] = t.Principal
	}
	for _, e := range c.edges {
		if e.To != n.ID || e.Type != core.EdgeTypeAuthenticatesVia {
			continue
		}
		if p := trusted[c.nodes[e.From].ServiceID]; p == "" {
			if !slices.Contains(unknown, e.From) {
				unknown = append(unknown, e.From)
			}
		} else if !slices.Contains(principals, p) {
			principals = append(principals, p)
		}
	}
	slices.Sort(principals)
	slices.Sort(unknown)
	return principals, unknown
}

// roleWithoutUsers says why a role cannot be written: a role has to say who may use it, and neither the person nor the drawing does.
func roleWithoutUsers(c *structCtx, n core.CanvasNode) string {
	if !blank(n.Capability["assume_role_policy"]) {
		return ""
	}
	switch principals, unknown := c.roleUsers(n); {
	case len(principals) > 0:
		return ""
	case len(unknown) > 0:
		return "a role has to name the AWS services that may use it, and Preflight does not know that name for " + c.names(unknown)
	}
	return "nothing in the drawing uses this role, so there is no service to give it to"
}

// iamRole writes who may use the role, unless the design states that itself.
func iamRole(c *structCtx, n core.CanvasNode, _ string, res *hclwrite.Body) {
	if !blank(n.Capability["assume_role_policy"]) {
		return
	}
	principals, unknown := c.roleUsers(n)
	names := make([]cty.Value, len(principals))
	for i, p := range principals {
		names[i] = cty.StringVal(p)
	}
	service := cty.TupleVal(names)
	if len(names) == 1 {
		service = names[0]
	}
	policy := cty.ObjectVal(map[string]cty.Value{
		"Version": cty.StringVal("2012-10-17"),
		"Statement": cty.TupleVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{
			"Effect": cty.StringVal("Allow"), "Action": cty.StringVal("sts:AssumeRole"),
			"Principal": cty.ObjectVal(map[string]cty.Value{"Service": service}),
		})}),
	})
	res.SetAttributeRaw("assume_role_policy", hclwrite.TokensForFunctionCall("jsonencode", hclwrite.TokensForValue(policy)))
	text, err := stdlib.JSONEncode(policy)
	if err != nil {
		c.err = cmp.Or(c.err, fmt.Errorf("generate: the policy of %s: %w", c.addrs[n.ID], err))
		return
	}
	c.derived[n.ID] = map[string]string{"assume_role_policy": text.AsString()}
	if len(unknown) > 0 {
		c.stillNeeds(n, "a line that lets "+c.names(unknown)+" use it. Preflight does not know the name AWS has for that service in a role")
	}
}
