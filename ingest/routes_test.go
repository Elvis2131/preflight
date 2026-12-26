package ingest_test

// PC-111's own synthetic fixture (testdata/routes-fixture), not the golden bundle:
// golden/aws only exercises aws_route_table's inline route{} blocks with supported
// targets (IGW/NAT). This fixture adds the standalone aws_route resource shape and an
// unsupported route target (transit_gateway_id), so both get real, first-party
// coverage rather than being asserted only by reading the code.

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"preflight/core"
	"preflight/ingest"
)

func TestRouteEdges_BothShapes_AndUnsupportedTarget(t *testing.T) {
	reg := loadRegistry(t)
	result, err := ingest.Ingest(filepath.Join("testdata", "routes-fixture"), reg, 1)
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if result.Insufficient != nil {
		t.Fatalf("got insufficient_model: %+v", result.Insufficient)
	}

	foundIGWRoute := false
	for _, e := range result.IR.Edges {
		if e.Type != "routes_to" {
			continue
		}
		if e.From == "aws_route_table.rt" && e.To == "aws_internet_gateway.igw" {
			foundIGWRoute = true
			if e.RawAttributes["destination_cidr"] != "0.0.0.0/0" {
				t.Errorf("igw route destination_cidr = %v, want 0.0.0.0/0", e.RawAttributes["destination_cidr"])
			}
		}
	}
	if !foundIGWRoute {
		t.Error("expected a routes_to edge from the inline route{} block (aws_route_table.rt -> aws_internet_gateway.igw)")
	}

	// The standalone aws_route resource's own target (transit_gateway_id) is
	// explicitly unsupported — it must produce NO routes_to edge (no fabricated
	// success) and must appear in UnsupportedRoutes (never silently dropped, I4).
	for _, e := range result.IR.Edges {
		if e.From == "aws_route_table.rt" && e.RawAttributes["destination_cidr"] == "10.100.0.0/16" {
			t.Errorf("an unsupported-target route produced a real edge: %+v — it must not", e)
		}
	}

	if len(result.UnsupportedRoutes) != 1 {
		t.Fatalf("got %d unsupported routes, want 1", len(result.UnsupportedRoutes))
	}
	got := result.UnsupportedRoutes[0]
	if got.RouteTableKey != "aws_route_table.rt" || got.TargetKind != "transit_gateway" {
		t.Errorf("unsupported route = %+v, want RouteTableKey=aws_route_table.rt, TargetKind=transit_gateway", got)
	}

	// aws_route itself must not appear in OutOfVocabulary (it IS a recognized
	// resource, just one that produces routes rather than a node) and must be
	// tracked as EdgeOnlyResources with Produced=false (an unsupported target
	// produced no edge).
	for _, oov := range result.OutOfVocabulary {
		if oov.ResourceType == "aws_route" {
			t.Error("aws_route must not be reported as out-of-vocabulary")
		}
	}
	foundEdgeOnly := false
	for _, eo := range result.EdgeOnlyResources {
		if eo.ResourceType == "aws_route" && eo.ResourceName == "unsupported" {
			foundEdgeOnly = true
			if eo.Produced {
				t.Error("aws_route.unsupported: Produced = true, want false (its target is unsupported)")
			}
		}
	}
	if !foundEdgeOnly {
		t.Error("expected aws_route.unsupported in EdgeOnlyResources")
	}
}

const routesBundle = `
resource "aws_vpc" "v" { cidr_block = "10.0.0.0/16" }
resource "aws_internet_gateway" "igw" { vpc_id = aws_vpc.v.id }
resource "aws_vpn_gateway" "vpn" { vpc_id = aws_vpc.v.id }
resource "aws_route_table" "rt" {
  vpc_id = aws_vpc.v.id
  %s
}
resource "aws_lb" "front" { name = "front" }
resource "aws_db_instance" "db" { identifier = "db" }
%s
`

func ingestRoutes(t *testing.T, inTable, extra string) core.Node {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(fmt.Sprintf(routesBundle, inTable, extra)), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := ingest.Ingest(dir, loadRegistry(t), 1)
	if err != nil || res.Insufficient != nil {
		t.Fatalf("Ingest: %v %+v", err, res.Insufficient)
	}
	for _, n := range res.IR.Nodes {
		if n.ID == "aws_route_table.rt" {
			return n
		}
	}
	t.Fatal("no route table node")
	return core.Node{}
}

