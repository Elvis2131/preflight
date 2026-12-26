package core_test

// What the fault did to the declared journeys (SimulateResponse.Traffic), next to the structural verdict.

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/ingest"
	awsprovider "preflight/providers/aws"
	"preflight/tests/openservices"
)

func templateDesign(t *testing.T, id string) (*core.IR, core.Workload) {
	t.Helper()
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := templates.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ingest.IngestCanvas(tpl.Canvas, reg, 1)
	if err != nil || res.IR == nil {
		t.Fatalf("ingest %s: %v %+v", id, err, res.Insufficient)
	}
	return res.IR, tpl.Workload
}

func wantTraffic(t *testing.T, r core.SimulateResponse, want string) {
	t.Helper()
	if r.Traffic.State != core.AssessmentStateAssessed || r.Traffic.Value != want {
		t.Errorf("traffic = %+v, want assessed %q", r.Traffic, want)
	}
}

func wantTrafficNA(t *testing.T, r core.SimulateResponse, reasonParts ...string) {
	t.Helper()
	if r.Traffic.State != core.AssessmentStateNotAssessable {
		t.Errorf("traffic = %+v, want not_assessable", r.Traffic)
		return
	}
	for _, p := range reasonParts {
		if !strings.Contains(r.Traffic.Reason, p) {
			t.Errorf("traffic reason = %q, want it to mention %q", r.Traffic.Reason, p)
		}
	}
}

func denyAll(nacl string) core.Fault {
	return core.Fault{Type: "nacl_rule_change", Target: nacl,
		NACLRuleAdd: &core.NACLRule{Number: 1, Direction: "ingress", Protocol: "-1", CIDR: "0.0.0.0/0", Allow: false}}
}

// A network ACL that denies everything leaves every drawn connection in place, so the structural verdict
// alone reads "unaffected" while nothing gets through. The traffic result says so, here and in the report.
func TestTraffic_DenyAllNACL_BreaksEveryJourneyInTheSimulationAndTheReport(t *testing.T) {
	ir, w := templateDesign(t, "three-tier-vpc")
	wantTraffic(t, openservices.Simulate(ir, w, nil, simProv), core.TrafficAllJourneysFlow)

	faults := []core.Fault{denyAll("aws_network_acl.default")}
	r := openservices.Simulate(ir, w, faults, simProv)
	for _, id := range []string{"web", "api", "data", "cache"} {
		if b := baselineOf(t, r, id); b.Status != core.BaselineBrokenByFault || b.AfterFaultReason == "" {
			t.Errorf("%s = %+v, want broken_by_fault with a reason", id, b)
		}
	}
	wantTraffic(t, r, core.TrafficAllJourneysBroken)
	wantVerdict(t, r, "unaffected") // the drawn connections are intact; Verdict is about those only

	report := openservices.WithScenarios(openservices.BuildReport("s", 1, "", ir, w, nil, core.Scorecard{}, nil, core.PriceTable{}, nil),
		ir, w, []core.SavedScenario{{Name: "deny all", Faults: faults}})
	sc := report.Scenarios[0]
	if !reflect.DeepEqual(sc.FailedJourneys, []string{"web", "api", "data", "cache"}) {
		t.Errorf("report failed journeys = %v, want web, api, data, cache", sc.FailedJourneys)
	}
	if sc.Traffic.State != core.AssessmentStateAssessed || sc.Traffic.Value != core.TrafficAllJourneysBroken {
		t.Errorf("report traffic = %+v, want all_journeys_broken", sc.Traffic)
	}
	html, err := core.RenderReportHTML(report)
	if err != nil {
		t.Fatal(err)
	}
	if want := "<td>deny all</td><td>the fault breaks every traffic path</td><td>no data store loses its connection</td><td>Clients to load balancer, Load balancer to app, App to database, App to cache</td>"; !strings.Contains(html, want) {
		_, row, _ := strings.Cut(html, "<tr><td>deny all")
		t.Errorf("the printed report does not show %q: %.400s", want, row)
	}
}

