package providers

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"preflight/core"
)

// readmeExample is the folder the author guide teaches from. The rule tests below each break it in one place.
func readmeExample(t *testing.T) fstest.MapFS {
	t.Helper()
	text, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	out := fstest.MapFS{}
	for _, m := range regexp.MustCompile("(?s)```yaml\n# ([a-z_]+\\.yaml)\n(.*?)```").FindAllStringSubmatch(string(text), -1) {
		out[m[1]] = &fstest.MapFile{Data: []byte(m[2])}
	}
	if len(out) != 6 {
		t.Fatalf("found %d files in the worked example, want 6", len(out))
	}
	return out
}

func TestReadmeExample(t *testing.T) {
	files := readmeExample(t)
	data, err := LoadServices(files)
	if err != nil {
		t.Fatal(err)
	}
	text := ""
	for _, f := range files {
		text += string(f.Data)
	}
	for _, field := range yamlFields(reflect.TypeFor[serviceFile](), reflect.TypeFor[directoryFile](), reflect.TypeFor[groupsFile](), reflect.TypeFor[addressesFile]()) {
		if !regexp.MustCompile(`(?m)(^|[\s{,-])` + field + `:`).MatchString(text) {
			t.Errorf("the worked example does not show %s", field)
		}
	}

	// The text around the example makes these promises.
	cat := core.NewServiceCatalogue(data.Services)
	worker, _ := cat.Service("example_worker")
	if a := worker.Record.Address; a == nil || a.Port.Number != 443 || len(a.Names) != 2 || len(worker.Record.CallsFrom) != 2 || worker.Record.Connections[0].FromProvider == nil {
		t.Errorf("example_worker: address %+v, calls from %+v", a, worker.Record.CallsFrom)
	} else if e := a.Endpoint; e.Called != "private endpoint" || e.Route.Called != "route endpoint" || e.Route.Says == "" || e.Route.But == "" || e.Address.Says == "" || len(e.Address.Evidence) == 0 {
		t.Errorf("what people read about its private endpoints: %+v", e)
	}
	for _, c := range []struct {
		from, fromDeployment, to, purpose string
		want                              core.ConnectionVerdict
	}{
		{"example_database", "", "example_metrics", "", core.ConnectionNotAssessable},
		{"example_database", "provisioned", "example_metrics", "", core.ConnectionPossible},
		{"example_function", "", "example_database", "", core.ConnectionNotSupported}, // the page says so, reviewed or not
		{"example_database", "node_based", "example_database", "event", core.ConnectionNotSupported},
		{"example_database", "node_based", "example_database", "log_or_export", core.ConnectionNoDocumentedPath},
		{"example_database_serverless", "", "example_database", "log_or_export", core.ConnectionNotAssessable},
		{"example_server", "", "example_database", "replication", core.ConnectionPossible},
		{"example_database", "", "example_subnet", "", core.ConnectionNotTraffic},
		{"example_database", "node_based", "example_store", "log_or_export", core.ConnectionPossible},
		{"example_database", "node_based", "example_store", "", core.ConnectionNotAssessable}, // it has to be stated
	} {
		q := core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: c.from}, Target: core.ConnectionEnd{ServiceID: c.to}, Edge: core.EdgeTypeRoutesTo, Purpose: c.purpose}
		if c.fromDeployment != "" {
			q.Source.Settings = map[string]string{"deployment": c.fromDeployment}
		}
		if got := core.CheckConnection(cat, q); got.Verdict != c.want {
			t.Errorf("%+v: got %s: %s", c, got.Verdict, got.Reason)
		}
	}
}

func yamlFields(types ...reflect.Type) []string {
	var out []string
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type)
	walk = func(t reflect.Type) {
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map:
			walk(t.Elem())
		case reflect.Struct:
			if seen[t] {
				return
			}
			seen[t] = true
			for i := range t.NumField() {
				f := t.Field(i)
				if name := f.Tag.Get("yaml"); name != "" {
					out = append(out, name)
					walk(f.Type)
				}
			}
		}
	}
	for _, t := range types {
		walk(t)
	}
	return out
}

