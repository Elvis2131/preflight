package analyse

import (
	"strings"
	"testing"
)

func use(subnetZone, gatewayZone string) NATUse {
	return NATUse{Subnet: "subnet-" + subnetZone, SubnetZone: subnetZone, Gateway: "nat-" + gatewayZone, GatewayZone: gatewayZone}
}

func TestNATGatewayRedundancyCheck(t *testing.T) {
	for name, c := range map[string]struct {
		uses     []NATUse
		unknown  []string
		want     string
		mentions string
	}{
		"each zone has its own":                 {[]NATUse{use("a", "a"), use("b", "b"), use("c", "c")}, nil, "satisfied", "3 subnet(s)"},
		"one gateway for three zones":           {[]NATUse{use("a", "a"), use("b", "a"), use("c", "a")}, nil, "unsatisfied", "subnet-c (c) uses nat-a in a"},
		"one zone only":                         {[]NATUse{use("a", "a")}, nil, "satisfied", ""},
		"a gateway that runs in every zone":     {[]NATUse{use("a", ""), use("b", "")}, nil, "satisfied", ""},
		"nothing uses one":                      {nil, nil, "not_assessable", "nothing to check"},
		"one could not be worked out":           {[]NATUse{use("a", "a")}, []string{"no zone is stated for b"}, "not_assessable", "no zone is stated for b"},
		"known to cross, whatever the other is": {[]NATUse{use("b", "a")}, []string{"no zone is stated for c"}, "unsatisfied", "subnet-b"},
	} {
		t.Run(name, func(t *testing.T) {
			status, rationale := NATGatewayRedundancyCheck(c.uses, c.unknown)
			if status != c.want || rationale == "" || !strings.Contains(rationale, c.mentions) {
				t.Errorf("got %s (%s), want %s mentioning %q", status, rationale, c.want, c.mentions)
			}
		})
	}
}
