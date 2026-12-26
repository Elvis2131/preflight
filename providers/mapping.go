// This file holds the mapping SCHEMA shared by every cloud provider's own mapping data
// (aws/, azure/) — PC-22's own groundwork, extracted from providers/aws (PC-13) before
// writing a single Azure mapping: ingest/build.go consumes ResourceMapping/Registry by
// type, and if aws/ and azure/ each defined their own independent copies of these
// types, ingest would need a parallel code path per provider (or the two schemas would
// risk drifting apart, exactly the class of bug this whole codebase has repeatedly
// found and fixed once already — see core.FailoverMechanismNone's own history). One
// schema, two data sets. No provider-specific knowledge lives in this file — only the
// shape a mapping file must have, never what a specific field means for a specific
// resource type.
package providers

import (
	"embed"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"preflight/core"
)

// LocalCoverage says how much of a service the local lab (Floci, ADR-007) can actually
// exercise, separate from CapabilityLevel (how much Preflight itself simulates). It is
// a claim about what Floci DOES, never about what its documentation promises, so every
// value is backed by a probe (validate/locallab/probe) that must have observed it. A
// probe can only prove a service up: a service nothing has shown carrying traffic is
// api_only, never real_backend. PC-178.
type LocalCoverage string

const (
	// LocalNotEmulated: Floci refuses the service's API calls (or is not an emulator of
	// this cloud at all). Nothing about it can be tested locally.
	LocalNotEmulated LocalCoverage = "not_emulated"
	// LocalAPIOnly: Floci accepts the service's calls and stores the resources, but a
	// request sent through it does not behave as the real service would: no real traffic,
	// no enforcement. A local run may say it was configured, never that it worked.
	LocalAPIOnly LocalCoverage = "api_only"
	// LocalRealBackend: a probe sent real traffic through the service and got the real
	// behaviour back (a message queued and received, an object written and read).
	LocalRealBackend LocalCoverage = "real_backend"
)

// Valid reports whether c is one of the three defined levels.
func (c LocalCoverage) Valid() bool {
	return c == LocalNotEmulated || c == LocalAPIOnly || c == LocalRealBackend
}

// AllowsLiveVerdict reports whether a local run may report a pass or fail for traffic
// through a service at this level. Only real_backend may: anything weaker would present
// "Floci accepted the call" as "the service worked" (PC-172, PC-174).
func (c LocalCoverage) AllowsLiveVerdict() bool { return c == LocalRealBackend }

// OnAbsent states what a capability field means when its source_attribute is not
// present in the user's Terraform. This is the "decided per-field, not per-resource"
// answer PC-13's Conversation asks for, expressed as a required YAML field rather than
// left to convention.
type OnAbsent string

const (
	// OnAbsentNotAssessable: no documented provider default is being asserted; the
	// capability field stays nil rather than being guessed (CLAUDE.md §5).
	OnAbsentNotAssessable OnAbsent = "not_assessable"
	// OnAbsentAssumed: a documented provider default applies; AssumedDefault and
	// AssumedCitation are both required.
	OnAbsentAssumed OnAbsent = "assumed"
)

// CapabilityMapping is one field's rule within a resource type's mapping.
type CapabilityMapping struct {
	Field           string   `yaml:"field"`
	SourceAttribute string   `yaml:"source_attribute"`
	OnAbsent        OnAbsent `yaml:"on_absent"`
	AssumedDefault  string   `yaml:"assumed_default,omitempty"`
	AssumedCitation string   `yaml:"assumed_citation,omitempty"`
	// Emit marks which source the generator (PC-164) writes when a field has more than
	// one source_attribute (SQS SSE: sqs_managed_sse_enabled or kms_master_key_id).
	// Ingest reads every source in file order, so the last one present wins.
	Emit bool `yaml:"emit,omitempty"`
}

// FailoverOutcome is the doc-verified replication/failover claim for the ENABLED state
// of a failover-driving attribute. Citation is required — the same discipline
// CapabilityMapping's on_absent=assumed case already applies: a claim this
// consequential needs an inspectable source, not a bare assertion.
type FailoverOutcome struct {
	ReplicationMode   string `yaml:"replication_mode"`
	FailoverMechanism string `yaml:"failover_mechanism"`
	Citation          string `yaml:"citation"`
}

// FailoverMapping declares how one boolean Terraform attribute determines a resource's
// replication mode and failover mechanism. Relocated here (PC-22) from
// core/internal/analyse, which held this pre-PC-22: that package is meant to hold
// provider-agnostic pure classification logic (RPOFeasibility/RTOFeasibility) only,
// but the WORDING of a failover mechanism ("Multi-AZ automatic failover to a
// synchronous standby replica") is real, provider-specific, doc-verified knowledge —
// exactly what providers/ exists to hold as data, not code. Surfaced while starting
// PC-22's Azure work, before any Azure mapping was written: dispatching by canonical
// node_type (managed_database) alone and reusing AWS's own wording for Azure SQL would
// have been a factually wrong claim about Azure, not merely an imprecise one — since
// the two providers' failover mechanisms are genuinely different (ADR-004 names this
// exact class of AWS/Azure divergence as the reason the capability model has to carry
// real per-provider detail).
//
// Only the ENABLED case carries provider-specific text (WhenEnabled). The disabled
// case is a structural fact, not a provider claim — "no failover mechanism was
// declared" is equally true regardless of provider, so it is hardcoded in
// ingest/build.go as the shared core.FailoverMechanismNone sentinel, never duplicated
// as freely-typed YAML data. This deliberately avoids reintroducing the exact bug
// PC-14 already found and fixed once (two independently-typed "none" sentinels
// silently drifting apart) — see that constant's own doc comment.
//
// Absence of SourceAttribute in the user's Terraform is always not_assessable, with no
// assumed-default path here — consistent with buildCapability's own established
// restraint (a synthesized default cannot honestly carry per-field provenance yet),
// not a new decision made just for this field.
type FailoverMapping struct {
	SourceAttribute string          `yaml:"source_attribute"`
	WhenEnabled     FailoverOutcome `yaml:"when_enabled"`
}

