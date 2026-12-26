package server_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"preflight/core"
)

// twoNetworks is the shop in "Shop network", with a second VPC beside it: "Data network", with two public and two private
// subnets of its own.
func twoNetworks(t *testing.T) *sketch {
	s := shop(t)
	s.node("vpc").Label = "Shop network"
	s.node("balancer").Label = "Entry"
	s.add("data", "aws_vpc", nil, nil)
	s.node("data").Label, s.node("data").CIDRBlock = "Data network", "10.8.0.0/16"
	s.add("data-gateway", "aws_internet_gateway", []string{"data"}, nil)
	s.add("data-public", "aws_route_table", []string{"data"}, nil).add("data-private", "aws_route_table", []string{"data"}, nil)
	s.node("data-public").Routes = []core.CanvasRoute{{DestinationCIDR: "0.0.0.0/0", Target: "data-gateway"}}
	for i, letter := range []string{"a", "b"} {
		for j, kind := range []string{"public", "private"} {
			id := "data-" + kind + "-" + letter
			s.add(id, "aws_subnet", []string{"data"}, []string{"data-" + kind})
			n := s.node(id)
			n.Label = "Data " + kind + " " + strings.ToUpper(letter)
			n.CIDRBlock, n.AvailabilityZone = fmt.Sprintf("10.8.%d.0/24", 2*i+j), "eu-west-1"+letter
		}
	}
	return s
}

func (s *sketch) stands(id string, in ...string) *sketch {
	s.Canvas.Edges = slices.DeleteFunc(s.Canvas.Edges, func(e core.CanvasEdge) bool { return e.From == id && e.Type == core.EdgeTypeContainedIn })
	for _, subnet := range in {
		s.join(core.EdgeTypeContainedIn, id, subnet)
	}
	return s
}

func inTwoNetworks(got []core.DesignProblem) (out []core.DesignProblem) {
	for _, p := range got {
		if p.Code == "two_networks" {
			out = append(out, p)
		}
	}
	return out
}

// A service in subnets of two VPCs is one problem, with a button for each VPC it could stay in.
func TestTwoNetworks_AButtonForEachVPC(t *testing.T) {
	const shopOnly, dataOnly = "Keep Entry in Shop network only", "Keep Entry in Data network only"
	for _, c := range []struct {
		name  string
		in    []string
		fixes []string
		clear bool       // no guess, so "Fix all" does it. It is one when the server is in the other VPC
		after [][]string // where it stands after each fix. "new" is a subnet that was not there
		says  string     // of the first
	}{
		{"one subnet of each", []string{"public-a", "data-public-b"}, []string{shopOnly, dataOnly}, false, [][]string{{"public-a", "public-b"}, {"data-public-a", "data-public-b"}},
			"Entry also stands in Public B. Entry leaves Data public B."},
		{"two of one and one of the other", []string{"public-a", "public-b", "data-public-a"}, []string{shopOnly, dataOnly}, true, [][]string{{"public-a", "public-b"}, {"data-public-a", "data-public-b"}},
			"Entry leaves Data public A."},
		{"the one with more comes first, whatever was drawn first", []string{"public-a", "data-public-a", "data-public-b"}, []string{dataOnly, shopOnly}, false, [][]string{{"data-public-a", "data-public-b"}, {"public-a", "public-b"}},
			"Entry leaves Public A. Its connection with server then crosses to another VPC."},
		{"two of each", []string{"public-a", "public-b", "data-public-a", "data-public-b"}, []string{shopOnly, dataOnly}, false, [][]string{{"public-a", "public-b"}, {"data-public-a", "data-public-b"}},
			"Entry leaves Data public A and Data public B."},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := twoNetworks(t).stands("balancer", c.in...)
			got := problemsOf(t, s.drawnDesign)
			if must := mustFix(got.Problems); len(must) != 1 || must[0].ID != "two_networks:balancer" {
				t.Fatalf("it says %v, want this one thing", titles(got.Problems))
			}
			p := mustFix(got.Problems)[0]
			if p.Title != "Entry stands in Shop network and Data network" && p.Title != "Entry stands in Data network and Shop network" {
				t.Errorf("title %q", p.Title)
			}
			if p.Why != "All its subnets have to be in one VPC." || p.Source == nil || p.About[0] != "balancer" || !slices.Contains(p.Arrows, "balancer>server") {
				t.Errorf("%q about %v stops %v, source %v", p.Why, p.About, p.Arrows, p.Source)
			}
			if !slices.Equal(labels(p), c.fixes) || p.Fixes[0].Says != c.says {
				t.Fatalf("offers %q and says %q, want %q and %q", labels(p), p.Fixes[0].Says, c.fixes, c.says)
			}
			if (got.FixAll != nil) != c.clear || p.Choose == c.clear {
				t.Errorf("fix all offered: %v, a person has to choose: %v, and it is clear: %v", got.FixAll != nil, p.Choose, c.clear)
			}
			for i, f := range p.Fixes {
				after := &sketch{t, s.with(f.Change)}
				if in := after.uses("balancer", core.EdgeTypeContainedIn); !slices.Equal(in, c.after[i]) {
					t.Errorf("after %q it stands in %v, want %v", f.Label, in, c.after[i])
				}
				if left := mustFix(problemsOf(t, after.drawnDesign).Problems); len(left) > 0 {
					t.Errorf("after %q: %v", f.Label, titles(left))
				}
			}
			if c.clear {
				after := s.with(got.FixAll.Change)
				if left := mustFix(problemsOf(t, after).Problems); len(left) > 0 {
					t.Errorf("after all: %v", titles(left))
				}
			}
		})
	}
}

