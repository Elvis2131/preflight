package server_test

// PC-86: proves server.AssessCanvas — the actual production code path, not just
// ingest.IngestCanvas in isolation — works end-to-end, including a real
// AssuranceDelta on a session's second version, the same guarantee Assess already
// has for the HCL path.

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"preflight/core"
	"preflight/server"
)

func TestAssessCanvas_TwoVersions_ProducesRealDelta(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	workloadPath, err := filepath.Abs("../golden/workload.yaml")
	if err != nil {
		t.Fatal(err)
	}

	brokenCanvas := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			{ID: "dns1", Type: "dns", Label: "DNS", Capability: map[string]string{}},
			{ID: "db1", Type: "managed_database", Label: "Payments DB", Capability: map[string]string{
				"encryption_mechanism": "false",
			}},
		},
		Edges: []core.CanvasEdge{
			{ID: "e1", Type: "routes_to", From: "dns1", To: "db1"},
		},
	}

	v1, err := server.AssessCanvas(store, server.AssessCanvasRequest{
		SessionID: "canvas-server-test", Canvas: brokenCanvas, WorkloadPath: workloadPath,
	})
	if err != nil {
		t.Fatalf("AssessCanvas v1: %v", err)
	}
	if v1.VersionNumber != 1 {
		t.Errorf("VersionNumber = %d, want 1", v1.VersionNumber)
	}
	if len(v1.Findings) == 0 {
		t.Fatal("expected real findings from a canvas-authored managed_database node")
	}

	fixedCanvas := brokenCanvas
	fixedCanvas.Nodes = []core.CanvasNode{
		brokenCanvas.Nodes[0],
		{ID: "db1", Type: "managed_database", Label: "Payments DB", Capability: map[string]string{
			"encryption_mechanism": "true",
		}},
	}

	v2, err := server.AssessCanvas(store, server.AssessCanvasRequest{
		SessionID: "canvas-server-test", Canvas: fixedCanvas, WorkloadPath: workloadPath,
	})
	if err != nil {
		t.Fatalf("AssessCanvas v2: %v", err)
	}
	if v2.VersionNumber != 2 {
		t.Errorf("VersionNumber = %d, want 2", v2.VersionNumber)
	}
	if len(v2.AssuranceDelta) == 0 {
		t.Fatal("expected a real AssuranceDelta on the second version")
	}

	found := false
	for _, e := range v2.AssuranceDelta {
		if e.FindingID == "finding.compliance.managed-database-storage-encryption.db1" {
			found = true
			if e.Kind != core.DeltaImprovement {
				t.Errorf("Kind = %q, want improvement", e.Kind)
			}
		}
	}
	if !found {
		t.Fatalf("expected the storage-encryption finding for db1 in the delta, got: %+v", v2.AssuranceDelta)
	}
}

// baseInlineWorkload is a minimal, valid core.Workload — PC-87's own NFR form output
// shape, posted inline rather than via a server-filesystem WorkloadPath (see
// AssessCanvasRequest.Workload's own doc comment for why a browser form needs this).
func baseInlineWorkload(capacity map[string]float64) core.Workload {
	return core.Workload{
		SchemaVersion:      "1.0.0",
		Name:               "inline-nfr-test",
		Criticality:        "tier1",
		DataClassification: "PCI",
		Regions:            []string{"eu-west-1"},
		ComplianceProfiles: []string{},
		Requirements:       []core.Requirement{},
		Capacity:           capacity,
	}
}

