package server

// Live journeys (PC-172), P1's side. The runner (P3) sends a real request through a declared
// journey on the local environment and reports each hop. This file puts that next to the static
// answer the engine already gives for the same journey (core.ComputeJourneyFlow, via Simulate with
// no fault) and says where they disagree.
//
// Rules:
//   - Neither side is preferred. A disagreement is reported as one, with both answers, because it
//     is either a bug in Preflight's model or a gap in the emulator, and Preflight cannot tell which.
//   - A hop the local environment cannot exercise ("can't test locally") is never compared: it is
//     neither a pass nor a fail, and so cannot agree or disagree with anything.
//   - Every live result must be observed and functional (I5). One that is not is refused outright
//     rather than shown.
//   - The journey's path comes from the stored workload, not from the browser.

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"preflight/core"
)

// LiveRequest is the real request to send a journey.
type LiveRequest struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Body   string `json:"body,omitempty"`
	Port   int    `json:"port"`
}

// LiveSend mirrors journeyrun.Request: what a test of a journey sends. Port 0 is the first port that the image of the app EXPOSEs.
// Messages, Topic and Source are for a path that messages go into.
type LiveSend struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Body   string `json:"body,omitempty"`
	Port   int    `json:"port"`

	Messages []string `json:"messages,omitempty"`
	Topic    string   `json:"topic,omitempty"`
	Source   string   `json:"source,omitempty"`
}

// LiveJourneyAsk names a declared journey and the request to send it.
type LiveJourneyAsk struct {
	ID      string   `json:"id"`
	Request LiveSend `json:"request"`
}

// LiveJourneysRequest is the body of POST /sessions/{id}/journeys/live.
type LiveJourneysRequest struct {
	VersionNumber int              `json:"version_number"`
	Journeys      []LiveJourneyAsk `json:"journeys"`
}

// LiveHop mirrors journeyrun.Hop (P1 may not import validate/).
type LiveHop struct {
	From       string `json:"from"`
	To         string `json:"to"`
	Status     string `json:"status"` // passed | failed | cant_test_locally
	Reason     string `json:"reason"`
	MeasuredMs *int64 `json:"measuredMs,omitempty"`
	NotReached bool   `json:"notReached,omitempty"`
}

// LiveProblem mirrors traffic.Problem: the part that is the cause, and what is wrong with it.
type LiveProblem struct {
	NodeID string    `json:"nodeId"`
	Kind   string    `json:"kind"`
	Says   string    `json:"says"`
	Detail string    `json:"detail,omitempty"`
	SeenBy string    `json:"seenBy,omitempty"`
	Log    []string  `json:"log,omitempty"`
	At     time.Time `json:"at"`
}

// LiveEntry mirrors journeyrun.Entry: the request itself and how your app answered it.
type LiveEntry struct {
	NodeID     string `json:"nodeId"`
	Status     string `json:"status"`
	Reason     string `json:"reason"`
	MeasuredMs *int64 `json:"measuredMs,omitempty"`
}

// liveResult mirrors journeyrun.Result.
type liveResult struct {
	JourneyID   string          `json:"journeyId"`
	Entry       *LiveEntry      `json:"entry,omitempty"`
	Hops        []LiveHop       `json:"hops"`
	RequestSent bool            `json:"requestSent"`
	Outcome     string          `json:"outcome,omitempty"` // passed | stopped | unclear
	Says        string          `json:"says,omitempty"`
	Culprit     *LiveProblem    `json:"culprit,omitempty"`
	TimingLabel string          `json:"timingLabel"`
	StartedAt   time.Time       `json:"startedAt"`
	Provenance  core.Provenance `json:"provenance"`
}

// Comparison verdicts.
const (
	CompareAgree       = "agree"
	CompareMismatch    = "mismatch"
	CompareNotCompared = "not_compared"
)

