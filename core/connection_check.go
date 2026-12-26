package core

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
)

// One evaluator answers "can this service send to that one" (ADR-009). Rules it keeps:
//   - An arrow shows where data flows. Who opens the connection is part of the answer, never a reason to refuse.
//   - "Not supported" needs the provider saying no, or a complete list for the exact mechanism the design states.
//     A refusal of one purpose says nothing about the others.
//   - "No documented way" needs a dated survey of the sender and of the receiver.
//   - A mechanism can ask for its purpose to be stated. An arrow without a purpose is judged as if the mechanism were
//     not there, whatever the answer is, and the answer always says how to state it.
//   - Everything else that is not known is not_assessable.

// ConnectionVerdict is the one answer to a connection question.
type ConnectionVerdict string

const (
	ConnectionPossible         ConnectionVerdict = "possible"
	ConnectionNoDocumentedPath ConnectionVerdict = "no_documented_path"
	ConnectionNotSupported     ConnectionVerdict = "not_supported"
	ConnectionNotAssessable    ConnectionVerdict = "not_assessable"
	ConnectionNotTraffic       ConnectionVerdict = "not_traffic"
)

// ConnectionEnd is one end of an arrow. A setting missing from Settings is not stated; one with an empty value is
// stated in a way that could not be read.
type ConnectionEnd struct {
	ServiceID string
	Settings  map[string]string
}

// ConnectionQuestion is an arrow to judge. Purpose is empty when the design does not say.
type ConnectionQuestion struct {
	Source, Target ConnectionEnd
	Edge           EdgeType
	Purpose        string
	// ByResource: the design has a resource that is this connection, such as an event source mapping, so it says how the
	// two are joined. A way that counts only when somebody states its purpose goes by other resources, and does not count.
	ByResource bool
}

// ConnectionCheck is the answer.
type ConnectionCheck struct {
	Verdict    ConnectionVerdict `json:"verdict" jsonschema:"enum=possible,enum=no_documented_path,enum=not_supported,enum=not_assessable,enum=not_traffic"`
	Reason     string            `json:"reason"`
	Conditions []string          `json:"conditions,omitempty"`
	// Fix says what to do about a no_documented_path or not_supported answer.
	Fix string `json:"fix,omitempty"`
	// Checked is the day the evidence behind a no_documented_path or not_supported answer was last read.
	Checked  string               `json:"checked,omitempty"`
	Evidence []ConnectionEvidence `json:"evidence,omitempty"`
	Purposes []string             `json:"purposes,omitempty"`
	Opener   ConnectionOpener     `json:"opener,omitempty" jsonschema:"enum=source,enum=target,enum=service_side,enum=unknown,description=Who opens the connection. unknown: the documented ways differ."`
	// Ways lists every documented mechanism that fits, each with its own opener and conditions.
	Ways []ConnectionWay `json:"ways,omitempty"`
	// Ports are documented defaults, offered as suggestions and tagged assumed.
	Ports []SuggestedPort `json:"ports,omitempty"`
	Hint  string          `json:"hint,omitempty"`
	// MissingSettings are the design choices that would settle the answer.
	MissingSettings []MissingSetting `json:"missing_settings,omitempty"`
	Provenance      Provenance       `json:"provenance"`
}

// ConnectionWay is one documented mechanism.
type ConnectionWay struct {
	Mechanism  string               `json:"mechanism"`
	Summary    string               `json:"summary"`
	Purposes   []string             `json:"purposes"`
	Opener     ConnectionOpener     `json:"opener"`
	Sender     ConnectionSender     `json:"sender"`
	Conditions []string             `json:"conditions,omitempty"`
	OnlyIf     string               `json:"only_if,omitempty"`
	Evidence   []ConnectionEvidence `json:"evidence"`
	onlyLookup bool
	example    *DocumentedPort
}

// SuggestedPort is a documented default port of the side being called.
type SuggestedPort struct {
	Number     int                  `json:"number"`
	Protocol   string               `json:"protocol" jsonschema:"enum=tcp,enum=udp"`
	Evidence   []ConnectionEvidence `json:"evidence"`
	Provenance Provenance           `json:"provenance"`
}

// MissingSetting names a setting the design should state, and its choices.
type MissingSetting struct {
	End       string                 `json:"end"` // source or target
	ServiceID string                 `json:"service_id"`
	Key       string                 `json:"key"`
	Label     string                 `json:"label"`
	Values    []MissingSettingChoice `json:"values"`
}

// MissingSettingChoice is one value and the answer it would give.
type MissingSettingChoice struct {
	Value   string            `json:"value"`
	Label   string            `json:"label"`
	Verdict ConnectionVerdict `json:"verdict,omitempty"`
}

const defaultConnectionFix = "Put a function or application between them."

// unknownSetting stands for a value that could not be read. It matches no list, only facts that hold whatever the
// setting is. A value that was read but that nobody reviewed is worse: no fact is known to hold for it.
const unknownSetting = "\x00"

// CheckConnection answers one connection question. It is a pure function of its arguments.
func CheckConnection(cat ServiceCatalogue, q ConnectionQuestion) ConnectionCheck {
	key := ""
	if cat.asked != nil {
		key = fmt.Sprintf("%#v", q) // fmt prints a map in key order
		if known, ok := cat.asked[key]; ok {
			return known
		}
	}
	out, e := weighConnection(cat, q)
	if e != nil {
		out.Hint = e.hint(out.Verdict)
	}
	out.Provenance = connectionProvenance(q)
	if cat.asked != nil {
		cat.asked[key] = out
	}
	return out
}

// CheckConnectionWithoutHint gives the same answer, but for its Hint, which is empty. Looking for a hint is a third of the
// work, and who compares many answers with each other does not read it.
func CheckConnectionWithoutHint(cat ServiceCatalogue, q ConnectionQuestion) ConnectionCheck {
	out, _ := weighConnection(cat, q)
	out.Provenance = connectionProvenance(q)
	return out
}

func connectionProvenance(q ConnectionQuestion) Provenance {
	return NewProvenance(KindDerived, "connection_check:"+q.Source.ServiceID+"->"+q.Target.ServiceID)
}

