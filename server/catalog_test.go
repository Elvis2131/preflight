package server_test

// PC-136: GET /catalog/services must expose the real merged registry's own node
// mappings — never an invented list — so the canvas UI can offer the architect a
// real service picker per node.

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
	azureprovider "preflight/providers/azure"
	"preflight/server"
)

func TestListServiceCatalog_ExcludesEdgeMappings_IncludesKnownRealServices(t *testing.T) {
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatalf("awsprovider.Load(): %v", err)
	}

	entries := server.ListServiceCatalog(reg, core.ServiceCatalogue{})

	byType := map[string]server.ServiceCatalogEntry{}
	for _, e := range entries {
		byType[e.ResourceType] = e
	}

	dbEntry, ok := byType["aws_db_instance"]
	if !ok {
		t.Fatal("expected aws_db_instance in the catalog — a real, mapped node type")
	}
	if dbEntry.NodeType != "managed_database" || dbEntry.CapabilityLevel != "FAILURE_SIMULATION" {
		t.Errorf("aws_db_instance = %+v, want node_type=managed_database capability_level=FAILURE_SIMULATION", dbEntry)
	}

	// aws_wafv2_web_acl_association is a real edge-only mapping (waf.yaml) — it
	// produces no IR node, so it must never appear as a selectable ServiceID.
	for _, e := range entries {
		if e.NodeType == "" {
			t.Errorf("entry %+v has an empty NodeType — an edge mapping leaked into the catalog", e)
		}
	}
}

func TestListServiceCatalog_DeterministicOrder(t *testing.T) {
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatalf("awsprovider.Load(): %v", err)
	}
	first := server.ListServiceCatalog(reg, core.ServiceCatalogue{})
	second := server.ListServiceCatalog(reg, core.ServiceCatalogue{})
	if len(first) != len(second) {
		t.Fatalf("length differs between calls: %d vs %d", len(first), len(second))
	}
	for i := range first {
		if first[i].ResourceType != second[i].ResourceType {
			t.Fatalf("order not deterministic at index %d: %q vs %q", i, first[i].ResourceType, second[i].ResourceType)
		}
	}
	for i := 1; i < len(first); i++ {
		if first[i-1].ResourceType >= first[i].ResourceType {
			t.Errorf("not sorted at index %d: %q >= %q", i, first[i-1].ResourceType, first[i].ResourceType)
		}
	}
}

func TestListServiceCatalogHandler_ServesRealCatalogAsJSON(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /catalog/services", server.ListServiceCatalogHandler())

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/catalog/services", nil)
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var entries []server.ServiceCatalogEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("expected at least one real service catalog entry")
	}
}

// An ingest-only mapping (aws_eip) is understood by HCL ingest but must never reach
// the palette; aws_default_network_acl stopped being ingest-only once the canvas could author it
// (PC-153) and must be offered, and so did aws_instance, by the owner's decision that a drawn EC2
// instance takes part in traffic checks.
func TestListServiceCatalog_OmitsIngestOnlyMappings(t *testing.T) {
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatalf("awsprovider.Load(): %v", err)
	}
	if m, ok := reg.Lookup("aws_eip"); !ok || !m.IngestOnly {
		t.Fatal("test premise: aws_eip must be an ingest-only mapping in the registry")
	}
	offered := map[string]bool{}
	for _, e := range server.ListServiceCatalog(reg, core.ServiceCatalogue{}) {
		offered[e.ResourceType] = true
	}
	if offered["aws_eip"] {
		t.Error("an ingest-only mapping must not be offered by the service catalog")
	}
	if !offered["aws_instance"] {
		t.Error("aws_instance can be drawn and must be offered")
	}
	if !offered["aws_default_network_acl"] {
		t.Error("aws_default_network_acl is canvas-authorable (PC-153) and must be offered")
	}
}

