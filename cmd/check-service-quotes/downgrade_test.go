package main

import (
	"fmt"
	"html"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"preflight/core"
	"preflight/providers"
)

const today = "2030-01-07"

// docs is a stand-in for the documentation sites: every page the records cite, with what they quote from it.
type docs struct {
	pages  map[string]string // by address
	status map[string]int    // instead of the page
	moved  map[string]string // to another address of the same site
	client *http.Client
	server *httptest.Server
}

func newDocs(t *testing.T, citations []providers.Citation) *docs {
	t.Helper()
	d := &docs{pages: map[string]string{}, status: map[string]int{}, moved: map[string]string{}}
	for _, lists := range []bool{true, false} { // lists first, so that each stands right after its own quote
		for _, c := range citations {
			if (c.Items != nil) != lists {
				continue
			}
			if !lists {
				d.pages[c.URL] += "<p>" + html.EscapeString(c.Quote) + "</p>"
			}
			for i, quote := range c.ListQuotes { // each quote stands above its share of the items
				d.pages[c.URL] += "<p>" + html.EscapeString(quote) + "</p><ul>"
				for _, item := range c.Items[i*len(c.Items)/len(c.ListQuotes) : (i+1)*len(c.Items)/len(c.ListQuotes)] {
					d.pages[c.URL] += "<li>" + html.EscapeString(item) + "</li>"
				}
				d.pages[c.URL] += "</ul>"
			}
		}
	}
	d.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		address := r.Header.Get("X-Asked-For")
		switch status := d.status[address]; {
		case d.moved[address] != "":
			http.Redirect(w, r, d.moved[address], http.StatusFound)
		case status == cutShort:
			w.Header().Set("Content-Length", "100000")
			fmt.Fprint(w, "<p>only the start of")
		case status == stuck:
			fmt.Fprint(w, "<p>only the start of")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case status != 0:
			w.WriteHeader(status)
		default:
			fmt.Fprint(w, d.pages[address])
		}
	}))
	t.Cleanup(d.server.Close)
	d.client = &http.Client{Transport: d}
	return d
}

const cutShort, stuck = -1, -2

// RoundTrip asks the stand-in for any address, over a real connection.
func (d *docs) RoundTrip(asked *http.Request) (*http.Response, error) {
	server, err := url.Parse(d.server.URL)
	if err != nil {
		return nil, err
	}
	r := asked.Clone(asked.Context())
	r.Header.Set("X-Asked-For", asked.URL.String())
	r.URL.Scheme, r.URL.Host = server.Scheme, server.Host
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err == nil {
		resp.Request = asked
	}
	return resp, err
}

// repository is a copy of the real AWS records that a test may change, without any mark an earlier check left.
func repository(t *testing.T) (root string) {
	t.Helper()
	root = t.TempDir()
	folder := filepath.Join(root, "providers/aws/services")
	if err := os.CopyFS(folder, os.DirFS("../../providers/aws/services")); err != nil {
		t.Fatal(err)
	}
	for name, content := range files(t, root) {
		if plain := aMark.ReplaceAllString(content, ""); plain != content {
			if err := os.WriteFile(filepath.Join(folder, name), []byte(plain), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

func load(t *testing.T, root string) (core.ServiceCatalogue, []providers.Citation) {
	t.Helper()
	data, err := providers.LoadServices(os.DirFS(filepath.Join(root, "providers/aws/services")))
	if err != nil {
		t.Fatal(err)
	}
	for i := range data.Citations {
		data.Citations[i].File = "aws/" + data.Citations[i].File
	}
	return core.NewServiceCatalogue(data.Services), data.Citations
}

func files(t *testing.T, root string) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(root, "providers/aws/services/*.yaml"))
	if err != nil || len(paths) < 50 {
		t.Fatalf("%d files: %v", len(paths), err)
	}
	out := map[string]string{}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(path)] = string(content)
	}
	return out
}

var aMark = regexp.MustCompile(`unconfirmed: \d{4}-\d\d-\d\d(, |\n *)`)

// marks counts the marks in each file, and fails if anything else is different.
func marks(t *testing.T, before, after map[string]string) map[string]int {
	t.Helper()
	out := map[string]int{}
	for name, content := range after {
		if n := len(aMark.FindAllString(content, -1)); n > 0 {
			out[name] = n
		}
		if aMark.ReplaceAllString(content, "") != before[name] {
			t.Errorf("%s: something else than a mark was changed", name)
		}
	}
	if len(before) != len(after) {
		t.Errorf("%d files became %d", len(before), len(after))
	}
	return out
}

