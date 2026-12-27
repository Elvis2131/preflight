package server_test

// A regression test for the two additions in server/openapi.go: /openapi.json must
// stay valid JSON with the real AssessRequest/AssessResponse fields present (not silently
// drift from the actual wire types), and /swagger must keep serving real HTML, not a
// panic or an empty body.

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v5"

	"preflight/core"
	"preflight/server"
)

func TestOpenAPISpecHandler_ServesValidSpecMatchingRealFields(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/openapi.json", nil)
	server.OpenAPISpecHandler()(rec, req)

	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	var spec map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("response body is not valid JSON: %v", err)
	}
	if spec["openapi"] != "3.1.0" {
		t.Errorf("openapi version = %v, want 3.1.0", spec["openapi"])
	}

	paths, ok := spec["paths"].(map[string]any)
	if !ok {
		t.Fatal("spec has no paths object")
	}
	for _, p := range []string{"/healthz", "/assess"} {
		if _, ok := paths[p]; !ok {
			t.Errorf("paths missing %q", p)
		}
	}

	assessPost := paths["/assess"].(map[string]any)["post"].(map[string]any)
	reqSchema := assessPost["requestBody"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
	reqProps := reqSchema["properties"].(map[string]any)
	for _, field := range []string{"session_id", "bundle_dir", "workload_path"} {
		if _, ok := reqProps[field]; !ok {
			t.Errorf("AssessRequest schema missing field %q — spec has drifted from the real struct", field)
		}
	}

	respSchema := assessPost["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
	respProps := respSchema["properties"].(map[string]any)
	for _, field := range []string{"session_id", "version_number", "findings", "scorecard", "assurance_delta", "graph", "degraded", "degraded_reason", "compute_duration_ms"} {
		if _, ok := respProps[field]; !ok {
			t.Errorf("AssessResponse schema missing field %q — spec has drifted from the real struct", field)
		}
	}
}

// Drawing and the catalogue are described from the types they answer with.
func TestOpenAPISpec_DescribesDerivingAndTheCatalogue(t *testing.T) {
	rec := httptest.NewRecorder()
	server.OpenAPISpecHandler()(rec, httptest.NewRequest("GET", "/openapi.json", nil))
	// at walks the spec by key; a schema's fields sit under properties, a list's under items.
	at := func(path ...string) map[string]any {
		t.Helper()
		var node any
		if err := json.Unmarshal(rec.Body.Bytes(), &node); err != nil {
			t.Fatal(err)
		}
		for _, key := range path {
			m, ok := node.(map[string]any)
			if !ok || m[key] == nil {
				t.Fatalf("the spec has no %s (at %s)", strings.Join(path, " > "), key)
			}
			node = m[key]
		}
		return node.(map[string]any)
	}
	body := func(path, method string, rest ...string) map[string]any {
		t.Helper()
		return at(append(append([]string{"paths", path, method}, rest...), "content", "application/json", "schema")...)
	}
	has := func(what string, schema map[string]any, fields ...string) {
		t.Helper()
		if items, ok := schema["items"].(map[string]any); ok {
			schema = items
		}
		props, _ := schema["properties"].(map[string]any)
		for _, f := range fields {
			if props[f] == nil {
				t.Errorf("%s does not describe %s", what, f)
			}
		}
	}
	has("the derive request", body("/canvas/derive", "post", "requestBody"), "canvas", "session_id", "candidate")
	derived := body("/canvas/derive", "post", "responses", "200")
	has("the derive answer", derived, "subnets", "connections", "options", "options_note")
	props := derived["properties"].(map[string]any)
	has("a connection", props["connections"].(map[string]any), "edge_id", "from", "to", "check", "accepted")
	has("an option", props["options"].(map[string]any), "edge_type", "purpose", "verdict", "reason", "recommended")
	for _, status := range []string{"400", "422"} {
		has("a refusal", body("/canvas/derive", "post", "responses", status), "error_code", "message")
	}
	for path, operations := range at("paths") {
		for method := range operations.(map[string]any) {
			if path == "/healthz" || path == "/samples" || path == "/sessions/{id}/local/traffic" || strings.HasPrefix(path, "/catalog/") {
				continue // nothing stored is read
			}
			for status, code := range map[string]string{"500": "storage_failed", "503": "storage_busy"} {
				has(method+" "+path+" "+status, body(path, method, "responses", status), "error_code", "message")
				if said, _ := at("paths", path, method, "responses", status)["description"].(string); !strings.Contains(said, code) {
					t.Errorf("%s %s: %s does not name %s", method, path, status, code)
				}
			}
		}
	}
	const live = "/sessions/{id}/journeys/live"
	offers := body(live, "get", "responses", "200")
	has("an offer", offers["properties"].(map[string]any)["offers"].(map[string]any), "id", "name", "path", "kind", "node_id", "why_not", "topic_label", "note", "send", "from")
	asked := body(live, "post", "requestBody")["properties"].(map[string]any)["journeys"].(map[string]any)["items"].(map[string]any)
	has("what a test sends", asked["properties"].(map[string]any)["request"].(map[string]any), "method", "path", "body", "port", "messages", "topic", "source")
	has("how a test ended", body(live, "post", "responses", "200")["properties"].(map[string]any)["journeys"].(map[string]any), "hops", "outcome", "says", "culprit", "request")
	if at("paths", "/sessions/{id}/local/traffic", "get", "responses", "200", "content")["text/event-stream"] == nil {
		t.Error("the traffic is not described as a stream of events")
	}
	has("a service", body("/catalog/services", "get", "responses", "200"), "resource_type", "coverage", "connections_reviewed", "settings", "also_called", "searched_as", "availability")
	has("the counts", body("/catalog/coverage", "get", "responses", "200"), "cloud", "listed", "reviewed", "simulated")

	// Real answers fit their description.
	fits := func(what string, schema map[string]any, answer any) {
		t.Helper()
		compiled, err := jsonschema.CompileString("answer.json", asJSON(t, schema))
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		var v any
		if err := json.Unmarshal([]byte(asJSON(t, answer)), &v); err != nil {
			t.Fatal(err)
		}
		if err := compiled.Validate(v); err != nil {
			t.Errorf("%s does not fit its description: %#v", what, err)
		}
	}
	req := server.DeriveRequest{SessionID: "s", Candidate: &server.DeriveCandidate{From: "db", To: "table"},
		Canvas: drawing(arrow("amber", core.EdgeTypeRoutesTo, "db", "table"), arrow("fine", core.EdgeTypeRoutesTo, "queue", "fn"),
			arrow("open", core.EdgeTypeRoutesTo, "plaindb", "fn"), arrow("structure", core.EdgeTypeDependsOn, "fn", "sg"))}
	fits("the derive request", body("/canvas/derive", "post", "requestBody"), req)
	fits("the derive answer", derived, deriveOK(t, req, acceptedRisks{"s": {acceptedAs(t, req.Canvas, "amber")}}))
	cat := serviceCatalogue(t, func([]core.CatalogueService) {})
	fits("the catalogue", body("/catalog/services", "get", "responses", "200"), server.ListServiceCatalog(allMappings(t), cat))
	fits("an offer", offers, server.TestOffers{Offers: []server.TestOffer{{ID: "a", Name: "A", Path: []string{"internet", "b"}, Kind: "message", NodeID: "b", Send: server.LiveSend{Messages: []string{"{}"}}, From: "sample"}}})
	fits("the counts", body("/catalog/coverage", "get", "responses", "200"), server.CatalogCoverage(allMappings(t), cat))
}

func TestSwaggerUIHandler_ServesHTMLPointingAtTheSpec(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/swagger", nil)
	server.SwaggerUIHandler()(rec, req)

	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html prefix", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "/openapi.json") {
		t.Error("swagger page does not reference /openapi.json")
	}
	if !strings.Contains(body, "swagger-ui-bundle") {
		t.Error("swagger page does not load the swagger-ui bundle")
	}
}
