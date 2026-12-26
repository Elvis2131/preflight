// This file is PC-86's server-side half: AssessCanvas is a second IR producer,
// symmetric to Assess (server/assess.go) — both share the exact same post-ingestion
// pipeline (assessFromResult) so the canvas path can never quietly diverge from the
// HCL path's own behavior, the same "MCP tools and HTTP routes must call identical
// underlying functions" discipline PC-21 established, extended here to a second
// producer rather than a second transport.
package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"preflight/core"
	"preflight/ingest"
)

// AssessCanvasRequest is what POST /sessions/{id}/canvas accepts. Over HTTP,
// SessionID is taken from the URL path (see AssessCanvasHandler) and overwrites
// whatever this field decoded to from the body — a REST-shaped, session-scoped
// resource, unlike /assess's flat JSON body, has no reason to duplicate the ID in
// both places. The field still carries a real json tag (not "-") specifically so the
// MCP tool path (assessCanvasTool, mcp.go) — which has no URL to take a path
// parameter from — can still supply it, the same way AssessRequest.SessionID already
// works for both transports.
type AssessCanvasRequest struct {
	SessionID string `json:"session_id,omitempty"`

	// Canvas is PC-85's own wire contract (contracts/canvas.schema.json) — the
	// browser posts exactly what canvas/src/serialize.ts produces.
	Canvas core.CanvasDocument `json:"canvas"`

	WorkloadPath string `json:"workload_path,omitempty" jsonschema:"description=A workload file on the server. Leave it out when workload is sent."`

	// Workload (PC-87) is an inline core.Workload — the NFR form's own output, posted
	// directly rather than as a server-filesystem path. A browser has no meaningful
	// way to hand the server a WorkloadPath (there is no client-writable path on
	// assessd's own disk that would mean anything), so a form-authored workload needs
	// this second, alternative field. Not a separate or looser schema: this is typed
	// as core.Workload itself and validated against the identical struct tags
	// contracts/workload.schema.json is generated from (PC-87's own acceptance
	// criterion: "no separate schema"). When both are absent, or Workload is present,
	// Workload wins — WorkloadPath remains for the Terraform-authored path (curl,
	// existing tests) where no form exists to have produced an inline one.
	Workload *core.Workload `json:"workload,omitempty"`

	// PriceSnapshotID mirrors AssessRequest's own field (server/assess.go) — see its
	// doc comment for the full resolution rule.
	PriceSnapshotID string `json:"price_snapshot_id,omitempty"`

	// ReuseUnchanged answers from the latest version when the design and workload are the ones it holds. Whoever only
	// needs a version to simulate against sends it, so the version list keeps to real changes of the design.
	ReuseUnchanged bool `json:"reuse_unchanged,omitempty" jsonschema:"description=Do not store a new version when the design and workload are those of the latest one: answer from that one (reused_version is then true). Send it before a simulation so the version list only has real changes."`
}

// AssessCanvas builds an IR directly from a posted canvas document
// (ingest.IngestCanvas — no HCL, no provider-mapping registry involved for NodeType/
// edge-shape decisions) and runs it through the identical downstream pipeline Assess
// uses. A deliberately incomplete canvas (a dangling edge, a node missing capability
// fields) never crashes and never gets a silent guess — it produces real
// not_assessable results, the same guarantee HCL ingestion already has (see
// ingest.IngestCanvas's own doc comment for exactly how). PC-136: the SAME merged
// registry Assess uses IS now loaded here too, for the one purpose IngestCanvas
// actually needs it — resolving a node's declared ServiceID into a PC-107 capability
// level, via loadMergedRegistry (no separate registry-loading implementation).
func AssessCanvas(store *Store, req AssessCanvasRequest) (AssessResponse, error) {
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
	workload, result, err := readCanvas(req, versionNumber)
	if err != nil {
		return AssessResponse{}, err
	}
	if req.ReuseUnchanged && hadPrev && result.Insufficient == nil && store.holds(prev, result.IR, workload, req.PriceSnapshotID) {
		if err := store.Rename(req.SessionID, prev.VersionNumber, result.Labels, workload); err != nil {
			return AssessResponse{}, err
		}
		unlock()
		resp, err := GetStoredVersion(store, req.SessionID, prev.VersionNumber)
		resp.ReusedVersion = err == nil
		return resp, err
	}
	resp, err := assessFromResult(store, req.SessionID, versionNumber, hadPrev, prev, workload, result, start, req.PriceSnapshotID)
	if err != nil {
		return AssessResponse{}, err
	}
	unlock()
	return withGraph(resp, result.IR, start), nil
}

