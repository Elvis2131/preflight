package server

// The report's local run section (PC-176), assembled from what the lab stored. PROJECTION ONLY:
// nothing here computes a verdict, a number or an explanation. Each item carries the ID of the
// record it came from; the AI's hypotheses are all listed (untested ones too), with the evidence
// record that decided them; what the local lab cannot exercise is listed with its reason.

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"preflight/core"
	awsprovider "preflight/providers/aws"
)

const localDesignKey = "localdesign:"

func staticAnswer(s StaticHop) string {
	switch {
	case !s.Evaluated:
		return "not_evaluated"
	case s.NotAssessable:
		return "not_assessable"
	case s.Allowed:
		return "flows"
	}
	return "blocked"
}

func describeFault(f LocalFault) string {
	switch f.Kind {
	case "cut":
		return "the connection to the local AWS refused"
	case "latency":
		return fmt.Sprintf("every response from the local AWS delayed by %d ms", f.LatencyMs)
	case "jitter":
		return fmt.Sprintf("every response from the local AWS delayed by %d ms, give or take %d ms", f.LatencyMs, f.JitterMs)
	case "drop":
		return fmt.Sprintf("%d%% of connections to the local AWS reset", f.DropPercent)
	case "bandwidth":
		return fmt.Sprintf("throughput to the local AWS capped at %d KB/s", f.RateKBps)
	case "slow_then_dead":
		return fmt.Sprintf("responses delayed by %d ms, then the connection cut after %d ms", f.LatencyMs, f.DeadAfterMs)
	}
	return f.Kind
}

// ranAsFunctions are the nodes whose linked code ran as a function and not in a container, as the newest build has it.
func ranAsFunctions(events []RunEvent) map[string]bool {
	out := map[string]bool{}
	for _, e := range events {
		if e.Lab == nil {
			continue
		}
		if e.Lab.Step == "connect_apps" && (e.Lab.StepStatus == "running" || e.Lab.StepStatus == "skipped") {
			clear(out) // a later build is at its apps
		}
		if e.Lab.Phase == "app_running" && e.Lab.NodeID != "" {
			out[e.Lab.NodeID] = e.Lab.Service == functionType
		}
	}
	return out
}

