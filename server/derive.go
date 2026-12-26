// POST /canvas/derive — read-only facts about a canvas document while somebody draws it: each
// subnet's AZ, region and route-derived public/private classification (PC-105), whether each arrow is a
// connection the provider documents (ADR-009), and, for an arrow about to be drawn, what it could mean.
// Nothing is stored and no session or version is created, which is also why it works on a half-drawn design
// that /sessions/{id}/canvas would refuse (below the Minimum Viable Graph). The browser draws exactly what this
// returns and derives nothing itself.
//
// The connection answers are core.CheckConnection's, the same ones an assessment gives. Nothing here adds a rule
// about which services go together.
package server

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"preflight/core"
	"preflight/ingest"
)

// DeriveRequest is the body of POST /canvas/derive.
type DeriveRequest struct {
	Canvas core.CanvasDocument `json:"canvas"`
	// SessionID is only used to show which warnings somebody accepted. Leave it out when there is no session yet.
	SessionID string `json:"session_id,omitempty" jsonschema:"description=Only used to show which warnings somebody accepted in this session."`
	// Workload is only read for the project's regions and its range, so it may be incomplete.
	Workload *core.Workload `json:"workload,omitempty" jsonschema:"description=Only read for the regions and the range of the project. It may be incomplete."`
	// Candidate asks what an arrow between two components of the canvas could mean, before it is drawn.
	Candidate *DeriveCandidate `json:"candidate,omitempty" jsonschema:"description=Two components of the canvas. The answer lists what an arrow between them could mean."`
}

// DeriveCandidate is the two ends of an arrow that is not drawn yet, by node id.
type DeriveCandidate struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// DeriveResponse is the derived, read-only facts about a canvas document.
type DeriveResponse struct {
	Subnets []core.SubnetFact `json:"subnets"`
	// Connections has one answer per arrow of the canvas, sorted by edge id.
	Connections []DerivedConnection `json:"connections"`
	// Ranges says how many addresses each VPC and subnet has whose range is one the provider takes.
	Ranges []core.RangeWords `json:"ranges"`
	// Problems is what is wrong with the design, the worst first, each with the ways to put it right. A test gives the same list.
	Problems []core.DesignProblem `json:"problems"`
	// FixAll puts all of it right at once. It is null when a problem that must be fixed has no fix.
	FixAll *core.DesignFix `json:"fix_all" jsonschema:"nullable"`
	// RuleHints asks about fields of network ACL rules that look like a slip. They are no problems, and forbid nothing.
	RuleHints []core.RuleHint `json:"rule_hints"`
	// Options answers the request's candidate: every arrow that could be drawn, the documented ones first.
	Options []ConnectionOption `json:"options,omitempty"`
	// OptionsNote is set when nothing an arrow between the two most likely means is documented, and says so in words. An
	// option can still be documented for a purpose somebody has to state.
	OptionsNote string `json:"options_note,omitempty"`
	// PrivateWays has one entry per arrow whose call goes from the design's own subnets to a service that has a private
	// endpoint, by edge id. Endpoints says what each private endpoint of the design is for.
	PrivateWays []PrivateWay    `json:"private_ways"`
	Endpoints   []DrawnEndpoint `json:"endpoints"`
}

// DerivedConnection is the answer for one arrow.
type DerivedConnection struct {
	EdgeID string               `json:"edge_id"`
	From   string               `json:"from"`
	To     string               `json:"to"`
	Check  core.ConnectionCheck `json:"check"`
	// FindingID is what a warning about this arrow is accepted by. An assessment uses the same one.
	FindingID string `json:"finding_id"`
	// Call is there when the arrow leads into a private endpoint or out of one, and it is known which call it is a part of. The
	// answer is about that call.
	Call *core.DrawnCall `json:"call,omitempty"`
	// Accepted says who accepted a no_documented_path answer, and why. The answer itself never changes.
	Accepted *core.Waiver `json:"accepted,omitempty"`
}

