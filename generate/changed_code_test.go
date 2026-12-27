package generate_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers/catalogue"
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

// A resource can get another name, and it can reach a part through one that stands for it. The arrow is still there.
func TestChangedCode_AnArrowStaysWithTheResourceThatStillSaysIt(t *testing.T) {
	const trigger, association = "aws_lambda_event_source_mapping", "aws_wafv2_web_acl_association"
	also := func(edit func(string) string, more string) func(string) string {
		return func(main string) string { return edit(main) + more }
	}
	renamed := func(typ, name string) func(string) string {
		return swap(t, regexp.MustCompile(`resource "`+typ+`" "`+name+`"`), `resource "`+typ+`" "mine"`)
	}
	doc := inTwoZones(drawing([]core.CanvasNode{
		of("gateway", "aws_service:iot-core", core.NodeTypeExternalDependency, nil), stream("clicks", nil), queuePart("late", "Late"), queuePart("failed", "Failed"),
		part("fn", "aws_lambda_function", "Fn"), part("front", "aws_lb", "Front"), part("back", "aws_lb", "Back"), of("wall", "aws_wafv2_web_acl", core.NodeTypeNetworkBoundary, nil),
		of("staff", "aws_cognito_user_pool", core.NodeTypeIdentity, nil), dnsPart(), tablePart("store", "Store"),
	},
		line("starts", core.EdgeTypeReadsWrites, "clicks", "fn"), line("stores", core.EdgeTypeReadsWrites, "fn", "store"), line("waf", core.EdgeTypeDependsOn, "front", "wall"),
		line("to-late", core.EdgeTypeReadsWrites, "gateway", "late"), line("to-failed", core.EdgeTypeReadsWrites, "gateway", "failed")), "front", "back")
	const errorAction = `  error_action {
    sqs {
      queue_url = aws_sqs_queue.failed.url
      role_arn = var.aws_iot_topic_rule_gateway_role_arn
      use_base64 = false
    }
  }
`
	for name, tc := range map[string]struct {
		edit   func(string) string
		gone   string
		unread string
	}{
		"a trigger with another name":      {renamed(trigger, "clicks_fn"), "", ""},
		"an association with another name": {renamed(association, "front_wall"), "", ""},
		"an alias": {also(swap(t, regexp.MustCompile(`function_name( +)= aws_lambda_function\.fn\.arn`), "function_name = aws_lambda_alias.live.arn"),
			"\nresource \"aws_lambda_alias\" \"live\" {\n  name = \"live\"\n  function_name = aws_lambda_function.fn.function_name\n  function_version = \"1\"\n}\n"), "", ""},
		"a consumer of the stream": {also(swap(t, regexp.MustCompile(`event_source_arn( +)= aws_kinesis_stream\.clicks\.arn`), "event_source_arn = aws_kinesis_stream_consumer.fast.arn"),
			"\nresource \"aws_kinesis_stream_consumer\" \"fast\" {\n  name = \"fast\"\n  stream_arn = aws_kinesis_stream.clicks.arn\n}\n"), "", ""},
		// What the export advises for a queue that gets only the messages that could not be delivered.
		"an error action": {func(main string) string {
			main = withoutResource(t, "aws_iot_topic_rule.gateway")(main)
			return swap(t, regexp.MustCompile(`resource "aws_iot_topic_rule" "gateway_late" \{\n`), "resource \"aws_iot_topic_rule\" \"gateway\" {\n"+errorAction)(main)
		}, "", ""},
		"an association with a part whose code is not read": {swap(t, regexp.MustCompile(`resource_arn( +)= aws_lb\.front\.arn`), "resource_arn = aws_cognito_user_pool.staff.arn"), "waf", association + ".front_wall"},
		"an association with another balancer":              {swap(t, regexp.MustCompile(`resource_arn( +)= aws_lb\.front\.arn`), "resource_arn = aws_lb.back.arn"), "waf", ""},
		"an association nobody can read":                    {swap(t, regexp.MustCompile(`resource_arn( +)= aws_lb\.front\.arn`), "resource_arn = local.front"), "waf", association + ".front_wall"},
	} {
		got := reingested(t, doc, awsRegistry(t), tc.edit)
		for _, id := range []string{"starts", "stores", "waf", "to-late", "to-failed"} {
			if has := slices.Contains(arrows(got), id); has == (id == tc.gone) {
				t.Errorf("%s: %s is there = %v", name, id, has)
			}
		}
		if unread(got) != tc.unread {
			t.Errorf("%s: said to be unread are %q, want %q", name, unread(got), tc.unread)
		}
	}
}

