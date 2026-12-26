// This file is PC-21's core: Assess is the ONE function both the HTTP route and the
// MCP tool call (handlers wrap it, never reimplement it — this ticket's own
// Conversation names duplicated logic here as the exact risk to guard against).
package server

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"preflight/core"
	"preflight/ingest"
	"preflight/pricing"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
	azureprovider "preflight/providers/azure"
)

// AssessRequest is what a caller (an HTTP body or an MCP tool call — see http.go/
// mcp.go for how each decodes into this) provides to run one assessment.
type AssessRequest struct {
	// SessionID identifies the ongoing author->evaluate->modify->re-evaluate loop
	// (CLAUDE.md §3). A new SessionID starts Version 1; an existing one produces the
	// next VersionNumber and a real AssuranceDelta against its predecessor.
	SessionID string `json:"session_id"`

	// BundleDir is a directory of .tf files to ingest — the same shape golden/aws and
	// golden/aws-broken already are. A real "upload arbitrary Terraform" ingestion
	// path is not this ticket's scope; PC-21's Card is about the assurance LOOP
	// (latency, degradation, persistence), not about broadening ingest's own input
	// surface beyond what PC-12 already built.
	BundleDir string `json:"bundle_dir"`

	// WorkloadPath is the workload.yaml to load alongside BundleDir.
	WorkloadPath string `json:"workload_path"`

	// PriceSnapshotID is PC-117's own acceptance criterion: "Default = active
	// snapshot; caller may pin a specific one." Empty means use whichever pricing
	// snapshot is currently marked active (pricing.Store.ActiveSnapshot); if neither
	// a pinned nor an active snapshot resolves, Cost stays nil in the response —
	// never an assessment failure (pricing is additive, never load-bearing for the
	// rest of the assessment).
	PriceSnapshotID string `json:"price_snapshot_id,omitempty"`
}

// AssessResponse is /assess's full response shape (PRD §6, Design §2.1).
type AssessResponse struct {
	SessionID     string `json:"session_id"`
	VersionNumber int    `json:"version_number"`
	// ReusedVersion is true when nothing was stored because the latest version holds this very design and workload.
	ReusedVersion bool           `json:"reused_version,omitempty"`
	Findings      []core.Finding `json:"findings"`
	Scorecard     core.Scorecard `json:"scorecard"`
	// AssuranceDelta is nil for a session's first version (nothing to diff against —
	// core.DeltaEntry's own "removed finding" honesty applies at the whole-response
	// level here too: no prior version means no claim about direction is possible).
	AssuranceDelta []core.DeltaEntry `json:"assurance_delta,omitempty"`

	// Graph is PC-21's explicit, named scope exclusion (this ticket's own
	// Conversation): Design §4.10's SVG rendering has no story until PC-81. Always
	// present, always this exact stub value — never omitted, never an error — so a
	// caller can distinguish "not built yet" from "the field doesn't exist" or "this
	// request failed."
	Graph *string `json:"graph"`

	// Degraded is true because LLM narratives are NOT part of this response: they are
	// produced by the reason worker (P2) after it and arrive separately on
	// GET /sessions/{id}/versions/{n}/annotations (PC-154). It is deliberately constant, so
	// this payload is byte-identical whether the reason worker is running, down or absent
	// (NFR-5): /assess never depends on P2.
	Degraded       bool   `json:"degraded"`
	DegradedReason string `json:"degraded_reason,omitempty"`

	// ComputeDurationMS is measured, not estimated — PC-21's own first acceptance
	// criterion is about a real measured latency, and a response that couldn't state
	// its own duration would be asserting the criterion rather than demonstrating it.
	ComputeDurationMS int64 `json:"compute_duration_ms"`

	// Cost is PC-117: nil whenever no pricing store is attached to this Store, or
	// neither a pinned nor an active snapshot could be resolved — never a computed
	// $0, always a real distinguishable absence (Cost == nil), consistent with
	// core.ComputeCost's own per-component cost_unknown discipline at the
	// whole-response level.
	Cost *core.CostReport `json:"cost,omitempty"`

	// CostDelta is PC-118's own extension to the Assurance Delta: per-component cost
	// changes since the previous version, nil for a session's first version (nothing
	// to diff against, same reasoning as AssuranceDelta's own doc comment).
	// CostSnapshotChanged is true whenever this version and the previous one were
	// priced against different pricing snapshots — this file's own recorded DECISION
	// (core/cost_delta.go): when true, no entry in CostDelta is ever classified
	// increased/decreased, only structural changes (added/removed/became_priced/
	// became_unknown), since a snapshot-to-snapshot price movement cannot be honestly
	// distinguished from a design change.
	CostDelta           []core.CostDeltaEntry `json:"cost_delta,omitempty"`
	CostSnapshotChanged bool                  `json:"cost_snapshot_changed,omitempty"`
}