func (d *docs) run(t *testing.T, root string) (report, error) {
	t.Helper()
	_, citations := load(t, root)
	r := check(io.Discard, citations, func(url string) (string, error) { return fetch(d.client, url) })
	_, err := r.downgrade(root, today)
	return r, err
}

func ask(cat core.ServiceCatalogue, from, to, purpose string) core.ConnectionVerdict {
	return core.CheckConnection(cat, core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: from}, Target: core.ConnectionEnd{ServiceID: to}, Edge: core.EdgeTypeRoutesTo, Purpose: purpose}).Verdict
}

func citation(t *testing.T, all []providers.Citation, file, fact string) providers.Citation {
	t.Helper()
	i := slices.IndexFunc(all, func(c providers.Citation) bool { return c.File == file && c.Fact == fact })
	if i < 0 {
		t.Fatalf("no citation for %s in %s", fact, file)
	}
	return all[i]
}

const (
	sqs, fn, dynamo, rds = "aws_sqs_queue", "aws_lambda_function", "aws_dynamodb_table", "aws_db_instance"
	metrics, s3          = "aws_service:cloudwatch", "aws_s3_bucket"
	eventBus, docdb      = "aws_cloudwatch_event_bus", "aws_docdb_cluster"
)

func TestDowngrade_AQuoteThatHasGone(t *testing.T) {
	t.Parallel()
	root := repository(t)
	cat, citations := load(t, root)
	d := newDocs(t, citations)
	before := files(t, root)
	if r, err := d.run(t, root); err != nil || len(r.gone)+r.unread+r.waiting != 0 {
		t.Fatalf("the stand-in pages do not match the records: %+v %v", r, err)
	}
	if added := marks(t, before, files(t, root)); len(added) != 0 {
		t.Fatalf("nothing had gone, and yet: %v", added)
	}
	if ask(cat, sqs, metrics, "log_or_export") != core.ConnectionPossible || ask(cat, sqs, dynamo, "") != core.ConnectionNoDocumentedPath || ask(cat, sqs, fn, "") != core.ConnectionPossible {
		t.Fatal("the records no longer say what this test starts from")
	}

	quote := citation(t, citations, "aws/sqs.yaml", "connection queue_metrics")
	d.pages[quote.URL] = strings.Replace(d.pages[quote.URL], "automatically collected and pushed", "collected on request and pushed", 1)
	r, err := d.run(t, root)
	if err != nil || len(r.gone) != 1 {
		t.Fatalf("got %+v %v, want one quote gone", r, err)
	}
	if added := marks(t, before, files(t, root)); !maps.Equal(added, map[string]int{"sqs.yaml": 1}) {
		t.Errorf("want one mark in sqs.yaml, got %v", added)
	}

	cat, _ = load(t, root)
	for _, c := range []struct {
		from, to, purpose string
		want              core.ConnectionVerdict
	}{
		{sqs, metrics, "log_or_export", core.ConnectionNotAssessable},
		{sqs, dynamo, "", core.ConnectionNoDocumentedPath}, // the survey stands, and so does everything else
		{sqs, fn, "", core.ConnectionPossible},
		{sqs, sqs, "event", core.ConnectionPossible},
		{fn, metrics, "log_or_export", core.ConnectionPossible},
	} {
		if got := ask(cat, c.from, c.to, c.purpose); got != c.want {
			t.Errorf("%s -> %s %q: got %s, want %s", c.from, c.to, c.purpose, got, c.want)
		}
	}

	// The next week nobody has read the page yet. That is said again, and nothing is marked twice.
	if r, err := d.run(t, root); err != nil || r.waiting != 1 || len(r.gone) != 0 {
		t.Errorf("a week later: %+v %v", r, err)
	}
	if added := marks(t, before, files(t, root)); !maps.Equal(added, map[string]int{"sqs.yaml": 1}) {
		t.Errorf("a week later: %v", added)
	}
}