// A route the project cannot follow must stay visible on its table: silently dropped, the table would read
// as having no such route, and "no route" is a deny.
func TestUnmodelledRoutes_AreRecordedOnTheTable(t *testing.T) {
	route := func(dest, target string) string { return "route {\n    " + dest + "\n    " + target + "\n  }" }
	const all = `cidr_block = "0.0.0.0/0"`
	entry := func(cidr, kind string) []map[string]any {
		return []map[string]any{{"destination_cidr": cidr, "target_kind": kind}}
	}
	ipv6 := func(cidr, kind string) []map[string]any {
		return []map[string]any{{"destination_cidr": cidr, "target_kind": kind, "ipv6": true}}
	}
	learned := []map[string]any{{"target_kind": "vpn_gateway", "learned": true}}
	propagation := func(table string) string {
		return `resource "aws_vpn_gateway_route_propagation" "p" {
  vpn_gateway_id = aws_vpn_gateway.vpn.id
  route_table_id = ` + table + `
}`
	}
	for _, c := range []struct {
		name, inTable, extra string
		want                 []map[string]any
	}{
		{"a modelled gateway", route(all, `gateway_id = aws_internet_gateway.igw.id`), "", nil},
		{"a transit gateway by id", route(all, `transit_gateway_id = "tgw-1"`), "", entry("0.0.0.0/0", "transit_gateway")},
		{"a peering connection", route(`cidr_block = "10.9.0.0/16"`, `vpc_peering_connection_id = aws_vpc_peering_connection.p.id`), "", entry("10.9.0.0/16", "vpc_peering_connection")},
		{"a core network", route("cidr_block = \"10.9.0.0/16\"", `core_network_arn = "arn:aws:networkmanager::111122223333:core-network/c-1"`), "", entry("10.9.0.0/16", "cloudwan_core_network")},
		{"a network interface", route(all, `network_interface_id = "eni-1"`), "", entry("0.0.0.0/0", "network_interface")},
		{"a VPN gateway", route(`cidr_block = "192.168.0.0/16"`, `gateway_id = aws_vpn_gateway.vpn.id`), "", entry("192.168.0.0/16", "")},
		{"a gateway by id", route(all, `gateway_id = "igw-1"`), "", entry("0.0.0.0/0", "")},
		{"a prefix list", route(`destination_prefix_list_id = "pl-1"`, `transit_gateway_id = "tgw-1"`), "", entry("", "transit_gateway")},
		{"the VPC's own local route", route(`cidr_block = "10.0.0.0/16"`, `gateway_id = "local"`), "", nil},
		{"an IPv6 route", route(`ipv6_cidr_block = "::/0"`, `egress_only_gateway_id = "eigw-1"`), "", ipv6("::/0", "egress_only_internet_gateway")},
		{"an IPv6 route to a modelled gateway", route(`ipv6_cidr_block = "::/0"`, `gateway_id = aws_internet_gateway.igw.id`), "", ipv6("::/0", "")},
		{"an IPv6 route whose range cannot be read", route(`ipv6_cidr_block = var.v6`, `egress_only_gateway_id = "eigw-1"`), "", ipv6("", "egress_only_internet_gateway")},
		{"the VPC's own local IPv6 route", route(`ipv6_cidr_block = "2001:db8::/56"`, `gateway_id = "local"`), "", nil},
		{"a separate IPv6 route resource", "", `resource "aws_route" "r" {
  route_table_id              = aws_route_table.rt.id
  destination_ipv6_cidr_block = "::/0"
  egress_only_gateway_id      = "eigw-1"
}`, ipv6("::/0", "egress_only_internet_gateway")},
		{"a VPN gateway that adds routes", `propagating_vgws = [aws_vpn_gateway.vpn.id]`, "", learned},
		{"no VPN gateway that adds routes", `propagating_vgws = []`, "", nil},
		{"the same as a separate resource", "", propagation("aws_route_table.rt.id"), learned},
		{"for a table that cannot be read", "", propagation("var.table"), learned},
		{"a separate route resource", "", `resource "aws_route" "r" {
  route_table_id         = aws_route_table.rt.id
  destination_cidr_block = "0.0.0.0/0"
  transit_gateway_id     = "tgw-1"
}`, entry("0.0.0.0/0", "transit_gateway")},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, _ := ingestRoutes(t, c.inTable, c.extra).RawAttributes[core.UnmodelledRoutesAttr].([]map[string]any)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

// Routes ingest cannot read make the table's routes unknown, never empty.
func TestUnreadableRoutes_MarkTheTable(t *testing.T) {
	for _, c := range []struct {
		name, inTable, extra string
		unread               bool
	}{
		{"no routes at all", "", "", false},
		{"an explicitly empty list", `route = []`, "", false},
		{"routes written as a list value", `route = [{ cidr_block = "0.0.0.0/0", gateway_id = aws_internet_gateway.igw.id }]`, "", true},
		{"a route to a core network that is not known", "route {\n    cidr_block = \"0.0.0.0/0\"\n    core_network_arn = lookup(var.networks, \"main\")\n  }", "", true},
		{"a route that may not exist", "", `resource "aws_route" "r" {
  count                  = var.public ? 1 : 0
  route_table_id         = aws_route_table.rt.id
  destination_cidr_block = "0.0.0.0/0"
  gateway_id             = aws_internet_gateway.igw.id
}`, true},
		{"a route on the VPC's main table", "", `resource "aws_route" "r" {
  route_table_id         = aws_vpc.v.main_route_table_id
  destination_cidr_block = "0.0.0.0/0"
  gateway_id             = aws_internet_gateway.igw.id
}`, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := core.UnresolvedInputs(ingestRoutes(t, c.inTable, c.extra), core.AffectsRoutes)
			if (len(got) > 0) != c.unread {
				t.Errorf("unreadable routes = %v, want any: %v", got, c.unread)
			}
		})
	}
}
