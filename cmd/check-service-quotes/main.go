// Command check-service-quotes fetches every page the service catalogue cites (providers/<cloud>/services), every page
// about the network that is cited (providers/<cloud>/network), and every page that says a part costs nothing (pricing/no_charge.yaml), and checks that each quote is still on it, word for word, and that a list recorded as complete has the same items as
// the page. Only cited pages are fetched, each once, with a pause in between: this checks citations, it does not
// crawl the documentation (ADR-010).
//
// Anything it reports needs a person to read the page again. Without -downgrade nothing is changed. With it, each fact
// whose words or list have gone is marked unconfirmed in its file, so that it can only give "could not check" until
// then (ADR-011). A page that could not be fetched proves nothing and changes nothing. The weekly job in
// .github/workflows/service-quotes.yml turns those marks into a pull request.
//
// Run with: go run ./cmd/check-service-quotes            every record
//
//	go run ./cmd/check-service-quotes sqs.yaml   only the files named, while writing them
//	go run ./cmd/check-service-quotes azure      every record of one cloud
//	go run ./cmd/check-service-quotes azure/dns.yaml
//	go run ./cmd/check-service-quotes aws/network/rules.yaml
//	go run ./cmd/check-service-quotes pricing    what the provider does not charge for
//	go run ./cmd/check-service-quotes -downgrade      from the top folder of the repository
//
// Like check-conformance-links it depends on somebody else's website, so it is run by hand or on a schedule, never
// on every commit.
package main

import (
	"errors"
	"flag"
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

	"preflight/pricing"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
	azureprovider "preflight/providers/azure"
)

// pricingFacts is the file of pricing.LoadNoCharge, named the way a citation names its file.
const pricingFacts = "pricing/no_charge.yaml"

const pause = 300 * time.Millisecond

