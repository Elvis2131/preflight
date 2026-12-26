package aws

import (
	"fmt"
	"os"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/core"
	"preflight/providers"
)

func loadServices(t *testing.T) providers.ServiceData {
	t.Helper()
	data, err := LoadServices()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The directory names everything a design can: the palette and every mapped node resource.
func TestServiceDirectory_CoversThePalette(t *testing.T) {
	cat := core.NewServiceCatalogue(loadServices(t).Services)
	id := regexp.MustCompile(`"?resource_type"?: "([^"]+)"`)
	for _, file := range []string{"awsServiceDirectory.ts", "awsCatalog.ts"} {
		content, err := os.ReadFile("../../canvas/src/" + file)
		if err != nil {
			t.Fatal(err)
		}
		found := id.FindAllStringSubmatch(string(content), -1)
		if len(found) < 20 {
			t.Fatalf("%s: found only %d services, so this test is not reading it properly", file, len(found))
		}
		for _, m := range found {
			if _, ok := cat.Service(m[1]); !ok {
				t.Errorf("%s: %s is in the palette but not in services/_directory.yaml", file, m[1])
			}
		}
	}
	registry, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for resourceType, m := range registry {
		if _, ok := cat.Service(resourceType); !ok && !m.IsEdgeMapping() {
			t.Errorf("%s is mapped but not in services/_directory.yaml", resourceType)
		}
	}
}

func TestServiceCitations_AreNotFromTheFuture(t *testing.T) {
	today := time.Now().UTC().AddDate(0, 0, 1).Format(time.DateOnly) // a day of slack for time zones
	for _, c := range loadServices(t).Citations {
		if c.Checked > today {
			t.Errorf("%s: %s: checked %s", c.File, c.Fact, c.Checked)
		}
	}
}

var trafficEdges = []core.EdgeType{core.EdgeTypeRoutesTo, core.EdgeTypeReadsWrites, core.EdgeTypeAuthenticatesVia, core.EdgeTypeReplicatesTo}
var everyEdge = append([]core.EdgeType{core.EdgeTypeDependsOn, core.EdgeTypeContainedIn}, trafficEdges...)
var everyPurpose = append([]string{""}, core.ConnectionUses()...)

// answerProblem says what an answer lacks, or "".
func answerProblem(c core.ConnectionCheck) string {
	switch c.Verdict {
	case core.ConnectionNoDocumentedPath, core.ConnectionNotSupported:
		if c.Fix == "" || c.Checked == "" || len(c.Evidence) == 0 {
			return "a warning or refusal without a fix, a date or a source"
		}
	case core.ConnectionPossible:
		if len(c.Ways) == 0 || len(c.Evidence) == 0 {
			return "a possible answer without a documented way"
		}
	case core.ConnectionNotAssessable, core.ConnectionNotTraffic:
	default:
		return fmt.Sprintf("unknown verdict %q", c.Verdict)
	}
	for _, e := range c.Evidence {
		if !strings.HasPrefix(e.URL, "https://docs.aws.amazon.com/") || e.Quote == "" || e.Checked == "" {
			return "evidence without a url, quote or date"
		}
	}
	if c.Reason == "" || c.Provenance.Kind != core.KindDerived {
		return "no reason or no provenance"
	}
	return ""
}

func TestCheckConnection_EveryPairHasOneCompleteAnswer(t *testing.T) {
	cat := core.NewServiceCatalogue(loadServices(t).Services)
	ids := cat.IDs()
	inParallel(len(ids), func(i int) {
		for _, to := range ids {
			for _, edge := range everyEdge {
				for _, purpose := range everyPurpose {
					q := core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: ids[i]}, Target: core.ConnectionEnd{ServiceID: to}, Edge: edge, Purpose: purpose}
					if problem := answerProblem(core.CheckConnection(cat, q)); problem != "" {
						t.Errorf("%s -> %s %s %q: %s", ids[i], to, edge, purpose, problem)
					}
				}
			}
		}
	})
}

