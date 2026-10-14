// This file is PC-176: the report's "Local run" section. PROJECTION ONLY, like the rest of the
// report (PC-120): everything here was already computed and stored by the local lab (build
// events, AI code hypotheses, live journeys, fault tests, load tests, the privacy record), and the
// server hands it over as plain data. Nothing in this file decides, scores or simulates anything.
//
// Three rules shape the types:
//
//   - Everything traces. Each item carries the ID of the stored record it came from (RecordID), and
//     Records lists every record the section draws on, so a reader (and the orphan test) can follow any
//     line back to its source.
//   - Nothing is dropped. A hypothesis nobody has tested is listed as untested; a part of the design
//     the local lab cannot exercise is listed with its reason, not left out.
//   - Everything local is labelled. The section opens with LocalRunDisclaimer, and every figure in it was
//     measured on the user's machine against an emulator. These results are typed functional (I5): they
//     never populate a performance field.
package core

// LocalRunDisclaimer is the sentence that heads the section in JSON, HTML and PDF.
const LocalRunDisclaimer = "Measured on your machine — not an AWS performance figure. Local results are functional: they show what your app and design did in a local emulator, and say nothing about AWS latency, throughput, capacity or failover."

// LocalRunTier is the evidence tier of everything in the section.
const LocalRunTier = "functional"

// ReportLocalStep is one step of the local build.
type ReportLocalStep struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Status     string `json:"status"`
	DurationMs *int64 `json:"duration_ms,omitempty"`
}

// ReportLocalFailure is one thing that went wrong in the build, with its explanation. The built-in
// explanation and the AI's are kept apart, and the AI's is always labelled.
type ReportLocalFailure struct {
	NodeID      string `json:"node_id,omitempty"`
	Address     string `json:"address,omitempty"`
	Code        string `json:"code"`
	Explanation string `json:"explanation,omitempty"`
	Fix         string `json:"fix,omitempty"`
	// AIExplanation is set only when a language model wrote one; AILabel then says so.
	AIExplanation string `json:"ai_explanation,omitempty"`
	AILabel       string `json:"ai_label,omitempty"`
	Raw           string `json:"raw"`
}

// ReportLocalBuild summarises the latest local build.
type ReportLocalBuild struct {
	RecordID string               `json:"record_id"`
	Status   string               `json:"status"`
	Steps    []ReportLocalStep    `json:"steps"`
	Failures []ReportLocalFailure `json:"failures"`
	// BoxesReady and BoxesFailed count the design's boxes by their final local state.
	BoxesReady  int      `json:"boxes_ready"`
	BoxesFailed int      `json:"boxes_failed"`
	Notices     []string `json:"notices"`
}

// ReportLocalHop is one hop of a live journey with both answers side by side.
type ReportLocalHop struct {
	From           string `json:"from"`
	To             string `json:"to"`
	StaticAnswer   string `json:"static_answer"` // flows | blocked | not_assessable | not_evaluated
	LiveStatus     string `json:"live_status"`   // passed | failed | cant_test_locally
	LiveReason     string `json:"live_reason"`
	LiveMeasuredMs *int64 `json:"live_measured_ms,omitempty"`
	Verdict        string `json:"verdict"` // agree | mismatch | not_compared
}

// ReportLocalJourney is one live journey run.
type ReportLocalJourney struct {
	RecordID   string           `json:"record_id"`
	JourneyID  string           `json:"journey_id"`
	Name       string           `json:"name,omitempty"`
	Hops       []ReportLocalHop `json:"hops"`
	Mismatches int              `json:"mismatches"`
}

// ReportLocalHypothesis is one AI code hypothesis with its status. Untested ones are listed.
type ReportLocalHypothesis struct {
	ID        string `json:"id"`
	NodeID    string `json:"node_id"`
	Pattern   string `json:"pattern"`
	Title     string `json:"title"`
	Citations []struct {
		Path      string `json:"path"`
		StartLine int    `json:"start_line"`
		EndLine   int    `json:"end_line"`
	} `json:"citations"`
	// Status is not_yet_confirmed (untested), confirmed or not_confirmed. Only a stored local test
	// result ever changes it.
	Status string `json:"status"`
	// CheckKind names the local test that would decide it.
	CheckKind string `json:"check_kind"`
	// Evidence and EvidenceRecordID are set when a test decided it (or ran inconclusively).
	Evidence         string `json:"evidence,omitempty"`
	EvidenceRecordID string `json:"evidence_record_id,omitempty"`
	// SentRunID is the sent-code log entry this hypothesis was reasoned from.
	SentRunID  string     `json:"sent_run_id"`
	Provenance Provenance `json:"provenance"`
}

// ReportLocalFault is one fault test.
type ReportLocalFault struct {
	RecordID     string `json:"record_id"`
	NodeID       string `json:"node_id"`
	Injected     string `json:"injected"`
	Outcome      string `json:"outcome"`
	Evidence     string `json:"evidence"`
	HypothesisID string `json:"hypothesis_id,omitempty"`
}

// ReportLocalLoad is one load test: its shape, what it saw, whether its timings may be quoted, and
// the verdict if it was judging a hypothesis.
type ReportLocalLoad struct {
	RecordID      string   `json:"record_id"`
	NodeID        string   `json:"node_id"`
	Shape         string   `json:"shape"`
	Concurrency   int      `json:"concurrency"`
	Seconds       int      `json:"seconds"`
	Status        string   `json:"status"`
	Requests      int      `json:"requests"`
	ErrorRate     float64  `json:"error_rate"`
	MedianMs      float64  `json:"median_ms"`
	PeakUsers     int      `json:"peak_users"`
	PeakConns     int      `json:"peak_connections"`
	ClaimTiming   bool     `json:"claim_timing"`
	NoClaimWhy    []string `json:"no_claim_reasons"`
	Verdict       string   `json:"verdict,omitempty"`
	Evidence      string   `json:"evidence,omitempty"`
	HypothesisID  string   `json:"hypothesis_id,omitempty"`
	CostsAccepted bool     `json:"costs_accepted"`
}