// PC-178: every node mapping reports its local coverage, ingest-only ones included, edges
// excluded, sorted, and the service catalog carries it too.
func TestListLocalCoverage(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	azureRegistry, err := azureprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range azureRegistry {
		registry[k] = v
	}
	got := server.ListLocalCoverage(registry)
	byType := map[string]providers.LocalCoverage{}
	for i, e := range got {
		byType[e.ResourceType] = e.LocalCoverage
		if e.LocalCoverage == "" {
			t.Errorf("%s has no local_coverage", e.ResourceType)
		}
		if i > 0 && got[i-1].ResourceType >= e.ResourceType {
			t.Errorf("not sorted at %s", e.ResourceType)
		}
	}
	if byType["aws_instance"] != providers.LocalAPIOnly {
		t.Errorf("aws_instance = %q, want api_only", byType["aws_instance"])
	}
	if _, ok := byType["aws_eip"]; !ok {
		t.Error("aws_eip (ingest-only, so absent from the service catalog) must still report its local coverage")
	}
	if byType["aws_sqs_queue"] != providers.LocalRealBackend {
		t.Errorf("aws_sqs_queue = %q, want real_backend", byType["aws_sqs_queue"])
	}
	if byType["azurerm_kubernetes_cluster"] != providers.LocalNotEmulated {
		t.Errorf("azurerm_kubernetes_cluster = %q, want not_emulated", byType["azurerm_kubernetes_cluster"])
	}
	if _, ok := byType["aws_route_table_association"]; ok {
		t.Error("an edge mapping was listed")
	}
	// A service no probe has seen says so in its mapping, and nothing is claimed about it.
	if _, ok := byType["aws_vpc_endpoint"]; ok {
		t.Error("aws_vpc_endpoint was never probed, but a coverage is listed for it")
	}
	for _, e := range server.ListServiceCatalog(registry, core.ServiceCatalogue{}) {
		if unprobed := registry[e.ResourceType].LocalCoverageUnprobed != ""; (e.LocalCoverage == "") != unprobed {
			t.Errorf("service catalog entry %s has local_coverage %q", e.ResourceType, e.LocalCoverage)
		}
	}
}

func catalogEntries(t *testing.T) map[string]server.ServiceCatalogEntry {
	t.Helper()
	out := map[string]server.ServiceCatalogEntry{}
	for _, e := range server.ListServiceCatalog(allMappings(t), serviceCatalogue(t, func([]core.CatalogueService) {})) {
		if _, twice := out[e.ResourceType]; twice {
			t.Errorf("%s is listed twice", e.ResourceType)
		}
		out[e.ResourceType] = e
	}
	return out
}

func TestListServiceCatalog_SaysHowFarEachServiceIsCovered(t *testing.T) {
	entries := catalogEntries(t)
	for id, want := range map[string]struct {
		coverage server.ServiceCoverage
		reviewed bool
	}{
		"aws_service:chime":            {server.CoverageListed, false}, // a name, nothing more
		"aws_service:cloudwatch":       {server.CoverageReviewed, true},
		"aws_dynamodb_global_table":    {server.CoverageReviewed, true}, // reviewed together with the table
		"aws_db_instance":              {server.CoverageSimulated, true},
		"azurerm_kubernetes_cluster":   {server.CoverageSimulated, true},
		"azurerm_role_assignment":      {server.CoverageSimulated, true},
		"aws_elasticache_subnet_group": {server.CoverageSimulated, false}, // simulated does not mean reviewed
	} {
		got, ok := entries[id]
		if !ok || got.Coverage != want.coverage || got.ConnectionsReviewed != want.reviewed {
			t.Errorf("%s = %+v, want %+v", id, got, want)
		}
	}
	if e := entries["aws_instance"]; e.Coverage != server.CoverageSimulated { // from Terraform
		t.Errorf("aws_instance = %+v", e)
	}
	for id, e := range entries {
		if e.Coverage == server.CoverageReviewed && !e.ConnectionsReviewed {
			t.Errorf("%s: %+v", id, e)
		}
	}
	if raw := asJSON(t, entries["aws_service:chime"]); raw != `{"resource_type":"aws_service:chime","coverage":"listed","connections_reviewed":false,"settings":[]}` {
		t.Errorf("got %s", raw)
	}
}

// Only a service the canvas can place by its own mapping says what kind of component it is.
func TestListServiceCatalog_AServiceOnlyTerraformCanNameClaimsNoComponent(t *testing.T) {
	registry := maps.Clone(allMappings(t))
	queue := registry["aws_sqs_queue"]
	queue.IngestOnly = true
	registry["aws_sqs_queue"] = queue
	for _, e := range server.ListServiceCatalog(registry, serviceCatalogue(t, func([]core.CatalogueService) {})) {
		if e.ResourceType != "aws_sqs_queue" {
			continue
		}
		if e.NodeType != "" || e.CapabilityLevel != "" || e.LocalCoverage != "" {
			t.Errorf("it claims more than its name: %+v", e)
		}
		if e.Coverage != server.CoverageSimulated || !e.ConnectionsReviewed {
			t.Errorf("a design read from Terraform still simulates it: %+v", e)
		}
		return
	}
	t.Error("it is not listed")
}

