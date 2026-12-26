package core

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"preflight/core/internal/analyse"
)

// crossing is one rule traffic needs at one place: a network ACL, a security group, or a service that has no group yet.
type crossing struct {
	at        string // the network ACL, the security group or the service
	direction string // ingress or egress, as seen from there
	protocol  string
	from, to  int
	cidr      string // the addresses at the other end
	group     string // the security group at the other end, which names it better than its addresses
	peer      string // who is at the other end, for the words
	answers   bool   // it is for the answers, which come back on other ports
	before    int    // the number of the network ACL rule that stops it now, 0 when none does
	arrow     string
}

// traffic looks for rules that stop a drawn connection. The group a service without one gets has to let its connections
// through as well, so with such a service the rules are looked at again as if it had one.
func (s search) traffic(d *sketch) []found {
	all := s.rules(d)
	alone := slices.DeleteFunc(slices.Clone(all), func(p found) bool { return p.Code != "no_security_group" })
	if len(alone) == 0 {
		return all
	}
	grouped := d.copy()
	for _, p := range alone {
		p.repairs[0].apply(grouped)
	}
	return append(alone, slices.DeleteFunc(s.rules(grouped), func(p found) bool { return p.Code == "no_security_group" })...)
}

// rules looks at the rules every drawn connection meets, all of them and not only the first that stops it. Only
// connections the provider documents are looked at, and only where the port is known or does not matter.
func (s search) rules(d *sketch) []found {
	ir := s.Read(d.CanvasDocument)
	run := newDesignRun(ir, s.Services, s.workload)
	var needs []crossing
	noWay := map[string][]string{} // subnets with no way out, and the arrows that need one
	for _, e := range run.trafficArrows() {
		c := run.connection(e)
		if c.Check == nil || c.Check.Verdict != ConnectionPossible || (c.Status != HopBlocked && c.Status != HopNetworkNotChecked) {
			continue
		}
		hop := Hop{From: e.From, To: e.To, Edge: e.Type, Purpose: e.Purpose, Through: drawnThrough(e)}
		ways, _ := waysToCheck(c.Check.Ways, hop)
		openers := openersOf(ways)
		source, _ := findNode(ir, e.From)
		dest, _ := findNode(ir, e.To)
		caller, callee := source, dest
		// Code in the design that finds no way to a service is stopped, whatever else the arrow can stand for as well.
		call := c.Network.ServiceWay
		switch stopped := call != nil && call.Answer == NetworkBlocked; {
		case stopped:
			caller, _ = findNode(ir, call.Caller)
			callee, _ = findNode(ir, call.Service)
		case len(openers) != 1 || openers[0] == OpenerServiceSide:
			continue
		case openers[0] == OpenerTarget:
			caller, callee = dest, source
		}
		t := trafficCheck{search: s, d: d, ir: ir, arrow: e.ID, caller: caller, callee: callee, protocol: "tcp",
			run: hopRun{ir: ir, cat: s.Services, hop: hop, source: source, dest: dest, documented: true, ways: ways}}
		if c.Port != nil && c.Port.Number > 0 {
			t.port, t.protocol = c.Port.Number, c.Port.Protocol
		}
		if t.run.callsProvider(callee) {
			needs = append(needs, t.toProvider(call, noWay)...)
		} else {
			needs = append(needs, t.between()...)
		}
	}
	return append(s.noWayOut(d, ir, noWay), s.missingRules(d, needs)...)
}

// trafficCheck is one connection whose rules are looked at. port is 0 when it is not known.
type trafficCheck struct {
	search
	d              *sketch
	ir             *IR
	run            hopRun
	arrow          string
	caller, callee Node
	protocol       string
	port           int
}

