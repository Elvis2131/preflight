package ingest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"preflight/core"
	"preflight/providers"
)

// irSchemaVersion is the ir.schema.json version both producers write (cmd/gen-contracts stamps the same one).
const irSchemaVersion = "1.5.0"

// OutOfVocabularyResource is a parsed resource whose Terraform type has no provider
// mapping — i.e. it is outside the golden vocabulary (CLAUDE.md §14/§27: "a resource
// outside this vocabulary surfaces as not_assessable, never silently ignored"). It is
// tracked here, separately from core.IR.Nodes, rather than forced into the closed
// NodeType enum or silently dropped — this is what makes PC-12's third acceptance
// criterion ("round-trips without loss") actually true: every parsed resource ends up
// in exactly one of IR.Nodes or this list, never neither.
type OutOfVocabularyResource struct {
	ResourceType string
	ResourceName string
	SourceFile   string
	SourceLine   int
	// OnlyForATarget is set for a permission that lets a load balancer call a function it has as a target, and nobody else.
	OnlyForATarget bool
}

// EdgeOnlyResource records a resource that was mapped, but produces an edge or a stated connection rather
// than a node (providers/aws.EdgeMapping — e.g. aws_wafv2_web_acl_association). It is
// tracked separately from both IR.Nodes and OutOfVocabulary so the round-trip
// accounting (every parsed resource ends up in exactly one bucket) stays exhaustive:
// an edge-only resource is neither an out-of-vocabulary resource (it IS mapped) nor a
// node (it deliberately produces none).
type EdgeOnlyResource struct {
	ResourceType string
	ResourceName string
	Produced     bool // false if its from/to references could not both be resolved
}

// Result is ingest's top-level output: either a usable IR, or a structured
// insufficient-model response — never both, and never a set of findings computed
// against a graph too small to support them (PC-12's Card).
type Result struct {
	IR                *core.IR
	Insufficient      *InsufficientModel
	OutOfVocabulary   []OutOfVocabularyResource
	EdgeOnlyResources []EdgeOnlyResource
	// Changed are resources that Preflight wrote for an arrow of a drawing and that say something else now. What they say is not
	// read (Annotations.compare).
	Changed []OutOfVocabularyResource

	// UnsupportedRoutes is PC-111's own acceptance criterion: every route this
	// codebase recognizes but doesn't yet model (VPC peering, transit gateway, VPC
	// endpoint, ...) — never silently dropped, never treated as a blackhole or as
	// success. The caller (server.Assess, cmd/gen-golden-fixtures) turns each one into
	// a real not_assessable Finding via core.BuildUnsupportedRouteFindings.
	UnsupportedRoutes []UnsupportedRoute

	// StatedConnections are the connections stated by a resource of their own (an event source mapping, a topic
	// subscription), and the one of a queue to a queue for failed messages that cannot be read. They are kept out of the IR on
	// purpose: they are checked, never simulated.
	StatedConnections []core.StatedConnection

	// Modules are the names of the module calls. What a module contains is not read.
	Modules []string

	// Labels are the names a drawing gives its parts, by id. They are not in the IR: a name decides nothing.
	Labels map[string]string
}