// Every service AWS's pages keep in one VPC, and those they do not.
func TestTwoNetworks_OnlyWhereThePageSaysSo(t *testing.T) {
	for _, c := range []struct {
		service  string
		settings []string
		one      bool
	}{
		{"aws_lb", []string{"load_balancer_type", "application"}, true}, {"aws_lb", []string{"load_balancer_type", "network"}, true}, {"aws_lb", nil, true},
		{"aws_autoscaling_group", nil, true}, {"aws_ecs_service", nil, true}, {"aws_eks_cluster", nil, true}, {"aws_lambda_function", nil, true},
		{"aws_db_instance", nil, true}, {"aws_db_subnet_group", nil, true}, {"aws_rds_cluster", nil, true}, {"aws_docdb_cluster", nil, true}, {"aws_neptune_cluster", nil, true},
		{"aws_redshift_cluster", nil, true}, {"aws_elasticache_replication_group", nil, true}, {"aws_elasticache_subnet_group", nil, true}, {"aws_elasticache_serverless_cache", nil, true},
		{"aws_memorydb_cluster", nil, true}, {"aws_msk_cluster", nil, true}, {"aws_opensearch_domain", nil, true}, {"aws_service:elastic-file-system", nil, true},
		{"aws_vpc_endpoint", []string{"vpc_endpoint_type", "Interface", "service_name", "com.amazonaws.eu-west-1.sqs", "private_dns_enabled", "true"}, true},
		// An instance takes network interfaces of other VPCs, and the page about node groups does not say.
		{"aws_instance", nil, false}, {"aws_eks_node_group", nil, false},
	} {
		s := twoNetworks(t).add("it", c.service, []string{"private-a", "private-b", "data-private-a"}, []string{"private-group"}, c.settings...)
		got := problemsOf(t, s.drawnDesign)
		found := inTwoNetworks(got.Problems)
		if (len(found) == 1) != c.one || len(found) > 1 {
			t.Errorf("%s %v: %d problems, want one: %v (%v)", c.service, c.settings, len(found), c.one, titles(got.Problems))
			continue
		}
		if !c.one {
			continue
		}
		if p := found[0]; p.Source == nil || !strings.HasPrefix(p.Source.URL, "https://docs.aws.amazon.com/") || len(p.Fixes) != 2 {
			t.Errorf("%s: source %v and fixes %q", c.service, p.Source, labels(p))
		}
		if must := mustFix(got.Problems); len(must) != 1 {
			t.Errorf("%s: one cause gives %v", c.service, titles(must))
		}
	}
}

// Not clearly more is a guess, and a guess is not part of "Fix all".
func TestTwoNetworks_ThreeAgainstTwoIsAGuess(t *testing.T) {
	s := twoNetworks(t).add("it", "aws_lambda_function", []string{"private-a", "private-b", "public-a", "data-private-a", "data-private-b"}, []string{"private-group"})
	got := problemsOf(t, s.drawnDesign)
	if p := inTwoNetworks(got.Problems); len(p) != 1 || !slices.Equal(labels(p[0]), []string{"Keep it in Shop network only", "Keep it in Data network only"}) || got.FixAll != nil {
		t.Errorf("got %v, fix all %v", titles(got.Problems), got.FixAll)
	}
}

// Drag the first subnet away or the second: the first button is the one that keeps the connection.
func TestTwoNetworks_TheVPCOfTheConnectionComesFirst(t *testing.T) {
	for _, moved := range []string{"public-a", "public-b"} {
		s := twoNetworks(t).stands(moved, "data")
		p := inTwoNetworks(problemsOf(t, s.drawnDesign).Problems)
		if len(p) != 1 || len(p[0].Fixes) != 2 || p[0].Fixes[0].Label != "Keep Entry in Shop network only" || strings.Contains(p[0].Fixes[0].Says, "another VPC") || !strings.HasSuffix(p[0].Fixes[1].Says, "Its connection with server then crosses to another VPC.") {
			t.Errorf("%s moved: %+v", moved, p)
		}
	}
}