// What the directory says about the end of a service is checked like every other quote.
func TestDowngrade_TheEndOfAService(t *testing.T) {
	t.Parallel()
	root := repository(t)
	_, citations := load(t, root)
	d, before := newDocs(t, citations), files(t, root)
	quote := citation(t, citations, "aws/_directory.yaml", "aws_service:workmail")
	d.pages[quote.URL] = strings.ReplaceAll(d.pages[quote.URL], "effective March 31, 2027", "effective June 30, 2028")
	r, err := d.run(t, root)
	if err != nil || len(r.gone) != 1 || r.gone[0].File != "aws/_directory.yaml" {
		t.Fatalf("got %+v %v, want one quote gone", r.gone, err)
	}
	if added := marks(t, before, files(t, root)); !maps.Equal(added, map[string]int{"_directory.yaml": 1}) {
		t.Errorf("want one mark in _directory.yaml, got %v", added)
	}
	data, err := providers.LoadServices(os.DirFS(filepath.Join(root, "providers/aws/services")))
	if err != nil {
		t.Fatal(err)
	}
	if a := data.Listings["aws_service:workmail"].Availability; a != nil {
		t.Errorf("people are still told %q", a.Summary)
	}
	if data.Listings["aws_appmesh_mesh"].Availability == nil {
		t.Error("the same is no longer said of another service")
	}
}

func TestDowngrade_AListThatHasChanged(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		old, new string
		marks    int
		s3ToSQS  core.ConnectionVerdict
	}{
		"a new item":      {"</ul>", "<li>Amazon DynamoDB</li></ul>", 1, core.ConnectionPossible},
		"an item is gone": {"<li>Amazon Simple Queue Service (Amazon SQS) queues</li>", "", 2, core.ConnectionNotAssessable},
	} {
		t.Run(name, func(t *testing.T) {
			root := repository(t)
			cat, citations := load(t, root)
			toTable := ask(cat, s3, dynamo, "event")
			if toTable == core.ConnectionNotSupported {
				toTable = core.ConnectionNotAssessable // it rested on the list; any other answer rests on something else
			}
			if ask(cat, s3, sqs, "event") != core.ConnectionPossible ||
				ask(cat, s3, docdb, "") != core.ConnectionNoDocumentedPath || ask(cat, s3, docdb, "log_or_export") != core.ConnectionNoDocumentedPath {
				t.Fatal("the records no longer say what this test starts from")
			}
			d := newDocs(t, citations)
			list := citation(t, citations, "aws/s3.yaml", "closed_list event_notifications")
			if strings.Count(d.pages[list.URL], c.old) != 1 {
				t.Fatalf("%q is not on the page once: %s", c.old, d.pages[list.URL])
			}
			d.pages[list.URL] = strings.Replace(d.pages[list.URL], c.old, c.new, 1)
			before := files(t, root)
			if _, err := d.run(t, root); err != nil {
				t.Fatal(err)
			}
			if added := marks(t, before, files(t, root)); !maps.Equal(added, map[string]int{"s3.yaml": c.marks}) {
				t.Errorf("want %d marks in s3.yaml, got %v", c.marks, added)
			}
			cat, _ = load(t, root)
			for to, want := range map[string]core.ConnectionVerdict{dynamo: toTable, sqs: c.s3ToSQS, fn: core.ConnectionPossible} {
				if got := ask(cat, s3, to, "event"); got != want {
					t.Errorf("s3 -> %s: got %s, want %s", to, got, want)
				}
			}
			for _, purpose := range []string{"", "log_or_export"} { // it may be the new item
				if got := ask(cat, s3, docdb, purpose); got != core.ConnectionNotAssessable {
					t.Errorf("s3 -> documentdb %q: got %s", purpose, got)
				}
			}
			if got := ask(cat, s3, dynamo, ""); got != core.ConnectionPossible { // the export of a table, which is another fact
				t.Errorf("s3 -> dynamodb, purpose not stated: got %s", got)
			}
		})
	}
}

// A fact with two quotes needs both.
func TestDowngrade_TheSecondQuoteOfAFact(t *testing.T) {
	t.Parallel()
	root := repository(t)
	cat, citations := load(t, root)
	const quote = "On the details page for an Amazon SQS queue, you can view the pipes that use that queue as their source."
	i := slices.IndexFunc(citations, func(c providers.Citation) bool { return c.Quote == quote })
	if i < 0 || ask(cat, sqs, eventBus, "event") != core.ConnectionPossible {
		t.Fatal("the records no longer say what this test starts from")
	}
	d := newDocs(t, citations)
	d.pages[citations[i].URL] = strings.ReplaceAll(d.pages[citations[i].URL], quote, "")
	if _, err := d.run(t, root); err != nil {
		t.Fatal(err)
	}
	cat, _ = load(t, root)
	if got := ask(cat, sqs, eventBus, "event"); got != core.ConnectionNotAssessable {
		t.Errorf("got %s", got)
	}
}