// Ingest parses dir, maps resources through registry, runs the MVG check, and returns
// exactly one of a usable IR or a structured InsufficientModel.
func Ingest(dir string, registry providers.Registry, versionNumber int) (Result, error) {
	files, err := parseFiles(dir)
	if err != nil {
		return Result{}, err
	}
	parsed := resourcesIn(files)
	if err := resolveZoneLocals(dir, parsed, registry); err != nil {
		return Result{}, err
	}

	byKey := map[string]ParsedResource{}
	for _, r := range parsed {
		byKey[r.Key()] = r
	}

	endpointPolicies := map[string]string{} // resource type -> its attribute that names the endpoint
	for _, m := range registry {
		if m.ServiceEndpoint != nil {
			endpointPolicies[m.ServiceEndpoint.PolicyResource.Type] = m.ServiceEndpoint.PolicyResource.Endpoint
		}
	}

	annotations, err := parseAnnotations(dir)
	if err != nil {
		return Result{}, err
	}
	led := annotations.compare(byKey, registry)

	modules := moduleCallsIn(files)
	var moduleNames []string
	for _, m := range modules {
		moduleNames = append(moduleNames, strings.TrimPrefix(m.key, "module."))
	}

	var nodes []core.Node
	var nodeMappings []providers.ResourceMapping // same order as nodes
	var oov []OutOfVocabularyResource
	var edgeOnly []EdgeOnlyResource
	var mappedEdges []core.Edge
	var integrations []ParsedResource

	for _, r := range parsed {
		if r.Type == "aws_route" {
			// PC-111: aws_route is a real, recognized resource that produces neither
			// a node nor a generic mapped edge — its own route (destination CIDR ->
			// target) is built by buildRouteEdges below, which needs the full
			// ParsedResource (nested attributes + references), not the node/edge-only
			// shape this loop otherwise assumes. Tracked in edgeOnly (not oov: it IS
			// recognized) once buildRouteEdges below reports whether it produced a
			// real edge — see the EdgeOnlyResources append after buildRouteEdges runs.
			continue
		}
		if _, isRule := sgRuleResources[r.Type]; isRule {
			// PC-112: same reasoning as aws_route above — a real, recognized resource
			// that produces no node/generic edge of its own; its rule data is merged
			// onto its owning aws_security_group node by mergeSecurityGroupRules,
			// which needs the full ParsedResource, not this loop's node/edge-only
			// shape. Tracked in edgeOnly, not oov.
			owner, hasOwner := r.AttributeReferences["security_group_id"]
			edgeOnly = append(edgeOnly, EdgeOnlyResource{ResourceType: r.Type, ResourceName: r.Name, Produced: hasOwner && len(owner) > 0})
			continue
		}
		if r.Type == "aws_network_acl_rule" {
			// PC-113: same reasoning as aws_security_group_rule above.
			owner, hasOwner := r.AttributeReferences["network_acl_id"]
			edgeOnly = append(edgeOnly, EdgeOnlyResource{ResourceType: r.Type, ResourceName: r.Name, Produced: hasOwner && len(owner) > 0})
			continue
		}
		if r.Type == "aws_iam_role_policy" {
			// PC-133: same reasoning — an inline identity policy merged onto its
			// owning role node by mergeIAMPolicies.
			owner, hasOwner := r.AttributeReferences["role"]
			edgeOnly = append(edgeOnly, EdgeOnlyResource{ResourceType: r.Type, ResourceName: r.Name, Produced: hasOwner && len(owner) > 0})
			continue
		}
		if r.Type == "aws_iam_policy" {
			// PC-133: a standalone, reusable managed policy DOCUMENT — produces no
			// node/edge of its own; merged onto whichever role(s)
			// aws_iam_role_policy_attachment names, by mergeIAMPolicies.
			edgeOnly = append(edgeOnly, EdgeOnlyResource{ResourceType: r.Type, ResourceName: r.Name, Produced: true})
			continue
		}
		if r.Type == "aws_iam_role_policy_attachment" {
			// PC-133: an association resource (role <-> managed policy) — merged by
			// mergeIAMPolicies, same as aws_wafv2_web_acl_association's own
			// association-only shape but via merge rather than a generic mapped edge
			// (the target may be an AWS-managed policy ARN with no resource of its
			// own in this bundle at all).
			roleRef, hasRole := r.AttributeReferences["role"]
			policyRef, hasPolicy := r.AttributeReferences["policy_arn"]
			edgeOnly = append(edgeOnly, EdgeOnlyResource{ResourceType: r.Type, ResourceName: r.Name, Produced: hasRole && len(roleRef) > 0 && hasPolicy && len(policyRef) > 0})
			continue
		}
		if r.Type == "aws_s3_bucket_policy" {
			// PC-133: a resource-based policy, merged onto its owning bucket node by
			// mergeIAMPolicies.
			owner, hasOwner := r.AttributeReferences["bucket"]
			edgeOnly = append(edgeOnly, EdgeOnlyResource{ResourceType: r.Type, ResourceName: r.Name, Produced: hasOwner && len(owner) > 0})
			continue
		}
		if endpoint, isPolicy := endpointPolicies[r.Type]; isPolicy {
			// The policy of a private endpoint, put on its endpoint by stampServiceEndpoints.
			owner, ok := soleReference(r, endpoint)
			edgeOnly = append(edgeOnly, EdgeOnlyResource{ResourceType: r.Type, ResourceName: r.Name, Produced: ok && nodeWillExist(owner, byKey, registry)})
			continue
		}
		mapping, ok := registry.Lookup(r.Type)
		if !ok {
			if n, drawn := annotations.drawnNode(r, registry); drawn {
				nodes = append(nodes, n)
				nodeMappings = append(nodeMappings, providers.ResourceMapping{})
				continue
			}
			if annotations.writtenBeside(r.Key(), byKey) && !readForAnother[r.Type] {
				edgeOnly = append(edgeOnly, EdgeOnlyResource{ResourceType: r.Type, ResourceName: r.Name, Produced: true})
				continue
			}
			oov = append(oov, OutOfVocabularyResource{
				ResourceType: r.Type, ResourceName: r.Name,
				SourceFile: r.SourceFile, SourceLine: r.SourceLine, OnlyForATarget: onlyForATarget(r, byKey),
			})
			continue
		}
		if len(mapping.StatesConnections) > 0 {
			integrations = append(integrations, r) // read below, once every node has its final ID
			continue
		}
		if mapping.IsEdgeMapping() {
			edge, ok := buildMappedEdge(r, mapping, byKey, registry)
			edgeOnly = append(edgeOnly, EdgeOnlyResource{ResourceType: r.Type, ResourceName: r.Name, Produced: ok})
			if ok && !annotations.states(r.Key()) {
				mappedEdges = append(mappedEdges, edge)
			}
			continue
		}
		nodes = append(nodes, buildNode(r, mapping))
		nodeMappings = append(nodeMappings, mapping)
	}

	var changed []OutOfVocabularyResource
	for _, r := range led {
		mapping, mapped := registry.Lookup(r.Type)
		read := slices.ContainsFunc(edgeOnly, func(e EdgeOnlyResource) bool {
			return e.Produced && e.ResourceType == r.Type && e.ResourceName == r.Name
		})
		// A resource that is a part of its own, such as a queue, is read for what it says now (buildEdges, connectionReader.failedMessages).
		if !mapped || mapping.IsEdgeMapping() && len(mapping.StatesConnections) == 0 && !read {
			changed = append(changed, OutOfVocabularyResource{ResourceType: r.Type, ResourceName: r.Name, SourceFile: r.SourceFile, SourceLine: r.SourceLine})
		}
	}

	if insufficient := CheckMVG(nodes); insufficient != nil {
		for _, r := range integrations {
			edgeOnly = append(edgeOnly, EdgeOnlyResource{ResourceType: r.Type, ResourceName: r.Name})
		}
		return Result{Insufficient: insufficient, OutOfVocabulary: oov, Changed: changed, EdgeOnlyResources: edgeOnly, Modules: moduleNames}, nil
	}

	routeEdges, unsupportedRoutes, ownedRouteRefs, routeProducedFor, unmodelledRoutes := buildRouteEdges(parsed, byKey, registry)
	stampUnmodelledRoutes(nodes, unmodelledRoutes)
	stampVPCLinks(nodes, parsed, byKey, registry)
	stampModuleInputs(nodes, modules, byKey)
	for _, r := range parsed {
		if r.Type != "aws_route" {
			continue
		}
		edgeOnly = append(edgeOnly, EdgeOnlyResource{ResourceType: r.Type, ResourceName: r.Name, Produced: routeProducedFor[r.Key()]})
	}

	naclEdges, naclOwned := buildNACLAssociationEdges(parsed, byKey, registry)
	for k := range naclOwned {
		ownedRouteRefs[k] = true
	}
	edges := buildEdges(parsed, byKey, registry, ownedRouteRefs)
	edges = append(edges, naclEdges...)
	edges = append(edges, mappedEdges...)
	edges = append(edges, routeEdges...)
	targetEdges, unplacedTargets := buildLBTargetEdges(parsed, byKey, registry)
	edges = append(edges, targetEdges...)
	edges = append(edges, buildInstanceProfileEdges(parsed, byKey, registry)...)
	mergeSecurityGroupRules(nodes, parsed)
	edges = append(edges, stampUnresolvedInputs(nodes, parsed, byKey, registry, edgeOnly)...)
	mergeNetworkACLRules(nodes, parsed)
	markMainRouteTables(nodes, parsed)
	mergeEKSNodeGroupSizing(nodes, parsed)
	mergeClusterInstanceSizing(nodes, parsed)
	mergeBucketEncryption(nodes, parsed)
	mergeIAMPolicies(nodes, parsed)

	addresses := make([]string, len(nodes)) // before the annotations rename them; same order as nodes
	for i, n := range nodes {
		addresses[i] = n.ID
	}
	if annotations != nil {
		annotateSettings(nodes, nodeMappings, annotations)
		nodes, edges = applyAnnotations(nodes, edges, annotations)
	}
	byAddress := make(map[string]core.Node, len(nodes))
	for i, n := range nodes {
		byAddress[addresses[i]] = n
	}
	var stated []core.StatedConnection
	reader := connectionReader{registry: registry, byKey: byKey, nodes: byAddress}
	for _, r := range integrations {
		found := reader.read(r)
		stated = append(stated, found...)
		read := slices.ContainsFunc(found, func(c core.StatedConnection) bool { return c.Problem == "" })
		edgeOnly = append(edgeOnly, EdgeOnlyResource{ResourceType: r.Type, ResourceName: r.Name, Produced: read})
	}
	for _, r := range parsed {
		if s, unread := reader.failedMessages(r); unread {
			stated = append(stated, s)
		}
	}
	for _, u := range unplacedTargets {
		stated = append(stated, reader.target(u))
	}
	sort.Slice(stated, func(i, j int) bool { return stated[i].ID < stated[j].ID })
	// After the annotations, which may state what the resource arguments leave out.
	for i := range nodes {
		nodes[i].RawAttributes = withAlwaysEncrypted(withZoneSpread(nodes[i].RawAttributes, nodeMappings[i]), nodeMappings[i])
	}
	if err := stampZoneClasses(dir, nodes, addresses, nodeMappings, byKey); err != nil {
		return Result{}, err
	}
	if err := stampMoreRanges(dir, nodes, addresses, nodeMappings, parsed, byKey); err != nil {
		return Result{}, err
	}
	if err := stampWorkerSubnets(dir, nodes, addresses, nodeMappings, parsed, byKey, registry, annotations); err != nil {
		return Result{}, err
	}

	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	sort.Slice(edges, func(i, j int) bool { return edges[i].ID < edges[j].ID })
	edges = dedupeIdenticalEdges(edges)

	ir := &core.IR{
		SchemaVersion: irSchemaVersion,
		VersionNumber: versionNumber,
		VersionHash:   contentHash(nodes, edges),
		Nodes:         nodes,
		Edges:         edges,
	}
	return Result{IR: ir, OutOfVocabulary: oov, Changed: changed, EdgeOnlyResources: edgeOnly, UnsupportedRoutes: unsupportedRoutes, StatedConnections: stated, Modules: moduleNames}, nil
}

