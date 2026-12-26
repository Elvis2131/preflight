package core

import (
	"reflect"
	"strings"
	"testing"
)

// The catalogue here is invented. It proves the rules of ADR-009 without any provider's facts.

func cite(words string) []ConnectionEvidence {
	return []ConnectionEvidence{{URL: "https://docs.example.test/" + strings.ReplaceAll(words, " ", "-"), Quote: words, Checked: "2026-01-02"}}
}

func fullSurvey(words string) *ServiceSurvey {
	return &ServiceSurvey{Checked: "2026-01-02", Covers: SurveyClasses(), Evidence: cite(words)}
}

func inventedCatalogue() ServiceCatalogue {
	engine := ServiceSetting{Key: "engine", Label: "database engine", Values: []SettingValue{
		{Value: "alpha", Label: "Alpha"}, {Value: "beta", Label: "Beta", Also: []string{"beta-ee"}}, {Value: "gamma", Label: "Gamma"}}}
	kind := ServiceSetting{Key: "kind", Label: "balancer type", Values: []SettingValue{{Value: "web", Label: "Web"}, {Value: "raw", Label: "Raw"}}}

	fn := &ServiceRecord{ID: "fn", RunsCustomerCode: CitedAnswer{Yes: true, Evidence: cite("runs your code")},
		Accepts: []AcceptedTraffic{{Kind: TrafficDataAPI, Evidence: cite("invoke the function")}},
		Inbound: fullSurvey("what the function polls")}
	store := &ServiceRecord{ID: "store",
		Accepts:  []AcceptedTraffic{{Kind: TrafficDataAPI, Port: &DocumentedPort{Number: 443, Evidence: cite("port 443")}, Evidence: cite("store api")}},
		Outbound: &ServiceSurvey{Checked: "2025-12-01", Covers: requiredSurveyClasses, Evidence: cite("everything the store sends")},
		Inbound:  fullSurvey("what the store imports"),
		Connections: []DocumentedConnection{
			{Mechanism: "change_stream", Summary: "The function polls the store's changes.", To: []ServiceRef{{ID: "fn"}},
				Purposes: []string{useEvent}, Opener: OpenerTarget, Sender: SenderService, Conditions: []string{"Turn on the stream."}, Evidence: cite("fn polls the stream")},
		}}
	betaCallsOut := []SurveyException{{When: SettingMatch{"engine": {"beta"}}, Because: "Beta can call any address from SQL.", WarnWhenUnstated: true, Evidence: cite("beta calls out")}}
	db := &ServiceRecord{ID: "db", Settings: []ServiceSetting{engine},
		Accepts: []AcceptedTraffic{
			{Kind: TrafficTCP, When: SettingMatch{"engine": {"alpha", "gamma"}}, Port: &DocumentedPort{Number: 5001, Evidence: cite("alpha port 5001")}, Evidence: cite("connect to the database")},
			{Kind: TrafficTCP, When: SettingMatch{"engine": {"beta"}}, Port: &DocumentedPort{Number: 5002, Evidence: cite("beta port 5002")}, Evidence: cite("connect to beta")}},
		Outbound: &ServiceSurvey{Checked: "2026-01-02", Covers: SurveyClasses(), When: SettingMatch{"engine": {"alpha", "gamma"}}, Evidence: cite("everything the database sends"),
			Exceptions: betaCallsOut},
		Inbound: &ServiceSurvey{Checked: "2026-01-02", When: SettingMatch{"engine": {"alpha", "gamma"}}, Evidence: cite("what the database imports"), Exceptions: betaCallsOut},
		Connections: []DocumentedConnection{
			{Mechanism: "call_function", Summary: "SQL calls the function.", To: []ServiceRef{{ID: "fn"}}, When: SettingMatch{"engine": {"alpha"}},
				Purposes: []string{useRequest}, Opener: OpenerSource, Sender: SenderCustomerCode, Evidence: cite("alpha invokes fn")},
			{Mechanism: "beta_calls", Summary: "Beta can call any address from SQL.", To: []ServiceRef{{Accepts: TrafficHTTP}}, MaybeAlso: []ServiceRef{{Accepts: TrafficDataAPI}},
				When: SettingMatch{"engine": {"beta"}}, Purposes: []string{useRequest}, Opener: OpenerSource, Sender: SenderCustomerCode, Evidence: cite("beta calls such as this")},
			{Mechanism: "copy", Summary: "A replica copies the database.", To: []ServiceRef{{ID: "db", Same: []string{"engine"}}},
				Purposes: []string{useReplication}, Opener: OpenerServiceSide, Sender: SenderService, Conditions: []string{"Both ends run the same engine."}, Evidence: cite("read replicas")},
		}}
	lb := &ServiceRecord{ID: "lb", Settings: []ServiceSetting{kind},
		Accepts:  []AcceptedTraffic{{Kind: TrafficHTTP, When: SettingMatch{"kind": {"web"}}, Evidence: cite("web listener")}, {Kind: TrafficTCP, When: SettingMatch{"kind": {"raw"}}, Evidence: cite("raw listener")}},
		Outbound: fullSurvey("everything the balancer sends"), Inbound: fullSurvey("what the balancer brings in"),
		Connections: []DocumentedConnection{
			{Mechanism: "web_forward", Summary: "The balancer calls the function.", To: []ServiceRef{{ID: "fn"}}, MaybeAlso: []ServiceRef{{Accepts: TrafficHTTP}},
				When: SettingMatch{"kind": {"web"}}, Purposes: []string{useRequest}, Opener: OpenerSource, Sender: SenderService, Evidence: cite("web targets")},
			{Mechanism: "raw_forward", Summary: "The balancer passes connections on.", To: []ServiceRef{{Accepts: TrafficTCP}},
				When: SettingMatch{"kind": {"raw"}}, Purposes: []string{useRequest}, Opener: OpenerSource, Sender: SenderService, Evidence: cite("raw targets")},
			{Mechanism: "sign_in", Summary: "The balancer signs users in.", To: []ServiceRef{{ID: "people"}}, SignsIn: true,
				When: SettingMatch{"kind": {"web"}}, Purposes: []string{useRequest}, Opener: OpenerSource, Sender: SenderService, Evidence: cite("authenticate users")}},
		NotSupported: []UnsupportedConnection{{Mechanism: "raw_to_fn", Statement: "A Raw balancer cannot call a function.", To: []ServiceRef{{ID: "fn"}},
			When: SettingMatch{"kind": {"raw"}}, Purposes: []string{useRequest}, Fix: "Use a Web balancer.", Evidence: cite("raw does not support functions")}}}
	guard := &ServiceRecord{ID: "guard", Accepts: []AcceptedTraffic{{Kind: TrafficManagementAPI, Evidence: cite("administer the guard")}},
		Outbound: fullSurvey("everything the guard sends"), Inbound: fullSurvey("what the guard brings in"),
		Connections: []DocumentedConnection{{Mechanism: "protect", Summary: "The guard inspects requests.", To: []ServiceRef{{ID: "lb", When: SettingMatch{"kind": {"web"}}}},
			From: []ServiceRef{{ID: "lb", When: SettingMatch{"kind": {"web"}}}}, Purposes: []string{useRequest}, Opener: OpenerServiceSide, Sender: SenderService, Evidence: cite("protects web balancers")}},
		ClosedLists: []ClosedList{{Mechanisms: []string{"protect"}, Summary: "The guard protects only listed services.", LimitsTo: true, LimitFrom: true,
			Items: []ServiceRef{{ID: "lb", When: SettingMatch{"kind": {"web"}}}}, StatedBy: []string{useRequest}, Fix: "Put a Web balancer in front.", Evidence: cite("you can protect these")}}}
	locked := &ServiceRecord{ID: "locked",
		Accepts: []AcceptedTraffic{{Kind: TrafficDataAPI, Except: []string{"no_functions"}, Evidence: cite("locked api")}},
		NotSupported: []UnsupportedConnection{{Mechanism: "no_functions", Statement: "Functions cannot use it.", From: []ServiceRef{{ID: "fn"}},
			Purposes: []string{useRequest}, CoversUnstated: true, Fix: "Use a server.", Evidence: cite("functions are not supported")}}}
	// The mailer refuses one purpose and nobody has looked for its other ways. It can post to any web address but one.
	mailer := &ServiceRecord{ID: "mailer", Settings: []ServiceSetting{kind},
		Accepts: []AcceptedTraffic{
			{Kind: TrafficTCP, When: SettingMatch{"kind": {"web"}}, Conditions: []string{"Turn on encryption."}, Evidence: cite("web mail")},
			{Kind: TrafficTCP, When: SettingMatch{"kind": {"raw"}}, Conditions: []string{"Open the raw port."}, Port: &DocumentedPort{Number: 25}, Evidence: cite("raw mail")}},
		Connections: []DocumentedConnection{{Mechanism: "webhook", Summary: "The mailer posts to a web address.", To: []ServiceRef{{Accepts: TrafficHTTP}}, Except: []string{"no_site"},
			Purposes: []string{useEvent}, Opener: OpenerSource, Sender: SenderService, Evidence: cite("webhooks")}},
		NotSupported: []UnsupportedConnection{
			{Mechanism: "no_store_events", Statement: "The mailer cannot send events to a store.", To: []ServiceRef{{ID: "store"}}, Purposes: []string{useEvent}, Fix: "Use a function.", Evidence: cite("stores are not supported")},
			{Mechanism: "no_site", Statement: "The mailer cannot post to a site.", To: []ServiceRef{{ID: "site"}}, Purposes: []string{useEvent}, Fix: "Use a function.", Evidence: cite("sites are not supported")}}}
	site := &ServiceRecord{ID: "site", Accepts: []AcceptedTraffic{{Kind: TrafficHTTP, Evidence: cite("a web site")}}}

	one := func(id, name string, r *ServiceRecord) CatalogueService {
		return CatalogueService{ID: id, Name: name, Provider: "cloud", Record: r}
	}
	far := one("far", "Far Store", store)
	far.Provider = "other cloud"
	fixed := one("db_beta", "Beta Service", db)
	fixed.States = map[string]string{"engine": "beta"}
	net := one("net", "Subnet", nil)
	net.Role = RoleNetworkPart
	who := one("who", "Role", nil)
	who.Role = RoleIdentity
	return NewServiceCatalogue([]CatalogueService{one("fn", "Function", fn), one("store", "Store", store), one("db", "Database", db), one("lb", "Balancer", lb),
		one("guard", "Guard", guard), one("locked", "Locked", locked), one("mailer", "Mailer", mailer), one("site", "Site", site), one("bare", "Bare", nil), one("people", "Directory", nil), far, fixed, net, who})
}