// Assess runs one full deterministic assessment: ingest -> core engines (PC-14/17/18)
// -> scorecard -> (if a prior version exists) Assurance Delta (PC-19) -> persist
// (store.go) -> respond. It NEVER calls reason/ — see the Degraded field's doc
// comment — so the "under 5s, before the LLM call completes" criterion is met by
// construction: there is no LLM call in this path to wait on at all yet.
func Assess(store *Store, req AssessRequest) (AssessResponse, error) {
	start := time.Now()

	if req.SessionID == "" {
		return AssessResponse{}, newAPIError(http.StatusBadRequest, "invalid_request_body", "server: session_id is required")
	}

	unlock := store.lockVersions(req.SessionID)
	defer unlock()
	versionNumber, hadPrev, prev, err := nextVersion(store, req.SessionID)
	if err != nil {
		return AssessResponse{}, err
	}

	registry, err := loadMergedRegistry()
	if err != nil {
		return AssessResponse{}, err
	}
	workload, err := ingest.LoadWorkload(req.WorkloadPath)
	if err != nil {
		return AssessResponse{}, newAPIError(http.StatusUnprocessableEntity, "invalid_workload", "server: load workload: %s", err)
	}
	result, err := ingest.Ingest(req.BundleDir, registry, versionNumber)
	if err != nil {
		return AssessResponse{}, newAPIError(http.StatusUnprocessableEntity, "invalid_bundle", "server: ingest: %s", err)
	}

	resp, err := assessFromResult(store, req.SessionID, versionNumber, hadPrev, prev, workload, result, start, req.PriceSnapshotID)
	if err != nil {
		return AssessResponse{}, err
	}
	unlock()
	return withGraph(resp, result.IR, start), nil
}

// loadMergedRegistry is the ONE place both IR producers (Assess's HCL path,
// AssessCanvas's canvas path, PC-136) load provider mapping data from — extracted so
// there is exactly one registry-loading implementation to keep in sync, the same
// discipline nextVersion already established for session/version bookkeeping. Merged,
// not AWS-only — a caller's bundle can be either cloud (or, in principle, mix
// resource types from both), and ingest itself has no notion of "which provider"
// beyond resource_type string matching (see providers.Merge's own doc comment for why
// this merge is safe and unambiguous).
func loadMergedRegistry() (providers.Registry, error) {
	awsRegistry, err := awsprovider.Load()
	if err != nil {
		return nil, fmt.Errorf("server: load AWS provider mappings: %w", err)
	}
	azureRegistry, err := azureprovider.Load()
	if err != nil {
		return nil, fmt.Errorf("server: load Azure provider mappings: %w", err)
	}
	return providers.Merge(awsRegistry, azureRegistry), nil
}

// nextVersion is the session/version bookkeeping shared by every IR producer this
// server has (Assess's HCL path, AssessCanvas's canvas path, PC-86) — extracted so
// that bookkeeping, not the ingestion mechanism, is the one place a future producer
// needs to touch.
func nextVersion(store *Store, sessionID string) (versionNumber int, hadPrev bool, prev StoredVersion, err error) {
	if err = store.EnsureSession(sessionID); err != nil {
		return 0, false, StoredVersion{}, err
	}
	prev, hadPrev, err = store.LatestVersion(sessionID)
	if err != nil {
		return 0, false, StoredVersion{}, err
	}
	versionNumber = 1
	if hadPrev {
		versionNumber = prev.VersionNumber + 1
	}
	return versionNumber, hadPrev, prev, nil
}

