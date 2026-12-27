package server_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"preflight/applyerr"
	"preflight/core"
	"preflight/server"
)

var t0 = time.Date(2026, 10, 14, 10, 0, 0, 0, time.UTC)

// stream builds a run stream with ticking timestamps.
type stream struct {
	evs []server.RunEvent
	now time.Time
}

func newStream() *stream { return &stream{now: t0} }

func (s *stream) tick(ms int) time.Time {
	s.now = s.now.Add(time.Duration(ms) * time.Millisecond)
	return s.now
}

func (s *stream) lab(ms int, e server.LabEvent) {
	at := s.tick(ms)
	e.At = at
	e.Seq = len(s.evs) + 1
	s.evs = append(s.evs, server.RunEvent{Seq: len(s.evs) + 1, At: at, Source: "p3", Lab: &e})
}

func (s *stream) check(ms int, status string, violations ...string) {
	at := s.tick(ms)
	s.evs = append(s.evs, server.RunEvent{Seq: len(s.evs) + 1, At: at, Source: "p1", Check: &server.CheckEvent{Status: status, Violations: violations}})
}

func (s *stream) ai(ms int, ev server.AIEvent) {
	at := s.tick(ms)
	s.evs = append(s.evs, server.RunEvent{Seq: len(s.evs) + 1, At: at, Source: "p2", AI: &ev})
}

// a successful three-resource run for generation g
func (s *stream) goodRun(g int) {
	s.check(0, "running")
	s.check(50, "passed")
	s.lab(10, server.LabEvent{Generation: g, Phase: "preflight", Step: "prepare_infra", StepStatus: "running", Message: "Writing the generated bundle"})
	s.lab(900, server.LabEvent{Generation: g, Phase: "preflight", Step: "start_aws", StepStatus: "running", Message: "Starting Floci"})
	s.lab(4000, server.LabEvent{Generation: g, Phase: "applying", Step: "create_resources", StepStatus: "running", Message: "Applying the bundle to Floci"})
	for i, n := range []string{"a", "b", "c"} {
		s.lab(5, server.LabEvent{Generation: g, Phase: "planned", Step: "create_resources", NodeID: "n-" + n, Resource: "aws_x." + n, Total: i + 1, Message: "Will create"})
	}
	for i, n := range []string{"a", "b", "c"} {
		s.lab(100, server.LabEvent{Generation: g, Phase: "applying", Step: "", NodeID: "n-" + n, Resource: "aws_x." + n, Message: "Creating aws_x." + n, Total: 3, Done: i})
		s.lab(1000, server.LabEvent{Generation: g, Phase: "applying", NodeID: "n-" + n, Resource: "aws_x." + n, Message: "Created aws_x." + n, Total: 3, Done: i + 1, ElapsedMs: 1000})
	}
	s.lab(10, server.LabEvent{Generation: g, Phase: "applied", Step: "create_resources", StepStatus: "done", Message: "Applied"})
	s.lab(5, server.LabEvent{Generation: g, Phase: "app_building", Step: "build_apps", StepStatus: "skipped", Message: "No app is linked"})
	s.lab(5, server.LabEvent{Generation: g, Phase: "app_building", Step: "connect_apps", StepStatus: "skipped", Message: "No app to connect"})
	s.lab(20, server.LabEvent{Generation: g, Phase: "ready", Message: "Environment ready"})
}

func step(t server.Timeline, id string) server.TimelineStep {
	for _, s := range t.Steps {
		if s.ID == id {
			return s
		}
	}
	panic("no step " + id)
}

func TestTimeline_AFinishedRun_EveryStepHasItsStatusAndRealDurations(t *testing.T) {
	s := newStream()
	s.goodRun(1)
	tl := server.ProjectTimeline(s.evs, nil)

	if tl.Status != server.RunReady || !tl.HasEnvironment || tl.Generation != 1 || tl.PendingChanges {
		t.Fatalf("run = %+v", tl)
	}
	want := map[string]string{"check_design": "done", "prepare_infra": "done", "start_aws": "done", "create_resources": "done",
		"build_apps": "skipped", "connect_apps": "skipped", "analyse": "skipped", "ready": "done"}
	for id, st := range want {
		if got := step(tl, id).Status; got != st {
			t.Errorf("step %s = %s, want %s", id, got, st)
		}
	}
	// Durations are differences between real event times, never estimates.
	if d := step(tl, "prepare_infra").DurationMs; d == nil || *d != 900 {
		t.Errorf("prepare_infra duration = %v, want 900ms (from the next step's start)", d)
	}
	if d := step(tl, "start_aws").DurationMs; d == nil || *d != 4000 {
		t.Errorf("start_aws duration = %v, want 4000ms", d)
	}
	if p := step(tl, "create_resources").Progress; p == nil || p.Done != 3 || p.Total != 3 {
		t.Errorf("progress = %+v, want 3 of 3", p)
	}
	if step(tl, "check_design").StartedAt == nil || step(tl, "check_design").DurationMs == nil || *step(tl, "check_design").DurationMs != 50 {
		t.Errorf("check step = %+v; want its real 50ms", step(tl, "check_design"))
	}
	for _, id := range []string{"a", "b", "c"} {
		if n := tl.Nodes["n-"+id]; n.State != "ready" {
			t.Errorf("box n-%s = %+v, want ready", id, n)
		}
	}
	// Per-resource lines are in the step's detail, with the service each is about and the time it took.
	var lines []string
	for _, l := range step(tl, "create_resources").Detail {
		lines = append(lines, l.NodeID+": "+l.Text)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "n-b: Created (1.0s)") {
		t.Errorf("detail = %v; want per-resource lines with their times", lines)
	}
}

