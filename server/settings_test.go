package server_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"preflight/core"
	"preflight/server"
)

func settingsStore(t *testing.T) *server.Store {
	t.Helper()
	store, err := server.OpenStore(t.TempDir() + "/s.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func do(h http.Handler, method, body string) (*httptest.ResponseRecorder, map[string]any) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, "/x", strings.NewReader(body)))
	var m map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	return rec, m
}

func TestFlociSettings_ManagedByDefault_ExternalIsNormalisedAndPersisted(t *testing.T) {
	store := settingsStore(t)
	rec, m := do(server.GetFlociSettingsHandler(store), "GET", "")
	if rec.Code != 200 || m["mode"] != "managed" || m["endpoint"] != nil {
		t.Fatalf("default = %d %v; want managed with no endpoint", rec.Code, m)
	}
	rec, m = do(server.PutFlociSettingsHandler(store), "PUT", `{"mode":"external","endpoint":" HTTP://Floci.Example.com:4566/ "}`)
	if rec.Code != 200 || m["mode"] != "external" || m["endpoint"] != "http://floci.example.com:4566" {
		t.Fatalf("external = %d %v", rec.Code, m)
	}
	if ws, _ := m["warnings"].([]any); len(ws) < 2 {
		t.Errorf("an external setting should warn about coverage and one-environment-at-a-time; got %v", m["warnings"])
	}
	// It survives: a fresh read, as after a reload or a restart.
	_, m = do(server.GetFlociSettingsHandler(store), "GET", "")
	if m["mode"] != "external" || m["endpoint"] != "http://floci.example.com:4566" {
		t.Errorf("after reload = %v", m)
	}
	// Back to managed clears the address.
	_, m = do(server.PutFlociSettingsHandler(store), "PUT", `{"mode":"managed","endpoint":"http://ignored:1"}`)
	if m["mode"] != "managed" || m["endpoint"] != nil {
		t.Errorf("managed = %v; want the address cleared", m)
	}
}

func TestFlociSettings_RefusesAddressesThatMustNeverBeUsed_WithTheReason(t *testing.T) {
	store := settingsStore(t)
	for in, want := range map[string]string{
		`{"mode":"external","endpoint":"https://sqs.us-east-1.amazonaws.com:443"}`: "AWS address",
		`{"mode":"external","endpoint":"http://169.254.169.254:80"}`:               "link-local",
		`{"mode":"external","endpoint":"http://user:hunter2pw@10.0.0.5:4566"}`:     "username or password",
		`{"mode":"external","endpoint":"http://10.0.0.5:4566/path"}`:               "no path",
		`{"mode":"external","endpoint":"http://10.0.0.5"}`:                         "Add the port",
		`{"mode":"external","endpoint":""}`:                                        "Enter the address",
		`{"mode":"sideways"}`:                                                      "Choose",
	} {
		rec, m := do(server.PutFlociSettingsHandler(store), "PUT", in)
		if rec.Code != http.StatusUnprocessableEntity || m["error_code"] != "invalid_floci_endpoint" || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: %d %s; want 422 invalid_floci_endpoint mentioning %q", in, rec.Code, rec.Body.String(), want)
		}
		if strings.Contains(rec.Body.String(), "hunter2pw") {
			t.Errorf("%s: the response repeats a credential", in)
		}
	}
	if rec, _ := do(server.PutFlociSettingsHandler(store), "PUT", `not json`); rec.Code != http.StatusBadRequest {
		t.Errorf("malformed body = %d", rec.Code)
	}
	// None of the refusals changed the stored setting.
	if _, m := do(server.GetFlociSettingsHandler(store), "GET", ""); m["mode"] != "managed" {
		t.Errorf("a refused save changed the setting: %v", m)
	}
}

// A value that was stored but no longer passes the rules, or is unreadable, is never used: the
// safe answer is managed.
func TestFlociSettings_ACorruptStoredValueFallsBackToManaged(t *testing.T) {
	store := settingsStore(t)
	// Not reachable through the API; written the way a damaged or hand-edited store would be.
	for _, js := range []string{`{"mode":"external","endpoint":"https://sts.amazonaws.com:443"}`, `{"mode":"external"}`, `garbage`, `{"mode":"nonsense"}`} {
		if err := store.RawSetSettingForTest("floci", js); err != nil {
			t.Fatal(err)
		}
		st, err := store.GetFlociSettings()
		if err != nil || st.Mode != server.FlociManaged || st.Endpoint != "" {
			t.Errorf("stored %s -> %+v, %v; want managed", js, st, err)
		}
	}
}

