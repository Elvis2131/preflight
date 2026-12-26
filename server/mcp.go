package server

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"preflight/core"
)

// NewMCPServer builds the MCP server exposing "assess", "simulate", and
// "assess_canvas" — the other half of PC-21's "MCP tools and HTTP routes must call
// identical underlying functions" requirement. Each *Tool below and its HTTP
// counterpart (http.go) both call the same Assess/Simulate/AssessCanvas function;
// neither reimplements any part of it.
//
// PC-93's fix, and the reasoning behind it (recorded here per this ticket's own
// first acceptance criterion): mcp.AddTool's generic form reflects a tool's In/Out
// struct tags via google/jsonschema-go when — and ONLY when — Tool.InputSchema/
// OutputSchema is nil at call time (confirmed by reading go-sdk v1.0.0's own
// setSchema, mcp/server.go — the reflection branch is gated on `*sfield == nil`,
// the else branch just re-marshals whatever was already provided through plain
// encoding/json, agnostic to its concrete Go type). That reflection library parses
// the `jsonschema:` struct tag completely differently than invopop/jsonschema does
// (confirmed by reading google/jsonschema-go v0.3.0's own infer.go): it does not
// parse `required`/`minLength=1` as separate constraint keywords at all — the ENTIRE
// tag value becomes the field's Description string, required-ness is derived instead
// from the JSON `omitempty`/`omitzero` tag, and any tag content containing a bare
// `key=value` pattern (like our own `minLength=1`) is REJECTED outright by a
// deliberate guard (disallowedPrefixRegexp) — not a bug in that library, a real,
// permanent incompatibility with how core/'s own tags are written for
// invopop/jsonschema (contracts/*.schema.json's own generator, cmd/gen-contracts).
//
// Given that, none of PC-93's own three originally-listed options were actually the
// best fix: manually decoding raw arguments (still correct, but unnecessary extra
// work per tool) and patching the tag reflection (wouldn't even produce a CORRECT
// schema — the library still can't express required/minLength as real schema
// keywords, only as description text) are both strictly worse than simply supplying
// Tool.InputSchema/OutputSchema ourselves, reflected via the SAME invopop reflector
// server/openapi.go's reflectSchema already uses for contracts/*.schema.json and the
// OpenAPI spec — one schema-generation mechanism for this whole codebase, not two,
// and core/'s frozen contract tags stay exactly as they are.
//
// Accepting a risk is served over HTTP only (acceptedrisks.go): it is a person's decision, so no tool offers it, and
// the two assessment tools say so.
func NewMCPServer(store *Store) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "preflight", Title: "Preflight architecture assurance"}, nil)
	mcp.AddTool(s, &mcp.Tool{
		Name:         "assess",
		Description:  "Run a deterministic architecture assessment against a Terraform bundle and workload declaration, returning findings, a scorecard, and (from a session's second call onward) an Assurance Delta against the previous version." + aboutConnections,
		OutputSchema: reflectSchema(AssessResponse{}),
	}, assessTool(store))
	mcp.AddTool(s, &mcp.Tool{
		Name:        "simulate",
		Description: "Apply one or more faults to an already-assessed version and get back what they cut off, which declared journeys still flow, surviving capacity, and why anything could not be decided, without re-running the assessment. Fault types: " + strings.Join(core.FaultTypes, ", ") + ". zone_loss takes the name of an availability zone the design's subnets use. Each step of a journey in flow_detail has two answers: Connection says whether the two services connect at all, Network whether the design's network lets that through. A journey that was already broken before the fault is in baseline, not in what the fault did. verdict is about connections only: whether data stores are still joined up, never whether traffic gets through. traffic says that, and says when it was not checked.",
		// InputSchema is supplied explicitly (PC-129) — core.Fault's own new
		// DestinationCIDR field carries a long, prose-style jsonschema description
		// that trips the MCP SDK's default reflection the exact same way PC-93 (see
		// this file's own top doc comment) already found and fixed for
		// AssessCanvasRequest: google/jsonschema-go's tag parser rejects free-form
		// prose containing certain characters as if it were a second, malformed
		// key=value directive. Reflecting via the SAME invopop-based reflectSchema
		// every other schema in this codebase already uses sidesteps that parser
		// entirely, rather than rewording the field's own honest documentation to
		// dodge an unrelated library's parsing quirk.
		InputSchema:  reflectSchema(SimulateRequest{}),
		OutputSchema: reflectSchema(core.SimulateResponse{}),
	}, simulateTool(store))
	mcp.AddTool(s, &mcp.Tool{
		Name:         "assess_canvas",
		Description:  "Assess a canvas-authored architecture (PC-85/86) — builds an IR directly from a posted CanvasDocument rather than parsing Terraform, then runs the identical downstream pipeline as \"assess\". PC-93: previously missing because its input type's struct tags panicked the SDK's default schema reflection." + aboutConnections,
		InputSchema:  reflectSchema(AssessCanvasRequest{}),
		OutputSchema: reflectSchema(AssessResponse{}),
	}, assessCanvasTool(store))
	mcp.AddTool(s, &mcp.Tool{
		Name:         "trace",
		Description:  "Trace one request between two components of an already-assessed version. It gives two answers: connection says whether the two services connect at all and by which documented way, and network whether routes, network ACLs, security groups and permissions let it through, checked from the side that opens the connection. allowed needs both. An unchecked answer is never a pass or a refusal. steps lists every check in order, with its reason and source.",
		InputSchema:  reflectSchema(TraceRequest{}),
		OutputSchema: reflectSchema(core.Trace{}),
	}, traceTool(store))
	mcp.AddTool(s, &mcp.Tool{
		Name: "test_design",
		Description: "Test a whole canvas design in one call: every connection drawn, every path through them and every declared journey. It takes the design as assess_canvas does and stores it as a version, unless it is unchanged (reused_version) or cannot be assessed yet (assessment). " + aboutDesignTest +
			" Without a workload it uses that of the session's latest version.",
		InputSchema:  reflectSchema(DesignTestRequest{}),
		OutputSchema: reflectSchema(DesignTestResponse{}),
	}, designTestTool(store))
	return s
}