// assessFromResult is the pipeline shared by every IR producer once it has a real
// ingest.Result in hand: core engines (PC-14/17/18) -> scorecard -> (if a prior
// version exists) Assurance Delta (PC-19) -> persist -> respond. Neither Assess nor
// AssessCanvas duplicates any of this — PC-21's own Conversation names duplicated
// logic here as the exact risk to guard against, and PC-86 extends that same
// discipline to the second producer rather than growing a second copy alongside it.
// toUnsupportedRouteInfos converts ingest's own UnsupportedRoute (a plain ingest-side
// fact) into core's UnsupportedRouteInfo — core cannot import ingest (I1), so this
// small conversion lives here, at the one real caller boundary between the two.
func toUnsupportedRouteInfos(routes []ingest.UnsupportedRoute) []core.UnsupportedRouteInfo {
	infos := make([]core.UnsupportedRouteInfo, len(routes))
	for i, r := range routes {
		infos[i] = core.UnsupportedRouteInfo{RouteTableID: r.RouteTableKey, TargetKind: r.TargetKind, Source: r.Source}
	}
	return infos
}

// notCounted names the kinds of resource the files hold that did not count towards the size of the design.
func notCounted(resources []core.ResourceNotChecked) string {
	var kinds []string
	for _, r := range resources {
		if !slices.Contains(kinds, r.Kind) {
			kinds = append(kinds, r.Kind)
		}
	}
	if len(kinds) == 0 {
		return ""
	}
	slices.Sort(kinds)
	return " Preflight does not check these kinds of resource, so they did not count: " + strings.Join(kinds, ", ") + "."
}

func assessFromResult(store *Store, sessionID string, versionNumber int, hadPrev bool, prev StoredVersion, workload core.Workload, result ingest.Result, start time.Time, priceSnapshotID string) (AssessResponse, error) {
	if result.Insufficient != nil {
		return AssessResponse{}, newAPIError(http.StatusUnprocessableEntity, "insufficient_model",
			"This design is too small to check. %s%s", strings.Join(result.Insufficient.Guidance, " "), notCounted(result.NotChecked()))
	}
	if err := workload.ValidateAgainst(result.IR); err != nil {
		return AssessResponse{}, newAPIError(http.StatusUnprocessableEntity, "invalid_workload", "server: %s", err)
	}

	cat, err := serviceCatalogue()
	if err != nil {
		return AssessResponse{}, err
	}
	findings := core.BuildFindings(result.IR, cat, workload)
	findings = append(findings, core.BuildUnsupportedRouteFindings(toUnsupportedRouteInfos(result.UnsupportedRoutes))...)
	findings = append(findings, core.BuildResourcesNotCheckedFindings(result.NotChecked())...)
	findings = append(findings, core.LoadFindingsFor(result.IR, cat, workload)...)

	connections := core.ReviewConnections(result.IR, cat, workload, result.StatedConnections)
	findings = append(findings, connections.Findings()...)

	// PC-118: cost is computed and budget-checked BEFORE the scorecard is built, so a
	// declared hard-budget finding is just one more entry in the same scorecard the
	// existing compliance delta mechanism already diffs — no separate cost-compliance
	// delta path needed for the budget-finding case specifically.
	cost, err := computeCostIfAvailable(store, result, workload.Regions, priceSnapshotID)
	if err != nil {
		return AssessResponse{}, err
	}
	if cost != nil {
		c := core.ApplyCostBudget(*cost, workload.Requirements)
		cost = &c
	}
	findings = append(findings, core.BuildCostBudgetFindings(cost, workload.Requirements)...)

	scorecard := core.BuildScorecard(findings, versionNumber)
	scorecard.Cost = cost
	scorecard.Connections = connections.Statuses()

	var delta []core.DeltaEntry
	if hadPrev {
		prov := core.NewProvenance(core.KindDerived, "server:assess:assurance-delta")
		delta = core.ComputeScorecardDelta(prev.Scorecard, scorecard, prov)
	}

	var costDelta []core.CostDeltaEntry
	var costSnapshotChanged bool
	if hadPrev {
		prov := core.NewProvenance(core.KindDerived, "server:assess:cost-delta")
		costDelta, costSnapshotChanged = core.ComputeCostDelta(prev.Cost, cost, prov)
	}

	if err := store.StoreVersion(StoredVersion{
		SessionID: sessionID, VersionNumber: versionNumber,
		IR: result.IR, Findings: findings, Scorecard: scorecard, Workload: workload, Cost: cost, Labels: result.Labels,
	}); err != nil {
		return AssessResponse{}, err
	}

	// Laid over the answer only: what was stored, and the delta above, are about the design.
	if scorecard, err = store.withAcceptedRisks(sessionID, scorecard); err != nil {
		return AssessResponse{}, err
	}

	return AssessResponse{
		SessionID:           sessionID,
		VersionNumber:       versionNumber,
		Findings:            findings,
		Scorecard:           scorecard,
		AssuranceDelta:      delta,
		Degraded:            true,
		DegradedReason:      "LLM narratives are not part of this response: they arrive separately on the annotations stream (GET /sessions/{id}/versions/{n}/annotations) when a reason worker is configured, and never delay or change these findings",
		ComputeDurationMS:   time.Since(start).Milliseconds(),
		Cost:                cost,
		CostDelta:           costDelta,
		CostSnapshotChanged: costSnapshotChanged,
	}, nil
}

