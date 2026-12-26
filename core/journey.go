// This file is PC-124's own acceptance criterion, made real: "Missing rps or capacity
// produce not_assessable load results naming the missing field." Full load
// distribution and bottleneck detection is PC-125/126's own job; this is the
// structural readiness gate those tickets build on — a journey either has everything
// declared that a real load computation needs, or it is honestly not_assessable,
// naming exactly what is missing, never a guessed default.
package core

import (
	"fmt"
	"strings"

	"preflight/core/internal/analyse"
)

// JourneyCapacityKey is PC-124's own recorded convention for Workload.Capacity's
// keys: the component's own canonical NodeType string, suffixed "_rps".
func JourneyCapacityKey(t NodeType) string {
	return string(t) + "_rps"
}

// appNodeCapacityKey is the older, tier-wide key. It covers every app-tier component that has no value of
// its own and none for its type, so one declared number drives both surviving capacity and utilisation.
const appNodeCapacityKey = "app_node_rps"

// isAppTier reports whether a node type is one that runs the application.
func isAppTier(t NodeType) bool {
	return t == NodeTypeCompute || t == NodeTypeContainerWorkload
}

// isNameResolution reports whether a node is DNS data only (see NetworkRoleNameResolution).
func isNameResolution(n Node) bool {
	return n.RawAttributes["network_role"] == NetworkRoleNameResolution
}

// nodeCapacity is the declared capacity of one component and where it was declared.
type nodeCapacity struct {
	Value float64
	Key   string // the capacity key the value came from, or the type's key when nothing is declared
	Input string // the workload field the value came from
	Known bool
}

// resolveNodeCapacity is the only place a component's capacity is looked up: its own value, then its
// type's, then app_node_rps for the app tier, otherwise unknown. A value that is not greater than 0 (only
// possible in a version stored before that was rejected) is unknown, never divided by.
func resolveNodeCapacity(w Workload, n Node) nodeCapacity {
	typeKey := JourneyCapacityKey(n.Type)
	if v, ok := w.NodeCapacityRPS[n.ID]; ok {
		return nodeCapacity{Value: v, Key: "node_capacity_rps[" + n.ID + "]", Input: "Workload.NodeCapacityRPS[" + n.ID + "]", Known: v > 0}
	}
	if v, ok := w.Capacity[typeKey]; ok {
		return nodeCapacity{Value: v, Key: typeKey, Input: "Workload.Capacity[" + typeKey + "]", Known: v > 0}
	}
	if v, ok := w.Capacity[appNodeCapacityKey]; ok && isAppTier(n.Type) {
		return nodeCapacity{Value: v, Key: appNodeCapacityKey, Input: "Workload.Capacity[" + appNodeCapacityKey + "]", Known: v > 0}
	}
	return nodeCapacity{Key: typeKey}
}

// unknownCapacityReason says why a component has no usable capacity and which input would supply one.
func unknownCapacityReason(n Node, c nodeCapacity) string {
	if c.Input != "" {
		return fmt.Sprintf("the capacity declared for %s (%s) is not greater than 0, so it is treated as unknown", n.ID, c.Key)
	}
	keys := fmt.Sprintf("%q", c.Key)
	if isAppTier(n.Type) {
		keys += fmt.Sprintf(" or %q", appNodeCapacityKey)
	}
	return fmt.Sprintf("no capacity is declared for %s: declare one for this component, or %s for every component of its kind", n.ID, keys)
}

// survivingAppCapacity adds up the declared capacity of every app-tier component the fault leaves standing.
// The total is known only if each of them has a declared capacity; a count never stands in for one.
func survivingAppCapacity(ir *IR, w Workload, killed map[string]bool) (total float64, ok bool, reason string) {
	_, declared := w.Capacity[appNodeCapacityKey]
	inDesign := false
	var unknown []string
	var firstUnknown string
	for _, n := range ir.Nodes {
		if !isAppTier(n.Type) {
			continue
		}
		inDesign = true
		c := resolveNodeCapacity(w, n)
		declared = declared || c.Input != ""
		if killed[n.ID] {
			continue
		}
		if !c.Known {
			unknown = append(unknown, n.ID)
			if firstUnknown == "" {
				firstUnknown = unknownCapacityReason(n, c)
			}
			continue
		}
		total += c.Value
	}
	switch {
	case !declared:
		_, _, reason = analyse.SurvivingCapacity(w.Capacity, appNodeCapacityKey, 0)
		return 0, false, reason
	case !inDesign:
		return 0, false, "this design has no compute or container component, so there is no application capacity to add up"
	case len(unknown) == 1:
		return 0, false, "capacity_unknown: " + firstUnknown
	case len(unknown) > 1:
		return 0, false, "capacity_unknown: no usable capacity is declared for " + strings.Join(sortedStrings(unknown), ", ") + ", so the total the surviving components can carry is not known"
	}
	return total, true, ""
}

// EvaluateJourneyLoadReadiness reports whether j has every declared input a real load
// computation needs: its own peak_rps/steady_rps, every path component resolving to
// a real IR node, and a declared capacity (resolveNodeCapacity) for each such component.
// The first missing input found is reported by name — not_assessable, never a guess
// standing in for the gap.
func EvaluateJourneyLoadReadiness(ir *IR, workload Workload, j DeclaredJourney, prov Provenance) AssessmentEnvelope {
	if j.PeakRPS == nil {
		return NotAssessable[any](fmt.Sprintf("no peak rate (peak_rps) is declared for journey %q", j.ID), prov).ToEnvelope()
	}
	if j.SteadyRPS == nil {
		return NotAssessable[any](fmt.Sprintf("no steady rate (steady_rps) is declared for journey %q", j.ID), prov).ToEnvelope()
	}

	byID := make(map[string]Node, len(ir.Nodes))
	for _, n := range ir.Nodes {
		byID[n.ID] = n
	}

	// A Path element may be a parallel group ("db|db2", JourneyParallelSeparator —
	// PC-125/126); every member is a real node needing its own declared capacity. The
	// readiness gate originally looked the whole "db|db2" string up as one node ID and
	// so could never pass for a parallel-path journey (found by PC-128's latency tests).
	for _, hop := range j.Path {
		for _, nodeID := range splitJourneyHopGroup(hop) {
			if nodeID == JourneyInternetSentinel {
				// Not a real IR node by design (core/journey_flow.go's own convention,
				// mirroring BuildTrace's) — has no node type and needs no declared
				// capacity of its own.
				continue
			}
			node, ok := byID[nodeID]
			if !ok {
				return NotAssessable[any](fmt.Sprintf("journey %q names %s, which is not in the design", j.ID, nodeID), prov).ToEnvelope()
			}
			if isNameResolution(node) {
				continue // looked up, never sent the request, so it needs no capacity
			}
			if c := resolveNodeCapacity(workload, node); !c.Known {
				return NotAssessable[any](fmt.Sprintf("journey %q: %s", j.ID, unknownCapacityReason(node, c)), prov).ToEnvelope()
			}
		}
	}

	return Assessed[any](fmt.Sprintf("journey %q has every input declared for load computation", j.ID), prov).ToEnvelope()
}