func main() {
	downgrade := flag.Bool("downgrade", false, "mark what has gone from its page as unconfirmed, in the files under providers/")
	flag.Parse()

	var citations []providers.Citation
	for _, cloud := range []struct {
		name string
		load func() (providers.ServiceData, error)
	}{{"aws", awsprovider.LoadServices}, {"azure", azureprovider.LoadServices}} {
		data, err := cloud.load()
		if err != nil {
			fail(err)
		}
		for _, c := range data.Citations {
			c.File = cloud.name + "/" + c.File
			citations = append(citations, c)
		}
	}
	network, err := awsprovider.LoadNetwork()
	if err != nil {
		fail(err)
	}
	for _, c := range network.Citations {
		c.File = "aws/" + c.File
		citations = append(citations, c)
	}
	noCharge, err := pricing.LoadNoCharge()
	if err != nil {
		fail(err)
	}
	for _, n := range noCharge {
		citations = append(citations, providers.Citation{File: pricingFacts, Fact: "no charge for " + strings.Join(n.Covers, ", "), URL: n.URL, Quote: n.Quote, Checked: n.Checked, Unconfirmed: n.Unconfirmed})
	}
	citations, err = selected(citations, flag.Args())
	if err != nil {
		fail(err)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	r := check(os.Stdout, citations, func(url string) (string, error) {
		time.Sleep(pause)
		return fetch(client, url)
	})
	if *downgrade {
		files, err := r.downgrade(".", time.Now().UTC().Format(time.DateOnly))
		if err != nil {
			fail(err)
		}
		fmt.Printf("marked %d facts and lists as unconfirmed in %d files\n", len(r.gone), len(files))
		if r.unread > 0 {
			os.Exit(1)
		}
		return
	}
	if len(r.gone)+r.waiting+r.unread > 0 {
		os.Exit(1)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// report is what the pages said.
type report struct {
	gone    []finding // on a page that was read, and not there any more
	waiting int       // marked unconfirmed earlier, and nobody has settled it yet
	unread  int       // pages that could not be fetched
	read    []string  // the addresses of the pages that were
}

// finding is a citation its page no longer bears out. For a list, missing is what only the record has.
type finding struct {
	providers.Citation
	missing []string
}

func check(out io.Writer, citations []providers.Citation, fetch func(url string) (string, error)) report {
	var r report
	type result struct {
		page string
		err  error
	}
	fetched := map[string]result{}
	marked := map[string]bool{} // entries of a table: whether every page has them again, for each fact with one mark
	var facts []providers.Citation
	for _, c := range citations {
		p, ok := fetched[c.URL]
		if !ok {
			p.page, p.err = fetch(c.URL)
			fetched[c.URL] = p
			if p.err != nil {
				r.unread++
				fmt.Fprintf(out, "NOT FETCHED %s: %v\n", c.URL, p.err)
			} else {
				r.read = append(r.read, c.URL)
			}
		}
		if c.InTable && c.Unconfirmed != "" {
			fact := c.File + ": " + c.Fact
			if _, seen := marked[fact]; !seen {
				marked[fact], facts = true, append(facts, c)
			}
			marked[fact] = marked[fact] && p.err == nil && onPage(p.page, c.Quote)
			continue
		}
		if p.err != nil {
			continue
		}
		var added, missing []string
		there := onPage(p.page, c.Quote)
		if c.Items != nil {
			if slices.ContainsFunc(c.ListQuotes, func(quote string) bool { return !onPage(p.page, quote) }) {
				continue // a quote above a list is a citation of its own, and without it nobody can tell which list is meant
			}
			added, missing = compareList(listsAfter(p.page, c.ListQuotes), c.Items)
			there = len(added)+len(missing) == 0
		}
		switch {
		case c.Unconfirmed != "" && there:
			r.waiting++
			fmt.Fprintf(out, "BACK ON PAGE %s: %s\n  %s\n  read it, then remove unconfirmed\n", c.File, c.Fact, c.URL)
		case c.Unconfirmed != "":
			r.waiting++
			fmt.Fprintf(out, "UNCONFIRMED SINCE %s %s: %s\n  %s\n", c.Unconfirmed, c.File, c.Fact, c.URL)
		case there:
		case c.Items != nil:
			r.gone = append(r.gone, finding{c, missing})
			fmt.Fprintf(out, "LIST CHANGED %s: %s\n  %s\n  on the page only: %q\n  in the record only: %q\n", c.File, c.Fact, c.URL, added, missing)
		default:
			r.gone = append(r.gone, finding{c, nil})
			fmt.Fprintf(out, "NOT ON PAGE %s: %s\n  %s\n  %q\n", c.File, c.Fact, c.URL, c.Quote)
		}
	}
	for _, c := range facts {
		r.waiting++
		if marked[c.File+": "+c.Fact] {
			fmt.Fprintf(out, "BACK ON PAGE %s: %s\n  read it, then remove unconfirmed\n", c.File, c.Fact)
		} else {
			fmt.Fprintf(out, "UNCONFIRMED SINCE %s %s: %s\n", c.Unconfirmed, c.File, c.Fact)
		}
	}
	fmt.Fprintf(out, "%d quotes and lists on %d pages: %d gone, %d waiting for a person, %d pages not fetched\n", len(citations), len(r.read), len(r.gone), r.waiting, r.unread)
	return r
}

// selected keeps the citations of the records named: a cloud, a file, or a file of one cloud. No names keep them all.
func selected(citations []providers.Citation, names []string) ([]providers.Citation, error) {
	if len(names) == 0 {
		return citations, nil
	}
	var kept []providers.Citation
	matched := map[string]bool{}
	for _, c := range citations {
		cloud, file, _ := strings.Cut(c.File, "/")
		keep := false
		for _, name := range names {
			if name == cloud || name == file || name == c.File {
				matched[name], keep = true, true
			}
		}
		if keep {
			kept = append(kept, c)
		}
	}
	for _, name := range names {
		if !matched[name] {
			return nil, fmt.Errorf("no citations in %s", name)
		}
	}
	return kept, nil
}

const largestPage = 20 << 20

// fetch reads one page. A page the site says it does not have is an empty one: whatever was quoted from it has gone.
// Anything else that is not the page is an error, because it says nothing about the page.
func fetch(client *http.Client, url string) (string, error) {
	resp, err := client.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if asked := resp.Request; !strings.HasPrefix(url, asked.URL.Scheme+"://"+asked.URL.Host+"/") {
		return "", fmt.Errorf("sent to another site, %s", asked.URL.Host)
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusGone:
		return "", nil
	default:
		return "", fmt.Errorf("status %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, largestPage+1))
	if err != nil {
		return "", err
	}
	if len(body) > largestPage {
		return "", errors.New("larger than any page should be")
	}
	// Sent on to an empty page is how the AWS site says that it no longer has one. Empty at its own address is no answer.
	if words(head.ReplaceAllString(string(body), "")) == "" && resp.Request.URL.String() == url {
		return "", errors.New("the page came without any words")
	}
	return string(body), nil
}

var (
	unseen = regexp.MustCompile(`(?is)<!--.*?-->|<script\b.*?</script\s*>|<style\b.*?</style\s*>`)
	head   = regexp.MustCompile(`(?is)<head\b.*?</head\s*>`)
	tag    = regexp.MustCompile(`(?s)<[^>]*>`)
)

// onPage compares the words a reader sees: a page breaks lines and wraps words in links wherever it likes.
func onPage(page, quote string) bool {
	return strings.Contains(words(page), squeeze(quote))
}

func words(page string) string {
	return squeeze(html.UnescapeString(tag.ReplaceAllString(unseen.ReplaceAllString(page, ""), "")))
}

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
	page = unseen.ReplaceAllString(page, "")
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

// squeeze leaves out what a page can change without changing a word: spaces, characters that cannot be seen, and the
// form of quotation marks and dashes.
func squeeze(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\u00ad', '\u200b', '\u200c', '\u200d', '\u2060', '\ufeff':
			return -1
		case '‘', '’', '‛', '′', '`':
			return '\''
		case '“', '”', '„', '″':
			return '"'
		case '‐', '‑', '‒', '–', '—', '−':
			return '-'
		}
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}
