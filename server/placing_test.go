package server_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/server"
)

// drop puts a part on the drawing the way the canvas does: with the subnets it was let go on. The server fills in the rest.
func (s *sketch) drop(id, service string, on []string, ask server.PlaceRequest, settings ...string) string {
	s.t.Helper()
	s.add(id, service, on, nil, settings...)
	ask.IDs = append(ask.IDs, id)
	return s.place(ask)
}

func (s *sketch) place(ask server.PlaceRequest) string {
	s.t.Helper()
	ask.Canvas, ask.Workload = s.Canvas, &s.Workload
	got, err := server.PlaceParts(ask)
	if err != nil {
		s.t.Fatal(err)
	}
	onlyTheNetworkChanged(s.t, "placing "+strings.Join(ask.IDs, " "), s.Canvas, got.Change)
	for _, n := range got.Change.ReplaceNodes {
		if !slices.Contains(ask.IDs, n.ID) {
			s.t.Errorf("placing %v also changes %s", ask.IDs, n.ID)
		}
	}
	for _, e := range got.Change.AddEdges {
		if !slices.Contains(ask.IDs, e.From) {
			s.t.Errorf("placing %v also joins %s to %s", ask.IDs, e.From, e.To)
		}
	}
	s.drawnDesign = s.with(got.Change)
	return got.Says
}

// uses are the parts an attachment leads to, sorted.
func (s *sketch) uses(id string, t core.EdgeType) (out []string) {
	for _, e := range s.Canvas.Edges {
		if e.From == id && e.Type == t {
			out = append(out, e.To)
		}
	}
	slices.Sort(out)
	return out
}

// Nobody types a range, a zone, a port or a rule: what is dropped on the network to begin with goes where it belongs, and
// the arrows between it work.
func TestPlace_WhatIsDroppedOnTheStarterNetworkWorksWithoutARule(t *testing.T) {
	for _, databaseSubnets := range []bool{true, false} {
		s := starter(t, databaseSubnets)
		if says := s.drop("balancer", "aws_lb", []string{"private-a"}, server.PlaceRequest{}); says != `balancer is in Public A and Public B and uses "Load balancer group".` {
			t.Errorf("says %q", says)
		}
		if says := s.drop("server", "aws_instance", []string{"private-b"}, server.PlaceRequest{}); says != `server is in Private B and uses "Server group".` {
			t.Errorf("says %q", says)
		}
		s.drop("orders", "aws_db_instance", []string{"public-a"}, server.PlaceRequest{}, "engine", "postgres")
		s.drop("aurora", "aws_rds_cluster", nil, server.PlaceRequest{VPCID: "vpc"}, "engine", "aurora-mysql")
		databases := []string{"database-a", "database-b"}
		if !databaseSubnets {
			databases = []string{"private-a", "private-b"}
		}
		for id, want := range map[string][]string{"balancer": {"public-a", "public-b"}, "server": {"private-b"}, "orders": databases, "aurora": databases} {
			if got := s.uses(id, core.EdgeTypeContainedIn); !slices.Equal(got, want) {
				t.Errorf("database subnets %v: %s stands in %v, want %v", databaseSubnets, id, got, want)
			}
		}
		s.calls("balancer", "server").calls("server", "orders").calls("server", "aurora")
		everythingWorks(t, "the drawing after three drops", s.drawnDesign)
	}
}

func TestPlace_AServiceStaysWhereItIsPut(t *testing.T) {
	s := starter(t, true)
	s.drop("server", "aws_instance", []string{"public-b"}, server.PlaceRequest{VPCID: "vpc"})
	if got := s.uses("server", core.EdgeTypeContainedIn); !slices.Equal(got, []string{"public-b"}) {
		t.Errorf("it stands in %v, want where it was let go", got)
	}
	s.drop("other", "aws_instance", nil, server.PlaceRequest{VPCID: "vpc"})
	if got := s.uses("other", core.EdgeTypeContainedIn); !slices.Equal(got, []string{"private-a"}) {
		t.Errorf("let go on the VPC beside its subnets, it stands in %v, want the first private one", got)
	}
	if says := s.drop("outside", "aws_instance", nil, server.PlaceRequest{}); says != "" || len(s.uses("outside", core.EdgeTypeContainedIn)) > 0 {
		t.Errorf("let go beside the network it was moved into it: %q", says)
	}
	s.drop("clicked", "aws_instance", nil, server.PlaceRequest{Anywhere: true})
	if got := s.uses("clicked", core.EdgeTypeContainedIn); !slices.Equal(got, []string{"private-a"}) {
		t.Errorf("nobody pointed at a place, and it stands in %v, want where it belongs", got)
	}
	// Another one of a kind goes where there is none yet, so that a lost zone does not take all of them.
	for _, want := range []string{"private-b", "private-a", "private-b"} {
		id := "server-" + want + string(rune('0'+len(s.Canvas.Nodes)))
		if s.drop(id, "aws_instance", nil, server.PlaceRequest{Anywhere: true}); !slices.Equal(s.uses(id, core.EdgeTypeContainedIn), []string{want}) {
			t.Errorf("%s stands in %v, want %s", id, s.uses(id, core.EdgeTypeContainedIn), want)
		}
	}
	if says := s.drop("table", "aws_dynamodb_table", nil, server.PlaceRequest{Anywhere: true}); says != "" {
		t.Errorf("a service that runs outside every network: %q", says)
	}
	s.add("mine", "aws_security_group", nil, nil)
	s.add("careful", "aws_instance", []string{"private-a"}, []string{"mine"})
	if says := s.place(server.PlaceRequest{IDs: []string{"careful"}}); says != "" {
		t.Errorf("it has a security group already: %q", says)
	}
}