// ZoneSpreadMapping says whether a service runs in one availability zone or across several, where the
// provider's documentation settles it: always several, always one, or several when a boolean attribute turns
// it on. It matters for the loss of one zone. Unset means the documentation was not checked, and a component
// with no subnet placement then has an unknown zone.
type ZoneSpreadMapping struct {
	// Always: the service runs across several zones by itself, whatever the design says.
	Always bool `yaml:"always,omitempty"`
	// UnlessInSubnets qualifies Always: placed in subnets, it runs in the zones of those subnets instead.
	UnlessInSubnets bool `yaml:"unless_in_subnets,omitempty"`
	// Single: each one runs in a single zone, that of the subnet it is placed in.
	Single bool `yaml:"single,omitempty"`
	// WhenAttribute names the boolean attribute that puts it in more than one zone. False means one zone;
	// absent or unreadable means unknown.
	WhenAttribute string `yaml:"when_attribute,omitempty"`
	// Label is what users see that attribute called. Required with it: whoever draws has to be able to say it.
	Label string `yaml:"label,omitempty"`
	// InClasses qualifies Always: it holds only for data in one of these storage classes.
	InClasses *ZoneClasses `yaml:"in_classes,omitempty"`
	// Citation is required: the documentation page and its words.
	Citation string `yaml:"citation"`
}

// ZoneClasses names where a design states a storage class and which classes are kept in several zones. Data in
// any other class, or in one that cannot be read, may be kept in one zone.
type ZoneClasses struct {
	// Attribute states the class: on the component, or at any depth in a resource of one of the From types.
	Attribute    string   `yaml:"attribute"`
	SeveralZones []string `yaml:"several_zones"`
	// From lists the resource types that put a component's data in a class. OwnerAttribute, in the same block or
	// the nearest one around it, names the component: by reference, or by the name the component gives itself
	// under the same attribute.
	From           []string `yaml:"from,omitempty"`
	OwnerAttribute string   `yaml:"owner_attribute,omitempty"`
}

// AlwaysEncryptedMapping is the provider's statement that a service encrypts everything it stores and that nobody can turn
// that off. A design does not have to state it, and one that seems to say otherwise only chooses another key. A default that
// can be changed is not this: leave it out, and the answer stays "not stated".
type AlwaysEncryptedMapping struct {
	URL     string `yaml:"url"`
	Quote   string `yaml:"quote"`
	Checked string `yaml:"checked"`
}

// TrustedService is one service that can use a role, and the name the provider has for it in the policy that says who may use
// the role. The three last fields say where the provider writes that name.
type TrustedService struct {
	Service   string `yaml:"service"`
	Principal string `yaml:"principal"`
	URL       string `yaml:"url"`
	Quote     string `yaml:"quote"`
	Checked   string `yaml:"checked"`
}

func (m ResourceMapping) validateTrustedBy() error {
	seen := map[string]bool{}
	for _, t := range m.TrustedBy {
		switch {
		case m.NodeType != core.NodeTypeIdentity:
			return fmt.Errorf("mapping %s: trusted_by says who may use a role, so it needs node_type %s", m.ResourceType, core.NodeTypeIdentity)
		case t.Service == "" || t.Principal == "" || t.URL == "" || t.Checked == "" || !strings.Contains(t.Quote, t.Principal):
			return fmt.Errorf("mapping %s: trusted_by %q requires service, principal, url, checked and a quote with the principal in it", m.ResourceType, t.Service)
		case seen[t.Service]:
			return fmt.Errorf("mapping %s: trusted_by lists %s twice", m.ResourceType, t.Service)
		}
		seen[t.Service] = true
	}
	return nil
}

// MoreRangesMapping names the resource type that adds an address range to a network, and its attribute that says which one.
type MoreRangesMapping struct {
	ResourceType   string `yaml:"resource_type"`
	OwnerAttribute string `yaml:"owner_attribute"`
	// Citation is required: the documentation page and its words.
	Citation string `yaml:"citation"`
}

// WorkersMapping says which other resources a component's work runs on, for a component that Terraform places
// apart from that work: an EKS cluster's own subnets are not where its nodes run.
type WorkersMapping struct {
	From []WorkerSource `yaml:"from"`
	// Elsewhere names boolean attributes of the component itself. One that is on, or cannot be read, means the
	// work may also run in subnets none of the sources lists.
	Elsewhere []string `yaml:"elsewhere,omitempty"`
	// Citation is required: the documentation page and its words.
	Citation string `yaml:"citation"`
}

// WorkerSource is one resource type that runs a component's work. Without the two attributes the type cannot be
// tied to a component, and its presence alone means some of the work may run elsewhere.
type WorkerSource struct {
	ResourceType string `yaml:"resource_type"`
	// OwnerAttribute references the component, or gives its name.
	OwnerAttribute string `yaml:"owner_attribute,omitempty"`
	// SubnetsAttribute lists the subnets the work runs in.
	SubnetsAttribute string `yaml:"subnets_attribute,omitempty"`
}

// ServiceSettingSource says where a design states one of the settings that change what a service can connect to
// (core.NodeServiceSetting). What each value means for a connection is not decided here.
type ServiceSettingSource struct {
	// Key names the setting, e.g. "engine".
	Key string `yaml:"key"`
	// SourceAttribute is the Terraform attribute that states it; a nested one is written "block.attr".
	SourceAttribute string `yaml:"source_attribute,omitempty"`
	// TrueWhenListed reads a list attribute as a yes or no: "true" when it names anything, "false" when it is empty.
	TrueWhenListed bool `yaml:"true_when_listed,omitempty"`
	// Default is the value the provider documents for a resource that does not declare SourceAttribute. It is
	// recorded as assumed. Terraform only: a drawing that says nothing has not stated the setting.
	Default string `yaml:"default,omitempty"`
	// DefaultUnless names an argument or block whose presence means Default does not hold.
	DefaultUnless string `yaml:"default_unless,omitempty"`
	// Always is the value every resource of this type has, because another value is another resource type.
	Always string `yaml:"always,omitempty"`
	// CanvasSizing is the canvas sizing field that already asks for the same fact.
	CanvasSizing string `yaml:"canvas_sizing,omitempty"`
	// Citation is required: the documentation page and its words. Shown as the reason for Default and Always.
	Citation string `yaml:"citation"`
}