func TestTraffic_SomeBroken_RedundantPathKeepsItsJourney(t *testing.T) {
	ir, w := rung3Design(t)
	r := loseWebA(ir, w)
	wantTraffic(t, r, core.TrafficSomeJourneysBroken)
	wantVerdict(t, r, "unaffected")
}

func TestTraffic_NotAssessableWhenThereIsNothingToJudge(t *testing.T) {
	ir, w := rung3Design(t)
	none := w
	none.Journeys = nil
	wantTrafficNA(t, loseWebA(ir, none), "no journey is declared")

	blocked := w
	blocked.Journeys = append([]core.DeclaredJourney(nil), w.Journeys...)
	for i := range blocked.Journeys {
		if blocked.Journeys[i].ID == "via-b" {
			blocked.Journeys[i].Port = 9999
		}
	}
	// via-a did break under the fault, and that is still said.
	wantTrafficNA(t, loseWebA(ir, blocked), "via-b", "did not work before the fault", "via-a")

	golden, gw := realGoldenIR(t), loadGoldenWorkload(t)
	r := openservices.Simulate(golden, gw, []core.Fault{{Type: "node_loss", Target: "aws_eks_cluster.payments"}}, simProv)
	wantTrafficNA(t, r, "settlement", "checkout")

	// A fault that cannot be applied leaves both answers undecided.
	bad := openservices.Simulate(ir, w, []core.Fault{{Type: "node_loss", Target: "nope"}}, simProv)
	wantTrafficNA(t, bad, "nope")
}

// A journey that only gets through on its declared fallback is not flowing as declared.
func TestTraffic_DegradedIsNotFlowing(t *testing.T) {
	w := core.Workload{Journeys: []core.DeclaredJourney{{ID: "a"}}}
	before := []core.JourneyFlowResult{{JourneyID: "a", Flows: true}}
	after := []core.JourneyFlowResult{{JourneyID: "a", Degraded: true, DegradedVia: "queue it", BlockedAt: "x", BlockedReason: "gone"}}
	got := core.TrafficOutcome(w, core.ComputeBaselineValidity(w, before, after, simProv), simProv)
	if got.State != core.AssessmentStateAssessed || got.Value != core.TrafficSomeJourneysBroken {
		t.Errorf("traffic = %+v, want some_journeys_broken", got)
	}
}

// An undecidable result under the fault is not "broken by the fault".
func TestBaseline_UndecidedAfterTheFault_IsNotAssessableNotBroken(t *testing.T) {
	w := core.Workload{Journeys: []core.DeclaredJourney{{ID: "a"}, {ID: "b"}, {ID: "c"}}}
	ok := core.JourneyFlowResult{Flows: true}
	mk := func(a, b, c core.JourneyFlowResult) core.AssessmentEnvelope {
		b4 := []core.JourneyFlowResult{{JourneyID: "a", Flows: true}, {JourneyID: "b", Flows: true}, {JourneyID: "c", Flows: true}}
		a.JourneyID, b.JourneyID, c.JourneyID = "a", "b", "c"
		base := core.ComputeBaselineValidity(w, b4, []core.JourneyFlowResult{a, b, c}, simProv)
		for _, j := range base.Journeys {
			if j.JourneyID == "a" && (j.Status != core.BaselineNotAssessable || j.AfterFaultReason != "unreadable" || j.BaselineReason != "") {
				t.Errorf("a = %+v, want not_assessable with the after-fault reason", j)
			}
		}
		if base.Summary.Value != core.BaselineAllDeclaredJourneysFlow {
			t.Errorf("summary = %+v; the design did carry every journey before the fault", base.Summary)
		}
		return core.TrafficOutcome(w, base, simProv)
	}
	undecided := core.JourneyFlowResult{BlockedAt: "x", BlockedReason: "unreadable", NotAssessable: true}
	broken := core.JourneyFlowResult{BlockedAt: "y", BlockedReason: "gone"}

	if got := mk(undecided, ok, ok); got.State != core.AssessmentStateNotAssessable || !strings.Contains(got.Reason, "unreadable") {
		t.Errorf("one undecided, rest flow: %+v, want not_assessable", got)
	}
	if got := mk(undecided, broken, broken); got.State != core.AssessmentStateNotAssessable || !strings.Contains(got.Reason, `"b", "c"`) {
		t.Errorf("one undecided, rest broken: %+v, want not_assessable naming the broken ones", got)
	}
	// One broken and one flowing: "some" is true whatever the undecided one does.
	if got := mk(undecided, broken, ok); got.Value != core.TrafficSomeJourneysBroken {
		t.Errorf("one broken, one flows, one undecided: %+v, want some_journeys_broken", got)
	}
}

