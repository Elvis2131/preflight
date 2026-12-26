package core_test

// Losing one availability zone: everything placed only in it goes together, what is also placed in another
// zone keeps running, and what the design does not say is not guessed.

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/ingest"
	awsprovider "preflight/providers/aws"
	azureprovider "preflight/providers/azure"
	"preflight/tests/openservices"
)

const (
	zoneA = "eu-west-1a"
	zoneB = "eu-west-1b"
)

func zoneLoss(zones ...string) []core.Fault {
	var out []core.Fault
	for _, z := range zones {
		out = append(out, core.Fault{Type: "zone_loss", Target: z})
	}
	return out
}

// editedTemplate ingests a template after changing its canvas document.
func editedTemplate(t *testing.T, id string, edit func(*core.CanvasDocument)) (*core.IR, core.Workload) {
	t.Helper()
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := templates.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	edit(&tpl.Canvas)
	res, err := ingest.IngestCanvas(tpl.Canvas, reg, 1)
	if err != nil || res.IR == nil {
		t.Fatalf("ingest %s: %v %+v", id, err, res.Insufficient)
	}
	return res.IR, tpl.Workload
}

func canvasNode(t *testing.T, doc *core.CanvasDocument, id string) *core.CanvasNode {
	t.Helper()
	for i := range doc.Nodes {
		if doc.Nodes[i].ID == id {
			return &doc.Nodes[i]
		}
	}
	t.Fatalf("no canvas node %s", id)
	return nil
}

func dropPlacement(doc *core.CanvasDocument, from, to string) {
	doc.Edges = slices.DeleteFunc(doc.Edges, func(e core.CanvasEdge) bool {
		return e.Type == core.EdgeTypeContainedIn && e.From == from && (to == "" || e.To == to)
	})
}

func declare(n *core.CanvasNode, key, value string) {
	capability := map[string]string{key: value}
	for k, v := range n.Capability {
		if k != key {
			capability[k] = v
		}
	}
	n.Capability = capability
}

// undeclared drops everything a component says about itself.
func undeclared(n *core.CanvasNode) { n.Capability = nil }

// withoutNetwork leaves the services of a design and what they send each other, and nothing about where they run.
func withoutNetwork(doc *core.CanvasDocument) {
	gone := map[string]bool{}
	doc.Nodes = slices.DeleteFunc(doc.Nodes, func(n core.CanvasNode) bool {
		gone[n.ID] = n.Type == core.NodeTypeNetworkBoundary
		return gone[n.ID]
	})
	doc.Edges = slices.DeleteFunc(doc.Edges, func(e core.CanvasEdge) bool { return gone[e.From] || gone[e.To] })
}

func terraformDesign(t *testing.T, dir string) (*core.IR, core.Workload) {
	t.Helper()
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	res, err := ingest.Ingest(dir, reg, 1)
	if err != nil || res.IR == nil {
		t.Fatalf("ingest %s: %v %+v", dir, err, res.Insufficient)
	}
	return res.IR, loadGoldenWorkload(t)
}

// setWorkers says which subnets the payments cluster's worker nodes use.
func setWorkers(t *testing.T, ir *core.IR, subnets []string, open string) {
	t.Helper()
	for i := range ir.Nodes {
		if raw := ir.Nodes[i].RawAttributes; ir.Nodes[i].ID == "aws_eks_cluster.payments" {
			raw[core.WorkerSubnetsAttr] = subnets
			delete(raw, core.WorkerSubnetsOpenAttr)
			if open != "" {
				raw[core.WorkerSubnetsOpenAttr] = open
			}
			return
		}
	}
	t.Fatal("no payments cluster in this design")
}

func wantNA(t *testing.T, what string, got core.AssessmentEnvelope, reasonParts ...string) {
	t.Helper()
	if got.State != core.AssessmentStateNotAssessable {
		t.Errorf("%s = %+v, want not_assessable", what, got)
		return
	}
	for _, p := range reasonParts {
		if !strings.Contains(got.Reason, p) {
			t.Errorf("%s reason = %q, want it to mention %q", what, got.Reason, p)
		}
	}
}

func TestZoneLoss_ThreeTier_JourneysFlowThroughTheOtherZone(t *testing.T) {
	const cache = "aws_elasticache_replication_group.cache"
	ir, w := templateDesign(t, "three-tier-vpc")
	w.Capacity = map[string]float64{"app_node_rps": 400}
	silentCache, sw := editedTemplate(t, "three-tier-vpc", func(d *core.CanvasDocument) { undeclared(canvasNode(t, d, cache)) })
	for zone, lost := range map[string][]string{
		zoneA: {"aws_nat_gateway.nat_a", "aws_subnet.data_a", "aws_subnet.private_a", "aws_subnet.public_a"},
		zoneB: {"aws_nat_gateway.nat_b", "aws_subnet.data_b", "aws_subnet.private_b", "aws_subnet.public_b"},
	} {
		t.Run(zone, func(t *testing.T) {
			r := openservices.Simulate(ir, w, zoneLoss(zone), simProv)
			wantTraffic(t, r, core.TrafficAllJourneysFlow)
			got := slices.Clone(r.Cascade)
			slices.Sort(got)
			if !reflect.DeepEqual(got, lost) {
				t.Errorf("lost = %v, want exactly %v (everything placed only in that zone, together)", got, lost)
			}
			if len(r.SeveredPaths) != 0 {
				t.Errorf("severed = %v, want none", r.SeveredPaths)
			}
			// Running is not the same as able to carry the load: the design never says how much was in the lost zone.
			wantNA(t, "capacity", r.Capacity, "aws_eks_cluster.app", "how much")
			// The database and the cache both declare a copy in another zone.
			for _, store := range []string{"aws_db_instance.db", cache} {
				if got := pairStatus(t, r, "aws_route53_record.app", store); got != core.JourneySurvives {
					t.Errorf("%s = %s, want survives", store, got)
				}
			}
			wantVerdict(t, r, core.VerdictUnaffected)

			// A cache that declares nothing may be gone, and the journey to it with it. The database is not in doubt.
			r = openservices.Simulate(silentCache, sw, zoneLoss(zone), simProv)
			if got := pairStatus(t, r, "aws_route53_record.app", "aws_db_instance.db"); got != core.JourneySurvives {
				t.Errorf("database = %s, want survives", got)
			}
			if got := pairStatus(t, r, "aws_route53_record.app", cache); got != core.JourneyNotAssessable {
				t.Errorf("cache = %s, want not_assessable", got)
			}
			wantTrafficNA(t, r, cache)
			wantVerdictNA(t, r, cache)
			if strings.Contains(r.Verdict.Reason, "aws_db_instance.db") {
				t.Errorf("verdict reason names the database, whose fate is known: %q", r.Verdict.Reason)
			}
		})
	}
}

