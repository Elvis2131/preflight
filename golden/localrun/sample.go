// Package localrun holds a fixed, hand-written local-run section for the report golden fixtures
// (PC-176). It is test data shaped like what the lab stores for the local-orders-api design: one
// build, a live checkout journey, three AI hypotheses (one confirmed by a fault, one rejected by a
// load test, one never tested), a fault test, a load test, what could not be tested, and the
// privacy record. Nothing here is computed; it exists so the report's local-run rendering is
// byte-compared in CI.
package localrun

import "preflight/core"

func i64(n int64) *int64 { return &n }

// Sample returns the section.
func Sample() core.ReportLocalRun {
	hyp := func(id, node, pattern, title, status, check, evidence, evidenceID string, start, end int) core.ReportLocalHypothesis {
		h := core.ReportLocalHypothesis{ID: id, NodeID: node, Pattern: pattern, Title: title, Status: status, CheckKind: check,
			Evidence: evidence, EvidenceRecordID: evidenceID, SentRunID: "run-0001",
			Provenance: core.NewProvenance(core.KindLLMReasoned, "reason/provider:code-analysis:"+pattern).WithReason("reasoned from the code sent in run run-0001")}
		h.Citations = append(h.Citations, struct {
			Path      string `json:"path"`
			StartLine int    `json:"start_line"`
			EndLine   int    `json:"end_line"`
		}{"app.py", start, end})
		return h
	}
	return core.ReportLocalRun{
		Available: true,
		Build: &core.ReportLocalBuild{
			RecordID: "events@14", Status: "ready", BoxesReady: 3, BoxesFailed: 0,
			Steps: []core.ReportLocalStep{
				{ID: "check_design", Label: "Checking your design", Status: "done", DurationMs: i64(12)},
				{ID: "start_aws", Label: "Starting local AWS", Status: "done", DurationMs: i64(8200)},
				{ID: "create_resources", Label: "Creating resources", Status: "done", DurationMs: i64(3100)},
				{ID: "build_apps", Label: "Building your app", Status: "done", DurationMs: i64(6400)},
			},
			Notices: []string{},
		},
		Journeys: []core.ReportLocalJourney{{
			RecordID: "jr1", JourneyID: "checkout", Name: "Checkout", Mismatches: 0,
			Hops: []core.ReportLocalHop{
				{From: "internet", To: "aws_route53_record.orders", StaticAnswer: "not_assessable", LiveStatus: "cant_test_locally",
					LiveReason: "Orders DNS is configured locally but nothing runs behind it (api_only), so there is no traffic to follow into it.", Verdict: "not_compared"},
				{From: "aws_lambda_function.api", To: "aws_sqs_queue.orders", StaticAnswer: "not_evaluated", LiveStatus: "passed",
					LiveReason: "Orders queue now holds 1 (was 0) after the request.", LiveMeasuredMs: i64(212), Verdict: "not_compared"},
			},
		}},
		Hypotheses: []core.ReportLocalHypothesis{
			hyp("hyp-1111111111", "aws_lambda_function.api", "no_timeout", "The call to AWS may have no timeout", "confirmed", "fault:slow_dependency",
				"Injected: every response from the local AWS delayed by 8000 ms. The app waited at least as long as the delay.", "ft1", 48, 48),
			hyp("hyp-2222222222", "aws_lambda_function.api", "oversized_pool", "The connection pool may be oversized", "not_confirmed", "load_test:concurrency",
				"You said the database allows 10 connections; the app stayed within it (8).", "ld1", 17, 17),
			hyp("hyp-3333333333", "aws_lambda_function.api", "n_plus_one", "A query may run once per order", "not_yet_confirmed", "load_test:ramp", "", "", 90, 94),
		},
		Faults: []core.ReportLocalFault{{
			RecordID: "ft1", NodeID: "aws_lambda_function.api", Injected: "every response from the local AWS delayed by 8000 ms",
			Outcome: "confirmed", Evidence: "The app waited 16100 ms against 8000 ms injected (measured on your machine).", HypothesisID: "hyp-1111111111",
		}},
		LoadTests: []core.ReportLocalLoad{{
			RecordID: "ld1", NodeID: "aws_lambda_function.api", Shape: "ramp", Concurrency: 40, Seconds: 20, Status: "done",
			Requests: 19495, ErrorRate: 0, MedianMs: 6.74, PeakUsers: 39, PeakConns: 8, ClaimTiming: true, NoClaimWhy: []string{},
			Verdict: "not_confirmed", Evidence: "You said the database allows 10 connections; the app stayed within it (8).", HypothesisID: "hyp-2222222222", CostsAccepted: false,
		}},
		NotTested: []core.ReportLocalNotTested{
			{What: "Orders DNS (aws_route53_record)", Reason: "Configured locally but nothing runs behind it (api_only); the sandbox can test it."},
			{What: "Availability zone loss", Reason: "Not reproducible locally: one machine has no zones. Use the sandbox."},
			{What: "Region loss", Reason: "Not reproducible locally: one machine has no regions. Use the sandbox."},
		},
		Privacy: core.ReportLocalPrivacy{
			CodeAnalysisEnabled: true, Provider: "nvidia", Destination: "https://integrate.api.nvidia.com/v1",
			SentRuns: []core.ReportLocalSentRun{{RunID: "run-0001", NodeID: "aws_lambda_function.api", Snippets: 3, Locations: []string{"app.py:40-60", "app.py:10-30", "app.py:85-100"}}},
			Pointer:  "The exact snippets that were sent are in the sent-code log under Analyze; this report names them by location only.",
		},
		Records: []core.ReportLocalRecordRef{
			{ID: "events@14", Kind: "build"}, {ID: "jr1", Kind: "journey"}, {ID: "ft1", Kind: "fault"}, {ID: "ld1", Kind: "load"},
			{ID: "run-0001", Kind: "sent_run"},
		},
	}
}