// weighConnection gives the answer, and what can look for its hint when there may be one.
func weighConnection(cat ServiceCatalogue, q ConnectionQuestion) (ConnectionCheck, *connectionEvaluation) {
	switch q.Edge {
	case EdgeTypeDependsOn:
		return notTraffic("This arrow says one part needs another. It does not carry traffic."), nil
	case EdgeTypeContainedIn:
		return notTraffic("This arrow says one part sits inside another. It does not carry traffic."), nil
	case EdgeTypeRoutesTo, EdgeTypeReadsWrites, EdgeTypeAuthenticatesVia, EdgeTypeReplicatesTo:
	default:
		return cannotSay(fmt.Sprintf("Preflight does not know the connection type %q.", string(q.Edge))), nil
	}
	if q.Purpose != "" && !slices.Contains(connectionUses, q.Purpose) {
		return cannotSay(fmt.Sprintf("Preflight does not know the connection purpose %q.", q.Purpose)), nil
	}
	purpose := q.Purpose
	if q.Edge == EdgeTypeReplicatesTo {
		if purpose != "" && purpose != useReplication {
			return cannotSay(fmt.Sprintf("The arrow is drawn as replication, but its purpose is %s. Choose one.", useWords(purpose))), nil
		}
		purpose = useReplication
	}

	src, srcOK := cat.Service(q.Source.ServiceID)
	dst, dstOK := cat.Service(q.Target.ServiceID)
	// Network parts and identities are judged elsewhere unless somebody wrote down a specific fact about them.
	specificOnly := q.Edge == EdgeTypeAuthenticatesVia || (srcOK && src.Role != "") || (dstOK && dst.Role != "")
	if !specificOnly {
		if msg := unknownEnds(q, srcOK, dstOK); msg != "" {
			return cannotSay(msg), nil
		}
	}

	e := connectionEvaluation{src: src, dst: dst, purpose: purpose, byResource: q.ByResource, signIn: q.Edge == EdgeTypeAuthenticatesVia, specificOnly: specificOnly}
	e.choices = append(settingChoices("source", src, q.Source.Settings), settingChoices("target", dst, q.Target.Settings)...)
	worlds := e.worlds()
	results := make([]connectionResult, len(worlds))
	for i, w := range worlds {
		results[i] = e.judge(w)
	}
	if specificOnly && !slices.ContainsFunc(results, func(r connectionResult) bool { return r.verdict != ConnectionNotTraffic }) {
		return notTraffic(e.notTrafficReason(srcOK, dstOK)), nil
	}
	out := e.combine(worlds, results)
	if out.Verdict == ConnectionNotTraffic {
		return out, nil
	}
	return out, &e
}

func notTraffic(reason string) ConnectionCheck {
	return ConnectionCheck{Verdict: ConnectionNotTraffic, Reason: reason}
}

func cannotSay(reason string) ConnectionCheck {
	return ConnectionCheck{Verdict: ConnectionNotAssessable, Reason: reason}
}

func unknownEnds(q ConnectionQuestion, srcOK, dstOK bool) string {
	describe := func(id string) string {
		if id == "" {
			return "a part that names no service"
		}
		return fmt.Sprintf("%q, which is not in the service catalogue", id)
	}
	switch {
	case srcOK && dstOK:
		return ""
	case !srcOK && !dstOK:
		return "Preflight cannot check this: neither end is a service it knows."
	case !srcOK:
		return "Preflight cannot check this: it starts at " + describe(q.Source.ServiceID) + "."
	default:
		return "Preflight cannot check this: it ends at " + describe(q.Target.ServiceID) + "."
	}
}

// connectionEvaluation is one question with its ends looked up.
type connectionEvaluation struct {
	src, dst     CatalogueService
	purpose      string
	byResource   bool
	signIn       bool
	specificOnly bool
	choices      []settingChoice
}

// settingChoice is one setting of one end and the values it may have: one when stated, all of them when not.
type settingChoice struct {
	end     string
	service CatalogueService
	setting ServiceSetting
	values  []string
	// unreviewed is a value the design states and nobody reviewed, in the design's words.
	unreviewed string
}

func (c settingChoice) open() bool { return len(c.values) > 1 }

// settled means the design says which value it is.
func (c settingChoice) settled() bool { return !c.open() && c.values[0] != unknownSetting }

func settingChoices(end string, s CatalogueService, stated map[string]string) []settingChoice {
	if s.Record == nil {
		return nil
	}
	out := make([]settingChoice, 0, len(s.Record.Settings))
	for _, setting := range s.Record.Settings {
		c := settingChoice{end: end, service: s, setting: setting}
		raw, isStated := stated[setting.Key]
		value := setting.normalise(raw)
		own, isOwn := s.States[setting.Key]
		switch {
		// A design that contradicts what the identity itself says cannot be read either way.
		case raw != "" && (value == unknownSetting || (isOwn && value != own)):
			c.values, c.unreviewed = []string{unknownSetting}, raw
		case isOwn:
			c.values = []string{own}
		case isStated:
			c.values = []string{value}
		default:
			for _, v := range setting.Values {
				c.values = append(c.values, v.Value)
			}
		}
		out = append(out, c)
	}
	return out
}

func (s ServiceSetting) normalise(raw string) string {
	for _, v := range s.Values {
		if strings.EqualFold(v.Value, raw) || slices.ContainsFunc(v.Also, func(a string) bool { return strings.EqualFold(a, raw) }) {
			return v.Value
		}
	}
	return unknownSetting
}

func (s ServiceSetting) valueLabel(value string) string {
	for _, v := range s.Values {
		if v.Value == value {
			return v.Label
		}
	}
	return value
}

// connectionWorld is one combination of settings, by index into the evaluation's choices.
type connectionWorld []string

// worlds lists every combination of the settings the design leaves open, in catalogue order.
func (e connectionEvaluation) worlds() []connectionWorld {
	out := []connectionWorld{{}}
	for _, c := range e.choices {
		next := make([]connectionWorld, 0, len(out)*len(c.values))
		for _, w := range out {
			for _, v := range c.values {
				next = append(next, append(slices.Clone(w), v))
			}
		}
		out = next
	}
	return out
}

// settings reads one end's settings out of a world.
func (e connectionEvaluation) settings(w connectionWorld, end string) map[string]string {
	var out map[string]string // most services have none
	for i, c := range e.choices {
		if c.end == end {
			if out == nil {
				out = map[string]string{}
			}
			out[c.setting.Key] = w[i]
		}
	}
	return out
}

func (m SettingMatch) holds(settings map[string]string) bool {
	if len(m) == 0 { // nearly every fact, and this is asked more often than anything else
		return true
	}
	for key, values := range m {
		if !slices.Contains(values, settings[key]) {
			return false
		}
	}
	return true
}

// connectionResult is the answer for one combination of settings.
type connectionResult struct {
	verdict  ConnectionVerdict
	ways     []ConnectionWay
	ports    []SuggestedPort
	reason   string
	detail   string
	fix      string
	checked  string
	evidence []ConnectionEvidence
	// exception is set when only a named survey exception stops this from being no_documented_path.
	exception bool
}

// worldEnds is both ends with the settings of one world.
type worldEnds struct {
	src, dst                 CatalogueService
	srcSettings, dstSettings map[string]string
	// settled holds the settings the design states at both ends.
	settled map[string]bool
	// acrossClouds lets a rule about a kind of service reach another provider's services, to find out whether that is all
	// that keeps the ends apart.
	acrossClouds bool
}

func (x worldEnds) differentClouds() bool { return x.src.Provider != x.dst.Provider }

func (x worldEnds) differentCloudsReason() string {
	return fmt.Sprintf("%s and %s belong to different clouds. Preflight has not reviewed connections between clouds.", x.src.Name, x.dst.Name)
}

func (r ServiceRef) matches(s CatalogueService, settings map[string]string) bool {
	switch {
	case r.ID != "":
		return r.ID == s.ID && r.When.holds(settings)
	case r.RunsCustomerCode:
		return s.Record != nil && s.Record.RunsCustomerCode.Yes
	default:
		return s.Record != nil && slices.ContainsFunc(s.Record.Accepts, func(a AcceptedTraffic) bool {
			return a.Kind == r.Accepts && a.When.holds(settings)
		})
	}
}

