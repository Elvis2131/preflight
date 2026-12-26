package providers

import (
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The shape of a service record: what one service can connect to, each fact with its citation (ADR-010).
// providers/README.md explains every field to the person writing one. Unknown keys fail loading.

type directoryFile struct {
	Provider     string              `yaml:"provider"`
	ProviderName string              `yaml:"provider_name"`
	DocsHost     string              `yaml:"docs_host"`
	Identities   []directoryIdentity `yaml:"identities"`
}

type directoryIdentity struct {
	ID         string   `yaml:"id"`
	Name       string   `yaml:"name"`
	AlsoCalled []string `yaml:"also_called"`
	SearchedAs []string `yaml:"searched_as"` // words people look for it with, which are not its names: no quote rests on them
	Role       string   `yaml:"role"`
	// Permissions is policy_documents for an identity whose permissions are written in those (core.PolicyDocument).
	Permissions string `yaml:"permissions"`
	// Availability is there when the provider has ended the service, will end it or has closed it to new customers.
	Availability *availabilityFact `yaml:"availability"`
}

// availabilityFact says one of the first four. See listings.go for the words each of them becomes.
type availabilityFact struct {
	EndedOn             string   `yaml:"ended_on"`
	EndsOn              string   `yaml:"ends_on"`
	TakesNoNewCustomers bool     `yaml:"takes_no_new_customers"`
	Summary             string   `yaml:"summary"`
	Note                string   `yaml:"note"`
	Sources             []source `yaml:"sources"`
}

type groupsFile struct {
	Groups []serviceGroup `yaml:"groups"`
}

type serviceGroup struct {
	Name    string   `yaml:"name"`
	Meaning string   `yaml:"meaning"`
	Members []string `yaml:"members"`
}

// addressesFile says which services are called at an address the provider runs, and every way there from a design. It is
// one file because the ways are the same for every service.
type addressesFile struct {
	Port   *documentedPort `yaml:"port"`
	Public []source        `yaml:"public"`
	WayOut []source        `yaml:"way_out"`
	// The two kinds of private endpoint, calls that only an endpoint's own name reaches, and an endpoint's policy.
	RouteEndpoint   []source `yaml:"route_endpoint"`
	AddressEndpoint []source `yaml:"address_endpoint"`
	OwnName         []source `yaml:"own_name"`
	NameLookup      []source `yaml:"name_lookup"`   // what names need in a network before they lead to an endpoint
	OnePerTable     []source `yaml:"one_per_table"` // a route table takes one endpoint for a service
	OnePerZone      []source `yaml:"one_per_zone"`  // an endpoint takes one subnet in a zone
	Policy          []source `yaml:"policy"`
	EndpointWords   *struct {
		Called  string             `yaml:"called"`
		Route   *endpointKindWords `yaml:"route"`
		Address *endpointKindWords `yaml:"address"`
	} `yaml:"endpoint_words"`
	// EndpointNames is the page that lists every endpoint name, and what stands in front of a name there.
	EndpointNames *endpointNames     `yaml:"endpoint_names"`
	Services      []addressedService `yaml:"services"`
	NotReviewed   []notReviewed      `yaml:"not_reviewed"`
	CallsFrom     []callsFrom        `yaml:"calls_from"`
	MadeByCloud   []madeByCloud      `yaml:"made_by_provider"`
	Outside       []outsideNetwork   `yaml:"outside_network"`
}

type endpointKindWords struct {
	Called  string   `yaml:"called"`
	Says    string   `yaml:"says"`
	But     string   `yaml:"but"`
	Sources []source `yaml:"sources"`
}

type endpointNames struct {
	URL     string `yaml:"url"`
	Prefix  string `yaml:"prefix"`
	Checked string `yaml:"checked"`
	// Unconfirmed is the day the page no longer had the prefix. The same below, for a name and for the other names.
	Unconfirmed string `yaml:"unconfirmed"`
}

type addressedService struct {
	ID    string        `yaml:"id"`
	Names []addressName `yaml:"names"`
	// OtherNames are endpoint names for parts of the service, or for special addresses, that Names leaves out.
	OtherNames []string `yaml:"other_names"`
	// OtherNamesOn are more of them, on pages other than EndpointNames.
	OtherNamesOn []namesOnPage `yaml:"other_names_on"`
	Unconfirmed  string        `yaml:"unconfirmed"` // one of OtherNames is no longer on its page
}

type namesOnPage struct {
	Page        string   `yaml:"page"`
	Names       []string `yaml:"names"`
	Checked     string   `yaml:"checked"`
	Unconfirmed string   `yaml:"unconfirmed"`
}

type addressName struct {
	Name          string     `yaml:"name"`
	PublicAddress string     `yaml:"public_address"`
	Page          string     `yaml:"page"` // lists the public address
	Endpoints     []string   `yaml:"endpoints"`
	EndpointPage  string     `yaml:"endpoint_page"` // lists the endpoint name, when EndpointNames does not
	OnlyFor       []string   `yaml:"only_for"`
	OwnNameOnly   []source   `yaml:"own_name_only"`
	NotEnough     *notEnough `yaml:"not_enough"`
	Checked       string     `yaml:"checked"`
	Unconfirmed   string     `yaml:"unconfirmed"`
}

// notEnough says what else a call needs. Service and Endpoint are that other service and the kind of endpoint the page
// asks for there, when Preflight can check it.
type notEnough struct {
	Because  string   `yaml:"because"`
	Service  string   `yaml:"service"`
	Endpoint string   `yaml:"endpoint"`
	Sources  []source `yaml:"sources"`
}

type because struct {
	Because string   `yaml:"because"`
	Sources []source `yaml:"sources"`
}

type notReviewed struct {
	ID      string `yaml:"id"`
	Because string `yaml:"because"`
}

type callsFrom struct {
	ID              string   `yaml:"id"`
	When            *when    `yaml:"when"`
	Place           string   `yaml:"place"`
	NoPublicAddress bool     `yaml:"no_public_address"`
	Sources         []source `yaml:"sources"`
}

type madeByCloud struct {
	ID         string   `yaml:"id"`
	Mechanisms []string `yaml:"mechanisms"`
	Sources    []source `yaml:"sources"`
}

// outsideNetwork is about services that are in no subnet of a design, whatever their settings.
type outsideNetwork struct {
	Services []string `yaml:"services"`
	Sources  []source `yaml:"sources"`
}

type serviceFile struct {
	ID                 string           `yaml:"id"`
	Also               []alsoIdentity   `yaml:"also"`
	RunsCustomerCode   *customerCode    `yaml:"runs_customer_code"`
	Settings           []settingRecord  `yaml:"settings"`
	Accepts            []acceptRecord   `yaml:"accepts"`
	AcceptsFromNamed   []acceptRecord   `yaml:"accepts_from_named_callers"`
	AcceptsIfTurnedOn  []optionalRecord `yaml:"accepts_if_turned_on"`
	AdministrationOnly bool             `yaml:"administration_only"`
	Connections        []connectionFact `yaml:"connections"`
	NotSupported       []unsupported    `yaml:"not_supported"`
	ClosedLists        []closedList     `yaml:"closed_lists"`
	OutboundSurvey     *outboundSurvey  `yaml:"outbound_survey"`
	InboundSurvey      *inboundSurvey   `yaml:"inbound_survey"`

	file string
}

type source struct {
	URL     string `yaml:"url"`
	Quote   string `yaml:"quote"`
	Checked string `yaml:"checked"`
	// Unconfirmed is the day the words were no longer on the page. See unconfirmed.go for what that does.
	Unconfirmed string `yaml:"unconfirmed"`
}

type alsoIdentity struct {
	ID      string            `yaml:"id"`
	States  map[string]string `yaml:"states"`
	Sources []source          `yaml:"sources"`
}

type customerCode struct {
	Answer     string   `yaml:"answer"` // true, false, or jobs: only in jobs or sessions that something has to start
	Conditions []string `yaml:"conditions"`
	Sources    []source `yaml:"sources"`
}

const codeInJobs = "jobs"

func (c *customerCode) yes() bool { return c != nil && (c.Answer == "true" || c.Answer == codeInJobs) }

type settingRecord struct {
	Key                string         `yaml:"key"`
	Label              string         `yaml:"label"`
	TerraformAttribute string         `yaml:"terraform_attribute"`
	Values             []settingValue `yaml:"values"`
	Sources            []source       `yaml:"sources"`
}

type settingValue struct {
	Value string   `yaml:"value"`
	Label string   `yaml:"label"`
	Also  []string `yaml:"also"`
}

type acceptRecord struct {
	Traffic     string          `yaml:"traffic"`
	When        *when           `yaml:"when"`
	Conditions  []string        `yaml:"conditions"`
	DefaultPort *documentedPort `yaml:"default_port"`
	Except      []string        `yaml:"except"`
	Because     string          `yaml:"because"` // only in accepts_from_named_callers
	Sources     []source        `yaml:"sources"`
}

type optionalRecord struct {
	Traffic string   `yaml:"traffic"`
	Port    int      `yaml:"port"`
	When    *when    `yaml:"when"`
	Because string   `yaml:"because"`
	Sources []source `yaml:"sources"`
}

type documentedPort struct {
	Number  int      `yaml:"number"`
	Sources []source `yaml:"sources"`
}

type connectionFact struct {
	Mechanism  string     `yaml:"mechanism"`
	Summary    string     `yaml:"summary"`
	To         []otherEnd `yaml:"to"`
	From       []otherEnd `yaml:"from"`
	MaybeAlso  []otherEnd `yaml:"maybe_also"`
	CoversEnds string     `yaml:"covers_ends_because"`
	Purpose    []string   `yaml:"purpose"`
	OnlyStated []string   `yaml:"only_when_stated"`
	OpenedBy   string     `yaml:"opened_by"`
	SentBy     string     `yaml:"sent_by"`
	SignsIn    bool       `yaml:"signs_in"`
	OnlyLookup bool       `yaml:"only_a_lookup"`
	When       *when      `yaml:"when"`
	Conditions []string   `yaml:"conditions"`
	// ConditionsFor are more conditions, for some of the other ends only.
	ConditionsFor []endConditions `yaml:"conditions_for"`
	Except        []string        `yaml:"except"`
	// ExamplePort is the port the provider's own example uses. It is offered to a person and never assumed.
	ExamplePort *documentedPort `yaml:"example_port"`
	Sources     []source        `yaml:"sources"`
}

type endConditions struct {
	Ends       []string `yaml:"ends"` // as to, from or a group names them
	Conditions []string `yaml:"conditions"`
}

// purposes are what the connection is for, whether or not the arrow has to state it.
func (c connectionFact) purposes() []string { return slices.Concat(c.Purpose, c.OnlyStated) }

type unsupported struct {
	Mechanism      string     `yaml:"mechanism"`
	Statement      string     `yaml:"statement"`
	To             []otherEnd `yaml:"to"`
	From           []otherEnd `yaml:"from"`
	CoversEnds     string     `yaml:"covers_ends_because"`
	Purpose        []string   `yaml:"purpose"`
	CoversUnstated string     `yaml:"covers_unstated_because"`
	When           *when      `yaml:"when"`
	Fix            string     `yaml:"fix"`
	Sources        []source   `yaml:"sources"`
}

type closedList struct {
	Mechanisms []string         `yaml:"mechanisms"`
	Summary    string           `yaml:"summary"`
	Limits     []string         `yaml:"limits"`
	Count      int              `yaml:"count"`
	Items      []closedListItem `yaml:"items"`
	When       *when            `yaml:"when"`
	StatedBy   *statedBy        `yaml:"stated_by"`
	Fix        string           `yaml:"fix"`
	Sources    []source         `yaml:"sources"`
	// Unconfirmed is the day the page's list was no longer the same as Items.
	Unconfirmed string `yaml:"unconfirmed"`
}

type closedListItem struct {
	Text       string     `yaml:"text"`
	Services   []otherEnd `yaml:"services"`
	NoIdentity bool       `yaml:"no_identity"`
	// Unconfirmed is the day this item was no longer on the page's list.
	Unconfirmed string `yaml:"unconfirmed"`
}

type statedBy struct {
	Purpose []string `yaml:"purpose"`
	Because string   `yaml:"because"`
}

type outboundSurvey struct {
	Checked    string                 `yaml:"checked"`
	Covers     map[string]surveyClass `yaml:"covers"`
	When       *when                  `yaml:"when"`
	Exceptions []surveyException      `yaml:"exceptions"`
	Fix        string                 `yaml:"fix"`
}

type surveyClass struct {
	Found   []string `yaml:"found"`
	Sources []source `yaml:"sources"`
}

type inboundSurvey struct {
	Checked    string            `yaml:"checked"`
	Found      []string          `yaml:"found"`
	When       *when             `yaml:"when"`
	Exceptions []surveyException `yaml:"exceptions"`
	Sources    []source          `yaml:"sources"`
}

type surveyException struct {
	When         *when    `yaml:"when"`
	Because      string   `yaml:"because"`
	WhenUnstated string   `yaml:"when_unstated"`
	Sources      []source `yaml:"sources"`
}

// when is the word any, or a map from a setting to the values the fact holds for.
type when struct {
	any    bool
	values map[string][]string
}

func (w *when) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		if n.Value != "any" {
			return fmt.Errorf("line %d: when is either the word any or a setting with the values it holds for, not %q", n.Line, n.Value)
		}
		w.any = true
		return nil
	}
	if err := n.Decode(&w.values); err != nil {
		return err
	}
	if len(w.values) == 0 {
		return fmt.Errorf("line %d: when is empty; write any if the settings make no difference", n.Line)
	}
	return nil
}