// Argument is the plain Terraform argument that states this setting, or "" when it has none: it is a list, sits in
// a nested block, or is fixed by the resource type.
func (s ServiceSettingSource) Argument() string {
	if s.TrueWhenListed || strings.Contains(s.SourceAttribute, ".") {
		return ""
	}
	return s.SourceAttribute
}

func (m ResourceMapping) validateServiceSettings() error {
	seen := map[string]bool{}
	for _, s := range m.ServiceSettings {
		if s.Key == "" || s.Citation == "" {
			return fmt.Errorf("mapping %s: a service_settings entry needs a key and a citation", m.ResourceType)
		}
		if seen[s.Key] {
			return fmt.Errorf("mapping %s: service_settings lists %q twice", m.ResourceType, s.Key)
		}
		seen[s.Key] = true
		if (s.SourceAttribute == "") == (s.Always == "") {
			return fmt.Errorf("mapping %s: service_settings %s needs exactly one of source_attribute and always", m.ResourceType, s.Key)
		}
		if s.SourceAttribute == "" && (s.TrueWhenListed || s.Default != "") {
			return fmt.Errorf("mapping %s: service_settings %s: true_when_listed and default only qualify source_attribute", m.ResourceType, s.Key)
		}
		if s.DefaultUnless != "" && s.Default == "" {
			return fmt.Errorf("mapping %s: service_settings %s: default_unless only qualifies default", m.ResourceType, s.Key)
		}
	}
	return nil
}

// EdgeMapping declares that a Terraform resource type produces no IR node of its own
// — it exists only to connect two OTHER resources (an "association" resource, e.g.
// aws_wafv2_web_acl_association). from_attribute/to_attribute name the two attributes
// whose resource-reference values become the edge's endpoints.
//
// This exists because a relationship can be expressed in Terraform as its own resource
// block rather than as an attribute of either endpoint (golden/aws/waf.tf: the
// association between aws_lb.payments and aws_wafv2_web_acl.payments) — see
// docs/IR_DESIGN_NOTE.md's WAF discussion for why this specific relationship matters:
// golden/aws-broken/waf.tf's defect 6 is a correctly-configured WAF simply never
// associated, which is only detectable if this edge exists in the IR at all.
type EdgeMapping struct {
	Type          core.EdgeType `yaml:"type"`
	FromAttribute string        `yaml:"from_attribute"`
	ToAttribute   string        `yaml:"to_attribute"`

	// Affects names what an association's unreadable endpoint puts in doubt (core.Affects*), when it is
	// one of the questions the engine answers from associations (PC-158). An association that fails to
	// produce its edge (an endpoint is a variable, a function, or a resource outside the bundle) is
	// recorded on every node it could concern, so nothing silently reads as "not associated".
	Affects string `yaml:"affects,omitempty"`
	// AffectsRole is the network_role of the nodes it could concern: the from end. Unset means a subnet.
	AffectsRole string `yaml:"affects_role,omitempty"`
}

// UnresolvedMatter names one attribute of a node mapping that the engine reads, and what it affects
// (PC-158). If a resource declares the attribute but ingest cannot read it, ingest records that on the
// node (core.UnresolvedInputsAttr) and the engine makes the dependent result not_assessable.
type UnresolvedMatter struct {
	// Attribute is the Terraform attribute name; a nested one is written "block.attr".
	Attribute string `yaml:"attribute"`
	// Affects is one of core.Affects*.
	Affects string `yaml:"affects"`
	// Value marks an attribute whose literal value is itself the data the engine reads (a tag): only an
	// unreadable expression is then unresolved. Unset, the attribute is a relationship (a subnet, a
	// security group): it must be a reference to a resource in the bundle, and a literal or an expression
	// names something the engine cannot see.
	Value bool `yaml:"value,omitempty"`
}

// The ways a service comes to hold a public IPv4 address (ResourceMapping.PublicAddressModel).
const (
	PublicAddressLaunchAttribute = "launch_attribute"
	PublicAddressDeclaredFlag    = "declared_flag"
)

// PublicAddressFlag names the attribute that says whether a service has a public address. Its texts are
// shown to the user, so they are plain English with the provider's own words quoted.
type PublicAddressFlag struct {
	Attribute string `yaml:"attribute"`
	// PublicWhen is the attribute value that means "public".
	PublicWhen *bool `yaml:"public_when"`
	// DefaultPublic is the provider's documented answer when the attribute is not declared. Unset means
	// there is no single documented answer, so an undeclared attribute is not_assessable.
	DefaultPublic *bool `yaml:"default_public,omitempty"`
	// NoDefaultWhen names a kind of the resource the default does not cover.
	NoDefaultWhen *DefaultException `yaml:"no_default_when,omitempty"`
	// WhenUndeclared explains the default, or why there is none.
	WhenUndeclared string `yaml:"when_undeclared"`
	// Rule is the documentation the attribute's meaning comes from.
	Rule string `yaml:"rule"`
}

// DefaultException is a setting whose value takes a resource out of a documented default, and why.
type DefaultException struct {
	Attribute string `yaml:"attribute"`
	Value     string `yaml:"value"`
	Reason    string `yaml:"reason"`
}

// NoInternetAccess names the setting that makes a gateway of this type no way to the internet (a private NAT gateway).
// Citation is shown to the user, so it holds the provider's own words and where they are.
type NoInternetAccess struct {
	Attribute string `yaml:"attribute"`
	Value     string `yaml:"value"`
	Citation  string `yaml:"citation"`
}

