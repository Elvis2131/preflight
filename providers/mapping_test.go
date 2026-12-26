package providers

import (
	"testing"

	"preflight/core"
)

// TestValidate_RejectsCapabilityFieldWithNoOnAbsent is PC-13's second acceptance
// criterion, relocated here (PC-22) when validate() moved from providers/aws into
// this shared package — it tests the schema's own validation rule, not anything
// AWS-specific, so it belongs where that rule is actually declared.
func TestValidate_RejectsCapabilityFieldWithNoOnAbsent(t *testing.T) {
	invalid := ResourceMapping{
		ResourceType: "test_widget",
		NodeType:     "compute",
		Capabilities: []CapabilityMapping{
			{Field: "some_field", SourceAttribute: "some_attr"}, // OnAbsent left zero-value
		},
	}
	if err := invalid.validate(); err == nil {
		t.Fatal("expected validate() to reject a capability field with no on_absent tag")
	}
}

// TestValidate_AcceptsA9thResourceTypeWithZeroSpecialCasing is PC-13's third
// acceptance criterion, relocated here for the same reason as above: the schema
// itself must accept any provider's Nth resource type shaped like the first 8,
// without any special-casing keyed to a specific resource type. The structural half
// of this criterion (core/internal/analyse imports no providers package at all)
// stays in providers/aws/mapping_test.go, since it inspects analyse's own source, not
// this schema.
func TestValidate_AcceptsA9thResourceTypeWithZeroSpecialCasing(t *testing.T) {
	ninth := ResourceMapping{
		ResourceType: "test_widget",
		NodeType:     "compute",
		Capabilities: []CapabilityMapping{
			{Field: "widget_size", SourceAttribute: "size", OnAbsent: OnAbsentNotAssessable},
		},
		CapabilityLevel: core.CapabilityConfiguration,
		LocalCoverage:   LocalAPIOnly,
	}
	if err := ninth.validate(); err != nil {
		t.Fatalf("a 9th mapping, shaped exactly like any real one, failed validation: %v", err)
	}
	reg := Registry{ninth.ResourceType: ninth}
	if _, ok := reg.Lookup("test_widget"); !ok {
		t.Fatal("Lookup failed for a dynamically-added 9th mapping")
	}
}

// TestValidate_RejectsCapabilityLevelAboveTheRealCeiling is PC-107's own negative
// control: a mapping claiming more than core.MaxImplementedCapabilityLevel actually
// implements for its node_type must be refused at validate() time, not silently
// accepted — proving the ceiling enforcement in mapping.go's validate() is real, not
// vacuous.
func TestValidate_RejectsCapabilityLevelAboveTheRealCeiling(t *testing.T) {
	// "compute"'s own ceiling is core.CapabilityConfiguration (no dedicated engine
	// exists for it yet) — claiming FAILURE_SIMULATION must be refused.
	overclaiming := ResourceMapping{
		ResourceType:    "test_widget",
		NodeType:        "compute",
		CapabilityLevel: core.CapabilityFailureSimulation,
	}
	if err := overclaiming.validate(); err == nil {
		t.Fatal("expected validate() to reject a capability_level above the real ceiling for its node_type")
	}
}

// TestValidate_RejectsMissingCapabilityLevel is PC-107's own first acceptance
// criterion in miniature: every node mapping must declare a capability_level.
func TestValidate_RejectsMissingCapabilityLevel(t *testing.T) {
	missing := ResourceMapping{ResourceType: "test_widget", NodeType: "compute"}
	if err := missing.validate(); err == nil {
		t.Fatal("expected validate() to reject a node mapping with no capability_level")
	}
}

// TestValidate_RejectsCapabilityLevelOnAnEdgeMapping proves the mutual-exclusion the
// other direction: an edge mapping (which produces no node) must not declare one.
func TestValidate_RejectsCapabilityLevelOnAnEdgeMapping(t *testing.T) {
	edge := ResourceMapping{
		ResourceType:    "test_widget_assoc",
		Edge:            &EdgeMapping{Type: core.EdgeTypeDependsOn, FromAttribute: "a", ToAttribute: "b"},
		CapabilityLevel: core.CapabilityConfiguration,
	}
	if err := edge.validate(); err == nil {
		t.Fatal("expected validate() to reject a capability_level on an edge mapping")
	}
}

