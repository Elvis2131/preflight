package providers

import (
	"maps"
	"slices"
	"sync"
	"time"

	"preflight/core"
)

// A citation marked unconfirmed is one whose words were no longer on the page when the weekly check
// (cmd/check-service-quotes) last looked. The entry stays in the file, and everything around it is still checked, but
// it proves nothing any more: what rested on it becomes "could not check" until a person has read the page again
// (ADR-011). Leaving the entry out instead would not do. A missing connection looks like "no documented way", and a
// missing refusal like "possible".

// unconfirmed checks the date of a mark. Reading a page again settles the matter, so the mark has to go then.
func (b *serviceBuilder) unconfirmed(day string, sources []source) {
	if day == "" {
		return
	}
	b.marked = true
	if _, err := time.Parse(time.DateOnly, day); err != nil {
		b.problem("unconfirmed must be the day the page no longer said this, as YYYY-MM-DD, not %q", day)
	}
	if slices.ContainsFunc(sources, func(s source) bool { return s.Checked > day }) {
		b.problem("the page was read again after %s. Remove unconfirmed", day)
	}
}

// pageChanged is what a design's author reads.
const pageChanged = "The page Preflight relied on here has changed, and nobody has read it again yet."

// noDesign matches no design. An entry with it still blocks what it used to block, but answers nothing.
var noDesign = core.SettingMatch{"": nil}

// withdraw takes everything unconfirmed out of the records, then asks every question the change can touch, before and
// after. Where the answer is no longer the same, it writes down that nobody knows, for that question alone. A design that
// leaves settings open is asked about each of them, so it needs nothing of its own. records are in the order of
// raw.files.
func (b *serviceBuilder) withdraw(raw rawServices, records []*core.ServiceRecord, services []core.CatalogueService) {
	if !b.marked {
		return
	}
	was := core.NewServiceCatalogue(services) // holds copies, so what follows does not change it
	ends := reviewedEnds(services)
	at := map[string]int{}
	for i, s := range services {
		at[s.ID] = i
	}
	lost := map[string]loss{}
	for i := range raw.files {
		f := &raw.files[i]
		r, l := b.takeBack(f, *records[i])
		for _, id := range f.ids() {
			services[at[id]].Record, lost[id] = r, l
		}
		for _, a := range f.Also {
			if b.gone(evidenceOf(a.Sources)) {
				services[at[a.ID]].Record, lost[a.ID] = nil, loss{everybody: true}
			}
		}
	}

	is := core.NewServiceCatalogue(services)
	concerned := func(source, target string) bool {
		return lost[source].concerns(target) || lost[target].concerns(source)
	}
	unknown := make([][]core.UnconfirmedAnswer, len(ends))
	var working sync.WaitGroup
	for i, source := range ends {
		if !slices.ContainsFunc(ends, func(target core.ConnectionEnd) bool { return concerned(source.ServiceID, target.ServiceID) }) {
			continue
		}
		working.Go(func() {
			for _, target := range ends {
				if !concerned(source.ServiceID, target.ServiceID) {
					continue
				}
				when, toWhen := exactly(source, services[at[source.ServiceID]].Record), exactly(target, services[at[target.ServiceID]].Record)
				for _, asked := range []core.ConnectionQuestion{{Edge: core.EdgeTypeRoutesTo}, {Edge: core.EdgeTypeRoutesTo, ByResource: true}, {Edge: core.EdgeTypeAuthenticatesVia}} {
					asked.Source, asked.Target = source, target
					open := asked // a setting whose own page has changed is left open, as in a design that does not state it
					open.Source.Settings, open.Target.Settings = stillKnown(when), stillKnown(toWhen)
					if purposes := nowUnknown(was, is, asked, open, lost[source.ServiceID].listTo, lost[target.ServiceID].listFrom); len(purposes) > 0 {
						unknown[i] = append(unknown[i], core.UnconfirmedAnswer{To: target.ServiceID, When: when, ToWhen: toWhen,
							SignIn: asked.Edge == core.EdgeTypeAuthenticatesVia, ByResource: asked.ByResource, Purposes: purposes, Reason: pageChanged})
					}
				}
			}
		})
	}
	working.Wait()
	for i, source := range ends { // in the order of ends, whoever was ready first
		s := &services[at[source.ServiceID]]
		s.Unconfirmed = append(s.Unconfirmed, unknown[i]...)
	}
}