func (m ResourceMapping) validateNoInternetAccess() error {
	x := m.NoInternetAccess
	if x == nil {
		return nil
	}
	if x.Attribute == "" || x.Value == "" || x.Citation == "" {
		return fmt.Errorf("mapping %s: no_internet_access requires attribute, value and citation", m.ResourceType)
	}
	for _, um := range m.UnresolvedMatters {
		if um.Attribute == x.Attribute && um.Affects == core.AffectsInternetAccess && um.Value {
			return nil
		}
	}
	return fmt.Errorf("mapping %s: no_internet_access attribute %q must be listed in unresolved_matters as an internet_access value, or an unreadable value would look like a gateway to the internet", m.ResourceType, x.Attribute)
}

// ServiceEndpointMapping says how a private endpoint for a service of the provider states which service it is for, and
// which calls it takes. Ingest turns it into core.ServiceEndpointAttr.
type ServiceEndpointMapping struct {
	Service struct {
		Attribute string `yaml:"attribute"`
		Label     string `yaml:"label"` // shown to users, as in service_settings
		// Prefix stands in front of a service of the provider itself. The part after it is a region, then the name.
		Prefix string `yaml:"prefix"`
	} `yaml:"service"`
	Kind struct {
		Attribute string `yaml:"attribute"`
		Label     string `yaml:"label"`
		// Values maps the provider's words to core.EndpointKindRoute and core.EndpointKindAddress. Any other word is a
		// kind that no call to a service goes through.
		Values  map[string]string `yaml:"values"`
		Default string            `yaml:"default"`
	} `yaml:"kind"`
	// UsualName is the setting that makes calls to the usual name of the service go to the endpoint.
	UsualName struct {
		Attribute string `yaml:"attribute"`
		Label     string `yaml:"label"`
		Default   bool   `yaml:"default"`
		// OutsideOnly is a setting that keeps that to calls from outside the network the endpoint is in.
		OutsideOnly string `yaml:"outside_only"`
		// OutsideOnlyUnlessStated are the services for which the provider takes that to be on when a design does not say.
		OutsideOnlyUnlessStated []string `yaml:"outside_only_unless_stated"`
	} `yaml:"usual_name"`
	// Policy is the attribute that holds the endpoint's own policy; PolicyResource can hold it instead.
	Policy string `yaml:"policy"`
	// OtherRegion is the attribute that makes the endpoint one for the service in a region of its choice.
	OtherRegion    string                 `yaml:"other_region"`
	PolicyResource EndpointPolicyResource `yaml:"policy_resource"`
	// MadeWith are the resource types that come with an endpoint when it is added to a drawing.
	MadeWith struct {
		SecurityGroup string `yaml:"security_group"`
		RouteTable    string `yaml:"route_table"`
	} `yaml:"made_with"`
	Citation string `yaml:"citation"`
}

// EndpointPolicyResource is a resource type that states the policy of an endpoint.
type EndpointPolicyResource struct {
	Type     string `yaml:"type"`
	Endpoint string `yaml:"endpoint"`
	Policy   string `yaml:"policy"`
}

func (m ResourceMapping) validateServiceEndpoint() error {
	e := m.ServiceEndpoint
	if (e != nil) != (m.NetworkRole == core.NetworkRoleServiceEndpoint) {
		return fmt.Errorf("mapping %s: service_endpoint and network_role %q go together", m.ResourceType, core.NetworkRoleServiceEndpoint)
	}
	if e == nil {
		return nil
	}
	if e.Service.Attribute == "" || e.Service.Prefix == "" || e.Kind.Attribute == "" || len(e.Kind.Values) == 0 || e.UsualName.Attribute == "" ||
		e.Service.Label == "" || e.Kind.Label == "" || e.UsualName.Label == "" || e.OtherRegion == "" ||
		e.Policy == "" || e.PolicyResource.Type == "" || e.PolicyResource.Endpoint == "" || e.PolicyResource.Policy == "" ||
		e.MadeWith.SecurityGroup == "" || e.MadeWith.RouteTable == "" || e.Citation == "" {
		return fmt.Errorf("mapping %s: service_endpoint requires service, kind, usual_name, other_region, policy, policy_resource, made_with and citation", m.ResourceType)
	}
	for word, kind := range e.Kind.Values {
		if kind != core.EndpointKindRoute && kind != core.EndpointKindAddress {
			return fmt.Errorf("mapping %s: service_endpoint kind %s: %q must be %s or %s", m.ResourceType, word, kind, core.EndpointKindRoute, core.EndpointKindAddress)
		}
	}
	if e.Kind.Default != "" && e.Kind.Values[e.Kind.Default] == "" {
		return fmt.Errorf("mapping %s: service_endpoint kind default %q is not one of its values", m.ResourceType, e.Kind.Default)
	}
	for _, attr := range []string{e.Kind.Attribute, e.UsualName.Attribute, e.UsualName.OutsideOnly} {
		if attr != "" && !slices.Contains(m.UnresolvedMatters, UnresolvedMatter{Attribute: attr, Affects: core.AffectsServiceEndpoint, Value: true}) {
			return fmt.Errorf("mapping %s: service_endpoint attribute %q must be listed in unresolved_matters as a service_endpoint value, or an unreadable value would look undeclared", m.ResourceType, attr)
		}
	}
	return nil
}

// NameLookupMapping names the two settings of a network (network_role vpc) that names in it need before they lead to a
// private endpoint: that names are looked up at all, and that the network has host names of its own. Default is what a
// bundle that leaves the setting out gets.
type NameLookupMapping struct {
	Resolution NameLookupSetting `yaml:"resolution"`
	Hostnames  NameLookupSetting `yaml:"hostnames"`
	Citation   string            `yaml:"citation"`
}

// NameLookupSetting is a true/false attribute.
type NameLookupSetting struct {
	Attribute string `yaml:"attribute"`
	Label     string `yaml:"label"` // shown to users, as in service_settings
	Default   bool   `yaml:"default"`
}

// Settings are the two, in the order users see them.
func (m NameLookupMapping) Settings() []NameLookupSetting {
	return []NameLookupSetting{m.Hostnames, m.Resolution}
}

