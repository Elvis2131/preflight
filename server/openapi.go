// This file serves assessd's own API description: GET /openapi.json (the machine-
// readable spec) and GET /swagger (a browser UI over it). Per this project's own PC-7
// discipline ("each schema is generated from the same Go structs the code validates
// against — not hand-written JSON", cmd/gen-contracts/main.go), the request/response
// schemas embedded here are reflected from AssessRequest/AssessResponse themselves via
// invopop/jsonschema — the same library cmd/gen-contracts already depends on — not
// retyped by hand into a separate document that could silently drift from the real
// wire shape.
//
// Scope: this describes assessd (P1)'s own real HTTP routes (/healthz, /assess,
// /simulate). The MCP tools (mcp.go) are a separate transport with their own schema
// mechanism
// (the MCP go-sdk's tool-call schema) and is not re-described here — documenting the
// same operation twice, in two schema dialects that could drift, would be exactly the
// duplication risk PC-21's own Conversation already named for the HTTP/MCP split.
package server

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"

	"preflight/core"

	"github.com/invopop/jsonschema"
)

// reflectSchema reflects one Go type into a fully self-contained JSON Schema — no
// $defs/$ref indirection (DoNotReference: true) — so the result can be embedded
// directly into the OpenAPI document at any nesting depth without a separate
// components/schemas registry to resolve refs against.
func reflectSchema(v any) *jsonschema.Schema {
	r := &jsonschema.Reflector{DoNotReference: true, ExpandedStruct: true}
	return r.ReflectFromType(reflect.TypeOf(v))
}

// jsonAnswer is one described body: what it means and the shape it has.
func jsonAnswer(description string, schema any) map[string]any {
	return map[string]any{"description": description, "content": map[string]any{"application/json": map[string]any{"schema": schema}}}
}

