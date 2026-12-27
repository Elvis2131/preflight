package locallab

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"preflight/core"
	"preflight/generate"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
	"preflight/validate"
)

func webTiersBundle(t *testing.T, change func(*core.CanvasDocument)) generate.Bundle {
	t.Helper()
	return bundleOf(t, "../../golden/designs/web-tiers/canvas.json", change)
}

func bundleOf(t *testing.T, path string, change func(*core.CanvasDocument)) generate.Bundle {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc core.CanvasDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(&doc)
	}
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate.Generate(doc, reg)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// pretendAWS is OpenTofu and a local AWS in one: apply creates the resources of a bundle in the order they need each other, and
// refuses those in refuses. It knows -exclude, unless old is set.
type pretendAWS struct {
	fakeRunner
	parts   map[string]part
	refuses map[string]string // address -> what the local AWS answers
	planned string            // an address OpenTofu itself does not accept
	old     bool
	created map[string]bool
	applies [][]string
}

func (r *pretendAWS) Run(ctx context.Context, dir string, env []string, stdout io.Writer, name string, args ...string) error {
	if name != "tofu" || args[0] != "apply" {
		return r.fakeRunner.Run(ctx, dir, env, stdout, name, args...)
	}
	r.applies = append(r.applies, args)
	without := map[string]bool{}
	for _, a := range args {
		if addr, ok := strings.CutPrefix(a, "-exclude="); ok {
			if r.old {
				return &CommandError{Name: "tofu", Err: fmt.Errorf("exit status 1"), Stderr: "flag provided but not defined: -exclude"}
			}
			without[addr] = true
		}
	}
	if r.created == nil {
		r.created = map[string]bool{}
	}
	say := func(typ, addr string) {
		kind, _, _ := strings.Cut(addr, ".")
		if typ == "planned_change" {
			fmt.Fprintf(stdout, `{"type":"planned_change","change":{"action":"create","resource":{"addr":%q,"resource_type":%q}}}`+"\n", addr, kind)
			return
		}
		fmt.Fprintf(stdout, `{"type":%q,"hook":{"resource":{"addr":%q,"resource_type":%q}}}`+"\n", typ, addr, kind)
	}
	problem := func(addr, text string) {
		fmt.Fprintf(stdout, `{"type":"diagnostic","diagnostic":{"severity":"error","summary":"creating it","detail":%q,"address":%q}}`+"\n", text, addr)
	}
	if r.planned != "" {
		problem(r.planned, "invalid value")
		return fmt.Errorf("exit status 1")
	}
	var order []string
	var visit func(string)
	visit = func(addr string) {
		if slices.Contains(order, addr) {
			return
		}
		for _, n := range r.parts[addr].needs {
			if _, ok := r.parts[n]; ok {
				visit(n)
				without[addr] = without[addr] || without[n]
			}
		}
		order = append(order, addr)
	}
	var all []string
	for addr := range r.parts {
		all = append(all, addr)
	}
	slices.Sort(all)
	for _, addr := range all {
		visit(addr)
	}
	for _, addr := range order {
		if !without[addr] && !r.created[addr] {
			say("planned_change", addr)
		}
	}
	failed := map[string]bool{}
	for _, addr := range order {
		if without[addr] || r.created[addr] {
			continue
		}
		if slices.ContainsFunc(r.parts[addr].needs, func(n string) bool { return failed[n] }) {
			failed[addr] = true
			continue
		}
		say("apply_start", addr)
		if text := r.refuses[addr]; text != "" {
			failed[addr] = true
			say("apply_errored", addr)
			problem(addr, text)
			continue
		}
		r.created[addr] = true
		say("apply_complete", addr)
	}
	if len(failed) > 0 {
		return fmt.Errorf("exit status 1")
	}
	return nil
}

