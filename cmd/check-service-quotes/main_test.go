package main

import (
	"slices"
	"testing"
)

func TestOnPage(t *testing.T) {
	page := "<p>Lambda <a href=\"x\">polls</a>\n   the queue &amp; invokes<!-- not --> your function.</p>"
	if !onPage(page, "Lambda polls the queue & invokes your function.") {
		t.Error("tags, entities and line breaks must not matter")
	}
	if onPage(page, "Lambda polls the stream") {
		t.Error("different words must not match")
	}
	if onPage("", "Lambda polls the queue") {
		t.Error("a page that could not be fetched has no quotes on it")
	}
}

func TestListAfter(t *testing.T) {
	page := `<ul><li>menu</li></ul><p>You can use <b>these</b>:</p>
		<ul><li><p>One thing</p></li><li>Another <a>thing</a><ul><li>a detail</li></ul></li></ul><ul><li>later</li></ul>`
	if got := listAfter(page, "You can use these"); !slices.Equal(got, []string{"Onething", "Anotherthingadetail"}) {
		t.Errorf("got %q", got)
	}
	table := `<p>You can use these:</p><table><tr><th>Name</th><th>Why</th></tr><tr><td>One</td><td>a</td></tr><tr><td>Two</td><td>b</td></tr></table>`
	if got := listAfter(table, "You can use these"); !slices.Equal(got, []string{"One", "Two"}) {
		t.Errorf("got %q", got)
	}
	split := table + `<p>And for people:</p><table><tr><td>Three</td></tr></table><p>Not these:</p><ul><li>Four</li></ul>`
	if got := listsAfter(split, []string{"You can use these", "And for people"}); !slices.Equal(got, []string{"One", "Two", "Three"}) {
		t.Errorf("got %q", got)
	}
	if got := listAfter("<p>You can use these.</p>", "You can use these"); len(got) != 0 {
		t.Errorf("got %q", got)
	}
}

func TestCompareList(t *testing.T) {
	added, gone := compareList([]string{"Onething", "Newthing"}, []string{"One thing", "Old thing"})
	if !slices.Equal(added, []string{"Newthing"}) || !slices.Equal(gone, []string{"Old thing"}) {
		t.Errorf("added %q, gone %q", added, gone)
	}
	if added, gone := compareList([]string{"One", "Two"}, []string{"Two", "One"}); len(added)+len(gone) > 0 {
		t.Errorf("order does not matter: added %q, gone %q", added, gone)
	}
}
