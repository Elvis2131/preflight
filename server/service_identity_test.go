package server_test

// Which service a component is, the settings the design states for it, and why a connection exists are read by one
// thing only: the check that two services can connect. The findings about connections (core.ReviewConnections), drawing
// and every checked hop (core.CheckHop) ask it. Everything else about a finding, journey, trace, simulation, load, cost
// or report must not depend on them. So these tests hold every other answer this product gives, for every design in the
// repository, against the same design without them, with a catalogue in which every service can connect to every other:
// what is left is what must not change. Which identities are roles is the one other thing the catalogue settles
// (identity_roles_test.go); in that catalogue they all are.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/ingest"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
	azureprovider "preflight/providers/azure"
	"preflight/server"
	"preflight/tests/openservices"
)

func allMappings(t *testing.T) providers.Registry {
	t.Helper()
	a, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	z, err := azureprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	return providers.Merge(a, z)
}

type design struct {
	name     string
	ir       *core.IR
	workload core.Workload
}

// everyDesign is every template (drawn) and every golden bundle (Terraform).
func everyDesign(t *testing.T) []design {
	t.Helper()
	registry := allMappings(t)
	ids, err := templates.IDs()
	if err != nil {
		t.Fatal(err)
	}
	var out []design
	add := func(name string, res ingest.Result, w core.Workload, err error) {
		t.Helper()
		if err != nil || res.IR == nil {
			t.Fatalf("%s: %+v, %v", name, res.Insufficient, err)
		}
		out = append(out, design{name, res.IR, w})
	}
	for _, id := range ids {
		tpl, err := templates.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		res, err := ingest.IngestCanvas(tpl.Canvas, registry, 1)
		add(id, res, tpl.Workload, err)
	}
	w, err := ingest.LoadWorkload("../golden/workload.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"aws", "aws-broken", "azure", "azure-broken"} {
		res, err := ingest.Ingest("../golden/"+dir, registry, 1)
		add(dir, res, w, err)
	}
	if len(out) < 10 {
		t.Fatalf("only %d designs", len(out))
	}
	return out
}

// withFacts is a copy of ir with each node's service and each connection's purpose replaced.
func withFacts(ir *core.IR, service func(core.Node) *core.NodeService, purpose func(int) core.ConnectionPurpose) *core.IR {
	out := *ir
	out.Nodes, out.Edges = slices.Clone(ir.Nodes), slices.Clone(ir.Edges)
	for i := range out.Nodes {
		out.Nodes[i].Service = service(out.Nodes[i])
	}
	for i := range out.Edges {
		out.Edges[i].Purpose = purpose(i)
	}
	return &out
}

func withoutFacts(ir *core.IR) *core.IR {
	return withFacts(ir, func(core.Node) *core.NodeService { return nil }, func(int) core.ConnectionPurpose { return "" })
}

var connectionPair = regexp.MustCompile(`connection_check:[^"]*`)

// answers is everything the engine says about a design, each as JSON. traceFrom lists where traces start.
func answers(t *testing.T, ir *core.IR, w core.Workload, traceFrom []string) map[string]string {
	t.Helper()
	prov := core.NewProvenance(core.KindDerived, "test")
	table := core.PriceTable{SnapshotID: "snap"}
	for _, e := range realPricingSnapshot("snap").Entries {
		table.Rows = append(table.Rows, core.PriceRow{Service: e.Service, SKUAttributes: e.SKUAttributes, Unit: e.Unit, Price: e.Price, Currency: e.Currency})
	}
	out := map[string]string{}
	add := func(name string, v any) {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// The connection answer says which pair it is about. That is the one place the service may show.
		out[name] = connectionPair.ReplaceAllString(string(b), "connection_check")
	}

	findings := append(openservices.BuildFindings(ir, w), openservices.LoadFindingsFor(ir, w)...)
	cost := core.ComputeCost(ir, table, w.Regions, prov)
	scorecard := core.BuildScorecard(findings, 1)
	scorecard.Cost = &cost
	add("findings", findings)
	add("cost", cost)
	add("cost findings", core.BuildCostBudgetFindings(&cost, w.Requirements))
	add("compliance catalogue", core.BuildCISAWSCatalog(ir, w))
	add("least privilege", openservices.IAMLeastPrivilegeFindings(ir))
	add("subnets", core.DeriveSubnetFacts(ir))
	add("journeys", openservices.ComputeAllJourneyFlows(ir, w, nil))
	add("load", openservices.ComputeComponentLoad(ir, w, nil))
	add("latency", openservices.ComputeDegradedLatency(ir, w, nil, prov))
	add("usage cost", openservices.ComputeUsageBasedCost(ir, w, table, nil))
	add("diagram", core.RenderDOT(ir))
	add("report", openservices.BuildReport("s", 1, "", ir, w, findings, scorecard, &cost, table, nil))

	faults := []core.Fault{}
	for _, r := range w.Regions {
		faults = append(faults, core.Fault{Type: "region_loss", Target: r})
	}
	zones := map[string]bool{}
	for _, n := range ir.Nodes {
		for _, kind := range []string{"node_loss", "external_dependency_outage", "nat_gateway_loss"} {
			faults = append(faults, core.Fault{Type: kind, Target: n.ID})
		}
		if az, ok := n.RawAttributes["availability_zone"].(string); ok && !zones[az] {
			zones[az] = true
			faults = append(faults, core.Fault{Type: "zone_loss", Target: az})
		}
	}
	for _, f := range faults {
		add("simulate "+f.Type+" "+f.Target, openservices.Simulate(ir, w, []core.Fault{f}, prov))
	}
	add("scenarios", openservices.EvaluateScenarios(ir, w, []core.SavedScenario{{Name: "two at once", Faults: faults[:2]}}, prov))
	for _, from := range traceFrom {
		for _, to := range ir.Nodes {
			paths, more := core.FindFlowPaths(ir, from, to.ID)
			add("paths "+from+" "+to.ID, []any{paths, more})
			add("trace "+from+" "+to.ID, openservices.BuildTrace(ir, from, to.ID, "", "tcp", 443))
		}
		add("outbound "+from, openservices.BuildOutboundTrace(ir, from, "tcp", 443))
	}
	return out
}