// nobodyTried is a list of untried types for these tests, whatever the provider data lists today.
var nobodyTried = map[string]providers.UntriedLocally{
	"aws_instance": {}, "aws_rds_cluster": {},
	"aws_rds_cluster_instance":       {Name: "its instances"},
	"aws_iam_instance_profile":       {Name: "the role it uses"},
	"aws_lb_listener":                {Name: "its listener"},
	"aws_lb_target_group":            {Name: "its target group"},
	"aws_lb_target_group_attachment": {Name: "the targets attached to it"},
}

// upWithout builds a bundle in a local AWS that refuses some of it.
func upWithout(t *testing.T, b generate.Bundle, r *pretendAWS) (*Result, []Event, error) {
	t.Helper()
	r.parts, _ = partsOf(b.Files)
	var events []Event
	l := NewLab("run-1", func(e Event) { events = append(events, e) })
	l.Runner, l.Port, l.StartTimeout, l.Untried = r, fakeFloci(t, validate.FlociVersion(), FlociAccount), 5*time.Second, nobodyTried
	res, err := l.Up(context.Background(), b)
	_ = l.Down(context.Background())
	return res, events, err
}

// A local AWS that does not know a service does not cost the person the rest of the design, and the service is named as the
// person named it.
func TestUp_GoesOnWithoutWhatTheLocalAWSCannotCreate(t *testing.T) {
	const (
		cluster  = "aws_rds_cluster.managed_database_19"
		group    = "aws_lb_target_group.load_balancer_13"
		listener = "aws_lb_listener.load_balancer_13"
		profile  = "aws_iam_instance_profile.identity_17"
		server   = "aws_instance.compute_15"
	)
	for _, tc := range []struct {
		name    string
		refuses map[string]string
		applies int
		says    map[string]string // node -> the sentence
		codes   []string
	}{
		{"nothing refused", nil, 1, nil, nil},
		{"the cluster", map[string]string{cluster: "InvalidAction: CreateDBCluster"}, 2,
			map[string]string{"managed_database-19": "Orders is not in the local environment. The local AWS did not create it."}, []string{CodeLeftOut}},
		{"the target group and the cluster", map[string]string{cluster: "no", group: "also no"}, 2, map[string]string{
			"managed_database-19": "Orders is not in the local environment. The local AWS did not create it.",
			"load_balancer-13":    "Front is in the local environment without its listener, its target group and the targets attached to it. The local AWS did not create its target group.",
		}, []string{CodePartly, CodeLeftOut}},
		{"the listener", map[string]string{listener: "no"}, 2,
			map[string]string{"load_balancer-13": "Front is in the local environment without its listener. The local AWS did not create it."}, []string{CodePartly}},
		{"one server", map[string]string{server: "no"}, 2, map[string]string{
			"compute-15":       "Server A is not in the local environment. The local AWS did not create it.",
			"load_balancer-13": "Front is in the local environment without the targets attached to it, because Server A is not there.",
		}, []string{CodeLeftOut, CodePartly}},
		{"the profile both servers share", map[string]string{profile: "no"}, 2, map[string]string{
			"compute-15":       "Server A is not in the local environment. The local AWS did not create the role it uses.",
			"compute-18":       "Server B is not in the local environment. The local AWS did not create the role it uses.",
			"load_balancer-13": "Front is in the local environment without the targets attached to it. The local AWS did not create the role it uses.",
		}, []string{CodeLeftOut, CodeLeftOut, CodePartly}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := webTiersBundle(t, nil)
			r := &pretendAWS{refuses: tc.refuses}
			res, events, err := upWithout(t, b, r)
			if err != nil {
				t.Fatalf("the build ended: %v\n%+v", err, events[len(events)-1])
			}
			if len(r.applies) != tc.applies {
				t.Errorf("%d applies, want %d", len(r.applies), tc.applies)
			}
			got := map[string]string{}
			var codes []string
			for _, p := range res.LeftOut {
				got[p.NodeID] = p.Message
				codes = append(codes, p.Code)
			}
			if len(got) != len(tc.says) || len(got) > 0 && !reflect.DeepEqual(got, tc.says) || !slices.Equal(codes, tc.codes) {
				t.Errorf("left out: %q %v\nwant %q %v", got, codes, tc.says, tc.codes)
			}
			told := map[string]string{}
			last := events[0]
			for _, e := range events {
				if e.Phase == PhaseFailed {
					t.Errorf("a failure was reported: %+v", e.Error)
				}
				if e.Phase == PhaseLeftOut {
					told[e.NodeID] = e.Message
				}
				if e.Phase == PhaseApplied {
					last = e
				}
			}
			if last.Phase != PhaseApplied || len(told) != len(got) {
				t.Errorf("the events tell %q, want %q before the end of the apply", told, got)
			}
			// The database that was refused says what the local AWS answered; nothing else that is there is said to be gone.
			if text := tc.refuses[cluster]; text != "" && !strings.Contains(res.LeftOut[len(res.LeftOut)-1].Detail, text) {
				t.Errorf("the answer of the local AWS is lost: %+v", res.LeftOut)
			}
			if !r.created["aws_vpc.network_boundary_1"] || !r.created["aws_lb.load_balancer_13"] {
				t.Errorf("the rest of the design was not built: %v", r.created)
			}
		})
	}
}

