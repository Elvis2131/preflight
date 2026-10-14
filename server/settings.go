// This file is PC-181's P1 half: the user's Floci setting, stored here, and the endpoints the
// Settings screen uses. P1 stores what the user chose and shape-checks it with the same rules
// P3 applies again when it is used (providers/aws.NormalizeFlociEndpoint). P1 never contacts
// the Floci server: "Test connection" is passed to the runner (P3) over HTTP by URL, the same way
// P1 reaches the reason worker, and P1 holds no credentials either way.
package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	awsprovider "preflight/providers/aws"
)

// Floci modes.
const (
	// FlociManaged: Preflight starts a Floci container on this machine itself (the default).
	FlociManaged = "managed"
	// FlociExternal: Preflight uses a Floci server the user named.
	FlociExternal = "external"
)

// FlociSettings is the user's choice of where Floci runs.
type FlociSettings struct {
	Mode string `json:"mode"`
	// Endpoint is the normalised address of the server (scheme://host:port); empty when managed.
	Endpoint string `json:"endpoint,omitempty"`
	// Warnings are things worth knowing about this choice, in words. Computed, never stored.
	Warnings []string `json:"warnings,omitempty"`
}

func (s *Store) migrateSettings() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS settings (
	key        TEXT PRIMARY KEY,
	value_json TEXT NOT NULL,
	updated_at TEXT NOT NULL
)`)
	if err != nil {
		return err
	}
	return nil
}

const flociSettingKey = "floci"

// GetFlociSettings returns the stored setting, or managed if none was ever saved.
func (s *Store) GetFlociSettings() (FlociSettings, error) {
	var js string
	err := s.db.QueryRow(`SELECT value_json FROM settings WHERE key = ?`, flociSettingKey).Scan(&js)
	if errors.Is(err, sql.ErrNoRows) {
		return FlociSettings{Mode: FlociManaged}, nil
	}
	if err != nil {
		return FlociSettings{}, err
	}
	var st FlociSettings
	if json.Unmarshal([]byte(js), &st) != nil || (st.Mode != FlociManaged && st.Mode != FlociExternal) {
		return FlociSettings{Mode: FlociManaged}, nil // an unreadable value never turns external on
	}
	// Re-check what was stored: a value that no longer passes the rules is not used.
	if st.Mode == FlociExternal {
		norm, err := awsprovider.NormalizeFlociEndpoint(st.Endpoint)
		if err != nil {
			return FlociSettings{Mode: FlociManaged}, nil
		}
		st.Endpoint = norm
	} else {
		st.Endpoint = ""
	}
	return st, nil
}

// SetFlociSettings validates and stores st. The endpoint is normalised; an invalid one is an error
// carrying the reason in words (*awsprovider.FlociEndpointError).
func (s *Store) SetFlociSettings(st FlociSettings) (FlociSettings, error) {
	switch st.Mode {
	case FlociManaged:
		st = FlociSettings{Mode: FlociManaged}
	case FlociExternal:
		norm, err := awsprovider.NormalizeFlociEndpoint(st.Endpoint)
		if err != nil {
			return FlociSettings{}, err
		}
		st = FlociSettings{Mode: FlociExternal, Endpoint: norm}
	default:
		return FlociSettings{}, &awsprovider.FlociEndpointError{Reason: `Choose "managed" or "external".`}
	}
	b, _ := json.Marshal(st)
	_, err := s.db.Exec(`INSERT INTO settings (key, value_json, updated_at) VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json, updated_at=excluded.updated_at`,
		flociSettingKey, string(b), time.Now().UTC().Format(time.RFC3339Nano))
	return st, err
}

// flociWarnings are the things worth knowing about a setting.
func flociWarnings(st FlociSettings) []string {
	if st.Mode != FlociExternal {
		return nil
	}
	w := []string{
		"The local-coverage badges describe the Floci that Preflight starts itself. A different server may support more or less, for example if it can run databases in containers.",
		"A Floci server holds one environment at a time, so a rebuild removes the previous environment first instead of keeping it until the new one is ready.",
	}
	if awsprovider.FlociEndpointIsLoopback(st.Endpoint) {
		w = append(w, "This address is on this machine. Inside an app's container, localhost is the container itself, so apps started by Preflight cannot reach it. Use an address the containers can reach, such as host.docker.internal or this machine's network address.")
	}
	return w
}

// ---- the runner (P3) client ------------------------------------------------------

// RunnerClient is P1's handle on the runner. Configured by URL only.
type RunnerClient struct {
	url    string
	client *http.Client
}

// AttachRunner points this Store at the runner (cmd/assessd reads PREFLIGHT_RUNNERD_URL).
// Optional: with none attached, "Test connection" answers that it is unavailable and nothing else changes.
func (s *Store) AttachRunner(url string) {
	s.runner = &RunnerClient{url: strings.TrimRight(url, "/"), client: &http.Client{Timeout: 20 * time.Second}}
}

// FlociCheck is the answer to "Test connection".
type FlociCheck struct {
	OK           bool   `json:"ok"`
	Managed      bool   `json:"managed,omitempty"`
	Layer        string `json:"layer,omitempty"`
	Message      string `json:"message"`
	FlociVersion string `json:"flociVersion,omitempty"`
}

func (s *Store) checkFloci(ctx context.Context, endpoint string) (FlociCheck, error) {
	if s.runner == nil {
		return FlociCheck{}, newAPIError(http.StatusServiceUnavailable, "runner_unavailable",
			"server: the connection test needs the runner (PREFLIGHT_RUNNERD_URL is not set), and P1 makes no external calls itself")
	}
	body, _ := json.Marshal(map[string]string{"endpoint": endpoint})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.runner.url+"/v1/floci/check", bytes.NewReader(body))
	if err != nil {
		return FlociCheck{}, newAPIError(http.StatusServiceUnavailable, "runner_unavailable", "server: the runner address is not valid")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Preflight-Runner", "1")
	resp, err := s.runner.client.Do(req)
	if err != nil {
		return FlociCheck{}, newAPIError(http.StatusServiceUnavailable, "runner_unavailable", "server: the runner is not reachable, so the connection cannot be tested")
	}
	defer resp.Body.Close()
	var out FlociCheck
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&out) != nil {
		return FlociCheck{}, newAPIError(http.StatusBadGateway, "runner_error", "server: the runner did not give a usable answer")
	}
	return out, nil
}

// ---- handlers --------------------------------------------------------------------

func writeFlociSettings(w http.ResponseWriter, st FlociSettings) {
	st.Warnings = flociWarnings(st)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(st)
}

// GetFlociSettingsHandler serves GET /settings/floci.
func GetFlociSettingsHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st, err := store.GetFlociSettings()
		if err != nil {
			writeError(w, err)
			return
		}
		writeFlociSettings(w, st)
	}
}

// flociEndpointError turns an address refusal into a 422 the screen can show.
func flociEndpointError(err error) error {
	var fe *awsprovider.FlociEndpointError
	if errors.As(err, &fe) {
		return newAPIError(http.StatusUnprocessableEntity, "invalid_floci_endpoint", "%s", fe.Reason)
	}
	return err
}

// PutFlociSettingsHandler serves PUT /settings/floci with {"mode","endpoint"}.
func PutFlociSettingsHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in FlociSettings
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", `server: body must be {"mode":"managed"|"external","endpoint":"..."}`))
			return
		}
		st, err := store.SetFlociSettings(in)
		if err != nil {
			writeError(w, flociEndpointError(err))
			return
		}
		writeFlociSettings(w, st)
	}
}

// CheckFlociHandler serves POST /settings/floci/check. The body may name an endpoint to test
// before it is saved; with none, the saved external endpoint is tested. A managed setting has
// nothing to test. The address is shape-checked here first, so an AWS address is refused
// without the runner (or anything else) ever being asked to contact it.
func CheckFlociHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Endpoint string `json:"endpoint"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in)
		endpoint := in.Endpoint
		if strings.TrimSpace(endpoint) == "" {
			st, err := store.GetFlociSettings()
			if err != nil {
				writeError(w, err)
				return
			}
			if st.Mode != FlociExternal {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(FlociCheck{OK: true, Managed: true, Message: "Preflight starts Floci on this machine itself, so there is no server to test."})
				return
			}
			endpoint = st.Endpoint
		}
		norm, err := awsprovider.NormalizeFlociEndpoint(endpoint)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			var fe *awsprovider.FlociEndpointError
			msg := "That address cannot be used."
			if errors.As(err, &fe) {
				msg = fe.Reason
			}
			json.NewEncoder(w).Encode(FlociCheck{Layer: "endpoint", Message: msg})
			return
		}
		res, err := store.checkFloci(r.Context(), norm)
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(res)
	}
}
