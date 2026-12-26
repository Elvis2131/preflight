package server_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/server"
)

// Every fix that is ever offered keeps its word: the problem is gone, nothing new has to be fixed, every connection that
// worked still works, and nothing else in the design changed.
func TestEveryFix_KeepsItsWord(t *testing.T) {
	t.Parallel()
	seen := fixCount{}
	for name, d := range everyDrawnDesign(t) {
		seen.check(t, name, d)
	}
	if len(seen.fixes) == 0 {
		t.Error("no design offers a fix, so nothing was checked")
	}
}

// randomDesigns is how many random designs are looked at: more of them by hand, where every one is another.
func randomDesigns() int {
	if n, err := strconv.Atoi(os.Getenv("PREFLIGHT_RANDOM_DESIGNS")); err == nil {
		return n
	}
	return 200
}

func TestEveryFix_KeepsItsWordInRandomDesigns(t *testing.T) {
	t.Parallel()
	count := randomDesigns()
	each := make([]fixCount, count)
	t.Run("each", func(t *testing.T) { // comes back when all of them are done
		for seed := range count {
			name := fmt.Sprintf("random design %d", seed)
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				each[seed].check(t, name, randomDesign(t, rand.New(rand.NewPCG(uint64(seed), 7))))
			})
		}
	})
	if t.Failed() {
		return
	}
	seen := fixCount{}
	for _, c := range each {
		seen.add(c)
	}
	t.Logf("%d designs, %d problems that must be fixed, %d of them with no fix (%v), fixes: %v", count, seen.must, seen.without, seen.withoutOf, seen.fixes)
	for _, code := range []string{"network_range", "subnet_range", "range_start", "missing_range", "networks_overlap", "outside_project_range", "zone_region", "zone_unlisted", "missing_zone", "subnet_network",
		"gateway_place", "too_few_zones", "not_in_subnet", "route_target", "rule_unreadable", "network_acl", "no_security_group", "security_group_in", "security_group_out", "no_way_out", "default_acl", "endpoint", "endpoint_service", "two_networks", "all"} {
		if seen.fixes[code] == 0 {
			t.Errorf("no random design was offered a fix for %s, so it was not checked", code)
		}
	}
	if seen.without*10 > seen.must {
		t.Errorf("%d of %d problems have no fix, want at most one in ten: %v", seen.without, seen.must, seen.withoutOf)
	}
}

// A large design in which nearly everything is wrong is still answered: every problem is in the list, the first ones have
// repairs of their own, one press puts all of it right, and the answer does not grow out of hand. It is the same each time.
func TestEveryFix_OfALargeDesign(t *testing.T) {
	t.Parallel()
	d, pairs := starter(t, true), 45
	for i := range pairs {
		app, db := fmt.Sprintf("app-%d", i), fmt.Sprintf("db-%d", i)
		d.add("group-"+app, "aws_security_group", nil, nil).add(app, "aws_instance", []string{[]string{"private-a", "private-b"}[i%2]}, []string{"group-" + app}).add(db, "aws_db_instance", nil, nil, "engine", "postgres").calls(app, db)
	}
	got := problemsOf(t, d.drawnDesign)
	must := mustFix(got.Problems)
	if len(must) < 2*pairs || got.FixAll == nil {
		t.Fatalf("%d problems, fix all: %v", len(must), got.FixAll != nil)
	}
	for _, p := range must[:20] {
		if len(p.Fixes) == 0 {
			t.Errorf("%s: no repair", p.Title)
		}
	}
	if left := mustFix(problemsOf(t, d.with(got.FixAll.Change)).Problems); len(left) > 0 {
		t.Errorf("after Fix all: %v", titles(left))
	}
	first, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := json.Marshal(problemsOf(t, d.drawnDesign)); string(first) != string(again) {
		t.Error("the same design has another answer the second time")
	}
	if len(first) > 2<<20 {
		t.Errorf("the answer has %d bytes", len(first))
	}
}

