package core

import "strings"

// ConnectionQuestionOf turns one arrow of a design into the question CheckConnection answers. source and target are
// the components the arrow starts and ends at; an empty Node, for one the design does not have, names no service.
func ConnectionQuestionOf(edge Edge, source, target Node) ConnectionQuestion {
	return ConnectionQuestion{Source: connectionEndOf(source), Target: connectionEndOf(target), Edge: edge.Type, Purpose: string(edge.Purpose)}
}

// connectionEndOf leaves out a setting whose value could not be read. Preflight then knows as little about it as about
// one the design never stated, so the answer has to hold for every value or name the setting to choose. The reason it
// could not be read stays on the node.
func connectionEndOf(n Node) ConnectionEnd {
	if n.Service == nil {
		return ConnectionEnd{}
	}
	end := ConnectionEnd{ServiceID: n.Service.ID}
	for _, s := range n.Service.Settings {
		if strings.TrimSpace(s.Value) == "" {
			continue
		}
		if end.Settings == nil {
			end.Settings = map[string]string{}
		}
		end.Settings[s.Key] = s.Value
	}
	return end
}
