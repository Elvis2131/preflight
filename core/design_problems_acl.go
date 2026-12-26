package core

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"preflight/core/internal/analyse"
)

// What is wrong with a network ACL, in words that name the rule, and the repair that touches as little as possible: a
// rule that only falls short in its ports gets the ports it lacks, and only for what no rule is close to is one added.
//
// AWS's own words for each part of that, all fetched 2026-12-26 (docs.aws.amazon.com/vpc/latest/userguide/):
//   - "NACLs are stateless, which means that information about previously sent or received traffic is not saved. If, for
//     example, you create a NACL rule to allow specific inbound traffic to a subnet, responses to that traffic are not
//     automatically allowed." (vpc-network-acls.html)
//   - "In practice, to cover the different types of clients that might initiate traffic to public-facing instances in your
//     VPC, you can open ephemeral ports 1024-65535." (custom-network-acl.html)
//   - "Be sure to give the deny rule a lower number than the rule that allows the wider range of port traffic."
//     (nacl-rules.html), which is why a rule is not extended over what a deny rule behind it is about.

func (s search) aclStops(d *sketch, needs []crossing) found {
	id := needs[0].at
	p := s.problem(ProblemMustFix, "network_acl", id, "acl_order", id)
	p.Arrows = arrowsIn(needs)
	p.Title = fmt.Sprintf("The network ACL %q stops %s", d.name(id), plural(len(p.Arrows), "connection", "connections"))
	inOrder := slices.Clone(needs) // what comes in first, and then by the number of the rule
	slices.SortStableFunc(inOrder, func(a, b crossing) int {
		return cmp.Or(cmp.Compare(b.direction, a.direction), cmp.Compare(a.stop.Rule.Number, b.stop.Rule.Number))
	})
	p.Why = d.whyACLStops(inOrder)
	if len(d.node(id).NACLRules) == 0 {
		p.Title = fmt.Sprintf("The network ACL %q has no rules yet", d.name(id))
		p.Why = s.Facts.Provider + " denies everything that no rule allows, so it stops " + plural(len(p.Arrows), "connection", "connections") + "."
		if r, ok := s.Facts.Rules["acl_no_match"]; ok {
			p.Source = &r
		}
	}
	label := "Let this traffic through"
	if !slices.ContainsFunc(needs, func(n crossing) bool { return !n.answers }) {
		label = "Let the replies through"
		if r, ok := s.Facts.Rules["acl_answers"]; ok && len(d.node(id).NACLRules) > 0 {
			p.Source = &r
		}
	}
	p.adds = repair{label: label, says: func(before, after *sketch) string { return addedACLRules(before, after, id) }, apply: func(d *sketch) { d.addACLRules(id, needs) }}
	p.repairs = []repair{p.adds}
	if extended := extendedACLRules(inOrder); len(extended) > 0 {
		p.repairs = []repair{extendACL(id, label, needs, extended)}
	}
	return p
}

// whyACLStops names the rules that stop the traffic, and what each of them lacks. What no one rule can be named for is
// said without.
func (d *sketch) whyACLStops(needs []crossing) string {
	var short, requests, replies, gaps, gapWays []string
	some := false // of the ports of the replies, only some are stopped
	type reason struct{ before, after string }
	var reasons []reason
	peers := map[reason][]string{}
	for _, n := range needs {
		where := "the internet"
		if n.peer != "" {
			where = d.name(n.peer)
		}
		if n.stop.Addresses != "" {
			where = n.stop.Addresses + " in " + where
		}
		where = map[string]string{"ingress": "from ", "egress": "to "}[n.direction] + where
		r := reason{before: upperFirst(aclRuleName(n.stop.Rule)) + " ", after: map[bool]string{true: " are dropped", false: " is dropped"}[n.answers]}
		what := map[bool]string{true: "replies ", false: n.portsWords() + " "}[n.answers]
		switch n.stop.Lacks {
		case analyse.NACLLacksNothing:
			if n.answers {
				replies = append(replies, where)
			} else {
				requests = append(requests, n.portsWords()+map[string]string{"ingress": " in ", "egress": " out "}[n.direction]+where)
			}
			continue
		case analyse.NACLLacksPorts:
			if n.answers && n.stop.Ports != "" {
				gaps = append(gaps, n.stop.Ports)
				gapWays = append(gapWays, directionName(n.direction))
				continue
			}
			if n.answers {
				short = append(short, aclRuleName(n.stop.Rule)+" "+n.stop.Rule.Short(n.from, n.to))
				continue
			}
			r.before += n.stop.Rule.Short(n.from, n.to) + ", so " + what
		case analyse.NACLLacksProtocol:
			r.before += "is only for " + strings.ToUpper(n.stop.Rule.Protocol) + ", so " + what
		case analyse.NACLLacksAddresses:
			r.before += "is only for " + n.stop.Rule.CIDR + ", so " + what
		case analyse.NACLLacksAction:
			r.before, r.after = r.before+"denies "+what, ""
			if n.answers && n.stop.Ports != "" {
				r.after, some = " on ports "+portWords(n.stop.Ports), true
			}
		}
		if peers[r] == nil {
			reasons = append(reasons, r)
		}
		peers[r] = append(peers[r], where)
	}
	var why []string
	if len(requests) > 0 {
		why = append(why, "It doesn't let "+joinWith(once(requests), "or")+".")
	}
	for _, r := range reasons {
		why = append(why, r.before+joinWith(once(peers[r]), "and")+r.after+".")
	}
	if len(short) > 0 {
		why = append(why, upperFirst(joinWith(once(short), "and"))+".")
	}
	if len(gaps) > 0 {
		why = append(why, fmt.Sprintf("No %s rule lets replies through on ports %s.", joinWith(once(gapWays), "or"), portWords(joinWith(once(gaps), "and"))))
	}
	if some || len(short)+len(gaps) > 0 {
		why = append(why, "Replies use ports 1024 to 65535, so some of them are dropped.")
	}
	if len(replies) > 0 {
		why = append(why, "It doesn't let the replies through "+joinWith(once(replies), "and")+": they come back on ports 1024 to 65535, and a network ACL needs a rule for them too.")
	}
	return strings.Join(why, " ")
}