func TestTimeline_MidRun_ShowsProgressAndBoxStatesAsTheyHappen(t *testing.T) {
	s := newStream()
	s.check(0, "running")
	s.check(10, "passed")
	s.lab(10, server.LabEvent{Generation: 1, Phase: "preflight", Step: "prepare_infra", StepStatus: "running", Message: "Writing"})
	s.lab(10, server.LabEvent{Generation: 1, Phase: "applying", Step: "create_resources", StepStatus: "running", Message: "Applying"})
	for i, n := range []string{"a", "b", "c"} {
		s.lab(1, server.LabEvent{Generation: 1, Phase: "planned", NodeID: "n-" + n, Resource: "aws_x." + n, Total: i + 1})
	}
	s.lab(1, server.LabEvent{Generation: 1, Phase: "applying", NodeID: "n-a", Resource: "aws_x.a", Message: "Creating aws_x.a", Total: 3, Done: 0})
	s.lab(500, server.LabEvent{Generation: 1, Phase: "applying", NodeID: "n-a", Resource: "aws_x.a", Message: "Created aws_x.a", Total: 3, Done: 1, ElapsedMs: 500})
	s.lab(1, server.LabEvent{Generation: 1, Phase: "applying", NodeID: "n-b", Resource: "aws_x.b", Message: "Creating aws_x.b", Total: 3, Done: 1})

	tl := server.ProjectTimeline(s.evs, nil)
	if tl.Status != server.RunRunning || tl.HasEnvironment {
		t.Fatalf("status %s env %v", tl.Status, tl.HasEnvironment)
	}
	cr := step(tl, "create_resources")
	if cr.Status != "running" || cr.Progress == nil || cr.Progress.Done != 1 || cr.Progress.Total != 3 || cr.DurationMs != nil || cr.FinishedAt != nil {
		t.Errorf("create_resources = %+v; want running, 1 of 3, no duration yet", cr)
	}
	for _, id := range []string{"build_apps", "connect_apps", "analyse", "ready"} {
		if step(tl, id).Status != "waiting" {
			t.Errorf("step %s = %s while the run is still creating resources; want waiting, never done", id, step(tl, id).Status)
		}
	}
	if tl.Nodes["n-a"].State != "ready" || tl.Nodes["n-b"].State != "building" || tl.Nodes["n-c"].State != "waiting" {
		t.Errorf("boxes = %+v; want ready, building, waiting (grey)", tl.Nodes)
	}
}

func TestTimeline_AFailure_HasItsSentence_AIIsSeparateAndAttachesLater_RawAlwaysThere(t *testing.T) {
	s := newStream()
	s.check(0, "passed")
	s.lab(10, server.LabEvent{Generation: 1, Phase: "applying", Step: "create_resources", StepStatus: "running", Message: "Applying"})
	s.lab(10, server.LabEvent{Generation: 1, Phase: "planned", NodeID: "n-sn", Resource: "aws_subnet.sn", Total: 1})
	s.lab(10, server.LabEvent{Generation: 1, Phase: "planned", NodeID: "n-nat", Resource: "aws_nat_gateway.nat", Total: 2})
	s.lab(10, server.LabEvent{Generation: 1, Phase: "failed", Message: "Apply failed",
		Error: &server.LabEventError{Code: "apply_failed", Detail: "x"},
		BoxErrors: []applyerr.BoxError{
			{NodeID: "n-sn", Address: "aws_subnet.sn", Class: applyerr.ClassCIDROverlap, Explanation: "This network range overlaps another range. Give it its own.", Raw: "InvalidSubnet.Conflict: overlap"},
			{NodeID: "n-nat", Address: "aws_nat_gateway.nat", Class: applyerr.ClassUnknown, Raw: "InvalidAllocationID.NotFound: the allocation ID does not exist"},
		}})
	tl := server.ProjectTimeline(s.evs, nil)
	cr := step(tl, "create_resources")
	if tl.Status != server.RunFailed || cr.Status != "failed" || len(cr.Failures) != 2 {
		t.Fatalf("status %s step %s failures %d", tl.Status, cr.Status, len(cr.Failures))
	}
	known, unknown := cr.Failures[0], cr.Failures[1]
	if known.Explanation != "This network range overlaps another range." || known.Fix != "Give it its own." || known.AIPending || known.AI != nil || known.Raw == "" {
		t.Errorf("known failure = %+v; want the built-in text, no AI, and the raw error", known)
	}
	general := unknown.Explanation
	if general == "" || unknown.Fix == "" || !unknown.AIPending || unknown.Raw != "InvalidAllocationID.NotFound: the allocation ID does not exist" {
		t.Errorf("unknown failure = %+v; want a general sentence, AI pending, raw kept", unknown)
	}
	if n := tl.Nodes["n-sn"]; n.State != "failed" || n.Failure == nil || n.Failure.NodeID != "n-sn" {
		t.Errorf("box n-sn = %+v; want failed with its failure pinned", n)
	}

	// The AI explanation arrives later, labelled and separate; it never replaces the built-in or raw text.
	s.ai(2000, server.AIEvent{NodeID: "n-nat", Address: "aws_nat_gateway.nat", Explanation: &server.AIExplanation{
		ErrorID: "aws_nat_gateway.nat", WhatWentWrong: "The Elastic IP does not exist.", LikelyCause: "allocation_id points at nothing.", SuggestedFix: "Create an Elastic IP.",
		Label: "AI-written explanation — a suggestion, not applied", Provenance: core.NewProvenance(core.KindLLMReasoned, "reason/x")}})
	tl = server.ProjectTimeline(s.evs, nil)
	unknown = step(tl, "create_resources").Failures[1]
	if unknown.AI == nil || unknown.AIPending || !strings.Contains(unknown.AI.Label, "AI-written") || unknown.AI.Applied {
		t.Errorf("after the AI event: %+v", unknown)
	}
	if unknown.Raw == "" || unknown.Explanation != general {
		t.Errorf("the AI text changed the raw or built-in text: %+v", unknown)
	}
	if n := tl.Nodes["n-nat"]; n.Failure == nil || n.Failure.AI == nil {
		t.Errorf("the box's failure lacks the AI text: %+v", n)
	}
	if step(tl, "create_resources").Failures[0].AI != nil {
		t.Error("the AI text attached to the wrong failure")
	}

	// An AI event with no explanation (the worker was down, or the reply was rejected) ends the wait.
	s2 := newStream()
	s2.lab(1, server.LabEvent{Generation: 1, Phase: "applying", Step: "create_resources", StepStatus: "running", Message: "x"})
	s2.lab(1, server.LabEvent{Generation: 1, Phase: "failed", Message: "f", BoxErrors: []applyerr.BoxError{{NodeID: "n", Address: "a.b", Class: applyerr.ClassUnknown, Raw: "boom"}}})
	s2.ai(1, server.AIEvent{NodeID: "n", Address: "a.b"})
	f := step(server.ProjectTimeline(s2.evs, nil), "create_resources").Failures[0]
	if f.AIPending || f.AI != nil || f.Raw != "boom" {
		t.Errorf("no-AI outcome = %+v; want not pending, no AI, raw intact", f)
	}
}

