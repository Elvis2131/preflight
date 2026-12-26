package providers

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"preflight/core"
)

// ServiceData is one cloud's service catalogue as loaded: the plain values core reads, and every citation in it.
type ServiceData struct {
	Services  []core.CatalogueService
	Citations []Citation
	Listings  map[string]Listing // by service id
	// AsWritten is Services before anything marked unconfirmed was taken back, for tests that compare the records with
	// the pages as somebody read them. Answers come from Services.
	AsWritten []core.CatalogueService
}

// Citation is one quote and the fact it supports, for the command that checks quotes are still on their page.
type Citation struct {
	File, Fact, URL, Quote, Checked string
	// Items is set when the page says a list is complete: the text of every item on it. The page may split the list
	// into several; each quote in ListQuotes stands directly above one of them.
	Items, ListQuotes []string
	// Unconfirmed is the day the words, or the list, were no longer on the page; empty while they are.
	Unconfirmed string
	// InTable is set for an entry of a table on the page. A record may take several for the one Fact, with one mark.
	InTable bool
}

// SettingKeys are the design settings a record may depend on. A new one needs somewhere in a design to state it.
var SettingKeys = []string{"client_authentication", "deployment", "engine", "load_balancer_type", "vpc_attached"}

const (
	directoryName = "_directory.yaml"
	groupsName    = "_groups.yaml"
	addressesName = "_addresses.yaml"

	permissionsInPolicyDocuments = "policy_documents"
)

// LoadServices reads a cloud's services folder: _directory.yaml, _groups.yaml, _addresses.yaml and one file per reviewed
// service.
// It reports every problem it finds, not only the first. A record with a problem never loads.
func LoadServices(files fs.FS) (ServiceData, error) {
	raw, err := parseServices(files)
	if err != nil {
		return ServiceData{}, err
	}
	return raw.build()
}

// rawServices is the folder decoded but not yet checked.
type rawServices struct {
	directory directoryFile
	groups    []serviceGroup
	addresses *addressesFile // nil when the folder has none
	files     []serviceFile
}

func parseServices(files fs.FS) (rawServices, error) {
	var raw rawServices
	names, err := fs.Glob(files, "*.yaml")
	if err != nil {
		return raw, err
	}
	if !slices.Contains(names, directoryName) {
		return raw, fmt.Errorf("services: %s is missing", directoryName)
	}
	// Reading the files is nearly all the work of a load, and no file needs another one, so they are read side by side.
	// What each of them says is put together in the order of their names.
	records, errs := make([]serviceFile, len(names)), make([]error, len(names))
	var next atomic.Int64
	var working sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), len(names)) {
		working.Go(func() {
			for i := int(next.Add(1)) - 1; i < len(names); i = int(next.Add(1)) - 1 {
				records[i], errs[i] = raw.read(files, names[i])
			}
		})
	}
	working.Wait()
	for i, name := range names { // fs.Glob returns sorted names
		if records[i].file != "" {
			raw.files = append(raw.files, records[i])
		}
		if errs[i] != nil {
			errs[i] = fmt.Errorf("%s: %w", name, errs[i])
		}
	}
	return raw, errors.Join(errs...)
}

// read decodes one file: a shared one into its own place in raw, or the record of a service.
func (raw *rawServices) read(files fs.FS, name string) (serviceFile, error) {
	data, err := fs.ReadFile(files, name)
	if err != nil {
		return serviceFile{}, err
	}
	switch name {
	case directoryName:
		return serviceFile{}, decodeStrict(data, &raw.directory)
	case groupsName:
		var g groupsFile
		err := decodeStrict(data, &g)
		raw.groups = g.Groups
		return serviceFile{}, err
	case addressesName:
		raw.addresses = &addressesFile{}
		return serviceFile{}, decodeStrict(data, raw.addresses)
	}
	f := serviceFile{file: name}
	err = decodeStrict(data, &f)
	return f, err
}

// decodeStrict refuses keys the format does not have and anything after the first document.
func decodeStrict(data []byte, into any) error {
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(into); err != nil {
		return err
	}
	if err := d.Decode(&yaml.Node{}); !errors.Is(err, io.EOF) {
		return errors.New("one file holds one record")
	}
	return nil
}

// serviceBuilder checks a folder and turns it into core's plain values.
type serviceBuilder struct {
	docsHost  string
	directory map[string]directoryIdentity
	available map[string]*Availability
	outside   map[string][]core.ConnectionEvidence // why a service lies outside the design's network
	groups    map[string]serviceGroup
	owner     map[string]*serviceFile // identity -> the file that reviews it
	usedValue map[string]bool         // file, setting and value named by some when
	usedGroup map[string]bool
	citations []Citation
	marked    bool                             // something is marked unconfirmed
	lost      map[core.ConnectionEvidence]bool // the cited words that are
	// addressesLost: so is something that every address in _addresses.yaml rests on.
	addressesLost bool
	problems      []error

	reviewing *serviceFile // the file being checked
	file      string       // what is being checked, for messages
	fact      string
}

func (b *serviceBuilder) problem(format string, args ...any) {
	where := b.file
	if b.fact != "" {
		where += ": " + b.fact
	}
	b.problems = append(b.problems, fmt.Errorf("%s: %s", where, fmt.Sprintf(format, args...)))
}

// prepare reads what every record is checked against: the directory, the groups, and who reviews what.
func (raw rawServices) prepare() *serviceBuilder {
	b := &serviceBuilder{docsHost: raw.directory.DocsHost, directory: make(map[string]directoryIdentity, len(raw.directory.Identities)), available: make(map[string]*Availability, len(raw.directory.Identities)), outside: map[string][]core.ConnectionEvidence{}, groups: map[string]serviceGroup{},
		owner: map[string]*serviceFile{}, usedValue: map[string]bool{}, usedGroup: map[string]bool{}, lost: map[core.ConnectionEvidence]bool{}}
	b.readDirectory(raw.directory)
	b.readGroups(raw.groups)
	for i := range raw.files {
		b.claimIdentities(&raw.files[i])
	}
	return b
}

func (raw rawServices) build() (ServiceData, error) {
	b := raw.prepare()
	records := make([]*core.ServiceRecord, len(raw.files))
	for i := range raw.files {
		records[i] = b.record(&raw.files[i])
	}
	return b.finish(raw, records)
}

