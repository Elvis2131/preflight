// Package generate turns a canvas design into an OpenTofu/Terraform bundle (PC-164,
// ADR-008): the same bundle applies to Floci locally (ADR-007), is exported to the
// user, and later deploys to the sandbox.
//
// Generation is a pure function of the canvas document and the provider registry: the
// same design always produces byte-identical files (NFR-1). Resources are emitted only
// for services this package has an emitter for; everything else is reported against its
// canvas node in Bundle.Unsupported, never silently dropped.
//
// Everything Terraform can say is said as real resource arguments (ADR-008 §1). Edge
// types, design_* intent and canvas node identity go into one generated
// locals { preflight = ... } value in preflight.tf (ADR-008 §2–3), which HCL ingest
// reads back (ingest/annotations.go). Arguments a resource needs to apply but the design
// does not state are input variables with no default (ADR-008 §5), never literals.
package generate

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers"
)

// Unsupported is one canvas node the generator could not emit, and why. Every edge
// touching it is left out of the bundle too and listed in DroppedEdges.
type Unsupported struct {
	NodeID       string   `json:"node_id"`
	ServiceID    string   `json:"service_id,omitempty"`
	Reason       string   `json:"reason"`
	DroppedEdges []string `json:"dropped_edges,omitempty"`
	// Incomplete is set when the resource itself is in the bundle, and Reason lists what it needs that is not.
	Incomplete bool `json:"incomplete,omitempty"`
	// NotInCode is set besides Incomplete when the resource needs nothing: Reason is a sentence about a value of the
	// drawing that the code does not have.
	NotInCode bool `json:"not_in_code,omitempty"`
}

// Bundle is a generated Terraform bundle: file name -> contents, plus the per-node
// report of everything that could not be generated.
type Bundle struct {
	Files       map[string][]byte
	Unsupported []Unsupported
	// Incomplete lists the generated resources that apply but do not work yet, by node ID, and what each still needs, and the
	// values of the drawing that the code of a resource does not have (NotInCode).
	Incomplete []Unsupported
	// Addresses maps canvas node ID -> generated resource address.
	Addresses map[string]string
	// SeveralVPCs names, by node ID, the VPCs of a part that can belong to only one and is used in more.
	SeveralVPCs map[string]string
}

// requiredInput is an argument the provider requires but the design does not state
// (ADR-008 §5). It becomes var.<resource name>_<Arg>.
type requiredInput struct {
	Arg  string
	Type string // HCL type expression for the variable
	// Shares names a top-level input this one must equal (DynamoDB's attribute name
	// is its hash_key), so it reuses that variable instead of declaring a second one.
	Shares string
	// Sensitive keeps a credential out of plan output.
	Sensitive bool
}

// emitter is everything needed to generate one service. Only services listed here are
// generated; adding one is adding an entry plus a round-trip template that covers it.
type emitter struct {
	// node is set for a service that the provider data does not map: the kind of part it is drawn as. Preflight reads nothing in
	// its code but that it is there, so the annotation names the service, and every stated value is in it (ADR-008).
	node core.NodeType
	// resource is the Terraform type it is written as, when that is not the name the canvas has for the service.
	resource string

	inputs []requiredInput
	// blockInputs are required inputs that live in a nested block, e.g. DynamoDB's
	// attribute { name, type } for its hash key. Block name -> inputs.
	blockInputs map[string][]requiredInput
	// rawArgs are canvas capability keys written verbatim as the same-named argument
	// (canvas and HCL ingest both keep them under that key in RawAttributes). A rawArg
	// that is also an input becomes a variable only when the design does not state it.
	rawArgs []string
	// rawBlocks are canvas capability keys written as an argument of a nested block, as "block.argument". The annotation keeps
	// them under their own key, because the block reads back under another one.
	rawBlocks map[string]string
	// writes are canvas capability keys that structure writes as something else than an argument of this resource. The annotation
	// keeps them, because nothing in the code reads back under their key.
	writes []string
	// structure writes relationships and structured canvas fields (network.go).
	structure structure
	// handles are the structured canvas fields structure writes; any other one set on
	// a node makes it unsupported (unemittedFeatures).
	handles []string
	// leaveOut says why this one cannot be written although the service can, or "".
	leaveOut func(c *structCtx, n core.CanvasNode) string
	// lacks says what the written resource needs before it works and the bundle does not have, or "".
	lacks func(c *structCtx, n core.CanvasNode) string
	// sizing maps canvas sizing keys to the argument ingest's buildSizing reads them
	// from, to "" when structure writes it, or to inAnnotation. Any other sizing key except
	// region, and one the provider data has a limit for, makes the node unsupported.
	sizing map[string]string
}

// inAnnotation stands for a size that is kept in the annotation, and that structure answers for.
const inAnnotation = "-"

// resourceType is the Terraform type that a service is written as.
func resourceType(serviceID string) string { return cmp.Or(emitters[serviceID].resource, serviceID) }

// typeOf is the resource type in an address.
func typeOf(addr string) string {
	typ, _, _ := strings.Cut(addr, ".")
	return typ
}

