package aws_test

import (
	"slices"
	"testing"

	"preflight/core"
	"preflight/providers/aws"
)

// The port a design test may use when nobody stated one. Every number was read on an AWS page; its quote is in the
// service record. No row may get a port that depends on something the design leaves open.
func TestDocumentedDefaultPorts(t *testing.T) {
	data, err := aws.LoadServices()
	if err != nil {
		t.Fatal(err)
	}
	cat := core.NewServiceCatalogue(data.AsWritten)
	type s = map[string]string
	const cache, kafka = "aws_elasticache_replication_group", "aws_msk_cluster"
	for _, c := range []struct {
		service  string
		settings s
		want     []int
	}{
		{cache, s{"engine": "redis"}, []int{6379}}, // both deployment options agree
		{cache, s{"engine": "valkey", "deployment": "node_based"}, []int{6379}},
		{cache, s{"engine": "redis", "deployment": "serverless"}, []int{6379}},
		{cache, s{"engine": "memcached", "deployment": "serverless"}, []int{11211}},
		{cache, s{"engine": "memcached", "deployment": "node_based"}, []int{11211}},
		{cache, s{"deployment": "node_based"}, nil},
		{cache, s{"deployment": "serverless"}, nil},
		{cache, nil, nil},
		{"aws_elasticache_serverless_cache", s{"engine": "valkey"}, []int{6379}},
		{"aws_elasticache_serverless_cache", s{"engine": "memcached"}, []int{11211}},
		{"aws_elasticache_serverless_cache", nil, nil},
		{kafka, s{"client_authentication": "iam"}, []int{9098}},
		{kafka, s{"client_authentication": "scram"}, []int{9096}},
		{kafka, s{"client_authentication": "tls"}, []int{9094}},
		{kafka, s{"client_authentication": "plaintext"}, []int{9092}},
		{kafka, nil, nil},
		{"aws_opensearch_domain", nil, []int{443}},
		{"aws_rds_cluster", s{"engine": "aurora-mysql"}, []int{3306}},
		{"aws_rds_cluster", s{"engine": "aurora-postgresql"}, []int{5432}},
		{"aws_rds_cluster", nil, nil},
		{"aws_mq_broker", s{"engine": "activemq"}, []int{61617}},
		{"aws_mq_broker", s{"engine": "rabbitmq"}, []int{5671}},
		{"aws_mq_broker", nil, nil},
		{"aws_memorydb_cluster", nil, []int{6379}},
		{"aws_docdb_cluster", nil, []int{27017}},
		{"aws_neptune_cluster", nil, []int{8182}},
		{"aws_redshift_cluster", nil, []int{5439}},
		{"aws_service:elastic-file-system", nil, []int{2049}},
		// A directory listens on many ports, one for each protocol, and no page calls one of them the default.
		{"aws_directory_service_directory", nil, nil},
	} {
		if _, ok := cat.Service(c.service); !ok {
			t.Errorf("%s is not in the directory", c.service)
		}
		got := core.CheckConnection(cat, core.ConnectionQuestion{
			Source: core.ConnectionEnd{ServiceID: "aws_instance"}, Target: core.ConnectionEnd{ServiceID: c.service, Settings: c.settings}, Edge: core.EdgeTypeRoutesTo, Purpose: "request",
		})
		if got.Verdict != core.ConnectionPossible {
			t.Errorf("%s %v: %s, want a program to be able to call it", c.service, c.settings, got.Verdict)
		}
		var ports []int
		for _, p := range got.Ports {
			ports = append(ports, p.Number)
			if p.Provenance.Kind != core.KindAssumed || len(p.Evidence) == 0 || p.Protocol != "tcp" {
				t.Errorf("%s %v: port %d is %s over %s with %d sources, want an assumed one with its page", c.service, c.settings, p.Number, p.Provenance.Kind, p.Protocol, len(p.Evidence))
			}
		}
		if !slices.Equal(ports, c.want) {
			t.Errorf("%s %v: default ports %v, want %v", c.service, c.settings, ports, c.want)
		}
	}
}
