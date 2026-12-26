package core

import (
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"preflight/core/internal/analyse"
)

// A RuleHint is a question about one field of a rule while somebody types it: a port or a range that looks like a slip. It
// is no problem of the design, and nothing is refused because of it.
type RuleHint struct {
	NodeID string `json:"node_id"`
	Rule   int    `json:"rule" jsonschema:"description=The place of the rule in the list of its network ACL. The first is 0."`
	Field  string `json:"field" jsonschema:"enum=to_port,enum=cidr_block,description=The field of the rule it is about."`
	// Typed is what the field says. When it says something else by now, the hint is out of date.
	Typed string `json:"typed" jsonschema:"description=What the field said. The hint is out of date once it says something else."`
	Says  string `json:"says"`
	// Fix puts in what was probably meant. It is null when nobody can tell.
	Fix        *DesignFix          `json:"fix" jsonschema:"nullable"`
	Source     *ConnectionEvidence `json:"source" jsonschema:"nullable"`
	Provenance Provenance          `json:"provenance"`
}

// The fields a hint can be about.
const (
	FieldToPort    = "to_port"
	FieldCIDRBlock = "cidr_block"
)

// The last port there is, and the lowest number that is taken for a slip of it: 65353, 65335, 65355, 65000 and the like.
const (
	lastPort      = analyse.DefaultEphemeralPortTo
	closeToLast   = 60000
	firstForReply = analyse.DefaultEphemeralPortFrom
)

// RuleHints asks about the rules of the network ACLs of a drawing, in the order of their ids and of their rules.
func (f NetworkFacts) RuleHints(doc CanvasDocument) []RuleHint {
	hints := []RuleHint{}
	doc = inOrder(doc)
	drawn := sketchOf(doc, f)
	for _, id := range drawn.all(PartNetworkACL) {
		for i, r := range drawn.node(id).NACLRules {
			name := aclRuleName(NACLRule{Direction: r.Direction, Number: r.Number})
			hint := func(field, typed, says, page string, fix *DesignFix) {
				h := RuleHint{NodeID: id, Rule: i, Field: field, Typed: typed, Says: says, Fix: fix,
					Provenance: NewProvenance(KindDerived, fmt.Sprintf("core/rule_hints:%s:%d:%s", id, i, field))}
				if source, ok := f.Rules[page]; ok {
					h.Source = &source
				}
				hints = append(hints, h)
			}
			use := func(value, does string, set func(*CanvasNACLRule)) *DesignFix {
				after := drawn.copy()
				acl := after.node(id)
				acl.NACLRules = slices.Clone(acl.NACLRules)
				set(&acl.NACLRules[i])
				return &DesignFix{Label: "Use " + value, Says: "In " + quote(after.name(id)) + ", " + name + " " + does + ".", Change: changeTo(doc, after.CanvasDocument)}
			}
			if stopsJustBeforeTheLastPort(r) && !hasTheRest(drawn.node(id).NACLRules, r) {
				hint(FieldToPort, strconv.Itoa(r.ToPort), fmt.Sprintf("Did you mean %d?", lastPort), "acl_answers",
					use(strconv.Itoa(lastPort), fmt.Sprintf("goes to port %d instead of %d", lastPort, r.ToPort), func(r *CanvasNACLRule) { r.ToPort = lastPort }))
			}
			if wrong := rangeTrouble(r.CIDRBlock); wrong != "" {
				meant, ok := meantRange(r.CIDRBlock)
				if !ok {
					hint(FieldCIDRBlock, r.CIDRBlock, wrong, "acl_address", nil)
					continue
				}
				hint(FieldCIDRBlock, r.CIDRBlock, wrong+" Did you mean "+meant+"?", "acl_address", use(meant, "is for "+meant, func(r *CanvasNACLRule) { r.CIDRBlock = meant }))
			}
		}
	}
	return hints
}

// hasTheRest: another rule in the same direction starts where this one ends, so somebody split the ports on purpose.
func hasTheRest(rules []CanvasNACLRule, r CanvasNACLRule) bool {
	return slices.ContainsFunc(rules, func(o CanvasNACLRule) bool {
		return o.Direction == r.Direction && o.FromPort == r.ToPort+1
	})
}

// stopsJustBeforeTheLastPort: an allow rule from the very first port, or from the first one replies use, is for all that follow. A
// range that starts anywhere else ends where somebody wants it to, and so does one that denies.
func stopsJustBeforeTheLastPort(r CanvasNACLRule) bool {
	protocol, _ := readProtocol(r.Protocol)
	return r.Action == "allow" && (protocol == "tcp" || protocol == "udp") && (r.FromPort == 0 || r.FromPort == firstForReply) && r.ToPort >= closeToLast && r.ToPort < lastPort
}

var countWords = []string{"none", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine"}

// rangeTrouble says what is wrong with a range of addresses, or "" when nothing is or nothing is typed yet.
func rangeTrouble(typed string) string {
	if typed == "" || addressRangeProblem(typed) == "" {
		return ""
	}
	address, length, slash := strings.Cut(typed, "/")
	numbers := strings.Split(address, ".")
	for _, n := range numbers {
		value, err := strconv.ParseUint(n, 10, 32)
		if err != nil {
			return typed + " is not an address range. One looks like 10.0.0.0/24."
		}
		if value > 255 {
			return "Each number of an address goes from 0 to 255."
		}
	}
	switch size, err := strconv.ParseUint(length, 10, 32); {
	case len(numbers) != 4 && len(numbers) < len(countWords):
		return fmt.Sprintf("An address has four numbers, and %s has %s.", typed, countWords[len(numbers)])
	case !slash || length == "":
		return "A range ends with a slash and a length, such as /24."
	case err == nil && size > 32:
		return "The length after the slash goes from 0 to 32."
	}
	return typed + " is not an address range. One looks like 10.0.0.0/24."
}

// meantRange is the range somebody meant who left out numbers at the end of an address: 0.0.0/0 is 0.0.0.0/0. ok is false
// when a number is missing that decides which addresses these are, as in 10.0/24.
func meantRange(typed string) (cidr string, ok bool) {
	address, length, slash := strings.Cut(typed, "/")
	if !slash && address == "0.0.0.0" {
		length = "0" // no address is that one, so it stands for all of them
	}
	numbers := strings.Split(address, ".")
	size, err := strconv.Atoi(length)
	if err != nil || slash && len(numbers) >= 4 || size > 8*len(numbers) {
		return "", false
	}
	for len(numbers) < 4 {
		numbers = append(numbers, "0")
	}
	r, err := netip.ParsePrefix(strings.Join(numbers, ".") + "/" + length)
	return r.String(), err == nil && r.Addr().Is4()
}
