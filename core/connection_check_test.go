package core

import (
	"reflect"
	"slices"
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
				When: SettingMatch{"kind": {"raw"}}, Purposes: []string{useRequest}, Opener: OpenerSource, Sender: SenderService, ExamplePort: &DocumentedPort{Number: 90, Evidence: cite("raw traffic on port 90")}, Evidence: cite("raw targets")},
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

// One feature can work with several services, and each may need something of its own. The answer to one arrow lists only
// what that arrow needs.
func TestCheckConnection_ConditionsFitThePair(t *testing.T) {
	poller := &ServiceRecord{ID: "poller", Connections: []DocumentedConnection{{Mechanism: "poll", Summary: "The poller reads it.",
		From: []ServiceRef{{ID: "queue"}, {ID: "table"}, {ID: "log"}}, To: []ServiceRef{{Accepts: TrafficHTTP}, {RunsCustomerCode: true}},
		Conditions: []string{"Create a mapping."}, OnlyFor: []EndConditions{
			{Ends: []ServiceRef{{ID: "table"}, {ID: "log"}}, Conditions: []string{"Turn on the stream."}},
			{Ends: []ServiceRef{{ID: "log"}}, Conditions: []string{"Name the log group."}},
			{Ends: []ServiceRef{{Accepts: TrafficHTTP}}, Conditions: []string{"Use a public address."}}},
		Purposes: []string{useEvent}, Opener: OpenerServiceSide, Sender: SenderService, Evidence: cite("polls")}}}
	one := func(id string, r *ServiceRecord) CatalogueService {
		return CatalogueService{ID: id, Name: id, Provider: "cloud", Record: r}
	}
	cat := NewServiceCatalogue([]CatalogueService{one("poller", poller), one("queue", nil), one("table", nil), one("log", nil),
		one("web", &ServiceRecord{ID: "web", Accepts: []AcceptedTraffic{{Kind: TrafficHTTP, Evidence: cite("takes http")}}}),
		one("code", &ServiceRecord{ID: "code", RunsCustomerCode: CitedAnswer{Yes: true, Evidence: cite("code")}})})
	for pair, want := range map[[2]string][]string{
		{"queue", "poller"}: {"Create a mapping."},
		{"table", "poller"}: {"Create a mapping.", "Turn on the stream."},
		{"log", "poller"}:   {"Create a mapping.", "Turn on the stream.", "Name the log group."},
		{"poller", "web"}:   {"Create a mapping.", "Use a public address."},
		{"poller", "code"}:  {"Create a mapping."},
	} {
		got := CheckConnection(cat, ask(pair[0], pair[1]).purpose(useEvent))
		if len(got.Ways) != 1 || !slices.Equal(got.Conditions, want) || !slices.Equal(got.Ways[0].Conditions, want) {
			t.Errorf("%s to %s: %s, conditions %q, want %q", pair[0], pair[1], got.Verdict, got.Conditions, want)
		}
	}
	if !slices.Equal(poller.Connections[0].Conditions, []string{"Create a mapping."}) {
		t.Errorf("an answer changed the record: %q", poller.Connections[0].Conditions)
	}
}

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

func byResource(q ConnectionQuestion) ConnectionQuestion { q.ByResource = true; return q }

// withStatedOnly is the invented catalogue with ways that count only when the arrow states their purpose: events about
// the store itself, sent to several others.
func withStatedOnly() ServiceCatalogue {
	cat := inventedCatalogue()
	rule := func(purpose string, to, maybe []ServiceRef) DocumentedConnection {
		return DocumentedConnection{Mechanism: "event_rule", Summary: "A rule passes events about the service itself on.", To: to, MaybeAlso: maybe, Purposes: []string{purpose},
			OnlyWhenStated: true, Opener: OpenerServiceSide, Sender: SenderService, Conditions: []string{"These are events about the service itself. Create a rule."}, Evidence: cite("a rule passes events on")}
	}
	add := func(id string, c DocumentedConnection) {
		s, _ := cat.Service(id)
		s.Record.Connections = append(s.Record.Connections, c)
	}
	add("store", rule(useEvent, []ServiceRef{{ID: "lb"}, {ID: "store"}}, []ServiceRef{{ID: "guard"}}))
	add("lb", rule(useEvent, []ServiceRef{{ID: "fn"}}, nil))
	add("fn", rule(useEvent, []ServiceRef{{ID: "locked"}}, nil))
	add("db", rule(useRequest, []ServiceRef{{ID: "site"}}, nil))
	return cat
}