func TestListServiceCatalog_OffersTheSettingsThatChangeAnAnswer(t *testing.T) {
	entries := catalogEntries(t)
	setting := func(id, key string) server.ServiceSettingOption {
		t.Helper()
		for _, s := range entries[id].Settings {
			if s.Key == key {
				return s
			}
		}
		t.Fatalf("%s offers no %s: %+v", id, key, entries[id].Settings)
		return server.ServiceSettingOption{}
	}
	engine := setting("aws_db_instance", "engine")
	if engine.Label != "database engine" || engine.SizingField != "" ||
		!slices.Contains(engine.Values, server.ServiceSettingValue{Value: "postgres", Label: "PostgreSQL"}) {
		t.Errorf("engine = %+v", engine)
	}
	if got := setting("aws_lambda_function", "vpc_attached"); len(got.Values) != 2 {
		t.Errorf("vpc_attached = %+v", got)
	}
	// The canvas already asks for this one as sizing, and sizing wins, so a second control must not appear.
	if got := setting("aws_lb", "load_balancer_type"); got.SizingField != "load_balancer_type" {
		t.Errorf("load_balancer_type = %+v, want the sizing field that states it", got)
	}
	// Whether a database keeps a standby decides what losing its zone does, so it can be said on the canvas. It is stated
	// where the engine, the cost and the export read it.
	for id, want := range map[string]string{"aws_db_instance": "multi_az", "aws_elasticache_replication_group": "multi_az_enabled"} {
		if got := setting(id, want); len(got.Values) != 2 || got.CapabilityField != want || !got.InCapability || !strings.Contains(got.Label, "another zone") {
			t.Errorf("%s = %+v, want a choice that is kept among the capabilities", id, got)
		}
	}
	if got := entries["aws_sqs_queue"].Settings; got == nil || len(got) != 0 {
		t.Errorf("a queue has no settings that matter, and says so with an empty list: %v", got)
	}

	// Every offered value is one the evaluator understands, and settles the question.
	cat := serviceCatalogue(t, func([]core.CatalogueService) {})
	for id, e := range entries {
		for _, s := range e.Settings {
			for _, v := range s.Values {
				end := core.ConnectionEnd{ServiceID: id, Settings: map[string]string{s.Key: v.Value}}
				check := core.CheckConnection(cat, core.ConnectionQuestion{Source: end, Target: core.ConnectionEnd{ServiceID: "aws_sqs_queue"}, Edge: core.EdgeTypeRoutesTo})
				if strings.HasPrefix(check.Reason, "Preflight has not reviewed") && strings.Contains(check.Reason, "with the "+s.Label) {
					t.Errorf("%s offers %s = %s, which nobody reviewed: %s", id, s.Key, v.Value, check.Reason)
				}
				for _, m := range check.MissingSettings {
					if m.End == "source" && m.Key == s.Key {
						t.Errorf("%s: %s = %s is stated and still asked for", id, s.Key, v.Value)
					}
				}
			}
		}
	}
}

// A drawn private endpoint states its facts as settings. Every offered value is one ingest reads.
func TestListServiceCatalog_OffersWhatAPrivateEndpointIsFor(t *testing.T) {
	settings := catalogEntries(t)["aws_vpc_endpoint"].Settings
	if len(settings) != 3 || settings[0].Key != "service_name" || settings[1].Key != "vpc_endpoint_type" || settings[2].Key != "private_dns_enabled" {
		t.Fatalf("got %+v", settings)
	}
	services := settings[0].Values
	for _, want := range []server.ServiceSettingValue{{Value: "dynamodb", Label: "Amazon DynamoDB (dynamodb)"}, {Value: "ecr.api", Label: "Amazon ECR (ecr.api)"}} {
		if !slices.Contains(services, want) {
			t.Errorf("%+v is not offered: %+v", want, services)
		}
	}
	seen := map[string]bool{}
	for _, v := range services {
		if seen[v.Value] {
			t.Errorf("%s is offered twice", v.Value)
		}
		seen[v.Value] = true
		ir := ingest.DeriveCanvasIR(core.CanvasDocument{Nodes: []core.CanvasNode{{ID: "e", Type: core.NodeTypeNetworkBoundary, Label: "e", ServiceID: "aws_vpc_endpoint",
			ServiceSettings: map[string]string{"service_name": v.Value, "vpc_endpoint_type": settings[1].Values[1].Value, "private_dns_enabled": settings[2].Values[0].Value}}}}, allMappings(t))
		facts, _ := ir.Nodes[0].RawAttributes[core.ServiceEndpointAttr].(map[string]any)
		if unread := core.UnresolvedInputs(ir.Nodes[0], core.AffectsServiceEndpoint); facts["service"] != v.Value || facts["kind"] != core.EndpointKindAddress || facts["usual_name"] != "yes" || len(unread) > 0 {
			t.Errorf("%s: %+v, unread %v", v.Value, facts, unread)
		}
	}
}

