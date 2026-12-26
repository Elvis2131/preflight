package core

import (
	"slices"
	"strings"
	"testing"
)

// Traffic does not continue past a connection nobody documents or the provider does not support. The structural answer
// follows the drawn arrows, so it must not call such a design unaffected, or a store behind such an arrow connected.
func TestSimulate_AConnectionThatStopsTraffic(t *testing.T) {
	arrows := func(kind string, more ...Edge) *IR {
		ir := drawnDesign(append([]Edge{drawnArrow("in", EdgeTypeRoutesTo, "entry", "api"), drawnArrow("save", EdgeTypeReadsWrites, "api", "orders")}, more...)...)
		for i := range ir.Nodes {
			if ir.Nodes[i].ID == "entry" {
				ir.Nodes[i].Service.Settings[0].Value = kind
			}
		}
		return ir
	}
	copyOut := drawnArrow("copy", EdgeTypeReadsWrites, "orders", "table") // nobody documents it
	viaAPI := drawnArrow("direct", EdgeTypeReadsWrites, "api", "table")
	const unknown = "not_assessable"
	for name, c := range map[string]struct {
		ir      *IR
		lost    []string
		verdict string // a value, or unknown
		says    []string
		pairs   map[string]JourneyStatus
	}{
		"refused at the way in":       {arrows("raw"), nil, unknown, []string{"from entry to api", "with or without the fault"}, map[string]JourneyStatus{"orders": JourneyNotAssessable, "table": JourneyNeverConnected}},
		"refused, and the store lost": {arrows("raw"), []string{"orders"}, unknown, []string{"from entry to api"}, map[string]JourneyStatus{"orders": JourneyNotAssessable}},
		"a warning further on":        {arrows("web", copyOut), nil, unknown, []string{"from orders to table", "no documented way"}, map[string]JourneyStatus{"orders": JourneySurvives, "table": JourneyNotAssessable}},
		"what was carried is lost":    {arrows("web", copyOut), []string{"orders"}, VerdictTotalOutage, nil, map[string]JourneyStatus{"orders": JourneyLost, "table": JourneyNotAssessable}},
		"the way to it is lost":       {arrows("web", copyOut), []string{"api"}, VerdictTotalOutage, nil, map[string]JourneyStatus{"orders": JourneyLost}},
		"two of them":                 {arrows("raw", drawnArrow("too", EdgeTypeRoutesTo, "entry", "mystery"), drawnArrow("on", EdgeTypeReadsWrites, "mystery", "orders"), copyOut), nil, unknown, []string{"from entry to api (and 1 more like it)"}, nil},
		"another way there":           {arrows("web", copyOut, viaAPI), nil, VerdictUnaffected, nil, map[string]JourneyStatus{"orders": JourneySurvives, "table": JourneySurvives}},
		"the other way is lost":       {arrows("web", copyOut, viaAPI), []string{"orders"}, VerdictDegraded, nil, map[string]JourneyStatus{"orders": JourneyLost, "table": JourneySurvives}},
		"nothing is wrong":            {arrows("web"), nil, VerdictUnaffected, nil, map[string]JourneyStatus{"orders": JourneySurvives, "table": JourneyNeverConnected}},
	} {
		t.Run(name, func(t *testing.T) {
			var faults []Fault
			for _, id := range c.lost {
				faults = append(faults, Fault{Type: "node_loss", Target: id})
			}
			got := Simulate(c.ir, inventedCatalogue(), Workload{}, faults, NewProvenance(KindDerived, "test"))
			if c.verdict == unknown && got.Verdict.State != AssessmentStateNotAssessable || c.verdict != unknown && got.Verdict.Value != c.verdict {
				t.Errorf("the verdict is %+v, want %s", got.Verdict, c.verdict)
			}
			for _, says := range c.says {
				if !strings.Contains(got.Verdict.Reason, says) {
					t.Errorf("%q does not say %q", got.Verdict.Reason, says)
				}
			}
			for store, want := range c.pairs {
				i := slices.IndexFunc(got.Journeys, func(j Journey) bool { return j.Target == store })
				if i < 0 || got.Journeys[i].Status != want || got.Journeys[i].Survives != (want == JourneySurvives) {
					t.Errorf("%s: %+v, want %s", store, got.Journeys, want)
				}
			}
			if slices.Contains(got.SeveredPaths, "table") || slices.Contains(got.Cascade, "table") {
				t.Errorf("a store that never got its traffic cannot lose it: severed %v, cascade %v", got.SeveredPaths, got.Cascade)
			}
		})
	}
}

// A connection nobody could check is not one that stops traffic, and says so on its own line.
func TestSimulate_AnUncheckedConnectionDoesNotStopTraffic(t *testing.T) {
	ir := drawnDesign(drawnArrow("in", EdgeTypeRoutesTo, "entry", "mystery"), drawnArrow("save", EdgeTypeReadsWrites, "mystery", "table"))
	if got := Simulate(ir, inventedCatalogue(), Workload{}, nil, NewProvenance(KindDerived, "test")); got.Verdict.Value != VerdictUnaffected {
		t.Errorf("%+v", got.Verdict)
	}
}
