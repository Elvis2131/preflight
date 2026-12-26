package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"preflight/server"
)

// GET /projects lists every project with its id. Before there were projects nobody could know the id of somebody
// else's design; now a page from anywhere could read the list and then change or delete each one. So only the
// workspace itself, which is served from the same computer as this server, may use the projects from a browser.

func openMemory(t *testing.T) *server.Store {
	t.Helper()
	store, err := server.OpenStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func fromPage(t *testing.T, h http.Handler, method, path, host, origin, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestProjects_APageFromElsewhereCannotReachThem(t *testing.T) {
	routes := projectRoutes(openMemory(t))
	id := created(t, routes, projectContent("Shop"))
	h := server.WithCORS(routes)
	body := asJSON(t, fields{"content": projectContent("Taken over"), "revision": 1})
	for _, origin := range []string{"https://evil.example", "null", "http://localhost.evil.example", "http://127.0.0.1.evil.example", "http://evil.example:8080", "not an address"} {
		for _, c := range [][2]string{{"GET", "/projects"}, {"GET", "/projects/" + id}, {"POST", "/projects"}, {"PUT", "/projects/" + id}, {"DELETE", "/projects/" + id}, {"OPTIONS", "/projects/" + id}, {"DELETE", "//projects/" + id}, {"DELETE", "/%70rojects/" + id}} {
			rec := fromPage(t, h, c[0], c[1], "localhost:8080", origin, body)
			if rec.Code < 300 || rec.Header().Get("Access-Control-Allow-Origin") != "" || strings.Contains(rec.Body.String(), id) {
				t.Errorf("%s %s from %q = %d, allowed for %q", c[0], c[1], origin, rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
			}
		}
	}
	code, answer := projectCall(t, routes, "GET", "/projects/"+id, nil)
	if code != 200 || answer["revision"] != 1.0 {
		t.Fatalf("the project was changed: %d %v", code, answer)
	}
}

// The settings say where the language model is and which key goes there. A page that could change the address would get the key.
func TestSettings_APageFromElsewhereCannotReachThem(t *testing.T) {
	store := openMemory(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /settings/llm", server.GetLLMSettingsHandler(store))
	mux.HandleFunc("PUT /settings/llm", server.PutLLMSettingsHandler(store))
	mux.HandleFunc("PUT /settings/floci", server.PutFlociSettingsHandler(store))
	mux.HandleFunc("PUT /settings/k6", server.PutK6SettingsHandler(store))
	h := server.WithCORS(mux)
	before := fromPage(t, h, "GET", "/settings/llm", "localhost:8080", "http://localhost:5173", "")
	if before.Code != 200 || before.Header().Get("Access-Control-Allow-Origin") != "http://localhost:5173" {
		t.Fatalf("the workspace gets %d, allowed for %q", before.Code, before.Header().Get("Access-Control-Allow-Origin"))
	}
	for _, c := range [][2]string{{"GET", "/settings/llm"}, {"PUT", "/settings/llm"}, {"OPTIONS", "/settings/llm"}, {"PUT", "/settings/floci"}, {"PUT", "/settings/k6"}, {"PUT", "//settings/llm"}} {
		rec := fromPage(t, h, c[0], c[1], "localhost:8080", "https://evil.example", `{"mode":"custom","base_url":"https://evil.example/v1","model":"m","key_name":"EXAMPLE"}`)
		if rec.Code != http.StatusForbidden || rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s %s = %d, allowed for %q", c[0], c[1], rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
		}
	}
	if after := fromPage(t, h, "GET", "/settings/llm", "localhost:8080", "", ""); after.Body.String() != before.Body.String() {
		t.Errorf("the setting was changed: %s", after.Body)
	}
}

func TestProjects_TheWorkspaceReachesThemWhereverItIsServed(t *testing.T) {
	routes := projectRoutes(openMemory(t))
	id := created(t, routes, projectContent("Shop"))
	h := server.WithCORS(routes)
	for _, c := range [][2]string{
		{"localhost:8080", "http://localhost:5173"}, {"localhost:8080", "http://127.0.0.1:5173"}, {"127.0.0.1:8080", "http://localhost:5173"},
		{"[::1]:8080", "http://localhost:5173"}, {"192.168.1.20:8080", "http://192.168.1.20:5173"}, {"Preflight.test:8080", "https://preflight.test"},
	} {
		rec := fromPage(t, h, "GET", "/projects/"+id, c[0], c[1], "")
		if rec.Code != 200 || rec.Header().Get("Access-Control-Allow-Origin") != c[1] || !strings.Contains(rec.Header().Get("Vary"), "Origin") {
			t.Errorf("%s from %s = %d, allowed for %q", c[0], c[1], rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
		}
		asked := fromPage(t, h, "OPTIONS", "/projects/"+id, c[0], c[1], "")
		if asked.Code != 204 || !strings.Contains(asked.Header().Get("Access-Control-Allow-Methods"), "DELETE") {
			t.Errorf("the browser's question before DELETE from %s = %d", c[1], asked.Code)
		}
	}
	// A program that is no browser sends no origin, and the other routes are as open as they were.
	if rec := fromPage(t, h, "GET", "/projects", "localhost:8080", "", ""); rec.Code != 200 {
		t.Errorf("without an origin = %d", rec.Code)
	}
	if rec := fromPage(t, h, "POST", "/canvas/move-region", "localhost:8080", "https://elsewhere.example", "{}"); rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("another route is closed too: %v", rec.Header())
	}
}
