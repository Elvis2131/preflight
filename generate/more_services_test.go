package generate_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/generate"
	"preflight/golden/templates"
)

// The services this file is about are most of the fleet sample. What is not there has a reason (ADR-008).
func TestGenerate_TheFleetSampleIsWrittenButForWhatHasNoCode(t *testing.T) {
	bundle := bundleFor(t, template(t, "fleet-tracking"))
	var left []string
	for _, u := range bundle.Unsupported {
		left = append(left, u.NodeID)
	}
	if got, want := strings.Join(left, " "), "aws_service:iot-greengrass.vehicles aws_service:location-service.geofences"; got != want {
		t.Errorf("left out: %s\nwant: %s", got, want)
	}
}

// Every type the generator can write has a local address. One without would be called at its real address, while all the
// rest of the design goes to Floci.
func TestGenerate_EveryTypeHasALocalAddress(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var seen int
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, typ := range regexp.MustCompile(`"aws_[a-z0-9_]+"`).FindAllString(string(src), -1) {
			seen++
			if typ = strings.Trim(typ, `"`); generate.EndpointOf(typ) == "" {
				t.Errorf("%s: %s has no entry in endpointKeys", file, typ)
			}
		}
	}
	if seen < 50 {
		t.Errorf("only %d types found: this test no longer sees what is written", seen)
	}
	providers := string(bundleFor(t, template(t, "fleet-tracking")).Files["providers.tf"])
	for _, key := range []string{"iot", "kinesisanalyticsv2", "events"} {
		if !strings.Contains(providers, "\n      "+key+" ") {
			t.Errorf("%s has no local address:\n%s", key, providers)
		}
	}
}

// The provider takes the code, and Preflight says the same of it as of the drawing.
func TestGenerate_TheFleetSampleReadsBackTheSame(t *testing.T) {
	registry := awsRegistry(t)
	doc := template(t, "fleet-tracking")
	bundle := bundleFor(t, doc)
	left := map[string]bool{}
	for _, u := range bundle.Unsupported {
		left[u.NodeID] = true
	}
	doc = without(doc, left)                                                                          // a part that has no code cannot be read back
	slices.SortFunc(doc.Nodes, func(a, b core.CanvasNode) int { return strings.Compare(a.ID, b.ID) }) // the order of the code
	sameAnswers(t, doc, registry)
	validates(t, bundleFor(t, doc))
}

func template(t *testing.T, id string) core.CanvasDocument {
	t.Helper()
	tpl, err := templates.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	return tpl.Canvas
}

// without is the design without some of its parts and their arrows.
func without(doc core.CanvasDocument, ids map[string]bool) core.CanvasDocument {
	out := doc
	out.Nodes, out.Edges = nil, nil
	for _, n := range doc.Nodes {
		if !ids[n.ID] {
			out.Nodes = append(out.Nodes, n)
		}
	}
	for _, e := range doc.Edges {
		if !ids[e.From] && !ids[e.To] {
			out.Edges = append(out.Edges, e)
		}
	}
	return out
}

// validates has the real provider read the code.
func validates(t *testing.T, b generate.Bundle) {
	t.Helper()
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not on PATH")
	}
	plugins, dir := pluginDir(t), t.TempDir()
	if err := b.WriteDir(dir); err != nil {
		t.Fatal(err)
	}
	terraform(t, dir, "init", "-backend=false", "-input=false", "-plugin-dir="+plugins)
	terraform(t, dir, "validate", "-no-color")
}

// of is one part with its kind, and what the drawing states about it.
func of(id, service string, kind core.NodeType, capability map[string]string) core.CanvasNode {
	return core.CanvasNode{ID: id, Type: kind, Label: strings.ToUpper(id[:1]) + id[1:], ServiceID: service, Capability: capability}
}

func stream(id string, capability map[string]string) core.CanvasNode {
	return of(id, "aws_kinesis_stream", core.NodeTypeQueueStream, capability)
}

func bucketPart(id string) core.CanvasNode {
	return of(id, "aws_s3_bucket", core.NodeTypeObjectStore, nil)
}