// ConnectionOption is one arrow the user could draw between the candidate's ends, with the answer it would get.
type ConnectionOption struct {
	EdgeType core.EdgeType `json:"edge_type"`
	// Purpose is absent when the option leaves it unstated.
	Purpose core.ConnectionPurpose `json:"purpose,omitempty"`
	Verdict core.ConnectionVerdict `json:"verdict"`
	Reason  string                 `json:"reason"`
	// Conditions are what has to be configured for a possible option.
	Conditions []string `json:"conditions,omitempty"`
	// Recommended marks a documented option an arrow between these two most likely means.
	Recommended bool   `json:"recommended"`
	Hint        string `json:"hint,omitempty"`
	// Fix, Checked and Evidence are set for a no_documented_path or not_supported option.
	Fix        string                    `json:"fix,omitempty"`
	Checked    string                    `json:"checked,omitempty"`
	Evidence   []core.ConnectionEvidence `json:"evidence,omitempty"`
	Provenance core.Provenance           `json:"provenance"`
}

// AcceptedRiskStore is what drawing needs from the store of accepted warnings.
type AcceptedRiskStore interface {
	// AcceptancesIn reads the decisions of a session once and returns a function that looks one up, or nil when there
	// is none that still counts. The store decides that by comparing the arrow with what was accepted: a decision
	// lapses when the arrow's ends, their services or settings, or the answer have changed since, or its time is up.
	AcceptancesIn(sessionID string) (func(core.ReviewedConnection) *core.Waiver, error)
}

// DeriveCanvas computes the derived facts. Provider mappings are loaded exactly as
// AssessCanvas loads them (one registry, no second implementation). accepted may be nil: nothing is accepted then.
func DeriveCanvas(req DeriveRequest, accepted AcceptedRiskStore) (DeriveResponse, error) {
	if err := refuseServiceFacts(req.Canvas); err != nil {
		return DeriveResponse{}, err
	}
	registry, err := loadMergedRegistry()
	if err != nil {
		return DeriveResponse{}, err
	}
	catalogue, err := serviceCatalogue()
	if err != nil {
		return DeriveResponse{}, err
	}
	ir := ingest.DeriveCanvasIR(req.Canvas, registry)
	nodes := make(map[string]core.Node, len(ir.Nodes))
	for _, n := range ir.Nodes {
		nodes[n.ID] = n
	}

	acceptance := func(core.ReviewedConnection) *core.Waiver { return nil }
	if accepted != nil && req.SessionID != "" {
		if acceptance, err = accepted.AcceptancesIn(req.SessionID); err != nil {
			return DeriveResponse{}, err
		}
	}
	resp := DeriveResponse{Subnets: core.DeriveSubnetFacts(ir), Connections: drawnConnections(core.AnswerArrows(ir, catalogue)[:len(req.Canvas.Edges)], acceptance)}
	facts, err := networkFacts()
	if err != nil {
		return DeriveResponse{}, err
	}
	resp.Ranges, resp.RuleHints = facts.CountAddresses(req.Canvas), facts.RuleHints(req.Canvas)
	if resp.Problems, resp.FixAll, err = designProblems(req.Canvas, req.Workload); err != nil {
		return DeriveResponse{}, err
	}
	addEndpointFacts(&resp, req.Canvas, ir, catalogue, registry)
	if req.Candidate != nil {
		if err := req.Candidate.validate(nodes); err != nil {
			return DeriveResponse{}, err
		}
		arrows := arrowChecks{catalogue: catalogue, answered: map[string]core.ConnectionCheck{}}
		resp.Options, resp.OptionsNote = arrows.options(nodes[req.Candidate.From], nodes[req.Candidate.To])
	}
	return resp, nil
}

func (c DeriveCandidate) validate(nodes map[string]core.Node) error {
	if c.From == "" || c.To == "" {
		return newAPIError(http.StatusBadRequest, "invalid_request_body", "server: candidate needs both from and to")
	}
	if c.From == c.To {
		return newAPIError(http.StatusBadRequest, "invalid_request_body", "server: candidate from and to must be different")
	}
	for _, id := range []string{c.From, c.To} {
		if _, ok := nodes[id]; !ok {
			return newAPIError(http.StatusUnprocessableEntity, "unknown_component", "server: candidate %q is not a component of this canvas", id)
		}
	}
	return nil
}

// arrowChecks asks the evaluator about arrows nobody has drawn yet, each question once.
type arrowChecks struct {
	catalogue core.ServiceCatalogue
	answered  map[string]core.ConnectionCheck
}