func refsMatch(refs []ServiceRef, s CatalogueService, settings map[string]string) bool {
	return slices.ContainsFunc(refs, func(r ServiceRef) bool { return r.matches(s, settings) })
}

// joins reports whether refs cover the other end in this world. Two ends that have to share a setting fail only when
// the design says they do not: while either is open, the fact holds and its conditions say what must match. A fact about
// a kind of service, such as your own code, is about the services of the provider that states it.
func (x worldEnds) joins(refs []ServiceRef, other CatalogueService, others map[string]string) bool {
	return slices.ContainsFunc(refs, func(r ServiceRef) bool {
		return (r.ID != "" || !x.differentClouds() || x.acrossClouds) && r.matches(other, others) && !slices.ContainsFunc(r.Same, func(key string) bool {
			return x.settled[key] && x.srcSettings[key] != x.dstSettings[key]
		})
	})
}

func refsName(refs []ServiceRef, s CatalogueService) bool {
	return slices.ContainsFunc(refs, func(r ServiceRef) bool { return r.ID == s.ID })
}

func (e connectionEvaluation) ends(w connectionWorld) worldEnds {
	x := worldEnds{src: e.src, dst: e.dst, srcSettings: e.settings(w, "source"), dstSettings: e.settings(w, "target")}
	if len(e.choices) > 0 {
		x.settled = map[string]bool{}
	}
	for _, c := range e.choices {
		before, seen := x.settled[c.setting.Key]
		x.settled[c.setting.Key] = c.settled() && (before || !seen)
	}
	return x
}

// excepted reports whether a refusal between these two services, at any settings, switches a general rule off.
func (x worldEnds) excepted(except []string) bool {
	return slices.ContainsFunc(except, func(mechanism string) bool {
		refuses := func(r *ServiceRecord, other CatalogueService, ends func(UnsupportedConnection) []ServiceRef) bool {
			return r != nil && slices.ContainsFunc(r.NotSupported, func(n UnsupportedConnection) bool {
				return n.Mechanism == mechanism && namesEnd(ends(n), other)
			})
		}
		return refuses(x.src.Record, x.dst, func(n UnsupportedConnection) []ServiceRef { return n.To }) ||
			refuses(x.dst.Record, x.src, func(n UnsupportedConnection) []ServiceRef { return n.From })
	})
}

func (e connectionEvaluation) wants(purposes []string) bool {
	return e.purpose == "" || slices.Contains(purposes, e.purpose)
}

// counts reports whether a mechanism can answer the question.
func (e connectionEvaluation) counts(c DocumentedConnection) bool {
	return e.wants(c.Purposes) && (!c.OnlyWhenStated || (e.purpose != "" && !e.byResource))
}

// unstated lists the mechanisms that would count if the arrow stated their purpose.
func (e connectionEvaluation) unstated(x worldEnds) []DocumentedConnection {
	if e.purpose != "" || e.byResource {
		return nil
	}
	return x.documented(func(c DocumentedConnection) bool { return c.OnlyWhenStated && (!e.signIn || c.SignsIn) })
}

// documented lists the cited mechanisms that join the two ends in this direction and that the question is about.
// A fact that names the other end replaces one that only covers its kind and serves the same purpose.
func (x worldEnds) documented(asked func(DocumentedConnection) bool) []DocumentedConnection {
	var named, general []DocumentedConnection
	add := func(c DocumentedConnection, refs []ServiceRef, other CatalogueService, others map[string]string) {
		if !asked(c) {
			return
		}
		c.Conditions, c.OnlyFor = c.conditionsFor(other), nil
		if refsName(refs, other) {
			named = append(named, c)
		} else if !x.excepted(c.Except) && ruleHolds(refs, other, others) {
			if c.Purposes = purposesByRule(c, other); len(c.Purposes) > 0 && asked(c) {
				general = append(general, c)
			}
		}
	}
	if r := x.src.Record; r != nil {
		for i := range r.Connections { // most do not join these two, and a copy of each would cost more than the look
			if c := &r.Connections[i]; c.When.holds(x.srcSettings) && x.joins(c.To, x.dst, x.dstSettings) {
				add(*c, c.To, x.dst, x.dstSettings)
			}
		}
	}
	if r := x.dst.Record; r != nil {
		for i := range r.Connections {
			if c := &r.Connections[i]; c.When.holds(x.dstSettings) && x.joins(c.From, x.src, x.srcSettings) {
				add(*c, c.From, x.src, x.srcSettings)
			}
		}
	}
	for _, g := range general {
		if !slices.ContainsFunc(named, func(n DocumentedConnection) bool { return sharePurpose(n.Purposes, g.Purposes) }) {
			named = append(named, g)
		}
	}
	return named
}

// ruleHolds reports whether a general end, such as anything that takes HTTPS, really covers a service. What only named
// callers can use is not open to a caller that merely speaks the protocol.
func ruleHolds(refs []ServiceRef, s CatalogueService, settings map[string]string) bool {
	return slices.ContainsFunc(refs, func(r ServiceRef) bool {
		return r.matches(s, settings) && (r.Accepts == "" || slices.ContainsFunc(s.Record.Accepts, func(a AcceptedTraffic) bool {
			return a.Kind == r.Accepts && a.NamedCallersOnly == "" && a.When.holds(settings)
		}))
	})
}

// purposesByRule is what a general rule can be for with this service at the other end. Code that runs only in jobs may
// read a queue, but a rule about code does not say that an event starts the job.
func purposesByRule(c DocumentedConnection, other CatalogueService) []string {
	if other.Record == nil || !other.Record.RunsCustomerCode.OnlyInJobs {
		return c.Purposes
	}
	return slices.DeleteFunc(slices.Clone(c.Purposes), func(p string) bool { return p == useEvent })
}

// ruleFallsShort finds a general rule that covers the other end on paper only, and says what is missing.
func (x worldEnds) ruleFallsShort(asked func(DocumentedConnection) bool) (connectionResult, bool) {
	look := func(owner, other CatalogueService, own, others map[string]string, end func(*DocumentedConnection) []ServiceRef) (connectionResult, bool) {
		if owner.Record == nil || other.Record == nil {
			return connectionResult{}, false
		}
		for i := range owner.Record.Connections {
			c := &owner.Record.Connections[i]
			refs := end(c)
			if !c.When.holds(own) || !x.joins(refs, other, others) || !asked(*c) || refsName(refs, other) || x.excepted(c.Except) {
				continue
			}
			reason := fmt.Sprintf("%s runs your code only after something starts it. Preflight has no record that %s can.", other.Name, owner.Name)
			if !ruleHolds(refs, other, others) {
				i := slices.IndexFunc(other.Record.Accepts, func(a AcceptedTraffic) bool {
					return a.When.holds(others) && slices.ContainsFunc(refs, func(r ServiceRef) bool { return r.Accepts == a.Kind })
				})
				reason = fmt.Sprintf("%s %s Preflight has no record that %s can.", c.Summary, other.Record.Accepts[i].NamedCallersOnly, owner.Name)
			}
			return connectionResult{verdict: ConnectionNotAssessable, reason: reason, evidence: c.Evidence}, true
		}
		return connectionResult{}, false
	}
	if r, ok := look(x.src, x.dst, x.srcSettings, x.dstSettings, func(c *DocumentedConnection) []ServiceRef { return c.To }); ok {
		return r, true
	}
	return look(x.dst, x.src, x.dstSettings, x.srcSettings, func(c *DocumentedConnection) []ServiceRef { return c.From })
}