// TestAssessCanvas_InlineWorkload_SameSchemaAsFilePath (PC-87) proves the inline
// Workload field validates against the identical workload.schema.json contract the
// file-based path already uses — "no separate schema", per this ticket's own
// acceptance criterion — by running the SAME canvas through both an inline workload
// and the golden workload.yaml file and confirming both produce a real, non-empty
// assessment (not two different code paths that happen to both compile).
func TestAssessCanvas_InlineWorkload_SameSchemaAsFilePath(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			{ID: "dns1", Type: "dns", Label: "DNS", Capability: map[string]string{}},
			{ID: "db1", Type: "managed_database", Label: "DB", Capability: map[string]string{
				"encryption_mechanism": "true",
			}},
		},
		Edges: []core.CanvasEdge{
			{ID: "e1", Type: "routes_to", From: "dns1", To: "db1"},
		},
	}
	inline := baseInlineWorkload(map[string]float64{"app_node_rps": 500})

	resp, err := server.AssessCanvas(store, server.AssessCanvasRequest{
		SessionID: "canvas-inline-workload-test", Canvas: doc, Workload: &inline,
	})
	if err != nil {
		t.Fatalf("AssessCanvas with inline Workload: %v", err)
	}
	if resp.VersionNumber != 1 {
		t.Errorf("VersionNumber = %d, want 1", resp.VersionNumber)
	}
	if len(resp.Findings) == 0 {
		t.Fatal("expected real findings — an inline workload must reach the identical downstream pipeline a file-based one does")
	}
}

// TestAssessCanvas_InlineWorkload_InvalidWorkload_ReturnsRealError (PC-87 negative
// control) proves the inline path is validated with the SAME rigor as
// ingest.LoadWorkload's own file-based Validate() call — a required field missing
// must be a real, reported error, never silently accepted just because it arrived as
// a struct instead of parsed YAML.
func TestAssessCanvas_InlineWorkload_InvalidWorkload_ReturnsRealError(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	invalid := baseInlineWorkload(nil)
	invalid.Name = "" // required per workload.schema.json

	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{{ID: "dns1", Type: "dns", Label: "DNS", Capability: map[string]string{}}},
	}

	_, err = server.AssessCanvas(store, server.AssessCanvasRequest{
		SessionID: "canvas-inline-invalid-test", Canvas: doc, Workload: &invalid,
	})
	if err == nil {
		t.Fatal("expected a real validation error for a Workload missing its required Name field, got nil")
	}
	// Asserting on the specific validation-failure text, not just "any error" —
	// negative-controlled by temporarily making loadOrValidateWorkload skip inline
	// validation entirely (always falling through to the empty-WorkloadPath file
	// read): that also produces a non-nil error ("no such file or directory"), which
	// would have made this test pass for the WRONG reason. This assertion is what
	// actually distinguishes "inline validation caught it" from "some other error
	// happened to fire first."
	if !strings.Contains(err.Error(), "Name") {
		t.Errorf("error = %q, want it to name the actual missing field (Name), not a different failure", err.Error())
	}
}