// buildMappedEdge resolves an EdgeMapping's from/to attributes to their referenced
// nodes and produces the declared edge. Returns ok=false (not an error — this is a
// normal, trackable outcome, not a parse failure) if either attribute's reference
// could not be resolved to a node that actually exists in this bundle — e.g. the
// association points at a resource that was itself filtered out as out-of-vocabulary,
// or a reference is simply absent from this particular resource instance.
func buildMappedEdge(r ParsedResource, mapping providers.ResourceMapping, byKey map[string]ParsedResource, registry providers.Registry) (core.Edge, bool) {
	fromRef, ok := soleReference(r, mapping.Edge.FromAttribute)
	if !ok {
		return core.Edge{}, false
	}
	toRef, ok := soleReference(r, mapping.Edge.ToAttribute)
	if !ok {
		return core.Edge{}, false
	}

	// Both endpoints must themselves be mapped, real nodes — an edge pointing at a
	// resource this registry has no node for would be a dangling reference at the IR
	// level, which is not what happened here (the association resource itself parsed
	// fine); it is simply not representable as an edge between two IR nodes yet.
	if !nodeWillExist(fromRef, byKey, registry) || !nodeWillExist(toRef, byKey, registry) {
		return core.Edge{}, false
	}

	prov := core.NewProvenance(core.KindStated, sourceRef(r))
	return core.Edge{
		ID:         fromRef.Key() + "->" + toRef.Key() + " (via " + r.Key() + ")",
		Type:       mapping.Edge.Type,
		From:       fromRef.Key(),
		To:         toRef.Key(),
		Resolution: core.ResolutionKnown,
		Provenance: prov,
	}, true
}