// Losing the NAT gateway used to leave the journey that leaves through it "flowing": the node was marked
// lost but the route still pointed at it.
func TestTraffic_NATGatewayLoss_BreaksTheOutboundJourney(t *testing.T) {
	ir, w := templateDesign(t, "three-tier-vpc") // both app subnets share one route table and one gateway
	w.Journeys = append(append([]core.DeclaredJourney(nil), w.Journeys...),
		core.DeclaredJourney{ID: "outbound", Path: []string{"aws_eks_cluster.app", "internet"}, Protocol: "tcp", Port: 443})
	wantTraffic(t, openservices.Simulate(ir, w, nil, simProv), core.TrafficAllJourneysFlow)
	for _, fault := range []string{"nat_gateway_loss", "node_loss"} {
		r := openservices.Simulate(ir, w, []core.Fault{{Type: fault, Target: "aws_nat_gateway.nat_a"}}, simProv)
		b := baselineOf(t, r, "outbound")
		if b.Status != core.BaselineBrokenByFault || !strings.Contains(b.AfterFaultReason, "aws_nat_gateway.nat_a") {
			t.Errorf("%s: outbound = %+v, want broken_by_fault naming the gateway", fault, b)
		}
		if strings.Contains(b.AfterFaultReason, "!!") {
			t.Errorf("%s: internal marker in the reason: %q", fault, b.AfterFaultReason)
		}
		wantTraffic(t, r, core.TrafficSomeJourneysBroken)
	}
	r := openservices.Simulate(ir, w, []core.Fault{{Type: "nat_gateway_loss", Target: "aws_nat_gateway.nat_b"}}, simProv)
	wantTraffic(t, r, core.TrafficAllJourneysFlow) // nothing routes through nat_b
}

// golden/aws gives each zone its own NAT gateway and spreads the cluster over all three. Losing any one, or
// its route, cuts off a third of the cluster: the journey neither flows nor is broken, whichever zone it is.
func TestTraffic_FaultInOneOfSeveralSubnets_IsNeitherFlowingNorBroken(t *testing.T) {
	ir, w := realGoldenIR(t), loadGoldenWorkload(t)
	for _, z := range []string{"a", "b", "c"} {
		for _, f := range []core.Fault{
			{Type: "nat_gateway_loss", Target: "aws_nat_gateway.nat_" + z},
			{Type: "route_removal", Target: "aws_route_table.private_" + z, DestinationCIDR: "0.0.0.0/0"},
		} {
			r := openservices.Simulate(ir, w, []core.Fault{f}, simProv)
			b := baselineOf(t, r, "payment-rail")
			for _, want := range []string{"only part of this traffic", "aws_eks_cluster.payments in aws_subnet.private_" + z} {
				if b.Status != core.BaselineNotAssessable || !strings.Contains(b.AfterFaultReason, want) {
					t.Errorf("%s %s: payment-rail = %+v, want not_assessable mentioning %q", f.Type, f.Target, b, want)
				}
			}
			if got := baselineOf(t, r, "checkout").Status; got != core.BaselineFlowsBeforeAndAfter {
				t.Errorf("%s %s: checkout = %s, want flows_before_and_after (it does not leave the VPC)", f.Type, f.Target, got)
			}
		}
	}
	// All three gateways at once leave no way out.
	all := []core.Fault{{Type: "nat_gateway_loss", Target: "aws_nat_gateway.nat_a"}, {Type: "nat_gateway_loss", Target: "aws_nat_gateway.nat_b"}, {Type: "nat_gateway_loss", Target: "aws_nat_gateway.nat_c"}}
	if b := baselineOf(t, openservices.Simulate(ir, w, all, simProv), "payment-rail"); b.Status != core.BaselineBrokenByFault {
		t.Errorf("payment-rail with every gateway lost = %+v, want broken_by_fault", b)
	}
}