// Each case is one mistake an author can make, and the words the loader answers with.
func TestLoadServices_RefusesMistakes(t *testing.T) {
	const db, dir, groups, fw, adr, worker = "example_database.yaml", "_directory.yaml", "_groups.yaml", "example_firewall.yaml", "_addresses.yaml", "example_worker.yaml"
	cases := []struct {
		name, file, old, new, says string
	}{
		{"misspelled key", db, "opened_by: target ", "openedby: target ", "field openedby not found"},
		{"misspelled key inside an end", db, "{service: example_database, when:", "{service: example_database, whem:", "field whem not found"},
		{"a key given twice inside an end", db, "{service: example_database, when: any, same: deployment}", "{service: example_database, when: any, when: any, same: deployment}", "when is given twice"},
		{"two records in one file", fw, "id: example_firewall", "id: example_firewall\n---\nid: example_store", "one file holds one record"},
		{"unknown service", db, "to: [example_metrics]", "to: [example_metrix]", `"example_metrix" is not in _directory.yaml`},
		{"unknown group", db, "group:servers", "group:server", `group "server" is not in _groups.yaml`},
		{"unknown member", groups, "example_cluster,", "example_clusters,", `"example_clusters" is not in _directory.yaml`},
		{"listed twice", dir, "  - id: example_server\n", "  - id: example_store\n    name: Again\n  - id: example_server\n", "example_store is listed twice"},
		{"unknown role", dir, "role: network_part", "role: network", `role "network" is not`},
		{"unknown permissions", dir, "permissions: policy_documents", "permissions: read", "permissions can only be policy_documents"},
		{"permissions of what is no identity", dir, "role: identity", "role: network_part", "only with role: identity"},
		{"ended and still to end", dir, "      ends_on: 2027-06-30 ", "      ended_on: 2025-06-30\n      ends_on: 2027-06-30 ", "says exactly one of"},
		{"an end without a date or words", dir, "      takes_no_new_customers: true\n", "", "says exactly one of"},
		{"an end on a day that does not exist", dir, "ends_on: 2027-06-30", "ends_on: 2027-06-31", "must be a day, as YYYY-MM-DD"},
		{"an end that was still to come", dir, "ended_on: 2025-11-30", "ended_on: 2026-11-30", "had not come yet"},
		{"an end that was over", dir, "ends_on: 2027-06-30", "ends_on: 2025-06-30", "was over"},
		{"an end on another day than the page's", dir, "ends_on: 2027-06-30", "ends_on: 2027-07-30", "no quote says July 30, 2027"},
		{"a day in the words that no page gives", dir, "another says October 7, 2027.", "another says October 8, 2027.", "no quote says October 8, 2027"},
		{"an end nobody read about", dir, "      sources:\n        - {url: https://docs.example.test/cluster/overview, quote: Example Cluster is no longer open to new customers., checked: 2026-01-15}\n", "", "sources is required"},
		{"the end of another service", dir, "Example Firewall ended on November 30, 2025", "Example Worker ended on November 30, 2025", "no quote says November 30, 2025 about Example Firewall"},
		{"the name and the day in different quotes", dir, "- {url: https://docs.example.test/ended, quote: \"Example Firewall ended on November 30, 2025\", checked: 2026-01-15}",
			"- {url: https://docs.example.test/ended, quote: \"Example Worker ended on November 30, 2025\", checked: 2026-01-15}\n        - {url: https://docs.example.test/ended, quote: \"Example Firewall inspects requests for your resources.\", checked: 2026-01-15}", "no quote says November 30, 2025 about Example Firewall"},
		{"another service closed to new customers", dir, "quote: Example Cluster is no longer open", "quote: Example Worker is no longer open", "no quote names Example Cluster"},
		{"words about an end that are no sentence", dir, "in the autumn of 2027.", "in the autumn of 2027", "full sentence"},
		{"reviewed twice", fw, "id: example_firewall", "id: example_database", "is already reviewed in"},

		{"no source", fw, "  sources:\n    - {url: https://docs.example.test/firewall/overview, quote: The firewall inspects requests for your resources., checked: 2026-01-15}\n", "", "sources is required"},
		{"no quote", fw, "quote: The firewall inspects requests for your resources.", "quote: ''", "at least five words"},
		{"a short quote", fw, "quote: The firewall inspects requests for your resources.", "quote: The firewall inspects requests", "at least five words"},
		{"a stitched quote", fw, "quote: The firewall inspects requests for your resources.", "quote: The firewall inspects ... for your resources.", "one unbroken run"},
		{"no date", fw, "resources., checked: 2026-01-15", "resources.", "checked must be the day"},
		{"a date that does not exist", fw, "resources., checked: 2026-01-15", "resources., checked: 2026-02-30", "checked must be the day"},
		{"another site", fw, "https://docs.example.test/firewall/overview", "https://blog.example.test/firewall/overview", "is not a page on docs.example.test"},
		{"not https", fw, "https://docs.example.test/firewall/overview", "http://docs.example.test/firewall/overview", "is not a page on docs.example.test"},

		{"unknown purpose", db, "purpose: [replication]\n    when: any", "purpose: [copying]\n    when: any", "purpose must be one of"},
		{"no purpose", db, "purpose: [replication]\n    when: any", "when: any", "purpose is required"},
		{"a purpose that both has and has not to be stated", db, "only_when_stated: [log_or_export] ", "purpose: [log_or_export]\n    only_when_stated: [log_or_export] ", "has both purpose and only_when_stated"},
		{"no purpose that has to be stated", db, "    only_when_stated: [log_or_export]   # instead of purpose, never next to it\n", "", "purpose is required"},
		{"unknown purpose that has to be stated", db, "only_when_stated: [log_or_export] ", "only_when_stated: [reports] ", "purpose must be one of"},
		{"a purpose somebody states, for a list that does not cover it", db, "only_when_stated: [log_or_export] ", "only_when_stated: [event] ", "a design that says event does not state this mechanism: usage_report has that purpose too"},
		{"unknown opener", db, "opened_by: target ", "opened_by: receiver ", "opened_by must be source, target or service_side"},
		{"unknown sender", db, "sent_by: service                    #", "sent_by: me #", "sent_by must be customer_code or service"},
		{"unknown traffic", db, "traffic: tcp ", "traffic: tpc ", "traffic must be one of"},
		{"no conditions", db, "    conditions:\n      - Turn on the change stream.\n", "", "conditions is required"},
		{"a condition that names one of several ends", db, "    conditions: []\n    conditions_for: ", "    conditions: [Give Example Cluster a role.]\n    conditions_for: ", "names example_cluster, and this connection has other ends too"},
		{"a condition for an end that is not there", db, "- ends: [example_cluster] ", "- ends: [example_store] ", `conditions_for names "example_store", which this connection has neither in to nor in from`},
		{"a condition for no end", db, "- ends: [example_cluster] ", "- ends: [] ", "conditions_for needs both ends and conditions"},
		{"an end with no condition", db, "        conditions:\n          - Run the client in a container of the cluster.\n", "", "conditions_for needs both ends and conditions"},
		{"a condition for every end, one by one", db, "- ends: [example_cluster] ", "- ends: [example_cluster, example_server] ", "for every end. Write it in conditions"},
		{"no summary", db, "summary: The database loads files from a bucket.", "summary: ''", "summary must be a full sentence"},
		{"no ends", db, "    from: [example_store]\n", "", "needs to or from"},
		{"mechanism used twice", db, "mechanism: bulk_load", "mechanism: read_copy", "mechanism is used twice"},
		{"mechanism with spaces", db, "mechanism: bulk_load", "mechanism: Bulk load", "must be lower-case words"},

		{"when left out", db, "purpose: [event]                    # request, event, log_or_export, replication, administration\n    when: {deployment: [node_based]}\n", "purpose: [event]\n", "when is required, because example_database has settings"},
		{"when left out about the other end", db, "{service: example_database, when: any, same: deployment}", "{service: example_database, same: deployment}", "when is required, because example_database has settings"},
		{"when given for nothing", db, "from: [example_store]", "from: [{service: example_store, when: any}]", "the service has no settings"},
		{"when with an unknown setting", db, "when: {deployment: [node_based]}\n    opened_by: target", "when: {engine: [node_based]}\n    opened_by: target", `when names "engine", which is not a setting`},
		{"when with an unknown value", db, "when: {deployment: [node_based]}\n    opened_by: target", "when: {deployment: [nodes]}\n    opened_by: target", `when names deployment "nodes"`},
		{"when with another word", db, "from: [example_store]\n    purpose: [log_or_export]\n    when: any", "from: [example_store]\n    purpose: [log_or_export]\n    when: always", "not \"always\""},
		{"a setting no design can state", db, "- key: deployment ", "- key: colour ", "is not a setting a design can state"},
		{"a value nothing depends on", db, "      - {value: serverless, label: serverless}\n", "      - {value: serverless, label: serverless}\n      - {value: hybrid, label: hybrid}\n", `nothing says what happens with "hybrid"`},
		{"an identity that states a value nobody lists", db, "states: {deployment: serverless}", "states: {deployment: none}", "not one of this file's settings"},
		{"a group nothing uses", db, `from: ["group:servers"]`, `from: [example_server]`, "no record uses this group"},

		{"a quote that does not name the other end", db, "quote: You can load data into a table from object storage.", "quote: You can load data into a table from files.", "no quote names example_store"},
		{"open wording without saying so", db, "    maybe_also: [\"accepts:http\"]        # never \"possible\", but never warned about either\n", "", "a quote has open wording"},
		{"a default port the quote does not give", db, "number: 5000", "number: 5001", "no quote for default_port contains the number 5001"},
		{"an example port the quote does not give", db, "number: 8000", "number: 8001", "no quote for example_port contains the number 8001"},
		{"a port that is not one", db, "number: 5000", "number: 0", "is not a port"},

		{"administration only, by oversight", fw, "administration_only: true               # required when accepts has no application traffic, so it is never an oversight\n", "", "accepts lists no application traffic"},
		{"administration only, but it is not", db, "accepts:\n  - traffic: tcp", "administration_only: true\naccepts:\n  - traffic: tcp", "accepts lists application traffic"},

		{"a refusal that does not refuse", db, "quote: Connections from Example Function are not supported.", "quote: Connections from Example Function are described elsewhere.", "no quote says no"},
		{"a refusal of anything that accepts", db, "from: [example_function]", `from: ["accepts:https"]`, "a refusal names the services it is about"},
		{"a refusal of what a connection above says", db, "to: [example_store]\n    purpose: [request]", "to: [example_store]\n    from: [example_store]\n    purpose: [request, log_or_export]", "connection bulk_load of example_database records example_store to example_database for the same purpose, so this is not a refusal"},
		{"named callers only, without the reason", db, "    because: The fast protocol needs a driver that has to be installed first.   # required here; shown to users\n", "", "because must be a full sentence"},
		{"named callers only, in the list for everybody", db, "  - traffic: tcp ", "  - because: The protocol needs a driver that has to be installed first.\n    traffic: tcp ", "because belongs in accepts_from_named_callers"},
		{"named callers only, for administration", db, "  - traffic: udp\n", "  - traffic: management_api\n", "this list is about application traffic"},
		{"turned on by choice, without a port", worker, "    port: 443\n    when: any\n", "    when: any\n", "port 0 is not a port"},
		{"turned on by choice, without the reason", worker, "    because: The worker takes HTTP/3 only when that is turned on, and the design does not say.   # shown to users\n", "", "because must be a full sentence"},
		{"turned on by choice, for administration", worker, "  - traffic: udp\n", "  - traffic: management_api\n", "this list is about application traffic"},
		{"turned on by choice, and taken anyway", worker, "  - traffic: udp\n", "  - traffic: data_api\n", "accepts already lists this for the same settings"},
		{"only a lookup, but the caller opens it", worker, "    to: [example_server]\n    purpose: [request]\n    when: any\n    opened_by: service_side\n", "    to: [example_server]\n    purpose: [request]\n    when: any\n    opened_by: source\n", "only_a_lookup is about where a name"},
		{"only a lookup, for logs", worker, "    to: [example_server]\n    purpose: [request]\n", "    to: [example_server]\n    purpose: [log_or_export]\n", "only_a_lookup is about where a name"},
		{"a refusal of an unstated arrow without a sentence", db, "covers_unstated_because: Web calls are the only way a serverless database sends anything.", "covers_unstated_because: obvious", "covers_unstated_because must be a full sentence"},
		{"a refusal without a fix", db, "    fix: Run the code on a server instead.                            # shown to users\n", "", "fix must be a full sentence"},

		{"a list that was not counted", db, "count: 2 ", "count: 3 ", "count is 3 but there are 2 items"},
		{"a list and connection that disagree", db, "services: [example_metrics]}", "services: [example_store]}", "the items name [example_store] but the connection names [example_metrics]"},
		{"a list the page leaves open", db, "quote: The change stream can be read by the following.", "quote: The change stream can be read by readers such as the following.", "the page does not claim the list is complete"},
		{"a list for no connection", db, "mechanisms: [change_stream] ", "mechanisms: [streams] ", "there is no connection with this mechanism"},
		{"a list that does not say for what", db, "mechanisms: [change_stream] ", "mechanisms: [] ", "mechanisms is required"},
		{"a list for a mechanism that reaches further", db, "to: [example_metrics]\n", "to: [example_metrics]\n    maybe_also: [example_store]\n", "counting maybe_also"},
		{"a list that says includes", db, "quote: The change stream can be read by the following.", "quote: The list of readers of the change stream includes the following.", "the page does not claim the list is complete"},
		{"a purpose that does not state the mechanism", db, "purpose: [replication]\n    when: {deployment: [node_based]}", "purpose: [replication, event]\n    when: {deployment: [node_based]}", "a design that says event does not state this mechanism: read_copy has that purpose too"},
		{"a purpose the mechanism does not have", db, "    stated_by:\n      purpose: [event]", "    stated_by:\n      purpose: [request]", "is not a purpose of this mechanism"},

		{"a survey that misses a connection", db, "found: [read_copy]", "found: []", "does not list read_copy"},
		{"a survey that names what is not there", db, "found: [read_copy]", "found: [read_copy, write_copy]", `found names "write_copy"`},
		{"an inbound survey that misses one", db, "found: [bulk_load, client_tools] ", "found: [bulk_load] ", "does not list client_tools"},
		{"a survey of something else", db, "    notifications:\n", "    gossip:\n", "is not a kind of traffic a survey covers"},
		{"a survey that leaves out a kind", db, "    ml:\n      found: []\n      sources:\n        - {url: https://docs.example.test/database/features, quote: This table lists every feature by version., checked: 2026-01-15}\n", "", "covers says nothing about ml"},
		{"a survey kind without a source", db, "    ml:\n      found: []\n      sources:\n        - {url: https://docs.example.test/database/features, quote: This table lists every feature by version., checked: 2026-01-15}\n", "    ml:\n      found: []\n", "outbound_survey ml: sources is required"},
		{"a survey kind that says nothing", db, "    ml:\n      found: []\n", "    ml:\n", "found is required"},
		{"a setting left out of the survey", db, "    - when: {deployment: [serverless]}\n      because", "    - when: {deployment: [node_based]}\n      because", "says nothing about deployment serverless"},
		{"an exception that does not say what to do", db, "when_unstated: warn ", "when_unstated: maybe ", "when_unstated must be warn or not_assessable"},

		{"no word on whether the settings must match", db, "when: any, same: deployment}", "when: any}", "Write same: deployment if both ends must have the same value, or same: none"},
		{"settings that match something else", db, "when: any, same: deployment}", "when: any, same: engine}", "same: engine, but that is not a setting of both services"},
		{"settings that must match, but nobody is told", db, "    conditions:\n      - The copy must have the same deployment option.\n", "    conditions: []\n", "a condition has to tell the reader what must match"},
		{"settings that must match in a refusal", db, "to: [example_store]\n    purpose: [request]", "to: [{service: example_database, when: any, same: deployment}]\n    purpose: [request]", "same belongs to connections only"},
		{"code as the sender", db, "from: [\"group:servers\"]", "from: [\"group:servers\", \"runs:customer_code\"]", "from cannot be runs:customer_code"},
		{"a program of yours that the cloud is said to run", db, "summary: Example Metrics reads the database's change stream.   # shown to users\n    to: [example_metrics]", "summary: A program you run reads the change stream.\n    to: [\"runs:customer_code\"]", "sent_by is customer_code"},
		{"a connection with an exception nobody wrote", db, "except: [no_web_calls_to_store] ", "except: [no_web_calls] ", `except names "no_web_calls"`},
		{"an API nobody says how to reach", adr, "services:\n  - id: example_worker\n", "services:\n  - id: example_database\n", "is called only through its API"},
		{"an address of a service that is not called there", adr, "services:\n  - id: example_worker\n", "services:\n  - id: example_database\n", "takes no data_api traffic"},
		{"an address of a service nobody reviewed", adr, "services:\n  - id: example_worker\n", "services:\n  - id: example_store\n", "is not the id of a reviewed service"},
		{"reviewed and not reviewed", adr, "not_reviewed: [] ", "not_reviewed: [{id: example_worker, because: Nobody worked out which address it has.}] ", "is also in services"},
		{"an address without its page", adr, "        page: https://docs.example.test/network/addresses\n        endpoints: [route, address] ", "        endpoints: [route, address] ", `page "" is not on docs.example.test`},
		{"an unknown kind of endpoint", adr, "endpoints: [route, address] ", "endpoints: [route, gateway] ", "endpoints must be route or address"},
		{"an own name for an endpoint that is not there", adr, "endpoints: [route, address] ", "endpoints: [route] ", "own_name_only is about an address endpoint"},
		{"another service a call needs that nobody can check", adr, "          service: example_worker ", "          service: example_store ", `not_enough names the service "example_store", which is not in services`},
		{"an endpoint the other service does not have", adr, "endpoints: [route, address] ", "endpoints: [address] ", `not_enough asks for an endpoint of kind "route", which example_worker does not have`},
		{"a name for calls nobody wrote", adr, "only_for: [store_reader] ", "only_for: [store_writer] ", `only_for names "store_writer"`},
		{"an address port the quote does not give", adr, "number: 443", "number: 444", "no quote contains the number 444"},
		{"another name that is a name", adr, "other_names: [worker-admin] ", "other_names: [worker-files] ", `other_names repeats "worker-files"`},
		{"another name twice", adr, "names: [worker-secure]", "names: [worker-admin]", `other_names repeats "worker-admin"`},
		{"another name on no page", adr, "{page: https://docs.example.test/worker/private, names: [worker-secure]", "{names: [worker-secure]", `page "" is not on docs.example.test`},
		{"an endpoint name on somebody else's page", adr, "endpoint_page: https://docs.example.test/worker/private", "endpoint_page: https://example.test/worker", `page "https://example.test/worker" is not on docs.example.test`},
		{"code in an unknown place", adr, "place: provider_network ", "place: internet ", "place must be provider_network or own_subnets"},
		{"code in two places at once", adr, `when: {vpc_attached: ["false"]}`, `when: {vpc_attached: ["true", "false"]}`, "two entries hold for the same settings"},
		{"a service outside the network that is not in the directory", adr, "  - services: [example_store]\n", "  - services: [example_shop]\n", `"example_shop" is not in _directory.yaml`},
		{"a service outside the network twice", adr, "  - services: [example_store]\n", "  - services: [example_store, example_store]\n", "example_store is listed twice"},
		{"a service outside the network whose code runs in it", adr, "  - services: [example_store]\n", "  - services: [example_store, example_worker]\n", "example_worker runs in subnets of the design when a setting says so"},
		{"a call the provider does not make", adr, "mechanisms: [store_reader]\n", "mechanisms: [client_tools]\n", "is not a connection of this service that the service itself makes"},
		{"an exception to a rule nobody wrote", db, "except: [no_example_functions]", "except: [no_example_functions, no_example_servers]", `except names "no_example_servers"`},
		{"an exception to a rule that two files wrote", fw, "id: example_firewall\n", "id: example_firewall\nnot_supported:\n  - mechanism: no_example_functions\n    statement: The firewall does not call functions.\n    to: [example_function]\n    purpose: [request]\n    fix: Put a program between them.\n    sources:\n      - {url: https://docs.example.test/firewall/functions, quote: Requests to Example Function are not supported here., checked: 2026-01-15}\n", `"no_example_functions", which 2 files list as not_supported`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files := readmeExample(t)
			before := string(files[c.file].Data)
			if strings.Count(before, c.old) != 1 {
				t.Fatalf("%q is in the example %d times, want once", c.old, strings.Count(before, c.old))
			}
			files[c.file] = &fstest.MapFile{Data: []byte(strings.Replace(before, c.old, c.new, 1))}
			_, err := LoadServices(files)
			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Errorf("got %v\nwant %q", err, c.says)
			}
		})
	}
}