func TestZoneLoss_StoreKeepsRunningOnlyWhenItsStandbyIsDeclared(t *testing.T) {
	const cache = "aws_elasticache_replication_group.cache"
	for name, c := range map[string]struct {
		key, value string
		verdict    string // empty: not_assessable
	}{
		"copies in several zones":       {"multi_az_enabled", "true", core.VerdictUnaffected},
		"canonical name":                {"multi_az_implementation", "true", core.VerdictUnaffected},
		"one zone, the design not said": {"multi_az_enabled", "false", ""},
		// AWS: automatic failover without Multi-AZ does not guarantee copies in different zones.
		"failover without copies in several zones": {"automatic_failover_enabled", "true", ""},
		"not a yes or no":                          {"multi_az_enabled", "sometimes", ""},
	} {
		t.Run(name, func(t *testing.T) {
			ir, w := editedTemplate(t, "three-tier-vpc", func(d *core.CanvasDocument) {
				undeclared(canvasNode(t, d, cache))
				declare(canvasNode(t, d, cache), c.key, c.value)
			})
			r := openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
			if c.verdict == "" {
				wantVerdictNA(t, r, cache)
				return
			}
			wantVerdict(t, r, c.verdict)
		})
	}
}

func TestZoneLoss_SingleZoneComponentIsLostWithItsZone(t *testing.T) {
	const app, db = "aws_eks_cluster.app", "aws_db_instance.db"

	ir, w := editedTemplate(t, "three-tier-vpc", func(d *core.CanvasDocument) { dropPlacement(d, app, "aws_subnet.private_b") })
	r := openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
	wantVerdict(t, r, core.VerdictTotalOutage)
	wantTraffic(t, r, core.TrafficSomeJourneysBroken)
	for id, want := range map[string]core.JourneyBaselineStatus{
		"web": core.BaselineFlowsBeforeAndAfter, "api": core.BaselineBrokenByFault, "data": core.BaselineBrokenByFault,
	} {
		if got := baselineOf(t, r, id); got.Status != want {
			t.Errorf("%s = %+v, want %s", id, got, want)
		}
	}

	// A database without a standby runs in one of its subnet group's zones, and the design does not say which.
	ir, w = editedTemplate(t, "three-tier-vpc", func(d *core.CanvasDocument) { declare(canvasNode(t, d, db), "multi_az", "false") })
	r = openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
	wantTrafficNA(t, r, db, "does not say in which of its zones it runs")
	if got := baselineOf(t, r, "api"); got.Status != core.BaselineFlowsBeforeAndAfter {
		t.Errorf("api = %+v, want flows: it does not use the database", got)
	}
	// With its zone stated, there is nothing left to guess.
	ir, w = editedTemplate(t, "three-tier-vpc", func(d *core.CanvasDocument) {
		n := canvasNode(t, d, db)
		declare(n, "multi_az", "false")
		n.AvailabilityZone = zoneA
	})
	wantTraffic(t, openservices.Simulate(ir, w, zoneLoss(zoneA), simProv), core.TrafficSomeJourneysBroken)
	wantTraffic(t, openservices.Simulate(ir, w, zoneLoss(zoneB), simProv), core.TrafficAllJourneysFlow)

	// The simple template's one instance is in zone a.
	ir, w = templateDesign(t, "simple-aws-network")
	r = openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
	wantVerdict(t, r, core.VerdictTotalOutage)
	if !slices.Contains(r.Cascade, "aws_instance.simple") {
		t.Errorf("cascade = %v, want the instance", r.Cascade)
	}
	wantVerdictNA(t, openservices.Simulate(ir, w, zoneLoss(zoneB), simProv), "aws_db_instance.simple")
}

