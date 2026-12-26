// Reading one security group or network ACL rule from a design. Both producers of a design keep a rule as it was
// written, and the same rule can be written in several ways: a protocol by name, in capitals or by number, a number as
// text. A rule that cannot be read is reported, never left out: a rule left out turns a refused request into an open one,
// or an allowed one into a blocked one.
package core

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// allProtocols is how a rule names every protocol. AWS: "Use -1 to specify all protocols." (EC2 API, IpPermission,
// docs.aws.amazon.com/AWSEC2/latest/APIReference/API_IpPermission.html, fetched 2026-12-25.)
const allProtocols = "-1"

// protocolNames are the protocol numbers rules also write by name
// (www.iana.org/assignments/protocol-numbers/protocol-numbers.xhtml).
var protocolNames = map[int]string{1: "icmp", 6: "tcp", 17: "udp", 58: "icmpv6"}

// readProtocol gives a protocol the one spelling the checks compare, and says why it cannot.
func readProtocol(v any) (protocol, problem string) {
	if n, ok := wholeNumber(v); ok {
		if n == -1 {
			return allProtocols, ""
		}
		if name, ok := protocolNames[n]; ok {
			return name, ""
		}
		if n >= 0 && n <= 255 {
			return strconv.Itoa(n), ""
		}
	}
	text := strings.ToLower(strings.TrimSpace(ruleText(v)))
	switch text {
	case "":
		return "", "it names no protocol"
	case "tcp", "udp", "icmp", "icmpv6":
		return text, ""
	case "all":
		return allProtocols, ""
	}
	return text, fmt.Sprintf("the protocol %q is not known", ruleText(v))
}

// wholeNumber reads a number, also one written as text: Terraform "converts strings to numbers"
// (developer.hashicorp.com/terraform/language/expressions/types, fetched 2026-12-25).
func wholeNumber(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case float64:
		return int(n), n == float64(int(n))
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(n))
		return i, err == nil
	}
	return 0, false
}