// Code that runs only in jobs is customer code that no event starts by a general rule. Every other word is refused.
func TestLoadServices_CustomerCodeInJobs(t *testing.T) {
	load := func(answer string) (ServiceData, error) {
		files := readmeExample(t)
		files["example_function.yaml"] = &fstest.MapFile{Data: []byte(`
id: example_function
runs_customer_code:
  answer: ` + answer + `
  conditions: []
  sources:
    - {url: https://docs.example.test/function/overview, quote: Example Function runs the code you upload., checked: 2026-01-15}
accepts: []
administration_only: true
`)}
		return LoadServices(files)
	}
	for answer, onlyInJobs := range map[string]bool{"true": false, "jobs": true} {
		data, err := load(answer)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range data.Services {
			if s.ID == "example_function" && (!s.Record.RunsCustomerCode.Yes || s.Record.RunsCustomerCode.OnlyInJobs != onlyInJobs) {
				t.Errorf("%s: got %+v", answer, s.Record.RunsCustomerCode)
			}
		}
	}
	for _, answer := range []string{"sometimes", "yes", "", "null"} {
		if _, err := load(answer); err == nil || !strings.Contains(err.Error(), "is required, with answer true, false or jobs") {
			t.Errorf("%q: got %v", answer, err)
		}
	}
}

