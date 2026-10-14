// This file is PC-170's P1 half: where a session's code-analysis consent and its sent-code
// log live, and the endpoints the canvas uses to read the disclosure, grant or withdraw
// consent, and read what was sent. P1 never sends code anywhere: the gate and the provider
// adapters run in the reason worker (P2), and P1 learns the Disclosure by asking the worker
// over HTTP (P1 holds no provider address, no key). With no worker, or a worker with no usable
// provider, there is no disclosure, so consent cannot be granted and nothing can be sent: the
// feature is off and the product is otherwise unchanged (NFR-11).
//
// The sent-code log is the ONLY place Preflight stores user code: scrubbed snippets exactly
// as they were sent (codeprivacy.SentRun). Nothing else here holds code.
package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"preflight/codeprivacy"
)

func (s *Store) migrateCodePrivacy() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS code_consent (
	session_id         TEXT PRIMARY KEY REFERENCES sessions(id),
	granted            INTEGER NOT NULL,
	provider           TEXT NOT NULL DEFAULT '',
	destination        TEXT NOT NULL DEFAULT '',
	disclosure_version TEXT NOT NULL DEFAULT '',
	decided_at         TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS code_runs (
	run_id     TEXT PRIMARY KEY,
	session_id TEXT NOT NULL REFERENCES sessions(id),
	started_at TEXT NOT NULL,
	run_json   TEXT NOT NULL
)`)
	if err != nil {
		return fmt.Errorf("server: migrate code privacy: %w", err)
	}
	return nil
}

// GetConsent returns the session's recorded consent. A session that was never asked has the
// zero Consent, which allows nothing.
func (s *Store) GetConsent(sessionID string) (codeprivacy.Consent, error) {
	c := codeprivacy.Consent{SessionID: sessionID}
	var granted int
	var provider, decided string
	err := s.db.QueryRow(`SELECT granted, provider, destination, disclosure_version, decided_at FROM code_consent WHERE session_id = ?`, sessionID).
		Scan(&granted, &provider, &c.Destination, &c.DisclosureVersion, &decided)
	if errors.Is(err, sql.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return codeprivacy.Consent{SessionID: sessionID}, err
	}
	c.Granted, c.Provider = granted == 1, codeprivacy.ProviderKind(provider)
	if t, perr := time.Parse(time.RFC3339Nano, decided); perr == nil {
		c.DecidedAt = &t
	}
	return c, nil
}

// SetConsent records a consent decision for a session.
func (s *Store) SetConsent(c codeprivacy.Consent) error {
	if err := s.EnsureSession(c.SessionID); err != nil {
		return err
	}
	at := time.Now().UTC()
	if c.DecidedAt != nil {
		at = c.DecidedAt.UTC()
	}
	g := 0
	if c.Granted {
		g = 1
	}
	_, err := s.db.Exec(`INSERT INTO code_consent (session_id, granted, provider, destination, disclosure_version, decided_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(session_id) DO UPDATE SET granted=excluded.granted, provider=excluded.provider, destination=excluded.destination,
	disclosure_version=excluded.disclosure_version, decided_at=excluded.decided_at`,
		c.SessionID, g, string(c.Provider), c.Destination, c.DisclosureVersion, at.Format(time.RFC3339Nano))
	return err
}

// SaveRun records (or updates, by RunID) a sent-code run. It is the gate's SaveRun.
func (s *Store) SaveRun(_ context.Context, run codeprivacy.SentRun) error {
	if err := s.EnsureSession(run.SessionID); err != nil {
		return err
	}
	if run.Snippets == nil {
		run.Snippets = []codeprivacy.SentSnippet{}
	}
	b, err := json.Marshal(run)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO code_runs (run_id, session_id, started_at, run_json) VALUES (?, ?, ?, ?)
ON CONFLICT(run_id) DO UPDATE SET run_json=excluded.run_json`, run.RunID, run.SessionID, run.StartedAt.UTC().Format(time.RFC3339Nano), string(b))
	return err
}