// fakeRunner stands in for P3: it records what P1 asked and answers.
type fakeRunner struct {
	mu       sync.Mutex
	requests []map[string]string
	headers  []http.Header
	answer   map[string]any
}

func (f *fakeRunner) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.requests = append(f.requests, body)
		f.headers = append(f.headers, r.Header.Clone())
		f.mu.Unlock()
		if r.URL.Path != "/v1/floci/check" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(f.answer)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCheckFloci_ShapeCheckedHereBeforeTheRunnerIsAsked_AndRelayedFromTheRunner(t *testing.T) {
	store := settingsStore(t)
	fr := &fakeRunner{answer: map[string]any{"ok": true, "message": "Connected: this is Floci 2.2.0.", "flociVersion": "2.2.0"}}
	store.AttachRunner(fr.server(t).URL)

	// An address that must never be contacted is refused by P1 itself.
	_, m := do(server.CheckFlociHandler(store), "POST", `{"endpoint":"https://sqs.us-east-1.amazonaws.com:443"}`)
	if m["ok"] != false || m["layer"] != "endpoint" || !strings.Contains(m["message"].(string), "AWS address") {
		t.Errorf("AWS address: %v", m)
	}
	if len(fr.requests) != 0 {
		t.Fatalf("the runner was asked to contact %v", fr.requests)
	}

	// A good address is passed on, normalised, with the runner header and a JSON body.
	_, m = do(server.CheckFlociHandler(store), "POST", `{"endpoint":"HTTP://10.0.0.5:4566/"}`)
	if m["ok"] != true || m["flociVersion"] != "2.2.0" {
		t.Errorf("relay: %v", m)
	}
	if len(fr.requests) != 1 || fr.requests[0]["endpoint"] != "http://10.0.0.5:4566" {
		t.Errorf("runner request = %v; want the normalised address", fr.requests)
	}
	if fr.headers[0].Get("X-Preflight-Runner") != "1" || fr.headers[0].Get("Content-Type") != "application/json" {
		t.Errorf("headers = %v", fr.headers[0])
	}

	// A runner's refusal is relayed as an outcome, not an error.
	fr.answer = map[string]any{"ok": false, "layer": "identity", "message": "endpoint runs Floci 1.0.0; the pinned version is 2.2.0"}
	_, m = do(server.CheckFlociHandler(store), "POST", `{"endpoint":"http://10.0.0.5:4566"}`)
	if m["ok"] != false || m["layer"] != "identity" || !strings.Contains(m["message"].(string), "pinned version") {
		t.Errorf("identity refusal: %v", m)
	}
}

func TestCheckFloci_UsesTheSavedServerWhenNoneIsGiven_AndManagedHasNothingToTest(t *testing.T) {
	store := settingsStore(t)
	fr := &fakeRunner{answer: map[string]any{"ok": true, "message": "Connected."}}
	store.AttachRunner(fr.server(t).URL)

	_, m := do(server.CheckFlociHandler(store), "POST", `{}`)
	if m["ok"] != true || m["managed"] != true {
		t.Errorf("managed: %v", m)
	}
	if len(fr.requests) != 0 {
		t.Error("the runner was asked to test a managed Floci")
	}

	if _, err := store.SetFlociSettings(server.FlociSettings{Mode: server.FlociExternal, Endpoint: "http://10.0.0.9:4566"}); err != nil {
		t.Fatal(err)
	}
	_, m = do(server.CheckFlociHandler(store), "POST", `{}`)
	if m["ok"] != true || len(fr.requests) != 1 || fr.requests[0]["endpoint"] != "http://10.0.0.9:4566" {
		t.Errorf("saved server: %v %v", m, fr.requests)
	}
}