func sharePurpose(a, b []string) bool {
	return slices.ContainsFunc(a, func(p string) bool { return slices.Contains(b, p) })
}

// maybeOpenEnded returns a mechanism that the question is about and whose own wording leaves this other end open.
func (x worldEnds) maybeOpenEnded(asked func(DocumentedConnection) bool) (DocumentedConnection, bool) {
	if r := x.src.Record; r != nil {
		for i := range r.Connections {
			if c := &r.Connections[i]; len(c.To) > 0 && c.When.holds(x.srcSettings) && x.joins(c.MaybeAlso, x.dst, x.dstSettings) && asked(*c) {
				return *c, true
			}
		}
	}
	if r := x.dst.Record; r != nil {
		for i := range r.Connections {
			if c := &r.Connections[i]; len(c.From) > 0 && c.When.holds(x.dstSettings) && x.joins(c.MaybeAlso, x.src, x.srcSettings) && asked(*c) {
				return *c, true
			}
		}
	}
	return DocumentedConnection{}, false
}

func (x worldEnds) unsupported() []UnsupportedConnection {
	var out []UnsupportedConnection
	if r := x.src.Record; r != nil {
		for _, n := range r.NotSupported {
			if n.When.holds(x.srcSettings) && x.joins(n.To, x.dst, x.dstSettings) {
				out = append(out, n)
			}
		}
	}
	if r := x.dst.Record; r != nil {
		for _, n := range r.NotSupported {
			if n.When.holds(x.dstSettings) && x.joins(n.From, x.src, x.srcSettings) {
				out = append(out, n)
			}
		}
	}
	return out
}

// unconfirmed says why nobody can answer this very question at the moment, or "".
func (e connectionEvaluation) unconfirmed(x worldEnds) string {
	for _, u := range x.src.Unconfirmed {
		if u.To == x.dst.ID && u.SignIn == e.signIn && u.ByResource == e.byResource && slices.Contains(u.Purposes, e.purpose) && u.When.holds(x.srcSettings) && u.ToWhen.holds(x.dstSettings) {
			return u.Reason
		}
	}
	return ""
}

func (e connectionEvaluation) judge(w connectionWorld) connectionResult {
	x := e.ends(w)
	if reason := e.unconfirmed(x); reason != "" {
		return connectionResult{verdict: ConnectionNotAssessable, reason: reason}
	}

	asked := func(c DocumentedConnection) bool { return e.counts(c) && (!e.signIn || c.SignsIn) }
	var ways []ConnectionWay
	for _, c := range x.documented(asked) {
		ways = append(ways, ConnectionWay{Mechanism: c.Mechanism, Summary: c.Summary, Purposes: sortedUnique(c.Purposes),
			Opener: c.Opener, Sender: c.Sender, Conditions: c.Conditions, Evidence: c.Evidence, onlyLookup: c.OnlyLookup, example: c.ExamplePort})
	}
	unreviewed := e.unreviewedReason()
	if e.specificOnly {
		if x.acrossClouds = x.differentClouds(); x.acrossClouds && len(x.documented(asked)) > 0 {
			return connectionResult{verdict: ConnectionNotAssessable, reason: x.differentCloudsReason()}
		}
		switch {
		case len(ways) == 0:
			return connectionResult{verdict: ConnectionNotTraffic}
		case unreviewed != "":
			return connectionResult{verdict: ConnectionNotAssessable, reason: unreviewed}
		}
		return e.possible(x, ways)
	}
	if unreviewed != "" {
		return connectionResult{verdict: ConnectionNotAssessable, reason: unreviewed}
	}

	unreadable := slices.Contains(w, unknownSetting)
	var refused, refusedPartly *UnsupportedConnection
	if len(ways) == 0 && !unreadable {
		for _, n := range x.unsupported() {
			switch {
			case !e.wants(n.Purposes):
			case e.purpose != "" || n.CoversUnstated || !slices.ContainsFunc(applicationUses, func(u string) bool { return !slices.Contains(n.Purposes, u) }):
				if refused == nil {
					refused = &n
				}
			case refusedPartly == nil:
				refusedPartly = &n
			}
		}
	}
	// A record of code calling this very service says more than the general rule does.
	if refused == nil && refusedPartly == nil && !slices.ContainsFunc(ways, func(w ConnectionWay) bool { return w.Sender == SenderCustomerCode && w.Opener == OpenerSource }) {
		ways = append(ways, e.customerCodeWays(x)...)
	}
	switch {
	case len(ways) > 0:
		return e.possible(x, ways)
	case unreadable:
		return connectionResult{verdict: ConnectionNotAssessable, reason: e.unreadableReason(w)}
	case refused != nil:
		return refused.result()
	}
	r := e.nothingDocumented(x)
	if refusedPartly == nil {
		return r
	}
	if r.verdict != ConnectionNotAssessable {
		return refusedPartly.result()
	}
	words := make([]string, len(refusedPartly.Purposes))
	for i, u := range refusedPartly.Purposes {
		words[i] = useWords(u)
	}
	return connectionResult{verdict: ConnectionNotAssessable, evidence: refusedPartly.Evidence,
		reason: fmt.Sprintf("%s That is about %s. The design does not say what this connection is for, and Preflight cannot rule out the rest.", refusedPartly.Statement, joinWith(words, "and"))}
}

func (n UnsupportedConnection) result() connectionResult {
	return connectionResult{verdict: ConnectionNotSupported, reason: n.Statement, fix: n.Fix, checked: oldestCheck(n.Evidence), evidence: n.Evidence}
}

// nothingDocumented decides between a refusal, a warning and "cannot say" when no record and no rule joins the ends.
func (e connectionEvaluation) nothingDocumented(x worldEnds) connectionResult {
	if r, ok := x.ruleFallsShort(e.counts); ok {
		return r
	}
	if c, ok := x.maybeOpenEnded(e.counts); ok {
		return connectionResult{verdict: ConnectionNotAssessable, evidence: c.Evidence, exception: e.noWayFound(x).exception,
			reason: c.Summary + " The provider does not list every service this works with, and Preflight has no record for this pair."}
	}
	if r, ok := e.closedList(x); ok {
		return r
	}
	return e.noWayFound(x)
}