// A refusal and the general rule "code can call what is accepted" must not contradict each other, whichever was
// written first.
func TestLoadServices_RefusalAgainstTheGeneralRule(t *testing.T) {
	files := readmeExample(t)
	files["example_function.yaml"] = &fstest.MapFile{Data: []byte(`
id: example_function
runs_customer_code:
  answer: true
  conditions: []
  sources:
    - {url: https://docs.example.test/function/overview, quote: Example Function runs the code you upload., checked: 2026-01-15}
accepts: []
administration_only: true
`)}
	data, err := LoadServices(files)
	if err != nil {
		t.Fatal(err)
	}
	q := core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: "example_function"}, Target: core.ConnectionEnd{ServiceID: "example_database"}, Edge: core.EdgeTypeRoutesTo}
	if got := core.CheckConnection(core.NewServiceCatalogue(data.Services), q); got.Verdict != core.ConnectionNotSupported {
		t.Errorf("got %s: %s", got.Verdict, got.Reason)
	}
	db := string(files["example_database.yaml"].Data)
	files["example_database.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(db, "except: [no_example_functions]", "except: []", 1))}
	if _, err := LoadServices(files); err == nil || !strings.Contains(err.Error(), "Add no_example_functions to its except list") {
		t.Errorf("got %v", err)
	}
}

