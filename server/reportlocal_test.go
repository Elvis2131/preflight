package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"preflight/codeanalysis"
	"preflight/core"
	"preflight/server"
)

const threeHypotheses = `{"hypotheses":[
 {"pattern":"no_timeout","title":"Charge call can hang","explanation":"No timeout is set.","citations":[{"path":"app/client.py","start_line":6,"end_line":6}]},
 {"pattern":"oversized_pool","title":"Pool of 500","explanation":"Could exhaust the database.","citations":[{"path":"app/client.py","start_line":5,"end_line":5}]},
 {"pattern":"n_plus_one","title":"Query per order","explanation":"One query per order.","citations":[{"path":"app/client.py","start_line":4,"end_line":4}]}]}`

// fullLab fakes every runner endpoint the local lab uses, so a whole local session can be stored.
type fullLab struct {
	faults faultRunner
	loads  loadRunner
	cs     codeStack
}

func attachFullLab(t *testing.T, store *server.Store) (*fullLab, string) {
	fl := &fullLab{}
	fl.cs = codeStack{snippets: goodSnippets(), answer: threeHypotheses}
	fl.faults = faultRunner{outcome: "confirmed", prov: rung1Prov()}
	fl.loads = loadRunner{status: "done", prov: rung1Prov(), verdict: map[string]string{"outcome": "not_confirmed", "evidence": "You said the database allows 10 connections; the app stayed within it (8)."},
		costs: map[string]any{"available": true, "cpuMsPerRequest": 5.0, "peakMemMiB": 90.0, "connectionsPerUser": 1.0, "tag": "measured locally"}}
	loadURL := fl.loads.serve(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/design"):
			w.WriteHeader(202)
			json.NewEncoder(w).Encode(map[string]bool{"accepted": true})
		case strings.HasSuffix(r.URL.Path, "/events"):
			json.NewEncoder(w).Encode(map[string]any{"events": []any{}, "next": 0, "gone": true})
		case strings.HasSuffix(r.URL.Path, "/faults"):
			fl.faults.handler(http.NotFoundHandler()).ServeHTTP(w, r)
		case strings.Contains(r.URL.Path, "/loadtests"):
			u := loadURL + r.URL.Path
			req, _ := http.NewRequest(r.Method, u, r.Body)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				http.Error(w, err.Error(), 502)
				return
			}
			defer resp.Body.Close()
			w.WriteHeader(resp.StatusCode)
			var b json.RawMessage
			json.NewDecoder(resp.Body).Decode(&b)
			w.Write(b)
		case strings.HasSuffix(r.URL.Path, "/journeys"):
			json.NewEncoder(w).Encode(map[string]any{"results": []any{map[string]any{"journeyId": "checkout", "requestSent": true, "timingLabel": "measured on your machine",
				"startedAt": time.Now().UTC(), "provenance": rung2Prov(),
				"hops": []server.LiveHop{{From: "internet", To: "aws_route53_record.orders", Status: "cant_test_locally", Reason: "nothing runs behind it"}}}}})
		case r.URL.Path == "/v1/local/code/snippets":
			json.NewEncoder(w).Encode(map[string]any{"apps": []any{map[string]any{"nodeId": "api", "label": "API", "files": 4, "snippets": fl.cs.snippets}}})
		default:
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return fl, srv.URL
}

func rung2Prov() core.Provenance {
	return core.NewFunctionalObservation("validate/journeyrun", core.Rung2Emulated)
}