// A drawn network states whether names in it lead to a private endpoint, in the same way.
func TestListServiceCatalog_OffersTheNameSettingsOfANetwork(t *testing.T) {
	settings := catalogEntries(t)["aws_vpc"].Settings
	onOff := []server.ServiceSettingValue{{Value: "true", Label: "on"}, {Value: "false", Label: "off"}}
	want := []server.ServiceSettingOption{{Key: "enable_dns_hostnames", Label: "DNS hostnames", Values: onOff, CapabilityField: "enable_dns_hostnames"}, {Key: "enable_dns_support", Label: "DNS resolution", Values: onOff, CapabilityField: "enable_dns_support"}}
	if !reflect.DeepEqual(settings, want) {
		t.Fatalf("got %+v", settings)
	}
	for value, says := range map[string]any{"true": nil, "false": map[string]any{core.NameLookupHostnames: core.NameLookupOff, core.NameLookupResolution: core.NameLookupOff},
		"": map[string]any{core.NameLookupHostnames: core.NameLookupNotStated, core.NameLookupResolution: core.NameLookupNotStated}} {
		stated := map[string]string{settings[0].Key: value, settings[1].Key: value}
		ir := ingest.DeriveCanvasIR(core.CanvasDocument{Nodes: []core.CanvasNode{{ID: "v", Type: core.NodeTypeNetworkBoundary, Label: "v", ServiceID: "aws_vpc", ServiceSettings: stated},
			{ID: "e", Type: core.NodeTypeNetworkBoundary, Label: "e", ServiceID: "aws_vpc_endpoint"}}}, allMappings(t))
		if got := ir.Nodes[0].RawAttributes[core.NameLookupAttr]; !reflect.DeepEqual(got, says) {
			t.Errorf("%q: got %v, want %v", value, got, says)
		}
	}
}

// A setting the identity itself settles (a serverless variant with its own resource type) is not a choice.
func TestListServiceCatalog_DoesNotAskWhatTheServiceAlreadySays(t *testing.T) {
	record := &core.ServiceRecord{ID: "cache", Settings: []core.ServiceSetting{
		{Key: "deployment", Label: "deployment", Values: []core.SettingValue{{Value: "node_based", Label: "Nodes"}, {Value: "serverless", Label: "Serverless", Also: []string{"none"}}}},
		{Key: "engine", Label: "engine", Values: []core.SettingValue{{Value: "a", Label: "A"}, {Value: "b", Label: "B"}}},
	}}
	cat := core.NewServiceCatalogue([]core.CatalogueService{
		{ID: "cache", Name: "Cache", Provider: "test", Record: record},
		{ID: "serverless_cache", Name: "Serverless cache", Provider: "test", States: map[string]string{"deployment": "serverless"}, Record: record},
	})
	keys := map[string][]string{}
	for _, e := range server.ListServiceCatalog(providers.Registry{}, cat) {
		for _, s := range e.Settings {
			keys[e.ResourceType] = append(keys[e.ResourceType], s.Key)
		}
	}
	if !slices.Equal(keys["cache"], []string{"deployment", "engine"}) || !slices.Equal(keys["serverless_cache"], []string{"engine"}) {
		t.Errorf("got %v", keys)
	}
}