// portWords writes the ranges of ports of a reason as a sentence does: "5001 to 49151".
func portWords(ports string) string { return strings.ReplaceAll(ports, "-", " to ") }

// aclRuleName is what a sentence calls a rule. The two directions are numbered apart from each other.
func aclRuleName(r NACLRule) string {
	return fmt.Sprintf("rule %d of the %s rules", r.Number, directionName(r.Direction))
}

func directionName(direction string) string {
	return map[string]string{"ingress": "inbound", "egress": "outbound"}[direction]
}

// extension is a rule with the ports it lacks.
type extension struct{ from, to NACLRule }

// extendedACLRules are the rules that let all of it through once they have the ports they lack, each once.
func extendedACLRules(needs []crossing) (out []extension) {
	for _, n := range needs {
		if !n.stop.Extends {
			continue
		}
		e := extension{n.stop.Rule, n.stop.Rule.Extended(n.from, n.to)}
		if !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}

// change is what becomes of the ports in words: "goes", "to port 65535", and what it was, "65353".
func (e extension) change() (verb, now, was string) {
	switch {
	case e.from.FromPort == e.to.FromPort:
		return "goes", fmt.Sprintf("to port %d", e.to.ToPort), fmt.Sprint(e.from.ToPort)
	case e.from.ToPort == e.to.ToPort:
		return "starts", fmt.Sprintf("at port %d", e.to.FromPort), fmt.Sprint(e.from.FromPort)
	}
	return "goes", fmt.Sprintf("from port %d to %d", e.to.FromPort, e.to.ToPort), fmt.Sprintf("%d to %d", e.from.FromPort, e.from.ToPort)
}

func (e extension) says() string {
	verb, now, was := e.change()
	return aclRuleName(e.from) + " " + verb + " " + now + " instead of " + was
}

// extendACL gives the rules that fall short the ports they lack, and adds rules only for what is left.
func extendACL(id, label string, needs []crossing, extended []extension) repair {
	left := slices.DeleteFunc(slices.Clone(needs), func(n crossing) bool { return n.stop.Extends })
	if len(left) == 0 {
		label = extendLabel(extended)
	}
	return repair{label: label, says: func(before, after *sketch) string {
		var parts []string
		for _, e := range extended {
			parts = append(parts, e.says())
		}
		text := "In " + quote(after.name(id)) + ", " + joinWith(parts, "and") + ". The addresses stay the same."
		if len(extended) == 1 {
			text = "In " + quote(after.name(id)) + ", " + parts[0] + ". It stays for " + extended[0].from.CIDR + "."
		}
		if len(left) > 0 {
			text += " " + addedACLRules(before, after, id)
		}
		return text
	}, apply: func(d *sketch) {
		missing := slices.Clone(left)
		for _, n := range needs {
			if n.stop.Extends && !d.extendACLRule(id, n) { // the rule is not there any more
				missing = append(missing, n)
			}
		}
		d.addACLRules(id, missing)
	}}
}

func extendLabel(extended []extension) string {
	verb, now, _ := extended[0].change()
	which := fmt.Sprintf("rule %d", extended[0].from.Number)
	if len(extended) > 1 {
		which = fmt.Sprintf("%d rules", len(extended))
	}
	switch {
	case slices.ContainsFunc(extended, func(e extension) bool { _, other, _ := e.change(); return other != now }):
		return "Extend " + which + " to all ports of the replies"
	case verb == "starts":
		return "Let " + which + " start " + now
	}
	return "Extend " + which + " " + now
}

// extendACLRule gives a rule the ports a crossing lacks, and reports whether the rule is there. Its addresses, its number
// and what it does stay as they are.
func (d *sketch) extendACLRule(id string, n crossing) bool {
	acl, rule := d.node(id), n.stop.Rule
	i := slices.IndexFunc(acl.NACLRules, func(r CanvasNACLRule) bool {
		return r.Direction == rule.Direction && r.Number == rule.Number && r.Action == "allow" && r.CIDRBlock == rule.CIDR && r.FromPort <= rule.FromPort && r.ToPort >= rule.ToPort
	})
	if i < 0 {
		return false
	}
	acl.NACLRules = slices.Clone(acl.NACLRules)
	r := &acl.NACLRules[i]
	r.FromPort, r.ToPort = min(r.FromPort, n.from), max(r.ToPort, n.to)
	return true
}

// addedACLRules says how many rules a network ACL has got, and which rules that deny some of that traffic they come before:
// those have no effect on it any more.
func addedACLRules(before, after *sketch, id string) string {
	had, has := before.node(id).NACLRules, after.node(id).NACLRules
	text := "Adds " + plural(len(has)-len(had), "rule", "rules") + " to " + quote(after.name(id)) + " for these subnets and ports only."
	var undone []NACLRule
	for _, added := range has[len(had):] {
		added, _ := readNACLRule(rawACLRule(added))
		for i, r := range has[:len(had)] {
			r, _ := readNACLRule(rawACLRule(r))
			if !r.Allow && added.Overrules(r) {
				r.Number = had[i].Number // the one the person knows
				if !slices.Contains(undone, r) {
					undone = append(undone, r)
				}
			}
		}
	}
	slices.SortStableFunc(undone, func(a, b NACLRule) int {
		return cmp.Or(cmp.Compare(b.Direction, a.Direction), cmp.Compare(a.Number, b.Number))
	})
	var names []string
	for _, r := range undone {
		names = append(names, aclRuleName(r))
	}
	if names = once(names); len(names) == 1 {
		text += " It comes before " + names[0] + ", which denies this traffic now, so that rule no longer stops it."
	} else if len(names) > 1 {
		text += " They come before " + joinWith(names, "and") + ", which deny this traffic now, so those rules no longer stop it."
	}
	for i := range had {
		if had[i].Number != has[i].Number {
			return text + " The other rules get new numbers and keep their order."
		}
	}
	return text
}

// onceEach leaves out what lets the same traffic through as another one. It goes before every rule that stops one of them.
func onceEach(needs []crossing) (out []crossing) {
	for _, n := range needs {
		i := slices.IndexFunc(out, func(o crossing) bool {
			return o.direction == n.direction && o.protocol == n.protocol && o.from == n.from && o.to == n.to && asStored(o.cidr) == asStored(n.cidr)
		})
		if i < 0 {
			out = append(out, n)
		} else if out[i].before == 0 || n.before > 0 && n.before < out[i].before {
			out[i].before = n.before
		}
	}
	return out
}

// addACLRules lets traffic through a network ACL. Each rule gets a free number before the one that stops the traffic now,
// or after all of them when none does. Without a free number the rules that are there get new ones, in the same order.
func (d *sketch) addACLRules(id string, needs []crossing) {
	needs = onceEach(needs)
	acl := d.node(id)
	acl.NACLRules = slices.Clone(acl.NACLRules)
	for _, direction := range []string{"ingress", "egress"} {
		numbers := map[int]bool{}
		for _, r := range acl.NACLRules {
			numbers[r.Number] = numbers[r.Number] || r.Direction == direction
		}
		stops, before, after := 0, 0, 0 // the first rule in the way, how many have to go before one, and how many after all
		for _, n := range needs {
			switch {
			case n.direction != direction:
			case n.before == 0:
				after++
			default:
				if before++; stops == 0 || n.before < stops {
					stops = n.before
				}
			}
		}
		room, last := stops-1, 0
		for number := range numbers {
			if numbers[number] {
				last = max(last, number)
				if number < stops {
					room--
				}
			}
		}
		moved := map[int]int{}
		if before > 0 && room < before || after > 0 && (last/10+after)*10 > NACLRuleNumberMax {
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