func TestCheckConnection_AWayThatHasToBeStated(t *testing.T) {
	cat, without := withStatedOnly(), inventedCatalogue()
	raw := func(q ConnectionQuestion) ConnectionQuestion { return q.from("kind", "raw") }
	for _, c := range []struct {
		name         string
		q            ConnectionQuestion
		verdict      ConnectionVerdict
		reason, hint string // parts of them; a hint starting with ! must be absent
	}{
		{"stated", ask("store", "lb").purpose(useEvent), ConnectionPossible, "events about the service itself", "!Set the purpose"},
		{"not stated: the warning stays, and says how to state it", ask("store", "lb"), ConnectionNoDocumentedPath, "no documented way for Store to send its data to Balancer (checked",
			"If this arrow stands for events, there is a documented way: A rule passes events about the service itself on. Set the purpose of the connection to events."},
		{"a resource that is the connection goes no other way", byResource(ask("store", "lb").purpose(useEvent)), ConnectionNoDocumentedPath, "send events to Balancer",
			"documented with other resources than the one in the design: A rule passes events about the service itself on."},
		{"another purpose is stated", ask("store", "lb").purpose(useRequest), ConnectionNoDocumentedPath, "send requests to", "documented for another purpose: events"},
		{"an open end counts only when stated too", ask("store", "guard"), ConnectionNoDocumentedPath, "send to Guard", "!Set the purpose"},
		{"an open end, stated", ask("store", "guard").purpose(useEvent), ConnectionNotAssessable, "does not list every service", ""},
		{"a refusal of what the arrow means without one stays a refusal", raw(ask("lb", "fn")), ConnectionNotSupported, "cannot call a function",
			"If this arrow stands for events, there is a documented way: A rule passes events about the service itself on. Set the purpose of the connection to events."},
		{"which refuses requests", raw(ask("lb", "fn").purpose(useRequest)), ConnectionNotSupported, "cannot call a function", "documented for another purpose: events"},
		{"and not events", raw(ask("lb", "fn").purpose(useEvent)), ConnectionPossible, "events about the service itself", "!Set the purpose"},
		{"a refusal of one purpose stays a refusal too", ask("fn", "locked"), ConnectionNotSupported, "Functions cannot use it.", "Set the purpose of the connection to events."},
		{"it does not push out a general way, and is named next to it", ask("db", "site").from("engine", "beta"), ConnectionPossible, "Beta can call any address",
			"This arrow can also stand for requests: A rule passes events about the service itself on. Set the purpose of the connection to requests if you mean that."},
		{"a resource that is the connection says what it stands for", byResource(raw(ask("lb", "fn"))), ConnectionNotSupported, "cannot call a function", "!Set the purpose"},
		{"it is not offered to an arrow drawn the other way", ask("lb", "store").from("kind", "raw"), ConnectionNoDocumentedPath, "send to Store", "!A rule passes"},
		{"nor to one that states something else", ask("lb", "store").from("kind", "raw").purpose(useRequest), ConnectionNoDocumentedPath, "send requests to Store", "!A rule passes"},
		{"only to one that states the same", ask("lb", "store").from("kind", "raw").purpose(useEvent), ConnectionNoDocumentedPath, "send events to Store", "Drawn the other way, this is documented: A rule passes"},
	} {
		got := CheckConnection(cat, c.q)
		absent, isAbsent := strings.CutPrefix(c.hint, "!")
		if got.Verdict != c.verdict || !strings.Contains(got.Reason, c.reason) || strings.Contains(got.Hint, absent) == isAbsent {
			t.Errorf("%s: got %s: %s (hint: %s)", c.name, got.Verdict, got.Reason, got.Hint)
		}
	}

	// Without a purpose, such a way never changes the answer, whoever is asked about, and the answer always names it.
	named := map[string]bool{}
	for _, from := range cat.IDs() {
		for _, to := range cat.IDs() {
			for _, edge := range []EdgeType{EdgeTypeRoutesTo, EdgeTypeReadsWrites, EdgeTypeAuthenticatesVia, EdgeTypeReplicatesTo} {
				got, before := CheckConnection(cat, ask(from, to).edge(edge)), CheckConnection(without, ask(from, to).edge(edge))
				if got.Verdict != before.Verdict || got.Fix != before.Fix {
					t.Errorf("%s -> %s %s: was %s and became %s", from, to, edge, before.Verdict, got.Verdict)
				}
				if edge != EdgeTypeRoutesTo {
					continue
				}
				hasOne := false
				if s, _ := cat.Service(from); s.Record != nil {
					hasOne = slices.ContainsFunc(s.Record.Connections, func(c DocumentedConnection) bool {
						return c.OnlyWhenStated && slices.ContainsFunc(c.To, func(r ServiceRef) bool { return r.ID == to })
					})
				}
				if says := strings.Contains(got.Hint, "Set the purpose of the connection to"); says != hasOne {
					t.Errorf("%s -> %s: a way that has to be stated: %v, named: %v (%s)", from, to, hasOne, says, got.Hint)
				}
				if hasOne {
					named[string(got.Verdict)] = true
				}
			}
		}
	}
	for _, v := range []ConnectionVerdict{ConnectionPossible, ConnectionNoDocumentedPath, ConnectionNotSupported} {
		if !named[string(v)] {
			t.Errorf("no answer that is %s has such a way, so this test shows nothing about it", v)
		}
	}
}