// withGraph adds the picture to a stored assessment. It is not part of assessFromResult because drawing can take seconds:
// a session's next version does not wait for it, and a caller who shows no picture does not either.
//
// Graph (PC-81): core.RenderDOT (pure, deterministic) -> render.SVG (the one place
// this codebase shells out to Graphviz). A render failure — Graphviz not
// installed being the realistic case — never fails the whole assessment
// (findings/scorecard are the load-bearing result); it produces an honest,
// specific message instead, the same "never omitted, never silently guessed"
// contract this field has always had, now describing a real attempted-and-failed
// state rather than "not built yet".
func withGraph(resp AssessResponse, ir *core.IR, start time.Time) AssessResponse {
	graph := graphOrFailureMessage(ir)
	resp.Graph = &graph
	resp.ComputeDurationMS = time.Since(start).Milliseconds()
	return resp
}

// computeCostIfAvailable is PC-117's own resolution rule: no pricing store attached ->
// nil, nil (pricing is additive, never load-bearing for the rest of the assessment).
// A pinned snapshot ID that doesn't resolve to a real, stored snapshot IS a real
// caller error (they asked for something specific that doesn't exist) — surfaced as
// an APIError, not silently ignored. No pin and no active snapshot either -> nil, nil
// (nothing to price against yet, not an error: a fresh deployment may not have run
// the pricing fetcher at all).
func computeCostIfAvailable(store *Store, result ingest.Result, workloadRegions []string, priceSnapshotID string) (*core.CostReport, error) {
	if store.pricingStore == nil {
		return nil, nil
	}

	var snap pricing.Snapshot
	var ok bool
	var err error
	if priceSnapshotID != "" {
		snap, ok, err = store.pricingStore.GetSnapshot(priceSnapshotID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, newAPIError(http.StatusNotFound, "snapshot_not_found", "server: no pricing snapshot %s found", priceSnapshotID)
		}
	} else {
		snap, ok, err = store.pricingStore.ActiveSnapshot()
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, nil
		}
	}

	table, err := priceTable(snap)
	if err != nil {
		return nil, err
	}
	prov := core.NewProvenance(core.KindDerived, "server:assess:cost").WithReason("snapshot " + snap.ID)
	report := core.ComputeCost(result.IR, table, workloadRegions, prov).WithUnread(result.NotPriced(), table, prov)
	return &report, nil
}

// priceTable is a stored snapshot as core reads it, with what the provider says it does not charge for.
func priceTable(snap pricing.Snapshot) (core.PriceTable, error) {
	noCharge, err := pricing.LoadNoCharge()
	if err != nil {
		return core.PriceTable{}, err
	}
	return snap.Table(noCharge), nil
}

// graphOrFailureMessage renders result.IR to SVG (PC-81) or, if that fails, returns a
// specific message naming why — never a blank string, never a silently swallowed
// error.
func graphOrFailureMessage(ir *core.IR) string {
	return pictures.of(ir)
}
