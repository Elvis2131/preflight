package main

import (
	"slices"
	"strings"
	"testing"

	"preflight/providers"
)

func TestOnPage(t *testing.T) {
	page := "<p>Lambda <a href=\"x\">polls</a>\n   the queue &amp; invokes<!-- not --> your function.</p>"
	if !onPage(page, "Lambda polls the queue & invokes your function.") {
		t.Error("tags, entities and line breaks must not matter")
	}
	if onPage(page, "Lambda polls the stream") {
		t.Error("different words must not match")
	}
	for _, same := range []string{
		"<p>Lambda\u00a0polls the \u201cqueue\u201d \u2013 it\u2019s its in\u00advoker\u200b.</p>",
		"<p>Lambda polls the &quot;queue&quot; - it&#39;s its invoker.</p>",
	} {
		if !onPage(same, "Lambda polls the \"queue\" – it's its invoker.") {
			t.Errorf("the same words with other marks and dashes: %q", same)
		}
	}
	if onPage(`<script>var old = "Lambda polls the queue"</script><style>/* Lambda polls the queue */</style><p>It does not.</p>`, "Lambda polls the queue") {
		t.Error("nobody reads a script")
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
	if got := listAfter("<p>You can use these:</p><script>x = '<ul><li>Zero</li></ul>'</script><ul><li>One</li></ul>", "You can use these"); !slices.Equal(got, []string{"One"}) {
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

func TestSelected(t *testing.T) {
	all := []providers.Citation{{File: "aws/waf.yaml"}, {File: "aws/sqs.yaml"}, {File: "azure/waf.yaml"}, {File: "azure/aks.yaml"}}
	for _, c := range []struct {
		names string
		want  []string
	}{
		{"", []string{"aws/waf.yaml", "aws/sqs.yaml", "azure/waf.yaml", "azure/aks.yaml"}},
		{"azure", []string{"azure/waf.yaml", "azure/aks.yaml"}},
		{"waf.yaml", []string{"aws/waf.yaml", "azure/waf.yaml"}},
		{"azure/waf.yaml", []string{"azure/waf.yaml"}},
		{"sqs.yaml azure/aks.yaml", []string{"aws/sqs.yaml", "azure/aks.yaml"}},
	} {
		got, err := selected(all, strings.Fields(c.names))
		if err != nil {
			t.Errorf("%q: %v", c.names, err)
		}
		var files []string
		for _, g := range got {
			files = append(files, g.File)
		}
		if !slices.Equal(files, c.want) {
			t.Errorf("%q: got %v, want %v", c.names, files, c.want)
		}
	}
	for _, name := range []string{"gcp", "sqs", "azure/sqs.yaml"} {
		if _, err := selected(all, []string{"aws", name}); err == nil {
			t.Errorf("%q names no record and was accepted", name)
		}
	}
}