// A cluster's own subnets hold its control plane interfaces, so they say nothing about where its work runs. The
// broken bundle's cluster has subnets in zones a and b, but its only node group is in a.
func TestZoneLoss_ClusterGoesWithItsWorkerNodes(t *testing.T) {
	const cluster = "aws_eks_cluster.payments"
	broken, w := terraformDesign(t, "../golden/aws-broken")
	r := openservices.Simulate(broken, w, zoneLoss(zoneA), simProv)
	if got := baselineOf(t, r, "checkout"); got.Status != core.BaselineBrokenByFault {
		t.Errorf("checkout without the only node group = %+v, want broken by the fault", got)
	}
	if !slices.Contains(r.Cascade, cluster) {
		t.Errorf("cascade = %v, want the cluster", r.Cascade)
	}
	r = openservices.Simulate(broken, w, zoneLoss(zoneB), simProv)
	if slices.Contains(r.Cascade, cluster) {
		t.Errorf("cascade = %v: no worker node runs in %s", r.Cascade, zoneB)
	}

	workers := func(subnets []string, open string) *core.IR {
		ir, _ := terraformDesign(t, "../golden/aws")
		setWorkers(t, ir, subnets, open)
		return ir
	}
	const a, b, open = "aws_subnet.private_a", "aws_subnet.private_b", "one node group's subnets could not be read"
	for name, c := range map[string]struct {
		subnets []string
		open    string
		want    core.JourneyBaselineStatus
		reason  string
	}{
		"nodes in another zone too":   {[]string{a, b}, "", core.BaselineFlowsBeforeAndAfter, ""},
		"nodes only in the lost zone": {[]string{a}, "", core.BaselineBrokenByFault, ""},
		"nodes nowhere in the design": {[]string{}, "", core.BaselineNotAssessable, "does not say where its worker nodes run"},
		// The rules of a subnet that could not be read are unknown, before the fault as well.
		"the rest of the nodes unreadable":    {[]string{a}, open, core.BaselineNotAssessable, open},
		"some nodes certainly somewhere else": {[]string{a, b}, open, core.BaselineNotAssessable, open},
	} {
		got := baselineOf(t, openservices.Simulate(workers(c.subnets, c.open), w, zoneLoss(zoneA), simProv), "checkout")
		if got.Status != c.want || !strings.Contains(got.BaselineReason+got.AfterFaultReason, c.reason) {
			t.Errorf("%s: checkout = %+v, want %s mentioning %q", name, got, c.want, c.reason)
		}
	}

	f := zoneFindings(broken, w)
	if got := f["finding.zone-kill."+zoneA].Evidence; !strings.Contains(got[len(got)-1].Description, "Stops: "+cluster+" (all its worker nodes run there)") {
		t.Errorf("evidence = %+v, want the cluster to stop, and why", got)
	}
	// The nodes count as placed in a zone even where the cluster itself has no subnet.
	if got := zoneFindings(workers([]string{"aws_subnet.data_c"}, ""), w)["finding.zone-kill.eu-west-1c"].Dimensions.BlastRadius; !slices.Contains(got, cluster) {
		t.Errorf("blast radius = %v, want the cluster whose nodes run there", got)
	}
}

// A service AWS documents as running across zones by itself needs no subnet to survive.
func TestZoneLoss_ServiceThatSpansZonesByItself(t *testing.T) {
	ir, w := editedTemplate(t, "three-tier-vpc", func(d *core.CanvasDocument) {
		for id, service := range map[string]string{"jobs": "aws_sqs_queue", "unknown_queue": ""} {
			d.Nodes = append(d.Nodes, core.CanvasNode{ID: id, Type: core.NodeTypeQueueStream, ServiceID: service})
			d.Edges = append(d.Edges, core.CanvasEdge{ID: "app-" + id, Type: core.EdgeTypeReadsWrites, From: "aws_eks_cluster.app", To: id})
		}
	})
	r := openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
	if got := pairStatus(t, r, "aws_route53_record.app", "jobs"); got != core.JourneySurvives {
		t.Errorf("queue = %s, want survives", got)
	}
	if got := pairStatus(t, r, "aws_route53_record.app", "unknown_queue"); got != core.JourneyNotAssessable {
		t.Errorf("queue of no stated service = %s, want not_assessable", got)
	}
}

// "all of the storage classes except for S3 One Zone-IA (ONEZONE_IA) and S3 Express One Zone (EXPRESS_ONEZONE)
// are designed to be resilient to the physical loss of an Availability Zone resulting from disasters"
// (docs.aws.amazon.com/AmazonS3/latest/userguide/storage-class-intro.html, fetched 2026-12-25).
func TestZoneLoss_BucketInAOneZoneClass_IsNotSaidToSurvive(t *testing.T) {
	for class, want := range map[string]core.JourneyStatus{"": core.JourneySurvives, "STANDARD_IA": core.JourneySurvives,
		"ONEZONE_IA": core.JourneyNotAssessable, "EXPRESS_ONEZONE": core.JourneyNotAssessable} {
		ir, w := editedTemplate(t, "three-tier-vpc", func(d *core.CanvasDocument) {
			d.Nodes = append(d.Nodes, core.CanvasNode{ID: "files", Type: core.NodeTypeObjectStore, ServiceID: "aws_s3_bucket", Capability: map[string]string{"storage_class": class}})
			d.Edges = append(d.Edges, core.CanvasEdge{ID: "app-files", Type: core.EdgeTypeReadsWrites, From: "aws_eks_cluster.app", To: "files"})
		})
		r := openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
		if got := pairStatus(t, r, "aws_route53_record.app", "files"); got != want {
			t.Errorf("storage class %q: %s, want %s", class, got, want)
		}
		if want == core.JourneyNotAssessable {
			wantNA(t, "storage class "+class, r.Verdict, "files", class)
		}
	}
}

// Drawing the bucket in a subnet does not say in which zone S3 keeps the data.
func TestZoneLoss_BucketInAOneZoneClassDrawnInASubnet_IsNotDecided(t *testing.T) {
	ir, w := editedTemplate(t, "three-tier-vpc", func(d *core.CanvasDocument) {
		d.Nodes = append(d.Nodes, core.CanvasNode{ID: "files", Type: core.NodeTypeObjectStore, ServiceID: "aws_s3_bucket", Capability: map[string]string{"storage_class": "ONEZONE_IA"}})
		d.Edges = append(d.Edges, core.CanvasEdge{ID: "app-files", Type: core.EdgeTypeReadsWrites, From: "aws_eks_cluster.app", To: "files"},
			core.CanvasEdge{ID: "files-in", Type: core.EdgeTypeContainedIn, From: "files", To: "aws_subnet.private_a"})
	})
	for _, zone := range []string{zoneA, zoneB} {
		if got := pairStatus(t, openservices.Simulate(ir, w, zoneLoss(zone), simProv), "aws_route53_record.app", "files"); got != core.JourneyNotAssessable {
			t.Errorf("zone %s lost: %s, want not_assessable", zone, got)
		}
	}
}

