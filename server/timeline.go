package server

// The progress timeline (PC-173), projected from the stored stream of local-run events. This file
// is the only place the stream becomes something to show: the canvas draws exactly what
// ProjectTimeline returns and computes nothing itself, so every status, time, count, estimate and
// failure explanation is the server's.
//
// Honesty rules held here:
//   - An estimate exists only when earlier runs of the same session really finished that step;
//     it is their median, never a default, and absent otherwise.
//   - A step the run did not run is "skipped" or "waiting", never "done".
//   - A failure carries the built-in explanation if the code owns one, the AI explanation (labelled,
//     and separate) only if one arrived, and always the raw error underneath.
//   - Box states come from events that name the box; nothing is inferred for a box no event named.

import (
	"fmt"
	"sort"
	"time"

	"preflight/applyerr"
	"preflight/core"
)

// LabEvent mirrors validate/locallab.Event field for field. P1 may not import validate/ (ADR-003),
// so the shape is repeated here and a test in validate/pipeline fails if the two drift.
type LabEvent struct {
	RunID      string              `json:"runId"`
	Seq        int                 `json:"seq"`
	Generation int                 `json:"generation,omitempty"`
	At         time.Time           `json:"at"`
	Phase      string              `json:"phase"`
	Service    string              `json:"service,omitempty"`
	Resource   string              `json:"resource,omitempty"`
	NodeID     string              `json:"nodeId,omitempty"`
	Message    string              `json:"message"`
	Error      *LabEventError      `json:"error,omitempty"`
	BoxErrors  []applyerr.BoxError `json:"boxErrors,omitempty"`
	Total      int                 `json:"total,omitempty"`
	Done       int                 `json:"done,omitempty"`
	ElapsedMs  int64               `json:"elapsedMs,omitempty"`
	Step       string              `json:"step,omitempty"`
	StepStatus string              `json:"stepStatus,omitempty"`
	Image      string              `json:"image,omitempty"`
	LogTail    []string            `json:"logTail,omitempty"`
}

// LabEventError mirrors locallab.EventError.
type LabEventError struct {
	Code     string `json:"code"`
	Resource string `json:"resource,omitempty"`
	Detail   string `json:"detail"`
}

// RunEvent is one entry of a session's stored stream. Seq is P1's own and strictly increasing;
// the P3 event inside keeps its own Seq and Generation.
type RunEvent struct {
	Seq    int         `json:"seq"`
	At     time.Time   `json:"at"`
	Source string      `json:"source"` // "p1" (the static gate), "p3" (the runner), "p2" (the reason worker)
	Lab    *LabEvent   `json:"lab,omitempty"`
	Check  *CheckEvent `json:"check,omitempty"`
	AI     *AIEvent    `json:"ai,omitempty"`
	Stop   *StopEvent  `json:"stop,omitempty"`
}

// StopEvent marks the end of a local environment at the user's request. Everything before it
// belongs to an environment that no longer exists; the runner's own sequence numbers start again
// after it. Error is set when the runner could not confirm a clean removal.
type StopEvent struct {
	Error string `json:"error,omitempty"`
}

// CheckEvent is P1's static gate result for one submitted design.
type CheckEvent struct {
	Status     string   `json:"status"` // "running", "passed", "failed"
	Violations []string `json:"violations,omitempty"`
}

// AIEvent is an AI explanation (or the fact that none came) for one apply error.
type AIEvent struct {
	NodeID      string         `json:"nodeId,omitempty"`
	Address     string         `json:"address,omitempty"`
	Explanation *AIExplanation `json:"explanation,omitempty"`
}

// AIExplanation mirrors reason.ErrorExplanation. It is labelled AI-written and never applied.
type AIExplanation struct {
	ErrorID       string          `json:"error_id"`
	WhatWentWrong string          `json:"what_went_wrong"`
	LikelyCause   string          `json:"likely_cause"`
	SuggestedFix  string          `json:"suggested_fix"`
	Cited         []string        `json:"cited"`
	Label         string          `json:"label"`
	Applied       bool            `json:"applied"`
	Provenance    core.Provenance `json:"provenance"`
}