func inParallel(n int, do func(i int)) {
	next := make(chan int)
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for i := range next {
				do(i)
			}
		})
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
}

// reviewed lists one identity per record, with every combination of its settings including "not stated".
func reviewed(cat core.ServiceCatalogue) []core.ConnectionEnd {
	var ends []core.ConnectionEnd
	for _, id := range cat.IDs() {
		s, _ := cat.Service(id)
		if s.Record == nil {
			continue
		}
		combos := []map[string]string{{}}
		for _, setting := range s.Record.Settings {
			for _, c := range slices.Clone(combos) {
				for _, v := range setting.Values {
					with := map[string]string{setting.Key: v.Value}
					for k, other := range c {
						with[k] = other
					}
					combos = append(combos, with)
				}
			}
		}
		for _, c := range combos {
			ends = append(ends, core.ConnectionEnd{ServiceID: id, Settings: c})
		}
	}
	return ends
}

func TestCheckConnection_EverySettingHasOneCompleteAnswer(t *testing.T) {
	cat := core.NewServiceCatalogue(loadServices(t).Services)
	ends := reviewed(cat)
	inParallel(len(ends), func(i int) {
		for _, to := range ends {
			for _, edge := range trafficEdges {
				for _, purpose := range everyPurpose {
					q := core.ConnectionQuestion{Source: ends[i], Target: to, Edge: edge, Purpose: purpose}
					got := core.CheckConnection(cat, q)
					if problem := answerProblem(got); problem != "" {
						t.Errorf("%+v: %s", q, problem)
					}
					if again := core.CheckConnection(cat, q); !reflect.DeepEqual(got, again) {
						t.Errorf("%+v: two different answers", q)
					}
				}
			}
		}
	})
}

