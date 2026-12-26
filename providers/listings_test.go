package providers

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// What the example's directory says about services that are ending, in the words people read.
func TestListings_SayWhatTheProviderSays(t *testing.T) {
	data, err := LoadServices(readmeExample(t))
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]Availability{
		"example_firewall": {EndedOn: "2025-11-30", Summary: "Example ended this service on November 30, 2025.", Note: "Example Firewall Rules is another service and goes on."},
		"example_worker":   {Summary: "Example ends this service on June 30, 2027."},
		"example_cluster":  {Summary: "Example takes no new customers for this service."},
		"example_server":   {Summary: "Example ends this service in the autumn of 2027.", Note: "One page says September 30, 2027, another says October 7, 2027."},
	} {
		got := data.Listings[id].Availability
		if got == nil || got.EndedOn != want.EndedOn || got.Summary != want.Summary || got.Note != want.Note || len(got.Sources) == 0 || got.Sources[0].Quote == "" {
			t.Errorf("%s: got %+v, want %+v", id, got, want)
		}
	}
	if l := data.Listings["example_store"]; l.Availability != nil || len(l.AlsoCalled) != 1 || l.AlsoCalled[0] != "object storage" {
		t.Errorf("example_store: %+v", l)
	} else if !slices.Equal(l.SearchedAs, []string{"bucket"}) {
		t.Errorf("the words people search with: %q", l.SearchedAs)
	}
	cited := 0
	for _, c := range data.Citations {
		if c.File == directoryName {
			cited++
		}
	}
	if cited != 5 {
		t.Errorf("%d quotes of the directory are checked against their pages, want 5", cited)
	}
}

// Nobody is told that a service ends when the page no longer says so. The rest of the directory stays.
func TestListings_WordsThatAreGoneSayNothing(t *testing.T) {
	files := readmeExample(t)
	const quote = `quote: "Example Worker will no longer be available after June 30, 2027."`
	text := string(files[directoryName].Data)
	if !strings.Contains(text, quote) {
		t.Fatal("the example has another quote")
	}
	files[directoryName] = &fstest.MapFile{Data: []byte(strings.Replace(text, quote, quote+", unconfirmed: 2026-02-01", 1))}
	data, err := LoadServices(files)
	if err != nil {
		t.Fatal(err)
	}
	if a := data.Listings["example_worker"].Availability; a != nil {
		t.Errorf("got %+v", a)
	}
	if data.Listings["example_firewall"].Availability == nil {
		t.Error("another service lost its own words")
	}
}

// Which services the cloud runs outside the design's network, with the page. Every other service says nothing.
func TestListings_SayWhatLiesOutsideTheNetwork(t *testing.T) {
	const quote = `quote: Example Store is not part of any network of yours.`
	files := readmeExample(t)
	data, err := LoadServices(files)
	if err != nil {
		t.Fatal(err)
	}
	for id, l := range data.Listings {
		if outside := len(l.OutsideNetwork) > 0; outside != (id == "example_store") {
			t.Errorf("%s: %+v", id, l.OutsideNetwork)
		}
	}
	text := string(files[addressesName].Data)
	if !strings.Contains(text, quote) {
		t.Fatal("the example has another quote")
	}
	files[addressesName] = &fstest.MapFile{Data: []byte(strings.Replace(text, quote, quote+", unconfirmed: 2026-02-01", 1))}
	if data, err = LoadServices(files); err != nil {
		t.Fatal(err)
	}
	if l := data.Listings["example_store"]; l.OutsideNetwork != nil {
		t.Errorf("the words are gone, but it still says %+v", l.OutsideNetwork)
	}
}