// Only a page that was really read can show that something has gone from it.
func TestDowngrade_APageThatCannotBeReadChangesNothing(t *testing.T) {
	t.Parallel()
	root := repository(t)
	_, citations := load(t, root)
	before := files(t, root)
	page := citation(t, citations, "aws/sqs.yaml", "connection queue_metrics").URL
	for name, breakIt := range map[string]func(*docs){
		"server error":   func(d *docs) { d.status[page] = http.StatusInternalServerError },
		"refused":        func(d *docs) { d.status[page] = http.StatusForbidden },
		"too many":       func(d *docs) { d.status[page] = http.StatusTooManyRequests },
		"cut short":      func(d *docs) { d.status[page] = cutShort },
		"stuck half way": func(d *docs) { d.status[page], d.client.Timeout = stuck, time.Second },
		"an empty page":  func(d *docs) { d.pages[page] = "" },
		"only a script": func(d *docs) {
			d.pages[page] = `<html><head><title>Amazon SQS</title></head><body><div id="app"></div><script>load("the page")</script></body></html>`
		},
		"no network at all": func(d *docs) { d.server.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			d := newDocs(t, citations)
			breakIt(d)
			r, err := d.run(t, root)
			if err != nil || len(r.gone) != 0 || r.unread == 0 {
				t.Errorf("got %d gone, %d not fetched, %v", len(r.gone), r.unread, err)
			}
			if added := marks(t, before, files(t, root)); len(added) != 0 {
				t.Errorf("got %v", added)
			}
		})
	}

	// A page the site says it no longer has is different: it was asked, and it answered.
	d := newDocs(t, citations)
	d.status[page] = http.StatusNotFound
	if r, err := d.run(t, root); err != nil || len(r.gone) == 0 || r.unread != 0 {
		t.Errorf("a deleted page: %+v %v", r, err)
	}
}

func TestDowngrade_APageThatMoved(t *testing.T) {
	t.Parallel()
	root := repository(t)
	_, citations := load(t, root)
	page := citation(t, citations, "aws/sqs.yaml", "connection queue_metrics").URL
	const newAddress, guide = "https://docs.aws.amazon.com/AWSSimpleQueueService/latest/new.html", "https://docs.aws.amazon.com/AWSSimpleQueueService/latest/"

	d := newDocs(t, citations)
	d.pages[newAddress], d.moved[page] = d.pages[page], newAddress
	if r, err := d.run(t, root); err != nil || len(r.gone)+r.unread != 0 {
		t.Errorf("the words are at the new address, and yet: %+v %v", r, err)
	}
	// This is how the AWS site says that a page is gone: it sends the reader to the top of the guide, which has no words.
	d.pages[guide], d.moved[page] = `<html><head><title>Amazon SQS</title><script>go("welcome.html")</script></head><body></body></html>`, guide
	if r, err := d.run(t, root); err != nil || len(r.gone) == 0 || r.unread != 0 {
		t.Errorf("a page that is gone: %+v %v", r, err)
	}
}

// A list split in two is found by the words above each part. If those have changed, nobody knows whether the items have.
func TestDowngrade_TheWordsAboveHalfAList(t *testing.T) {
	t.Parallel()
	root := repository(t)
	cat, citations := load(t, root)
	const topic, messages, backup = "aws_sns_topic", "aws_service:end-user-messaging-sms", "aws_service:backup"
	i := slices.IndexFunc(citations, func(c providers.Citation) bool { return c.File == "aws/sns.yaml" && len(c.ListQuotes) == 2 })
	if i < 0 || ask(cat, topic, messages, "event") != core.ConnectionPossible || ask(cat, topic, backup, "event") != core.ConnectionNotSupported {
		t.Fatal("the records no longer say what this test starts from")
	}
	list := citations[i]
	before := files(t, root)
	d := newDocs(t, citations)
	d.pages[list.URL] = strings.ReplaceAll(d.pages[list.URL], html.EscapeString(list.ListQuotes[1]), "These are for people")
	if _, err := d.run(t, root); err != nil {
		t.Fatal(err)
	}
	if added := marks(t, before, files(t, root)); !maps.Equal(added, map[string]int{"sns.yaml": 1}) {
		t.Errorf("want one mark, at the quote, got %v", added)
	}
	cat, _ = load(t, root)
	if got := ask(cat, topic, messages, "event"); got != core.ConnectionPossible {
		t.Errorf("an item that nobody saw leave the list: %s", got)
	}
	if got := ask(cat, topic, backup, "event"); got != core.ConnectionNotAssessable {
		t.Errorf("a service that is not on the list: %s", got)
	}
}