func TestZoneLoss_TwoZonesTogether_IsNotTwoSeparateLosses(t *testing.T) {
	ir, w := templateDesign(t, "three-tier-vpc")
	r := openservices.Simulate(ir, w, zoneLoss(zoneA, zoneB), simProv)
	wantTraffic(t, r, core.TrafficAllJourneysBroken)
	wantVerdict(t, r, core.VerdictTotalOutage)
	if !slices.Contains(r.Cascade, "aws_eks_cluster.app") {
		t.Errorf("cascade = %v, want the cluster: both of its zones are gone", r.Cascade)
	}

	// A standby pair spans two zones. With two of three zones gone, whether a copy was in the third is unknown.
	ir, w = terraformDesign(t, "../golden/aws")
	r = openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
	if got := baselineOf(t, r, "checkout"); got.Status != core.BaselineFlowsBeforeAndAfter {
		t.Errorf("checkout with one zone lost = %+v, want flows", got)
	}
	r = openservices.Simulate(ir, w, zoneLoss(zoneA, zoneB), simProv)
	if got := baselineOf(t, r, "checkout"); got.Status != core.BaselineNotAssessable || !strings.Contains(got.AfterFaultReason, "aws_db_instance.payments") {
		t.Errorf("checkout with two of three zones lost = %+v, want not_assessable naming the database", got)
	}
}

// One NAT gateway per zone keeps the payment rail up; a single one takes every zone's way out with it.
func TestZoneLoss_NATGatewayGoesWithItsZone(t *testing.T) {
	ir, w := terraformDesign(t, "../golden/aws")
	r := openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
	if got := baselineOf(t, r, "payment-rail"); got.Status != core.BaselineFlowsBeforeAndAfter {
		t.Errorf("payment rail with a gateway in every zone = %+v, want flows", got)
	}
	if !slices.Contains(r.Cascade, "aws_nat_gateway.nat_a") || slices.Contains(r.Cascade, "aws_nat_gateway.nat_b") {
		t.Errorf("cascade = %v, want nat_a and not nat_b", r.Cascade)
	}

	ir, w = terraformDesign(t, "../golden/aws-broken")
	// With worker nodes in both zones, the gateway is all that zone a takes from the payment rail.
	setWorkers(t, ir, []string{"aws_subnet.private_a", "aws_subnet.private_b"}, "")
	r = openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
	if got := baselineOf(t, r, "payment-rail"); got.Status != core.BaselineBrokenByFault || slices.Contains(r.Cascade, "aws_eks_cluster.payments") {
		t.Errorf("payment rail through the only NAT gateway = %+v (cascade %v), want broken_by_fault with the cluster still up", got, r.Cascade)
	}
	if got := baselineOf(t, r, "checkout"); got.Status != core.BaselineNotAssessable || !strings.Contains(got.AfterFaultReason, "aws_db_instance.payments") {
		t.Errorf("checkout to a single-zone database = %+v, want not_assessable naming it", got)
	}
	r = openservices.Simulate(ir, w, zoneLoss(zoneB), simProv)
	if got := baselineOf(t, r, "payment-rail"); got.Status != core.BaselineFlowsBeforeAndAfter {
		t.Errorf("payment rail after losing a zone without the gateway = %+v, want flows", got)
	}
}

func TestZoneLoss_NothingToGoOn_IsNotAssessable(t *testing.T) {
	serverless, sw := editedTemplate(t, "serverless-api", withoutNetwork)
	threeTier, tw := templateDesign(t, "three-tier-vpc")
	noZones, nw := editedTemplate(t, "three-tier-vpc", func(d *core.CanvasDocument) {
		for i := range d.Nodes {
			d.Nodes[i].AvailabilityZone = ""
		}
	})
	for name, c := range map[string]struct {
		ir     *core.IR
		w      core.Workload
		zone   string
		reason []string
	}{
		"no subnets":           {serverless, sw, zoneA, []string{"does not say which zone"}},
		"subnets, no zones":    {noZones, nw, zoneA, []string{"does not say which zone"}},
		"zone not in use":      {threeTier, tw, "eu-west-1c", []string{`"eu-west-1c"`, zoneA, zoneB}},
		"a region, not a zone": {threeTier, tw, "eu-west-1", []string{`"eu-west-1"`}},
	} {
		t.Run(name, func(t *testing.T) {
			r := openservices.Simulate(c.ir, c.w, zoneLoss(c.zone), simProv)
			for what, got := range map[string]core.AssessmentEnvelope{"verdict": r.Verdict, "traffic": r.Traffic, "capacity": r.Capacity, "baseline": r.Baseline.Summary} {
				wantNA(t, what, got, c.reason...)
			}
			if len(r.Journeys)+len(r.Cascade)+len(r.SeveredPaths)+len(r.FlowDetail)+len(r.Load) != 0 {
				t.Errorf("a fault that could not be applied still reports effects: %+v", r)
			}
		})
	}
}

func TestZoneLoss_ComponentWithNoPlacement_IsNotAssumedToSurvive(t *testing.T) {
	ir, w := editedTemplate(t, "three-tier-vpc", func(d *core.CanvasDocument) { dropPlacement(d, "aws_eks_cluster.app", "") })
	w.Capacity = map[string]float64{"app_node_rps": 400}
	r := openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
	wantVerdictNA(t, r, "aws_eks_cluster.app")
	wantNA(t, "capacity", r.Capacity, "aws_eks_cluster.app")
	if slices.Contains(r.Cascade, "aws_eks_cluster.app") {
		t.Errorf("cascade = %v, want only what is certainly lost", r.Cascade)
	}
}