// between lists what a connection between two services of the design is missing.
func (t trafficCheck) between() (needs []crossing) {
	if !requestSimulationCapable(t.caller) || !requestSimulationCapable(t.callee) {
		return nil
	}
	from, unknownFrom := trafficSubnets(t.ir, t.caller.ID)
	to, unknownTo := trafficSubnets(t.ir, t.callee.ID)
	if unknownFrom != "" || unknownTo != "" || !t.oneNetwork(append(slices.Clone(from), to...)) {
		return nil
	}
	ports := []int{t.port}
	if t.port == 0 {
		ports = t.run.portsToTry(t.caller, t.callee)
	}
	for _, a := range from {
		for _, b := range to {
			if a == b {
				continue
			}
			needs = append(needs, t.throughACLs(a, b, ports)...)
		}
	}
	needs = append(needs, t.throughGroup(t.caller.ID, t.callee.ID, "egress", to, ports)...)
	return append(needs, t.throughGroup(t.callee.ID, t.caller.ID, "ingress", from, ports)...)
}

func (t trafficCheck) oneNetwork(subnets []string) bool {
	first, ok := containingVPC(t.ir, subnets[0])
	return ok && !slices.ContainsFunc(subnets, func(s string) bool { v, ok := containingVPC(t.ir, s); return !ok || v != first })
}

// portRange is the ports a rule for this connection has to cover.
func (t trafficCheck) portRange() (int, int) {
	if t.port == 0 {
		return 0, 65535
	}
	return t.port, t.port
}

// throughACLs lists what the network ACLs of two subnets are missing: the request out of one and into the other, and the
// answers the same way back.
func (t trafficCheck) throughACLs(from, to string, ports []int) []crossing {
	ephemeral := []int{analyse.DefaultEphemeralPortFrom, analyse.DefaultEphemeralPortTo}
	low, high := t.portRange()
	var needs []crossing
	add := func(subnet, direction, peer string, ports []int, low, high int, answers, any bool) {
		cidr, ok := subnetCIDR(t.ir, peer)
		if !ok {
			return
		}
		if n, missing := t.aclRule(subnet, direction, cidr, ports, low, high, any); missing {
			n.peer, n.answers = peer, answers
			needs = append(needs, n)
		}
	}
	add(from, "egress", to, ports, low, high, false, t.port == 0)
	add(to, "ingress", from, ports, low, high, false, t.port == 0)
	add(to, "egress", from, ephemeral, ephemeral[0], ephemeral[1], true, false)
	add(from, "ingress", to, ephemeral, ephemeral[0], ephemeral[1], true, false)
	return needs
}

// aclRule is the rule a subnet's network ACL is missing for these ports. With all of them refused counts only when the
// port is not known: then a rule for some port may be the right one.
func (t trafficCheck) aclRule(subnet, direction, cidr string, ports []int, low, high int, all bool) (crossing, bool) {
	acl, ok := ResolveSubnetNACL(t.ir.Nodes, t.ir.Edges, subnet)
	if !ok || t.d.part(acl.Profile.NACLID) != PartNetworkACL {
		return crossing{}, false
	}
	refused, before := 0, 0
	for _, port := range ports {
		decision := EvaluateNACLDirectional(acl.Profile, direction, cidr, t.protocol, port)
		if decision.Allowed {
			continue
		}
		refused++
		if n, err := strconv.Atoi(decision.MatchedRuleNumber); err == nil && (before == 0 || n < before) {
			before = n
		}
	}
	if refused == 0 || (all && refused < len(ports)) {
		return crossing{}, false
	}
	return crossing{at: acl.Profile.NACLID, direction: direction, protocol: t.protocol, from: low, to: high, cidr: cidr, before: before, arrow: t.arrow}, true
}

