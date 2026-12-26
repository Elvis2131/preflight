package server

// Check a flow you pick yourself (no declared journey). Two steps, both read-only over a stored version:
//
//	POST /sessions/{id}/flow/paths  start + end  ->  the connected path(s) the design draws between them
//	POST /sessions/{id}/flow/check  a path + ports -> the same per-hop verdict a declared journey gets
//
// Rules:
//   - Which connections exist comes from the design (core.FindFlowPaths); the browser never searches.
//   - The verdict is core.ComputeJourneyFlow, the engine declared journeys already use. Nothing about the
//     answer differs because the path was picked on the spot.
//   - A path the design does not draw is refused (core.IsFlowPath), so a verdict cannot be asked for a
//     route that does not exist.
//   - Ports are never guessed. They are the caller's (stated). A port can be pre-filled from a declared
//     journey that already uses the same destination, and says which one.
//   - Nothing is stored and the workload is not changed.

import (
	"encoding/json"
	"fmt"
	"net/http"

	"preflight/core"
)

// FlowPathsRequest is the body of POST /sessions/{id}/flow/paths.
type FlowPathsRequest struct {
	VersionNumber int    `json:"version_number"`
	Start         string `json:"start"`
	End           string `json:"end"`
}

// FlowHop is one connection on a path.
type FlowHop struct {
	From string `json:"from"`
	To   string `json:"to"`
	// NeedsPort is false for a hop into a DNS record: that is a name lookup, not traffic.
	NeedsPort bool `json:"needs_port"`
	// SuggestedPort/SuggestedFrom pre-fill a port a declared journey already uses for this destination.
	SuggestedPort int    `json:"suggested_port,omitempty"`
	SuggestedFrom string `json:"suggested_from,omitempty"`
}

// FlowPath is one candidate path.
type FlowPath struct {
	Nodes []string  `json:"nodes"`
	Hops  []FlowHop `json:"hops"`
}

// FlowPathsResponse is the answer to a paths request.
type FlowPathsResponse struct {
	Paths []FlowPath `json:"paths"`
	// Reason is set when there is no path, and says why in the design's terms.
	Reason     string          `json:"reason,omitempty"`
	Provenance core.Provenance `json:"provenance"`
}

// FlowCheckRequest is the body of POST /sessions/{id}/flow/check. Ports are keyed by a hop's destination.
type FlowCheckRequest struct {
	VersionNumber int            `json:"version_number"`
	Path          []string       `json:"path"`
	Protocol      string         `json:"protocol"`
	Ports         map[string]int `json:"ports"`
}

// FlowCheckResponse is the verdict for the chosen path.
type FlowCheckResponse struct {
	Path     []string       `json:"path"`
	Protocol string         `json:"protocol"`
	Ports    map[string]int `json:"ports"`
	// Flow is the same shape /simulate returns per declared journey, so the traffic replay reads it as is.
	Flow core.JourneyFlowResult `json:"flow"`
	// PortsProvenance is stated: the ports are the caller's input, echoed back.
	PortsProvenance core.Provenance `json:"ports_provenance"`
	Provenance      core.Provenance `json:"provenance"`
}

// FlowCheckJourneyID is the ID the checked flow carries in its result. It is never stored.
const FlowCheckJourneyID = "flow-check"

func (s *Store) flowVersion(sessionID string, n int) (StoredVersion, error) {
	if n < 1 {
		return StoredVersion{}, newAPIError(http.StatusBadRequest, "invalid_request_body", "server: version_number must be >= 1")
	}
	v, ok, err := s.GetVersion(sessionID, n)
	if err != nil {
		return StoredVersion{}, err
	}
	if !ok {
		return StoredVersion{}, newAPIError(http.StatusNotFound, "version_not_found", "server: no version %d for session %s — assess the design first", n, sessionID)
	}
	return v, nil
}

func isNameResolution(ir *core.IR, id string) bool {
	for _, n := range ir.Nodes {
		if n.ID == id {
			return n.RawAttributes["network_role"] == core.NetworkRoleNameResolution
		}
	}
	return false
}

func hasNode(ir *core.IR, id string) bool {
	for _, n := range ir.Nodes {
		if n.ID == id {
			return true
		}
	}
	return false
}