// A disk has to be mounted. A service that runs code can use it only if a record says that it can mount one.
func TestCheckConnection_OnlyNamedCallersCanUseIt(t *testing.T) {
	const because = "A disk has to be mounted, so code cannot just call it."
	code := func(id string) CatalogueService {
		return CatalogueService{ID: id, Name: "The " + id, Provider: "cloud", Record: &ServiceRecord{ID: id, RunsCustomerCode: CitedAnswer{Yes: true, Evidence: cite("runs your code")}}}
	}
	cat := NewServiceCatalogue([]CatalogueService{code("server"), code("app"), {ID: "disk", Name: "Disk", Provider: "cloud", Record: &ServiceRecord{ID: "disk",
		Accepts: []AcceptedTraffic{{Kind: TrafficTCP, NamedCallersOnly: because, Port: &DocumentedPort{Number: 2049, Evidence: cite("port 2049")}, Evidence: cite("speaks a file protocol")},
			{Kind: TrafficManagementAPI, Evidence: cite("administer disks")}},
		Inbound: fullSurvey("what the disk brings in"),
		Connections: []DocumentedConnection{{Mechanism: "mount", Summary: "A program on the server mounts the disk.", From: []ServiceRef{{ID: "server"}}, Purposes: []string{useRequest},
			Opener: OpenerSource, Sender: SenderCustomerCode, Evidence: cite("servers mount the disk")}}}}})
	for _, c := range []struct {
		name    string
		q       ConnectionQuestion
		verdict ConnectionVerdict
		reason  string
	}{
		{"a named caller", ask("server", "disk"), ConnectionPossible, "mounts the disk"},
		{"another one", ask("app", "disk").purpose(useRequest), ConnectionNotAssessable, because},
		{"without a purpose it does not become administration", ask("app", "disk"), ConnectionNotAssessable, because},
		{"stated administration", ask("app", "disk").purpose(useAdministration), ConnectionPossible, "administer"},
	} {
		if got := CheckConnection(cat, c.q); got.Verdict != c.verdict || !strings.Contains(got.Reason, c.reason) {
			t.Errorf("%s: got %s: %s", c.name, got.Verdict, got.Reason)
		}
	}
	if got := CheckConnection(cat, ask("server", "disk")); len(got.Ports) != 1 || got.Ports[0].Number != 2049 {
		t.Errorf("the port is still suggested to a named caller, got %+v", got.Ports)
	}
}