// otherEnd is a service id, group:NAME, accepts:TRAFFIC or runs:customer_code. The long form adds when, about the
// settings of that other service, and same, the setting that must have one value at both ends (or the word none).
type otherEnd struct {
	name string
	when *when
	same string
	line int
}

func (o *otherEnd) UnmarshalYAML(n *yaml.Node) error {
	o.line = n.Line
	if n.Kind == yaml.ScalarNode {
		o.name = n.Value
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: expected a service id, or service with when", n.Line)
	}
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]
		if seen[key.Value] {
			return fmt.Errorf("line %d: %s is given twice", key.Line, key.Value)
		}
		seen[key.Value] = true
		switch key.Value {
		case "service":
			o.name = value.Value
		case "same":
			if value.Kind != yaml.ScalarNode || value.Value == "" {
				return fmt.Errorf("line %d: same is one setting, or the word none", key.Line)
			}
			o.same = value.Value
		case "when":
			o.when = &when{}
			if err := o.when.UnmarshalYAML(value); err != nil {
				return err
			}
		default:
			return fmt.Errorf("line %d: field %s not found; expected service, when and same", key.Line, key.Value)
		}
	}
	return nil
}

func (o otherEnd) selector() (kind, value string) {
	if k, v, ok := strings.Cut(o.name, ":"); ok && (k == "group" || k == "accepts" || k == "runs") {
		return k, v
	}
	return "", o.name
}
