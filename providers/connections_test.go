package providers

import (
	"testing"

	"preflight/core"
)

func TestStatedConnectionMapping_IsValidated(t *testing.T) {
	good := func() StatedConnectionMapping {
		return StatedConnectionMapping{From: ConnectionEnd{Attribute: "a"}, To: ConnectionEnd{Attribute: "b"}, Citation: "c"}
	}
	for name, change := range map[string]func(*ResourceMapping){
		"no citation":        func(m *ResourceMapping) { m.StatesConnections[0].Citation = "" },
		"an end with none":   func(m *ResourceMapping) { m.StatesConnections[0].To = ConnectionEnd{} },
		"unknown purpose":    func(m *ResourceMapping) { m.StatesConnections[0].Purpose = "gossip" },
		"two without a name": func(m *ResourceMapping) { m.StatesConnections = append(m.StatesConnections, good()) },
		"also a node":        func(m *ResourceMapping) { m.NodeType = core.NodeTypeCompute },
		"nothing to read": func(m *ResourceMapping) {
			s := &NamedService{ID: "x"}
			m.StatesConnections[0].From, m.StatesConnections[0].To = ConnectionEnd{Service: s}, ConnectionEnd{Service: s}
		},
	} {
		m := ResourceMapping{ResourceType: "t", StatesConnections: []StatedConnectionMapping{good()}}
		if err := m.validate(); err != nil {
			t.Fatalf("the good one: %v", err)
		}
		change(&m)
		if err := m.validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