func ask(from, to string) ConnectionQuestion {
	return ConnectionQuestion{Source: ConnectionEnd{ServiceID: from}, Target: ConnectionEnd{ServiceID: to}, Edge: EdgeTypeRoutesTo}
}

func (q ConnectionQuestion) from(key, value string) ConnectionQuestion {
	q.Source.Settings = map[string]string{key: value}
	return q
}

func (q ConnectionQuestion) to(key, value string) ConnectionQuestion {
	q.Target.Settings = map[string]string{key: value}
	return q
}

func (q ConnectionQuestion) purpose(p string) ConnectionQuestion { q.Purpose = p; return q }
func (q ConnectionQuestion) edge(e EdgeType) ConnectionQuestion  { q.Edge = e; return q }

func TestCheckConnection_Verdicts(t *testing.T) {
	cat := inventedCatalogue()
	cases := []struct {
		name    string
		q       ConnectionQuestion
		verdict ConnectionVerdict
		reason  string // a part of the reason
	}{
		{"depends_on is not traffic", ask("db", "store").edge(EdgeTypeDependsOn), ConnectionNotTraffic, "does not carry traffic"},
		{"contained_in is not traffic", ask("db", "store").edge(EdgeTypeContainedIn), ConnectionNotTraffic, "does not carry traffic"},
		{"a network part is not traffic", ask("fn", "net"), ConnectionNotTraffic, "part of the network"},
		{"a network part is not traffic, other end unknown", ask("nowhere", "net"), ConnectionNotTraffic, "part of the network"},
		{"an identity is not traffic", ask("fn", "who"), ConnectionNotTraffic, "permissions"},
		{"authenticates_via without a cited fact", ask("fn", "store").edge(EdgeTypeAuthenticatesVia), ConnectionNotTraffic, "signing in"},
		{"authenticates_via with one", ask("lb", "people").edge(EdgeTypeAuthenticatesVia).from("kind", "web"), ConnectionPossible, "signs users in"},

		{"code calls an API", ask("fn", "store"), ConnectionPossible, "Code you run in Function"},
		{"code administers a service", ask("fn", "guard"), ConnectionPossible, "administer"},
		{"code administers, but the design says requests: a list never holds code back", ask("fn", "guard").purpose(useRequest), ConnectionNotAssessable, "runs code you write"},
		{"a documented poll", ask("store", "fn"), ConnectionPossible, "polls"},
		{"explicit no", ask("lb", "fn").from("kind", "raw"), ConnectionNotSupported, "cannot call a function"},
		{"explicit no beats the general rule", ask("fn", "locked"), ConnectionNotSupported, "Functions cannot use it"},
		{"nor does the general rule return for another purpose", ask("fn", "locked").purpose(useEvent), ConnectionNotAssessable, "no record"},
		{"a refusal of events, and the design says events", ask("mailer", "store").purpose(useEvent), ConnectionNotSupported, "cannot send events"},
		{"a refusal of events is not a refusal of an arrow that does not say", ask("mailer", "store"), ConnectionNotAssessable, "That is about events. The design does not say"},
		{"unless the survey rules out the rest", ask("lb", "fn").from("kind", "raw"), ConnectionNotSupported, "cannot call a function"},
		{"a rule about a kind of service", ask("mailer", "lb").to("kind", "web"), ConnectionPossible, "posts to a web address"},
		{"a refusal that names the service beats it", ask("mailer", "site").purpose(useEvent), ConnectionNotSupported, "cannot post to a site"},

		{"no documented way", ask("db", "store").from("engine", "alpha"), ConnectionNoDocumentedPath, "We found no documented way for Database to send to Store (checked 2026-01-02)."},
		{"the exception cannot be ruled out", ask("db", "store").from("engine", "beta-ee"), ConnectionNotAssessable, "Beta can call any address"},
		{"an identity that settles the setting", ask("db_beta", "store"), ConnectionNotAssessable, "Beta can call any address"},
		{"setting not stated: the warning names the exception", ask("db", "store"), ConnectionNoDocumentedPath, "unless the database engine of Database is Beta"},
		{"the exception at either end", ask("db", "db").purpose(useEvent), ConnectionNoDocumentedPath,
			"unless the database engine of Database (the source) is Beta, or the database engine of Database (the target) is Beta"},
		{"setting not stated: answers differ in kind", ask("db", "fn"), ConnectionNotAssessable, "Possible with: Alpha. No documented way with: Gamma. Could not check with: Beta."},
		{"a value nobody reviewed", ask("db", "store").from("engine", "delta"), ConnectionNotAssessable, `the database engine "delta"`},
		{"a value that could not be read", ask("db", "store").from("engine", ""), ConnectionNotAssessable, "could not read"},
		{"a fact for every setting survives a value that could not be read", ask("db", "db").from("engine", ""), ConnectionPossible, "replica"},
		{"but not a value nobody reviewed", ask("db", "db").from("engine", "delta"), ConnectionNotAssessable, `the database engine "delta"`},
		{"nor does it matter for something that is not traffic", ask("db", "net").from("engine", "delta"), ConnectionNotTraffic, "part of the network"},
		{"an identity settles what the design could not say", ask("db_beta", "store").from("engine", ""), ConnectionNotAssessable, "Beta can call any address"},
		{"both ends must share a setting, and do", ask("db", "db").from("engine", "alpha").to("engine", "alpha"), ConnectionPossible, "replica"},
		{"both ends must share a setting, and do not", ask("db", "db").from("engine", "alpha").to("engine", "gamma"), ConnectionNoDocumentedPath, "no documented way"},
		{"both ends must share a setting, and one is open", ask("db", "db").from("engine", "alpha"), ConnectionPossible, "replica"},
		{"an identity contradicted by the design", ask("db_beta", "store").from("engine", "alpha"), ConnectionNotAssessable, "has not reviewed"},

		{"survey without replication cannot warn about replication", ask("store", "guard").edge(EdgeTypeReplicatesTo), ConnectionNotAssessable, "not yet looked"},
		{"survey with replication can", ask("db", "store").from("engine", "alpha").edge(EdgeTypeReplicatesTo), ConnectionNoDocumentedPath, "no documented way for Database to replicate data to Store"},
		{"replication drawn, another purpose stated", ask("db", "store").edge(EdgeTypeReplicatesTo).purpose(useEvent), ConnectionNotAssessable, "Choose one"},

		{"a warning explains a protocol mismatch", ask("lb", "db").from("kind", "web"), ConnectionNoDocumentedPath, "Balancer sends HTTP requests. Database takes TCP connections in its own protocol."},
		{"an open-ended target", ask("lb", "db").from("kind", "raw"), ConnectionPossible, "passes connections on"},
		{"a target the page leaves open is never warned about", ask("lb", "lb").from("kind", "web").to("kind", "web"), ConnectionNotAssessable, "does not list every service"},

		{"closed list, purpose stated", ask("guard", "db").purpose(useRequest), ConnectionNotSupported, "Database is not on that list"},
		{"closed list, purpose not stated", ask("guard", "store"), ConnectionNoDocumentedPath, "no documented way"},
		{"closed list limits the other direction too", ask("store", "guard").purpose(useRequest), ConnectionNotSupported, "not on that list"},
		{"on the list with one setting only", ask("guard", "lb").to("kind", "raw").purpose(useRequest), ConnectionNotSupported, "only when its balancer type is Web"},
		{"closed list, other end not reviewed", ask("guard", "bare").purpose(useRequest), ConnectionNotAssessable, "has not reviewed what Bare"},
		{"closed list, nobody looked for the other end's own ways", ask("guard", "locked").purpose(useRequest), ConnectionNotAssessable, "every way Locked can bring data in"},
		{"the same from the other side", ask("locked", "guard").purpose(useRequest), ConnectionNotAssessable, "every way Locked can send data"},
		{"closed list and the setting is missing", ask("guard", "lb").purpose(useRequest), ConnectionNotAssessable, "balancer type of Balancer"},

		{"source not reviewed", ask("bare", "store"), ConnectionNotAssessable, "Preflight has not reviewed what Bare can connect to."},
		{"target not reviewed", ask("fn", "bare"), ConnectionNotAssessable, "Preflight has not reviewed what Bare can connect to."},
		{"no service named", ask("", "store"), ConnectionNotAssessable, "names no service"},
		{"identity nobody lists", ask("fn", "nowhere"), ConnectionNotAssessable, "not in the service catalogue"},
		{"two clouds", ask("fn", "far"), ConnectionNotAssessable, "different clouds"},
		{"unknown connection type", ask("fn", "store").edge("teleports"), ConnectionNotAssessable, "teleports"},
		{"unknown purpose", ask("fn", "store").purpose("fun"), ConnectionNotAssessable, "fun"},
		{"copying is not something code is assumed to do", ask("fn", "store").purpose(useReplication), ConnectionNotAssessable, "runs code you write"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := CheckConnection(cat, c.q)
			if got.Verdict != c.verdict || !strings.Contains(got.Reason, c.reason) {
				t.Errorf("got %s: %q\nwant %s: %q", got.Verdict, got.Reason, c.verdict, c.reason)
			}
			if problem := connectionCheckProblem(got); problem != "" {
				t.Error(problem)
			}
			if again := CheckConnection(cat, c.q); !reflect.DeepEqual(got, again) {
				t.Error("the same question gave two different answers")
			}
		})
	}
}