// Taking down something a journey relies on must not read as "flows", modelled by the flow engine or not.
func TestTraffic_LosingPlumbingUnderAJourney_NeverReadsAsFlowing(t *testing.T) {
	ir, w := templateDesign(t, "three-tier-vpc")
	for _, c := range []struct {
		lost string
		want map[string]core.JourneyBaselineStatus
	}{
		// The route to the internet leads nowhere without its gateway, which the flow engine does work out.
		{"aws_internet_gateway.igw", map[string]core.JourneyBaselineStatus{"web": core.BaselineBrokenByFault, "api": core.BaselineFlowsBeforeAndAfter, "data": core.BaselineFlowsBeforeAndAfter}},
		{"aws_security_group.db", map[string]core.JourneyBaselineStatus{"web": core.BaselineFlowsBeforeAndAfter, "api": core.BaselineFlowsBeforeAndAfter, "data": core.BaselineNotAssessable}},
		{"aws_subnet.private_b", map[string]core.JourneyBaselineStatus{"web": core.BaselineFlowsBeforeAndAfter, "api": core.BaselineNotAssessable, "data": core.BaselineNotAssessable}},
		{"aws_network_acl.default", map[string]core.JourneyBaselineStatus{"web": core.BaselineNotAssessable, "api": core.BaselineNotAssessable, "data": core.BaselineNotAssessable}},
		// The name clients use for the load balancer.
		{"aws_route53_record.app", map[string]core.JourneyBaselineStatus{"web": core.BaselineNotAssessable, "api": core.BaselineFlowsBeforeAndAfter, "data": core.BaselineFlowsBeforeAndAfter}},
		// Not under any journey.
		{"aws_db_subnet_group.db", map[string]core.JourneyBaselineStatus{"web": core.BaselineFlowsBeforeAndAfter, "api": core.BaselineFlowsBeforeAndAfter, "data": core.BaselineNotAssessable}},
		{"aws_nat_gateway.nat_b", map[string]core.JourneyBaselineStatus{"web": core.BaselineFlowsBeforeAndAfter, "api": core.BaselineFlowsBeforeAndAfter, "data": core.BaselineFlowsBeforeAndAfter}},
	} {
		r := openservices.Simulate(ir, w, []core.Fault{{Type: "node_loss", Target: c.lost}}, simProv)
		for id, want := range c.want {
			b := baselineOf(t, r, id)
			if b.Status != want {
				t.Errorf("lose %s: %s = %+v, want %s", c.lost, id, b, want)
			}
			if want != core.BaselineFlowsBeforeAndAfter && !strings.Contains(b.AfterFaultReason, c.lost) {
				t.Errorf("lose %s: %s reason %q does not name it", c.lost, id, b.AfterFaultReason)
			}
		}
		// flow_detail and the baseline are the same answer.
		for _, f := range r.FlowDetail {
			if undecided := baselineOf(t, r, f.JourneyID).Status == core.BaselineNotAssessable; undecided != f.NotAssessable || (undecided && f.Flows) {
				t.Errorf("lose %s: flow_detail %+v disagrees with the baseline", c.lost, f)
			}
		}
	}
}