func soleReference(r ParsedResource, attribute string) (ResourceRef, bool) {
	refs := r.AttributeReferences[attribute]
	if len(refs) != 1 {
		return ResourceRef{}, false
	}
	return refs[0], true
}

func nodeWillExist(ref ResourceRef, byKey map[string]ParsedResource, registry providers.Registry) bool {
	target, exists := byKey[ref.Key()]
	if !exists {
		return false
	}
	m, mapped := registry.Lookup(target.Type)
	return mapped && !m.IsEdgeMapping()
}

func buildNode(r ParsedResource, mapping providers.ResourceMapping) core.Node {
	resolution := core.ResolutionKnown
	prov := core.NewProvenance(core.KindStated, sourceRef(r))

	if r.HasCount || r.HasForEach || r.HasDynamicBlock {
		resolution = core.ResolutionUnresolved
		prov = prov.WithReason(unresolvedConstructReason(r))
	}

	return core.Node{
		ID:             r.Key(),
		Type:           mapping.NodeType,
		Resolution:     resolution,
		Capability:     buildCapability(r, mapping),
		Service:        terraformService(r, mapping),
		Sizing:         buildSizing(r.Attributes),
		IAMTrustPolicy: buildTrustPolicy(r, prov),
		RawAttributes:  withTrackedUnresolved(withNameLookup(withNoInternetAccess(withPublicAddressModel(withNetworkRole(withCapabilityLevel(r.Attributes, mapping.CapabilityLevel), mapping.NetworkRole), mapping, func(name string) any { return r.Attributes[name] }), mapping), r, mapping), r, mapping),
		Provenance:     prov,
	}
}