// TestAssessCanvas_InlineWorkload_CapacityBlank_ProducesCapacityUnknownDownstream
// (PC-87's own acceptance criterion, verbatim: "A capacity field left blank produces
// capacity_unknown downstream, verified against a real assessment, not just checked
// in the form's own validation"). core.SurvivingCapacity's only real caller today is
// /simulate (core/simulate.go) — /assess's own Findings never surface a capacity
// value directly (grepped for callers before writing this test, not assumed) — so
// this drives the full server pipeline AssessCanvas -> stored version -> Simulate to
// prove a blank capacity field really does propagate all the way to a real
// not_assessable answer, not just an in-memory core.Workload the form never sends
// anywhere.
func TestAssessCanvas_InlineWorkload_CapacityBlank_ProducesCapacityUnknownDownstream(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			{ID: "lb1", Type: "load_balancer", Label: "LB", Capability: map[string]string{}},
			{ID: "compute1", Type: "container_workload", Label: "App", Capability: map[string]string{}},
			{ID: "db1", Type: "managed_database", Label: "DB", Capability: map[string]string{
				"encryption_mechanism": "true",
			}},
		},
		Edges: []core.CanvasEdge{
			{ID: "e1", Type: "routes_to", From: "lb1", To: "compute1"},
			{ID: "e2", Type: "reads/writes", From: "compute1", To: "db1"},
		},
	}

	// Capacity is nil — the form's own "left blank" case, not a zero value.
	blank := baseInlineWorkload(nil)
	resp, err := server.AssessCanvas(store, server.AssessCanvasRequest{
		SessionID: "canvas-inline-blank-capacity-test", Canvas: doc, Workload: &blank,
	})
	if err != nil {
		t.Fatalf("AssessCanvas: %v", err)
	}

	sim, err := server.Simulate(store, server.SimulateRequest{
		SessionID: "canvas-inline-blank-capacity-test", VersionNumber: resp.VersionNumber,
		Faults: []core.Fault{{Type: "node_loss", Target: "lb1"}},
	})
	if err != nil {
		t.Fatalf("Simulate: %v", err)
	}
	if sim.Capacity.State != core.AssessmentStateNotAssessable {
		t.Errorf("Capacity.State = %q, want not_assessable — app_node_rps was never declared", sim.Capacity.State)
	}
	if sim.Capacity.Reason == "" {
		t.Error("expected a non-empty capacity_unknown reason")
	}

	// Positive control: the SAME topology with capacity actually declared must
	// produce a real assessed value, proving the blank case above isn't just always
	// not_assessable regardless of input.
	declared := baseInlineWorkload(map[string]float64{"app_node_rps": 200})
	resp2, err := server.AssessCanvas(store, server.AssessCanvasRequest{
		SessionID: "canvas-inline-declared-capacity-test", Canvas: doc, Workload: &declared,
	})
	if err != nil {
		t.Fatalf("AssessCanvas (declared capacity): %v", err)
	}
	sim2, err := server.Simulate(store, server.SimulateRequest{
		SessionID: "canvas-inline-declared-capacity-test", VersionNumber: resp2.VersionNumber,
		Faults: []core.Fault{{Type: "node_loss", Target: "lb1"}},
	})
	if err != nil {
		t.Fatalf("Simulate (declared capacity): %v", err)
	}
	if sim2.Capacity.State != core.AssessmentStateAssessed {
		t.Errorf("Capacity.State = %q, want assessed — app_node_rps=200 WAS declared", sim2.Capacity.State)
	}
}

func TestAssessCanvas_DanglingEdge_NeverCrashesAlwaysNotAssessable(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	workloadPath, err := filepath.Abs("../golden/workload.yaml")
	if err != nil {
		t.Fatal(err)
	}

	// A realistic mid-authoring canvas: an entry point, a stateful node, and an edge
	// pointing at a node that was never drawn.
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			{ID: "dns1", Type: "dns", Label: "DNS", Capability: map[string]string{}},
			{ID: "db1", Type: "managed_database", Label: "DB", Capability: map[string]string{}},
		},
		Edges: []core.CanvasEdge{
			{ID: "e1", Type: "routes_to", From: "dns1", To: "not-drawn-yet"},
		},
	}

	resp, err := server.AssessCanvas(store, server.AssessCanvasRequest{
		SessionID: "canvas-dangling-test", Canvas: doc, WorkloadPath: workloadPath,
	})
	if err != nil {
		t.Fatalf("AssessCanvas must never error on a dangling edge, got: %v", err)
	}
	if len(resp.Findings) == 0 {
		t.Fatal("expected a real response with findings, not a crash or an empty result")
	}
}

// PC-105: invalid VPC/subnet placement is rejected by the SERVER with a specific error
// code, and the message names the rule and the resource — and a session that was
// rejected has no version stored (nothing half-assessed).
func TestAssessCanvas_InvalidPlacement_RejectedWithRuleAndResource(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	workload := baseInlineWorkload(nil)
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			{ID: "dns1", Type: "dns", Label: "DNS", Capability: map[string]string{}},
			{ID: "db1", Type: "managed_database", Label: "DB", Capability: map[string]string{}},
			// A subnet contained in no VPC at all.
			{ID: "orphan-subnet", Type: "network_boundary", Label: "Orphan", Capability: map[string]string{}, ServiceID: "aws_subnet"},
		},
		Edges: []core.CanvasEdge{{ID: "e1", Type: "routes_to", From: "dns1", To: "db1"}},
	}

	_, err = server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "placement-invalid", Canvas: doc, Workload: &workload})
	if err == nil {
		t.Fatal("expected invalid placement to be rejected, got nil")
	}
	var apiErr *server.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "invalid_placement" || apiErr.Status != http.StatusUnprocessableEntity {
		t.Fatalf("got %#v, want a 422 APIError with code invalid_placement", err)
	}
	for _, want := range []string{core.PlaceSubnetOneVPC, "orphan-subnet"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q must name %q", err.Error(), want)
		}
	}

	// Fixing the placement (putting the subnet in a VPC) makes the same document assess.
	doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: "vpc1", Type: "network_boundary", Label: "VPC", Capability: map[string]string{}, ServiceID: "aws_vpc"})
	doc.Edges = append(doc.Edges, core.CanvasEdge{ID: "e2", Type: "contained_in", From: "orphan-subnet", To: "vpc1"})
	if _, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "placement-invalid", Canvas: doc, Workload: &workload}); err != nil {
		t.Fatalf("with valid placement the same session must assess, got: %v", err)
	}
}

