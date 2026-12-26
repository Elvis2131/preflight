package providers

import (
	"cmp"
	"slices"
	"strings"

	"preflight/core"
)

// addresses reads _addresses.yaml and puts what it says on the records it is about (ADR-012).
func (b *serviceBuilder) addresses(raw rawServices, records []*core.ServiceRecord) {
	record := func(id string) (*serviceFile, *core.ServiceRecord) {
		for i := range raw.files {
			if raw.files[i].ID == id {
				return &raw.files[i], records[i]
			}
		}
		b.problem("%s is not the id of a reviewed service", id)
		return nil, nil
	}
	f := raw.addresses
	b.file, b.fact = addressesName, ""
	if f == nil {
		return
	}
	rules, port, prefix := b.addressRules(f)
	words := b.endpointWords(f)

	reviewed := map[string]bool{}
	for _, s := range f.Services {
		b.fact = "service " + s.ID
		if reviewed[s.ID] {
			b.problem("listed twice")
		}
		reviewed[s.ID] = true
		file, r := record(s.ID)
		if r == nil {
			continue
		}
		if !slices.ContainsFunc(r.Accepts, func(a core.AcceptedTraffic) bool { return a.Kind == core.TrafficDataAPI }) {
			b.problem("its record takes no data_api traffic, so nothing is called there")
		}
		r.Address = &core.ServiceAddress{Port: port, Rules: rules, Endpoint: words, Names: b.addressNames(f, file, s, prefix)}
		others := s.OtherNamesOn
		if f.EndpointNames != nil {
			others = append([]namesOnPage{{f.EndpointNames.URL, s.OtherNames, f.EndpointNames.Checked, s.Unconfirmed}}, others...)
		}
		for _, on := range others {
			b.fact = "service " + s.ID + ", other names on " + on.Page
			for _, o := range on.Names {
				if slices.Contains(r.Address.OtherNames, o) || slices.ContainsFunc(s.Names, func(n addressName) bool { return n.Name == o }) {
					b.problem("other_names repeats %q", o)
				}
				b.listed(on.Page, prefix+o, on.Checked, on.Unconfirmed)
				r.Address.OtherNames = append(r.Address.OtherNames, o)
			}
		}
	}
	for _, n := range f.NotReviewed {
		b.fact = "not_reviewed " + n.ID
		if reviewed[n.ID] {
			b.problem("is also in services, or listed twice")
		}
		reviewed[n.ID] = true
		record(n.ID)
		b.sentence("because", n.Because)
	}
	for i, r := range records {
		b.fact = "service " + raw.files[i].ID
		if !reviewed[raw.files[i].ID] && onlyAPI(r) {
			b.problem("is called only through its API, so say in services how it is reached, or in not_reviewed why that is not known")
		}
	}

	for _, c := range f.CallsFrom {
		b.fact = "calls_from " + c.ID
		file, r := record(c.ID)
		if r == nil {
			continue
		}
		if !r.RunsCustomerCode.Yes {
			b.problem("its record says it runs no customer code")
		}
		if c.Place != "provider_network" && c.Place != "own_subnets" {
			b.problem("place must be provider_network or own_subnets, not %q", c.Place)
		}
		own := c.Place == "own_subnets"
		if c.NoPublicAddress && !own {
			b.problem("no_public_address only makes sense in own_subnets")
		}
		place := core.CallerPlace{When: b.when(file, c.When), OwnSubnets: own, NoPublicAddress: c.NoPublicAddress, Evidence: b.sources(c.Sources)}
		if slices.ContainsFunc(r.CallsFrom, func(p core.CallerPlace) bool { return overlaps(p.When, place.When) }) {
			b.problem("two entries hold for the same settings")
		}
		r.CallsFrom = append(r.CallsFrom, place)
	}
	for _, m := range f.MadeByCloud {
		b.fact = "made_by_provider " + m.ID
		_, r := record(m.ID)
		evidence := b.sources(m.Sources)
		if len(m.Mechanisms) == 0 {
			b.problem("mechanisms is required")
		}
		if r == nil {
			continue
		}
		for _, name := range m.Mechanisms {
			i := slices.IndexFunc(r.Connections, func(c core.DocumentedConnection) bool { return c.Mechanism == name })
			if i < 0 || r.Connections[i].Sender != core.SenderService {
				b.problem("%q is not a connection of this service that the service itself makes (sent_by: service)", name)
				continue
			}
			r.Connections[i].FromProvider = evidence
		}
	}
	b.outsideNetwork(f.Outside, records, raw.files)
}

