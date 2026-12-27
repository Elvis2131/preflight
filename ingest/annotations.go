package ingest

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"preflight/core"
	"preflight/providers"
)

// BundleSchema is the value a generated bundle's local.preflight.schema carries
// (ADR-008 §2). Annotations are read only when this exact value is present, so a
// hand-written Terraform bundle is never reinterpreted.
const BundleSchema = "preflight-bundle/1"

// AnnotationNode is one local.preflight.nodes entry, keyed by resource address.
type AnnotationNode struct {
	ID     string            `json:"id"`
	Type   string            `json:"type"`
	Label  string            `json:"label"`
	Design map[string]string `json:"design"`
	// Settings are the service settings the design states and no resource argument can (core.CanvasNode.ServiceSettings).
	Settings []AnnotationSetting `json:"settings"`
	// Sizing are the sizes the design states and no resource argument can (core.CanvasNode.Sizing).
	Sizing []AnnotationSetting `json:"sizing"`
	// Derived are the arguments and settings Preflight worked out from the drawing, with the value it wrote. The design does not
	// state them.
	Derived map[string]string `json:"derived"`
	// Service is the service of a part that the provider data does not map, as the canvas names it. It is what makes such a
	// resource a part of the design when the code is read again (drawnNode).
	Service string `json:"service"`
	// Wrote are the arguments that a value of Design was written as, when none reads back under its name: capability key ->
	// argument -> value. A value counts as long as the code still says it (compare).
	Wrote map[string]map[string]string `json:"wrote"`
	// Beside are the addresses of resources that belong to this part and are read as a part of it.
	Beside []string `json:"beside"`
}

// AnnotationSetting is one stated setting. They are a list, not a map, because a design may name a setting with a
// word Terraform reserves ("for").
type AnnotationSetting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// AnnotationEdge is one local.preflight.edges entry; From/To are resource addresses.
type AnnotationEdge struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	From string `json:"from"`
	To   string `json:"to"`
	// Purpose is why the connection exists (core.CanvasEdge.Purpose). Empty when the design does not say.
	Purpose core.ConnectionPurpose `json:"purpose"`
	// By is the address of the resource that says in Terraform what this arrow says. The arrow counts as long as that resource is
	// there and names both of its ends (compare). Empty when no single resource says it.
	By string `json:"by"`
}

// Annotations is the decoded local.preflight value of a generated bundle.
type Annotations struct {
	Schema string                    `json:"schema"`
	Nodes  map[string]AnnotationNode `json:"nodes"`
	Edges  []AnnotationEdge          `json:"edges"`

	sourceFile string
	sourceLine int
}

// parseAnnotations returns the bundle's local.preflight value, or nil when the bundle
// carries none (or carries one with a schema this ingest does not know — ADR-008 §2).
func parseAnnotations(dir string) (*Annotations, error) {
	blocks, err := topLevelBlocks(dir, "locals")
	if err != nil {
		return nil, err
	}
	for _, block := range blocks {
		attr, ok := block.Body.Attributes["preflight"]
		if !ok {
			continue
		}
		path := attr.SrcRange.Filename
		val, diags := attr.Expr.Value(nil)
		if diags.HasErrors() {
			return nil, fmt.Errorf("ingest: %s:%d: local.preflight is not a literal value: %s", path, attr.SrcRange.Start.Line, diags.Error())
		}
		buf, err := ctyjson.Marshal(val, val.Type())
		if err != nil {
			return nil, fmt.Errorf("ingest: %s: local.preflight: %w", path, err)
		}
		var a Annotations
		if err := json.Unmarshal(buf, &a); err != nil {
			return nil, fmt.Errorf("ingest: %s: local.preflight does not match %s: %w", path, BundleSchema, err)
		}
		if a.Schema != BundleSchema {
			return nil, nil
		}
		for _, e := range a.Edges {
			if e.Purpose != "" && !e.Purpose.Known() {
				return nil, fmt.Errorf("ingest: %s: connection %q has the purpose %q, which is not one a connection can have", path, e.ID, string(e.Purpose))
			}
		}
		for addr, n := range a.Nodes {
			if n.Service != "" && !core.NodeType(n.Type).Known() {
				return nil, fmt.Errorf("ingest: %s: %s is a %q, which is not a kind of part a design has", path, addr, n.Type)
			}
			for _, s := range n.Settings {
				if blank(s.Key) {
					return nil, fmt.Errorf("ingest: %s: %s has a setting (%q) with no name", path, addr, s.Value)
				}
			}
		}
		a.sourceFile, a.sourceLine = path, attr.SrcRange.Start.Line
		return &a, nil
	}
	return nil, nil
}