func (m ResourceMapping) validateNameLookup() error {
	x := m.NameLookup
	switch {
	case x == nil && m.NetworkRole != "vpc":
		return nil
	case m.NetworkRole != "vpc":
		return fmt.Errorf("mapping %s: name_lookup is about a network, so it needs network_role vpc", m.ResourceType)
	case x == nil || x.Resolution.Attribute == "" || x.Hostnames.Attribute == "" || x.Resolution.Label == "" || x.Hostnames.Label == "" || x.Citation == "":
		return fmt.Errorf("mapping %s: network_role vpc requires name_lookup with resolution and hostnames, each with a label, and a citation", m.ResourceType)
	}
	return nil
}

func (m ResourceMapping) validatePublicAddress() error {
	switch m.PublicAddressModel {
	case "", PublicAddressLaunchAttribute:
		if m.PublicAddressFlag != nil {
			return fmt.Errorf("mapping %s: public_address_flag needs public_address_model %q", m.ResourceType, PublicAddressDeclaredFlag)
		}
		return nil
	case PublicAddressDeclaredFlag:
	default:
		return fmt.Errorf("mapping %s: public_address_model %q must be %q or %q", m.ResourceType, m.PublicAddressModel, PublicAddressLaunchAttribute, PublicAddressDeclaredFlag)
	}
	f := m.PublicAddressFlag
	if f == nil || f.Attribute == "" || f.PublicWhen == nil || f.WhenUndeclared == "" || f.Rule == "" {
		return fmt.Errorf("mapping %s: public_address_flag requires attribute, public_when, when_undeclared and rule", m.ResourceType)
	}
	if x := f.NoDefaultWhen; x != nil && (f.DefaultPublic == nil || x.Attribute == "" || x.Value == "" || x.Reason == "") {
		return fmt.Errorf("mapping %s: public_address_flag no_default_when needs a default_public to except, and an attribute, value and reason", m.ResourceType)
	}
	for _, um := range m.UnresolvedMatters {
		if um.Attribute == f.Attribute && um.Affects == core.AffectsExposure && um.Value {
			return nil
		}
	}
	return fmt.Errorf("mapping %s: public_address_flag attribute %q must be listed in unresolved_matters as an exposure value, or an unreadable value would look undeclared", m.ResourceType, f.Attribute)
}

// ResourceMapping is one YAML file's full content: either a node mapping (NodeType +
// Capabilities set, Edge unset) or an edge-only mapping (Edge set, NodeType/
// Capabilities unset) — never both, never neither.
type ResourceMapping struct {
	ResourceType string              `yaml:"resource_type"`
	NodeType     core.NodeType       `yaml:"node_type,omitempty"`
	Capabilities []CapabilityMapping `yaml:"capabilities,omitempty"`
	Failover     *FailoverMapping    `yaml:"failover,omitempty"`
	ZoneSpread   *ZoneSpreadMapping  `yaml:"zone_spread,omitempty"`
	Workers      *WorkersMapping     `yaml:"workers,omitempty"`
	// MoreRanges is set for a network that can have more address ranges than the one it states itself.
	MoreRanges *MoreRangesMapping `yaml:"more_ranges,omitempty"`
	// AlwaysEncrypted is set for a service whose storage encryption cannot be turned off.
	AlwaysEncrypted *AlwaysEncryptedMapping `yaml:"always_encrypted,omitempty"`
	// TrustedBy lists the services that can use a role of this type.
	TrustedBy []TrustedService `yaml:"trusted_by,omitempty"`
	// RolePermissions is for the generator (role_permissions.go).
	RolePermissions *RolePermissions `yaml:"role_permissions,omitempty"`
	Edge            *EdgeMapping     `yaml:"edge,omitempty"`

	// StatesConnections is for a resource whose whole job is to join two services, such as a subscription. It produces
	// neither a node nor an edge: the connection is checked, and nothing is simulated from it.
	StatesConnections []StatedConnectionMapping `yaml:"states_connections,omitempty"`

	// ServiceSettings lists where a resource of this type states the settings that change what it can connect to.
	ServiceSettings []ServiceSettingSource `yaml:"service_settings,omitempty"`

	// ReferenceEdgeType, when set, is the edge type ingest must use for any OTHER
	// resource's reference TO a node of this type — e.g. a reference to a subnet is
	// containment (contained_in), not an ordinary dependency (depends_on). Unset means
	// depends_on, the long-standing default for the original 8 golden types (PC-78:
	// added for network-substrate types where PRD §4's contained_in edge is the
	// semantically correct one, not a new general mechanism this ticket invented — the
	// edge type itself was already frozen by PC-7).
	ReferenceEdgeType core.EdgeType `yaml:"reference_edge_type,omitempty"`

	// IngestOnly marks a node mapping that HCL ingest understands but the canvas cannot
	// author yet (PC-149: aws_default_network_acl — the canvas has no way to mark a NACL
	// as the VPC default). The service catalog omits it, so the palette never offers a
	// service whose semantics the canvas would silently drop.
	IngestOnly bool `yaml:"ingest_only,omitempty"`

	// NetworkRole names a structural role core needs to recognise without knowing a
	// provider's resource names (PC-151): one of networkRoles. Ingest stamps it on the node
	// as RawAttributes["network_role"]. Before this, core could only identify a subnet by
	// its having an explicit route table association, so a subnet relying on the VPC's
	// implicit main route table was not recognised as a subnet at all.
	NetworkRole string `yaml:"network_role,omitempty"`

	// DefaultNACL marks a NACL mapping whose node is its VPC's DEFAULT network ACL (PC-153: the
	// canvas has no resource-type name to key on, so the mapping says it). Ingest stamps
	// RawAttributes["default_nacl"] = true on such a node, the same attribute HCL ingest sets for
	// aws_default_network_acl, so core resolves both producers identically.
	DefaultNACL bool `yaml:"default_nacl,omitempty"`

	// UnresolvedMatters lists the attributes of this resource type the engine reads (PC-158).
	UnresolvedMatters []UnresolvedMatter `yaml:"unresolved_matters,omitempty"`

	// PublicAddressModel says HOW a resource of this type comes to hold a public IPv4 address,
	// so core can answer "can it use an internet gateway" without naming a provider (PC-156).
	// "launch_attribute" means the address is assigned at launch: a launch-time setting on the
	// resource overrides the subnet's own auto-assign attribute, and an Elastic IP association
	// gives it one regardless. "declared_flag" means one attribute of the resource says it
	// (PublicAddressFlag). Unset means the service's public-address behaviour is not
	// modelled, and a journey through an internet gateway is not_assessable for it.
	PublicAddressModel string `yaml:"public_address_model,omitempty"`

	// PublicAddressFlag is required by, and only allowed with, the "declared_flag" model.
	PublicAddressFlag *PublicAddressFlag `yaml:"public_address_flag,omitempty"`

	// NoInternetAccess is set for a gateway that leads to the internet unless one of its settings says otherwise.
	NoInternetAccess *NoInternetAccess `yaml:"no_internet_access,omitempty"`

	// ServiceEndpoint is set for a private endpoint for a service of the provider (network_role service_endpoint).
	ServiceEndpoint *ServiceEndpointMapping `yaml:"service_endpoint,omitempty"`

	// NameLookup is set for a network whose settings decide where names in it lead (network_role vpc).
	NameLookup *NameLookupMapping `yaml:"name_lookup,omitempty"`

	// LoadBalancing and SizingLimits are for the generator (load_balancing.go, sizing_limits.go).
	LoadBalancing *LoadBalancingMapping `yaml:"load_balancing,omitempty"`
	SizingLimits  []SizingLimit         `yaml:"sizing_limits,omitempty"`

	// TrackUnresolved lists attribute names whose presence-but-not-literal state must be
	// recorded on the node (RawAttributes["unresolved_attributes"]). A non-literal attribute is
	// otherwise indistinguishable from an absent one, and absence means a documented default
	// while a variable means "unknown" (I4).
	TrackUnresolved []string `yaml:"track_unresolved,omitempty"`

	// CapabilityLevel is PC-107's own registry entry: how much of this specific AWS
	// service Preflight can actually simulate, on core.CapabilityLevel's 9-rung
	// ladder. Required for every node mapping (validated against
	// core.MaxImplementedCapabilityLevel(NodeType) at Load() time — a mapping cannot
	// claim more than its structural NodeType's real engines reach); forbidden for an
	// edge mapping, which produces no node to have a capability level at all.
	CapabilityLevel core.CapabilityLevel `yaml:"capability_level,omitempty"`

	// LocalCoverage is PC-178's entry: how much of this service the local lab can exercise,
	// as observed by a probe against the pinned Floci in the lab's own configuration.
	// Required for every node mapping, forbidden for an edge mapping.
	LocalCoverage LocalCoverage `yaml:"local_coverage,omitempty"`
	// LocalCoverageUnprobed stands in its place while no probe has seen the service, and says why. Nothing may then be
	// claimed about it from a local run.
	LocalCoverageUnprobed string `yaml:"local_coverage_unprobed,omitempty"`
	// UntriedLocally are the resource types this service is written with that nobody has created in the local AWS yet.
	UntriedLocally []UntriedLocally `yaml:"untried_locally,omitempty"`
}