const trustPolicyArgument = "assume_role_policy"

// buildTrustPolicy is PC-133's own addition: an aws_iam_role's own real
// assume_role_policy attribute is a literal JSON document string (Terraform's
// jsonencode()/heredoc), already captured verbatim in r.Attributes like any other
// literal attribute — parsed here into a real core.PolicyDocument, never left as an
// opaque raw string. Returns nil for any resource without this attribute (everything
// except aws_iam_role) — never a guessed or empty policy.
func buildTrustPolicy(r ParsedResource, prov core.Provenance) *core.PolicyDocument {
	raw, _ := r.Attributes[trustPolicyArgument].(string)
	return trustPolicy(r.Key(), raw, prov)
}

// trustPolicy reads the policy that says who may use a role, or nil when there is none. id is the role's.
func trustPolicy(id, raw string, prov core.Provenance) *core.PolicyDocument {
	if blank(raw) {
		return nil
	}
	doc, err := parsePolicyDocument(id, raw, prov)
	if err != nil {
		return nil // malformed policy JSON is a real, rare Terraform-authoring error; not this ingest's job to fail the whole bundle over
	}
	return &doc
}

// withCapabilityLevel stamps PC-107's own registry entry onto the node's
// RawAttributes (the same untyped, no-schema-bump carrier PC-112/113 already used for
// security_group_rules/nacl_rules) — copied, not mutated in place, since r.Attributes
// may be read elsewhere. core/trace.go's capability gate reads this key back to decide
// whether a node is eligible for a given pipeline step, never guessing from NodeType
// alone.
func withCapabilityLevel(attrs map[string]any, level core.CapabilityLevel) map[string]any {
	out := make(map[string]any, len(attrs)+1)
	for k, v := range attrs {
		out[k] = v
	}
	out["capability_level"] = string(level)
	return out
}

// withNetworkRole stamps the mapping's structural role (PC-151), when it has one.
func withNetworkRole(attrs map[string]any, role string) map[string]any {
	if role == "" {
		return attrs
	}
	attrs["network_role"] = role
	return attrs
}

// withPublicAddressModel stamps the mapping's public-address model (PC-156), when it has one, and the
// attribute that decides it where the model names one. Both producers use it; setting reads one of the
// resource's own settings.
func withPublicAddressModel(attrs map[string]any, mapping providers.ResourceMapping, setting func(string) any) map[string]any {
	if mapping.PublicAddressModel == "" {
		return attrs
	}
	attrs["public_address_model"] = mapping.PublicAddressModel
	if f := mapping.PublicAddressFlag; f != nil {
		flag := map[string]any{"attribute": f.Attribute, "public_when": *f.PublicWhen, "when_undeclared": f.WhenUndeclared, "rule": f.Rule}
		if x := f.NoDefaultWhen; x != nil && setting(x.Attribute) == x.Value {
			flag["when_undeclared"] = x.Reason
		} else if f.DefaultPublic != nil {
			flag["default_public"] = *f.DefaultPublic
		}
		attrs["public_address_flag"] = flag
	}
	return attrs
}