// Four subnets by hand say nothing about what they are for. The first of each zone belong together, and so do the second.
func TestPlace_TheOtherZoneIsTheSubnetBesideTheOneItIsPutOn(t *testing.T) {
	s := &sketch{t, drawnDesign{Workload: core.Workload{Regions: []string{"eu-west-1"}, NetworkRanges: []core.NetworkRange{{Region: "eu-west-1", CIDR: "10.16.0.0/12"}}}}}
	s.drop("vpc", "aws_vpc", nil, server.PlaceRequest{})
	for _, id := range []string{"first-a", "first-b", "second-a", "second-b", "third-a"} {
		s.drop(id, "aws_subnet", []string{"vpc"}, server.PlaceRequest{})
	}
	for on, want := range map[string][]string{"second-a": {"second-a", "second-b"}, "second-b": {"second-a", "second-b"}, "first-b": {"first-a", "first-b"}, "third-a": {"first-b", "third-a"}} {
		s.drop("on-"+on, "aws_db_instance", []string{on}, server.PlaceRequest{})
		if got := s.uses("on-"+on, core.EdgeTypeContainedIn); !slices.Equal(got, want) {
			t.Errorf("let go on %s it stands in %v, want %v", on, got, want)
		}
	}
	// The repair for one zone too few chooses in the same way.
	s.add("lone", "aws_db_instance", []string{"second-b"}, nil)
	i := slices.IndexFunc(problemsOf(t, s.drawnDesign).Problems, func(p core.DesignProblem) bool { return p.Code == "too_few_zones" && p.About[0] == "lone" })
	if i < 0 {
		t.Fatal("a database in one zone is no problem")
	}
	if fixed := s.with(problemsOf(t, s.drawnDesign).Problems[i].Fixes[0].Change); !slices.Equal((&sketch{t, fixed}).uses("lone", core.EdgeTypeContainedIn), []string{"second-a", "second-b"}) {
		t.Errorf("the repair puts it in %v", (&sketch{t, fixed}).uses("lone", core.EdgeTypeContainedIn))
	}
}