// compare takes out what the code no longer says, because a person has changed it since it was written: a value whose arguments
// are others now, and an arrow whose resource is gone or leads elsewhere. It returns the resources that are still there and do
// not say what their arrow said. A new target is not read, because only the generator knows how such a resource says it.
func (a *Annotations) compare(byKey map[string]ParsedResource, registry providers.Registry) (changed []ParsedResource) {
	if a == nil {
		return nil
	}
	for address, n := range a.Nodes {
		r, ok := byKey[address]
		if !ok || len(n.Wrote) == 0 {
			continue
		}
		n.Design = maps.Clone(n.Design)
		for key, arguments := range n.Wrote {
			for argument, wrote := range arguments {
				if r.says(argument) != wrote || r.unread(argument) {
					delete(n.Design, key)
				}
			}
		}
		a.Nodes[address] = n
	}
	joins := func(r ParsedResource, e AnnotationEdge) bool {
		return a.names(r, e.From, byKey, registry) && a.names(r, e.To, byKey, registry)
	}
	addresses := slices.Sorted(maps.Keys(byKey))
	for i, e := range a.Edges {
		if r, there := byKey[e.By]; e.By == "" || there && joins(r, e) {
			continue
		}
		typ, _, _ := strings.Cut(e.By, ".")
		if at := slices.IndexFunc(addresses, func(address string) bool { return byKey[address].Type == typ && joins(byKey[address], e) }); at >= 0 {
			a.Edges[i].By = addresses[at]
		}
	}
	seen := map[string]bool{}
	a.Edges = slices.DeleteFunc(a.Edges, func(e AnnotationEdge) bool {
		if e.By == "" {
			return false
		}
		r, there := byKey[e.By]
		if there && joins(r, e) {
			return false
		}
		if there && !seen[e.By] {
			seen[e.By] = true
			changed = append(changed, r)
		}
		return true
	})
	return changed
}

// says is the value of an argument as text, or "" when it has none that can be read. "block.inner {}" is "{}" when the block has
// an inner one.
func (r ParsedResource) says(argument string) string {
	if v, ok := r.Attributes[argument]; ok {
		return fmt.Sprint(v)
	}
	if path, isBlock := strings.CutSuffix(argument, " {}"); isBlock {
		outer, inner, _ := strings.Cut(path, ".")
		for _, b := range r.NestedBlocks[outer] {
			if slices.Contains(b.Blocks, inner) {
				return "{}"
			}
		}
	}
	return ""
}

// unread reports whether an argument, or the block it is in, is declared and cannot be read.
func (r ParsedResource) unread(argument string) bool {
	info, declared := r.AttrInfo[argument]
	block, _, _ := strings.Cut(argument, ".")
	return declared && info.Shape != ShapeLiteral || r.DynamicBlocks[block]
}

