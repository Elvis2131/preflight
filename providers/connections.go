package providers

import (
	"fmt"
	"strings"

	"preflight/core"
)

// StatedConnectionMapping says which attributes of a resource name the two services it joins, and which way the data
// goes. Whether the two can be joined that way is not said here: the service data answers that (ADR-010).
type StatedConnectionMapping struct {
	// Name tells the connections of one resource type apart. Required when there is more than one.
	Name    string                 `yaml:"name,omitempty"`
	From    ConnectionEnd          `yaml:"from"`
	To      ConnectionEnd          `yaml:"to"`
	Purpose core.ConnectionPurpose `yaml:"purpose,omitempty"`
	// OnlyWhen names what has to be declared for the resource to state this connection at all.
	OnlyWhen *AttributeIs `yaml:"only_when,omitempty"`
	// Citation is required: the page that says what the attributes hold, and its words.
	Citation string `yaml:"citation"`
}

// ConnectionEnd is where one end is named: in an attribute, as a service that is no resource of the design, or both.
type ConnectionEnd struct {
	// Attribute holds the reference. "block.attribute" reads a nested block, and each block is a connection of its own.
	Attribute string `yaml:"attribute,omitempty"`
	// Through lists resource types that only stand for the end, and the attribute of theirs that names it: an alias of
	// a function names the function.
	Through map[string]string `yaml:"through,omitempty"`
	// Service is the end when there is no attribute to read, or when it is not declared.
	Service *NamedService `yaml:"service,omitempty"`
}

// NamedService is a service the design uses without having a resource for it.
type NamedService struct {
	// ID is the service's identity in the service directory.
	ID string `yaml:"id"`
	// Name is what to call it. Empty means the resource that states the connection is itself the service.
	Name string `yaml:"name,omitempty"`
	// Literal is a value of the attribute that names the same service.
	Literal string `yaml:"literal,omitempty"`
}

// AttributeIs holds when a top-level attribute is declared with one of Values, or with any value when there are none.
type AttributeIs struct {
	Attribute string   `yaml:"attribute"`
	Values    []string `yaml:"values,omitempty"`
}

// Block is the nested block the connection is read from, or "".
func (m StatedConnectionMapping) Block() string {
	if b := m.From.Block(); b != "" {
		return b
	}
	return m.To.Block()
}

// Block is the nested block an end is read from, or "".
func (e ConnectionEnd) Block() string {
	block, _, nested := strings.Cut(e.Attribute, ".")
	if !nested {
		return ""
	}
	return block
}

func (m ResourceMapping) validateStatedConnections() error {
	if m.Edge != nil || m.NodeType != "" || m.CapabilityLevel != "" || m.LocalCoverage != "" || len(m.Capabilities) > 0 || len(m.ServiceSettings) > 0 {
		return fmt.Errorf("mapping %s: states_connections stands alone: this resource is neither a node nor an edge", m.ResourceType)
	}
	names := map[string]bool{}
	for i, c := range m.StatesConnections {
		where := fmt.Sprintf("mapping %s: states_connections[%d]", m.ResourceType, i)
		if len(m.StatesConnections) > 1 && (c.Name == "" || names[c.Name]) {
			return fmt.Errorf("%s needs a name of its own", where)
		}
		names[c.Name] = true
		if c.Citation == "" {
			return fmt.Errorf("%s needs a citation", where)
		}
		if c.Purpose != "" && !c.Purpose.Known() {
			return fmt.Errorf("%s: unknown purpose %q", where, c.Purpose)
		}
		for _, e := range []ConnectionEnd{c.From, c.To} {
			switch {
			case e.Attribute == "" && e.Service == nil:
				return fmt.Errorf("%s: each end needs an attribute or a service", where)
			case e.Service != nil && e.Service.ID == "":
				return fmt.Errorf("%s: a service end needs an id", where)
			case e.Attribute == "" && (len(e.Through) > 0 || e.Service.Literal != ""):
				return fmt.Errorf("%s: through and literal only qualify attribute", where)
			}
		}
		if c.From.Attribute == "" && c.To.Attribute == "" {
			return fmt.Errorf("%s: at least one end has to come from the resource", where)
		}
		if a, b := c.From.Block(), c.To.Block(); a != "" && b != "" && a != b {
			return fmt.Errorf("%s: the two ends are read from different blocks", where)
		}
		if c.OnlyWhen != nil && c.OnlyWhen.Attribute == "" {
			return fmt.Errorf("%s: only_when needs an attribute", where)
		}
	}
	return nil
}