func TestCatalogCoverage_CountsTheThreeClaimsSeparately(t *testing.T) {
	registry, cat := allMappings(t), serviceCatalogue(t, func([]core.CatalogueService) {})
	got := server.CatalogCoverage(registry, cat)
	if len(got) != 2 || got[0].Cloud != "aws" || got[1].Cloud != "azure" {
		t.Fatalf("got %+v, want aws then azure", got)
	}
	count := map[string]*server.CloudCoverage{"aws": {}, "azure": {}}
	for _, e := range server.ListServiceCatalog(registry, cat) {
		s, ok := cat.Service(e.ResourceType)
		if !ok {
			t.Errorf("%s is simulated and the directory does not list it", e.ResourceType)
			continue
		}
		c := count[s.Provider]
		c.Listed++
		if e.ConnectionsReviewed {
			c.Reviewed++
		}
		if e.Coverage == server.CoverageSimulated {
			c.Simulated++
		}
	}
	for _, c := range got {
		if want := count[c.Cloud]; c.Listed != want.Listed || c.Reviewed != want.Reviewed || c.Simulated != want.Simulated {
			t.Errorf("%+v does not match the catalogue's own entries: %+v", c, *want)
		}
		if c.Simulated == 0 || c.Reviewed > c.Listed || c.Simulated > c.Listed {
			t.Errorf("impossible counts: %+v", c)
		}
	}
	if got[0].Listed < 250 || got[0].Reviewed < 9 || got[1].Listed < 8 {
		t.Errorf("got %+v", got)
	}

	// A network rule file adds no service, and a service with no record is never counted as reviewed.
	small := core.NewServiceCatalogue([]core.CatalogueService{{ID: "aws_sqs_queue", Provider: "aws"}, {ID: "x", Provider: "aws"}, {ID: "y", Provider: "aws", Record: &core.ServiceRecord{}}})
	if c := server.CatalogCoverage(registry, small); len(c) != 1 || c[0] != (server.CloudCoverage{Cloud: "aws", Listed: 3, Reviewed: 1, Simulated: 1}) {
		t.Errorf("got %+v", c)
	}
}

func TestCatalogHandlers_ServeTheWholeCatalogue(t *testing.T) {
	get := func(h http.HandlerFunc, into any) {
		t.Helper()
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("status %d: %v", rec.Code, err)
		}
	}
	var entries []server.ServiceCatalogEntry
	get(server.ListServiceCatalogHandler(), &entries)
	var clouds []server.CloudCoverage
	get(server.CatalogCoverageHandler(), &clouds)
	total := 0
	for _, c := range clouds {
		total += c.Listed
	}
	if len(entries) != total || total < 258 {
		t.Errorf("%d services listed, %d counted", len(entries), total)
	}
}