// finish checks the records against each other and puts them in the order of the directory.
func (b *serviceBuilder) finish(raw rawServices, records []*core.ServiceRecord) (ServiceData, error) {
	b.addresses(raw, records)
	b.checkUnused(raw)
	if len(b.problems) > 0 {
		return ServiceData{}, errors.Join(b.problems...)
	}

	out := ServiceData{Citations: b.citations, Listings: b.listings(), Services: make([]core.CatalogueService, 0, len(raw.directory.Identities))}
	for _, d := range raw.directory.Identities {
		s := core.CatalogueService{ID: d.ID, Name: d.Name, Provider: raw.directory.Provider, ProviderName: cmp.Or(raw.directory.ProviderName, raw.directory.Provider), Role: core.ServiceRole(d.Role),
			PolicyDocuments: d.Permissions == permissionsInPolicyDocuments}
		for i := range raw.files {
			f := &raw.files[i]
			if b.owner[d.ID] != f {
				continue
			}
			s.Record = records[i]
			for _, a := range f.Also {
				if a.ID == d.ID {
					s.States = a.States
				}
			}
		}
		out.Services = append(out.Services, s)
	}
	b.checkTogether(out.Services)
	if len(b.problems) > 0 {
		return ServiceData{}, errors.Join(b.problems...)
	}
	out.AsWritten = slices.Clone(out.Services)
	b.withdraw(raw, records, out.Services)
	return out, nil
}

func (b *serviceBuilder) readDirectory(d directoryFile) {
	b.file, b.fact = directoryName, ""
	if d.Provider == "" || d.DocsHost == "" {
		b.problem("provider and docs_host are required")
	}
	for _, i := range d.Identities {
		switch {
		case i.ID == "" || i.Name == "":
			b.problem("an identity needs an id and a name: %+v", i)
		case b.directory[i.ID].ID != "":
			b.problem("%s is listed twice", i.ID)
		case i.Role != "" && i.Role != string(core.RoleNetworkPart) && i.Role != string(core.RoleIdentity):
			b.problem("%s: role %q is not network_part or identity", i.ID, i.Role)
		case i.Permissions != "" && (i.Permissions != permissionsInPolicyDocuments || i.Role != string(core.RoleIdentity)):
			b.problem("%s: permissions can only be %s, and only with role: identity", i.ID, permissionsInPolicyDocuments)
		}
		b.directory[i.ID], b.available[i.ID] = i, b.availability(d, i)
	}
}

func (b *serviceBuilder) readGroups(groups []serviceGroup) {
	b.file = groupsName
	for _, g := range groups {
		b.fact = g.Name
		if g.Name == "" || g.Meaning == "" || len(g.Members) < 2 {
			b.problem("a group needs a name, a meaning and at least two members")
		}
		if b.groups[g.Name].Name != "" {
			b.problem("listed twice")
		}
		b.noRepeats("members", g.Members)
		for _, m := range g.Members {
			b.known(m)
		}
		b.groups[g.Name] = g
	}
}

func (b *serviceBuilder) known(id string) bool {
	if _, ok := b.directory[id]; !ok {
		b.problem("%q is not in %s", id, directoryName)
		return false
	}
	return true
}

func (b *serviceBuilder) claimIdentities(f *serviceFile) {
	b.file, b.fact = f.file, ""
	for _, id := range f.ids() {
		if !b.known(id) {
			continue
		}
		if other := b.owner[id]; other != nil {
			b.problem("%s is already reviewed in %s", id, other.file)
			continue
		}
		b.owner[id] = f
	}
}

func (f *serviceFile) setting(key string) *settingRecord {
	for i := range f.Settings {
		if f.Settings[i].Key == key {
			return &f.Settings[i]
		}
	}
	return nil
}

func (s settingRecord) has(value string) bool {
	return slices.ContainsFunc(s.Values, func(v settingValue) bool { return v.Value == value })
}

var mechanismID = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

func (b *serviceBuilder) record(f *serviceFile) *core.ServiceRecord {
	b.reviewing, b.file, b.fact = f, f.file, ""
	r := &core.ServiceRecord{ID: f.ID}

	b.fact = "runs_customer_code"
	if c := f.RunsCustomerCode; c == nil || !slices.Contains([]string{"true", "false", codeInJobs}, c.Answer) {
		b.problem("is required, with answer true, false or jobs")
	} else {
		r.RunsCustomerCode = core.CitedAnswer{Yes: c.yes(), OnlyInJobs: c.Answer == codeInJobs, Conditions: c.Conditions, Evidence: b.sources(c.Sources)}
		if c.yes() && c.Conditions == nil {
			b.problem("conditions is required; write [] if there are none")
		}
		if !c.yes() && len(c.Conditions) > 0 {
			b.problem("conditions only make sense when the answer is true")
		}
	}

	r.Settings = b.settings(f)
	for _, a := range f.Also {
		b.fact = "also " + a.ID
		b.sources(a.Sources)
		for _, key := range slices.Sorted(maps.Keys(a.States)) {
			if s := f.setting(key); s == nil || !s.has(a.States[key]) {
				b.problem("states %s: %s, which is not one of this file's settings", key, a.States[key])
			}
		}
	}

	r.Accepts = b.accepts(f)
	r.MayAccept = b.acceptsIfTurnedOn(f, r.Accepts)
	sends, receives := map[string]bool{}, map[string]bool{}
	taken := map[string]bool{}
	for i := range f.Connections {
		c := f.Connections[i]
		b.fact = "connection " + c.Mechanism
		b.mechanism(taken, c.Mechanism)
		r.Connections = append(r.Connections, b.connection(f, c))
		if len(c.To) > 0 {
			sends[c.Mechanism] = true
		}
		if len(c.From) > 0 {
			receives[c.Mechanism] = true
		}
	}
	for _, n := range f.NotSupported {
		b.fact = "not_supported " + n.Mechanism
		b.mechanism(taken, n.Mechanism)
		r.NotSupported = append(r.NotSupported, b.unsupported(f, n))
	}
	for _, l := range f.ClosedLists {
		b.fact = "closed_list " + strings.Join(l.Mechanisms, " and ")
		r.ClosedLists = append(r.ClosedLists, b.closedList(f, l))
	}
	if f.OutboundSurvey != nil {
		r.Outbound = b.outbound(f, *f.OutboundSurvey, sends)
	}
	if f.InboundSurvey != nil {
		r.Inbound = b.inbound(f, *f.InboundSurvey, receives)
	}
	return r
}

func (b *serviceBuilder) mechanism(taken map[string]bool, id string) {
	switch {
	case !mechanismID.MatchString(id):
		b.problem("mechanism %q must be lower-case words joined by underscores", id)
	case strings.HasPrefix(id, "customer_code_"):
		b.problem("mechanism names starting with customer_code_ are taken")
	case taken[id]:
		b.problem("mechanism is used twice in this file")
	}
	taken[id] = true
}