func TestTimeline_PendingChangesAreShownThenClearedByTheNextBuild(t *testing.T) {
	s := newStream()
	s.goodRun(1)
	s.lab(100, server.LabEvent{Generation: 1, Phase: "pending", Message: "Changes pending"})
	tl := server.ProjectTimeline(s.evs, nil)
	if !tl.PendingChanges || tl.Status != server.RunReady || tl.Generation != 1 {
		t.Errorf("after an edit: %+v; want the finished run still shown, with changes pending", tl)
	}
	s.check(10, "running")
	s.check(10, "passed")
	s.lab(10, server.LabEvent{Generation: 2, Phase: "preflight", Step: "prepare_infra", StepStatus: "running", Message: "Writing"})
	tl = server.ProjectTimeline(s.evs, nil)
	if tl.PendingChanges || tl.Generation != 2 || tl.Status != server.RunRunning {
		t.Errorf("after the rebuild started: %+v", tl)
	}
	if step(tl, "create_resources").Status != "waiting" || len(tl.Nodes) != 0 {
		t.Error("the new build still shows the old build's steps or boxes")
	}
	if !tl.HasEnvironment {
		t.Error("the previous environment is still there while the new one builds; that must be shown")
	}
	// An edit made during a build is also shown.
	s.lab(10, server.LabEvent{Generation: 2, Phase: "pending", Message: "Changes pending"})
	if tl = server.ProjectTimeline(s.evs, nil); !tl.PendingChanges || tl.Status != server.RunRunning {
		t.Errorf("edit during a build: %+v", tl)
	}
}

func TestTimeline_TheStaticGate_FailsTheCheckStepAndBuildsNothing(t *testing.T) {
	s := newStream()
	s.check(0, "running")
	s.check(5, "failed", "invalid placement: a subnet sits outside its VPC", "invalid route")
	tl := server.ProjectTimeline(s.evs, nil)
	ck := step(tl, "check_design")
	if tl.Status != server.RunFailed || ck.Status != "failed" || len(ck.Failures) != 2 || len(tl.Notices) != 0 {
		t.Fatalf("run %s notices %v check %+v; want one failure for each reason, and nothing about an environment that never was", tl.Status, tl.Notices, ck)
	}
	if f := ck.Failures[0]; f.Explanation != "Invalid placement: a subnet sits outside its VPC." || f.Next != server.NextDesign || f.Raw != "" {
		t.Errorf("failure = %+v; want the reason itself, once", f)
	}
	for _, id := range []string{"prepare_infra", "start_aws", "create_resources", "ready"} {
		if step(tl, id).Status != "waiting" {
			t.Errorf("step %s = %s after a refused design; want waiting", id, step(tl, id).Status)
		}
	}
	// A stored check that only has the lines of before still names its service.
	old := newStream()
	old.check(0, "failed", "placement: [SUBNET-VPC] aws_subnet.a: the range 10.1.0.0/24 lies outside aws_vpc.main")
	if f := step(server.ProjectTimeline(old.evs, nil), "check_design").Failures[0]; f.NodeID != "aws_subnet.a" || f.Explanation != "The range 10.1.0.0/24 lies outside aws_vpc.main." {
		t.Errorf("an old violation = %+v", f)
	}
	// Fixing the design replaces the failure.
	s.check(10, "running")
	s.check(10, "passed")
	s.lab(10, server.LabEvent{Generation: 1, Phase: "preflight", Step: "prepare_infra", StepStatus: "running", Message: "x"})
	tl = server.ProjectTimeline(s.evs, nil)
	if tl.Status != server.RunRunning || step(tl, "check_design").Status != "done" {
		t.Errorf("after the fix: %s %s", tl.Status, step(tl, "check_design").Status)
	}
}

func TestTimeline_Cancel_And_KeptPrevious(t *testing.T) {
	s := newStream()
	s.goodRun(1)
	s.check(10, "passed")
	s.lab(10, server.LabEvent{Generation: 2, Phase: "preflight", Step: "prepare_infra", StepStatus: "running", Message: "x"})
	s.lab(10, server.LabEvent{Generation: 2, Phase: "cancelling", Message: "Stopping"})
	if tl := server.ProjectTimeline(s.evs, nil); tl.Status != server.RunCancelling {
		t.Errorf("status = %s", tl.Status)
	}
	s.lab(10, server.LabEvent{Generation: 2, Phase: "cancelled", Message: "done"})
	tl := server.ProjectTimeline(s.evs, nil)
	if tl.Status != server.RunCancelled || tl.PendingChanges || !tl.HasEnvironment {
		t.Errorf("cancelled run = %+v; want cancelled, nothing pending, the previous environment still there", tl)
	}
	if step(tl, "prepare_infra").Status == "running" || step(tl, "prepare_infra").Status == "done" {
		t.Errorf("an interrupted step is %s; it neither finished nor failed", step(tl, "prepare_infra").Status)
	}

	// A failed rebuild after a good run says the previous environment is kept.
	s3 := newStream()
	s3.goodRun(1)
	s3.check(10, "passed")
	s3.lab(10, server.LabEvent{Generation: 2, Phase: "applying", Step: "create_resources", StepStatus: "running", Message: "x"})
	s3.lab(10, server.LabEvent{Generation: 2, Phase: "failed", Message: "Apply failed", Error: &server.LabEventError{Code: "apply_failed", Detail: "d"}})
	s3.lab(10, server.LabEvent{Generation: 2, Phase: "kept_previous", Message: "kept"})
	tl = server.ProjectTimeline(s3.evs, nil)
	if tl.Status != server.RunFailed || !tl.HasEnvironment || len(tl.Notices) == 0 || !strings.Contains(tl.Notices[len(tl.Notices)-1], "previous environment is still running") {
		t.Errorf("failed rebuild = %+v", tl)
	}
}

