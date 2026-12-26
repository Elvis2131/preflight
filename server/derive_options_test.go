package server

import (
	"testing"

	"preflight/core"
)

// These need several documented ways between one pair of services, so they bring a small catalogue of their own.
func offered(t *testing.T, connections []core.DocumentedConnection, settings ...core.ServiceSetting) []ConnectionOption {
	t.Helper()
	evidence := []core.ConnectionEvidence{{URL: "https://example.com/a", Quote: "It does.", Checked: "2026-12-25"}}
	for i := range connections {
		connections[i].Summary, connections[i].Evidence, connections[i].Sender = "It does "+connections[i].Mechanism+".", evidence, core.SenderService
		connections[i].To, connections[i].Opener = []core.ServiceRef{{ID: "b"}}, core.OpenerSource
	}
	record := func(id string) *core.ServiceRecord { return &core.ServiceRecord{ID: id} }
	a, b := record("a"), record("b")
	a.Connections, a.Settings = connections, settings
	cat := core.NewServiceCatalogue([]core.CatalogueService{{ID: "a", Name: "A", Provider: "test", Record: a}, {ID: "b", Name: "B", Provider: "test", Record: b}})
	service := func(id string) core.Node { return core.Node{ID: id, Service: &core.NodeService{ID: id}} }
	options, note := arrowChecks{catalogue: cat, answered: map[string]core.ConnectionCheck{}}.options(service("a"), service("b"))
	if note != "" {
		t.Errorf("something is documented, yet the note says %q", note)
	}
	return options
}

func purposes(p ...core.ConnectionPurpose) []string {
	out := make([]string, len(p))
	for i := range p {
		out[i] = string(p[i])
	}
	return out
}

// An arrow with a meaning of its own goes first only when it leaves nothing documented out.
func TestOptions_AnArrowThatSaysOnlyAPartIsNotOfferedFirst(t *testing.T) {
	signIn := core.DocumentedConnection{Mechanism: "asks_who_is_calling", Purposes: purposes(core.PurposeRequest), SignsIn: true}
	call := core.DocumentedConnection{Mechanism: "calls", Purposes: purposes(core.PurposeRequest)}
	copies := core.DocumentedConnection{Mechanism: "copies", Purposes: purposes(core.PurposeReplication)}
	delivers := core.DocumentedConnection{Mechanism: "delivers", Purposes: purposes(core.PurposeLogOrExport, core.PurposeReplication)}
	for name, c := range map[string]struct {
		documented []core.DocumentedConnection
		first      core.EdgeType
	}{
		"an API that calls a function, or asks it who is calling": {[]core.DocumentedConnection{signIn, call}, core.EdgeTypeRoutesTo},
		"signing in alone":                   {[]core.DocumentedConnection{signIn}, core.EdgeTypeAuthenticatesVia},
		"a delivery that can also be a copy": {[]core.DocumentedConnection{delivers}, core.EdgeTypeRoutesTo},
		"a copy and requests":                {[]core.DocumentedConnection{copies, call}, core.EdgeTypeRoutesTo},
		"a copy alone":                       {[]core.DocumentedConnection{copies}, core.EdgeTypeReplicatesTo},
	} {
		options := offered(t, c.documented)
		if got := options[0]; got.EdgeType != c.first || got.Purpose != "" || !got.Recommended {
			t.Errorf("%s: first option %s %q, want %s", name, got.EdgeType, got.Purpose, c.first)
		}
		if len(options) != 16 {
			t.Errorf("%s: %d options, want 16", name, len(options))
		}
	}
}

// Two databases copy to each other whatever their engine is. That one engine can also query the other does not make a
// request the likely meaning while the engine is open.
func TestOptions_ACopyStaysFirstWhileOtherUsesDependOnAnOpenSetting(t *testing.T) {
	engine := core.ServiceSetting{Key: "engine", Label: "engine", Values: []core.SettingValue{{Value: "x", Label: "X"}, {Value: "y", Label: "Y"}}}
	got := offered(t, []core.DocumentedConnection{
		{Mechanism: "copies", Purposes: purposes(core.PurposeReplication)},
		{Mechanism: "queries", Purposes: purposes(core.PurposeRequest), When: core.SettingMatch{"engine": {"x"}}},
	}, engine)[0]
	if got.EdgeType != core.EdgeTypeReplicatesTo {
		t.Errorf("first option %s %q, want replicates_to", got.EdgeType, got.Purpose)
	}
}

func TestOptions_AdministrationIsRecommendedOnlyWhenNothingElseIsDocumented(t *testing.T) {
	recommended := func(p ...core.ConnectionPurpose) bool {
		for _, o := range offered(t, []core.DocumentedConnection{{Mechanism: "calls", Purposes: purposes(p...)}}) {
			if o.EdgeType == core.EdgeTypeRoutesTo && o.Purpose == core.PurposeAdministration {
				return o.Recommended
			}
		}
		t.Fatal("not offered")
		return false
	}
	if recommended(core.PurposeAdministration, core.PurposeRequest) {
		t.Error("administration is recommended next to requests")
	}
	if !recommended(core.PurposeAdministration) {
		t.Error("the only documented purpose is not recommended")
	}
}

func TestOptions_SayWhatHasToBeConfigured(t *testing.T) {
	need := "The caller needs permission."
	if got := offered(t, []core.DocumentedConnection{{Mechanism: "calls", Purposes: purposes(core.PurposeRequest), Conditions: []string{need}}})[0]; len(got.Conditions) != 1 || got.Conditions[0] != need {
		t.Errorf("conditions = %v, want %q", got.Conditions, need)
	}
}