func TestDowngrade_NotEverythingAtOnce(t *testing.T) {
	t.Parallel()
	root := repository(t)
	_, citations := load(t, root)
	before := files(t, root)
	d := newDocs(t, citations)
	for address := range d.pages {
		d.pages[address] = "<p>We have a new website!</p>"
	}
	if _, err := d.run(t, root); err == nil || !strings.Contains(err.Error(), "changed at once") {
		t.Errorf("got %v", err)
	}
	if added := marks(t, before, files(t, root)); len(added) != 0 {
		t.Errorf("got %v", added)
	}
}

// Each site is counted for itself: all of a small one is still less than a tenth of everything.
func TestDowngrade_NotAWholeSmallSite(t *testing.T) {
	t.Parallel()
	var r report
	for i := range 122 {
		page := fmt.Sprintf("https://small.example.test/%d", i)
		r.read = append(r.read, page)
		r.gone = append(r.gone, finding{Citation: providers.Citation{URL: page}})
	}
	for i := range 1375 {
		r.read = append(r.read, fmt.Sprintf("https://large.example.test/%d", i))
	}
	if _, err := r.downgrade(t.TempDir(), today); err == nil || !strings.Contains(err.Error(), "122 of 122 pages of small.example.test changed at once") {
		t.Errorf("got %v", err)
	}
}

func TestFetch_AnotherSite(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "Sign in to go on") }))
	defer elsewhere.Close()
	here := httptest.NewServer(http.RedirectHandler(elsewhere.URL+"/login", http.StatusFound))
	defer here.Close()
	if page, err := fetch(http.DefaultClient, here.URL+"/page"); err == nil || !strings.Contains(err.Error(), "another site") {
		t.Errorf("got %q %v", page, err)
	}
}

// What a table lists has no quote of its own in _addresses.yaml. Every such citation can be marked all the same, and
// what rested on it is then not known: how a call gets there, never whether the two services connect.
func TestDowngrade_AnEntryOfATableOfAddresses(t *testing.T) {
	t.Parallel()
	root := repository(t)
	cat, citations := load(t, root)
	d := newDocs(t, citations)
	before := files(t, root)
	const file = "_addresses.yaml"
	for _, c := range citations {
		if c.File != "aws/"+file {
			continue
		}
		marked, err := mark([]byte(before[file]), finding{Citation: c}, today)
		if err != nil {
			t.Errorf("%s, %q on %s: %v", c.Fact, c.Quote, c.URL, err)
			continue
		}
		if n := len(aMark.FindAllString(string(marked), -1)); n == 0 || aMark.ReplaceAllString(string(marked), "") != before[file] {
			t.Errorf("%s, %q on %s: %d marks, and the rest changed: %v", c.Fact, c.Quote, c.URL, n, n > 0)
		}
	}

	address := func(cat core.ServiceCatalogue, id string) *core.ServiceAddress {
		s, _ := cat.Service(id)
		return s.Record.Address
	}
	if a := address(cat, sqs); a == nil || a.Unconfirmed+a.Names[0].Unconfirmed != "" {
		t.Fatalf("the records no longer say what this test starts from: %+v", a)
	}
	queue := slices.IndexFunc(citations, func(c providers.Citation) bool { return strings.HasPrefix(c.Quote, "sqs.") })
	d.pages[citations[queue].URL] = strings.ReplaceAll(d.pages[citations[queue].URL], citations[queue].Quote, "sqs.example.test")
	if r, err := d.run(t, root); err != nil || len(r.gone) != 1 {
		t.Fatalf("got %+v %v, want one entry gone", r, err)
	}
	if added := marks(t, before, files(t, root)); !maps.Equal(added, map[string]int{file: 1}) {
		t.Errorf("want one mark in %s, got %v", file, added)
	}
	cat, _ = load(t, root)
	if address(cat, sqs).Names[0].Unconfirmed == "" || address(cat, dynamo).Names[0].Unconfirmed != "" || address(cat, dynamo).Unconfirmed != "" {
		t.Error("exactly the name that has gone has to be the one nobody can rely on")
	}
	if ask(cat, fn, sqs, "") != core.ConnectionPossible {
		t.Error("that a function can call a queue does not rest on the queue's address")
	}
	// One mark stands for the public address and the name of the endpoint, so it is said once, and "back" only when both are.
	says := func() (string, report) {
		var out strings.Builder
		_, citations := load(t, root)
		r := check(&out, citations, func(url string) (string, error) { return fetch(d.client, url) })
		return out.String(), r
	}
	if out, r := says(); r.waiting != 1 || len(r.gone) != 0 || !strings.Contains(out, "UNCONFIRMED SINCE "+today) || strings.Contains(out, "BACK ON PAGE") {
		t.Errorf("a week later: %d waiting, %d gone", r.waiting, len(r.gone))
	}
	d.pages[citations[queue].URL] += "<p>" + citations[queue].Quote + "</p>"
	if out, r := says(); r.waiting != 1 || !strings.Contains(out, "BACK ON PAGE aws/_addresses.yaml: service "+sqs+", name sqs") {
		t.Errorf("when it is back: %d waiting", r.waiting)
	}
}