func TestTimeline_AnAppBuildFailure_IsPinnedToItsBoxWithTheLog(t *testing.T) {
	s := newStream()
	s.check(0, "passed")
	s.lab(10, server.LabEvent{Generation: 1, Phase: "applied", Step: "create_resources", StepStatus: "done", Message: "ok"})
	s.lab(10, server.LabEvent{Generation: 1, Phase: "app_building", Step: "build_apps", StepStatus: "running", NodeID: "n-app", Message: "Building the image for API"})
	s.lab(10, server.LabEvent{Generation: 1, Phase: "app_log", Step: "build_apps", NodeID: "n-app", Message: "#5 ERROR: not found"})
	s.lab(10, server.LabEvent{Generation: 1, Phase: "app_failed", Step: "build_apps", NodeID: "n-app", Message: "API: build failed",
		Error: &server.LabEventError{Code: "build_failed", Resource: "n-app", Detail: "docker build did not succeed"}, LogTail: []string{"#5 ERROR: not found"}})
	tl := server.ProjectTimeline(s.evs, nil)
	b := step(tl, "build_apps")
	if b.Status != "failed" || len(b.Failures) != 1 || b.Failures[0].Code != "build_failed" || len(b.Failures[0].LogTail) != 1 || b.Failures[0].Explanation == "" {
		t.Fatalf("build step = %+v", b)
	}
	if n := tl.Nodes["n-app"]; n.State != "failed" || n.Failure == nil || n.Failure.LogTail[0] != "#5 ERROR: not found" {
		t.Errorf("the box = %+v; want failed with the log on it", n)
	}
	if step(tl, "connect_apps").Status != "waiting" {
		t.Error("connecting was shown as done after a build failure")
	}
}

// Estimates exist only when earlier runs really finished that step; they are the median.
func TestTimeline_EstimatesComeOnlyFromRealPastRuns(t *testing.T) {
	s := newStream()
	s.goodRun(1)
	tl := server.ProjectTimeline(s.evs, nil)
	for _, st := range tl.Steps {
		if st.EstimateMs != nil {
			t.Errorf("step %s has an estimate with no history", st.ID)
		}
	}
	d := server.StepDurations(tl)
	if d["start_aws"] != 4000 || d["prepare_infra"] != 900 {
		t.Fatalf("durations = %v", d)
	}
	if _, ok := d["ready"]; ok {
		t.Error("the ready step has a duration to learn from")
	}

	hist := server.StepHistory{"start_aws": {1000, 9000, 3000}, "create_resources": {5000}}
	s2 := newStream()
	s2.goodRun(2)
	tl2 := server.ProjectTimeline(s2.evs, hist)
	if e := step(tl2, "start_aws").EstimateMs; e == nil || *e != 3000 {
		t.Errorf("start_aws estimate = %v, want the median 3000", e)
	}
	if e := step(tl2, "create_resources").EstimateMs; e == nil || *e != 5000 {
		t.Errorf("create_resources estimate = %v", e)
	}
	if step(tl2, "build_apps").EstimateMs != nil {
		t.Error("a step with no history got an estimate")
	}
	// A failed or cancelled run teaches nothing.
	s3 := newStream()
	s3.goodRun(1)
	s3.lab(1, server.LabEvent{Generation: 2, Phase: "preflight", Step: "prepare_infra", StepStatus: "running", Message: "x"})
	s3.lab(1, server.LabEvent{Generation: 2, Phase: "failed", Message: "f", Error: &server.LabEventError{Code: "internal", Detail: "d"}})
	if len(server.StepDurations(server.ProjectTimeline(s3.evs, nil))) != 0 {
		t.Error("a failed run produced durations to estimate from")
	}
}

func TestTimeline_NothingHappenedYet_IsIdleAndAllWaiting_AndIsDeterministic(t *testing.T) {
	tl := server.ProjectTimeline(nil, nil)
	if tl.Status != server.RunIdle || len(tl.Steps) != 8 || tl.HasEnvironment {
		t.Fatalf("empty = %+v", tl)
	}
	for _, st := range tl.Steps {
		if st.Status != "waiting" || st.StartedAt != nil || st.Detail == nil {
			t.Errorf("empty step %+v", st)
		}
	}
	labels := []string{"Checking your design", "Preparing infrastructure", "Starting local AWS", "Creating resources", "Building your app", "Connecting app to infrastructure", "Analyzing code and infrastructure", "Ready to test"}
	for i, l := range labels {
		if tl.Steps[i].Label != l {
			t.Errorf("step %d label = %q, want %q", i, tl.Steps[i].Label, l)
		}
	}
	s := newStream()
	s.goodRun(1)
	a, _ := json.Marshal(server.ProjectTimeline(s.evs, server.StepHistory{"start_aws": {1, 2, 3}}))
	for i := 0; i < 20; i++ {
		b, _ := json.Marshal(server.ProjectTimeline(s.evs, server.StepHistory{"start_aws": {1, 2, 3}}))
		if string(a) != string(b) {
			t.Fatal("the projection varies between runs")
		}
	}
	_ = fmt.Sprint
}

func TestTimeline_AStopMarkerEndsTheEnvironment_AndLaterEventsStartFresh(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ev := func(i int, lab *server.LabEvent) server.RunEvent {
		return server.RunEvent{Seq: i, At: at.Add(time.Duration(i) * time.Second), Source: "p3", Lab: lab}
	}
	events := []server.RunEvent{
		ev(1, &server.LabEvent{Generation: 1, Phase: "applying", NodeID: "a", Message: "x"}),
		ev(2, &server.LabEvent{Generation: 1, Phase: "ready", Message: "r"}),
		{Seq: 3, At: at.Add(3 * time.Second), Source: "p1", Stop: &server.StopEvent{}},
	}
	tl := server.ProjectTimeline(events, nil)
	// The status says that it was stopped; a notice would say it again.
	if tl.Status != server.RunStopped || tl.HasEnvironment || len(tl.Nodes) != 0 || len(tl.Notices) != 0 {
		t.Fatalf("after stop: %+v", tl)
	}
	events = append(events, ev(4, &server.LabEvent{Generation: 1, Phase: "applying", Step: "create_resources", StepStatus: "running", NodeID: "b", Message: "y"}))
	tl = server.ProjectTimeline(events, nil)
	if tl.Status != server.RunRunning || tl.Nodes["a"].State != "" {
		t.Errorf("a new environment after a stop must not inherit the old one: %+v", tl)
	}
	events[2].Stop = &server.StopEvent{Lost: true}
	if tl = server.ProjectTimeline(events[1:3], nil); len(tl.Notices) != 1 || !strings.Contains(tl.Notices[0], "is gone") {
		t.Errorf("an environment that was lost: %v", tl.Notices)
	}
	if tl = server.ProjectTimeline(events[2:3], nil); len(tl.Notices) != 0 {
		t.Errorf("there was no environment to lose: %v", tl.Notices)
	}
	events[2].Stop = &server.StopEvent{Error: "docker said no"}
	if tl = server.ProjectTimeline(events[:3], nil); len(tl.Notices) != 1 || !strings.Contains(tl.Notices[0], "Docker said no") {
		t.Errorf("a failed cleanup must be said, not hidden: %v", tl.Notices)
	}
}

