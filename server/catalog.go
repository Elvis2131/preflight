// GET /catalog/services lists the services a design can name: how much Preflight knows about each, and the settings
// that change what it can connect to. It is read from the provider data (the resource mappings and ADR-010's service
// records), never an invented list. GET /catalog/coverage counts the same thing per cloud.
package server

import (
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"

	"preflight/core"
	"preflight/providers"
)

// ServiceCoverage is how much Preflight knows about a service (ADR-010).
type ServiceCoverage string

const (
	// CoverageListed: the name, nothing more.
	CoverageListed ServiceCoverage = "listed"
	// CoverageReviewed: what it can connect to is written down, with sources.
	CoverageReviewed ServiceCoverage = "reviewed"
	// CoverageSimulated: it has a resource mapping, so faults can be applied to it. That says nothing about its
	// connections, which ConnectionsReviewed does.
	CoverageSimulated ServiceCoverage = "simulated"
)

// ServiceCatalogEntry is one service a design can name.
type ServiceCatalogEntry struct {
	ResourceType string `json:"resource_type"`
	// NodeType, CapabilityLevel and LocalCoverage come from the resource mapping. They are absent when the service has
	// none, or one the canvas cannot author (ingest_only): its semantics would be lost, so it claims nothing here.
	NodeType        core.NodeType        `json:"node_type,omitempty"`
	CapabilityLevel core.CapabilityLevel `json:"capability_level,omitempty"`
	// LocalCoverage is how much of this service the local lab can exercise (PC-178):
	// not_emulated, api_only or real_backend. The palette and inspector badge it. Absent when nothing has been observed.
	LocalCoverage providers.LocalCoverage `json:"local_coverage,omitempty"`
	Coverage      ServiceCoverage         `json:"coverage" jsonschema:"enum=listed,enum=reviewed,enum=simulated"`
	// ConnectionsReviewed is separate because a simulated service is not always a reviewed one.
	ConnectionsReviewed bool `json:"connections_reviewed"`
	// Settings are the design choices that change what the service can connect to.
	Settings []ServiceSettingOption `json:"settings"`
	// AlsoCalled are other names of the service, so that a search finds it under an old one.
	AlsoCalled []string `json:"also_called,omitempty"`
	// SearchedAs are words people look for the service with, such as "bucket". They are not names of it.
	SearchedAs []string `json:"searched_as,omitempty"`
	// Availability is what the provider says about a service that it has ended, will end or has closed to new customers.
	// It is information: no answer about a design changes with it.
	Availability *ServiceAvailability `json:"availability,omitempty"`
	// OutsideNetwork is the pages that show the provider runs this service outside the design's network, so that it is in
	// no subnet. It is for the drawing. Absent when nothing is known about that.
	OutsideNetwork []core.ConnectionEvidence `json:"outside_network,omitempty"`
}

// ServiceAvailability is that in words, which stay true on any day.
type ServiceAvailability struct {
	// EndedOn is absent for a service that has not ended, and for one whose pages disagree about it.
	EndedOn string                    `json:"ended_on,omitempty" jsonschema:"format=date"`
	Summary string                    `json:"summary"`
	Note    string                    `json:"note,omitempty"`
	Sources []core.ConnectionEvidence `json:"sources"`
}

// ServiceSettingOption is one setting the design can state in a component's service_settings.
type ServiceSettingOption struct {
	Key    string                `json:"key"`
	Label  string                `json:"label"`
	Values []ServiceSettingValue `json:"values"`
	// SizingField is set when the canvas already asks for this as sizing. State it there: sizing wins.
	SizingField string `json:"sizing_field,omitempty"`
	// CapabilityField is set when older designs state this among the component's capabilities, which still counts. Read
	// it there too, and move it to service_settings when it is changed: a design that says two things is not checked.
	CapabilityField string `json:"capability_field,omitempty"`
	// InCapability is set when the design states this among the component's capabilities, under capability_field, and
	// nowhere else.
	InCapability bool `json:"in_capability,omitempty"`
}

