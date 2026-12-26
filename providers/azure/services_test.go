package azure

import (
	"testing"

	"preflight/core"
)

// Every mapped resource has an identity, and none is reviewed yet: any question about two of them is "could not
// check", never a warning.
func TestServiceDirectory_CoversTheMappings(t *testing.T) {
	data, err := LoadServices()
	if err != nil {
		t.Fatal(err)
	}
	registry, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cat := core.NewServiceCatalogue(data.Services)
	for from := range registry {
		if _, ok := cat.Service(from); !ok {
			t.Errorf("%s is mapped but not in services/_directory.yaml", from)
		}
		for to := range registry {
			got := core.CheckConnection(cat, core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: from}, Target: core.ConnectionEnd{ServiceID: to}, Edge: core.EdgeTypeRoutesTo})
			if got.Verdict != core.ConnectionNotAssessable && got.Verdict != core.ConnectionNotTraffic {
				t.Errorf("%s -> %s: %s: %s", from, to, got.Verdict, got.Reason)
			}
		}
	}
}