// nowUnknown asks one question for every purpose, before and after, and lists the purposes for which nobody knows any
// more. Afterwards it is also asked as open, with only the settings that are still known. A changed list that sends to, or
// takes from, other services may now name any of them.
func nowUnknown(was, is core.ServiceCatalogue, q, open core.ConnectionQuestion, listTo, listFrom purposeSet) []string {
	settingLost := len(open.Source.Settings) < len(q.Source.Settings) || len(open.Target.Settings) < len(q.Target.Settings)
	var unknown []string
	for _, purpose := range append([]string{""}, core.ConnectionUses()...) {
		q.Purpose, open.Purpose = purpose, purpose
		before := core.CheckConnectionWithoutHint(was, q)
		if q.Edge == core.EdgeTypeAuthenticatesVia && purpose == "" && before.Verdict == core.ConnectionNotTraffic {
			break // nothing was documented for any purpose, and taking a fact away documents nothing
		}
		after := core.CheckConnectionWithoutHint(is, q)
		maybeListed := after.Verdict == core.ConnectionNoDocumentedPath && (listTo.has(purpose) || listFrom.has(purpose))
		if maybeListed || !sameClaim(before, after) || (settingLost && !sameClaim(before, core.CheckConnectionWithoutHint(is, open))) {
			unknown = append(unknown, purpose)
		}
	}
	return unknown
}

// sameClaim reports whether two answers say the same. "Possible" in ways that nobody had given before does not.
func sameClaim(before, after core.ConnectionCheck) bool {
	return before.Verdict == after.Verdict && (after.Verdict != core.ConnectionPossible || slices.ContainsFunc(after.Ways, func(w core.ConnectionWay) bool {
		return slices.ContainsFunc(before.Ways, func(b core.ConnectionWay) bool { return b.Mechanism == w.Mechanism })
	}))
}

// exactly matches the settings of one end. A setting whose own page has changed can have any value.
func exactly(end core.ConnectionEnd, r *core.ServiceRecord) core.SettingMatch {
	m := core.SettingMatch{}
	for key, value := range end.Settings {
		if r != nil && slices.ContainsFunc(r.Settings, func(s core.ServiceSetting) bool {
			return s.Key == key && slices.ContainsFunc(s.Values, func(v core.SettingValue) bool { return v.Value == value })
		}) {
			m[key] = []string{value}
		}
	}
	return m
}

// stillKnown is the settings that exactly matches.
func stillKnown(m core.SettingMatch) map[string]string {
	out := map[string]string{}
	for key, values := range m {
		out[key] = values[0]
	}
	return out
}

// loss is what a record no longer says.
type loss struct {
	everybody bool            // it can matter to any other service
	services  map[string]bool // or only to these
	// The purposes for which a changed list may now name any service.
	listTo, listFrom purposeSet
}

func (l loss) concerns(id string) bool { return l.everybody || l.services[id] }

func (l *loss) about(refs ...[]core.ServiceRef) {
	for _, r := range slices.Concat(refs...) {
		if r.ID == "" { // a kind of service
			l.everybody = true
			continue
		}
		if l.services == nil {
			l.services = map[string]bool{}
		}
		l.services[r.ID] = true
	}
}

type purposeSet []string

func (s purposeSet) has(purpose string) bool {
	return len(s) > 0 && (purpose == "" || slices.Contains(s, purpose))
}

func (b *serviceBuilder) gone(evidence []core.ConnectionEvidence) bool {
	return slices.ContainsFunc(evidence, func(e core.ConnectionEvidence) bool { return b.lost[e] })
}

func evidenceOf(sources []source) []core.ConnectionEvidence {
	out := make([]core.ConnectionEvidence, len(sources))
	for i, s := range sources {
		out[i] = core.ConnectionEvidence{URL: s.URL, Quote: s.Quote, Checked: s.Checked}
	}
	return out
}