// buildOpenAPISpec constructs the OpenAPI 3.1 document. 3.1 is used deliberately, not
// 3.0: 3.1's schema objects ARE JSON Schema 2020-12 (the same dialect
// cmd/gen-contracts already stamps on contracts/*.schema.json), so the reflected
// AssessRequest/AssessResponse schemas embed without any dialect translation.
func buildOpenAPISpec() map[string]any {
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       "Preflight assessd (P1) API",
			"description": "Deterministic assessment engine — sync, pure, fast. No credentials, no external calls (CLAUDE.md §7). Schemas below are reflected from this server's own Go request/response types, not hand-written.",
			"version":     "0.1.0",
		},
		"paths": map[string]any{
			"/healthz": map[string]any{
				"get": map[string]any{
					"summary": "Liveness check",
					"responses": map[string]any{
						"200": map[string]any{
							"description": "assessd is running",
							"content": map[string]any{
								"text/plain": map[string]any{
									"schema": map[string]any{"type": "string"},
								},
							},
						},
					},
				},
			},
			"/assess": map[string]any{
				"post": map[string]any{
					"summary":     "Run one deterministic assessment",
					"description": "ingest -> core engines (PC-14/17/18/28) -> scorecard -> assurance delta (if a prior version exists in this session) -> persist -> respond. Never calls reason/ — see AssessResponse.degraded.",
					"requestBody": map[string]any{
						"required": true,
						"content": map[string]any{
							"application/json": map[string]any{
								"schema": reflectSchema(AssessRequest{}),
							},
						},
					},
					"responses": map[string]any{
						"200": map[string]any{
							"description": "Assessment succeeded",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(AssessResponse{}),
								},
							},
						},
						"400": map[string]any{
							"description": "Malformed request body or missing session_id (error_code: invalid_request_body)",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(errorBody{}),
								},
							},
						},
						"422": map[string]any{
							"description": "A well-formed request that can't be honored: an unloadable/invalid workload (error_code: invalid_workload), an unparseable bundle (invalid_bundle), or the bundle is below the Minimum Viable Graph threshold (insufficient_model)",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(errorBody{}),
								},
							},
						},
					},
				},
			},
			"/simulate": map[string]any{
				"post": map[string]any{
					"summary":     "Apply faults to an already-assessed version",
					"description": "Runs against a version /assess already produced, with no fresh ingest. Each hop in flow_detail has two answers: Connection says whether the two services connect at all, Network whether the design's network lets that through. A journey that was already broken before the fault is in baseline, not in what the fault did. verdict is about connections only: whether data stores are still joined up, never whether traffic gets through. traffic says that, and says when it was not checked. Several faults are applied together. Fault types: " + strings.Join(core.FaultTypes, ", ") + ". zone_loss takes the name of an availability zone the design's subnets use: everything placed only in that zone is lost, and surviving capacity is not_assessable because the design does not say how much of it was there.",
					"requestBody": map[string]any{
						"required": true,
						"content": map[string]any{
							"application/json": map[string]any{
								"schema": reflectSchema(SimulateRequest{}),
							},
						},
					},
					"responses": map[string]any{
						"200": map[string]any{
							"description": "Simulation succeeded (a not_assessable verdict for an unsupported fault type or target is still a 200 — it is a real, honest answer, not an error)",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(SimulateResponse{}),
								},
							},
						},
						"400": map[string]any{
							"description": "Malformed request body, missing session_id, or version_number < 1 (error_code: invalid_request_body)",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(errorBody{}),
								},
							},
						},
						"404": map[string]any{
							"description": "No such session at all (error_code: session_not_found), or the session exists but not that version_number (error_code: version_not_found)",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(errorBody{}),
								},
							},
						},
					},
				},
			},
			"/sessions/{id}/versions": map[string]any{
				"get": map[string]any{
					"summary":     "List every version 1..latest for a session (PC-92 groundwork)",
					"description": "Each entry is exactly what GET /sessions/{id}/versions/{n} would return for that version — reused directly, not reimplemented, so a timeline caller gets the identical AssuranceDelta computation in one call instead of N sequential ones. A session that exists but has zero stored versions (an assessment failed before persisting) returns a real empty array, not an error.",
					"parameters": []any{
						map[string]any{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]any{"type": "string"},
							"description": "Session ID.",
						},
					},
					"responses": map[string]any{
						"200": map[string]any{
							"description": "A JSON array of AssessResponse, one per version, oldest first",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": map[string]any{
										"type":  "array",
										"items": reflectSchema(AssessResponse{}),
									},
								},
							},
						},
						"404": map[string]any{
							"description": "No such session (error_code: session_not_found)",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(errorBody{}),
								},
							},
						},
					},
				},
			},
			"/sessions/{id}/versions/{n}": map[string]any{
				"get": map[string]any{
					"summary":     "Re-fetch a previously-computed assessment (PC-94)",
					"description": "Loads Findings/Scorecard directly from storage — no re-ingest, no re-run of core.BuildFindings/BuildScorecard. The API-side half of canvas's own \"No persistence\" scope cut: a persistent, multi-turn client (a browser session) can now re-fetch a version's own result without re-POSTing the same bundle/canvas/workload again. Additive only — no change to /assess, /simulate, or /sessions/{id}/canvas's own behavior.",
					"parameters": []any{
						map[string]any{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]any{"type": "string"},
							"description": "Session ID.",
						},
						map[string]any{
							"name": "n", "in": "path", "required": true,
							"schema":      map[string]any{"type": "integer"},
							"description": "Version number to re-fetch.",
						},
					},
					"responses": map[string]any{
						"200": map[string]any{
							"description": "Read-back succeeded — identical response shape to /assess",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(AssessResponse{}),
								},
							},
						},
						"400": map[string]any{
							"description": "The version number in the path isn't a valid integer (error_code: invalid_request_body)",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(errorBody{}),
								},
							},
						},
						"404": map[string]any{
							"description": "No such session at all (error_code: session_not_found), or the session exists but not that version_number (error_code: version_not_found)",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(errorBody{}),
								},
							},
						},
					},
				},
			},
			"/sessions/{id}/versions/{n}/report": map[string]any{
				"get": map[string]any{
					"summary":     "Assemble a structured report for a stored version (PC-120)",
					"description": "Projection only, per its own Card: every value traces to an existing engine's own output (BuildFindings, PC-121's compliance catalogs, PC-125/126's traffic/load, PC-117's cost, NFR conformance, an assumptions appendix) — this endpoint invents no new verdict, score, or simulation logic. Sections whose underlying data is unavailable for this version (e.g. no pricing snapshot was attached) render with an explicit unavailable_reason rather than being silently omitted.",
					"parameters": []any{
						map[string]any{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]any{"type": "string"},
							"description": "Session ID.",
						},
						map[string]any{
							"name": "n", "in": "path", "required": true,
							"schema":      map[string]any{"type": "integer"},
							"description": "Version number to report on.",
						},
					},
					"responses": map[string]any{
						"200": map[string]any{
							"description": "Report assembled successfully",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(core.Report{}),
								},
							},
						},
						"400": map[string]any{
							"description": "The version number in the path isn't a valid integer (error_code: invalid_request_body)",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(errorBody{}),
								},
							},
						},
						"404": map[string]any{
							"description": "No such session at all (error_code: session_not_found), or the session exists but not that version_number (error_code: version_not_found)",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(errorBody{}),
								},
							},
						},
					},
				},
			},
			"/sessions/{id}/canvas": map[string]any{
				"post": map[string]any{
					"summary":     "Assess a canvas-authored architecture",
					"description": "A second IR producer, symmetric to /assess (PC-86): builds an IR directly from a posted CanvasDocument (PC-85's own frozen contract, contracts/canvas.schema.json) rather than parsing Terraform, then runs the identical downstream pipeline. A dangling edge or a node missing capability fields never crashes and never guesses — it produces real not_assessable results, the same guarantee /assess already has.",
					"parameters": []any{
						map[string]any{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]any{"type": "string"},
							"description": "Session ID — a new one starts Version 1; an existing one produces the next VersionNumber and a real AssuranceDelta against its predecessor. With reuse_unchanged in the body, a design and workload that are those of the latest version keep that version, and reused_version is true.",
						},
					},
					"requestBody": map[string]any{
						"required": true,
						"content": map[string]any{
							"application/json": map[string]any{
								"schema": reflectSchema(AssessCanvasRequest{}),
							},
						},
					},
					"responses": map[string]any{
						"200": map[string]any{
							"description": "Assessment succeeded — identical response shape to /assess",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(AssessResponse{}),
								},
							},
						},
						"400": map[string]any{
							"description": "Malformed request body or missing session_id (error_code: invalid_request_body)",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(errorBody{}),
								},
							},
						},
						"422": map[string]any{
							"description": "A well-formed request that can't be honored: an invalid workload — file-based or inline (error_code: invalid_workload) — invalid VPC/subnet placement, naming each broken rule and resource (error_code: invalid_placement, PC-105) or invalid route/NACL input (error_code: invalid_network_controls, or invalid_nacl_rule_number for a NACL rule number outside 1-32766, PC-138/139/113) — or a connection purpose Preflight does not know, or a service setting with no name or no service (error_code: invalid_service_facts) — or the canvas is below the Minimum Viable Graph threshold (insufficient_model)",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(errorBody{}),
								},
							},
						},
					},
				},
			},
			"/sessions/{id}/accepted-risks": acceptedRisksOpenAPI(),
			"/projects":                     projectsAPI(),
			"/projects/check":               checkProjectAPI(),
			"/projects/{id}":                projectAPI(),
			"/canvas/move-region":           moveRegionAPI(),
			"/canvas/derive":                deriveCanvasAPI(),
			"/canvas/next-range":            nextRangeAPI(),
			"/canvas/starter-network":       starterNetworkAPI(),
			"/canvas/place":                 placeAPI(),
			"/canvas/add-zone":              addZoneAPI(),
			"/canvas/endpoint-plan":         planEndpointAPI(),
			"/catalog/endpoints":            catalogEndpointsAPI(),
			"/catalog/services":             catalogServicesAPI(),
			"/catalog/coverage":             catalogCoverageAPI(),
			"/catalog/regions":              catalogRegionsAPI(),
			"/samples":                      samplesAPI(),
			"/sessions/{id}/journeys/live":  liveJourneysAPI(),
			"/sessions/{id}/local/traffic":  streamTrafficAPI(),
			"/sessions/{id}/flow/paths": flowOperation(
				"List the paths the design draws between two components",
				"Follows the connections drawn in the design, shortest path first. start may be \"internet\". Each hop says whether a port is needed to check it, and may suggest one: suggested_source is stated when a declared journey already uses that port, and assumed when it is the default the provider documents (default_ports holds the source). paths_truncated is present when the design draws more paths than are listed, or may.",
				FlowPathsRequest{}, FlowPathsResponse{},
				"The paths, or none with the reason",
				"Missing, equal or unusable start and end (error_code: invalid_request_body)",
				"No such version of this session (error_code: version_not_found)",
				"start or end is not a component of this version (error_code: unknown_component)"),
			"/sessions/{id}/flow/check": flowOperation(
				"Check one path, hop by hop",
				"Gives the answer a declared journey with this path would get, without declaring one or storing anything. ports is keyed by each hop's destination. A port left out is filled with the provider's documented default when there is exactly one: port_sources then tags it assumed with its source, and assumptions says so in words.",
				FlowCheckRequest{}, FlowCheckResponse{},
				"The path was checked. flow.Flows is the verdict; a blocked path or one that could not be checked is still a 200",
				"A protocol other than tcp or udp (error_code: invalid_request_body), or a port that is missing or out of range and has no single documented default (error_code: port_required)",
				"No such version of this session (error_code: version_not_found)",
				"The design does not draw that path (error_code: not_a_drawn_path)"),
			"/sessions/{id}/test": flowOperation(
				"Test a whole design",
				"Checks every connection a canvas design draws, every path through them and every declared journey. The design is stored as a version, unless it and its workload are those of the latest one (then that version is used again and reused_version is true) or it cannot be assessed yet (see assessment). "+aboutDesignTest,
				DesignTestRequest{}, DesignTestResponse{},
				"The design was tested. A problem in the design, or something that could not be checked, is still a 200",
				"The body is not JSON of this shape (error_code: invalid_request_body)",
				"No such price snapshot (error_code: snapshot_not_found)",
				"Nothing is drawn (error_code: insufficient_model), or something in the design or workload is wrong, as in an assessment (error_code: invalid_workload, invalid_placement, invalid_network_controls, invalid_nacl_rule_number, invalid_service_facts or invalid_app_link). Nothing is stored"),
			"/sessions/{id}/trace": map[string]any{
				"post": map[string]any{
					"summary":     "Trace one request's path through an already-assessed architecture (PC-114)",
					"description": "Gives two answers about one request in an already-stored version. connection: do the two services connect at all, by which documented way, and who opens the connection. network: do routes, network ACLs, security groups and permissions let it through, checked from the side that opens it (open, blocked, could_not_check, or not_reached when an earlier step stopped the request). allowed needs both, and a protocol the destination takes. steps lists every check in order with its reason and source. destination is a required IR node ID; source is an IR node ID too, or omit it (with source_cidr set, e.g. \"0.0.0.0/0\") to mean an internet-originated request. A service type not yet modelled for request simulation produces a real not_assessable step naming it, never a guessed result.",
					"parameters": []any{
						map[string]any{
							"name": "id", "in": "path", "required": true,
							"schema":      map[string]any{"type": "string"},
							"description": "Session ID.",
						},
					},
					"requestBody": map[string]any{
						"required": true,
						"content": map[string]any{
							"application/json": map[string]any{
								"schema": reflectSchema(TraceRequest{}),
							},
						},
					},
					"responses": map[string]any{
						"200": map[string]any{
							"description": "The trace was built — see its own Allowed field for the verdict; a denied or not_assessable outcome is still a 200, not an error",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(core.Trace{}),
								},
							},
						},
						"400": map[string]any{
							"description": "Missing session_id, version_number, destination, or protocol (error_code: invalid_request_body)",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(errorBody{}),
								},
							},
						},
						"404": map[string]any{
							"description": "No such session at all (error_code: session_not_found), or the session exists but not that version_number (error_code: version_not_found)",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": reflectSchema(errorBody{}),
								},
							},
						},
					},
				},
			},
		},
	}
}