// readCanvas checks a posted design and its workload, and builds the design's IR. Nothing is stored.
func readCanvas(req AssessCanvasRequest, versionNumber int) (core.Workload, ingest.Result, error) {
	workload, err := loadOrValidateWorkload(req.Workload, req.WorkloadPath)
	if err != nil {
		return core.Workload{}, ingest.Result{}, newAPIError(http.StatusUnprocessableEntity, "invalid_workload", "server: load workload: %s", err)
	}
	result, err := readDrawing(req.Canvas, versionNumber)
	return workload, result, err
}

// Why readDrawing refuses a design whose network the provider would not build.
const (
	codeInvalidPlacement       = "invalid_placement"
	codeInvalidNetworkControls = "invalid_network_controls"
	codeInvalidNACLRuleNumber  = "invalid_nacl_rule_number"
)

// readDrawing checks a posted design and builds its IR.
func readDrawing(canvas core.CanvasDocument, versionNumber int) (ingest.Result, error) {
	canvas = canvas.Trimmed()
	// PC-105: placement is decided here, on the server — the browser may highlight a
	// violation but never decides one. Every violation is named (rule + resource).
	if violations := core.ValidateCanvasPlacement(canvas); len(violations) > 0 {
		msgs := make([]string, len(violations))
		for i, v := range violations {
			msgs[i] = v.String()
		}
		return ingest.Result{}, newAPIError(http.StatusUnprocessableEntity, codeInvalidPlacement,
			"server: invalid placement (%d violation(s)): %s", len(violations), strings.Join(msgs, "; "))
	}

	// PC-138/PC-139: routes and NACL rules are validated here too (engine scope and
	// well-formedness), with the same naming of each broken rule and resource. A NACL
	// rule number outside 1-32766 gets its OWN error code (PC-113's decision) so a caller
	// can tell "bad number" from every other network-control problem.
	if violations := core.ValidateCanvasNetworkControls(canvas); len(violations) > 0 {
		code := codeInvalidNetworkControls
		var msgs []string
		for _, v := range violations {
			if v.Rule == core.NetCtlNACLRange {
				code = codeInvalidNACLRuleNumber
			}
			msgs = append(msgs, v.String())
		}
		return ingest.Result{}, newAPIError(http.StatusUnprocessableEntity, code,
			"server: invalid network controls (%d violation(s)): %s", len(violations), strings.Join(msgs, "; "))
	}

	if err := refuseServiceFacts(canvas); err != nil {
		return ingest.Result{}, err
	}

	// PC-168: an app link is shape-checked here, and rejected as a whole if any value could be a
	// credential. The message names the box and the rule, never the value, and nothing has been
	// stored yet, so a pasted token cannot end up in storage.
	if violations := core.ValidateCanvasAppLinks(canvas); len(violations) > 0 {
		msgs := make([]string, len(violations))
		for i, v := range violations {
			msgs[i] = v.String()
		}
		return ingest.Result{}, newAPIError(http.StatusUnprocessableEntity, "invalid_app_link",
			"server: invalid app link (%d violation(s)): %s", len(violations), strings.Join(msgs, "; "))
	}

	registry, err := loadMergedRegistry()
	if err != nil {
		return ingest.Result{}, err
	}
	result, err := ingest.IngestCanvas(canvas, registry, versionNumber)
	if err != nil {
		return ingest.Result{}, fmt.Errorf("server: ingest canvas: %w", err)
	}

	return result, nil
}

// refuseServiceFacts refuses a drawing with a connection purpose nobody knows, or with settings it cannot place: neither
// can be judged. Drawing and assessing refuse it alike.
func refuseServiceFacts(doc core.CanvasDocument) error {
	violations := core.ValidateCanvasServiceFacts(doc)
	if len(violations) == 0 {
		return nil
	}
	msgs := make([]string, len(violations))
	for i, v := range violations {
		msgs[i] = v.String()
	}
	return newAPIError(http.StatusUnprocessableEntity, "invalid_service_facts",
		"server: invalid connection purpose or service settings (%d violation(s)): %s", len(violations), strings.Join(msgs, "; "))
}

// loadOrValidateWorkload resolves AssessCanvasRequest's two mutually-exclusive
// workload sources (see its own field doc comment for why both exist). An inline
// workload is validated with the exact same Workload.Validate() call
// ingest.LoadWorkload already uses for the file-based path — no separate, looser
// check for the form-authored case.
func loadOrValidateWorkload(inline *core.Workload, path string) (core.Workload, error) {
	if inline != nil {
		if err := inline.Validate(); err != nil {
			return core.Workload{}, fmt.Errorf("inline workload does not satisfy the frozen workload schema: %w", err)
		}
		return *inline, nil
	}
	if path == "" {
		return core.Workload{}, errors.New("no workload was sent. Send one in workload, or the path of a file in workload_path")
	}
	return ingest.LoadWorkload(path)
}