// A part the local AWS cannot create yet is named, and does not turn the build into a failure. It never shows as running.
func TestTimeline_APartThatIsLeftOutIsNamedAndTheBuildIsReady(t *testing.T) {
	s := newStream()
	s.check(0, "passed")
	s.lab(10, server.LabEvent{Generation: 1, Phase: "applying", Step: "create_resources", StepStatus: "running", Message: "Applying the bundle to Floci"})
	for _, n := range []string{"db", "front", "queue"} {
		s.lab(5, server.LabEvent{Generation: 1, Phase: "planned", Step: "create_resources", NodeID: n, Resource: "aws_x." + n, Total: 3, Message: "Will create"})
	}
	for _, n := range []string{"front", "queue"} {
		s.lab(5, server.LabEvent{Generation: 1, Phase: "applying", NodeID: n, Resource: "aws_x." + n, Message: "Created aws_x." + n, Total: 3, Done: 1})
	}
	const db, front = "Orders is not in the local environment. The local AWS did not create it.", "Front is in the local environment without its listener. The local AWS did not create it."
	s.lab(5, server.LabEvent{Generation: 1, Phase: "left_out", NodeID: "db", Resource: "aws_x.db", Message: db, Error: &server.LabEventError{Code: "left_out", Detail: "InvalidAction"}})
	s.lab(5, server.LabEvent{Generation: 1, Phase: "left_out", NodeID: "front", Resource: "aws_x.front", Message: front, Error: &server.LabEventError{Code: "partly"}})
	s.lab(5, server.LabEvent{Generation: 1, Phase: "notice", Message: "Nothing starts Worker in the local environment."})
	s.lab(5, server.LabEvent{Generation: 1, Phase: "applied", Step: "create_resources", StepStatus: "done", Message: "Applied"})
	s.lab(5, server.LabEvent{Generation: 1, Phase: "ready", Message: "Environment ready"})

	tl := server.ProjectTimeline(s.evs, nil)
	if tl.Status != server.RunReady || !tl.HasEnvironment {
		t.Fatalf("status = %s", tl.Status)
	}
	if n := tl.Nodes["db"]; n.State != server.NodeLeftOut || n.Message != db {
		t.Errorf("the database shows as %+v", n)
	}
	if n := tl.Nodes["front"]; n.State != server.NodePartly || n.Message != front {
		t.Errorf("the load balancer shows as %+v", n)
	}
	if n := tl.Nodes["queue"]; n.State != "ready" {
		t.Errorf("the queue shows as %+v", n)
	}
	if len(tl.Notices) != 2 || tl.Notices[0] != "Nothing starts Worker in the local environment." || !strings.Contains(tl.Notices[1], "does not mean that something is wrong with your design") { // each part says its own sentence, once
		t.Errorf("notices = %q", tl.Notices)
	}
	for _, st := range tl.Steps {
		if len(st.Failures) != 0 || st.Status == server.StepFailed {
			t.Errorf("step %s has a failure: %+v", st.ID, st)
		}
		if st.ID == "create_resources" && !strings.Contains(fmt.Sprint(st.Detail), "InvalidAction") {
			t.Errorf("the answer of the local AWS is not in the details: %+v", st.Detail)
		}
	}
}

// ---- the environment explains itself ----

func TestTimeline_MissingInputs_OneFailureForEachService_VariablesOnlyInTheDetails(t *testing.T) {
	s := newStream()
	s.check(0, "passed")
	s.lab(10, server.LabEvent{Generation: 1, Phase: "preflight", Step: "prepare_infra", StepStatus: "running", Message: "x"})
	s.lab(10, server.LabEvent{Generation: 1, Phase: "failed", NodeID: "role", Message: "The local build needs values Preflight cannot supply",
		Error: &server.LabEventError{Code: "inputs_missing", Detail: "No local value for required input(s): a, b"},
		Missing: []server.LabMissingInput{
			{Variable: "aws_iam_role_r_assume_role_policy", Address: "aws_iam_role.r", NodeID: "role", Argument: "assume_role_policy"},
			{Variable: "aws_security_group_web_vpc_id", Address: "aws_security_group.web", NodeID: "web", Argument: "vpc_id"},
			{Variable: "aws_security_group_web_who_knows", Address: "aws_security_group.web", NodeID: "web", Argument: "who_knows"},
		}})
	tl := server.ProjectTimeline(s.evs, nil)
	fs := step(tl, "prepare_infra").Failures
	if len(fs) != 2 || fs[0].NodeID != "role" || fs[1].NodeID != "web" {
		t.Fatalf("failures = %+v; want one for the role and one for the group", fs)
	}
	if want := "Preflight could not tell which VPC it belongs to. It needs a value that the design does not have."; fs[1].Explanation != want {
		t.Errorf("explanation = %q, want %q", fs[1].Explanation, want)
	}
	for _, f := range fs {
		if strings.Contains(f.Explanation+f.Fix, "_") || f.Fix == "" || f.Next != server.NextDesign {
			t.Errorf("failure = %+v; want plain words and what to do", f)
		}
	}
	if fs[1].Raw != "aws_security_group_web_vpc_id\naws_security_group_web_who_knows" {
		t.Errorf("details = %q", fs[1].Raw)
	}
	if tl.Nodes["web"].State != "failed" || tl.Nodes["role"].State != "failed" {
		t.Errorf("boxes = %+v", tl.Nodes)
	}
}

