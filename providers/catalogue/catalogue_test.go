package catalogue_test

import (
	"testing"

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
