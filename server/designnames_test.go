package server_test

import (
	"encoding/json"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
)

// The sentences of a design test name a component as the drawing does. Everything else keeps its ID.

// splitReasons takes the sentences out of an answer: what they say, and the answer without them.
func splitReasons(t *testing.T, answer any) (said []string, rest string) {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(asJSON(t, answer)), &v); err != nil {
		t.Fatal(err)
	}
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for key, value := range v {
				if text, ok := value.(string); ok && strings.HasSuffix(strings.ToLower(key), "reason") {
					said, v[key] = append(said, text), ""
				}
				walk(value)
			}
		case []any:
			for _, value := range v {
				walk(value)
			}
		}
	}
	walk(v)
	return said, asJSON(t, v)
}

func TestDesignTest_ReasonsUseTheNamesOnTheDrawing(t *testing.T) {
	ids, err := templates.IDs()
	if err != nil {
		t.Fatal(err)
	}
	named := 0
	for _, id := range ids {
		tpl, err := templates.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		for i := range tpl.Canvas.Nodes {
			tpl.Canvas.Nodes[i].Label = "Box " + string(rune('A'+i/26)) + string(rune('a'+i%26))
		}
		got := tested(t, memoryStore(t), tpl.Canvas, &tpl.Workload)
		said, rest := splitReasons(t, got)
		for _, text := range said {
			named += strings.Count(text, "Box ")
			for _, n := range tpl.Canvas.Nodes {
				if strings.Contains(text, n.ID) || strings.Contains(text, "\x00") {
					t.Errorf("%s: %q names %s by its ID and not as %q", id, text, n.ID, n.Label)
				}
			}
		}

		for i := range tpl.Canvas.Nodes {
			tpl.Canvas.Nodes[i].Label = "Box" // nobody's name
		}
		plain := tested(t, memoryStore(t), tpl.Canvas, &tpl.Workload)
		saidPlain, restPlain := splitReasons(t, plain)
		if rest != restPlain || len(said) != len(saidPlain) {
			t.Errorf("%s: the names change more than the sentences", id)
		}
		for _, text := range saidPlain {
			if strings.Contains(text, "Box") {
				t.Errorf("%s: %q uses a name that several components have", id, text)
			}
		}
	}
	if named == 0 {
		t.Fatal("no sentence names a component")
	}
}

// An ID may be an ordinary word, and only the ID is replaced.
func TestDesignTest_ANameNeverReplacesAnOrdinaryWord(t *testing.T) {
	design := func(from, fromLabel, to, toLabel string) core.CanvasDocument {
		return core.CanvasDocument{
			Nodes: []core.CanvasNode{service(from, fromLabel, core.NodeTypeCompute, "aws_lambda_function"), service(to, toLabel, core.NodeTypeManagedDatabase, "aws_dynamodb_table")},
			Edges: []core.CanvasEdge{{ID: "e", Type: core.EdgeTypeReadsWrites, From: from, To: to}},
		}
	}
	reason := func(c core.CanvasDocument) string {
		t.Helper()
		got := tested(t, memoryStore(t), c, workloadWith())
		if len(got.Connections) != 1 {
			t.Fatalf("connections = %+v", got.Connections)
		}
		return got.Connections[0].Reason + " / " + got.Connections[0].Network.Reason
	}
	plain := reason(design("n1", "", "n2", ""))
	if !strings.Contains(plain, "n1") || !strings.Contains(plain, "n2") {
		t.Fatalf("%q does not name both, so this test shows nothing", plain)
	}
	named := func(from, to string) string { return strings.NewReplacer("n1", from, "n2", to).Replace(plain) }
	for _, c := range []struct{ what, from, fromLabel, to, toLabel, want string }{
		{"IDs that are ordinary words", "the", "Web server", "not", "Orders", named("Web server", "Orders")},
		{"a name that holds the ID of another", "server", "Web", "fn", "The server", named("Web", "fn")},
		{"a caller whose name holds the ID of another", "fn", "The server", "server", "Web", named("fn", "Web")},
		{"an ID that starts with another", "db", "Web", "db-2", "Orders", named("Web", "Orders")},
		{"a caller whose ID starts with another", "db-2", "Orders", "db", "Web", named("Orders", "Web")},
	} {
		if got := reason(design(c.from, c.fromLabel, c.to, c.toLabel)); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.what, got, c.want)
		}
	}
}

// What the caller wrote itself, such as a journey's name, is left alone.
func TestDesignTest_NamesInADeclaredJourney(t *testing.T) {
	c := realCanvas()
	for i := range c.Nodes {
		c.Nodes[i].Label = "Box " + strings.ToUpper(c.Nodes[i].ID)
	}
	j := checkedJourney("j", "tcp", 443, "caller", "lb", "fn")
	j.Name = "From caller to fn"
	j.HopPorts = map[string]int{"fn": 443}
	got := tested(t, memoryStore(t), c, workloadWith(j))
	if len(got.Journeys) != 1 || len(got.Journeys[0].Hops) == 0 || got.Journeys[0].Hops[0].From != "caller" || got.Journeys[0].Hops[0].To != "lb" {
		t.Fatalf("journeys = %+v, want the IDs in every field that holds one", got.Journeys)
	}
	if reason := got.Journeys[0].BlockedReason; !strings.Contains(reason, "Box CALLER") {
		t.Errorf("the journey's reason %q does not name the caller", reason)
	}
	if source := got.Connections[0].Port.Provenance.Reason; source != `the journey "From caller to fn" uses it for this connection` {
		t.Errorf("the port's source is %q; a journey's own name is no component", source)
	}
}

// The permission check writes an ID in quotes.
func TestDesignTest_ANameInQuotes(t *testing.T) {
	tpl, err := templates.Load("simple-aws-network")
	if err != nil {
		t.Fatal(err)
	}
	for i := range tpl.Workload.Journeys {
		tpl.Workload.Journeys[i].IAMCheck = &core.JourneyIAMCheck{PrincipalID: "aws_instance.simple", Action: "rds-db:connect", ResourceARN: "arn:aws:rds-db:eu-west-1:111122223333:dbuser:x/y"}
	}
	label := ""
	for _, n := range tpl.Canvas.Nodes {
		if n.ID == "aws_instance.simple" {
			label = n.Label
		}
	}
	said, _ := splitReasons(t, tested(t, memoryStore(t), tpl.Canvas, &tpl.Workload))
	if text := strings.Join(said, "\n"); label == "" || !strings.Contains(text, `"`+label+`" is not an identity`) || strings.Contains(text, "aws_instance.simple") {
		t.Errorf("want the server's name %q in quotes: %s", label, text)
	}
}
