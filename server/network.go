package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"

	"preflight/core"
	"preflight/ingest"
	"preflight/providers/aws"
)

// The network of a design while it is drawn: the regions and zones to choose from, a free range for a new part, a
// network to begin with, and what is wrong with the one that is there. The rules are core's and the facts the
// provider's; nothing here is stored.

// networkFacts is what the provider says about networks, read once.
var networkFacts = sync.OnceValues(func() (core.NetworkFacts, error) {
	data, err := aws.LoadNetwork()
	if err != nil {
		return core.NetworkFacts{}, fmt.Errorf("server: %w", err)
	}
	return data.NetworkFacts, nil
})

// designProblems is what is wrong with a drawn design, the same while drawing and when testing.
func designProblems(doc core.CanvasDocument, w *core.Workload) ([]core.DesignProblem, *core.DesignFix, error) {
	finder, err := problemFinder()
	if err != nil {
		return nil, nil, err
	}
	var workload core.Workload
	if w != nil {
		workload = *w
	}
	problems, fixAll := finder.Find(doc, workload)
	return problems, fixAll, nil
}

var problemFinder = sync.OnceValues(func() (core.ProblemFinder, error) {
	facts, err := networkFacts()
	if err != nil {
		return core.ProblemFinder{}, err
	}
	registry, err := loadMergedRegistry()
	if err != nil {
		return core.ProblemFinder{}, err
	}
	services, err := serviceCatalogue()
	if err != nil {
		return core.ProblemFinder{}, err
	}
	return core.ProblemFinder{Facts: facts, Services: services, Endpoints: privateEndpoints{registry, services}, Read: func(doc core.CanvasDocument) *core.IR {
		return ingest.DeriveCanvasIR(doc, registry)
	}}, nil
})

// RegionsResponse is the answer of GET /catalog/regions.
type RegionsResponse struct {
	Regions []core.Region           `json:"regions"`
	Source  core.ConnectionEvidence `json:"source"`
}

// ListRegionsHandler serves GET /catalog/regions.
func ListRegionsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		facts, err := networkFacts()
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, RegionsResponse{Regions: facts.Regions, Source: facts.RegionSource})
	}
}

// NextRangeRequest is the body of POST /canvas/next-range.
type NextRangeRequest struct {
	Canvas   core.CanvasDocument `json:"canvas"`
	Workload *core.Workload      `json:"workload,omitempty" jsonschema:"description=For the project's regions and its range. It may be incomplete."`
	Kind     string              `json:"kind" jsonschema:"enum=vpc,enum=subnet"`
	// VPCID is the VPC a subnet is for. It may be left out when the design has only one.
	VPCID  string `json:"vpc_id,omitempty"`
	Region string `json:"region,omitempty" jsonschema:"description=Leave it out to use that of the VPC's other subnets or else the first one of the project."`
}

// NextRangeOf finds a free range, and a zone for a subnet.
func NextRangeOf(req NextRangeRequest) (core.NextRange, error) {
	facts, err := networkFacts()
	if err != nil {
		return core.NextRange{}, err
	}
	var workload core.Workload
	if req.Workload != nil {
		workload = *req.Workload
	}
	switch req.Kind {
	case "vpc":
		return core.NextNetworkRange(facts, req.Canvas, workload, req.Region), nil
	case "subnet":
		return core.NextSubnetRange(facts, req.Canvas, workload, req.VPCID, req.Region), nil
	}
	return core.NextRange{}, newAPIError(http.StatusBadRequest, "invalid_request_body", "server: kind is vpc or subnet")
}

// StarterNetworkResponse is the answer of POST /canvas/starter-network.
type StarterNetworkResponse struct {
	Canvas core.CanvasDocument `json:"canvas"`
}

// StarterNetworkOf draws a network to begin with.
func StarterNetworkOf(req core.StarterNetwork) (StarterNetworkResponse, error) {
	facts, err := networkFacts()
	if err != nil {
		return StarterNetworkResponse{}, err
	}
	doc, err := req.Canvas(facts)
	if err != nil {
		return StarterNetworkResponse{}, newAPIError(http.StatusUnprocessableEntity, "invalid_starter_network", "server: %s", err)
	}
	return StarterNetworkResponse{Canvas: doc}, nil
}

// PlaceRequest is the body of POST /canvas/place: a drawing on which some parts are new.
type PlaceRequest struct {
	Canvas   core.CanvasDocument `json:"canvas"`
	Workload *core.Workload      `json:"workload,omitempty" jsonschema:"description=For the project's regions and its range. It may be incomplete."`
	IDs      []string            `json:"ids" jsonschema:"minItems=1,description=The new parts."`
	// VPCID is the VPC a service was let go on, beside its subnets.
	VPCID    string `json:"vpc_id,omitempty" jsonschema:"description=The VPC a service was let go on when that was beside its subnets."`
	Anywhere bool   `json:"anywhere,omitempty" jsonschema:"description=Nobody pointed at a place. A service then goes into the VPC when the design has only one."`
}

// Change is a change to a design, with one line that says what it does. The line is there without a change when something
// could not be worked out.
type Change struct {
	Says   string            `json:"says"`
	Change core.CanvasChange `json:"change"`
}

// PlaceParts fills in what new parts of a drawing need.
func PlaceParts(req PlaceRequest) (Change, error) {
	if len(req.IDs) == 0 {
		return Change{}, newAPIError(http.StatusBadRequest, "invalid_request_body", "server: ids names the new parts")
	}
	finder, workload, err := lookingAt(req.Canvas, req.Workload, req.IDs...)
	if err != nil {
		return Change{}, err
	}
	says, change := finder.Place(req.Canvas, workload, core.PlacedParts{IDs: req.IDs, Network: req.VPCID, Anywhere: req.Anywhere})
	return Change{Says: says, Change: change}, nil
}