// withNoInternetAccess marks a gateway whose settings make it no way to the internet, with the provider's words for it.
// Both producers keep the setting itself in attrs.
func withNoInternetAccess(attrs map[string]any, mapping providers.ResourceMapping) map[string]any {
	if x := mapping.NoInternetAccess; x != nil && attrs[x.Attribute] == x.Value {
		attrs[core.NoInternetAccessAttr] = x.Citation
	}
	return attrs
}

// withNameLookup marks a network whose settings keep names from leading to a private endpoint. A setting the design
// leaves out has Terraform's default. Settings that are on get no key.
func withNameLookup(attrs map[string]any, r ParsedResource, mapping providers.ResourceMapping) map[string]any {
	return stampNameLookup(attrs, mapping, func(s providers.NameLookupSetting) string {
		on := s.Default
		if v, literal := r.Attributes[s.Attribute]; literal && v != nil {
			on = isTrue(v)
		} else if _, declared := r.AttrInfo[s.Attribute]; declared && !literal {
			return core.NameLookupUnread
		}
		switch {
		case on:
			return ""
		case r.Attributes[s.Attribute] == nil:
			return core.NameLookupOffByDefault
		}
		return core.NameLookupOff
	})
}

// stampNameLookup writes core.NameLookupAttr. says gives the state of a setting, "" when it is on.
func stampNameLookup(attrs map[string]any, mapping providers.ResourceMapping, says func(providers.NameLookupSetting) string) map[string]any {
	m := mapping.NameLookup
	if m == nil {
		return attrs
	}
	facts := map[string]any{}
	for key, s := range map[string]providers.NameLookupSetting{core.NameLookupResolution: m.Resolution, core.NameLookupHostnames: m.Hostnames} {
		if state := says(s); state != "" {
			facts[key] = state
		}
	}
	if len(facts) > 0 {
		if attrs == nil {
			attrs = map[string]any{}
		}
		attrs[core.NameLookupAttr] = facts
	}
	return attrs
}