func (b *serviceBuilder) settings(f *serviceFile) []core.ServiceSetting {
	var out []core.ServiceSetting
	seen := map[string]bool{}
	for _, s := range f.Settings {
		b.fact = "setting " + s.Key
		if !slices.Contains(SettingKeys, s.Key) {
			b.problem("is not a setting a design can state; use one of %s", strings.Join(SettingKeys, ", "))
		}
		if seen[s.Key] {
			b.problem("listed twice")
		}
		seen[s.Key] = true
		if s.Label == "" || len(s.Values) < 2 {
			b.problem("needs a label and at least two values")
		}
		if s.TerraformAttribute == "" && !slices.ContainsFunc(f.Also, func(a alsoIdentity) bool { return a.States[s.Key] != "" }) {
			b.problem("needs a terraform_attribute, unless an identity in also states it")
		}
		b.sources(s.Sources)
		setting := core.ServiceSetting{Key: s.Key, Label: s.Label}
		spellings := map[string]bool{}
		for _, v := range s.Values {
			if v.Value == "" || v.Label == "" {
				b.problem("every value needs a value and a label")
			}
			for _, word := range append([]string{v.Value}, v.Also...) {
				if spellings[strings.ToLower(word)] {
					b.problem("%q is used for two values", word)
				}
				spellings[strings.ToLower(word)] = true
			}
			setting.Values = append(setting.Values, core.SettingValue{Value: v.Value, Label: v.Label, Also: v.Also})
		}
		out = append(out, setting)
	}
	return out
}

func (b *serviceBuilder) accepts(f *serviceFile) []core.AcceptedTraffic {
	b.fact = "accepts"
	if f.Accepts == nil {
		b.problem("is required; write [] if it takes no traffic from code or clients")
	}
	application := false
	var out []core.AcceptedTraffic
	for i, a := range slices.Concat(f.Accepts, f.AcceptsFromNamed) {
		named := i >= len(f.Accepts)
		b.fact = "accepts " + a.Traffic
		if named {
			b.fact = "accepts_from_named_callers " + a.Traffic
		}
		if !slices.Contains(core.TrafficKinds, core.TrafficKind(a.Traffic)) {
			b.problem("traffic must be one of %v", core.TrafficKinds)
		}
		if a.Traffic != string(core.TrafficManagementAPI) {
			application = true
		}
		if a.Conditions == nil {
			b.problem("conditions is required; write [] if there are none")
		}
		entry := core.AcceptedTraffic{Kind: core.TrafficKind(a.Traffic), When: b.when(f, a.When), Conditions: a.Conditions, Except: a.Except, NamedCallersOnly: a.Because, Evidence: b.sources(a.Sources)}
		switch {
		case !named && a.Because != "":
			b.problem("because belongs in accepts_from_named_callers. Anything here is open to all code that is let in")
		case named:
			b.sentence("because", a.Because)
			if entry.Kind == core.TrafficManagementAPI {
				b.problem("this list is about application traffic. Anybody with permission can administer a service")
			}
		}
		for _, earlier := range out[:i] {
			if earlier.Kind == entry.Kind && overlaps(earlier.When, entry.When) {
				b.problem("two entries hold for the same settings")
			}
		}
		entry.Port = b.port("default_port", a.DefaultPort)
		out = append(out, entry)
	}
	b.fact = "administration_only"
	if f.AdministrationOnly == application {
		if application {
			b.problem("is set, but accepts lists application traffic")
		} else {
			b.problem("accepts lists no application traffic. If that is what the pages say, set administration_only: true")
		}
	}
	return out
}

func (b *serviceBuilder) acceptsIfTurnedOn(f *serviceFile, accepts []core.AcceptedTraffic) []core.OptionalTraffic {
	var out []core.OptionalTraffic
	for _, o := range f.AcceptsIfTurnedOn {
		b.fact = "accepts_if_turned_on " + o.Traffic
		entry := core.OptionalTraffic{Kind: core.TrafficKind(o.Traffic), When: b.when(f, o.When), Port: o.Port, Because: o.Because, Evidence: b.sources(o.Sources)}
		if !slices.Contains(core.TrafficKinds, entry.Kind) {
			b.problem("traffic must be one of %v", core.TrafficKinds)
		}
		if entry.Kind == core.TrafficManagementAPI {
			b.problem("this list is about application traffic. Anybody with permission can administer a service")
		}
		if o.Port < 1 || o.Port > 65535 {
			b.problem("port %d is not a port", o.Port)
		}
		b.sentence("because", o.Because)
		if slices.ContainsFunc(accepts, func(a core.AcceptedTraffic) bool { return a.Kind == entry.Kind && overlaps(a.When, entry.When) }) {
			b.problem("accepts already lists this for the same settings")
		}
		out = append(out, entry)
	}
	return out
}

func containsNumber(quote string, n int) bool {
	return regexp.MustCompile(`(^|\D)` + strconv.Itoa(n) + `(\D|$)`).MatchString(quote)
}

// openWording marks a list the page does not claim is complete.
var openWording = regexp.MustCompile(`(?i)\b(such as|for example|includ(e|es|ing)|among others?|and more|and other|and so on|etc)\b|\be\.g\.`)

// openParts has a part of each wording above. Looking for these first is much faster, and nearly every quote is asked.
var openParts = []string{"such as", "for example", "includ", "among other", "and more", "and other", "and so on", "etc", "e.g."}

func hasOpenWording(quote string) bool {
	low := strings.ToLower(quote)
	return slices.ContainsFunc(openParts, func(p string) bool { return strings.Contains(low, p) }) && openWording.MatchString(quote)
}

var refusalWording = regexp.MustCompile(`(?i)\b(not|cannot|only|never|unsupported|no longer|without)\b|n['’]t\b`)

