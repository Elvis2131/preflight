package core

import (
	"slices"
	"strings"
	"testing"
)

// unplaced takes a component out of its subnet.
func (d *drawing) unplaced(id string) *drawing {
	d.ir.Edges = slices.DeleteFunc(d.ir.Edges, func(e Edge) bool { return e.Type == EdgeTypeContainedIn && e.From == id })
	return d
}

func (d *drawing) attrs(id string) map[string]any {
	n, _ := findNode(d.ir, id)
	return n.RawAttributes
}

// Every connection without an answer says what is missing, so that a person can be offered exactly that.
func TestCheckDesign_SaysWhatIsMissingForAnAnswer(t *testing.T) {
	unmodelled := newDrawing().part("app", "fn").part("db", "db", "engine", "alpha").arrow("app>db")
	unmodelled.attrs("db")["capability_level"] = string(CapabilityConnectivity)
	outside := newDrawing().part("app", "fn").part("db", "db", "engine", "alpha").arrow("app>db")
	outside.attrs("vpc")["cidr_block"] = "10.9.0.0/16"
	throughGateway := newDrawing().part("app", "fn")
	throughGateway.node("hub", NodeTypeNetworkBoundary, map[string]any{}).Service = &NodeService{ID: "net"}
	throughGateway.arrow("app>hub")
	goesOn := newDrawing().part("app", "fn").part("table", "store")
	goesOn.node("hub", NodeTypeNetworkBoundary, map[string]any{}).Service = &NodeService{ID: "net"}
	goesOn.arrow("app>hub", "hub>table")

	for _, c := range []struct {
		name     string
		design   *drawing
		from, to string
		kind     GapKind
		about    []string
		says     string
	}{
		{"no port", newDrawing().part("app", "fn").part("page", "site").only("page", 8080).arrow("app>page"), "app", "page", GapPort, []string{"page"}, "no default port is documented for page"},
		{"a setting that decides the port", newDrawing().part("app", "fn").part("db", "db").only("db", 8080).arrow("app>db"), "app", "db", GapSetting, []string{"db"}, "Say which database engine db runs"},
		{"one end in no subnet", newDrawing().part("app", "fn").part("db", "db", "engine", "alpha").unplaced("app").arrow("app>db"), "app", "db", GapPlace, []string{"app"}, "app is in no subnet"},
		{"both ends in no subnet", newDrawing().part("app", "fn").part("db", "db", "engine", "alpha").unplaced("app").unplaced("db").arrow("app>db"), "app", "db", GapPlace,
			[]string{"app", "db"}, "app and db are in no subnet"},
		{"traffic nobody modelled", unmodelled, "app", "db", GapPreflight, []string{"db"}, "Preflight can't follow traffic to or from db yet"},
		{"a service at an address nobody reviewed", newDrawing().part("app", "fn").part("table", "store").arrow("app>table"), "app", "table", GapPreflight, []string{"table"}, "Preflight can't follow traffic to or from table yet"},
		{"a service nobody reviewed", newDrawing().part("new", "bare").part("page", "site").arrow("new>page"), "new", "page", GapPreflight, []string{"new", "page"}, "has not reviewed what Bare"},
		{"a range outside its VPC", outside, "app", "db", GapDesign, []string{"net_app"}, "is outside the range of vpc"},
		{"a part of the network", throughGateway, "app", "hub", GapPreflight, []string{"hub"}, "gateways and other parts of the network"},
		{"a part of the network traffic goes on from", goesOn, "app", "hub", GapPreflight, []string{"hub"}, "gateways and other parts of the network"},
		{"an end the design does not have", newDrawing().part("app", "fn").arrow("app>gone"), "app", "gone", GapDesign, []string{"app", "gone"}, "gone"},
	} {
		got := c.design.check().between(t, c.from, c.to)
		if got.Gap == nil {
			t.Errorf("%s: %s with no gap: %s", c.name, got.Status, got.Reason)
			continue
		}
		if got.Gap.Kind != c.kind || !slices.Equal(got.Gap.About, c.about) || !strings.Contains(got.Gap.Reason, c.says) {
			t.Errorf("%s: %+v\nwant %s about %v, saying %q", c.name, *got.Gap, c.kind, c.about, c.says)
		}
	}
}

func TestCheckDesign_AnAnswerHasNoGap(t *testing.T) {
	for _, c := range everyKind().check().Connections {
		if undecided := c.Status == HopNetworkNotChecked || c.Status == HopCouldNotCheck; undecided != (c.Gap != nil) {
			t.Errorf("%s -> %s is %s and has the gap %+v", c.From, c.To, c.Status, c.Gap)
		}
	}
}

// A person who is asked for a port is offered the likely ones, and nothing is checked with them.
func TestCheckDesign_OffersPorts(t *testing.T) {
	numbers := func(c CheckedConnection) (out []int) {
		for _, s := range c.Port.Suggestions {
			if s.Provenance.Kind == "" || s.Provenance.Reason == "" {
				t.Errorf("port %d says nothing about where it comes from", s.Number)
			}
			out = append(out, s.Number)
		}
		return out
	}
	site := func() *drawing { return newDrawing().part("app", "fn").part("page", "site").arrow("app>page") }
	other := journeyOver("a", "tcp", 9001, "x", "page")
	another := journeyOver("b", "tcp", 9002, "y", "page")
	aHundred := func(d *drawing) *drawing {
		d.only("page", 8000).attrs("sg_page")["security_group_rules"].([]map[string]any)[1]["to_port"] = 8100
		return d
	}
	example := newDrawing().part("app", "lb", "kind", "raw").part("page", "mailer", "kind", "web").arrow("app>page")
	for _, c := range []struct {
		name     string
		design   *drawing
		journeys []DeclaredJourney
		want     []int
	}{
		{"the provider's own example has one", aHundred(example), nil, []int{90}},
		{"the rules let one through", site().only("page", 8080), nil, []int{8080}},
		{"the rules let a hundred through", aHundred(site()), nil, nil},
		{"other traffic uses two", aHundred(site()).part("x", "fn").part("y", "fn").arrow("x>page", "y>page"), []DeclaredJourney{other, another}, []int{9001, 9002}},
	} {
		got := c.design.check(c.journeys...).between(t, "app", "page")
		if got.Port == nil || got.Port.Source != PortUnknown {
			t.Fatalf("%s: the port should be asked for: %+v", c.name, got)
		}
		if n := numbers(got); !slices.Equal(n, c.want) {
			t.Errorf("%s: offers %v, want %v", c.name, n, c.want)
		}
	}
}
