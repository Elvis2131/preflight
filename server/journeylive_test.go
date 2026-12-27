package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"preflight/core"
	"preflight/server"
	"preflight/tests/openservices"
)

func sh(from, to string, allowed bool) core.JourneyHopFlow {
	return core.JourneyHopFlow{From: from, To: to, Allowed: allowed, Reason: "r"}
}
func lv(from, to, status string) server.LiveHop {
	return server.LiveHop{From: from, To: to, Status: status, Reason: "live reason"}
}

func TestCompareHops_AgreementMismatchAndWhatIsNeverCompared(t *testing.T) {
	static := []core.JourneyHopFlow{sh("a", "b", true), sh("b", "c", true), sh("c", "d", false), sh("d", "e", true)}
	static = append(static, core.JourneyHopFlow{From: "e", To: "f", Allowed: false, NotAssessable: true})
	live := []server.LiveHop{
		lv("a", "b", "passed"),            // both say it works
		lv("b", "c", "failed"),            // design says it flows, the app could not: mismatch
		lv("c", "d", "passed"),            // design says blocked, it worked: mismatch
		lv("d", "e", "cant_test_locally"), // never compared
		lv("e", "f", "passed"),            // static could not decide: not compared
		lv("f", "g", "passed"),            // static never reached it: not compared
	}
	got := server.CompareHops(static, live)
	want := []string{server.CompareAgree, server.CompareMismatch, server.CompareMismatch, server.CompareNotCompared, server.CompareNotCompared, server.CompareNotCompared}
	for i, w := range want {
		if got[i].Verdict != w {
			t.Errorf("hop %s->%s verdict = %s, want %s", got[i].From, got[i].To, got[i].Verdict, w)
		}
	}
	for _, i := range []int{1, 2} {
		e := got[i].Explanation
		if !strings.Contains(e, "cannot tell which") || got[i].Static.Reason == "" && !got[i].Static.Evaluated {
			t.Errorf("a mismatch must say it cannot tell which side is wrong: %q", e)
		}
	}
	// Both answers are kept side by side, neither replaced by the other.
	if !got[1].Static.Allowed || got[1].Live.Status != "failed" {
		t.Errorf("hop b->c lost one of its answers: %+v", got[1])
	}
}

// runnerForJourneys fakes the runner's journeys endpoint with the hops the test wants.
type runnerForJourneys struct {
	mu   sync.Mutex
	hops []server.LiveHop
	prov core.Provenance
	body map[string]any
}

func (rj *runnerForJourneys) attach(t *testing.T, store *server.Store) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/journeys") {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		rj.mu.Lock()
		rj.body = body
		hops, prov := rj.hops, rj.prov
		rj.mu.Unlock()
		id := body["journeys"].([]any)[0].(map[string]any)["id"]
		json.NewEncoder(w).Encode(map[string]any{"results": []any{map[string]any{
			"journeyId": id, "hops": hops, "requestSent": true, "timingLabel": "measured on your machine",
			"startedAt": time.Now().UTC(), "provenance": prov}}})
	}))
	t.Cleanup(srv.Close)
	store.AttachRunner(srv.URL)
}

func functionalProv() core.Provenance {
	return core.NewProvenance(core.KindObserved, "validate/journeyrun").WithObserved(core.EvidenceTierFunctional, core.Rung2Emulated)
}

func assessedSample(t *testing.T, store *server.Store) int {
	return assessedDir(t, store, "../golden/templates/local-orders-api")
}

func assessedDir(t *testing.T, store *server.Store, dir string, edits ...func(*core.CanvasDocument)) int {
	t.Helper()
	var doc core.CanvasDocument
	raw, err := os.ReadFile(dir + "/canvas.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, edit := range edits {
		edit(&doc)
	}
	var w core.Workload
	raw, _ = os.ReadFile(dir + "/workload.json")
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	resp, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "s", Canvas: doc, Workload: &w})
	if err != nil {
		t.Fatal(err)
	}
	return resp.VersionNumber
}

