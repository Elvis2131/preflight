package main

// Per-request language-model endpoint (settings panel). P1 sends the person's choice in the
// X-Preflight-LLM header (base64 JSON, see llmendpoint.Config). This worker is the one that holds the
// keys, so it NEVER trusts the header: it re-runs llmendpoint.Normalize, and it picks the key itself
// from its own environment (NVIDIA's only for NVIDIA's host, a PREFLIGHT_LLM_KEY_* variable for a
// custom one). No header means the defaults.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"sync"
	"time"

	"preflight/codeprivacy"
	codeprovider "preflight/codeprivacy/provider"
	"preflight/llmendpoint"
	"preflight/reason"
)

// LLMHeader carries the endpoint choice from P1.
const LLMHeader = "X-Preflight-LLM"

type llmServer struct {
	getenv       func(string) string
	defaultModel string
	reasoning    string
	mu           sync.Mutex
	sets         map[llmendpoint.Config]*llmSet
}

type llmSet struct {
	kind                 llmendpoint.Kind
	destination          string
	model                string
	client               *reason.Client
	annotate, explain    http.Handler
	disclosure, complete http.Handler
	check                http.Handler
	noKey                bool
}

func newLLMServer(getenv func(string) string, defaultModel, reasoning string) *llmServer {
	return &llmServer{getenv: getenv, defaultModel: defaultModel, reasoning: reasoning, sets: map[llmendpoint.Config]*llmSet{}}
}

func parseHeader(v string) (llmendpoint.Config, error) {
	if v == "" {
		return llmendpoint.Config{}, nil
	}
	raw, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return llmendpoint.Config{}, errors.New("the endpoint setting is not readable")
	}
	var c llmendpoint.Config
	if json.Unmarshal(raw, &c) != nil {
		return llmendpoint.Config{}, errors.New("the endpoint setting is not readable")
	}
	return c, nil
}

// forRequest returns the handlers for the endpoint this request names, building them once.
func (s *llmServer) forRequest(r *http.Request) (*llmSet, error) {
	c, err := parseHeader(r.Header.Get(LLMHeader))
	if err != nil {
		return nil, err
	}
	c, kind, err := llmendpoint.Normalize(c)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if set, ok := s.sets[c]; ok {
		return set, nil
	}
	set := s.build(c, kind)
	s.sets[c] = set
	return set, nil
}

func (s *llmServer) build(c llmendpoint.Config, kind llmendpoint.Kind) *llmSet {
	set := &llmSet{kind: kind}
	model := c.Model
	cfg := reason.Config{Model: model, Reasoning: reason.ReasoningDefault}
	pcfg := codeprovider.ConfigFromEnv(s.getenv, "", "", "")
	key := pickKey(s.getenv, c, kind)
	switch kind {
	case llmendpoint.KindNVIDIA:
		if model == "" {
			model = s.defaultModel
		}
		cfg = reason.Config{BaseURL: llmendpoint.DefaultBaseURL, APIKey: key, Model: model, Reasoning: reason.ProductReasoning(s.reasoning)}
		set.destination = llmendpoint.DefaultBaseURL
		pcfg = codeprovider.ConfigFromEnv(s.getenv, key, model, reason.ProductReasoning(s.reasoning))
	case llmendpoint.KindLocal:
		cfg = reason.Config{BaseURL: c.BaseURL, APIKey: key, Model: model, Reasoning: reason.ReasoningDefault}
		set.destination = c.BaseURL
		pcfg = codeprovider.Config{Kind: string(codeprivacy.ProviderLocal), LocalURL: c.BaseURL, LocalModel: model}
	case llmendpoint.KindCustom:
		cfg = reason.Config{BaseURL: c.BaseURL, APIKey: key, Model: model, Reasoning: reason.ReasoningDefault, OmitSampling: true}
		set.destination = c.BaseURL
		pcfg = codeprovider.Config{Kind: string(codeprivacy.ProviderCustom), CustomURL: c.BaseURL, CustomKey: key, CustomModel: model}
	}
	set.model = cfg.Model
	if client, err := reason.NewClient(cfg); err == nil {
		set.client = client
	} else {
		log.Printf("reasond (P2): language model endpoint %s (%s) is not usable: %v", set.destination, kind, err)
	}
	set.annotate = reason.NewAnnotateHandler(set.client)
	set.explain = reason.NewExplainErrorHandler(set.client)

	var disclosure *codeprivacy.Disclosure
	var disclosureErr error
	var complete codeprivacy.Provider
	if cp, d, err := codeprovider.New(pcfg); err != nil {
		disclosureErr = err
	} else {
		disclosure, complete = &d, cp
	}
	set.disclosure = codeprovider.NewDisclosureHandler(disclosure, disclosureErr)
	set.complete = codeprovider.NewCompleteHandler(complete)
	set.check = checkHandler(set)
	return set
}

// pickKey chooses the key for an endpoint from the worker's own environment. NVIDIA's key is used
// for NVIDIA's host and for nothing else; a custom endpoint gets only the variable Normalize
// accepted for it (PREFLIGHT_LLM_KEY_*); an endpoint on this machine needs none.
func pickKey(getenv func(string) string, c llmendpoint.Config, kind llmendpoint.Kind) string {
	switch kind {
	case llmendpoint.KindNVIDIA:
		return getenv(llmendpoint.DefaultKeyEnv)
	case llmendpoint.KindLocal:
		if c.KeyEnv != "" {
			return getenv(c.KeyEnv)
		}
		return "local"
	default:
		return getenv(c.KeyEnv)
	}
}

var httpStatusRE = regexp.MustCompile(`returned HTTP (\d{3})`)

// checkHandler answers POST /v1/llm/check: one tiny request that sends no user data, to see whether
// the endpoint, the model and the key work. Failures never repeat what the endpoint said (it may echo
// a request) or any key.
func checkHandler(set *llmSet) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		reply := func(code int, v map[string]any) {
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(v)
		}
		if r.Method != http.MethodPost {
			reply(http.StatusMethodNotAllowed, map[string]any{"error": "POST only"})
			return
		}
		base := map[string]any{"kind": string(set.kind), "destination": set.destination, "model": set.model}
		if set.client == nil {
			base["ok"], base["message"] = false, "No key is available to this endpoint: the reason worker does not have the environment variable it needs, or no model is set."
			reply(http.StatusOK, base)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		res, err := set.client.Chat(ctx, reason.Request{Messages: []reason.Message{{Role: "user", Content: "Reply with the single word: ok"}}, Temperature: 0, TopP: 1, MaxTokens: 256})
		if err != nil {
			// The error text is already key-redacted by the client. It goes to the worker's own log
			// only; the screen gets just the HTTP status, never what the endpoint said.
			log.Printf("reasond (P2): endpoint check failed for %s (%s): %v", set.destination, set.model, err)
			msg := "The endpoint did not answer a one-word test request. Check the address, the model name and that the key is valid."
			if m := httpStatusRE.FindStringSubmatch(err.Error()); m != nil {
				msg += " The endpoint replied with HTTP " + m[1] + "."
			}
			base["ok"], base["message"] = false, msg
			reply(http.StatusOK, base)
			return
		}
		base["ok"], base["message"] = true, "The endpoint answered a test request."
		_ = res
		reply(http.StatusOK, base)
	})
}

// route registers a handler that picks its endpoint per request.
func (s *llmServer) route(mux *http.ServeMux, path string, pick func(*llmSet) http.Handler) {
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		set, err := s.forRequest(r)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		pick(set).ServeHTTP(w, r)
	})
}
