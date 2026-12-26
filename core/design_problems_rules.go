package core

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// unreadableRules looks for rules of network ACLs and security groups the provider would not take, and for default
// network ACLs that belong to no network.
func (s search) unreadableRules(d *sketch) (out []found) {
	for _, id := range d.all(PartNetworkACL) {
		out = append(out, s.unreadableACLRules(d, id)...)
	}
	for _, id := range d.all(PartSecurityGroup) {
		out = append(out, s.unreadableGroupRules(d, id)...)
	}
	return append(out, s.defaultACLs(d)...)
}

// badRules is what one network ACL or security group has that the provider would not take, and what becomes of it.
type badRules struct {
	wrong []string // what is wrong with each rule
	said  []string // what the repair does with each
	gone  int      // how many it takes out
	// byHand: one of them may be there to keep traffic out. Only a person can say so, so it is never repaired in passing.
	byHand bool
}

func (s search) unreadableACLRules(d *sketch, id string) []found {
	var u badRules
	kept, lowest, highest := []CanvasNACLRule{}, NACLRuleNumberMax, 0
	for _, r := range d.node(id).NACLRules {
		if r.Number >= NACLRuleNumberMin && r.Number <= NACLRuleNumberMax {
			lowest, highest = min(lowest, r.Number), max(highest, r.Number)
		}
	}
	for _, r := range d.node(id).NACLRules {
		name, fixed := fmt.Sprintf("Rule %d", r.Number), r
		_, problem := readNACLRule(rawACLRule(r))
		if problem != "" {
			u.wrong = append(u.wrong, name+": "+problem)
			if r.Action == "deny" || r.FromPort != 0 || r.ToPort != 0 { // to let everything in is nothing anybody said
				fixed.FromPort, fixed.ToPort = readablePorts(r.FromPort, r.ToPort)
			}
			if meant, ok := meantRange(r.CIDRBlock); ok && rangeTrouble(r.CIDRBlock) != "" {
				fixed.CIDRBlock = meant
			}
			if _, still := readNACLRule(rawACLRule(fixed)); still != "" {
				u.gone++
				text := name + " is taken out."
				if r.Action != "allow" {
					u.byHand, text = true, text+" It may be there to keep traffic out."
				}
				u.said = append(u.said, text)
				continue
			}
			isFor := crossing{protocol: r.Protocol, from: fixed.FromPort, to: fixed.ToPort}.portsWords()
			switch samePorts := r.FromPort == fixed.FromPort && r.ToPort == fixed.ToPort; {
			case samePorts:
				isFor = fixed.CIDRBlock
			case r.CIDRBlock != fixed.CIDRBlock:
				isFor = ruleWords(r.Direction, r.Protocol, fixed.FromPort, fixed.ToPort, fixed.CIDRBlock)
			}
			u.said = append(u.said, fmt.Sprintf("%s is for %s.", name, isFor))
		}
		if r.Number < NACLRuleNumberMin || r.Number > NACLRuleNumberMax {
			u.wrong = append(u.wrong, fmt.Sprintf("the number %d is not from %d to %d", r.Number, NACLRuleNumberMin, NACLRuleNumberMax))
			if r.Number < NACLRuleNumberMin && lowest > NACLRuleNumberMin { // it stays in front of the others, or behind them
				lowest--
				fixed.Number = lowest
			} else {
				highest = min(highest+10, NACLRuleNumberMax)
				fixed.Number = highest
			}
			u.said = append(u.said, fmt.Sprintf("%s gets the number %d.", name, fixed.Number))
		}
		kept = append(kept, fixed)
	}
	kept = u.numbersUsedTwice(kept)
	return s.unreadableProblem(d, id, "network ACL", u, func(n *CanvasNode) { n.NACLRules = slices.Clone(kept) }, func(n *CanvasNode) (added []string) {
		for _, r := range n.NACLRules[min(len(kept), len(n.NACLRules)):] {
			added = append(added, ruleWords(r.Direction, r.Protocol, r.FromPort, r.ToPort, r.CIDRBlock))
		}
		return added
	})
}

