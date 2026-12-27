package generate

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
	"preflight/providers"
)

// loadBalancer writes a load balancer and what makes it pass a request on: a listener, a target group, and one attachment
// for each target the drawing has an arrow to. "If your load balancer has no listeners, it can't receive traffic from
// clients" (Elastic Load Balancing, load-balancer-listeners.html).
//
// The ports are not on the arrow. They come from the security groups when those give exactly one answer, and are inputs
// when they do not. A health check is not written: the drawing states none, and AWS has a default for each part of it.
func loadBalancer(c *structCtx, n core.CanvasNode, name string, res *hclwrite.Body) {
	owner := c.addrs[n.ID]
	thisCopy := c.thisCopy(n)
	nameWithCode(res, name, thisCopy)
	c.refList(res, owner, "subnets", c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet"), true)
	c.refList(res, owner, "security_groups", c.outgoing(n, core.EdgeTypeDependsOn, "aws_security_group"), false)
	if n.Capability["internal"] != "true" {
		// "With an internet-facing load balancer, only VPCs with an internet gateway are available for selection."
		// (Elastic Load Balancing, create-application-load-balancer.html) "You can't detach an internet gateway if the VPC has
		// resources with associated public IP addresses" (vpc/latest/userguide/delete-igw.html). Both fetched 2026-12-26.
		c.waitForInternetGateway(n, res)
	}

	to := c.passesOn(n)
	if len(to.targets) == 0 {
		return
	}
	group, _ := c.companionFor("aws_lb_target_group", n.ID)
	c.listener(n, to, group)

	g := c.companionAt(group)
	kind := `"` + to.kind + `"`
	if to.kind == targetFunction {
		nameWithCode(g, name, thisCopy, kind)
		g.SetAttributeValue("target_type", cty.StringVal(to.kind))
		c.functionTarget(n, to.targets[0], group)
		return
	}
	nameWithCode(g, name) // its place in the code; what it is made of comes below
	g.SetAttributeValue("target_type", cty.StringVal(to.kind))
	port := c.targetPort(n, to)
	c.portAndProtocol(g, owner, "target_port", "target_protocol", port, to.typ, "its targets listen on", "its targets speak")
	if vpc := c.vpcOf(n); vpc != "" {
		c.ref(g, owner, "vpc_id", vpc)
	} else {
		c.input(g, owner, "vpc_id", "string")
	}
	of := []string{thisCopy, kind, written(g, "port"), written(g, "protocol")}
	if vpc := written(g, "vpc_id"); vpc != thisCopy { // another VPC takes another target group
		of = append(of, vpc)
	}
	nameWithCode(g, name, of...)
	// "You can delete a target group if it is not referenced by any actions." (Elastic Load Balancing API Reference,
	// DeleteTargetGroup, fetched 2026-12-26) Its port and protocol are "Forces new resource" (Terraform AWS provider,
	// aws_lb_target_group), so a change of either would end in an error halfway.
	comment(g, "A new one is made before the old one goes: AWS deletes none that the listener still uses.")
	g.AppendNewBlock("lifecycle", nil).Body().SetAttributeValue("create_before_destroy", cty.True)
	for _, t := range to.targets {
		addr, _ := c.companionFor("aws_lb_target_group_attachment", n.ID, t)
		a := c.companionAt(addr)
		a.SetAttributeTraversal("target_group_arn", attrRef(group, "arn"))
		a.SetAttributeTraversal("target_id", idRef(c.addrs[t]))
	}
}

// thisCopy is an expression with another value in each copy of the design, for a name that cannot be used twice in an account:
// "This name must be unique per region per account" (Elastic Load Balancing API Reference, CreateLoadBalancer, Name, fetched
// 2026-12-27). It is the ID of the VPC. A drawing without one gets a number of its own, which stays the same as long as the
// state does.
func (c *structCtx) thisCopy(n core.CanvasNode) string {
	if addr := c.addrs[c.vpcOf(n)]; addr != "" {
		return addr + ".id"
	}
	addr, isNew := c.companionFor("terraform_data")
	if isNew {
		c.main.AppendNewline()
		c.main.AppendUnstructuredTokens(hclwrite.Tokens{{Type: hclsyntax.TokenComment, Bytes: []byte(
			"# Its ID is another one in each copy of this design. Names that AWS takes only once in an account are made with it.\n")}})
		c.main.AppendNewBlock("resource", strings.SplitN(addr, ".", 2))
	}
	c.beside[n.ID] = append(c.beside[n.ID], addr)
	return addr + ".id"
}

const (
	targetFunction = "lambda"
	certificate    = "the ARN of the certificate its listener shows, such as arn:aws:acm:us-east-1:123456789012:certificate/01234567-89ab-cdef-0123-456789abcdef."
)

// listener is where clients reach the load balancer. It passes everything to the one target group.
func (c *structCtx) listener(n core.CanvasNode, to passing, group string) {
	owner := c.addrs[n.ID]
	addr, _ := c.companionFor("aws_lb_listener", n.ID)
	l := c.companionAt(addr)
	l.SetAttributeTraversal("load_balancer_arn", attrRef(owner, "arn"))
	protocol := c.portAndProtocol(l, owner, "listener_port", "listener_protocol", c.listenerPort(n), to.typ, "it listens on", "its clients speak")
	c.securityPolicy(l, n, protocol)
	arg := varName(owner, "certificate_arn")
	switch {
	case protocol == "":
		l.SetAttributeTraversal("certificate_arn", varRef(arg))
		c.declare(arg, "string", fmt.Sprintf("%s: %s It is needed for %s, and left out for any other protocol.", owner, certificate, listOf(c.lb(n).NeedCertificate, "and"))).
			SetAttributeValue("default", cty.NullVal(cty.String))
	case slices.Contains(c.lb(n).NeedCertificate, protocol):
		l.SetAttributeTraversal("certificate_arn", varRef(arg))
		c.declare(arg, "string", owner+": "+certificate)
	}
	action := l.AppendNewBlock("default_action", nil).Body()
	action.SetAttributeValue("type", cty.StringVal("forward"))
	action.SetAttributeTraversal("target_group_arn", attrRef(group, "arn"))
}

// securityPolicy writes which versions of TLS the listener accepts. The design does not state it, and left out it is not left
// open: "The default security policy is ELBSecurityPolicy-2016-08" for a listener made by code (Elastic Load Balancing,
// describe-ssl-policies.html), which takes TLS 1.0. So it is a variable with the policy AWS recommends as its default.
func (c *structCtx) securityPolicy(l *hclwrite.Body, n core.CanvasNode, protocol string) {
	lb, owner := c.lb(n), c.addrs[n.ID]
	if protocol != "" && !slices.Contains(lb.NeedCertificate, protocol) {
		return
	}
	policy := varName(owner, "ssl_policy")
	c.declare(policy, "string", owner+": the TLS versions and ciphers its listener accepts, by the name AWS has for them. The design does not say, and this is the policy AWS recommends.").
		SetAttributeValue("default", cty.StringVal(lb.SecurityPolicy))
	if protocol != "" {
		l.SetAttributeTraversal("ssl_policy", varRef(policy))
		return
	}
	secure := make([]cty.Value, len(lb.NeedCertificate))
	for i, p := range lb.NeedCertificate {
		secure[i] = cty.StringVal(p)
	}
	tokens := hclwrite.TokensForFunctionCall("contains", hclwrite.TokensForValue(cty.TupleVal(secure)), hclwrite.TokensForTraversal(varRef(varName(owner, "listener_protocol"))))
	tokens = append(tokens, &hclwrite.Token{Type: hclsyntax.TokenQuestion, Bytes: []byte("?")})
	tokens = append(tokens, hclwrite.TokensForTraversal(varRef(policy))...)
	tokens = append(tokens, &hclwrite.Token{Type: hclsyntax.TokenColon, Bytes: []byte(":")})
	l.SetAttributeRaw("ssl_policy", append(tokens, hclwrite.TokensForIdentifier("null")...))
}

// functionTarget registers a Lambda function, and lets the load balancer call it: "you must use the add-permission command
// to grant Elastic Load Balancing permission to invoke your Lambda function" (Elastic Load Balancing, lambda-functions.html,
// fetched 2026-12-26). A function has no port.
func (c *structCtx) functionTarget(n core.CanvasNode, function, group string) {
	permission, _ := c.companionFor("aws_lambda_permission", n.ID, function)
	p := c.companionAt(permission)
	p.SetAttributeValue("action", cty.StringVal("lambda:InvokeFunction"))
	p.SetAttributeTraversal("function_name", attrRef(c.addrs[function], "function_name"))
	p.SetAttributeValue("principal", cty.StringVal("elasticloadbalancing.amazonaws.com"))
	p.SetAttributeTraversal("source_arn", attrRef(group, "arn"))

	addr, _ := c.companionFor("aws_lb_target_group_attachment", n.ID, function)
	a := c.companionAt(addr)
	a.SetAttributeTraversal("target_group_arn", attrRef(group, "arn"))
	a.SetAttributeTraversal("target_id", attrRef(c.addrs[function], "arn"))
	// The registration is refused while the function does not let the load balancer in.
	typ, name, _ := strings.Cut(permission, ".")
	a.SetAttributeRaw("depends_on", hclwrite.TokensForTuple([]hclwrite.Tokens{hclwrite.TokensForTraversal(hcl.Traversal{hcl.TraverseRoot{Name: typ}, hcl.TraverseAttr{Name: name}})}))
}

// lb is what the provider data says about load balancers.
func (c *structCtx) lb(n core.CanvasNode) providers.LoadBalancingMapping {
	if m := c.registry[n.ServiceID].LoadBalancing; m != nil {
		return *m
	}
	return providers.LoadBalancingMapping{}
}

// passing is where a load balancer sends what it hears, as far as the drawing says it and the code can.
type passing struct {
	typ     providers.LoadBalancerType
	kind    string   // the target_type all targets have
	targets []string // the nodes that become targets, in the order of their arrows
	missing []string // what the code does not have
}

// notTraffic are the purposes of an arrow from a load balancer that is not about what its clients send.
var notTraffic = []core.ConnectionPurpose{core.PurposeLogOrExport, core.PurposeReplication, core.PurposeAdministration}

// balancerType is the type of a load balancer: what its size says, else its setting, else the one AWS makes.
func (c *structCtx) balancerType(n core.CanvasNode) string {
	setting := c.lb(n).TypeSetting
	kind := strings.TrimSpace(n.Sizing[setting])
	for _, s := range c.registry[n.ServiceID].ServiceSettings {
		if s.Key == setting {
			kind = cmp.Or(kind, strings.TrimSpace(n.ServiceSettings[s.Key]), s.Default)
		}
	}
	return kind
}

func (c *structCtx) passesOn(n core.CanvasNode) passing {
	var p passing
	lb, kind := c.lb(n), c.balancerType(n)
	const parts = "its listener, its target group and the targets attached to it"
	typ, ok := lb.Types[kind]
	if !ok {
		p.missing = []string{fmt.Sprintf("%s. Preflight writes them for load balancers of the type %s, and this one is %q", parts, listOf(sortedKeys(lb.Types), "or"), kind)}
		return p
	}
	p.typ = typ

	kinds := map[string]bool{}
	var none []string
	arrows := false
	for _, e := range c.edges {
		if e.From != n.ID || e.Type != core.EdgeTypeRoutesTo || slices.Contains(p.targets, e.To) || slices.Contains(notTraffic, e.Purpose) || c.attachesFirewall(e) {
			continue
		}
		arrows = true
		t := c.nodes[e.To]
		registered := typ.TargetTypes[t.ServiceID]
		switch here, there := c.vpcOf(n), c.vpcOf(t); {
		case registered == "":
			none = append(none, fmt.Sprintf("%s, which is no kind of target that Preflight can attach to this load balancer", c.name(t.ID)))
		case c.addrs[t.ID] == "":
			none = append(none, fmt.Sprintf("%s, which is not in the code", c.name(t.ID)))
		case registered != targetFunction && here != "" && there != "" && here != there:
			// "You can't register instances by instance ID if they are in a VPC that is peered to the load balancer VPC"
			// (Elastic Load Balancing, load-balancer-target-groups.html, fetched 2026-12-26)
			none = append(none, fmt.Sprintf("%s, which is in another VPC. AWS takes it there by its address only", c.name(t.ID)))
		default:
			p.targets = append(p.targets, t.ID)
			kinds[registered], p.kind = true, registered
		}
	}
	if len(kinds) > 1 || (p.kind == targetFunction && len(p.targets) > 1) {
		// "You can't specify targets for a target group using more than one target type." "You can register one Lambda
		// function per target group." So this takes several target groups, and rules that choose between them.
		p.missing = []string{fmt.Sprintf("%s. It sends to %s. AWS keeps those in separate target groups, and the design does not state which request goes to which", parts, c.names(p.targets))}
		p.targets = nil
		return p
	}
	switch {
	case !arrows:
		p.missing = []string{parts + ". The drawing has no arrow from it to a target, and a load balancer without a listener receives no traffic. Draw the arrow, or add them before you deploy"}
	case len(p.targets) == 0:
		p.missing = []string{parts + ". It sends to " + strings.Join(none, "; and to ")}
	case len(none) > 0:
		p.missing = []string{"as a target: " + strings.Join(none, "; and ")}
	}
	return p
}

func loadBalancerNeeds(c *structCtx, n core.CanvasNode) string {
	return sentences(c.passesOn(n).missing)
}

// portAnswer is a port the security groups give, or why they do not give one.
type portAnswer struct {
	port int
	why  string
}

// listenerPort is the port clients may come in on: what the security groups of the load balancer let in.
func (c *structCtx) listenerPort(n core.CanvasNode) portAnswer {
	groups := c.outgoing(n, core.EdgeTypeDependsOn, "aws_security_group")
	if len(groups) == 0 {
		return portAnswer{why: "it has no security group"}
	}
	in, only := openPorts(c.inbound(groups, func(core.CanvasSecurityGroupRule) bool { return true }))
	if only {
		return portAnswer{port: in[0]}
	}
	why := fmt.Sprintf("its security group %s lets in %s", c.names(groups), portList(in))
	if len(in) > 1 && !slices.Contains(in, anyPort) {
		why += ". The code has one listener, so add one for each other port you use"
	}
	return portAnswer{why: why}
}

// signIn are the ports a person signs in to a server on: "TCP 6 22 (SSH)" and "TCP 6 3389 (RDP)" (Amazon EC2 User Guide,
// security-group-rules-reference.html, fetched 2026-12-26). A load balancer that speaks HTTP sends nothing there, so such a port
// is no answer.
var signIn = map[int]string{22: "SSH", 3389: "Remote Desktop"}

// targetPort is the port the targets listen on: what their security groups let in from the load balancer. A rule that
// names the security group of the load balancer says it best. Rules by address count when there is none, and only those
// that hold a subnet of the load balancer.
func (c *structCtx) targetPort(n core.CanvasNode, to passing) portAnswer {
	from := c.outgoing(n, core.EdgeTypeDependsOn, "aws_security_group")
	subnets := c.outgoing(n, core.EdgeTypeContainedIn, "aws_subnet")
	byGroup := func(r core.CanvasSecurityGroupRule) bool { return slices.Contains(from, r.SourceSecurityGroup) }
	byAddress := func(r core.CanvasSecurityGroupRule) bool {
		return slices.ContainsFunc(r.CIDRBlocks, func(cidr string) bool {
			return slices.ContainsFunc(subnets, func(id string) bool { return within(c.nodes[id].CIDRBlock, cidr) })
		})
	}
	var ports []int
	var why []string
	clear := true
	for _, t := range to.targets {
		groups := c.outgoing(c.nodes[t], core.EdgeTypeDependsOn, "aws_security_group")
		rules := c.inbound(groups, byGroup)
		if len(rules) == 0 {
			rules = c.inbound(groups, byAddress)
		}
		in, only := openPorts(rules)
		clear = clear && only
		for _, p := range in {
			if !slices.Contains(ports, p) {
				ports = append(ports, p)
			}
		}
		says := fmt.Sprintf("%s lets it in on %s", c.name(t), portList(in))
		if only && signIn[in[0]] != "" && !slices.Contains(to.typ.Protocols, "TCP") {
			clear, says = false, says+", which is for signing in with "+signIn[in[0]]+", and on no other"
		}
		why = append(why, says)
	}
	if clear && len(ports) == 1 {
		return portAnswer{port: ports[0]}
	}
	return portAnswer{why: strings.Join(why, ", and ")}
}

// inbound lists the inbound rules of some security groups that keep passes.
func (c *structCtx) inbound(groups []string, keep func(core.CanvasSecurityGroupRule) bool) []core.CanvasSecurityGroupRule {
	var out []core.CanvasSecurityGroupRule
	for _, g := range groups {
		for _, r := range c.nodes[g].SecurityGroupRules {
			if r.Direction == "ingress" && keep(r) {
				out = append(out, r)
			}
		}
	}
	return out
}

// anyPort stands in a list of ports for a rule that opens a range, or everything.
const anyPort = -1

// openPorts lists the TCP ports some rules open, in order, and whether that is exactly one.
func openPorts(rules []core.CanvasSecurityGroupRule) (ports []int, only bool) {
	for _, r := range rules {
		port := anyPort
		if r.Protocol == "tcp" && r.FromPort == r.ToPort && r.FromPort > 0 {
			port = r.FromPort
		}
		if !slices.Contains(ports, port) {
			ports = append(ports, port)
		}
	}
	slices.Sort(ports)
	return ports, len(ports) == 1 && ports[0] != anyPort
}

func portList(ports []int) string {
	if len(ports) == 0 {
		return "no port"
	}
	if slices.Contains(ports, anyPort) {
		return "more than a single TCP port"
	}
	names := make([]string, len(ports))
	for i, p := range ports {
		names[i] = fmt.Sprint(p)
	}
	if len(ports) == 1 {
		return "port " + names[0]
	}
	return "ports " + listOf(names, "and")
}

// within reports whether an address range lies in another one. A range that cannot be read lies in none.
func within(inner, outer string) bool {
	in, err := netip.ParsePrefix(inner)
	if err != nil {
		return false
	}
	out, err := netip.ParsePrefix(outer)
	return err == nil && out.Bits() <= in.Bits() && out.Contains(in.Addr())
}

// portAndProtocol writes both arguments, each as what the drawing gives or as an input. It returns the protocol it wrote,
// or "" when that is an input. of and spoken say whose they are, for the person who fills them in.
func (c *structCtx) portAndProtocol(res *hclwrite.Body, owner, portVar, protocolVar string, a portAnswer, typ providers.LoadBalancerType, of, spoken string) string {
	if a.port > 0 {
		res.SetAttributeValue("port", cty.NumberIntVal(int64(a.port)))
	} else {
		v := varName(owner, portVar)
		res.SetAttributeTraversal("port", varRef(v))
		c.declare(v, "number", fmt.Sprintf("%s: the port %s, such as 8080. The drawing leaves it open: %s.", owner, of, a.why))
	}
	if protocol := typ.ProtocolOfPort[a.port]; protocol != "" {
		res.SetAttributeValue("protocol", cty.StringVal(protocol))
		return protocol
	}
	v := varName(owner, protocolVar)
	res.SetAttributeTraversal("protocol", varRef(v))
	c.declare(v, "string", fmt.Sprintf("%s: the protocol %s: %s.", owner, spoken, listOf(typ.Protocols, "or")))
	return ""
}
