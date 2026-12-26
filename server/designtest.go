package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers"
)

// Test a whole design in one call: every connection, every path through them and every declared journey, in the shape
// of core.DesignCheck. The design is stored as a version first, so a trace or a simulation can take up from the answer.
// An unchanged one keeps the version it has: pressing the button twice is not an iteration of the design.
// A design too small to assess, or whose workload has no name or region, gets its connections checked and is not stored.

// aboutDesignTest says how to read the answer, for the API document and the MCP tool.
const aboutDesignTest = "Each connection has one status. works: it was checked and nothing stops it. makes_sense_network_not_checked: the provider documents this connection, and whether the design's network lets it through is not known. blocked: the network or the protocol stops it. no_documented_way: the provider documents no way for these two to connect directly. not_supported: the provider says they cannot. could_not_check: not enough is known, which is never a pass. check has the evidence and what to do instead, network what the design's network says, and port where the port comes from (stated by a journey, assumed from the provider's documentation, or unknown). The status of the whole design is all_connections_work only when every connection, path and declared journey was checked and works. That takes a journey for a design that starts at a DNS name, because nothing else says who looks the name up, and every one of the parallel components a journey names has to be reached. journey_fallbacks has the other path of each journey that declares one, checked the same way: it has to work too. not_checked_as_traffic lists arrows such as \"depends on\", which do not say that traffic flows, and the arrow of a DNS name, which only shows where the name leads: whoever looks it up connects there. paths_truncated is present when not every path is listed; every connection is checked all the same. journey_notes names the journeys that end where a name is only looked up, which is no checked traffic. assessment says whether the design was also stored as a version. too_small (no entry point or nothing that keeps data), workload_incomplete (no name or no region) and must_fix_first (part of the network cannot be built or followed as it is drawn) mean it was not: version_number is then 0, the connections are answered all the same, missing and guidance say what an assessment needs, and the status is never all_connections_work. problems is what the provider would refuse or what stops traffic, the worst first and also what hides behind another problem, each with fixes: a change that can be applied as it is. fix_all is one change for all that has the level must_fix, and with any of those the status is problems_found. A reason calls a component by its label on the drawing, or by its ID when the label is not unique; every other field has the ID."

// DesignTestRequest is the body of POST /sessions/{id}/test, with the fields of POST /sessions/{id}/canvas.
type DesignTestRequest struct {
	// SessionID comes from the URL over HTTP. An MCP caller sends it.
	SessionID string              `json:"session_id,omitempty"`
	Canvas    core.CanvasDocument `json:"canvas"`

	WorkloadPath string `json:"workload_path,omitempty"`
	// Workload may be left out once the session has a version: that version's is used.
	Workload        *core.Workload `json:"workload,omitempty" jsonschema:"description=May be left out when the session already has a version: the workload of its latest one is used."`
	PriceSnapshotID string         `json:"price_snapshot_id,omitempty"`
}

// DesignTestResponse is the answer, and the stored version it is about.
type DesignTestResponse struct {
	SessionID string `json:"session_id"`
	// VersionNumber is 0 when nothing was stored: assessment says why.
	VersionNumber int `json:"version_number"`
	// ReusedVersion is true when the design and workload are those of the latest version, so no new one was stored.
	ReusedVersion bool             `json:"reused_version"`
	Assessment    DesignAssessment `json:"assessment"`
	// Problems is what is wrong with the design, the worst first, each with the ways to put it right. Drawing gives the same list.
	Problems []core.DesignProblem `json:"problems"`
	// FixAll puts all of it right at once. It is null when a problem that must be fixed has no fix.
	FixAll *core.DesignFix `json:"fix_all" jsonschema:"nullable"`
	core.DesignCheck
}

// AssessmentStatus says whether the tested design was also assessed and stored as a version.
type AssessmentStatus string

const (
	AssessmentStored             AssessmentStatus = "stored"
	AssessmentTooSmall           AssessmentStatus = "too_small"
	AssessmentWorkloadIncomplete AssessmentStatus = "workload_incomplete"
	// AssessmentMustFixFirst: the network cannot be built as it is drawn, or has a route Preflight cannot follow.
	AssessmentMustFixFirst AssessmentStatus = "must_fix_first"
)

// DesignAssessment names what an assessment needs that the design or its workload does not have. The connections are
// answered without it.
type DesignAssessment struct {
	Status AssessmentStatus `json:"status" jsonschema:"enum=stored,enum=too_small,enum=workload_incomplete,enum=must_fix_first"`
	Reason string           `json:"reason,omitempty"`
	// Missing is network, entry_point, stateful_node, name or regions. Guidance says what to do about each, in the same order.
	Missing  []string `json:"missing"`
	Guidance []string `json:"guidance"`
}

