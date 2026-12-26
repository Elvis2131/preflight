package server_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"preflight/core"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
	azureprovider "preflight/providers/azure"
)

func serviceCatalogue(t *testing.T, order func([]core.CatalogueService)) core.ServiceCatalogue {
	t.Helper()
	var all []core.CatalogueService
	for _, load := range []func() (providers.ServiceData, error){awsprovider.LoadServices, azureprovider.LoadServices} {
		data, err := load()
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, data.Services...)
	}
	order(all)
	return core.NewServiceCatalogue(all)
}

type connectionAnswer struct {
	Edge  string
	Check core.ConnectionCheck
}

// connectionAnswers asks about every connection of a design, in the design's order.
func connectionAnswers(ir *core.IR, cat core.ServiceCatalogue) []connectionAnswer {
	nodes := map[string]core.Node{}
	for _, n := range ir.Nodes {
		nodes[n.ID] = n
	}
	out := make([]connectionAnswer, 0, len(ir.Edges))
	for _, e := range ir.Edges {
		out = append(out, connectionAnswer{e.ID, core.CheckConnection(cat, core.ConnectionQuestionOf(e, nodes[e.From], nodes[e.To]))})
	}
	return out
}

// The connection check behind every assessment, asked directly about every arrow of every template and golden design.
func TestConnectionCheck_OnEveryDesign(t *testing.T) {
	asListed := func([]core.CatalogueService) {}
	cat, reversed := serviceCatalogue(t, asListed), serviceCatalogue(t, slices.Reverse[[]core.CatalogueService])
	verdicts := []core.ConnectionVerdict{core.ConnectionPossible, core.ConnectionNoDocumentedPath, core.ConnectionNotSupported,
		core.ConnectionNotAssessable, core.ConnectionNotTraffic}
	// Answers a person checked. Each needs both identities to arrive; the load balancer's also needs its type.
	known := map[string][]string{
		"event-driven":           {"aws_route53_record.ingest -> aws_lb.ingest", "aws_lb.ingest -> aws_lambda_function.producer", "aws_lambda_function.producer -> aws_sqs_queue.jobs", "aws_sqs_queue.jobs -> aws_lambda_function.consumer", "aws_lambda_function.consumer -> aws_dynamodb_table.results"},
		"local-orders-api":       {"aws_route53_record.orders -> aws_lb.orders", "aws_lb.orders -> aws_lambda_function.api", "aws_lambda_function.api -> aws_sqs_queue.orders", "aws_lambda_function.api -> aws_dynamodb_table.orders"},
		"serverless-api":         {"aws_route53_record.api -> aws_lb.api", "aws_lb.api -> aws_lambda_function.handler", "aws_lambda_function.handler -> aws_dynamodb_table.items"},
		"simple-aws-network":     {"aws_lb.simple -> aws_instance.simple"},
		"three-tier-vpc":         {"aws_lb.web -> aws_eks_cluster.app", "aws_eks_cluster.app -> aws_elasticache_replication_group.cache"},
		"enterprise-aws-network": {"aws_lb.production -> aws_eks_cluster.production"},
	}
	again := everyDesign(t)
	for i, d := range everyDesign(t) {
		t.Run(d.name, func(t *testing.T) {
			got := connectionAnswers(d.ir, cat)
			if len(got) != len(d.ir.Edges) || len(got) == 0 {
				t.Fatalf("%d answers for %d connections", len(got), len(d.ir.Edges))
			}
			for _, n := range d.ir.Nodes {
				if n.Service == nil {
					continue
				}
				if _, ok := cat.Service(n.Service.ID); !ok {
					t.Errorf("%s: the catalogue does not list %s", n.ID, n.Service.ID)
				}
			}
			count := map[core.ConnectionVerdict]int{}
			possible := map[string]bool{}
			for i, a := range got {
				if a.Check.Verdict == core.ConnectionPossible {
					possible[d.ir.Edges[i].From+" -> "+d.ir.Edges[i].To] = true
				}
				count[a.Check.Verdict]++
				if !slices.Contains(verdicts, a.Check.Verdict) || a.Check.Reason == "" || a.Check.Provenance.Kind != core.KindDerived {
					t.Errorf("%s: not one complete answer: %+v", a.Edge, a.Check)
				}
				switch structure := d.ir.Edges[i].Type; {
				case structure == core.EdgeTypeContainedIn || structure == core.EdgeTypeDependsOn:
					if a.Check.Verdict != core.ConnectionNotTraffic {
						t.Errorf("%s is %s, which carries no traffic: %+v", a.Edge, structure, a.Check)
					}
				// These are designs people are told to start from. A warning means the data or the design is wrong.
				case a.Check.Verdict == core.ConnectionNoDocumentedPath || a.Check.Verdict == core.ConnectionNotSupported:
					t.Errorf("%s: warned about: %s", a.Edge, a.Check.Reason)
				}
			}
			t.Log(count)
			for _, pair := range known[d.name] {
				if !possible[pair] {
					t.Errorf("%s must be possible", pair)
				}
			}

			want := asJSON(t, got)
			stored := &core.IR{}
			if err := json.Unmarshal([]byte(asJSON(t, d.ir)), stored); err != nil {
				t.Fatal(err)
			}
			for what, other := range map[string][]connectionAnswer{
				"asked again":                       connectionAnswers(d.ir, cat),
				"ingested again":                    connectionAnswers(again[i].ir, cat),
				"read back from storage":            connectionAnswers(stored, cat),
				"catalogue loaded in another order": connectionAnswers(d.ir, reversed),
			} {
				if asJSON(t, other) != want {
					t.Errorf("%s: different answers", what)
				}
			}
		})
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(fmt.Errorf("%T: %w", v, err))
	}
	return string(b)
}
