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
//   - A port is the caller's (stated), or one a declared journey already uses for the same hop or the same called
//     component, named with that journey. When nobody states one, the provider's documented default may be used: it is tagged assumed,
//     comes with its source, and the answer says it was used. With no single documented default the port is asked for, but
//     only when a port would settle the answer.
//   - Nothing is stored and the workload is not changed.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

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
	// NeedsPort is false when no port is checked on this hop, and NoPortReason says why.
	NeedsPort    bool   `json:"needs_port"`
	NoPortReason string `json:"no_port_reason,omitempty"`
	// PortQuestion asks for the port in a sentence, when nobody states one and the default depends on something the design
	// leaves open.
	PortQuestion string `json:"port_question,omitempty"`
	// NameLookup marks a hop into a DNS record: a name is looked up there, no traffic is sent to it.
	NameLookup bool `json:"name_lookup,omitempty"`
	// SuggestedPort is a port to pre-fill. SuggestedSource is stated when a declared journey already uses it for this hop,
	// or else for the component this hop calls (SuggestedFrom names the journey), and assumed when it is the documented default.
	SuggestedPort   int       `json:"suggested_port,omitempty"`
	SuggestedSource core.Kind `json:"suggested_source,omitempty"`
	SuggestedFrom   string    `json:"suggested_from,omitempty"`
	// DefaultPorts are the documented defaults of the end being called, with their sources.
	DefaultPorts []core.SuggestedPort `json:"default_ports,omitempty"`
}

// FlowPath is one candidate path.
type FlowPath struct {
	Nodes []string  `json:"nodes"`
	Hops  []FlowHop `json:"hops"`
}

// FlowPathsResponse is the answer to a paths request.
type FlowPathsResponse struct {
	Paths []FlowPath `json:"paths"`
	// Reason is set when no path is listed, and says why in the design's terms.
	Reason string `json:"reason,omitempty"`
	// PathsTruncated is present when the design draws more paths than are listed, or may.
	PathsTruncated *PathsTruncated `json:"paths_truncated,omitempty"`
	Provenance     core.Provenance `json:"provenance"`
}

// PathsTruncated says a list of paths was cut short.
type PathsTruncated struct {
	Shown int `json:"shown"`
	// Limit is the most paths ever listed.
	Limit int `json:"limit"`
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
	// PortSources says where each port came from, keyed like Ports.
	PortSources map[string]PortUsed `json:"port_sources"`
	// Assumptions names, in words, every port nobody stated.
	Assumptions []string `json:"assumptions,omitempty"`
	// PortsProvenance is stated when every port is the caller's, and assumed when any is a documented default.
	PortsProvenance core.Provenance `json:"ports_provenance"`
	Provenance      core.Provenance `json:"provenance"`
}