var emitters = map[string]emitter{
	"aws_route53_record":  {inputs: []requiredInput{{Arg: "zone_id", Type: "string"}, {Arg: "name", Type: "string"}}, rawArgs: []string{"name", "type"}, structure: dnsRecord},
	"aws_lambda_function": {inputs: []requiredInput{{Arg: "function_name", Type: "string"}, {Arg: "filename", Type: "string"}, {Arg: "handler", Type: "string"}, {Arg: "runtime", Type: "string"}}, structure: serviceStructure["aws_lambda_function"]},
	"aws_sqs_queue":       {inputs: []requiredInput{{Arg: "name", Type: "string"}}, structure: queue, lacks: failedMessages},
	"aws_s3_bucket":       {writes: []string{bucketEncryption}, structure: bucket, lacks: bucketEvents},
	"aws_dynamodb_table": {
		inputs:      []requiredInput{{Arg: "name", Type: "string"}, {Arg: "hash_key", Type: "string"}, {Arg: "billing_mode", Type: "string"}},
		blockInputs: map[string][]requiredInput{"attribute": {{Arg: "name", Shares: "hash_key"}, {Arg: "type", Type: "string"}}},
		lacks:       tableEvents,
	},

	// Network primitives (network.go).
	"aws_vpc":              {rawArgs: []string{"enable_dns_support", "enable_dns_hostnames"}, structure: networkStructure["aws_vpc"], handles: []string{"cidr_block"}},
	"aws_subnet":           {rawArgs: []string{"map_public_ip_on_launch"}, structure: networkStructure["aws_subnet"], handles: []string{"cidr_block", "availability_zone"}},
	"aws_internet_gateway": {structure: networkStructure["aws_internet_gateway"]},
	"aws_nat_gateway":      {rawArgs: []string{"connectivity_type"}, structure: networkStructure["aws_nat_gateway"]},
	"aws_route_table":      {structure: networkStructure["aws_route_table"], handles: []string{"routes"}},
	"aws_security_group":   {structure: networkStructure["aws_security_group"], handles: []string{"security_group_rules"}},
	"aws_network_acl":      {structure: networkStructure["aws_network_acl"], handles: []string{"nacl_rules"}},
	"aws_vpc_endpoint":     {structure: vpcEndpoint, lacks: wayThroughEndpoint},

	// Tiers on the network (services.go).
	"aws_lb": {structure: serviceStructure["aws_lb"], lacks: loadBalancerNeeds, sizing: map[string]string{"load_balancer_type": "load_balancer_type"}},
	"aws_instance": {inputs: []requiredInput{{Arg: "ami", Type: "string"}}, rawArgs: []string{"ami", "associate_public_ip_address"},
		rawBlocks: map[string]string{"metadata_http_tokens": "metadata_options.http_tokens"}, structure: instance, lacks: instanceNeeds, sizing: map[string]string{"instance_type": "instance_type"}},
	"aws_rds_cluster": {
		inputs:    []requiredInput{{Arg: "engine", Type: "string"}, {Arg: "master_username", Type: "string"}, {Arg: "master_password", Type: "string", Sensitive: true}},
		structure: databaseCluster,
		sizing:    map[string]string{"instance_class": "", "storage_type": "storage_type"},
	},
	"aws_db_instance": {
		inputs:    []requiredInput{{Arg: "engine", Type: "string"}, {Arg: "username", Type: "string"}, {Arg: "password", Type: "string", Sensitive: true}},
		rawArgs:   []string{"publicly_accessible"},
		structure: serviceStructure["aws_db_instance"],
		sizing:    map[string]string{"instance_class": "instance_class", "allocated_storage_gb": "allocated_storage", "storage_type": "storage_type"},
	},
	"aws_db_subnet_group":          {structure: serviceStructure["aws_db_subnet_group"]},
	"aws_elasticache_subnet_group": {inputs: []requiredInput{{Arg: "name", Type: "string"}}, structure: serviceStructure["aws_elasticache_subnet_group"]},
	"aws_iam_role":                 {rawArgs: []string{"assume_role_policy"}, structure: serviceStructure["aws_iam_role"], leaveOut: roleWithoutUsers, lacks: roleNeeds},

	"aws_elasticache_replication_group": {
		inputs:    []requiredInput{{Arg: "replication_group_id", Type: "string"}},
		rawArgs:   []string{"multi_az_enabled"},
		structure: cache,
		leaveOut:  serverlessCache,
		sizing:    map[string]string{"cache_node_type": "node_type", "count": "num_cache_clusters"},
	},
	clusterService: {
		inputs:    []requiredInput{{Arg: "name", Type: "string"}},
		writes:    []string{secretsEncryption},
		structure: kubernetesCluster,
		leaveOut:  clusterOutside,
		sizing:    map[string]string{"instance_type": inAnnotation, "count": inAnnotation, "task_cpu": inAnnotation, "task_memory": inAnnotation},
	},
	firewallService: {writes: []string{defaultAction}, structure: webFirewall, lacks: firewallRules},
	topicService:    {structure: topicSenders, lacks: subscriptions},

	// Services that the provider data does not map (named.go, streams.go, devices.go).
	"aws_secretsmanager_secret": {node: core.NodeTypeIdentity, lacks: secretValue},
	"aws_cognito_user_pool":     {node: core.NodeTypeIdentity, inputs: []requiredInput{{Arg: "name", Type: "string"}}, lacks: signIns},
	"aws_service:athena":        {node: core.NodeTypeExternalDependency, resource: "aws_athena_workgroup", inputs: []requiredInput{{Arg: "name", Type: "string"}}, lacks: queryResults},
	streamService: {
		node:        core.NodeTypeQueueStream,
		inputs:      []requiredInput{{Arg: "name", Type: "string"}},
		blockInputs: map[string][]requiredInput{"stream_mode_details": {{Arg: "stream_mode", Type: "string"}}},
		writes:      []string{bucketEncryption},
		structure:   dataStream,
		lacks:       (*structCtx).passedOn,
	},
	deliveryService:                      {node: core.NodeTypeQueueStream, inputs: []requiredInput{{Arg: "name", Type: "string"}}, structure: delivery, leaveOut: deliversElsewhere},
	"aws_kinesisanalyticsv2_application": {node: core.NodeTypeCompute, inputs: []requiredInput{{Arg: "name", Type: "string"}, {Arg: "runtime_environment", Type: "string"}}, structure: flink, lacks: flinkNeeds},
	busService:                           {node: core.NodeTypeQueueStream, inputs: []requiredInput{{Arg: "name", Type: "string"}}, structure: passesEventsOn, lacks: eventRules},
	iotService:                           {node: core.NodeTypeExternalDependency, resource: topicRule, inputs: []requiredInput{{Arg: "name", Type: "string"}}, structure: deviceMessages, leaveOut: devicesWithoutRule, lacks: devices},
}

