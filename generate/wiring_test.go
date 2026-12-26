package generate_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"preflight/core"
	"preflight/generate"
	"preflight/golden/templates"
	awsprovider "preflight/providers/aws"
)

var env = generate.WiringEnv{Endpoint: "http://floci:4566", Region: "us-east-1"}

func link(envMap map[string]string) *core.CanvasAppLink {
	return &core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "local", Path: "/x"}, Dockerfile: "Dockerfile", EnvMap: envMap}
}

// A small design: dns -> api -> {jobs queue, payments db}; worker -> items table; an unrelated
// queue nobody uses; a queue whose messages go to the api (an arrow shows where data goes, and the api reads
// them from the queue); and a load balancer that calls the api, which the api has no use for.
func design() (core.CanvasDocument, generate.Bundle, map[string]string) {
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			{ID: "dns", Type: core.NodeTypeDNS, Label: "DNS"},
			{ID: "api", Type: core.NodeTypeCompute, Label: "Payments API", AppLink: link(nil)},
			{ID: "worker", Type: core.NodeTypeCompute, Label: "Worker", AppLink: link(nil)},
			{ID: "jobs", Type: core.NodeTypeQueueStream, Label: "Jobs"},
			{ID: "other", Type: core.NodeTypeQueueStream, Label: "Unrelated"},
			{ID: "inbound", Type: core.NodeTypeQueueStream, Label: "Inbound"},
			{ID: "front", Type: core.NodeTypeLoadBalancer, Label: "Front"},
			{ID: "db", Type: core.NodeTypeManagedDatabase, Label: "Payments"},
			{ID: "items", Type: core.NodeTypeManagedDatabase, Label: "Items"},
		},
		Edges: []core.CanvasEdge{
			{ID: "e0", Type: core.EdgeTypeRoutesTo, From: "dns", To: "api"},
			{ID: "e1", Type: core.EdgeTypeReadsWrites, From: "api", To: "jobs"},
			{ID: "e2", Type: core.EdgeTypeDependsOn, From: "api", To: "db"},
			{ID: "e3", Type: core.EdgeTypeReadsWrites, From: "worker", To: "items"},
			{ID: "e4", Type: core.EdgeTypeReadsWrites, From: "inbound", To: "api"},
			{ID: "e5", Type: core.EdgeTypeContainedIn, From: "api", To: "other"},
			{ID: "e6", Type: core.EdgeTypeRoutesTo, From: "front", To: "api"},
			{ID: "e7", Type: core.EdgeTypeDependsOn, From: "other", To: "api"},
		},
	}
	b := generate.Bundle{Addresses: map[string]string{
		"jobs": "aws_sqs_queue.jobs", "other": "aws_sqs_queue.other", "inbound": "aws_sqs_queue.inbound",
		"db": "aws_db_instance.payments", "items": "aws_dynamodb_table.items", "front": "aws_lb.front",
	}}
	out := map[string]string{
		"sqs_queue_jobs_url": "http://localhost:4566/000000000000/jobs", "sqs_queue_other_url": "http://localhost:4566/000000000000/other",
		"sqs_queue_inbound_url":        "http://localhost:4566/000000000000/inbound",
		"db_instance_payments_address": "172.17.0.2", "db_instance_payments_port": "5432",
		"dynamodb_table_items_name": "items", "lb_front_dns_name": "front.example",
	}
	return doc, b, out
}

func varsOf(w generate.AppWiring) map[string]string {
	m := map[string]string{}
	for _, v := range w.Vars {
		m[v.Name] = v.Value
	}
	return m
}

func byNode(ws []generate.AppWiring) map[string]generate.AppWiring {
	m := map[string]generate.AppWiring{}
	for _, w := range ws {
		m[w.NodeID] = w
	}
	return m
}