func (a arrowChecks) check(t core.EdgeType, purpose core.ConnectionPurpose, from, to core.Node) core.ConnectionCheck {
	question := core.ConnectionQuestionOf(core.Edge{Type: t, Purpose: purpose}, from, to)
	key := fmt.Sprintf("%#v", question) // fmt prints a map in key order
	answer, ok := a.answered[key]
	if !ok {
		answer = core.CheckConnection(a.catalogue, question)
		a.answered[key] = answer
	}
	return answer
}

// drawnConnections gives each arrow the answer an assessment gives it.
func drawnConnections(arrows []core.ReviewedConnection, acceptance func(core.ReviewedConnection) *core.Waiver) []DerivedConnection {
	out := make([]DerivedConnection, 0, len(arrows))
	for _, a := range arrows {
		c := DerivedConnection{EdgeID: a.EdgeID, From: a.From, To: a.To, Check: a.Check, FindingID: a.Status().FindingID, Call: a.Call}
		if c.Check.Verdict == core.ConnectionNoDocumentedPath { // the only answer somebody can accept (ADR-009)
			c.Accepted = acceptance(a)
		}
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b DerivedConnection) int {
		return cmp.Or(strings.Compare(a.EdgeID, b.EdgeID), strings.Compare(a.From, b.From), strings.Compare(a.To, b.To))
	})
	return out
}

// offeredArrows is every arrow that can be drawn, in the order equally good ones are offered.
var offeredArrows = []core.EdgeType{core.EdgeTypeRoutesTo, core.EdgeTypeReadsWrites, core.EdgeTypeReplicatesTo,
	core.EdgeTypeAuthenticatesVia, core.EdgeTypeDependsOn, core.EdgeTypeContainedIn}

// carriesAnything reports whether the arrow can be for any purpose. The others say by themselves what they are for.
func carriesAnything(t core.EdgeType) bool {
	return t == core.EdgeTypeRoutesTo || t == core.EdgeTypeReadsWrites
}

// options asks about every arrow the user could draw and puts the likely ones first. When none of them is documented,
// note says why in words.
func (a arrowChecks) options(from, to core.Node) (options []ConnectionOption, note string) {
	plain := a.check(core.EdgeTypeRoutesTo, "", from, to)
	var exact []ConnectionOption
	for _, t := range offeredArrows {
		if carriesAnything(t) {
			options = append(options, optionOf(t, "", a.check(t, "", from, to), true))
			for _, p := range core.ConnectionPurposes {
				options = append(options, optionOf(t, p, a.check(t, p, from, to), usualPurpose(plain, p)))
			}
			continue
		}
		check := a.check(t, "", from, to)
		o := optionOf(t, "", check, t != core.EdgeTypeReplicatesTo || usualPurpose(plain, core.PurposeReplication))
		if o.Recommended && saysEverything(t, check, plain, options) {
			exact = append(exact, o)
		} else {
			options = append(options, o)
		}
	}
	if len(exact) == 0 && !slices.ContainsFunc(options, func(o ConnectionOption) bool { return o.Recommended }) {
		note = plain.Reason
	}
	call := isPrivateEndpoint(from) && isServiceNode(to) || isServiceNode(from) && isPrivateEndpoint(to)
	rank := func(o ConnectionOption) int {
		if call && o.EdgeType == core.EdgeTypeRoutesTo && o.Purpose == "" {
			return 0 // half of a call that is drawn through the endpoint
		}
		return optionRank(o, to, plain)
	}
	slices.SortStableFunc(options, func(x, y ConnectionOption) int { return cmp.Compare(rank(x), rank(y)) })
	return append(exact, options...), note
}

func isPrivateEndpoint(n core.Node) bool {
	return n.RawAttributes["network_role"] == core.NetworkRoleServiceEndpoint
}

func isServiceNode(n core.Node) bool {
	return n.Type != core.NodeTypeNetworkBoundary && n.Type != core.NodeTypeIdentity
}

// usualPurpose reports whether p is one of the things people mean by an arrow without a purpose. The evaluator lists
// what such an arrow stands for. Administering a service is only meant when nothing else is documented. When the arrow
// itself is not documented, a purpose that is counts only for whoever states it (ADR-009, section 4).
func usualPurpose(plain core.ConnectionCheck, p core.ConnectionPurpose) bool {
	return slices.Contains(plain.Purposes, string(p)) && (p != core.PurposeAdministration || len(plain.Purposes) == 1)
}