// The same for "it can call any web address": the refusal wins, and the general connection has to say so.
func TestLoadServices_RefusalAgainstAGeneralConnection(t *testing.T) {
	files := readmeExample(t)
	files["example_store.yaml"] = &fstest.MapFile{Data: []byte(`
id: example_store
runs_customer_code:
  answer: false
  sources:
    - {url: https://docs.example.test/store/overview, quote: Example Store keeps files in buckets., checked: 2026-01-15}
accepts:
  - traffic: https
    conditions: []
    sources:
      - {url: https://docs.example.test/store/api, quote: Every file has its own HTTPS address., checked: 2026-01-15}
`)}
	data, err := LoadServices(files)
	if err != nil {
		t.Fatal(err)
	}
	cat := core.NewServiceCatalogue(data.Services)
	for purpose, want := range map[string]core.ConnectionVerdict{
		"request": core.ConnectionNotSupported,
		"":        core.ConnectionNotSupported, // the record says why an unstated arrow can only mean this
		"event":   core.ConnectionNotAssessable,
	} {
		q := core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: "example_database_serverless"}, Target: core.ConnectionEnd{ServiceID: "example_store"}, Edge: core.EdgeTypeRoutesTo, Purpose: purpose}
		if got := core.CheckConnection(cat, q); got.Verdict != want {
			t.Errorf("%q: got %s: %s", purpose, got.Verdict, got.Reason)
		}
	}
	db := string(files["example_database.yaml"].Data)
	files["example_database.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(db, "except: [no_web_calls_to_store]", "except: []", 1))}
	if _, err := LoadServices(files); err == nil || !strings.Contains(err.Error(), "Add no_web_calls_to_store to its except list") {
		t.Errorf("got %v", err)
	}
}