// Whoever presses what is offered, in any order, gets to an end, and nothing that worked stops on the way. A repair that is
// pressed twice does the same as pressed once.
func TestEveryFix_InAnyOrder(t *testing.T) {
	t.Parallel()
	for seed := range max(20, randomDesigns()/10) {
		r := rand.New(rand.NewPCG(uint64(seed), 11))
		d := randomDesign(t, r)
		worked, pressed := workingIn(t, d), []string{}
		for {
			var fixes []core.DesignFix
			for _, p := range problemsOf(t, d).Problems {
				fixes = append(fixes, p.Fixes...)
			}
			if len(fixes) == 0 {
				break
			}
			f := pick(r, fixes)
			if pressed = append(pressed, f.Label); len(pressed) > 40 {
				t.Fatalf("random design %d never ends: %q", seed, pressed)
			}
			once := d.with(f.Change)
			if twice := once.with(f.Change); !sameList(once.Canvas, twice.Canvas) {
				t.Fatalf("random design %d: pressing %q twice is not the same as once", seed, f.Label)
			}
			d = once
		}
		works := workingIn(t, d)
		for id := range worked {
			if works[id] == "" {
				t.Errorf("random design %d: %s does not work any more after %q", seed, id, pressed)
			}
		}
	}
}

type fixCount struct {
	fixes, withoutOf map[string]int
	must, without    int
}

func (c *fixCount) add(other fixCount) {
	if c.fixes == nil {
		c.fixes, c.withoutOf = map[string]int{}, map[string]int{}
	}
	for code, n := range other.fixes {
		c.fixes[code] += n
	}
	for code, n := range other.withoutOf {
		c.withoutOf[code] += n
	}
	c.must, c.without = c.must+other.must, c.without+other.without
}

// check applies every fix offered for a design, each to the design as it was.
func (c *fixCount) check(t *testing.T, name string, d drawnDesign) {
	t.Helper()
	if c.fixes == nil {
		c.fixes, c.withoutOf = map[string]int{}, map[string]int{}
	}
	before, worked := problemsOf(t, d), workingIn(t, d)
	for _, p := range before.Problems {
		if p.Level == core.ProblemMustFix {
			if c.must++; len(p.Fixes) == 0 {
				c.without++
				c.withoutOf[p.Code]++
			}
		}
		if p.Title == "" || p.Why == "" || p.Fixes == nil || p.Arrows == nil {
			t.Errorf("%s: %s says too little: %+v", name, p.ID, p)
		}
		for _, f := range p.Fixes {
			c.fixes[p.Code]++
			what := fmt.Sprintf("%s: %q for %q", name, f.Label, p.ID)
			after := problemsOf(t, d.with(f.Change)).Problems
			if slices.ContainsFunc(after, func(q core.DesignProblem) bool { return q.ID == p.ID }) {
				t.Errorf("%s: the problem is still there", what)
			}
			keepsItsWord(t, what, d, f, worked, before.Problems, after)
			newRulesFit(t, what, d.Canvas, f.Change, before.FixAll)
			if p.Code == "network_acl" && !strings.HasPrefix(f.Label, "Fix ") { // not the one that repairs everything else as well
				onlyPortsAreExtended(t, what, d.Canvas, f.Change)
			}
		}
	}
	if f := before.FixAll; f != nil {
		c.fixes["all"]++
		after := problemsOf(t, d.with(f.Change)).Problems
		if left := mustFix(after); len(left) > 0 {
			t.Errorf("%s: after fixing all, %q is still to fix", name, left[0].Title)
		}
		keepsItsWord(t, name+": all", d, *f, worked, before.Problems, after)
		newRulesFit(t, name+": all", d.Canvas, f.Change, f)
	}
}

// onlyPortsAreExtended checks that the repair of a network ACL leaves every rule that is there: a deny rule as it is, and an
// allow rule with the same addresses and at least the ports it had. A rule only gets another number when there was no room.
func onlyPortsAreExtended(t *testing.T, what string, before core.CanvasDocument, change core.CanvasChange) {
	t.Helper()
	for _, n := range change.ReplaceNodes {
		old := before.Nodes[slices.IndexFunc(before.Nodes, func(o core.CanvasNode) bool { return o.ID == n.ID })]
		for i, was := range old.NACLRules {
			is := n.NACLRules[i]
			longer := is.Action == "allow" && is.FromPort <= was.FromPort && is.ToPort >= was.ToPort
			if is.Number = was.Number; longer {
				is.FromPort, is.ToPort = was.FromPort, was.ToPort
			}
			if was.CIDRBlock = strings.TrimSpace(was.CIDRBlock); is != was {
				t.Errorf("%s: %+v is now %+v", what, was, n.NACLRules[i])
			}
		}
	}
}