func (e connectionEvaluation) possible(x worldEnds, ways []ConnectionWay) connectionResult {
	r := connectionResult{verdict: ConnectionPossible, ways: ways}
	var ports []SuggestedPort
	for _, w := range ways {
		switch w.Opener {
		case OpenerSource:
			ports = append(ports, suggestedPorts(x.dst, x.dstSettings)...)
		case OpenerTarget:
			ports = append(ports, suggestedPorts(x.src, x.srcSettings)...)
		}
	}
	r.ports = eachPortOnce(ports)
	return r
}

func eachPortOnce(ports []SuggestedPort) []SuggestedPort {
	slices.SortStableFunc(ports, func(a, b SuggestedPort) int {
		return cmp.Or(cmp.Compare(a.Number, b.Number), cmp.Compare(a.Protocol, b.Protocol))
	})
	return slices.CompactFunc(ports, samePort)
}

func samePort(a, b SuggestedPort) bool { return a.Number == b.Number && a.Protocol == b.Protocol }

func suggestedPorts(s CatalogueService, settings map[string]string) []SuggestedPort {
	if s.Record == nil {
		return nil
	}
	var out []SuggestedPort
	for _, a := range s.Record.Accepts {
		if a.Port == nil || len(a.Port.Evidence) == 0 || a.Kind == TrafficManagementAPI || !a.When.holds(settings) {
			continue
		}
		out = append(out, SuggestedPort{Number: a.Port.Number, Protocol: takesProtocol[a.Kind], Evidence: a.Port.Evidence,
			Provenance: NewProvenance(KindAssumed, a.Port.Evidence[0].URL).
				WithReason(fmt.Sprintf("Documented default port of %s. Change it if yours differs.", s.Name))})
	}
	return out
}

// customerCodeWays applies the general rule: code the customer runs can call whatever the other end takes.
func (e connectionEvaluation) customerCodeWays(x worldEnds) []ConnectionWay {
	s, d := x.src.Record, x.dst.Record
	if s == nil || d == nil || !s.RunsCustomerCode.Yes || x.differentClouds() {
		return nil
	}
	var app, admin []ConnectionWay
	for _, a := range d.Accepts {
		if !a.When.holds(x.dstSettings) || x.excepted(a.Except) || a.NamedCallersOnly != "" {
			continue
		}
		purposes, list := slices.Clone(applicationUses), &app
		conditions := append(slices.Clone(s.RunsCustomerCode.Conditions), a.Conditions...)
		if a.Kind == TrafficManagementAPI {
			purposes, list = []string{useAdministration}, &admin
			conditions = append(conditions, fmt.Sprintf("This administers %s. It is not application traffic.", x.dst.Name))
		}
		if !e.wants(purposes) {
			continue
		}
		*list = append(*list, ConnectionWay{Mechanism: "customer_code_" + string(a.Kind),
			Summary:  fmt.Sprintf("Code you run in %s can reach %s with %s.", x.src.Name, x.dst.Name, trafficWords(a.Kind)),
			Purposes: purposes, Opener: OpenerSource, Sender: SenderCustomerCode, Conditions: conditions,
			Evidence: append(slices.Clone(s.RunsCustomerCode.Evidence), a.Evidence...)})
	}
	if len(app) > 0 {
		return app
	}
	if e.purpose == "" && x.namedCallersOnly() != "" {
		return nil // the arrow means the traffic this sender is not known to be able to send, not administration
	}
	return admin
}

// namedCallersOnly is the reason why code cannot simply call the receiver, or "" if it can.
func (x worldEnds) namedCallersOnly() string {
	for _, a := range x.dst.Record.Accepts {
		if a.NamedCallersOnly != "" && a.When.holds(x.dstSettings) {
			return a.NamedCallersOnly
		}
	}
	return ""
}

// namesEnd reports whether a fact is about this service at any setting.
func namesEnd(refs []ServiceRef, s CatalogueService) bool {
	return slices.ContainsFunc(refs, func(r ServiceRef) bool {
		r.When = nil
		return r.matches(s, nil) || (r.Accepts != "" && s.Record != nil &&
			slices.ContainsFunc(s.Record.Accepts, func(a AcceptedTraffic) bool { return a.Kind == r.Accepts }))
	})
}

func takesTraffic(s CatalogueService) bool {
	return slices.ContainsFunc(s.Record.Accepts, func(a AcceptedTraffic) bool { return a.Kind != TrafficManagementAPI })
}

// closedList denies when a complete list for the mechanism the design states leaves the other end out. Somebody must
// also have looked for the other end's own ways: until then it may have one that nobody wrote down. Code the customer
// runs is never held to a list, because it can call the service instead of using the listed mechanism.
func (e connectionEvaluation) closedList(x worldEnds) (connectionResult, bool) {
	if e.purpose == "" || x.differentClouds() || x.src.Record == nil || x.dst.Record == nil || x.src.Record.RunsCustomerCode.Yes {
		return connectionResult{}, false
	}
	try := func(owner, other CatalogueService, own, others map[string]string, limits func(ClosedList) bool) (connectionResult, bool) {
		for _, l := range owner.Record.ClosedLists {
			if !limits(l) || !slices.Contains(l.StatedBy, e.purpose) || !l.When.holds(own) || refsMatch(l.Items, other, others) {
				continue
			}
			// "Any web address" on a list leaves out only a service that takes no application traffic at all.
			if slices.ContainsFunc(l.Items, func(r ServiceRef) bool { return r.Accepts != "" }) && takesTraffic(other) {
				continue
			}
			reason := l.Summary + " " + other.Name + " is not on that list."
			for _, item := range l.Items {
				if item.ID == other.ID {
					reason = l.Summary + " " + other.Name + " is on that list only when " + matchWords(item.When, other) + "."
				}
			}
			return connectionResult{verdict: ConnectionNotSupported, reason: reason, fix: l.Fix,
				checked: oldestCheck(l.Evidence), evidence: l.Evidence}, true
		}
		return connectionResult{}, false
	}
	if x.dst.Record.Inbound != nil {
		if r, ok := try(x.src, x.dst, x.srcSettings, x.dstSettings, func(l ClosedList) bool { return l.LimitsTo }); ok {
			return r, true
		}
	}
	if out := x.src.Record.Outbound; out != nil && out.complete(false) {
		return try(x.dst, x.src, x.dstSettings, x.srcSettings, func(l ClosedList) bool { return l.LimitFrom })
	}
	return connectionResult{}, false
}