// Some choices are not an attribute: the resource type is the choice, and an identity in also states it.
func TestLoadServices_SettingWithoutAnAttribute(t *testing.T) {
	const attribute, states = "    terraform_attribute: deployment_mode    # leave out if the resource type is the choice and also has the other one\n", "    states: {deployment: serverless}\n"
	without := func(cuts ...string) error {
		files := readmeExample(t)
		db := string(files["example_database.yaml"].Data)
		for _, cut := range cuts {
			if strings.Count(db, cut) != 1 {
				t.Fatalf("%q is not in the example once", cut)
			}
			db = strings.Replace(db, cut, "", 1)
		}
		files["example_database.yaml"] = &fstest.MapFile{Data: []byte(db)}
		_, err := LoadServices(files)
		return err
	}
	if err := without(attribute); err != nil {
		t.Errorf("an identity states it, but: %v", err)
	}
	if err := without(attribute, states); err == nil || !strings.Contains(err.Error(), "needs a terraform_attribute, unless an identity in also states it") {
		t.Errorf("got %v", err)
	}
}

func TestMentionedIn(t *testing.T) {
	for _, c := range []struct {
		name, quote string
		want        bool
	}{
		{"AWS Backup", "AWS Backup copies the table every day.", true},
		{"AWS Backup", "Automatic backups are kept for a week.", false},
		{"AWS Backup", "Backups are kept for a week.", false},
		{"Amazon MQ", "Use RabbitMQ to read the messages.", false},
		{"Amazon SNS", "Choose an SNS topic.", true},
		{"Amazon S3", "Write the file to an Amazon S3 bucket.", true},
	} {
		if got := (directoryIdentity{Name: c.name}).mentionedIn(c.quote); got != c.want {
			t.Errorf("%s in %q: got %v", c.name, c.quote, got)
		}
	}
}