// An app is told only about the resources its own arrows say it uses.
func TestPlanWiring_OnlyWhatTheAppsEdgesConnectItTo(t *testing.T) {
	doc, b, out := design()
	ws := byNode(generate.PlanWiring(doc, b, out, env))
	if len(ws) != 2 || ws["dns"].NodeID != "" {
		t.Fatalf("wirings for %v; only the two linked boxes should have one", ws)
	}
	api, worker := varsOf(ws["api"]), varsOf(ws["worker"])
	if api["PREFLIGHT_QUEUE_JOBS_URL"] != "http://floci:4566/000000000000/jobs" {
		t.Errorf("queue url = %q; want it rewritten to the address the container can reach", api["PREFLIGHT_QUEUE_JOBS_URL"])
	}
	if api["PREFLIGHT_DB_PAYMENTS_HOST"] != "172.17.0.2" || api["PREFLIGHT_DB_PAYMENTS_PORT"] != "5432" {
		t.Errorf("db vars = %v", api)
	}
	if api["PREFLIGHT_QUEUE_INBOUND_URL"] != "http://floci:4566/000000000000/inbound" {
		t.Errorf("inbound queue url = %q; its messages go to the api, which has to ask the queue for them", api["PREFLIGHT_QUEUE_INBOUND_URL"])
	}
	for _, leaked := range []string{"PREFLIGHT_QUEUE_UNRELATED_URL", "PREFLIGHT_LB_FRONT_HOST", "PREFLIGHT_TABLE_ITEMS_NAME"} {
		if _, ok := api[leaked]; ok {
			t.Errorf("the api was told about %s although it does not call it (a resource joined by an arrow that carries no data, a caller, or another app's resource)", leaked)
		}
	}
	if worker["PREFLIGHT_TABLE_ITEMS_NAME"] != "items" {
		t.Errorf("worker vars = %v", worker)
	}
	if _, ok := worker["PREFLIGHT_QUEUE_JOBS_URL"]; ok {
		t.Error("the worker was told about the api's queue")
	}
}

// Only Floci's endpoint and dummy credentials, whatever the process environment holds.
func TestPlanWiring_NeverCarriesARealCredential(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIAREALREALREAL1234")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "realSecretRealSecretRealSecret/abc")
	t.Setenv("AWS_SESSION_TOKEN", "realSessionToken")
	doc, b, out := design()
	for _, w := range generate.PlanWiring(doc, b, out, env) {
		all := strings.Join(w.ContainerEnv(), "\n")
		for _, real := range []string{"AKIAREALREALREAL1234", "realSecretRealSecret", "realSessionToken"} {
			if strings.Contains(all, real) {
				t.Errorf("%s: a real credential reached the container's environment", w.NodeID)
			}
		}
		m := varsOf(w)
		if m["AWS_ACCESS_KEY_ID"] != "test" || m["AWS_SECRET_ACCESS_KEY"] != "test" || m["AWS_ENDPOINT_URL"] != "http://floci:4566" {
			t.Errorf("%s: AWS vars = %v", w.NodeID, m)
		}
		if _, ok := m["AWS_SESSION_TOKEN"]; ok {
			t.Errorf("%s: a session token was injected", w.NodeID)
		}
		for _, v := range w.Vars {
			if v.Name == "AWS_SECRET_ACCESS_KEY" && !v.Secret {
				t.Error("the secret key is not marked secret, so the inspector would show it")
			}
		}
	}
}

func TestPlanWiring_EnvMapGivesTheAppBothNames_AndReportsUnusedMappings(t *testing.T) {
	doc, b, out := design()
	doc.Nodes[1].AppLink = link(map[string]string{"PREFLIGHT_QUEUE_JOBS_URL": "JOBS_QUEUE_URL", "PREFLIGHT_DB_PAYMENTS_HOST": "DATABASE_HOST", "PREFLIGHT_QUEUE_UNRELATED_URL": "NOPE"})
	w := byNode(generate.PlanWiring(doc, b, out, env))["api"]
	env := strings.Join(w.ContainerEnv(), "\n")
	for _, want := range []string{"PREFLIGHT_QUEUE_JOBS_URL=http://floci:4566/000000000000/jobs", "JOBS_QUEUE_URL=http://floci:4566/000000000000/jobs", "DATABASE_HOST=172.17.0.2", "PREFLIGHT_DB_PAYMENTS_HOST=172.17.0.2"} {
		if !strings.Contains(env, want) {
			t.Errorf("container env lacks %q:\n%s", want, env)
		}
	}
	if strings.Contains(env, "NOPE=") {
		t.Error("a mapping for a variable the app was never given produced a variable")
	}
	if !reflect.DeepEqual(w.UnusedMappings, []string{"PREFLIGHT_QUEUE_UNRELATED_URL"}) {
		t.Errorf("unused mappings = %v", w.UnusedMappings)
	}
}