// noWayFound is what is left when nothing documented joins the two ends: a warning if both ends were surveyed for
// it, otherwise the reason Preflight cannot say.
func (e connectionEvaluation) noWayFound(x worldEnds) connectionResult {
	src, dst := x.src, x.dst
	na := func(reason string, evidence ...ConnectionEvidence) connectionResult {
		return connectionResult{verdict: ConnectionNotAssessable, reason: reason, evidence: evidence}
	}
	switch {
	case src.Record == nil && dst.Record == nil && src.ID != dst.ID:
		return na(fmt.Sprintf("Preflight has not reviewed what %s or %s can connect to.", src.Name, dst.Name))
	case src.Record == nil:
		return na(fmt.Sprintf("Preflight has not reviewed what %s can connect to.", src.Name))
	case dst.Record == nil:
		return na(fmt.Sprintf("Preflight has not reviewed what %s can connect to.", dst.Name))
	case x.differentClouds():
		return na(x.differentCloudsReason())
	case src.Record.RunsCustomerCode.Yes && e.purpose == useReplication:
		return na(fmt.Sprintf("%s runs code you write. Preflight cannot tell whether that code copies data to %s.", src.Name, dst.Name))
	case src.Record.RunsCustomerCode.Yes && x.namedCallersOnly() != "":
		return na(fmt.Sprintf("%s runs code you write. %s Preflight has no record that %s can.", src.Name, x.namedCallersOnly(), src.Name))
	case src.Record.RunsCustomerCode.Yes:
		return na(fmt.Sprintf("%s runs code you write, and Preflight has no record of what %s takes from it for this purpose.", src.Name, dst.Name))
	}
	out, in := src.Record.Outbound, dst.Record.Inbound
	if out == nil || !out.complete(e.purpose == useReplication) {
		return na(fmt.Sprintf("Preflight has no record of this connection, and has not yet looked for every way %s can send data.", src.Name))
	}
	if in == nil {
		return na(fmt.Sprintf("Preflight has no record of this connection, and has not yet looked for every way %s can bring data in.", dst.Name))
	}
	for _, s := range []struct {
		survey   *ServiceSurvey
		settings map[string]string
		name     string
	}{{out, x.srcSettings, src.Name}, {in, x.dstSettings, dst.Name}} {
		for _, ex := range s.survey.Exceptions {
			if ex.When.holds(s.settings) {
				r := na("Preflight has no record of this connection, but cannot rule it out. "+ex.Because, ex.Evidence...)
				r.exception = ex.WarnWhenUnstated
				return r
			}
		}
		if !s.survey.When.holds(s.settings) {
			return na(fmt.Sprintf("Preflight has no record of this connection, and has not looked for every way %s connects with these settings.", s.name))
		}
	}
	fix := out.Fix
	if fix == "" {
		fix = defaultConnectionFix
	}
	evidence := append(slices.Clone(out.Evidence), in.Evidence...)
	return connectionResult{verdict: ConnectionNoDocumentedPath, detail: e.trafficMismatch(x), fix: fix,
		checked: min(out.Checked, in.Checked, oldestCheck(evidence)), evidence: evidence}
}

func (s *ServiceSurvey) complete(replication bool) bool {
	for _, class := range requiredSurveyClasses {
		if !slices.Contains(s.Covers, class) {
			return false
		}
	}
	return !replication || slices.Contains(s.Covers, surveyReplication)
}

// trafficMismatch explains a warning when the sender does forward traffic, but not a kind the receiver takes. What the
// cloud delivers for the sender does not count: the sender itself never makes that call.
func (e connectionEvaluation) trafficMismatch(x worldEnds) string {
	var sends, takes []TrafficKind
	for _, c := range x.src.Record.Connections {
		if !e.counts(c) || !c.When.holds(x.srcSettings) || len(c.To) == 0 || c.Opener != OpenerSource {
			continue
		}
		for _, r := range append(slices.Clone(c.To), c.MaybeAlso...) {
			if r.Accepts != "" {
				sends = append(sends, r.Accepts)
			}
		}
	}
	for _, a := range x.dst.Record.Accepts {
		if a.Kind != TrafficManagementAPI && a.When.holds(x.dstSettings) {
			takes = append(takes, a.Kind)
		}
	}
	if len(sends) == 0 || len(takes) == 0 {
		return ""
	}
	accepted := strings.ReplaceAll(kindsWords(takes), "TCP connections", "TCP connections in its own protocol")
	return fmt.Sprintf("%s sends %s. %s takes %s.", x.src.Name, kindsWords(sends), x.dst.Name, accepted)
}

// combine turns one answer per combination of open settings into the single answer.
func (e connectionEvaluation) combine(worlds []connectionWorld, results []connectionResult) ConnectionCheck {
	verdicts := map[ConnectionVerdict]bool{}
	for _, r := range results {
		verdicts[r.verdict] = true
	}
	if len(verdicts) == 1 {
		switch results[0].verdict {
		case ConnectionPossible:
			return e.mergePossible(worlds, results)
		case ConnectionNotTraffic:
			return notTraffic(e.notTrafficReason(true, true))
		default:
			return e.sameAnswer(results, "", nil)
		}
	}
	missing := e.missingSettings(worlds, results)
	// A warning whose only doubt is a named exception stays a warning that names it.
	if len(verdicts) == 2 && verdicts[ConnectionNoDocumentedPath] && verdicts[ConnectionNotAssessable] &&
		!slices.ContainsFunc(results, func(r connectionResult) bool {
			return r.verdict == ConnectionNotAssessable && !r.exception
		}) {
		var warned []connectionResult
		var excepted []connectionWorld
		for i, r := range results {
			if r.verdict == ConnectionNoDocumentedPath {
				warned = append(warned, r)
			} else {
				excepted = append(excepted, worlds[i])
			}
		}
		return e.sameAnswer(warned, e.exceptionWords(worlds, excepted), missing)
	}
	labels := make([]string, len(missing))
	for i, m := range missing {
		labels[i] = fmt.Sprintf("the %s of %s", m.Label, e.nameOf(m.End))
	}
	reason := fmt.Sprintf("The answer depends on %s, which the design does not state.", joinWith(labels, "and"))
	if len(missing) == 1 {
		reason += outcomesByValue(missing[0])
	}
	return ConnectionCheck{Verdict: ConnectionNotAssessable, Reason: reason, MissingSettings: missing, Evidence: mergeEvidence(results)}
}

// sameAnswer builds a warning, refusal or cannot-say shared by every combination.
func (e connectionEvaluation) sameAnswer(results []connectionResult, unless string, missing []MissingSetting) ConnectionCheck {
	r := results[0]
	out := ConnectionCheck{Verdict: r.verdict, Reason: r.reason, Fix: r.fix, Checked: r.checked, MissingSettings: missing, Evidence: mergeEvidence(results)}
	if r.verdict == ConnectionNotAssessable {
		return out
	}
	for _, other := range results[1:] {
		out.Checked = min(out.Checked, other.checked)
	}
	if r.verdict == ConnectionNoDocumentedPath {
		what := "send to"
		if e.purpose != "" {
			what = usePhrases[e.purpose]
		} else if slices.ContainsFunc(e.worlds(), func(w connectionWorld) bool { return len(e.unstated(e.ends(w))) > 0 }) {
			what = "send its data to" // there is a way for something else, which the hint names
		}
		if unless != "" {
			unless = ", unless " + unless
		}
		out.Reason = fmt.Sprintf("We found no documented way for %s to %s %s%s (checked %s).", e.src.Name, what, e.dst.Name, unless, out.Checked)
		if r.detail != "" {
			out.Reason += " " + r.detail
		}
	}
	return out
}