func TestLiveJourneys_AMismatchWithADecidableStaticAnswerIsFlagged_WithBothAnswers(t *testing.T) {
	store := codePrivacyStore(t)
	v := assessedDir(t, store, "../golden/templates/simple-aws-network")
	rj := &runnerForJourneys{prov: functionalProv()}
	rj.attach(t, store)
	ask := server.LiveJourneysRequest{VersionNumber: v, Journeys: []server.LiveJourneyAsk{{ID: "checkout", Request: server.LiveSend{Method: "POST", Path: "/orders", Port: 8080}}}}
	ask.Journeys[0].ID = "simple_web"

	// What the static engine says about the journey's first hop: this template has a real, decidable answer.
	sim := openservices.Simulate(mustVersion(t, store, v).IR, mustVersion(t, store, v).Workload, nil, core.NewProvenance(core.KindDerived, "t"))
	var first core.JourneyHopFlow
	for _, f := range sim.FlowDetail {
		if f.JourneyID == "simple_web" && len(f.Hops) > 0 {
			first = f.Hops[0]
		}
	}
	if first.From == "" || first.NotAssessable {
		t.Fatalf("this test needs a decidable static hop, got %+v", first)
	}
	rj.hops = nil
	live := func(status string) {
		rj.mu.Lock()
		rj.hops = []server.LiveHop{lv(first.From, first.To, status)}
		rj.mu.Unlock()
	}
	run := func() server.LiveJourney {
		rep, err := store.RunLiveJourneys(context.Background(), "s", ask)
		if err != nil {
			t.Fatal(err)
		}
		return rep.Journeys[0]
	}

	agreeing, disagreeing := "passed", "failed"
	if !first.Allowed {
		agreeing, disagreeing = "failed", "passed"
	}
	live(agreeing)
	if j := run(); j.Hops[0].Verdict != server.CompareAgree || j.Mismatches != 0 {
		t.Errorf("agreeing run: %+v", j.Hops[0])
	}
	live(disagreeing)
	j := run()
	if j.Mismatches != 1 || j.Hops[0].Verdict != server.CompareMismatch || j.Hops[0].Static.Allowed != first.Allowed || j.Hops[0].Live.Status != disagreeing {
		t.Errorf("a deliberately introduced mismatch was not flagged with both answers: %+v", j.Hops[0])
	}
	if j.TimingLabel != "measured on your machine" || j.EvidenceTier != "functional" || *j.Provenance.EvidenceTier != core.EvidenceTierFunctional {
		t.Errorf("label=%q tier=%q provenance=%+v", j.TimingLabel, j.EvidenceTier, j.Provenance)
	}
}

// Only what both sides decided is compared. The live run cannot reach the first three connections of the sample's journey,
// so those are never agreement or disagreement. The design decides the call to the queue because it states that the
// function runs outside a VPC. Without that fact nobody can decide it (I4), and nothing is compared.
func TestLiveJourneys_TheSample_OnlyWhatBothSidesDecidedIsCompared_AndThePathComesFromTheWorkload(t *testing.T) {
	for _, c := range []struct {
		name     string
		edit     func(*core.CanvasDocument)
		toSQS    string
		staticOK bool
	}{
		{"as shipped", func(*core.CanvasDocument) {}, server.CompareAgree, true},
		{"nobody says where the function runs", func(doc *core.CanvasDocument) {
			for i := range doc.Nodes {
				doc.Nodes[i].ServiceSettings = nil
			}
		}, server.CompareNotCompared, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := codePrivacyStore(t)
			v := assessedDir(t, store, "../golden/templates/local-orders-api", c.edit)
			rj := &runnerForJourneys{prov: functionalProv(), hops: []server.LiveHop{lv("internet", "aws_route53_record.orders", "cant_test_locally"), lv("aws_route53_record.orders", "aws_lb.orders", "cant_test_locally"), lv("aws_lb.orders", "aws_lambda_function.api", "cant_test_locally"), lv("aws_lambda_function.api", "aws_sqs_queue.orders", "passed")}}
			rj.attach(t, store)
			rep, err := store.RunLiveJourneys(context.Background(), "s", server.LiveJourneysRequest{VersionNumber: v,
				Journeys: []server.LiveJourneyAsk{{ID: "checkout", Request: server.LiveSend{Method: "POST", Path: "/orders", Port: 8080}}}})
			if err != nil {
				t.Fatal(err)
			}
			hops := rep.Journeys[0].Hops
			if len(hops) != 4 {
				t.Fatalf("hops = %+v, want 4", hops)
			}
			for _, h := range hops[:3] {
				if h.Verdict == server.CompareAgree || h.Verdict == server.CompareMismatch {
					t.Errorf("hop %s->%s was compared although the live run cannot reach it: %+v", h.From, h.To, h)
				}
			}
			if h := hops[3]; h.To != "aws_sqs_queue.orders" || h.Verdict != c.toSQS || h.Static.Allowed != c.staticOK || h.Static.NotAssessable == c.staticOK {
				t.Errorf("the call to the queue: %+v, want %s", h, c.toSQS)
			}
			rj.mu.Lock()
			sent := rj.body["journeys"].([]any)[0].(map[string]any)
			rj.mu.Unlock()
			if p := sent["path"].([]any); len(p) != 5 || p[1] != "aws_route53_record.orders" || p[2] != "aws_lb.orders" || p[3] != "aws_lambda_function.api" || sent["request"].(map[string]any)["path"] != "/orders" {
				t.Errorf("sent to the runner: %v", sent)
			}
		})
	}
}