// outsideNetwork reads which services lie outside the design's network. It is for the drawing (Listing).
func (b *serviceBuilder) outsideNetwork(entries []outsideNetwork, records []*core.ServiceRecord, files []serviceFile) {
	for _, o := range entries {
		b.fact = "outside_network " + strings.Join(o.Services, ", ")
		if len(o.Services) == 0 {
			b.problem("services is required")
		}
		evidence := b.sources(o.Sources)
		for _, id := range o.Services {
			if !b.known(id) {
				continue
			}
			if b.outside[id] != nil {
				b.problem("%s is listed twice", id)
			}
			for i, r := range records {
				if b.owner[id] == &files[i] && slices.ContainsFunc(r.CallsFrom, func(p core.CallerPlace) bool { return p.OwnSubnets }) {
					b.problem("%s runs in subnets of the design when a setting says so", id)
				}
			}
			b.outside[id] = evidence
		}
	}
}

// onlyAPI reports whether every way to call the service is a call to its API.
func onlyAPI(r *core.ServiceRecord) bool {
	data := false
	for _, a := range r.Accepts {
		if a.Kind != core.TrafficDataAPI && a.Kind != core.TrafficManagementAPI {
			return false
		}
		data = data || a.Kind == core.TrafficDataAPI
	}
	return data
}

func (b *serviceBuilder) addressRules(f *addressesFile) (rules core.ServiceAddressRules, port core.DocumentedPort, prefix string) {
	b.fact = "port"
	if f.Port == nil || f.Port.Number < 1 || f.Port.Number > 65535 {
		b.problem("is required")
	} else {
		port = core.DocumentedPort{Number: f.Port.Number, Evidence: b.sources(f.Port.Sources)}
		if !slices.ContainsFunc(f.Port.Sources, func(s source) bool { return containsNumber(s.Quote, f.Port.Number) }) {
			b.problem("no quote contains the number %d", f.Port.Number)
		}
	}
	for _, r := range []struct {
		name string
		from []source
		into *[]core.ConnectionEvidence
	}{{"public", f.Public, &rules.Public}, {"way_out", f.WayOut, &rules.WayOut}, {"route_endpoint", f.RouteEndpoint, &rules.RouteEndpoint},
		{"address_endpoint", f.AddressEndpoint, &rules.AddressEndpoint}, {"own_name", f.OwnName, &rules.OwnName},
		{"name_lookup", f.NameLookup, &rules.NameLookup}, {"one_per_table", f.OnePerTable, &rules.OnePerTable},
		{"one_per_zone", f.OnePerZone, &rules.OnePerZone}, {"policy", f.Policy, &rules.Policy}} {
		b.fact = r.name
		*r.into = b.sources(r.from)
	}
	b.fact = "endpoint_names"
	if n := f.EndpointNames; n == nil || n.URL == "" || n.Prefix == "" {
		b.problem("url, prefix and checked are required")
	} else {
		names := b.listed(n.URL, n.Prefix, n.Checked, n.Unconfirmed)
		prefix = n.Prefix
		b.addressesLost = b.gone(slices.Concat(names, port.Evidence, rules.Public, rules.WayOut, rules.RouteEndpoint, rules.AddressEndpoint, rules.OwnName, rules.NameLookup, rules.OnePerTable, rules.OnePerZone, rules.Policy))
	}
	return rules, port, prefix
}

// endpointWords is what people read about the private endpoints. What a page no longer says is not told to anybody.
func (b *serviceBuilder) endpointWords(f *addressesFile) (out core.ServiceEndpointWords) {
	b.fact = "endpoint_words"
	w := f.EndpointWords
	if w == nil {
		return out
	}
	if out.Called = w.Called; w.Called == "" {
		b.problem("called is required")
	}
	for _, k := range []struct {
		name string
		from *endpointKindWords
		into *core.ServiceEndpointKind
	}{{"route", w.Route, &out.Route}, {"address", w.Address, &out.Address}} {
		if k.from == nil {
			continue
		}
		b.fact = "endpoint_words " + k.name
		if k.from.Called == "" {
			b.problem("called is required")
		}
		b.sentence("says", k.from.Says)
		if k.from.But != "" {
			b.sentence("but", k.from.But)
		}
		*k.into = core.ServiceEndpointKind{Called: k.from.Called, Says: k.from.Says, But: k.from.But, Evidence: b.sources(k.from.Sources)}
		if b.gone(k.into.Evidence) {
			*k.into = core.ServiceEndpointKind{Called: k.from.Called}
		}
	}
	return out
}

