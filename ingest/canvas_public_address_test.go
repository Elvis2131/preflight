package ingest_test

import (
	"testing"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers"
	"preflight/tests/openservices"
)

// The canvas has no launch-time address setting, on an instance or its subnet, so "cannot be said here" must not
// read as "has none".
func TestIngestCanvas_LaunchTimeAddressStaysUnknown(t *testing.T) {
	reg := loadRegistry(t)
	if m := reg["aws_instance"]; m.PublicAddressModel != providers.PublicAddressLaunchAttribute || m.IngestOnly {
		t.Fatalf("precondition: aws_instance is %+v, want one the canvas can draw that gets its address at launch", m)
	}

	doc := openDatabase(core.CanvasDocument{
		Nodes: []core.CanvasNode{
			{ID: "db", Type: "managed_database", Label: "DB", ServiceID: "aws_db_instance"},
			{ID: "lb", Type: "load_balancer", Label: "LB", ServiceID: "aws_lb"},
			{ID: "vm", Type: "compute", Label: "VM", ServiceID: "aws_instance"},
		},
		Edges: []core.CanvasEdge{{ID: "p", Type: "contained_in", From: "vm", To: "subnet"}},
	})
	res, err := ingest.IngestCanvas(doc, reg, 1)
	if err != nil || res.IR == nil {
		t.Fatalf("ingest: %v %+v", err, res.Insufficient)
	}
	for _, tr := range []core.Trace{
		openservices.BuildTrace(res.IR, "", "vm", "0.0.0.0/0", "tcp", 443),
		openservices.BuildOutboundTrace(res.IR, "vm", "tcp", 443),
	} {
		var got *core.TraceStep
		for i, s := range tr.Steps {
			if s.Step == "public_address" {
				got = &tr.Steps[i]
			}
		}
		if got == nil || got.Decision != core.TraceNotAssessable {
			t.Errorf("%s -> %s: public_address = %+v, want not assessable", tr.Source, tr.Destination, got)
		}
	}
}

// A load balancer's type is a sizing setting on the canvas, and the scheme default does not cover one type.
func TestIngestCanvas_SchemeDefaultSkipsGatewayLoadBalancers(t *testing.T) {
	for kind, want := range map[string]core.TraceDecision{"gateway": core.TraceNotAssessable, "application": core.TraceAllow, "": core.TraceAllow} {
		doc := openDatabase(core.CanvasDocument{
			Nodes: []core.CanvasNode{
				{ID: "db", Type: "managed_database", Label: "DB", ServiceID: "aws_db_instance"},
				{ID: "lb", Type: "load_balancer", Label: "LB", ServiceID: "aws_lb", Sizing: map[string]string{"load_balancer_type": kind}},
			},
			Edges: []core.CanvasEdge{{ID: "p", Type: "contained_in", From: "lb", To: "subnet"}},
		})
		res, err := ingest.IngestCanvas(doc, loadRegistry(t), 1)
		if err != nil || res.IR == nil {
			t.Fatalf("ingest: %v", err)
		}
		found := false
		for _, s := range openservices.BuildTrace(res.IR, "", "lb", "0.0.0.0/0", "tcp", 443).Steps {
			if s.Step == "public_address" {
				found = true
				if s.Decision != want {
					t.Errorf("type %q: got %s (%s), want %s", kind, s.Decision, s.Reason, want)
				}
			}
		}
		if !found {
			t.Errorf("type %q: no public_address step", kind)
		}
	}
}

// A drawn NAT gateway can say it is private with the provider's own setting, like any other attribute.
func TestIngestCanvas_PrivateNATGatewayIsNoWayToTheInternet(t *testing.T) {
	for kind, want := range map[string]core.TraceDecision{"private": core.TraceDeny, "public": core.TraceAllow, "": core.TraceAllow} {
		doc := openDatabase(core.CanvasDocument{
			Nodes: []core.CanvasNode{
				{ID: "db", Type: "managed_database", Label: "DB", ServiceID: "aws_db_instance"},
				{ID: "lb", Type: "load_balancer", Label: "LB", ServiceID: "aws_lb"},
				{ID: "vm", Type: "compute", Label: "VM", ServiceID: "aws_instance"},
				{ID: "nat", Type: "network_boundary", Label: "NAT", ServiceID: "aws_nat_gateway", Capability: map[string]string{"connectivity_type": kind}},
				{ID: "rt", Type: "network_boundary", Label: "Routes", ServiceID: "aws_route_table", Routes: []core.CanvasRoute{{DestinationCIDR: "0.0.0.0/0", Target: "nat"}}},
				{ID: "inner", Type: "network_boundary", Label: "Inner", ServiceID: "aws_subnet"},
			},
			Edges: []core.CanvasEdge{{ID: "p", Type: "contained_in", From: "vm", To: "inner"}, {ID: "r", Type: "depends_on", From: "inner", To: "rt"}},
		})
		res, err := ingest.IngestCanvas(doc, loadRegistry(t), 1)
		if err != nil || res.IR == nil {
			t.Fatalf("ingest: %v", err)
		}
		found := false
		for _, s := range openservices.BuildOutboundTrace(res.IR, "vm", "tcp", 443).Steps {
			if s.Step == "route_selection" {
				found = true
				if s.Decision != want {
					t.Errorf("connectivity_type %q: route %s (%s), want %s", kind, s.Decision, s.Reason, want)
				}
			}
		}
		if !found {
			t.Errorf("connectivity_type %q: the route was not checked", kind)
		}
	}
}