func mustVersion(t *testing.T, store *server.Store, n int) server.StoredVersion {
	t.Helper()
	v, ok, err := store.GetVersion("s", n)
	if err != nil || !ok {
		t.Fatal(err)
	}
	return v
}

func TestLiveJourneys_AResultThatIsNotObservedAndFunctionalIsRefused(t *testing.T) {
	store := codePrivacyStore(t)
	v := assessedSample(t, store)
	perf := core.EvidenceTierPerformance
	bad := map[string]core.Provenance{
		"derived, not observed":      core.NewProvenance(core.KindDerived, "x"),
		"an LLM's reasoning":         core.NewProvenance(core.KindLLMReasoned, "x").WithReason("r"),
		"observed, performance tier": core.NewProvenance(core.KindObserved, "x").WithObserved(perf, core.Rung3RealCloud),
	}
	for name, p := range bad {
		rj := &runnerForJourneys{prov: p, hops: []server.LiveHop{lv("internet", "orders_api", "passed")}}
		rj.attach(t, store)
		_, err := store.RunLiveJourneys(context.Background(), "s", server.LiveJourneysRequest{VersionNumber: v,
			Journeys: []server.LiveJourneyAsk{{ID: "checkout", Request: server.LiveSend{Method: "GET", Path: "/", Port: 80}}}})
		var apiErr *server.APIError
		if !asAPIError(err, &apiErr) || apiErr.Code != "result_not_functional" {
			t.Errorf("%s: err = %v, want result_not_functional", name, err)
		}
	}
}

func TestLiveJourneys_UnknownJourneyAndNoRunner(t *testing.T) {
	store := codePrivacyStore(t)
	v := assessedSample(t, store)
	_, err := store.RunLiveJourneys(context.Background(), "s", server.LiveJourneysRequest{VersionNumber: v, Journeys: []server.LiveJourneyAsk{{ID: "nope"}}})
	var apiErr *server.APIError
	if !asAPIError(err, &apiErr) || apiErr.Code != "unknown_journey" {
		t.Errorf("unknown journey: %v", err)
	}
	_, err = store.RunLiveJourneys(context.Background(), "s", server.LiveJourneysRequest{VersionNumber: v, Journeys: []server.LiveJourneyAsk{{ID: "checkout", Request: server.LiveSend{Method: "GET", Path: "/", Port: 80}}}})
	if !asAPIError(err, &apiErr) || apiErr.Code != "runner_unavailable" {
		t.Errorf("no runner: %v", err)
	}
}