func keepsItsWord(t *testing.T, what string, d drawnDesign, f core.DesignFix, worked map[string]string, before, after []core.DesignProblem) {
	t.Helper()
	if f.Label == "" || f.Says == "" || strings.HasPrefix(f.Says, ".") || strings.Contains(f.Says, "%!") {
		t.Errorf("%s: says %q", what, f.Says)
	}
	for _, q := range mustFix(after) {
		if !slices.ContainsFunc(mustFix(before), func(p core.DesignProblem) bool { return p.ID == q.ID }) {
			t.Errorf("%s: now %q has to be fixed", what, q.Title)
		}
	}
	works := workingIn(t, d.with(f.Change))
	for id, why := range worked {
		if works[id] == "" {
			t.Errorf("%s: %s worked (%s), and does not any more", what, id, why)
		}
	}
	onlyTheNetworkChanged(t, what, d.Canvas, f.Change)
	opensOnlyWhatItSays(t, what, d.Canvas, f)
	was := sentToTheInternet(d.Canvas)
	for _, id := range sentToTheInternet(d.with(f.Change).Canvas) {
		holds := slices.ContainsFunc(d.Canvas.Edges, func(e core.CanvasEdge) bool {
			return e.Type == core.EdgeTypeContainedIn && e.To == id && slices.ContainsFunc(d.Canvas.Nodes, func(n core.CanvasNode) bool { return n.ID == e.From && slices.Contains(notForPublic, n.ServiceID) })
		})
		if holds && !slices.Contains(was, id) && !strings.Contains(f.Says, "public") {
			t.Errorf("%s: %s with something private in it is a public subnet now, and it only says %q", what, id, f.Says)
		}
	}
}

// ruleRanges are the ranges the rules of a part are for.
func ruleRanges(n core.CanvasNode) (all []string) {
	for _, r := range n.SecurityGroupRules {
		all = append(all, r.CIDRBlocks...)
	}
	for _, r := range n.NACLRules {
		all = append(all, r.CIDRBlock)
	}
	return all
}

// newRulesFit checks that each new rule is for a range as it is stored, and for one that is there when everything is put
// right: a rule for a range that has to change lets others in, and nobody once it has changed.
func newRulesFit(t *testing.T, what string, before core.CanvasDocument, change core.CanvasChange, all *core.DesignFix) {
	t.Helper()
	if slices.ContainsFunc(change.AddNodes, func(n core.CanvasNode) bool { return n.ServiceID == "aws_vpc" }) {
		return // the ready-made network with its own rules
	}
	had, right := map[string][]string{}, map[string]bool{"0.0.0.0/0": true}
	for _, n := range before.Nodes {
		had[n.ID] = ruleRanges(n)
	}
	if all != nil {
		for _, n := range all.Change.ApplyTo(before).Nodes {
			if r, err := netip.ParsePrefix(strings.TrimSpace(n.CIDRBlock)); err == nil {
				right[r.Masked().String()] = true
			}
		}
	}
	for _, n := range slices.Concat(change.ReplaceNodes, change.AddNodes) {
		for _, block := range ruleRanges(n) {
			if slices.Contains(had[n.ID], block) {
				continue
			}
			if r, err := netip.ParsePrefix(block); err != nil || r != r.Masked() {
				t.Errorf("%s: %s gets a rule for %q", what, n.ID, block)
			}
			if all != nil && !right[block] {
				t.Errorf("%s: %s gets a rule for %s, and nothing has that range in the end", what, n.ID, block)
			}
		}
	}
}

// opensOnlyWhatItSays checks that a repair never lets the whole internet in, and lets everything out only if it says so.
func opensOnlyWhatItSays(t *testing.T, what string, before core.CanvasDocument, f core.DesignFix) {
	t.Helper()
	if slices.ContainsFunc(f.Change.AddNodes, func(n core.CanvasNode) bool { return n.ServiceID == "aws_vpc" }) {
		return // the whole ready-made network, whose first group is for what the internet reaches
	}
	had := map[string][]core.CanvasSecurityGroupRule{}
	for _, n := range before.Nodes {
		had[n.ID] = n.SecurityGroupRules
	}
	for _, n := range slices.Concat(f.Change.ReplaceNodes, f.Change.AddNodes) {
		for _, r := range n.SecurityGroupRules {
			if !slices.Contains(r.CIDRBlocks, "0.0.0.0/0") || slices.ContainsFunc(had[n.ID], func(old core.CanvasSecurityGroupRule) bool { return reflect.DeepEqual(old, r) }) {
				continue
			}
			repaired := slices.ContainsFunc(had[n.ID], func(old core.CanvasSecurityGroupRule) bool {
				return old.Direction == r.Direction && slices.Contains(old.CIDRBlocks, "0.0.0.0/0")
			})
			if r.Direction == "ingress" && !repaired {
				t.Errorf("%s: %s lets the whole internet in: %+v", what, n.ID, r)
			}
			if r.Direction == "egress" && r.Protocol == "-1" && !strings.Contains(f.Says, "everything") && f.Label != "Fix all" && !strings.HasPrefix(f.Label, "Fix this") {
				t.Errorf("%s: %s lets everything out, and it says %q", what, n.ID, f.Says)
			}
		}
	}
}