// names reports whether r says something about the part at this address: it is the part, belongs to it, or refers to it, itself or
// through a resource that stands for the part.
func (a *Annotations) names(r ParsedResource, address string, byKey map[string]ParsedResource, registry providers.Registry) bool {
	if r.Key() == address || slices.Contains(a.Nodes[address].Beside, r.Key()) {
		return true
	}
	through := map[string]string{}
	refs := slices.Clone(r.References)
	mapping, mapped := registry.Lookup(r.Type)
	if !mapped {
		refs = append(refs, r.InnerReferences...)
	}
	for _, m := range mapping.StatesConnections {
		maps.Copy(through, m.From.Through)
		maps.Copy(through, m.To.Through)
	}
	return slices.ContainsFunc(refs, func(ref ResourceRef) bool {
		if attribute, standsFor := through[ref.ResourceType]; standsFor {
			if of, ok := soleReference(byKey[ref.Key()], attribute); ok {
				ref = of
			}
		}
		return ref.Key() == address
	})
}

// states reports whether an arrow of the design is what this resource says.
func (a *Annotations) states(address string) bool {
	return a != nil && slices.ContainsFunc(a.Edges, func(e AnnotationEdge) bool { return e.By == address })
}

// drawnNode is the part of the design that r was written for, when the provider data maps no resource of its type. Only a
// generated bundle has those. The part is the same as on the canvas: its service and what the design states. The arguments of
// the resource are not read.
func (a *Annotations) drawnNode(r ParsedResource, registry providers.Registry) (core.Node, bool) {
	if a == nil {
		return core.Node{}, false
	}
	ann, ok := a.Nodes[r.Key()]
	if !ok || ann.Service == "" {
		return core.Node{}, false
	}
	prov := core.NewProvenance(core.KindStated, sourceRef(r))
	n := fromCanvas(core.CanvasNode{ID: r.Key(), Type: core.NodeType(ann.Type), ServiceID: ann.Service, Capability: ann.Design}, registry, prov)
	if r.HasCount || r.HasForEach || r.HasDynamicBlock {
		n.Resolution, n.Provenance = core.ResolutionUnresolved, prov.WithReason(unresolvedConstructReason(r))
	}
	return n, true
}

// whole reports whether the resource with this address is a part of a drawing, and has every resource that was written beside it.
func (a *Annotations) whole(address string, byKey map[string]ParsedResource) bool {
	if a == nil {
		return false
	}
	n, ok := a.Nodes[address]
	return ok && !slices.ContainsFunc(n.Beside, func(beside string) bool { _, there := byKey[beside]; return !there })
}

// writtenBeside reports whether Preflight wrote the resource with this address beside a part that is still in the code.
func (a *Annotations) writtenBeside(address string, byKey map[string]ParsedResource) bool {
	if a == nil {
		return false
	}
	for part, n := range a.Nodes {
		if _, there := byKey[part]; there && slices.Contains(n.Beside, address) {
			return true
		}
	}
	return false
}

