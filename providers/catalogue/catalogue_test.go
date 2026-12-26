package catalogue_test

import (
	"testing"

	"preflight/core"
	"preflight/providers/catalogue"
)

// One catalogue holds both clouds, so a design is never judged with half of it.
func TestLoad_HoldsEveryCloud(t *testing.T) {
	cat, err := catalogue.Load()
	if err != nil {
		t.Fatal(err)
	}
	clouds := map[string]int{}
	for _, id := range cat.IDs() {
		s, _ := cat.Service(id)
		clouds[s.Provider]++
	}
	if clouds["aws"] == 0 || clouds["azure"] == 0 {
		t.Errorf("services per cloud = %v, want some of each", clouds)
	}
}

// Every record is about one cloud. "Your own code" or "any web address" on its pages says nothing about a service of the
// other cloud, so no arrow between the two is ever called possible, undocumented or refused.
func TestLoad_NothingIsSaidAboutTwoClouds(t *testing.T) {
	cat, err := catalogue.Load()
	if err != nil {
		t.Fatal(err)
	}
	asked := 0
	for _, from := range cat.IDs() {
		for _, to := range cat.IDs() {
			a, _ := cat.Service(from)
			b, _ := cat.Service(to)
			if a.Provider == b.Provider {
				continue
			}
			for _, edge := range []core.EdgeType{core.EdgeTypeRoutesTo, core.EdgeTypeAuthenticatesVia, core.EdgeTypeReplicatesTo} {
				for _, purpose := range append([]string{""}, core.ConnectionUses()...) {
					asked++
					got := core.CheckConnection(cat, core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: from}, Target: core.ConnectionEnd{ServiceID: to}, Edge: edge, Purpose: purpose})
					if got.Verdict != core.ConnectionNotAssessable && got.Verdict != core.ConnectionNotTraffic {
						t.Errorf("%s -> %s %s %s: got %s: %s", from, to, edge, purpose, got.Verdict, got.Reason)
					}
				}
			}
		}
	}
	if asked == 0 {
		t.Error("no pair has its ends in two clouds, so this test checks nothing")
	}
}