func drawing(parts []core.CanvasNode, arrows ...core.CanvasEdge) core.CanvasDocument {
	return core.CanvasDocument{Nodes: parts, Edges: arrows}
}

// inTwoZones puts parts of a drawing in two subnets of one VPC.
func inTwoZones(doc core.CanvasDocument, ids ...string) core.CanvasDocument {
	doc.Nodes = append(slices.Clone(doc.Nodes), of("vpc", "aws_vpc", core.NodeTypeNetworkBoundary, nil))
	doc.Edges = slices.Clone(doc.Edges)
	for i, zone := range []string{"a", "b"} {
		n := of("net_"+zone, "aws_subnet", core.NodeTypeNetworkBoundary, nil)
		n.CIDRBlock, n.AvailabilityZone = []string{"10.0.1.0/24", "10.0.2.0/24"}[i], "eu-west-1"+zone
		doc.Nodes = append(doc.Nodes, n)
		doc.Edges = append(doc.Edges, line("of_"+zone, core.EdgeTypeContainedIn, n.ID, "vpc"))
		for _, id := range ids {
			doc.Edges = append(doc.Edges, line(id+"_in_"+zone, core.EdgeTypeContainedIn, id, n.ID))
		}
	}
	return doc
}

// said is what the export says about one part, and "left out: " before the reason when the code does not have it.
func said(b generate.Bundle, id string) string {
	if why, ok := reasons(b.Unsupported)[id]; ok {
		return "left out: " + why
	}
	return reasons(b.Incomplete)[id]
}