// StaticHop is what the engine said about one hop.
type StaticHop struct {
	// Evaluated is false when the static walk stopped before reaching this hop.
	Evaluated     bool   `json:"evaluated"`
	Allowed       bool   `json:"allowed"`
	NotAssessable bool   `json:"notAssessable,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

// HopComparison puts one hop's static and live answers side by side.
type HopComparison struct {
	From        string    `json:"from"`
	To          string    `json:"to"`
	Static      StaticHop `json:"static"`
	Live        LiveHop   `json:"live"`
	Verdict     string    `json:"verdict"`
	Explanation string    `json:"explanation"`
}

// LiveJourney is one journey's comparison.
type LiveJourney struct {
	JourneyID string     `json:"journeyId"`
	Entry     *LiveEntry `json:"entry,omitempty"`
	// RecordID is the stored record of this run (PC-176).
	RecordID string `json:"recordId,omitempty"`
	Name     string `json:"name,omitempty"`
	// Request is what was sent, so that the next test can offer it again. Records from before it was kept have none.
	Request     *LiveSend       `json:"request,omitempty"`
	Hops        []HopComparison `json:"hops"`
	Mismatches  int             `json:"mismatches"`
	RequestSent bool            `json:"requestSent"`
	// Outcome, Says and Culprit are the runner's: how it ended, that in one sentence, and the part that is the cause.
	Outcome     string       `json:"outcome,omitempty"`
	Says        string       `json:"says,omitempty"`
	Culprit     *LiveProblem `json:"culprit,omitempty"`
	TimingLabel string       `json:"timingLabel"`
	// EvidenceTier is "functional": the live half comes from an emulated environment (I5).
	EvidenceTier string          `json:"evidenceTier"`
	Provenance   core.Provenance `json:"provenance"`
	StartedAt    time.Time       `json:"startedAt"`
}

// LiveJourneysReport is the answer to a run.
type LiveJourneysReport struct {
	Journeys []LiveJourney `json:"journeys"`
}

// CompareHops lines the live hops up with the static ones by (from, to). The result is in live-hop
// order. It is a pure function.
func CompareHops(static []core.JourneyHopFlow, live []LiveHop) []HopComparison {
	byKey := map[[2]string]core.JourneyHopFlow{}
	for _, h := range static {
		byKey[[2]string{h.From, h.To}] = h
	}
	out := make([]HopComparison, 0, len(live))
	for _, l := range live {
		c := HopComparison{From: l.From, To: l.To, Live: l}
		if sh, ok := byKey[[2]string{l.From, l.To}]; ok {
			c.Static = StaticHop{Evaluated: true, Allowed: sh.Allowed, NotAssessable: sh.NotAssessable, Reason: sh.Reason}
		}
		switch {
		case l.NotReached:
			c.Verdict, c.Explanation = CompareNotCompared, "The test did not get this far, so there is nothing to compare."
		case l.Status == "cant_test_locally":
			c.Verdict, c.Explanation = CompareNotCompared, "This hop cannot be tested on the local environment, so it is not compared."
		case !c.Static.Evaluated:
			c.Verdict, c.Explanation = CompareNotCompared, "The static check stopped before this hop (it was blocked earlier), so there is nothing to compare."
		case c.Static.NotAssessable:
			c.Verdict, c.Explanation = CompareNotCompared, "The static check could not decide this hop (not assessable), so it is not compared."
		case c.Static.Allowed && l.Status == "passed", !c.Static.Allowed && l.Status == "failed":
			c.Verdict, c.Explanation = CompareAgree, "The design and the running environment agree."
		case c.Static.Allowed && l.Status == "failed":
			c.Verdict = CompareMismatch
			c.Explanation = "The design says traffic flows here, but the running app did not get it through. Either Preflight's model of this hop is wrong or the local environment differs from AWS here; Preflight cannot tell which."
		case !c.Static.Allowed && l.Status == "passed":
			c.Verdict = CompareMismatch
			c.Explanation = "The design says this hop is blocked, but it worked on the running environment. Either Preflight's model of this hop is wrong or the local environment is more permissive than AWS here; Preflight cannot tell which."
		default:
			c.Verdict, c.Explanation = CompareNotCompared, "No comparison could be made."
		}
		out = append(out, c)
	}
	return out
}

// RunLiveJourneys runs the chosen journeys on the session's local environment and compares each
// with the static answer for the same version.
func (s *Store) RunLiveJourneys(ctx context.Context, sessionID string, in LiveJourneysRequest) (LiveJourneysReport, error) {
	if len(in.Journeys) == 0 {
		return LiveJourneysReport{}, newAPIError(http.StatusBadRequest, "invalid_request_body", "server: pick at least one journey")
	}
	stored, ok, err := s.GetVersion(sessionID, in.VersionNumber)
	if err != nil {
		return LiveJourneysReport{}, err
	}
	if !ok {
		return LiveJourneysReport{}, newAPIError(http.StatusNotFound, "version_not_found", "server: no version %d for session %s — assess the design first", in.VersionNumber, sessionID)
	}
	declared := map[string]core.DeclaredJourney{}
	for _, j := range stored.Workload.Journeys {
		declared[j.ID] = j
	}
	type ask struct {
		ID      string   `json:"id"`
		Path    []string `json:"path"`
		Request LiveSend `json:"request"`
	}
	var asks []ask
	sent := map[string]*LiveSend{}
	for _, j := range in.Journeys {
		d, ok := declared[j.ID]
		if !ok {
			return LiveJourneysReport{}, newAPIError(http.StatusUnprocessableEntity, "unknown_journey", "server: this version declares no journey %q", j.ID)
		}
		if err := checkSend(j.Request); err != nil {
			return LiveJourneysReport{}, newAPIError(http.StatusBadRequest, "invalid_request_body", "%s cannot be sent: %s.", cmp.Or(d.Name, j.ID), err)
		}
		sent[j.ID] = &j.Request
		asks = append(asks, ask{ID: j.ID, Path: d.Path, Request: j.Request})
	}
	// The static answer for the same version, no fault.
	cat, err := serviceCatalogue()
	if err != nil {
		return LiveJourneysReport{}, err
	}
	sim := core.Simulate(stored.IR, cat, stored.Workload, nil, core.NewProvenance(core.KindDerived, "server:live-journeys"))
	staticBy := map[string]core.JourneyFlowResult{}
	for _, f := range sim.FlowDetail {
		staticBy[f.JourneyID] = f
	}

	resp, err := s.runnerReqFor(ctx, runnerLong, http.MethodPost, "/v1/local/sessions/"+sessionID+"/journeys", map[string]any{"journeys": asks})
	if err != nil {
		return LiveJourneysReport{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if e.Error == "" {
			e.Error = "the runner could not run the journeys"
		}
		return LiveJourneysReport{}, newAPIError(http.StatusUnprocessableEntity, "journeys_not_run", "%s", e.Error)
	}
	var out struct {
		Results []liveResult `json:"results"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) != nil {
		return LiveJourneysReport{}, newAPIError(http.StatusBadGateway, "runner_error", "server: the runner's answer could not be read")
	}

	rep := LiveJourneysReport{Journeys: []LiveJourney{}}
	for _, r := range out.Results {
		// I5: a live result is observed and functional, or it is not shown.
		p := r.Provenance
		if !p.IsFunctionalObservation() {
			return LiveJourneysReport{}, newAPIError(http.StatusBadGateway, "result_not_functional",
				"server: a live journey result was not typed as an observed, functional result, so it was refused")
		}
		j := LiveJourney{JourneyID: r.JourneyID, Name: declared[r.JourneyID].Name, Request: sent[r.JourneyID], Entry: r.Entry, Hops: CompareHops(staticBy[r.JourneyID].Hops, r.Hops),
			RequestSent: r.RequestSent, Outcome: r.Outcome, Says: r.Says, Culprit: r.Culprit, TimingLabel: r.TimingLabel, EvidenceTier: string(core.EvidenceTierFunctional), Provenance: p, StartedAt: r.StartedAt}
		for _, h := range j.Hops {
			if h.Verdict == CompareMismatch {
				j.Mismatches++
			}
		}
		id, err := s.AddLocalRecord(sessionID, "journey", j)
		if err != nil {
			return LiveJourneysReport{}, err
		}
		j.RecordID = id
		rep.Journeys = append(rep.Journeys, j)
	}
	return rep, nil
}

// RunLiveJourneysHandler serves POST /sessions/{id}/journeys/live.
func RunLiveJourneysHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in LiveJourneysRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		rep, err := store.RunLiveJourneys(ctx, r.PathValue("id"), in)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, rep)
	}
}