// connectionCheckProblem says what an answer is missing, or "".
func connectionCheckProblem(c ConnectionCheck) string {
	switch {
	case c.Reason == "":
		return "no reason"
	case c.Provenance.Kind != KindDerived || c.Provenance.Source == "":
		return "no provenance"
	}
	switch c.Verdict {
	case ConnectionNoDocumentedPath, ConnectionNotSupported:
		if c.Fix == "" || c.Checked == "" || len(c.Evidence) == 0 {
			return "a warning or refusal needs a fix, a date and evidence"
		}
	case ConnectionPossible:
		if len(c.Ways) == 0 || len(c.Evidence) == 0 || c.Opener == "" || len(c.Purposes) == 0 {
			return "a possible answer needs a way, evidence, an opener and a purpose"
		}
	case ConnectionNotAssessable, ConnectionNotTraffic:
		if len(c.Ways) > 0 || c.Fix != "" {
			return "an undecided answer must not offer a way or a fix"
		}
	default:
		return "unknown verdict " + string(c.Verdict)
	}
	for _, e := range c.Evidence {
		if e.URL == "" || e.Quote == "" || e.Checked == "" {
			return "evidence without a url, quote or date"
		}
	}
	return ""
}

func TestCheckConnection_ArrowIsDataFlow(t *testing.T) {
	got := CheckConnection(inventedCatalogue(), ask("store", "fn"))
	if got.Opener != OpenerTarget {
		t.Errorf("the function polls, so it opens the connection: got %s", got.Opener)
	}
	if len(got.Conditions) != 1 || got.Purposes[0] != useEvent {
		t.Errorf("got conditions %v, purposes %v", got.Conditions, got.Purposes)
	}
	if len(got.Ports) != 1 || got.Ports[0].Number != 443 || got.Ports[0].Provenance.Kind != KindAssumed {
		t.Errorf("the port is the store's, because the store is called, and it is assumed: %+v", got.Ports)
	}
}

