package ingest

import (
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"preflight/core"
	"preflight/providers"
)

// serviceEndpointFacts is what core reads about a private endpoint (core.ServiceEndpointAttr). service is "" when the
// design does not say, or when ingest could not read it, which is then in the unresolved inputs.
func serviceEndpointFacts(m *providers.ServiceEndpointMapping, service, kind string, usualName bool) map[string]any {
	facts := map[string]any{"kind": kind, "usual_name": "no"}
	if k, ok := m.Kind.Values[kind]; ok {
		facts["kind"] = k
	}
	if usualName {
		facts["usual_name"] = "yes"
	}
	if service != "" {
		facts["service"] = service
	}
	return facts
}

// stampServiceEndpoints records on every private endpoint which service it is for, which calls it takes, and its own
// policy, which can be stated on it or in a resource of its own.
func (s *unresolvedStamper) stampServiceEndpoints(parsed []ParsedResource) {
	policies := map[string]string{} // endpoint -> the resource its policy was read from
	attach := func(endpoint string, r ParsedResource, attr string) {
		if first, twice := policies[endpoint]; twice {
			s.add(endpoint, core.AffectsResourcePolicy, r.Key()+" and "+first+" both state a policy")
			return
		}
		policies[endpoint] = r.Key()
		doc, readable, why := readPolicyAttribute(r, attr, r.Key(), s.byKey)
		if !readable {
			s.add(endpoint, core.AffectsResourcePolicy, r.Key()+": "+why)
			return
		}
		s.nodes[s.byID[endpoint]].IAMResourcePolicy = &doc
	}
	byPolicyType := map[string]providers.EndpointPolicyResource{}
	for _, r := range parsed {
		mapping, _ := s.reg.Lookup(r.Type)
		m := mapping.ServiceEndpoint
		if _, isNode := s.byID[r.Key()]; m == nil || !isNode {
			continue
		}
		byPolicyType[m.PolicyResource.Type] = m.PolicyResource

		service := ""
		if expr, declared := r.Exprs[m.Service.Attribute]; declared {
			var problem string
			if service, problem = endpointService(templateText(expr), m.Service.Prefix); problem != "" {
				s.add(r.Key(), core.AffectsServiceEndpoint, m.Service.Attribute+": "+problem)
			}
		}
		if _, declared := r.AttrInfo[m.OtherRegion]; declared {
			s.add(r.Key(), core.AffectsServiceEndpoint, m.OtherRegion+": "+otherRegion)
		}
		kind := m.Kind.Default
		if v, ok := r.Attributes[m.Kind.Attribute].(string); ok {
			kind = v
		} else if _, declared := r.AttrInfo[m.Kind.Attribute]; declared {
			kind = "" // unresolved_matters says so
		}
		usual := m.UsualName.Default
		if v, ok := r.Attributes[m.UsualName.Attribute]; ok {
			usual = isTrue(v)
		}
		if usual && m.UsualName.OutsideOnly != "" {
			block, name, _ := strings.Cut(m.UsualName.OutsideOnly, ".")
			for _, b := range r.NestedBlocks[block] {
				usual = usual && !isTrue(b.Attributes[name])
			}
			if len(r.NestedBlocks[block]) == 0 && slices.Contains(m.UsualName.OutsideOnlyUnlessStated, service) {
				usual = false
			}
		}
		s.nodes[s.byID[r.Key()]].RawAttributes[core.ServiceEndpointAttr] = serviceEndpointFacts(m, service, kind, usual)
		if _, declared := r.AttrInfo[m.Policy]; declared {
			attach(r.Key(), r, m.Policy)
		}
	}
	for _, r := range parsed {
		p, ok := byPolicyType[r.Type]
		if !ok {
			continue
		}
		owner := r.AttrInfo[p.Endpoint]
		if s.relationshipProblem(owner) != "" || len(owner.Refs) != 1 {
			// It cannot be put on any endpoint, so it may belong to any of them.
			s.addAll(func(n core.Node) bool { return n.RawAttributes["network_role"] == core.NetworkRoleServiceEndpoint },
				core.AffectsResourcePolicy, r.Key()+": the endpoint it belongs to could not be read")
			continue
		}
		attach(owner.Refs[0].Key(), r, p.Policy)
	}
}

const otherRegion = "it is for the service in a region of its own, and whether these calls go to that region is not known"

func isTrue(v any) bool { return v == true || v == "true" }

// unreadPart stands for the parts of a text that only Terraform can work out.
const unreadPart = "\x00"

// templateText is a text as it is written, such as "com.amazonaws.${var.region}.s3", with its unknown parts marked.
func templateText(expr hcl.Expression) string {
	template, ok := expr.(*hclsyntax.TemplateExpr)
	if !ok {
		return unreadPart
	}
	var out strings.Builder
	for _, part := range template.Parts {
		text := unreadPart
		if l, ok := part.(*hclsyntax.LiteralValueExpr); ok && l.Val.Type() == cty.String && l.Val.IsKnown() && !l.Val.IsNull() {
			text = l.Val.AsString()
		}
		out.WriteString(text)
	}
	return out.String()
}