// sentToTheInternet are the subnets with a route to an internet gateway.
func sentToTheInternet(doc core.CanvasDocument) (ids []string) {
	service := map[string]string{}
	for _, n := range doc.Nodes {
		service[n.ID] = n.ServiceID
	}
	for _, e := range doc.Edges {
		if e.Type == core.EdgeTypeDependsOn && service[e.From] == "aws_subnet" && slices.ContainsFunc(doc.Nodes, func(n core.CanvasNode) bool {
			return n.ID == e.To && slices.ContainsFunc(n.Routes, func(r core.CanvasRoute) bool { return service[r.Target] == "aws_internet_gateway" })
		}) {
			ids = append(ids, e.From)
		}
	}
	return ids
}

// onlyTheNetworkChanged checks that a change says exactly what it does, takes nothing away that somebody drew, and leaves
// every service, name, setting and connection as it was.
func onlyTheNetworkChanged(t *testing.T, what string, before core.CanvasDocument, change core.CanvasChange) {
	t.Helper()
	nodes, edges := map[string]core.CanvasNode{}, map[string]core.CanvasEdge{}
	for _, n := range before.Nodes {
		nodes[n.ID] = n
	}
	for _, e := range before.Edges {
		edges[e.ID] = e
	}
	for _, n := range change.ReplaceNodes {
		old, ok := nodes[n.ID]
		if !ok || reflect.DeepEqual(old, n) {
			t.Errorf("%s: replaces %s, which is not there or stays the same", what, n.ID)
		}
		n.CIDRBlock, n.AvailabilityZone, n.Routes, n.NACLRules, n.SecurityGroupRules = old.CIDRBlock, old.AvailabilityZone, old.Routes, old.NACLRules, old.SecurityGroupRules
		// The name Preflight itself gave an endpoint says what it is for. "SQS, private" would be untrue of one for S3.
		if n.ServiceID == "aws_vpc_endpoint" && n.ServiceSettings["service_name"] != old.ServiceSettings["service_name"] && strings.HasSuffix(old.Label, ", private") {
			n.Label = old.Label
		}
		// A private endpoint needs its VPC to look names up, and what it states about itself is about the network.
		n.ServiceSettings = without(n.ServiceSettings, endpointNeeds[n.ServiceID])
		old.ServiceSettings = without(old.ServiceSettings, endpointNeeds[n.ServiceID])
		if !reflect.DeepEqual(old, n) {
			t.Errorf("%s: changes more of %s than its place in the network", what, n.ID)
		}
	}
	for _, n := range change.AddNodes {
		if _, taken := nodes[n.ID]; taken || n.Type != core.NodeTypeNetworkBoundary || n.Label == "" || n.ServiceID == "" {
			t.Errorf("%s: adds %+v", what, n)
		}
	}
	placing := func(e core.CanvasEdge) bool {
		return e.Type == core.EdgeTypeContainedIn || e.Type == core.EdgeTypeDependsOn
	}
	for _, e := range change.AddEdges {
		if _, taken := edges[e.ID]; taken || !placing(e) {
			t.Errorf("%s: draws %+v", what, e)
		}
	}
	for _, id := range change.RemoveEdges {
		if e, ok := edges[id]; !ok || !placing(e) {
			t.Errorf("%s: takes away the arrow %s", what, id)
		}
	}
}

// notForPublic are services that belong in a subnet the internet does not reach.
var notForPublic = []string{"aws_instance", "aws_db_instance", "aws_rds_cluster"}

var endpointNeeds = map[string][]string{"aws_vpc": {"enable_dns_support", "enable_dns_hostnames"}, "aws_vpc_endpoint": {"service_name", "vpc_endpoint_type", "private_dns_enabled"}}