// A general rule such as "calls any HTTPS address" says nothing about a disk that only named callers can mount.
func TestCheckConnection_AGeneralRuleDoesNotOpenWhatOnlyNamedCallersCanUse(t *testing.T) {
	const because = "It works only from its own app."
	https := func(id, named string) CatalogueService {
		return CatalogueService{ID: id, Name: "The " + id, Provider: "cloud", Record: &ServiceRecord{ID: id, Inbound: fullSurvey("what it brings in"), Outbound: fullSurvey("what it sends"),
			Accepts: []AcceptedTraffic{{Kind: TrafficHTTPS, NamedCallersOnly: named, Evidence: cite("speaks https")}}}}
	}
	rule := func(mechanism string, use string) DocumentedConnection {
		return DocumentedConnection{Mechanism: mechanism, Summary: "The caller calls any web address.", Purposes: []string{use}, Opener: OpenerSource, Sender: SenderService, Evidence: cite("any web address")}
	}
	calls, checks := rule("calls", useRequest), rule("checks", useLogOrExport)
	calls.To, checks.From, checks.Opener = []ServiceRef{{Accepts: TrafficHTTPS}}, []ServiceRef{{Accepts: TrafficHTTPS}}, OpenerTarget
	both := https("both", because)
	both.Record.Accepts = append(both.Record.Accepts, AcceptedTraffic{Kind: TrafficHTTPS, Evidence: cite("and a public address")})
	cat := NewServiceCatalogue([]CatalogueService{https("site", ""), https("chat", because), both,
		{ID: "caller", Name: "The caller", Provider: "cloud", Record: &ServiceRecord{ID: "caller", Connections: []DocumentedConnection{calls, checks},
			Outbound: fullSurvey("what it sends"), Inbound: fullSurvey("what it brings in")}}})
	for _, c := range []struct {
		q       ConnectionQuestion
		verdict ConnectionVerdict
	}{
		{ask("caller", "site"), ConnectionPossible},
		{ask("caller", "both"), ConnectionPossible},
		{ask("site", "caller").purpose(useLogOrExport), ConnectionPossible},
		{ask("caller", "chat"), ConnectionNotAssessable},
		{ask("caller", "chat").purpose(useRequest), ConnectionNotAssessable},
		{ask("chat", "caller").purpose(useLogOrExport), ConnectionNotAssessable},
	} {
		got := CheckConnection(cat, c.q)
		if got.Verdict != c.verdict {
			t.Errorf("%+v: got %s: %s", c.q, got.Verdict, got.Reason)
		}
		if want := because + " Preflight has no record that The caller can."; c.verdict == ConnectionNotAssessable && !strings.Contains(got.Reason, want) {
			t.Errorf("%+v: the reason should say %q, got %q", c.q, want, got.Reason)
		}
	}
}

