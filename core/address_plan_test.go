package core

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func planFacts() NetworkFacts {
	return NetworkFacts{
		Provider:    "Acme",
		Parts:       map[string]NetworkPart{"net": PartNetwork, "sub": PartSubnet},
		NetworkSize: RangeLimits{Largest: 16, Smallest: 28}, SubnetSize: RangeLimits{Largest: 16, Smallest: 28}, KeptAddresses: 5,
		Refused: []netip.Prefix{netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("127.0.0.0/8")}, Avoided: []netip.Prefix{netip.MustParsePrefix("172.17.0.0/16")},
		Regions: []Region{{ID: "eu-west-1", Zones: []string{"eu-west-1a", "eu-west-1b", "eu-west-1c"}}},
	}
}

// drawnRow is a network with this range and one subnet for each range and zone.
func drawnRow(network string, subnets ...[2]string) CanvasDocument {
	doc := CanvasDocument{Nodes: []CanvasNode{{ID: "n", Label: "Net", ServiceID: "net", CIDRBlock: network}}}
	for i, s := range subnets {
		id := fmt.Sprintf("s%d", i)
		doc.Nodes = append(doc.Nodes, CanvasNode{ID: id, ServiceID: "sub", CIDRBlock: s[0], AvailabilityZone: s[1]})
		doc.Edges = append(doc.Edges, CanvasEdge{ID: id, Type: EdgeTypeContainedIn, From: id, To: "n"})
	}
	return doc
}

func TestNextNetworkRange(t *testing.T) {
	project := func(cidr string) Workload {
		return Workload{Regions: []string{"eu-west-1"}, NetworkRanges: []NetworkRange{{Region: "eu-west-1", CIDR: cidr}}}
	}
	for _, c := range []struct {
		name     string
		w        Workload
		doc      CanvasDocument
		want     string
		because  string // a part of what it says
		inRegion string
	}{
		{"the first /16 of the project's range", project("10.32.0.0/12"), CanvasDocument{}, "10.32.0.0/16", "room for 65,536 addresses", ""},
		{"the next one that is free", project("10.32.0.0/12"), drawnRow("10.32.0.0/16"), "10.33.0.0/16", "next free part", ""},
		{"the whole range when it is a /16", project("10.32.0.0/16"), CanvasDocument{}, "10.32.0.0/16", "", ""},
		{"the whole range when it is smaller", project("10.32.0.0/20"), CanvasDocument{}, "10.32.0.0/20", "", ""},
		{"a range that does not start on its boundary", project("10.32.7.7/16"), CanvasDocument{}, "10.32.0.0/16", "", ""},
		{"what is left beside a small network", project("10.32.0.0/16"), drawnRow("10.32.0.0/20"), "10.32.128.0/17", "", ""},
		{"no room", project("10.32.0.0/16"), drawnRow("10.32.0.0/16"), "", "no room for another network", ""},
		{"no range at all in the project", Workload{}, CanvasDocument{}, "10.0.0.0/16", "", ""},
		{"no range for this region", project("10.32.0.0/12"), CanvasDocument{}, "10.0.0.0/16", "", "us-east-2"},
		{"spaces around it", project(" 10.32.0.0/12 "), CanvasDocument{}, "10.32.0.0/16", "", ""},
		{"not a part the provider refuses", project("0.0.0.0/0"), CanvasDocument{}, "1.0.0.0/16", "", ""},
		{"nothing but what the provider refuses", project("127.0.0.0/12"), CanvasDocument{}, "", "Acme takes no network in 127.0.0.0/8", ""},
		{"a part the provider uses itself is left out", project("172.16.0.0/12"), drawnRow("172.16.0.0/16"), "172.18.0.0/16", "", ""},
		{"unless the project has no other", project("172.17.0.0/16"), CanvasDocument{}, "172.17.0.0/16", "", ""},
		{"a range nobody can read", project("ten"), CanvasDocument{}, "", "not a range of addresses", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := NextNetworkRange(planFacts(), c.doc, c.w, c.inRegion)
			if got.CIDR != c.want || got.AvailabilityZone != "" || got.Says == "" || !strings.Contains(got.Says, c.because) {
				t.Errorf("got %+v, want %q because %q", got, c.want, c.because)
			}
		})
	}
}