func sameAnswers(t *testing.T, what string, want, got map[string]string) {
	t.Helper()
	if len(want) != len(got) {
		t.Errorf("%s: %d answers, want %d", what, len(got), len(want))
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s changed %q:\n got %.400s\nwant %.400s", what, name, got[name], w)
		}
	}
}

func nodeIDs(ir *core.IR) []string {
	var ids []string
	for _, n := range ir.Nodes {
		ids = append(ids, n.ID)
	}
	return ids
}

func TestServiceFacts_ChangeNoAnswerOnAnyDesign(t *testing.T) {
	t.Parallel()
	for _, d := range everyDesign(t) {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			from := nodeIDs(d.ir)
			if len(from) > 25 { // every node of the small designs, a spread of the large ones
				from = slices.DeleteFunc(from, func(id string) bool { return slices.Index(nodeIDs(d.ir), id)%4 != 0 })
			}
			from = append(from, "") // the internet
			want := answers(t, withoutFacts(d.ir), d.workload, from)
			if want["findings"] == "null" || want["findings"] == "[]" {
				t.Fatal("no findings: this design proves nothing")
			}
			sameAnswers(t, "recording the service", want, answers(t, d.ir, d.workload, from))

			prov := core.NewProvenance(core.KindStated, "test")
			loaded := withFacts(d.ir, func(n core.Node) *core.NodeService {
				return &core.NodeService{ID: "aws_service:something-else", Provenance: prov, Settings: []core.NodeServiceSetting{
					{Key: "deployment", Value: "serverless", Provenance: prov}, {Key: "engine", Value: "sqlserver-ee", Provenance: prov},
					{Key: "load_balancer_type", Value: "gateway", Provenance: prov}, {Key: "vpc_attached", Value: "", Provenance: prov},
				}}
			}, func(i int) core.ConnectionPurpose {
				if d.ir.Edges[i].Type == core.EdgeTypeReplicatesTo {
					return core.PurposeReplication // any other purpose contradicts the arrow itself
				}
				return core.ConnectionPurposes[i%len(core.ConnectionPurposes)]
			})
			sameAnswers(t, "another service, its settings and purposes", want, answers(t, loaded, d.workload, from))

			// The comparison does notice a design that really is different.
			other := withoutFacts(d.ir)
			other.Edges = other.Edges[1:]
			if fmt.Sprint(answers(t, other, d.workload, from)) == fmt.Sprint(want) {
				t.Error("removing a connection changed no answer, so this comparison could not notice anything")
			}
		})
	}
}