func TestReport_TheLocalRunSectionIsAProjectionOfWhatWasStored_EveryItemTraces_UntestedHypothesesAreListed(t *testing.T) {
	store := codePrivacyStore(t)
	fl, runnerURL := attachFullLab(t, store)
	// The reason worker (for the code analysis) and the runner (for everything else).
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/code-disclosure":
			json.NewEncoder(w).Encode(disclosureV("d1"))
		case "/v1/complete-code":
			json.NewEncoder(w).Encode(map[string]string{"answer": fl.cs.answer})
		}
	}))
	t.Cleanup(worker.Close)
	store.AttachRunner(runnerURL)
	store.AttachReasonWorker(worker.URL)
	grant(t, store)
	v := assessedDir(t, store, "../golden/templates/local-orders-api")

	// 1. A report before anything ran locally has no local-run section.
	rep, err := server.GetReport(store, "s", v)
	if err != nil || rep.LocalRun != nil {
		t.Fatalf("a session that never ran locally: err=%v localRun=%v", err, rep.LocalRun != nil)
	}

	// 2. A local session: a build, code analysis, a fault test, a load test, a live journey.
	store.AppendRunEvent("s", server.RunEvent{Source: "p3", Lab: &server.LabEvent{Generation: 1, Phase: "applying", Step: "create_resources", StepStatus: "running", Message: "x", NodeID: "aws_sqs_queue.orders", Resource: "aws_sqs_queue.orders", Total: 1, Done: 1}})
	store.AppendRunEvent("s", server.RunEvent{Source: "p3", Lab: &server.LabEvent{Generation: 1, Phase: "ready", Message: "ready"}})
	tpl := template(t, "local-orders-api")
	if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: tpl.Canvas}); err != nil {
		t.Fatal(err)
	}
	// The hypotheses come from a linked app.
	linked := linkedDesign()
	st, err := store.RunCodeAnalysis(context.Background(), "s", linked)
	if err != nil || len(st.Hypotheses) != 3 {
		t.Fatalf("analysis: %v %+v", err, st)
	}
	byPattern := map[string]codeanalysis.Hypothesis{}
	for _, h := range st.Hypotheses {
		byPattern[string(h.Pattern)] = h
	}
	if _, err := store.RunLocalFault(context.Background(), "s", server.LocalFaultRequest{Fault: latency(), Request: orderReq(), HypothesisID: byPattern["no_timeout"].ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.StartLocalLoad(context.Background(), "s", loadReq(byPattern["oversized_pool"].ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetLocalLoad(context.Background(), "s", "lt1"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RunLiveJourneys(context.Background(), "s", server.LiveJourneysRequest{VersionNumber: v, Journeys: []server.LiveJourneyAsk{{ID: "checkout", Request: server.LiveSend{Method: "POST", Path: "/orders", Port: 8080}}}}); err != nil {
		t.Fatal(err)
	}

	rep, err = server.GetReport(store, "s", v)
	if err != nil || rep.LocalRun == nil {
		t.Fatalf("report: %v", err)
	}
	lr := rep.LocalRun
	if err := rep.Validate(); err != nil {
		t.Fatalf("the report does not validate: %v", err)
	}
	if lr.Build == nil || lr.Build.Status != "ready" || len(lr.Journeys) != 1 || len(lr.Faults) != 1 || len(lr.LoadTests) != 1 {
		t.Fatalf("section = build:%v journeys:%d faults:%d loads:%d", lr.Build, len(lr.Journeys), len(lr.Faults), len(lr.LoadTests))
	}
	if missing := lr.UnreferencedLocalRecords(); len(missing) != 0 {
		t.Errorf("items that trace to no stored record: %v", missing)
	}
	// Every hypothesis is listed; the decided ones cite the record that decided them; the untested one cites none.
	status := map[string]core.ReportLocalHypothesis{}
	for _, h := range lr.Hypotheses {
		status[h.Pattern] = h
	}
	if len(lr.Hypotheses) != 3 {
		t.Fatalf("hypotheses listed = %d, want all 3 (an untested one is listed, never dropped)", len(lr.Hypotheses))
	}
	if h := status["no_timeout"]; h.Status != "confirmed" || h.EvidenceRecordID != "ft1" || h.Evidence == "" {
		t.Errorf("no_timeout = %+v", h)
	}
	if h := status["oversized_pool"]; h.Status != "not_confirmed" || h.EvidenceRecordID != "ld1" {
		t.Errorf("oversized_pool = %+v", h)
	}
	if h := status["n_plus_one"]; h.Status != "not_yet_confirmed" || h.EvidenceRecordID != "" || h.Evidence != "" {
		t.Errorf("n_plus_one = %+v; an untested hypothesis must be listed with no evidence", h)
	}
	if lr.Journeys[0].RecordID != "jr1" || lr.Journeys[0].Hops[0].LiveStatus != "cant_test_locally" || lr.Journeys[0].Hops[0].Verdict != "not_compared" {
		t.Errorf("journey = %+v", lr.Journeys[0])
	}
	// What could not be tested: the services the lab only configures, and AZ/region loss.
	var reasons []string
	for _, n := range lr.NotTested {
		reasons = append(reasons, n.What+": "+n.Reason)
	}
	all := strings.Join(reasons, "\n")
	for _, want := range []string{"aws_route53_record", "Availability zone loss", "Region loss", "sandbox"} {
		if !strings.Contains(all, want) {
			t.Errorf("not-tested list lacks %q:\n%s", want, all)
		}
	}
	// Privacy: enabled, and the sent code is named by location only.
	if !lr.Privacy.CodeAnalysisEnabled || len(lr.Privacy.SentRuns) != 1 || lr.Privacy.SentRuns[0].Snippets != 1 {
		t.Errorf("privacy = %+v", lr.Privacy)
	}
	b, _ := json.Marshal(rep)
	if strings.Contains(string(b), "import requests") || strings.Contains(string(b), "ghp_") {
		t.Error("code from the sent-code log leaked into the report")
	}
	// The disclaimer is in every output.
	html, _ := core.RenderReportHTML(rep)
	if !strings.Contains(string(b), "not an AWS performance figure") || !strings.Contains(html, "not an AWS performance figure") {
		t.Error("the local-measurement disclaimer is missing from the JSON or the HTML")
	}
	// It is a projection: rebuilding gives the same section.
	again, _ := server.GetReport(store, "s", v)
	a, _ := json.Marshal(rep.LocalRun)
	c, _ := json.Marshal(again.LocalRun)
	if string(a) != string(c) {
		t.Error("two reports of the same stored results differ")
	}
}

// A step that a stopped test never got to did not fail. The report says so with its reason, as the canvas does.
func TestReport_AStepThatWasNotReachedDidNotFail(t *testing.T) {
	store := codePrivacyStore(t)
	hop := func(status string, notReached bool, reason string) map[string]any {
		return map[string]any{"from": "a", "to": "b", "verdict": "not_compared", "live": server.LiveHop{Status: status, NotReached: notReached, Reason: reason}}
	}
	hops := []any{hop("failed", false, "Producer answered with 500."), hop("failed", true, "The test stopped at Producer."), hop("cant_test_locally", false, "Nothing runs behind it.")}
	if _, err := store.AddLocalRecord("s", "journey", map[string]any{"journeyId": "process", "hops": hops}); err != nil {
		t.Fatal(err)
	}
	sec, ok := store.BuildLocalRunSection("s")
	if !ok || len(sec.Journeys) != 1 {
		t.Fatalf("section: %v %+v", ok, sec.Journeys)
	}
	var got []string
	for _, h := range sec.Journeys[0].Hops {
		got = append(got, h.LiveStatus+": "+h.LiveReason)
	}
	want := []string{"failed: Producer answered with 500.", "cant_test_locally: The test stopped at Producer.", "cant_test_locally: Nothing runs behind it."}
	if !slices.Equal(got, want) {
		t.Errorf("the steps are\n%q, want\n%q", got, want)
	}
}

// A function whose linked code ran is not listed as something that nothing runs behind, and not as tested either. The newest build decides.
func TestReport_LinkedCodeThatRanAsAFunction(t *testing.T) {
	store := codePrivacyStore(t)
	_, runnerURL := attachFullLab(t, store)
	store.AttachRunner(runnerURL)
	const node = "aws_lambda_function.api"
	const ran, none = "Its linked code ran as a function in the local copy. Lambda itself was not tested", "Configured locally but nothing runs behind it"
	submit := func(linked bool) {
		t.Helper()
		canvas := template(t, "local-orders-api").Canvas
		for i := range canvas.Nodes {
			if canvas.Nodes[i].AppLink = nil; linked && canvas.Nodes[i].ID == node {
				canvas.Nodes[i].AppLink = &core.CanvasAppLink{Source: core.CanvasAppSource{Kind: "local", Path: t.TempDir()}, Dockerfile: "Dockerfile"}
			}
		}
		if err := store.SubmitLocal(context.Background(), "s", server.LocalSubmit{Canvas: canvas}); err != nil {
			t.Fatal(err)
		}
	}
	said := func(e server.LabEvent) {
		store.AppendRunEvent("s", server.RunEvent{Source: "p3", Lab: &e})
	}
	connects := func(gen int, status string) {
		said(server.LabEvent{Generation: gen, Phase: "app_starting", Step: "connect_apps", StepStatus: status, Message: "x"})
	}
	runs := func(gen int, service string) {
		said(server.LabEvent{Generation: gen, Phase: "app_running", Step: "connect_apps", NodeID: node, Service: service, Message: "x"})
		said(server.LabEvent{Generation: gen, Phase: "ready", Message: "x"})
	}
	want := func(when, reason string) {
		t.Helper()
		sec, _ := store.BuildLocalRunSection("s")
		for _, n := range sec.NotTested {
			if strings.HasSuffix(n.What, "(aws_lambda_function)") {
				if !strings.HasPrefix(n.Reason, reason) {
					t.Errorf("%s the report says %q, want %q", when, n.Reason, reason)
				}
				return
			}
		}
		t.Errorf("%s the report does not name the function", when)
	}

	submit(true)
	connects(1, "running")
	runs(1, "aws_lambda_function")
	want("after a build in which it ran", ran)
	store.AppendRunEvent("s", server.RunEvent{Source: "p3", Stop: &server.StopEvent{}})
	want("after that was stopped", ran)

	submit(false)
	said(server.LabEvent{Generation: 2, Phase: "failed", Message: "x"})
	want("without its code, after a build that did not get to the apps,", none)
	connects(3, "skipped")
	said(server.LabEvent{Generation: 3, Phase: "ready", Message: "x"})
	want("after a build without its code", none)

	submit(true)
	connects(1, "running") // the runner was started again and counts from 1
	want("after a build in which it did not get to run", none)
	runs(1, "")
	want("after a build in which it ran in a container", none)
}
