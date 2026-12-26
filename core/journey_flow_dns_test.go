package core_test

// A DNS record is name resolution, not a network hop. AWS's Route 53 Developer Guide ("How Amazon
// Route 53 routes traffic for your domain"): the name server "gets the associated value, such as the
// IP address for a web server, and returns the IP address"; then "the web browser sends a request ...
// to the IP address". The request never travels through the record, and a record has no network
// interface, so no security group or NACL can attach to it. A journey that lists one must not be
// asked for a security group on it.
//
// What marks a node as name resolution only is data (RawAttributes["network_role"] ==
// "name_resolution", stamped from the provider mapping), never a provider name in core (I1). A DNS
// node without that role (for example a resolver endpoint, which does sit in subnets) is still traced.

import (
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

func dnsFlowIR(role string) *core.IR {
	ir := buildFlowTestIR(true, true)
	dns := rtCapable("dnsrec", core.NodeTypeDNS, core.CapabilityRequestSimulation)
	if role != "" {
		dns.RawAttributes["network_role"] = role
	}
	ir.Nodes = append(ir.Nodes, dns)
	return ir
}

func TestComputeJourneyFlow_NameResolutionHopIsNotTracedAsNetwork(t *testing.T) {
	ir := dnsFlowIR("name_resolution")
	j := core.DeclaredJourney{ID: "j1", Path: []string{"app", "dnsrec", "db"}, Protocol: "tcp", Port: 5432}
	flow := openservices.ComputeJourneyFlow(ir, j, nil)
	if !flow.Flows || flow.NotAssessable {
		t.Fatalf("a name-resolution hop must not block the journey: %+v", flow)
	}
	// The network path is app -> db. No hop is traced into the record, and the record is never a source.
	if len(flow.Hops) != 1 || flow.Hops[0].From != "app" || flow.Hops[0].To != "db" || !flow.Hops[0].Allowed {
		t.Fatalf("want exactly one traced hop app->db, got %+v", flow.Hops)
	}
	for _, h := range flow.Hops {
		if h.From == "dnsrec" || h.To == "dnsrec" {
			t.Errorf("a DNS record must never be a traced hop endpoint: %+v", h)
		}
	}
	if len(flow.ReachedByGroup) != 3 {
		t.Errorf("every group keeps its slot so the UI's group indices stay aligned: %v", flow.ReachedByGroup)
	}
}

// Nothing is sent to a record, so nothing says that the traffic of a journey that ends there arrives anywhere. It must
// not read as one that flows, and a record is no place that blocks it either.
func TestComputeJourneyFlow_NameResolutionAsFinalHop(t *testing.T) {
	ir := dnsFlowIR("name_resolution")
	for _, from := range []string{"app", core.JourneyInternetSentinel} {
		for _, protocol := range []string{"tcp", "udp"} {
			j := core.DeclaredJourney{ID: "j1", Path: []string{from, "dnsrec"}, Protocol: protocol, Port: 53}
			flow := openservices.ComputeJourneyFlow(ir, j, nil)
			if flow.Flows || !flow.NotAssessable || flow.BlockedAt != "dnsrec" || !strings.Contains(flow.BlockedReason, "only looked up") {
				t.Errorf("%s over %s: want could not be checked, got %+v", from, protocol, flow)
			}
			if len(flow.Hops) != 1 || flow.Hops[0].Network != core.NetworkCouldNotCheck || (flow.Hops[0].Connection == nil) != (from == core.JourneyInternetSentinel) {
				t.Errorf("%s over %s: want one hop, with what the findings say about the connection, got %+v", from, protocol, flow.Hops)
			}
		}
	}
}

func TestComputeJourneyFlow_NameResolutionStillStopsWhenTheRecordIsKilled(t *testing.T) {
	ir := dnsFlowIR("name_resolution")
	j := core.DeclaredJourney{ID: "j1", Path: []string{"app", "dnsrec", "db"}, Protocol: "tcp", Port: 5432}
	flow := openservices.ComputeJourneyFlow(ir, j, map[string]bool{"dnsrec": true})
	if flow.Flows || flow.BlockedAt != "dnsrec" {
		t.Fatalf("losing the record means the name cannot be resolved, so the journey must stop there: %+v", flow)
	}
}

func TestComputeJourneyFlow_DNSNodeWithoutTheRoleIsStillTraced(t *testing.T) {
	ir := dnsFlowIR("") // e.g. a resolver endpoint: it has network interfaces, so it is a real endpoint
	j := core.DeclaredJourney{ID: "j1", Path: []string{"app", "dnsrec"}, Protocol: "tcp", Port: 53}
	flow := openservices.ComputeJourneyFlow(ir, j, nil)
	if flow.Flows {
		t.Fatalf("an endpoint without the name_resolution role has no security group here and must stay undecided: %+v", flow)
	}
	if !flow.NotAssessable || flow.BlockedAt != "dnsrec" {
		t.Fatalf("want not_assessable at the endpoint (never a guessed pass or deny), got %+v", flow)
	}
}
