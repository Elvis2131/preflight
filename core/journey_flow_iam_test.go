package core_test

// PC-135's first acceptance criterion: "Trace for a call blocked only by IAM shows
// network steps passing and the IAM step failing with the deciding statement —
// tested on a fixture." Exercised both directly against BuildTraceWithIAM (the
// trace-level guarantee) and through ComputeJourneyFlow's own final-hop IAM check
// (the journey-level integration PC-135 also requires).

import (
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

func TestBuildTraceWithIAM_NetworkPassesIAMFails_CitesDecidingStatement(t *testing.T) {
	ir := buildFlowTestIR(true, true) // network fully allows app -> db
	role := identityNode("role", identityPolicy("policy",
		core.PolicyStatement{Sid: "OnlyRead", Effect: "Allow", Action: []string{"dynamodb:GetItem"}, Resource: []string{"*"}},
	))
	ir.Nodes = append(ir.Nodes, role)

	trace := openservices.BuildTraceWithIAM(ir, "app", "db", "role", "dynamodb:DeleteItem", "*", "", "tcp", 5432)

	if trace.Allowed {
		t.Fatal("got Allowed=true, want false — the role's policy only grants GetItem, not DeleteItem")
	}
	var networkSteps, iamStep *core.TraceStep
	for i := range trace.Steps {
		s := &trace.Steps[i]
		if s.Step == "sg_dest_ingress" {
			networkSteps = s
		}
		if s.Step == "iam_check" {
			iamStep = s
		}
	}
	if networkSteps == nil || networkSteps.Decision != core.TraceAllow {
		t.Fatalf("network steps did not pass: %+v", trace.Steps)
	}
	if iamStep == nil {
		t.Fatal("expected an iam_check step")
	}
	if iamStep.Decision != core.TraceDeny {
		t.Fatalf("iam_check decision = %q, want deny", iamStep.Decision)
	}
	if trace.Concise != "Blocked at db: "+iamStep.Reason || !strings.Contains(iamStep.Reason, "no statement allows this action") {
		t.Errorf("Concise = %q, want the permission check's own reason %q", trace.Concise, iamStep.Reason)
	}
}

func TestBuildTraceWithIAM_NetworkAndIAMBothAllow(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	role := identityNode("role", identityPolicy("policy",
		core.PolicyStatement{Sid: "AllowGet", Effect: "Allow", Action: []string{"dynamodb:GetItem"}, Resource: []string{"*"}},
	))
	ir.Nodes = append(ir.Nodes, role)

	trace := openservices.BuildTraceWithIAM(ir, "app", "db", "role", "dynamodb:GetItem", "*", "", "tcp", 5432)
	if !trace.Allowed {
		t.Fatalf("got Allowed=false, want true: %+v", trace.Steps)
	}
}

func TestBuildTraceWithIAM_NetworkBlocked_IAMStepNeverReached(t *testing.T) {
	ir := buildFlowTestIR(false, true) // SG denies
	role := identityNode("role", identityPolicy("policy",
		core.PolicyStatement{Effect: "Allow", Action: []string{"dynamodb:GetItem"}, Resource: []string{"*"}},
	))
	ir.Nodes = append(ir.Nodes, role)

	trace := openservices.BuildTraceWithIAM(ir, "app", "db", "role", "dynamodb:GetItem", "*", "", "tcp", 5432)
	if trace.Allowed {
		t.Fatal("got Allowed=true, want false — SG already denies this request")
	}
	var iamStep *core.TraceStep
	for i := range trace.Steps {
		if trace.Steps[i].Step == "iam_check" {
			iamStep = &trace.Steps[i]
		}
	}
	if iamStep == nil {
		t.Fatal("expected an (unreached) iam_check step to be recorded")
	}
	if iamStep.Reached {
		t.Error("iam_check.Reached = true, want false — a preceding network step already blocked this request")
	}
	if !strings.Contains(trace.Concise, "no inbound security group rule allows it") {
		t.Errorf("Concise = %q, want the network failure (the security group) cited, not IAM", trace.Concise)
	}
}

func TestComputeJourneyFlow_IAMCheck_FinalHop(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	role := identityNode("role", identityPolicy("policy",
		core.PolicyStatement{Sid: "AllowGet", Effect: "Allow", Action: []string{"dynamodb:GetItem"}, Resource: []string{"*"}},
	))
	ir.Nodes = append(ir.Nodes, role)

	allowedJourney := core.DeclaredJourney{
		ID: "j-allowed", Name: "j-allowed", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432, Criticality: "tier1",
		IAMCheck: &core.JourneyIAMCheck{PrincipalID: "role", Action: "dynamodb:GetItem", ResourceARN: "*"},
	}
	flow := openservices.ComputeJourneyFlow(ir, allowedJourney, nil)
	if !flow.Flows {
		t.Fatalf("got Flows=false, want true: %+v", flow)
	}

	deniedJourney := core.DeclaredJourney{
		ID: "j-denied", Name: "j-denied", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432, Criticality: "tier1",
		IAMCheck: &core.JourneyIAMCheck{PrincipalID: "role", Action: "dynamodb:DeleteItem", ResourceARN: "*"},
	}
	flow = openservices.ComputeJourneyFlow(ir, deniedJourney, nil)
	if flow.Flows {
		t.Fatal("got Flows=true, want false — the role's policy does not grant DeleteItem")
	}
	if flow.BlockedAt != "db" {
		t.Errorf("BlockedAt = %q, want %q", flow.BlockedAt, "db")
	}
	if stoppedStep(flow) != "iam_check" {
		t.Errorf("got %+v, want it stopped at the iam_check step", flow)
	}
}

// TestComputeJourneyFlow_NoIAMCheck_Unaffected proves a journey declaring no
// IAMCheck at all is evaluated exactly as PC-125 left it — this ticket's own
// additive-only guarantee.
func TestComputeJourneyFlow_NoIAMCheck_Unaffected(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	j := core.DeclaredJourney{ID: "j1", Name: "j1", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432, Criticality: "tier1"}
	flow := openservices.ComputeJourneyFlow(ir, j, nil)
	if !flow.Flows {
		t.Fatalf("got Flows=false, want true: %+v", flow)
	}
}

// withRole adds an identity whose only policy allows the given action.
func withRole(ir *core.IR, action string) *core.IR {
	ir.Nodes = append(ir.Nodes, identityNode("role", identityPolicy("policy",
		core.PolicyStatement{Sid: "Only", Effect: "Allow", Action: []string{action}, Resource: []string{"*"}},
	)))
	return ir
}

// "internet" is not a component, so the permission step must reuse the hop's own internet trace. It used
// to look "internet" up as a component and report a deny for every such journey.
func TestComputeJourneyFlow_IAMCheck_FromTheInternet(t *testing.T) {
	j := journeyOver(443, core.JourneyInternetSentinel, ttLB)
	j.IAMCheck = &core.JourneyIAMCheck{PrincipalID: "role", Action: "app:Call", ResourceARN: "*"}

	if flow := openservices.ComputeJourneyFlow(withRole(canvasIR(t, threeTierDoc(t)), "app:Call"), j, nil); !flow.Flows {
		t.Errorf("the role is allowed, got blocked: %s", flow.BlockedReason)
	}

	denied := openservices.ComputeJourneyFlow(withRole(canvasIR(t, threeTierDoc(t)), "app:Other"), j, nil)
	if denied.Flows || denied.NotAssessable || stoppedStep(denied) != "iam_check" {
		t.Errorf("got %+v, want denied by the permission check", denied)
	}
	if strings.Contains(denied.BlockedReason, "not in the design") {
		t.Errorf("reason %q treats the internet as a component", denied.BlockedReason)
	}

	// No such principal in the design: the permission answer is unknown, never a deny.
	unknown := openservices.ComputeJourneyFlow(canvasIR(t, threeTierDoc(t)), j, nil)
	if unknown.Flows || !unknown.NotAssessable || stoppedStep(unknown) != "iam_check" {
		t.Errorf("got %+v, want not assessable at the permission check", unknown)
	}
}

// The permission step belongs to the source that got through, not to whichever was tried last.
func TestComputeJourneyFlow_IAMCheck_UsesTheSourceThatGotThrough(t *testing.T) {
	const app2 = "aws_eks_cluster.app2"
	doc := withArrow(withSecondApp(threeTierDoc(t), app2), core.EdgeTypeReadsWrites, app2, ttDB)
	for i, e := range doc.Edges { // app2 loses the security group the database admits
		if e.From == app2 && e.To == "aws_security_group.app" {
			doc.Edges[i].To = "aws_security_group.lb"
		}
	}
	j := journeyOver(5432, ttApp+"|"+app2, ttDB)
	j.IAMCheck = &core.JourneyIAMCheck{PrincipalID: "role", Action: "rds-db:connect", ResourceARN: "*"}
	if flow := openservices.ComputeJourneyFlow(withRole(canvasIR(t, doc), "rds-db:connect"), j, nil); !flow.Flows {
		t.Errorf("%s reaches the database and the role is allowed, got blocked: %s", ttApp, flow.BlockedReason)
	}
}

// A call that leaves the design reaches a service whose own policy the design does not hold.
func TestComputeJourneyFlow_IAMCheck_ToTheInternetIsNotAssessable(t *testing.T) {
	j := journeyOver(443, ttApp, core.JourneyInternetSentinel)
	j.IAMCheck = &core.JourneyIAMCheck{PrincipalID: "role", Action: "app:Call", ResourceARN: "*"}
	flow := openservices.ComputeJourneyFlow(withRole(canvasIR(t, threeTierDoc(t)), "app:Call"), j, nil)
	if flow.Flows || !flow.NotAssessable || stoppedStep(flow) != "iam_check" {
		t.Errorf("got %+v, want not assessable at the permission check", flow)
	}
}

// One undecidable member and one denied member: the journey might still run, so it is not a deny.
func TestComputeJourneyFlow_UndecidableMemberKeepsTheJourneyUndecided(t *testing.T) {
	const app2 = "aws_eks_cluster.app2"
	doc := withArrow(withSecondApp(threeTierDoc(t), app2), core.EdgeTypeRoutesTo, ttLB, app2)
	doc = withoutArrow(doc, app2, "aws_security_group.app") // app2 now has no security group: unknown
	flow := openservices.ComputeJourneyFlow(canvasIR(t, doc), journeyOver(9999, ttLB, ttApp+"|"+app2), nil)
	if flow.Flows || !flow.NotAssessable || flow.BlockedAt != app2 {
		t.Errorf("got flows=%v na=%v at %q (%s), want not assessable at %s", flow.Flows, flow.NotAssessable, flow.BlockedAt, flow.BlockedReason, app2)
	}
}