// throughGroup lists what the security groups of one end are missing for the other end, which uses these subnets.
func (t trafficCheck) throughGroup(id, peer, direction string, subnets []string, ports []int) (needs []crossing) {
	profile := SecurityGroupProfile(t.ir.Nodes, t.ir.Edges, id)
	if len(profile.Unresolved) > 0 {
		return nil
	}
	groups := t.d.joined(id, EdgeTypeDependsOn, PartSecurityGroup)
	peers := t.d.joined(peer, EdgeTypeDependsOn, PartSecurityGroup)
	at := id
	if len(groups) > 0 {
		at = groups[0]
	}
	low, high := t.portRange()
	for _, sub := range subnets {
		cidr, ok := subnetCIDR(t.ir, sub)
		if !ok {
			return nil
		}
		refused := 0
		for _, port := range ports {
			if !analyse.EvaluateDirectional(profile, direction, cidr, peers, t.protocol, port).Allowed {
				refused++
			}
		}
		if refused == 0 || (t.port == 0 && refused < len(ports)) {
			if len(groups) > 0 {
				continue
			}
		}
		n := crossing{at: at, direction: direction, protocol: t.protocol, from: low, to: high, cidr: cidr, peer: peer, arrow: t.arrow}
		if len(peers) > 0 {
			n.group = peers[0]
		}
		needs = append(needs, n)
	}
	return needs
}

// toProvider lists what a call to an address the provider runs is missing on its way to the internet. A call that has a
// private endpoint, or that cannot be followed, has nothing here: what is wrong with an endpoint is said about that. Of
// a call that is drawn through one in another VPC, nothing is.
func (t trafficCheck) toProvider(call *ServiceWay, noWay map[string][]string) (needs []crossing) {
	address := t.run.serviceAddress(t.callee)
	if address == nil || call == nil {
		return nil
	}
	if slices.ContainsFunc(t.ir.Nodes, func(n Node) bool {
		return address.hasEndpoint(endpointOf(t.ir, n.ID).service) && (t.run.hop.Through == "" || !inAnotherVPC(t.ir, n.ID, call.Subnets))
	}) {
		return nil
	}
	t.port, t.protocol = address.Port.Number, "tcp"
	ephemeral := []int{analyse.DefaultEphemeralPortFrom, analyse.DefaultEphemeralPortTo}
	add := func(subnet, direction, cidr, peer string, answers bool) {
		ports, low, high := []int{t.port}, t.port, t.port
		if answers {
			ports, low, high = ephemeral, ephemeral[0], ephemeral[1]
		}
		if n, missing := t.aclRule(subnet, direction, cidr, ports, low, high, false); missing {
			n.peer, n.answers = peer, answers
			needs = append(needs, n)
		}
	}
	for _, sub := range call.Subnets {
		if !leadsOut(t.ir, sub) {
			noWay[sub] = append(noWay[sub], t.arrow)
		}
		add(sub, "egress", anyAddress, "", false)
		add(sub, "ingress", anyAddress, "", true)
		table, _, _ := ResolveSubnetRouteTable(t.ir, sub)
		gateway, _ := defaultRoute(t.ir, table)
		own, okOwn := subnetCIDR(t.ir, sub)
		for _, there := range t.d.joined(gateway, EdgeTypeContainedIn, PartSubnet) {
			if there != sub && okOwn && t.d.part(gateway) == PartAddressGateway {
				add(there, "ingress", own, sub, false)
				add(there, "egress", own, sub, true)
				add(there, "egress", anyAddress, "", false)
				add(there, "ingress", anyAddress, "", true)
			}
		}
	}
	profile := SecurityGroupProfile(t.ir.Nodes, t.ir.Edges, t.caller.ID)
	groups := t.d.joined(t.caller.ID, EdgeTypeDependsOn, PartSecurityGroup)
	if len(profile.Unresolved) == 0 && !analyse.EvaluateDirectional(profile, "egress", anyAddress, nil, t.protocol, t.port).Allowed {
		at := t.caller.ID
		if len(groups) > 0 {
			at = groups[0]
		}
		needs = append(needs, crossing{at: at, direction: "egress", protocol: t.protocol, from: t.port, to: t.port, cidr: anyAddress, peer: t.callee.ID, arrow: t.arrow})
	}
	return needs
}