// A rule, what it sends to, and the queue for failed messages, in code that a person has changed since.
func TestChangedCode_MessagesThatFlowOnTheirOwn(t *testing.T) {
	const rule, target = "aws_cloudwatch_event_rule", "aws_cloudwatch_event_target"
	doc := drawing([]core.CanvasNode{bus("shop"), openQueue("jobs"), openQueue("failed"), openQueue("spare"), part("fn", "aws_lambda_function", "Fn"), dnsPart(), tablePart("store", "Store")},
		line("to-jobs", core.EdgeTypeReadsWrites, "shop", "jobs"), line("to-fn", core.EdgeTypeReadsWrites, "shop", "fn"),
		line("fails", core.EdgeTypeReadsWrites, "jobs", "failed"), line("stores", core.EdgeTypeReadsWrites, "fn", "store"))
	all := []string{"to-jobs", "to-fn", "fails", "stores"}
	both := func(edits ...func(string) string) func(string) string {
		return func(main string) string {
			for _, edit := range edits {
				main = edit(main)
			}
			return main
		}
	}
	const failedArn = `deadLetterTargetArn = aws_sqs_queue\.failed\.arn`
	const unreadPolicy = "jobs > aws_sqs_queue.jobs.redrive_policy"
	redrive := regexp.MustCompile(`(?s)  redrive_policy = jsonencode\(\{.*?\}\)\n`)
	for name, tc := range map[string]struct {
		edit   func(string) string
		gone   []string
		new    string // an arrow that the code says and the drawing did not
		stated string // a connection that is read from the code without an arrow
		unread string
	}{
		"nothing": {},
		"a rule and its target": {both(withoutResource(t, rule+".shop_jobs"), withoutResource(t, target+".shop_jobs"), withoutResource(t, "aws_sqs_queue_policy.jobs")),
			[]string{"to-jobs"}, "", "", ""},
		"a target for another queue": {swap(t, regexp.MustCompile(`arn( +)= aws_sqs_queue\.jobs\.arn\n\}`), "arn = aws_sqs_queue.spare.arn\n}"),
			[]string{"to-jobs"}, "", "shop > spare", ""},
		"other names": {both(swap(t, regexp.MustCompile(`resource "`+target+`" "shop_jobs"`), `resource "`+target+`" "mine"`), swap(t, regexp.MustCompile(`resource "`+target+`" "shop_fn"`), `resource "`+target+`" "too"`)),
			nil, "", "", ""},
		"a target that takes the bus from its rule": {swap(t, regexp.MustCompile(`event_bus_name = aws_cloudwatch_event_bus\.shop\.name\n  rule( +)= aws_cloudwatch_event_rule\.shop_jobs\.name`),
			"event_bus_name = aws_cloudwatch_event_rule.shop_jobs.event_bus_name\n  rule = aws_cloudwatch_event_rule.shop_jobs.name"), nil, "", "", ""},
		"no queue for failed messages":      {swap(t, redrive, ""), []string{"fails"}, "", "", ""},
		"another queue for failed messages": {swap(t, regexp.MustCompile(failedArn), "deadLetterTargetArn = aws_sqs_queue.spare.arn"), []string{"fails"}, "aws_sqs_queue.jobs->aws_sqs_queue.spare", "", ""},
		// Messages still go somewhere, and nobody can read where. That is not a queue without a policy.
		"the queue for failed messages in a local": {both(swap(t, regexp.MustCompile(failedArn), "deadLetterTargetArn = local.dlq"), func(main string) string {
			return main + "\nlocals {\n  dlq = aws_sqs_queue.failed.arn\n}\n"
		}), []string{"fails"}, "", unreadPolicy, ""},
		"the queue for failed messages in a variable": {swap(t, regexp.MustCompile(failedArn), "deadLetterTargetArn = var.dlq"), []string{"fails"}, "", unreadPolicy, ""},
		"the queue for failed messages by its ARN":    {swap(t, regexp.MustCompile(failedArn), `deadLetterTargetArn = "arn:aws:sqs:us-east-1:111122223333:failed"`), []string{"fails"}, "", unreadPolicy, ""},
		"a queue for failed messages that is not in the files": {swap(t, regexp.MustCompile(failedArn), "deadLetterTargetArn = aws_sqs_queue.elsewhere.arn"),
			[]string{"fails"}, "aws_sqs_queue.jobs->aws_sqs_queue.elsewhere", unreadPolicy, ""},
		"the whole policy in a variable": {swap(t, redrive, "  redrive_policy = var.p\n"), []string{"fails"}, "", unreadPolicy, ""},
		"a rule nobody drew": {func(main string) string {
			return main + "\nresource \"" + rule + "\" \"mine\" {\n  event_bus_name = aws_cloudwatch_event_bus.shop.name\n  event_pattern = jsonencode({ source = [\"orders\"] })\n}\n" +
				"\nresource \"" + target + "\" \"mine\" {\n  event_bus_name = aws_cloudwatch_event_bus.shop.name\n  rule = aws_cloudwatch_event_rule.mine.name\n  arn = aws_sqs_queue.spare.arn\n}\n"
		}, nil, "", "shop > spare", rule + ".mine"},
	} {
		got := reingested(t, doc, awsRegistry(t), tc.edit)
		for _, id := range all {
			if has := slices.Contains(arrows(got), id); has == slices.Contains(tc.gone, id) {
				t.Errorf("%s: %s is there = %v", name, id, has)
			}
		}
		if len(arrows(got)) != len(all)-len(tc.gone)+min(len(tc.new), 1) || tc.new != "" && !slices.Contains(arrows(got), tc.new) {
			t.Errorf("%s: the arrows are %v", name, arrows(got))
		}
		var stated []string
		for _, s := range got.StatedConnections {
			if !slices.ContainsFunc(got.IR.Edges, func(e core.Edge) bool { return e.From == s.From.Name && e.To == s.To.Name }) {
				stated = append(stated, s.From.Name+" > "+s.To.Name)
			}
		}
		if strings.Join(stated, " ") != tc.stated {
			t.Errorf("%s: read beside the arrows are %v, want %q", name, stated, tc.stated)
		}
		if unread(got) != tc.unread {
			t.Errorf("%s: said to be unread are %q, want %q", name, unread(got), tc.unread)
		}
	}
}