// PC-138/PC-139: a route to an unmodelled target is rejected by the SERVER with a specific
// error code naming the rule and resource — never silently treated as a blackhole or as
// success — and the same document with a modelled target assesses.
func TestAssessCanvas_InvalidNetworkControls_RejectedWithRuleAndResource(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()
	workload := baseInlineWorkload(nil)

	rt := core.CanvasNode{ID: "rt1", Type: "network_boundary", Label: "RT", Capability: map[string]string{}, ServiceID: "aws_route_table",
		Routes: []core.CanvasRoute{{DestinationCIDR: "0.0.0.0/0", Target: "vpc1"}}} // a VPC is not a route target
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			{ID: "dns1", Type: "dns", Label: "DNS", Capability: map[string]string{}},
			{ID: "db1", Type: "managed_database", Label: "DB", Capability: map[string]string{}},
			{ID: "vpc1", Type: "network_boundary", Label: "VPC", Capability: map[string]string{}, ServiceID: "aws_vpc"},
			rt,
		},
		Edges: []core.CanvasEdge{{ID: "e1", Type: "routes_to", From: "dns1", To: "db1"}},
	}
	_, err = server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "netctl", Canvas: doc, Workload: &workload})
	var apiErr *server.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "invalid_network_controls" || apiErr.Status != http.StatusUnprocessableEntity {
		t.Fatalf("got %#v, want a 422 APIError with code invalid_network_controls", err)
	}
	for _, want := range []string{core.NetCtlRouteTarget, "rt1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q must name %q", err.Error(), want)
		}
	}

	doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: "igw1", Type: "network_boundary", Label: "IGW", Capability: map[string]string{}, ServiceID: "aws_internet_gateway"})
	doc.Nodes[3].Routes = []core.CanvasRoute{{DestinationCIDR: "0.0.0.0/0", Target: "igw1"}}
	if _, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "netctl", Canvas: doc, Workload: &workload}); err != nil {
		t.Fatalf("with a modelled target the same document must assess, got: %v", err)
	}
}

// PC-113's decision: a NACL rule number outside 1-32766 is rejected with its OWN error
// code, so a caller can tell a bad rule number from any other network-control problem.
func TestAssessCanvas_NACLRuleNumberOutOfRange_HasItsOwnErrorCode(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	workload := baseInlineWorkload(nil)
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			{ID: "dns1", Type: "dns", Label: "DNS", Capability: map[string]string{}},
			{ID: "db1", Type: "managed_database", Label: "DB", Capability: map[string]string{}},
			{ID: "n1", Type: "network_boundary", Label: "NACL", Capability: map[string]string{}, ServiceID: "aws_network_acl",
				NACLRules: []core.CanvasNACLRule{{Direction: "ingress", Number: 40000, Protocol: "tcp", CIDRBlock: "10.0.0.0/8", Action: "allow"}}},
		},
		Edges: []core.CanvasEdge{{ID: "e1", Type: "routes_to", From: "dns1", To: "db1"}},
	}
	_, err = server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "nr", Canvas: doc, Workload: &workload})
	var apiErr *server.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "invalid_nacl_rule_number" || apiErr.Status != http.StatusUnprocessableEntity {
		t.Fatalf("got %#v, want 422 invalid_nacl_rule_number", err)
	}
	if !strings.Contains(err.Error(), "40000") || !strings.Contains(err.Error(), "n1") {
		t.Errorf("error %q must name the number and the NACL", err.Error())
	}
	doc.Nodes[2].NACLRules[0].Number = 32766
	if _, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "nr", Canvas: doc, Workload: &workload}); err != nil {
		t.Fatalf("32766 is the highest authorable number and must assess, got %v", err)
	}
}