func without(settings map[string]string, keys []string) map[string]string {
	left := map[string]string{}
	for k, v := range settings {
		if !slices.Contains(keys, k) {
			left[k] = v
		}
	}
	return left
}

// everyDrawnDesign has the templates, the designs in the repository, and the first ones a person drew.
func everyDrawnDesign(t *testing.T) map[string]drawnDesign {
	t.Helper()
	out := map[string]drawnDesign{"first design": readDesign(t, "first-design.json"), "first design, third try": readDesign(t, "first-design-third-try.json"), "shop": shop(t).drawnDesign}
	ids, err := templates.IDs()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		tpl, err := templates.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		out["template "+id] = drawnDesign{Canvas: tpl.Canvas, Workload: tpl.Workload}
	}
	raw, err := os.ReadFile("testdata/old-product/designs.json")
	if err != nil {
		t.Fatal(err)
	}
	var old map[string]drawnDesign
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	for id, d := range old {
		out["old design "+id] = d
	}
	raw, err = os.ReadFile("../contracts/samples/canvas.sample.json")
	if err != nil {
		t.Fatal(err)
	}
	var sample core.CanvasDocument
	if err := json.Unmarshal(raw, &sample); err != nil {
		t.Fatal(err)
	}
	out["contract sample"] = drawnDesign{Canvas: sample}
	return out
}

// randomDesign draws something a person might leave behind: a good design with a few things wrong, or a pile of parts.
func randomDesign(t *testing.T, r *rand.Rand) drawnDesign {
	var s *sketch
	switch r.IntN(4) {
	case 0:
		s = starter(t, r.IntN(2) == 0)
	case 1:
		s = &sketch{t, drawnDesign{Workload: core.Workload{Regions: []string{"us-east-2"}}}}
		for i := range 3 + r.IntN(8) {
			service := pick(r, networkParts)
			s.add(fmt.Sprintf("part-%d", i), service, nil, nil)
		}
	default:
		s = shop(t)
	}
	for i := range 1 + r.IntN(7) {
		pick(r, spoilers)(s, r, i)
	}
	if r.IntN(3) == 0 {
		s.Workload.Journeys = append(s.Workload.Journeys, s.randomJourney(r)...)
	}
	return s.drawnDesign
}

var (
	networkParts = []string{"aws_vpc", "aws_subnet", "aws_subnet", "aws_subnet", "aws_route_table", "aws_internet_gateway", "aws_nat_gateway", "aws_security_group", "aws_network_acl", "aws_default_network_acl"}
	services     = []string{"aws_lb", "aws_instance", "aws_db_instance", "aws_rds_cluster", "aws_dynamodb_table"}
	ranges       = []string{"", "10.0.0.0/16", "10.0.0.0/8", "10.0.0.0/24", "10.0.1.0/24", "10.0.1.128/25", "10.0.9.0/28", "10.0.1.77/24", "10.0.3.0/29", "10.1.0.0/16", "10.2.0.0/20", "172.31.0.0/16", "192.168.1.0/24", "10.0.300.0/24", "any", "2001:db8::/56", "127.0.0.0/16", " 10.0.0.0/16 "}
	zones        = []string{"", "eu-west-1a", "eu-west-1b", "eu-west-1c", "us-east-1a", "us-east-1d", "us-east-2a", "us-east-2b", "Zone A", "eu-west-1", "eu-west-1z", "eu-west-1d", "eu-west-1a "}
)

func pick[T any](r *rand.Rand, from []T) T { return from[r.IntN(len(from))] }

// some is a random part that is one of these services, or nil.
func (s *sketch) some(r *rand.Rand, ids ...string) *core.CanvasNode {
	var found []*core.CanvasNode
	for i := range s.Canvas.Nodes {
		if slices.Contains(ids, s.Canvas.Nodes[i].ServiceID) {
			found = append(found, &s.Canvas.Nodes[i])
		}
	}
	if len(found) == 0 {
		return nil
	}
	return pick(r, found)
}

func (s *sketch) randomJourney(r *rand.Rand) []core.DeclaredJourney {
	a, b := s.some(r, services...), s.some(r, services...)
	if a == nil || b == nil || a.ID == b.ID {
		return nil
	}
	return []core.DeclaredJourney{{ID: "j", Name: "Journey", Path: []string{a.ID, b.ID}, Protocol: "tcp", Port: pick(r, []int{80, 443, 5432, 8080}), Criticality: "tier1"}}
}