// What the runner says about the whole test goes through as it is, into the answer and into the record. A hop that the test did not
// get to is not compared, whatever the design says about it.
func TestLiveJourneys_HowItEndedIsPassedOnAndKept(t *testing.T) {
	store := codePrivacyStore(t)
	v := assessedSample(t, store)
	at := time.Now().UTC().Truncate(time.Second)
	culprit := server.LiveProblem{NodeID: "aws_lambda_function.api", Kind: "error", Says: "Orders API failed: KeyError: 'item'", Detail: "KeyError: 'item'", Log: []string{"KeyError: 'item'"}, At: at}
	var asked map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&asked)
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{map[string]any{"journeyId": "checkout", "requestSent": true, "startedAt": at, "provenance": functionalProv(),
			"outcome": "stopped", "says": culprit.Says, "culprit": culprit,
			"hops": []server.LiveHop{{From: "aws_lambda_function.api", To: "aws_sqs_queue.orders", Status: "failed", Reason: "r", NotReached: true}}}}})
	}))
	defer srv.Close()
	store.AttachRunner(srv.URL)
	send := server.LiveSend{Messages: []string{"a", "b"}, Topic: "t", Source: "me"}
	rep, err := store.RunLiveJourneys(context.Background(), "s", server.LiveJourneysRequest{VersionNumber: v, Journeys: []server.LiveJourneyAsk{{ID: "checkout", Request: send}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := asked["journeys"].([]any)[0].(map[string]any)["request"].(map[string]any); len(got["messages"].([]any)) != 2 || got["topic"] != "t" || got["source"] != "me" {
		t.Errorf("the runner was given %v", got)
	}
	var kept server.LiveJourney
	if err := json.Unmarshal(store.LocalRecords("s", "journey")[0].Payload, &kept); err != nil {
		t.Fatal(err)
	}
	for what, j := range map[string]server.LiveJourney{"the answer": rep.Journeys[0], "the record": kept} {
		if j.Outcome != "stopped" || j.Says != culprit.Says || j.Culprit == nil || !reflect.DeepEqual(*j.Culprit, culprit) || j.Request == nil || !reflect.DeepEqual(*j.Request, send) {
			t.Errorf("%s: %+v", what, j)
		}
		if h := j.Hops[0]; h.Verdict != server.CompareNotCompared || h.Explanation != "The test did not get this far, so there is nothing to compare." || j.Mismatches != 0 {
			t.Errorf("%s compares a hop that was not reached: %+v", what, h)
		}
	}
}

func TestLiveJourneys_TooMuchIsRefusedBeforeTheRunnerIsAsked_AndItsErrorIsInItsOwnWords(t *testing.T) {
	store := codePrivacyStore(t)
	v := assessedSample(t, store)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error": "The local environment is not ready yet."}`))
	}))
	defer srv.Close()
	store.AttachRunner(srv.URL)
	run := func(send server.LiveSend) *server.APIError {
		t.Helper()
		_, err := store.RunLiveJourneys(context.Background(), "s", server.LiveJourneysRequest{VersionNumber: v, Journeys: []server.LiveJourneyAsk{{ID: "checkout", Request: send}}})
		var apiErr *server.APIError
		if !asAPIError(err, &apiErr) {
			t.Fatalf("err = %v", err)
		}
		return apiErr
	}
	long := strings.Repeat("x", 64<<10+1)
	for what, send := range map[string]server.LiveSend{"a body": {Method: "POST", Path: "/", Body: long}, "a message": {Messages: []string{"a", long}},
		"many messages": {Messages: make([]string, 21)}, "a topic": {Messages: []string{"a"}, Topic: long}, "a source": {Messages: []string{"a"}, Source: long}, "a path": {Method: "GET", Path: "/" + long}} {
		if e := run(send); e.Status != http.StatusBadRequest || !strings.HasPrefix(e.Message, "Checkout cannot be sent: ") {
			t.Errorf("%s: %+v", what, e)
		}
	}
	if calls != 0 {
		t.Errorf("the runner was asked %d times", calls)
	}
	if e := run(server.LiveSend{Method: "GET", Path: "/"}); e.Code != "journeys_not_run" || e.Message != "The local environment is not ready yet." {
		t.Errorf("the error of the runner: %+v", e)
	}
}