func TestCheckConnection_ReversedIsOnlyAHint(t *testing.T) {
	cat := inventedCatalogue()
	got := CheckConnection(cat, ask("fn", "db").purpose(useReplication))
	if got.Verdict != ConnectionNotAssessable || !strings.Contains(got.Hint, "Drawn the other way, this is documented: SQL calls the function.") {
		t.Errorf("got %s, hint %q", got.Verdict, got.Hint)
	}
	// The function could call the store's API, but that is a general rule, not a record of this pair.
	if got := CheckConnection(cat, ask("store", "guard")); got.Hint != "" {
		t.Errorf("a hint needs a specific record, got %q", got.Hint)
	}
}

func TestCheckConnection_OtherPurposeIsAHint(t *testing.T) {
	got := CheckConnection(inventedCatalogue(), ask("store", "fn").purpose(useRequest))
	if got.Verdict != ConnectionNoDocumentedPath || !strings.Contains(got.Hint, "documented for another purpose: events") {
		t.Errorf("got %s, hint %q", got.Verdict, got.Hint)
	}
}

// Code can call most things, so a wrong purpose on its arrow should say which ones would fit.
func TestCheckConnection_HintForCode(t *testing.T) {
	cat := inventedCatalogue()
	if got := CheckConnection(cat, ask("fn", "guard").purpose(useRequest)); got.Hint != "This pair is documented for another purpose: administration." {
		t.Errorf("got %q", got.Hint)
	}
	if got := CheckConnection(cat, ask("fn", "locked").purpose(useEvent)); strings.Contains(got.Hint, "requests") {
		t.Errorf("a refused purpose is not a hint, got %q", got.Hint)
	}
}