// What reviewers asked for by name (ADR-009). Each row was checked against the cited pages, not against the output.
func TestCheckConnection_KnownAnswers(t *testing.T) {
	cat := core.NewServiceCatalogue(loadServices(t).Services)
	const (
		rds, dynamo, fn, sqs = "aws_db_instance", "aws_dynamodb_table", "aws_lambda_function", "aws_sqs_queue"
		lb, s3, logs, waf    = "aws_lb", "aws_s3_bucket", "aws_service:cloudwatch", "aws_wafv2_web_acl"
		kms, acm, directory  = "aws_kms_key", "aws_acm_certificate", "aws_directory_service_directory"
	)
	engine := func(v string) map[string]string { return map[string]string{"engine": v} }
	alb, nlb, gwlb := map[string]string{"load_balancer_type": "application"}, map[string]string{"load_balancer_type": "network"}, map[string]string{"load_balancer_type": "gateway"}
	inVPC, outsideVPC := map[string]string{"vpc_attached": "true"}, map[string]string{"vpc_attached": "false"}
	const possible, amber, red, unknown = core.ConnectionPossible, core.ConnectionNoDocumentedPath, core.ConnectionNotSupported, core.ConnectionNotAssessable

	cases := []struct {
		from     string
		with     map[string]string
		to       string
		toWith   map[string]string
		purpose  string
		want     core.ConnectionVerdict
		mentions string
	}{
		{rds, nil, dynamo, nil, "", amber, "unless the database engine of Amazon RDS is Oracle, SQL Server or Db2"},
		{rds, engine("postgres"), dynamo, nil, "", amber, "no documented way"},
		{rds, engine("mysql"), dynamo, nil, "", amber, "no documented way"},
		{rds, engine("oracle-ee"), dynamo, nil, "", unknown, ""},
		{rds, engine("aurora-postgresql"), dynamo, nil, "", unknown, "has not reviewed"},
		{rds, engine("postgres"), fn, nil, "", possible, ""},
		{rds, engine("mysql"), fn, nil, "", amber, ""},
		{rds, nil, fn, nil, "", unknown, "Possible with: PostgreSQL"},
		{rds, engine("mysql"), s3, nil, "", possible, "snapshot"},
		{rds, nil, logs, nil, "", possible, ""},
		{rds, engine("postgres"), rds, engine("postgres"), "replication", possible, "replica"},
		{rds, engine("postgres"), rds, engine("mysql"), "replication", amber, ""},
		{rds, engine("mysql"), rds, engine("mariadb"), "replication", unknown, ""}, // binary logs cross these two; AWS does not say how far
		{rds, engine("custom-oracle-ee"), rds, engine("custom-oracle-ee"), "replication", unknown, "has not reviewed"},
		{rds, engine("custom-oracle-ee"), logs, nil, "", unknown, "has not reviewed"},
		{rds, nil, kms, nil, "", possible, "KMS"},
		{rds, engine("postgres"), directory, nil, "", possible, "checks who is signing in"},
		{rds, nil, directory, nil, "", unknown, "Possible with: PostgreSQL, MySQL, Oracle, SQL Server, Db2."},
		{s3, nil, rds, engine("mysql"), "", possible, "backup"},
		{s3, nil, rds, engine("postgres"), "", possible, ""},

		{lb, alb, fn, nil, "", possible, "calls the function"},
		{lb, nlb, fn, nil, "", red, ""},
		{lb, nil, fn, nil, "", unknown, "Possible with: Application. Not supported with: Network, Gateway."},
		{lb, nlb, rds, engine("postgres"), "", possible, ""},
		{lb, alb, rds, engine("postgres"), "", amber, "HTTP requests or HTTPS requests. Amazon RDS takes TCP connections in its own protocol"},
		{lb, alb, dynamo, nil, "", amber, "no documented way"},
		{lb, nlb, lb, alb, "", possible, ""},
		{lb, alb, s3, nil, "log_or_export", possible, "logs"},
		{lb, gwlb, dynamo, nil, "", unknown, ""},
		{lb, gwlb, fn, nil, "", red, ""},
		{lb, alb, acm, nil, "", possible, "certificate"},
		{acm, nil, lb, alb, "", possible, "certificate"},

		{fn, nil, dynamo, nil, "", possible, ""},
		{fn, nil, s3, nil, "", possible, ""},
		{fn, nil, sqs, nil, "", possible, ""},
		{fn, nil, logs, nil, "log_or_export", possible, ""},
		{fn, nil, s3, nil, "administration", possible, "administer"},
		{fn, nil, waf, nil, "request", unknown, ""}, // managing a service is never a mistake, even when the arrow says request
		{fn, inVPC, rds, engine("postgres"), "event", possible, "inside your VPC"},
		{fn, inVPC, rds, engine("postgres"), "", possible, "inside your VPC"},
		{fn, outsideVPC, rds, engine("postgres"), "", possible, "over the internet"},

		{sqs, nil, fn, nil, "", possible, "Lambda reads the queue"},
		{dynamo, nil, fn, nil, "event", possible, "Lambda reads the queue or stream"},
		{sqs, nil, dynamo, nil, "", amber, ""},
		{sqs, nil, rds, engine("postgres"), "", amber, ""},
		{sqs, nil, s3, nil, "", amber, ""},
		{sqs, nil, sqs, nil, "", possible, "dead-letter"},
		{dynamo, nil, s3, nil, "", possible, "export"},
		{dynamo, nil, dynamo, nil, "replication", possible, "global table"},

		{s3, nil, fn, nil, "event", possible, ""},
		{s3, nil, sqs, nil, "event", possible, ""},
		{s3, nil, dynamo, nil, "event", red, "not on that list"},
		{s3, nil, dynamo, nil, "", possible, "creates a new table"},
		{s3, nil, s3, nil, "replication", possible, ""},
		{s3, nil, logs, nil, "event", unknown, ""}, // the list has no logs on it, but nobody has looked at what CloudWatch collects
		{logs, nil, waf, nil, "request", unknown, ""},
		{s3, nil, kms, nil, "", possible, "KMS"},
		{sqs, nil, kms, nil, "", possible, "KMS"},
		{dynamo, nil, kms, nil, "", possible, "KMS"},

		{waf, nil, lb, alb, "", possible, ""},
		{lb, alb, waf, nil, "", possible, ""},
		{waf, nil, lb, nlb, "request", red, "only when its load balancer type is Application"},
		{waf, nil, rds, nil, "request", red, "Amazon RDS is not on that list"},
		{waf, nil, rds, engine("postgres"), "", amber, ""},
		{waf, nil, s3, nil, "", possible, "log"},
		{waf, nil, "aws_cloudfront_distribution", nil, "", possible, ""},
		{waf, nil, "aws_service:bedrock-agentcore", nil, "", possible, ""},
	}
	for _, c := range cases {
		q := core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: c.from, Settings: c.with}, Target: core.ConnectionEnd{ServiceID: c.to, Settings: c.toWith},
			Edge: core.EdgeTypeRoutesTo, Purpose: c.purpose}
		if c.purpose == "replication" {
			q.Edge = core.EdgeTypeReplicatesTo
		}
		if got := core.CheckConnection(cat, q); got.Verdict != c.want || !strings.Contains(got.Reason, c.mentions) {
			t.Errorf("%s %v -> %s %v %q\n got %s: %s\nwant %s: %s", c.from, c.with, c.to, c.toWith, c.purpose, got.Verdict, got.Reason, c.want, c.mentions)
		}
	}
}