// missingRules turns what is missing into one problem for each network ACL, each direction of a security group, and each
// service without a group.
func (s search) missingRules(d *sketch, needs []crossing) (out []found) {
	groups := map[string][]crossing{}
	var order []string
	for _, n := range needs {
		key := n.at
		if d.part(n.at) == PartSecurityGroup {
			key += " " + n.direction
		}
		if groups[key] == nil {
			order = append(order, key)
		}
		if !slices.Contains(groups[key], n) {
			groups[key] = append(groups[key], n)
		}
	}
	for _, key := range order {
		same := groups[key]
		switch d.part(same[0].at) {
		case PartNetworkACL:
			out = append(out, s.aclStops(d, same))
		case PartSecurityGroup:
			out = append(out, s.groupStops(d, same))
		default:
			out = append(out, s.noGroup(d, same))
		}
	}
	return out
}

func arrowsIn(needs []crossing) []string {
	var arrows []string
	for _, n := range needs {
		arrows = append(arrows, n.arrow)
	}
	return sortedUnique(arrows)
}

// portsWords is a protocol and its ports the way a rule shows them.
func (n crossing) portsWords() string {
	protocol := strings.ToUpper(n.protocol)
	switch {
	case n.from == 0 && n.to == 65535:
		return protocol + " on every port"
	case n.from == n.to:
		return fmt.Sprintf("%s %d", protocol, n.from)
	}
	return fmt.Sprintf("%s %d-%d", protocol, n.from, n.to)
}

func (s search) aclStops(d *sketch, needs []crossing) found {
	id := needs[0].at
	p := s.problem(ProblemMustFix, "network_acl", id, "acl_order", id)
	p.Arrows = arrowsIn(needs)
	p.Title = fmt.Sprintf("The network ACL %q stops %s", d.name(id), plural(len(p.Arrows), "connection", "connections"))
	var requests, answers []string
	for _, n := range needs {
		where := "the internet"
		if n.peer != "" {
			where = d.name(n.peer)
		}
		if n.answers {
			answers = append(answers, map[string]string{"ingress": "from ", "egress": "to "}[n.direction]+where)
		} else {
			requests = append(requests, n.portsWords()+map[string]string{"ingress": " in from ", "egress": " out to "}[n.direction]+where)
		}
	}
	var why []string
	if len(requests) > 0 {
		why = append(why, "It doesn't let "+joinWith(once(requests), "or")+".")
	}
	if len(answers) > 0 {
		why = append(why, "It doesn't let the answers through "+joinWith(once(answers), "and")+": they come back on ports 1024-65535, and a network ACL needs a rule for them too.")
		if len(requests) == 0 {
			if r, ok := s.Facts.Rules["acl_answers"]; ok {
				p.Source = &r
			}
		}
	}
	p.Why = strings.Join(why, " ")
	label := "Let this traffic through"
	if len(requests) == 0 {
		label = "Let the answers through"
	}
	p.repairs = []repair{{label: label, says: func(before, after *sketch) string {
		had, has := before.node(id).NACLRules, after.node(id).NACLRules
		text := "Adds " + plural(len(has)-len(had), "rule", "rules") + " to " + quote(after.name(id)) + " for these subnets and ports only."
		if !slices.Equal(had, has[:len(had)]) {
			text += " The other rules get new numbers and keep their order."
		}
		return text
	}, apply: func(d *sketch) { d.addACLRules(id, needs) }}}
	return p
}

func quote(name string) string { return "\"" + name + "\"" }