// PortUsed is one port of a checked flow. Source is stated (the caller's) or assumed (a documented default, with
// its evidence).
type PortUsed struct {
	Number     int                       `json:"number"`
	Protocol   string                    `json:"protocol"`
	Source     core.Kind                 `json:"source"`
	Evidence   []core.ConnectionEvidence `json:"evidence,omitempty"`
	Provenance core.Provenance           `json:"provenance"`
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

// hopPorts looks up the port of each hop of a path, nil for a hop into a DNS record. A record is not where the traffic
// comes from: the hop after it starts at the component before it.
func hopPorts(ir *core.IR, cat core.ServiceCatalogue, path []string) []*core.HopPort {
	out := make([]*core.HopPort, len(path))
	source := path[0]
	var lookups []string
	for i := 1; i < len(path); i++ {
		if isNameResolution(ir, path[i]) {
			lookups = append(lookups, path[i])
			continue
		}
		p := core.PortForConnection(ir, cat, source, path[i], lookups)
		out[i], source, lookups = &p, path[i], nil
	}
	return out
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

	cat, err := serviceCatalogue()
	if err != nil {
		return FlowPathsResponse{}, err
	}

	v.IR = core.WithDrawnCalls(v.IR, cat) // a call drawn through a private endpoint is a step from one service to the other

	// Ports the declared journeys already use, first declared wins: over one hop, and of one component, whoever calls it.
	type known struct {
		port int
		name string
	}
	over, called := map[[2]string]known{}, map[string]known{}
	for _, j := range v.Workload.Journeys {
		for i, p := range hopPorts(v.IR, cat, j.Path) {
			if p == nil {
				continue
			}
			k := known{port: j.PortForHop(j.Path[i]), name: j.Name}
			if hop := [2]string{j.Path[i-1], j.Path[i]}; over[hop].port == 0 {
				over[hop] = k
			}
			if callee := p.Callee(); callee != "" && called[callee].port == 0 {
				called[callee] = k
			}
		}
	}

	resp := FlowPathsResponse{Paths: []FlowPath{}, Provenance: core.NewProvenance(core.KindDerived, "server:flow-paths")}
	found, more := core.FindFlowPaths(v.IR, req.Start, req.End)
	for _, nodes := range found {
		fp := FlowPath{Nodes: nodes}
		ports := hopPorts(v.IR, cat, nodes)
		for i := 1; i < len(nodes); i++ {
			h := FlowHop{From: nodes[i-1], To: nodes[i]}
			switch p := ports[i]; {
			case p == nil:
				h.NameLookup, h.NoPortReason = true, "a name is looked up there, no traffic is sent to it"
			case !p.Needed:
				h.NoPortReason = p.WhyNot
			default:
				h.DefaultPorts = p.Defaults
				k := over[[2]string{h.From, h.To}]
				if k.port == 0 {
					k = called[p.Callee()]
				}
				if k.port > 0 {
					h.SuggestedPort, h.SuggestedSource, h.SuggestedFrom = k.port, core.KindStated, k.name
				} else if len(p.Defaults) == 1 {
					h.SuggestedPort, h.SuggestedSource = p.Defaults[0].Number, core.KindAssumed
				}
				if h.NeedsPort = h.SuggestedPort > 0 || p.WouldNotSettle == ""; !h.NeedsPort {
					h.NoPortReason = "a port would not settle this: " + p.WouldNotSettle
				} else if h.SuggestedPort == 0 && p.DependsOn != "" {
					h.PortQuestion = "Which port? " + p.DependsOn + "."
				}
			}
			fp.Hops = append(fp.Hops, h)
		}
		resp.Paths = append(resp.Paths, fp)
	}
	if more {
		resp.PathsTruncated = &PathsTruncated{Shown: len(resp.Paths), Limit: core.MaxFlowPaths}
	}
	switch {
	case len(resp.Paths) > 0:
	case more:
		resp.Reason = fmt.Sprintf("No path of up to %d components leads from %s to %s, but the design may draw a longer one. Pick a component in between and check the flow in two parts.", core.MaxFlowHops, req.Start, req.End)
	default:
		if parts := core.NetworkBetween(v.IR, req.Start, req.End); len(parts) > 0 {
			resp.Reason = fmt.Sprintf("The drawing leads from %s to %s only through parts of the network: %s. A path is checked from one service straight to the next, so this way was not checked. To have it checked, draw an arrow between the two services themselves.", req.Start, req.End, strings.Join(parts, ", "))
			break
		}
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
	cat, err := serviceCatalogue()
	if err != nil {
		return FlowCheckResponse{}, err
	}
	v.IR = core.WithDrawnCalls(v.IR, cat)
	if !core.IsFlowPath(v.IR, req.Path) {
		return FlowCheckResponse{}, newAPIError(http.StatusUnprocessableEntity, "not_a_drawn_path", "server: that is not a path the design draws, so no verdict can be given for it")
	}
	resp := FlowCheckResponse{Path: req.Path, Protocol: req.Protocol, Ports: map[string]int{}, PortSources: map[string]PortUsed{},
		PortsProvenance: core.NewProvenance(core.KindStated, "server:flow-check:ports"),
		Provenance:      core.NewProvenance(core.KindDerived, "server:flow-check")}
	// A hop that needs no port is listed with none, so it is never checked with another hop's.
	j := core.DeclaredJourney{ID: FlowCheckJourneyID, Name: "Checked flow", Path: req.Path, Protocol: req.Protocol, HopPorts: map[string]int{}}
	for i, known := range hopPorts(v.IR, cat, req.Path) {
		if known == nil {
			continue
		}
		dest := req.Path[i]
		used, err := portFor(dest, req, *known)
		if err != nil {
			return FlowCheckResponse{}, err
		}
		j.HopPorts[dest] = used.Number
		if used.Number == 0 {
			continue
		}
		resp.Ports[dest], resp.PortSources[dest] = used.Number, used
		if used.Source == core.KindAssumed {
			resp.Assumptions = append(resp.Assumptions, fmt.Sprintf("Port %d for the hop into %s was not stated. %s", used.Number, dest, used.Provenance.Reason))
			resp.PortsProvenance = core.NewProvenance(core.KindAssumed, "server:flow-check:ports").WithReason("not every port was stated; a documented default was used for the others")
		}
	}
	resp.Flow = core.ComputeJourneyFlow(v.IR, cat, j, nil)
	return resp, nil
}

// portFor picks the port of the hop into dest: the caller's, or the one default the provider documents for this
// protocol. A zero PortUsed means no port is checked there.
func portFor(dest string, req FlowCheckRequest, known core.HopPort) (PortUsed, error) {
	required := func(why string) error {
		return newAPIError(http.StatusBadRequest, "port_required", "server: enter a port (1-65535) for the hop into %s; %s", dest, why)
	}
	if p, ok := req.Ports[dest]; ok {
		if p < 1 || p > 65535 {
			return PortUsed{}, required(fmt.Sprintf("%d is not one", p))
		}
		return PortUsed{Number: p, Protocol: req.Protocol, Source: core.KindStated, Provenance: core.NewProvenance(core.KindStated, "server:flow-check:ports")}, nil
	}
	if !known.Needed {
		return PortUsed{}, nil
	}
	var fits []core.SuggestedPort
	var numbers []string
	for _, d := range known.Defaults {
		if d.Protocol == req.Protocol {
			fits = append(fits, d)
			numbers = append(numbers, strconv.Itoa(d.Number))
		}
	}
	switch {
	case len(fits) == 1:
		return PortUsed{Number: fits[0].Number, Protocol: fits[0].Protocol, Source: core.KindAssumed, Evidence: fits[0].Evidence, Provenance: fits[0].Provenance}, nil
	case len(fits) > 1:
		return PortUsed{}, required("the design does not state it, and more than one default is documented: " + strings.Join(numbers, ", "))
	case known.WouldNotSettle != "":
		return PortUsed{}, nil // the check says what stands in the way
	case known.DependsOn != "":
		return PortUsed{}, newAPIError(http.StatusBadRequest, "port_required", "server: Which port? %s, or enter the port for %s yourself.", known.DependsOn, dest)
	}
	return PortUsed{}, required("the design does not state it, and no documented default is known for it")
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