func (b *serviceBuilder) addressNames(f *addressesFile, file *serviceFile, s addressedService, prefix string) []core.ServiceAddressName {
	if len(s.Names) == 0 {
		b.problem("needs at least one name")
	}
	var out []core.ServiceAddressName
	usual := false
	for _, n := range s.Names {
		b.fact = "service " + s.ID + ", name " + n.Name
		if n.Name == "" || n.PublicAddress == "" {
			b.problem("every name needs name and public_address")
		}
		if slices.ContainsFunc(out, func(o core.ServiceAddressName) bool { return o.Name == n.Name }) {
			b.problem("name %q is given twice", n.Name)
		}
		usual = usual || len(n.OnlyFor) == 0
		name := core.ServiceAddressName{Name: n.Name, OnlyFor: n.OnlyFor, Evidence: b.listed(n.Page, n.PublicAddress, n.Checked, n.Unconfirmed)}
		if f.EndpointNames != nil && len(n.Endpoints) > 0 {
			name.Evidence = append(name.Evidence, b.listed(cmp.Or(n.EndpointPage, f.EndpointNames.URL), prefix+n.Name, n.Checked, n.Unconfirmed)...)
		}
		b.noRepeats("endpoints", n.Endpoints)
		for _, kind := range n.Endpoints {
			switch kind {
			case core.EndpointKindRoute:
				name.RouteEndpoint = true
			case core.EndpointKindAddress:
				name.AddressEndpoint = true
			default:
				b.problem("endpoints must be %s or %s, not %q", core.EndpointKindRoute, core.EndpointKindAddress, kind)
			}
		}
		if len(n.OwnNameOnly) > 0 {
			name.OwnNameOnly = true
			name.Evidence = append(name.Evidence, b.sources(n.OwnNameOnly)...)
			if !name.AddressEndpoint {
				b.problem("own_name_only is about an address endpoint, and %s has none", n.Name)
			}
		}
		if n.NotEnough != nil {
			if text := n.NotEnough.Because; text == "" || strings.HasSuffix(text, ".") {
				b.problem("not_enough because is quoted inside a sentence, so it needs words and no full stop")
			}
			name.NotEnough, name.Needs, name.NeedsKind = n.NotEnough.Because, n.NotEnough.Service, n.NotEnough.Endpoint
			b.alsoNeeds(f, n.NotEnough)
			name.Evidence = append(b.sources(n.NotEnough.Sources), name.Evidence...)
		}
		for _, m := range n.OnlyFor {
			if !slices.ContainsFunc(file.Connections, func(c connectionFact) bool { return c.Mechanism == m }) {
				b.problem("only_for names %q, which is not a connection of this service", m)
			}
		}
		out = append(out, name)
	}
	b.fact = "service " + s.ID
	if !usual {
		b.problem("every name is only_for something, so no other call goes anywhere")
	}
	return out
}

// alsoNeeds checks the other service a call needs is one a way can be checked to.
func (b *serviceBuilder) alsoNeeds(f *addressesFile, n *notEnough) {
	if n.Service == "" && n.Endpoint == "" {
		return
	}
	i := slices.IndexFunc(f.Services, func(s addressedService) bool { return s.ID == n.Service })
	if i < 0 {
		b.problem("not_enough names the service %q, which is not in services", n.Service)
		return
	}
	for _, other := range f.Services[i].Names {
		switch {
		case len(other.OnlyFor) > 0: // the call goes to the usual names
		case other.NotEnough != nil:
			b.problem("not_enough names the service %q, which needs another one itself", n.Service)
		case !slices.Contains(other.Endpoints, n.Endpoint):
			b.problem("not_enough asks for an endpoint of kind %q, which %s does not have", n.Endpoint, n.Service)
		}
	}
}

// listed is the citation of one entry in a table: the page, and the entry as it is written there.
func (b *serviceBuilder) listed(page, entry, day, unconfirmed string) []core.ConnectionEvidence {
	if !strings.HasPrefix(page, "https://"+b.docsHost+"/") {
		b.problem("page %q is not on %s", page, b.docsHost)
	}
	if entry == "" || strings.ContainsAny(entry, " \t\n") {
		b.problem("%q is not one entry of a table", entry)
	}
	b.date(day)
	b.unconfirmed(unconfirmed, []source{{Checked: day}})
	evidence := core.ConnectionEvidence{URL: page, Quote: entry, Checked: day}
	if unconfirmed != "" {
		b.lost[evidence] = true
	}
	b.citations = append(b.citations, Citation{File: b.file, Fact: b.fact, URL: page, Quote: entry, Checked: day, Unconfirmed: unconfirmed, InTable: true})
	return []core.ConnectionEvidence{evidence}
}