// Step ids and their plain-language labels, in timeline order.
var timelineSteps = []struct{ ID, Label string }{
	{"check_design", "Checking your design"},
	{"prepare_infra", "Preparing infrastructure"},
	{"start_aws", "Starting local AWS"},
	{"create_resources", "Creating resources"},
	{"build_apps", "Building your app"},
	{"connect_apps", "Connecting app to infrastructure"},
	{"analyse", "Analyzing code and infrastructure"},
	{"ready", "Ready to test"},
}

func stepIndex(id string) int {
	for i, s := range timelineSteps {
		if s.ID == id {
			return i
		}
	}
	return -1
}

// Statuses.
const (
	StepWaiting = "waiting"
	StepRunning = "running"
	StepDone    = "done"
	StepFailed  = "failed"
	StepSkipped = "skipped"
)

// Run statuses.
const (
	RunIdle       = "idle"
	RunRunning    = "running"
	RunReady      = "ready"
	RunFailed     = "failed"
	RunCancelling = "cancelling"
	RunCancelled  = "cancelled"
	RunStopped    = "stopped"
)

// TimelineLine is one line of a step's detail (collapsed by default in the UI).
type TimelineLine struct {
	At     time.Time `json:"at"`
	NodeID string    `json:"nodeId,omitempty"`
	Text   string    `json:"text"`
	Kind   string    `json:"kind"` // "info", "log", "ok", "warn", "error"
}

// StepFailure is everything the UI shows when a step fails: what happened in words, the box it
// belongs to, a suggested fix, and the raw error underneath. Built-in text comes from code and
// exists for known causes; the AI text, when present, is separate and labelled.
type StepFailure struct {
	NodeID  string `json:"nodeId,omitempty"`
	Address string `json:"address,omitempty"`
	Code    string `json:"code"`
	// Explanation and Fix are the built-in plain-language text (PC-166 for apply errors, this
	// file's table for the rest). Empty when the code has none; then the AI may supply one.
	Explanation string         `json:"explanation,omitempty"`
	Fix         string         `json:"fix,omitempty"`
	AI          *AIExplanation `json:"ai,omitempty"`
	// AIPending is true while an AI explanation may still arrive for this error.
	AIPending bool     `json:"aiPending,omitempty"`
	Raw       string   `json:"raw"`
	LogTail   []string `json:"logTail,omitempty"`
}