// endpointService takes the service out of the name of an endpoint service: the prefix, a region, then the service. The
// region may be unknown, because a call and an endpoint in one VPC are in one region.
func endpointService(name, prefix string) (service, problem string) {
	rest, ours := strings.CutPrefix(name, prefix)
	region, service, whole := strings.Cut(rest, ".")
	switch {
	case ours && whole && region != "" && service != "" && !strings.Contains(service, unreadPart):
		return service, ""
	case strings.Contains(name, unreadPart):
		return "", "the part that names the service is not a static value (a variable, function or expression)"
	}
	return "", name + " is not in the form of a name of the provider's own services, so which service it is for is not known"
}

// StatedNameSetting is what a drawn network says about one of its name settings, once per different answer. Designs drawn
// before service_settings existed state it among the capabilities, which are the arguments an export writes.
func StatedNameSetting(n core.CanvasNode, attribute string) []string {
	var out []string
	for _, place := range []map[string]string{n.ServiceSettings, n.Sizing, n.Capability} {
		if v := strings.ToLower(strings.TrimSpace(place[attribute])); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// stampCanvasServiceEndpoints does the same for the private endpoints of a drawn design, which states the facts in
// service_settings under the names Terraform has for them. What the design leaves out is "not stated", never the default
// Terraform would take: nobody chose it here. The same goes for what names need in a drawn VPC.
func stampCanvasServiceEndpoints(nodes []core.Node, edges []core.Edge, doc core.CanvasDocument, registry providers.Registry) {
	s := newUnresolvedStamper(nodes, nil, registry)
	inTable := map[string]bool{}
	for _, e := range edges {
		if to, ok := s.byID[e.To]; ok && e.Type == core.EdgeTypeDependsOn && nodes[to].RawAttributes["network_role"] == "route_table" {
			inTable[e.From] = true
		}
	}
	drawn := slices.ContainsFunc(nodes, func(n core.Node) bool { return n.RawAttributes["network_role"] == core.NetworkRoleServiceEndpoint })
	for i, n := range doc.Nodes {
		mapping, ok := canvasServiceMapping(registry, n.ServiceID, n.Type)
		if !ok {
			continue
		}
		settings := CanvasServiceSettings(n, mapping)
		nodes[i].RawAttributes = stampNameLookup(nodes[i].RawAttributes, mapping, func(s providers.NameLookupSetting) string {
			switch stated := StatedNameSetting(n, s.Attribute); {
			case len(stated) > 1:
				return core.NameLookupContradicted
			case len(stated) == 0 && drawn:
				return core.NameLookupNotStated // it only matters for an endpoint
			case len(stated) == 0 || stated[0] == "true":
				return ""
			case stated[0] == "false":
				return core.NameLookupOff
			}
			return core.NameLookupUnread
		})
		m := mapping.ServiceEndpoint
		if m == nil {
			continue
		}
		unstated := func(what string) {
			s.add(n.ID, core.AffectsServiceEndpoint, "the design does not say "+what)
		}
		service := settings[m.Service.Attribute]
		switch {
		case service == "":
			unstated("which service it is for")
		case strings.Contains(service, m.Service.Prefix):
			var problem string
			if service, problem = endpointService(service, m.Service.Prefix); problem != "" {
				s.add(n.ID, core.AffectsServiceEndpoint, problem)
			}
		}
		if settings[m.OtherRegion] != "" {
			s.add(n.ID, core.AffectsServiceEndpoint, m.OtherRegion+": "+otherRegion)
		}
		kind, usual := settings[m.Kind.Attribute], settings[m.UsualName.Attribute]
		switch m.Kind.Values[kind] {
		case core.EndpointKindRoute:
			if !inTable[n.ID] {
				unstated("which route tables it is in")
			}
		case core.EndpointKindAddress:
			if usual != "true" && usual != "false" {
				unstated("whether calls to the usual name of the service go to it")
			}
		default:
			if kind == "" {
				unstated("which type of endpoint it is")
			}
		}
		if text := settings[m.Policy]; text != "" {
			if policy, err := parsePolicyDocument(n.ID, text, core.NewProvenance(core.KindStated, "canvas")); err == nil {
				nodes[i].IAMResourcePolicy = &policy
			} else {
				s.add(n.ID, core.AffectsResourcePolicy, "it is not a policy document in JSON")
			}
		}
		if nodes[i].RawAttributes == nil {
			nodes[i].RawAttributes = map[string]any{}
		}
		nodes[i].RawAttributes[core.ServiceEndpointAttr] = serviceEndpointFacts(m, service, kind, usual == "true")
	}
}