func TestMark(t *testing.T) {
	const url, quote = "https://docs.example.test/a", "It’s sent to the queue: always."
	f := finding{Citation: providers.Citation{URL: url, Quote: quote}}
	for name, c := range map[string]struct{ in, want string }{
		"block": {
			"a: # note\n  - url: " + url + "\n    quote: \"" + quote + "\"\n    checked: 2026-12-25 # today\n",
			"a: # note\n  - url: " + url + "\n    quote: \"" + quote + "\"\n    unconfirmed: 2030-01-07\n    checked: 2026-12-25 # today\n",
		},
		"one line": {
			"a:\n  - {url: " + url + ", quote: \"" + quote + "\", checked: 2026-12-25}\n",
			"a:\n  - {url: " + url + ", quote: \"" + quote + "\", unconfirmed: 2030-01-07, checked: 2026-12-25}\n",
		},
		"checked first": {
			"a:\n  - checked: 2026-12-25\n    url: " + url + "\n    quote: \"" + quote + "\"\n",
			"a:\n  - unconfirmed: 2030-01-07\n    checked: 2026-12-25\n    url: " + url + "\n    quote: \"" + quote + "\"\n",
		},
		"twice, once by name": {
			"a: &x\n  - {url: " + url + ", quote: \"" + quote + "\", checked: 2026-12-25}\nb: *x\nc:\n  - {url: " + url + ", quote: \"" + quote + "\", checked: 2026-12-24}\n",
			"a: &x\n  - {url: " + url + ", quote: \"" + quote + "\", unconfirmed: 2030-01-07, checked: 2026-12-25}\nb: *x\nc:\n  - {url: " + url + ", quote: \"" + quote + "\", unconfirmed: 2030-01-07, checked: 2026-12-24}\n",
		},
	} {
		got, err := mark([]byte(c.in), f, today)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %v\n%s", name, err, got)
		}
		if again, err := mark(got, f, today); err != nil || string(again) != c.want {
			t.Errorf("%s, marked again: %v\n%s", name, err, again)
		}
	}
	// Two lists can have the same items. Only the one on this page has changed.
	lists := func(mark string) string {
		return "x: &here\n  - {url: " + url + ", quote: \"" + quote + "\", checked: 2026-12-25}\nclosed_lists:\n" +
			"  - count: 1\n    items: [{text: One}]\n    sources: [{url: " + url + "b, quote: \"" + quote + "\", checked: 2026-12-25}]\n" +
			"  - " + mark + "count: 1\n    items: [{text: One}]\n    sources: *here\n"
	}
	changed := f
	changed.Items = []string{"One"}
	if got, err := mark([]byte(lists("")), changed, today); err != nil || string(got) != lists("unconfirmed: 2030-01-07\n    ") {
		t.Errorf("one of two lists: %v\n%s", err, got)
	}
	if _, err := mark([]byte("a: 1\n"), f, today); err == nil {
		t.Error("a citation that is not in the file was not noticed")
	}
}