// Generate builds the bundle for doc. registry is the provider mapping registry the
// generator reverses (providers/aws).
func Generate(doc core.CanvasDocument, registry providers.Registry) (Bundle, error) {
	b := Bundle{Files: map[string][]byte{}, Addresses: map[string]string{}}
	doc = doc.Trimmed()

	if v := core.ValidateCanvasServiceFacts(doc); len(v) > 0 {
		return Bundle{}, fmt.Errorf("generate: %s: %s", v[0].ResourceID, v[0].Message)
	}

	nodes := append([]core.CanvasNode(nil), doc.Nodes...)
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })

	type planned struct {
		node   core.CanvasNode
		addr   string
		name   string
		args   []argument // capability-derived real arguments
		design map[string]string
		// settings states the service settings: as the argument that says so, or as an annotation when none does.
		settings, annotatedSettings map[string]string
		sizing, annotatedSizing     map[string]string
		contradicts, notTaken       []string
		emitter                     emitter
	}
	var plan []planned
	unsupported := map[string]*Unsupported{}
	usedNames := map[string]bool{}

	byID := map[string]core.CanvasNode{}
	regions := map[string]bool{}
	for _, n := range nodes {
		byID[n.ID] = n
		if r := n.Sizing["region"]; r != "" {
			regions[r] = true
		}
	}
	edges := append([]core.CanvasEdge(nil), doc.Edges...)
	sort.Slice(edges, func(i, j int) bool { return edges[i].ID < edges[j].ID })
	main, vars := hclwrite.NewEmptyFile(), hclwrite.NewEmptyFile()
	sc := &structCtx{registry: registry, addrs: b.Addresses, nodes: byID, edges: edges, main: main.Body(), vars: vars.Body(), declared: map[string]string{}, derived: map[string]map[string]string{}, wrote: map[string]map[string]map[string]string{}, beside: map[string][]string{}, by: map[string]string{}, readsBack: map[string][]string{}, severalVPCs: map[string]string{}}
	b.SeveralVPCs = sc.severalVPCs
	plans := func(n core.CanvasNode) (nodePlan, string) {
		p, reason := planNode(n, registry, byID)
		if leaveOut := emitters[n.ServiceID].leaveOut; reason == "" && leaveOut != nil {
			reason = leaveOut(sc, n)
		}
		// No resource argument carries a node's region: re-ingest falls back to the
		// workload's single region (core.ResolveComponentRegion). That is lossless only
		// while the design names one region, so a design naming several is reported.
		if reason == "" && n.Sizing["region"] != "" && len(regions) > 1 {
			reason = "the design uses more than one region, and Preflight cannot write yet that this part is in " + n.Sizing["region"]
		}
		return p, reason
	}
	sc.canWrite = func(id string) bool { _, reason := plans(byID[id]); return reason == "" }
	for _, n := range nodes {
		p, reason := plans(n)
		if reason != "" {
			unsupported[n.ID] = &Unsupported{NodeID: n.ID, ServiceID: n.ServiceID, Reason: reason}
			continue
		}
		typ, name := resourceType(n.ServiceID), resourceName(n.ID, n.ServiceID)
		for base, i := name, 2; usedNames[typ+"."+name]; i++ {
			name = fmt.Sprintf("%s_%d", base, i)
		}
		usedNames[typ+"."+name] = true
		addr := typ + "." + name
		b.Addresses[n.ID] = addr
		plan = append(plan, planned{node: n, addr: addr, name: name, args: p.args, design: p.design,
			settings: p.settings, annotatedSettings: p.annotatedSettings, sizing: p.sizing, annotatedSizing: p.annotatedSizing, contradicts: p.contradicts, notTaken: p.notTaken, emitter: emitters[n.ServiceID]})
	}

	var keptEdges []core.CanvasEdge
	for _, e := range edges {
		dropped := false
		for _, end := range []string{e.From, e.To} {
			if u, ok := unsupported[end]; ok {
				u.DroppedEdges = append(u.DroppedEdges, e.ID)
				dropped = true
			}
		}
		if !dropped {
			if _, ok := b.Addresses[e.From]; !ok {
				return Bundle{}, fmt.Errorf("generate: edge %q references unknown node %q", e.ID, e.From)
			}
			if _, ok := b.Addresses[e.To]; !ok {
				return Bundle{}, fmt.Errorf("generate: edge %q references unknown node %q", e.ID, e.To)
			}
			keptEdges = append(keptEdges, e)
		}
	}
	for _, n := range nodes {
		if u, ok := unsupported[n.ID]; ok {
			b.Unsupported = append(b.Unsupported, *u)
		}
	}

	// main.tf — one resource per generated node, preceded by its node-ID comment.
	for i, p := range plan {
		typ := typeOf(p.addr)
		sc.writing = p.node
		if i > 0 {
			main.Body().AppendNewline()
		}
		main.Body().AppendUnstructuredTokens(hclwrite.Tokens{{Type: hclsyntax.TokenComment, Bytes: []byte(nodeMarker + commentSafe(p.node.ID) + "\n" + labelComment(p.node))}})
		res := main.Body().AppendNewBlock("resource", []string{typ, p.name}).Body()
		startName(res, typ, p.name)
		for _, in := range p.emitter.inputs {
			// A required argument the design states is written by emitArguments instead.
			if contains(p.emitter.rawArgs, in.Arg) && p.node.Capability[in.Arg] != "" {
				continue
			}
			if p.settings[in.Arg] != "" {
				continue
			}
			v := sc.input(res, p.addr, in.Arg, in.Type)
			if in.Sensitive {
				v.SetAttributeValue("sensitive", cty.True)
			}
		}
		for _, blk := range sortedKeys(p.emitter.blockInputs) {
			nb := res.AppendNewBlock(blk, nil).Body()
			for _, in := range p.emitter.blockInputs[blk] {
				if in.Shares != "" {
					nb.SetAttributeTraversal(in.Arg, varRef(varName(p.addr, in.Shares)))
					continue
				}
				v := varName(p.addr, blk+"_"+in.Arg)
				nb.SetAttributeTraversal(in.Arg, varRef(v))
				sc.declare(v, in.Type, fmt.Sprintf("%s: %s.%s"+notStated, p.addr, blk, in.Arg))
			}
		}
		emitArguments(res, p.args)
		for _, arg := range sortedKeys(p.sizing) {
			res.SetAttributeValue(arg, literal(p.sizing[arg]))
		}
		for _, arg := range sortedKeys(p.settings) {
			res.SetAttributeValue(arg, literal(p.settings[arg]))
		}
		if p.emitter.structure != nil {
			p.emitter.structure(sc, p.node, p.name, res)
		}
		b.Incomplete = append(b.Incomplete, sc.needs...)
		sc.needs = nil
		for _, c := range p.contradicts {
			b.Incomplete = append(b.Incomplete, Unsupported{NodeID: p.node.ID, ServiceID: p.node.ServiceID, Reason: c, Incomplete: true})
		}
		for _, v := range p.notTaken {
			b.Incomplete = append(b.Incomplete, Unsupported{NodeID: p.node.ID, ServiceID: p.node.ServiceID, Reason: v, Incomplete: true, NotInCode: true})
		}
		if p.emitter.lacks != nil {
			if missing := p.emitter.lacks(sc, p.node); missing != "" {
				b.Incomplete = append(b.Incomplete, Unsupported{NodeID: p.node.ID, ServiceID: p.node.ServiceID, Reason: missing, Incomplete: true})
			}
		}
	}

	// preflight.tf — the ADR-008 annotation carrier.
	nodeVals := map[string]cty.Value{}
	for _, p := range plan {
		val := map[string]cty.Value{
			"id": cty.StringVal(p.node.ID), "type": cty.StringVal(string(p.node.Type)),
			"label": cty.StringVal(p.node.Label), "design": stringMap(p.design),
		}
		if derived := sc.derived[p.node.ID]; len(derived) > 0 {
			val["derived"] = stringMap(derived)
		}
		if p.emitter.node != "" {
			val["service"] = cty.StringVal(p.node.ServiceID)
		}
		if wrote := sc.wrote[p.node.ID]; len(wrote) > 0 {
			as := map[string]cty.Value{}
			for stated, arguments := range wrote {
				as[stated] = stringMap(arguments)
			}
			val["wrote"] = cty.ObjectVal(as)
		}
		if beside := sc.beside[p.node.ID]; len(beside) > 0 {
			val["beside"] = stringList(beside)
		}
		for key, stated := range map[string]map[string]string{"settings": p.annotatedSettings, "sizing": p.annotatedSizing} {
			if len(stated) == 0 {
				continue
			}
			list := make([]cty.Value, 0, len(stated))
			for _, k := range sortedKeys(stated) {
				if key == "sizing" && contains(sc.readsBack[p.node.ID], k) {
					continue
				}
				list = append(list, cty.ObjectVal(map[string]cty.Value{"key": cty.StringVal(k), "value": cty.StringVal(stated[k])}))
			}
			if len(list) > 0 {
				val[key] = cty.TupleVal(list)
			}
		}
		nodeVals[p.addr] = cty.ObjectVal(val)
	}
	edgeVals := make([]cty.Value, 0, len(keptEdges))
	for _, e := range keptEdges {
		val := map[string]cty.Value{
			"id": cty.StringVal(e.ID), "type": cty.StringVal(string(e.Type)),
			"from": cty.StringVal(b.Addresses[e.From]), "to": cty.StringVal(b.Addresses[e.To]),
		}
		if e.Purpose != "" {
			val["purpose"] = cty.StringVal(string(e.Purpose))
		}
		if by := sc.by[e.ID]; by != "" {
			val["by"] = cty.StringVal(by)
		}
		edgeVals = append(edgeVals, cty.ObjectVal(val))
	}
	nodesVal, edgesVal := cty.EmptyObjectVal, cty.EmptyTupleVal
	if len(nodeVals) > 0 {
		nodesVal = cty.ObjectVal(nodeVals)
	}
	if len(edgeVals) > 0 {
		edgesVal = cty.TupleVal(edgeVals)
	}
	pf := hclwrite.NewEmptyFile()
	pf.Body().AppendUnstructuredTokens(hclwrite.Tokens{{Type: hclsyntax.TokenComment, Bytes: []byte(
		"# What the drawing says and a resource cannot: the parts by their names, and the arrows between them.\n" +
			"# Preflight reads this back when you import the code. Terraform and OpenTofu do nothing with it, and it can\n" +
			"# be deleted when nobody will import the code again. Do not edit it by hand.\n")}})
	pf.Body().AppendNewBlock("locals", nil).Body().SetAttributeValue("preflight", cty.ObjectVal(map[string]cty.Value{
		"schema": cty.StringVal(ingest.BundleSchema), "nodes": nodesVal, "edges": edgesVal,
	}))

	sc.region()
	if sc.err != nil {
		return Bundle{}, sc.err
	}

	refs := make([]outputRef, 0, len(plan))
	for _, p := range plan {
		refs = append(refs, outputRef{typ: typeOf(p.addr), name: p.name})
	}
	if out := outputsTF(refs); out != nil {
		b.Files["outputs.tf"] = finish(out)
	}
	b.Files["main.tf"] = finish(main.Bytes())
	b.Files["preflight.tf"] = finish(pf.Bytes())
	b.Files["variables.tf"] = finish(vars.Bytes())
	b.Files["providers.tf"] = finish([]byte(providersTF(calledServices(main.Body()))))
	return b, nil
}