// ListRuns returns the session's sent-code runs, newest first. Never nil.
func (s *Store) ListRuns(sessionID string) ([]codeprivacy.SentRun, error) {
	rows, err := s.db.Query(`SELECT run_json FROM code_runs WHERE session_id = ? ORDER BY started_at DESC, run_id DESC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []codeprivacy.SentRun{}
	for rows.Next() {
		var js string
		if err := rows.Scan(&js); err != nil {
			return nil, err
		}
		var r codeprivacy.SentRun
		if err := json.Unmarshal([]byte(js), &r); err != nil {
			return nil, err
		}
		if r.Snippets == nil {
			r.Snippets = []codeprivacy.SentSnippet{}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CodePrivacyState is GET /sessions/{id}/code-privacy.
type CodePrivacyState struct {
	// Available is false when there is no usable provider; UnavailableReason says why in words.
	Available         bool                    `json:"available"`
	UnavailableReason string                  `json:"unavailableReason,omitempty"`
	Disclosure        *codeprivacy.Disclosure `json:"disclosure,omitempty"`
	// Consent is the recorded decision, null if the user was never asked. A withdrawal is a
	// recorded decision (granted: false), not an absence.
	Consent *codeprivacy.Consent `json:"consent"`
	// Covered is whether the recorded consent covers sending under the CURRENT disclosure.
	// False after the wording, provider or destination changed, until the user agrees again.
	Covered bool `json:"covered"`
	// ConsentStale says why a GRANTED consent no longer covers the current disclosure
	// (codeprivacy.StaleProvider, ...), most significant first. Empty when covered, withdrawn,
	// never asked, or when there is no disclosure to compare with. Never null.
	ConsentStale []string `json:"consentStale"`
}

// fetchDisclosure asks the reason worker for the disclosure of its configured provider.
func (s *Store) fetchDisclosure(ctx context.Context) (*codeprivacy.Disclosure, string) {
	if s.reasonWorker == nil {
		return nil, "no reason worker is configured (PREFLIGHT_REASOND_URL), so code analysis is unavailable"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.reasonWorker.url+"/v1/code-disclosure", nil)
	if err != nil {
		return nil, "the reason worker address is not valid"
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resp, err := s.reasonWorker.client.Do(req.WithContext(ctx))
	if err != nil {
		return nil, "the reason worker is not reachable, so code analysis is unavailable"
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var body struct {
			Reason string `json:"reason"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		if body.Reason == "" {
			body.Reason = "the reason worker has no usable code-analysis provider"
		}
		return nil, body.Reason
	}
	var d codeprivacy.Disclosure
	if err := json.NewDecoder(resp.Body).Decode(&d); err != nil || d.Version == "" || d.Destination == "" {
		return nil, "the reason worker returned a disclosure that cannot be used"
	}
	return &d, ""
}

func (s *Store) codePrivacyState(ctx context.Context, sessionID string) (CodePrivacyState, error) {
	consent, err := s.GetConsent(sessionID)
	if err != nil {
		return CodePrivacyState{}, err
	}
	st := CodePrivacyState{ConsentStale: []string{}}
	if consent.DecidedAt != nil {
		st.Consent = &consent
	}
	d, why := s.fetchDisclosure(ctx)
	if d == nil {
		st.UnavailableReason = why
		return st, nil
	}
	st.Available, st.Disclosure, st.Covered, st.ConsentStale = true, d, consent.Allows(*d), consent.StaleAgainst(*d)
	return st, nil
}

// GetCodePrivacyHandler serves GET /sessions/{id}/code-privacy.
func GetCodePrivacyHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st, err := store.codePrivacyState(r.Context(), r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(st)
	}
}