// saysEverything reports whether an arrow with a meaning of its own covers all that is documented between the two. It
// is then a better choice than the plain arrow. If it covers only a part, such as the function an API asks who its
// caller is, choosing it would leave the rest out.
func saysEverything(t core.EdgeType, check, plain core.ConnectionCheck, options []ConnectionOption) bool {
	if t == core.EdgeTypeReplicatesTo {
		return !slices.ContainsFunc(options, func(o ConnectionOption) bool {
			return o.Recommended && o.Purpose != "" && o.Purpose != core.PurposeReplication
		})
	}
	return !slices.ContainsFunc(plain.Ways, func(w core.ConnectionWay) bool {
		return !slices.ContainsFunc(check.Ways, func(own core.ConnectionWay) bool { return own.Mechanism == w.Mechanism })
	})
}

func optionOf(t core.EdgeType, purpose core.ConnectionPurpose, check core.ConnectionCheck, usual bool) ConnectionOption {
	o := ConnectionOption{EdgeType: t, Purpose: purpose, Verdict: check.Verdict, Reason: check.Reason, Conditions: check.Conditions, Hint: check.Hint,
		Recommended: usual && check.Verdict == core.ConnectionPossible, Provenance: check.Provenance}
	if check.Verdict == core.ConnectionNoDocumentedPath || check.Verdict == core.ConnectionNotSupported {
		o.Fix, o.Checked, o.Evidence = check.Fix, check.Checked, check.Evidence
	}
	return o
}

// optionRank puts likely options first and arrows that carry no traffic last, so "Depends on" is never the easy way to
// hide a warning. What is documented only for a purpose somebody has to state comes after the plain arrow and its
// warning. Unknown and warned options keep their order: a purpose nobody could check is no better a choice.
func optionRank(o ConnectionOption, to core.Node, plain core.ConnectionCheck) int {
	documented := plain.Verdict == core.ConnectionPossible
	switch {
	case o.Recommended:
		return 1
	case documented && o.Verdict == core.ConnectionPossible, !documented && o.Purpose == "" && carriesAnything(o.EdgeType) && o.Verdict != core.ConnectionNotTraffic:
		return 2
	case o.Verdict == core.ConnectionPossible:
		return 3
	case o.Verdict != core.ConnectionNotTraffic:
		return 4
	case o.EdgeType == core.EdgeTypeDependsOn || o.EdgeType == core.EdgeTypeContainedIn,
		o.EdgeType == core.EdgeTypeAuthenticatesVia && to.Type == core.NodeTypeIdentity:
		return 5 // the arrows that attach a component to a part of the network, or to its role
	}
	return 6
}

// DeriveCanvasHandler serves POST /canvas/derive.
func DeriveCanvasHandler(accepted AcceptedRiskStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req DeriveRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "invalid request body: %s", err.Error()))
			return
		}
		resp, err := DeriveCanvas(req, accepted)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, resp)
	}
}

func deriveCanvasAPI() map[string]any {
	return map[string]any{"post": map[string]any{
		"summary": "Facts about a design while it is being drawn",
		"description": "Works on a half-drawn design and stores nothing. Returns each subnet's zone, region and public or private classification, and one answer per arrow: is this a connection the provider documents, and who opens it (ADR-009). problems is what the provider would refuse or what stops traffic, each with fixes that can be applied as they are. rule_hints asks about a port or an address range of a network ACL rule that looks like a typing slip, at its field; it is no problem and forbids nothing. " +
			"An answer is possible, no_documented_path (a warning), not_supported (the provider says no), not_assessable (Preflight does not know) or not_traffic. It is the same answer an assessment gives. " +
			"Give a candidate, two components of the canvas, to ask what an arrow between them could mean before it is drawn: options lists every connection type and purpose, the likely ones first, and options_note says in words when none of those is documented. An option can still be documented for a purpose somebody has to state.",
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": reflectSchema(DeriveRequest{})}}},
		"responses": map[string]any{
			"200": jsonAnswer("The derived facts", reflectSchema(DeriveResponse{})),
			"400": jsonAnswer("Malformed request body, or a candidate without two different ends (error_code: invalid_request_body)", reflectSchema(errorBody{})),
			"422": jsonAnswer("A connection purpose Preflight does not know, or a service setting with no name or no service (error_code: invalid_service_facts, as when assessing), or a candidate that is not a component of the canvas (error_code: unknown_component)", reflectSchema(errorBody{})),
		},
	}}
}
