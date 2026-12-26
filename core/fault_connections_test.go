package core

import (
	"strings"
	"testing"
)

func (d *drawing) zone(id, zone string) *drawing {
	d.attrs("net_" + id)["availability_zone"] = zone
	for _, whole := range []string{"vpc", "sg_" + id} {
		d.attrs(whole)[ZoneSpreadAttr] = ZoneSpreadRegional
	}
	return d
}

// What stops and what goes on is known for every drawn connection, also when nobody described any traffic.
func TestConnectionsUnderFault(t *testing.T) {
	shop := func() *drawing {
		return newDrawing().part("app", "fn").part("db", "db", "engine", "alpha").part("spare", "db", "engine", "alpha").part("closed", "db", "engine", "beta").part("page", "site").only("page", 8080).
			shut("closed").zone("app", "z1").zone("db", "z1").zone("spare", "z2").zone("closed", "z2").zone("page", "z2").
			arrow("app>db", "app>spare", "app>closed", "app>page")
	}
	const goesOn, stops, before, unknown = BaselineFlowsBeforeAndAfter, BaselineBrokenByFault, BaselineAlreadyBlocked, BaselineNotAssessable
	for _, c := range []struct {
		name   string
		faults []Fault
		want   map[string]JourneyBaselineStatus
		says   string // about app -> db
	}{
		{"nothing", nil, map[string]JourneyBaselineStatus{"db": goesOn, "spare": goesOn, "closed": before, "page": unknown}, ""},
		{"the database", []Fault{{Type: "node_loss", Target: "db"}}, map[string]JourneyBaselineStatus{"db": stops, "spare": goesOn, "closed": before, "page": unknown}, "it is lost in this fault"},
		{"the other zone", []Fault{{Type: "zone_loss", Target: "z2"}}, map[string]JourneyBaselineStatus{"db": goesOn, "spare": stops, "closed": before, "page": unknown}, ""},
		{"the caller's zone", []Fault{{Type: "zone_loss", Target: "z1"}}, map[string]JourneyBaselineStatus{"db": stops, "spare": stops, "closed": before, "page": unknown}, "is lost in this fault"},
	} {
		got := ConnectionsUnderFault(shop().ir, inventedCatalogue(), Workload{}, c.faults)
		if len(got) != 4 {
			t.Fatalf("%s: %d connections, want 4", c.name, len(got))
		}
		for _, r := range got {
			if r.Status != c.want[r.To] || (r.Status == goesOn) != (r.Reason == "") || r.EdgeID == "" || r.Provenance.Kind != KindDerived {
				t.Errorf("%s: %+v, want %s", c.name, r, c.want[r.To])
			}
			if r.To == "db" && !strings.Contains(r.Reason, c.says) {
				t.Errorf("%s: %q, want %q in it", c.name, r.Reason, c.says)
			}
		}
	}
	if got := ConnectionsUnderFault(shop().ir, inventedCatalogue(), Workload{}, []Fault{{Type: "node_loss", Target: "gone"}}); got == nil || len(got) != 0 {
		t.Errorf("a fault that cannot be applied says nothing about connections: %+v", got)
	}
}

// A connection that had no answer before the fault is told apart in the words of the test, not in others.
func TestConnectionsUnderFault_SaysWhatIsMissingAsTheTestDoes(t *testing.T) {
	d := newDrawing().part("app", "fn").part("page", "site").only("page", 8080).arrow("app>page")
	gap := CheckDesign(d.ir, inventedCatalogue(), Workload{}).Connections[0].Gap
	got := ConnectionsUnderFault(d.ir, inventedCatalogue(), Workload{}, nil)
	if gap == nil || len(got) != 1 || got[0].Reason != gap.Reason {
		t.Errorf("got %+v, want the reason of %+v", got, gap)
	}
}

// A subnet nobody gave a zone may be in the lost one, so what depends on it is not known.
func TestConnectionsUnderFault_AZoneNobodyStated(t *testing.T) {
	d := newDrawing().part("app", "fn").part("db", "db", "engine", "alpha").part("far", "db", "engine", "alpha").zone("app", "z1").zone("far", "z2").arrow("app>db")
	got := ConnectionsUnderFault(d.ir, inventedCatalogue(), Workload{}, []Fault{{Type: "zone_loss", Target: "z2"}})
	if len(got) != 1 || got[0].Status != BaselineNotAssessable || !strings.Contains(got[0].Reason, "may or may not be in the lost zone") {
		t.Errorf("got %+v", got)
	}
}