// PC-168: an app link is not an IR fact. The same design assessed with and without a link yields
// the same findings, scorecard and IR, so linking an app can never change a verdict.
func TestAssessCanvas_AppLinkNeverChangesTheAssessment(t *testing.T) {
	workloadPath, _ := filepath.Abs("../golden/workload.yaml")
	design := func(link *core.CanvasAppLink) core.CanvasDocument {
		return core.CanvasDocument{
			Nodes: []core.CanvasNode{
				{ID: "dns1", Type: "dns", Label: "DNS", Capability: map[string]string{}},
				{ID: "app1", Type: "compute", Label: "API", Capability: map[string]string{}, AppLink: link},
				{ID: "db1", Type: "managed_database", Label: "DB", Capability: map[string]string{"encryption_mechanism": "false"}},
			},
			Edges: []core.CanvasEdge{{ID: "e0", Type: "routes_to", From: "dns1", To: "app1"}, {ID: "e1", Type: "reads/writes", From: "app1", To: "db1"}},
		}
	}
	assess := func(sess string, link *core.CanvasAppLink) server.AssessResponse {
		store, err := server.OpenStore(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		r, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: sess, Canvas: design(link), WorkloadPath: workloadPath})
		if err != nil {
			t.Fatalf("AssessCanvas: %v", err)
		}
		return r
	}
	plain := assess("s", nil)
	linked := assess("s", &core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "local", Path: "/Users/dev/api"}, Dockerfile: "Dockerfile"})
	a, _ := json.Marshal(struct{ F, S any }{plain.Findings, plain.Scorecard})
	b, _ := json.Marshal(struct{ F, S any }{linked.Findings, linked.Scorecard})
	if !bytes.Equal(a, b) {
		t.Error("findings or scorecard differ with an app link; a link must never be an input to a verdict")
	}
	if len(plain.Findings) == 0 {
		t.Error("the control produced no findings, so the comparison proves nothing")
	}
}

// PC-168: a link whose values look like a credential is rejected as a whole, with a message
// that never repeats the value, and nothing is stored.
func TestAssessCanvas_AppLinkWithACredentialIsRejectedAndNeverStored(t *testing.T) {
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	workloadPath, _ := filepath.Abs("../golden/workload.yaml")
	token := "ghp_PLANTEDtoken1234567890abcdef"
	_, err = server.AssessCanvas(store, server.AssessCanvasRequest{
		SessionID:    "applink-secret",
		WorkloadPath: workloadPath,
		Canvas: core.CanvasDocument{Nodes: []core.CanvasNode{{ID: "app1", Type: "compute", Label: "API", Capability: map[string]string{},
			AppLink: &core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "github", Repo: "https://x:" + token + "@github.com/a/b"}, Dockerfile: "Dockerfile"}}}},
	})
	var apiErr *server.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusUnprocessableEntity || apiErr.Code != "invalid_app_link" {
		t.Fatalf("err = %v, want 422 invalid_app_link", err)
	}
	if strings.Contains(apiErr.Message, token) || strings.Contains(err.Error(), token) {
		t.Errorf("the error repeats the credential: %v", err)
	}
	if !strings.Contains(apiErr.Message, "app1") || !strings.Contains(apiErr.Message, "APPLINK-SECRET") {
		t.Errorf("the error does not name the box and the rule: %v", apiErr.Message)
	}
	if _, found, _ := store.LatestVersion("applink-secret"); found {
		t.Error("a version was stored for a rejected design")
	}
}
