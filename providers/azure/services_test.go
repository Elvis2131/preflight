package azure

import (
	"strings"
	"testing"

	"preflight/core"
	"preflight/providers/internal/servicetest"
)

// cloud is these records for the checks every cloud shares.
func cloud(t *testing.T) servicetest.Cloud {
	t.Helper()
	data, err := LoadServices()
	if err != nil {
		t.Fatal(err)
	}
	return servicetest.Cloud{Data: data, Docs: "https://learn.microsoft.com/en-us/"}
}

func TestServiceDirectory_CoversTheMappings(t *testing.T) {
	cat := core.NewServiceCatalogue(cloud(t).Data.Services)
	registry, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for id := range registry {
		if _, ok := cat.Service(id); !ok {
			t.Errorf("%s is mapped but not in services/_directory.yaml", id)
		}
	}
}

func TestServiceCitations_AreNotFromTheFuture(t *testing.T) {
	servicetest.CitationsAreNotFromTheFuture(t, cloud(t))
}

func TestCheckConnection_EveryPairHasOneCompleteAnswer(t *testing.T) {
	servicetest.EveryPairHasOneCompleteAnswer(t, cloud(t))
}

func TestCheckConnection_EverySettingHasOneCompleteAnswer(t *testing.T) {
	servicetest.EverySettingHasOneCompleteAnswer(t, cloud(t))
}

// Each row of testdata/pairs was worked out from the Microsoft page it names, before looking at what the data says.
func TestCheckConnection_PairFiles(t *testing.T) {
	servicetest.PairFiles(t, cloud(t), "testdata/pairs")
}

// The answers that are easy to get wrong, worked out from the Microsoft pages and not from the output.
func TestCheckConnection_KnownAnswers(t *testing.T) {
	cat := core.NewServiceCatalogue(cloud(t).Data.AsWritten)
	const (
		dns, waf, gateway, aks = "azurerm_dns_a_record", "azurerm_web_application_firewall_policy", "azurerm_application_gateway", "azurerm_kubernetes_cluster"
		sql, redis, queue      = "azurerm_mssql_database", "azurerm_redis_cache", "azurerm_servicebus_queue"
		fn, vault, logs        = "azurerm_linux_function_app", "azurerm_key_vault", "azurerm_log_analytics_workspace"
		storage, role          = "azurerm_storage_account", "azurerm_role_assignment"
	)
	const possible, amber, red, unknown, none = core.ConnectionPossible, core.ConnectionNoDocumentedPath, core.ConnectionNotSupported, core.ConnectionNotAssessable, core.ConnectionNotTraffic

	cases := []struct {
		from, to, purpose string
		want              core.ConnectionVerdict
		mentions          string
	}{
		// The golden design.
		{dns, gateway, "", possible, "address"},
		{waf, gateway, "", possible, ""},
		{gateway, waf, "", possible, ""},
		{gateway, aks, "", possible, ""},
		{aks, sql, "", possible, "Code you run"},
		{aks, redis, "", possible, "Code you run"},
		{aks, queue, "", possible, "Code you run"},
		{role, aks, "", none, "permissions"},

		// Nothing in Azure carries data between these by itself.
		{sql, redis, "", amber, ""},
		{redis, sql, "", amber, ""},
		{queue, redis, "", amber, ""},
		{queue, sql, "event", amber, ""},
		{redis, queue, "replication", amber, ""},
		{waf, queue, "log_or_export", amber, ""},

		// Microsoft lists what a firewall policy can be attached to.
		{waf, sql, "request", red, "not on that list"},
		{waf, redis, "request", red, "not on that list"},
		{waf, sql, "", amber, ""},

		// Real, though none of them looks it.
		{gateway, sql, "", possible, ""},        // the gateway also passes TCP on
		{redis, queue, "event", possible, ""},   // Redis tells Event Grid, which can write to a queue
		{queue, queue, "", possible, ""},        // forwarding, inside a namespace
		{sql, sql, "replication", possible, ""}, // active geo-replication
		{redis, redis, "replication", possible, ""},
		{sql, vault, "", possible, "key"},
		{sql, fn, "event", possible, ""},
		{queue, fn, "", possible, ""},
		{redis, storage, "log_or_export", possible, ""},
		{waf, logs, "log_or_export", possible, ""},
		{waf, queue, "event", possible, "changed or deleted the policy"}, // Event Grid hears about every resource
		{redis, redis, "log_or_export", possible, "storage account"},
		{queue, queue, "administration", possible, "settings"}, // Geo-Disaster Recovery, without the messages

		// SQL may call every address under servicebus.windows.net, and the page only says Event Hubs.
		{sql, queue, "", unknown, ""},
		{sql, queue, "event", unknown, ""},
		{sql, queue, "log_or_export", unknown, ""},
		// The vault a cache calls is Azure's own, never one in a design.
		{redis, vault, "", unknown, ""},
		// Nobody has read every page on what a cluster can send by itself, but code in it can call anything.
		{aks, waf, "request", unknown, ""},
	}
	for _, c := range cases {
		q := core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: c.from}, Target: core.ConnectionEnd{ServiceID: c.to}, Edge: core.EdgeTypeRoutesTo, Purpose: c.purpose}
		if c.purpose == "replication" {
			q.Edge = core.EdgeTypeReplicatesTo
		}
		if got := core.CheckConnection(cat, q); got.Verdict != c.want || !strings.Contains(got.Reason, c.mentions) {
			t.Errorf("%s -> %s %q\n got %s: %s\nwant %s: %s", c.from, c.to, c.purpose, got.Verdict, got.Reason, c.want, c.mentions)
		}
	}
}