// "Your own code" and "any web address" on one provider's page are about that provider's services. Nobody has reviewed
// what reaches the services of another one, so the answer is neither possible nor a refusal.
func TestCheckConnection_ARuleStaysInItsOwnCloud(t *testing.T) {
	to := func(mechanism string, ref ServiceRef, signsIn bool) DocumentedConnection {
		return DocumentedConnection{Mechanism: mechanism, Summary: "Your code reads it.", To: []ServiceRef{ref}, Purposes: []string{useRequest}, SignsIn: signsIn,
			Opener: OpenerTarget, Sender: SenderCustomerCode, Evidence: cite("your code reads " + mechanism)}
	}
	code := func(id, provider string, jobs bool) CatalogueService {
		return CatalogueService{ID: id, Name: "The " + id, Provider: provider, Record: &ServiceRecord{ID: id, Inbound: fullSurvey("what it brings in"),
			RunsCustomerCode: CitedAnswer{Yes: true, OnlyInJobs: jobs, Evidence: cite("runs your code")}, Accepts: []AcceptedTraffic{{Kind: TrafficHTTPS, Evidence: cite("web address")}}}}
	}
	sender := func(id string, r ServiceRecord) CatalogueService {
		r.ID, r.Outbound = id, fullSurvey("what it sends")
		return CatalogueService{ID: id, Name: "The " + id, Provider: "cloud", Record: &r}
	}
	open := to("list", ServiceRef{ID: "near"}, false)
	open.MaybeAlso = []ServiceRef{{RunsCustomerCode: true}}
	mayGo := to("events", ServiceRef{RunsCustomerCode: true}, false)
	mayGo.Purposes = []string{useEvent}
	cat := NewServiceCatalogue([]CatalogueService{code("near", "cloud", false), code("far", "other cloud", false), code("farjob", "other cloud", true),
		sender("queue", ServiceRecord{Connections: []DocumentedConnection{to("code", ServiceRef{RunsCustomerCode: true}, false), mayGo}}),
		sender("hook", ServiceRecord{Connections: []DocumentedConnection{to("web", ServiceRef{Accepts: TrafficHTTPS}, false)}}),
		sender("users", ServiceRecord{Connections: []DocumentedConnection{to("token", ServiceRef{RunsCustomerCode: true}, true)}}),
		sender("open", ServiceRecord{Connections: []DocumentedConnection{open}}),
		sender("shut", ServiceRecord{NotSupported: []UnsupportedConnection{{Mechanism: "no_code", Statement: "It cannot reach your code.", To: []ServiceRef{{RunsCustomerCode: true}},
			Purposes: connectionUses, Fix: "Use a queue.", Evidence: cite("your code is not supported")}}})})
	const apart = " belong to different clouds. Preflight has not reviewed connections between clouds."
	for from, near := range map[string]ConnectionVerdict{"queue": ConnectionPossible, "hook": ConnectionPossible, "users": ConnectionPossible, "open": ConnectionPossible, "shut": ConnectionNotSupported} {
		if got := CheckConnection(cat, ask(from, "near")); got.Verdict != near {
			t.Errorf("%s to near: got %s: %s", from, got.Verdict, got.Reason)
		}
		for _, far := range []string{"far", "farjob"} {
			for _, purpose := range append([]string{""}, connectionUses...) {
				got := CheckConnection(cat, ask(from, far).purpose(purpose))
				if want := "The " + from + " and The " + far + apart; got.Verdict != ConnectionNotAssessable || got.Reason != want || got.Hint != "" {
					t.Errorf("%s to %s for %q: got %s: %s %s", from, far, purpose, got.Verdict, got.Reason, got.Hint)
				}
			}
		}
	}
	if got := CheckConnection(cat, ask("far", "queue")); got.Verdict != ConnectionNotAssessable || got.Hint != "" {
		t.Errorf("the other way round: got %s: %s %s", got.Verdict, got.Reason, got.Hint)
	}
	// A sign-in arrow says so too when the page is about your code, and is about permissions when no page says anything.
	for from, want := range map[string]ConnectionVerdict{"users": ConnectionNotAssessable, "queue": ConnectionNotTraffic} {
		got := CheckConnection(cat, ask(from, "far").edge(EdgeTypeAuthenticatesVia))
		if got.Verdict != want || strings.Contains(got.Reason, "different clouds") != (want == ConnectionNotAssessable) {
			t.Errorf("signing in with %s: got %s: %s", from, got.Verdict, got.Reason)
		}
	}
}

// Code in a build job runs only after something started the job. A general rule about code that reads a queue or a
// change stream does not mean that an event starts it.
func TestCheckConnection_AnEventDoesNotStartAJob(t *testing.T) {
	code := func(id string, jobs bool) CatalogueService {
		return CatalogueService{ID: id, Name: "The " + id, Provider: "cloud", Record: &ServiceRecord{ID: id, RunsCustomerCode: CitedAnswer{Yes: true, OnlyInJobs: jobs, Evidence: cite("runs your code")}}}
	}
	reads := func(mechanism string, uses ...string) DocumentedConnection {
		return DocumentedConnection{Mechanism: mechanism, Summary: "Your code reads it.", To: []ServiceRef{{RunsCustomerCode: true}}, Purposes: uses, Opener: OpenerTarget, Sender: SenderCustomerCode, Evidence: cite("your code reads")}
	}
	starts := reads("starts", useEvent)
	starts.To, starts.Summary = []ServiceRef{{ID: "job"}}, "The clock starts the job."
	sends := func(id string, connections ...DocumentedConnection) CatalogueService {
		return CatalogueService{ID: id, Name: "The " + id, Provider: "cloud", Record: &ServiceRecord{ID: id, Connections: connections, Outbound: fullSurvey("what it sends")}}
	}
	cat := NewServiceCatalogue([]CatalogueService{code("server", false), code("job", true),
		sends("table", reads("changes", useEvent)), sends("queue", reads("messages", useEvent, useRequest)), sends("clock", starts)})
	const why = "The job runs your code only after something starts it. Preflight has no record that The "
	for _, c := range []struct {
		q       ConnectionQuestion
		verdict ConnectionVerdict
		reason  string
	}{
		{ask("table", "server").purpose(useEvent), ConnectionPossible, "Your code reads it."},
		{ask("table", "job").purpose(useEvent), ConnectionNotAssessable, why + "table can."},
		{ask("table", "job"), ConnectionNotAssessable, why + "table can."},
		{ask("queue", "job").purpose(useEvent), ConnectionNotAssessable, why + "queue can."},
		{ask("queue", "job").purpose(useRequest), ConnectionPossible, "Your code reads it."},
		{ask("clock", "job").purpose(useEvent), ConnectionPossible, "The clock starts the job."},
	} {
		if got := CheckConnection(cat, c.q); got.Verdict != c.verdict || !strings.Contains(got.Reason, c.reason) {
			t.Errorf("%+v: got %s: %s", c.q, got.Verdict, got.Reason)
		}
	}
	if got := CheckConnection(cat, ask("queue", "job")); got.Verdict != ConnectionPossible || !reflect.DeepEqual(got.Purposes, []string{useRequest}) {
		t.Errorf("without a purpose the answer must not offer events, got %s for %v", got.Verdict, got.Purposes)
	}
}