// designToTest is a design as it was read, and what became of its assessment.
type designToTest struct {
	version    int // 0 when it was not stored
	reused     bool
	ir         *core.IR
	workload   core.Workload
	assessment DesignAssessment
}

// RunDesignTest is behind both the HTTP route and the MCP tool.
func RunDesignTest(store *Store, req DesignTestRequest) (DesignTestResponse, error) {
	cat, err := serviceCatalogue()
	if err != nil {
		return DesignTestResponse{}, err
	}
	registry, err := loadMergedRegistry()
	if err != nil {
		return DesignTestResponse{}, err
	}
	d, err := store.designToTest(AssessCanvasRequest{SessionID: req.SessionID, Canvas: req.Canvas, WorkloadPath: req.WorkloadPath, Workload: req.Workload, PriceSnapshotID: req.PriceSnapshotID}, registry)
	if err != nil {
		return DesignTestResponse{}, err
	}
	out := DesignTestResponse{SessionID: req.SessionID, VersionNumber: d.version, ReusedVersion: d.reused, Assessment: d.assessment, DesignCheck: core.CheckDesign(d.ir, cat, d.workload)}
	if d.assessment.Status != AssessmentStored && out.Status == core.DesignAllWork {
		out.Status = core.DesignNotAllChecked // every connection works, but that is no pass for a design nobody assessed
	}
	if out.Problems, out.FixAll, err = designProblems(req.Canvas, &d.workload); err != nil {
		return DesignTestResponse{}, err
	}
	if slices.ContainsFunc(out.Problems, func(p core.DesignProblem) bool { return p.Level == core.ProblemMustFix }) {
		out.Status = core.DesignProblemsFound
	}
	nameComponents(&out.DesignCheck, req.Canvas, d.workload, cat, registry)
	return out, nil
}

// designToTest reads a design and stores it as a version, unless the latest one holds it already or it lacks something
// an assessment needs. A stored one is read back, so the same design gets the same answer every time.
func (s *Store) designToTest(req AssessCanvasRequest, registry providers.Registry) (d designToTest, err error) {
	start := time.Now()
	if req.SessionID == "" {
		return d, newAPIError(http.StatusBadRequest, "invalid_request_body", "server: session_id is required")
	}
	if len(req.Canvas.Nodes) == 0 {
		return d, newAPIError(http.StatusUnprocessableEntity, "insufficient_model", "Nothing is drawn yet. Add a service, then test the design.")
	}
	unlock := s.lockVersions(req.SessionID)
	defer unlock()
	number, hadPrev, prev, err := nextVersion(s, req.SessionID)
	if err != nil {
		return d, err
	}
	if req.Workload == nil && req.WorkloadPath == "" && hadPrev {
		req.Workload = &prev.Workload
	}
	workload, lacks, err := workloadToTest(req)
	if err != nil {
		return d, newAPIError(http.StatusUnprocessableEntity, "invalid_workload", "server: load workload: %s", err)
	}
	result, err := readDrawing(req.Canvas, number)
	broken := cannotBeBuilt(err)
	if err != nil && !broken {
		return d, err
	}
	if broken || result.Insufficient != nil || len(lacks) > 0 {
		ir := ingest.DeriveCanvasIR(req.Canvas, registry)
		if err := workload.ValidateAgainst(ir); err != nil {
			return d, newAPIError(http.StatusUnprocessableEntity, "invalid_workload", "server: %s", err)
		}
		return designToTest{ir: ir, workload: workload, assessment: notAssessed(broken, result.Insufficient, lacks)}, nil
	}

	stored := DesignAssessment{Status: AssessmentStored, Missing: []string{}, Guidance: []string{}}
	if hadPrev && s.holds(prev, result.IR, workload, req.PriceSnapshotID) {
		return designToTest{version: prev.VersionNumber, reused: true, ir: prev.IR, workload: prev.Workload, assessment: stored}, nil
	}
	if _, err := assessFromResult(s, req.SessionID, number, hadPrev, prev, workload, result, start, req.PriceSnapshotID); err != nil {
		return d, err
	}
	v, _, err := s.GetVersion(req.SessionID, number)
	return designToTest{version: v.VersionNumber, ir: v.IR, workload: v.Workload, assessment: stored}, err
}

