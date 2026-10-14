package reason

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"

	"preflight/core"
)

// ExplainRequest is what the caller hands P2 for apply-error explanations: only errors that
// have no built-in explanation (applyerr.NeedsAI), each with the context an explanation may use.
type ExplainRequest struct {
	Errors []ErrorContext `json:"errors"`
}

// NewExplainErrorHandler serves POST /v1/explain-error for the reason worker (P2), the
// apply-error counterpart of NewAnnotateHandler. client is nil when no API key is
// configured: the handler answers 503 {"degraded":"no_api_key"}, never a crash (NFR-11).
// Otherwise it streams Server-Sent Events as each error is explained:
//
//	event: started      data: {"model": "...", "errors": N}   (sent immediately)
//	event: explanation  data: ErrorExplanation
//	event: rejected     data: ErrorRejection
//	event: done         data: {"model","explained","rejected","call_failures","usage"}
//
// The caller shows the raw error and the highlighted box first, from its own code, and
// merges these in as they arrive (applyerr.WithAIExplanation). Calls are serialised for the
// same reason as annotation: NVIDIA's free tier is rate-limited.
func NewExplainErrorHandler(client *Client) http.Handler {
	var mu sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		if client == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"degraded": "no_api_key", "reason": "the reason worker has no NVIDIA_API_KEY configured"})
			return
		}
		var req ExplainRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAnnotateBody)).Decode(&req); err != nil {
			http.Error(w, "invalid request body: "+err.Error(), http.StatusBadRequest)
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		mu.Lock()
		defer mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		send := func(event string, v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
			flusher.Flush()
		}
		send("started", map[string]any{"model": client.Model(), "errors": len(req.Errors)})

		var explained, rejected, callFailures int
		var usage Usage
		err := ExplainErrorsStream(r.Context(), client, req.Errors, func(e ErrorEvent) {
			usage.PromptTokens += e.Usage.PromptTokens
			usage.CompletionTokens += e.Usage.CompletionTokens
			usage.TotalTokens += e.Usage.TotalTokens
			switch {
			case e.Explanation != nil:
				explained++
				send("explanation", e.Explanation)
			case e.Rejection != nil:
				rejected++
				if e.Rejection.Kind == core.LLMRejectionCallFailed {
					callFailures++
				}
				send("rejected", e.Rejection)
			}
		})
		if err != nil {
			return // the caller went away
		}
		send("done", map[string]any{"model": client.Model(), "explained": explained, "rejected": rejected, "call_failures": callFailures, "usage": usage})
	})
}