// ReportLocalNotTested is something the local lab cannot test, and why.
type ReportLocalNotTested struct {
	What   string `json:"what"`
	Reason string `json:"reason"`
}

// ReportLocalSentRun is one entry of the sent-code log, by reference. No code is repeated here.
type ReportLocalSentRun struct {
	RunID     string   `json:"run_id"`
	NodeID    string   `json:"node_id,omitempty"`
	Snippets  int      `json:"snippets"`
	Locations []string `json:"locations"`
	Refused   string   `json:"refused,omitempty"`
}

// ReportLocalPrivacy records whether code analysis was on and what left the machine.
type ReportLocalPrivacy struct {
	CodeAnalysisEnabled bool                 `json:"code_analysis_enabled"`
	Provider            string               `json:"provider,omitempty"`
	Destination         string               `json:"destination,omitempty"`
	SentRuns            []ReportLocalSentRun `json:"sent_runs"`
	Pointer             string               `json:"pointer"`
}

// ReportLocalRecordRef names a stored record the section draws on.
type ReportLocalRecordRef struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // build | journey | fault | load | hypothesis_set | sent_run
}

// ReportLocalRun is the report's local run section.
type ReportLocalRun struct {
	Available         bool   `json:"available"`
	UnavailableReason string `json:"unavailable_reason,omitempty"`
	Disclaimer        string `json:"disclaimer"`
	Tier              string `json:"tier"`
	// AsOf says the section reflects the session's local results at the time the report was
	// produced: they are not pinned to this version of the design.
	AsOf string `json:"as_of"`

	Build      *ReportLocalBuild       `json:"build,omitempty"`
	Journeys   []ReportLocalJourney    `json:"journeys"`
	Hypotheses []ReportLocalHypothesis `json:"hypotheses"`
	Faults     []ReportLocalFault      `json:"faults"`
	LoadTests  []ReportLocalLoad       `json:"load_tests"`
	NotTested  []ReportLocalNotTested  `json:"not_tested_locally"`
	Privacy    ReportLocalPrivacy      `json:"privacy"`
	Records    []ReportLocalRecordRef  `json:"records"`
	Provenance Provenance              `json:"provenance"`
}

// LocalRunAsOf is the wording of ReportLocalRun.AsOf.
const LocalRunAsOf = "These are the session's local-run results as they stood when this report was produced. They are not pinned to this version of the design; run them again after changing it."

// WithLocalRun returns r with the local run section attached. The rest of r is untouched. Slices
// are made non-nil so the JSON always has arrays, and the labels the section must carry are set
// here, so a caller cannot forget them.
func (r Report) WithLocalRun(s ReportLocalRun) Report {
	s.Disclaimer, s.Tier, s.AsOf = LocalRunDisclaimer, LocalRunTier, LocalRunAsOf
	if s.Journeys == nil {
		s.Journeys = []ReportLocalJourney{}
	}
	if s.Hypotheses == nil {
		s.Hypotheses = []ReportLocalHypothesis{}
	}
	if s.Faults == nil {
		s.Faults = []ReportLocalFault{}
	}
	if s.LoadTests == nil {
		s.LoadTests = []ReportLocalLoad{}
	}
	if s.NotTested == nil {
		s.NotTested = []ReportLocalNotTested{}
	}
	if s.Records == nil {
		s.Records = []ReportLocalRecordRef{}
	}
	if s.Privacy.SentRuns == nil {
		s.Privacy.SentRuns = []ReportLocalSentRun{}
	}
	if s.Build != nil {
		if s.Build.Steps == nil {
			s.Build.Steps = []ReportLocalStep{}
		}
		if s.Build.Failures == nil {
			s.Build.Failures = []ReportLocalFailure{}
		}
		if s.Build.Notices == nil {
			s.Build.Notices = []string{}
		}
	}
	for i := range s.LoadTests {
		if s.LoadTests[i].NoClaimWhy == nil {
			s.LoadTests[i].NoClaimWhy = []string{}
		}
	}
	s.Provenance = NewProvenance(KindDerived, "core/report:local-run")
	r.LocalRun = &s
	return r
}

// UnreferencedLocalRecords returns the IDs the section's items cite that Records does not list: an
// item that cannot be traced to a stored record. Empty is the only acceptable answer.
func (s ReportLocalRun) UnreferencedLocalRecords() []string {
	have := map[string]bool{}
	for _, rec := range s.Records {
		have[rec.ID] = true
	}
	var missing []string
	check := func(id string) {
		if id != "" && !have[id] {
			missing = append(missing, id)
		}
	}
	if s.Build != nil {
		check(s.Build.RecordID)
	}
	for _, j := range s.Journeys {
		check(j.RecordID)
	}
	for _, f := range s.Faults {
		check(f.RecordID)
	}
	for _, l := range s.LoadTests {
		check(l.RecordID)
	}
	for _, h := range s.Hypotheses {
		check(h.EvidenceRecordID)
		check(h.SentRunID)
	}
	for _, p := range s.Privacy.SentRuns {
		check(p.RunID)
	}
	return missing
}
