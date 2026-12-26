package server

import (
	"testing"

	"preflight/core"
)

// UseServices makes the server answer with a changed catalogue for the rest of the test. A test uses it when its answer must rest on
// the network and not on which services somebody has reviewed. Such a test must not run in parallel with others.
func UseServices(t testing.TB, change func(core.ServiceCatalogue) core.ServiceCatalogue) {
	t.Helper()
	before := serviceCatalogue
	cat, err := before()
	if err != nil {
		t.Fatal(err)
	}
	cat = change(cat)
	serviceCatalogue = func() (core.ServiceCatalogue, error) { return cat, nil }
	t.Cleanup(func() { serviceCatalogue = before })
}