func TestZoneLoss_SubnetWithNoZone_MayBeInTheLostOne(t *testing.T) {
	ir, w := editedTemplate(t, "three-tier-vpc", func(d *core.CanvasDocument) {
		canvasNode(t, d, "aws_subnet.private_b").AvailabilityZone = ""
	})
	r := openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
	wantVerdictNA(t, r, "aws_subnet.private_b")
	wantTrafficNA(t, r, "aws_eks_cluster.app", "aws_subnet.private_b")
	if got := baselineOf(t, r, "web"); got.Status != core.BaselineFlowsBeforeAndAfter {
		t.Errorf("web = %+v, want flows: it does not touch that subnet", got)
	}
}

// A figure for a component whose lost share is unknown would be a claim about surviving capacity.
func TestZoneLoss_LoadAndLatency_NeverUseTheOldCapacity(t *testing.T) {
	ir, w := terraformDesign(t, "../golden/aws")
	w.Capacity = map[string]float64{"app_node_rps": 1000, "db_connections": 1000, "lb_rps": 5000}
	for _, n := range ir.Nodes {
		if key := core.JourneyCapacityKey(n.Type); key != "" {
			w.Capacity[key] = 5000
		}
	}
	// checkout is the only journey with a declared peak.
	w.Journeys = slices.DeleteFunc(w.Journeys, func(j core.DeclaredJourney) bool { return j.ID != "checkout" })
	before := openservices.Simulate(ir, w, nil, simProv)
	if before.Latency[0].Result.State != core.AssessmentStateAssessed {
		t.Fatalf("precondition: checkout latency = %+v, want assessed", before.Latency[0])
	}
	if len(before.Load) == 0 {
		t.Fatal("precondition: the workload puts no load on anything")
	}
	r := openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
	for _, l := range r.Load {
		if l.Capacity != nil || l.Utilization != nil || !strings.Contains(l.NotAssessableReason, "lost zone") {
			t.Errorf("%s = %+v, want no capacity and a reason: it lost one of its zones", l.NodeID, l)
		}
	}
	wantNA(t, "checkout latency", r.Latency[0].Result, "aws_lb.payments")
}

// The capacity counts instances as well as containers, so an instance group that lost a zone withdraws it too.
func TestZoneLoss_ComputeThatLostAZone_HasNoKnownCapacity(t *testing.T) {
	ir := buildFlowTestIR(true, true)
	setSubnetAZ(ir, "subnetA", zoneA)
	setSubnetAZ(ir, "subnetB", zoneB)
	ir.Edges = append(ir.Edges, syntheticEdge("app", "subnetB", core.EdgeTypeContainedIn))
	markSettings(ir)
	w := core.Workload{Capacity: map[string]float64{"app_node_rps": 400}}
	if got := openservices.Simulate(ir, w, nil, simProv).Capacity; got.Value != 400.0 {
		t.Fatalf("precondition: capacity = %+v, want 400", got)
	}
	wantNA(t, "capacity", openservices.Simulate(ir, w, zoneLoss(zoneA), simProv).Capacity, "app keeps running in another zone")
}

func TestZoneLoss_ComponentPlacedOutsideTheZone_KeepsItsCapacity(t *testing.T) {
	ir, w := editedTemplate(t, "three-tier-vpc", func(d *core.CanvasDocument) {
		dropPlacement(d, "aws_eks_cluster.app", "aws_subnet.private_a")
	})
	w.Capacity = map[string]float64{"app_node_rps": 400}
	r := openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
	if r.Capacity.State != core.AssessmentStateAssessed {
		t.Errorf("capacity = %+v, want assessed: the cluster is only in zone b", r.Capacity)
	}
	r = openservices.Simulate(ir, w, zoneLoss(zoneB), simProv)
	if !slices.Contains(r.Cascade, "aws_eks_cluster.app") {
		t.Errorf("cascade = %v, want the cluster", r.Cascade)
	}
}

func TestZoneLoss_CombinesWithOtherFaults(t *testing.T) {
	ir, w := templateDesign(t, "three-tier-vpc")
	r := openservices.Simulate(ir, w, append(zoneLoss(zoneA), core.Fault{Type: "node_loss", Target: "aws_elasticache_replication_group.cache"}), simProv)
	wantVerdict(t, r, core.VerdictDegraded)
	wantTraffic(t, r, core.TrafficSomeJourneysBroken)
	for _, j := range w.Journeys {
		want := core.BaselineFlowsBeforeAndAfter
		if j.ID == "cache" { // the zone alone breaks no journey, and losing the cache breaks only the one that uses it
			want = core.BaselineBrokenByFault
		}
		if got := baselineOf(t, r, j.ID); got.Status != want {
			t.Errorf("%s = %+v, want %s", j.ID, got, want)
		}
	}

	r = openservices.Simulate(ir, w, append(zoneLoss(zoneA), denyAll("aws_network_acl.default")), simProv)
	wantTraffic(t, r, core.TrafficAllJourneysBroken)
}

func TestZoneLoss_IsDeterministicAndLeavesTheDesignAlone(t *testing.T) {
	ir, w := templateDesign(t, "enterprise-aws-network")
	original, _ := json.Marshal(ir)
	first, err := json.Marshal(openservices.Simulate(ir, w, zoneLoss(zoneA), simProv))
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if again, _ := json.Marshal(openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)); string(again) != string(first) {
			t.Fatalf("two runs differ:\n%s\n%s", first, again)
		}
	}
	if after, _ := json.Marshal(ir); string(after) != string(original) {
		t.Error("the simulation changed the design it was given")
	}
}

func zoneFindings(ir *core.IR, w core.Workload) map[string]core.Finding {
	out := map[string]core.Finding{}
	for _, f := range openservices.BuildFindings(ir, w) {
		if strings.HasPrefix(f.ID, "finding.zone-kill") {
			out[f.ID] = f
		}
	}
	return out
}