// joinSome draws an attachment between two random parts, unless they have it.
func (s *sketch) joinSome(r *rand.Rand, t core.EdgeType, from, to []string) {
	a, b := s.some(r, from...), s.some(r, to...)
	if a != nil && b != nil && a.ID != b.ID && !slices.ContainsFunc(s.Canvas.Edges, func(e core.CanvasEdge) bool { return e.Type == t && e.From == a.ID && e.To == b.ID }) {
		s.join(t, a.ID, b.ID)
	}
}

// spoilers each do one thing people do while they draw, right or wrong.
var spoilers = []func(s *sketch, r *rand.Rand, i int){
	func(s *sketch, r *rand.Rand, _ int) {
		if n := s.some(r, "aws_vpc"); n != nil {
			n.CIDRBlock = pick(r, ranges)
		}
	},
	func(s *sketch, r *rand.Rand, _ int) {
		for range 1 + r.IntN(3) {
			if n := s.some(r, "aws_subnet"); n != nil {
				n.CIDRBlock = pick(r, ranges)
			}
		}
	},
	func(s *sketch, r *rand.Rand, _ int) {
		for range 1 + r.IntN(3) {
			if n := s.some(r, "aws_subnet"); n != nil {
				n.AvailabilityZone = pick(r, zones)
			}
		}
	},
	func(s *sketch, r *rand.Rand, _ int) { // an attachment goes
		if len(s.Canvas.Edges) > 0 {
			if i := r.IntN(len(s.Canvas.Edges)); s.Canvas.Edges[i].Type == core.EdgeTypeContainedIn || s.Canvas.Edges[i].Type == core.EdgeTypeDependsOn {
				s.Canvas.Edges = slices.Delete(s.Canvas.Edges, i, i+1)
			}
		}
	},
	func(s *sketch, r *rand.Rand, _ int) {
		s.joinSome(r, core.EdgeTypeContainedIn, []string{"aws_subnet", "aws_internet_gateway", "aws_default_network_acl"}, []string{"aws_vpc"})
	},
	func(s *sketch, r *rand.Rand, _ int) {
		s.joinSome(r, core.EdgeTypeContainedIn, append([]string{"aws_nat_gateway"}, services[:4]...), []string{"aws_subnet"})
	},
	func(s *sketch, r *rand.Rand, _ int) {
		s.joinSome(r, core.EdgeTypeDependsOn, []string{"aws_subnet"}, []string{"aws_route_table"})
	},
	func(s *sketch, r *rand.Rand, _ int) {
		s.joinSome(r, core.EdgeTypeDependsOn, services[:4], []string{"aws_security_group"})
	},
	func(s *sketch, r *rand.Rand, i int) { // a network ACL of somebody's own
		id := fmt.Sprintf("acl-%d", i)
		s.add(id, pick(r, []string{"aws_network_acl", "aws_network_acl", "aws_default_network_acl"}), nil, nil)
		for range r.IntN(5) {
			s.node(id).NACLRules = append(s.node(id).NACLRules, core.CanvasNACLRule{Direction: pick(r, []string{"ingress", "egress"}), Number: pick(r, []int{1, 10, 20, 100, 32766, 40000}),
				Protocol: pick(r, []string{"tcp", "tcp", "-1", "udp"}), FromPort: pick(r, []int{0, 80, 443, 1024}), ToPort: pick(r, []int{0, 80, 443, 5000, 65353, 65535}),
				CIDRBlock: pick(r, []string{"0.0.0.0/0", "10.0.0.0/16", "10.0.1.0/24", "10.0.0.0/25", "nowhere", "0.0.0/0"}), Action: pick(r, []string{"allow", "allow", "deny"})})
		}
		if n := s.some(r, "aws_subnet"); n != nil && s.node(id).ServiceID == "aws_network_acl" {
			s.join(core.EdgeTypeDependsOn, n.ID, id)
		}
	},
	func(s *sketch, r *rand.Rand, _ int) { // other rules in a security group
		n, other := s.some(r, "aws_security_group"), s.some(r, "aws_security_group")
		if n == nil {
			return
		}
		n.SecurityGroupRules = nil
		for range r.IntN(4) {
			rule := core.CanvasSecurityGroupRule{Direction: pick(r, []string{"ingress", "egress"}), Protocol: pick(r, []string{"tcp", "-1"}), FromPort: pick(r, []int{0, 80, 5432}), ToPort: pick(r, []int{0, 80, 5432, 65535})}
			if r.IntN(2) == 0 {
				rule.SourceSecurityGroup = pick(r, []string{other.ID, "gone"})
			} else {
				rule.CIDRBlocks = []string{pick(r, []string{"0.0.0.0/0", "10.0.0.0/16", "10.0.2.0/25"})}
			}
			n.SecurityGroupRules = append(n.SecurityGroupRules, rule)
		}
	},
	func(s *sketch, r *rand.Rand, i int) { // a call to a service that has a private endpoint
		if n := s.some(r, "aws_instance"); n != nil {
			s.add(fmt.Sprintf("called-%d", i), pick(r, []string{"aws_s3_bucket", "aws_sqs_queue", "aws_dynamodb_table"}), nil, nil).calls(n.ID, fmt.Sprintf("called-%d", i))
		}
	},
	func(s *sketch, r *rand.Rand, _ int) { // a private endpoint, not always as it should be
		got, err := server.PlanEndpoint(server.EndpointPlanRequest{Canvas: s.Canvas, Service: pick(r, []string{"aws_s3_bucket", "aws_sqs_queue", "aws_dynamodb_table"})})
		if err != nil {
			return
		}
		s.Canvas = got.Change.ApplyTo(s.Canvas)
		switch r.IntN(3) {
		case 0:
			s.joinSome(r, core.EdgeTypeContainedIn, []string{"aws_vpc_endpoint"}, []string{"aws_subnet"})
		case 1:
			s.joinSome(r, core.EdgeTypeDependsOn, []string{"aws_vpc_endpoint"}, []string{"aws_route_table", "aws_security_group"})
		}
	},
	func(s *sketch, r *rand.Rand, i int) { // a call drawn through a private endpoint, not always one for that service
		app, called := s.some(r, "aws_instance"), pick(r, []string{"aws_s3_bucket", "aws_sqs_queue", "aws_dynamodb_table"})
		if app == nil {
			return
		}
		to := fmt.Sprintf("behind-%d", i)
		s.add(to, called, nil, nil)
		got, err := server.PlanEndpoint(server.EndpointPlanRequest{Canvas: s.Canvas, Service: pick(r, []string{called, "aws_sqs_queue", "aws_dynamodb_table"})})
		if err != nil {
			return
		}
		s.Canvas = got.Change.ApplyTo(s.Canvas)
		through := s.some(r, "aws_vpc_endpoint").ID
		s.calls(app.ID, through).calls(through, to)
		if r.IntN(3) == 0 {
			s.calls(app.ID, to)
		}
		switch r.IntN(5) {
		case 0: // the answer is drawn back
			s.calls(through, app.ID)
		case 1: // it does not say what it is for
			s.node(through).ServiceSettings = nil
		}
	},
	func(s *sketch, r *rand.Rand, _ int) { // a route
		n, to := s.some(r, "aws_route_table"), s.some(r, "aws_internet_gateway", "aws_nat_gateway", "aws_vpc")
		if n == nil {
			return
		}
		route := core.CanvasRoute{DestinationCIDR: pick(r, []string{"0.0.0.0/0", "0.0.0.0/0", "10.9.0.0/16", "all", "::/0", "pl-63a5400a", ""}), Target: "gone"}
		if to != nil && r.IntN(4) > 0 {
			route.Target = to.ID
		}
		if n.Routes = slices.Clone(n.Routes); len(n.Routes) > 0 && r.IntN(2) == 0 {
			n.Routes = n.Routes[1:]
		}
		n.Routes = append(n.Routes, route)
	},
	func(s *sketch, r *rand.Rand, i int) { // a service, and what it talks to
		id, service := fmt.Sprintf("service-%d", i), pick(r, services)
		var in, with []string
		for range r.IntN(3) {
			if n := s.some(r, "aws_subnet"); n != nil && !slices.Contains(in, n.ID) {
				in = append(in, n.ID)
			}
		}
		if n := s.some(r, "aws_security_group"); n != nil && r.IntN(2) == 0 {
			with = []string{n.ID}
		}
		if service == "aws_dynamodb_table" {
			in, with = nil, nil
		}
		s.add(id, service, in, with, "engine", "postgres", "load_balancer_type", pick(r, []string{"application", "network"}))
		if n := s.some(r, services...); n != nil && n.ID != id {
			ends := []string{id, n.ID}
			r.Shuffle(2, func(a, b int) { ends[a], ends[b] = ends[b], ends[a] })
			s.calls(ends[0], ends[1])
		}
	},
	func(s *sketch, r *rand.Rand, i int) { // a call out of the network, from a subnet that may have no way out
		table, from := fmt.Sprintf("table-%d", i), s.some(r, "aws_instance")
		if from == nil {
			return
		}
		s.add(table, "aws_dynamodb_table", nil, nil).calls(from.ID, table)
		if n := s.some(r, "aws_route_table"); n != nil {
			n.Routes = nil
		}
		if r.IntN(2) == 0 {
			s.Canvas.Nodes = slices.DeleteFunc(s.Canvas.Nodes, func(n core.CanvasNode) bool { return n.ServiceID == "aws_nat_gateway" })
		}
	},
	func(s *sketch, r *rand.Rand, i int) { // another network, joined or not
		id := fmt.Sprintf("network-%d", i)
		s.add(id, "aws_vpc", nil, nil)
		s.node(id).CIDRBlock = pick(r, ranges)
		if first := s.some(r, "aws_vpc"); first.ID != id && r.IntN(3) > 0 {
			link := fmt.Sprintf("link-%d", i)
			s.add(link, pick(r, []string{"aws_vpc_peering_connection", "aws_ec2_transit_gateway"}), nil, nil)
			s.join(core.EdgeTypeDependsOn, link, id)
			s.join(core.EdgeTypeDependsOn, link, first.ID)
		}
	},
	func(s *sketch, r *rand.Rand, i int) { // a service in the subnets of two networks
		s.add(fmt.Sprintf("beside-%d", i), "aws_vpc", nil, nil)
		s.node(fmt.Sprintf("beside-%d", i)).CIDRBlock = pick(r, []string{"10.7.0.0/16", "10.7.0.0/16", "10.0.0.0/16", ""})
		var in []string
		for j := range 1 + r.IntN(3) {
			id := fmt.Sprintf("beside-%d-%d", i, j)
			s.add(id, "aws_subnet", []string{fmt.Sprintf("beside-%d", i)}, nil)
			s.node(id).CIDRBlock, s.node(id).AvailabilityZone = fmt.Sprintf("10.7.%d.0/24", j), pick(r, []string{"eu-west-1a", "eu-west-1b", "eu-west-1c", ""})
			in = append(in, id)
		}
		n := s.some(r, "aws_lb", "aws_db_instance", "aws_rds_cluster", "aws_instance", "aws_vpc_endpoint")
		if n == nil || r.IntN(3) == 0 {
			s.add(fmt.Sprintf("shared-%d", i), pick(r, []string{"aws_ecs_service", "aws_lambda_function", "aws_eks_cluster", "aws_elasticache_replication_group", "aws_autoscaling_group"}), nil, nil)
			n = s.node(fmt.Sprintf("shared-%d", i))
			for range 1 + r.IntN(3) {
				s.joinSome(r, core.EdgeTypeContainedIn, []string{n.ServiceID}, []string{"aws_subnet"})
			}
		}
		for _, id := range in {
			s.join(core.EdgeTypeContainedIn, n.ID, id)
		}
	},
	func(s *sketch, r *rand.Rand, _ int) { // a shared subnet goes to another network
		if sub, to := s.some(r, "aws_subnet"), s.some(r, "aws_vpc"); sub != nil && to != nil {
			s.stands(sub.ID, to.ID)
		}
	},
	func(s *sketch, r *rand.Rand, _ int) { // a part goes, and what pointed at it does not
		if len(s.Canvas.Nodes) > 3 {
			i := r.IntN(len(s.Canvas.Nodes))
			s.Canvas.Nodes = slices.Delete(s.Canvas.Nodes, i, i+1)
		}
	},
	func(s *sketch, r *rand.Rand, _ int) { // the gateways go, and the routes to them stay
		for _, n := range slices.Clone(s.Canvas.Nodes) {
			if n.ServiceID == "aws_nat_gateway" {
				s.remove(n.ID)
			}
		}
	},
	func(s *sketch, r *rand.Rand, _ int) {
		s.Workload.Regions = pick(r, [][]string{nil, {"eu-west-1"}, {"us-east-2"}, {"eu-west-1", "us-east-2"}, {"mars-1"}})
	},
}
