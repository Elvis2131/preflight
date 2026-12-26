package server_test

import (
	"slices"
	"testing"

	"preflight/core"
	"preflight/ingest"
)

type drawnEnd struct {
	id       string
	settings map[string]string
}

// These connections are drawn on the canvas and go the whole way: ingest reads the identity and the settings, and the
// evaluator answers. The pair files under providers/aws ask the evaluator directly, so they cannot notice a setting
// that gets lost on the way. Every one of these is documented by AWS and was once warned about, refused or missing.
func TestConnectionCheck_DrawnConnections(t *testing.T) {
	is := func(id string) drawnEnd { return drawnEnd{id: id} }
	with := func(id, key, value string) drawnEnd { return drawnEnd{id, map[string]string{key: value}} }
	cat, registry := serviceCatalogue(t, func([]core.CatalogueService) {}), allMappings(t)
	warned := []core.ConnectionVerdict{core.ConnectionNoDocumentedPath, core.ConnectionNotSupported}
	const possible = core.ConnectionPossible

	for _, c := range []struct {
		from, to drawnEnd
		purpose  core.ConnectionPurpose
		want     core.ConnectionVerdict // "" means any answer that is not a warning
	}{
		// Must be possible with the right setting or purpose.
		{with("aws_db_instance", "engine", "postgres"), is("aws_lambda_function"), "", possible},
		{with("aws_lb", "load_balancer_type", "application"), is("aws_lambda_function"), "", possible},
		{is("aws_api_gateway_rest_api"), is("aws_dynamodb_table"), "", possible},
		{is("aws_sfn_state_machine"), is("aws_dynamodb_table"), "", possible},
		{with("aws_elasticache_serverless_cache", "engine", "valkey"), is("aws_dynamodb_table"), "", possible},
		{with("aws_lb", "load_balancer_type", "network"), with("aws_db_instance", "engine", "postgres"), "", possible},
		{with("aws_lb", "load_balancer_type", "network"), with("aws_rds_cluster", "engine", "aurora-mysql"), "", possible},
		{is("aws_ssoadmin_permission_set"), is("aws_directory_service_directory"), "", possible},
		{is("aws_service:transfer-family"), is("aws_lambda_function"), "", possible},
		{is("aws_kinesis_stream"), is("aws_s3_bucket"), "", possible},
		{is("aws_s3_bucket"), is("aws_sfn_state_machine"), "event", possible},
		{is("aws_sqs_queue"), is("aws_sfn_state_machine"), "", possible},
		{is("aws_dynamodb_table"), is("aws_sqs_queue"), "event", possible},
		{is("aws_ecr_repository"), is("aws_sns_topic"), "event", possible},

		// Must never be warned about or refused.
		{is("aws_db_instance"), is("aws_service:cloudwatch"), "", ""},
		{with("aws_db_instance", "engine", "mariadb"), is("aws_service:cloudwatch"), "log_or_export", ""},
		{is("aws_docdb_cluster"), is("aws_service:cloudwatch"), "", ""},
		{is("aws_neptune_cluster"), is("aws_sns_topic"), "", ""},
		{is("aws_memorydb_cluster"), is("aws_s3_bucket"), "", ""},
		{is("aws_route53_zone"), is("aws_service:cloudwatch"), "", ""},
		{is("aws_service:connect-customer"), is("aws_s3_bucket"), "", ""},
		{is("aws_service:athena"), is("aws_db_instance"), "", ""},
		{is("aws_service:inspector"), is("aws_s3_bucket"), "", ""},
		{is("aws_service:macie"), is("aws_cloudwatch_event_bus"), "", ""},
		{is("aws_service:codepipeline"), is("aws_ecs_service"), "", ""},
		{is("aws_neptune_cluster"), is("aws_service:sagemaker-ai"), "", ""},
		{is("aws_ec2_transit_gateway"), is("aws_s3_bucket"), "", ""},
		{is("aws_ec2_transit_gateway"), is("aws_kinesis_firehose_delivery_stream"), "", ""},
		{is("aws_wafv2_web_acl"), is("aws_service:bedrock-agentcore"), "", ""},
		{is("aws_service:bedrock-agentcore"), is("aws_wafv2_web_acl"), "", ""},
		{is("aws_nat_gateway"), is("aws_instance"), "", ""},
		{is("aws_nat_gateway"), is("aws_lb"), "", ""},

		// The settings really matter: these must not come out like their neighbours above.
		{with("aws_lb", "load_balancer_type", "network"), is("aws_lambda_function"), "", core.ConnectionNotSupported},
		{with("aws_db_instance", "engine", "mysql"), is("aws_lambda_function"), "", core.ConnectionNoDocumentedPath},
		{with("aws_lb", "load_balancer_type", "application"), with("aws_db_instance", "engine", "postgres"), "", core.ConnectionNoDocumentedPath},
		{is("aws_sqs_queue"), is("aws_dynamodb_table"), "", core.ConnectionNoDocumentedPath},
	} {
		name := c.from.id + mapText(c.from.settings) + " -> " + c.to.id + mapText(c.to.settings) + " " + string(c.purpose)
		t.Run(name, func(t *testing.T) {
			draw := func(id string, e drawnEnd) core.CanvasNode {
				n := core.CanvasNode{ID: id, Type: core.NodeTypeExternalDependency, Label: id, Capability: map[string]string{}, ServiceID: e.id}
				if m, ok := registry.Lookup(e.id); ok && !m.IsEdgeMapping() {
					n.Type = m.NodeType
				}
				// The palette takes a load balancer's type as sizing and everything else as a service setting.
				if e.id == "aws_lb" {
					n.Sizing = e.settings
				} else {
					n.ServiceSettings = e.settings
				}
				return n
			}
			doc := core.CanvasDocument{Nodes: []core.CanvasNode{draw("a", c.from), draw("b", c.to),
				// A design needs a way in and a data store before it can be read at all.
				{ID: "way-in", Type: core.NodeTypeLoadBalancer, Label: "way in", Capability: map[string]string{}},
				{ID: "store", Type: core.NodeTypeObjectStore, Label: "store", Capability: map[string]string{}}},
				Edges: []core.CanvasEdge{{ID: "arrow", Type: core.EdgeTypeRoutesTo, From: "a", To: "b", Purpose: c.purpose}}}
			res, err := ingest.IngestCanvas(doc, registry, 1)
			if err != nil || res.IR == nil {
				t.Fatalf("%+v, %v", res.Insufficient, err)
			}
			answers := connectionAnswers(res.IR, cat)
			if len(answers) != 1 {
				t.Fatalf("%d answers for one arrow", len(answers))
			}
			got := answers[0].Check
			t.Log(got.Verdict)
			if c.want != "" && got.Verdict != c.want {
				t.Errorf("got %s, want %s: %s", got.Verdict, c.want, got.Reason)
			}
			if c.want == "" && slices.Contains(warned, got.Verdict) {
				t.Errorf("warned about a documented connection: %s", got.Reason)
			}
		})
	}
}

func mapText(m map[string]string) string {
	out := ""
	for _, v := range m {
		out += " " + v
	}
	return out
}
