package core

import (
	"reflect"
	"testing"
)

// serviceNode is a design's component as both ingest paths build it: every setting carries its own provenance.
func serviceNode(id string, settings ...NodeServiceSetting) Node {
	prov := NewProvenance(KindStated, "design")
	return Node{ID: id + "-1", Provenance: prov, Service: &NodeService{ID: id, Settings: settings, Provenance: prov}}
}

func stated(key, value string) NodeServiceSetting {
	return NodeServiceSetting{Key: key, Value: value, Provenance: NewProvenance(KindStated, "design")}
}

func unreadable(key string) NodeServiceSetting {
	return NodeServiceSetting{Key: key, Provenance: NewProvenance(KindStated, "design").WithReason("a variable")}
}

func TestConnectionQuestionOf(t *testing.T) {
	assumed := NodeServiceSetting{Key: "kind", Value: "web", Provenance: NewProvenance(KindAssumed, "design").WithReason("the documented default")}
	cases := []struct {
		name     string
		edge     Edge
		from, to Node
		want     ConnectionQuestion
	}{
		{"identity, settings and purpose are passed on",
			Edge{Type: EdgeTypeReadsWrites, Purpose: PurposeLogOrExport}, serviceNode("db", stated("engine", "beta")), serviceNode("store"),
			ConnectionQuestion{Source: ConnectionEnd{ServiceID: "db", Settings: map[string]string{"engine": "beta"}},
				Target: ConnectionEnd{ServiceID: "store"}, Edge: EdgeTypeReadsWrites, Purpose: "log_or_export"}},
		{"a purpose the design leaves out stays left out",
			Edge{Type: EdgeTypeRoutesTo}, serviceNode("lb", assumed), serviceNode("fn"),
			ConnectionQuestion{Source: ConnectionEnd{ServiceID: "lb", Settings: map[string]string{"kind": "web"}},
				Target: ConnectionEnd{ServiceID: "fn"}, Edge: EdgeTypeRoutesTo}},
		{"a setting that could not be read is not stated, and hides no other",
			Edge{Type: EdgeTypeRoutesTo}, serviceNode("db", unreadable("engine"), stated("size", "big")), serviceNode("lb", NodeServiceSetting{Key: "kind", Value: " "}),
			ConnectionQuestion{Source: ConnectionEnd{ServiceID: "db", Settings: map[string]string{"size": "big"}},
				Target: ConnectionEnd{ServiceID: "lb"}, Edge: EdgeTypeRoutesTo}},
		{"a value nobody reviewed is passed on as written",
			Edge{Type: EdgeTypeRoutesTo}, serviceNode("db", stated("engine", "Omega")), serviceNode("fn"),
			ConnectionQuestion{Source: ConnectionEnd{ServiceID: "db", Settings: map[string]string{"engine": "Omega"}},
				Target: ConnectionEnd{ServiceID: "fn"}, Edge: EdgeTypeRoutesTo}},
		{"a component with no service, and one the design does not have, name none",
			Edge{Type: EdgeTypeRoutesTo}, Node{ID: "box"}, Node{},
			ConnectionQuestion{Edge: EdgeTypeRoutesTo}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ConnectionQuestionOf(c.edge, c.from, c.to); !reflect.DeepEqual(got, c.want) {
				t.Errorf("got  %+v\nwant %+v", got, c.want)
			}
		})
	}
}

// What the adapter's choices mean for the answer.
func TestConnectionQuestionOf_Answers(t *testing.T) {
	cat := inventedCatalogue()
	answer := func(from, to Node, purpose ConnectionPurpose) ConnectionCheck {
		return CheckConnection(cat, ConnectionQuestionOf(Edge{Type: EdgeTypeRoutesTo, Purpose: purpose}, from, to))
	}
	unread, unsaid := answer(serviceNode("db", unreadable("engine")), serviceNode("fn"), ""), answer(serviceNode("db"), serviceNode("fn"), "")
	if !reflect.DeepEqual(unread, unsaid) {
		t.Errorf("an unreadable setting must answer like one that was left out:\n%+v\n%+v", unread, unsaid)
	}
	if unread.Verdict != ConnectionNotAssessable || len(unread.MissingSettings) != 1 || unread.MissingSettings[0].Key != "engine" {
		t.Errorf("the answer must name the engine as the thing to choose: %+v", unread)
	}
	if got := answer(serviceNode("db", stated("engine", "alpha")), serviceNode("fn"), PurposeRequest); got.Verdict != ConnectionPossible {
		t.Errorf("a stated engine settles it: %+v", got)
	}
	if got := answer(serviceNode("db", stated("engine", "omega")), serviceNode("fn"), ""); got.Verdict != ConnectionNotAssessable || len(got.MissingSettings) != 0 {
		t.Errorf("an engine nobody reviewed cannot be checked: %+v", got)
	}
	if got := answer(serviceNode("fn"), Node{}, ""); got.Verdict != ConnectionNotAssessable {
		t.Errorf("an end that names no service cannot be checked: %+v", got)
	}
	// The purpose decides which facts count.
	if got := answer(serviceNode("store"), serviceNode("fn"), PurposeEvent); got.Verdict != ConnectionPossible || got.Opener != OpenerTarget {
		t.Errorf("store to function as events: %+v", got)
	}
	if got := answer(serviceNode("store"), serviceNode("fn"), PurposeReplication); got.Verdict == ConnectionPossible {
		t.Errorf("store to function as replication must not reuse the event fact: %+v", got)
	}
}

// A design's purposes and the evaluator's are one vocabulary. A word only one side knows would never be judged.
func TestConnectionPurposes_AreTheEvaluatorsUses(t *testing.T) {
	var purposes []string
	for _, p := range ConnectionPurposes {
		purposes = append(purposes, string(p))
	}
	if !reflect.DeepEqual(purposes, ConnectionUses()) {
		t.Errorf("designs say %v, the evaluator knows %v", purposes, ConnectionUses())
	}
}
