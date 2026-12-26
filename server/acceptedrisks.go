// A person may live with the warning that a connection has no documented way (ADR-009). This file keeps those
// decisions and serves them. What can be accepted, and when it stops counting, is decided in core/accepted_risk.go.
// Stored versions are never changed: an acceptance is laid over a scorecard when it is read.
package server

import (
	"encoding/json"
	"math"
	"net/http"
	"time"

	"preflight/core"
)

// SaveAcceptedRisk keeps one decision, in place of an earlier one about the same finding.
func (s *Store) SaveAcceptedRisk(sessionID string, risk core.AcceptedRisk) error {
	b, err := json.Marshal(risk)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO accepted_risks (session_id, finding_id, risk_json) VALUES (?, ?, ?)
		ON CONFLICT(session_id, finding_id) DO UPDATE SET risk_json = excluded.risk_json`, sessionID, risk.FindingID, string(b))
	return err
}

// AcceptedRisks returns every decision of a session, sorted by finding, whether or not it still counts
// (core.AcceptanceOf says that for one connection). Never nil.
func (s *Store) AcceptedRisks(sessionID string) ([]core.AcceptedRisk, error) {
	rows, err := s.db.Query(`SELECT risk_json FROM accepted_risks WHERE session_id = ? ORDER BY finding_id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.AcceptedRisk{}
	for rows.Next() {
		var b string
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		var risk core.AcceptedRisk
		if err := json.Unmarshal([]byte(b), &risk); err != nil {
			return nil, err
		}
		out = append(out, risk)
	}
	return out, rows.Err()
}