func TestNextSubnetRange(t *testing.T) {
	const a, b, c3 = "eu-west-1a", "eu-west-1b", "eu-west-1c"
	w := Workload{Regions: []string{"eu-west-1"}}
	for _, c := range []struct {
		name       string
		w          Workload
		doc        CanvasDocument
		network    string
		want, zone string
		because    string
	}{
		{"the first of a network", w, drawnRow("10.0.0.0/16"), "n", "10.0.0.0/24", a, "251 addresses for you and 5 kept by Acme"},
		{"the next range and the next zone", w, drawnRow("10.0.0.0/16", [2]string{"10.0.0.0/24", a}), "n", "10.0.1.0/24", b, "in eu-west-1b"},
		{"two zones in turn", w, drawnRow("10.0.0.0/16", [2]string{"10.0.0.0/24", a}, [2]string{"10.0.1.0/24", b}), "n", "10.0.2.0/24", a, ""},
		{"a third zone once it is in use", w, drawnRow("10.0.0.0/16", [2]string{"10.0.0.0/24", a}, [2]string{"10.0.1.0/24", b}, [2]string{"10.0.2.0/24", c3}, [2]string{"10.0.3.0/24", a}, [2]string{"10.0.4.0/24", b}), "n", "10.0.5.0/24", c3, ""},
		{"a gap is filled", w, drawnRow("10.0.0.0/16", [2]string{"10.0.0.0/24", a}, [2]string{"10.0.2.0/24", b}), "n", "10.0.1.0/24", a, ""},
		{"an eighth of a small network", w, drawnRow("10.0.0.0/24"), "n", "10.0.0.0/27", a, "27 addresses for you"},
		{"no smaller than the provider takes", w, drawnRow("10.0.0.0/27"), "n", "10.0.0.0/28", a, "11 addresses for you"},
		{"the only network when none is named", w, drawnRow("10.0.0.0/16"), "", "10.0.0.0/24", a, ""},
		{"no room", w, drawnRow("10.0.0.0/28", [2]string{"10.0.0.0/28", a}), "n", "", b, "no room for another subnet"},
		{"a network with no range", w, drawnRow(""), "n", "", a, "Give Net a range first"},
		{"no network", w, CanvasDocument{}, "", "", "", "Put the subnet in a network"},
		{"no region", Workload{}, drawnRow("10.0.0.0/16"), "n", "10.0.0.0/24", "", "251 addresses"},
		{"a region nobody knows", Workload{Regions: []string{"mars-1"}}, drawnRow("10.0.0.0/16"), "n", "10.0.0.0/24", "", ""},
		{"the region of the zones that are there", Workload{}, drawnRow("10.0.0.0/16", [2]string{"10.0.0.0/24", a}), "n", "10.0.1.0/24", b, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := NextSubnetRange(planFacts(), c.doc, c.w, c.network, "")
			if got.CIDR != c.want || got.AvailabilityZone != c.zone || !strings.Contains(got.Says, c.because) {
				t.Errorf("got %+v, want %q in %q because %q", got, c.want, c.zone, c.because)
			}
		})
	}
	two := drawnRow("10.0.0.0/16")
	two.Nodes = append(two.Nodes, CanvasNode{ID: "m", ServiceID: "net", CIDRBlock: "10.1.0.0/16"})
	if got := NextSubnetRange(planFacts(), two, w, "", ""); got.CIDR != "" {
		t.Errorf("got %+v with two networks to choose from, want no guess", got)
	}
}

func TestCountAddresses(t *testing.T) {
	doc := drawnRow("10.0.0.0/16", [2]string{"10.0.0.0/24", ""}, [2]string{"10.0.1.0/28", ""}, [2]string{"10.0.2.0/30", ""}, [2]string{"ten", ""})
	doc.Nodes = append(doc.Nodes, CanvasNode{ID: "empty", ServiceID: "net", CIDRBlock: "10.1.0.0/28"}, CanvasNode{ID: "no-range", ServiceID: "net"}, CanvasNode{ID: "service", CIDRBlock: "10.0.0.0/16"})
	want := []RangeWords{{"empty", "16 addresses"}, {"n", "65,536 addresses, 276 of them in 3 subnets"}, {"s0", "251 addresses for you, 5 kept by Acme"}, {"s1", "11 addresses for you, 5 kept by Acme"}}
	if got := planFacts().CountAddresses(doc); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