// outputAttrs are the attributes of each emitted resource type worth reading back after
// an apply: the endpoints, ports, URLs and names an app needs to reach it (PC-169, and
// the exported repo's outputs, PC-177). They are real resource attributes, so the same
// output works on Floci, in an export and in a sandbox.
var outputAttrs = map[string][]string{
	"aws_sqs_queue":       {"url"},
	"aws_s3_bucket":       {"bucket"},
	"aws_dynamodb_table":  {"name"},
	"aws_db_instance":     {"address", "port"},
	"aws_lambda_function": {"function_name"},
	"aws_lb":              {"dns_name"},
	"aws_rds_cluster":     {"endpoint", "port"},

	"aws_sns_topic":             {"arn"},
	streamService:               {"name"},
	"aws_cloudwatch_event_bus":  {"name"},
	"aws_secretsmanager_secret": {"name"},
}

// outputRef is one resource that gets outputs: its type and its resource name.
type outputRef struct{ typ, name string }

// outputsTF writes outputs.tf for refs, in the plan's (sorted) order, or nil if no
// emitted resource has an output attribute.
func outputsTF(refs []outputRef) []byte {
	f := hclwrite.NewEmptyFile()
	n := 0
	for _, r := range refs {
		for _, attr := range outputAttrs[r.typ] {
			if n > 0 {
				f.Body().AppendNewline()
			}
			n++
			name := strings.TrimPrefix(r.typ, "aws_") + "_" + r.name + "_" + attr
			f.Body().AppendNewBlock("output", []string{name}).Body().SetAttributeTraversal("value", attrRef(r.typ+"."+r.name, attr))
		}
	}
	if n == 0 {
		return nil
	}
	return f.Bytes()
}

