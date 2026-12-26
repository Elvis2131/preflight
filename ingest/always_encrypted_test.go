package ingest

import (
	"strings"
	"testing"

	"preflight/core"
	"preflight/tests/openservices"
)

// encryptionFinding is what the storage encryption check says about the one database of a design.
func encryptionFinding(t *testing.T, node core.Node) core.Finding {
	t.Helper()
	for _, f := range openservices.BuildFindings(&core.IR{Nodes: []core.Node{node}}, core.Workload{Criticality: "tier1"}) {
		if strings.Contains(f.ID, "-storage-encryption.") {
			return f
		}
	}
	t.Fatal("no storage encryption finding")
	return core.Finding{}
}

// AWS encrypts every DynamoDB table and nobody can turn that off, so no design has to state it. A design that says
// enabled = false has chosen the key AWS owns, not a table in plain text. An RDS database is encrypted only when it says so.
func TestAlwaysEncrypted_TheProviderSettlesItNotTheDesign(t *testing.T) {
	drawn := func(service string, capability map[string]string) core.Node {
		res, err := IngestCanvas(core.CanvasDocument{Nodes: []core.CanvasNode{
			{ID: "x", Type: core.NodeTypeManagedDatabase, ServiceID: service, Capability: capability}, {ID: "entry", Type: core.NodeTypeDNS},
		}}, awsRegistry(t), 1)
		if err != nil || res.IR == nil {
			t.Fatalf("%v %+v", err, res.Insufficient)
		}
		for _, n := range res.IR.Nodes {
			if n.ID == "x" {
				return n
			}
		}
		t.Fatal("no node x")
		return core.Node{}
	}
	written := func(id, src string) core.Node { return ingestNode(t, id, map[string]string{"r.tf": src}) }
	table := func(body string) core.Node {
		return written("aws_dynamodb_table.t", "resource \"aws_dynamodb_table\" \"t\" {\n"+body+"\n}")
	}
	const always, notStated = "always encrypts", "not stated"
	for name, c := range map[string]struct {
		node core.Node
		want string // in the evidence
		met  bool
	}{
		"table":                          {table(``), always, true},
		"table with the AWS key":         {table("server_side_encryption {\n enabled = false\n}"), always, true},
		"table, a variable":              {table("server_side_encryption {\n enabled = var.on\n}"), always, true},
		"drawn table":                    {drawn("aws_dynamodb_table", nil), always, true},
		"drawn table that says false":    {drawn("aws_dynamodb_table", map[string]string{"server_side_encryption": "false"}), always, true},
		"RDS":                            {written("aws_db_instance.d", `resource "aws_db_instance" "d" {}`), notStated, false},
		"RDS under our own name":         {written("aws_db_instance.d", `resource "aws_db_instance" "d" { always_encrypted = { url = "https://x.test", quote = "yes", checked = "2026-01-01" } }`), notStated, false},
		"drawn RDS":                      {drawn("aws_db_instance", nil), notStated, false},
		"drawn RDS under our own name":   {drawn("aws_db_instance", map[string]string{core.AlwaysEncryptedAttr: "true"}), notStated, false},
		"a drawn database of no service": {drawn("", map[string]string{core.AlwaysEncryptedAttr: "true"}), notStated, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := encryptionFinding(t, c.node)
			e := f.Evidence[0]
			if (f.Outcome.Value == "satisfied") != c.met || !strings.Contains(e.Description, c.want) || (e.URL != nil) != c.met {
				t.Errorf("outcome %+v, evidence %+v, want met %v: %s", f.Outcome, e, c.met, c.want)
			}
		})
	}
}

// What a customer can turn off is a default, not a fact about the service. SQS lets a queue go without encryption.
func TestAlwaysEncrypted_NotForWhatCanBeTurnedOff(t *testing.T) {
	registry := awsRegistry(t)
	for _, service := range []string{"aws_sqs_queue", "aws_db_instance", "aws_elasticache_replication_group"} {
		if m, ok := registry.Lookup(service); !ok || m.AlwaysEncrypted != nil {
			t.Errorf("%s: %+v, want a mapping that does not say always encrypted", service, m.AlwaysEncrypted)
		}
	}
}