// Real connections that a quick reading of the pages would refuse, and services nobody has reviewed. None may ever
// draw a warning.
func TestCheckConnection_NeverWarnsAboutRealConnections(t *testing.T) {
	servicetest.NeverWarns(t, cloud(t), [][2]string{
		{"azurerm_application_gateway", "azurerm_mssql_database"},
		{"azurerm_application_gateway", "azurerm_redis_cache"},
		{"azurerm_application_gateway", "azurerm_key_vault"},
		{"azurerm_key_vault", "azurerm_application_gateway"},
		{"azurerm_application_gateway", "azurerm_web_application_firewall_policy"},
		{"azurerm_web_application_firewall_policy", "azurerm_cdn_frontdoor_profile"},
		{"azurerm_cdn_frontdoor_profile", "azurerm_web_application_firewall_policy"},
		{"azurerm_web_application_firewall_policy", "azurerm_log_analytics_workspace"},
		{"azurerm_dns_a_record", "azurerm_mssql_database"},
		{"azurerm_dns_a_record", "azurerm_kubernetes_cluster"},
		{"azurerm_kubernetes_cluster", "azurerm_mssql_database"},
		{"azurerm_kubernetes_cluster", "azurerm_redis_cache"},
		{"azurerm_kubernetes_cluster", "azurerm_servicebus_queue"},
		{"azurerm_kubernetes_cluster", "azurerm_container_registry"},
		{"azurerm_kubernetes_cluster", "azurerm_role_assignment"},
		{"azurerm_role_assignment", "azurerm_kubernetes_cluster"},
		{"azurerm_servicebus_queue", "azurerm_kubernetes_cluster"},
		{"azurerm_redis_cache", "azurerm_kubernetes_cluster"},
		{"azurerm_mssql_database", "azurerm_kubernetes_cluster"},
		{"azurerm_mssql_database", "azurerm_key_vault"},
		{"azurerm_mssql_database", "azurerm_eventhub"},
		{"azurerm_mssql_database", "azurerm_fabric_capacity"},
		{"azurerm_eventhub", "azurerm_mssql_database"},
		{"azurerm_redis_cache", "azurerm_key_vault"},
		{"azurerm_redis_cache", "azurerm_storage_account"},
		{"azurerm_storage_account", "azurerm_redis_cache"},
		{"azurerm_servicebus_queue", "azurerm_eventhub"},
		{"azurerm_servicebus_queue", "azurerm_key_vault"},
		{"azurerm_servicebus_queue", "azurerm_fabric_capacity"},
		{"azurerm_eventhub", "azurerm_servicebus_queue"},
		{"azurerm_web_application_firewall_policy", "azurerm_servicebus_queue"},
	})
}