// Some services never call out: the cloud passes their news on. The warning must not say that they call by themselves.
func TestCheckConnection_AMismatchIsOnlyAboutTheSendersOwnCalls(t *testing.T) {
	for opener, want := range map[ConnectionOpener]bool{OpenerSource: true, OpenerServiceSide: false} {
		sender := &ServiceRecord{ID: "sender", Accepts: []AcceptedTraffic{{Kind: TrafficDataAPI, Evidence: cite("sender api")}}, Outbound: fullSurvey("everything it sends"),
			Connections: []DocumentedConnection{{Mechanism: "news", Summary: "News goes to a web address.", To: []ServiceRef{{ID: "other"}}, MaybeAlso: []ServiceRef{{Accepts: TrafficHTTPS}},
				Purposes: []string{useEvent}, Opener: opener, Sender: SenderService, Evidence: cite("news to any address")}}}
		store := &ServiceRecord{ID: "store", Accepts: []AcceptedTraffic{{Kind: TrafficTCP, Evidence: cite("its own protocol")}}, Inbound: fullSurvey("what it brings in")}
		cat := NewServiceCatalogue([]CatalogueService{{ID: "sender", Name: "Sender", Provider: "cloud", Record: sender}, {ID: "store", Name: "Store", Provider: "cloud", Record: store}})
		got := CheckConnection(cat, ask("sender", "store").purpose(useEvent))
		if got.Verdict != ConnectionNoDocumentedPath || strings.Contains(got.Reason, "Sender sends HTTPS requests") != want {
			t.Errorf("opened by %s: got %s: %s", opener, got.Verdict, got.Reason)
		}
	}
}

// Two facts can both leave the other end open, each for its own purpose. The one that fits the question counts, wherever
// it stands in the record.
func TestCheckConnection_AnOpenFactForAnotherPurposeDoesNotHideTheRightOne(t *testing.T) {
	open := func(mechanism, purpose string) DocumentedConnection {
		return DocumentedConnection{Mechanism: mechanism, Summary: "It sends to services such as this one.", To: []ServiceRef{{ID: "other"}}, MaybeAlso: []ServiceRef{{ID: "store"}},
			Purposes: []string{purpose}, Opener: OpenerSource, Sender: SenderService, Evidence: cite("services such as " + purpose)}
	}
	sender := &ServiceRecord{ID: "sender", Accepts: []AcceptedTraffic{{Kind: TrafficDataAPI, Evidence: cite("sender api")}}, Outbound: fullSurvey("everything it sends"),
		Connections: []DocumentedConnection{open("calls", useRequest), open("news", useEvent)}}
	store := &ServiceRecord{ID: "store", Accepts: []AcceptedTraffic{{Kind: TrafficTCP, Evidence: cite("its own protocol")}}, Inbound: fullSurvey("what it brings in")}
	cat := NewServiceCatalogue([]CatalogueService{{ID: "sender", Name: "Sender", Provider: "cloud", Record: sender}, {ID: "store", Name: "Store", Provider: "cloud", Record: store}})
	for purpose, want := range map[string]ConnectionVerdict{useRequest: ConnectionNotAssessable, useEvent: ConnectionNotAssessable, useLogOrExport: ConnectionNoDocumentedPath} {
		if got := CheckConnection(cat, ask("sender", "store").purpose(purpose)); got.Verdict != want {
			t.Errorf("%s: got %s: %s", purpose, got.Verdict, got.Reason)
		}
	}
}
