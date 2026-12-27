package generate_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/ingest"
)

// A person changes the code after the export. What the drawing said counts only as long as the code still says it.

// withoutResource takes a resource out of the code.
func withoutResource(t *testing.T, address string) func(string) string {
	typ, name, _ := strings.Cut(address, ".")
	return swap(t, regexp.MustCompile(`(?s)resource "`+typ+`" "`+name+`" \{.*?\n\}\n`), "")
}

func swap(t *testing.T, old *regexp.Regexp, with string) func(string) string {
	return func(main string) string {
		if len(old.FindAllString(main, -1)) != 1 {
			t.Fatalf("%s is not in the code once:\n%s", old, main)
		}
		return old.ReplaceAllLiteralString(main, with)
	}
}

func arrows(r ingest.Result) []string {
	var ids []string
	for _, e := range r.IR.Edges {
		ids = append(ids, e.ID)
	}
	return ids
}

func unread(r ingest.Result) string {
	var out []string
	for _, n := range r.NotChecked() {
		out = append(out, n.Kind+"."+n.Name)
	}
	return strings.Join(out, " ")
}

func nodeOf(t *testing.T, r ingest.Result, id string) core.Node {
	t.Helper()
	for _, n := range r.IR.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("%s is not read back", id)
	return core.Node{}
}

func TestChangedCode_AnArrowGoesWithTheResourceThatSaidIt(t *testing.T) {
	const gateway, lake = "aws_iot_topic_rule.gateway", "aws_kinesis_firehose_delivery_stream.lake"
	doc := drawing([]core.CanvasNode{
		of("gateway", "aws_service:iot-core", core.NodeTypeExternalDependency, nil), stream("clicks", nil), stream("other", nil), queuePart("late", "Late"),
		of("lake", "aws_kinesis_firehose_delivery_stream", core.NodeTypeQueueStream, nil), bucketPart("raw"), bucketPart("spare"),
		part("fn", "aws_lambda_function", "Fn"), dnsPart(), tablePart("store", "Store"),
	},
		line("to-clicks", core.EdgeTypeReadsWrites, "gateway", "clicks"), line("to-late", core.EdgeTypeReadsWrites, "gateway", "late"),
		line("reads", core.EdgeTypeReadsWrites, "clicks", "lake"), line("delivers", core.EdgeTypeReadsWrites, "lake", "raw"),
		line("starts", core.EdgeTypeReadsWrites, "late", "fn"), line("stores", core.EdgeTypeReadsWrites, "fn", "store"))
	all := []string{"to-clicks", "to-late", "reads", "delivers", "starts", "stores"}
	for name, tc := range map[string]struct {
		edit   func(string) string
		gone   []string
		unread string
	}{
		"nothing":         {nil, nil, ""},
		"the second rule": {withoutResource(t, gateway+"_late"), []string{"to-late"}, ""},
		"another target":  {swap(t, regexp.MustCompile(`stream_name( +)= aws_kinesis_stream\.clicks\.name`), "stream_name = aws_kinesis_stream.other.name"), []string{"to-clicks"}, gateway},
		"another bucket":  {swap(t, regexp.MustCompile(`aws_s3_bucket\.raw\.arn`), "aws_s3_bucket.spare.arn"), []string{"delivers"}, lake},
		"no source":       {swap(t, regexp.MustCompile(`(?s)  kinesis_source_configuration \{.*?\n  \}\n`), ""), []string{"reads"}, lake},
		"the first rule":  {withoutResource(t, gateway), []string{"to-clicks", "to-late"}, gateway + "_late"},
		"the trigger":     {withoutResource(t, "aws_lambda_event_source_mapping.late_fn"), []string{"starts"}, ""},
		"a rule and its queue": {func(main string) string {
			return withoutResource(t, "aws_sqs_queue.late")(withoutResource(t, gateway+"_late")(withoutResource(t, "aws_lambda_event_source_mapping.late_fn")(main)))
		}, []string{"to-late", "starts"}, ""},
	} {
		got := reingested(t, doc, awsRegistry(t), tc.edit)
		for _, id := range all {
			if has := slices.Contains(arrows(got), id); has == slices.Contains(tc.gone, id) {
				t.Errorf("without %s: %s is there = %v", name, id, has)
			}
		}
		if unread(got) != tc.unread {
			t.Errorf("without %s: said to be unread are %q, want %q", name, unread(got), tc.unread)
		}
	}
}

