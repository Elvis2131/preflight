// This file records what the bundle hands to a module call. Ingest does not read what a module contains, so
// a module given a VPC may connect it to another one, and a module given a route table may add routes to it.
// Neither may be read as "not connected" or "no such route", because both of those are denies.
package ingest

import (
	"sort"

	"github.com/hashicorp/hcl/v2"

	"preflight/core"
)

// moduleCall is one `module` block and the bundle's own resources among its inputs.
type moduleCall struct {
	key    string // e.g. "module.network"
	inputs []ResourceRef
}

// moduleCallsIn returns every module call, following local values to the resources behind them.
func moduleCallsIn(files []parsedFile) []moduleCall {
	locals := map[string]hcl.Expression{}
	for _, f := range files {
		for _, block := range f.body.Blocks {
			if block.Type == "locals" {
				for name, attr := range block.Body.Attributes {
					locals[name] = attr.Expr
				}
			}
		}
	}

	var calls []moduleCall
	for _, f := range files {
		for _, block := range f.body.Blocks {
			if block.Type != "module" || len(block.Labels) != 1 {
				continue
			}
			found := map[string]ResourceRef{}
			seenLocal := map[string]bool{}
			var collect func(hcl.Expression)
			collect = func(expr hcl.Expression) {
				for _, trav := range expr.Variables() {
					if ref, ok := resourceRefFromTraversal(trav); ok {
						found[ref.Key()] = ref
						continue
					}
					if len(trav) < 2 || trav.RootName() != "local" {
						continue
					}
					if attr, ok := trav[1].(hcl.TraverseAttr); ok && locals[attr.Name] != nil && !seenLocal[attr.Name] {
						seenLocal[attr.Name] = true
						collect(locals[attr.Name])
					}
				}
			}
			for name, attr := range block.Body.Attributes {
				if name != "depends_on" { // ordering only: it hands the module nothing
					collect(attr.Expr)
				}
			}
			call := moduleCall{key: "module." + block.Labels[0]}
			for _, ref := range found {
				call.inputs = append(call.inputs, ref)
			}
			sort.Slice(call.inputs, func(i, j int) bool { return call.inputs[i].Key() < call.inputs[j].Key() })
			calls = append(calls, call)
		}
	}
	return calls
}

// stampModuleInputs records each call on the VPCs and route tables it was given. A module given a subnet or
// a route table was given a way into the VPC it belongs to.
func stampModuleInputs(nodes []core.Node, calls []moduleCall, byKey map[string]ParsedResource) {
	byID := map[string]int{}
	for i, n := range nodes {
		byID[n.ID] = i
	}
	role := func(id string) any {
		if i, ok := byID[id]; ok {
			return nodes[i].RawAttributes["network_role"]
		}
		return nil
	}
	record := func(id, attr string, entry map[string]any) {
		attrs := nodes[byID[id]].RawAttributes
		cur, _ := attrs[attr].([]map[string]any)
		attrs[attr] = append(cur, entry)
	}
	for _, call := range calls {
		vpcs := map[string]bool{}
		for _, in := range call.inputs {
			switch role(in.Key()) {
			case "vpc":
				vpcs[in.Key()] = true
			case "route_table":
				record(in.Key(), core.UnmodelledRoutesAttr, map[string]any{"destination_cidr": "", "target_kind": "", "added_by": call.key})
				fallthrough
			case "subnet":
				for _, ref := range byKey[in.Key()].References {
					if role(ref.Key()) == "vpc" {
						vpcs[ref.Key()] = true
					}
				}
			}
		}
		ids := make([]string, 0, len(vpcs))
		for id := range vpcs {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			record(id, core.UnmodelledLinksAttr, map[string]any{"resource": call.key, "hub": true, "module": true})
		}
	}
}