// What is switched off in the local copy is said during the build.
func TestUp_SaysThatNoQueueStartsAFunction(t *testing.T) {
	b := webTiersBundle(t, func(doc *core.CanvasDocument) {
		doc.Nodes = append(doc.Nodes, core.CanvasNode{ID: "jobs", Type: core.NodeTypeQueueStream, Label: "Jobs", ServiceID: "aws_sqs_queue", Capability: map[string]string{}},
			core.CanvasNode{ID: "worker", Type: core.NodeTypeCompute, Label: "Worker", ServiceID: "aws_lambda_function", Capability: map[string]string{}})
		doc.Edges = append(doc.Edges, core.CanvasEdge{ID: "starts", Type: core.EdgeTypeRoutesTo, From: "jobs", To: "worker"})
	})
	_, events, err := upWithout(t, b, &pretendAWS{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(events, func(e Event) bool {
		return e.Phase == PhaseNotice && strings.HasPrefix(e.Message, "No queue or stream starts Worker in the local environment.")
	}) {
		t.Errorf("nothing says that the trigger is off: %+v", events)
	}
}

// Only a type nobody has created there yet is left out. Everything else that goes wrong ends the build, as before.
func TestUp_StillFailsForWhatTheLocalAWSCanDo(t *testing.T) {
	const cluster, subnet = "aws_rds_cluster.managed_database_19", "aws_subnet.network_boundary_7"
	for _, tc := range []struct {
		name string
		r    *pretendAWS
		node string
		runs int
	}{
		{"a subnet", &pretendAWS{refuses: map[string]string{subnet: "the range overlaps"}}, "network_boundary-7", 1},
		{"a subnet and the cluster", &pretendAWS{refuses: map[string]string{subnet: "the range overlaps", cluster: "no"}}, "network_boundary-7", 1},
		{"a value OpenTofu does not accept", &pretendAWS{planned: cluster}, "managed_database-19", 1},
		{"an OpenTofu that cannot leave anything out", &pretendAWS{refuses: map[string]string{cluster: "no"}, old: true}, "managed_database-19", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, events, err := upWithout(t, webTiersBundle(t, nil), tc.r)
			if err == nil || len(tc.r.applies) != tc.runs {
				t.Fatalf("err = %v after %d applies, want an error after %d", err, len(tc.r.applies), tc.runs)
			}
			i := slices.IndexFunc(events, func(e Event) bool { return e.Phase == PhaseFailed })
			if i < 0 || events[i].Error.Code != CodeApplyFailed || len(events[i].BoxErrors) == 0 || events[i].BoxErrors[0].NodeID != tc.node {
				t.Fatalf("events[%d] = %+v, want a failure of %s", i, events, tc.node)
			}
			if slices.ContainsFunc(events, func(e Event) bool { return e.Phase == PhaseLeftOut }) {
				t.Error("a build that failed also says what is left out of it")
			}
		})
	}
}

// An error about something the generator wrote beside a service belongs to that service.
func TestUp_AnErrorBesideAServiceNamesTheService(t *testing.T) {
	r := &pretendAWS{refuses: map[string]string{"aws_db_subnet_group.managed_database_19_subnets": "no"}}
	_, events, err := upWithout(t, webTiersBundle(t, nil), r)
	if err == nil {
		t.Fatal("the build did not fail")
	}
	i := slices.IndexFunc(events, func(e Event) bool { return e.Phase == PhaseFailed })
	if e := events[i]; e.NodeID != "managed_database-19" || e.BoxErrors[0].NodeID != "managed_database-19" {
		t.Errorf("the failure is not linked to the database: %+v", e)
	}
}

// The same with the real OpenTofu and its built-in resource, so -exclude does what is written here.
func TestApplyWithout_WithTheRealOpenTofu(t *testing.T) {
	if _, err := exec.LookPath("tofu"); err != nil {
		t.Skip("tofu not on PATH")
	}
	main := `# preflight:node db
resource "terraform_data" "db" {
  provisioner "local-exec" {
    command = "echo not implemented; exit 1"
  }
}

# preflight:node app
resource "terraform_data" "app" {
  input = terraform_data.db.id
}

# preflight:node net
resource "terraform_data" "net" {
  input = "x"
}
`
	b := generate.Bundle{
		Files: map[string][]byte{"main.tf": []byte(main), "preflight.tf": []byte(`locals { preflight = { nodes = {
  "terraform_data.db" = { id = "db", label = "Orders" }
  "terraform_data.app" = { id = "app", label = "Shop" }
} } }`)},
		Addresses: map[string]string{"db": "terraform_data.db", "app": "terraform_data.app", "net": "terraform_data.net"},
	}
	dir := t.TempDir()
	for name, data := range b.Files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(out io.Writer, args ...string) error {
		return ExecRunner{}.Run(context.Background(), dir, append(os.Environ(), "CHECKPOINT_DISABLE=1"), out, "tofu", args...)
	}
	if err := run(io.Discard, "init", "-input=false", "-no-color"); err != nil {
		t.Fatal(err)
	}
	l := NewLab("run-1", nil)
	l.Untried = map[string]providers.UntriedLocally{"terraform_data": {Type: "terraform_data"}}
	l.defaults()
	var log bytes.Buffer
	left, err := l.applyWithout(b, &log, func(_ int, without []string) error {
		args := []string{"apply", "-json", "-auto-approve", "-input=false"}
		for _, w := range without {
			args = append(args, "-exclude="+w)
		}
		return run(&log, args...)
	})
	if err != nil || len(left) != 2 {
		t.Fatalf("left out %+v, %v\n%s", left, err, log.String())
	}
	if left[0].Message != "Shop is not in the local environment, because Orders is not there." ||
		left[1].Message != "Orders is not in the local environment. The local AWS did not create it." || !strings.Contains(left[1].Detail, "not implemented") {
		t.Errorf("left out: %+v", left)
	}
	var state bytes.Buffer
	if err := run(&state, "state", "list"); err != nil || !strings.Contains(state.String(), "terraform_data.net") || strings.Contains(state.String(), "terraform_data.app") {
		t.Errorf("the state is %q (%v), want the network in it and not the app", state.String(), err)
	}
	if err := run(io.Discard, "destroy", "-auto-approve", "-input=false", "-no-color"); err != nil {
		t.Errorf("what was left out cannot be cleaned up: %v", err)
	}
}

// Building this design locally asks the person for nothing, whichever way the load balancer works.
func TestBuildInputs_TheWebTiersNeedNothingFromThePerson(t *testing.T) {
	asDrawn := webTiersBundle(t, nil)
	dir := t.TempDir()
	if err := asDrawn.WriteDir(dir); err != nil {
		t.Fatal(err)
	}
	if _, filled, missing, _, err := BuildInputs(dir, "us-east-1", asDrawn.Addresses); err != nil || len(missing) != 0 || len(filled) != 12 {
		t.Errorf("as drawn: missing %+v, %d values tried out, %v", missing, len(filled), err)
	}
	for kind, protocol := range map[string]string{"application": `"HTTP"`, "network": `"TCP"`} {
		b := webTiersBundle(t, func(doc *core.CanvasDocument) {
			for i := range doc.Nodes {
				doc.Nodes[i].AvailabilityZone = ""
				if doc.Nodes[i].ServiceID == "aws_lb" {
					doc.Nodes[i].Sizing = map[string]string{"load_balancer_type": kind}
				}
			}
		})
		dir := t.TempDir()
		if err := b.WriteDir(dir); err != nil {
			t.Fatal(err)
		}
		tfvars, filled, missing, _, err := BuildInputs(dir, "us-east-1", b.Addresses)
		if err != nil || len(missing) != 0 {
			t.Errorf("%s: missing %+v, %v", kind, missing, err)
		}
		if !strings.Contains(string(tfvars), "aws_lb_load_balancer_13_target_protocol = "+protocol) {
			t.Errorf("%s: the targets are not asked for %s:\n%s", kind, protocol, tfvars)
		}
		for _, f := range filled {
			if f.Provenance != "assumed" || strings.HasSuffix(f.Variable, "password") && f.Value != "(hidden)" {
				t.Errorf("%s: %+v is not marked as a value for the local build only", kind, f)
			}
		}
	}
}

// The function in the local copy is a stand-in that answers and does nothing. It must not take a message off the queue that the
// person's own app is to read.
func TestTriggerOverrides_TheStandInTakesNoMessages(t *testing.T) {
	got := string(triggerOverrides(map[string][]byte{"main.tf": []byte("resource \"aws_sqs_queue\" \"q\" {}\nresource \"aws_lambda_event_source_mapping\" \"q_fn\" {}\n")}))
	if want := "resource \"aws_lambda_event_source_mapping\" \"q_fn\" {\n  enabled = false\n}"; !strings.Contains(got, want) || strings.Contains(got, "aws_sqs_queue") {
		t.Errorf("got\n%s\nwant %s", got, want)
	}
	if got := triggerOverrides(map[string][]byte{"main.tf": []byte("resource \"aws_sqs_queue\" \"q\" {}\n")}); got != nil {
		t.Errorf("a design without a trigger gets %s", got)
	}
	// One that reads a stream gets as many records at once as on AWS, where a queue has another number.
	got = string(triggerOverrides(map[string][]byte{"main.tf": []byte("resource \"aws_lambda_event_source_mapping\" \"q_fn\" {\n  event_source_arn = aws_sqs_queue.q.arn\n}\nresource \"aws_lambda_event_source_mapping\" \"s_fn\" {\n  event_source_arn = aws_kinesis_stream.s.arn\n}\n")}))
	if want := "\"s_fn\" {\n  enabled = false\n  batch_size = 100\n}"; !strings.Contains(got, want) || strings.Count(got, "batch_size") != 1 {
		t.Errorf("got\n%s\nwant %s and nothing about the queue", got, want)
	}

	// And the person is told, by the names of the drawing.
	files := map[string][]byte{"main.tf": []byte("# preflight:node q\nresource \"aws_sqs_queue\" \"q\" {}\nresource \"aws_lambda_event_source_mapping\" \"q_fn\" {\n  event_source_arn = aws_sqs_queue.q.arn\n  function_name = aws_lambda_function.fn.arn\n}\n# preflight:node fn\nresource \"aws_lambda_function\" \"fn\" {}\n"),
		"preflight.tf": []byte("locals {\n  preflight = {\n    nodes = { \"aws_lambda_function.fn\" = { id = \"fn\", label = \"Worker\" } }\n  }\n}\n")}
	if got := triggersOff(files, nil); !strings.HasPrefix(got, "No queue or stream starts Worker in the local environment.") {
		t.Errorf("the person is told %q", got)
	}
	if got := triggersOff(map[string][]byte{"main.tf": []byte("resource \"aws_sqs_queue\" \"q\" {}\n")}, nil); got != "" {
		t.Errorf("a design without a trigger says %q", got)
	}
}

// The drawing does not say which message goes where, and a person who sends one there has to know that all rules take it.
func TestTheRulesOfAGatewayTakeEveryMessage(t *testing.T) {
	files := map[string][]byte{"preflight.tf": []byte("locals {\n  preflight = {\n    nodes = { \"aws_iot_topic_rule.gateway\" = { id = \"gateway\", label = \"Vehicle gateway\" } }\n  }\n}\n")}
	rule := func(argument, value string) FilledInput {
		return FilledInput{Address: "aws_iot_topic_rule.gateway", NodeID: "gateway", Argument: argument, Value: value}
	}
	got := rulesTakeAll(files, []FilledInput{rule("name", `"preflight_gateway"`), rule("sql_kinesis_a", `"SELECT * FROM '#'"`), rule("sql_sqs_b", `"SELECT * FROM '#'"`)})
	if want := "In the local environment each rule of Vehicle gateway passes on every message (SELECT * FROM '#')."; !strings.HasPrefix(got, want) {
		t.Errorf("the person is told %q, want %q", got, want)
	}
	if got := rulesTakeAll(files, []FilledInput{{Address: "aws_sqs_queue.q", NodeID: "q", Argument: "name", Value: `"q"`}}); got != "" {
		t.Errorf("a design without a rule says %q", got)
	}
}

// Which event goes where, and after how many tries a message has failed, is not in the drawing either. One sentence says what the lab
// chose for both.
func TestTheLabSaysHowEventsAndMessagesFlow(t *testing.T) {
	bus := core.CanvasNode{ID: "bus", Type: core.NodeTypeQueueStream, ServiceID: "aws_cloudwatch_event_bus", Label: "Shop events"}
	queue := func(id, label string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: core.NodeTypeQueueStream, ServiceID: "aws_sqs_queue", Label: label}
	}
	worker := core.CanvasNode{ID: "fn", Type: core.NodeTypeCompute, ServiceID: "aws_lambda_function", Label: "Worker"}
	arrow := func(id, from, to string) core.CanvasEdge {
		return core.CanvasEdge{ID: id, Type: core.EdgeTypeReadsWrites, From: from, To: to}
	}
	const rules = `each rule of Shop events passes on every event ({"source": [{"exists": true}]})`
	const moves = "a message in Jobs that was received 3 times and not deleted goes to the queue for failed ones"
	toFunction := []core.CanvasEdge{arrow("a", "bus", "fn"), arrow("b", "bus", "jobs")}
	for name, tc := range map[string]struct {
		arrows []core.CanvasEdge
		linked map[string]string
		want   string
	}{
		"both":       {[]core.CanvasEdge{arrow("a", "bus", "jobs"), arrow("b", "bus", "failed"), arrow("c", "jobs", "failed")}, nil, "In the local environment " + rules + ", and " + moves + ". The drawing says neither which event goes where nor how many tries there are. In the export as code you choose both."},
		"rules":      {[]core.CanvasEdge{arrow("a", "bus", "jobs")}, nil, "In the local environment " + rules + ". The drawing does not say which event goes where. In the export as code you choose the events for each rule."},
		"a function": {toFunction, nil, "In the local environment " + rules + ". An event that goes to Worker does nothing there, because a function is only a stand-in. The drawing does not say which event goes where. In the export as code you choose the events for each rule."},
		"with code":  {toFunction, map[string]string{"fn": "an image"}, "In the local environment " + rules + ". The drawing does not say which event goes where. In the export as code you choose the events for each rule."},
		"tries":      {[]core.CanvasEdge{arrow("a", "jobs", "failed")}, nil, "In the local environment " + moves + ". The drawing does not say after how many tries. In the export as code you choose the number."},
		"neither":    {nil, nil, ""},
	} {
		reg, err := awsprovider.Load()
		if err != nil {
			t.Fatal(err)
		}
		b, err := generate.Generate(core.CanvasDocument{Nodes: []core.CanvasNode{bus, queue("jobs", "Jobs"), queue("failed", "Failed"), worker}, Edges: tc.arrows}, reg)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		if err := b.WriteDir(dir); err != nil {
			t.Fatal(err)
		}
		tfvars, filled, missing, _, err := BuildInputs(dir, "us-east-1", b.Addresses)
		if err != nil || len(missing) > 0 {
			t.Fatalf("%s: %+v %v", name, missing, err)
		}
		if got := eventsFlow(b.Files, filled, tc.linked); got != tc.want {
			t.Errorf("%s: the person is told\n%s\nwant\n%s", name, got, tc.want)
		}
		if has := strings.Contains(string(tfvars), "aws_cloudwatch_event_bus_bus_sqs_jobs_event_pattern = "+generate.EveryEvent+"\n"); has != strings.Contains(tc.want, "each rule") {
			t.Errorf("%s: the pattern is\n%s", name, tfvars)
		}
	}
}