// topLevelBlocks returns every top-level block of the bundle of one kind ("locals", "module"), in file name
// order and then source order.
func topLevelBlocks(dir, kind string) ([]*hclsyntax.Block, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("ingest: read dir %s: %w", dir, err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".tf" {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(files)

	parser := hclparse.NewParser()
	var out []*hclsyntax.Block
	for _, path := range files {
		f, diags := parser.ParseHCLFile(path)
		if diags.HasErrors() {
			return nil, fmt.Errorf("ingest: parse %s: %s", path, diags.Error())
		}
		body, ok := f.Body.(*hclsyntax.Body)
		if !ok {
			continue
		}
		for _, block := range body.Blocks {
			if block.Type == kind {
				out = append(out, block)
			}
		}
	}
	return out, nil
}

// attributesNamingANode lists the facts stamped on a node that name another one, and the field that does.
var attributesNamingANode = map[string]string{
	core.UnmodelledLinksAttr: "peer",
	"security_group_rules":   "source_security_group",
}

// forgetDerived takes out the arguments that still have the value Preflight wrote from the drawing, so that a design reads the
// same drawn and exported. One that someone has changed since is theirs, and stays.
func forgetDerived(n *core.Node, derived map[string]string) {
	raw := maps.Clone(n.RawAttributes)
	for arg, wrote := range derived {
		if raw[arg] != wrote {
			continue
		}
		delete(raw, arg)
		if arg == trustPolicyArgument {
			n.IAMTrustPolicy = nil
		}
	}
	if len(derived) > 0 {
		n.RawAttributes = raw
	}
}

// applyAnnotations is ADR-008 §4: rename annotated nodes to their canvas IDs, add their
// design values, and add or retype annotated edges. It never removes a node, never
// overrides a resource argument, and never removes a relationship a real reference made.
func applyAnnotations(nodes []core.Node, edges []core.Edge, a *Annotations) ([]core.Node, []core.Edge) {
	rename := map[string]string{}
	exists := map[string]bool{}
	for i := range nodes {
		ann, ok := a.Nodes[nodes[i].ID]
		if ok && ann.ID != "" {
			rename[nodes[i].ID] = ann.ID
			nodes[i].ID = ann.ID
		}
		exists[nodes[i].ID] = true
		nodes[i].Sizing = annotateSizing(nodes[i].Sizing, ann.Sizing)
		forgetDerived(&nodes[i], ann.Derived)
		if !ok || len(ann.Design) == 0 {
			continue
		}
		if nodes[i].Capability == nil {
			nodes[i].Capability = &core.CapabilityModel{}
		}
		raw := make(map[string]any, len(nodes[i].RawAttributes)+len(ann.Design))
		for k, v := range nodes[i].RawAttributes {
			raw[k] = v
		}
		keys := make([]string, 0, len(ann.Design))
		for k := range ann.Design {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if _, real := nodes[i].RawAttributes[k]; real {
				continue // the resource argument wins over a possibly stale annotation
			}
			assignCapabilityField(nodes[i].Capability, k, ann.Design[k])
			raw[k] = ann.Design[k]
		}
		nodes[i].RawAttributes = raw
	}
	id := func(addr string) string {
		if to, ok := rename[addr]; ok {
			return to
		}
		return addr
	}
	for i := range edges {
		edges[i].From, edges[i].To = id(edges[i].From), id(edges[i].To)
	}
	for i := range nodes {
		for attr, field := range attributesNamingANode {
			entries, _ := nodes[i].RawAttributes[attr].([]map[string]any)
			for _, entry := range entries {
				if addr, ok := entry[field].(string); ok {
					entry[field] = id(addr)
				}
			}
		}
	}

	claimed := map[int]bool{} // a reference edge carries one canvas edge; a second annotation is added beside it
	for _, ae := range a.Edges {
		from, to := id(ae.From), id(ae.To)
		if !exists[from] || !exists[to] {
			continue // a stale annotation naming a resource no longer in the bundle
		}
		prov := core.NewProvenance(core.KindStated, fmt.Sprintf("%s:%d:%s", a.sourceFile, a.sourceLine, ae.From))
		retyped := false
		for i := range edges {
			// An attachment written for an arrow is that arrow. The drawing lists every target, so the connection no longer
			// says that others may be registered some other way.
			registered := core.EdgeType(ae.Type) == core.EdgeTypeRoutesTo && edges[i].RawAttributes["registration_scope"] == RegistrationScopeAttachments
			if !claimed[i] && edges[i].From == from && edges[i].To == to && (len(edges[i].RawAttributes) == 0 || registered) {
				edges[i].ID, edges[i].Type, edges[i].Purpose, edges[i].Provenance = ae.ID, core.EdgeType(ae.Type), ae.Purpose, prov
				edges[i].RawAttributes = nil
				claimed[i], retyped = true, true
				break
			}
		}
		if !retyped {
			claimed[len(edges)] = true // or the next annotation between the same two nodes would overwrite this one
			edges = append(edges, core.Edge{
				ID: ae.ID, Type: core.EdgeType(ae.Type), From: from, To: to, Purpose: ae.Purpose,
				Resolution: core.ResolutionKnown, Provenance: prov,
			})
		}
	}
	return nodes, edges
}