func once(words []string) (out []string) {
	for _, w := range words {
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// addACLRules lets traffic through a network ACL. Each rule gets a free number before the one that stops the traffic now,
// or after all of them when none does. Without a free number the rules that are there get new ones, in the same order.
func (d *sketch) addACLRules(id string, needs []crossing) {
	acl := d.node(id)
	acl.NACLRules = slices.Clone(acl.NACLRules)
	for _, direction := range []string{"ingress", "egress"} {
		numbers := map[int]bool{}
		for _, r := range acl.NACLRules {
			numbers[r.Number] = numbers[r.Number] || r.Direction == direction
		}
		stops, count := 0, 0 // the first rule in the way, and how many have to go before one
		for _, n := range needs {
			if n.direction == direction && n.before > 0 {
				if count++; stops == 0 || n.before < stops {
					stops = n.before
				}
			}
		}
		room := stops - 1
		for number := range numbers {
			if numbers[number] && number < stops {
				room--
			}
		}
		moved := map[int]int{}
		if room < count {
			moved = acl.renumberACLRules(direction)
		}
		for _, n := range needs {
			if n.direction == direction {
				n.before = cmp.Or(moved[n.before], n.before)
				acl.addACLRule(n)
			}
		}
	}
}

// renumberACLRules spreads the numbers of the rules in one direction and returns the new number of each old one.
func (n *CanvasNode) renumberACLRules(direction string) map[int]int {
	var numbers []int
	for _, r := range n.NACLRules {
		if r.Direction == direction && !slices.Contains(numbers, r.Number) {
			numbers = append(numbers, r.Number)
		}
	}
	slices.Sort(numbers)
	moved, step := map[int]int{}, min(100, NACLRuleNumberMax/(len(numbers)+1))
	for i, number := range numbers {
		moved[number] = (i + 1) * step
	}
	for i, r := range n.NACLRules {
		if r.Direction == direction {
			n.NACLRules[i].Number = moved[r.Number]
		}
	}
	return moved
}

func (n *CanvasNode) addACLRule(need crossing) {
	used, last := map[int]bool{}, 0
	for _, r := range n.NACLRules {
		if r.Direction == need.direction {
			used[r.Number] = true
			last = max(last, r.Number)
		}
	}
	number := (last/10 + 1) * 10
	if need.before > 0 {
		for number = need.before - 1; number > 0 && used[number]; number-- {
		}
	}
	if number < NACLRuleNumberMin || number > NACLRuleNumberMax {
		return
	}
	n.NACLRules = append(n.NACLRules, CanvasNACLRule{Direction: need.direction, Number: number, Protocol: need.protocol, FromPort: need.from, ToPort: need.to, CIDRBlock: asStored(need.cidr), Action: "allow"})
}

func (s search) groupStops(d *sketch, needs []crossing) found {
	id, out := needs[0].at, needs[0].direction == "egress"
	none := out && !slices.ContainsFunc(d.node(id).SecurityGroupRules, func(r CanvasSecurityGroupRule) bool { return r.Direction == "egress" })
	var peers, ports, adds []string
	for _, n := range needs {
		peers, ports, adds = append(peers, d.name(n.peer)), append(ports, n.portsWords()), append(adds, n.portsWords())
		if n.cidr == anyAddress && n.group == "" { // the provider runs it, and nobody can say at which address
			adds[len(adds)-1] += " to any address"
		}
	}
	peers, ports, adds = once(peers), once(ports), once(adds)
	rule, code := "group_in", "security_group_in"
	if out {
		rule, code = "group_out", "security_group_out"
	}
	if none {
		rule = "group_out_none"
	}
	p := s.problem(ProblemMustFix, code, id, rule, id)
	p.Arrows = arrowsIn(needs)
	r := repair{label: "Let " + joinWith(peers, "and") + " in"}
	switch {
	case none:
		p.Title = fmt.Sprintf("The security group %q lets nothing out", d.name(id))
		p.Why = fmt.Sprintf("It has no rule for traffic that leaves, so nothing reaches %s.", joinWith(peers, "or"))
		r.label = "Let traffic out to " + joinWith(peers, "and")
	case out:
		p.Title = fmt.Sprintf("The security group %q doesn't let traffic out to %s", d.name(id), joinWith(peers, "and"))
		p.Why = "Its rules for traffic that leaves don't cover " + joinWith(ports, "and") + " to there."
		r.label = "Let traffic out to " + joinWith(peers, "and")
	default:
		p.Title = fmt.Sprintf("The security group %q doesn't let %s in", d.name(id), joinWith(peers, "and"))
		p.Why = "It has no rule for " + joinWith(ports, "and") + " from there."
	}
	r.says = func(before, after *sketch) string {
		added := len(after.node(id).SecurityGroupRules) - len(before.node(id).SecurityGroupRules)
		return fmt.Sprintf("Adds %s to %s: %s, and nothing more.", plural(added, "rule", "rules"), quote(after.name(id)), joinWith(adds, "and"))
	}
	r.apply = func(d *sketch) {
		for _, n := range needs {
			d.addGroupRule(id, n.groupRule(d))
		}
	}
	p.repairs = []repair{r}
	if none {
		p.repairs = append(p.repairs, repair{label: "Let all traffic out", says: says("Adds the rule " + s.Facts.Provider + " gives a new group: everything may leave. What comes in stays as it is."),
			apply: func(d *sketch) { d.addGroupRule(id, everythingOut()) }})
	}
	return p
}

// everythingOut is the rule a new security group has.
func everythingOut() CanvasSecurityGroupRule {
	return CanvasSecurityGroupRule{Direction: "egress", Protocol: allProtocols, CIDRBlocks: []string{anyAddress}}
}

// asStored is a range with the address it starts at, which is what the provider makes of any other.
func asStored(cidr string) string {
	if r, ok := analyse.ParseRange(cidr); ok {
		return r.Masked().String()
	}
	return cidr
}

// groupRule is the rule for a crossing: for the security group at the other end where there is one, and for its
// addresses otherwise.
func (n crossing) groupRule(d *sketch) CanvasSecurityGroupRule {
	r := CanvasSecurityGroupRule{Direction: n.direction, Protocol: n.protocol, FromPort: n.from, ToPort: n.to}
	if d.node(n.group) != nil {
		r.SourceSecurityGroup = n.group
	} else {
		r.CIDRBlocks = []string{asStored(n.cidr)}
	}
	return r
}

func (d *sketch) addGroupRule(id string, rule CanvasSecurityGroupRule) {
	group := d.node(id)
	same := func(r CanvasSecurityGroupRule) bool {
		return r.Direction == rule.Direction && r.Protocol == rule.Protocol && r.FromPort == rule.FromPort && r.ToPort == rule.ToPort &&
			r.SourceSecurityGroup == rule.SourceSecurityGroup && slices.Equal(r.CIDRBlocks, rule.CIDRBlocks)
	}
	if !slices.ContainsFunc(group.SecurityGroupRules, same) {
		group.SecurityGroupRules = append(slices.Clone(group.SecurityGroupRules), rule)
	}
}

// noGroup is the problem of a service whose traffic meets no security group at all.
func (s search) noGroup(d *sketch, needs []crossing) found {
	id := needs[0].at
	p := s.problem(ProblemMustFix, "no_security_group", id, "group_needed", id)
	p.Arrows = arrowsIn(needs)
	p.Title = d.name(id) + " has no security group"
	p.Why = "Everything in a network has one, and it says what may come in and go out. Without it nobody can tell."
	var callers, ports []string
	for _, n := range needs {
		if n.direction == "ingress" {
			callers, ports = append(callers, d.name(n.peer)), append(ports, n.portsWords())
		}
	}
	text := "Draws a group that lets everything out and nothing in."
	if len(callers) > 0 {
		text = fmt.Sprintf("Draws a group that lets %s in on %s, and everything out.", joinWith(once(callers), "and"), joinWith(once(ports), "and"))
	}
	p.repairs = []repair{{label: "Give " + d.name(id) + " a security group", says: says(text), apply: func(d *sketch) {
		if s.joinGroup(d, id) {
			return
		}
		group := d.add("security-group-"+id, d.name(id)+" security group", PartSecurityGroup, nil)
		for _, n := range needs {
			if n.direction == "ingress" {
				d.addGroupRule(group, n.groupRule(d))
			}
		}
		d.addGroupRule(group, everythingOut())
		d.join(EdgeTypeDependsOn, "security_groups", id, group)
	}}}
	return p
}

// joinGroup gives a service the group the starter network has for its kind, and reports whether there is one.
func (s search) joinGroup(d *sketch, id string) bool {
	place, ok := s.Facts.place(*d.node(id))
	group := starterGroups[place.Tier]
	if !ok || d.part(group) != PartSecurityGroup || len(d.joined(id, EdgeTypeDependsOn, PartSecurityGroup)) > 0 {
		return false
	}
	d.join(EdgeTypeDependsOn, "security_groups", id, group)
	return true
}