// numbersUsedTwice gives rules that share a number one of their own. They are read in the order they stand in, so that is the
// order they keep.
func (u *badRules) numbersUsedTwice(rules []CanvasNACLRule) []CanvasNACLRule {
	out := slices.Clone(rules)
	for _, direction := range []string{"ingress", "egress"} {
		var places []int
		for i, r := range rules {
			if r.Direction == direction {
				places = append(places, i)
			}
		}
		slices.SortStableFunc(places, func(a, b int) int { return cmp.Compare(rules[a].Number, rules[b].Number) })
		same, last := []string{}, 0
		for k, i := range places {
			number := rules[i].Number
			if k > 0 && number == rules[places[k-1]].Number {
				same = append(same, fmt.Sprintf("two %s rules have the number %d", directionName(direction), number))
				if before := rules[places[k-1]]; before.Action != rules[i].Action {
					u.byHand = true // which of the two comes first is for a person to say
				}
			}
			out[i].Number = max(number, last+1)
			last = out[i].Number
		}
		if len(same) == 0 {
			continue
		}
		if last > NACLRuleNumberMax {
			for k, i := range places {
				out[i].Number = (k + 1) * (NACLRuleNumberMax / (len(places) + 1))
			}
		}
		u.wrong = append(u.wrong, once(same)...)
		for _, i := range places {
			if out[i].Number != rules[i].Number {
				u.said = append(u.said, fmt.Sprintf("Rule %d (%s) gets the number %d.", rules[i].Number, aclRuleDoes(rules[i]), out[i].Number))
			}
		}
	}
	return out
}

// aclRuleDoes is what a rule does in a few words: "deny TCP 1024-65535 out to 0.0.0.0/0".
func aclRuleDoes(r CanvasNACLRule) string {
	return r.Action + " " + ruleWords(r.Direction, r.Protocol, r.FromPort, r.ToPort, r.CIDRBlock)
}

func (s search) unreadableGroupRules(d *sketch, id string) []found {
	var u badRules
	kept := []CanvasSecurityGroupRule{}
	for i, r := range d.node(id).SecurityGroupRules {
		name, noGroup := fmt.Sprintf("Rule %d in the list", i+1), r.SourceSecurityGroup != "" && d.node(r.SourceSecurityGroup) == nil
		_, was := readSGRule(rawGroupRule(r))
		if was == "" && noGroup {
			was = "it names a security group that is not in this design"
		}
		if was == "" {
			kept = append(kept, r)
			continue
		}
		u.wrong = append(u.wrong, name+": "+was)
		if r.FromPort != 0 || r.ToPort != 0 { // with no port it would let everything through, which nobody said
			r.FromPort, r.ToPort = readablePorts(r.FromPort, r.ToPort)
			if _, still := readSGRule(rawGroupRule(r)); still == "" && !noGroup {
				kept = append(kept, r)
				u.said = append(u.said, fmt.Sprintf("%s is for %s.", name, crossing{protocol: r.Protocol, from: r.FromPort, to: r.ToPort}.portsWords()))
				continue
			}
		}
		u.gone++
		u.said = append(u.said, name+" is taken out.")
	}
	return s.unreadableProblem(d, id, "security group", u, func(n *CanvasNode) { n.SecurityGroupRules = slices.Clone(kept) }, func(n *CanvasNode) (added []string) {
		for _, r := range n.SecurityGroupRules[min(len(kept), len(n.SecurityGroupRules)):] {
			added = append(added, ruleWords(r.Direction, r.Protocol, r.FromPort, r.ToPort, cmp.Or(d.name(r.SourceSecurityGroup), strings.Join(r.CIDRBlocks, ", "))))
		}
		return added
	})
}

// ruleWords is a rule the way a sentence names it.
func ruleWords(direction, protocol string, from, to int, other string) string {
	way := " in from "
	if direction == "egress" {
		way = " out to "
	}
	return crossing{protocol: protocol, from: from, to: to}.portsWords() + way + other
}

// unreadableProblem is the problem of the rules in u. clean leaves the ones that can be read. Where one goes, the repair
// adds what the drawn connections need of it, and added names that.
func (s search) unreadableProblem(d *sketch, id, kind string, u badRules, clean func(*CanvasNode), added func(*CanvasNode) []string) []found {
	if len(u.wrong) == 0 {
		return nil
	}
	p := s.problem(ProblemMustFix, "rule_unreadable", id, "", id)
	if r, ok := s.Facts.Rules["acl_number"]; ok && slices.ContainsFunc(u.wrong, func(w string) bool { return strings.HasPrefix(w, "the number") }) {
		p.Source = &r
	}
	if r, ok := s.Facts.Rules["acl_number_used"]; ok && slices.ContainsFunc(u.wrong, func(w string) bool { return strings.HasPrefix(w, "two ") }) {
		p.Source = &r
	}
	p.Title = fmt.Sprintf("The %s %q has a rule %s would not take", kind, d.name(id), s.Facts.Provider)
	if len(u.wrong) > 1 {
		p.Title = fmt.Sprintf("The %s %q has %d rules %s would not take", kind, d.name(id), len(u.wrong), s.Facts.Provider)
	}
	p.Why = upperFirst(strings.Join(u.wrong, ". ")) + "."
	p.Arrows = s.arrowsUnder(d, id)
	p.byHand = u.byHand
	// What is needed is worked out here, where the ranges are as they will be, and not when the repair is applied.
	after := d.copy()
	clean(after.node(id))
	var needed []repair
	if u.gone > 0 {
		for _, missing := range s.traffic(after) {
			if missing.About[0] != id {
				continue
			}
			add := missing.repairs[0]
			if missing.adds.apply != nil {
				add = missing.adds
			}
			needed = append(needed, add)
		}
	}
	apply := func(d *sketch) {
		clean(d.node(id))
		for _, r := range needed {
			r.apply(d)
		}
	}
	after = d.copy()
	apply(after)
	label := "Repair the rule"
	if u.gone == len(u.said) && len(added(after.node(id))) == 0 {
		label = "Remove the rule"
	}
	if len(u.wrong) > 1 {
		label += "s"
	}
	p.repairs = []repair{{label: label, apply: apply, says: func(_, after *sketch) string {
		text := strings.Join(u.said, " ")
		if new := added(after.node(id)); len(new) > 0 {
			text += " In its place comes what your connections need: " + joinWith(new, "and") + "."
		}
		return text + " The other rules stay as they are."
	}}}
	return []found{p}
}

