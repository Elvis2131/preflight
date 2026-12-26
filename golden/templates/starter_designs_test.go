package templates_test

import (
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/ingest"
)

// The designs people start from have to pass the tool they start with.

// knownLimits are the only things a test of a starter design may leave undecided, per template: a reason has to have all
// the words of one entry. Each names something Preflight does not work out yet, for any design. A missing fact of the
// design itself (a port, a purpose, a journey, or where a function runs) is not one: the template has to state it.
var knownLimits = map[string][][]string{
	"enterprise-aws-network": {{"the network traffic of", "is not modelled"}},
	"fleet-tracking": {
		{"the network traffic of", "is not modelled"},
		{"go to an address the provider runs", "Preflight has not reviewed the ways there"},
		{"the provider makes this call for", "Preflight has no record of where it makes it from"},
	},
}

func checkedTemplate(t *testing.T, id string) (templates.Template, core.DesignCheck) {
	t.Helper()
	tpl, err := templates.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ingest.IngestCanvas(tpl.Canvas, registry(t), 1)
	if err != nil || res.IR == nil {
		t.Fatalf("%s: %v %+v", id, err, res.Insufficient)
	}
	return tpl, core.CheckDesign(res.IR, catalogueOf(t), tpl.Workload)
}

func namesAKnownLimit(id, reason string) bool {
	if strings.Contains(reason, "more than one way") {
		return false // the design can say which one it means
	}
	return slices.ContainsFunc(knownLimits[id], func(words []string) bool {
		return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(reason, w) })
	})
}

// No arrow of a starter design is refused or warned about, and one that could not be checked names a limit of the tool.
func TestStarterDesigns_PassTheirOwnTool(t *testing.T) {
	for _, id := range mustIDs(t) {
		t.Run(id, func(t *testing.T) {
			tpl, got := checkedTemplate(t, id)
			byID := networkNodes(tpl)
			undecided := func(what, reason string) {
				if !namesAKnownLimit(id, reason) {
					t.Errorf("%s could not be checked, and the reason is not a limit of the tool: %s", what, reason)
				}
			}
			for _, c := range got.Connections {
				switch c.Status {
				case core.HopWorks:
				case core.HopNetworkNotChecked, core.HopCouldNotCheck:
					undecided(c.EdgeID, c.Reason)
					// Nobody is asked to put right what the design cannot change.
					if c.Gap == nil || c.Gap.Kind != core.GapPreflight {
						t.Errorf("%s is said to be waiting for something in the design: %+v", c.EdgeID, c.Gap)
					}
				default:
					t.Errorf("%s is %s: %s", c.EdgeID, c.Status, c.Reason)
				}
			}
			for _, p := range got.Paths {
				if p.Status != core.HopWorks {
					undecided(strings.Join(p.Nodes, " -> "), p.Reason)
				}
			}
			if len(got.Journeys) != len(tpl.Workload.Journeys) || len(got.Journeys) == 0 {
				t.Fatalf("%d journeys answered of %d declared, want at least one", len(got.Journeys), len(tpl.Workload.Journeys))
			}
			for _, j := range got.Journeys {
				switch {
				case j.Flows:
				case j.NotAssessable:
					undecided("journey "+j.JourneyID, j.BlockedReason)
				default:
					t.Errorf("journey %s is blocked: %s", j.JourneyID, j.BlockedReason)
				}
			}
			for _, a := range got.NotCheckedAsTraffic {
				if byID[a.From].Type == core.NodeTypeDNS && a.Reason == "the name leads to "+a.To+". Whoever looks it up connects there itself, so the name sends no traffic that could be checked" {
					continue // the paths and journeys above check who does
				}
				t.Errorf("%s hides behind an arrow that carries no traffic: %s", a.EdgeID, a.Reason)
			}
			t.Logf("%s %+v", got.Status, got.Counts)
		})
	}
}

// AWS documents no direct way from a DNS name to a function. Its list of targets is open, so that is not a proof there
// is none, but a design people start from uses a way that is documented: a load balancer between them.
func TestStarterDesigns_NoNameLeadsStraightToAFunction(t *testing.T) {
	for _, id := range mustIDs(t) {
		tpl := networkTemplate(t, id)
		byID := networkNodes(tpl)
		for _, e := range tpl.Canvas.Edges {
			if byID[e.From].Type == core.NodeTypeDNS && byID[e.To].ServiceID == "aws_lambda_function" {
				t.Errorf("%s: %s leads from a DNS name straight to a function", id, e.ID)
			}
		}
	}
}

