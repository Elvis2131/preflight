package core_test

// The reasons a user reads on the canvas (journeys, hops, load, what a fault does) are plain sentences: no
// internal step names, no Go formatting, no words that only mean something inside this codebase.

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/ingest"
	awsprovider "preflight/providers/aws"
	"preflight/tests/openservices"
)

var internalWords = []*regexp.Regexp{
	regexp.MustCompile(`<nil>|<no |%!|&\{|\{\w+:|map\[`),
	regexp.MustCompile(`\b(resolve_source|resolve_destination|capability_check|route_selection|public_address|nacl_\w+|sg_\w+gress|target_registration|target_health|iam_check|connection_check|internet_boundary)\b`),
	regexp.MustCompile(`REQUEST_SIMULATION|capability_level|severed_paths|\bcascade\b|not_assessable|network_boundary|name_resolution`),
	regexp.MustCompile(`\bIR\b|refusing to|CLAUDE|PRD|ADR-|PC-\d|\bP0\b|workload\.yaml|\bengine\b`),
	regexp.MustCompile(`(^|[^\w.])(nat_gateway|internet_gateway|transit_gateway|load_balancer|managed_database|external_dependency)\b`), // a type name; "aws_nat_gateway.a" is a component
	regexp.MustCompile(`!!`),            // the marker on a route whose target is gone
	regexp.MustCompile(`\(\[|: \[|^\[`), // a Go slice
}

// stoppedStep is the name of the check a journey stopped at. It is kept beside the reason, never in it.
func stoppedStep(f core.JourneyFlowResult) string {
	step := ""
	for _, h := range f.Hops {
		if !h.Allowed && h.To == f.BlockedAt {
			step = h.Step
		}
	}
	return step
}

func requirePlain(t *testing.T, where, text string) {
	t.Helper()
	for _, re := range internalWords {
		if found := re.FindString(text); found != "" {
			t.Errorf("%s: %q appears in %q", where, found, text)
		}
	}
}

// requirePlainReasons checks every reason and statement in a simulation, wherever it is.
func requirePlainReasons(t *testing.T, where string, sim core.SimulateResponse) {
	t.Helper()
	raw, err := json.Marshal(sim)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, inner := range v {
				if s, ok := inner.(string); ok && k != "Provenance" && (strings.HasSuffix(strings.ToLower(k), "reason") || k == "statement") {
					requirePlain(t, where+path+"."+k, strings.TrimPrefix(s, "capacity_unknown: "))
					continue
				}
				if k != "provenance" {
					walk(path+"."+k, inner)
				}
			}
		case []any:
			for i, inner := range v {
				walk(fmt.Sprintf("%s[%d]", path, i), inner)
			}
		}
	}
	walk("", v)
}

func TestSimulate_ReasonsArePlain(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	type design struct {
		ir       *core.IR
		workload core.Workload
	}
	designs := map[string]design{"golden aws": {realGoldenIR(t), loadGoldenWorkload(t)}}
	ids, err := templates.IDs()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		tpl, err := templates.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		res, err := ingest.IngestCanvas(tpl.Canvas, registry, 1)
		if err != nil || res.IR == nil {
			t.Fatalf("%s: %v %v", id, err, res.Insufficient)
		}
		designs[id] = design{res.IR, tpl.Workload}
	}
	prov := core.NewProvenance(core.KindDerived, "test")
	for id, d := range designs {
		requirePlainReasons(t, id+" baseline", openservices.Simulate(d.ir, d.workload, nil, prov))
		for _, n := range d.ir.Nodes {
			requirePlainReasons(t, id+" loses "+n.ID, openservices.Simulate(d.ir, d.workload, []core.Fault{{Type: "node_loss", Target: n.ID}}, prov))
		}
		for _, e := range d.ir.Edges {
			if cidr, _ := e.RawAttributes["destination_cidr"].(string); cidr != "" {
				requirePlainReasons(t, id+" loses a route of "+e.From, openservices.Simulate(d.ir, d.workload, []core.Fault{{Type: "route_removal", Target: e.From, DestinationCIDR: cidr}}, prov))
			}
		}
		for _, zone := range []string{"us-east-1a", "eu-west-1a", "nowhere"} {
			requirePlainReasons(t, id+" loses zone "+zone, openservices.Simulate(d.ir, d.workload, []core.Fault{{Type: "zone_loss", Target: zone}}, prov))
		}
	}
}

// A fault that names something the design does not have says so in plain words. (A request with a field missing
// names the field: only a caller of the API can make one.)
func TestSimulate_AFaultThatCannotBeAppliedSaysWhyPlainly(t *testing.T) {
	ir, workload := realGoldenIR(t), loadGoldenWorkload(t)
	faults := []core.Fault{
		{Type: "node_loss", Target: "gone"},
		{Type: "nat_gateway_loss", Target: "gone"},
		{Type: "external_dependency_outage", Target: "gone"},
		{Type: "external_dependency_outage", Target: "aws_lb.payments"},
		{Type: "region_loss", Target: "gone"},
		{Type: "route_removal", Target: "gone", DestinationCIDR: "0.0.0.0/0"},
		{Type: "iam_policy_change", Target: "gone", IAMRemoveStatementSid: "Read"},
		{Type: "iam_policy_change", Target: "gone", IAMAddDenyStatement: &core.PolicyStatement{Effect: "Deny"}},
		{Type: "sg_rule_change", Target: "gone", SGRuleRemove: &core.SGRule{}},
		{Type: "sg_rule_change", Target: "gone", SGRuleAdd: &core.SGRule{}},
		{Type: "nacl_rule_change", Target: "gone", NACLRuleRemove: &core.NACLRule{}},
		{Type: "nacl_rule_change", Target: "gone", NACLRuleAdd: &core.NACLRule{}},
		{Type: "target_deregistration", Target: "gone", DeregisterTarget: "also gone"},
	}
	faultTypeWord := regexp.MustCompile(`\b(` + strings.Join(core.FaultTypes, "|") + `|destination_cidr|iam_remove_\w+|iam_add_\w+|sg_rule_\w+|nacl_rule_\w+)\b`)
	for i, f := range faults {
		sim := openservices.Simulate(ir, workload, []core.Fault{f}, core.NewProvenance(core.KindDerived, "test"))
		where := fmt.Sprintf("%d %s", i, f.Type)
		if sim.Verdict.State != core.AssessmentStateNotAssessable {
			t.Errorf("%s: verdict = %+v, want not_assessable", where, sim.Verdict)
			continue
		}
		requirePlain(t, where, sim.Verdict.Reason)
		if found := faultTypeWord.FindString(sim.Verdict.Reason); found != "" {
			t.Errorf("%s: the request field %q appears in %q", where, found, sim.Verdict.Reason)
		}
	}
}
