package core

import (
	"fmt"
	"slices"
	"strings"
)

// ResourcesNotCheckedID is the finding that names what the source files hold and no check reads.
const ResourcesNotCheckedID = "finding.input.resources-not-checked"

// ResourceNotChecked is a resource, or a call to a module, that has no counterpart in the IR.
type ResourceNotChecked struct {
	Kind string // the resource type as written, or "module"
	Name string
}

// BuildResourcesNotCheckedFindings says which of them there are: one finding, or none when everything was read.
func BuildResourcesNotCheckedFindings(resources []ResourceNotChecked) []Finding {
	if len(resources) == 0 {
		return nil
	}
	names := map[string][]string{}
	var kinds, addresses []string
	for _, r := range resources {
		addresses = append(addresses, r.Kind+"."+r.Name)
		if names[r.Kind] == nil {
			kinds = append(kinds, r.Kind)
		}
		names[r.Kind] = append(names[r.Kind], r.Name)
	}
	slices.Sort(kinds)
	slices.Sort(addresses)

	prov := NewProvenance(KindDerived, "core/not_checked")
	na := func(reason string) AssessmentEnvelope { return NotAssessable[any](reason, prov).ToEnvelope() }
	f := Finding{ID: ResourcesNotCheckedID, Title: "Resources in the files that Preflight does not check", Dimensions: FailureMode{
		Trigger:            "the files hold resources that are not part of what was checked",
		AffectedComponents: addresses,
		Detection:          DetectionUnknown,
		Impact:             na("what these resources do for the design is not known"),
		Likelihood:         DeriveLikelihood(prov).ToEnvelope(),
		Detectability:      DeriveDetectability(DetectionUnknown, prov).ToEnvelope(),
		Recoverability: Recoverability{
			FailoverPathExists: na("what these resources do for the design is not known"),
			RPOFeasible:        na("what these resources do for the design is not known"),
		},
	}}
	for _, kind := range kinds {
		slices.Sort(names[kind])
		line := kind + ": " + strings.Join(names[kind], ", ")
		if kind == "module" {
			line += ". What is inside a module is not read"
		}
		f.Evidence = append(f.Evidence, EvidenceRef{Description: line})
	}
	what := "1 resource in these files is of a kind Preflight does not check, so nothing here is about it: "
	if len(resources) > 1 {
		what = fmt.Sprintf("%d resources in these files are of kinds Preflight does not check, so nothing here is about them: ", len(resources))
	}
	what += strings.Join(kinds, ", ")
	f.Outcome = na(what)
	return []Finding{f}
}