// What a choice uncovers is put right with it: this endpoint has two subnets in one zone left in either VPC.
func TestTwoNetworks_WhatAChoiceUncoversIsFixedWithIt(t *testing.T) {
	s := twoNetworks(t).add("it", "aws_vpc_endpoint", []string{"private-a", "public-a", "data-private-a", "data-public-a"}, []string{"private-group"},
		"vpc_endpoint_type", "Interface", "service_name", "com.amazonaws.eu-west-1.sqs", "private_dns_enabled", "true")
	p := inTwoNetworks(problemsOf(t, s.drawnDesign).Problems)
	if len(p) != 1 || !slices.Equal(labels(p[0]), []string{"Keep it in Shop network only, and fix the rest", "Keep it in Data network only, and fix the rest"}) {
		t.Fatalf("got %+v", p)
	}
	for _, f := range p[0].Fixes {
		if left := mustFix(problemsOf(t, s.with(f.Change)).Problems); len(left) > 0 || !strings.Contains(f.Says, "it leaves") {
			t.Errorf("%q says %q and leaves %v", f.Label, f.Says, titles(left))
		}
	}
}

// Another mistake in the design is still found and can still be repaired by itself. "Fix all" waits for the choice.
func TestTwoNetworks_AGuessHidesNothingElse(t *testing.T) {
	s := twoNetworks(t).stands("balancer", "public-a", "data-public-b")
	s.leave("server", "private-group")
	got := problemsOf(t, s.drawnDesign)
	i := slices.IndexFunc(got.Problems, func(p core.DesignProblem) bool { return p.ID == "no_security_group:server" })
	if i < 0 || len(got.Problems[i].Fixes) == 0 || len(inTwoNetworks(got.Problems)) != 1 || got.FixAll != nil {
		t.Fatalf("got %v, fix all %v", titles(got.Problems), got.FixAll != nil)
	}
	kept := s.with(inTwoNetworks(got.Problems)[0].Fixes[0].Change)
	if again := problemsOf(t, kept); again.FixAll == nil || len(mustFix(again.Problems)) != 1 {
		t.Errorf("once it is chosen: %v, fix all %v", titles(again.Problems), again.FixAll != nil)
	}
}

// Somebody drags one of the two subnets of a load balancer into the other VPC. Its range does not fit there either.
func TestTwoNetworks_ASharedSubnetIsMovedToAnotherVPC(t *testing.T) {
	s := twoNetworks(t).stands("public-b", "data")
	got := problemsOf(t, s.drawnDesign)
	found := inTwoNetworks(got.Problems)
	if len(found) != 1 || !slices.Equal(labels(found[0]), []string{"Keep Entry in Shop network only", "Keep Entry in Data network only"}) {
		t.Fatalf("got %v", titles(got.Problems))
	}
	first := found[0].Fixes[0]
	after := &sketch{t, s.with(first.Change)}
	in := after.uses("balancer", core.EdgeTypeContainedIn)
	if len(in) != 2 || in[0] != "public-a" || after.node(in[1]).AvailabilityZone != "eu-west-1b" || !slices.Equal(after.uses(in[1], core.EdgeTypeContainedIn), []string{"vpc"}) {
		t.Errorf("it stands in %v", in)
	}
	if other := found[0].Fixes[1].Says; !strings.HasSuffix(other, "Its connection with server then crosses to another VPC.") {
		t.Errorf("the other one says %q, and not what it leaves behind", other)
	}
	if !strings.Contains(first.Says, "Entry leaves Public B in Data network.") {
		t.Errorf("it says %q: two subnets have one name, so it has to say which", first.Says)
	}
}

// A subnet that is dropped beside both VPCs is in none, so nobody can say yet that the load balancer is in two. The VPC
// the load balancer is in is the one it goes to first.
func TestTwoNetworks_ASubnetInNoVPCIsNotInAnother(t *testing.T) {
	s := twoNetworks(t)
	s.node("vpc").ID = "shop"
	for i := range s.Canvas.Edges {
		if e := &s.Canvas.Edges[i]; e.To == "vpc" {
			e.To = "shop" // so that "data" comes first
		}
	}
	s.leave("public-b", "shop")
	got := problemsOf(t, s.drawnDesign)
	if must := mustFix(got.Problems); len(must) != 1 || must[0].ID != "subnet_network:public-b" || !slices.Equal(labels(must[0]), []string{"Put Public B in Shop network"}) {
		t.Errorf("got %v with %q", titles(got.Problems), labels(got.Problems[0]))
	}
}

// A design from before names the VPC of a service as well as its subnets. Both have to say the same in the end.
func TestTwoNetworks_AServiceThatNamesItsVPC(t *testing.T) {
	s := twoNetworks(t).stands("balancer", "public-a", "public-b", "data-public-a", "data")
	p := inTwoNetworks(problemsOf(t, s.drawnDesign).Problems)
	if len(p) != 1 || len(p[0].Fixes) != 2 {
		t.Fatalf("got %v", titles(p))
	}
	if in := (&sketch{t, s.with(p[0].Fixes[0].Change)}).uses("balancer", core.EdgeTypeContainedIn); !slices.Equal(in, []string{"public-a", "public-b"}) {
		t.Errorf("it stands in %v", in)
	}
}