// AddZoneRequest is the body of POST /canvas/add-zone.
type AddZoneRequest struct {
	Canvas   core.CanvasDocument `json:"canvas"`
	Workload *core.Workload      `json:"workload,omitempty" jsonschema:"description=For the project's regions and its range. It may be incomplete."`
	VPCID    string              `json:"vpc_id"`
}

// AddZone draws the subnets of a VPC once more in the next zone.
func AddZone(req AddZoneRequest) (Change, error) {
	finder, workload, err := lookingAt(req.Canvas, req.Workload, req.VPCID)
	if err != nil {
		return Change{}, err
	}
	says, change := finder.AddZone(req.Canvas, workload, req.VPCID)
	return Change{Says: says, Change: change}, nil
}

// lookingAt is what both need, once the parts asked about are known to be in the drawing.
func lookingAt(doc core.CanvasDocument, w *core.Workload, ids ...string) (finder core.ProblemFinder, workload core.Workload, err error) {
	for _, id := range ids {
		if !slices.ContainsFunc(doc.Nodes, func(n core.CanvasNode) bool { return n.ID == id }) {
			return finder, workload, newAPIError(http.StatusUnprocessableEntity, "unknown_component", "server: %q is not a component of this canvas", id)
		}
	}
	if w != nil {
		workload = *w
	}
	finder, err = problemFinder()
	return finder, workload, err
}

// PlaceHandler serves POST /canvas/place, and AddZoneHandler POST /canvas/add-zone.
func PlaceHandler() http.HandlerFunc   { return answering(PlaceParts) }
func AddZoneHandler() http.HandlerFunc { return answering(AddZone) }

// NextRangeHandler serves POST /canvas/next-range.
func NextRangeHandler() http.HandlerFunc { return answering(NextRangeOf) }

// StarterNetworkHandler serves POST /canvas/starter-network.
func StarterNetworkHandler() http.HandlerFunc { return answering(StarterNetworkOf) }

// answering reads a request, answers it and stores nothing.
func answering[Request, Response any](answer func(Request) (Response, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req Request
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}
		resp, err := answer(req)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, resp)
	}
}

func catalogRegionsAPI() map[string]any {
	return map[string]any{"get": map[string]any{
		"summary":     "The regions of the provider and the zones to choose from in each",
		"description": "zones_note says what the provider does not say about the letters of these zones. Any other region or zone can be used in a design.",
		"responses":   map[string]any{"200": jsonAnswer("The regions in the provider's own order, and the page that lists them", reflectSchema(RegionsResponse{}))},
	}}
}

func nextRangeAPI() map[string]any {
	return map[string]any{"post": map[string]any{
		"summary":     "A free range for a new VPC or subnet, and a zone for a subnet",
		"description": "A VPC gets the next free part of the project's range, a subnet the next free part of its VPC and the next zone. Nothing is stored. cidr is empty when there is no room, and says has the reason.",
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": reflectSchema(NextRangeRequest{})}}},
		"responses": map[string]any{
			"200": jsonAnswer("The range", reflectSchema(core.NextRange{})),
			"400": jsonAnswer("Malformed request body, or an unknown kind (error_code: invalid_request_body)", reflectSchema(errorBody{})),
		},
	}}
}

func starterNetworkAPI() map[string]any {
	return map[string]any{"post": map[string]any{
		"summary":     "A network to begin with",
		"description": "Public and private subnets in 2 or 3 zones, with their routes and gateways, and database subnets if asked for. Nothing is stored.",
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": reflectSchema(core.StarterNetwork{})}}},
		"responses": map[string]any{
			"200": jsonAnswer("The design", reflectSchema(StarterNetworkResponse{})),
			"400": jsonAnswer("Malformed request body (error_code: invalid_request_body)", reflectSchema(errorBody{})),
			"422": jsonAnswer("A region nobody knows, a number of zones other than 2 or 3, or a range that is no range or too small (error_code: invalid_starter_network)", reflectSchema(errorBody{})),
		},
	}}
}

func placeAPI() map[string]any {
	return changeAPI(PlaceRequest{}, "What a part that was just drawn needs",
		"A VPC gets a free range, a subnet a free range and a zone, and a service the subnets it belongs in and the security group for its kind. What the design states already stays. Nothing is stored.",
		"Malformed request body, or no ids (error_code: invalid_request_body)")
}

func addZoneAPI() map[string]any {
	return changeAPI(AddZoneRequest{}, "The subnets of a VPC once more, in the next zone",
		"With the same routes and network ACLs, and a NAT gateway of its own where the subnets it repeats have one. The change is empty when there is no other zone or no room, and says has the reason. Nothing is stored.",
		"Malformed request body (error_code: invalid_request_body)")
}

func changeAPI(body any, summary, description, badRequest string) map[string]any {
	return map[string]any{"post": map[string]any{
		"summary": summary, "description": description,
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": reflectSchema(body)}}},
		"responses": map[string]any{
			"200": jsonAnswer("The change, and one line that says what it does", reflectSchema(Change{})),
			"400": jsonAnswer(badRequest, reflectSchema(errorBody{})),
			"422": jsonAnswer("A part that is not in the drawing (error_code: unknown_component)", reflectSchema(errorBody{})),
		},
	}}
}
