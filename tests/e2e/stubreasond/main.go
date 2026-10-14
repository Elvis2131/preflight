// Command stubreasond is a STAND-IN reason worker (P2) for the browser e2e suite: it speaks the
// same SSE protocol as cmd/reasond but needs no API key and no network, and it writes canned
// narratives so the Analyze/report flows can be exercised against a real assessd. It is NOT the
// reason worker and makes no claim about model quality (that is cmd/reason-eval's job).
//
// Behaviour is switched at runtime by the contents of a control file (path in STUB_CONTROL):
// "ok" (default) streams one annotation per finding; "nokey" answers 503 degraded.
package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"preflight/codeprivacy"
	"preflight/core"
)

func main() {
	port := os.Getenv("PREFLIGHT_REASOND_PORT")
	if port == "" {
		port = "8098"
	}
	control := os.Getenv("STUB_CONTROL")
	mode := func() string {
		if control == "" {
			return "ok"
		}
		b, err := os.ReadFile(control)
		if err != nil {
			return "ok"
		}
		return strings.TrimSpace(string(b))
	}

	http.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "stubreasond: ok") })
	// PC-170: the stand-in's code-analysis disclosure. Like annotate, it answers 503 in "nokey" mode.
	http.HandleFunc("/v1/code-disclosure", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if mode() == "nokey" {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"degraded":"no_provider","reason":"code analysis is unavailable: no NVIDIA_API_KEY is configured"}`))
			return
		}
		json.NewEncoder(w).Encode(codeprivacy.Disclosure{
			Version: "stub-1", Provider: codeprivacy.ProviderNVIDIA, Destination: "https://stub.invalid/v1", LeavesMachine: true,
			WillSend:  []string{"STUB: short snippets of your code, each chosen for one question."},
			NeverSent: []string{"STUB: your whole repository.", "STUB: a secret with no label and no recognisable format cannot be recognised and would be sent as it is."},
		})
	})
	// PC-171: the courier the gate sends scrubbed snippets through. The stand-in "model" answers
	// with one hypothesis that cites the first line of the first snippet it was sent (and one that
	// cites a file it was never sent, which the real citation check must reject). The gate,
	// selection and citation check in front of it are the product's own.
	http.HandleFunc("/v1/complete-code", func(w http.ResponseWriter, r *http.Request) {
		if mode() == "nokey" {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"degraded":"no_provider"}`))
			return
		}
		var req codeprivacy.ProviderRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Snippets) == 0 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		s0 := req.Snippets[0]
		pattern, title := "no_circuit_breaker", "STUB: dependency calls are not guarded"
		for _, sn := range req.Snippets {
			// A connection pool in the code: the stand-in suspects it is oversized (PC-175's load test judges that).
			if strings.Contains(sn.Purpose, "connection pool") {
				s0, pattern, title = sn, "oversized_pool", "STUB: the connection pool may be oversized"
				break
			}
		}
		for _, sn := range req.Snippets {
			if pattern != "no_circuit_breaker" {
				break
			}
			// An outbound call in the code: the stand-in suspects it has no timeout (PC-174's fault test judges that).
			if strings.Contains(sn.Purpose, "outbound call") {
				s0, pattern, title = sn, "no_timeout", "STUB: the call to AWS may have no timeout"
				break
			}
		}
		answer, _ := json.Marshal(map[string]any{"hypotheses": []any{
			map[string]any{"pattern": pattern, "title": title, "explanation": "STUB explanation for " + s0.Path + ".",
				"citations": []any{map[string]any{"path": s0.Path, "start_line": s0.StartLine, "end_line": s0.StartLine}}},
			map[string]any{"pattern": "no_timeout", "title": "STUB: invented citation", "explanation": "STUB.",
				"citations": []any{map[string]any{"path": "does/not/exist.py", "start_line": 1, "end_line": 2}}},
		}})
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"answer": string(answer)})
	})
	// Settings (language-model endpoint): the stand-in echoes the endpoint choice P1 sent in the
	// X-Preflight-LLM header, so the browser spec can see the choice really reached the worker. The
	// real validation and the real test request are cmd/reasond's, tested in Go.
	http.HandleFunc("/v1/llm/check", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		out := map[string]any{"ok": true, "kind": "nvidia", "destination": "https://stub-default.invalid/v1", "model": "stub-model", "message": "STUB: the endpoint answered a test request."}
		if h := r.Header.Get("X-Preflight-LLM"); h != "" {
			raw, err := base64.StdEncoding.DecodeString(h)
			var c struct{ BaseURL, Model, KeyEnv string }
			if err != nil || json.Unmarshal(raw, &c) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			out["kind"], out["destination"], out["model"] = "custom", c.BaseURL, c.Model
		}
		json.NewEncoder(w).Encode(out)
	})
	http.HandleFunc("/v1/annotate", func(w http.ResponseWriter, r *http.Request) {
		if mode() == "nokey" {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"degraded":"no_api_key"}`))
			return
		}
		var req struct{ Findings []core.Finding }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		send := func(ev string, v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev, b)
			fl.Flush()
		}
		send("started", map[string]any{"model": "stub", "findings": len(req.Findings)})
		for _, f := range req.Findings {
			time.Sleep(120 * time.Millisecond) // visible streaming
			cite := f.Dimensions.AffectedComponents[0]
			send("annotation", core.LLMAnnotation{
				FindingID: f.ID, Narrative: "STUB narrative for " + f.ID, CitedEvidence: []string{cite},
				Provenance: core.NewProvenance(core.KindLLMReasoned, "stubreasond").WithReason("cites " + cite),
			})
		}
		send("done", map[string]any{})
	})
	log.Printf("stubreasond listening on :%s", port)
	log.Fatal(http.ListenAndServe(":"+port, nil))
}