// A version stored before these fields existed still opens and gives the same answers.
func TestServiceFacts_AVersionStoredBeforeThemStillWorks(t *testing.T) {
	t.Parallel()
	store := memoryStore(t)
	for _, d := range everyDesign(t) {
		old := withoutFacts(d.ir)
		old.SchemaVersion = "1.4.0"
		raw, err := json.Marshal(old)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), `"service":{`) || strings.Contains(string(raw), `"purpose":`) {
			t.Fatalf("%s: the old shape still carries a new field", d.name)
		}
		if err := store.EnsureSession(d.name); err != nil {
			t.Fatal(err)
		}
		if err := store.StoreVersion(server.StoredVersion{SessionID: d.name, VersionNumber: 1, IR: old, Workload: d.workload}); err != nil {
			t.Fatal(err)
		}
		if err := store.EnsureSession(d.name + "-new"); err != nil {
			t.Fatal(err)
		}
		if err := store.StoreVersion(server.StoredVersion{SessionID: d.name + "-new", VersionNumber: 1, IR: d.ir, Workload: d.workload}); err != nil {
			t.Fatal(err)
		}
		before, _, err := store.GetVersion(d.name, 1)
		if err != nil {
			t.Fatal(err)
		}
		after, _, err := store.GetVersion(d.name+"-new", 1)
		if err != nil {
			t.Fatal(err)
		}
		sameAnswers(t, d.name+": a stored version with the service", answers(t, before.IR, d.workload, []string{""}), answers(t, after.IR, d.workload, []string{""}))
	}
}

// palette is every service a person can drag onto the canvas: the AWS directory, the infrastructure entries, and
// the services the server's own catalogue adds.
func palette(t *testing.T) []core.CanvasNode {
	t.Helper()
	var out []core.CanvasNode
	seen := map[string]bool{}
	add := func(id, typ string) {
		if seen[id] || !strings.HasPrefix(id, "aws_") {
			return
		}
		seen[id] = true
		out = append(out, core.CanvasNode{ID: fmt.Sprintf("p%03d", len(out)), Type: core.NodeType(typ), Label: id, ServiceID: id, Capability: map[string]string{}})
	}
	for _, f := range []struct{ file, pattern string }{
		{"awsCatalog.ts", `resource_type: "([^"]+)", node_type: "([^"]+)"`},
		{"awsServiceDirectory.ts", `"resource_type": "([^"]+)",\s+"node_type": "([^"]+)"`},
	} {
		src, err := os.ReadFile(filepath.Join("..", "canvas", "src", f.file))
		if err != nil {
			t.Fatal(err)
		}
		before := len(seen)
		for _, m := range regexp.MustCompile(f.pattern).FindAllStringSubmatch(string(src), -1) {
			add(m[1], m[2])
		}
		if len(seen)-before < 20 {
			t.Fatalf("read only %d services from %s", len(seen)-before, f.file)
		}
	}
	for _, e := range server.ListServiceCatalog(allMappings(t), core.ServiceCatalogue{}) {
		add(e.ResourceType, string(e.NodeType))
	}
	return out
}

// paletteDesign draws every palette entry once, connected to a load balancer, in a design the server accepts.
func paletteDesign(t *testing.T) core.CanvasDocument {
	t.Helper()
	doc := core.CanvasDocument{Nodes: palette(t)}
	byService := map[string]string{}
	for _, n := range doc.Nodes {
		byService[n.ServiceID] = n.ID
	}
	contained := map[string]string{ // placement the server insists on
		"aws_subnet": "aws_vpc", "aws_internet_gateway": "aws_vpc", "aws_nat_gateway": "aws_subnet", "aws_route_table": "aws_vpc",
		"aws_network_acl": "aws_vpc", "aws_default_network_acl": "aws_vpc", "aws_security_group": "aws_vpc",
		"aws_db_subnet_group": "aws_subnet", "aws_elasticache_subnet_group": "aws_subnet",
	}
	for i, n := range doc.Nodes {
		if n.ServiceID == "aws_subnet" {
			doc.Nodes[i].AvailabilityZone = "eu-west-1a"
		}
		e := core.CanvasEdge{ID: fmt.Sprintf("e%03d", i), Type: core.EdgeTypeRoutesTo, From: byService["aws_lb"], To: n.ID}
		if parent, ok := contained[n.ServiceID]; ok {
			e = core.CanvasEdge{ID: e.ID, Type: core.EdgeTypeContainedIn, From: n.ID, To: byService[parent]}
		}
		if e.From != e.To && n.Type != core.NodeTypeNetworkBoundary || e.Type == core.EdgeTypeContainedIn {
			doc.Edges = append(doc.Edges, e)
		}
	}
	// A database subnet group needs subnets in two zones.
	doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: "subnet-b", Type: core.NodeTypeNetworkBoundary, Label: "b", ServiceID: "aws_subnet",
		AvailabilityZone: "eu-west-1b", Capability: map[string]string{}})
	doc.Edges = append(doc.Edges,
		core.CanvasEdge{ID: "b1", Type: core.EdgeTypeContainedIn, From: "subnet-b", To: byService["aws_vpc"]},
		core.CanvasEdge{ID: "b2", Type: core.EdgeTypeContainedIn, From: byService["aws_db_subnet_group"], To: "subnet-b"})
	return doc
}