func ruleText(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// readPorts reads the ports of a rule. Only TCP and UDP rules have any: "For tcp, udp, and icmp, you must specify a port
// range", and a protocol without ports "allows traffic on all ports, regardless of any port range you specify" (EC2 API,
// IpPermission). For ICMP the two numbers are a type and a code, which nothing here compares.
func readPorts(raw map[string]any, protocol string) (from, to int, problem string) {
	from, _ = wholeNumber(raw["from_port"])
	to, _ = wholeNumber(raw["to_port"])
	if protocol != "tcp" && protocol != "udp" {
		return from, to, ""
	}
	if raw["from_port"] == nil && raw["to_port"] == nil {
		return from, to, "it names no ports, which a TCP or UDP rule needs"
	}
	if raw["to_port"] == nil {
		return from, to, "it has no last port"
	}
	for _, k := range []string{"from_port", "to_port"} {
		if v := raw[k]; v != nil {
			if n, ok := wholeNumber(v); !ok || n < 0 || n > 65535 {
				return from, to, fmt.Sprintf("%q is not a port", ruleText(v))
			}
		}
	}
	if from > to {
		return from, to, fmt.Sprintf("its first port %d is after its last port %d", from, to)
	}
	return from, to, ""
}

func readDirection(v any) (direction, problem string) {
	direction, _ = v.(string)
	if direction == "" {
		return "", "it does not say whether it is an ingress or an egress rule"
	}
	if direction != "ingress" && direction != "egress" {
		return direction, fmt.Sprintf("the direction %q is neither ingress nor egress", ruleText(v))
	}
	return direction, ""
}

func addressRangeProblem(cidr string) string {
	if _, err := netip.ParsePrefix(cidr); err != nil {
		return fmt.Sprintf("%q is not an address range", cidr)
	}
	return ""
}

func firstProblem(problems ...string) string {
	for _, p := range problems {
		if p != "" {
			return p
		}
	}
	return ""
}

// readSGRule reads one raw rule of a security group. problem says why the rule cannot be read, or is "".
func readSGRule(raw map[string]any) (rule SGRule, problem string) {
	var direction, protocol, ports, source string
	rule.Direction, direction = readDirection(raw["direction"])
	rule.Protocol, protocol = readProtocol(raw["protocol"])
	rule.FromPort, rule.ToPort, ports = readPorts(raw, rule.Protocol)
	switch cidrs := raw["cidr_blocks"].(type) {
	case []any:
		for _, c := range cidrs {
			if s, ok := c.(string); ok {
				rule.CIDRs = append(rule.CIDRs, s)
			}
		}
	case []string:
		rule.CIDRs = cidrs
	}
	rule.SourceSG, _ = raw["source_security_group"].(string)
	if rule.SourceSG == "" && len(rule.CIDRs) == 0 {
		source = "it names no source"
		if rule.Direction == "egress" {
			source = "it names no destination"
		}
	}
	for _, c := range rule.CIDRs {
		source = firstProblem(source, addressRangeProblem(c))
	}
	return rule, firstProblem(direction, protocol, ports, source)
}

// readNACLRule reads one raw rule of a network ACL. problem says why the rule cannot be read, or is "".
func readNACLRule(raw map[string]any) (rule NACLRule, problem string) {
	var direction, protocol, ports, number, addresses, action string
	rule.Direction, direction = readDirection(raw["direction"])
	rule.Protocol, protocol = readProtocol(raw["protocol"])
	rule.FromPort, rule.ToPort, ports = readPorts(raw, rule.Protocol)
	n, ok := wholeNumber(raw["number"])
	switch {
	case raw["number"] == nil:
		n, number = NACLCatchAll, "it has no number, so its place among the other rules is not known"
	case !ok:
		n, number = NACLCatchAll, fmt.Sprintf("%q is not a rule number", ruleText(raw["number"]))
	}
	rule.Number = n
	rule.CIDR, _ = raw["cidr"].(string)
	if rule.CIDR == "" {
		addresses = "it names no address range"
	} else {
		addresses = addressRangeProblem(rule.CIDR)
	}
	if rule.Allow, ok = raw["allow"].(bool); !ok {
		action = "it does not say whether to allow or deny"
	}
	return rule, firstProblem(direction, protocol, ports, number, addresses, action)
}

// readSGRules and readNACLRules read a node's rules, and name the ones that cannot be read by their place in the list.
func readSGRules(v any) (rules []SGRule, problems []string) {
	for i, raw := range rawRuleMaps(v) {
		rule, problem := readSGRule(raw)
		rules = append(rules, rule)
		if problem != "" {
			problems = append(problems, fmt.Sprintf("rule %d in the list: %s", i+1, problem))
		}
	}
	return rules, problems
}

func readNACLRules(v any) (rules []NACLRule, problems []string) {
	for i, raw := range rawRuleMaps(v) {
		rule, problem := readNACLRule(raw)
		rules = append(rules, rule)
		if problem == "" {
			continue
		}
		name := fmt.Sprintf("rule %d in the list", i+1)
		if rule.Number != NACLCatchAll {
			name = fmt.Sprintf("rule %d", rule.Number)
		}
		problems = append(problems, name+": "+problem)
	}
	return rules, problems
}

// sgRuleToAdd and naclRuleToAdd check a rule a fault adds. A fault's rule has numbers where a design's may have none, so
// port 0 to 0 stands for "no ports named" there.
func sgRuleToAdd(rule SGRule) (SGRule, string) {
	return readSGRule(withoutZeroPorts(fromSGRule(rule)))
}

func naclRuleToAdd(rule NACLRule) (NACLRule, string) {
	read, problem := readNACLRule(withoutZeroPorts(fromNACLRule(rule)))
	if rule.Number < NACLRuleNumberMin || rule.Number > NACLRuleNumberMax {
		problem = firstProblem(problem, fmt.Sprintf("the rule number %d is not between %d and %d", rule.Number, NACLRuleNumberMin, NACLRuleNumberMax))
	}
	return read, problem
}

func withoutZeroPorts(raw map[string]any) map[string]any {
	if raw["from_port"] == 0 && raw["to_port"] == 0 {
		delete(raw, "from_port")
		delete(raw, "to_port")
	}
	return raw
}