// takeBack copies a record without anything unconfirmed in it.
func (b *serviceBuilder) takeBack(f *serviceFile, r core.ServiceRecord) (*core.ServiceRecord, loss) {
	var lost loss
	r.Accepts = slices.Clone(r.Accepts)
	for i := range r.Accepts {
		a := &r.Accepts[i]
		if a.Port != nil && b.gone(a.Port.Evidence) {
			a.Port = nil
		}
		if b.gone(a.Evidence) {
			a.When, lost.everybody = noDesign, true
		}
	}
	r.Connections = slices.DeleteFunc(slices.Clone(r.Connections), func(c core.DocumentedConnection) bool {
		gone := b.gone(c.Evidence)
		if gone {
			lost.about(c.To, c.From, c.MaybeAlso)
		}
		return gone
	})
	b.takeBackAddress(&r)
	r.NotSupported = slices.Clone(r.NotSupported)
	for i := range r.NotSupported {
		if n := &r.NotSupported[i]; b.gone(n.Evidence) {
			n.When = noDesign
			lost.about(n.To, n.From)
		}
	}
	r.ClosedLists = slices.Clone(r.ClosedLists)
	for i, l := range f.ClosedLists {
		gone := b.lostItems(l)
		if l.Unconfirmed == "" && len(gone) == 0 && !b.gone(r.ClosedLists[i].Evidence) {
			continue
		}
		r.ClosedLists[i].StatedBy, lost.everybody = nil, true
		drop := func(refs []core.ServiceRef) []core.ServiceRef {
			return slices.DeleteFunc(slices.Clone(refs), func(e core.ServiceRef) bool { return slices.Contains(gone, e.ID) })
		}
		for j := range r.Connections {
			c := &r.Connections[j]
			if !slices.Contains(l.Mechanisms, c.Mechanism) {
				continue
			}
			if r.ClosedLists[i].LimitsTo && len(c.To) > 0 {
				c.To, lost.listTo = drop(c.To), append(lost.listTo, c.Purposes...)
			}
			if r.ClosedLists[i].LimitFrom && len(c.From) > 0 {
				c.From, lost.listFrom = drop(c.From), append(lost.listFrom, c.Purposes...)
			}
		}
	}

	survey := func(s *core.ServiceSurvey) *core.ServiceSurvey {
		if s == nil {
			return nil
		}
		if b.gone(s.Evidence) {
			lost.everybody = true
			return nil
		}
		c := *s
		c.Exceptions = slices.Clone(c.Exceptions)
		for i := range c.Exceptions {
			if e := &c.Exceptions[i]; b.gone(e.Evidence) {
				e.WarnWhenUnstated, e.Because, e.Evidence, lost.everybody = false, pageChanged, nil, true
			}
		}
		return &c
	}
	r.Outbound, r.Inbound = survey(r.Outbound), survey(r.Inbound)
	if b.gone(r.RunsCustomerCode.Evidence) {
		// It may run code or not, so neither a survey nor a list can say what it does not reach.
		r.RunsCustomerCode, r.Outbound, lost.everybody = core.CitedAnswer{}, nil, true
		for i := range r.ClosedLists {
			r.ClosedLists[i].LimitsTo = false
		}
	}
	r.Settings = slices.Clone(r.Settings)
	for i, s := range f.Settings {
		if b.gone(evidenceOf(s.Sources)) {
			// Nobody can say which values there are, so none is reviewed and no survey has covered them all.
			r.Settings[i].Values = []core.SettingValue{{Value: "unconfirmed", Label: "not confirmed"}}
			r.Outbound, r.Inbound, lost.everybody = nil, nil, true
		}
	}
	return &r, lost
}

// takeBackAddress does the same for what _addresses.yaml says. Whether two services connect does not rest on it, only
// whether the call finds a way there, so no connection answer has to be asked again.
func (b *serviceBuilder) takeBackAddress(r *core.ServiceRecord) {
	for i := range r.Connections {
		if c := &r.Connections[i]; b.gone(c.FromProvider) {
			c.FromProvider = nil
		}
	}
	r.CallsFrom = slices.Clone(r.CallsFrom)
	for i := range r.CallsFrom {
		if p := &r.CallsFrom[i]; b.gone(p.Evidence) {
			p.Unconfirmed = pageChanged
		}
	}
	if r.Address == nil {
		return
	}
	address := *r.Address
	if b.addressesLost {
		address.Unconfirmed = pageChanged
	}
	address.Names = slices.Clone(address.Names)
	for i := range address.Names {
		if n := &address.Names[i]; b.gone(n.Evidence) {
			n.Unconfirmed = pageChanged
		}
	}
	r.Address = &address
}

// lostItems names the services that only items gone from the page's list stood for.
func (b *serviceBuilder) lostItems(l closedList) []string {
	var lost, still []otherEnd
	for _, item := range l.Items {
		if item.Unconfirmed != "" {
			lost = append(lost, item.Services...)
		} else {
			still = append(still, item.Services...)
		}
	}
	known := b.idsOf(still)
	return slices.DeleteFunc(b.idsOf(lost), func(id string) bool { return slices.Contains(known, id) })
}

func (f *serviceFile) ids() []string {
	ids := []string{f.ID}
	for _, a := range f.Also {
		ids = append(ids, a.ID)
	}
	return ids
}

// reviewedEnds lists every reviewed identity with every full set of settings.
func reviewedEnds(services []core.CatalogueService) []core.ConnectionEnd {
	var ends []core.ConnectionEnd
	for _, service := range services {
		if service.Record == nil {
			continue
		}
		combos := []map[string]string{maps.Clone(service.States)}
		for _, setting := range service.Record.Settings {
			if service.States[setting.Key] != "" {
				continue
			}
			var next []map[string]string
			for _, c := range combos {
				for _, v := range setting.Values {
					with := map[string]string{setting.Key: v.Value}
					maps.Copy(with, c)
					next = append(next, with)
				}
			}
			combos = next
		}
		for _, c := range combos {
			ends = append(ends, core.ConnectionEnd{ServiceID: service.ID, Settings: c})
		}
	}
	return ends
}