// What AWS says about a service that is ending reaches whoever asks for the catalogue. Each row was read on its page.
func TestCatalogHandlers_SayWhichServicesAreEnding(t *testing.T) {
	rec := httptest.NewRecorder()
	server.ListServiceCatalogHandler()(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	var entries []server.ServiceCatalogEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	got := map[string]server.ServiceCatalogEntry{}
	for _, e := range entries {
		got[e.ResourceType] = e
	}
	for id, want := range map[string]struct{ endedOn, summary string }{
		"aws_appmesh_mesh":                    {"2026-09-30", "AWS ended this service on September 30, 2026."},
		"aws_service:chime":                   {"2026-02-20", "AWS ended this service on February 20, 2026."},
		"aws_service:workmail":                {"", "AWS ends this service on March 31, 2027."},
		"aws_service:kendra":                  {"", "AWS takes no new customers for this service."},
		"aws_service:snowball-edge":           {"", "AWS takes no new customers for this service, and one of its pages says that it has ended."}, // they disagree
		"aws_service:infrastructure-composer": {"", "AWS ended the separate console of this service in December 2026."},                          // not all of it
	} {
		a := got[id].Availability
		if a == nil || a.EndedOn != want.endedOn || a.Summary != want.summary || len(a.Sources) == 0 || !strings.HasPrefix(a.Sources[0].URL, "https://docs.aws.amazon.com/") {
			t.Errorf("%s: got %+v, want %+v", id, a, want)
		}
	}
	for _, id := range []string{"aws_service:chime-sdk", "aws_sqs_queue", "azurerm_mssql_database"} {
		if a := got[id].Availability; a != nil {
			t.Errorf("%s: got %+v", id, a)
		}
	}
	if e := got["aws_service:devops-agent"]; !slices.Contains(e.AlsoCalled, "AWS DevOps Agent") {
		t.Errorf("the old name does not find the renamed service: %+v", e)
	}
}

func servedCatalog(t *testing.T) map[string]server.ServiceCatalogEntry {
	t.Helper()
	rec := httptest.NewRecorder()
	server.ListServiceCatalogHandler()(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	var entries []server.ServiceCatalogEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	out := map[string]server.ServiceCatalogEntry{}
	for _, e := range entries {
		out[e.ResourceType] = e
	}
	return out
}

// People search with the words they use at work. Each finds the service AWS has for it.
func TestCatalogHandlers_SayWhatPeopleSearchFor(t *testing.T) {
	entries := servedCatalog(t)
	for word, ids := range map[string][]string{
		"endpoint": {"aws_vpc_endpoint"}, "private access to S3": {"aws_vpc_endpoint"}, "NAT": {"aws_nat_gateway"}, "IGW": {"aws_internet_gateway"},
		"ALB": {"aws_lb"}, "NLB": {"aws_lb"}, "Postgres": {"aws_db_instance", "aws_rds_cluster"}, "Redis": {"aws_elasticache_replication_group"}, "Kafka": {"aws_msk_cluster"},
		"firewall": {"aws_networkfirewall_firewall", "aws_wafv2_web_acl", "aws_security_group", "aws_network_acl"}, "bucket": {"aws_s3_bucket"},
		"container": {"aws_ecs_service", "aws_eks_cluster"}, "function": {"aws_lambda_function"},
		"private link": {"aws_vpc_endpoint"}, "scheduler": {"aws_cloudwatch_event_bus"}, "pub/sub": {"aws_sns_topic"}, "pubsub": {"aws_sns_topic"}, "bastion": {"aws_instance"},
		"logs": {"aws_service:cloudwatch"}, "monitoring": {"aws_service:cloudwatch"}, "metrics": {"aws_service:cloudwatch"}, "alarm": {"aws_service:cloudwatch"},
		"encryption key": {"aws_kms_key"}, "user pool": {"aws_cognito_user_pool"}, "REST API": {"aws_api_gateway_rest_api"}, "WebSocket": {"aws_api_gateway_rest_api"}, "GraphQL": {"aws_service:appsync"},
		"workflow": {"aws_sfn_state_machine"}, "ETL": {"aws_glue_job"}, "data warehouse": {"aws_redshift_cluster"},
		"elastic IP": {"aws_nat_gateway"}, "static IP": {"aws_nat_gateway"}, "file storage": {"aws_service:elastic-file-system", "aws_service:fsx", "aws_s3_bucket"},
	} {
		for _, id := range ids {
			if !slices.Contains(entries[id].SearchedAs, word) {
				t.Errorf("%q does not find %s: %q", word, id, entries[id].SearchedAs)
			}
		}
	}
	for _, name := range []string{"AWS PrivateLink", "gateway endpoint", "interface endpoint"} {
		if e := entries["aws_vpc_endpoint"]; !slices.Contains(e.AlsoCalled, name) {
			t.Errorf("a VPC endpoint is not known as %q: %q", name, e.AlsoCalled)
		}
	}
}

// Which services AWS runs outside the design's network, so that the canvas never has a list of its own.
func TestCatalogHandlers_SayWhatLiesOutsideTheNetwork(t *testing.T) {
	rec := httptest.NewRecorder()
	server.ListServiceCatalogHandler()(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	var entries []server.ServiceCatalogEntry
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	outside := map[string]bool{}
	for _, e := range entries {
		if len(e.OutsideNetwork) == 0 {
			continue
		}
		outside[e.ResourceType] = true
		for _, s := range e.OutsideNetwork {
			if !strings.HasPrefix(s.URL, "https://docs.aws.amazon.com/") || s.Quote == "" || s.Checked == "" {
				t.Errorf("%s: %+v is no source", e.ResourceType, s)
			}
		}
	}
	for _, id := range []string{"aws_s3_bucket", "aws_dynamodb_table", "aws_dynamodb_global_table", "aws_sqs_queue", "aws_cloudfront_distribution", "aws_route53_record", "aws_route53_zone", "aws_api_gateway_rest_api"} {
		if !outside[id] {
			t.Errorf("%s: the catalogue does not say that it lies outside the network", id)
		}
	}
	// A function and a search domain can be in subnets or not, so nothing is said about them.
	for _, id := range []string{"aws_db_instance", "aws_lb", "aws_instance", "aws_lambda_function", "aws_opensearch_domain", "aws_subnet", "aws_nat_gateway"} {
		if outside[id] {
			t.Errorf("%s: the catalogue says that it cannot be in a subnet", id)
		}
	}
}