func TestChangedCode_AWebFirewallThatIsTakenAwayProtectsNothing(t *testing.T) {
	const id = "aws_wafv2_web_acl_association.front_wall"
	front := part("front", "aws_lb", "Front")
	front.Capability["internal"] = "false"
	parts := []core.CanvasNode{front, of("wall", "aws_wafv2_web_acl", core.NodeTypeNetworkBoundary, map[string]string{"default_action": "block"}), part("fn", "aws_lambda_function", "Fn"), tablePart("store", "Store")}
	behind := func(r ingest.Result) string {
		for _, c := range core.BuildPCIDSS4Catalog(r.IR, core.ServiceCatalogue{}, core.Workload{}) {
			if c.RequirementID == "6.4.2" && c.NodeID == "front" {
				return string(c.Result.Status)
			}
		}
		return "no answer"
	}
	for name, arrow := range map[string]core.CanvasEdge{
		"depends on":    line("waf", core.EdgeTypeDependsOn, "front", "wall"),
		"asks it":       line("waf", core.EdgeTypeRoutesTo, "front", "wall"),
		"stands before": line("waf", core.EdgeTypeRoutesTo, "wall", "front"),
	} {
		doc := inTwoZones(drawing(parts, arrow, line("to-fn", core.EdgeTypeRoutesTo, "front", "fn"), line("stores", core.EdgeTypeReadsWrites, "fn", "store")), "front")
		sameAnswers(t, doc, awsRegistry(t))
		whole, taken := reingested(t, doc, awsRegistry(t), nil), reingested(t, doc, awsRegistry(t), withoutResource(t, id))
		if !slices.Contains(arrows(whole), "waf") || slices.Contains(arrows(taken), "waf") {
			t.Errorf("%s: the arrow is there with %v, and without the association %v", name, arrows(whole), arrows(taken))
		}
		if a, b := behind(whole), behind(taken); a == b || a == "no answer" {
			t.Errorf("%s: the control says %q with the firewall and %q without", name, a, b)
		}
	}

	doc := inTwoZones(drawing(parts, line("waf", core.EdgeTypeDependsOn, "front", "wall")), "front")
	if got := nodeOf(t, reingested(t, doc, awsRegistry(t), nil), "wall").RawAttributes["default_action"]; got != "block" {
		t.Errorf("default action = %v, want block", got)
	}
	opened := reingested(t, doc, awsRegistry(t), swap(t, regexp.MustCompile(`block \{\n`), "allow {\n"))
	if got := nodeOf(t, opened, "wall").RawAttributes["default_action"]; got != nil {
		t.Errorf("the code lets every request through, and the drawing's %v is still there", got)
	}
}

func TestChangedCode_AClusterWithoutItsMachinesRunsNowhere(t *testing.T) {
	const machines = "aws_eks_node_group.apps"
	doc := func(encryption string) core.CanvasDocument {
		apps := of("apps", "aws_eks_cluster", core.NodeTypeContainerWorkload, map[string]string{"secrets_envelope_encryption": encryption})
		apps.Sizing = map[string]string{"instance_type": "m7g.large", "count": "2"}
		return inTwoZones(drawing([]core.CanvasNode{apps, dnsPart(), tablePart("store", "Store")}, line("t", core.EdgeTypeReadsWrites, "apps", "store")), "apps")
	}
	whole := nodeOf(t, reingested(t, doc("true"), awsRegistry(t), nil), "apps")
	if whole.Sizing == nil || whole.Sizing.Count == nil || *whole.Sizing.Count != 2 || whole.RawAttributes["secrets_envelope_encryption"] != "true" {
		t.Fatalf("the cluster is read back as %+v, %+v", whole.Sizing, whole.RawAttributes)
	}
	alone := nodeOf(t, reingested(t, doc("true"), awsRegistry(t), withoutResource(t, machines)), "apps")
	if alone.Sizing != nil && (alone.Sizing.Count != nil || alone.Sizing.InstanceType != nil) {
		t.Errorf("it still has machines: %+v", alone.Sizing)
	}
	if subnets, said := alone.RawAttributes[core.WorkerSubnetsAttr].([]string); !said || len(subnets) != 0 {
		t.Errorf("its work still runs in %v", alone.RawAttributes[core.WorkerSubnetsAttr])
	}
	for encryption, edit := range map[string]func(string) string{
		"true":  swap(t, regexp.MustCompile(`(?s)  encryption_config \{.*?\n  \}\n`), ""),
		"false": swap(t, regexp.MustCompile(`resource "aws_eks_cluster" "apps" \{\n`), "resource \"aws_eks_cluster\" \"apps\" {\n  encryption_config {\n    resources = [\"secrets\"]\n  }\n"),
	} {
		if got := nodeOf(t, reingested(t, doc(encryption), awsRegistry(t), nil), "apps").RawAttributes["secrets_envelope_encryption"]; got != encryption {
			t.Errorf("encryption reads back as %v, want %s", got, encryption)
		}
		if got := nodeOf(t, reingested(t, doc(encryption), awsRegistry(t), edit), "apps").RawAttributes["secrets_envelope_encryption"]; got != nil {
			t.Errorf("the code no longer says %s, and it is still read: %v", encryption, got)
		}
	}
}
