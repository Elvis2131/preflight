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
	// Location sends its events only to the default bus, and the drawing has it send them to one of its own.
	if got, want := said(bundle, "aws_cloudwatch_event_bus.fleet"), "a rule on the default bus of the account that passes the events of Trackers and geofences (Location) on to this bus"; !strings.HasPrefix(got, want) {
		t.Errorf("the bus still needs %q, want %q", got, want)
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
		if strings.HasSuffix(file, "_test.go") || file == "default_bus.go" { // it names services, and writes none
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
	parts := []core.CanvasNode{lake, stream("clicks", nil), stream("orders", nil), bucketPart("raw"), bucketPart("spare"), of("search", "aws_opensearch_domain", core.NodeTypeManagedDatabase, nil), part("fn", "aws_lambda_function", "Fn"),
		of("versions", "aws_s3_bucket", core.NodeTypeObjectStore, map[string]string{"versioning": "true"})}
	for name, tc := range map[string]struct {
		arrows []core.CanvasEdge
		said   string
		has    string
	}{
		"nowhere":       {nil, "left out: nothing in the drawing says where it delivers to, and AWS makes none without that", ""},
		"two buckets":   {[]core.CanvasEdge{to("a", "lake", "raw"), to("b", "lake", "spare")}, "left out: the drawing has it deliver to Raw and Spare, and AWS lets it deliver to one", ""},
		"not a bucket":  {[]core.CanvasEdge{to("a", "lake", "search")}, "left out: Preflight can write a delivery to a bucket (S3), and not yet one to Search", ""},
		"no stream":     {[]core.CanvasEdge{to("a", "lake", "raw")}, "", "extended_s3_configuration { bucket_arn = aws_s3_bucket.raw.arn"},
		"one stream":    {[]core.CanvasEdge{to("a", "lake", "raw"), to("b", "clicks", "lake")}, "", "kinesis_source_configuration { kinesis_stream_arn = aws_kinesis_stream.clicks.arn"},
		"two streams":   {[]core.CanvasEdge{to("a", "lake", "raw"), to("b", "clicks", "lake"), to("c", "orders", "lake")}, "one stream to read. The drawing has it read Clicks and Orders, and it reads one", "extended_s3_configuration"},
		"changed first": {[]core.CanvasEdge{to("a", "lake", "raw"), to("b", "lake", "fn")}, "the step that hands its records to Fn before it delivers them", "extended_s3_configuration { bucket_arn = aws_s3_bucket.raw.arn"},
		"only changed":  {[]core.CanvasEdge{to("b", "lake", "fn")}, "left out: nothing in the drawing says where it delivers to, and AWS makes none without that", ""},
		"other writers": {[]core.CanvasEdge{to("a", "lake", "raw"), to("b", "clicks", "lake"), to("c", "fn", "lake")}, "one place its records come from. It reads Clicks, and then AWS lets nobody send to it. The drawing also has Fn do that. Have them write to Clicks instead", "kinesis_source_configuration"},
		"no such code":  {[]core.CanvasEdge{to("a", "lake", "versions")}, "left out: the drawing has it deliver to Versions, which is not in the code", ""},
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
		"aws_iot_topic_rule.gateway":      `sql = var.aws_iot_topic_rule_gateway_sql_kinesis_clicks sql_version = "2016-03-23" kinesis { stream_name = aws_kinesis_stream.clicks.name`,
		"aws_iot_topic_rule.gateway_late": `sql = var.aws_iot_topic_rule_gateway_sql_sqs_late sql_version = "2016-03-23" sqs { queue_url = aws_sqs_queue.late.url`,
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
		"blocks":        {drawing([]core.CanvasNode{acl("wall", map[string]string{"default_action": "block", "scope": "REGIONAL"})}), "something to protect. The drawing does not say what that is rules. The drawing does not say what it should let through, so it stops every request"},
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
		"too many nodes":  {with(nil, nil, map[string]string{"count": "9"}), "Its number of nodes, 9, is not in the code. A cache like this has from 1 to 6 nodes, one that is written to and up to 5 copies"},
	} {
		if got := said(bundleFor(t, inTwoZones(drawing([]core.CanvasNode{tc.node}), "fast")), "fast"); got != tc.said {
			t.Errorf("%s: %q, want %q", name, got, tc.said)
		}
	}

	if got := resource(bundleFor(t, drawing([]core.CanvasNode{with(nil, nil, map[string]string{"count": "9"})})), typ+".fast"); !strings.Contains(got, "num_cache_clusters = var."+typ+"_fast_num_cache_clusters") {
		t.Errorf("nobody is asked for the number of nodes: %s", got)
	}

	// Where it stands. A subnet that needs another region than the rest is not in the code.
	fast := with(nil, nil, map[string]string{"count": "1"})
	far, near := of("far", "aws_subnet", core.NodeTypeNetworkBoundary, nil), of("jobs", "aws_sqs_queue", core.NodeTypeQueueStream, nil)
	far.Sizing, near.Sizing = map[string]string{"region": "eu-west-1"}, map[string]string{"region": "us-east-1"}
	groups := []core.CanvasNode{fast, of("one", "aws_elasticache_subnet_group", core.NodeTypeNetworkBoundary, nil), of("two", "aws_elasticache_subnet_group", core.NodeTypeNetworkBoundary, nil)}
	for name, tc := range map[string]struct {
		doc  core.CanvasDocument
		said string
	}{
		"nowhere":     {drawing([]core.CanvasNode{fast}), "a subnet. The drawing has it in none, and AWS then uses the default subnet group of the account"},
		"two groups":  {drawing(groups, line("1", core.EdgeTypeContainedIn, "fast", "one"), line("2", core.EdgeTypeContainedIn, "fast", "two")), "left out: the drawing puts it in the subnet groups One and Two, and it can stand in only one"},
		"not written": {drawing([]core.CanvasNode{fast, far, near}, line("1", core.EdgeTypeContainedIn, "fast", "far")), "left out: the code does not have what it stands in: Far"},
	} {
		if got := said(bundleFor(t, tc.doc), "fast"); got != tc.said {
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
	const pods = "permissions for its pods, which use Store. The role of the cluster is for its control plane and does not give them any "
	const without = pods + "what its pods run on: a group of machines, Fargate or EKS Auto Mode. The drawing does not say which"
	for name, tc := range map[string]struct {
		doc   core.CanvasDocument
		said  string
		nodes bool
	}{
		"no subnet":   {doc(nil, nil), "left out: it stands in no subnet, and AWS asks for two when it makes a cluster", false},
		"one subnet":  {doc(nil, nil, "net_a"), "a second subnet, in another zone. The drawing puts it in Net_a, and AWS asks for two " + without, false},
		"no machine":  {doc(nil, nil, "net_a", "net_b"), without, false},
		"only tasks":  {doc(map[string]string{"count": "3", "task_cpu": "0.5"}, nil, "net_a", "net_b"), without + " Its size in the drawing (how many, 3; the vCPU, 0.5) is not in the code. What runs in a cluster, and with how much, is set up in Kubernetes", false},
		"no machines": {doc(map[string]string{"instance_type": "m7g.large", "count": "0"}, nil, "net_a", "net_b"), without + " Its size in the drawing (the machine m7g.large; how many, 0) is not in the code. What runs in a cluster, and with how much, is set up in Kubernetes", false},
		"no way in":   {doc(nil, map[string]string{"control_plane_public_access": "false"}, "net_a", "net_b"), "private access to its control plane. The drawing turns public access off and does not turn private access on, and AWS supports the first only with the second " + without, false},
		"machines":    {doc(map[string]string{"instance_type": "m7g.large", "count": "3"}, map[string]string{"control_plane_public_access": "false", "control_plane_private_access": "true", "secrets_envelope_encryption": "true"}, "net_a", "net_b"), strings.TrimSpace(pods), true},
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

// Two targets of a gateway can have the same name in the code, and a name in AWS IoT has room for 128 characters.
func TestGenerate_EachRuleOfAGatewayHasAName(t *testing.T) {
	long := strings.Repeat("a_very_long_name_", 5)
	doc := drawing([]core.CanvasNode{of("gateway", "aws_service:iot-core", core.NodeTypeExternalDependency, nil),
		of("aws_sqs_queue.alerts", "aws_sqs_queue", core.NodeTypeQueueStream, nil), of("aws_sns_topic.alerts", "aws_sns_topic", core.NodeTypeQueueStream, nil),
		of("aws_sqs_queue."+long+"1", "aws_sqs_queue", core.NodeTypeQueueStream, nil), of("aws_sqs_queue."+long+"2", "aws_sqs_queue", core.NodeTypeQueueStream, nil),
	},
		line("a", core.EdgeTypeReadsWrites, "gateway", "aws_sqs_queue.alerts"), line("b", core.EdgeTypeReadsWrites, "gateway", "aws_sns_topic.alerts"),
		line("c", core.EdgeTypeReadsWrites, "gateway", "aws_sqs_queue."+long+"1"), line("d", core.EdgeTypeReadsWrites, "gateway", "aws_sqs_queue."+long+"2"))
	b := bundleFor(t, doc)
	names := map[string]bool{}
	for _, m := range regexp.MustCompile(`"\$\{var\.aws_iot_topic_rule_gateway_name\}_(\w+)"`).FindAllStringSubmatch(string(b.Files["main.tf"]), -1) {
		names[m[1]] = true
		if len(m[1]) > 63 {
			t.Errorf("%s has %d characters, and with a first name of 64 and a line between them only 63 fit", m[1], len(m[1]))
		}
	}
	if len(names) != 3 || !names["sns_alerts"] {
		t.Errorf("the rules after the first one are %v, want three names", names)
	}
	validates(t, b)
}

// "When you configure a Kinesis data stream as the source of a Firehose stream, the Amazon Data Firehose PutRecord and
// PutRecordBatch operations are disabled."
func TestGenerate_NoRuleForADeliveryThatReadsAStream(t *testing.T) {
	doc := drawing([]core.CanvasNode{of("gateway", "aws_service:iot-core", core.NodeTypeExternalDependency, nil), stream("clicks", nil),
		of("lake", "aws_kinesis_firehose_delivery_stream", core.NodeTypeQueueStream, nil), bucketPart("raw"), dnsPart()},
		line("a", core.EdgeTypeReadsWrites, "gateway", "lake"), line("b", core.EdgeTypeReadsWrites, "lake", "raw"))
	if got := resource(bundleFor(t, doc), "aws_iot_topic_rule.gateway"); !strings.Contains(got, "firehose { delivery_stream_name = aws_kinesis_firehose_delivery_stream.lake.name") {
		t.Errorf("a delivery that reads no stream takes what a rule sends: %s", got)
	}
	doc.Edges = append(doc.Edges, line("c", core.EdgeTypeReadsWrites, "clicks", "lake"))
	b := bundleFor(t, doc)
	if got, want := said(b, "gateway"), "left out: the drawing has it send to Lake, which takes records only from Clicks. Draw the arrow to that stream"; got != want {
		t.Errorf("the gateway: %q, want %q", got, want)
	}
	if got := said(b, "lake"); !strings.Contains(got, "The drawing also has Gateway do that. Have them write to Clicks instead") {
		t.Errorf("the delivery: %q", got)
	}
	doc.Edges = append(doc.Edges, line("d", core.EdgeTypeReadsWrites, "gateway", "clicks"))
	if got := said(bundleFor(t, doc), "gateway"); strings.Contains(got, "Lake") {
		t.Errorf("the delivery says it already: %q", got)
	}
}

func TestGenerate_AWebFirewallAndTheArrowsToIt(t *testing.T) {
	const nothing = "something to protect. The drawing does not say what that is"
	wall := of("wall", "aws_wafv2_web_acl", core.NodeTypeNetworkBoundary, nil)
	parts := []core.CanvasNode{wall, part("front", "aws_lb", "Front"), of("staff", "aws_cognito_user_pool", core.NodeTypeIdentity, nil), part("fn", "aws_lambda_function", "Fn"), of("shop", "aws_cloudfront_distribution", core.NodeTypeDNS, nil)}
	why := func(e core.CanvasEdge, purpose core.ConnectionPurpose) core.CanvasEdge { e.Purpose = purpose; return e }
	for name, tc := range map[string]struct {
		arrow  core.CanvasEdge
		joined string
		said   string
	}{
		"the canvas proposes it":  {line("a", core.EdgeTypeRoutesTo, "front", "wall"), "front_wall", ""},
		"in front":                {line("a", core.EdgeTypeRoutesTo, "wall", "front"), "front_wall", ""},
		"reads and writes":        {line("a", core.EdgeTypeReadsWrites, "front", "wall"), "front_wall", ""},
		"for its requests":        {why(line("a", core.EdgeTypeRoutesTo, "wall", "front"), core.PurposeRequest), "front_wall", ""},
		"a user pool":             {line("a", core.EdgeTypeDependsOn, "staff", "wall"), "staff_wall", ""},
		"for something else":      {why(line("a", core.EdgeTypeRoutesTo, "wall", "front"), core.PurposeEvent), "", nothing},
		"the wall needs the rest": {line("a", core.EdgeTypeDependsOn, "wall", "front"), "", nothing},
		"no kind it protects":     {line("a", core.EdgeTypeRoutesTo, "wall", "fn"), "", "what joins it with Fn. Preflight can write that for a load balancer or a user pool that is in the code"},
		"not in the code":         {line("a", core.EdgeTypeDependsOn, "shop", "wall"), "", "what joins it with Shop. Preflight can write that for a load balancer or a user pool that is in the code"},
	} {
		b := bundleFor(t, drawing(parts, tc.arrow))
		if got := strings.Count(string(b.Files["main.tf"]), `"aws_wafv2_web_acl_association"`); got != min(1, len(tc.joined)) || tc.joined != "" && resource(b, "aws_wafv2_web_acl_association."+tc.joined) == "" {
			t.Errorf("%s: %d associations, want one at %q", name, got, tc.joined)
		}
		if got := said(b, "wall"); !strings.HasPrefix(got, tc.said) || tc.said == "" && !strings.HasPrefix(got, "rules. ") {
			t.Errorf("%s: %q, want %q first", name, got, tc.said)
		}
		if got := said(b, "front"); strings.Contains(got, "Wall") {
			t.Errorf("%s: a firewall is no target of a load balancer: %q", name, got)
		}
	}

	world := func(zone string) string {
		n := of("net", "aws_subnet", core.NodeTypeNetworkBoundary, nil)
		n.AvailabilityZone = zone
		return said(bundleFor(t, drawing([]core.CanvasNode{n, of("wall", "aws_wafv2_web_acl", core.NodeTypeNetworkBoundary, map[string]string{"scope": "CLOUDFRONT"})})), "wall")
	}
	if got := world("eu-west-1a"); !strings.HasPrefix(got, "the region us-east-1. AWS makes a web ACL with the scope CLOUDFRONT only there, and the drawing is in eu-west-1") {
		t.Errorf("another region: %q", got)
	}
	if got := world("us-east-1a"); strings.Contains(got, "region") {
		t.Errorf("the right region: %q", got)
	}
}

// "This name must be unique per region per account" A design without a VPC can be applied twice as well.
func TestGenerate_ALoadBalancerWithoutAVPCHasANameOfItsOwn(t *testing.T) {
	fn := part("fn", "aws_lambda_function", "Fn")
	doc := drawing([]core.CanvasNode{part("front", "aws_lb", "Front"), part("back", "aws_lb", "Back"), fn, part("vm", "aws_instance", "Server"), tablePart("store", "Store")},
		line("a", core.EdgeTypeRoutesTo, "front", "fn"), line("b", core.EdgeTypeRoutesTo, "back", "vm"), line("c", core.EdgeTypeReadsWrites, "fn", "store"))
	b := bundleFor(t, doc)
	main := string(b.Files["main.tf"])
	if got := strings.Count(main, `resource "terraform_data" "copy" {`); got != 1 {
		t.Errorf("%d numbers for this copy, want 1", got)
	}
	for _, address := range []string{"aws_lb.front", "aws_lb.back", "aws_lb_target_group.front", "aws_lb_target_group.back"} {
		if got := resource(b, address); !strings.Contains(got, "terraform_data.copy.id") {
			t.Errorf("%s has the same name in every copy: %s", address, got)
		}
	}
	if got := unread(reingested(t, doc, awsRegistry(t), nil)); got != "" {
		t.Errorf("Preflight does not know what it wrote: %s", got)
	}
	validates(t, b)
}

func TestGenerate_TheRoleOfAClusterIsNotTheRoleOfItsPods(t *testing.T) {
	doc := inTwoZones(drawing([]core.CanvasNode{part("apps", "aws_eks_cluster", "Apps"), part("role", "aws_iam_role", "Role"), tablePart("store", "Store")},
		line("a", core.EdgeTypeAuthenticatesVia, "apps", "role"), line("b", core.EdgeTypeReadsWrites, "apps", "store")), "apps")
	b := bundleFor(t, doc)
	const role = "permissions. The code says who may use this role, and not yet what they may do. Apps manages AWS resources for itself, which the AWS policy AmazonEKSClusterPolicy allows. " +
		"Do this before you apply, and make the cluster wait for it with depends_on, because AWS asks for these permissions first"
	if got := said(b, "role"); got != role {
		t.Errorf("the role: %q, want %q", got, role)
	}
	if got := said(b, "apps"); !strings.Contains(got, "permissions for its pods, which use Store.") {
		t.Errorf("the cluster: %q", got)
	}
}

func TestGenerate_AthenaAndTheBucketsItIsDrawnWith(t *testing.T) {
	doc := func(purpose core.ConnectionPurpose) core.CanvasDocument {
		e := line("a", core.EdgeTypeReadsWrites, "reports", "results")
		e.Purpose = purpose
		return drawing([]core.CanvasNode{of("reports", "aws_service:athena", core.NodeTypeExternalDependency, nil), bucketPart("results")}, e)
	}
	for purpose, want := range map[core.ConnectionPurpose]string{
		core.PurposeLogOrExport: "a place for the results of its queries. If that is Results, set it as the output location of the workgroup",
		core.PurposeRequest:     "a place for the results of its queries. The drawing does not say where they go",
	} {
		if got := said(bundleFor(t, doc(purpose)), "reports"); got != want {
			t.Errorf("%s: %q, want %q", purpose, got, want)
		}
	}
}

func forPurpose(e core.CanvasEdge, purpose core.ConnectionPurpose) core.CanvasEdge {
	e.Purpose = purpose
	return e
}

// A delivery works with more than the place it delivers to: "Amazon Data Firehose integrates with Amazon CloudWatch Logs so that you
// can view the specific error logs". (Amazon Data Firehose Developer Guide, monitoring-with-cloudwatch-logs.html)
func TestGenerate_WhatADeliveryUsesIsNotWhereItDelivers(t *testing.T) {
	const firehose = "aws_kinesis_firehose_delivery_stream"
	parts := []core.CanvasNode{of("lake", firehose, core.NodeTypeQueueStream, nil), bucketPart("raw"), bucketPart("spare"),
		of("logs", "aws_service:cloudwatch", core.NodeTypeExternalDependency, nil), of("key", "aws_kms_key", core.NodeTypeIdentity, nil)}
	to := func(target string, purpose core.ConnectionPurpose) core.CanvasEdge {
		return forPurpose(line("to-"+target, core.EdgeTypeReadsWrites, "lake", target), purpose)
	}
	for name, tc := range map[string]struct {
		arrows []core.CanvasEdge
		said   string
	}{
		"its error logs":           {[]core.CanvasEdge{to("raw", ""), to("logs", core.PurposeLogOrExport)}, "what the drawing has it use Logs for."},
		"error logs, unsaid":       {[]core.CanvasEdge{to("raw", ""), to("logs", "")}, "what the drawing has it use Logs for."},
		"a key":                    {[]core.CanvasEdge{to("raw", ""), to("key", core.PurposeRequest)}, "what the drawing has it use Key for."},
		"a bucket for logs":        {[]core.CanvasEdge{to("raw", ""), to("spare", core.PurposeLogOrExport)}, "what the drawing has it use Spare for."},
		"only a bucket for logs":   {[]core.CanvasEdge{to("raw", core.PurposeLogOrExport)}, ""},
		"two buckets for copies":   {[]core.CanvasEdge{to("raw", core.PurposeReplication), to("spare", core.PurposeReplication)}, "left out: the drawing has it deliver to Raw and Spare"},
		"two buckets for its logs": {[]core.CanvasEdge{to("raw", core.PurposeLogOrExport), to("spare", core.PurposeLogOrExport)}, "left out: the drawing has it deliver to Raw and Spare"},
	} {
		b := bundleFor(t, drawing(parts, tc.arrows...))
		if got := said(b, "lake"); !strings.HasPrefix(got, tc.said) || tc.said == "" && got != "" {
			t.Errorf("%s: %q, want %q first", name, got, tc.said)
		}
		if code := resource(b, firehose+".lake"); strings.HasPrefix(tc.said, "left out") != (code == "") || code != "" && !strings.Contains(code, "bucket_arn = aws_s3_bucket.raw.arn") {
			t.Errorf("%s: the code is %q", name, code)
		}
	}
}

// Both ends of these arrows are in the code, and AWS passes nothing on until somebody turns that on.
func TestGenerate_AnArrowThatNobodyTurnedOnIsNamed(t *testing.T) {
	parts := []core.CanvasNode{stream("clicks", nil), stream("orders", nil), tablePart("store", "Store"), queuePart("late", "Late"), bucketPart("raw"), part("fn", "aws_lambda_function", "Fn"),
		of("lake", "aws_kinesis_firehose_delivery_stream", core.NodeTypeQueueStream, nil), of("bus", "aws_cloudwatch_event_bus", core.NodeTypeQueueStream, nil), part("topic", "aws_sns_topic", "Topic"),
		of("staff", "aws_cognito_user_pool", core.NodeTypeIdentity, nil), of("wall", "aws_wafv2_web_acl", core.NodeTypeNetworkBoundary, nil),
		of("logs", "aws_service:cloudwatch", core.NodeTypeExternalDependency, nil), of("trail", "aws_service:cloudtrail", core.NodeTypeExternalDependency, nil)}
	for i := range parts {
		if parts[i].ID == "topic" {
			parts[i].Type = core.NodeTypeQueueStream
		}
	}
	to := func(from, target string) core.CanvasEdge {
		return line(from+"-"+target, core.EdgeTypeReadsWrites, from, target)
	}
	const (
		on           = "what passes its records on to "
		setUp        = ". AWS does that only after it is set up, and the code does not do that"
		subscription = "a subscription for whoever gets its messages. The drawing does not say who that is"
	)
	logs := forPurpose(to("wall", "raw"), core.PurposeLogOrExport)
	for name, tc := range map[string]struct {
		arrows []core.CanvasEdge
		from   string
		said   string
	}{
		"a table to a stream":          {[]core.CanvasEdge{to("store", "clicks")}, "store", on + "Clicks" + setUp},
		"a table to a queue":           {[]core.CanvasEdge{to("store", "late")}, "store", on + "Late" + setUp},
		"a table to a function too":    {[]core.CanvasEdge{to("store", "clicks"), forPurpose(to("store", "fn"), core.PurposeEvent)}, "store", "or both. It also needs " + on + "Clicks" + setUp},
		"a stream to a bucket":         {[]core.CanvasEdge{to("clicks", "raw")}, "clicks", on + "Raw" + setUp},
		"a stream to a queue and more": {[]core.CanvasEdge{to("clicks", "bus"), to("clicks", "late"), to("clicks", "topic")}, "clicks", on + "Bus, Late and Topic" + setUp},
		"a stream to its delivery":     {[]core.CanvasEdge{to("clicks", "lake"), to("lake", "raw")}, "clicks", ""},
		"a stream to a function":       {[]core.CanvasEdge{to("clicks", "fn")}, "clicks", ""},
		"a user pool to a function":    {[]core.CanvasEdge{to("staff", "fn")}, "staff", "the drawing does not describe one. It also needs a trigger that starts Fn. The drawing does not say at which moment of a sign-in"},
		"the logs of a firewall":       {[]core.CanvasEdge{logs}, "wall", "so it lets every request through. It also needs its logging turned on, to Raw. The code does not do that"},
		"its logs, unsaid":             {[]core.CanvasEdge{to("wall", "raw")}, "wall", "its logging turned on, to Raw."},
		"a topic and its logs":         {[]core.CanvasEdge{forPurpose(to("topic", "logs"), core.PurposeLogOrExport)}, "topic", subscription + ". It also needs what the drawing has it use Logs for. That is a setting of the topic, and not a subscription"},
		"a topic, a queue and logs":    {[]core.CanvasEdge{to("topic", "late"), to("topic", "logs"), to("topic", "trail")}, "topic", "a subscription for Late, and the permission that lets it send there. It also needs what the drawing has it use Logs and Trail for."},
		"a topic for an archive":       {[]core.CanvasEdge{forPurpose(to("topic", "lake"), core.PurposeLogOrExport), to("lake", "raw")}, "topic", "a subscription for Lake, and"},
	} {
		b := bundleFor(t, drawing(parts, tc.arrows...))
		got := said(b, tc.from)
		if !strings.Contains(got, tc.said) || tc.said == "" && got != "" {
			t.Errorf("%s: %q, want %q in it", name, got, tc.said)
		}
		if strings.Contains(got, "joins it with Raw") || strings.Contains(got, "for Logs, and the permission") {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestGenerate_EachDeliveryIsNamedWithItsOwnStream(t *testing.T) {
	delivery := func(id string) core.CanvasNode {
		return of(id, "aws_kinesis_firehose_delivery_stream", core.NodeTypeQueueStream, nil)
	}
	parts := []core.CanvasNode{of("gateway", "aws_service:iot-core", core.NodeTypeExternalDependency, nil), stream("clicks", nil), stream("orders", nil),
		delivery("lake"), delivery("second"), bucketPart("raw"), tablePart("store", "Store")}
	to := func(from, target string) core.CanvasEdge {
		return line(from+"-"+target, core.EdgeTypeReadsWrites, from, target)
	}
	arrows := []core.CanvasEdge{to("gateway", "lake"), to("clicks", "lake"), to("lake", "raw"), to("orders", "second"), to("second", "raw")}
	const one = "left out: the drawing has it send to Lake, which takes records only from Clicks"
	if got, want := said(bundleFor(t, drawing(parts, append(arrows, to("gateway", "store"))...)), "gateway"), one+". Draw the arrow to that stream"; got != want {
		t.Errorf("with a table: %q, want %q", got, want)
	}
	if got, want := said(bundleFor(t, drawing(parts, append(arrows, to("gateway", "second"))...)), "gateway"), one+", and to Second, which takes records only from Orders. Draw each of these arrows to the stream instead"; got != want {
		t.Errorf("with two: %q, want %q", got, want)
	}
}

// Two IDs of the form a template or a design file gives. The canvas makes none like these.
func TestGenerate_TwoClustersWithNamesThatRunTogether(t *testing.T) {
	cluster := func(id string) core.CanvasNode {
		n := of(id, "aws_eks_cluster", core.NodeTypeContainerWorkload, nil)
		n.Sizing = map[string]string{"instance_type": "m7g.large", "count": "2"}
		return n
	}
	b := bundleFor(t, inTwoZones(drawing([]core.CanvasNode{cluster("app"), cluster("app_node")}), "app", "app_node"))
	for _, address := range []string{"aws_eks_node_group.app", "aws_eks_node_group.app_node"} {
		if resource(b, address) == "" {
			t.Errorf("%s is not in the code", address)
		}
	}
	validates(t, b)
}

// A type can stand among the settings of the service as well as among its sizes.
func TestGenerate_NoWebFirewallForANetworkLoadBalancer(t *testing.T) {
	for name, state := range map[string]func(*core.CanvasNode){
		"a size":    func(n *core.CanvasNode) { n.Sizing = map[string]string{"load_balancer_type": "network"} },
		"a setting": func(n *core.CanvasNode) { n.ServiceSettings = map[string]string{"load_balancer_type": "network"} },
	} {
		front := part("front", "aws_lb", "Front")
		state(&front)
		b := bundleFor(t, inTwoZones(drawing([]core.CanvasNode{front, of("wall", "aws_wafv2_web_acl", core.NodeTypeNetworkBoundary, nil)}, line("waf", core.EdgeTypeDependsOn, "front", "wall")), "front"))
		if resource(b, "aws_wafv2_web_acl_association.front_wall") != "" || !strings.HasPrefix(said(b, "wall"), "an Application Load Balancer to protect. Front is one of the type network") {
			t.Errorf("as %s: %q", name, said(b, "wall"))
		}
	}
}

func TestGenerate_ASizeIsWrittenWithoutTheSpacesAroundIt(t *testing.T) {
	fast := of("fast", "aws_elasticache_replication_group", core.NodeTypeCache, nil)
	fast.Sizing = map[string]string{"cache_node_type": "cache.r6g.large ", "count": " 2 "}
	doc := inTwoZones(drawing([]core.CanvasNode{fast, dnsPart(), tablePart("store", "Store")}, line("a", core.EdgeTypeReadsWrites, "fast", "store")), "fast")
	got := resource(bundleFor(t, doc), "aws_elasticache_replication_group.fast")
	for _, want := range []string{`node_type = "cache.r6g.large"`, "num_cache_clusters = 2"} {
		if !strings.Contains(strings.ReplaceAll(got, `"2"`, "2"), want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	sameAnswers(t, doc, awsRegistry(t))
	if doc.Nodes[0].Sizing["count"] != " 2 " {
		t.Error("the drawing itself was changed")
	}
}