// An arrow shows where data goes: the consumer polls the queue, but the messages go from the queue to the consumer.
func TestEventDriven_MessagesGoFromTheQueueToTheConsumer(t *testing.T) {
	_, got := checkedTemplate(t, "event-driven")
	const queue, consumer = "aws_sqs_queue.jobs", "aws_lambda_function.consumer"
	i := slices.IndexFunc(got.Connections, func(c core.CheckedConnection) bool { return c.From == queue && c.To == consumer })
	if i < 0 {
		t.Fatalf("no arrow from the queue to the consumer: %+v", got.Connections)
	}
	if c := got.Connections[i].Check; c == nil || c.Verdict != core.ConnectionPossible || c.Opener != core.OpenerTarget {
		t.Errorf("check = %+v, want possible, opened by the consumer", c)
	}
	if slices.ContainsFunc(got.Connections, func(c core.CheckedConnection) bool { return c.From == consumer && c.To == queue }) {
		t.Error("the consumer is also drawn as if it sent messages to the queue")
	}
	whole := []string{"aws_route53_record.ingest", "aws_lb.ingest", "aws_lambda_function.producer", queue, consumer, "aws_dynamodb_table.results"}
	if len(got.Paths) != 1 || !slices.Equal(got.Paths[0].Nodes, whole) {
		t.Errorf("paths = %+v, want one from the DNS name to the results table", got.Paths)
	}
}

// Every service with a network address in a starter design says who may call it.
func TestThreeTier_TheCacheHasItsOwnSecurityGroup(t *testing.T) {
	const app, cache = "aws_eks_cluster.app", "aws_elasticache_replication_group.cache"
	tpl, got := checkedTemplate(t, "three-tier-vpc")
	i := slices.IndexFunc(got.Connections, func(c core.CheckedConnection) bool { return c.From == app && c.To == cache })
	if i < 0 || got.Connections[i].Status != core.HopWorks {
		t.Fatalf("app to cache = %+v, want it to work", got.Connections)
	}
	groups := networkParents(tpl, cache, core.EdgeTypeDependsOn, "aws_security_group")
	if len(groups) != 1 {
		t.Fatalf("the cache has %d security groups, want its own", len(groups))
	}
	// The rule is what lets the app in: without it the connection is blocked.
	for n := range tpl.Canvas.Nodes {
		if tpl.Canvas.Nodes[n].ID == groups[0].ID {
			tpl.Canvas.Nodes[n].SecurityGroupRules = slices.DeleteFunc(slices.Clone(groups[0].SecurityGroupRules), func(r core.CanvasSecurityGroupRule) bool { return r.Direction == "ingress" })
		}
	}
	res, err := ingest.IngestCanvas(tpl.Canvas, registry(t), 1)
	if err != nil || res.IR == nil {
		t.Fatal(err)
	}
	for _, c := range core.CheckDesign(res.IR, catalogueOf(t), tpl.Workload).Connections {
		if c.From == app && c.To == cache && c.Status != core.HopBlocked {
			t.Errorf("without its ingress rule the cache is %s: %s", c.Status, c.Reason)
		}
	}
}

// How much traffic a starter design gets is for the person who starts from it to say.
func TestStarterDesigns_StateNoRates(t *testing.T) {
	for _, id := range mustIDs(t) {
		for _, j := range networkTemplate(t, id).Workload.Journeys {
			if j.SteadyRPS != nil || j.PeakRPS != nil {
				t.Errorf("%s: journey %s states a rate", id, j.ID)
			}
		}
	}
}

// Every VPC of a starter design says whether names in it can lead to a private endpoint. Without that, adding an endpoint
// to the design gives "could not be checked".
func TestStarterDesigns_EveryVPCStatesItsNameSettings(t *testing.T) {
	for _, id := range mustIDs(t) {
		tpl, err := templates.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range tpl.Canvas.Nodes {
			if n.ServiceID != "aws_vpc" {
				continue
			}
			for _, key := range []string{"enable_dns_support", "enable_dns_hostnames"} {
				if v := n.ServiceSettings[key]; v != "true" && v != "false" {
					t.Errorf("%s: %s does not state %s", id, n.ID, key)
				}
			}
		}
	}
}
