package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"preflight/providers"
)

// The pages about the network are read again like the others, and what has gone from one is marked in its own folder.
func TestDowngrade_AQuoteAboutTheNetwork(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	folder := filepath.Join(root, "providers/aws/network")
	if err := os.CopyFS(folder, os.DirFS("../../providers/aws/network")); err != nil {
		t.Fatal(err)
	}
	before, err := providers.LoadNetwork(os.DirFS(folder))
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(before.Citations, func(c providers.Citation) bool { return c.Fact == "gateway_place" })
	gone := before.Citations[i]
	gone.File = "aws/" + gone.File
	files, err := report{gone: []finding{{Citation: gone}}, read: []string{gone.URL}}.downgrade(root, today)
	if err != nil || len(files) != 1 || files[0] != filepath.Join(folder, "rules.yaml") {
		t.Fatalf("marked %v: %v", files, err)
	}
	after, err := providers.LoadNetwork(os.DirFS(folder))
	if err != nil {
		t.Fatal(err)
	}
	if _, there := after.Rules["gateway_place"]; there || len(after.Rules) != len(before.Rules)-1 || after.Citations[i].Unconfirmed != today {
		t.Errorf("%d of %d rules are left, and the citation says %+v", len(after.Rules), len(before.Rules), after.Citations[i])
	}
}
