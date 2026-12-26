package server_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/ingest"
)

// said is what a design's findings and its report say about permissions: for each component, the outcome of every check.
// A check that could not be made is "not_assessable". titles has the title of each finding.
func said(t *testing.T, ir *core.IR) (outcomes map[string][]string, titles []string) {
	t.Helper()
	cat, w := serviceCatalogue(t, func([]core.CatalogueService) {}), core.Workload{}
	outcomes = map[string][]string{}
	findings := core.BuildFindings(ir, cat, w)
	for _, f := range findings {
		if !strings.Contains(f.ID, "iam-least-privilege") {
			continue
		}
		outcome, ok := f.Outcome.Value.(string)
		if !ok {
			outcome = string(f.Outcome.State)
		}
		who := f.Dimensions.AffectedComponents[0]
		outcomes[who] = append(outcomes[who], outcome)
		titles = append(titles, f.Title)
	}
	report := core.BuildReport("s", 1, "", ir, cat, w, findings, core.BuildScorecard(findings, 1), nil, core.PriceTable{}, nil)
	for _, section := range report.Compliance {
		for _, c := range section.Controls {
			if c.ControlID == "pci_dss_4:7.2.2" || c.ControlID == "soc2:CC6.3" {
				outcomes[c.NodeID] = append(outcomes[c.NodeID], string(c.Result.Status))
			}
		}
	}
	return outcomes, titles
}

// The canvas draws secrets, keys, certificates and directories of people with the type identity. None of them is a role, so
// no design may say that its permissions were checked.
func TestIdentities_ADrawnServiceThatIsNoRoleGetsNoPermissionCheck(t *testing.T) {
	registry, cat := allMappings(t), serviceCatalogue(t, func([]core.CatalogueService) {})
	doc := core.CanvasDocument{Nodes: []core.CanvasNode{
		{ID: "entry", Type: core.NodeTypeLoadBalancer, ServiceID: "aws_lb", Capability: map[string]string{}},
		{ID: "db", Type: core.NodeTypeManagedDatabase, ServiceID: "aws_db_instance", Capability: map[string]string{}},
	}, Edges: []core.CanvasEdge{}}
	var others []string
	for _, n := range palette(t) {
		if n.Type != core.NodeTypeIdentity {
			continue
		}
		if _, ok := cat.Service(n.ServiceID); !ok {
			t.Errorf("%s: the library has it and the catalogue does not", n.ServiceID)
		}
		n.ID = n.ServiceID + ".x"
		doc.Nodes = append(doc.Nodes, n)
		if n.ServiceID != "aws_iam_role" {
			others = append(others, n.ID)
		}
	}
	for _, want := range []string{"aws_secretsmanager_secret.x", "aws_kms_key.x", "aws_cognito_user_pool.x"} {
		if !slices.Contains(others, want) {
			t.Fatalf("%s is not drawn as an identity, so this test proves nothing: %v", want, others)
		}
	}
	res, err := ingest.IngestCanvas(doc, registry, 1)
	if err != nil || res.IR == nil {
		t.Fatalf("%+v %v", res.Insufficient, err)
	}
	got, titles := said(t, res.IR)
	for _, id := range others {
		if len(got[id]) > 0 {
			t.Errorf("%s is no role, and the design says %v about its permissions", id, got[id])
		}
		// A journey may name it as the one whose permission is checked. That it "may not" would be a verdict too.
		may := core.EvaluateIAMRequest(res.IR, cat, core.IAMRequest{PrincipalID: id, Action: "s3:GetObject"}, core.NewProvenance(core.KindDerived, "test"))
		if may.Decision != core.IAMDecisionNotAssessable || !strings.Contains(may.Reasoning[0], "is not a role") {
			t.Errorf("may %s read: %s %q", id, may.Decision, may.Reasoning)
		}
	}
	if len(got["aws_iam_role.x"]) != 4 || len(titles) != 2 {
		t.Errorf("the role: %v, titles %q", got["aws_iam_role.x"], titles)
	}

	// The same design without its role: the report says that there is nothing to check.
	res.IR.Nodes = slices.DeleteFunc(res.IR.Nodes, func(n core.Node) bool { return n.ID == "aws_iam_role.x" })
	got, titles = said(t, res.IR)
	if want := []string{"not_assessable", "not_assessable"}; len(titles) > 0 || !slices.Equal(got[""], want) {
		t.Errorf("without a role: %v, titles %q", got, titles)
	}
}

// Terraform names a role, and beside it a secret and a key, which are no part of the design model at all.
func TestIdentities_FromTerraform(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(`
resource "aws_lb" "front" { name = "front" }
resource "aws_db_instance" "d" { identifier = "d" }
resource "aws_secretsmanager_secret" "db" { name = "db" }
resource "aws_kms_key" "k" { description = "k" }
resource "aws_iam_role" "app" {
  name               = "app"
  assume_role_policy = "{\"Version\":\"2012-10-17\",\"Statement\":[{\"Effect\":\"Allow\",\"Principal\":{\"Service\":\"ec2.amazonaws.com\"},\"Action\":\"sts:AssumeRole\"}]}"
}
resource "aws_iam_role_policy" "p" {
  role   = aws_iam_role.app.id
  policy = jsonencode({ Version = "2012-10-17", Statement = [{ Effect = "Allow", Action = "*", Resource = "*" }] })
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := ingest.Ingest(dir, allMappings(t), 1)
	if err != nil || res.IR == nil {
		t.Fatalf("%+v %v", res.Insufficient, err)
	}
	got, _ := said(t, res.IR)
	if want := []string{"unsatisfied", "satisfied", "unsatisfied", "unsatisfied"}; len(got) != 1 || !slices.Equal(got["aws_iam_role.app"], want) {
		t.Errorf("got %v, want only the role, with %v", got, want)
	}
}

// Azure grants permissions with a role definition, which Preflight does not read. The golden one is Contributor: "Grants full
// access to manage all resources" (learn.microsoft.com/azure/role-based-access-control/built-in-roles/privileged, read
// 2026-12-26). Nobody may be told that it grants no such thing.
func TestIdentities_AzurePermissionsAreNotRead(t *testing.T) {
	const id = "azurerm_role_assignment.aks_to_rg"
	for _, dir := range []string{"azure", "azure-broken"} {
		res, err := ingest.Ingest("../golden/"+dir, allMappings(t), 1)
		if err != nil || res.IR == nil {
			t.Fatalf("%s: %+v %v", dir, res.Insufficient, err)
		}
		got, titles := said(t, res.IR)
		if len(got[id]) == 0 || slices.ContainsFunc(got[id], func(s string) bool { return s != "not_assessable" }) {
			t.Errorf("%s: %v, want only not_assessable", dir, got[id])
		}
		for _, title := range titles {
			if !strings.HasPrefix(title, "Azure role assignment "+id) {
				t.Errorf("%s: %q calls it something it is not", dir, title)
			}
		}
	}
}
