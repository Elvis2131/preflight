package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// errorBody is PC-95's wire shape for every structured failure response: a stable
// Code a caller can switch on, plus the same human-readable Message this codebase's
// plain errors already produced (so grepping response text still works unchanged for
// an existing CLI/test caller — additive, not breaking).
type errorBody struct {
	Code    string `json:"error_code"`
	Message string `json:"message"`
}

// writeError responds with a structured {error_code, message} body and the right
// HTTP status when err is an *APIError; otherwise it falls back to the same generic
// 400-with-plain-text behavior every handler in this file used before PC-95, so any
// error site not yet classified into an APIError degrades to exactly today's
// behavior rather than a broken or misleading response.
func writeError(w http.ResponseWriter, err error) {
	var apiErr *APIError
	if errors.As(forCaller(err), &apiErr) {
		writeJSONStatus(w, apiErr.Status, errorBody{Code: apiErr.Code, Message: apiErr.Message})
		return
	}
	http.Error(w, err.Error(), http.StatusBadRequest)
}

func writeJSON(w http.ResponseWriter, v any) { writeJSONStatus(w, http.StatusOK, v) }

// writeJSONStatus encodes v before anything is sent, so a value that cannot be encoded reaches the caller
// as a 500 with a reason, never as a success with an empty body.
func writeJSONStatus(w http.ResponseWriter, code int, v any) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		writeError(w, errEncoding(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(buf.Bytes())
}

func errEncoding(err error) *APIError {
	return newAPIError(http.StatusInternalServerError, "encoding_failed", "server: the result could not be sent: %s", err)
}

// AssessHandler returns an http.HandlerFunc for POST /assess. It is a thin wrapper —
// decode request, call Assess, encode response — with zero assessment logic of its
// own, per this ticket's own Conversation: "MCP tools and HTTP routes must call
// identical underlying functions." See mcp.go's AssessTool for the other wrapper
// around the exact same Assess call.
func AssessHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		var req AssessRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}

		resp, err := Assess(store, req)
		if err != nil {
			writeError(w, err)
			return
		}

		writeJSON(w, resp)
	}
}

// SimulateHandler returns an http.HandlerFunc for POST /simulate (PC-82) — the same
// thin-wrapper discipline as AssessHandler: decode, call Simulate, encode, no logic
// of its own.
func SimulateHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		var req SimulateRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}

		resp, err := Simulate(store, req)
		if err != nil {
			writeError(w, err)
			return
		}

		writeJSON(w, resp)
	}
}

// AssessCanvasHandler returns an http.HandlerFunc for POST /sessions/{id}/canvas
// (PC-86) — registered with Go 1.22+'s pattern-matching ServeMux (see
// cmd/assessd/main.go), so SessionID comes from the URL path via r.PathValue, not the
// JSON body. Same thin-wrapper discipline as every other handler in this file.
func AssessCanvasHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req AssessCanvasRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}
		req.SessionID = r.PathValue("id")

		resp, err := AssessCanvas(store, req)
		if err != nil {
			writeError(w, err)
			return
		}

		writeJSON(w, resp)
	}
}

// WithCORS lets the workspace, which is served from another port, call this server from a browser. Any page may call it:
// this process holds no credentials, and a design can only be reached by its id. The projects, the settings and the samples
// are the exceptions. GET /projects names every id, the settings say where the language model is and which key the worker
// sends there, and GET /samples says where Preflight's folder is. Only a page from this same computer or host may use them.
func WithCORS(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowed := "*"
		if ownPagesOnly(r.URL.Path) {
			allowed = r.Header.Get("Origin")
			w.Header().Set("Vary", "Origin")
			if allowed != "" && !sameHost(allowed, r.Host) {
				writeJSONStatus(w, http.StatusForbidden, errorBody{Code: "other_origin", Message: "This page is not the workspace of this Preflight, so it cannot open or change its projects and settings."})
				return
			}
		}
		if allowed != "" {
			w.Header().Set("Access-Control-Allow-Origin", allowed)
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func ownPagesOnly(p string) bool {
	p = path.Clean("/"+p) + "/"
	return strings.HasPrefix(p, "/projects/") || strings.HasPrefix(p, "/settings/") || p == "/samples/"
}

// sameHost says that the page of an origin comes from the host a request was sent to, whatever the ports.
func sameHost(origin, host string) bool {
	page, err := url.Parse(origin)
	if err != nil || page.Hostname() == "" {
		return false
	}
	here := (&url.URL{Host: host}).Hostname()
	return strings.EqualFold(page.Hostname(), here) || thisComputer(page.Hostname()) && thisComputer(here)
}

func thisComputer(host string) bool {
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}