// What the lab writes next to the code is something OpenTofu accepts, and the local copy can be taken down again.
func TestTheLocalCopyOfTheWebTiersIsValid(t *testing.T) {
	plugins, err := filepath.Abs("../../golden/aws/.terraform/providers")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(plugins); err != nil {
		t.Skip("no AWS provider at " + plugins + " (run terraform init in golden/aws)")
	}
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not on PATH")
	}
	b, dir := webTiersBundle(t, nil), t.TempDir()
	if err := b.WriteDir(dir); err != nil {
		t.Fatal(err)
	}
	teardown, _ := teardownOverrides(b.Addresses)
	patience := patienceOverrides(b.Files)
	for _, want := range []string{`resource "aws_instance" "compute_15"`, `resource "aws_rds_cluster" "managed_database_19"`, `resource "aws_rds_cluster_instance" "managed_database_19"`} {
		if !strings.Contains(string(patience), want) {
			t.Errorf("nothing limits how long the build waits for %s:\n%s", want, patience)
		}
	}
	if !strings.Contains(string(teardown), `resource "aws_rds_cluster" "managed_database_19" {`+"\n  skip_final_snapshot = true") {
		t.Errorf("the cluster cannot be destroyed without a snapshot:\n%s", teardown)
	}
	for name, data := range map[string][]byte{teardownOverrideFileName: teardown, patienceOverrideFileName: patience} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-backend=false", "-input=false", "-plugin-dir=" + plugins}, {"validate", "-no-color"}} {
		cmd := exec.Command("terraform", args...)
		cmd.Dir, cmd.Env = dir, append(os.Environ(), "CHECKPOINT_DISABLE=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("terraform %s: %v\n%s", args[0], err, out)
		}
	}
}

