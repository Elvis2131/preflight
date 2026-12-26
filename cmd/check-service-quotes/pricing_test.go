package main

import (
	"os"
	"path/filepath"
	"testing"

	"preflight/pricing"
	"preflight/providers"
)

// A page that no longer says a part is free marks that entry, in its own file, and the part is not free from then on.
func TestDowngrade_APartThatIsNoLongerFree(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, filepath.FromSlash(pricingFacts))
	facts, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(pricingFacts)))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, facts, 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := pricing.ParseNoCharge(facts)
	if err != nil {
		t.Fatal(err)
	}
	gone := before[0]
	r := report{gone: []finding{{Citation: providers.Citation{File: pricingFacts, URL: gone.URL, Quote: gone.Quote}}}, read: []string{gone.URL}}
	if changed, err := r.downgrade(root, today); err != nil || len(changed) != 1 || changed[0] != path {
		t.Fatalf("changed %v, %v", changed, err)
	}
	marked, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	after, err := pricing.ParseNoCharge(marked)
	if err != nil {
		t.Fatal(err)
	}
	if after[0].Unconfirmed != today || after[1].Unconfirmed != "" {
		t.Errorf("marks: %q and %q, want only the first", after[0].Unconfirmed, after[1].Unconfirmed)
	}
	if free := (pricing.Snapshot{}).Table(after).NoCharge; len(free) == 0 || free[gone.Covers[0]].URL != "" {
		t.Errorf("%s is still free: %v", gone.Covers[0], free)
	}
}