// arrowsUnder are the arrows of the services a security group or network ACL is for.
func (s search) arrowsUnder(d *sketch, id string) []string {
	var under []string
	for _, e := range d.Edges {
		if e.Type == EdgeTypeDependsOn && e.To == id {
			under = append(under, e.From)
		}
	}
	return s.arrowsOf(d, under)
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// readablePorts fills in the ports of a rule: with none every port, with one that one, and the lower one first.
func readablePorts(from, to int) (int, int) {
	switch {
	case from == 0 && to == 0:
		return 0, 65535
	case to == 0:
		return from, from
	case from > to:
		return to, from
	}
	return from, to
}

// rawACLRule and rawGroupRule are a drawn rule as the checks read it: a port of 0 is one nobody stated.
func rawACLRule(r CanvasNACLRule) map[string]any {
	raw := map[string]any{"direction": r.Direction, "number": r.Number, "protocol": r.Protocol, "cidr": r.CIDRBlock}
	if r.Action != "" {
		raw["allow"] = r.Action == "allow"
	}
	return withPorts(raw, r.FromPort, r.ToPort)
}

func rawGroupRule(r CanvasSecurityGroupRule) map[string]any {
	raw := map[string]any{"direction": r.Direction, "protocol": r.Protocol, "source_security_group": r.SourceSecurityGroup, "cidr_blocks": r.CIDRBlocks}
	return withPorts(raw, r.FromPort, r.ToPort)
}

func withPorts(raw map[string]any, from, to int) map[string]any {
	if from != 0 {
		raw["from_port"] = from
	}
	if to != 0 {
		raw["to_port"] = to
	}
	return raw
}

// defaultACLs looks for default network ACLs that belong to no network, or share one.
func (s search) defaultACLs(d *sketch) (out []found) {
	first := map[string]string{}
	for _, v := range ValidateCanvasPlacement(d.CanvasDocument) {
		id := v.ResourceID
		switch v.Rule {
		case PlaceDefaultNACLOneVPC:
			p := s.problem(ProblemMustFix, "default_acl", id, "acl_default", id)
			p.Title, p.Why = d.name(id)+" belongs to no VPC, or to more than one", "Every VPC has a default network ACL of its own."
			for _, network := range d.all(PartNetwork) {
				p.repairs = append(p.repairs, repair{label: "Use it for " + d.name(network), says: says("It then holds for every subnet of " + d.name(network) + " that has no network ACL of its own."), apply: func(d *sketch) {
					for _, other := range d.joined(id, EdgeTypeContainedIn, PartNetwork) {
						d.unjoin(EdgeTypeContainedIn, id, other)
					}
					d.join(EdgeTypeContainedIn, "vpc", id, network)
				}})
			}
			if len(p.repairs) == 0 {
				p.repairs = []repair{{label: "Draw a VPC for it", says: s.whatChanged, apply: func(d *sketch) { d.join(EdgeTypeContainedIn, "vpc", id, s.drawNetwork(d)) }}}
			}
			out = append(out, p)
		case PlaceDefaultNACLOnePerVPC:
			network := d.networkOf(id)
			if first[network] == "" {
				first[network] = id
				continue
			}
			p := s.problem(ProblemMustFix, "default_acl", id, "acl_default", id, first[network])
			p.Title, p.Why = d.name(network)+" has more than one default network ACL", "A VPC has one, so nobody can tell which of them holds for its subnets. Delete the one you don't need."
			out = append(out, p)
		}
	}
	return out
}