// TestValidate_MultiSourceFieldNeedsExactlyOneEmit (PC-164): a field read from two
// source_attributes must say which one the generator writes, or generation would
// depend on YAML order.
func TestValidate_MultiSourceFieldNeedsExactlyOneEmit(t *testing.T) {
	m := func(emitA, emitB bool) ResourceMapping {
		return ResourceMapping{
			ResourceType: "test_queue",
			NodeType:     "queue/stream",
			Capabilities: []CapabilityMapping{
				{Field: "server_side_encryption", SourceAttribute: "a", OnAbsent: OnAbsentNotAssessable, Emit: emitA},
				{Field: "server_side_encryption", SourceAttribute: "b", OnAbsent: OnAbsentNotAssessable, Emit: emitB},
			},
			CapabilityLevel: core.CapabilityConfiguration,
			LocalCoverage:   LocalAPIOnly,
		}
	}
	if err := m(false, false).validate(); err == nil {
		t.Error("two sources with no emit: expected an error")
	}
	if err := m(true, true).validate(); err == nil {
		t.Error("two sources both marked emit: expected an error")
	}
	if err := m(true, false).validate(); err != nil {
		t.Errorf("two sources, one emit: %v", err)
	}
}

// PC-178: every node mapping declares how much of the service the local lab can
// exercise; an edge mapping, which has no service to cover, may not.
func TestValidate_LocalCoverage(t *testing.T) {
	base := ResourceMapping{ResourceType: "test_widget", NodeType: "compute", CapabilityLevel: core.CapabilityConfiguration}
	if err := base.validate(); err == nil {
		t.Error("a node mapping with no local_coverage was accepted")
	}
	bad := base
	bad.LocalCoverage = "mostly_works"
	if err := bad.validate(); err == nil {
		t.Error("an undefined local_coverage value was accepted")
	}
	for _, c := range []LocalCoverage{LocalNotEmulated, LocalAPIOnly, LocalRealBackend} {
		ok := base
		ok.LocalCoverage = c
		if err := ok.validate(); err != nil {
			t.Errorf("local_coverage %q refused: %v", c, err)
		}
	}
	unprobed := base
	unprobed.LocalCoverageUnprobed = "nobody has run a probe"
	if err := unprobed.validate(); err != nil {
		t.Errorf("a mapping that says nothing was observed was refused: %v", err)
	}
	unprobed.LocalCoverage = LocalAPIOnly
	if err := unprobed.validate(); err == nil {
		t.Error("a mapping that was both probed and not was accepted")
	}
	edge := ResourceMapping{
		ResourceType:  "test_widget_assoc",
		Edge:          &EdgeMapping{Type: core.EdgeTypeDependsOn, FromAttribute: "a", ToAttribute: "b"},
		LocalCoverage: LocalAPIOnly,
	}
	if err := edge.validate(); err == nil {
		t.Error("local_coverage on an edge mapping was accepted")
	}
}

// Only real_backend may produce a live pass or fail: api_only and not_emulated must not
// (PC-172 and PC-174 depend on this, so it is pinned here, at the type).
func TestLocalCoverage_OnlyRealBackendAllowsALiveVerdict(t *testing.T) {
	for c, want := range map[LocalCoverage]bool{LocalRealBackend: true, LocalAPIOnly: false, LocalNotEmulated: false, "": false, "bogus": false} {
		if got := c.AllowsLiveVerdict(); got != want {
			t.Errorf("%q.AllowsLiveVerdict() = %v, want %v", c, got, want)
		}
	}
}