// WriteDir writes every bundle file into dir, which must already exist.
func (b Bundle) WriteDir(dir string) error {
	for _, name := range sortedKeys(b.Files) {
		if err := os.WriteFile(filepath.Join(dir, name), b.Files[name], 0o644); err != nil {
			return fmt.Errorf("generate: write %s: %w", name, err)
		}
	}
	return nil
}

type argument struct {
	block string // "" for a top-level argument
	name  string
	value cty.Value
}

type nodePlan struct {
	args   []argument
	design map[string]string
	// settings are the stated service settings a plain argument carries, by argument name; annotatedSettings are
	// the rest, by setting key.
	settings, annotatedSettings map[string]string
	// sizing and annotatedSizing are the same for what the canvas asks as a size.
	sizing, annotatedSizing map[string]string
	// contradicts says which settings the design states twice, differently, and notTaken which sizes the service does not
	// take. They are not written.
	contradicts, notTaken []string
}

// NotWritten is the reason for a service that no emitter knows. Every other reason is about how the design is drawn.
const NotWritten = "Preflight cannot write Terraform for this service yet"

// planNode decides whether n can be generated and, if so, which real arguments and
// design annotations carry its capability values. A non-empty reason means it cannot.
func planNode(n core.CanvasNode, registry providers.Registry, byID map[string]core.CanvasNode) (nodePlan, string) {
	if n.ServiceID == "" {
		return nodePlan{}, "no AWS service has been chosen for it, so there is nothing to write"
	}
	em, written := emitters[n.ServiceID]
	mapping, ok := registry.Lookup(n.ServiceID)
	switch {
	case ok:
	case written && em.node != "":
		mapping = providers.ResourceMapping{NodeType: em.node}
	default:
		return nodePlan{}, NotWritten
	}
	if mapping.IsEdgeMapping() || mapping.IngestOnly {
		return nodePlan{}, NotWritten
	}
	if mapping.NodeType != n.Type {
		return nodePlan{}, "it is drawn as another kind of part (" + words(string(n.Type)) + ") than the AWS service chosen for it (" + words(string(mapping.NodeType)) + ")"
	}
	if !written {
		return nodePlan{}, NotWritten
	}
	if f := unemittedFeatures(n, em, mapping); len(f) > 0 {
		return nodePlan{}, "Preflight cannot write its " + strings.Join(f, ", ") + " yet"
	}
	for _, r := range n.Routes {
		if _, ok := routeTargetArg[byID[r.Target].ServiceID]; !ok {
			return nodePlan{}, fmt.Sprintf("Preflight cannot write its route for %s to %s yet", r.DestinationCIDR, cmp.Or(byID[r.Target].Label, r.Target))
		}
	}

	p := nodePlan{design: map[string]string{}, settings: map[string]string{}, annotatedSettings: map[string]string{}, sizing: map[string]string{}, annotatedSizing: map[string]string{}}
	for _, k := range sortedKeys(n.Sizing) {
		v, arg := n.Sizing[k], em.sizing[k]
		limit, limited := mapping.SizingLimit(k)
		switch {
		case blank(v):
		case k == "region", arg == inAnnotation:
			p.annotatedSizing[k] = v
		case limited && !limit.Accepts(v):
			p.annotatedSizing[k] = v
			p.notTaken = append(p.notTaken, fmt.Sprintf("Its %s, %s, is not in the code. %s", limit.Label, strings.TrimSpace(v), limit.Why))
		case arg != "":
			p.sizing[arg] = v
		case limited:
			p.annotatedSizing[k] = v
		}
	}
	argOf := map[string]string{}
	for _, s := range mapping.ServiceSettings {
		argOf[s.Key] = s.Argument()
	}
	named := map[string]bool{}
	if m := mapping.NameLookup; m != nil {
		for _, s := range m.Settings() {
			named[s.Attribute] = true
			switch stated := ingest.StatedNameSetting(n, s.Attribute); len(stated) {
			case 0:
			case 1:
				p.settings[s.Attribute] = stated[0]
			default:
				p.contradicts = append(p.contradicts, "one answer to whether "+s.Label+" should be on: the design states both "+strings.Join(stated, " and ")+", so neither is written")
			}
		}
	}
	for k, v := range ingest.CanvasServiceSettings(n, mapping) {
		if named[k] || contains(endpointSettings(mapping.ServiceEndpoint), k) {
			continue
		}
		if arg := argOf[k]; arg != "" {
			p.settings[arg] = v
		} else {
			p.annotatedSettings[k] = v
		}
	}
	for _, k := range sortedKeys(n.Capability) {
		v := n.Capability[k]
		if strings.HasPrefix(k, "design_") {
			p.design[k] = v
			continue
		}
		if named[k] {
			continue
		}
		if contains(em.writes, k) {
			p.design[k] = v
			continue
		}
		if contains(em.rawArgs, k) {
			p.args = append(p.args, argument{name: k, value: literal(v)})
			continue
		}
		if block, arg, ok := strings.Cut(em.rawBlocks[k], "."); ok {
			p.args = append(p.args, argument{block: block, name: arg, value: literal(v)})
			p.design[k] = v
			continue
		}
		cm, ok := capabilityFor(mapping, k)
		if !ok {
			return nodePlan{}, "Preflight cannot write its setting for " + words(k) + " yet"
		}
		parts := strings.Split(cm.SourceAttribute, ".")
		if len(parts) > 2 || !validIdent(parts[0]) || !validIdent(parts[len(parts)-1]) {
			return nodePlan{}, "Preflight cannot write its setting for " + words(k) + " yet"
		}
		a := argument{name: parts[len(parts)-1], value: literal(v)}
		if len(parts) == 2 {
			a.block = parts[0]
		}
		p.args = append(p.args, a)
	}
	return p, ""
}