// SetConsentHandler serves PUT /sessions/{id}/code-privacy/consent with
// {"granted": bool, "disclosureVersion": string}.
// Granting records the consent against the disclosure the worker reports RIGHT NOW (its
// provider, destination and wording version), so what the user agreed to is what a send is
// later checked against. The grant must name the disclosure version the user read: if that is
// not the one in force (or is missing) it is refused with 409 disclosure_changed, and the body
// carries the current disclosure so it can be shown and agreed to again. With no disclosure
// available, granting is refused: there is nothing to agree to.
// Withdrawing always works: disclosureVersion is ignored, and the withdrawal is recorded as a
// decision (granted: false), not deleted. It takes effect on the next send, which re-reads it.
func SetConsentHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Granted           *bool  `json:"granted"`
			DisclosureVersion string `json:"disclosureVersion"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil || body.Granted == nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", `server: body must be {"granted": true|false}`))
			return
		}
		id := r.PathValue("id")
		now := time.Now().UTC()
		c := codeprivacy.Consent{SessionID: id, Granted: false, DecidedAt: &now}
		if *body.Granted {
			d, why := store.fetchDisclosure(r.Context())
			if d == nil {
				writeError(w, newAPIError(http.StatusServiceUnavailable, "code_analysis_unavailable", "server: %s", why))
				return
			}
			if body.DisclosureVersion != d.Version {
				writeDisclosureChanged(w, *d)
				return
			}
			c.Granted, c.Provider, c.Destination, c.DisclosureVersion = true, d.Provider, d.Destination, d.Version
		} else if prev, err := store.GetConsent(id); err == nil {
			// Keep what had been agreed to on record; only the decision changes.
			c.Provider, c.Destination, c.DisclosureVersion = prev.Provider, prev.Destination, prev.DisclosureVersion
		}
		if err := store.SetConsent(c); err != nil {
			writeError(w, err)
			return
		}
		st, err := store.codePrivacyState(r.Context(), id)
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(st)
	}
}

// writeDisclosureChanged is the 409 for a grant made against a disclosure no longer in force.
// It is the usual error body plus the disclosure the user must read before agreeing again.
func writeDisclosureChanged(w http.ResponseWriter, d codeprivacy.Disclosure) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	json.NewEncoder(w).Encode(struct {
		errorBody
		Disclosure codeprivacy.Disclosure `json:"disclosure"`
	}{errorBody{Code: codeprivacy.CodeDisclosureChanged,
		Message: "server: what would be sent, or where, has changed since you read it. Read the current description and agree again"}, d})
}

// GetRun returns one sent-code run of a session. A run of another session is not found.
func (s *Store) GetRun(sessionID, runID string) (codeprivacy.SentRun, error) {
	var js string
	err := s.db.QueryRow(`SELECT run_json FROM code_runs WHERE session_id = ? AND run_id = ?`, sessionID, runID).Scan(&js)
	if errors.Is(err, sql.ErrNoRows) {
		return codeprivacy.SentRun{}, newAPIError(http.StatusNotFound, "run_not_found", "server: no sent-code run %q in this project", runID)
	}
	if err != nil {
		return codeprivacy.SentRun{}, err
	}
	var r codeprivacy.SentRun
	if err := json.Unmarshal([]byte(js), &r); err != nil {
		return codeprivacy.SentRun{}, err
	}
	if r.Snippets == nil {
		r.Snippets = []codeprivacy.SentSnippet{}
	}
	return r, nil
}

// ListCodeRunsHandler serves GET /sessions/{id}/code-privacy/runs: one summary per run, newest
// first, with counts but no code. The snippets are read per run from GetCodeRunHandler.
func ListCodeRunsHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		runs, err := store.ListRuns(r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		out := make([]codeprivacy.SentRunSummary, 0, len(runs))
		for _, run := range runs {
			out = append(out, run.Summary())
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
	}
}

// GetCodeRunHandler serves GET /sessions/{id}/code-privacy/runs/{runId}: one run with the
// snippets exactly as they were sent.
func GetCodeRunHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		run, err := store.GetRun(r.PathValue("id"), r.PathValue("runId"))
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(run)
	}
}
