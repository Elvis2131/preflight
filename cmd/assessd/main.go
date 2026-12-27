// Command assessd is P1, the assessment engine (CLAUDE.md §7): sync, pure, fast.
// ingest -> core -> API/MCP. No credentials. No external calls.
//
// PC-21: /assess (HTTP) and the "assess" MCP tool (mounted at /mcp, streamable HTTP
// transport) both live here, backed by the same server.Store and the same
// server.Assess function — see server/http.go, server/mcp.go.
//
// PC-82: /simulate lives here too, now that it has its own real specification (PC-21's
// own title named it prematurely, with no acceptance criteria of its own at the time —
// that gap is what PC-82 exists to close, not scope invented here).
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"preflight/pricing"
	"preflight/server"
)

func main() {
	dbPath := os.Getenv("PREFLIGHT_DB_PATH")
	if dbPath == "" {
		dbPath = "preflight.db"
	}
	store, err := server.OpenStore(dbPath)
	if err != nil {
		log.Fatalf("assessd: open store: %v", err)
	}
	defer store.Close()

	// PC-116/ADR-006: pricing.Store has zero network capability of its own
	// (pricing/boundary_test.go) — assessd only ever reads snapshots cmd/runnerd's
	// separate `-fetch-pricing` subcommand already wrote, never fetches from AWS.
	pricingDBPath := os.Getenv("PREFLIGHT_PRICING_DB_PATH")
	if pricingDBPath == "" {
		pricingDBPath = "pricing.db"
	}
	pricingStore, err := pricing.OpenStore(pricingDBPath)
	if err != nil {
		log.Fatalf("assessd: open pricing store: %v", err)
	}
	defer pricingStore.Close()
	store.AttachPricingStore(pricingStore) // PC-117: /assess reads this via a local SQLite lookup, never a network call

	// PC-154: the reason worker (P2) is reached by URL only. P1 holds no API key and never reads
	// one; with no URL the annotations endpoint simply reports `degraded` (not configured).
	if u := os.Getenv("PREFLIGHT_RUNNERD_URL"); u != "" {
		store.AttachRunner(u)
	}
	if u := os.Getenv("PREFLIGHT_REASOND_URL"); u != "" {
		store.AttachReasonWorker(u)
	}

	samples := os.Getenv("PREFLIGHT_SAMPLES_DIR")
	if samples == "" {
		samples = "samples"
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "assessd (P1): ok — no credentials held, no external calls made")
	})
	mux.HandleFunc("/assess", server.AssessHandler(store))
	mux.HandleFunc("/simulate", server.SimulateHandler(store))
	server.Projects(mux, store)
	mux.HandleFunc("POST /sessions/{id}/canvas", server.AssessCanvasHandler(store))
	mux.HandleFunc("POST /sessions/{id}/test", server.DesignTestHandler(store))
	mux.HandleFunc("GET /sessions/{id}/versions", server.ListVersionsHandler(store))
	mux.HandleFunc("GET /sessions/{id}/versions/{n}", server.GetVersionHandler(store))
	mux.HandleFunc("GET /sessions/{id}/versions/{n}/report", server.GetReportHandler(store))
	mux.HandleFunc("GET /sessions/{id}/versions/{n}/annotations", server.GetAnnotationsHandler(store))
	mux.HandleFunc("GET /sessions/{id}/scenarios", server.ListScenariosHandler(store))
	mux.HandleFunc("PUT /sessions/{id}/scenarios/{name}", server.SaveScenarioHandler(store))
	mux.HandleFunc("DELETE /sessions/{id}/scenarios/{name}", server.DeleteScenarioHandler(store))
	mux.HandleFunc("GET /sessions/{id}/versions/{n}/scenarios", server.EvaluateScenariosHandler(store))
	mux.HandleFunc("GET /sessions/{id}/accepted-risks", server.ListAcceptedRisksHandler(store))
	mux.HandleFunc("PUT /sessions/{id}/accepted-risks", server.AcceptRiskHandler(store))
	mux.HandleFunc("DELETE /sessions/{id}/accepted-risks", server.WithdrawAcceptedRiskHandler(store))
	mux.HandleFunc("POST /sessions/{id}/trace", server.TraceHandler(store))
	mux.HandleFunc("POST /sessions/{id}/flow/paths", server.FlowPathsHandler(store))
	mux.HandleFunc("POST /sessions/{id}/flow/check", server.FlowCheckHandler(store))
	mux.HandleFunc("GET /pricing/snapshots", server.ListPricingSnapshotsHandler(pricingStore))
	mux.HandleFunc("GET /pricing/snapshots/{id}", server.GetPricingSnapshotHandler(pricingStore))
	mux.HandleFunc("POST /pricing/snapshots/{id}/activate", server.ActivatePricingSnapshotHandler(pricingStore))
	mux.HandleFunc("GET /sessions/{id}/code-privacy", server.GetCodePrivacyHandler(store))
	mux.HandleFunc("PUT /sessions/{id}/code-privacy/consent", server.SetConsentHandler(store))
	mux.HandleFunc("GET /sessions/{id}/code-privacy/runs", server.ListCodeRunsHandler(store))
	mux.HandleFunc("GET /sessions/{id}/code-privacy/runs/{runId}", server.GetCodeRunHandler(store))
	mux.HandleFunc("GET /settings/floci", server.GetFlociSettingsHandler(store))
	mux.HandleFunc("PUT /settings/floci", server.PutFlociSettingsHandler(store))
	mux.HandleFunc("GET /settings/k6", server.GetK6SettingsHandler(store))
	mux.HandleFunc("PUT /settings/k6", server.PutK6SettingsHandler(store))
	mux.HandleFunc("POST /settings/k6/check", server.CheckK6Handler(store))
	mux.HandleFunc("GET /settings/llm", server.GetLLMSettingsHandler(store))
	mux.HandleFunc("PUT /settings/llm", server.PutLLMSettingsHandler(store))
	mux.HandleFunc("POST /settings/llm/check", server.CheckLLMHandler(store))
	mux.HandleFunc("POST /settings/floci/check", server.CheckFlociHandler(store))
	mux.HandleFunc("POST /sessions/{id}/export/repo", server.StartExportHandler(store))
	mux.HandleFunc("GET /sessions/{id}/export/repo/{exportId}", server.GetExportHandler(store))
	mux.HandleFunc("POST /sessions/{id}/export/repo/{exportId}/acknowledge", server.AcknowledgeExportHandler(store))
	mux.HandleFunc("GET /sessions/{id}/export/repo/{exportId}/download.zip", server.DownloadExportHandler(store))
	mux.HandleFunc("POST /sessions/{id}/export/repo/{exportId}/push", server.PushExportHandler(store))
	mux.HandleFunc("POST /sessions/{id}/loadtests/local", server.StartLocalLoadHandler(store))
	mux.HandleFunc("GET /sessions/{id}/loadtests/local/{runId}", server.GetLocalLoadHandler(store))
	mux.HandleFunc("POST /sessions/{id}/loadtests/local/{runId}/cancel", server.CancelLocalLoadHandler(store))
	mux.HandleFunc("POST /sessions/{id}/loadtests/local/{runId}/accept-costs", server.AcceptLocalCostsHandler(store))
	mux.HandleFunc("GET /sessions/{id}/measured-costs", server.ListAcceptedCostsHandler(store))
	mux.HandleFunc("POST /sessions/{id}/faults/local", server.RunLocalFaultHandler(store))
	mux.HandleFunc("GET /catalog/local-faults", server.LocalFaultCatalogHandler())
	mux.HandleFunc("GET /sessions/{id}/journeys/live", server.TestOffersHandler(store, samples))
	mux.HandleFunc("POST /sessions/{id}/journeys/live", server.RunLiveJourneysHandler(store))
	mux.HandleFunc("GET /sessions/{id}/code-analysis", server.GetCodeAnalysisHandler(store))
	mux.HandleFunc("POST /sessions/{id}/code-analysis", server.RunCodeAnalysisHandler(store))
	mux.HandleFunc("PUT /sessions/{id}/local/design", server.PutLocalDesignHandler(store))
	mux.HandleFunc("POST /sessions/{id}/local/check", server.CheckLocalHandler(store))
	mux.HandleFunc("POST /sessions/{id}/local/cancel", server.CancelLocalHandler(store))
	mux.HandleFunc("POST /sessions/{id}/local/stop", server.StopLocalHandler(store))
	mux.HandleFunc("GET /sessions/{id}/local", server.GetLocalHandler(store))
	mux.HandleFunc("GET /sessions/{id}/local/stream", server.StreamLocalHandler(store))
	mux.HandleFunc("GET /sessions/{id}/local/traffic", server.StreamTrafficHandler(store))
	mux.HandleFunc("GET /catalog/services", server.ListServiceCatalogHandler())
	mux.HandleFunc("GET /catalog/endpoints", server.ListEndpointServicesHandler())
	mux.HandleFunc("POST /canvas/endpoint-plan", server.PlanEndpointHandler())
	mux.HandleFunc("GET /catalog/coverage", server.CatalogCoverageHandler())
	mux.HandleFunc("GET /catalog/local-coverage", server.ListLocalCoverageHandler())
	mux.HandleFunc("GET /catalog/regions", server.ListRegionsHandler())
	mux.HandleFunc("POST /canvas/next-range", server.NextRangeHandler())
	mux.HandleFunc("POST /canvas/starter-network", server.StarterNetworkHandler())
	mux.HandleFunc("POST /canvas/place", server.PlaceHandler())
	mux.HandleFunc("POST /canvas/add-zone", server.AddZoneHandler())
	mux.HandleFunc("POST /canvas/derive", server.DeriveCanvasHandler(store))
	mux.HandleFunc("POST /canvas/wiring", server.WiringHandler(store))
	mux.HandleFunc("GET /samples", server.ListSamplesHandler(samples))
	mux.HandleFunc("GET /templates", server.ListTemplatesHandler())
	mux.HandleFunc("GET /templates/{id}", server.GetTemplateHandler())
	mux.HandleFunc("/openapi.json", server.OpenAPISpecHandler())
	mux.HandleFunc("/swagger", server.SwaggerUIHandler())

	mcpServer := server.NewMCPServer(store)
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpServer }, nil)
	mux.Handle("/mcp", mcpHandler)

	var handler http.Handler = mux
	if dir := os.Getenv("PREFLIGHT_CANVAS_DIR"); dir != "" { // the container image; elsewhere Vite serves the canvas
		if handler, err = server.WithCanvas(dir, mux); err != nil {
			log.Fatalf("assessd: PREFLIGHT_CANVAS_DIR: %v", err)
		}
	}

	port := os.Getenv("PREFLIGHT_ASSESSD_PORT")
	if port == "" {
		port = "8080"
	}
	addr := ":" + port
	log.Printf("assessd (P1) listening on %s — deterministic assessment engine, no credentials", addr)
	log.Printf("assessd (P1): SQLite store at %s (ADR-002)", dbPath)
	log.Fatal(http.ListenAndServe(addr, server.WithCORS(handler)))
}
