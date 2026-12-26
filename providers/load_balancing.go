package providers

import (
	"fmt"
	"slices"
)

// LoadBalancingMapping says how a load balancer listens and what it can send traffic to, by its type. The generator reads
// it to write the listener, the target group and the attachments. No verdict comes from it.
type LoadBalancingMapping struct {
	// TypeSetting is the service setting that states the type.
	TypeSetting string `yaml:"type_setting"`
	// NeedCertificate are the protocols for which the listener needs a server certificate.
	NeedCertificate []string `yaml:"need_certificate"`
	// SecurityPolicy is the TLS policy the provider recommends for a listener with one of those protocols.
	SecurityPolicy string                      `yaml:"security_policy"`
	Types          map[string]LoadBalancerType `yaml:"types"`
	// Sources are required: the documentation pages and their words.
	Sources []LoadBalancingSource `yaml:"sources"`
}

// LoadBalancerType is one type of load balancer. A type that is not listed is one the generator writes no listener for.
type LoadBalancerType struct {
	// Protocols are the ones its listeners and its targets can speak.
	Protocols []string `yaml:"protocols"`
	// ProtocolOfPort is the protocol a port stands for. A port that is not listed can carry any of the type's protocols.
	ProtocolOfPort map[int]string `yaml:"protocol_of_port,omitempty"`
	// TargetTypes is the target_type under which a resource of each type is registered.
	TargetTypes map[string]string `yaml:"target_types"`
}

// LoadBalancingSource is a page, its words and the day they were read.
type LoadBalancingSource struct {
	URL     string `yaml:"url"`
	Quote   string `yaml:"quote"`
	Checked string `yaml:"checked"`
}

func (m ResourceMapping) validateLoadBalancing() error {
	lb := m.LoadBalancing
	if lb == nil {
		return nil
	}
	if !slices.ContainsFunc(m.ServiceSettings, func(s ServiceSettingSource) bool { return s.Key == lb.TypeSetting }) {
		return fmt.Errorf("mapping %s: load_balancing.type_setting %q must be one of its service_settings", m.ResourceType, lb.TypeSetting)
	}
	if len(lb.NeedCertificate) > 0 && lb.SecurityPolicy == "" {
		return fmt.Errorf("mapping %s: load_balancing.security_policy is required with need_certificate", m.ResourceType)
	}
	if len(lb.Types) == 0 || len(lb.Sources) == 0 {
		return fmt.Errorf("mapping %s: load_balancing requires types and sources", m.ResourceType)
	}
	for name, t := range lb.Types {
		if len(t.TargetTypes) == 0 || len(t.Protocols) == 0 {
			return fmt.Errorf("mapping %s: load_balancing type %q requires protocols and target_types", m.ResourceType, name)
		}
		for port, p := range t.ProtocolOfPort {
			if !slices.Contains(t.Protocols, p) {
				return fmt.Errorf("mapping %s: load_balancing type %q has %s on port %d, which is none of its protocols", m.ResourceType, name, p, port)
			}
		}
	}
	for _, s := range lb.Sources {
		if s.URL == "" || s.Quote == "" || s.Checked == "" {
			return fmt.Errorf("mapping %s: every source of load_balancing requires url, quote and checked", m.ResourceType)
		}
	}
	return nil
}