// Every code the runner can report, with what a person reads. Nothing here is a word of the tools.
func TestTimeline_EveryCodeHasASentenceAndWhatToDo(t *testing.T) {
	codes := []string{"static_check_failed", "guard_refused", "floci_unavailable", "init_failed", "tofu_missing", "tofu_broken", "inputs_missing", "apply_failed",
		"destroy_failed", "internal", "image_download_failed", "disk_full", "docker_disk_full", "docker_unclear", "docker_missing", "docker_stopped", "docker_refused", "docker_no_answer", "server_silent",
		"invalid_link", "source_missing", "token_missing", "clone_failed", "path_escape", "dockerfile_missing", "docker_unavailable", "build_failed", "start_failed", "function_failed", "a_code_of_tomorrow"}
	for _, code := range codes {
		for _, kind := range []string{"", "managed", "server", "identity", "endpoint", "credentials", "bundle"} {
			s := newStream()
			s.lab(1, server.LabEvent{Generation: 1, Phase: "preflight", Step: "start_aws", StepStatus: "running", Message: "x"})
			s.lab(1, server.LabEvent{Generation: 1, Phase: "failed", Message: "m", Error: &server.LabEventError{Code: code, Kind: kind, Detail: "our own line", Output: "the tool's text"}})
			f := step(server.ProjectTimeline(s.evs, nil), "start_aws").Failures[0]
			if f.Explanation == "" || f.Fix == "" || f.Next == "" || f.Raw != "the tool's text" {
				t.Errorf("%s %s = %+v; want a sentence, what to do, what helps next, and the tool's own text as the details", code, kind, f)
			}
			for _, word := range []string{"_", "STS", "stderr", "exit status", "runner's", "raw", "resource"} {
				if strings.Contains(f.Explanation+f.Fix, word) {
					t.Errorf("%s: %q %q has %q in it", code, f.Explanation, f.Fix, word)
				}
			}
		}
	}
}

// What a tool did not say is not invented, and Preflight's own line is not shown as the tool's text when it only repeats the sentence.
func TestTimeline_DetailsAreTheToolsText_OrNothing(t *testing.T) {
	app := func(code, detail string) server.StepFailure {
		s := newStream()
		s.lab(1, server.LabEvent{Generation: 1, Phase: "app_building", Step: "build_apps", StepStatus: "running", NodeID: "app", Message: "x"})
		s.lab(1, server.LabEvent{Generation: 1, Phase: "app_failed", Step: "build_apps", NodeID: "app", Message: "API: build failed", Error: &server.LabEventError{Code: code, Detail: detail}})
		st := step(server.ProjectTimeline(s.evs, nil), "build_apps")
		for _, l := range st.Detail {
			if l.Kind == "error" {
				t.Errorf("%s: the line %q says the failure a second time", code, l.Text)
			}
		}
		return st.Failures[0]
	}
	if f := app("source_missing", "the folder does not exist: /home/me/app"); f.Explanation != "The folder does not exist: /home/me/app." || f.Raw != "" {
		t.Errorf("source_missing = %+v; want the folder in the sentence, and no details", f)
	}
	if f := app("build_failed", "docker build did not succeed; the build log is on the box"); f.Raw != "" || f.Explanation != "Docker could not build the app." {
		t.Errorf("build_failed = %+v", f)
	}
}

func TestTimeline_AFailureWhileCleaningUpIsNotASecondFailure(t *testing.T) {
	run := func(kind string) server.Timeline {
		s := newStream()
		s.lab(1, server.LabEvent{Generation: 1, Phase: "applying", Step: "create_resources", StepStatus: "running", Message: "x"})
		s.lab(1, server.LabEvent{Generation: 1, Phase: "failed", Message: "Apply failed", Error: &server.LabEventError{Code: "apply_failed", Detail: "d"}})
		s.lab(1, server.LabEvent{Generation: 1, Phase: "tearing_down", Message: "x"})
		s.lab(1, server.LabEvent{Generation: 1, Phase: "failed", Message: "destroy", Error: &server.LabEventError{Code: "destroy_failed", Kind: kind, Detail: "d"}})
		s.lab(1, server.LabEvent{Generation: 1, Phase: "torn_down", Message: "x"})
		return server.ProjectTimeline(s.evs, nil)
	}
	if tl := run("managed"); len(step(tl, "create_resources").Failures) != 1 || len(tl.Notices) != 0 {
		t.Errorf("our own container is gone with everything in it: %+v", tl)
	}
	if tl := run("server"); len(step(tl, "create_resources").Failures) != 1 || len(tl.Notices) != 1 || !strings.Contains(tl.Notices[0], "may still be on your Floci server") {
		t.Errorf("on a shared server something can stay: %+v", tl.Notices)
	}
}

// The environment before this one is removed around the time the new one is ready. That says nothing about
// the new one: its steps, their times and its boxes stay.
func TestTimeline_RetiringThePreviousEnvironmentIsNotANewAttempt(t *testing.T) {
	retire := func(s *stream) {
		s.lab(1, server.LabEvent{Generation: 1, Phase: "tearing_down", Message: "x"})
		s.lab(1, server.LabEvent{Generation: 1, Phase: "failed", Message: "destroy", Error: &server.LabEventError{Code: "destroy_failed", Kind: "managed", Detail: "d"}})
		s.lab(1, server.LabEvent{Generation: 1, Phase: "torn_down", Message: "x"})
	}
	plain, after, before := newStream(), newStream(), newStream()
	for _, s := range []*stream{plain, after, before} {
		s.goodRun(1)
		s.goodRun(2)
	}
	retire(after)
	last := before.evs[len(before.evs)-1] // streams stored earlier have the removal before "ready"
	before.evs = before.evs[:len(before.evs)-1]
	retire(before)
	before.evs = append(before.evs, last)
	want := server.ProjectTimeline(plain.evs, nil)
	for name, s := range map[string]*stream{"after ready": after, "before ready": before} {
		if got := server.ProjectTimeline(s.evs, nil); !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, want)
		}
	}
}