// cannotBeBuilt reports whether a drawing was refused only for its network. A test answers that with the problems it
// finds, and not with an error.
func cannotBeBuilt(err error) bool {
	var refused *APIError
	return errors.As(err, &refused) && slices.Contains([]string{codeInvalidPlacement, codeInvalidNetworkControls, codeInvalidNACLRuleNumber}, refused.Code)
}

// workloadLacks is what a workload can go without in a test. No connection depends on either.
type workloadLacks struct{ missing, noun, guidance string }

var (
	lacksName    = workloadLacks{"name", "name", "Give the workload a name."}
	lacksRegions = workloadLacks{"regions", "region", "Choose at least one region for the workload, so it is known where the design runs."}
)

// workloadToTest reads the workload, and says which of the two things it lacks. All it does say has to be right.
func workloadToTest(req AssessCanvasRequest) (w core.Workload, lacks []workloadLacks, err error) {
	switch {
	case req.Workload != nil:
		w = *req.Workload
	case req.WorkloadPath != "":
		if w, err = ingest.ReadWorkload(req.WorkloadPath); err != nil {
			return w, nil, err
		}
	default:
		w.SchemaVersion = "none" // nothing was sent, so its format cannot be wrong
	}
	filled := w
	if w.Name == "" {
		filled.Name, lacks = "unnamed", append(lacks, lacksName)
	}
	if strings.Join(w.Regions, "") == "" {
		filled.Regions, lacks = []string{"none"}, append(lacks, lacksRegions)
	}
	_, err = loadOrValidateWorkload(&filled, "")
	return w, lacks, err
}

// notAssessed says in plain words why there is no assessment, and what would make one possible.
func notAssessed(broken bool, small *ingest.InsufficientModel, lacks []workloadLacks) DesignAssessment {
	a := DesignAssessment{Status: AssessmentWorkloadIncomplete, Missing: []string{}, Guidance: []string{}}
	var why []string
	if broken {
		a.Status, why = AssessmentMustFixFirst, append(why, "part of its network cannot be built or followed as it is drawn")
		a.Missing, a.Guidance = append(a.Missing, "network"), append(a.Guidance, "Put right what is listed about the network, then test again.")
	}
	if small != nil {
		a.Status, why = AssessmentTooSmall, append(why, "the design is too small for that")
		a.Missing, a.Guidance = append(a.Missing, small.Missing...), append(a.Guidance, small.Guidance...)
	}
	var nouns []string
	for _, l := range lacks {
		nouns = append(nouns, "no "+l.noun)
		a.Missing, a.Guidance = append(a.Missing, l.missing), append(a.Guidance, l.guidance)
	}
	if len(nouns) > 0 {
		why = append(why, "the workload has "+strings.Join(nouns, " and "))
	}
	a.Reason = "The connections were checked, but not what happens when something fails, because " + strings.Join(why, " and ") + ". Nothing was stored as a version, and this is no pass for the whole design."
	return a
}

// holds reports whether a stored version is of this very design and workload, with the prices the caller asks for. What
// the project is called is no part of it.
func (s *Store) holds(v StoredVersion, ir *core.IR, workload core.Workload, snapshot string) bool {
	return sameDesign(v.IR, ir) && workload.AsksTheSameAs(v.Workload) && s.pricedWith(v, snapshot)
}

// pricedWith reports whether a version's costs are from the snapshot a caller asks for. One who asks for none takes
// what is there, but not a version without prices that was made before there were any.
func (s *Store) pricedWith(v StoredVersion, snapshot string) bool {
	if s.pricingStore == nil {
		return true
	}
	if snapshot != "" {
		return v.Cost != nil && v.Cost.SnapshotID == snapshot
	}
	if v.Cost != nil {
		return true
	}
	_, now, err := s.pricingStore.ActiveSnapshot()
	return err != nil || !now
}

// sameDesign compares what two versions describe. The order their parts are listed in is not part of a design: the
// canvas changes it when a component is only moved.
func sameDesign(a, b *core.IR) bool {
	return a.SchemaVersion == b.SchemaVersion && sameParts(a.Nodes, b.Nodes) && sameParts(a.Edges, b.Edges)
}

func sameParts[T any](a, b []T) bool {
	sorted := func(parts []T) [][]byte {
		out := make([][]byte, len(parts))
		for i, p := range parts {
			out[i], _ = json.Marshal(p)
		}
		slices.SortFunc(out, bytes.Compare)
		return out
	}
	return slices.EqualFunc(sorted(a), sorted(b), bytes.Equal)
}

// DesignTestHandler serves POST /sessions/{id}/test.
func DesignTestHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req DesignTestRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}
		req.SessionID = r.PathValue("id")
		out, err := RunDesignTest(store, req)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, out)
	}
}