func TestZoneFindings_OnePerZoneOfTheDesign(t *testing.T) {
	golden, gw := terraformDesign(t, "../golden/aws")
	got := zoneFindings(golden, gw)
	if len(got) != 3 {
		t.Fatalf("golden zone findings = %v, want one for each of its three zones", got)
	}
	// Zone a holds the load balancer, a NAT gateway, the cluster and both stores. The two subnet groups are
	// settings, not something that runs there.
	f := got["finding.zone-kill.eu-west-1a"]
	if want := []string{"aws_subnet.data_a", "aws_subnet.private_a", "aws_subnet.public_a"}; !reflect.DeepEqual(f.Dimensions.AffectedComponents, want) {
		t.Errorf("affected = %v, want %v", f.Dimensions.AffectedComponents, want)
	}
	if want := []string{"aws_db_instance.payments", "aws_eks_cluster.payments", "aws_elasticache_replication_group.payments",
		"aws_lb.payments", "aws_nat_gateway.nat_a"}; !reflect.DeepEqual(f.Dimensions.BlastRadius, want) {
		t.Errorf("blast radius = %v, want %v", f.Dimensions.BlastRadius, want)
	}
	if f.Outcome.State != core.AssessmentStateAssessed || f.Outcome.Value != "5 component(s) affected" {
		t.Errorf("outcome = %+v", f.Outcome)
	}

	ir, w := templateDesign(t, "three-tier-vpc")
	if got := zoneFindings(ir, w); len(got) != 2 || got["finding.zone-kill."+zoneA].Outcome.State != core.AssessmentStateAssessed || got["finding.zone-kill."+zoneB].Outcome.State != core.AssessmentStateAssessed {
		t.Errorf("three-tier zone findings = %+v, want two assessed", got)
	}
}

func TestZoneFindings_NoPlacementOrAnUnknownZone_IsNotAssessable(t *testing.T) {
	ir, w := editedTemplate(t, "serverless-api", withoutNetwork)
	got := zoneFindings(ir, w)
	if len(got) != 1 {
		t.Fatalf("zone findings = %+v, want one that says the question could not be answered", got)
	}
	for _, f := range got {
		wantNA(t, f.ID, f.Outcome, "does not say which zone")
		if len(f.Dimensions.AffectedComponents) == 0 {
			t.Error("affected_components must not be empty")
		}
	}

	ir, w = editedTemplate(t, "three-tier-vpc", func(d *core.CanvasDocument) { canvasNode(t, d, "aws_subnet.private_b").AvailabilityZone = "" })
	got = zoneFindings(ir, w)
	if len(got) != 3 || !reflect.DeepEqual(got["finding.zone-kill.unknown-zone"].Dimensions.AffectedComponents, []string{"aws_subnet.private_b"}) {
		t.Errorf("zone findings = %+v, want zones a and b and one for the subnet with no zone", got)
	}
	for id, f := range got {
		wantNA(t, id, f.Outcome, "aws_subnet.private_b")
	}
}

func TestFindings_AzureNeverNamesAnAWSZoneOrSubnet(t *testing.T) {
	reg, err := azureprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"../golden/azure", "../golden/azure-broken"} {
		res, err := ingest.Ingest(dir, reg, 1)
		if err != nil || res.IR == nil {
			t.Fatalf("ingest %s: %v", dir, err)
		}
		w := loadGoldenWorkload(t)
		w.Journeys = nil // the shared workload names the AWS bundle's components; the rest must come from the design
		findings := openservices.BuildFindings(res.IR, w)
		text, err := json.Marshal(findings)
		if err != nil {
			t.Fatal(err)
		}
		for _, banned := range []string{"eu-west-1", "aws_"} {
			if strings.Contains(string(text), banned) {
				t.Errorf("%s: a finding mentions %q", dir, banned)
			}
		}
		for _, f := range findings {
			if len(f.Dimensions.AffectedComponents) == 0 {
				t.Errorf("%s: %s has no affected components", dir, f.ID)
			}
		}
	}
}