// unemittedFeatures lists structured canvas fields set on n that e does not write. Such
// a node is reported, not generated with the field quietly missing.
func unemittedFeatures(n core.CanvasNode, e emitter, m providers.ResourceMapping) []string {
	set := []struct {
		name string
		on   bool
	}{
		{"security_group_rules", len(n.SecurityGroupRules) > 0},
		{"routes", len(n.Routes) > 0},
		{"nacl_rules", len(n.NACLRules) > 0},
		{"availability_zone", n.AvailabilityZone != ""},
		{"cidr_block", n.CIDRBlock != ""},
	}
	var f []string
	for _, s := range set {
		if s.on && !contains(e.handles, s.name) {
			f = append(f, words(s.name))
		}
	}
	for _, k := range sortedKeys(n.Sizing) {
		_, written := e.sizing[k]
		_, limited := m.SizingLimit(k)
		if !written && !limited && k != "region" && n.Sizing[k] != "" {
			f = append(f, words(k))
		}
	}
	return f
}

// words is a name from the design's own file as a person reads it: instance_type is "instance type".
func words(name string) string { return strings.ReplaceAll(name, "_", " ") }

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// capabilityFor is the source the generator writes field through: the only one, or the
// one marked emit when the mapping reads several (providers validates there is one).
func capabilityFor(m providers.ResourceMapping, field string) (providers.CapabilityMapping, bool) {
	var found []providers.CapabilityMapping
	for _, c := range m.Capabilities {
		if c.Field == field {
			found = append(found, c)
		}
	}
	for _, c := range found {
		if c.Emit || len(found) == 1 {
			return c, true
		}
	}
	return providers.CapabilityMapping{}, false
}