// Live: the designs that hold what the generator writes, in the real pinned Floci. The first is a web design with instances, an
// Aurora cluster and an HTTPS load balancer, the second has functions behind a load balancer and behind a queue, and the third
// has nearly every other service. What was created, what was refused and how long each took goes to the page of the run on GitHub: an
// untried type that is created there can lose its untried_locally entry in providers/aws.
func TestLab_Live_Designs(t *testing.T) {
	if os.Getenv("PREFLIGHT_LOCALLAB_LIVE") == "" {
		t.Skip("PREFLIGHT_LOCALLAB_LIVE not set")
	}
	for _, bin := range []string{"docker", "tofu"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not on PATH")
		}
	}
	// The sample does not say what machines its cluster has. With them, the code has a node group too.
	machines := func(doc *core.CanvasDocument) {
		for i, n := range doc.Nodes {
			if n.ServiceID == "aws_eks_cluster" {
				doc.Nodes[i].Sizing = map[string]string{"instance_type": "m7g.large", "count": "2"}
			}
		}
	}
	for _, d := range []struct {
		name, path string
		change     func(*core.CanvasDocument)
	}{
		{"web-tiers", "../../golden/designs/web-tiers/canvas.json", nil},
		{"event-driven", "../../golden/templates/event-driven/canvas.json", nil},
		{"fleet-tracking", "../../golden/templates/fleet-tracking/canvas.json", machines},
	} {
		t.Run(d.name, func(t *testing.T) { liveBuild(t, d.name, bundleOf(t, d.path, d.change)) })
	}
}