// One feature can need different things under different settings. Showing only the first would be wrong for the rest.
func TestCheckConnection_ConditionsStayWithTheirSetting(t *testing.T) {
	got := CheckConnection(inventedCatalogue(), ask("fn", "mailer"))
	if got.Verdict != ConnectionPossible || len(got.Ways) != 2 || len(got.Conditions) != 0 {
		t.Fatalf("got %s with %d ways, conditions %v", got.Verdict, len(got.Ways), got.Conditions)
	}
	for _, w := range got.Ways {
		want := map[string]string{"Turn on encryption.": "Only if the balancer type of Mailer is Web.", "Open the raw port.": "Only if the balancer type of Mailer is Raw."}[w.Conditions[0]]
		if w.OnlyIf != want {
			t.Errorf("%v: got %q, want %q", w.Conditions, w.OnlyIf, want)
		}
	}
	if strings.Count(got.Reason, "Code you run in Function") != 1 {
		t.Errorf("the same sentence twice: %q", got.Reason)
	}
}

func TestCheckConnection_AnUncitedPortIsNotOffered(t *testing.T) {
	if got := CheckConnection(inventedCatalogue(), ask("fn", "mailer").to("kind", "raw")); got.Verdict != ConnectionPossible || len(got.Ports) != 0 {
		t.Errorf("got %s %+v", got.Verdict, got.Ports)
	}
}