func (b *serviceBuilder) connection(f *serviceFile, c connectionFact) core.DocumentedConnection {
	b.sentence("summary", c.Summary)
	if len(c.To) == 0 && len(c.From) == 0 {
		b.problem("needs to or from")
	}
	if len(c.To) > 0 && len(c.From) > 0 && c.OpenedBy != string(core.OpenerServiceSide) {
		b.problem("has both to and from, so who opens the connection differs by direction. Write two entries")
	}
	b.noRepeats("to", names(c.To))
	b.noRepeats("from", names(c.From))
	if c.Conditions == nil {
		b.problem("conditions is required; write [] if nothing has to be configured")
	}
	switch core.ConnectionOpener(c.OpenedBy) {
	case core.OpenerSource, core.OpenerTarget, core.OpenerServiceSide:
	default:
		b.problem("opened_by must be source, target or service_side, not %q", c.OpenedBy)
	}
	switch core.ConnectionSender(c.SentBy) {
	case core.SenderCustomerCode, core.SenderService:
	default:
		b.problem("sent_by must be customer_code or service, not %q", c.SentBy)
	}
	if c.OpenedBy == string(core.OpenerTarget) && c.SentBy == string(core.SenderService) && len(c.To) > 0 && !slices.ContainsFunc(c.To, func(e otherEnd) bool { kind, _ := e.selector(); return kind != "runs" }) {
		b.problem("only code you run opens this connection, so sent_by is customer_code")
	}
	if len(c.Purpose) > 0 && len(c.OnlyStated) > 0 {
		b.problem("has both purpose and only_when_stated. Write two entries")
	}
	b.purposes(c.purposes())
	if c.MaybeAlso == nil && slices.ContainsFunc(c.Sources, func(s source) bool { return hasOpenWording(s.Quote) }) {
		b.problem("a quote has open wording (such as, for example, including). Say in maybe_also what else it could cover, or write maybe_also: []")
	}
	if slices.ContainsFunc(c.From, func(e otherEnd) bool { kind, _ := e.selector(); return kind == "runs" }) {
		b.problem("from cannot be runs:customer_code. Code that calls this service is what accepts is for")
	}
	others := append(append(slices.Clone(c.To), c.From...), c.MaybeAlso...)
	b.shared(others)
	if slices.ContainsFunc(others, func(e otherEnd) bool { return e.mustMatch() != nil }) && len(c.Conditions) == 0 {
		b.problem("uses same, so a condition has to tell the reader what must match")
	}
	b.noRepeats("except", c.Except)
	if c.OnlyLookup && (len(c.To) == 0 || len(c.From) > 0 || c.OpenedBy != string(core.OpenerServiceSide) || !slices.Equal(c.purposes(), []string{string(core.PurposeRequest)})) {
		b.problem("only_a_lookup is about where a name of this service leads: it needs to without from, opened_by service_side and purpose request")
	}
	b.quoteCovers(append(slices.Clone(c.To), c.From...), c.CoversEnds, c.Sources)
	return core.DocumentedConnection{Mechanism: c.Mechanism, Summary: c.Summary, To: b.ends(c.To), From: b.ends(c.From), MaybeAlso: b.ends(c.MaybeAlso),
		Purposes: c.purposes(), OnlyWhenStated: len(c.OnlyStated) > 0, Opener: core.ConnectionOpener(c.OpenedBy), Sender: core.ConnectionSender(c.SentBy), When: b.when(f, c.When),
		Conditions: c.Conditions, OnlyFor: b.conditionsFor(c), Except: c.Except, SignsIn: c.SignsIn, OnlyLookup: c.OnlyLookup, ExamplePort: b.port("example_port", c.ExamplePort), Evidence: b.sources(c.Sources)}
}

// port reads a port the provider's pages give. It is nil when none is given.
func (b *serviceBuilder) port(key string, p *documentedPort) *core.DocumentedPort {
	if p == nil {
		return nil
	}
	if p.Number < 1 || p.Number > 65535 {
		b.problem("%s %d is not a port", key, p.Number)
	}
	if !slices.ContainsFunc(p.Sources, func(s source) bool { return containsNumber(s.Quote, p.Number) }) {
		b.problem("no quote for %s contains the number %d", key, p.Number)
	}
	return &core.DocumentedPort{Number: p.Number, Evidence: b.sources(p.Sources)}
}

// conditionsFor reads what only some of the other ends need. A condition that names one of several ends says nothing
// about the others, so it has to be written there, where somebody says which ends it is for.
func (b *serviceBuilder) conditionsFor(c connectionFact) []core.EndConditions {
	ends := append(slices.Clone(c.To), c.From...)
	all := b.idsOf(ends)
	named := func(condition string) []string {
		return slices.DeleteFunc(slices.Clone(all), func(id string) bool {
			return b.owner[id] == b.reviewing || !b.directory[id].mentionedIn(condition)
		})
	}
	if len(all) > 1 {
		for _, condition := range c.Conditions {
			if one := named(condition); len(one) > 0 {
				b.problem("the condition %q names %s, and this connection has other ends too. Say in conditions_for which ends it is for", condition, strings.Join(one, ", "))
			}
		}
	}
	var out []core.EndConditions
	for _, only := range c.ConditionsFor {
		if len(only.Ends) == 0 || len(only.Conditions) == 0 {
			b.problem("conditions_for needs both ends and conditions")
		}
		b.noRepeats("conditions_for", only.Ends)
		var ids []string
		for _, name := range only.Ends {
			members := b.idsOf([]otherEnd{{name: name}})
			if len(members) == 0 || slices.ContainsFunc(members, func(id string) bool { return !b.oneOf(ends, id) }) {
				b.problem("conditions_for names %q, which this connection has neither in to nor in from", name)
			}
			ids = append(ids, members...)
		}
		if missing := slices.DeleteFunc(slices.Clone(all), func(id string) bool { return slices.Contains(ids, id) }); len(missing) == 0 {
			for _, condition := range only.Conditions {
				if len(named(condition)) == 0 {
					b.problem("conditions_for gives %q for every end. Write it in conditions", condition)
				}
			}
		}
		out = append(out, core.EndConditions{Ends: refsTo(ids), Conditions: only.Conditions})
	}
	return out
}

// oneOf reports whether these ends cover a service, by its name or by what it is.
func (b *serviceBuilder) oneOf(ends []otherEnd, id string) bool {
	return slices.ContainsFunc(b.idsOf(ends), func(end string) bool {
		kind, value := otherEnd{name: end}.selector()
		owner := b.owner[id]
		switch {
		case end == id:
			return true
		case owner == nil:
			return false
		case kind == "runs":
			return owner.RunsCustomerCode.yes()
		case kind == "accepts":
			return slices.ContainsFunc(owner.Accepts, func(a acceptRecord) bool { return a.Traffic == value })
		}
		return false
	})
}

// refsTo turns ids, and selectors such as accepts:http, into core's form. They hold at any setting.
func refsTo(ids []string) []core.ServiceRef {
	out := make([]core.ServiceRef, len(ids))
	for i, id := range ids {
		switch kind, value := (otherEnd{name: id}).selector(); kind {
		case "accepts":
			out[i] = core.ServiceRef{Accepts: core.TrafficKind(value)}
		case "runs":
			out[i] = core.ServiceRef{RunsCustomerCode: true}
		default:
			out[i] = core.ServiceRef{ID: id}
		}
	}
	return out
}

