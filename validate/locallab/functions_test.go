package locallab

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"preflight/core"
	"preflight/generate"
	awsprovider "preflight/providers/aws"
)

// two functions that a queue starts; only one has code of its own.
func twoFunctions(t *testing.T) generate.Bundle {
	t.Helper()
	node := func(id string, typ core.NodeType, service, label string) core.CanvasNode {
		return core.CanvasNode{ID: id, Type: typ, ServiceID: service, Label: label, Capability: map[string]string{}}
	}
	reg, err := awsprovider.Load()
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate.Generate(core.CanvasDocument{
		Nodes: []core.CanvasNode{node("jobs", core.NodeTypeQueueStream, "aws_sqs_queue", "Jobs"), node("late", core.NodeTypeQueueStream, "aws_sqs_queue", "Late jobs"),
			node("mine", core.NodeTypeCompute, "aws_lambda_function", "Mine"), node("other", core.NodeTypeCompute, "aws_lambda_function", "Other")},
		Edges: []core.CanvasEdge{{ID: "e1", Type: core.EdgeTypeRoutesTo, From: "late", To: "mine"}, {ID: "e2", Type: core.EdgeTypeRoutesTo, From: "jobs", To: "mine"},
			{ID: "e3", Type: core.EdgeTypeRoutesTo, From: "jobs", To: "other"}},
	}, reg)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFunctionOverrides_LinkedCodeIsTheImageOfItsFunction(t *testing.T) {
	b := twoFunctions(t)
	ov, entries := functionOverrides(map[string]string{"mine": "preflight-app-mine:abc", "jobs": "not a function", "gone": "x"}, b.Addresses)
	typ, name, _ := strings.Cut(b.Addresses["mine"], ".")
	want := "resource \"" + typ + "\" \"" + name + "\" {\n  package_type = \"Image\"\n  image_uri = \"preflight-app-mine:abc\"\n  timeout = 30\n  memory_size = 512\n  filename = null\n  handler = null\n  runtime = null\n}\n"
	if got := string(ov); !strings.Contains(got, want) || strings.Count(got, "resource ") != 1 {
		t.Errorf("got\n%s\nwant only\n%s", got, want)
	}
	if len(entries) != 4 {
		t.Errorf("%d values are reported, want 4: %+v", len(entries), entries)
	}
	for _, e := range entries {
		if e.Provenance != "assumed" || e.NodeID != "mine" || e.Address != b.Addresses["mine"] {
			t.Errorf("%+v is not marked as a value for the local build of that function", e)
		}
	}
	if ov, entries := functionOverrides(nil, b.Addresses); ov != nil || entries != nil {
		t.Errorf("a design without linked code gets %s", ov)
	}
}

func TestTriggers_NameWhatStartsEachFunction(t *testing.T) {
	b := twoFunctions(t)
	if got, want := Triggers(b), map[string][]string{"mine": {"jobs", "late"}, "other": {"jobs"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// Whether linked code runs is not known when this is said, so only the stand-in is named.
	// Both are started by the same queue, so the messages may well be taken.
	if got := triggersOff(b.Files, map[string]string{"mine": "x"}); !strings.HasPrefix(got, "No queue or stream starts Other in the local environment.") || strings.Contains(got, "messages stay") {
		t.Errorf("the person is told %q", got)
	}
	if got := triggersOff(b.Files, map[string]string{"other": "x"}); strings.Contains(got, "messages stay") {
		t.Errorf("the person is told %q", got)
	}
	if got := triggersOff(b.Files, nil); !strings.Contains(got, "Preflight switches its trigger off, and the messages stay where they are.") {
		t.Errorf("nothing takes them, and the person is told %q", got)
	}
	if got := triggersOff(b.Files, map[string]string{"mine": "x", "other": "y"}); got != "" {
		t.Errorf("there is no stand-in, and the person is told %q", got)
	}
}

// OpenTofu takes a function from an image and one from the stand-in, and the export does not change.
func TestTheLocalCopyOfAFunctionWithCodeIsValid(t *testing.T) {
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
	b, dir := twoFunctions(t), t.TempDir()
	if err := b.WriteDir(dir); err != nil {
		t.Fatal(err)
	}
	ov, _ := functionOverrides(map[string]string{"mine": "preflight-app-mine:abc"}, b.Addresses)
	for name, data := range map[string][]byte{functionOverrideFileName: ov, triggerOverrideFileName: triggerOverrides(b.Files)} {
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