// withTrackedUnresolved records which of the mapping's tracked attributes were declared with a
// non-literal expression (PC-156), sorted so the IR stays deterministic. A resource with no
// such attribute gets no key at all, so existing fixtures do not change.
func withTrackedUnresolved(attrs map[string]any, r ParsedResource, mapping providers.ResourceMapping) map[string]any {
	var names []string
	for _, name := range mapping.TrackUnresolved {
		if r.NonLiteralAttributes[name] {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return attrs
	}
	sort.Strings(names)
	attrs["unresolved_attributes"] = names
	return attrs
}

func unresolvedConstructReason(r ParsedResource) string {
	switch {
	case r.HasCount:
		return "resource uses count, outside the v1 parser subset (CLAUDE.md §15)"
	case r.HasForEach:
		return "resource uses for_each, outside the v1 parser subset (CLAUDE.md §15)"
	default:
		return core.DynamicBlockReason
	}
}

// buildCapability populates capability fields from the resource's parsed literal
// attributes: present in the source -> the value is used (Kind stated, at the node
// level — see the limitation note below). Absent -> the field is left nil, REGARDLESS
// of whether the mapping declares on_absent=assumed or on_absent=not_assessable.
//
// DELIBERATE SCOPE LIMIT, not an oversight: PC-13's mapping data DOES carry a
// doc-verified default for several assumed fields (e.g. ALB idle_timeout=60s), but this
// builder does not synthesize that default into the IR. Reason: core.Node carries one
// Provenance for the WHOLE node (a v1 simplification contracts/CHANGELOG.md already
// names as open), not one per capability field. Writing an assumed default into a node
// whose OTHER fields are genuinely stated would force that node's single Provenance.Kind
// to claim "stated" for a value that is actually "assumed" — exactly the I2 violation
// per-field provenance exists to prevent. Applying assumed defaults correctly requires
// the per-field provenance PC-11's fuller IR design is already tracked as owning; doing
// it here first would be solving the same problem twice, incompatibly. The mapping data
// itself remains a real, inspectable, doc-verified artifact in the meantime — see
// providers/aws's own tests.
func buildCapability(r ParsedResource, mapping providers.ResourceMapping) *core.CapabilityModel {
	if len(mapping.Capabilities) == 0 && mapping.Failover == nil {
		return nil
	}
	cap := &core.CapabilityModel{}
	anySet := false

	for _, c := range mapping.Capabilities {
		val, present := r.Attributes[c.SourceAttribute]
		if !present {
			continue // not_assessable and assumed are both represented the same way
			// at the CapabilityModel field level today: the field is nil either way.
			// The distinction PC-13 asks for (assumed carries a documented default)
			// lives in the mapping data itself (inspectable via the registry), not
			// duplicated onto every Node — see the note in the doc comment above.
		}
		anySet = true
		assignCapabilityField(cap, c.Field, val)
	}

	if mapping.Failover != nil {
		if rm, fm := deriveFailover(r, *mapping.Failover); rm != nil {
			cap.ReplicationMode = rm
			cap.FailoverMechanism = fm
			anySet = true
		}
	}

	if !anySet {
		return nil
	}
	return cap
}

// deriveFailover applies one resource type's FailoverMapping (PC-22, providers/aws/
// mapping.go) against its parsed attributes. Absence of the source attribute is always
// not_assessable (nil, nil) — no assumed-default path exists here, matching
// buildCapability's own established restraint for every other field (see its doc
// comment above). A present-but-FALSE value always yields core.FailoverMechanismNone
// for BOTH outputs — a structural fact true regardless of provider ("no failover
// mechanism was declared"), hardcoded here rather than left as freely-typed YAML data,
// specifically to avoid reintroducing the exact sentinel-drift bug PC-14 already found
// and fixed once (see that constant's own doc comment in core/internal/analyse).
func deriveFailover(r ParsedResource, m providers.FailoverMapping) (replicationMode, failoverMechanism *string) {
	val, present := r.Attributes[m.SourceAttribute]
	if !present {
		return nil, nil
	}
	enabled, ok := val.(bool)
	if !ok {
		return nil, nil
	}
	if !enabled {
		none := core.FailoverMechanismNone
		return &none, &none
	}
	rm, fm := m.WhenEnabled.ReplicationMode, m.WhenEnabled.FailoverMechanism
	return &rm, &fm
}

// assignCapabilityField writes a mapped literal value into CapabilityModel's matching
// field by name. This is the one place resource-shape knowledge and CapabilityModel's
// shape meet — necessarily some code, since Go has no data-driven struct-field-by-
// string-name assignment without reflection, which would be a worse trade for a fixed,
// small field set than a plain switch.
func assignCapabilityField(cap *core.CapabilityModel, field string, val any) {
	s, ok := val.(string)
	if !ok {
		s = fmt.Sprintf("%v", val)
	}
	switch field {
	case "replication_mode":
		cap.ReplicationMode = &s
	case "failover_mechanism":
		cap.FailoverMechanism = &s
	case "failover_time_class":
		cap.FailoverTimeClass = &s
	case "backup_semantics", "backup_retention_period_days":
		cap.BackupSemantics = &s
	case "encryption_mechanism", "server_side_encryption", "storage_encrypted",
		"secrets_envelope_encryption", "transit_encryption_enabled", "at_rest_encryption_enabled":
		cap.EncryptionMechanism = &s
	case "key_ownership":
		cap.KeyOwnership = &s
	case "multi_az_implementation", "multi_az", "automatic_failover_enabled":
		cap.MultiAZImplementation = &s
	case "maintenance_behaviour":
		cap.MaintenanceBehaviour = &s
	// Fields with no direct CapabilityModel slot (deletion_protection, internal,
	// idle_timeout_seconds, control_plane_public_access, control_plane_private_access,
	// visibility_timeout_seconds, evaluate_target_health, routing_policy, scope,
	// default_action, trust_policy_present) are intentionally not mapped onto
	// CapabilityModel's fixed field set — PRD §4's own capability list (replication
	// mode, failover, backup, encryption, key ownership, multi-AZ, maintenance) does not
	// name a slot for them. They remain fully captured in RawAttributes instead ("raw
	// provider attributes are additionally retained for attribute-level compliance
	// checks" — PRD §4), not lost.
	default:
	}
}

// buildEdges walks references FROM each mapped, node-producing resource. Association-
// style resources (aws_wafv2_web_acl_association and any future equivalent) are
// handled separately by buildMappedEdge via providers/aws.EdgeMapping, since they
// produce no node of their own to walk references from — see the Ingest loop above.
//
// Remaining known limit of the EdgeMapping mechanism itself: soleReference requires
// exactly one reference per declared attribute, so an association attribute holding a
// LIST of targets (rather than a single reference) would not currently produce any
// edge at all — silently, from this function's point of view, though EdgeOnlyResource.
// Produced==false does make it visible in Result. Not a case golden/aws exercises
// today; worth a test the day a resource type that needs it is added.
func buildEdges(parsed []ParsedResource, byKey map[string]ParsedResource, registry providers.Registry, ownedRouteRefs map[string]bool) []core.Edge {
	var edges []core.Edge
	for _, r := range parsed {
		mapping, mapped := registry.Lookup(r.Type)
		if !mapped {
			continue // an edge FROM an out-of-vocabulary resource has no node to attach to
		}
		if mapping.IsEdgeMapping() {
			continue // this resource produces no node of its own — see buildMappedEdge,
			// which handles its references separately. Without this check, an
			// edge-only resource's references were being walked as if it were a real
			// node source, producing edges FROM a node ID that was never added to
			// IR.Nodes at all — caught by hand-verifying a generated fixture exactly
			// as PC-15's Conversation requires, not by a test that assumed the output
			// was already correct.
		}
		for _, ref := range r.References {
			// PC-111: a route table's own gateway_id/nat_gateway_id reference is
			// already accounted for as a real routes_to edge (with destination CIDR
			// data this generic walk cannot express) by buildRouteEdges — skip it here
			// so the same relationship doesn't ALSO appear as a second, data-less
			// depends_on edge.
			if ownedRouteRefs[r.Key()+"\x00"+ref.Key()] {
				continue
			}
			target, exists := byKey[ref.Key()]
			resolution := core.ResolutionKnown
			reason := ""
			if !exists {
				resolution = core.ResolutionUnresolved
				reason = "references " + ref.Key() + ", a declaration not present in the bundle (PRD §4)"
			} else if targetMapping, targetMapped := registry.Lookup(target.Type); !targetMapped || targetMapping.IsEdgeMapping() {
				// Target exists in the bundle but is outside the golden vocabulary —
				// a real, present resource, just not one with a canonical node yet.
				// Not a dangling reference (PRD §4's specific unresolved definition),
				// so this is its own edge case: skip the edge rather than pointing it
				// at a node that doesn't exist, tracked instead via OutOfVocabulary.
				continue
			}

			// PC-78: the edge type is the TARGET node type's own declared
			// ReferenceEdgeType (e.g. a subnet says references to it are
			// containment), not always depends_on. Defaults to depends_on when the
			// target mapping doesn't set one — the long-standing behavior for the
			// original 8 golden types, unchanged.
			edgeType := core.EdgeTypeDependsOn
			if exists {
				if targetMapping, ok := registry.Lookup(target.Type); ok && targetMapping.ReferenceEdgeType != "" {
					edgeType = targetMapping.ReferenceEdgeType
				}
			}

			prov := core.NewProvenance(core.KindStated, sourceRef(r))
			if reason != "" {
				prov = prov.WithReason(reason)
			}
			edges = append(edges, core.Edge{
				ID:         r.Key() + "->" + ref.Key(),
				Type:       edgeType,
				From:       r.Key(),
				To:         ref.Key(),
				Resolution: resolution,
				Provenance: prov,
			})
		}
	}
	return edges
}

func sourceRef(r ParsedResource) string {
	return fmt.Sprintf("%s:%d:%s", r.SourceFile, r.SourceLine, r.Key())
}

// contentHash is Design §5's "version hash" — a deterministic content hash so two IR
// documents can be compared for identity independent of VersionNumber bookkeeping.
// Nodes/edges are already sorted by ID before this is called, so the hash does not
// depend on parse order (CLAUDE.md §23: determinism, always).
func contentHash(nodes []core.Node, edges []core.Edge) string {
	buf, _ := json.Marshal(struct {
		Nodes []core.Node `json:"nodes"`
		Edges []core.Edge `json:"edges"`
	}{nodes, edges})
	sum := sha256.Sum256(buf)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// dedupeIdenticalEdges drops a second edge with the same type, endpoints and no per-edge
// data (PC-151: aws_main_route_table_association restates the containment the route
// table's own vpc_id already gave it). Edges that carry data (routes) are never merged, nor are two
// connections with different purposes.
func dedupeIdenticalEdges(edges []core.Edge) []core.Edge {
	seen := map[string]bool{}
	out := edges[:0]
	for _, e := range edges {
		if len(e.RawAttributes) == 0 {
			key := string(e.Type) + "\x00" + e.From + "\x00" + e.To + "\x00" + string(e.Purpose)
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		out = append(out, e)
	}
	return out
}
