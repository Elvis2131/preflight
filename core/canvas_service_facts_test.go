package core_test

import (
	"strings"
	"testing"

	"preflight/core"
)

func TestValidateCanvasServiceFacts(t *testing.T) {
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			{ID: "named", Type: core.NodeTypeManagedDatabase, Label: "DB", ServiceID: "aws_db_instance", ServiceSettings: map[string]string{"engine": "postgres", " ": ""}},
			{ID: "blank", Type: core.NodeTypeCache, Label: "Cache", ServiceSettings: map[string]string{"deployment": ""}},
		},
	}
	for _, p := range append([]core.ConnectionPurpose{""}, core.ConnectionPurposes...) {
		doc.Edges = append(doc.Edges, core.CanvasEdge{ID: "ok-" + string(p), Type: core.EdgeTypeRoutesTo, From: "named", To: "blank", Purpose: p})
	}
	if got := core.ValidateCanvasServiceFacts(doc); got != nil {
		t.Fatalf("a valid document was refused: %v", got)
	}

	doc.Edges = append(doc.Edges,
		core.CanvasEdge{ID: "z", Type: core.EdgeTypeRoutesTo, From: "named", To: "blank", Purpose: "Request"},
		core.CanvasEdge{ID: "a", Type: core.EdgeTypeRoutesTo, From: "named", To: "blank", Purpose: "logs"})
	doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: "nameless", Type: core.NodeTypeCache, Label: "Cache", ServiceSettings: map[string]string{"deployment": "serverless"}},
		core.CanvasNode{ID: "unlabelled", Type: core.NodeTypeCache, Label: "Cache", ServiceID: "x", ServiceSettings: map[string]string{" ": "serverless"}})
	got := core.ValidateCanvasServiceFacts(doc)
	var ids []string
	for _, v := range got {
		ids = append(ids, v.Rule+" "+v.ResourceID)
	}
	want := core.FactPurpose + " a;" + core.FactPurpose + " z;" + core.FactSettingNoName + " unlabelled;" + core.FactSettingsNoService + " nameless"
	if strings.Join(ids, ";") != want {
		t.Fatalf("got %v, want %s", ids, want)
	}
	for _, p := range core.ConnectionPurposes {
		if !strings.Contains(got[0].Message, string(p)) {
			t.Errorf("the message does not offer %q: %s", p, got[0].Message)
		}
	}
	if !strings.Contains(got[0].Message, `"logs"`) {
		t.Errorf("the message does not name the value it refused: %s", got[0].Message)
	}
}
