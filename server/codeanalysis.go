package server

// Code analysis (PC-171), P1's side. P1 owns the gate: consent, snippet limits, scrubbing and the
// sent-code log all live here (PC-170), and the provider is reached only through it, by way of the
// reason worker's courier endpoint (P2). P3 supplies the candidate snippets because the source
// (a local folder, or a clone using a token from P3's environment) is only reachable there.
//
// Nothing here can confirm a hypothesis. ApplyCodeTestResults is the only way a status changes and
// it accepts only observed results from a real local test (codeanalysis.Apply); there is no HTTP
// route for it, so a browser cannot forge one.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"time"

	"preflight/applyerr"
	"preflight/codeanalysis"
	"preflight/codeprivacy"
	"preflight/core"
)

// CodeAnalysisState is what GET /sessions/{id}/code-analysis returns.
type CodeAnalysisState struct {
	Hypotheses []codeanalysis.Hypothesis `json:"hypotheses"`
	Rejected   []codeanalysis.Rejection  `json:"rejected"`
	// Apps says, per linked app, what happened on the last run.
	Apps      []CodeAnalysisApp `json:"apps"`
	UpdatedAt *time.Time        `json:"updatedAt,omitempty"`
}

// CodeAnalysisApp is one app box's outcome.
type CodeAnalysisApp struct {
	NodeID string `json:"nodeId"`
	Label  string `json:"label"`
	// Status: "analysed", "refused" (the gate sent nothing), "no_snippets", "source_error".
	Status       string `json:"status"`
	Detail       string `json:"detail,omitempty"`
	RefusalCode  string `json:"refusalCode,omitempty"`
	RunID        string `json:"runId,omitempty"`
	SnippetsSent int    `json:"snippetsSent"`
}

type runnerSnippets struct {
	Apps []struct {
		NodeID   string `json:"nodeId"`
		Label    string `json:"label"`
		Files    int    `json:"files"`
		Snippets []struct {
			Path      string `json:"path"`
			StartLine int    `json:"startLine"`
			EndLine   int    `json:"endLine"`
			Purpose   string `json:"purpose"`
			Pattern   string `json:"pattern"`
			Content   string `json:"content"`
		} `json:"snippets"`
		Error string `json:"error,omitempty"`
	} `json:"apps"`
}

// remoteProvider is a codeprivacy.Provider that asks the reason worker to call the model. Kind and
// destination come from the disclosure the worker itself reported, so consent is checked against
// the provider that will really be used.
type remoteProvider struct {
	store *Store
	d     codeprivacy.Disclosure
}

func (p remoteProvider) Kind() codeprivacy.ProviderKind { return p.d.Provider }
func (p remoteProvider) Destination() string            { return p.d.Destination }

func (p remoteProvider) Complete(ctx context.Context, req codeprivacy.ProviderRequest) (string, error) {
	rw := p.store.reasonWorker
	if rw == nil {
		return "", errors.New("no AI service")
	}
	body, _ := json.Marshal(req)
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, rw.url+"/v1/complete-code", bytes.NewReader(body))
	if err != nil {
		return "", errors.New("bad AI service address")
	}
	hreq.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 3 * time.Minute}).Do(hreq)
	if err != nil {
		return "", errors.New("the AI service can't be reached")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("the AI service did not answer")
	}
	var out struct {
		Answer string `json:"answer"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", errors.New("the AI service's answer could not be read")
	}
	return out.Answer, nil
}

const codeAnalysisKey = "code_analysis:"

func (s *Store) loadCodeAnalysis(sessionID string) CodeAnalysisState {
	st := CodeAnalysisState{Hypotheses: []codeanalysis.Hypothesis{}, Rejected: []codeanalysis.Rejection{}, Apps: []CodeAnalysisApp{}}
	var raw string
	if err := s.db.QueryRow(`SELECT value_json FROM settings WHERE key = ?`, codeAnalysisKey+sessionID).Scan(&raw); err != nil {
		return st
	}
	_ = json.Unmarshal([]byte(raw), &st)
	if st.Hypotheses == nil {
		st.Hypotheses = []codeanalysis.Hypothesis{}
	}
	if st.Rejected == nil {
		st.Rejected = []codeanalysis.Rejection{}
	}
	if st.Apps == nil {
		st.Apps = []CodeAnalysisApp{}
	}
	return st
}

func (s *Store) saveCodeAnalysis(sessionID string, st CodeAnalysisState) error {
	now := time.Now().UTC()
	st.UpdatedAt = &now
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO settings (key, value_json, updated_at) VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json, updated_at=excluded.updated_at`, codeAnalysisKey+sessionID, string(b), now.Format(time.RFC3339Nano))
	return err
}

// GetCodeAnalysis returns the last stored analysis of a session.
func (s *Store) GetCodeAnalysis(sessionID string) CodeAnalysisState {
	return s.loadCodeAnalysis(sessionID)
}