// DeleteAcceptedRisk withdraws one decision; reports whether there was one.
func (s *Store) DeleteAcceptedRisk(sessionID, findingID string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM accepted_risks WHERE session_id = ? AND finding_id = ?`, sessionID, findingID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// withAcceptedRisks marks the accepted warnings of a scorecard, as of now.
func (s *Store) withAcceptedRisks(sessionID string, sc core.Scorecard) (core.Scorecard, error) {
	risks, err := s.AcceptedRisks(sessionID)
	if err != nil {
		return core.Scorecard{}, err
	}
	return core.ApplyAcceptedRisks(sc, risks, time.Now().UTC()), nil
}

// AcceptancesIn looks up the decision that still counts for an arrow as it is drawn now, in any version. A decision is
// about one finding, so the arrow's own finding ID finds it.
func (s *Store) AcceptancesIn(sessionID string) (func(core.ReviewedConnection) *core.Waiver, error) {
	risks, err := s.AcceptedRisks(sessionID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	return func(c core.ReviewedConnection) *core.Waiver {
		if r := core.AcceptedRiskFor(c.Status(), risks, math.MaxInt, now); r != nil {
			return &r.Waiver
		}
		return nil
	}, nil
}

// AcceptRiskRequest is a person's decision about one finding.
type AcceptRiskRequest struct {
	FindingID  string  `json:"finding_id" jsonschema:"required"`
	AcceptedBy string  `json:"accepted_by" jsonschema:"required,description=The name of the person who accepts the risk."`
	Reason     string  `json:"reason" jsonschema:"required"`
	ExpiresAt  *string `json:"expires_at,omitempty" jsonschema:"format=date-time,description=When it stops counting. Leave it out for no end."`
	// VersionNumber is the version the person is looking at.
	VersionNumber int `json:"version_number,omitempty" jsonschema:"description=The version whose warning is accepted. Leave it out for the latest."`
}

// AcceptedRiskState is a decision, and whether it still counts for the latest version.
type AcceptedRiskState struct {
	core.AcceptedRisk
	State core.RiskState `json:"state"`
	Why   string         `json:"why,omitempty"`
}

// AcceptRisk records a decision. Anything but the warning about one connection is refused, with the reason.
func AcceptRisk(store *Store, sessionID string, req AcceptRiskRequest) (AcceptedRiskState, error) {
	latest, err := latestVersion(store, sessionID)
	if err != nil {
		return AcceptedRiskState{}, err
	}
	version, ok := latest, latest.VersionNumber > 0
	if req.VersionNumber != 0 {
		if version, ok, err = store.GetVersion(sessionID, req.VersionNumber); err != nil {
			return AcceptedRiskState{}, err
		}
	}
	if !ok {
		return AcceptedRiskState{}, newAPIError(http.StatusNotFound, "version_not_found", "server: no version %d found for session %s", req.VersionNumber, sessionID)
	}
	refuse := func(why string) (AcceptedRiskState, error) {
		return AcceptedRiskState{}, newAPIError(http.StatusUnprocessableEntity, "cannot_accept_risk", "%s", why)
	}
	now := time.Now().UTC()
	risk, problem := core.AcceptConnectionRisk(version.Scorecard, core.Waiver{FindingID: req.FindingID, AcceptedBy: req.AcceptedBy,
		Reason: req.Reason, AcceptedAt: now.Format(time.RFC3339), ExpiresAt: req.ExpiresAt})
	if problem != "" {
		return refuse(problem)
	}
	if req.ExpiresAt != nil {
		end, err := time.Parse(time.RFC3339, *req.ExpiresAt)
		if err != nil {
			return refuse("Write the end as a date and time, like 2027-01-31T00:00:00Z.")
		}
		if !end.After(now) {
			return refuse("The end has already passed.")
		}
	}
	if err := store.SaveAcceptedRisk(sessionID, risk); err != nil {
		return AcceptedRiskState{}, err
	}
	return riskState(risk, latest, now), nil
}

func riskState(risk core.AcceptedRisk, latest StoredVersion, now time.Time) AcceptedRiskState {
	state, why := risk.StateFor(latest.Scorecard.Connections, latest.VersionNumber, now)
	return AcceptedRiskState{AcceptedRisk: risk, State: state, Why: why}
}

// latestVersion is a session's newest version, or the zero one when it has none.
func latestVersion(store *Store, sessionID string) (StoredVersion, error) {
	exists, err := store.SessionExists(sessionID)
	if err != nil {
		return StoredVersion{}, err
	}
	if !exists {
		return StoredVersion{}, newAPIError(http.StatusNotFound, "session_not_found", "server: no session %s found", sessionID)
	}
	latest, _, err := store.LatestVersion(sessionID)
	return latest, err
}

// AcceptRiskHandler serves PUT /sessions/{id}/accepted-risks.
func AcceptRiskHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req AcceptRiskRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)) // a name and a reason, shown wherever the warning is
		dec.DisallowUnknownFields()                                    // a misspelt end date must not turn into no end
		if err := dec.Decode(&req); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err))
			return
		}
		out, err := AcceptRisk(store, r.PathValue("id"), req)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, out)
	}
}

// ListAcceptedRisksHandler serves GET /sessions/{id}/accepted-risks: every decision, including the ones that no longer
// count and why.
func ListAcceptedRisksHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		latest, err := latestVersion(store, r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		risks, err := store.AcceptedRisks(r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		out := []AcceptedRiskState{}
		for _, risk := range risks {
			out = append(out, riskState(risk, latest, time.Now().UTC()))
		}
		writeJSON(w, out)
	}
}

// WithdrawAcceptedRiskHandler serves DELETE /sessions/{id}/accepted-risks?finding_id=... The ID is not in the path
// because it can hold a slash.
func WithdrawAcceptedRiskHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, finding := r.PathValue("id"), r.URL.Query().Get("finding_id")
		ok, err := store.DeleteAcceptedRisk(id, finding)
		if err != nil {
			writeError(w, err)
			return
		}
		if !ok {
			writeError(w, newAPIError(http.StatusNotFound, "accepted_risk_not_found", "server: no accepted risk for finding %q in session %s", finding, id))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// acceptedRisksOpenAPI documents the three methods in /openapi.json.
func acceptedRisksOpenAPI() map[string]any {
	answer := func(description string, v any) map[string]any {
		return map[string]any{"description": description, "content": map[string]any{"application/json": map[string]any{"schema": reflectSchema(v)}}}
	}
	session := map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}, "description": "Session ID."}
	noSession := answer("No such session (error_code: session_not_found)", errorBody{})
	return map[string]any{
		"get": map[string]any{
			"summary":     "List the connection warnings a person has accepted",
			"description": "Every decision of the session, including the ones that no longer count, with why. A decision stops counting when it expires, or when the services, their settings or the answer of that connection change.",
			"parameters":  []any{session},
			"responses":   map[string]any{"200": answer("The decisions, sorted by finding. An empty list when there are none.", []AcceptedRiskState{}), "404": noSession},
		},
		"put": map[string]any{
			"summary":     "Accept the warning that one connection has no documented way",
			"description": "A person's decision, with their name and a reason. It is not offered to agents. The warning stays in the findings, the scorecard and the report, marked as accepted. It is never a pass.",
			"parameters":  []any{session},
			"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": reflectSchema(AcceptRiskRequest{})}}},
			"responses": map[string]any{
				"200": answer("Accepted", AcceptedRiskState{}),
				"400": answer("Malformed request body, or a field nobody knows (error_code: invalid_request_body)", errorBody{}),
				"404": answer("No such session (error_code: session_not_found) or version (error_code: version_not_found)", errorBody{}),
				"422": answer("This finding cannot be accepted, or the name, the reason or the end date is missing or wrong. The message says which (error_code: cannot_accept_risk).", errorBody{}),
			},
		},
		"delete": map[string]any{
			"summary": "Withdraw an accepted risk",
			"parameters": []any{session, map[string]any{"name": "finding_id", "in": "query", "required": true,
				"schema": map[string]any{"type": "string"}, "description": "The finding whose acceptance is withdrawn."}},
			"responses": map[string]any{"204": map[string]any{"description": "Withdrawn"},
				"404": answer("There is no such decision (error_code: accepted_risk_not_found)", errorBody{})},
		},
	}
}