func TestCheckConnection_PortsOnlyWhenSettled(t *testing.T) {
	cat := inventedCatalogue()
	if got := CheckConnection(cat, ask("fn", "db")); got.Verdict != ConnectionPossible || len(got.Ports) != 0 {
		t.Errorf("the port depends on the engine, so none may be offered: %s %+v", got.Verdict, got.Ports)
	}
	if got := CheckConnection(cat, ask("fn", "db").to("engine", "beta")); len(got.Ports) != 1 || got.Ports[0].Number != 5002 {
		t.Errorf("got %+v", got.Ports)
	}
}

func TestCheckConnection_NamesTheMissingSetting(t *testing.T) {
	got := CheckConnection(inventedCatalogue(), ask("guard", "lb").purpose(useRequest))
	if len(got.MissingSettings) != 1 {
		t.Fatalf("got %+v", got.MissingSettings)
	}
	m := got.MissingSettings[0]
	if m.End != "target" || m.ServiceID != "lb" || m.Key != "kind" || len(m.Values) != 2 || m.Values[0].Verdict != ConnectionPossible || m.Values[1].Verdict != ConnectionNotSupported {
		t.Errorf("got %+v", m)
	}
}

// A survey that skipped a class can never support a warning, whichever class it skipped.
func TestCheckConnection_IncompleteSurveyNeverWarns(t *testing.T) {
	for i, class := range requiredSurveyClasses {
		cat := inventedCatalogue()
		store, _ := cat.Service("store")
		record := *store.Record
		survey := *record.Outbound
		survey.Covers = append(append([]string(nil), requiredSurveyClasses[:i]...), requiredSurveyClasses[i+1:]...)
		record.Outbound, store.Record = &survey, &record
		cat.services["store"] = store
		if got := CheckConnection(cat, ask("store", "db").to("engine", "alpha")); got.Verdict != ConnectionNotAssessable {
			t.Errorf("without %s: got %s", class, got.Verdict)
		}
		// Nor can it support a refusal from the other end's complete list.
		if got := CheckConnection(cat, ask("store", "guard").purpose(useRequest)); got.Verdict != ConnectionNotAssessable {
			t.Errorf("without %s, against a list: got %s: %s", class, got.Verdict, got.Reason)
		}
	}
	if got := CheckConnection(inventedCatalogue(), ask("store", "guard").purpose(useRequest)); got.Verdict != ConnectionNotSupported {
		t.Errorf("with every class, against a list: got %s: %s", got.Verdict, got.Reason)
	}
	if got := CheckConnection(inventedCatalogue(), ask("store", "db").to("engine", "alpha")); got.Verdict != ConnectionNoDocumentedPath || got.Checked != "2025-12-01" {
		t.Errorf("with every class, the older of the two survey dates counts: got %s %s", got.Verdict, got.Checked)
	}
}