// Where a component is drawn does not settle more than its service allows: an instance or a NAT gateway is in
// one of the zones it is drawn in, a regional service is in none of them, and a pair of copies is never in one.
func TestZoneLoss_DrawnPlacementAgainstWhatTheServiceDoes(t *testing.T) {
	add := func(id string, typ core.NodeType, service string, subnets ...string) func(*core.CanvasDocument) {
		return func(d *core.CanvasDocument) {
			d.Nodes = append(d.Nodes, core.CanvasNode{ID: id, Type: typ, ServiceID: service})
			d.Edges = append(d.Edges, core.CanvasEdge{ID: "app-" + id, Type: core.EdgeTypeReadsWrites, From: "aws_eks_cluster.app", To: id})
			for _, s := range subnets {
				d.Edges = append(d.Edges, core.CanvasEdge{ID: id + "-in-" + s, Type: core.EdgeTypeContainedIn, From: id, To: s})
			}
		}
	}
	const privateA, privateB = "aws_subnet.private_a", "aws_subnet.private_b"
	for name, c := range map[string]struct {
		id   string
		edit func(*core.CanvasDocument)
		want core.JourneyStatus
	}{
		"DynamoDB in the lost zone":            {"x", add("x", core.NodeTypeManagedDatabase, "aws_dynamodb_table", privateA), core.JourneySurvives},
		"SQS in the lost zone":                 {"x", add("x", core.NodeTypeQueueStream, "aws_sqs_queue", privateA), core.JourneySurvives},
		"DynamoDB in no subnet":                {"x", add("x", core.NodeTypeManagedDatabase, "aws_dynamodb_table"), core.JourneySurvives},
		"an unmapped store in the lost zone":   {"x", add("x", core.NodeTypeManagedDatabase, "", privateA), core.JourneyLost},
		"an unmapped store in the other zone":  {"x", add("x", core.NodeTypeManagedDatabase, "", privateB), core.JourneySurvives},
		"an unmapped store in both zones":      {"x", add("x", core.NodeTypeManagedDatabase, "", privateA, privateB), core.JourneyNotAssessable},
		"the standby pair, drawn in one zone":  {"aws_db_instance.db", moveDatabase("aws_subnet.data_a"), core.JourneyNotAssessable},
		"the standby pair, in the other zone":  {"aws_db_instance.db", moveDatabase("aws_subnet.data_b"), core.JourneySurvives},
		"the standby pair, in its own subnets": {"aws_db_instance.db", func(*core.CanvasDocument) {}, core.JourneySurvives},
	} {
		ir, w := editedTemplate(t, "three-tier-vpc", c.edit)
		if got := pairStatus(t, openservices.Simulate(ir, w, zoneLoss(zoneA), simProv), "aws_route53_record.app", c.id); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}

	// A regional service is not counted among what a zone takes down either.
	ir, w := editedTemplate(t, "three-tier-vpc", add("x", core.NodeTypeQueueStream, "aws_sqs_queue", privateA))
	if got := zoneFindings(ir, w)["finding.zone-kill."+zoneA].Dimensions.BlastRadius; slices.Contains(got, "x") {
		t.Errorf("blast radius = %v, want it without the queue", got)
	}

	// Drawn in both zones, an instance or a NAT gateway is in one of them: neither running nor lost for certain.
	for service, typ := range map[string]core.NodeType{"aws_instance": core.NodeTypeCompute, "aws_nat_gateway": core.NodeTypeNetworkBoundary} {
		ir, w = editedTemplate(t, "three-tier-vpc", add("x", typ, service, privateA, privateB))
		r := openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
		if got := zoneFindings(ir, w)["finding.zone-kill."+zoneA].Evidence; slices.Contains(r.Cascade, "x") || !strings.Contains(got[len(got)-1].Description, "x (the design does not say in which of its zones it runs)") {
			t.Errorf("%s in both zones: cascade %v, evidence %+v, want it listed as undecided", service, r.Cascade, got)
		}
	}
}

func moveDatabase(subnet string) func(*core.CanvasDocument) {
	return func(d *core.CanvasDocument) {
		dropPlacement(d, "aws_db_instance.db", "")
		d.Edges = append(d.Edges, core.CanvasEdge{ID: "db-moved", Type: core.EdgeTypeContainedIn, From: "aws_db_instance.db", To: subnet})
	}
}

// Text that is not a zone name must not count as a zone, least of all as a second one.
func TestZoneLoss_ZoneThatIsNotAName_IsNotKnown(t *testing.T) {
	for _, bad := range []string{"EU-WEST-1A", " eu-west-1b", "eu west 1b", "eu-west-1b\n", "-"} {
		ir, w := editedTemplate(t, "three-tier-vpc", func(d *core.CanvasDocument) { canvasNode(t, d, "aws_subnet.private_b").AvailabilityZone = bad })
		r := openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
		if got := baselineOf(t, r, "api"); got.Status != core.BaselineNotAssessable || !strings.Contains(got.AfterFaultReason, "is not a zone name") {
			t.Errorf("%q: api = %+v, want not_assessable because of the zone name", bad, got)
		}
	}
}

// A zone that could not be read is not the same as a zone nobody stated, and the reason says which it was.
func TestZoneLoss_ReasonSaysWhyNoZoneIsKnown(t *testing.T) {
	design := func(attrs map[string]any) *core.IR {
		ir := drawnDesign()
		attrs["network_role"] = "subnet"
		ir.Nodes = append(ir.Nodes, core.Node{ID: "net", Type: core.NodeTypeNetworkBoundary, Resolution: core.ResolutionKnown, RawAttributes: attrs, Provenance: simProv})
		ir.Edges = append(ir.Edges, syntheticEdge("app", "net", core.EdgeTypeContainedIn))
		return ir
	}
	for want, attrs := range map[string]map[string]any{
		"no subnet has an availability zone":           {},
		"the zone of net could not be read":            {core.UnresolvedInputsAttr: []string{core.AffectsZone + ": var.zone"}},
		`"Zone A", stated for net, is not a zone name`: {"availability_zone": "Zone A"},
	} {
		ir := design(attrs)
		wantVerdictNA(t, openservices.Simulate(ir, testWorkloadWithRegion("eu-west-1"), zoneLoss(zoneA), simProv), want)
		for id, f := range zoneFindings(ir, testWorkloadWithRegion("eu-west-1")) {
			wantNA(t, id, f.Outcome, want)
		}
	}
}