func TestPlace_ANetworkPartGetsARangeAndAZone(t *testing.T) {
	s := &sketch{t, drawnDesign{Workload: core.Workload{Regions: []string{"eu-west-1"}, NetworkRanges: []core.NetworkRange{{Region: "eu-west-1", CIDR: "10.16.0.0/12"}}}}}
	if says := s.drop("vpc", "aws_vpc", nil, server.PlaceRequest{}); s.node("vpc").CIDRBlock != "10.16.0.0/16" || says != "vpc gets 10.16.0.0/16." {
		t.Errorf("the VPC has %q: %q", s.node("vpc").CIDRBlock, says)
	}
	for i, want := range [][2]string{{"10.16.0.0/24", "eu-west-1a"}, {"10.16.1.0/24", "eu-west-1b"}, {"10.16.2.0/24", "eu-west-1a"}} {
		id := []string{"one", "two", "three"}[i]
		says := s.drop(id, "aws_subnet", []string{"vpc"}, server.PlaceRequest{})
		if n := s.node(id); n.CIDRBlock != want[0] || n.AvailabilityZone != want[1] || says != id+" gets "+want[0]+" in "+want[1]+"." {
			t.Errorf("%s has %q in %q, want %v: %q", id, n.CIDRBlock, n.AvailabilityZone, want, says)
		}
	}
	s.add("typed", "aws_subnet", []string{"vpc"}, nil)
	s.node("typed").CIDRBlock, s.node("typed").AvailabilityZone = "10.16.9.0/24", "eu-west-1c"
	if says := s.place(server.PlaceRequest{IDs: []string{"typed"}}); says != "" || s.node("typed").CIDRBlock != "10.16.9.0/24" {
		t.Errorf("what a person typed was changed: %q", says)
	}

	// A copy of a VPC comes without ranges. It gets one of its own, and its subnets get parts of that.
	s.add("copy", "aws_vpc", nil, nil).add("copied-a", "aws_subnet", []string{"copy"}, nil).add("copied-b", "aws_subnet", []string{"copy"}, nil)
	s.node("copied-a").AvailabilityZone = "eu-west-1c"
	s.place(server.PlaceRequest{IDs: []string{"copied-a", "copied-b", "copy"}})
	if a, b := s.node("copied-a"), s.node("copied-b"); s.node("copy").CIDRBlock != "10.17.0.0/16" || a.CIDRBlock != "10.17.0.0/24" || a.AvailabilityZone != "eu-west-1c" || b.CIDRBlock != "10.17.1.0/24" {
		t.Errorf("the copy has %q with %q in %q and %q", s.node("copy").CIDRBlock, a.CIDRBlock, a.AvailabilityZone, b.CIDRBlock)
	}
	if problems := problemsOf(t, s.drawnDesign).Problems; len(problems) > 0 {
		t.Errorf("after filling in everything: %q", problems[0].Title)
	}
}

func TestPlace_RefusesWhatItCannotFind(t *testing.T) {
	const canvas = `"canvas":{"nodes":[],"edges":[]}`
	for body, want := range map[string]int{`{` + canvas + `}`: http.StatusBadRequest, `{` + canvas + `,"ids":["gone"]}`: http.StatusUnprocessableEntity} {
		if _, code, answer := ask[server.Change](t, server.PlaceHandler(), "POST", body); code != want {
			t.Errorf("%s: got %d %s, want %d", body, code, answer, want)
		}
	}
	if _, code, answer := ask[server.Change](t, server.AddZoneHandler(), "POST", `{`+canvas+`,"vpc_id":"gone"}`); code != http.StatusUnprocessableEntity {
		t.Errorf("got %d %s, want 422", code, answer)
	}
}

func TestAddZone_DrawsTheSameSubnetsInTheNextZone(t *testing.T) {
	s := shop(t)
	add := func() string {
		got, err := server.AddZone(server.AddZoneRequest{Canvas: s.Canvas, Workload: &s.Workload, VPCID: "vpc"})
		if err != nil {
			t.Fatal(err)
		}
		onlyTheNetworkChanged(t, "a zone more", s.Canvas, got.Change)
		if len(got.Change.ReplaceNodes)+len(got.Change.RemoveEdges) > 0 {
			t.Errorf("it changes what was there: %+v", got.Change)
		}
		s.drawnDesign = s.with(got.Change)
		return got.Says
	}
	if says := add(); !strings.Contains(says, "Public C") || !strings.Contains(says, "eu-west-1c") {
		t.Errorf("says %q", says)
	}
	byName := map[string]core.CanvasNode{}
	for _, n := range s.Canvas.Nodes {
		byName[n.Label] = n
	}
	for name, routes := range map[string]string{"Public C": "Public routes", "Private C": "Private routes C", "Database C": "Database routes"} {
		n := byName[name]
		if n.AvailabilityZone != "eu-west-1c" || n.CIDRBlock == "" || !slices.Contains(s.uses(n.ID, core.EdgeTypeDependsOn), byName[routes].ID) {
			t.Errorf("%s is %+v and uses %v, want %s", name, n, s.uses(n.ID, core.EdgeTypeDependsOn), routes)
		}
	}
	if gateway := byName["NAT gateway C"]; !slices.Equal(s.uses(gateway.ID, core.EdgeTypeContainedIn), []string{byName["Public C"].ID}) || byName["Private routes C"].Routes[0].Target != gateway.ID {
		t.Errorf("the new private subnet leaves through %v, want a NAT gateway in its own zone", byName["Private routes C"].Routes)
	}
	everythingWorks(t, "with a third zone", s.drawnDesign)
	if before := len(s.Canvas.Nodes); add() != "eu-west-1 has no other zone to choose from." || len(s.Canvas.Nodes) != before {
		t.Error("the region has three zones, and it found a fourth")
	}
}