// flowOperation describes a POST route of a session. ok to unprocessable say when each status is sent.
func flowOperation(summary, description string, request, response any, ok, badRequest, notFound, unprocessable string) map[string]any {
	body := func(description string, of any) map[string]any {
		return map[string]any{
			"description": description,
			"content":     map[string]any{"application/json": map[string]any{"schema": reflectSchema(of)}},
		}
	}
	requestBody := body("", request)
	delete(requestBody, "description")
	requestBody["required"] = true
	return map[string]any{"post": map[string]any{
		"summary":     summary,
		"description": description,
		"parameters": []any{map[string]any{
			"name": "id", "in": "path", "required": true,
			"schema":      map[string]any{"type": "string"},
			"description": "Session ID.",
		}},
		"requestBody": requestBody,
		"responses": map[string]any{
			"200": body(ok, response),
			"400": body(badRequest, errorBody{}),
			"404": body(notFound, errorBody{}),
			"422": body(unprocessable, errorBody{}),
		},
	}}
}

// describeStorageErrors adds what every route that reads or stores something can answer when the storage cannot.
func describeStorageErrors(paths map[string]any) {
	for path, operations := range paths {
		if path == "/healthz" || path == "/samples" || path == "/sessions/{id}/local/traffic" || strings.HasPrefix(path, "/catalog/") {
			continue
		}
		for _, operation := range operations.(map[string]any) {
			responses := operation.(map[string]any)["responses"].(map[string]any)
			responses["500"] = jsonAnswer("The data could not be read or saved (error_code: storage_failed). Nothing was stored", reflectSchema(errorBody{}))
			responses["503"] = jsonAnswer("Other changes are being saved (error_code: storage_busy). Nothing was stored. Send the request again", reflectSchema(errorBody{}))
		}
	}
}