func TestTraffic_LostRoleUnderAnIAMCheckedJourney_IsNotAssessable(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	ir.Nodes = append(ir.Nodes, identityNode("role", identityPolicy("p", core.PolicyStatement{Sid: "s", Effect: "Allow", Action: []string{"db:Connect"}, Resource: []string{"*"}})))
	w := core.Workload{Journeys: []core.DeclaredJourney{{ID: "j", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432,
		IAMCheck: &core.JourneyIAMCheck{PrincipalID: "role", Action: "db:Connect", ResourceARN: "arn:x"}}}}
	wantTraffic(t, openservices.Simulate(ir, w, nil, simProv), core.TrafficAllJourneysFlow)
	r := openservices.Simulate(ir, w, []core.Fault{{Type: "node_loss", Target: "role"}}, simProv)
	if b := baselineOf(t, r, "j"); b.Status != core.BaselineNotAssessable {
		t.Errorf("journey signed by the lost role = %+v, want not_assessable", b)
	}
}

// Load and latency must not be quoted for traffic whose fate is unknown.
func TestTraffic_UndecidedJourney_HasNoLoadOrLatencyFigure(t *testing.T) {
	ir, w := realGoldenIR(t), loadGoldenWorkload(t)
	r := openservices.Simulate(ir, w, []core.Fault{{Type: "node_loss", Target: "aws_security_group.database"}}, simProv)
	if b := baselineOf(t, r, "checkout"); b.Status != core.BaselineNotAssessable {
		t.Fatalf("checkout = %+v, want not_assessable", b)
	}
	for _, l := range r.Load {
		if l.Utilization != nil {
			t.Errorf("%s has utilisation %v though the only journey with a load is undecided", l.NodeID, *l.Utilization)
		}
	}
	for _, l := range r.Latency {
		if l.Result.State != core.AssessmentStateNotAssessable {
			t.Errorf("latency for %s = %+v, want not_assessable", l.JourneyID, l.Result)
		}
	}
}

func TestSimulate_NoFieldIsEverJSONNull(t *testing.T) {
	ir, w := rung3Design(t) // declares journeys but no capacity, so nothing can be ranked by utilisation
	for name, r := range map[string]core.SimulateResponse{
		"applied": loseWebA(ir, w),
		"refused": openservices.Simulate(ir, w, []core.Fault{{Type: "nope", Target: "x"}}, simProv),
	} {
		buf, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(buf, &fields); err != nil {
			t.Fatal(err)
		}
		for k, v := range fields {
			if string(v) == "null" {
				t.Errorf("%s: %s is null, want [] or an object", name, k)
			}
		}
	}
}

// One journey that is only degraded already settles "some journeys are broken"; one that is not decided cannot
// change that, but it does keep "all" from being said.
func TestTraffic_DegradedSettlesSomeBroken(t *testing.T) {
	w := core.Workload{Journeys: []core.DeclaredJourney{{ID: "a"}, {ID: "b"}}}
	before := []core.JourneyFlowResult{{JourneyID: "a", Flows: true}, {JourneyID: "b", Flows: true}}
	undecided := core.JourneyFlowResult{JourneyID: "b", NotAssessable: true, BlockedReason: "not known"}
	outcome := func(a core.JourneyFlowResult) core.AssessmentEnvelope {
		return core.TrafficOutcome(w, core.ComputeBaselineValidity(w, before, []core.JourneyFlowResult{a, undecided}, simProv), simProv)
	}
	if got := outcome(core.JourneyFlowResult{JourneyID: "a", Degraded: true}); got.Value != "some_journeys_broken" {
		t.Errorf("one degraded, one undecided = %+v, want some_journeys_broken", got)
	}
	for name, a := range map[string]core.JourneyFlowResult{
		"one broken":  {JourneyID: "a", BlockedReason: "x"},
		"one flowing": {JourneyID: "a", Flows: true},
	} {
		if got := outcome(a); got.State != core.AssessmentStateNotAssessable {
			t.Errorf("%s, one undecided = %+v, want not_assessable", name, got)
		}
	}
}