func liveBuild(t *testing.T, name string, b generate.Bundle) {
	var events []Event
	l := NewLab(name+"-"+strconv.FormatInt(time.Now().UnixNano(), 36), func(e Event) { events = append(events, e) })
	l.Runner = ExecRunner{}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	t.Cleanup(func() { _ = l.Down(context.Background()) })
	res, err := l.Up(ctx, b)
	if err != nil {
		t.Fatalf("Up: %v (last event %+v)", err, events[len(events)-1])
	}
	refused := map[string]string{}
	for _, lo := range res.LeftOut {
		t.Logf("left out: %s: %s (%s)", lo.Address, lo.Message, lo.Detail)
		refused[lo.Address] = strings.Join(strings.Fields(strings.ReplaceAll(cmp.Or(lo.Detail, lo.Message), "|", "/")), " ")
	}
	// The slowest first, with the moment each was there: together they show what a build waits for.
	var created []Event
	var began time.Time
	for _, e := range events {
		if e.Phase == PhaseApplying && began.IsZero() {
			began = e.At
		}
		if strings.HasPrefix(e.Message, "Created ") {
			created = append(created, e)
		}
	}
	slices.SortStableFunc(created, func(a, b Event) int { return cmp.Compare(b.ElapsedMs, a.ElapsedMs) })
	page := "### A local build of " + name + "\n\n| Resource | Took | Was there after | Nobody had built one |\n|---|---:|---:|---|\n"
	for _, e := range created {
		typ, _, _ := strings.Cut(e.Resource, ".")
		_, untried := l.Untried[typ]
		took, after := time.Duration(e.ElapsedMs)*time.Millisecond, e.At.Sub(began).Round(time.Second)
		t.Logf("%-70s took %5s, there after %5s, untried until now: %v", e.Resource, took, after, untried)
		page += fmt.Sprintf("| `%s` | %s | %s | %v |\n", e.Resource, took, after, untried)
	}
	for _, addr := range slices.Sorted(maps.Keys(refused)) {
		page += fmt.Sprintf("| `%s` | refused: %s | | |\n", addr, refused[addr])
	}
	if err := l.Down(ctx); err != nil {
		t.Errorf("Down: %v", err)
	}
	// And the time of the whole, from one thing it says to the next, without the resources.
	page += "\n| Step | Took |\n|---|---:|\n"
	steps := slices.DeleteFunc(slices.Clone(events), func(e Event) bool { return e.Resource != "" })
	for i, e := range steps[:len(steps)-1] {
		took := steps[i+1].At.Sub(e.At).Round(100 * time.Millisecond)
		t.Logf("%7s  %s", took, e.Message)
		page += fmt.Sprintf("| %s | %s |\n", e.Message, took)
	}
	if name := os.Getenv("GITHUB_STEP_SUMMARY"); name != "" {
		f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(page + "\n"); err != nil {
			t.Fatal(err)
		}
	}
}
