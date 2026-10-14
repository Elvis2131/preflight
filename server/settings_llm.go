package server

// Settings: the language-model endpoint. The person chooses an OpenAI-compatible base URL, a model,
// and the NAME of the variable that holds that endpoint's key. The key itself is never typed here,
// stored, shown or logged: it lives in the reason worker's environment, and the worker re-checks every
// choice itself before using it (cmd/reasond/llm.go; the shared rules are in llmendpoint). P1 attaches
// the choice to its calls to the worker in the X-Preflight-LLM header.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"preflight/llmendpoint"
)

// LLMHeader is the header that carries the choice to the reason worker.
const LLMHeader = "X-Preflight-LLM"

const llmSettingKey = "llm"

// LLMSettings is what is stored: the choice, and nothing secret.
type LLMSettings = llmendpoint.Config

// LLMSettingsView is what the screen gets.
type LLMSettingsView struct {
	Settings LLMSettings `json:"settings"`
	// Kind is nvidia | local | custom; Destination where requests go.
	Kind        string `json:"kind"`
	Destination string `json:"destination"`
	// Default says what an empty setting means, so the screen can show it as a hint.
	DefaultBaseURL string `json:"defaultBaseUrl"`
	KeyEnvPrefix   string `json:"keyEnvPrefix"`
	// Notes are things worth knowing about this choice, in words.
	Notes []string `json:"notes,omitempty"`
}

// GetLLMSettings returns the stored choice, or the default. A stored value that no longer passes the
// rules is not used.
func (s *Store) GetLLMSettings() LLMSettings {
	raw, ok := s.getSetting(llmSettingKey)
	if !ok {
		return LLMSettings{}
	}
	var st LLMSettings
	if json.Unmarshal([]byte(raw), &st) != nil {
		return LLMSettings{}
	}
	norm, _, err := llmendpoint.Normalize(st)
	if err != nil {
		return LLMSettings{}
	}
	return norm
}

// SetLLMSettings validates and stores st.
func (s *Store) SetLLMSettings(st LLMSettings) (LLMSettings, error) {
	norm, _, err := llmendpoint.Normalize(st)
	if err != nil {
		return LLMSettings{}, newAPIError(http.StatusUnprocessableEntity, "invalid_llm_endpoint", "%s", err.Error())
	}
	b, _ := json.Marshal(norm)
	return norm, s.putSetting(llmSettingKey, string(b))
}

func llmView(st LLMSettings) LLMSettingsView {
	norm, kind, err := llmendpoint.Normalize(st)
	if err != nil {
		norm, kind = LLMSettings{}, llmendpoint.KindNVIDIA
	}
	v := LLMSettingsView{Settings: norm, Kind: string(kind), Destination: llmendpoint.DefaultBaseURL, DefaultBaseURL: llmendpoint.DefaultBaseURL, KeyEnvPrefix: llmendpoint.KeyEnvPrefix}
	if norm.BaseURL != "" {
		v.Destination = norm.BaseURL
	}
	switch kind {
	case llmendpoint.KindNVIDIA:
		v.Notes = append(v.Notes, "Uses the default provider's key, held by the reason worker and sent only to that provider.")
	case llmendpoint.KindLocal:
		v.Notes = append(v.Notes, "On this machine: code snippets and findings sent for analysis do not leave it.")
	case llmendpoint.KindCustom:
		v.Notes = append(v.Notes, "Findings, error text and (if you turn code analysis on) snippets of your code go to this address, over the internet, with the key from the variable you named.")
	}
	v.Notes = append(v.Notes, "Changing the endpoint turns code analysis off for projects that agreed to a different one: they are asked again.")
	return v
}

// llmHeaderTransport adds the stored choice to every request P1 makes to the reason worker.
type llmHeaderTransport struct {
	store *Store
	base  http.RoundTripper
}

func (t *llmHeaderTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if st := t.store.GetLLMSettings(); !st.IsDefault() {
		b, _ := json.Marshal(st)
		r = r.Clone(r.Context())
		r.Header.Set(LLMHeader, base64.StdEncoding.EncodeToString(b))
	}
	return t.base.RoundTrip(r)
}

// LLMCheck is the answer to "Test connection".
type LLMCheck struct {
	OK          bool   `json:"ok"`
	Kind        string `json:"kind,omitempty"`
	Destination string `json:"destination,omitempty"`
	Model       string `json:"model,omitempty"`
	Message     string `json:"message"`
}

func (s *Store) checkLLM(ctx context.Context) (LLMCheck, error) {
	if s.reasonWorker == nil {
		return LLMCheck{}, newAPIError(http.StatusServiceUnavailable, "reason_worker_unavailable", "server: no reason worker is configured (PREFLIGHT_REASOND_URL), so the endpoint cannot be tested")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.reasonWorker.url+"/v1/llm/check", bytes.NewReader([]byte("{}")))
	if err != nil {
		return LLMCheck{}, newAPIError(http.StatusServiceUnavailable, "reason_worker_unavailable", "server: the reason worker address is not valid")
	}
	req.Header.Set("Content-Type", "application/json")
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	resp, err := s.reasonWorker.client.Do(req.WithContext(ctx))
	if err != nil {
		return LLMCheck{}, newAPIError(http.StatusServiceUnavailable, "reason_worker_unavailable", "server: the reason worker is not reachable")
	}
	defer resp.Body.Close()
	var out LLMCheck
	if json.NewDecoder(resp.Body).Decode(&out) != nil {
		return LLMCheck{}, newAPIError(http.StatusBadGateway, "reason_worker_error", "server: the reason worker did not give a usable answer")
	}
	if resp.StatusCode == http.StatusBadRequest {
		out = LLMCheck{OK: false, Message: "The reason worker refused this endpoint setting."}
	}
	return out, nil
}

// GetLLMSettingsHandler serves GET /settings/llm.
func GetLLMSettingsHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSONStatus(w, http.StatusOK, llmView(store.GetLLMSettings()))
	}
}

// PutLLMSettingsHandler serves PUT /settings/llm with {"baseUrl","model","keyEnv"}.
func PutLLMSettingsHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in LLMSettings
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", `server: body must be {"baseUrl","model","keyEnv"}`))
			return
		}
		st, err := store.SetLLMSettings(in)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, llmView(st))
	}
}

// CheckLLMHandler serves POST /settings/llm/check: the endpoint as saved is tried with a tiny
// request that sends no user data.
func CheckLLMHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out, err := store.checkLLM(r.Context())
		if err != nil {
			writeError(w, err)
			return
		}
		out.Message = strings.TrimSpace(out.Message)
		writeJSONStatus(w, http.StatusOK, out)
	}
}