// Progress is "12 of 18 created".
type Progress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// TimelineStep is one line of the timeline.
type TimelineStep struct {
	ID         string     `json:"id"`
	Label      string     `json:"label"`
	Status     string     `json:"status"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	DurationMs *int64     `json:"durationMs,omitempty"`
	// EstimateMs is the median of earlier real runs of this step; absent without any.
	EstimateMs *int64         `json:"estimateMs,omitempty"`
	Progress   *Progress      `json:"progress,omitempty"`
	Detail     []TimelineLine `json:"detail"`
	Failures   []StepFailure  `json:"failures,omitempty"`
}

// The states of a box that the local AWS did not create, or not all of. The build went on without it.
const (
	NodeLeftOut = "left_out"
	NodePartly  = "partly"
)

// leftOutMeans is what a person has to know about it: nobody has created such a part in the local AWS before
// (untried_locally in the provider data), so the refusal is no verdict on the design.
const leftOutMeans = "The rest of the design is built. Preflight had not created these in the local AWS before, so this does not mean that something is wrong with your design. Export as code still has them."

// NodeState is what to show on one canvas box.
type NodeState struct {
	State   string       `json:"state"` // "waiting", "building", "ready", "failed", NodeLeftOut, NodePartly
	Message string       `json:"message,omitempty"`
	Failure *StepFailure `json:"failure,omitempty"`
}

// Timeline is the whole projection.
type Timeline struct {
	Generation int    `json:"generation"`
	Status     string `json:"status"`
	// PendingChanges: the design changed and a rebuild is waiting for a pause.
	PendingChanges bool                 `json:"pendingChanges"`
	StartedAt      *time.Time           `json:"startedAt,omitempty"`
	FinishedAt     *time.Time           `json:"finishedAt,omitempty"`
	Steps          []TimelineStep       `json:"steps"`
	Nodes          map[string]NodeState `json:"nodes"`
	// Notices are plain-language facts about the run that are not a step: the previous environment
	// kept, a shared server replacing it, a cancel.
	Notices []string `json:"notices"`
	// HasEnvironment: a finished environment exists (this run's, or the kept previous one).
	HasEnvironment bool `json:"hasEnvironment"`
}

// StepHistory holds how long earlier runs of a session really took per step (milliseconds),
// oldest first. Only runs that finished the step count.
type StepHistory map[string][]int64

// maxDetail bounds the detail lines kept per step.
const maxDetail = 400

func newTimeline() *Timeline {
	t := &Timeline{Status: RunIdle, Nodes: map[string]NodeState{}, Notices: []string{}}
	for _, s := range timelineSteps {
		t.Steps = append(t.Steps, TimelineStep{ID: s.ID, Label: s.Label, Status: StepWaiting, Detail: []TimelineLine{}})
	}
	return t
}

// ProjectTimeline turns the stream into the timeline of the latest attempt. history supplies
// estimates; nil means none.
func ProjectTimeline(events []RunEvent, history StepHistory) Timeline {
	t := newTimeline()
	var (
		gen          = -1
		pendingGen   = -1
		checkStarted time.Time
		checkPassed  time.Time
		failuresByID = map[string]failRef{} // node|address -> where that failure lives, so AI text can attach
	)
	reset := func(g int) {
		keepEnv := t.HasEnvironment
		*t = *newTimeline()
		t.HasEnvironment = keepEnv
		t.Generation, gen = g, g
		failuresByID = map[string]failRef{}
	}
	idx := func(id string) *TimelineStep {
		if i := stepIndex(id); i >= 0 {
			return &t.Steps[i]
		}
		return nil
	}
	start := func(id string, at time.Time) {
		i := stepIndex(id)
		if i < 0 {
			return
		}
		for j := 0; j < i; j++ { // an earlier step still running has finished
			if t.Steps[j].Status == StepRunning {
				finish(&t.Steps[j], StepDone, at)
			}
		}
		st := &t.Steps[i]
		if st.Status == StepWaiting || st.Status == StepSkipped {
			st.Status, st.StartedAt = StepRunning, ptr(at)
		}
	}
	line := func(id string, at time.Time, node, text, kind string) {
		if st := idx(id); st != nil && len(st.Detail) < maxDetail {
			st.Detail = append(st.Detail, TimelineLine{At: at, NodeID: node, Text: text, Kind: kind})
		}
	}
	setNode := func(node, state, msg string) {
		if node == "" {
			return
		}
		cur, ok := t.Nodes[node]
		if ok && cur.State == "failed" && state != "failed" {
			return // a failure is not overwritten by a later progress line for the same box
		}
		t.Nodes[node] = NodeState{State: state, Message: msg, Failure: cur.Failure}
	}
	failNode := func(f StepFailure) {
		if f.NodeID == "" {
			return
		}
		cp := f
		t.Nodes[f.NodeID] = NodeState{State: "failed", Message: f.Explanation, Failure: &cp}
	}
	currentStep := func() *TimelineStep { // the step that failed: the last one running, else the last started
		for i := len(t.Steps) - 1; i >= 0; i-- {
			if t.Steps[i].Status == StepRunning {
				return &t.Steps[i]
			}
		}
		for i := len(t.Steps) - 1; i >= 0; i-- {
			if t.Steps[i].Status == StepDone {
				return &t.Steps[min(i+1, len(t.Steps)-1)]
			}
		}
		return &t.Steps[0]
	}

	for _, ev := range events {
		switch {
		case ev.Check != nil:
			switch ev.Check.Status {
			case "running":
				checkStarted = ev.At
			case "passed":
				checkPassed = ev.At
			case "failed":
				// A design the static gate refused: its own attempt, ended at once.
				reset(gen)
				t.Status = RunFailed
				t.StartedAt, t.FinishedAt = ptr(nonZero(checkStarted, ev.At)), ptr(ev.At)
				st := idx("check_design")
				st.Status, st.StartedAt = StepFailed, ptr(nonZero(checkStarted, ev.At))
				finish(st, StepFailed, ev.At)
				for _, v := range ev.Check.Violations {
					line("check_design", ev.At, "", v, "error")
				}
				st.Failures = append(st.Failures, StepFailure{
					Code: "static_check_failed", Explanation: builtinExplanation["static_check_failed"].Explanation, Fix: builtinExplanation["static_check_failed"].Fix,
					Raw: joinLines(ev.Check.Violations),
				})
				t.Notices = append(t.Notices, "The design did not pass its checks, so nothing was built. If a local environment was running, it is still running.")
				pendingGen = -1
				t.PendingChanges = false
			}
		case ev.Lab != nil:
			e := ev.Lab
			// A new generation is a new attempt: the timeline starts again for it.
			if e.Generation > 0 && e.Generation != gen && e.Phase != "pending" {
				reset(e.Generation)
				t.Status = RunRunning
				t.StartedAt = ptr(ev.At)
				if !checkPassed.IsZero() {
					cs := idx("check_design")
					cs.Status, cs.StartedAt = StepDone, ptr(nonZero(checkStarted, checkPassed))
					finish(cs, StepDone, checkPassed)
				}
				if e.Generation > pendingGen {
					t.PendingChanges = false
				}
			}
			applyLab(t, e, ev.At, start, line, setNode, failNode, currentStep, failuresByID)
			if e.Phase == "pending" {
				t.PendingChanges, pendingGen = true, e.Generation
			}
		case ev.AI != nil:
			attachAI(t, ev.AI, failuresByID)
		case ev.Stop != nil:
			*t = *newTimeline()
			gen, pendingGen, checkStarted, checkPassed = -1, -1, time.Time{}, time.Time{}
			failuresByID = map[string]failRef{}
			t.Status, t.FinishedAt = RunStopped, ptr(ev.At)
			if ev.Stop.Error != "" {
				t.Notices = append(t.Notices, "The environment was stopped, but cleaning up did not finish: "+ev.Stop.Error)
			} else {
				t.Notices = append(t.Notices, "The local environment was stopped and removed.")
			}
		}
	}

	// Anything still running when the run is over did not finish: it is not left looking busy.
	finishRun(t)
	applyHistory(t, history)
	return *t
}

func applyLab(t *Timeline, e *LabEvent, at time.Time,
	start func(string, time.Time), line func(string, time.Time, string, string, string),
	setNode func(string, string, string), failNode func(StepFailure),
	currentStep func() *TimelineStep, failures map[string]failRef) {

	// Step markers first, so detail lines land on the right step.
	if e.Step != "" {
		switch e.StepStatus {
		case "running":
			start(e.Step, at)
		case "done":
			start(e.Step, at)
			if i := stepIndex(e.Step); i >= 0 {
				finish(&t.Steps[i], StepDone, at)
			}
		case "skipped":
			if i := stepIndex(e.Step); i >= 0 && (t.Steps[i].Status == StepWaiting) {
				t.Steps[i].Status = StepSkipped
				line(e.Step, at, "", e.Message, "info")
			}
		}
	}

	switch e.Phase {
	case "planned":
		setNode(e.NodeID, "waiting", "Will be created")
		if st := &t.Steps[stepIndex("create_resources")]; e.Total > 0 {
			st.Progress = &Progress{Done: doneOf(st), Total: e.Total}
		}
	case "applying":
		if e.Resource != "" {
			if len(e.Message) > 8 && e.Message[:8] == "Creating" {
				setNode(e.NodeID, "building", e.Message)
			} else {
				setNode(e.NodeID, "ready", e.Message)
				text := e.Message
				if e.ElapsedMs > 0 {
					text += fmt.Sprintf(" (%.1fs)", float64(e.ElapsedMs)/1000)
				}
				line("create_resources", at, e.NodeID, text, "ok")
			}
			if e.Total > 0 || e.Done > 0 {
				st := &t.Steps[stepIndex("create_resources")]
				p := Progress{Done: e.Done, Total: e.Total}
				if st.Progress != nil && st.Progress.Total > p.Total {
					p.Total = st.Progress.Total
				}
				if st.Progress != nil && st.Progress.Done > p.Done {
					p.Done = st.Progress.Done
				}
				st.Progress = &p
			}
		}
	case "left_out": // the local AWS cannot create it yet, and the build goes on without it
		state := NodeLeftOut
		if e.Error != nil && e.Error.Code == NodePartly {
			state = NodePartly
		}
		setNode(e.NodeID, state, e.Message)
		line("create_resources", at, e.NodeID, e.Message, "warn")
		if e.Error != nil && e.Error.Detail != "" {
			line("create_resources", at, e.NodeID, e.Error.Detail, "log")
		}
		t.Notices = append(t.Notices, e.Message)
	case "applied":
		if st := &t.Steps[stepIndex("create_resources")]; st.Progress != nil {
			st.Progress.Done = st.Progress.Total
		}
		for _, n := range t.Nodes {
			if n.State == NodeLeftOut || n.State == NodePartly {
				t.Notices = append(t.Notices, leftOutMeans)
				break
			}
		}
	case "app_building":
		setNode(e.NodeID, "building", e.Message)
		line(stepOf(e, "build_apps"), at, e.NodeID, e.Message, "info")
	case "app_log":
		line(stepOf(e, "build_apps"), at, e.NodeID, e.Message, "log")
	case "app_built":
		setNode(e.NodeID, "building", "Image built; connecting")
		line(stepOf(e, "build_apps"), at, e.NodeID, e.Message, "ok")
	case "app_starting":
		if e.NodeID != "" {
			setNode(e.NodeID, "building", e.Message)
		}
		line(stepOf(e, "connect_apps"), at, e.NodeID, e.Message, "info")
	case "app_running":
		if e.NodeID != "" {
			setNode(e.NodeID, "ready", e.Message)
		}
		line(stepOf(e, "connect_apps"), at, e.NodeID, e.Message, "ok")
	case "app_failed":
		f := StepFailure{NodeID: e.NodeID, Address: e.Resource, Raw: e.Message, LogTail: e.LogTail}
		if e.Error != nil {
			f.Code, f.Raw = e.Error.Code, e.Error.Detail
			if b, ok := builtinExplanation[e.Error.Code]; ok {
				f.Explanation, f.Fix = b.Explanation, b.Fix
			}
		}
		st := &t.Steps[stepIndex(stepOf(e, "build_apps"))]
		st.Failures = append(st.Failures, f)
		line(st.ID, at, e.NodeID, e.Message, "error")
		failNode(f)
		finish(st, StepFailed, at)
		t.Status = RunFailed
	case "failed":
		// The lab's own failure: it belongs to the step that was running.
		st := currentStep()
		fs := failuresFromLab(e)
		for i := range fs {
			key := fs[i].NodeID + "|" + fs[i].Address
			st.Failures = append(st.Failures, fs[i])
			failures[key] = failRef{step: stepIndex(st.ID), idx: len(st.Failures) - 1}
			failNode(fs[i])
		}
		if e.NodeID == "" && len(e.BoxErrors) == 0 && len(fs) == 0 {
			st.Failures = append(st.Failures, StepFailure{Code: "internal", Raw: e.Message})
		}
		line(st.ID, at, e.NodeID, e.Message, "error")
		finish(st, StepFailed, at)
		t.Status = RunFailed
		t.FinishedAt = ptr(at)
	case "ready":
		t.Status, t.HasEnvironment, t.FinishedAt = RunReady, true, ptr(at)
		for i := range t.Steps {
			switch t.Steps[i].Status {
			case StepRunning:
				finish(&t.Steps[i], StepDone, at)
			}
		}
		rs := &t.Steps[stepIndex("ready")]
		rs.Status, rs.StartedAt = StepDone, ptr(at)
		finish(rs, StepDone, at)
		for id, n := range t.Nodes {
			if n.State == "waiting" || n.State == "building" {
				n.State = "ready"
				t.Nodes[id] = n
			}
		}
	case "kept_previous":
		t.Notices = append(t.Notices, "The rebuild failed, so your previous environment is still running.")
		t.HasEnvironment = true
	case "replacing":
		t.Notices = append(t.Notices, e.Message)
		t.HasEnvironment = false
	case "swapping":
		t.Notices = append(t.Notices, "The new environment is ready and replaces the old one.")
	case "cancelling":
		t.Status = RunCancelling
	case "cancelled":
		t.Status, t.FinishedAt = RunCancelled, ptr(at)
		t.PendingChanges = false
		t.Notices = append(t.Notices, "Cancelled. Everything this build started was removed; your previous environment, if any, is untouched.")
	}
}

// stepOf is the step an event names, or fallback.
func stepOf(e *LabEvent, fallback string) string {
	if e.Step != "" {
		return e.Step
	}
	return fallback
}

func doneOf(st *TimelineStep) int {
	if st.Progress != nil {
		return st.Progress.Done
	}
	return 0
}

// failuresFromLab turns a lab failed event into one failure per box error, or one for the event.
func failuresFromLab(e *LabEvent) []StepFailure {
	var out []StepFailure
	for _, b := range e.BoxErrors {
		f := StepFailure{NodeID: b.NodeID, Address: b.Address, Code: "apply_failed", Raw: b.Raw}
		if b.Explanation != "" {
			f.Explanation = b.Explanation
		} else if applyerr.NeedsAI(b) {
			f.AIPending = true
		}
		out = append(out, f)
	}
	if len(out) > 0 {
		return out
	}
	if e.Error != nil {
		f := StepFailure{NodeID: e.NodeID, Address: e.Resource, Code: e.Error.Code, Raw: e.Error.Detail}
		if b, ok := builtinExplanation[e.Error.Code]; ok {
			f.Explanation, f.Fix = b.Explanation, b.Fix
		}
		return []StepFailure{f}
	}
	return nil
}

// failRef locates a step failure by index, because the slices holding them can grow.
type failRef struct{ step, idx int }

func attachAI(t *Timeline, ev *AIEvent, failures map[string]failRef) {
	ref, ok := failures[ev.NodeID+"|"+ev.Address]
	if !ok {
		return
	}
	f := &t.Steps[ref.step].Failures[ref.idx]
	f.AIPending = false
	if ev.Explanation != nil {
		f.AI = ev.Explanation
		if n, ok := t.Nodes[ev.NodeID]; ok && n.Failure != nil {
			n.Failure.AI, n.Failure.AIPending = ev.Explanation, false
			t.Nodes[ev.NodeID] = n
		}
	} else if n, ok := t.Nodes[ev.NodeID]; ok && n.Failure != nil {
		n.Failure.AIPending = false
		t.Nodes[ev.NodeID] = n
	}
}

// finish ends a step with a status and computes its duration from real timestamps.
func finish(st *TimelineStep, status string, at time.Time) {
	if st.FinishedAt != nil {
		return
	}
	st.Status, st.FinishedAt = status, ptr(at)
	if st.StartedAt != nil {
		d := at.Sub(*st.StartedAt).Milliseconds()
		if d < 0 {
			d = 0
		}
		st.DurationMs = &d
	}
}

// finishRun settles the picture once the stream has been read: a run that ended does not leave a
// step looking busy, and a step that never ran is not shown as done.
func finishRun(t *Timeline) {
	if t.Status == RunReady || t.Status == RunFailed || t.Status == RunCancelled {
		for i := range t.Steps {
			if t.Steps[i].Status == StepRunning {
				at := time.Now()
				if t.FinishedAt != nil {
					at = *t.FinishedAt
				}
				if t.Status == RunReady {
					finish(&t.Steps[i], StepDone, at)
				} else {
					finish(&t.Steps[i], StepSkipped, at) // interrupted: neither done nor failed
				}
			}
		}
	}
	if t.Status == RunReady {
		for i := range t.Steps {
			if t.Steps[i].Status == StepWaiting {
				t.Steps[i].Status = StepSkipped
			}
		}
	}
	// In every other state a waiting step stays waiting.
	for i := range t.Steps {
		sort.SliceStable(t.Steps[i].Detail, func(a, b int) bool { return t.Steps[i].Detail[a].At.Before(t.Steps[i].Detail[b].At) })
	}
}

// applyHistory adds estimates: the median of earlier real durations, only when there are some.
func applyHistory(t *Timeline, h StepHistory) {
	for i := range t.Steps {
		d := h[t.Steps[i].ID]
		if len(d) == 0 || t.Steps[i].ID == "ready" {
			continue
		}
		if len(d) > 5 {
			d = d[len(d)-5:]
		}
		s := append([]int64(nil), d...)
		sort.Slice(s, func(a, b int) bool { return s[a] < s[b] })
		med := s[len(s)/2]
		t.Steps[i].EstimateMs = &med
	}
}

// StepDurations extracts, from a finished timeline, how long each step really took: the input
// for the NEXT run's estimates. Only steps that finished "done" with a duration count.
func StepDurations(t Timeline) map[string]int64 {
	out := map[string]int64{}
	if t.Status != RunReady {
		return out
	}
	for _, s := range t.Steps {
		if s.Status == StepDone && s.DurationMs != nil && s.ID != "ready" {
			out[s.ID] = *s.DurationMs
		}
	}
	return out
}

func ptr[T any](v T) *T { return &v }

func nonZero(a, b time.Time) time.Time {
	if !a.IsZero() {
		return a
	}
	return b
}

func joinLines(ss []string) string {
	out := ""
	for i, s := range ss {
		if i > 0 {
			out += "\n"
		}
		out += s
	}
	return out
}

// builtinExplanation is the plain-language text the code owns for failures that are not apply
// diagnostics (those come from applyerr, PC-166). Each states what happened and what to do.
var builtinExplanation = map[string]struct{ Explanation, Fix string }{
	"static_check_failed": {"The design did not pass its checks, so nothing was built.", "Fix the problems listed. The environment rebuilds by itself once the design passes."},
	"guard_refused":       {"Preflight's safety check refused to continue, because something could have reached real AWS. Nothing was applied.", "Check the Floci address in Settings, and that no AWS credentials are being passed in."},
	"floci_unavailable":   {"Preflight could not reach Floci, the local AWS.", "Make sure Docker is running. If you use a Floci server, check that it is up and that the address in Settings is right."},
	"init_failed":         {"OpenTofu could not get ready. The first run downloads the AWS provider.", "Check your internet connection and try again."},
	"tofu_missing":        {"OpenTofu is not installed, or Preflight's runner cannot find it.", "Install OpenTofu, check that the command tofu works in a terminal, and start the runner again."},
	"inputs_missing":      {"Preflight has no local value for something this resource needs in order to run.", "Complete the design: for example, place security groups inside a VPC."},
	"destroy_failed":      {"Cleaning up did not finish.", "Check the details below; some resources may still exist."},
	"internal":            {"Preflight hit an unexpected problem.", "Try again; if it repeats, the details below say where."},
	"invalid_link":        {"The app link is not valid.", "Open the service's settings and check the folder, Dockerfile path and build context."},
	"source_missing":      {"Preflight could not find the app's folder.", "Check the folder path linked to this service."},
	"token_missing":       {"The environment variable that should hold the repository token is not set.", "Set that variable in the environment Preflight's runner starts in, then rebuild."},
	"clone_failed":        {"Preflight could not fetch the repository.", "Check the repository name and branch; for a private repository, link a token variable."},
	"path_escape":         {"A path in the app link points outside the app's folder.", "Use a Dockerfile and build context inside the linked folder."},
	"dockerfile_missing":  {"The Dockerfile was not found where the link says.", "Check the Dockerfile path and build context linked to this service."},
	"docker_unavailable":  {"Docker is not running or not installed.", "Start Docker and rebuild."},
	"build_failed":        {"The app's image did not build.", "The build log below shows where it stopped."},
	"start_failed":        {"The app's container could not be started.", "Check the details below."},
}
