package locallab

// The connection test for a Floci server the user named (PC-181): POST /v1/floci/check on the
// runner (P3). P1 makes no external calls, so the Settings screen's "Test connection" reaches
// the server through here. It runs exactly the checks the lab runs before any tofu command: the
// shared address rules, one reachability probe, then the identity check (the pinned Floci version
// and Floci's STS account). It sends only what those checks send: a GET of /_floci/health and an
// unsigned STS GetCallerIdentity with the dummy key, and nothing from any design.
//
// The runner listens on loopback only. As a second barrier against a web page in the user's
// browser posting to it, a request must be JSON with a custom header; a browser cannot send either
// cross-origin without a preflight, and this handler sends no CORS headers, so it never approves one.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"preflight/validate"
)

// RunnerHeader must be present, with value "1", on a check request.
const RunnerHeader = "X-Preflight-Runner"

// CheckRequest is the body of POST /v1/floci/check.
type CheckRequest struct {
	Endpoint string `json:"endpoint"`
}

// CheckResult is the answer. OK false is a normal outcome (the server is not usable), not an HTTP error.
type CheckResult struct {
	OK bool `json:"ok"`
	// Layer says which check refused: "endpoint" (the address itself), "reachability" or "identity".
	Layer        string `json:"layer,omitempty"`
	Message      string `json:"message"`
	FlociVersion string `json:"flociVersion,omitempty"`
}

// CheckFloci runs the checks against endpoint and says what it found.
func CheckFloci(ctx context.Context, client *http.Client, endpoint string) CheckResult {
	u, err := CheckEndpointFor(endpoint, true)
	if err != nil {
		var g *GuardError
		if errors.As(err, &g) {
			return CheckResult{Layer: g.Layer, Message: g.Reason}
		}
		return CheckResult{Layer: "endpoint", Message: "That address cannot be used."}
	}
	if err := reachable(ctx, client, u.String()); err != nil {
		return CheckResult{Layer: "reachability", Message: unreachableReason(u.Host, err)}
	}
	if err := VerifyIdentityFor(ctx, client, u.String(), validate.FlociVersion(), true); err != nil {
		var g *GuardError
		if errors.As(err, &g) {
			return CheckResult{Layer: g.Layer, Message: g.Reason}
		}
		return CheckResult{Layer: "identity", Message: "The server did not identify itself as Floci."}
	}
	return CheckResult{OK: true, FlociVersion: validate.FlociVersion(), Message: "Connected: this is Floci " + validate.FlociVersion() + "."}
}

// NewCheckHandler serves POST /v1/floci/check.
func NewCheckHandler(client *http.Client) http.Handler {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get(RunnerHeader) != "1" {
			http.Error(w, "missing "+RunnerHeader, http.StatusForbidden)
			return
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
			return
		}
		var req CheckRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
			http.Error(w, "body must be {\"endpoint\": \"...\"}", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(CheckFloci(ctx, client, req.Endpoint))
	})
}