// ServiceSettingValue is one choice.
type ServiceSettingValue struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// ListServiceCatalog lists every service the catalogue names and every resource mapping the canvas can author, sorted
// by resource_type (NFR-1). An edge mapping (e.g. aws_wafv2_web_acl_association) produces no component, so it is not one.
func ListServiceCatalog(registry providers.Registry, catalogue core.ServiceCatalogue) []ServiceCatalogEntry {
	ids := catalogue.IDs()
	for id, mapping := range registry {
		if _, listed := catalogue.Service(id); !listed && !mapping.IsEdgeMapping() && !mapping.IngestOnly {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)

	entries := make([]ServiceCatalogEntry, 0, len(ids))
	for _, id := range ids {
		service, _ := catalogue.Service(id)
		mapping, simulated := nodeMapping(registry, id)
		e := ServiceCatalogEntry{ResourceType: id, Coverage: CoverageListed, ConnectionsReviewed: service.Record != nil, Settings: settingOptions(service, mapping)}
		if m := mapping.ServiceEndpoint; m != nil && !mapping.IngestOnly {
			e.Settings = endpointSettings(catalogue, *m)
		}
		if m := mapping.ZoneSpread; m != nil && m.WhenAttribute != "" && !mapping.IngestOnly {
			option := onOrOff(m.WhenAttribute, m.Label)
			option.CapabilityField, option.InCapability = m.WhenAttribute, true
			e.Settings = append(e.Settings, option)
		}
		if m := mapping.NameLookup; m != nil && !mapping.IngestOnly {
			for _, s := range m.Settings() {
				option := onOrOff(s.Attribute, s.Label)
				option.CapabilityField = s.Attribute
				e.Settings = append(e.Settings, option)
			}
		}
		if e.ConnectionsReviewed {
			e.Coverage = CoverageReviewed
		}
		if simulated {
			e.Coverage = CoverageSimulated
			if !mapping.IngestOnly {
				e.NodeType, e.CapabilityLevel, e.LocalCoverage = mapping.NodeType, mapping.CapabilityLevel, mapping.LocalCoverage
			}
		}
		entries = append(entries, e)
	}
	return entries
}

func nodeMapping(registry providers.Registry, id string) (providers.ResourceMapping, bool) {
	mapping, ok := registry.Lookup(id)
	return mapping, ok && !mapping.IsEdgeMapping()
}

// settingOptions leaves out what the identity itself settles, e.g. the deployment of a serverless cache.
func settingOptions(service core.CatalogueService, mapping providers.ResourceMapping) []ServiceSettingOption {
	out := []ServiceSettingOption{}
	if service.Record == nil {
		return out
	}
	for _, s := range service.Record.Settings {
		if _, settled := service.States[s.Key]; settled {
			continue
		}
		o := ServiceSettingOption{Key: s.Key, Label: s.Label}
		for _, v := range s.Values {
			o.Values = append(o.Values, ServiceSettingValue{Value: v.Value, Label: v.Label})
		}
		for _, m := range mapping.ServiceSettings {
			if m.Key == s.Key {
				o.SizingField = m.CanvasSizing
			}
		}
		out = append(out, o)
	}
	return out
}

// endpointSettings are what a drawn private endpoint states: which service it is for, and which calls it takes. Ingest
// reads them under the same names.
func endpointSettings(catalogue core.ServiceCatalogue, m providers.ServiceEndpointMapping) []ServiceSettingOption {
	service := ServiceSettingOption{Key: m.Service.Attribute, Label: m.Service.Label}
	for _, id := range catalogue.IDs() {
		s, _ := catalogue.Service(id)
		if s.Record == nil || s.Record.Address == nil || s.Record.ID != id { // a variant of a service shares its record
			continue
		}
		for _, n := range s.Record.Address.Names {
			if n.RouteEndpoint || n.AddressEndpoint {
				service.Values = append(service.Values, ServiceSettingValue{Value: n.Name, Label: s.Name + " (" + n.Name + ")"})
			}
		}
	}
	slices.SortFunc(service.Values, func(a, b ServiceSettingValue) int { return strings.Compare(a.Label, b.Label) })
	kind := ServiceSettingOption{Key: m.Kind.Attribute, Label: m.Kind.Label}
	for _, word := range slices.Sorted(maps.Keys(m.Kind.Values)) {
		kind.Values = append(kind.Values, ServiceSettingValue{Value: word, Label: word})
	}
	return []ServiceSettingOption{service, kind, onOrOff(m.UsualName.Attribute, m.UsualName.Label)}
}

func onOrOff(key, label string) ServiceSettingOption {
	return ServiceSettingOption{Key: key, Label: label, Values: []ServiceSettingValue{{Value: "true", Label: "on"}, {Value: "false", Label: "off"}}}
}

// ListServiceCatalogHandler serves GET /catalog/services.
func ListServiceCatalogHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		listings, err := serviceListings()
		if err != nil {
			writeError(w, err)
			return
		}
		catalogHandler(func(registry providers.Registry, catalogue core.ServiceCatalogue) any {
			entries := ListServiceCatalog(registry, catalogue)
			for i := range entries {
				e, listing := &entries[i], listings[entries[i].ResourceType]
				e.AlsoCalled, e.SearchedAs, e.OutsideNetwork = listing.AlsoCalled, listing.SearchedAs, listing.OutsideNetwork
				if a := listing.Availability; a != nil {
					e.Availability = &ServiceAvailability{EndedOn: a.EndedOn, Summary: a.Summary, Note: a.Note, Sources: a.Sources}
				}
			}
			return entries
		})(w, r)
	}
}