func TestPlanWiring_CollidingLabelsGetNumericSuffixes_Deterministically(t *testing.T) {
	doc := core.CanvasDocument{
		Nodes: []core.CanvasNode{
			{ID: "app", Type: core.NodeTypeCompute, Label: "App", AppLink: link(nil)},
			{ID: "q1", Type: core.NodeTypeQueueStream, Label: "Jobs"},
			{ID: "q2", Type: core.NodeTypeQueueStream, Label: "jobs"},
		},
		Edges: []core.CanvasEdge{{ID: "a", Type: core.EdgeTypeReadsWrites, From: "app", To: "q1"}, {ID: "b", Type: core.EdgeTypeReadsWrites, From: "app", To: "q2"}},
	}
	b := generate.Bundle{Addresses: map[string]string{"q1": "aws_sqs_queue.a", "q2": "aws_sqs_queue.b"}}
	out := map[string]string{"sqs_queue_a_url": "http://localhost:4566/0/a", "sqs_queue_b_url": "http://localhost:4566/0/b"}
	for i := 0; i < 20; i++ {
		m := varsOf(byNode(generate.PlanWiring(doc, b, out, env))["app"])
		if m["PREFLIGHT_QUEUE_JOBS_URL"] != "http://floci:4566/0/a" || m["PREFLIGHT_QUEUE_JOBS_2_URL"] != "http://floci:4566/0/b" {
			t.Fatalf("run %d: vars = %v; want q1 -> JOBS, q2 -> JOBS_2 every time", i, m)
		}
	}
}

func TestPlanWiring_AResourceWithNoOutputIsNamedNotSilentlyDropped(t *testing.T) {
	doc, b, out := design()
	delete(out, "sqs_queue_jobs_url")
	w := byNode(generate.PlanWiring(doc, b, out, env))["api"]
	if _, ok := varsOf(w)["PREFLIGHT_QUEUE_JOBS_URL"]; ok {
		t.Error("a variable was invented for a resource with no output")
	}
	if len(w.Unreachable) != 1 || !strings.Contains(w.Unreachable[0], "Jobs") {
		t.Errorf("unreachable = %v; want the resource named", w.Unreachable)
	}
}

func TestPlanWiring_IsSortedAndDeterministic(t *testing.T) {
	doc, b, out := design()
	first := generate.PlanWiring(doc, b, out, env)
	for i := 0; i < 20; i++ {
		if again := generate.PlanWiring(doc, b, out, env); !reflect.DeepEqual(first, again) {
			t.Fatal("PlanWiring output varies between runs")
		}
	}
	for _, w := range first {
		names := make([]string, len(w.Vars))
		for i, v := range w.Vars {
			names[i] = v.Name
		}
		if !sort.StringsAreSorted(names) {
			t.Errorf("%s: variables not sorted: %v", w.NodeID, names)
		}
	}
}

func TestOutputValues(t *testing.T) {
	got := generate.OutputValues(map[string]json.RawMessage{"a": json.RawMessage(`"x"`), "p": json.RawMessage(`5432`), "l": json.RawMessage(`["a"]`)})
	if got["a"] != "x" || got["p"] != "5432" {
		t.Errorf("OutputValues = %v", got)
	}
	if _, ok := got["l"]; ok {
		t.Error("a list output was turned into a string")
	}
}

