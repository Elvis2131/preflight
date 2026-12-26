package core

import (
	"slices"
	"sort"
)

// ServiceCatalogue is what is known about every service a design can name (ADR-010). It is plain data handed in
// by the caller: core never loads it and never names a provider or a service itself.
type ServiceCatalogue struct {
	services map[string]CatalogueService
	// asked has the answers given so far, for a caller that asks the same questions many times. nil: nothing is kept.
	asked map[string]ConnectionCheck
}

// remembering is the same catalogue for one caller, which gets each answer worked out once.
func (c ServiceCatalogue) remembering() ServiceCatalogue {
	c.asked = map[string]ConnectionCheck{}
	return c
}

// NewServiceCatalogue indexes services by id. A later entry with the same id replaces an earlier one; the loader
// refuses duplicates before they get here.
func NewServiceCatalogue(services []CatalogueService) ServiceCatalogue {
	c := ServiceCatalogue{services: make(map[string]CatalogueService, len(services))}
	for _, s := range services {
		c.services[s.ID] = s
	}
	return c
}

// Service looks one identity up.
func (c ServiceCatalogue) Service(id string) (CatalogueService, bool) {
	s, ok := c.services[id]
	return s, ok
}

// IDs lists every identity, sorted.
func (c ServiceCatalogue) IDs() []string {
	ids := make([]string, 0, len(c.services))
	for id := range c.services {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// ServiceRole marks the identities that are not ends of traffic. The routing and permission engines judge those.
type ServiceRole string

const (
	RoleNetworkPart ServiceRole = "network_part"
	RoleIdentity    ServiceRole = "identity"
)

// CatalogueService is one identity. Being listed is not being reviewed: Record is nil until somebody has written
// down, with citations, what the service can connect to.
type CatalogueService struct {
	ID       string
	Name     string
	Provider string
	// ProviderName is what people call the provider, for sentences.
	ProviderName string
	Role         ServiceRole
	// PolicyDocuments is set for an identity whose permissions are written in policy documents, the only kind the permission
	// engine reads.
	PolicyDocuments bool
	// States are settings the identity itself settles, e.g. a serverless variant that has its own resource type.
	States map[string]string
	Record *ServiceRecord
	// Unconfirmed are the questions about sending from this service that nobody can answer until a changed page has
	// been read again (ADR-011).
	Unconfirmed []UnconfirmedAnswer
}

// UnconfirmedAnswer is a question whose answer rested on words that are no longer on their page. It holds for these
// two services, for the settings it names and for exactly these purposes, with "" for an arrow that states none.
type UnconfirmedAnswer struct {
	To           string
	When, ToWhen SettingMatch
	SignIn       bool // asked about an authenticates_via arrow
	ByResource   bool // asked about a resource that is the connection
	Purposes     []string
	Reason       string
}

// ConnectionEvidence is one cited sentence: the words, where they are, and the day somebody read them there.
type ConnectionEvidence struct {
	URL     string `json:"url"`
	Quote   string `json:"quote"`
	Checked string `json:"checked"`
}

// ServiceRecord is the reviewed knowledge about a service. Several identities may share one.
type ServiceRecord struct {
	ID               string
	RunsCustomerCode CitedAnswer
	Settings         []ServiceSetting
	Accepts          []AcceptedTraffic
	MayAccept        []OptionalTraffic
	Connections      []DocumentedConnection
	NotSupported     []UnsupportedConnection
	ClosedLists      []ClosedList
	// Outbound covers what the service sends, Inbound what it brings in by itself. Nil means not surveyed, and
	// then "we found no documented way" can never be said.
	Outbound *ServiceSurvey
	Inbound  *ServiceSurvey
	// Address is how calls to its API are reached, when they go to an address the provider runs.
	Address *ServiceAddress
	// CallsFrom says where code running in this service calls from. Empty means from where the design places it.
	CallsFrom []CallerPlace
}

// CitedAnswer is a yes or no with its evidence.
type CitedAnswer struct {
	Yes bool
	// OnlyInJobs marks code that runs only in jobs or sessions that something has to start, such as a build.
	OnlyInJobs bool
	Conditions []string
	Evidence   []ConnectionEvidence
}

// ServiceSetting is a design choice that changes what the service can connect to.
type ServiceSetting struct {
	Key    string
	Label  string
	Values []SettingValue
}

// SettingValue is one choice. Also lists other spellings a design may use for it.
type SettingValue struct {
	Value string
	Label string
	Also  []string
}

// SettingMatch says which settings a fact holds for. Nil means it holds whatever the settings are.
type SettingMatch map[string][]string

// TrafficKind is what a service takes at its front door.
type TrafficKind string

const (
	TrafficHTTP          TrafficKind = "http"
	TrafficHTTPS         TrafficKind = "https"
	TrafficTCP           TrafficKind = "tcp"
	TrafficUDP           TrafficKind = "udp"
	TrafficDataAPI       TrafficKind = "data_api"
	TrafficManagementAPI TrafficKind = "management_api"
)

// TrafficKinds lists every kind.
var TrafficKinds = []TrafficKind{TrafficHTTP, TrafficHTTPS, TrafficTCP, TrafficUDP, TrafficDataAPI, TrafficManagementAPI}

// AcceptedTraffic is one kind of traffic a service takes from any caller that is allowed in.
type AcceptedTraffic struct {
	Kind       TrafficKind
	When       SettingMatch
	Conditions []string
	Port       *DocumentedPort
	// Except names not-supported mechanisms this general rule must never paper over.
	Except []string
	// NamedCallersOnly says why code cannot simply call the service: only a sender that a connection names can use it.
	// Empty means any code that is let in can.
	NamedCallersOnly string
	Evidence         []ConnectionEvidence
}

// OptionalTraffic is traffic a service takes only after somebody turned it on, and no setting of a design says whether
// that is so. A request on its port is neither taken nor refused, and it makes no connection possible.
type OptionalTraffic struct {
	Kind     TrafficKind
	When     SettingMatch
	Port     int
	Because  string
	Evidence []ConnectionEvidence
}

// DocumentedPort is the port a provider documents as the default. It is only ever suggested, never assumed silently.
type DocumentedPort struct {
	Number   int
	Evidence []ConnectionEvidence
}

// ServiceRef is the other end of a fact: one service, any service that runs customer code, or any service that
// takes a kind of traffic. Exactly one of the three is set. When is about that other end's settings.
type ServiceRef struct {
	ID               string
	RunsCustomerCode bool
	Accepts          TrafficKind
	When             SettingMatch
	// Same names settings that must have one value at both ends, e.g. a copy that runs the same engine.
	Same []string
}

// ConnectionOpener says who opens the connection, which is not always the end the data leaves from.
type ConnectionOpener string

const (
	OpenerSource ConnectionOpener = "source"
	OpenerTarget ConnectionOpener = "target"
	// OpenerServiceSide is a delivery the provider makes on its own network; the design's network plays no part.
	OpenerServiceSide ConnectionOpener = "service_side"
	// OpenerUnknown is only ever an answer, never data: the documented ways differ.
	OpenerUnknown ConnectionOpener = "unknown"
)

// ConnectionSender says whether something the customer wrote makes the call, or the service does once configured.
type ConnectionSender string

const (
	SenderCustomerCode ConnectionSender = "customer_code"
	SenderService      ConnectionSender = "service"
)

// What a connection can be for (ADR-009). The words are the ones designs use.
const (
	useRequest        = string(PurposeRequest)
	useEvent          = string(PurposeEvent)
	useLogOrExport    = string(PurposeLogOrExport)
	useReplication    = string(PurposeReplication)
	useAdministration = string(PurposeAdministration)
)

var connectionUses = []string{useRequest, useEvent, useLogOrExport, useReplication, useAdministration}

// applicationUses are the purposes of application traffic: what an arrow without a purpose most likely means.
var applicationUses = []string{useEvent, useLogOrExport, useRequest}

// ConnectionUses lists every purpose the evaluator understands.
func ConnectionUses() []string { return append([]string(nil), connectionUses...) }

// DocumentedConnection is one mechanism the provider documents, between this service and others. To means this
// service sends, From means it receives; both means the same mechanism is drawn either way round.
type DocumentedConnection struct {
	Mechanism string
	Summary   string
	To, From  []ServiceRef
	// MaybeAlso are ends the provider's own wording leaves open. They are never "possible" and never warned about.
	MaybeAlso []ServiceRef
	Purposes  []string
	// OnlyWhenStated keeps the mechanism out of the answer until the arrow states one of its purposes: an arrow without
	// one most likely means something else, such as the data in a database and not events about the database itself.
	OnlyWhenStated bool
	// OnlyLookup marks a mechanism that only tells whoever asks where a name leads. Nothing is sent to the other end.
	OnlyLookup bool
	Opener     ConnectionOpener
	Sender     ConnectionSender
	When       SettingMatch
	// Conditions are what has to be set up for every other end, and OnlyFor what some of them need as well.
	Conditions []string
	OnlyFor    []EndConditions
	// Except names not-supported mechanisms a fact about a kind of service must never paper over.
	Except []string
	// SignsIn marks the mechanisms an authenticates_via arrow can mean.
	SignsIn  bool
	Evidence []ConnectionEvidence
	// ExamplePort is the port the provider's own example uses. It is offered to a person and never assumed.
	ExamplePort *DocumentedPort
	// FromProvider is the provider saying it makes this call from its own network, wherever the component is placed.
	FromProvider []ConnectionEvidence
}

// EndConditions are what has to be set up when the other end is one of these.
type EndConditions struct {
	Ends       []ServiceRef
	Conditions []string
}

// conditionsFor lists what has to be set up when other is the other end.
func (c DocumentedConnection) conditionsFor(other CatalogueService) []string {
	out := slices.Clone(c.Conditions)
	for _, only := range c.OnlyFor {
		if namesEnd(only.Ends, other) {
			out = append(out, only.Conditions...)
		}
	}
	return out
}

// UnsupportedConnection is the provider saying no.
type UnsupportedConnection struct {
	Mechanism string
	Statement string
	To, From  []ServiceRef
	Purposes  []string
	// CoversUnstated is set when an arrow without a purpose between these two can only mean what is refused.
	CoversUnstated bool
	When           SettingMatch
	Fix            string
	Evidence       []ConnectionEvidence
}

// ClosedList is a complete list, in the provider's words, of the other ends one feature has. A feature that works in
// more than one way (a push to a web address, a delivery inside the provider) is several mechanisms with one list. It
// denies only when the design states that feature; StatedBy says which purposes do.
type ClosedList struct {
	Mechanisms          []string
	Summary             string
	LimitsTo, LimitFrom bool
	Items               []ServiceRef
	When                SettingMatch
	StatedBy            []string
	Fix                 string
	Evidence            []ConnectionEvidence
}

// The kinds of traffic an outbound survey has to have looked for before "no documented way" can be said.
var requiredSurveyClasses = []string{"requests", "logs", "events", "notifications", "backup_export", "ml"}

const surveyReplication = "replication"

// RequiredSurveyClasses lists what every outbound survey must cover.
func RequiredSurveyClasses() []string { return append([]string(nil), requiredSurveyClasses...) }

// SurveyClasses lists what an outbound survey can cover: the six it must, then replication, which only matters
// when the question is about replication.
func SurveyClasses() []string {
	return append(RequiredSurveyClasses(), surveyReplication)
}

// ServiceSurvey records that somebody looked for every way the service sends (or brings in) data, and when.
type ServiceSurvey struct {
	Checked string
	// Covers lists the classes looked for. Only an outbound survey has them.
	Covers     []string
	When       SettingMatch
	Exceptions []SurveyException
	Fix        string
	Evidence   []ConnectionEvidence
}

// SurveyException is a setting for which the survey proves nothing.
type SurveyException struct {
	When    SettingMatch
	Because string
	// WarnWhenUnstated keeps the warning, naming this exception, when the design does not state the setting.
	WarnWhenUnstated bool
	Evidence         []ConnectionEvidence
}