func TestLoadServices_TheSameConnectionInTwoFiles(t *testing.T) {
	files := readmeExample(t)
	files["example_store.yaml"] = &fstest.MapFile{Data: []byte(`
id: example_store
runs_customer_code:
  answer: false
  sources:
    - {url: https://docs.example.test/store/overview, quote: Example Store keeps files in buckets., checked: 2026-01-15}
accepts: []
administration_only: true
connections:
  - mechanism: bulk_load
    summary: The database loads files from a bucket.
    to: [{service: example_database, when: any}]
    purpose: [log_or_export]
    opened_by: service_side
    sent_by: service
    conditions: []
    sources:
      - {url: https://docs.example.test/store/load, quote: Example Database can load files from a bucket., checked: 2026-01-15}
`)}
	if _, err := LoadServices(files); err == nil || !strings.Contains(err.Error(), "is already recorded for") {
		t.Errorf("got %v", err)
	}
}

func TestLoadServices_ReportsEveryProblem(t *testing.T) {
	files := readmeExample(t)
	db := string(files["example_database.yaml"].Data)
	db = strings.Replace(db, "purpose: [event] ", "purpose: [events] ", 1)
	db = strings.Replace(db, "number: 5000", "number: 0", 1)
	files["example_database.yaml"] = &fstest.MapFile{Data: []byte(db)}
	_, err := LoadServices(files)
	if err == nil || !strings.Contains(err.Error(), `not "events"`) || !strings.Contains(err.Error(), "is not a port") {
		t.Errorf("got %v", err)
	}
}

// Looking for a part of each wording first is only a shortcut.
func TestHasOpenWording(t *testing.T) {
	for _, quote := range []string{"Services such as Amazon SQS.", "For example, a queue.", "It includes a queue.", "Including queues.", "Among other services.",
		"A queue, among others.", "Queues and more.", "Queues and other targets.", "Queues and so on.", "Queues, etc.", "ETC and queues", "Targets, e.g. a queue."} {
		if !hasOpenWording(quote) {
			t.Errorf("%q is open wording", quote)
		}
	}
	for _, folder := range []string{"aws/services", "azure/services"} {
		data, err := LoadServices(os.DirFS(folder))
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range data.Citations {
			if got, want := hasOpenWording(c.Quote), openWording.MatchString(c.Quote); got != want {
				t.Errorf("%q: got %v, want %v", c.Quote, got, want)
			}
		}
	}
}