func (b *serviceBuilder) unsupported(f *serviceFile, n unsupported) core.UnsupportedConnection {
	b.sentence("statement", n.Statement)
	b.sentence("fix", n.Fix)
	if len(n.To) == 0 && len(n.From) == 0 {
		b.problem("needs to or from")
	}
	b.purposes(n.Purpose)
	b.onlyInConnections(append(slices.Clone(n.To), n.From...))
	if slices.ContainsFunc(append(slices.Clone(n.To), n.From...), func(e otherEnd) bool { return strings.HasPrefix(e.name, "accepts:") }) {
		b.problem("a refusal names the services it is about, not accepts:")
	}
	if !slices.ContainsFunc(n.Sources, func(s source) bool { return refusalWording.MatchString(s.Quote) }) {
		b.problem("no quote says no. A page that does not mention something is not a refusal; leave it out")
	}
	b.quoteCovers(append(slices.Clone(n.To), n.From...), n.CoversEnds, n.Sources)
	if n.CoversUnstated != "" {
		b.sentence("covers_unstated_because", n.CoversUnstated)
	}
	return core.UnsupportedConnection{Mechanism: n.Mechanism, Statement: n.Statement, To: b.ends(n.To), From: b.ends(n.From), Purposes: n.Purpose,
		CoversUnstated: n.CoversUnstated != "", When: b.when(f, n.When), Fix: n.Fix, Evidence: b.sources(n.Sources)}
}

func (b *serviceBuilder) closedList(f *serviceFile, l closedList) core.ClosedList {
	b.sentence("summary", l.Summary)
	b.noRepeats("mechanisms", l.Mechanisms)
	if len(l.Mechanisms) == 0 {
		b.problem("mechanisms is required: the connections in this file that the list is about")
	}
	var limitedBy, others []connectionFact
	for _, c := range f.Connections {
		if slices.Contains(l.Mechanisms, c.Mechanism) {
			limitedBy = append(limitedBy, c)
		} else {
			others = append(others, c)
		}
	}
	if len(limitedBy) != len(l.Mechanisms) {
		b.problem("there is no connection with this mechanism in this file")
		return core.ClosedList{}
	}
	out := core.ClosedList{Mechanisms: l.Mechanisms, Summary: l.Summary, When: b.when(f, l.When), Fix: l.Fix, Evidence: b.sources(l.Sources)}
	if len(l.Limits) == 0 {
		b.problem("limits must be to, from or both")
	}
	var limited []otherEnd
	for _, side := range l.Limits {
		switch side {
		case "to":
			out.LimitsTo = true
		case "from":
			out.LimitFrom = true
		default:
			b.problem("limits must be to or from, not %q", side)
		}
	}
	for _, c := range limitedBy {
		if out.LimitsTo {
			limited = append(limited, c.To...)
		}
		if out.LimitFrom {
			limited = append(limited, c.From...)
		}
		limited = append(limited, c.MaybeAlso...)
	}
	if l.Count != len(l.Items) || l.Count == 0 {
		b.problem("count is %d but there are %d items. Count the items on the page", l.Count, len(l.Items))
	}
	if slices.ContainsFunc(l.Sources, func(s source) bool { return hasOpenWording(s.Quote) }) {
		b.problem("the quote has open wording, so the page does not claim the list is complete")
	}
	var listed []otherEnd
	var texts []string
	for _, item := range l.Items {
		if item.Text == "" || (len(item.Services) == 0) != item.NoIdentity {
			b.problem("item %q needs its text from the page, and either services or no_identity: true", item.Text)
		}
		texts = append(texts, item.Text)
		listed = append(listed, item.Services...)
		b.unconfirmed(item.Unconfirmed, l.Sources)
	}
	b.unconfirmed(l.Unconfirmed, l.Sources)
	b.onlyInConnections(listed)
	out.Items = b.ends(listed)
	if len(l.Sources) > 0 {
		list := Citation{File: b.file, Fact: b.fact, URL: l.Sources[0].URL, Quote: l.Sources[0].Quote, Checked: l.Sources[0].Checked, Items: texts, Unconfirmed: l.Unconfirmed}
		for _, s := range l.Sources {
			if s.URL != list.URL {
				b.problem("the list is split over two pages. Cite the page that claims it is complete")
			}
			list.ListQuotes = append(list.ListQuotes, s.Quote)
		}
		b.citations = append(b.citations, list)
	}
	// The list and the connection describe the same thing, so they have to agree.
	want, got := b.idsOf(limited), b.idsOf(listed)
	if !slices.Equal(want, got) {
		b.problem("the items name %v but the connection names %v, counting maybe_also", got, want)
	}
	if s := l.StatedBy; s != nil {
		b.sentence("stated_by because", s.Because)
		b.sentence("fix", l.Fix)
		b.purposes(s.Purpose)
		for _, p := range s.Purpose {
			if !slices.ContainsFunc(limitedBy, func(c connectionFact) bool { return slices.Contains(c.purposes(), p) }) {
				b.problem("stated_by names %s, which is not a purpose of this mechanism", p)
			}
			// Another feature for the same purpose is harmless only if it reaches nothing beyond the list.
			for _, other := range others {
				var beyond []string
				if out.LimitsTo {
					beyond = append(beyond, b.idsOf(other.To)...)
				}
				if out.LimitFrom {
					beyond = append(beyond, b.idsOf(other.From)...)
				}
				if len(beyond) == 0 || !slices.Contains(other.purposes(), p) {
					continue
				}
				beyond = slices.DeleteFunc(append(beyond, names(other.MaybeAlso)...), func(id string) bool { return slices.Contains(got, id) })
				if len(beyond) > 0 {
					b.problem("a design that says %s does not state this mechanism: %s has that purpose too, with %s. Remove it from stated_by", p, other.Mechanism, strings.Join(beyond, ", "))
				}
			}
		}
		out.StatedBy = s.Purpose
	}
	return out
}