func TestCheckFloci_WithoutARunnerIsUnavailableNotAnError500(t *testing.T) {
	store := settingsStore(t)
	rec, m := do(server.CheckFlociHandler(store), "POST", `{"endpoint":"http://10.0.0.5:4566"}`)
	if rec.Code != http.StatusServiceUnavailable || m["error_code"] != "runner_unavailable" {
		t.Errorf("no runner: %d %v", rec.Code, m)
	}
}

// Apps are told the address of the Floci the user configured, by the name a container has for it. That it may be out of reach
// is said where it is: with Docker Engine on Linux, in the preview and in Settings.
func TestWiringHandler_UsesTheConfiguredFlociAddress_AndWarnsWhereAContainerMayNotReachIt(t *testing.T) {
	store := settingsStore(t)
	doc, _ := linkedTemplate(t, "event-driven")
	post := func() []struct {
		Vars     []struct{ Name, Value string } `json:"vars"`
		Warnings []string                       `json:"warnings"`
	} {
		body, _ := json.Marshal(server.WiringRequest{Canvas: doc})
		rec := httptest.NewRecorder()
		server.WiringHandler(store).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/canvas/wiring", bytes.NewReader(body)))
		var plan []struct {
			Vars     []struct{ Name, Value string } `json:"vars"`
			Warnings []string                       `json:"warnings"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil || len(plan) != 1 {
			t.Fatalf("plan: %v %s", err, rec.Body.String())
		}
		return plan
	}
	endpointOf := func(p []struct {
		Vars     []struct{ Name, Value string } `json:"vars"`
		Warnings []string                       `json:"warnings"`
	}) string {
		for _, v := range p[0].Vars {
			if v.Name == "AWS_ENDPOINT_URL" {
				return v.Value
			}
		}
		return ""
	}
	if got := endpointOf(post()); got != server.DefaultWiringEndpoint {
		t.Errorf("managed endpoint = %q", got)
	}
	store.SetFlociSettings(server.FlociSettings{Mode: server.FlociExternal, Endpoint: "http://10.0.0.5:4566"})
	p := post()
	if endpointOf(p) != "http://10.0.0.5:4566" || len(p[0].Warnings) != 0 {
		t.Errorf("external: endpoint %q warnings %v", endpointOf(p), p[0].Warnings)
	}
	store.SetFlociSettings(server.FlociSettings{Mode: server.FlociExternal, Endpoint: "http://localhost:4566"})
	p = post()
	if endpointOf(p) != "http://host.docker.internal:4566" || len(p[0].Warnings) != 0 {
		t.Errorf("on this computer, without a runner: endpoint %q warnings %v", endpointOf(p), p[0].Warnings)
	}
	fr := &fakeLocalRunner{}
	store.AttachRunner(fr.serve(t).URL)
	for needs, warned := range map[string]bool{"": false, `{"os":"darwin","needs":[]}`: false, `{"os":"linux","needs":[]}`: false, `{"os":"linux","needs":[],"engineOnLinux":true}`: true} {
		fr.mu.Lock()
		fr.needs = needs
		fr.mu.Unlock()
		p = post()
		if endpointOf(p) != "http://host.docker.internal:4566" || (len(p[0].Warnings) == 1 && strings.Contains(p[0].Warnings[0], "Docker Engine on Linux")) != warned {
			t.Errorf("a runner that says %s: endpoint %q warnings %v", needs, endpointOf(p), p[0].Warnings)
		}
		rec, _ := do(server.GetFlociSettingsHandler(store), "GET", "")
		if strings.Contains(rec.Body.String(), "Docker Engine on Linux") != warned {
			t.Errorf("a runner that says %s: Settings says %s", needs, rec.Body)
		}
	}
	// A server somewhere else has nothing to do with the Docker here, so nobody is asked.
	fr.mu.Lock()
	asked := len(fr.asked)
	fr.mu.Unlock()
	store.SetFlociSettings(server.FlociSettings{Mode: server.FlociExternal, Endpoint: "http://10.0.0.5:4566"})
	if p = post(); len(p[0].Warnings) != 0 || len(fr.asked) != asked {
		t.Errorf("another computer: warnings %v, and the runner was asked %d times more", p[0].Warnings, len(fr.asked)-asked)
	}
	_ = core.NodeTypeCompute
}