// aboutConnections tells an agent how to read the findings about connections, and what is not its decision.
const aboutConnections = " Every connection the design declares between services is compared with what the provider documents: finding.connections.summary says how they stand, and finding.connection.<id> names each one with a problem, how to fix it and the page. The scorecard status \"accepted\" is a warning a person has chosen to live with; it is still a warning, not a pass. Only a person can accept one, outside these tools: change the design, or report the warning to them."

func assessTool(store *Store) mcp.ToolHandlerFor[AssessRequest, AssessResponse] {
	return func(_ context.Context, _ *mcp.CallToolRequest, input AssessRequest) (*mcp.CallToolResult, AssessResponse, error) {
		resp, err := Assess(store, input)
		if err != nil {
			return nil, AssessResponse{}, forCaller(err)
		}

		buf, err := json.Marshal(resp)
		if err != nil {
			return nil, AssessResponse{}, forCaller(err)
		}
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: string(buf)}},
			StructuredContent: resp,
		}, resp, nil
	}
}

// simulateTool is /simulate's MCP counterpart (PC-82) — same thin-wrapper discipline
// as assessTool, for the same reason (see NewMCPServer's own doc comment).
func simulateTool(store *Store) mcp.ToolHandlerFor[SimulateRequest, core.SimulateResponse] {
	return func(_ context.Context, _ *mcp.CallToolRequest, input SimulateRequest) (*mcp.CallToolResult, core.SimulateResponse, error) {
		resp, err := Simulate(store, input)
		if err != nil {
			return nil, core.SimulateResponse{}, forCaller(err)
		}

		buf, err := json.Marshal(resp)
		if err != nil {
			return nil, core.SimulateResponse{}, forCaller(err)
		}
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: string(buf)}},
			StructuredContent: resp,
		}, resp, nil
	}
}

// assessCanvasTool is /sessions/{id}/canvas's MCP counterpart (PC-86/PC-93) — same
// thin-wrapper discipline as assessTool. Unlike the HTTP route, there is no URL path
// to take SessionID from, so a real caller must supply it in the tool arguments
// (AssessCanvasRequest.SessionID carries a real json tag for exactly this reason —
// see that field's own doc comment in server/canvas.go).
func assessCanvasTool(store *Store) mcp.ToolHandlerFor[AssessCanvasRequest, AssessResponse] {
	return func(_ context.Context, _ *mcp.CallToolRequest, input AssessCanvasRequest) (*mcp.CallToolResult, AssessResponse, error) {
		resp, err := AssessCanvas(store, input)
		if err != nil {
			return nil, AssessResponse{}, forCaller(err)
		}

		buf, err := json.Marshal(resp)
		if err != nil {
			return nil, AssessResponse{}, forCaller(err)
		}
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: string(buf)}},
			StructuredContent: resp,
		}, resp, nil
	}
}

// traceTool is /sessions/{id}/trace's MCP counterpart (PC-114) — same thin-wrapper
// discipline as assessCanvasTool: no URL path here either, so a real caller supplies
// SessionID directly in the tool arguments.
func traceTool(store *Store) mcp.ToolHandlerFor[TraceRequest, core.Trace] {
	return func(_ context.Context, _ *mcp.CallToolRequest, input TraceRequest) (*mcp.CallToolResult, core.Trace, error) {
		resp, err := Trace(store, input)
		if err != nil {
			return nil, core.Trace{}, forCaller(err)
		}

		buf, err := json.Marshal(resp)
		if err != nil {
			return nil, core.Trace{}, forCaller(err)
		}
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: string(buf)}},
			StructuredContent: resp,
		}, resp, nil
	}
}

func designTestTool(store *Store) mcp.ToolHandlerFor[DesignTestRequest, DesignTestResponse] {
	return func(_ context.Context, _ *mcp.CallToolRequest, input DesignTestRequest) (*mcp.CallToolResult, DesignTestResponse, error) {
		resp, err := RunDesignTest(store, input)
		if err != nil {
			return nil, DesignTestResponse{}, forCaller(err)
		}
		buf, err := json.Marshal(resp)
		if err != nil {
			return nil, DesignTestResponse{}, forCaller(err)
		}
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: string(buf)}},
			StructuredContent: resp,
		}, resp, nil
	}
}