// RunCodeAnalysis analyses every linked app of the design. Everything the gate refuses is reported
// per app, in words, with nothing sent; the first thing it needs is the session's consent.
func (s *Store) RunCodeAnalysis(ctx context.Context, sessionID string, canvas core.CanvasDocument) (CodeAnalysisState, error) {
	linked := 0
	for _, n := range canvas.Nodes {
		if n.AppLink != nil {
			linked++
		}
	}
	if linked == 0 {
		return CodeAnalysisState{}, newAPIError(http.StatusUnprocessableEntity, "no_linked_app", "server: no service has an app linked, so there is no code to analyze")
	}
	d, why := s.fetchDisclosure(ctx)
	if d == nil {
		return CodeAnalysisState{}, newAPIError(http.StatusServiceUnavailable, "code_analysis_unavailable", "server: %s", why)
	}
	// Check consent before asking the runner to read anything at all.
	consent, err := s.GetConsent(sessionID)
	if err != nil || !consent.Allows(*d) {
		return CodeAnalysisState{}, newAPIError(http.StatusForbidden, "consent_required",
			"server: code analysis is off for this project. Turn it on in Analyze, after reading what would be sent and where")
	}

	resp, err := s.runnerReqFor(ctx, runnerLong, http.MethodPost, "/v1/local/code/snippets", map[string]any{"canvas": canvas})
	if err != nil {
		return CodeAnalysisState{}, err
	}
	defer resp.Body.Close()
	var snips runnerSnippets
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&snips) != nil {
		return CodeAnalysisState{}, newAPIError(http.StatusBadGateway, "runner_error", "server: the runner could not read the app's source")
	}

	gate := &codeprivacy.Gate{
		Provider: remoteProvider{store: s, d: *d}, Disclosure: *d,
		Consent:  func(context.Context, string) (codeprivacy.Consent, error) { return s.GetConsent(sessionID) },
		SaveRun:  s.SaveRun,
		Scrubber: applyerr.NewScrubber(nil),
	}
	prev := s.loadCodeAnalysis(sessionID)
	next := CodeAnalysisState{Hypotheses: []codeanalysis.Hypothesis{}, Rejected: []codeanalysis.Rejection{}, Apps: []CodeAnalysisApp{}}
	known := map[string]codeanalysis.Hypothesis{}
	for _, h := range prev.Hypotheses {
		known[h.ID] = h
	}
	sort.Slice(snips.Apps, func(i, j int) bool { return snips.Apps[i].NodeID < snips.Apps[j].NodeID })
	for _, a := range snips.Apps {
		app := CodeAnalysisApp{NodeID: a.NodeID, Label: a.Label}
		if a.Error != "" {
			app.Status, app.Detail = "source_error", "The app's source could not be read: "+a.Error
			next.Apps = append(next.Apps, app)
			continue
		}
		if len(a.Snippets) == 0 {
			app.Status, app.Detail = "no_snippets", "Nothing in this app matched what the analysis looks for, so nothing was sent."
			next.Apps = append(next.Apps, app)
			continue
		}
		var cands []codeanalysis.Candidate
		for _, sn := range a.Snippets {
			cands = append(cands, codeanalysis.Candidate{NodeID: a.NodeID, Pattern: codeanalysis.Pattern(sn.Pattern), Snippet: codeprivacy.Snippet{
				Path: sn.Path, StartLine: sn.StartLine, EndLine: sn.EndLine, Purpose: sn.Purpose, Content: sn.Content}})
		}
		res, err := codeanalysis.Analyse(ctx, gate, sessionID, a.NodeID, string(d.Provider), cands)
		app.RunID, app.SnippetsSent = res.Run.RunID, len(res.Run.Snippets)
		if err != nil {
			app.Status = "refused"
			if r, e := codeprivacy.AsRefusal(err); e == nil {
				app.RefusalCode, app.Detail = r.Code, "Nothing was analysed: "+r.Detail
			} else {
				app.Detail = "Nothing was analysed."
			}
			next.Apps = append(next.Apps, app)
			continue
		}
		app.Status = "analysed"
		next.Apps = append(next.Apps, app)
		for _, h := range res.Hypotheses {
			if old, ok := known[h.ID]; ok && old.Result != nil {
				// The same finding was already put to a real test: keep that outcome.
				h.Status, h.Result = old.Status, old.Result
			}
			next.Hypotheses = append(next.Hypotheses, h)
		}
		next.Rejected = append(next.Rejected, res.Rejected...)
	}
	if err := s.saveCodeAnalysis(sessionID, next); err != nil {
		return CodeAnalysisState{}, err
	}
	return s.loadCodeAnalysis(sessionID), nil
}

// ApplyCodeTestResults records the outcome of real local tests against a session's hypotheses.
// It is for the runner's test pipeline (PC-174/175); it has no HTTP route. Results that are not
// observed, name no hypothesis, or are the wrong kind of test are refused and returned.
func (s *Store) ApplyCodeTestResults(sessionID string, results []codeanalysis.TestResult) ([]string, error) {
	st := s.loadCodeAnalysis(sessionID)
	hs, refused := codeanalysis.Apply(st.Hypotheses, results)
	st.Hypotheses = hs
	return refused, s.saveCodeAnalysis(sessionID, st)
}

// GetCodeAnalysisHandler serves GET /sessions/{id}/code-analysis.
func GetCodeAnalysisHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSONStatus(w, http.StatusOK, store.GetCodeAnalysis(r.PathValue("id")))
	}
}

// RunCodeAnalysisHandler serves POST /sessions/{id}/code-analysis with {"canvas": ...}.
func RunCodeAnalysisHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Canvas core.CanvasDocument `json:"canvas"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&in); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		st, err := store.RunCodeAnalysis(ctx, r.PathValue("id"), in.Canvas)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, st)
	}
}