// networkRoles: name_resolution is a DNS record, service_endpoint a private endpoint for a service of the provider.
var networkRoles = []string{"subnet", "vpc", "route_table", "elastic_ip", "web_acl", core.NetworkRoleNameResolution, core.NetworkRoleServiceEndpoint}

// IsEdgeMapping reports whether this mapping produces no node: it is an edge, or it only states connections.
func (m ResourceMapping) IsEdgeMapping() bool { return m.Edge != nil || len(m.StatesConnections) > 0 }

// validate enforces PC-13's acceptance criterion structurally: every capability field
// in every mapping carries an explicit provenance tag (OnAbsent), and an "assumed"
// field is not permitted to omit the default/citation that make it checkable rather
// than a bare assertion. Provider-agnostic: identical rules apply to every provider's
// mapping data, which is the whole point of sharing this validator rather than each
// provider re-implementing (and potentially loosening) it independently.
func (m ResourceMapping) validate() error {
	if m.ResourceType == "" {
		return fmt.Errorf("mapping is missing resource_type")
	}

	if len(m.StatesConnections) > 0 {
		return m.validateStatedConnections()
	}

	if m.Edge != nil {
		if m.NodeType != "" || len(m.Capabilities) > 0 {
			return fmt.Errorf("mapping %s: edge and node_type/capabilities are mutually exclusive — this resource type produces one or the other, never both", m.ResourceType)
		}
		if m.Edge.Type == "" {
			return fmt.Errorf("mapping %s: edge.type is required", m.ResourceType)
		}
		if m.Edge.FromAttribute == "" || m.Edge.ToAttribute == "" {
			return fmt.Errorf("mapping %s: edge.from_attribute and edge.to_attribute are both required", m.ResourceType)
		}
		if m.Edge.Affects != "" && !validAffects(m.Edge.Affects) {
			return fmt.Errorf("mapping %s: edge.affects %q is not a valid core.Affects value", m.ResourceType, m.Edge.Affects)
		}
		if m.Edge.AffectsRole != "" && (m.Edge.Affects == "" || !slices.Contains(networkRoles, m.Edge.AffectsRole)) {
			return fmt.Errorf("mapping %s: edge.affects_role %q needs an affects and must be one of %s", m.ResourceType, m.Edge.AffectsRole, strings.Join(networkRoles, ", "))
		}
		if m.CapabilityLevel != "" {
			return fmt.Errorf("mapping %s: capability_level is not permitted on an edge mapping — an edge produces no node to have a capability level", m.ResourceType)
		}
		if m.LocalCoverage != "" || m.LocalCoverageUnprobed != "" {
			return fmt.Errorf("mapping %s: local_coverage is not permitted on an edge mapping — an edge produces no node to cover", m.ResourceType)
		}
		if m.ZoneSpread != nil {
			return fmt.Errorf("mapping %s: zone_spread is not permitted on an edge mapping — an edge runs nowhere", m.ResourceType)
		}
		if m.AlwaysEncrypted != nil {
			return fmt.Errorf("mapping %s: always_encrypted is not permitted on an edge mapping — an edge stores nothing", m.ResourceType)
		}
		if m.Workers != nil {
			return fmt.Errorf("mapping %s: workers is not permitted on an edge mapping — an edge runs nowhere", m.ResourceType)
		}
		if len(m.ServiceSettings) > 0 {
			return fmt.Errorf("mapping %s: service_settings is not permitted on an edge mapping — an edge is not a service", m.ResourceType)
		}
		return nil
	}

	if m.NodeType == "" {
		return fmt.Errorf("mapping %s is missing node_type (and is not an edge mapping)", m.ResourceType)
	}
	if m.CapabilityLevel == "" {
		return fmt.Errorf("mapping %s: capability_level is required (PC-107)", m.ResourceType)
	}
	if !m.CapabilityLevel.Valid() {
		return fmt.Errorf("mapping %s: capability_level %q is not one of core.CapabilityLevel's 9 defined rungs", m.ResourceType, m.CapabilityLevel)
	}
	if ceiling := core.MaxImplementedCapabilityLevel(m.NodeType); !ceiling.AtLeast(m.CapabilityLevel) {
		return fmt.Errorf("mapping %s: capability_level %q exceeds the real ceiling %q for node_type %q (core.MaxImplementedCapabilityLevel) — no engine in this codebase implements that much behaviour for this structural type yet", m.ResourceType, m.CapabilityLevel, ceiling, m.NodeType)
	}
	if (m.LocalCoverage == "") != (m.LocalCoverageUnprobed != "") {
		return fmt.Errorf("mapping %s: local_coverage is required (PC-178), or local_coverage_unprobed with the reason, and not both", m.ResourceType)
	}
	if m.LocalCoverage != "" && !m.LocalCoverage.Valid() {
		return fmt.Errorf("mapping %s: local_coverage %q must be not_emulated, api_only or real_backend", m.ResourceType, m.LocalCoverage)
	}
	if m.NetworkRole != "" && !slices.Contains(networkRoles, m.NetworkRole) {
		return fmt.Errorf("mapping %s: network_role %q must be one of %s", m.ResourceType, m.NetworkRole, strings.Join(networkRoles, ", "))
	}
	for _, um := range m.UnresolvedMatters {
		if um.Attribute == "" || !validAffects(um.Affects) {
			return fmt.Errorf("mapping %s: unresolved_matters entry %+v needs an attribute and a valid affects", m.ResourceType, um)
		}
	}
	if m.DefaultNACL && m.NodeType != core.NodeTypeNetworkBoundary {
		return fmt.Errorf("mapping %s: default_nacl is only meaningful on a network_boundary node", m.ResourceType)
	}
	if err := m.validatePublicAddress(); err != nil {
		return err
	}
	if err := m.validateNoInternetAccess(); err != nil {
		return err
	}
	if err := m.validateServiceEndpoint(); err != nil {
		return err
	}
	if err := m.validateNameLookup(); err != nil {
		return err
	}
	if err := m.validateServiceSettings(); err != nil {
		return err
	}
	if err := m.validateTrustedBy(); err != nil {
		return err
	}
	if err := m.validateRolePermissions(); err != nil {
		return err
	}
	if m.ReferenceEdgeType != "" {
		switch m.ReferenceEdgeType {
		case core.EdgeTypeDependsOn, core.EdgeTypeRoutesTo, core.EdgeTypeReadsWrites,
			core.EdgeTypeAuthenticatesVia, core.EdgeTypeReplicatesTo, core.EdgeTypeContainedIn:
			// valid
		default:
			return fmt.Errorf("mapping %s: reference_edge_type %q is not one of PRD §4's frozen edge types", m.ResourceType, m.ReferenceEdgeType)
		}
	}
	sources, emits := map[string]int{}, map[string]int{}
	for _, c := range m.Capabilities {
		sources[c.Field]++
		if c.Emit {
			emits[c.Field]++
		}
	}
	for f, n := range sources {
		if n > 1 && emits[f] != 1 {
			return fmt.Errorf("mapping %s field %s: %d source_attributes need exactly one marked emit: true, got %d", m.ResourceType, f, n, emits[f])
		}
	}
	for _, c := range m.Capabilities {
		if c.Field == "" {
			return fmt.Errorf("mapping %s: a capability is missing field", m.ResourceType)
		}
		switch c.OnAbsent {
		case OnAbsentNotAssessable:
			// nothing further required
		case OnAbsentAssumed:
			if c.AssumedDefault == "" || c.AssumedCitation == "" {
				return fmt.Errorf("mapping %s field %s: on_absent=assumed requires both assumed_default and assumed_citation", m.ResourceType, c.Field)
			}
		default:
			return fmt.Errorf("mapping %s field %s: on_absent must be %q or %q, got %q",
				m.ResourceType, c.Field, OnAbsentNotAssessable, OnAbsentAssumed, c.OnAbsent)
		}
	}
	if z := m.ZoneSpread; z != nil {
		set := 0
		for _, stated := range []bool{z.Always, z.Single, z.WhenAttribute != ""} {
			if stated {
				set++
			}
		}
		if set != 1 {
			return fmt.Errorf("mapping %s: zone_spread needs exactly one of always, single and when_attribute", m.ResourceType)
		}
		if z.UnlessInSubnets && !z.Always {
			return fmt.Errorf("mapping %s: zone_spread.unless_in_subnets only qualifies always", m.ResourceType)
		}
		if c := z.InClasses; c != nil && (!z.Always || c.Attribute == "" || len(c.SeveralZones) == 0 || (len(c.From) > 0) != (c.OwnerAttribute != "")) {
			return fmt.Errorf("mapping %s: zone_spread.in_classes qualifies always, and needs an attribute, the classes kept in several zones and, with from, an owner_attribute", m.ResourceType)
		}
		if (z.WhenAttribute == "") != (z.Label == "") {
			return fmt.Errorf("mapping %s: zone_spread.label names when_attribute for users, so the two go together", m.ResourceType)
		}
		if z.Citation == "" {
			return fmt.Errorf("mapping %s: zone_spread requires a citation", m.ResourceType)
		}
	}
	if a := m.AlwaysEncrypted; a != nil && (a.URL == "" || a.Quote == "" || a.Checked == "") {
		return fmt.Errorf("mapping %s: always_encrypted requires url, quote and checked", m.ResourceType)
	}
	if r := m.MoreRanges; r != nil && (r.ResourceType == "" || r.OwnerAttribute == "" || r.Citation == "" || m.NetworkRole != "vpc") {
		return fmt.Errorf("mapping %s: more_ranges requires resource_type, owner_attribute, a citation and network_role vpc", m.ResourceType)
	}
	if err := m.validateLoadBalancing(); err != nil {
		return err
	}
	if err := m.validateSizingLimits(); err != nil {
		return err
	}
	if err := m.validateUntriedLocally(); err != nil {
		return err
	}
	if w := m.Workers; w != nil {
		if len(w.From) == 0 || w.Citation == "" {
			return fmt.Errorf("mapping %s: workers requires at least one source and a citation", m.ResourceType)
		}
		for _, src := range w.From {
			if src.ResourceType == "" || (src.OwnerAttribute == "") != (src.SubnetsAttribute == "") {
				return fmt.Errorf("mapping %s: a workers source needs a resource_type, and owner_attribute and subnets_attribute together or not at all", m.ResourceType)
			}
		}
	}
	if m.Failover != nil {
		if m.Failover.SourceAttribute == "" {
			return fmt.Errorf("mapping %s: failover.source_attribute is required", m.ResourceType)
		}
		we := m.Failover.WhenEnabled
		if we.ReplicationMode == "" || we.FailoverMechanism == "" || we.Citation == "" {
			return fmt.Errorf("mapping %s: failover.when_enabled requires replication_mode, failover_mechanism, and citation all set", m.ResourceType)
		}
	}
	return nil
}

