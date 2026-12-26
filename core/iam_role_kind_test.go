package core_test

// Which components can hold permissions at all. A drawing gives the type identity to a secret, a key or a directory of people
// too, so the catalogue decides, and what nobody has read is never said to be fine (I4).

import (
	"slices"
	"strings"
	"testing"

	"preflight/core"
)

var identityServices = core.NewServiceCatalogue([]core.CatalogueService{
	{ID: "role", Name: "Cloud role", Role: core.RoleIdentity, PolicyDocuments: true},
	{ID: "grant", Name: "Role grant", Role: core.RoleIdentity},
	{ID: "vault", Name: "Secret Vault"},
	{ID: "net", Name: "Network", Role: core.RoleNetworkPart},
})

func identityOf(service string, change func(*core.Node)) *core.IR {
	n := rt("x", core.NodeTypeIdentity)
	if service != "" {
		n.Service = &core.NodeService{ID: service, Provenance: syntheticProv()}
	}
	if change != nil {
		change(&n)
	}
	return &core.IR{Nodes: []core.Node{n}}
}

func TestWhoHoldsPermissions(t *testing.T) {
	trust := func(n *core.Node) {
		n.IAMTrustPolicy = &core.PolicyDocument{ID: "trust", Provenance: syntheticProv(), Statements: []core.PolicyStatement{
			{Effect: "Allow", Principal: map[string]any{"Service": "server.example"}, Action: []string{"sts:AssumeRole"}}}}
	}
	policy := func(statement core.PolicyStatement) func(*core.Node) {
		return func(n *core.Node) { n.IAMIdentityPolicies = []core.PolicyDocument{identityPolicy("p", statement)} }
	}
	everything := policy(core.PolicyStatement{Effect: "Allow", Action: []string{"*"}, Resource: []string{"*"}})
	little := policy(core.PolicyStatement{Effect: "Allow", Action: []string{"s3:GetObject"}, Resource: []string{"arn:aws:s3:::b/*"}})
	unread := func(n *core.Node) {
		n.RawAttributes = map[string]any{"unresolved_identity_policies": []string{"managed: not in this bundle"}}
	}
	const satisfied, unsatisfied, unknown = "satisfied", "unsatisfied", "not_assessable"
	for name, c := range map[string]struct {
		service string
		change  func(*core.Node)
		title   string   // what a finding calls it
		want    []string // full access, then who may use it
		control string   // the compliance control: "" when it has no row for the component
		may     core.IAMDecision
	}{
		"a role without a policy":               {"role", nil, "IAM role x", []string{satisfied, unknown}, "applicable", core.IAMDecisionDeny},
		"a role somebody may use":               {"role", trust, "IAM role x", []string{satisfied, satisfied}, "applicable", core.IAMDecisionDeny},
		"a role that may do everything":         {"role", everything, "IAM role x", []string{unsatisfied, unknown}, unsatisfied, core.IAMDecisionAllow},
		"a role with a policy nobody read":      {"role", unread, "IAM role x", []string{unknown, unknown}, unknown, core.IAMDecisionNotAssessable},
		"a service that is no role":             {"vault", nil, "", nil, "", core.IAMDecisionNotAssessable},
		"a part of the network":                 {"net", nil, "", nil, "", core.IAMDecisionNotAssessable},
		"a role whose permissions are not read": {"grant", nil, "Role grant x", []string{unknown}, unknown, core.IAMDecisionNotAssessable},
		// Without a service, or with one nobody listed, only a policy in the design shows that it is a role. One request is
		// still answered from the policies there are, as it always was: a resource's own policy may allow it.
		"no service and no policy":      {"", nil, "Identity x", []string{unknown, unknown}, unknown, core.IAMDecisionDeny},
		"a service not listed":          {"new", nil, "Identity x", []string{unknown, unknown}, unknown, core.IAMDecisionDeny},
		"no service, may be used":       {"", trust, "IAM role x", []string{satisfied, satisfied}, "applicable", core.IAMDecisionDeny},
		"no service, may do everything": {"", everything, "IAM role x", []string{unsatisfied, unknown}, unsatisfied, core.IAMDecisionAllow},
		"no service, may do little":     {"", little, "IAM role x", []string{satisfied, unknown}, "applicable", core.IAMDecisionAllow},
		"no service, a policy not read": {"", unread, "IAM role x", []string{unknown, unknown}, unknown, core.IAMDecisionNotAssessable},
		"not listed, may do everything": {"new", everything, "IAM role x", []string{unsatisfied, unknown}, unsatisfied, core.IAMDecisionAllow},
	} {
		t.Run(name, func(t *testing.T) {
			ir := identityOf(c.service, c.change)
			var got []string
			for _, f := range core.IAMLeastPrivilegeFindings(ir, identityServices) {
				outcome, ok := f.Outcome.Value.(string)
				if !ok {
					outcome = string(f.Outcome.State)
				}
				got = append(got, outcome)
				if !strings.HasPrefix(f.Title, c.title+": ") {
					t.Errorf("title %q, want it to start with %q", f.Title, c.title)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("findings %v, want %v", got, c.want)
			}
			for catalogue, results := range map[string][]core.ComplianceControlResult{
				"pci_dss_4:7.2.2": core.BuildPCIDSS4Catalog(ir, identityServices, core.Workload{}),
				"soc2:CC6.3":      core.BuildSOC2Catalog(ir, identityServices, core.Workload{}),
			} {
				control := ""
				for _, r := range results {
					if r.ControlID == catalogue && r.NodeID == "x" {
						control = string(r.Result.Status)
					}
				}
				if control != c.control {
					t.Errorf("%s says %q, want %q", catalogue, control, c.control)
				}
			}
			request := core.IAMRequest{PrincipalID: "x", Action: "s3:GetObject", ResourceARN: "arn:aws:s3:::b/k"}
			result := core.EvaluateIAMRequest(ir, identityServices, request, syntheticProv())
			if result.Decision != c.may || (c.may == core.IAMDecisionNotAssessable && strings.Join(result.Reasoning, "") == "") {
				t.Errorf("may it read: %s %v, want %s", result.Decision, result.Reasoning, c.may)
			}
		})
	}
}
