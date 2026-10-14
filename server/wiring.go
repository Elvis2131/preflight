// This file is PC-169's P1 half: the wiring PREVIEW. Given a design (and, once the local
// environment has been applied, its outputs) it says which environment variables each linked
// app container gets, so the inspector can show the wiring before and after a build. It is a
// pure function of its input (generate.PlanWiring); P1 starts nothing and reads no environment.
package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"preflight/core"
	"preflight/generate"
	awsprovider "preflight/providers/aws"
)

// DefaultWiringEndpoint is where an app container reaches Floci: the alias the local lab gives
// the Floci container on the apps' Docker network.
const DefaultWiringEndpoint = "http://floci:4566"

// WiringRequest is POST /canvas/wiring. Outputs is omitted before the environment exists.
type WiringRequest struct {
	Canvas  core.CanvasDocument `json:"canvas"`
	Outputs map[string]string   `json:"outputs,omitempty"`
	Region  string              `json:"region,omitempty"`
}

// PlanCanvasWiring validates the design's app links and plans their wiring against the managed
// Floci's in-network address.
func PlanCanvasWiring(req WiringRequest) ([]generate.AppWiring, error) {
	return PlanCanvasWiringFor(req, DefaultWiringEndpoint, nil)
}

// PlanCanvasWiringFor is PlanCanvasWiring for a given Floci address (the one apps will use) and
// any warnings to attach to every app's plan.
func PlanCanvasWiringFor(req WiringRequest, endpoint string, warnings []string) ([]generate.AppWiring, error) {
	if violations := core.ValidateCanvasAppLinks(req.Canvas); len(violations) > 0 {
		msgs := make([]string, len(violations))
		for i, v := range violations {
			msgs[i] = v.String()
		}
		return nil, newAPIError(http.StatusUnprocessableEntity, "invalid_app_link",
			"server: invalid app link (%d violation(s)): %s", len(violations), strings.Join(msgs, "; "))
	}
	registry, err := loadMergedRegistry()
	if err != nil {
		return nil, err
	}
	// generate.Generate is pure; it is asked only for the node -> resource address map.
	bundle, err := generate.Generate(req.Canvas, registry)
	if err != nil {
		return nil, newAPIError(http.StatusUnprocessableEntity, "invalid_canvas", "server: %s", err)
	}
	out := generate.PlanWiring(req.Canvas, bundle, req.Outputs, generate.WiringEnv{Endpoint: endpoint, Region: req.Region})
	if out == nil {
		out = []generate.AppWiring{}
	}
	for i := range out {
		out[i].Warnings = append(out[i].Warnings, warnings...)
	}
	return out, nil
}

// WiringHandler serves POST /canvas/wiring. Apps are told the address of the Floci the user
// configured (PC-181): the managed one's in-network alias by default, or the named server.
func WiringHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req WiringRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}
		endpoint, warnings := DefaultWiringEndpoint, []string(nil)
		if store != nil {
			if st, err := store.GetFlociSettings(); err == nil && st.Mode == FlociExternal {
				endpoint = st.Endpoint
				if awsprovider.FlociEndpointIsLoopback(st.Endpoint) {
					warnings = append(warnings, "The Floci address is on this machine. Inside this app's container, localhost is the container itself, so the app cannot reach it. Change the address in Settings to one the container can reach.")
				}
			}
		}
		plan, err := PlanCanvasWiringFor(req, endpoint, warnings)
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(plan)
	}
}