func (b *serviceBuilder) idsOf(ends []otherEnd) []string {
	var ids []string
	for _, e := range ends {
		switch kind, value := e.selector(); kind {
		case "group":
			ids = append(ids, b.groups[value].Members...)
		case "":
			ids = append(ids, value)
		default:
			ids = append(ids, e.name)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (b *serviceBuilder) outbound(f *serviceFile, s outboundSurvey, sends map[string]bool) *core.ServiceSurvey {
	b.fact = "outbound_survey"
	b.date(s.Checked)
	out := &core.ServiceSurvey{Checked: s.Checked, Fix: s.Fix}
	found := map[string]bool{}
	for _, class := range slices.Sorted(maps.Keys(s.Covers)) {
		c := s.Covers[class]
		b.fact = "outbound_survey " + class
		if !slices.Contains(core.SurveyClasses(), class) {
			b.problem("is not a kind of traffic a survey covers; use %s", strings.Join(core.SurveyClasses(), ", "))
		}
		if c.Found == nil {
			b.problem("found is required; write [] if the pages show nothing")
		}
		for _, m := range c.Found {
			if !sends[m] {
				b.problem("found names %q, which is not a connection with to in this file", m)
			}
			found[m] = true
		}
		out.Covers = append(out.Covers, class)
		out.Evidence = append(out.Evidence, b.sources(c.Sources)...)
	}
	b.fact = "outbound_survey"
	for _, class := range core.RequiredSurveyClasses() {
		if _, ok := s.Covers[class]; !ok {
			b.problem("covers says nothing about %s. Without all of %s it proves nothing; leave the survey out until then", class, strings.Join(core.RequiredSurveyClasses(), ", "))
		}
	}
	b.allFound(sends, found)
	out.When, out.Exceptions = b.surveyReach(f, s.When, s.Exceptions)
	return out
}

func (b *serviceBuilder) inbound(f *serviceFile, s inboundSurvey, receives map[string]bool) *core.ServiceSurvey {
	b.fact = "inbound_survey"
	b.date(s.Checked)
	out := &core.ServiceSurvey{Checked: s.Checked, Evidence: b.sources(s.Sources)}
	if s.Found == nil {
		b.problem("found is required; write [] if the pages show nothing")
	}
	found := map[string]bool{}
	for _, m := range s.Found {
		if !receives[m] {
			b.problem("found names %q, which is not a connection with from in this file", m)
		}
		found[m] = true
	}
	b.allFound(receives, found)
	out.When, out.Exceptions = b.surveyReach(f, s.When, s.Exceptions)
	return out
}

func (b *serviceBuilder) allFound(recorded, found map[string]bool) {
	for _, m := range slices.Sorted(maps.Keys(recorded)) {
		if !found[m] {
			b.problem("does not list %s, which this file records", m)
		}
	}
}

// surveyReach checks that the settings a survey covers and the ones it excepts are together all of them, so that
// dropping an exception fails instead of turning into a warning.
func (b *serviceBuilder) surveyReach(f *serviceFile, w *when, exceptions []surveyException) (core.SettingMatch, []core.SurveyException) {
	match := b.when(f, w)
	left := map[string][]string{}
	for key := range match {
		for _, v := range f.setting(key).values() {
			if !slices.Contains(match[key], v) {
				left[key] = append(left[key], v)
			}
		}
	}
	if len(match) > 1 {
		b.problem("a survey can depend on one setting only")
	}
	var out []core.SurveyException
	for _, e := range exceptions {
		b.sentence("exception because", e.Because)
		if e.WhenUnstated != "warn" && e.WhenUnstated != "not_assessable" {
			b.problem("exception when_unstated must be warn or not_assessable, not %q", e.WhenUnstated)
		}
		m := b.when(f, e.When)
		if len(m) != 1 {
			b.problem("an exception names the values of one setting")
		}
		for key, values := range m {
			for _, v := range values {
				if !slices.Contains(left[key], v) {
					b.problem("%s %s is both surveyed and excepted, or excepted twice", key, v)
				}
				left[key] = slices.DeleteFunc(left[key], func(x string) bool { return x == v })
			}
		}
		out = append(out, core.SurveyException{When: m, Because: e.Because, WarnWhenUnstated: e.WhenUnstated == "warn", Evidence: b.sources(e.Sources)})
	}
	for _, key := range slices.Sorted(maps.Keys(left)) {
		if len(left[key]) > 0 {
			b.problem("says nothing about %s %s; survey it or add an exception", key, strings.Join(left[key], ", "))
		}
	}
	return match, out
}

func (s *settingRecord) values() []string {
	if s == nil {
		return nil
	}
	out := make([]string, len(s.Values))
	for i, v := range s.Values {
		out[i] = v.Value
	}
	return out
}

// when checks a match against the settings of the file it is about. A service with settings has to say, every
// time, which of them a fact holds for.
func (b *serviceBuilder) when(f *serviceFile, w *when) core.SettingMatch {
	if w == nil {
		if f != nil && len(f.Settings) > 0 {
			b.problem("when is required, because %s has settings; write when: any if they make no difference", f.ID)
		}
		return nil
	}
	if f == nil || len(f.Settings) == 0 {
		b.problem("when is given, but the service has no settings")
		return nil
	}
	if w.any {
		return nil
	}
	for _, key := range slices.Sorted(maps.Keys(w.values)) {
		s := f.setting(key)
		if s == nil {
			b.problem("when names %q, which is not a setting of %s", key, f.ID)
			continue
		}
		if len(w.values[key]) == 0 {
			b.problem("when %s has no values", key)
		}
		b.noRepeats("when "+key, w.values[key])
		for _, v := range w.values[key] {
			if !s.has(v) {
				b.problem("when names %s %q, which is not one of its values", key, v)
			}
			b.usedValue[f.file+"\x00"+key+"\x00"+v] = true
		}
	}
	return w.values
}

func (b *serviceBuilder) ends(ends []otherEnd) []core.ServiceRef {
	var out []core.ServiceRef
	for _, e := range ends {
		switch kind, value := e.selector(); kind {
		case "group":
			g, ok := b.groups[value]
			if !ok {
				b.problem("line %d: group %q is not in %s", e.line, value, groupsName)
			}
			b.usedGroup[value] = true
			anySettings := false
			for _, m := range g.Members {
				ref := core.ServiceRef{ID: m, Same: e.mustMatch()}
				if owner := b.owner[m]; owner != nil && len(owner.Settings) > 0 {
					anySettings = true
					ref.When = b.when(owner, e.when)
				}
				out = append(out, ref)
			}
			if e.when != nil && !anySettings {
				b.problem("line %d: when is given, but no member of %s has settings", e.line, value)
			}
		case "accepts":
			if !slices.Contains(core.TrafficKinds, core.TrafficKind(value)) || value == string(core.TrafficManagementAPI) {
				b.problem("line %d: accepts:%s is not a kind of application traffic", e.line, value)
			}
			b.noWhen(e)
			out = append(out, core.ServiceRef{Accepts: core.TrafficKind(value)})
		case "runs":
			if value != "customer_code" {
				b.problem("line %d: the only such selector is runs:customer_code", e.line)
			}
			b.noWhen(e)
			out = append(out, core.ServiceRef{RunsCustomerCode: true})
		default:
			if b.known(value) {
				out = append(out, core.ServiceRef{ID: value, When: b.when(b.owner[value], e.when), Same: e.mustMatch()})
			}
		}
	}
	return out
}

func names(ends []otherEnd) []string {
	out := make([]string, len(ends))
	for i, e := range ends {
		out[i] = e.name
	}
	return out
}

func (b *serviceBuilder) noWhen(e otherEnd) {
	if e.when != nil || e.same != "" {
		b.problem("line %d: %s cannot have when or same", e.line, e.name)
	}
}

func (b *serviceBuilder) onlyInConnections(ends []otherEnd) {
	for _, e := range ends {
		if e.same != "" {
			b.problem("line %d: same belongs to connections only", e.line)
		}
	}
}

const sameNone = "none"

// mustMatch is the setting both ends must share, in core's form.
func (e otherEnd) mustMatch() []string {
	if e.same == "" || e.same == sameNone {
		return nil
	}
	return []string{e.same}
}

// shared makes a connection between two services that have the same kind of setting say whether the values have to
// match. A copy of a database needs the same engine at both ends; a query across databases does not.
func (b *serviceBuilder) shared(ends []otherEnd) {
	for _, e := range ends {
		kind, value := e.selector()
		ids := []string{value}
		if kind == "group" {
			ids = b.groups[value].Members
		} else if kind != "" {
			continue
		}
		both := map[string]bool{}
		for _, id := range ids {
			if other := b.owner[id]; other != nil {
				for _, s := range other.Settings {
					if b.reviewing.setting(s.Key) != nil {
						both[s.Key] = true
					}
				}
			}
		}
		switch keys := slices.Sorted(maps.Keys(both)); {
		case e.same == "" && len(keys) > 0:
			b.problem("line %d: %s has a setting that %s has too. Write same: %s if both ends must have the same value, or same: none", e.line, e.name, b.reviewing.ID, strings.Join(keys, " or same: "))
		case e.same != "" && e.same != sameNone && !both[e.same]:
			b.problem("line %d: same: %s, but that is not a setting of both services", e.line, e.same)
		case e.same == sameNone && len(keys) == 0:
			b.problem("line %d: same is given, but the two services have no setting in common", e.line)
		}
	}
}

// quoteCovers makes a quote that does not name the other end explain itself.
func (b *serviceBuilder) quoteCovers(ends []otherEnd, because string, sources []source) {
	var unnamed []string
	for _, e := range ends {
		kind, value := e.selector()
		if kind != "" || !slices.ContainsFunc(sources, func(s source) bool { return b.directory[value].mentionedIn(s.Quote) }) {
			unnamed = append(unnamed, e.name)
		}
	}
	if because != "" {
		b.sentence("covers_ends_because", because)
	} else if len(unnamed) > 0 {
		b.problem("no quote names %s. Quote the words that do, or say in covers_ends_because why the quote covers it", strings.Join(unnamed, ", "))
	}
}

// ShortName is a service's name without the company in front, as people say it.
func ShortName(name string) string {
	return strings.TrimPrefix(strings.TrimPrefix(name, "Amazon "), "AWS ")
}

// mentionedIn looks for the service's name as the pages write it: whole words, with their capitals. "backups" is not
// AWS Backup, and "RabbitMQ" is not Amazon MQ.
func (i directoryIdentity) mentionedIn(quote string) bool {
	return hasWords(quote, ShortName(i.Name)) || slices.ContainsFunc(i.AlsoCalled, func(n string) bool { return hasWords(quote, n) || hasWords(quote, n+"s") })
}

func hasWords(text, words string) bool {
	partOfWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for at := 0; words != ""; at++ {
		i := strings.Index(text[at:], words)
		if i < 0 {
			break
		}
		at += i
		before, _ := utf8.DecodeLastRuneInString(text[:at])
		after, _ := utf8.DecodeRuneInString(text[at+len(words):])
		if !partOfWord(before) && !partOfWord(after) {
			return true
		}
	}
	return false
}

func (b *serviceBuilder) purposes(purposes []string) {
	if len(purposes) == 0 {
		b.problem("purpose is required")
	}
	b.noRepeats("purpose", purposes)
	for _, p := range purposes {
		if !slices.Contains(core.ConnectionUses(), p) {
			b.problem("purpose must be one of %s, not %q", strings.Join(core.ConnectionUses(), ", "), p)
		}
	}
}

func (b *serviceBuilder) noRepeats(what string, values []string) {
	seen := map[string]bool{}
	for _, v := range values {
		if seen[v] {
			b.problem("%s lists %q twice", what, v)
		}
		seen[v] = true
	}
}

// sentence checks text that people will read.
func (b *serviceBuilder) sentence(what, text string) {
	if text == "" || strings.TrimSpace(text) != text || !strings.HasSuffix(text, ".") || strings.Contains(text, "TODO") {
		b.problem("%s must be a full sentence ending in a full stop, got %q", what, text)
	}
}

func (b *serviceBuilder) date(day string) {
	if _, err := time.Parse(time.DateOnly, day); err != nil {
		b.problem("checked must be the day somebody read the page, as YYYY-MM-DD, not %q", day)
	}
}

// fewerWords reports whether text has fewer than n words, without making a list of them.
func fewerWords(text string, n int) bool {
	for range strings.FieldsSeq(text) {
		if n--; n <= 0 {
			return false
		}
	}
	return n > 0
}

// sources checks and converts the citations of one fact.
func (b *serviceBuilder) sources(sources []source) []core.ConnectionEvidence {
	if len(sources) == 0 {
		b.problem("sources is required: a url, a quote and the day it was checked")
	}
	out := make([]core.ConnectionEvidence, 0, len(sources))
	for _, s := range sources {
		u, err := url.Parse(s.URL)
		if err != nil || u.Scheme != "https" || u.Host != b.docsHost || u.RawQuery != "" || len(u.Path) < 2 {
			b.problem("url %q is not a page on %s", s.URL, b.docsHost)
		}
		if fewerWords(s.Quote, 5) || strings.TrimSpace(s.Quote) != s.Quote ||
			strings.Contains(s.Quote, "...") || strings.Contains(s.Quote, "…") || strings.Contains(s.Quote, "TODO") {
			b.problem("quote must be one unbroken run of at least five words from the page, got %q", s.Quote)
		}
		b.date(s.Checked)
		b.unconfirmed(s.Unconfirmed, []source{s})
		evidence := core.ConnectionEvidence{URL: s.URL, Quote: s.Quote, Checked: s.Checked}
		if s.Unconfirmed != "" {
			b.lost[evidence] = true
		}
		out = append(out, evidence)
		b.citations = append(b.citations, Citation{File: b.file, Fact: b.fact, URL: s.URL, Quote: s.Quote, Checked: s.Checked, Unconfirmed: s.Unconfirmed})
	}
	return out
}

func overlaps(a, b core.SettingMatch) bool {
	for key, values := range a {
		if other, ok := b[key]; ok && !slices.ContainsFunc(values, func(v string) bool { return slices.Contains(other, v) }) {
			return false
		}
	}
	return true
}

// checkUnused finds settings values and groups that nothing depends on: they are either a fact somebody forgot to
// write, or noise.
func (b *serviceBuilder) checkUnused(raw rawServices) {
	for i := range raw.files {
		f := &raw.files[i]
		for _, s := range f.Settings {
			b.file, b.fact = f.file, "setting "+s.Key
			for _, v := range s.Values {
				if !b.usedValue[f.file+"\x00"+s.Key+"\x00"+v.Value] {
					b.problem("nothing says what happens with %q", v.Value)
				}
			}
		}
	}
	b.file = groupsName
	for _, g := range raw.groups {
		if b.fact = g.Name; !b.usedGroup[g.Name] {
			b.problem("no record uses this group")
		}
	}
}

// checkTogether looks for facts in different files that contradict each other.
func (b *serviceBuilder) checkTogether(services []core.CatalogueService) {
	byID := make(map[string]core.CatalogueService, len(services))
	for _, s := range services {
		byID[s.ID] = s
	}
	refused := map[string]int{} // how many files list each not_supported mechanism
	type fact struct{ mechanism, from, to string }
	recorded := map[fact]string{}
	done := map[*core.ServiceRecord]bool{}
	for _, s := range services {
		if s.Record == nil || done[s.Record] {
			continue
		}
		done[s.Record] = true
		for _, c := range s.Record.Connections {
			for _, pair := range [][2][]core.ServiceRef{{{{ID: s.ID}}, c.To}, {c.From, {{ID: s.ID}}}} {
				for _, from := range pair[0] {
					for _, to := range pair[1] {
						if from.ID == "" || to.ID == "" {
							continue
						}
						f := fact{c.Mechanism, from.ID, to.ID}
						if first, ok := recorded[f]; ok && first != s.Record.ID {
							b.file, b.fact = b.owner[s.ID].file, "connection "+c.Mechanism
							b.problem("the same connection from %s to %s is already recorded for %s", f.from, f.to, first)
						}
						recorded[f] = s.Record.ID
					}
				}
			}
		}
		for _, n := range s.Record.NotSupported {
			refused[n.Mechanism]++
			b.file, b.fact = b.owner[s.ID].file, "not_supported "+n.Mechanism
			if s.Record.RunsCustomerCode.Yes {
				for _, to := range n.To {
					b.mustExcept(byID[to.ID], n.Mechanism)
				}
			}
			for _, from := range n.From {
				if from.RunsCustomerCode || (byID[from.ID].Record != nil && byID[from.ID].Record.RunsCustomerCode.Yes) {
					b.mustExcept(s, n.Mechanism)
				}
			}
			for _, to := range n.To {
				b.refusalStands(n, s, byID[to.ID], n.When, to.When)
			}
			for _, from := range n.From {
				b.refusalStands(n, byID[from.ID], s, from.When, n.When)
			}
		}
	}
	for _, s := range services {
		if s.Record == nil {
			continue
		}
		known := func(fact string, except []string) {
			for _, m := range except {
				b.file, b.fact = b.owner[s.ID].file, fact
				switch refused[m] {
				case 0:
					b.problem("except names %q, which no file lists as not_supported", m)
				case 1:
				default:
					b.problem("except names %q, which %d files list as not_supported. If one were deleted nobody would notice, so give each its own name", m, refused[m])
				}
			}
		}
		for _, a := range s.Record.Accepts {
			known("accepts "+string(a.Kind), a.Except)
		}
		for _, c := range s.Record.Connections {
			known("connection "+c.Mechanism, c.Except)
		}
	}
}

// refusalStands checks a refusal against every connection recorded between the same two services for the same
// purpose. One that names the pair contradicts it. One about a kind of service (accepts: or runs:) has to except it.
func (b *serviceBuilder) refusalStands(n core.UnsupportedConnection, from, to core.CatalogueService, fromWhen, toWhen core.SettingMatch) {
	covers := func(r core.ServiceRef, other core.CatalogueService) bool {
		return other.Record != nil && ((r.RunsCustomerCode && other.Record.RunsCustomerCode.Yes) || (r.Accepts != "" &&
			slices.ContainsFunc(other.Record.Accepts, func(a core.AcceptedTraffic) bool { return a.Kind == r.Accepts })))
	}
	check := func(owner, other core.CatalogueService, ownWhen, otherWhen core.SettingMatch, refs func(core.DocumentedConnection) []core.ServiceRef) {
		if owner.Record == nil {
			return
		}
		for _, c := range owner.Record.Connections {
			if !slices.ContainsFunc(c.Purposes, func(p string) bool { return slices.Contains(n.Purposes, p) }) {
				continue
			}
			for _, r := range refs(c) {
				switch {
				case r.ID == other.ID && overlaps(c.When, ownWhen) && overlaps(r.When, otherWhen):
					b.problem("connection %s of %s records %s to %s for the same purpose, so this is not a refusal", c.Mechanism, owner.ID, from.ID, to.ID)
				case covers(r, other) && !slices.Contains(c.Except, n.Mechanism):
					b.problem("connection %s of %s covers %s to %s. Add %s to its except list, or this refusal and that connection contradict each other",
						c.Mechanism, owner.ID, from.ID, to.ID, n.Mechanism)
				}
			}
		}
	}
	check(from, to, fromWhen, toWhen, func(c core.DocumentedConnection) []core.ServiceRef { return c.To })
	check(to, from, toWhen, fromWhen, func(c core.DocumentedConnection) []core.ServiceRef { return c.From })
}

// mustExcept keeps the general rule (code can call whatever is accepted) from covering up a cited refusal, now or
// after somebody deletes the refusal.
func (b *serviceBuilder) mustExcept(target core.CatalogueService, mechanism string) {
	if target.Record == nil {
		return
	}
	for _, a := range target.Record.Accepts {
		if a.Kind != core.TrafficManagementAPI && a.NamedCallersOnly == "" && !slices.Contains(a.Except, mechanism) {
			b.problem("%s accepts %s from any code. Add %s to its except list, or this refusal and that rule contradict each other", target.ID, a.Kind, mechanism)
		}
	}
}
