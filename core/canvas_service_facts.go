package core

import (
	"fmt"
	"sort"
	"strings"
)

const (
	FactPurpose           = "CONNECTION-PURPOSE"
	FactSettingNoName     = "SETTING-NEEDS-A-NAME"
	FactSettingsNoService = "SETTINGS-NEED-A-SERVICE"
)

// ValidateCanvasServiceFacts returns every purpose Preflight does not know, every setting with no name and every
// node with settings but no service to apply them to, sorted by rule then resource, or nil. They would otherwise be
// lost without a word.
func ValidateCanvasServiceFacts(doc CanvasDocument) []PlacementViolation {
	var out []PlacementViolation
	for _, e := range doc.Edges {
		if e.Purpose == "" || e.Purpose.Known() {
			continue
		}
		names := make([]string, len(ConnectionPurposes))
		for i, p := range ConnectionPurposes {
			names[i] = string(p)
		}
		out = append(out, PlacementViolation{Rule: FactPurpose, ResourceID: e.ID, Source: "well-formedness",
			Message: fmt.Sprintf("%q is not a purpose a connection can have; use one of %s, or leave it out", string(e.Purpose), strings.Join(names, ", "))})
	}
	for _, n := range doc.Nodes {
		stated, unnamed := false, []string{}
		for k, v := range n.ServiceSettings {
			if strings.TrimSpace(v) == "" {
				continue
			}
			stated = true
			if strings.TrimSpace(k) == "" {
				unnamed = append(unnamed, v)
			}
		}
		sort.Strings(unnamed)
		for _, v := range unnamed {
			out = append(out, PlacementViolation{Rule: FactSettingNoName, ResourceID: n.ID, Source: "well-formedness",
				Message: fmt.Sprintf("the service setting %q has no name; say which setting it is, or remove it", v)})
		}
		if stated && n.ServiceID == "" {
			out = append(out, PlacementViolation{Rule: FactSettingsNoService, ResourceID: n.ID, Source: "well-formedness",
				Message: "it has service settings but no service; choose the service they belong to"})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Rule != out[j].Rule {
			return out[i].Rule < out[j].Rule
		}
		return out[i].ResourceID < out[j].ResourceID
	})
	return out
}