// FlowPaths proposes the connected path(s) between start and end.
func (s *Store) FlowPaths(sessionID string, req FlowPathsRequest) (FlowPathsResponse, error) {
	v, err := s.flowVersion(sessionID, req.VersionNumber)
	if err != nil {
		return FlowPathsResponse{}, err
	}
	if req.Start == "" || req.End == "" {
		return FlowPathsResponse{}, newAPIError(http.StatusBadRequest, "invalid_request_body", "server: start and end are required")
	}
	if req.Start == req.End {
		return FlowPathsResponse{}, newAPIError(http.StatusBadRequest, "invalid_request_body", "server: start and end must be different")
	}
	if req.End == core.JourneyInternetSentinel {
		return FlowPathsResponse{}, newAPIError(http.StatusBadRequest, "invalid_request_body", "server: the internet can be a start, not an end")
	}
	if !hasNode(v.IR, req.End) || (req.Start != core.JourneyInternetSentinel && !hasNode(v.IR, req.Start)) {
		return FlowPathsResponse{}, newAPIError(http.StatusUnprocessableEntity, "unknown_component", "server: start or end is not a component of this version")
	}

	// Ports a declared journey already uses, by destination, first declared wins.
	type known struct {
		port int
		name string
	}
	suggested := map[string]known{}
	for _, j := range v.Workload.Journeys {
		for _, dest := range j.Path[1:] {
			if _, ok := suggested[dest]; !ok {
				suggested[dest] = known{port: j.PortForHop(dest), name: j.Name}
			}
		}
	}

	resp := FlowPathsResponse{Paths: []FlowPath{}, Provenance: core.NewProvenance(core.KindDerived, "server:flow-paths")}
	for _, nodes := range core.FindFlowPaths(v.IR, req.Start, req.End) {
		fp := FlowPath{Nodes: nodes}
		for i := 1; i < len(nodes); i++ {
			h := FlowHop{From: nodes[i-1], To: nodes[i], NeedsPort: !isNameResolution(v.IR, nodes[i])}
			if k, ok := suggested[nodes[i]]; ok && h.NeedsPort && k.port > 0 {
				h.SuggestedPort, h.SuggestedFrom = k.port, k.name
			}
			fp.Hops = append(fp.Hops, h)
		}
		resp.Paths = append(resp.Paths, fp)
	}
	if len(resp.Paths) == 0 {
		resp.Reason = fmt.Sprintf("No connection is drawn from %s to %s. Traffic only follows connections in the design, in their direction, so add or reverse a connection if you expect one.", req.Start, req.End)
	}
	return resp, nil
}

// FlowCheck evaluates one chosen path.
func (s *Store) FlowCheck(sessionID string, req FlowCheckRequest) (FlowCheckResponse, error) {
	v, err := s.flowVersion(sessionID, req.VersionNumber)
	if err != nil {
		return FlowCheckResponse{}, err
	}
	if req.Protocol != "tcp" && req.Protocol != "udp" {
		return FlowCheckResponse{}, newAPIError(http.StatusBadRequest, "invalid_request_body", "server: protocol must be tcp or udp")
	}
	if !core.IsFlowPath(v.IR, req.Path) {
		return FlowCheckResponse{}, newAPIError(http.StatusUnprocessableEntity, "not_a_drawn_path", "server: that is not a path the design draws, so no verdict can be given for it")
	}
	ports := map[string]int{}
	for i := 1; i < len(req.Path); i++ {
		dest := req.Path[i]
		if isNameResolution(v.IR, dest) {
			continue
		}
		p, ok := req.Ports[dest]
		if !ok || p < 1 || p > 65535 {
			return FlowCheckResponse{}, newAPIError(http.StatusBadRequest, "port_required", "server: enter a port (1-65535) for the hop into %s; ports are never assumed", dest)
		}
		ports[dest] = p
	}
	first := 0
	for i := 1; i < len(req.Path) && first == 0; i++ {
		first = ports[req.Path[i]]
	}
	j := core.DeclaredJourney{ID: FlowCheckJourneyID, Name: "Checked flow", Path: req.Path, Protocol: req.Protocol, Port: first, HopPorts: ports}
	flow := core.ComputeJourneyFlow(v.IR, j, nil)
	return FlowCheckResponse{
		Path: req.Path, Protocol: req.Protocol, Ports: ports, Flow: flow,
		PortsProvenance: core.NewProvenance(core.KindStated, "server:flow-check:ports"),
		Provenance:      core.NewProvenance(core.KindDerived, "server:flow-check"),
	}, nil
}

func decodeFlowBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
		return false
	}
	return true
}

// FlowPathsHandler serves POST /sessions/{id}/flow/paths.
func FlowPathsHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req FlowPathsRequest
		if !decodeFlowBody(w, r, &req) {
			return
		}
		out, err := store.FlowPaths(r.PathValue("id"), req)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, out)
	}
}

// FlowCheckHandler serves POST /sessions/{id}/flow/check.
func FlowCheckHandler(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req FlowCheckRequest
		if !decodeFlowBody(w, r, &req) {
			return
		}
		out, err := store.FlowCheck(r.PathValue("id"), req)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, out)
	}
}