// A declared public-address flag is a fact a verdict rests on, so it must be complete and cited, and a
// value ingest cannot read must be recorded rather than read as "not declared".
func TestValidate_PublicAddressFlag(t *testing.T) {
	yes := true
	base := func() ResourceMapping {
		return ResourceMapping{
			ResourceType: "x_lb", NodeType: core.NodeTypeLoadBalancer, CapabilityLevel: core.CapabilityRequestSimulation, LocalCoverage: LocalAPIOnly,
			PublicAddressModel: PublicAddressDeclaredFlag,
			PublicAddressFlag:  &PublicAddressFlag{Attribute: "open", PublicWhen: &yes, WhenUndeclared: "why", Rule: "source"},
			UnresolvedMatters:  []UnresolvedMatter{{Attribute: "open", Affects: core.AffectsExposure, Value: true}},
		}
	}
	if err := base().validate(); err != nil {
		t.Fatalf("a complete flag was rejected: %v", err)
	}
	for name, breakIt := range map[string]func(*ResourceMapping){
		"unknown model":              func(m *ResourceMapping) { m.PublicAddressModel = "guess" },
		"model without its flag":     func(m *ResourceMapping) { m.PublicAddressFlag = nil },
		"flag without its model":     func(m *ResourceMapping) { m.PublicAddressModel = "" },
		"no attribute":               func(m *ResourceMapping) { m.PublicAddressFlag.Attribute = "" },
		"no value that means public": func(m *ResourceMapping) { m.PublicAddressFlag.PublicWhen = nil },
		"no reason when undeclared":  func(m *ResourceMapping) { m.PublicAddressFlag.WhenUndeclared = "" },
		"no source":                  func(m *ResourceMapping) { m.PublicAddressFlag.Rule = "" },
		"exception to no default": func(m *ResourceMapping) {
			m.PublicAddressFlag.NoDefaultWhen = &DefaultException{Attribute: "kind", Value: "x", Reason: "why"}
		},
		"exception without a reason": func(m *ResourceMapping) {
			m.PublicAddressFlag.DefaultPublic = &yes
			m.PublicAddressFlag.NoDefaultWhen = &DefaultException{Attribute: "kind", Value: "x"}
		},
		"unreadable value untracked": func(m *ResourceMapping) { m.UnresolvedMatters = nil },
	} {
		m := base()
		breakIt(&m)
		if err := m.validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// What an endpoint is for decides whether a call gets through, so a value ingest cannot read must never look undeclared.
func TestValidate_ServiceEndpoint(t *testing.T) {
	base := func() ResourceMapping {
		e := &ServiceEndpointMapping{Policy: "policy", PolicyResource: EndpointPolicyResource{Type: "x_policy", Endpoint: "id", Policy: "policy"}, Citation: "the page says so", OtherRegion: "region"}
		e.Service.Attribute, e.Service.Prefix = "name", "x."
		e.Kind.Attribute, e.Kind.Values, e.Kind.Default = "kind", map[string]string{"Table": core.EndpointKindRoute}, "Table"
		e.UsualName.Attribute = "names"
		e.Service.Label, e.Kind.Label, e.UsualName.Label = "service", "kind", "names"
		e.MadeWith.SecurityGroup, e.MadeWith.RouteTable = "x_group", "x_table"
		matter := func(attribute string) UnresolvedMatter {
			return UnresolvedMatter{Attribute: attribute, Affects: core.AffectsServiceEndpoint, Value: true}
		}
		return ResourceMapping{ResourceType: "x_endpoint", NodeType: core.NodeTypeNetworkBoundary, CapabilityLevel: core.CapabilityConfiguration,
			LocalCoverage: LocalAPIOnly, NetworkRole: core.NetworkRoleServiceEndpoint, ServiceEndpoint: e, UnresolvedMatters: []UnresolvedMatter{matter("kind"), matter("names")}}
	}
	if err := base().validate(); err != nil {
		t.Fatalf("a complete entry was refused: %v", err)
	}
	for name, breakIt := range map[string]func(*ResourceMapping){
		"role without the facts":       func(m *ResourceMapping) { m.ServiceEndpoint = nil },
		"facts without the role":       func(m *ResourceMapping) { m.NetworkRole = "" },
		"no service":                   func(m *ResourceMapping) { m.ServiceEndpoint.Service.Attribute = "" },
		"no other region":              func(m *ResourceMapping) { m.ServiceEndpoint.OtherRegion = "" },
		"no label":                     func(m *ResourceMapping) { m.ServiceEndpoint.Kind.Label = "" },
		"no citation":                  func(m *ResourceMapping) { m.ServiceEndpoint.Citation = "" },
		"no policy resource":           func(m *ResourceMapping) { m.ServiceEndpoint.PolicyResource.Type = "" },
		"nothing to make it with":      func(m *ResourceMapping) { m.ServiceEndpoint.MadeWith.RouteTable = "" },
		"unknown kind":                 func(m *ResourceMapping) { m.ServiceEndpoint.Kind.Values["Other"] = "tunnel" },
		"default that is no kind":      func(m *ResourceMapping) { m.ServiceEndpoint.Kind.Default = "Other" },
		"unreadable would look unset":  func(m *ResourceMapping) { m.UnresolvedMatters = m.UnresolvedMatters[:1] },
		"unreadable setting untracked": func(m *ResourceMapping) { m.ServiceEndpoint.UsualName.OutsideOnly = "outside" },
	} {
		m := base()
		breakIt(&m)
		if err := m.validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	edge := ResourceMapping{ResourceType: "x_assoc", Edge: &EdgeMapping{Type: core.EdgeTypeDependsOn, FromAttribute: "a", ToAttribute: "b", Affects: core.AffectsServiceEndpoint, AffectsRole: "endpoint"}}
	if err := edge.validate(); err == nil {
		t.Error("an association that concerns an unknown role was accepted")
	}
}

// Whether names lead to a private endpoint is decided by two settings of the network, so a network has to name both.
func TestValidate_NameLookup(t *testing.T) {
	base := func() ResourceMapping {
		return ResourceMapping{ResourceType: "x_network", NodeType: core.NodeTypeNetworkBoundary, CapabilityLevel: core.CapabilityConfiguration, LocalCoverage: LocalAPIOnly, NetworkRole: "vpc",
			NameLookup: &NameLookupMapping{Resolution: NameLookupSetting{Attribute: "names", Label: "names", Default: true}, Hostnames: NameLookupSetting{Attribute: "hosts", Label: "host names"}, Citation: "the page says so"}}
	}
	if err := base().validate(); err != nil {
		t.Fatalf("a complete entry was refused: %v", err)
	}
	for name, breakIt := range map[string]func(*ResourceMapping){
		"a network without it": func(m *ResourceMapping) { m.NameLookup = nil },
		"no network":           func(m *ResourceMapping) { m.NetworkRole = "subnet" },
		"no resolution":        func(m *ResourceMapping) { m.NameLookup.Resolution.Attribute = "" },
		"no host names":        func(m *ResourceMapping) { m.NameLookup.Hostnames.Attribute = "" },
		"no words for a user":  func(m *ResourceMapping) { m.NameLookup.Hostnames.Label = "" },
		"no citation":          func(m *ResourceMapping) { m.NameLookup.Citation = "" },
	} {
		m := base()
		breakIt(&m)
		if err := m.validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Where a service runs is a provider fact, so it comes with its source and says exactly one thing.
func TestValidate_NoInternetAccess(t *testing.T) {
	matters := []UnresolvedMatter{{Attribute: "kind", Affects: core.AffectsInternetAccess, Value: true}}
	full := NoInternetAccess{Attribute: "kind", Value: "private", Citation: "the page says so"}
	mapping := func(x NoInternetAccess, m []UnresolvedMatter) ResourceMapping {
		return ResourceMapping{ResourceType: "x_gateway", NodeType: core.NodeTypeNetworkBoundary, CapabilityLevel: core.CapabilityConfiguration,
			LocalCoverage: LocalAPIOnly, NoInternetAccess: &x, UnresolvedMatters: m}
	}
	if err := mapping(full, matters).validate(); err != nil {
		t.Errorf("a complete entry was refused: %v", err)
	}
	for name, m := range map[string]ResourceMapping{
		"no attribute":                mapping(NoInternetAccess{Value: "private", Citation: "x"}, matters),
		"no value":                    mapping(NoInternetAccess{Attribute: "kind", Citation: "x"}, matters),
		"no citation":                 mapping(NoInternetAccess{Attribute: "kind", Value: "private"}, matters),
		"unreadable would look unset": mapping(full, nil),
	} {
		if err := m.validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestValidate_ZoneSpread(t *testing.T) {
	base := ResourceMapping{ResourceType: "test_widget", NodeType: "compute", CapabilityLevel: core.CapabilityConfiguration, LocalCoverage: LocalAPIOnly}
	for name, c := range map[string]struct {
		spread ZoneSpreadMapping
		ok     bool
	}{
		"always":             {ZoneSpreadMapping{Always: true, Citation: "docs"}, true},
		"single":             {ZoneSpreadMapping{Single: true, Citation: "docs"}, true},
		"when attribute":     {ZoneSpreadMapping{WhenAttribute: "ha", Label: "Standby", Citation: "docs"}, true},
		"when, unnamed":      {ZoneSpreadMapping{WhenAttribute: "ha", Citation: "docs"}, false},
		"no source":          {ZoneSpreadMapping{Always: true}, false},
		"says nothing":       {ZoneSpreadMapping{Citation: "docs"}, false},
		"says two":           {ZoneSpreadMapping{Always: true, WhenAttribute: "ha", Citation: "docs"}, false},
		"always, unless":     {ZoneSpreadMapping{Always: true, UnlessInSubnets: true, Citation: "docs"}, true},
		"single, unless":     {ZoneSpreadMapping{Single: true, UnlessInSubnets: true, Citation: "docs"}, false},
		"in classes":         {ZoneSpreadMapping{Always: true, Citation: "docs", InClasses: &ZoneClasses{Attribute: "class", SeveralZones: []string{"A"}}}, true},
		"single, in classes": {ZoneSpreadMapping{Single: true, Citation: "docs", InClasses: &ZoneClasses{Attribute: "class", SeveralZones: []string{"A"}}}, false},
		"no classes":         {ZoneSpreadMapping{Always: true, Citation: "docs", InClasses: &ZoneClasses{Attribute: "class"}}, false},
		"classes of no one":  {ZoneSpreadMapping{Always: true, Citation: "docs", InClasses: &ZoneClasses{Attribute: "class", SeveralZones: []string{"A"}, From: []string{"x"}}}, false},
	} {
		m := base
		m.ZoneSpread = &c.spread
		if err := m.validate(); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want accepted = %v", name, err, c.ok)
		}
	}
	edge := ResourceMapping{
		ResourceType: "test_widget_assoc",
		Edge:         &EdgeMapping{Type: core.EdgeTypeDependsOn, FromAttribute: "a", ToAttribute: "b"},
		ZoneSpread:   &ZoneSpreadMapping{Always: true, Citation: "docs"},
	}
	if err := edge.validate(); err == nil {
		t.Error("zone_spread on an edge mapping was accepted")
	}
}

func TestValidate_Workers(t *testing.T) {
	linked := WorkerSource{ResourceType: "test_group", OwnerAttribute: "widget", SubnetsAttribute: "subnets"}
	for name, c := range map[string]struct {
		workers WorkersMapping
		ok      bool
	}{
		"linked":               {WorkersMapping{From: []WorkerSource{linked}, Citation: "docs"}, true},
		"cannot be linked":     {WorkersMapping{From: []WorkerSource{{ResourceType: "test_group"}}, Citation: "docs"}, true},
		"no source":            {WorkersMapping{Citation: "docs"}, false},
		"no citation":          {WorkersMapping{From: []WorkerSource{linked}}, false},
		"no resource type":     {WorkersMapping{From: []WorkerSource{{OwnerAttribute: "widget", SubnetsAttribute: "subnets"}}, Citation: "docs"}, false},
		"owner but no subnets": {WorkersMapping{From: []WorkerSource{{ResourceType: "test_group", OwnerAttribute: "widget"}}, Citation: "docs"}, false},
	} {
		m := ResourceMapping{ResourceType: "test_widget", NodeType: "compute", CapabilityLevel: core.CapabilityConfiguration, LocalCoverage: LocalAPIOnly, Workers: &c.workers}
		if err := m.validate(); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want accepted = %v", name, err, c.ok)
		}
	}
	edge := ResourceMapping{
		ResourceType: "test_widget_assoc",
		Edge:         &EdgeMapping{Type: core.EdgeTypeDependsOn, FromAttribute: "a", ToAttribute: "b"},
		Workers:      &WorkersMapping{From: []WorkerSource{linked}, Citation: "docs"},
	}
	if err := edge.validate(); err == nil {
		t.Error("workers on an edge mapping was accepted")
	}
}

func TestValidate_ServiceSettings(t *testing.T) {
	mapping := func(s ...ServiceSettingSource) ResourceMapping {
		return ResourceMapping{ResourceType: "test_widget", NodeType: "compute", CapabilityLevel: core.CapabilityConfiguration, LocalCoverage: LocalAPIOnly, ServiceSettings: s}
	}
	good := ServiceSettingSource{Key: "engine", SourceAttribute: "engine", Default: "x", DefaultUnless: "y", Citation: "docs"}
	if err := mapping(good, ServiceSettingSource{Key: "deployment", Always: "nodes", Citation: "docs"}).validate(); err != nil {
		t.Fatalf("a well-formed mapping was refused: %v", err)
	}
	with := func(change func(*ServiceSettingSource)) ServiceSettingSource {
		s := good
		change(&s)
		return s
	}
	for name, m := range map[string]ResourceMapping{
		"no key":                       mapping(with(func(s *ServiceSettingSource) { s.Key = "" })),
		"no citation":                  mapping(with(func(s *ServiceSettingSource) { s.Citation = "" })),
		"nothing says where to read":   mapping(ServiceSettingSource{Key: "engine", Citation: "docs"}),
		"two places to read it from":   mapping(with(func(s *ServiceSettingSource) { s.Always = "x" })),
		"a default with no attribute":  mapping(ServiceSettingSource{Key: "engine", Always: "x", Default: "y", Citation: "docs"}),
		"an exception to no default":   mapping(with(func(s *ServiceSettingSource) { s.Default = "" })),
		"the same key twice":           mapping(good, good),
		"on a resource that is a link": {ResourceType: "test_link", Edge: &EdgeMapping{Type: core.EdgeTypeDependsOn, FromAttribute: "a", ToAttribute: "b"}, ServiceSettings: []ServiceSettingSource{good}},
	} {
		if err := m.validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