// "You can protect the following resource types: [...] Application Load Balancer" (AWS WAF Developer Guide, waf-chapter.html)
func TestChangedCode_AFirewallDoesNotCountForALoadBalancerThatCannotHaveOne(t *testing.T) {
	registry := awsRegistry(t)
	services, err := catalogue.Load()
	if err != nil {
		t.Fatal(err)
	}
	front := part("front", "aws_lb", "Front")
	front.Capability["internal"] = "false"
	doc := inTwoZones(drawing([]core.CanvasNode{front, of("wall", "aws_wafv2_web_acl", core.NodeTypeNetworkBoundary, nil), part("fn", "aws_lambda_function", "Fn"), tablePart("store", "Store")},
		line("waf", core.EdgeTypeDependsOn, "front", "wall"), line("to-fn", core.EdgeTypeRoutesTo, "front", "fn"), line("stores", core.EdgeTypeReadsWrites, "fn", "store")), "front")
	control := func(kind string) core.ComplianceControlResult {
		for i := range doc.Nodes {
			if doc.Nodes[i].ID == "front" {
				doc.Nodes[i].Sizing = map[string]string{"load_balancer_type": kind}
			}
		}
		res, err := ingest.IngestCanvas(doc, registry, 1)
		if err != nil || res.IR == nil {
			t.Fatalf("IngestCanvas = %+v, %v", res.Insufficient, err)
		}
		for _, c := range core.BuildPCIDSS4Catalog(res.IR, services, core.Workload{}) {
			if c.RequirementID == "6.4.2" && c.NodeID == "front" {
				return c
			}
		}
		t.Fatal("no answer about the load balancer")
		return core.ComplianceControlResult{}
	}
	if got := control("application"); got.Result.Status == core.ComplianceNotAssessable {
		t.Errorf("an Application Load Balancer: %+v", got.Result)
	}
	if got := control("network"); got.Result.Status != core.ComplianceNotAssessable {
		t.Errorf("a Network Load Balancer: %+v", got.Result)
	}
}

// The machines of a cluster are read for the cluster, and they are what costs money.
func TestChangedCode_TheMachinesOfAClusterAreNamedForTheCosts(t *testing.T) {
	apps := of("apps", "aws_eks_cluster", core.NodeTypeContainerWorkload, nil)
	apps.Sizing = map[string]string{"instance_type": "m7g.large", "count": "2"}
	doc := inTwoZones(drawing([]core.CanvasNode{apps, dnsPart(), tablePart("store", "Store")}, line("t", core.EdgeTypeReadsWrites, "apps", "store")), "apps")
	var named []string
	for _, r := range reingested(t, doc, awsRegistry(t), nil).NotPriced() {
		named = append(named, r.Kind+"."+r.Name)
	}
	if !slices.Contains(named, "aws_eks_node_group.apps") {
		t.Errorf("not priced are %v, without the machines", named)
	}
}