// app runs in several subnets. The fault takes one of them, and what the others can do decides the journey.
func TestZoneLoss_JourneyThroughWhatIsLeft(t *testing.T) {
	type subnet struct{ id, zone, cidr string }
	design := func(others ...subnet) (*core.IR, core.Workload) {
		ir := buildFlowTestIR(true, true)
		setSubnetAZ(ir, "subnetA", zoneA)
		setSubnetAZ(ir, "subnetB", zoneB)
		setAttr(ir, "subnetA", "cidr_block", "10.0.1.0/25") // subnet d has the other half of what the database lets in
		markSettings(ir)
		for _, s := range others {
			n := rt(s.id, core.NodeTypeNetworkBoundary)
			n.RawAttributes = map[string]any{"cidr_block": s.cidr, "network_role": "subnet", "availability_zone": s.zone}
			ir.Nodes = append(ir.Nodes, n)
			ir.Edges = append(ir.Edges, syntheticEdge("app", s.id, core.EdgeTypeContainedIn), syntheticEdge(s.id, "vpc", core.EdgeTypeContainedIn), syntheticEdge(s.id, "rtA", core.EdgeTypeDependsOn), syntheticEdge(s.id, "naclA", core.EdgeTypeDependsOn))
		}
		return ir, core.Workload{Journeys: []core.DeclaredJourney{{ID: "j", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432}}}
	}
	// The database only lets 10.0.1.0/24 in: subnet c never got through, subnet d always did.
	c, d := subnet{"subnetC", "eu-west-1c", "10.0.3.0/24"}, subnet{"subnetD", "eu-west-1d", "10.0.1.128/25"}
	for name, tc := range map[string]struct {
		others []subnet
		want   core.JourneyBaselineStatus
	}{
		"nothing is left": {nil, core.BaselineBrokenByFault},
		// Only part of the traffic got through before the fault, so it cannot be said to have broken it.
		"what is left never got through":        {[]subnet{c}, core.BaselineNotAssessable},
		"what is left gets through":             {[]subnet{d}, core.BaselineFlowsBeforeAndAfter},
		"one of those left gets through, not c": {[]subnet{c, d}, core.BaselineNotAssessable},
	} {
		ir, w := design(tc.others...)
		if b := baselineOf(t, openservices.Simulate(ir, w, zoneLoss(zoneA), simProv), "j"); b.Status != tc.want {
			t.Errorf("%s: %+v, want %s", name, b, tc.want)
		}
	}

	// Part of where app runs could not be read, so whether it got through before the fault is not known either.
	ir, w := design()
	for i := range ir.Nodes {
		if ir.Nodes[i].ID == "app" {
			ir.Nodes[i].RawAttributes[core.UnresolvedInputsAttr] = []string{core.AffectsPlacement + ": subnets: variable"}
		}
	}
	r := openservices.Simulate(ir, w, zoneLoss(zoneA), simProv)
	if b := baselineOf(t, r, "j"); b.Status != core.BaselineNotAssessable || !strings.Contains(b.BaselineReason, "the subnets of app could not be read") {
		t.Errorf("unreadable placement: %+v, want not_assessable because of the placement", b)
	}
	// The database is certainly gone with its own zone, whatever is unknown about app: that much is still said.
	r = openservices.Simulate(ir, w, zoneLoss(zoneB), simProv)
	if f := r.FlowDetail[0]; f.Flows || f.NotAssessable || f.BlockedAt != "db" {
		t.Errorf("database lost: %+v, want blocked at db", f)
	}
}

// Two services side by side, or a declared fallback, in another zone: losing one zone leaves the other one.
func TestZoneLoss_ParallelMembersAndFallbackInAnotherZone(t *testing.T) {
	const zoneC = "eu-west-1c"
	ir := buildFlowTestIR(true, true)
	setSubnetAZ(ir, "subnetA", zoneA)
	setSubnetAZ(ir, "subnetB", zoneB) // the database
	setAttr(ir, "subnetA", "cidr_block", "10.0.1.0/25")
	c := rt("subnetC", core.NodeTypeNetworkBoundary)
	c.RawAttributes = map[string]any{"cidr_block": "10.0.1.128/25", "network_role": "subnet", "availability_zone": zoneC}
	ir.Nodes = append(ir.Nodes, c, rtCapable("app2", core.NodeTypeCompute, core.CapabilityRequestSimulation))
	ir.Edges = append(ir.Edges, syntheticEdge("app2", "subnetC", core.EdgeTypeContainedIn), syntheticEdge("subnetC", "vpc", core.EdgeTypeContainedIn), syntheticEdge("subnetC", "rtA", core.EdgeTypeDependsOn),
		syntheticEdge("subnetC", "naclA", core.EdgeTypeDependsOn), syntheticEdge("app2", "sgApp", core.EdgeTypeDependsOn))
	markSettings(ir)

	parallel := core.DeclaredJourney{ID: "j", Path: []string{"app|app2", "db"}, Protocol: "tcp", Port: 5432}
	fallback := core.DeclaredJourney{ID: "j", Path: []string{"app", "db"}, Protocol: "tcp", Port: 5432,
		Fallback: &core.JourneyFallback{Path: []string{"app2", "db"}, Description: "the other zone"}}
	for _, tc := range []struct {
		journey core.DeclaredJourney
		faults  []core.Fault
		want    core.JourneyBaselineStatus
	}{
		{parallel, zoneLoss(zoneA), core.BaselineFlowsBeforeAndAfter},
		{parallel, zoneLoss(zoneC), core.BaselineFlowsBeforeAndAfter},
		{parallel, zoneLoss(zoneA, zoneC), core.BaselineBrokenByFault},
		{parallel, zoneLoss(zoneB), core.BaselineBrokenByFault},
		// What the member still running relies on does matter.
		{parallel, append(zoneLoss(zoneA), core.Fault{Type: "node_loss", Target: "sgApp"}), core.BaselineNotAssessable},
		{fallback, zoneLoss(zoneA), core.BaselineDegradedByFault},
		{fallback, zoneLoss(zoneC), core.BaselineFlowsBeforeAndAfter},
		{fallback, zoneLoss(zoneA, zoneC), core.BaselineBrokenByFault},
	} {
		r := openservices.Simulate(ir, core.Workload{Journeys: []core.DeclaredJourney{tc.journey}}, tc.faults, simProv)
		if b := baselineOf(t, r, "j"); b.Status != tc.want {
			t.Errorf("%v under %+v: %+v, want %s", tc.journey.Path, tc.faults, b, tc.want)
		}
	}
}

// markSettings makes the network nodes of a synthetic design known services, so they run in no zone.
func markSettings(ir *core.IR) {
	for i := range ir.Nodes {
		if n := &ir.Nodes[i]; n.Type == core.NodeTypeNetworkBoundary {
			if n.RawAttributes == nil {
				n.RawAttributes = map[string]any{}
			}
			n.RawAttributes["capability_level"] = string(core.CapabilityConfiguration)
		}
	}
}