// Registry is a loaded, validated set of resource mappings keyed by that provider's own
// Terraform resource type name (e.g. "aws_lb", "azurerm_application_gateway"). One
// Registry only ever holds one provider's mappings — aws.Load() and azure.Load() each
// return their own — never a merged multi-provider set, since a single Terraform
// bundle is unambiguously one provider's resource-type vocabulary.
type Registry map[string]ResourceMapping

// AllowsLiveVerdict reports whether a local run may report a pass or fail for traffic
// through resourceType. An unknown type is never allowed: "we have no coverage record" is
// not "it worked" (PC-178; PC-172 and PC-174 call this before reporting any live result).
func (r Registry) AllowsLiveVerdict(resourceType string) bool {
	m, ok := r[resourceType]
	return ok && !m.IsEdgeMapping() && m.LocalCoverage.AllowsLiveVerdict()
}

// Load reads and validates every *.yaml file in fs (a provider package's own embedded
// mapping directory) into a Registry. Called once per provider, typically at process
// start — there is no dynamic reloading, consistent with these being
// frozen-per-release mapping data, not live configuration. providerLabel is used only
// for error messages (e.g. "providers/aws", "providers/azure").
func Load(fs embed.FS, providerLabel string) (Registry, error) {
	entries, err := fs.ReadDir(".")
	if err != nil {
		return nil, fmt.Errorf("%s: read embedded dir: %w", providerLabel, err)
	}

	reg := Registry{}
	for _, e := range entries {
		data, err := fs.ReadFile(e.Name())
		if err != nil {
			return nil, fmt.Errorf("%s: read %s: %w", providerLabel, e.Name(), err)
		}

		var m ResourceMapping
		if err := yaml.Unmarshal(data, &m); err != nil {
			return nil, fmt.Errorf("%s: parse %s: %w", providerLabel, e.Name(), err)
		}
		if err := m.validate(); err != nil {
			return nil, fmt.Errorf("%s: %s: %w", providerLabel, e.Name(), err)
		}
		if _, dup := reg[m.ResourceType]; dup {
			return nil, fmt.Errorf("%s: duplicate resource_type %q (in %s)", providerLabel, m.ResourceType, e.Name())
		}
		reg[m.ResourceType] = m
	}
	return reg, nil
}