// Real connections that earlier drafts of the data wrongly refused. None may ever draw a warning; until both ends
// are reviewed most of them are "could not check", which is honest.
func TestCheckConnection_NeverWarnsAboutRealConnections(t *testing.T) {
	cat := core.NewServiceCatalogue(loadServices(t).Services)
	for _, pair := range [][2]string{
		{"aws_db_instance", "aws_service:cloudwatch"},
		{"aws_docdb_cluster", "aws_service:cloudwatch"},
		{"aws_neptune_cluster", "aws_sns_topic"},
		{"aws_neptune_cluster", "aws_service:sagemaker"},
		{"aws_memorydb_cluster", "aws_s3_bucket"},
		{"aws_route53_zone", "aws_service:cloudwatch"},
		{"aws_service:connect-customer", "aws_s3_bucket"},
		{"aws_service:athena", "aws_db_instance"},
		{"aws_service:inspector", "aws_s3_bucket"},
		{"aws_service:macie", "aws_cloudwatch_event_bus"},
		{"aws_service:codepipeline", "aws_ecs_service"},
		{"aws_ec2_transit_gateway", "aws_s3_bucket"},
		{"aws_ec2_transit_gateway", "aws_kinesis_firehose_delivery_stream"},
		{"aws_wafv2_web_acl", "aws_service:bedrock-agentcore"},
		{"aws_service:bedrock-agentcore", "aws_wafv2_web_acl"},
		{"aws_nat_gateway", "aws_instance"},
		{"aws_nat_gateway", "aws_lb"},
		{"aws_db_instance", "aws_kms_key"},
		{"aws_db_instance", "aws_directory_service_directory"},
		{"aws_s3_bucket", "aws_kms_key"},
		{"aws_sqs_queue", "aws_kms_key"},
		{"aws_dynamodb_table", "aws_kms_key"},
		{"aws_lb", "aws_acm_certificate"},
		{"aws_acm_certificate", "aws_lb"},
	} {
		for _, id := range pair {
			if _, ok := cat.Service(id); !ok {
				t.Errorf("%s is not in the directory", id)
			}
		}
		for _, edge := range trafficEdges {
			got := core.CheckConnection(cat, core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: pair[0]}, Target: core.ConnectionEnd{ServiceID: pair[1]}, Edge: edge})
			if got.Verdict == core.ConnectionNoDocumentedPath || got.Verdict == core.ConnectionNotSupported {
				t.Errorf("%s -> %s %s: %s: %s", pair[0], pair[1], edge, got.Verdict, got.Reason)
			}
		}
	}
}