// BuildLocalRunSection assembles the section for a session. The second result is false when the
// session never ran anything locally: the section is then omitted rather than shown empty.
func (s *Store) BuildLocalRunSection(sessionID string) (core.ReportLocalRun, bool) {
	sec := core.ReportLocalRun{Available: true}
	var records []core.ReportLocalRecordRef
	any := false

	// Build.
	events, err := s.ListRunEvents(sessionID)
	for len(events) > 0 && events[len(events)-1].Stop != nil && events[len(events)-1].Stop.Lost {
		events = events[:len(events)-1] // that the runner was restarted later takes nothing away from what was built
	}
	if err == nil && len(events) > 0 {
		tl := ProjectTimeline(events, nil)
		if tl.Status != RunIdle {
			any = true
			id := fmt.Sprintf("events@%d", events[len(events)-1].Seq)
			b := &core.ReportLocalBuild{RecordID: id, Status: tl.Status, Notices: tl.Notices}
			for _, st := range tl.Steps {
				b.Steps = append(b.Steps, core.ReportLocalStep{ID: st.ID, Label: st.Label, Status: st.Status, DurationMs: st.DurationMs})
				for _, f := range st.Failures {
					rf := core.ReportLocalFailure{NodeID: f.NodeID, Address: f.Address, Code: f.Code, Explanation: f.Explanation, Fix: f.Fix, Raw: f.Raw}
					if f.AI != nil {
						rf.AIExplanation = strings.TrimSpace(f.AI.WhatWentWrong + " " + f.AI.LikelyCause + " " + f.AI.SuggestedFix)
						rf.AILabel = f.AI.Label
					}
					b.Failures = append(b.Failures, rf)
				}
			}
			for _, n := range tl.Nodes {
				switch n.State {
				case "ready":
					b.BoxesReady++
				case "failed":
					b.BoxesFailed++
				}
			}
			sec.Build = b
			records = append(records, core.ReportLocalRecordRef{ID: id, Kind: "build"})
		}
	}

	// Journeys.
	for _, r := range s.LocalRecords(sessionID, "journey") {
		var j LiveJourney
		if json.Unmarshal(r.Payload, &j) != nil {
			continue
		}
		any = true
		rj := core.ReportLocalJourney{RecordID: r.ID, JourneyID: j.JourneyID, Name: j.Name, Mismatches: j.Mismatches}
		for _, h := range j.Hops {
			status := h.Live.Status
			if h.Live.NotReached { // the runner says failed, but nothing was tried: only the part that is the cause failed
				status = "cant_test_locally"
			}
			rj.Hops = append(rj.Hops, core.ReportLocalHop{From: h.From, To: h.To, StaticAnswer: staticAnswer(h.Static), LiveStatus: status,
				LiveReason: h.Live.Reason, LiveMeasuredMs: h.Live.MeasuredMs, Verdict: h.Verdict})
		}
		sec.Journeys = append(sec.Journeys, rj)
		records = append(records, core.ReportLocalRecordRef{ID: r.ID, Kind: "journey"})
	}

	// Hypotheses: all of them, tested or not.
	ca := s.GetCodeAnalysis(sessionID)
	sentRunSeen := map[string]bool{}
	for _, h := range ca.Hypotheses {
		any = true
		rh := core.ReportLocalHypothesis{ID: h.ID, NodeID: h.NodeID, Pattern: string(h.Pattern), Title: h.Title, Status: string(h.Status),
			CheckKind: string(h.CheckKind), SentRunID: h.RunID, Provenance: h.Provenance}
		for _, c := range h.Citations {
			rh.Citations = append(rh.Citations, struct {
				Path      string `json:"path"`
				StartLine int    `json:"start_line"`
				EndLine   int    `json:"end_line"`
			}{c.Path, c.StartLine, c.EndLine})
		}
		if h.Result != nil {
			rh.Evidence, rh.EvidenceRecordID = h.Result.Detail, h.Result.RecordID
		}
		sec.Hypotheses = append(sec.Hypotheses, rh)
		sentRunSeen[h.RunID] = true
	}

	// Faults and load tests.
	for _, r := range s.LocalRecords(sessionID, "fault") {
		var p struct {
			Result       LocalFaultResult `json:"result"`
			HypothesisID string           `json:"hypothesisId"`
		}
		if json.Unmarshal(r.Payload, &p) != nil {
			continue
		}
		any = true
		sec.Faults = append(sec.Faults, core.ReportLocalFault{RecordID: r.ID, NodeID: p.Result.NodeID, Injected: describeFault(p.Result.Fault),
			Outcome: p.Result.Outcome, Evidence: p.Result.Evidence, HypothesisID: p.HypothesisID})
		records = append(records, core.ReportLocalRecordRef{ID: r.ID, Kind: "fault"})
	}
	accepted := map[string]bool{}
	for _, c := range s.ListAcceptedCosts(sessionID) {
		accepted[c.RunID] = true
	}
	for _, r := range s.LocalRecords(sessionID, "load") {
		var p struct {
			Result struct {
				RunID  string `json:"runId"`
				NodeID string `json:"nodeId"`
				Status string `json:"status"`
				Plan   struct {
					Shape       string `json:"shape"`
					Concurrency int    `json:"concurrency"`
					Seconds     int    `json:"seconds"`
				} `json:"plan"`
				Totals struct {
					Requests  int     `json:"requests"`
					ErrorRate float64 `json:"errorRate"`
					MedianMs  float64 `json:"medianMs"`
					PeakVUs   int     `json:"peakVus"`
					PeakConns int     `json:"peakConnections"`
				} `json:"totals"`
				Check struct {
					ClaimTiming bool     `json:"claimTiming"`
					Reasons     []string `json:"reasons"`
				} `json:"generatorCheck"`
				Verdict *struct {
					Outcome  string `json:"outcome"`
					Evidence string `json:"evidence"`
				} `json:"verdict"`
			} `json:"result"`
			HypothesisID string `json:"hypothesisId"`
		}
		if json.Unmarshal(r.Payload, &p) != nil {
			continue
		}
		any = true
		l := core.ReportLocalLoad{RecordID: r.ID, NodeID: p.Result.NodeID, Shape: p.Result.Plan.Shape, Concurrency: p.Result.Plan.Concurrency,
			Seconds: p.Result.Plan.Seconds, Status: p.Result.Status, Requests: p.Result.Totals.Requests, ErrorRate: p.Result.Totals.ErrorRate,
			MedianMs: p.Result.Totals.MedianMs, PeakUsers: p.Result.Totals.PeakVUs, PeakConns: p.Result.Totals.PeakConns,
			ClaimTiming: p.Result.Check.ClaimTiming, NoClaimWhy: p.Result.Check.Reasons, HypothesisID: p.HypothesisID, CostsAccepted: accepted[p.Result.RunID]}
		if p.Result.Verdict != nil {
			l.Verdict, l.Evidence = p.Result.Verdict.Outcome, p.Result.Verdict.Evidence
		}
		sec.LoadTests = append(sec.LoadTests, l)
		records = append(records, core.ReportLocalRecordRef{ID: r.ID, Kind: "load"})
	}

	// What the local lab could not exercise.
	if raw, ok := s.getSetting(localDesignKey + sessionID); ok {
		var doc core.CanvasDocument
		if json.Unmarshal([]byte(raw), &doc) == nil {
			if reg, err := awsprovider.Load(); err == nil {
				nodes := append([]core.CanvasNode(nil), doc.Nodes...)
				sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
				ran := ranAsFunctions(events)
				for _, n := range nodes {
					m, ok := reg[n.ServiceID]
					if n.ServiceID == "" || !ok || m.LocalCoverage.AllowsLiveVerdict() {
						continue
					}
					label := n.Label
					if label == "" {
						label = n.ID
					}
					why := "Configured locally but nothing runs behind it (api_only), so no traffic can be followed through it; the sandbox can test it."
					switch {
					case ran[n.ID] && n.AppLink != nil: // the newest design may have lost its code in a build that never got to its apps
						why = "Its linked code ran as a function in the local copy. Lambda itself was not tested; the sandbox can test it."
					case m.LocalCoverage == "not_emulated":
						why = "The local lab does not emulate it at all, so nothing about it was tested; the sandbox can."
					case m.LocalCoverage == "":
						why = "Nobody has checked yet what the local lab can do with it, so nothing about it counts as tested; the sandbox can test it."
					}
					sec.NotTested = append(sec.NotTested, core.ReportLocalNotTested{What: fmt.Sprintf("%s (%s)", label, n.ServiceID), Reason: why})
				}
			}
		}
	}
	for _, u := range LocalFaultCatalog().Unsupported {
		sec.NotTested = append(sec.NotTested, core.ReportLocalNotTested{What: u.Name, Reason: u.Reason})
	}

	// Privacy: consent and the sent-code log, by reference. No code is repeated.
	consent, _ := s.GetConsent(sessionID)
	sec.Privacy = core.ReportLocalPrivacy{CodeAnalysisEnabled: consent.Granted, Provider: string(consent.Provider), Destination: consent.Destination,
		Pointer: "The exact snippets that were sent are in the sent-code log under Analyze; this report names them by location only."}
	if runs, err := s.ListRuns(sessionID); err == nil {
		for i := len(runs) - 1; i >= 0; i-- { // oldest first
			r := runs[i]
			sr := core.ReportLocalSentRun{RunID: r.RunID, Snippets: len(r.Snippets), Locations: []string{}}
			for _, sn := range r.Snippets {
				sr.Locations = append(sr.Locations, fmt.Sprintf("%s:%d-%d", sn.Path, sn.StartLine, sn.EndLine))
			}
			if r.Error != nil {
				sr.Refused = r.Error.Code
			}
			sec.Privacy.SentRuns = append(sec.Privacy.SentRuns, sr)
			records = append(records, core.ReportLocalRecordRef{ID: r.RunID, Kind: "sent_run"})
			any = true
		}
	}
	if !any {
		return core.ReportLocalRun{}, false
	}
	sec.Records = records
	return sec, true
}
