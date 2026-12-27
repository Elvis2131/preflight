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
//   - A failure always has a sentence of its own (localwords.go), the AI explanation (labelled, and
//     separate) only if one arrived, and what the tool wrote underneath when a tool wrote something.
//   - Box states come from events that name the box; nothing is inferred for a box no event named. A box
//     is only shown as running while its environment exists.

import (
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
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
	Missing    []LabMissingInput   `json:"missing,omitempty"`
	Ports      []LabAppPort        `json:"ports,omitempty"`
}

// LabAppPort mirrors locallab.AppPort.
type LabAppPort struct {
	Port int    `json:"port"`
	URL  string `json:"url"`
}

// LabMissingInput mirrors locallab.MissingInput.
type LabMissingInput struct {
	Variable string `json:"variable"`
	Address  string `json:"address,omitempty"`
	NodeID   string `json:"nodeId,omitempty"`
	Argument string `json:"argument,omitempty"`
}

// LabEventError mirrors locallab.EventError.
type LabEventError struct {
	Code     string `json:"code"`
	Resource string `json:"resource,omitempty"`
	Detail   string `json:"detail"`
	Kind     string `json:"kind,omitempty"`
	Output   string `json:"output,omitempty"`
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

// StopEvent marks the end of a local environment, at the user's request or because the runner was
// restarted and does not know it any more (Lost). Everything before it belongs to an environment that
// no longer exists; the runner's own sequence numbers start again after it. Error is set when the
// runner could not confirm a clean removal.
type StopEvent struct {
	Error string `json:"error,omitempty"`
	Lost  bool   `json:"lost,omitempty"`
}

// CheckEvent is P1's static gate result for one submitted design.
type CheckEvent struct {
	Status     string   `json:"status"` // "running", "passed", "failed"
	Violations []string `json:"violations,omitempty"`
	// Problems are the violations with the service each belongs to. Checks stored before it existed only
	// have the violations.
	Problems []CheckProblem `json:"problems,omitempty"`
	// NotBuilt are the services of the design that the build leaves out, and NotBuiltWhy the reason for each. Checks stored
	// before it existed have none.
	NotBuilt    []string          `json:"notBuilt,omitempty"`
	NotBuiltWhy map[string]string `json:"notBuiltWhy,omitempty"`
}

// CheckProblem is one reason why a design cannot be built: Text is a sentence that may name other
// services by their id, and NodeID is empty when it is about the whole design.
type CheckProblem struct {
	NodeID string `json:"nodeId,omitempty"`
	Text   string `json:"text"`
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
// belongs to, what to do, and what the tool wrote. The AI text, when present, is separate and labelled.
type StepFailure struct {
	NodeID  string `json:"nodeId,omitempty"`
	Address string `json:"address,omitempty"`
	Code    string `json:"code"`
	// Explanation and Fix are the built-in plain-language text (PC-166 for apply errors, localwords.go
	// for the rest). The explanation follows the name of the service, so it never repeats it.
	Explanation string `json:"explanation,omitempty"`
	Fix         string `json:"fix,omitempty"`
	// Next is what helps: NextRetry, NextDesign or NextSettings.
	Next string         `json:"next,omitempty"`
	Link *HelpLink      `json:"link,omitempty"`
	AI   *AIExplanation `json:"ai,omitempty"`
	// AIPending is true while an AI explanation may still arrive for this error.
	AIPending bool `json:"aiPending,omitempty"`
	// Raw is what the tool itself wrote. Empty when no tool said anything.
	Raw     string   `json:"raw"`
	LogTail []string `json:"logTail,omitempty"`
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
// (untried_locally in the provider data), so the refusal is no verdict on the design. The parts stand under it (Nodes).
const leftOutMeans = "The local AWS did not create everything. The rest of the design is built. Preflight had not tried these parts there before, so this does not mean that something is wrong with your design. The export as code still has them."

// functionType is the Service of an app_running event of code that runs as a function (validate/locallab.FunctionType).
const functionType = "aws_lambda_function"

// NodeState is what to show on one canvas box.
type NodeState struct {
	State   string       `json:"state"` // "waiting", "building", "ready", "failed", NodeLeftOut, NodePartly
	Message string       `json:"message,omitempty"`
	Failure *StepFailure `json:"failure,omitempty"`
	// Function: its linked code runs as a function, and not in a container of its own. Message says what starts it.
	Function bool `json:"function,omitempty"`

	ports []LabAppPort
}

// OpenApp is an app of the local environment that can be opened in the browser of this computer: the port to open, and
// the others that its image names.
type OpenApp struct {
	NodeID string       `json:"nodeId"`
	URL    string       `json:"url"`
	Others []LabAppPort `json:"others,omitempty"`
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
	// Open are the apps of that environment that can be opened.
	Open []OpenApp `json:"open,omitempty"`
	// NotBuilt are the services of the design that are not part of the local environment, and NotBuiltWhy the reason for each.
	NotBuilt    []string          `json:"notBuilt,omitempty"`
	NotBuiltWhy map[string]string `json:"notBuiltWhy,omitempty"`

	// envNodes are the boxes of the environment that exists, for when a later build ends without one.
	envNodes map[string]NodeState
	// tearingDown is set between tearing_down and torn_down: what fails there is not the build.
	tearingDown bool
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
		notBuilt     []string
		notBuiltWhy  map[string]string
		failuresByID = map[string]failRef{} // node|address -> where that failure lives, so AI text can attach
	)
	reset := func(g int) {
		keepEnv, keepNodes := t.HasEnvironment, t.envNodes
		*t = *newTimeline()
		t.HasEnvironment, t.envNodes, t.NotBuilt, t.NotBuiltWhy = keepEnv, keepNodes, notBuilt, notBuiltWhy
		t.Generation, gen = g, g
		failuresByID = map[string]failRef{}
	}
	checked := func(t *Timeline) { // the design of this attempt passed its checks
		if !checkPassed.IsZero() {
			cs := &t.Steps[stepIndex("check_design")]
			cs.Status, cs.StartedAt = StepDone, ptr(nonZero(checkStarted, checkPassed))
			finish(cs, StepDone, checkPassed)
		}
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

	retiring := false
	for _, ev := range events {
		switch {
		case ev.Check != nil:
			switch ev.Check.Status {
			case "running":
				checkStarted = ev.At
			case "passed":
				checkPassed, notBuilt, notBuiltWhy = ev.At, ev.Check.NotBuilt, ev.Check.NotBuiltWhy
			case "failed":
				// A design the static gate refused: its own attempt, ended at once.
				reset(gen)
				t.Status = RunFailed
				t.StartedAt, t.FinishedAt = ptr(nonZero(checkStarted, ev.At)), ptr(ev.At)
				st := idx("check_design")
				st.Status, st.StartedAt = StepFailed, ptr(nonZero(checkStarted, ev.At))
				finish(st, StepFailed, ev.At)
				problems := ev.Check.Problems
				if len(problems) == 0 { // stored before the problems had their services
					for _, v := range ev.Check.Violations {
						problems = append(problems, oldProblem(v))
					}
				}
				for _, p := range problems {
					st.Failures = append(st.Failures, StepFailure{NodeID: p.NodeID, Code: "static_check_failed", Explanation: sentence(p.Text), Next: NextDesign})
				}
				if len(problems) == 0 {
					st.Failures = append(st.Failures, failureOf(&LabEventError{Code: "static_check_failed"}))
				}
				if t.HasEnvironment {
					t.Notices = append(t.Notices, stillRunning)
				}
				t.NotBuilt, notBuilt, t.NotBuiltWhy, notBuiltWhy = nil, nil, nil, nil
				pendingGen = -1
				t.PendingChanges = false
			}
		case ev.Lab != nil:
			e := ev.Lab
			// The environment before this one is being removed. That says nothing about this one.
			if e.Generation > 0 && e.Generation < gen && (e.Phase == "tearing_down" || retiring) {
				retiring = e.Phase != "torn_down"
				continue
			}
			// A new generation is a new attempt: the timeline starts again for it.
			if e.Generation > 0 && e.Generation != gen && e.Phase != "pending" {
				reset(e.Generation)
				t.Status = RunRunning
				t.StartedAt = ptr(ev.At)
				checked(t)
				if e.Generation > pendingGen {
					t.PendingChanges = false
				}
			}
			applyLab(t, e, ev.At, start, line, setNode, failNode, currentStep, failuresByID)
			switch {
			case e.Phase != "pending":
			case t.HasEnvironment || t.Status == RunRunning || t.Status == RunCancelling:
				t.PendingChanges, pendingGen = true, e.Generation
			default:
				// Nothing is there and nothing is being built: this is the start of a build, although the
				// runner still waits a moment for more changes.
				reset(max(gen, 0))
				t.Status, t.StartedAt = RunRunning, ptr(ev.At)
				checked(t)
			}
		case ev.AI != nil:
			attachAI(t, ev.AI, failuresByID)
		case ev.Stop != nil:
			lost := ev.Stop.Lost && (t.HasEnvironment || t.Status == RunRunning || t.Status == RunCancelling)
			*t = *newTimeline()
			gen, pendingGen, checkStarted, checkPassed, notBuilt, notBuiltWhy = -1, -1, time.Time{}, time.Time{}, nil, nil
			failuresByID = map[string]failRef{}
			t.Status, t.FinishedAt = RunStopped, ptr(ev.At)
			if lost {
				t.Notices = append(t.Notices, "Preflight was restarted, so the local environment is gone. Press Build locally to build it again.")
			}
			if ev.Stop.Error != "" {
				t.Notices = append(t.Notices, "Preflight could not confirm that everything was removed. "+sentence(strings.TrimPrefix(ev.Stop.Error, "server: ")))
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
			if i := stepIndex(e.Step); i >= 0 && t.Steps[i].Status == StepWaiting {
				t.Steps[i].Status = StepSkipped
				line(e.Step, at, "", e.Message, "info")
				return // and it is said once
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
				setNode(e.NodeID, "building", "Being created")
			} else {
				setNode(e.NodeID, "ready", "Created")
				text := e.Message
				if e.NodeID != "" {
					text = "Created" // the service has a name; what Preflight adds next to it has only an address
				}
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
	case "notice":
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
			if n := t.Nodes[e.NodeID]; n.State == "ready" {
				n.ports, n.Function = e.Ports, e.Service == functionType
				t.Nodes[e.NodeID] = n
			}
		}
		line(stepOf(e, "connect_apps"), at, e.NodeID, e.Message, "ok")
	case "app_failed":
		if t.Status == RunCancelling {
			return // cut off, not failed
		}
		f := failureOf(errorOf(e))
		f.NodeID, f.Address, f.LogTail = e.NodeID, e.Resource, e.LogTail
		st := &t.Steps[stepIndex(stepOf(e, "build_apps"))]
		st.Failures = append(st.Failures, f)
		failNode(f)
		finish(st, StepFailed, at)
		t.Status = RunFailed
	case "tearing_down":
		t.tearingDown = true
	case "torn_down":
		t.tearingDown = false
	case "failed":
		if t.tearingDown {
			// The container is removed with everything in it. Only on a server of somebody's own can
			// something stay behind.
			if e.Error != nil && (e.Error.Kind == "server" || strings.Contains(e.Error.Detail, "may still be on the Floci server")) {
				t.Notices = append(t.Notices, "Cleaning up did not finish. Some of the resources may still be on your Floci server.")
			}
			return
		}
		if t.Status == RunCancelling {
			return
		}
		// The lab's own failure: it belongs to the step that was running.
		st := currentStep()
		fs := failuresFromLab(e)
		for i := range fs {
			key := fs[i].NodeID + "|" + fs[i].Address
			st.Failures = append(st.Failures, fs[i])
			failures[key] = failRef{step: stepIndex(st.ID), idx: len(st.Failures) - 1}
			failNode(fs[i])
		}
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
				n.State, n.Message = "ready", "Created"
				t.Nodes[id] = n
			}
		}
		t.envNodes = maps.Clone(t.Nodes)
	case "kept_previous":
		t.Notices = append(t.Notices, stillRunning)
		t.HasEnvironment = true
	case "replacing":
		t.Notices = append(t.Notices, "Your Floci server holds one environment at a time, so the previous one was removed first.")
		t.HasEnvironment, t.envNodes = false, nil
	case "swapping":
	case "lost": // nobody asked for it: Docker was closed, or the container was removed
		t.HasEnvironment, t.envNodes = false, nil
		t.Notices = slices.DeleteFunc(t.Notices, func(n string) bool { return n == stillRunning })
		switch t.Status {
		case RunRunning, RunCancelling:
			return // the build under way says what comes of it
		case RunReady:
			g := t.Generation
			*t = *newTimeline()
			t.Generation, t.Status, t.FinishedAt = g, RunStopped, ptr(at)
		}
		t.Notices = append(t.Notices, environmentGone)
	case "cancelling":
		t.Status = RunCancelling
	case "cancelled":
		t.PendingChanges = false
		if t.Status != RunRunning && t.Status != RunCancelling {
			return // only the rebuild that was waiting; what there is stays as it is
		}
		t.Status, t.FinishedAt = RunCancelled, ptr(at)
		// What was cut off did not fail. Streams from before the runner said "cancelling" first have it as a failure.
		for i := range t.Steps {
			if t.Steps[i].Status == StepFailed {
				t.Steps[i].Status, t.Steps[i].Failures = StepSkipped, nil
			}
		}
		if t.HasEnvironment {
			t.Notices = append(t.Notices, stillRunning)
		}
	}
}

// oldProblem reads a stored violation, "placement: [RULE] service: why".
func oldProblem(v string) CheckProblem {
	if m := oldViolation.FindStringSubmatch(v); m != nil {
		return CheckProblem{NodeID: m[1], Text: m[2]}
	}
	return CheckProblem{Text: v}
}

var oldViolation = regexp.MustCompile(`^(?:placement|network controls|app link): \[[A-Z0-9-]+\] (\S+): (.+)$`)

const (
	stillRunning    = "Your previous environment is still running."
	environmentGone = "The local environment is gone, because Docker was stopped or its container was removed. Press Build locally to build it again."
)

// errorOf is an event's error. One that came without a code is Preflight's own.
func errorOf(e *LabEvent) *LabEventError {
	if e.Error != nil {
		return e.Error
	}
	return &LabEventError{Code: "internal", Detail: e.Message}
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

// failuresFromLab turns a lab failed event into one failure per box error or service, or one for the event.
func failuresFromLab(e *LabEvent) []StepFailure {
	if len(e.BoxErrors) > 0 {
		var out []StepFailure
		for _, b := range e.BoxErrors {
			f := boxFailure(b.NodeID, b.Address, b.Explanation, b.Raw)
			f.AIPending = applyerr.NeedsAI(b)
			out = append(out, f)
		}
		return out
	}
	if len(e.Missing) > 0 {
		return missingFailures(e.Missing)
	}
	f := failureOf(errorOf(e))
	f.NodeID, f.Address = e.NodeID, e.Resource
	return []StepFailure{f}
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
	if t.HasEnvironment {
		for _, id := range slices.Sorted(maps.Keys(t.envNodes)) {
			if ports := onThisComputer(t.envNodes[id].ports); len(ports) > 0 {
				t.Open = append(t.Open, OpenApp{NodeID: id, URL: ports[0].URL, Others: ports[1:]})
			}
		}
	}
	// What a build that ended without an environment had created is gone. The boxes show what is there:
	// the environment before it, and what failed.
	if t.Status == RunFailed || t.Status == RunCancelled {
		nodes := map[string]NodeState{}
		if t.HasEnvironment {
			maps.Copy(nodes, t.envNodes)
		}
		for id, n := range t.Nodes {
			if n.State == "failed" && t.Status == RunFailed {
				nodes[id] = n
			}
		}
		t.Nodes = nodes
	}
	// In every other state a waiting step stays waiting.
	for i := range t.Steps {
		sort.SliceStable(t.Steps[i].Detail, func(a, b int) bool { return t.Steps[i].Detail[a].At.Before(t.Steps[i].Detail[b].At) })
	}
}

// onThisComputer keeps the addresses a browser on this computer may be sent to. The runner gives no others.
func onThisComputer(ports []LabAppPort) []LabAppPort {
	var out []LabAppPort
	for _, p := range ports {
		if u, err := url.Parse(p.URL); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.User == nil && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost") {
			out = append(out, p)
		}
	}
	return out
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
