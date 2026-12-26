package providers

import (
	"fmt"
	"strings"

	"preflight/core"
)

// RolePermissions is what a role has to allow before the services that use it can do their work. The generator reads it to
// say what a role in the code still lacks. No verdict comes from it.
type RolePermissions struct {
	// CallsTo are the services that let a caller in by the permissions of its role.
	CallsTo []CitedService `yaml:"calls_to"`
	// Policies are policies the provider keeps for one kind of work.
	Policies []RolePolicy `yaml:"policies"`
}

// CitedService is a service with the page and the words that say something about it.
type CitedService struct {
	Service string `yaml:"service"`
	URL     string `yaml:"url"`
	Quote   string `yaml:"quote"`
	Checked string `yaml:"checked"`
}

// RolePolicy is a policy of the provider that allows Service what it needs when it stands in a network of its own
// (InNetwork), or when it is started by what stands in a service of the type Reads.
type RolePolicy struct {
	Policy    string `yaml:"policy"`
	Service   string `yaml:"service"`
	InNetwork bool   `yaml:"in_network,omitempty"`
	Reads     string `yaml:"reads,omitempty"`
	URL       string `yaml:"url"`
	Quote     string `yaml:"quote"`
	Checked   string `yaml:"checked"`
}

func (m ResourceMapping) validateRolePermissions() error {
	p := m.RolePermissions
	if p == nil {
		return nil
	}
	if m.NodeType != core.NodeTypeIdentity {
		return fmt.Errorf("mapping %s: role_permissions needs node_type %s", m.ResourceType, core.NodeTypeIdentity)
	}
	for _, c := range p.CallsTo {
		if c.Service == "" || c.URL == "" || c.Quote == "" || c.Checked == "" {
			return fmt.Errorf("mapping %s: every calls_to of role_permissions requires service, url, quote and checked", m.ResourceType)
		}
	}
	for _, r := range p.Policies {
		if r.Service == "" || r.URL == "" || r.Checked == "" || r.Policy == "" || !strings.Contains(r.Quote, r.Policy) || r.InNetwork == (r.Reads != "") {
			return fmt.Errorf("mapping %s: policy %q of role_permissions requires service, url, checked, a quote that names it, and either in_network or reads", m.ResourceType, r.Policy)
		}
	}
	return nil
}