// OpenAPISpecHandler serves GET /openapi.json.
func OpenAPISpecHandler() http.HandlerFunc {
	spec := buildOpenAPISpec()
	describeStorageErrors(spec["paths"].(map[string]any))
	buf, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		panic("server: failed to marshal the OpenAPI spec — this is a bug in buildOpenAPISpec, not a runtime condition: " + err.Error())
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(buf)
	}
}

// swaggerUIPage loads Swagger UI 5.29.1 from cdnjs (a real, currently-published
// version — checked against cdnjs' own package index before pinning, not guessed) to
// render /openapi.json. This is the one page assessd serves that reaches outside the
// process — and it does so only in the caller's own browser, at the caller's own
// request; assessd itself makes zero outbound calls to produce it (CLAUDE.md §7's "no
// external calls" is about the server process, not about what a human's browser tab
// chooses to load once handed this page).
const swaggerUIPage = `<!DOCTYPE html>
<html>
<head>
  <title>Preflight assessd API</title>
  <link rel="stylesheet" href="https://cdnjs.cloudflare.com/ajax/libs/swagger-ui/5.29.1/swagger-ui.min.css">
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://cdnjs.cloudflare.com/ajax/libs/swagger-ui/5.29.1/swagger-ui-bundle.min.js"></script>
  <script>
    window.onload = function() {
      window.ui = SwaggerUIBundle({
        url: '/openapi.json',
        dom_id: '#swagger-ui',
      });
    };
  </script>
</body>
</html>
`

// SwaggerUIHandler serves GET /swagger.
func SwaggerUIHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(swaggerUIPage))
	}
}