func TestTimeline_BoxesShowOnlyWhatIsThere(t *testing.T) {
	failed := func(s *stream, gen int) {
		s.check(1, "passed")
		s.lab(1, server.LabEvent{Generation: gen, Phase: "applying", Step: "create_resources", StepStatus: "running", Message: "x"})
		s.lab(1, server.LabEvent{Generation: gen, Phase: "applying", NodeID: "n-a", Resource: "aws_x.a", Message: "Created aws_x.a", Total: 2, Done: 1})
		s.lab(1, server.LabEvent{Generation: gen, Phase: "failed", Message: "Apply failed", BoxErrors: []applyerr.BoxError{{NodeID: "n-b", Address: "aws_x.b", Class: applyerr.ClassUnknown, Raw: "boom"}}})
	}
	s := newStream()
	failed(s, 1)
	if tl := server.ProjectTimeline(s.evs, nil); len(tl.Nodes) != 1 || tl.Nodes["n-b"].State != "failed" {
		t.Errorf("boxes = %+v; what was created went with the environment", tl.Nodes)
	}
	s = newStream()
	s.goodRun(1)
	failed(s, 2)
	s.lab(1, server.LabEvent{Generation: 2, Phase: "kept_previous", Message: "kept"})
	if tl := server.ProjectTimeline(s.evs, nil); tl.Nodes["n-a"].State != "ready" || tl.Nodes["n-c"].State != "ready" || tl.Nodes["n-b"].State != "failed" {
		t.Errorf("boxes = %+v; want the environment that still runs, and what failed", tl.Nodes)
	}
}

func TestTimeline_ACancelledBuildHasNoFailure(t *testing.T) {
	for name, phases := range map[string][]string{"now": {"cancelling", "failed", "tearing_down", "torn_down", "cancelled"}, "before": {"failed", "cancelling", "tearing_down", "torn_down", "cancelled"}} {
		s := newStream()
		s.lab(1, server.LabEvent{Generation: 1, Phase: "applying", Step: "create_resources", StepStatus: "running", Message: "x"})
		for _, p := range phases {
			e := server.LabEvent{Generation: 1, Phase: p, Message: p}
			if p == "failed" {
				e.Error = &server.LabEventError{Code: "apply_failed", Detail: "signal: killed"}
			}
			s.lab(1, e)
		}
		tl := server.ProjectTimeline(s.evs, nil)
		if st := step(tl, "create_resources"); tl.Status != server.RunCancelled || st.Status != "skipped" || len(st.Failures) != 0 || len(tl.Notices) != 0 {
			t.Errorf("%s: status %s, step %+v, notices %v; a step that was cut off did not fail", name, tl.Status, st, tl.Notices)
		}
	}
	// Cancelling a rebuild that was only waiting leaves what there is.
	s := newStream()
	s.goodRun(1)
	s.lab(1, server.LabEvent{Generation: 1, Phase: "pending", Message: "p"})
	s.lab(1, server.LabEvent{Generation: 1, Phase: "cancelled", Message: "Pending rebuild cancelled"})
	if tl := server.ProjectTimeline(s.evs, nil); tl.Status != server.RunReady || tl.PendingChanges {
		t.Errorf("after cancelling a waiting rebuild: %s pending %v; want the environment as it was", tl.Status, tl.PendingChanges)
	}
}

// The runner waits a moment before it builds. The first build shows as running from the start.
func TestTimeline_AFirstBuildRunsFromTheMomentItIsAccepted(t *testing.T) {
	s := newStream()
	s.evs = append(s.evs, server.RunEvent{Seq: 1, At: s.tick(1), Source: "p1", Check: &server.CheckEvent{Status: "passed", NotBuilt: []string{"db"}, NotBuiltWhy: map[string]string{"db": "it stands in no subnet"}}})
	s.lab(1, server.LabEvent{Phase: "pending", Message: "p"})
	tl := server.ProjectTimeline(s.evs, nil)
	if tl.Status != server.RunRunning || tl.PendingChanges || step(tl, "check_design").Status != "done" || len(tl.NotBuilt) != 1 || tl.NotBuiltWhy["db"] == "" {
		t.Errorf("timeline = %+v; want running, the check done, and what is left out", tl)
	}
	s.lab(1, server.LabEvent{Phase: "cancelled", Message: "c"})
	if tl = server.ProjectTimeline(s.evs, nil); tl.Status != server.RunCancelled {
		t.Errorf("status = %s; it can be cancelled in that moment as well", tl.Status)
	}
}

// Docker was closed while the environment was there. It is not shown as running any more, and the panel says why.
func TestTimeline_AnEnvironmentThatIsGoneIsNotShownAsRunning(t *testing.T) {
	const gone = "The local environment is gone, because Docker was stopped or its container was removed. Press Build locally to build it again."
	s := newStream()
	s.goodRun(1)
	s.lab(1, server.LabEvent{Generation: 1, Phase: "lost", Message: "x"})
	got := server.ProjectTimeline(s.evs, nil)
	if got.Status != server.RunStopped || got.HasEnvironment || len(got.Nodes) != 0 || !reflect.DeepEqual(got.Notices, []string{gone}) {
		t.Errorf("status %s, environment %v, boxes %v, notices %q", got.Status, got.HasEnvironment, got.Nodes, got.Notices)
	}
	s.goodRun(2)
	if got = server.ProjectTimeline(s.evs, nil); got.Status != server.RunReady || !got.HasEnvironment || len(got.Notices) != 0 {
		t.Errorf("the next build: status %s, environment %v, notices %q", got.Status, got.HasEnvironment, got.Notices)
	}

	// The build that failed keeps its failure, and does not go on to say that the one before it still runs.
	s = newStream()
	s.goodRun(1)
	s.lab(1, server.LabEvent{Generation: 2, Phase: "preflight", Step: "start_aws", StepStatus: "running", Message: "x"})
	s.lab(1, server.LabEvent{Generation: 2, Phase: "failed", Message: "x", Error: &server.LabEventError{Code: "docker_stopped", Detail: "x"}})
	s.lab(1, server.LabEvent{Generation: 2, Phase: "kept_previous", Message: "x"})
	s.lab(1, server.LabEvent{Generation: 2, Phase: "lost", Message: "x"})
	got = server.ProjectTimeline(s.evs, nil)
	if got.Status != server.RunFailed || got.HasEnvironment || !reflect.DeepEqual(got.Notices, []string{gone}) || len(step(got, "start_aws").Failures) != 1 {
		t.Errorf("status %s, environment %v, notices %q, step %+v", got.Status, got.HasEnvironment, got.Notices, step(got, "start_aws"))
	}
}