// CloudCoverage counts the services of one cloud. The three claims are counted separately, because none implies the
// next, so one service can be in all three.
type CloudCoverage struct {
	Cloud     string `json:"cloud"`
	Listed    int    `json:"listed"`
	Reviewed  int    `json:"reviewed"`
	Simulated int    `json:"simulated"`
}

// CatalogCoverage counts what the catalogue holds, per cloud, sorted by cloud.
func CatalogCoverage(registry providers.Registry, catalogue core.ServiceCatalogue) []CloudCoverage {
	out := []CloudCoverage{}
	at := map[string]int{}
	for _, id := range catalogue.IDs() {
		service, _ := catalogue.Service(id)
		i, seen := at[service.Provider]
		if !seen {
			i = len(out)
			at[service.Provider] = i
			out = append(out, CloudCoverage{Cloud: service.Provider})
		}
		out[i].Listed++
		if service.Record != nil {
			out[i].Reviewed++
		}
		if _, simulated := nodeMapping(registry, id); simulated {
			out[i].Simulated++
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Cloud < out[j].Cloud })
	return out
}

// CatalogCoverageHandler serves GET /catalog/coverage.
func CatalogCoverageHandler() http.HandlerFunc {
	return catalogHandler(func(registry providers.Registry, catalogue core.ServiceCatalogue) any {
		return CatalogCoverage(registry, catalogue)
	})
}

func catalogHandler(answer func(providers.Registry, core.ServiceCatalogue) any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		registry, err := loadMergedRegistry()
		if err != nil {
			writeError(w, err)
			return
		}
		catalogue, err := serviceCatalogue()
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, answer(registry, catalogue))
	}
}

func catalogServicesAPI() map[string]any {
	return map[string]any{"get": map[string]any{
		"summary": "Every service a design can name, and how much Preflight knows about it",
		"description": "coverage is listed (only the name), reviewed (what it can connect to is written down, with sources) or simulated (faults can be applied to it). A simulated service is not always a reviewed one: connections_reviewed says whether questions about its connections can be answered. " +
			"settings are the design choices that change those answers, to be stated in a component's service_settings, in its sizing when sizing_field is set, or among its capabilities when in_capability is set. " +
			"availability is there for a service that the provider has ended, will end or has closed to new customers, with the pages that say so. It changes no other answer. " +
			"outside_network is there for a service that the provider runs outside the design's network, so that it is in no subnet, with the pages that show it. Without it nothing is claimed.",
		"responses": map[string]any{"200": jsonAnswer("The services, sorted by resource_type", map[string]any{"type": "array", "items": reflectSchema(ServiceCatalogEntry{})})},
	}}
}

func catalogCoverageAPI() map[string]any {
	return map[string]any{"get": map[string]any{
		"summary":     "How many services are listed, reviewed and simulated, per cloud",
		"description": "Three separate counts (ADR-010). One service can be in all three, and none of them implies the next.",
		"responses":   map[string]any{"200": jsonAnswer("The counts, sorted by cloud", map[string]any{"type": "array", "items": reflectSchema(CloudCoverage{})})},
	}}
}

// LocalCoverageEntry is one service's local-lab coverage (PC-178), keyed by resource type.
type LocalCoverageEntry struct {
	ResourceType  string                  `json:"resource_type"`
	LocalCoverage providers.LocalCoverage `json:"local_coverage"`
}

// ListLocalCoverage projects every node mapping's local_coverage, ingest-only mappings
// included. The service catalog claims nothing for those (the canvas cannot author them), but the
// palette still shows some of them from the AWS directory, and a service that is
// shown must say how much of it the local lab can exercise. Sorted by resource_type (NFR-1).
func ListLocalCoverage(registry providers.Registry) []LocalCoverageEntry {
	entries := make([]LocalCoverageEntry, 0, len(registry))
	for _, mapping := range registry {
		if mapping.IsEdgeMapping() || mapping.LocalCoverage == "" { // no probe has seen it (local_coverage_unprobed)
			continue
		}
		entries = append(entries, LocalCoverageEntry{ResourceType: mapping.ResourceType, LocalCoverage: mapping.LocalCoverage})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ResourceType < entries[j].ResourceType })
	return entries
}

// ListLocalCoverageHandler serves GET /catalog/local-coverage.
func ListLocalCoverageHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		registry, err := loadMergedRegistry()
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, ListLocalCoverage(registry))
	}
}
