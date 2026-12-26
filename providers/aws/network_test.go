package aws

import (
	"slices"
	"testing"
)

// A service with a wrong id here would be looked for in vain, and nobody would see it.
func TestLoadNetwork_NamesOnlyServicesOfTheDirectory(t *testing.T) {
	facts, err := LoadNetwork()
	if err != nil {
		t.Fatal(err)
	}
	services, err := LoadServices()
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, s := range services.Services {
		known[s.ID] = true
	}
	var named []string
	for _, p := range facts.Places {
		named = append(named, p.Service)
	}
	for _, r := range facts.InOneNetwork {
		named = append(named, r.Service)
	}
	for _, id := range slices.Compact(slices.Sorted(slices.Values(named))) {
		if !known[id] {
			t.Errorf("no service is called %q", id)
		}
	}
}