// Docker keeps its images in a disk of its own, so a full one is not a full computer.
func TestTimeline_ADockerWithoutSpaceIsNotAComputerWithoutSpace(t *testing.T) {
	s := newStream()
	s.lab(1, server.LabEvent{Generation: 1, Phase: "preflight", Step: "start_aws", StepStatus: "running", Message: "x"})
	s.lab(1, server.LabEvent{Generation: 1, Phase: "failed", Message: "x", Error: &server.LabEventError{Code: "docker_disk_full", Detail: "x", Output: "no space left on device"}})
	f := step(server.ProjectTimeline(s.evs, nil), "start_aws").Failures
	if len(f) != 1 || f[0].Explanation != "Docker has no disk space left." || f[0].Link == nil || strings.Contains(f[0].Explanation+f[0].Fix, "omputer") {
		t.Errorf("failures %+v", f)
	}
}

// The apps that can be opened are those of the environment that is there: not those of a build under way or one that failed,
// and nothing but an address on this computer.
func TestTimeline_AppsThatCanBeOpened(t *testing.T) {
	s := newStream()
	run := func(g int, node string, ports ...server.LabAppPort) {
		s.lab(1, server.LabEvent{Generation: g, Phase: "app_running", Step: "connect_apps", StepStatus: "running", NodeID: node, Message: node + " is running", Ports: ports})
	}
	open := func() string { return asJSON(t, server.ProjectTimeline(s.evs, nil).Open) }
	run(1, "web", server.LabAppPort{Port: 8080, URL: "http://127.0.0.1:55001"}, server.LabAppPort{Port: 9090, URL: "http://127.0.0.1:55002"})
	run(1, "admin", server.LabAppPort{Port: 443, URL: "https://localhost:55003"})
	run(1, "worker")
	run(1, "odd", server.LabAppPort{Port: 1, URL: "http://10.0.0.5:1"}, server.LabAppPort{Port: 2, URL: "javascript:alert(1)"}, server.LabAppPort{Port: 3, URL: "http://x@127.0.0.1:3"}, server.LabAppPort{Port: 4, URL: "http://127.0.0.1.evil.example:4"})
	if got := open(); got != "null" {
		t.Errorf("before the environment is ready: %s", got)
	}
	s.lab(1, server.LabEvent{Generation: 1, Phase: "ready", Message: "x"})
	first := `[{"nodeId":"admin","url":"https://localhost:55003"},{"nodeId":"web","url":"http://127.0.0.1:55001","others":[{"port":9090,"url":"http://127.0.0.1:55002"}]}]`
	if got := open(); got != first {
		t.Errorf("open = %s\nwant   %s", got, first)
	}
	run(2, "web", server.LabAppPort{Port: 8080, URL: "http://127.0.0.1:55009"})
	if got := open(); got != first {
		t.Errorf("while the next one is built: %s", got)
	}
	s.lab(1, server.LabEvent{Generation: 2, Phase: "failed", Message: "x", Error: &server.LabEventError{Code: "internal", Detail: "x"}})
	s.lab(1, server.LabEvent{Generation: 2, Phase: "kept_previous", Message: "x"})
	if got := open(); got != first {
		t.Errorf("after one that failed: %s", got)
	}
	run(3, "web", server.LabAppPort{Port: 8080, URL: "http://127.0.0.1:55010"})
	s.lab(1, server.LabEvent{Generation: 3, Phase: "ready", Message: "x"})
	if got := open(); got != `[{"nodeId":"web","url":"http://127.0.0.1:55010"}]` {
		t.Errorf("after the next one: %s", got)
	}
	s.lab(1, server.LabEvent{Generation: 3, Phase: "lost", Message: "x"})
	if got := open(); got != "null" {
		t.Errorf("after it is gone: %s", got)
	}
}

// Linked code that runs as a function is marked, so that its box says so, and one that could not be set up fails on its box.
func TestTimeline_LinkedCodeThatRunsAsAFunction(t *testing.T) {
	const says = "Writer runs as a function and is started by Jobs."
	s := newStream()
	s.lab(1, server.LabEvent{Generation: 1, Phase: "app_starting", Step: "connect_apps", StepStatus: "running", NodeID: "writer", Message: "Setting up Writer as a function"})
	s.lab(1, server.LabEvent{Generation: 1, Phase: "app_running", Step: "connect_apps", NodeID: "api", Message: "API is running"})
	failed := *s
	s.lab(1, server.LabEvent{Generation: 1, Phase: "app_running", Step: "connect_apps", NodeID: "writer", Service: "aws_lambda_function", Message: says})
	s.lab(1, server.LabEvent{Generation: 1, Phase: "ready", Message: "ready"})
	tl := server.ProjectTimeline(s.evs, nil)
	if w, api := tl.Nodes["writer"], tl.Nodes["api"]; w.State != "ready" || !w.Function || w.Message != says || api.State != "ready" || api.Function {
		t.Errorf("boxes = %+v %+v", w, api)
	}

	failed.lab(1, server.LabEvent{Generation: 1, Phase: "app_failed", Step: "connect_apps", NodeID: "writer", Message: "The function did not get its code",
		Error: &server.LabEventError{Code: "function_failed", Resource: "writer", Detail: "The function did not get its code: the local AWS answered 500: the disk is full"}})
	tl = server.ProjectTimeline(failed.evs, nil)
	f := step(tl, "connect_apps").Failures
	if tl.Status != "failed" || len(f) != 1 || f[0].NodeID != "writer" || f[0].Explanation != "The app was built, but your Floci server could not set it up as a function." || !strings.Contains(f[0].Raw, "the disk is full") {
		t.Errorf("status %s, failures %+v", tl.Status, f)
	}
}
