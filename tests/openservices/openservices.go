// Package openservices runs the engine with an invented service catalogue in which every service can connect to every
// other. A test about routes, security groups, faults or load uses it so that its answer depends on those alone.
// It is for tests only: what real services can connect to is data under providers/.
package openservices

import (
	"slices"

	"preflight/core"
)

// anyService is the identity a part of a test design gets when the test gives it none.
const anyService = "test:service"

// anyRole is the identity every role of a test design gets.
const anyRole = "test:role"

var evidence = []core.ConnectionEvidence{{URL: "https://docs.example.test/anything", Quote: "Anything connects to anything.", Checked: "2026-01-02"}}

// service can connect to every other one for any purpose, and takes every protocol. They all share one name, so an
// answer never depends on which service a part is.
func service(id string) core.CatalogueService {
	r := &core.ServiceRecord{ID: id, Connections: []core.DocumentedConnection{{
		Mechanism: "anything", Summary: "Any service here can connect to any other.", To: []core.ServiceRef{{Accepts: core.TrafficTCP}},
		Purposes: core.ConnectionUses(), Opener: core.OpenerSource, Sender: core.SenderCustomerCode, Evidence: evidence}}}
	for _, k := range []core.TrafficKind{core.TrafficTCP, core.TrafficUDP} {
		r.Accepts = append(r.Accepts, core.AcceptedTraffic{Kind: k, Evidence: evidence})
	}
	return core.CatalogueService{ID: id, Name: "Service", Provider: "test", Record: r}
}

// Like returns a catalogue that lists the same services as real, all of them open.
func Like(real core.ServiceCatalogue) core.ServiceCatalogue {
	var services []core.CatalogueService
	for _, id := range real.IDs() {
		s := service(id)
		if r, _ := real.Service(id); r.Role == core.RoleIdentity {
			s.Role, s.PolicyDocuments = r.Role, r.PolicyDocuments
		}
		services = append(services, s)
	}
	return core.NewServiceCatalogue(services)
}

// For returns ir with an identity on every part that has none, and a catalogue that knows them all. A part of the type
// identity is always a role with policy documents, whatever the design calls it: only the catalogue under providers/ knows
// which ones are. ir itself is not changed.
func For(ir *core.IR) (*core.IR, core.ServiceCatalogue) {
	role := service(anyRole)
	role.Role, role.PolicyDocuments = core.RoleIdentity, true
	services := []core.CatalogueService{service(anyService), role}
	if ir == nil {
		return nil, core.NewServiceCatalogue(services)
	}
	out := *ir
	out.Nodes = slices.Clone(ir.Nodes)
	for i := range out.Nodes {
		n := &out.Nodes[i]
		switch {
		case n.Type == core.NodeTypeIdentity:
			n.Service = &core.NodeService{ID: anyRole, Provenance: n.Provenance}
			continue
		case n.Service == nil:
			n.Service = &core.NodeService{ID: anyService, Provenance: n.Provenance}
		}
		services = append(services, service(n.Service.ID))
	}
	return &out, core.NewServiceCatalogue(services)
}

func BuildTrace(ir *core.IR, sourceID, destID, sourceCIDR, protocol string, port int) core.Trace {
	ir, cat := For(ir)
	return core.BuildTrace(ir, cat, sourceID, destID, sourceCIDR, protocol, port)
}

func BuildOutboundTrace(ir *core.IR, sourceID, protocol string, port int) core.Trace {
	ir, cat := For(ir)
	return core.BuildOutboundTrace(ir, cat, sourceID, protocol, port)
}

func BuildTraceWithIAM(ir *core.IR, sourceID, destID, principalID, action, resourceARN, sourceCIDR, protocol string, port int) core.Trace {
	ir, cat := For(ir)
	return core.BuildTraceWithIAM(ir, cat, sourceID, destID, principalID, action, resourceARN, sourceCIDR, protocol, port)
}

func ComputeJourneyFlow(ir *core.IR, j core.DeclaredJourney, killed map[string]bool) core.JourneyFlowResult {
	ir, cat := For(ir)
	return core.ComputeJourneyFlow(ir, cat, j, killed)
}

func ComputeAllJourneyFlows(ir *core.IR, workload core.Workload, killed map[string]bool) []core.JourneyFlowResult {
	ir, cat := For(ir)
	return core.ComputeAllJourneyFlows(ir, cat, workload, killed)
}

func ComputeComponentLoad(ir *core.IR, workload core.Workload, killed map[string]bool) []core.ComponentLoad {
	ir, cat := For(ir)
	return core.ComputeComponentLoad(ir, cat, workload, killed)
}

func LoadFindingsFor(ir *core.IR, workload core.Workload) []core.Finding {
	ir, cat := For(ir)
	return core.LoadFindingsFor(ir, cat, workload)
}

func ComputeDegradedLatency(ir *core.IR, workload core.Workload, killed map[string]bool, prov core.Provenance) []core.JourneyLatency {
	ir, cat := For(ir)
	return core.ComputeDegradedLatency(ir, cat, workload, killed, prov)
}

func BuildConfigurationBlastSurfaceFindings(ir *core.IR, workload core.Workload) []core.Finding {
	ir, cat := For(ir)
	return core.BuildConfigurationBlastSurfaceFindings(ir, cat, workload)
}

func ComputeConfigurationBlastSurface(ir *core.IR, j core.DeclaredJourney, killed map[string]bool) core.ConfigBlastSurfaceResult {
	ir, cat := For(ir)
	return core.ComputeConfigurationBlastSurface(ir, cat, j, killed)
}

func ComputeUsageBasedCost(ir *core.IR, workload core.Workload, table core.PriceTable, killed map[string]bool) []core.UsageBasedCostEntry {
	ir, cat := For(ir)
	return core.ComputeUsageBasedCost(ir, cat, workload, table, killed)
}

func EvaluateScenarios(ir *core.IR, workload core.Workload, saved []core.SavedScenario, prov core.Provenance) []core.ScenarioResult {
	ir, cat := For(ir)
	return core.EvaluateScenarios(ir, cat, workload, saved, prov)
}

func Simulate(ir *core.IR, workload core.Workload, faults []core.Fault, prov core.Provenance) core.SimulateResponse {
	ir, cat := For(ir)
	return core.Simulate(ir, cat, workload, faults, prov)
}

func BuildFindings(ir *core.IR, workload core.Workload) []core.Finding {
	ir, cat := For(ir)
	return core.BuildFindings(ir, cat, workload)
}

func IAMLeastPrivilegeFindings(ir *core.IR) []core.Finding {
	ir, cat := For(ir)
	return core.IAMLeastPrivilegeFindings(ir, cat)
}

// WithScenarios adds a report's saved scenarios.
func WithScenarios(r core.Report, ir *core.IR, workload core.Workload, saved []core.SavedScenario) core.Report {
	ir, cat := For(ir)
	return r.WithScenarios(ir, cat, workload, saved)
}

func BuildReport(sessionID string, versionNumber int, graphSVG string, ir *core.IR, workload core.Workload, findings []core.Finding, scorecard core.Scorecard, cost *core.CostReport, priceTable core.PriceTable, delta []core.DeltaEntry) core.Report {
	ir, cat := For(ir)
	return core.BuildReport(sessionID, versionNumber, graphSVG, ir, cat, workload, findings, scorecard, cost, priceTable, delta)
}
