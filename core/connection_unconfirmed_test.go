package core

import (
	"reflect"
	"strings"
	"testing"
)

// A question that nobody can answer at the moment gets exactly that answer, whatever else is documented, and no other
// question notices.
func TestCheckConnection_UnconfirmedAnswer(t *testing.T) {
	const changed = "The page has changed."
	alpha := SettingMatch{"engine": {"alpha"}}
	var services []CatalogueService
	full := inventedCatalogue()
	for _, id := range full.IDs() {
		s, _ := full.Service(id)
		switch id {
		case "db":
			s.Unconfirmed = []UnconfirmedAnswer{{To: "fn", When: alpha, Purposes: []string{"", useRequest}, Reason: changed}}
		case "guard":
			s.Unconfirmed = []UnconfirmedAnswer{{To: "lb", ToWhen: SettingMatch{"kind": {"web"}}, Purposes: []string{useRequest}, Reason: changed}}
		case "lb":
			s.Unconfirmed = []UnconfirmedAnswer{{To: "people", SignIn: true, Purposes: []string{""}, Reason: changed}}
		case "fn":
			s.Unconfirmed = []UnconfirmedAnswer{{To: "db", ByResource: true, Purposes: []string{useRequest}, Reason: changed}}
		}
		services = append(services, s)
	}
	cat := NewServiceCatalogue(services)

	for name, c := range map[string]struct {
		q       ConnectionQuestion
		unknown bool
	}{
		"this very question":         {ask("db", "fn").from("engine", "alpha").purpose(useRequest), true},
		"no purpose stated":          {ask("db", "fn").from("engine", "alpha"), true},
		"another purpose":            {ask("db", "fn").from("engine", "alpha").purpose(useEvent), false},
		"another setting":            {ask("db", "fn").from("engine", "gamma"), false},
		"another service":            {ask("db", "lb").from("engine", "alpha"), false},
		"the other way":              {ask("fn", "db").to("engine", "alpha"), false},
		"the settings of the target": {ask("guard", "lb").to("kind", "web").purpose(useRequest), true},
		"another setting there":      {ask("guard", "lb").to("kind", "raw").purpose(useRequest), false},
		"signing in":                 {ask("lb", "people").from("kind", "web").edge(EdgeTypeAuthenticatesVia), true},
		"the same two, not sign-in":  {ask("lb", "people").from("kind", "web"), false},
		"a resource states it":       {byResource(ask("fn", "db").to("engine", "alpha").purpose(useRequest)), true},
		"nobody has such a resource": {ask("fn", "db").to("engine", "alpha").purpose(useRequest), false},
		"a resource for another one": {byResource(ask("db", "fn").from("engine", "alpha").purpose(useRequest)), false},
	} {
		got, before := CheckConnection(cat, c.q), CheckConnection(full, c.q)
		if !c.unknown {
			if !reflect.DeepEqual(got, before) {
				t.Errorf("%s: was %s and is %s: %s", name, before.Verdict, got.Verdict, got.Reason)
			}
			continue
		}
		if before.Verdict == ConnectionNotAssessable {
			t.Errorf("%s: could not be checked before either, so this shows nothing", name)
		}
		if got.Verdict != ConnectionNotAssessable || got.Reason != changed || len(got.Ways)+len(got.Evidence)+len(got.Ports) != 0 {
			t.Errorf("%s: got %+v", name, got)
		}
	}

	// A design that leaves the setting open hears which choice cannot be checked.
	if got := CheckConnection(cat, ask("db", "fn").purpose(useRequest)); got.Verdict != ConnectionNotAssessable || !strings.Contains(got.Reason, "Could not check with: Alpha") {
		t.Errorf("setting left open: got %s: %s", got.Verdict, got.Reason)
	}
}