func TestGenerate_AStreamStartsItsFunctionAndKeepsItsEncryption(t *testing.T) {
	doc := func(encryption map[string]string) core.CanvasDocument {
		return drawing([]core.CanvasNode{stream("clicks", encryption), part("fn", "aws_lambda_function", "Reader"), dnsPart(), tablePart("store", "Store")},
			line("a", core.EdgeTypeReadsWrites, "clicks", "fn"), line("b", core.EdgeTypeReadsWrites, "fn", "store"))
	}
	on := bundleFor(t, doc(map[string]string{"server_side_encryption": "true"}))
	for _, want := range []string{`encryption_type = "KMS"`, `kms_key_id = "alias/aws/kinesis"`, `stream_mode = var.aws_kinesis_stream_clicks_stream_mode_details_stream_mode`} {
		if got := resource(on, "aws_kinesis_stream.clicks"); !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	if got := resource(on, "aws_lambda_event_source_mapping.clicks_fn"); !strings.Contains(got, "starting_position = var.aws_kinesis_stream_clicks_starting_position") {
		t.Errorf("the trigger has no place to start: %s", got)
	}
	if got := resource(bundleFor(t, doc(nil)), "aws_kinesis_stream.clicks"); strings.Contains(got, "encryption_type") {
		t.Errorf("the drawing says nothing about encryption, and the code does: %s", got)
	}
	for _, stated := range []map[string]string{nil, {"server_side_encryption": "true"}, {"server_side_encryption": "false"}} {
		sameAnswers(t, doc(stated), awsRegistry(t))
	}
}

// The arguments of a stream are not read, so what the drawing said about it counts only while the code still says it.
func TestGenerate_AStatementAboutAStreamGoesWhenItsCodeChanges(t *testing.T) {
	doc := drawing([]core.CanvasNode{stream("clicks", map[string]string{"server_side_encryption": "true", "design_retention": "a week"}), dnsPart(), tablePart("store", "Store")})
	stated := func(edit func(string) string) (encrypted, retention any) {
		for _, n := range reingest(t, doc, awsRegistry(t), edit).Nodes {
			if n.ID == "clicks" {
				return n.RawAttributes["server_side_encryption"], n.RawAttributes["design_retention"]
			}
		}
		t.Fatal("the stream is not read back")
		return nil, nil
	}
	if encrypted, _ := stated(nil); encrypted != "true" {
		t.Errorf("encrypted = %v, want true", encrypted)
	}
	for name, edit := range map[string]func(string) string{
		"another value": func(main string) string { return strings.Replace(main, `"KMS"`, `"NONE"`, 1) },
		"no value":      func(main string) string { return strings.Replace(main, `encryption_type = "KMS"`, "", 1) },
		"a variable":    func(main string) string { return strings.Replace(main, `"KMS"`, `var.kind`, 1) },
	} {
		encrypted, retention := stated(edit)
		if encrypted != nil || retention != "a week" {
			t.Errorf("%s: encrypted = %v, retention = %v, want nothing and a week", name, encrypted, retention)
		}
	}
}

func TestGenerate_ADeliveryNeedsOneBucket(t *testing.T) {
	const firehose = "aws_kinesis_firehose_delivery_stream"
	lake := of("lake", firehose, core.NodeTypeQueueStream, nil)
	to := func(id, from, target string) core.CanvasEdge { return line(id, core.EdgeTypeReadsWrites, from, target) }
	parts := []core.CanvasNode{lake, stream("clicks", nil), stream("orders", nil), bucketPart("raw"), bucketPart("spare"), of("search", "aws_opensearch_domain", core.NodeTypeManagedDatabase, nil)}
	for name, tc := range map[string]struct {
		arrows []core.CanvasEdge
		said   string
		has    string
	}{
		"nowhere":      {nil, "left out: nothing in the drawing says where it delivers to, and AWS makes none without that", ""},
		"two buckets":  {[]core.CanvasEdge{to("a", "lake", "raw"), to("b", "lake", "spare")}, "left out: the drawing has it deliver to Raw and Spare, and AWS lets it deliver to one", ""},
		"not a bucket": {[]core.CanvasEdge{to("a", "lake", "search")}, "left out: Preflight can write a delivery to a bucket (S3), and not yet one to Search", ""},
		"no stream":    {[]core.CanvasEdge{to("a", "lake", "raw")}, "", "extended_s3_configuration { bucket_arn = aws_s3_bucket.raw.arn"},
		"one stream":   {[]core.CanvasEdge{to("a", "lake", "raw"), to("b", "clicks", "lake")}, "", "kinesis_source_configuration { kinesis_stream_arn = aws_kinesis_stream.clicks.arn"},
		"two streams":  {[]core.CanvasEdge{to("a", "lake", "raw"), to("b", "clicks", "lake"), to("c", "orders", "lake")}, "one stream to read. The drawing has it read Clicks and Orders, and it reads one", "extended_s3_configuration"},
	} {
		b := bundleFor(t, drawing(parts, tc.arrows...))
		if got := said(b, "lake"); got != tc.said {
			t.Errorf("%s: %q, want %q", name, got, tc.said)
		}
		if got := resource(b, firehose+".lake"); !strings.Contains(got, tc.has) || (tc.has == "") != (got == "") {
			t.Errorf("%s: the code is %q, want %q in it", name, got, tc.has)
		}
	}
}

func TestGenerate_AGatewayForDevicesIsItsRules(t *testing.T) {
	gateway := of("gateway", "aws_service:iot-core", core.NodeTypeExternalDependency, nil)
	parts := []core.CanvasNode{gateway, stream("clicks", nil), queuePart("late", "Late"), of("things", "aws_service:iot-greengrass", core.NodeTypeExternalDependency, nil),
		of("lake", "aws_kinesis_firehose_delivery_stream", core.NodeTypeQueueStream, nil), tablePart("store", "Store"), dnsPart()}
	to := func(id, target string) core.CanvasEdge { return line(id, core.EdgeTypeReadsWrites, "gateway", target) }

	// Nothing a rule can go to: the delivery has no bucket, so it is not in the code.
	none := bundleFor(t, drawing(parts, to("a", "things"), to("b", "lake")))
	if got := said(none, "gateway"); !strings.HasPrefix(got, "left out: AWS IoT Core is there in every account") {
		t.Errorf("without a target: %q", got)
	}

	doc := drawing(parts, to("a", "things"), to("b", "clicks"), to("c", "late"), to("d", "store"))
	b := bundleFor(t, doc)
	for address, want := range map[string]string{
		"aws_iot_topic_rule.gateway":      `sql = var.aws_iot_topic_rule_gateway_sql_clicks sql_version = "2016-03-23" kinesis { stream_name = aws_kinesis_stream.clicks.name`,
		"aws_iot_topic_rule.gateway_late": `sql = var.aws_iot_topic_rule_gateway_sql_late sql_version = "2016-03-23" sqs { queue_url = aws_sqs_queue.late.url`,
	} {
		if got := resource(b, address); !strings.Contains(got, want) {
			t.Errorf("%s is %q, want %q in it", address, got, want)
		}
	}
	got := said(b, "gateway")
	for _, want := range []string{"the devices that may connect", "passes messages on to Store.", "one for each arrow, to Clicks and Late."} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if strings.Contains(got, "Things") {
		t.Errorf("a device asks for its messages itself, and needs no rule: %q", got)
	}
	sameAnswers(t, without(doc, map[string]bool{"things": true, "lake": true}), awsRegistry(t))
	validates(t, b)
}

func TestGenerate_AWebFirewallStandsBeforeItsLoadBalancer(t *testing.T) {
	const association = "aws_wafv2_web_acl_association"
	acl := func(id string, capability map[string]string) core.CanvasNode {
		return of(id, "aws_wafv2_web_acl", core.NodeTypeNetworkBoundary, capability)
	}
	front, network := part("front", "aws_lb", "Front"), part("tcp", "aws_lb", "Tcp")
	network.Sizing = map[string]string{"load_balancer_type": "network"}
	protects := func(id, lb, acl string) core.CanvasEdge { return line(id, core.EdgeTypeDependsOn, lb, acl) }

	b := bundleFor(t, drawing([]core.CanvasNode{front, acl("wall", nil)}, protects("a", "front", "wall")))
	if got := resource(b, "aws_wafv2_web_acl.wall"); !strings.Contains(got, `scope = "REGIONAL"`) || !strings.Contains(got, "default_action { allow { }") {
		t.Errorf("the web ACL is %q", got)
	}
	if got := resource(b, association+".front_wall"); got != "resource_arn = aws_lb.front.arn web_acl_arn = aws_wafv2_web_acl.wall.arn" {
		t.Errorf("the association is %q", got)
	}
	if got := said(b, "wall"); got != "rules. The drawing does not say what it should stop, so it lets every request through" {
		t.Errorf("it still needs %q", got)
	}
	validates(t, b)

	for name, tc := range map[string]struct {
		doc  core.CanvasDocument
		said string
	}{
		"blocks":        {drawing([]core.CanvasNode{acl("wall", map[string]string{"default_action": "block", "scope": "REGIONAL"})}), "rules. The drawing does not say what it should let through, so it stops every request"},
		"network":       {drawing([]core.CanvasNode{network, acl("wall", nil)}, protects("a", "tcp", "wall")), "an Application Load Balancer to protect. Tcp is one of the type network, and AWS WAF does not work with those"},
		"another scope": {drawing([]core.CanvasNode{front, acl("wall", map[string]string{"scope": "CLOUDFRONT"})}, protects("a", "front", "wall")), "the scope REGIONAL. The drawing has it protect Front, and gives it the scope CLOUDFRONT"},
		"two of them":   {drawing([]core.CanvasNode{front, acl("wall", nil), acl("second", nil)}, protects("a", "front", "wall"), protects("b", "front", "second")), "one web firewall for Front. The drawing gives it Wall and Second, and AWS lets it have one"},
	} {
		b := bundleFor(t, tc.doc)
		if got := said(b, "wall"); !strings.HasPrefix(got, tc.said) {
			t.Errorf("%s: %q, want %q", name, got, tc.said)
		}
		if name != "blocks" && strings.Contains(string(b.Files["main.tf"]), association) {
			t.Errorf("%s: the firewall is joined to the load balancer", name)
		}
	}
	for _, capability := range []map[string]string{nil, {"scope": "REGIONAL"}, {"default_action": "allow"}, {"default_action": "block"}} {
		sameAnswers(t, inTwoZones(drawing([]core.CanvasNode{dnsPart(), front, acl("wall", capability), part("fn", "aws_lambda_function", "Reader"), tablePart("store", "Store")}, protects("a", "front", "wall"), line("b", core.EdgeTypeRoutesTo, "front", "fn")), "front"), awsRegistry(t))
	}
}

func TestGenerate_ACacheIsWrittenOnlyAsAWSMakesOne(t *testing.T) {
	const typ = "aws_elasticache_replication_group"
	with := func(capability, settings, sizing map[string]string) core.CanvasNode {
		n := of("fast", typ, core.NodeTypeCache, capability)
		n.ServiceSettings, n.Sizing = settings, sizing
		return n
	}
	for name, tc := range map[string]struct {
		node core.CanvasNode
		said string
	}{
		"serverless":      {with(nil, map[string]string{"deployment": "serverless"}, nil), "left out: it is drawn as a serverless cache, and Preflight can write only one with nodes yet"},
		"memcached":       {with(nil, map[string]string{"engine": "memcached"}, nil), "left out: it is drawn with Memcached, and Preflight can write only a cache with Valkey or Redis OSS yet"},
		"zones alone":     {with(map[string]string{"multi_az_enabled": "true"}, nil, nil), "left out: it is drawn with copies in several zones (Multi-AZ) and without automatic failover, and AWS makes none like that"},
		"nothing to take": {with(map[string]string{"automatic_failover_enabled": "true"}, nil, map[string]string{"count": "1"}), "left out: it is drawn with automatic failover and one node, and AWS asks for a second node that can take over"},
		"as it should be": {with(map[string]string{"automatic_failover_enabled": "true", "multi_az_enabled": "true"}, map[string]string{"engine": "valkey"}, map[string]string{"count": "2", "cache_node_type": "cache.r6g.large"}), ""},
	} {
		if got := said(bundleFor(t, drawing([]core.CanvasNode{tc.node})), "fast"); got != tc.said {
			t.Errorf("%s: %q, want %q", name, got, tc.said)
		}
	}

	doc := inTwoZones(drawing([]core.CanvasNode{of("group", "aws_security_group", core.NodeTypeNetworkBoundary, nil), dnsPart(), part("fn", "aws_lambda_function", "Reader"),
		with(map[string]string{"automatic_failover_enabled": "true", "multi_az_enabled": "true", "transit_encryption_enabled": "true"}, map[string]string{"engine": "valkey"}, map[string]string{"count": "3", "cache_node_type": "cache.r6g.large"})},
		line("1", core.EdgeTypeDependsOn, "fast", "group"), line("2", core.EdgeTypeContainedIn, "group", "vpc"), line("3", core.EdgeTypeReadsWrites, "fn", "fast")), "fast")
	bundle := bundleFor(t, doc)
	got := resource(bundle, typ+".fast")
	for _, want := range []string{`engine = "valkey"`, `node_type = "cache.r6g.large"`, "num_cache_clusters = 3", "subnet_group_name = aws_elasticache_subnet_group.fast_subnets.name", "security_group_ids = [aws_security_group.group.id]"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	sameAnswers(t, doc, awsRegistry(t))
	validates(t, bundle)
}

func TestGenerate_AClusterHasItsNodesOnlyWhenTheDrawingSaysWhich(t *testing.T) {
	doc := func(sizing, capability map[string]string, in ...string) core.CanvasDocument {
		cluster := of("apps", "aws_eks_cluster", core.NodeTypeContainerWorkload, capability)
		cluster.Sizing = sizing
		d := inTwoZones(drawing([]core.CanvasNode{cluster, dnsPart(), tablePart("store", "Store")}, line("t", core.EdgeTypeReadsWrites, "apps", "store")))
		for _, id := range in {
			d.Edges = append(d.Edges, line("in_"+id, core.EdgeTypeContainedIn, "apps", id))
		}
		return d
	}
	const without = "what its pods run on: a group of machines, Fargate or EKS Auto Mode. The drawing does not say which"
	for name, tc := range map[string]struct {
		doc   core.CanvasDocument
		said  string
		nodes bool
	}{
		"no subnet":  {doc(nil, nil), "left out: it stands in no subnet, and AWS asks for two when it makes a cluster", false},
		"one subnet": {doc(nil, nil, "net_a"), "a second subnet, in another zone. The drawing puts it in Net_a, and AWS asks for two " + without, false},
		"no machine": {doc(nil, nil, "net_a", "net_b"), without, false},
		"only tasks": {doc(map[string]string{"count": "3", "task_cpu": "0.5"}, nil, "net_a", "net_b"), without + " Its size in the drawing (how many, 3; the vCPU, 0.5) is not in the code. What runs in a cluster, and with how much, is set up in Kubernetes", false},
		"machines":   {doc(map[string]string{"instance_type": "m7g.large", "count": "3"}, map[string]string{"control_plane_public_access": "false", "secrets_envelope_encryption": "true"}, "net_a", "net_b"), "", true},
	} {
		b := bundleFor(t, tc.doc)
		if got := said(b, "apps"); got != tc.said {
			t.Errorf("%s: %q, want %q", name, got, tc.said)
		}
		if got := resource(b, "aws_eks_node_group.apps"); (got != "") != tc.nodes {
			t.Errorf("%s: the node group is %q", name, got)
		} else if tc.nodes && !strings.Contains(got, "ami_type = var.aws_eks_cluster_apps_ami_type") {
			t.Errorf("nobody is asked for the image of the machines: %s", got)
		}
		if strings.HasPrefix(tc.said, "left out") {
			continue
		}
		if got := resource(b, "aws_eks_cluster.apps"); strings.Count(got, "vpc_config {") != 1 {
			t.Errorf("%s: not one vpc_config in %s", name, got)
		}
		sameAnswers(t, tc.doc, awsRegistry(t))
		if tc.nodes {
			validates(t, b)
		}
	}
}

// What only has a name in the code says what it does not do yet.
func TestGenerate_AServiceWithOnlyANameSaysWhatIsMissing(t *testing.T) {
	doc := drawing([]core.CanvasNode{
		of("alerts", "aws_sns_topic", core.NodeTypeQueueStream, nil), of("quiet", "aws_sns_topic", core.NodeTypeQueueStream, nil), queuePart("jobs", "Jobs"),
		of("bus", "aws_cloudwatch_event_bus", core.NodeTypeQueueStream, nil), of("idle", "aws_cloudwatch_event_bus", core.NodeTypeQueueStream, nil),
		of("password", "aws_secretsmanager_secret", core.NodeTypeIdentity, nil), of("staff", "aws_cognito_user_pool", core.NodeTypeIdentity, nil), of("people", "aws_cognito_user_pool", core.NodeTypeIdentity, nil),
		part("front", "aws_lb", "Front"), of("reports", "aws_service:athena", core.NodeTypeExternalDependency, nil), of("trips", "aws_kinesisanalyticsv2_application", core.NodeTypeCompute, nil), tablePart("store", "Store"), dnsPart(),
	}, line("a", core.EdgeTypeReadsWrites, "alerts", "jobs"), line("b", core.EdgeTypeReadsWrites, "bus", "jobs"), line("c", core.EdgeTypeReadsWrites, "front", "staff"))
	doc = inTwoZones(doc, "front")
	b := bundleFor(t, doc)
	for id, want := range map[string]string{
		"alerts":   "a subscription for Jobs, and the permission that lets it send there",
		"quiet":    "a subscription for whoever gets its messages. The drawing does not say who that is",
		"bus":      "a rule for the events that go to Jobs. The drawing does not say which events those are",
		"idle":     "a rule that sends its events on. The drawing has no arrow out of it",
		"password": "its value. Set it in AWS after you deploy, so that it stands in no file",
		"staff":    "an app client with a secret, a domain for its sign-in page, and a step in the listener of Front that sends people there. The drawing does not describe them",
		"people":   "an app client. That is what an app signs people in through, and the drawing does not describe one",
		"reports":  "a place for the results of its queries. The drawing does not say where they go",
		"trips":    "its program. The drawing does not have the code that it runs, so AWS makes it and does not start it",
	} {
		if got := said(b, id); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
	sameAnswers(t, doc, awsRegistry(t))
	validates(t, b)
}

// dnsPart is a way in, without which a design is too small to say anything about.
func dnsPart() core.CanvasNode { return of("name", "aws_route53_record", core.NodeTypeDNS, nil) }