// A warning is as old as the oldest page it rests on, whatever date the survey itself carries.
func TestCheckConnection_AnOldPageMakesAnOldAnswer(t *testing.T) {
	cat := inventedCatalogue()
	store, _ := cat.Service("store")
	store.Record.Inbound.Evidence[0].Checked = "2025-06-30"
	if got := CheckConnection(cat, ask("db", "store").from("engine", "alpha")); got.Verdict != ConnectionNoDocumentedPath || got.Checked != "2025-06-30" {
		t.Errorf("got %s, checked %s", got.Verdict, got.Checked)
	}
}

// "Any web address" on a complete list says nothing about a service that takes traffic of some kind: its record may
// lack the web address. A service that takes none at all is left out for certain.
func TestCheckConnection_AnOpenItemOnACompleteList(t *testing.T) {
	cat := inventedCatalogue()
	mailer, _ := cat.Service("mailer")
	mailer.Record.ClosedLists = []ClosedList{{Mechanisms: []string{"webhook"}, Summary: "The mailer posts to web addresses only.", LimitsTo: true,
		Items: []ServiceRef{{Accepts: TrafficHTTP}}, StatedBy: []string{useEvent}, Fix: "Use a function.", Evidence: cite("where the mailer can post")}}
	for to, want := range map[string]ConnectionVerdict{"db": ConnectionNotAssessable, "guard": ConnectionNotSupported} {
		if got := CheckConnection(cat, ask("mailer", to).purpose(useEvent)); got.Verdict != want {
			t.Errorf("%s: got %s: %s", to, got.Verdict, got.Reason)
		}
	}
}

// A feature's list says where the feature delivers. Code can call the service itself instead.
func TestCheckConnection_CodeIsNotHeldToAList(t *testing.T) {
	cat := inventedCatalogue()
	fn, _ := cat.Service("fn")
	list := ClosedList{Mechanisms: []string{"results"}, Summary: "Results go to a store only.", LimitsTo: true, Items: []ServiceRef{{ID: "store"}},
		StatedBy: []string{useEvent}, Fix: "Send them to a store.", Evidence: cite("where results go")}
	fn.Record.ClosedLists = []ClosedList{list}
	if got := CheckConnection(cat, ask("fn", "guard").purpose(useEvent)); got.Verdict != ConnectionNotAssessable {
		t.Errorf("got %s: %s", got.Verdict, got.Reason)
	}
}

func TestCheckConnection_EmptyCatalogue(t *testing.T) {
	if got := CheckConnection(ServiceCatalogue{}, ask("a", "b")); got.Verdict != ConnectionNotAssessable {
		t.Errorf("got %s", got.Verdict)
	}
}
