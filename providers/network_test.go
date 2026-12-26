package providers

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"preflight/core"
)

// networkFiles is a small folder everything is right about.
func networkFiles() map[string]string {
	const page = "{url: https://example.com/a, quote: Its words., checked: 2026-12-01}"
	rules := "rules:\n"
	for _, key := range core.NetworkRules {
		rules += "  " + key + ": " + page + "\n"
	}
	return map[string]string{
		regionsFile: "provider: acme\nsource: " + page + "\nzones: [" + page + "]\nnotes: {named: \"\"}\nregions:\n  - {id: eu-west-1, name: West, zones: abc, letters: named}\n",
		partsFile: "provider_name: Acme\nparts: {acme_net: network}\nsizes:\n  network: {largest: 16, smallest: 28, sources: [" + page + "]}\n" +
			"  subnet: {largest: 16, smallest: 28, sources: [" + page + "]}\n  kept_addresses: {number: 5, sources: [" + page + "]}\n" +
			"ranges:\n  refused: {cidrs: [127.0.0.0/8], sources: [" + page + "]}\n  avoided: {cidrs: [172.17.0.0/16], sources: [" + page + "]}\n",
		placesFile: "places:\n  - {service: acme_db, tier: data, zones: 2, zones_source: " + page + ", needed_source: " + page + "}\n",
		oneFile:    "in_one_network:\n  - {services: [acme_db], when: {kind: large}, source: " + page + "}\n  - {services: [acme_db, acme_job], source: " + page + "}\n",
		rulesFile:  rules,
	}
}

func inMemory(files map[string]string) fs.FS {
	out := fstest.MapFS{}
	for name, text := range files {
		out[name] = &fstest.MapFile{Data: []byte(text)}
	}
	return out
}

func TestLoadNetwork_ReadsAFolder(t *testing.T) {
	got, err := LoadNetwork(inMemory(networkFiles()))
	if err != nil {
		t.Fatal(err)
	}
	if got.Provider != "Acme" || got.NetworkSize != (core.RangeLimits{Largest: 16, Smallest: 28}) || got.KeptAddresses != 5 || got.Regions[0].Zones[2] != "eu-west-1c" {
		t.Errorf("read %+v", got.NetworkFacts)
	}
	if len(got.Refused) != 1 || got.Refused[0].String() != "127.0.0.0/8" || len(got.Avoided) != 1 {
		t.Errorf("read the ranges %v and %v", got.Refused, got.Avoided)
	}
	if p := got.Places[0]; !p.Needed || p.Zones != 2 || p.ZonesRule.Quote != "Its words." {
		t.Errorf("read the place %+v", p)
	}
	if one := got.InOneNetwork; len(one) != 3 || one[0].When["kind"] != "large" || one[2].Service != "acme_job" || one[2].Rule.Quote != "Its words." {
		t.Errorf("read %+v", one)
	}
	if want := len(core.NetworkRules) + 11; len(got.Citations) != want {
		t.Errorf("%d citations, want %d: every page has to be checked again some day", len(got.Citations), want)
	}
}

// What a page no longer says is not said to anybody, and it stays on the list of what to read again.
func TestLoadNetwork_LeavesOutWhatIsUnconfirmed(t *testing.T) {
	files := networkFiles()
	for _, name := range []string{partsFile, placesFile, oneFile, rulesFile} {
		files[name] = strings.ReplaceAll(files[name], "checked:", "unconfirmed: 2026-12-20, checked:")
	}
	got, err := LoadNetwork(inMemory(files))
	if err != nil {
		t.Fatal(err)
	}
	if p := got.Places[0]; p.Needed || p.Zones != 0 || p.ZonesRule.URL != "" || p.NeededRule.URL != "" || p.Tier != core.TierData || len(got.Rules)+len(got.Refused)+len(got.Avoided)+len(got.InOneNetwork) != 0 {
		t.Errorf("read %+v, %d rules, the ranges %v and %+v", p, len(got.Rules), got.Refused, got.InOneNetwork)
	}
	if want := len(core.NetworkRules) + 11; len(got.Citations) != want || got.Citations[want-1].Unconfirmed != "2026-12-20" {
		t.Errorf("%d citations, want %d with their marks", len(got.Citations), want)
	}
}

func TestLoadNetwork_RefusesWhatIsNotRight(t *testing.T) {
	for _, c := range []struct{ name, file, old, new, want string }{
		{"a region with no name", regionsFile, "name: West", `name: ""`, "needs a region's id"},
		{"letters nobody explains", regionsFile, "letters: named", "letters: guessed", "letters that notes explains"},
		{"a page over http", regionsFile, "https://", "http://", "a page over https"},
		{"no quote", partsFile, "quote: Its words.", `quote: ""`, "and its words"},
		{"no day", partsFile, "2026-12-01", "yesterday", "is not a day"},
		{"sizes the wrong way round", partsFile, "largest: 16, smallest: 28", "largest: 28, smallest: 16", "largest first"},
		{"a refused range nobody can read", partsFile, "127.0.0.0/8", "127.0.0.1/8", "is no IPv4 range"},
		{"no provider name", partsFile, "provider_name: Acme\n", "", "provider_name is missing"},
		{"a tier nobody knows", placesFile, "tier: data", "tier: cellar", "needs a service, a tier"},
		{"a number of zones without a page", placesFile, "zones_source", "needed_by", "needed_by"},
		{"a page about no service", oneFile, "[acme_db, acme_job]", "[]", "a page about no service"},
		{"a service twice", oneFile, "[acme_db, acme_job]", "[acme_job, acme_job]", `"acme_job" is here already`},
		{"a service with no page", oneFile, "https://", "", "a page over https"},
		{"a rule nothing asks for", rulesFile, "network_size:", "colour:", `nothing asks for "colour"`},
		{"a rule that is missing", rulesFile, "network_size:", "colour:", `"network_size" is missing`},
	} {
		t.Run(c.name, func(t *testing.T) {
			files := networkFiles()
			files[c.file] = strings.Replace(files[c.file], c.old, c.new, 1)
			if _, err := LoadNetwork(inMemory(files)); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want %q", err, c.want)
			}
		})
	}
}
