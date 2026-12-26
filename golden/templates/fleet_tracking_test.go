package templates_test

import (
	"slices"
	"testing"

	"preflight/core"
	"preflight/ingest"
)

// The fleet tracking design is there to show a system whose parts fail on their own. Each row loses one thing and names
// every journey that stops because of it. Three journeys Preflight cannot follow to the end, whatever is lost: they are
// left out. When a zone is lost it also cannot say what happens to the two that pass IoT Core and the stream, because it
// has no record of how those spread over zones.
func TestFleetTracking_OneFailureStopsOnlyWhatNeedsIt(t *testing.T) {
	const id = "fleet-tracking"
	tpl := networkTemplate(t, id)
	res, err := ingest.IngestCanvas(tpl.Canvas, registry(t), 1)
	if err != nil || res.IR == nil {
		t.Fatalf("ingest: %v %+v", err, res.Insufficient)
	}
	cat, prov := catalogueOf(t), core.NewProvenance(core.KindDerived, "test")
	decided := []string{"live_map", "open_map", "plan_trip", "position", "send_command"}
	for _, c := range []struct {
		fault core.Fault
		stops []string
		open  []string // not known
	}{
		{core.Fault{Type: "node_loss", Target: "aws_db_instance.fleet"}, []string{"plan_trip"}, nil},
		{core.Fault{Type: "node_loss", Target: "aws_elasticache_replication_group.live"}, []string{"live_map"}, nil},
		{core.Fault{Type: "node_loss", Target: "aws_lambda_function.position_writer"}, []string{"position"}, nil},
		{core.Fault{Type: "node_loss", Target: "aws_lambda_function.alert_handler"}, nil, nil},
		{core.Fault{Type: "node_loss", Target: "aws_sqs_queue.commands"}, []string{"send_command"}, nil},
		{core.Fault{Type: "node_loss", Target: "aws_kinesis_stream.telemetry"}, []string{"live_map", "position"}, nil},
		{core.Fault{Type: "node_loss", Target: "aws_eks_cluster.services"}, []string{"live_map", "open_map", "plan_trip", "send_command"}, nil},
		{core.Fault{Type: "zone_loss", Target: "eu-west-1a"}, nil, []string{"live_map", "position"}},
		{core.Fault{Type: "zone_loss", Target: "eu-west-1b"}, nil, []string{"live_map", "position"}},
	} {
		t.Run(c.fault.Type+" "+c.fault.Target, func(t *testing.T) {
			var stops, runs []string
			for _, j := range core.Simulate(res.IR, cat, tpl.Workload, []core.Fault{c.fault}, prov).Baseline.Journeys {
				switch j.Status {
				case core.BaselineBrokenByFault:
					stops = append(stops, j.JourneyID)
				case core.BaselineFlowsBeforeAndAfter:
					runs = append(runs, j.JourneyID)
				}
			}
			slices.Sort(stops)
			slices.Sort(runs)
			left := slices.DeleteFunc(slices.Clone(decided), func(j string) bool { return slices.Contains(c.stops, j) || slices.Contains(c.open, j) })
			if !slices.Equal(stops, c.stops) || !slices.Equal(runs, left) {
				t.Errorf("stops %v and leaves %v running, want %v and %v", stops, runs, c.stops, left)
			}
		})
	}
}

// The private ways in the design carry something: without a way to the internet the fleet services still read the stream
// and the positions. What has no private way stops.
func TestFleetTracking_ThePrivateWaysAreUsed(t *testing.T) {
	tpl := networkTemplate(t, "fleet-tracking")
	for i := range tpl.Canvas.Nodes {
		if n := &tpl.Canvas.Nodes[i]; n.ID == "aws_route_table.app_a" || n.ID == "aws_route_table.app_b" {
			n.Routes = nil
		}
	}
	res, err := ingest.IngestCanvas(tpl.Canvas, registry(t), 1)
	if err != nil || res.IR == nil {
		t.Fatalf("ingest: %v %+v", err, res.Insufficient)
	}
	const services = "aws_eks_cluster.services"
	want := map[string]bool{"aws_dynamodb_table.positions": true, "aws_kinesis_stream.telemetry": true, "aws_sqs_queue.commands": false}
	for _, c := range core.CheckDesign(res.IR, catalogueOf(t), tpl.Workload).Connections {
		other := c.To
		if c.To == services {
			other = c.From
		}
		works, named := want[other]
		if !named || (c.From != services && c.To != services) {
			continue
		}
		if (c.Status == core.HopWorks) != works {
			t.Errorf("%s -> %s is %s without a NAT gateway, want works = %v: %s", c.From, c.To, c.Status, works, c.Reason)
		}
		delete(want, other)
	}
	if len(want) != 0 {
		t.Errorf("the design has no connection with %v", want)
	}
}