// emitArguments writes capability arguments, grouping nested ones into one block each.
func emitArguments(res *hclwrite.Body, args []argument) {
	blocks := map[string]*hclwrite.Body{}
	for _, a := range args {
		if a.block == "" {
			res.SetAttributeValue(a.name, a.value)
		}
	}
	for _, a := range args {
		if a.block == "" {
			continue
		}
		nb, ok := blocks[a.block]
		if !ok {
			nb = res.AppendNewBlock(a.block, nil).Body()
			blocks[a.block] = nb
		}
		nb.SetAttributeValue(a.name, a.value)
	}
}

// blank reports whether a value the user can type says nothing.
func blank(s string) bool { return strings.TrimSpace(s) == "" }

func stringMap(m map[string]string) cty.Value {
	if len(m) == 0 {
		return cty.EmptyObjectVal
	}
	out := make(map[string]cty.Value, len(m))
	for k, v := range m {
		out[k] = cty.StringVal(v)
	}
	return cty.ObjectVal(out)
}

// literal turns a canvas string value into the HCL literal HCL ingest reads back to the
// same string (ingest's assignCapabilityField formats non-strings with %v).
func literal(s string) cty.Value {
	switch s {
	case "true":
		return cty.True
	case "false":
		return cty.False
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil && strconv.FormatInt(i, 10) == s {
		return cty.NumberIntVal(i)
	}
	return cty.StringVal(s)
}

func appendVariable(body *hclwrite.Body, name, typ, description string) *hclwrite.Body {
	if len(body.Blocks()) > 0 || len(body.Attributes()) > 0 {
		body.AppendNewline()
	}
	v := body.AppendNewBlock("variable", []string{name}).Body()
	v.SetAttributeRaw("type", hclwrite.TokensForIdentifier(typ))
	v.SetAttributeValue("description", cty.StringVal(description))
	return v
}

func varRef(name string) hcl.Traversal {
	return hcl.Traversal{hcl.TraverseRoot{Name: "var"}, hcl.TraverseAttr{Name: name}}
}

var nonIdent = regexp.MustCompile(`[^A-Za-z0-9_]`)

func validIdent(s string) bool { return hclsyntax.ValidIdentifier(s) && !strings.Contains(s, "-") }

// resourceName derives the Terraform resource name from a canvas node ID. Template IDs
// are already addresses ("aws_lambda_function.handler"), so their name is kept; UI IDs
// ("compute-3") are sanitised.
func resourceName(id, serviceID string) string {
	if rest, ok := strings.CutPrefix(id, serviceID+"."); ok && validIdent(rest) {
		return rest
	}
	name := nonIdent.ReplaceAllString(id, "_")
	if name == "" || !validIdent(name) {
		name = "n_" + name
	}
	return name
}

// nodeMarker starts the line above a part that names its node. What follows it, up to the next one, belongs to that node.
const nodeMarker = "# preflight:node "

// labelComment is a line with what the person called the part, or "" when they did not, or when it would pass for the marker.
func labelComment(n core.CanvasNode) string {
	line := "# " + strings.Join(strings.Fields(commentSafe(n.Label)), " ") + "\n"
	if line == "# \n" || strings.HasPrefix(line, strings.TrimSpace(nodeMarker)) {
		return ""
	}
	return line
}

func commentSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

func finish(b []byte) []byte {
	out := hclwrite.Format(b)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// endpointKeys names the AWS service of a resource type, as the provider's endpoints block does, by how the type
// starts. The longest start that fits decides. A service that is missing here would be called at its real address
// while everything else goes to Floci, so a test holds this list against every type that is written.
var endpointKeys = map[string]string{
	"aws_athena_":             "athena",
	"aws_cloudwatch_event_":   "events",
	"aws_cognito_":            "cognitoidp",
	"aws_db_":                 "rds",
	"aws_dynamodb_":           "dynamodb",
	"aws_eip":                 "ec2",
	"aws_eks_":                "eks",
	"aws_elasticache_":        "elasticache",
	"aws_iam_":                "iam",
	"aws_instance":            "ec2",
	"aws_internet_gateway":    "ec2",
	"aws_iot_":                "iot",
	"aws_kinesis_":            "kinesis",
	"aws_kinesis_firehose_":   "firehose",
	"aws_kinesisanalyticsv2_": "kinesisanalyticsv2",
	"aws_lambda_":             "lambda",
	"aws_lb":                  "elbv2",
	"aws_nat_gateway":         "ec2",
	"aws_network_acl":         "ec2",
	"aws_rds_":                "rds",
	"aws_route53_":            "route53",
	"aws_route_table":         "ec2",
	"aws_s3_":                 "s3",
	"aws_secretsmanager_":     "secretsmanager",
	"aws_security_group":      "ec2",
	"aws_sns_":                "sns",
	"aws_kms_":                "kms",
	"aws_glue_":               "glue",
	"aws_sqs_":                "sqs",
	"aws_subnet":              "ec2",
	"aws_vpc":                 "ec2",
	"aws_wafv2_":              "wafv2",
}

func endpointOf(typ string) string {
	start := ""
	for s := range endpointKeys {
		if strings.HasPrefix(typ, s) && len(s) > len(start) {
			start = s
		}
	}
	return endpointKeys[start]
}

// calledServices is the AWS services the blocks of main call, by their name in the provider's endpoints block.
func calledServices(main *hclwrite.Body) map[string]bool {
	called := map[string]bool{}
	for _, block := range main.Blocks() {
		if labels := block.Labels(); len(labels) == 2 {
			if key := endpointOf(labels[0]); key != "" {
				called[key] = true
			}
		}
	}
	return called
}

// providersTF is ADR-008 §6: one provider block, switched by var.preflight_target.
// Floci credentials are variables, not literals: ADR-007 keeps even dummy credentials
// out of P1, so PC-165's tfvars (P3) supplies them.
func providersTF(services map[string]bool) string {
	eps := sortedKeys(services)
	var sb strings.Builder
	sb.WriteString(`# Generated by Preflight (ADR-008 §6). Resource code is identical for every target;
# only this provider block changes with var.preflight_target.
terraform {
  required_version = ">= 1.5.0"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.0"
    }
  }
}

variable "preflight_target" {
  type        = string
  description = "Where this bundle applies: \"aws\" (sandbox or exported use) or \"floci\" (local lab, ADR-007)."
  default     = "aws"

  validation {
    condition     = contains(["aws", "floci"], var.preflight_target)
    error_message = "preflight_target must be \"aws\" or \"floci\"."
  }
}

variable "floci_endpoint" {
  type        = string
  description = "Floci endpoint URL. Used only when preflight_target is \"floci\"."
  default     = null
}

variable "floci_access_key" {
  type        = string
  description = "Floci dummy access key. Used only when preflight_target is \"floci\"."
  default     = null
  sensitive   = true
}

variable "floci_secret_key" {
  type        = string
  description = "Floci dummy secret key. Used only when preflight_target is \"floci\"."
  default     = null
  sensitive   = true
}

provider "aws" {
  region = var.region

  access_key                  = var.preflight_target == "floci" ? var.floci_access_key : null
  secret_key                  = var.preflight_target == "floci" ? var.floci_secret_key : null
  skip_credentials_validation = var.preflight_target == "floci"
  skip_metadata_api_check     = var.preflight_target == "floci"
  skip_requesting_account_id  = var.preflight_target == "floci"
  s3_use_path_style           = var.preflight_target == "floci"
`)
	if len(eps) > 0 {
		sb.WriteString(`
  dynamic "endpoints" {
    for_each = var.preflight_target == "floci" ? [var.floci_endpoint] : []
    content {
`)
		for _, k := range eps {
			fmt.Fprintf(&sb, "      %s = endpoints.value\n", k)
		}
		sb.WriteString("    }\n  }\n")
	}
	sb.WriteString("}\n")
	return sb.String()
}