// Merge combines multiple providers' Registries into one, keyed by resource_type as
// always. Safe and unambiguous by construction: every provider's own Terraform
// resource type names are already namespaced by that provider's own prefix
// convention (aws_*, azurerm_*, ...) — there is no real collision risk merging
// registries from different providers, only from loading the SAME provider's mapping
// data twice (which duplicate() rejects at Load() time, per-provider, already).
// PC-29: this is what lets ingest.Ingest (and callers like server.Assess) work against
// a bundle without knowing in advance which cloud authored it.
func Merge(registries ...Registry) Registry {
	merged := Registry{}
	for _, r := range registries {
		for resourceType, mapping := range r {
			merged[resourceType] = mapping
		}
	}
	return merged
}

// Lookup returns the mapping for a Terraform resource type, and whether one exists. A
// resource type with no mapping is not an error at this layer — CLAUDE.md §14/§27: a
// resource outside the golden vocabulary surfaces as not_assessable upstream (ingest's
// job), never silently ignored, but it is also never a reason for this registry itself
// to fail.
func (r Registry) Lookup(resourceType string) (ResourceMapping, bool) {
	m, ok := r[resourceType]
	return m, ok
}

func validAffects(a string) bool {
	switch a {
	case core.AffectsPlacement, core.AffectsNetwork, core.AffectsZone, core.AffectsSecurityGroups, core.AffectsSGRules, core.AffectsRouting,
		core.AffectsRoutes, core.AffectsNACL, core.AffectsTierLabel, core.AffectsExposure, core.AffectsCost, core.AffectsResourcePolicy,
		core.AffectsInternetAccess, core.AffectsServiceEndpoint:
		return true
	}
	return false
}