func (e connectionEvaluation) mergePossible(worlds []connectionWorld, results []connectionResult) ConnectionCheck {
	byMechanism := map[string]*ConnectionWay{}
	where := map[string][]connectionWorld{}
	var order []string
	for i, r := range results {
		for _, w := range r.ways {
			// One feature can need different things under different settings; those stay apart.
			key := strings.Join(append([]string{w.Mechanism, w.Summary}, w.Conditions...), "\x00")
			if byMechanism[key] == nil {
				way := w
				way.Evidence = nil
				byMechanism[key] = &way
				order = append(order, key)
			}
			byMechanism[key].Evidence = append(byMechanism[key].Evidence, w.Evidence...)
			if got := where[key]; len(got) == 0 || !slices.Equal(got[len(got)-1], worlds[i]) {
				where[key] = append(got, worlds[i])
			}
		}
	}
	sort.Strings(order)
	out := ConnectionCheck{Verdict: ConnectionPossible, Ports: results[0].ports}
	for _, r := range results[1:] {
		if !slices.EqualFunc(out.Ports, r.ports, samePort) {
			out.Ports = nil
		}
	}
	for _, key := range order {
		w := *byMechanism[key]
		w.Evidence = sortedEvidence(w.Evidence)
		if len(where[key]) < len(worlds) {
			w.OnlyIf = "Only if " + e.worldWords(where[key]) + "."
		}
		out.Ways = append(out.Ways, w)
		out.Purposes = append(out.Purposes, w.Purposes...)
		out.Evidence = append(out.Evidence, w.Evidence...)
		if out.Opener == "" {
			out.Opener = w.Opener
		} else if out.Opener != w.Opener {
			out.Opener = OpenerUnknown
		}
	}
	out.Purposes, out.Evidence = sortedUnique(out.Purposes), sortedEvidence(out.Evidence)
	if len(out.Ways) == 1 {
		w := out.Ways[0]
		out.Reason, out.Conditions = w.Summary, w.Conditions
		return out
	}
	var summaries []string
	for _, w := range out.Ways {
		if !slices.Contains(summaries, w.Summary) {
			summaries = append(summaries, w.Summary)
		}
	}
	out.Reason = strings.Join(summaries, " ")
	if len(summaries) > 1 {
		out.Reason = fmt.Sprintf("There are %d documented ways. %s", len(summaries), out.Reason)
	}
	// Only what every way needs is a condition of the connection itself; the rest stays with its way.
	for _, c := range out.Ways[0].Conditions {
		if !slices.ContainsFunc(out.Ways[1:], func(w ConnectionWay) bool { return !slices.Contains(w.Conditions, c) }) {
			out.Conditions = append(out.Conditions, c)
		}
	}
	return out
}

// missingSettings lists the open settings that change the answer when nothing else does.
func (e connectionEvaluation) missingSettings(worlds []connectionWorld, results []connectionResult) []MissingSetting {
	var out []MissingSetting
	for i, c := range e.choices {
		if !c.open() {
			continue
		}
		answers := map[string]map[ConnectionVerdict]bool{}
		matters := false
		for a := range worlds {
			value := worlds[a][i]
			if answers[value] == nil {
				answers[value] = map[ConnectionVerdict]bool{}
			}
			answers[value][results[a].verdict] = true
			for b := a + 1; b < len(worlds) && !matters; b++ {
				matters = results[a].verdict != results[b].verdict && differOnlyAt(worlds[a], worlds[b], i)
			}
		}
		if !matters {
			continue
		}
		m := MissingSetting{End: c.end, ServiceID: c.service.ID, Key: c.setting.Key, Label: c.setting.Label}
		for _, v := range c.setting.Values {
			choice := MissingSettingChoice{Value: v.Value, Label: v.Label}
			if len(answers[v.Value]) == 1 {
				for verdict := range answers[v.Value] {
					choice.Verdict = verdict
				}
			}
			m.Values = append(m.Values, choice)
		}
		out = append(out, m)
	}
	return out
}

func differOnlyAt(a, b connectionWorld, i int) bool {
	for j := range a {
		if (a[j] != b[j]) != (j == i) {
			return false
		}
	}
	return true
}

// worldWords says in words which settings a group of combinations has in common.
func (e connectionEvaluation) worldWords(group []connectionWorld) string {
	var parts []string
	size := 1
	for i, c := range e.choices {
		if !c.open() {
			continue
		}
		var labels []string
		for _, v := range c.setting.Values {
			if slices.ContainsFunc(group, func(w connectionWorld) bool { return w[i] == v.Value }) {
				labels = append(labels, v.Label)
			}
		}
		size *= len(labels)
		if len(labels) == len(c.values) {
			continue
		}
		parts = append(parts, fmt.Sprintf("the %s of %s is %s", c.setting.Label, e.nameOf(c.end), joinWith(labels, "or")))
	}
	if size != len(group) || len(parts) == 0 {
		return "the settings of both ends allow it"
	}
	return strings.Join(parts, " and ")
}

// exceptionWords names each setting value that is excepted whatever the other settings are.
func (e connectionEvaluation) exceptionWords(worlds, excepted []connectionWorld) string {
	count := func(group []connectionWorld, i int, value string) int {
		n := 0
		for _, w := range group {
			if w[i] == value {
				n++
			}
		}
		return n
	}
	var parts []string
	for i, c := range e.choices {
		var labels []string
		for _, v := range c.setting.Values {
			if n := count(excepted, i, v.Value); c.open() && n > 0 && n == count(worlds, i, v.Value) {
				labels = append(labels, v.Label)
			}
		}
		if len(labels) > 0 {
			parts = append(parts, fmt.Sprintf("the %s of %s is %s", c.setting.Label, e.nameOf(c.end), joinWith(labels, "or")))
		}
	}
	if len(parts) == 0 {
		return e.worldWords(excepted)
	}
	return strings.Join(parts, ", or ")
}

func (e connectionEvaluation) nameOf(end string) string {
	s := e.src
	if end == "target" {
		s = e.dst
	}
	if e.src.ID == e.dst.ID {
		return fmt.Sprintf("%s (the %s)", s.Name, end)
	}
	return s.Name
}

// unreviewedReason names the first setting whose stated value nobody reviewed, or "".
func (e connectionEvaluation) unreviewedReason() string {
	for _, c := range e.choices {
		if c.unreviewed != "" {
			return fmt.Sprintf("Preflight has not reviewed %s with the %s %q.", e.nameOf(c.end), c.setting.Label, c.unreviewed)
		}
	}
	return ""
}

func (e connectionEvaluation) unreadableReason(w connectionWorld) string {
	for i, c := range e.choices {
		if w[i] == unknownSetting {
			return fmt.Sprintf("The design sets the %s of %s, but Preflight could not read the value.", c.setting.Label, e.nameOf(c.end))
		}
	}
	return ""
}

func (e connectionEvaluation) notTrafficReason(srcOK, dstOK bool) string {
	for _, s := range []struct {
		service CatalogueService
		ok      bool
	}{{e.src, srcOK}, {e.dst, dstOK}} {
		switch {
		case s.ok && s.service.Role == RoleNetworkPart:
			return fmt.Sprintf("%s is part of the network. Routing and firewall rules are checked separately.", s.service.Name)
		case s.ok && s.service.Role == RoleIdentity:
			return fmt.Sprintf("%s is about permissions, which are checked separately.", s.service.Name)
		}
	}
	return "This arrow is about signing in or permissions. It does not carry traffic."
}

