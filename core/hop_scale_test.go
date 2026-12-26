package core

import (
	"fmt"
	"testing"
)

// bigDesign has 1000 components, half of them functions that each call ten of the other half: 5000 connections. Ten
// components share a subnet and a security group. Everything is allowed, so every check of every hop runs.
func bigDesign() *IR {
	const components, callers, calls = 1000, 500, 10
	prov := NewProvenance(KindStated, DrawnDesignSource)
	ir := &IR{SchemaVersion: "1.5.0", VersionNumber: 1, VersionHash: "h"}
	node := func(id string, t NodeType, attrs map[string]any) *Node {
		ir.Nodes = append(ir.Nodes, Node{ID: id, Type: t, Resolution: ResolutionKnown, Provenance: prov, RawAttributes: attrs})
		return &ir.Nodes[len(ir.Nodes)-1]
	}
	edge := func(t EdgeType, from, to string) {
		ir.Edges = append(ir.Edges, Edge{ID: string(t) + ":" + from + ":" + to, Type: t, From: from, To: to, Resolution: ResolutionKnown, Provenance: prov})
	}
	node("vpc", NodeTypeNetworkBoundary, map[string]any{"network_role": "vpc"})
	id := func(i int) string { return fmt.Sprintf("c%04d", i) }
	for i := 0; i < components; i++ {
		subnet, group := fmt.Sprintf("net%03d", i/10), fmt.Sprintf("sg%03d", i/10)
		if i%10 == 0 {
			node(subnet, NodeTypeNetworkBoundary, map[string]any{"network_role": "subnet", "cidr_block": fmt.Sprintf("10.0.%d.0/24", i/10)})
			edge(EdgeTypeContainedIn, subnet, "vpc")
			rule := func(direction string) map[string]any {
				return map[string]any{"direction": direction, "protocol": "-1", "from_port": 0, "to_port": 0, "cidr_blocks": []any{"0.0.0.0/0"}}
			}
			node(group, NodeTypeNetworkBoundary, map[string]any{"security_group_rules": []map[string]any{rule("ingress"), rule("egress")}})
		}
		n := node(id(i), NodeTypeCompute, map[string]any{"capability_level": string(CapabilityRequestSimulation)})
		n.Service = &NodeService{ID: []string{"fn", "site"}[i%2], Provenance: prov}
		edge(EdgeTypeContainedIn, id(i), subnet)
		edge(EdgeTypeDependsOn, id(i), group)
	}
	for i := 0; i < callers*calls; i++ {
		edge(EdgeTypeRoutesTo, id(2*(i%callers)), id(2*((i*7+i/callers)%callers)+1))
	}
	return ir
}

// BenchmarkBigDesign checks every connection of the big design once per run.
//
//	go test ./core -run '^$' -bench BigDesign
func BenchmarkBigDesign(b *testing.B) {
	ir, cat := bigDesign(), inventedCatalogue()
	every := func(b *testing.B, check func(Hop) Trace) {
		for range b.N {
			hops := 0
			for _, e := range ir.Edges {
				if e.Type != EdgeTypeRoutesTo {
					continue
				}
				hops++
				if t := check(Hop{From: e.From, To: e.To, Edge: e.Type, Purpose: e.Purpose, Protocol: "tcp", Port: 443}); !t.Allowed {
					b.Fatalf("%s -> %s: %s", e.From, e.To, t.Concise)
				}
			}
			if hops != 5000 {
				b.Fatalf("%d connections", hops)
			}
		}
	}
	b.Run("each arrow", func(b *testing.B) { every(b, func(h Hop) Trace { return CheckHop(ir, cat, h) }) })
	b.Run("each trace", func(b *testing.B) { every(b, func(h Hop) Trace { return checkAsDrawn(ir, cat, nil, h) }) })
	b.Run("paths", func(b *testing.B) {
		for range b.N {
			FindFlowPaths(ir, "c0000", "c0999")
		}
	})
	b.Run("whole design", func(b *testing.B) {
		for range b.N {
			CheckDesign(ir, cat, Workload{})
		}
	})
}