// The names the plan looks for are the names the generator writes: take each real template,
// link a box that has an edge to a resource with outputs, feed outputs named exactly as the
// generated outputs.tf names them, and the app is wired.
func TestPlanWiring_UsesTheNamesTheGeneratorEmits(t *testing.T) {
	registry, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	ids, _ := templates.IDs()
	wired := 0
	for _, id := range ids {
		tpl, _ := templates.Load(id)
		bundle, err := generate.Generate(tpl.Canvas, registry)
		if err != nil {
			t.Fatal(err)
		}
		outNames := regexp.MustCompile(`output "([^"]+)"`).FindAllStringSubmatch(string(bundle.Files["outputs.tf"]), -1)
		if len(outNames) == 0 {
			continue
		}
		outputs := map[string]string{}
		for _, m := range outNames {
			v := "value-" + m[1]
			if strings.HasSuffix(m[1], "_url") {
				v = "http://localhost:4566/000000000000/" + m[1]
			}
			outputs[m[1]] = v
		}
		doc := tpl.Canvas
		doc.Nodes = append([]core.CanvasNode(nil), doc.Nodes...)
		for i, n := range doc.Nodes {
			if n.Type != core.NodeTypeCompute && n.Type != core.NodeTypeContainerWorkload {
				continue
			}
			doc.Nodes[i].AppLink = link(nil)
			w := byNode(generate.PlanWiring(doc, bundle, outputs, env))[n.ID]
			for _, v := range w.Vars {
				if strings.HasPrefix(v.Name, "PREFLIGHT_") {
					wired++
					if !strings.Contains(v.Value, "value-") && !strings.HasPrefix(v.Value, "http://floci:4566/") {
						t.Errorf("%s/%s: %s = %q does not come from a generated output", id, n.ID, v.Name, v.Value)
					}
				}
			}
			doc.Nodes[i].AppLink = nil
		}
	}
	if wired == 0 {
		t.Fatal(fmt.Sprintf("no template wired any app through the generator's own output names; the plan and the generator have drifted apart (%d templates)", len(ids)))
	}
}

// Before anything is applied the names are known from the design; the values are not, and a
// pending variable is never injected.
func TestPlanWiring_PreviewListsNamesWithoutValues(t *testing.T) {
	doc, b, _ := design()
	w := byNode(generate.PlanWiring(doc, b, nil, env))["api"]
	pending := map[string]bool{}
	for _, v := range w.Vars {
		if v.Pending {
			pending[v.Name] = true
			if v.Value != "" {
				t.Errorf("%s is pending but has a value %q", v.Name, v.Value)
			}
		}
	}
	for _, want := range []string{"PREFLIGHT_QUEUE_JOBS_URL", "PREFLIGHT_DB_PAYMENTS_HOST", "PREFLIGHT_DB_PAYMENTS_PORT"} {
		if !pending[want] {
			t.Errorf("preview lacks %s; got %v", want, pending)
		}
	}
	if pending["PREFLIGHT_QUEUE_UNRELATED_URL"] || pending["PREFLIGHT_TABLE_ITEMS_NAME"] {
		t.Error("the preview names a resource the app has no edge to")
	}
	for _, kv := range w.ContainerEnv() {
		if strings.HasPrefix(kv, "PREFLIGHT_") {
			t.Errorf("a pending variable would be injected: %s", kv)
		}
	}
	if len(w.Unreachable) != 0 {
		t.Errorf("a preview called resources unreachable: %v", w.Unreachable)
	}
	// The AWS endpoint and dummy credentials are known already.
	if varsOf(w)["AWS_ENDPOINT_URL"] != "http://floci:4566" {
		t.Error("the preview lacks the endpoint")
	}
}

// The starter design's consumer needs both the queue it takes messages from and the table it writes to.
func TestPlanWiring_TheStarterDesignsConsumerIsToldAboutItsQueueAndItsTable(t *testing.T) {
	tpl, err := templates.Load("event-driven")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := generate.Generate(tpl.Canvas, reg)
	if err != nil {
		t.Fatal(err)
	}
	for i := range tpl.Canvas.Nodes {
		if tpl.Canvas.Nodes[i].Type == core.NodeTypeCompute {
			tpl.Canvas.Nodes[i].AppLink = link(nil)
		}
	}
	ws := byNode(generate.PlanWiring(tpl.Canvas, bundle, nil, env))
	for id, want := range map[string][]string{
		"aws_lambda_function.producer": {"aws_sqs_queue.jobs"},
		"aws_lambda_function.consumer": {"aws_dynamodb_table.results", "aws_sqs_queue.jobs"},
	} {
		var got []string
		for _, v := range ws[id].Vars {
			if v.Pending && !slices.Contains(got, v.Source) {
				got = append(got, v.Source)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s is told about %v, want %v", id, got, want)
		}
	}
}