// hint points at documented facts the question itself did not ask about. It never changes the verdict.
func (e connectionEvaluation) hint(verdict ConnectionVerdict) string {
	var other []string
	all := func(DocumentedConnection) bool { return true }
	anyUse := e
	anyUse.purpose = ""
	forward, reversed := map[string]bool{}, map[string]bool{}
	toState := map[string]map[string]bool{} // purpose -> what the mechanisms that need it stated do
	elsewhere := map[string]bool{}          // what goes by another resource than the one the design has
	for _, w := range e.worlds() {
		x := e.ends(w)
		for _, c := range e.unstated(x) {
			for _, p := range c.Purposes {
				if toState[p] == nil {
					toState[p] = map[string]bool{}
				}
				toState[p][c.Summary] = true
			}
		}
		for _, c := range x.documented(all) {
			forward[c.Summary] = true
			if e.byResource && c.OnlyWhenStated && e.wants(c.Purposes) {
				elsewhere[c.Summary] = true
			}
			if !e.wants(c.Purposes) {
				other = append(other, c.Purposes...)
			}
		}
		if e.purpose != "" && !e.specificOnly {
			for _, w := range anyUse.customerCodeWays(x) {
				if !e.wants(w.Purposes) {
					other = append(other, w.Purposes...)
				}
			}
		}
		back := worldEnds{src: x.dst, dst: x.src, srcSettings: x.dstSettings, dstSettings: x.srcSettings, settled: x.settled}
		for _, c := range back.documented(func(c DocumentedConnection) bool { return !c.OnlyWhenStated || e.counts(c) }) {
			reversed[c.Summary] = true
		}
	}
	maps.DeleteFunc(reversed, func(summary string, _ bool) bool { return forward[summary] })
	var parts []string
	for _, p := range slices.Sorted(maps.Keys(toState)) {
		ways := strings.Join(slices.Sorted(maps.Keys(toState[p])), " ")
		if verdict == ConnectionPossible {
			parts = append(parts, fmt.Sprintf("This arrow can also stand for %s: %s Set the purpose of the connection to %s if you mean that.", useWords(p), ways, useWords(p)))
			continue
		}
		count := "there is a documented way: "
		if len(toState[p]) > 1 {
			count = fmt.Sprintf("there are %d documented ways: ", len(toState[p]))
		}
		parts = append(parts, fmt.Sprintf("If this arrow stands for %s, %s%s Set the purpose of the connection to %s.", useWords(p), count, ways, useWords(p)))
	}
	if verdict != ConnectionPossible && len(elsewhere) > 0 {
		parts = append(parts, "This is documented with other resources than the one in the design: "+strings.Join(slices.Sorted(maps.Keys(elsewhere)), " "))
	}
	if other = sortedUnique(other); len(other) > 0 && !e.signIn {
		words := make([]string, len(other))
		for i, u := range other {
			words[i] = useWords(u)
		}
		parts = append(parts, fmt.Sprintf("This pair is documented for another purpose: %s.", joinWith(words, "and")))
	}
	if verdict != ConnectionPossible && len(reversed) > 0 {
		summaries := make([]string, 0, len(reversed))
		for s := range reversed {
			summaries = append(summaries, s)
		}
		sort.Strings(summaries)
		parts = append(parts, "Drawn the other way, this is documented: "+strings.Join(summaries, " "))
	}
	return strings.Join(parts, " ")
}

func outcomesByValue(m MissingSetting) string {
	phrases := []struct {
		verdict ConnectionVerdict
		words   string
	}{
		{ConnectionPossible, "Possible with"}, {ConnectionNoDocumentedPath, "No documented way with"},
		{ConnectionNotSupported, "Not supported with"}, {ConnectionNotAssessable, "Could not check with"},
	}
	out := ""
	for _, p := range phrases {
		var labels []string
		for _, v := range m.Values {
			if v.Verdict == p.verdict {
				labels = append(labels, v.Label)
			}
		}
		if len(labels) > 0 {
			out += fmt.Sprintf(" %s: %s.", p.words, strings.Join(labels, ", "))
		}
	}
	return out
}

var usePhrases = map[string]string{
	useRequest: "send requests to", useEvent: "send events to", useLogOrExport: "send logs or exports to",
	useReplication: "replicate data to", useAdministration: "administer",
}

func useWords(use string) string {
	return map[string]string{useRequest: "requests", useEvent: "events", useLogOrExport: "logs or exports",
		useReplication: "replication", useAdministration: "administration"}[use]
}

func trafficWords(k TrafficKind) string {
	return map[TrafficKind]string{TrafficHTTP: "HTTP requests", TrafficHTTPS: "HTTPS requests", TrafficTCP: "TCP connections",
		TrafficUDP: "UDP traffic", TrafficDataAPI: "calls to its API", TrafficManagementAPI: "calls that administer it"}[k]
}

func kindsWords(kinds []TrafficKind) string {
	var words []string
	for _, k := range TrafficKinds { // fixed order
		if slices.Contains(kinds, k) {
			words = append(words, trafficWords(k))
		}
	}
	return joinWith(words, "or")
}

// matchWords describes the settings a fact needs, using the service's own labels.
func matchWords(m SettingMatch, s CatalogueService) string {
	if s.Record == nil {
		return "its settings allow it"
	}
	var parts []string
	for _, setting := range s.Record.Settings {
		if values, ok := m[setting.Key]; ok {
			labels := make([]string, len(values))
			for i, v := range values {
				labels[i] = setting.valueLabel(v)
			}
			parts = append(parts, fmt.Sprintf("its %s is %s", setting.Label, joinWith(labels, "or")))
		}
	}
	if len(parts) == 0 {
		return "its settings allow it"
	}
	return strings.Join(parts, " and ")
}

func joinWith(words []string, last string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " " + last + " " + words[len(words)-1]
}

func sortedUnique(in []string) []string {
	out := slices.Clone(in)
	sort.Strings(out)
	return slices.Compact(out)
}

func sortedEvidence(in []ConnectionEvidence) []ConnectionEvidence {
	out := slices.Clone(in)
	slices.SortFunc(out, func(a, b ConnectionEvidence) int {
		if c := strings.Compare(a.URL, b.URL); c != 0 {
			return c
		}
		if c := strings.Compare(a.Quote, b.Quote); c != 0 {
			return c
		}
		return strings.Compare(a.Checked, b.Checked)
	})
	return slices.Compact(out)
}

func mergeEvidence(results []connectionResult) []ConnectionEvidence {
	var all []ConnectionEvidence
	for _, r := range results {
		all = append(all, r.evidence...)
		for _, w := range r.ways {
			all = append(all, w.Evidence...)
		}
	}
	return sortedEvidence(all)
}

// oldestCheck is the oldest date among the evidence: an answer is only as fresh as its oldest support.
func oldestCheck(evidence []ConnectionEvidence) string {
	out := ""
	for _, e := range evidence {
		if out == "" || e.Checked < out {
			out = e.Checked
		}
	}
	return out
}
