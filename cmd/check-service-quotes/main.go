// Command check-service-quotes fetches every page the service catalogue cites (providers/<cloud>/services) and
// checks that each quote is still on it, word for word, and that a list recorded as complete has the same items as
// the page. Only cited pages are fetched, each once, with a pause in between: this checks citations, it does not
// crawl the documentation (ADR-010).
//
// Anything it reports needs a person to read the page again. For a changed list, remove its stated_by until then, so
// that it refuses nothing. Nothing is changed automatically.
//
// Run with: go run ./cmd/check-service-quotes            every record
//
//	go run ./cmd/check-service-quotes sqs.yaml   only the files named, while writing them
//
// Like check-conformance-links it depends on somebody else's website, so it is run by hand or on a schedule, never
// on every commit.
package main

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"preflight/providers"
	awsprovider "preflight/providers/aws"
	azureprovider "preflight/providers/azure"
)

const pause = 300 * time.Millisecond

func main() {
	var citations []providers.Citation
	for _, load := range []func() (providers.ServiceData, error){awsprovider.LoadServices, azureprovider.LoadServices} {
		data, err := load()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		citations = append(citations, data.Citations...)
	}
	if files := os.Args[1:]; len(files) > 0 {
		for _, f := range files {
			if !slices.ContainsFunc(citations, func(c providers.Citation) bool { return c.File == f }) {
				fmt.Fprintf(os.Stderr, "no citations in %s\n", f)
				os.Exit(1)
			}
		}
		citations = slices.DeleteFunc(citations, func(c providers.Citation) bool { return !slices.Contains(files, c.File) })
	}

	client := &http.Client{Timeout: 30 * time.Second}
	pages := map[string]string{}
	broken := 0
	for _, c := range citations {
		page, ok := pages[c.URL]
		if !ok {
			var err error
			if page, err = fetch(client, c.URL); err != nil {
				fmt.Printf("NOT FETCHED %s: %v\n", c.URL, err)
			}
			pages[c.URL] = page
			time.Sleep(pause)
		}
		if !onPage(page, c.Quote) {
			broken++
			fmt.Printf("NOT ON PAGE %s: %s\n  %s\n  %q\n", c.File, c.Fact, c.URL, c.Quote)
			continue
		}
		if c.Items == nil {
			continue
		}
		if added, gone := compareList(listsAfter(page, c.ListQuotes), c.Items); len(added)+len(gone) > 0 {
			broken++
			fmt.Printf("LIST CHANGED %s: %s\n  %s\n  on the page only: %q\n  in the record only: %q\n", c.File, c.Fact, c.URL, added, gone)
		}
	}
	fmt.Printf("%d quotes and lists on %d pages, %d to look at\n", len(citations), len(pages), broken)
	if broken > 0 {
		os.Exit(1)
	}
}

func fetch(client *http.Client, url string) (string, error) {
	resp, err := client.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	return string(body), err
}

var tag = regexp.MustCompile(`(?s)<!--.*?-->|<[^>]*>`)

// onPage compares the words only: a page breaks lines and wraps words in links wherever it likes.
func onPage(page, quote string) bool {
	return strings.Contains(words(page), squeeze(quote))
}

func words(page string) string { return squeeze(html.UnescapeString(tag.ReplaceAllString(page, ""))) }

var listTag = regexp.MustCompile(`(?i)<(/?)(ul|ol|li|table|tr|td)\b[^>]*>`)

// listsAfter reads a list the page may have split into several, each introduced by one of the quotes.
func listsAfter(page string, quotes []string) []string {
	var items []string
	for _, quote := range quotes {
		items = append(items, listAfter(page, quote)...)
	}
	return items
}

// listAfter reads the first list or table that follows the quote: its top-level items, or the first cell of each row.
func listAfter(page, quote string) []string {
	page = regexp.MustCompile(`(?s)<!--.*?-->`).ReplaceAllString(page, "")
	tags := listTag.FindAllStringSubmatchIndex(page, -1)
	var items []string
	depth, start, rowRead := 0, -1, false
	take := func(end int) {
		if start >= 0 {
			items = append(items, words(page[start:end]))
		}
		start = -1
	}
	for _, t := range tags {
		if depth == 0 && !onPage(page[:t[0]], quote) {
			continue
		}
		closing, name := t[2] != t[3], strings.ToLower(page[t[4]:t[5]])
		switch name {
		case "ul", "ol", "table":
			if !closing {
				depth++
			} else if depth--; depth <= 0 {
				take(t[0])
				return items
			}
		case "li":
			if depth == 1 {
				if take(t[0]); !closing {
					start = t[1]
				}
			}
		case "tr":
			if depth == 1 && !closing {
				rowRead = false
			}
		case "td":
			if depth == 1 && !rowRead {
				if take(t[0]); !closing {
					start = t[1]
				} else {
					rowRead = true
				}
			}
		}
	}
	return items
}

// compareList finds what only the page has and what only the record has.
func compareList(page, record []string) (added, gone []string) {
	for _, r := range record {
		i := slices.Index(page, squeeze(r))
		if i < 0 {
			gone = append(gone, r)
			continue
		}
		page = slices.Delete(slices.Clone(page), i, i+1)
	}
	return page, gone
}

func squeeze(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '\u200b' {
			return -1
		}
		return r
	}, s)
}