// The main path is cut off and nothing could be decided about the fallback, so the journey may still get through.
func TestTraffic_FallbackThatCannotBeDecided_IsNotBroken(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	ir.Nodes = append(ir.Nodes, rt("other-db", core.NodeTypeManagedDatabase))
	journey := func(fallback ...string) core.Workload {
		return core.Workload{Journeys: []core.DeclaredJourney{{
			ID: "j", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432,
			Fallback: &core.JourneyFallback{Path: fallback, Description: "the other database"},
		}}}
	}
	lost := []core.Fault{{Type: "node_loss", Target: "db"}}
	r := openservices.Simulate(ir, journey("app", "other-db"), lost, simProv)
	if b := baselineOf(t, r, "j"); b.Status != core.BaselineNotAssessable || !strings.Contains(b.AfterFaultReason, "whether its fallback gets through could not be decided") {
		t.Errorf("undecidable fallback = %+v, want not_assessable", b)
	}
	wantTrafficNA(t, r)
	// A fallback that uses the lost database as well is no help.
	if b := baselineOf(t, openservices.Simulate(ir, journey("app", "db"), lost, simProv), "j"); b.Status != core.BaselineBrokenByFault {
		t.Errorf("fallback through the lost database = %+v, want broken_by_fault", b)
	}
}

// Services that each run in several subnets are still decided, hop by hop, and quickly (/simulate has seconds).
func TestTraffic_ManyPlacementsAreStillDecided(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	open := rt("open", core.NodeTypeNetworkBoundary)
	open.RawAttributes = map[string]any{"security_group_rules": []map[string]any{
		{"direction": "egress", "protocol": "-1", "cidr_blocks": []any{"0.0.0.0/0"}},
		{"direction": "ingress", "protocol": "-1", "cidr_blocks": []any{"0.0.0.0/0"}},
	}}
	ir.Nodes = append(ir.Nodes, open)
	var path []string
	for i := range 5 {
		id := fmt.Sprintf("app%d", i)
		ir.Nodes = append(ir.Nodes, rtCapable(id, core.NodeTypeCompute, core.CapabilityRequestSimulation))
		for k := range 4 {
			s := rt(fmt.Sprintf("s%d-%d", i, k), core.NodeTypeNetworkBoundary)
			s.RawAttributes = map[string]any{"cidr_block": fmt.Sprintf("10.0.%d.0/24", 10+i*4+k), "network_role": "subnet"}
			ir.Nodes = append(ir.Nodes, s)
			ir.Edges = append(ir.Edges, syntheticEdge(id, s.ID, core.EdgeTypeContainedIn), syntheticEdge(s.ID, "vpc", core.EdgeTypeContainedIn), syntheticEdge(s.ID, "rtA", core.EdgeTypeDependsOn), syntheticEdge(s.ID, "naclA", core.EdgeTypeDependsOn))
		}
		ir.Edges = append(ir.Edges, syntheticEdge(id, "open", core.EdgeTypeDependsOn))
		path = append(path, id)
	}
	var w core.Workload
	for i := range 10 {
		w.Journeys = append(w.Journeys, core.DeclaredJourney{ID: fmt.Sprint("j", i), Path: path, Protocol: "tcp", Port: 443})
	}
	rule := core.SGRule{Direction: "ingress", Protocol: "tcp", FromPort: 1, ToPort: 2, CIDRs: []string{"0.0.0.0/0"}}
	r := openservices.Simulate(ir, w, []core.Fault{{Type: "sg_rule_change", Target: "open", SGRuleAdd: &rule}}, simProv)
	if b := baselineOf(t, r, "j0"); b.Status != core.BaselineFlowsBeforeAndAfter {
		t.Errorf("j0 = %+v, want it to flow: every subnet lets it through", b)
	}
	// One of the last service's four subnets is shut.
	shut := rt("shut", core.NodeTypeNetworkBoundary)
	shut.RawAttributes = aclRules(false)
	ir.Nodes = append(ir.Nodes, shut)
	for i, e := range ir.Edges {
		if e.From == "s4-3" && e.To == "naclA" {
			ir.Edges[i].To = "shut"
		}
	}
	r = openservices.Simulate(ir, w, nil, simProv)
	if b := baselineOf(t, r, "j0"); b.Status != core.BaselineNotAssessable || !strings.Contains(b.BaselineReason, "app4 in s4-3") {
		t.Errorf("j0 with one subnet shut = %+v, want not_assessable naming app4 in s4-3", b)
	}
}
