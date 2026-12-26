package providers

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The shape of a service record: what one service can connect to, each fact with its citation (ADR-010).
// providers/README.md explains every field to the person writing one. Unknown keys fail loading.

type directoryFile struct {
	Provider   string              `yaml:"provider"`
	DocsHost   string              `yaml:"docs_host"`
	Identities []directoryIdentity `yaml:"identities"`
}

type directoryIdentity struct {
	ID         string   `yaml:"id"`
	Name       string   `yaml:"name"`
	AlsoCalled []string `yaml:"also_called"`
	Role       string   `yaml:"role"`
}

type groupsFile struct {
	Groups []serviceGroup `yaml:"groups"`
}

type serviceGroup struct {
	Name    string   `yaml:"name"`
	Meaning string   `yaml:"meaning"`
	Members []string `yaml:"members"`
}

type serviceFile struct {
	ID                 string           `yaml:"id"`
	Also               []alsoIdentity   `yaml:"also"`
	RunsCustomerCode   *customerCode    `yaml:"runs_customer_code"`
	Settings           []settingRecord  `yaml:"settings"`
	Accepts            []acceptRecord   `yaml:"accepts"`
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
}

type alsoIdentity struct {
	ID      string            `yaml:"id"`
	States  map[string]string `yaml:"states"`
	Sources []source          `yaml:"sources"`
}

type customerCode struct {
	Answer     *bool    `yaml:"answer"`
	Conditions []string `yaml:"conditions"`
	Sources    []source `yaml:"sources"`
}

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
	Traffic     string       `yaml:"traffic"`
	When        *when        `yaml:"when"`
	Conditions  []string     `yaml:"conditions"`
	DefaultPort *defaultPort `yaml:"default_port"`
	Except      []string     `yaml:"except"`
	Sources     []source     `yaml:"sources"`
}

type defaultPort struct {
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
	OpenedBy   string     `yaml:"opened_by"`
	SentBy     string     `yaml:"sent_by"`
	SignsIn    bool       `yaml:"signs_in"`
	When       *when      `yaml:"when"`
	Conditions []string   `yaml:"conditions"`
	Except     []string   `yaml:"except"`
	Sources    []source   `yaml:"sources"`
}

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
}

type closedListItem struct {
	Text       string     `yaml:"text"`
	Services   []otherEnd `yaml:"services"`
	NoIdentity bool       `yaml:"no_identity"`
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
