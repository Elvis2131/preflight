package providers

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"

	"preflight/core"
)

// Listing is what a cloud's folder says about a service for people and for the drawing. No answer about a design rests
// on it, so core is not handed any of it.
type Listing struct {
	AlsoCalled   []string
	SearchedAs   []string
	Availability *Availability // nil unless the provider has said something
	// OutsideNetwork is why the service is in no subnet of a design, whatever its settings. Empty means that nothing is
	// known, not that it is in one.
	OutsideNetwork []core.ConnectionEvidence
}

// Availability is what the provider says about a service that it has ended, will end or has closed to new customers.
type Availability struct {
	EndedOn string // the day it ended, as YYYY-MM-DD; empty while it has not, or while the pages disagree
	Summary string // one sentence that stays true on any day
	Note    string // what the summary leaves out; may be empty
	Sources []core.ConnectionEvidence
}

var writtenDay = regexp.MustCompile(`\b(January|February|March|April|May|June|July|August|September|October|November|December) \d{1,2}, \d{4}\b`)

// availability checks what the directory says about one service and puts it into words.
func (b *serviceBuilder) availability(d directoryFile, i directoryIdentity) *Availability {
	a := i.Availability
	if a == nil {
		return nil
	}
	b.fact = i.ID
	defer func() { b.fact = "" }()
	provider := cmp.Or(d.ProviderName, d.Provider)
	out := &Availability{EndedOn: a.EndedOn, Summary: a.Summary, Note: a.Note, Sources: b.sources(a.Sources)}
	said, day := 0, b.inWords(cmp.Or(a.EndedOn, a.EndsOn))
	for _, s := range []struct {
		stated  bool
		summary string
	}{
		{a.EndedOn != "", provider + " ended this service on " + day + "."},
		{a.EndsOn != "", provider + " ends this service on " + day + "."},
		{a.TakesNoNewCustomers, provider + " takes no new customers for this service."},
		{a.Summary != "", a.Summary},
	} {
		if s.stated {
			said, out.Summary = said+1, s.summary
		}
	}
	if said != 1 {
		b.problem("availability says exactly one of ended_on, ends_on, takes_no_new_customers and summary")
	}
	b.sentence("summary", out.Summary)
	if a.Note != "" {
		b.sentence("note", a.Note)
	}
	for _, s := range a.Sources { // the day of reading decides whether it was over: nothing here asks what day it is
		if a.EndedOn > s.Checked {
			b.problem("%s had not come yet when the page was read. Write ends_on", a.EndedOn)
		}
		if a.EndsOn != "" && a.EndsOn < s.Checked {
			b.problem("%s was over when the page was read. Write ended_on", a.EndsOn)
		}
	}
	// Many services end on the same day, so a day alone does not show that the quote is about this one.
	if !slices.ContainsFunc(a.Sources, func(s source) bool { return i.mentionedIn(s.Quote) && strings.Contains(s.Quote, day) }) {
		if day == "" {
			b.problem("no quote names %s", i.Name)
		} else {
			b.problem("no quote says %s about %s", day, i.Name)
		}
	}
	for _, other := range writtenDay.FindAllString(out.Summary+" "+out.Note, -1) {
		if !slices.ContainsFunc(a.Sources, func(s source) bool { return strings.Contains(s.Quote, other) }) {
			b.problem("no quote says %s", other)
		}
	}
	return out
}

// inWords writes a day the way the pages do.
func (b *serviceBuilder) inWords(day string) string {
	if day == "" {
		return ""
	}
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		b.problem("%q must be a day, as YYYY-MM-DD", day)
		return day
	}
	return t.Format("January 2, 2006")
}

// listings gives what the folder says, without anything whose words are no longer on their page.
func (b *serviceBuilder) listings() map[string]Listing {
	out := make(map[string]Listing, len(b.directory))
	for id, i := range b.directory {
		l := Listing{AlsoCalled: i.AlsoCalled, SearchedAs: i.SearchedAs, Availability: b.available[id]}
		if l.Availability != nil && b.gone(l.Availability.Sources) {
			l.Availability = nil
		}
		if outside := b.outside[id]; !b.gone(outside) {
			l.OutsideNetwork = outside
		}
		out[id] = l
	}
	return out
}