func memoryStore(t *testing.T) *server.Store {
	t.Helper()
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// Every palette entry reaches the stored version as the service the person placed, and naming a service never
// claims that its behaviour is modelled.
func TestServiceFacts_EveryPaletteEntryReachesTheStoredVersion(t *testing.T) {
	t.Parallel()
	doc, store, registry := paletteDesign(t), memoryStore(t), allMappings(t)
	workload := baseInlineWorkload(nil)
	if _, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "s", Canvas: doc, Workload: &workload}); err != nil {
		t.Fatalf("AssessCanvas: %v", err)
	}
	stored, ok, err := store.GetVersion("s", 1)
	if err != nil || !ok {
		t.Fatalf("GetVersion: %v, %v", ok, err)
	}
	got := map[string]core.Node{}
	for _, n := range stored.IR.Nodes {
		got[n.ID] = n
	}
	directory := 0
	for _, n := range doc.Nodes {
		node := got[n.ID]
		if node.Service == nil || node.Service.ID != n.ServiceID || node.Service.Provenance.Kind != core.KindStated {
			t.Errorf("%s was stored as %+v", n.ServiceID, node.Service)
			continue
		}
		if _, modelled := registry.Lookup(n.ServiceID); modelled {
			continue
		}
		directory++
		if level, ok := node.RawAttributes["capability_level"]; ok {
			t.Errorf("%s: naming the service gave it capability level %v", n.ServiceID, level)
		}
	}
	if directory < 200 {
		t.Errorf("only %d services the server does not model were tried", directory)
	}

	// The same design as the canvas used to send it, without the names of services the server does not model.
	unnamed := core.CanvasDocument{Nodes: slices.Clone(doc.Nodes), Edges: doc.Edges}
	for i := range unnamed.Nodes {
		if strings.HasPrefix(unnamed.Nodes[i].ServiceID, "aws_service:") {
			unnamed.Nodes[i].ServiceID = ""
		}
	}
	before, err := ingest.IngestCanvas(unnamed, registry, 1)
	if err != nil || before.IR == nil {
		t.Fatalf("IngestCanvas: %v", err)
	}
	sameAnswers(t, "naming directory services", answers(t, before.IR, workload, []string{""}), answers(t, stored.IR, workload, []string{""}))
}

// A purpose or setting the server cannot place is refused in words that say what and where, and nothing is stored.
func TestAssessCanvas_RefusesUnclearServiceFacts(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*core.CanvasDocument)
		want   []string
	}{
		"a purpose that does not exist": {func(d *core.CanvasDocument) { d.Edges[0].Purpose = "logs" }, []string{"e1", `"logs"`, "log_or_export", "request"}},
		"settings with no service":      {func(d *core.CanvasDocument) { d.Nodes[1].ServiceSettings = map[string]string{"engine": "mysql"} }, []string{"db1", "choose the service"}},
		"a setting with no name": {func(d *core.CanvasDocument) {
			d.Nodes[1].ServiceID, d.Nodes[1].ServiceSettings = "aws_db_instance", map[string]string{"": "mysql"}
		}, []string{"db1", `"mysql"`, "no name"}},
	} {
		t.Run(name, func(t *testing.T) {
			doc := core.CanvasDocument{
				Nodes: []core.CanvasNode{
					{ID: "dns1", Type: "dns", Label: "DNS", Capability: map[string]string{}},
					{ID: "db1", Type: "managed_database", Label: "DB", Capability: map[string]string{}},
				},
				Edges: []core.CanvasEdge{{ID: "e1", Type: "routes_to", From: "dns1", To: "db1"}},
			}
			store, workload := memoryStore(t), baseInlineWorkload(nil)
			assess := func() error {
				_, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "s", Canvas: doc, Workload: &workload})
				return err
			}
			c.change(&doc)
			err := assess()
			var apiErr *server.APIError
			if !errors.As(err, &apiErr) || apiErr.Status != http.StatusUnprocessableEntity || apiErr.Code != "invalid_service_facts" {
				t.Fatalf("err = %v, want a 422 invalid_service_facts", err)
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("message %q does not mention %q", err, w)
				}
			}
			if _, stored, err := store.LatestVersion("s"); err != nil || stored {
				t.Errorf("a refused design was stored (%v, %v)", stored, err)
			}
			doc.Edges[0].Purpose, doc.Nodes[1].ServiceSettings = "", nil
			if err := assess(); err != nil {
				t.Errorf("the same design without the mistake: %v", err)
			}
		})
	}
}
