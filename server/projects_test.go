package server_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"preflight/core"
	"preflight/server"
)

// A project is a design with a name that the server keeps. Its id is the id of its session, so tests, reports,
// scenarios and accepted warnings belong to it. Whoever saves says which revision was read: a project that somebody
// else changed meanwhile is given back and never written over.

func projectRoutes(store *server.Store) http.Handler {
	mux := http.NewServeMux()
	server.Projects(mux, store)
	return mux
}

func projectCall(t *testing.T, h http.Handler, method, path string, body any) (int, map[string]any) {
	t.Helper()
	text, ok := body.(string)
	if !ok && body != nil {
		text = asJSON(t, body)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(text)))
	var out map[string]any
	if strings.HasPrefix(strings.TrimSpace(rec.Body.String()), "{") {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	return rec.Code, out
}

type fields = map[string]any

func projectContent(name string, nodes ...any) fields {
	if nodes == nil {
		nodes = []any{}
	}
	return fields{
		"workload": fields{"schema_version": "1.0.0", "name": name, "regions": []any{"eu-west-1"}},
		"canvas":   fields{"nodes": nodes, "edges": []any{}},
		"layout":   fields{},
	}
}

func created(t *testing.T, h http.Handler, content fields) string {
	t.Helper()
	code, got := projectCall(t, h, "POST", "/projects", fields{"content": content})
	if code != http.StatusCreated || got["id"] == "" || got["revision"] != 1.0 {
		t.Fatalf("create = %d %v", code, got)
	}
	return got["id"].(string)
}

func TestProjects_ComeBackAsTheyWereSaved(t *testing.T) {
	h := projectRoutes(settingsStore(t))
	// What this version does not know may come from a newer one. It is kept, also inside a service.
	content := projectContent("Shop", fields{"id": "db", "type": "managed_database", "label": "Orders", "capability": fields{}, "from_a_newer_version": []any{1.0, "two"}})
	content["also_newer"] = fields{"kept": true}
	id := created(t, h, content)
	code, got := projectCall(t, h, "GET", "/projects/"+id, nil)
	if code != 200 || !reflect.DeepEqual(got["content"], any(content)) {
		t.Errorf("GET = %d\n%s\nwant the content\n%s", code, asJSON(t, got["content"]), asJSON(t, content))
	}
	if got["latest_version"] != 0.0 || got["changed_at"] == "" || got["created_at"] == "" {
		t.Errorf("GET = %v", got)
	}

	content["layout"] = fields{"db": fields{"x": 12.5, "y": -3.0}}
	code, got = projectCall(t, h, "PUT", "/projects/"+id, fields{"revision": 1, "content": content})
	if code != 200 || got["revision"] != 2.0 || !reflect.DeepEqual(got["content"], any(content)) {
		t.Errorf("PUT = %d %v", code, got)
	}
}

func TestProjects_AnotherRevisionIsNeverWrittenOver(t *testing.T) {
	h := projectRoutes(settingsStore(t))
	id := created(t, h, projectContent("One"))
	if code, _ := projectCall(t, h, "PUT", "/projects/"+id, fields{"revision": 1, "content": projectContent("Two")}); code != 200 {
		t.Fatalf("first save = %d", code)
	}
	code, got := projectCall(t, h, "PUT", "/projects/"+id, fields{"revision": 1, "content": projectContent("Three")})
	if code != http.StatusConflict || got["error_code"] != "project_changed" {
		t.Fatalf("a save from an old revision = %d %v", code, got)
	}
	current, _ := got["project"].(fields)
	if current == nil || current["revision"] != 2.0 || !reflect.DeepEqual(current["content"], any(projectContent("Two"))) {
		t.Errorf("the answer has to hold the project as it is now, got %v", current)
	}
	if _, now := projectCall(t, h, "GET", "/projects/"+id, nil); now["revision"] != 2.0 {
		t.Errorf("the refused save changed something: %v", now)
	}
}

// An answer can get lost on its way. Whoever sends the same again has saved it.
func TestProjects_SavingTheSameAgainChangesNothing(t *testing.T) {
	h := projectRoutes(settingsStore(t))
	id := created(t, h, projectContent("One"))
	_, first := projectCall(t, h, "PUT", "/projects/"+id, fields{"revision": 1, "content": projectContent("Two")})
	code, again := projectCall(t, h, "PUT", "/projects/"+id, fields{"revision": 1, "content": projectContent("Two")})
	if code != 200 || again["revision"] != 2.0 || again["changed_at"] != first["changed_at"] {
		t.Errorf("the same again = %d %v, want what the first save answered: %v", code, again, first)
	}
	// The same for a new project whose maker chose the id.
	body := fields{"id": "chosen-by-the-browser", "content": projectContent("Mine")}
	for range 2 {
		if code, got := projectCall(t, h, "POST", "/projects", body); code != http.StatusCreated || got["id"] != "chosen-by-the-browser" || got["revision"] != 1.0 {
			t.Errorf("create with an id = %d %v", code, got)
		}
	}
	body["content"] = projectContent("Another")
	if code, got := projectCall(t, h, "POST", "/projects", body); code != http.StatusConflict || got["error_code"] != "project_exists" {
		t.Errorf("another project with a used id = %d %v", code, got)
	}
}

func TestProjects_OfManySavesAtOnceOneWins(t *testing.T) {
	h := projectRoutes(settingsStore(t))
	id := created(t, h, projectContent("Start"))
	const writers = 12
	codes := make([]int, writers)
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			rec := httptest.NewRecorder()
			body, _ := json.Marshal(fields{"revision": 1, "content": projectContent(fmt.Sprintf("Writer %d", i))})
			h.ServeHTTP(rec, httptest.NewRequest("PUT", "/projects/"+id, strings.NewReader(string(body))))
			codes[i] = rec.Code
		})
	}
	wg.Wait()
	saved := 0
	for _, code := range codes {
		if code == 200 {
			saved++
		} else if code != http.StatusConflict {
			t.Errorf("a save answered %d", code)
		}
	}
	if _, now := projectCall(t, h, "GET", "/projects/"+id, nil); saved != 1 || now["revision"] != 2.0 {
		t.Errorf("%d saves went through, revision %v", saved, now["revision"])
	}
}

func TestProjects_ALargeDesign(t *testing.T) {
	h := projectRoutes(settingsStore(t))
	var nodes []any
	layout := fields{}
	for i := range 3000 {
		id := fmt.Sprintf("service-%d", i)
		nodes = append(nodes, fields{"id": id, "type": "compute", "label": "Service " + id, "capability": fields{}, "service_id": "aws_instance", "sizing": fields{"instance_class": "m7g.large"}})
		layout[id] = fields{"x": float64(i), "y": float64(2 * i)}
	}
	content := projectContent("Large", nodes...)
	content["layout"] = layout
	id := created(t, h, content)
	if _, got := projectCall(t, h, "GET", "/projects/"+id, nil); !reflect.DeepEqual(got["content"], any(content)) {
		t.Error("a large design did not come back whole")
	}
}

func TestProjects_List(t *testing.T) {
	store := settingsStore(t)
	h := projectRoutes(store)
	// A session of an agent, or from before projects, is no project.
	if err := store.EnsureSession("agent"); err != nil {
		t.Fatal(err)
	}
	if rec, _ := do(h, "GET", ""); rec.Code != 404 {
		t.Fatalf("the routes of the test: %d", rec.Code)
	}
	list := func() []server.ProjectSummary {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/projects", nil))
		var out []server.ProjectSummary
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 {
			t.Fatalf("GET /projects = %d %s", rec.Code, rec.Body)
		}
		return out
	}
	if got := list(); got == nil || len(got) != 0 {
		t.Fatalf("without a project the list is empty and not null, got %v", got)
	}
	first := created(t, h, projectContent("First"))
	drawn := projectContent("Second", fields{"id": "a", "type": "compute", "label": "A", "capability": fields{}, "service_id": "aws_instance"}, fields{"id": "b", "type": "network_boundary", "label": "B", "capability": fields{}, "service_id": "aws_vpc"})
	drawn["layout"] = fields{"b": fields{"x": 1.0, "y": 2.0, "width": 300.0, "height": 200.0, "placed": true}}
	drawn["view"] = fields{"network": false}
	second := created(t, h, drawn)
	got := list()
	if len(got) != 2 || got[0].ID != second || got[1].ID != first {
		t.Fatalf("the one changed last comes first, got %+v", got)
	}
	want := []server.ProjectPart{{Type: core.NodeTypeCompute, ServiceID: "aws_instance"}, {Type: core.NodeTypeNetworkBoundary, ServiceID: "aws_vpc", X: 1, Y: 2, Width: 300, Height: 200, Placed: true}}
	if got[0].Name != "Second" || !reflect.DeepEqual(got[0].Regions, []string{"eu-west-1"}) || got[0].ChangedAt == "" || !reflect.DeepEqual(got[0].Parts, want) {
		t.Errorf("summary = %+v", got[0])
	}
	if got[0].Network || !got[1].Network {
		t.Error("the network is on the drawing unless the project says it is not")
	}
	if code, _ := projectCall(t, h, "PUT", "/projects/"+first, fields{"revision": 1, "content": projectContent("First again")}); code != 200 {
		t.Fatal(code)
	}
	if got := list(); got[0].ID != first || got[0].Name != "First again" {
		t.Errorf("after a change it comes first, got %+v", got)
	}
}

func TestProjects_AProblemIsSaidAtItsField(t *testing.T) {
	h := projectRoutes(settingsStore(t))
	id := created(t, h, projectContent("Fine"))
	workload := func(changed fields) fields {
		w := fields{"schema_version": "1.0.0", "name": "Shop", "regions": []any{"eu-west-1"}}
		for k, v := range changed {
			w[k] = v
		}
		return w
	}
	for _, c := range []struct {
		name     string
		workload fields
		field    string
		says     string
	}{
		{"no name", workload(fields{"name": "  "}), "name", "Give the project a name."},
		{"a very long name", workload(fields{"name": strings.Repeat("a", 121)}), "name", "at most 120"},
		{"no region", workload(fields{"regions": []any{}}), "regions.0", "Choose a region."},
		{"no second region", workload(fields{"regions": []any{"eu-west-1", " "}}), "regions.1", "Choose a region"},
		{"a region twice", workload(fields{"regions": []any{"eu-west-1", "eu-west-1"}}), "regions.1", "eu-west-1 is there already"},
		{"no range", workload(fields{"network_ranges": []any{fields{"region": "eu-west-1", "cidr": "10.0.0/12"}}}), "network_ranges.0", "10.0.0.0/12"},
		{"an IPv6 range", workload(fields{"network_ranges": []any{fields{"region": "eu-west-1", "cidr": "fd00::/8"}}}), "network_ranges.0", "IPv4"},
		{"a range AWS keeps back", workload(fields{"network_ranges": []any{fields{"region": "eu-west-1", "cidr": "127.0.0.0/12"}}}), "network_ranges.0", "AWS takes no network in 127.0.0.0/8. Write another range, like 10.0.0.0/12."},
		{"a range too small for a network", workload(fields{"network_ranges": []any{fields{"region": "eu-west-1", "cidr": "10.0.0.0/29"}}}), "network_ranges.0", "too small"},
	} {
		content := projectContent("x")
		content["workload"] = c.workload
		for _, ask := range []struct{ method, path string }{{"POST", "/projects"}, {"PUT", "/projects/" + id}} {
			code, got := projectCall(t, h, ask.method, ask.path, fields{"revision": 1, "content": content})
			problems, _ := got["fields"].([]any)
			if code != http.StatusUnprocessableEntity || got["error_code"] != "invalid_project" || len(problems) != 1 {
				t.Errorf("%s, %s: %d %v", c.name, ask.method, code, got)
				continue
			}
			p := problems[0].(fields)
			if p["field"] != c.field || !strings.Contains(p["message"].(string), c.says) {
				t.Errorf("%s: %v, want %q at %s", c.name, p, c.says, c.field)
			}
		}
		code, got := projectCall(t, h, "POST", "/projects/check", fields{"workload": c.workload})
		if problems, _ := got["fields"].([]any); code != 200 || len(problems) != 1 || problems[0].(fields)["field"] != c.field {
			t.Errorf("%s: the check says %d %v", c.name, code, got)
		}
	}
	for _, body := range []string{`{`, `{"revision":1}`, `{"revision":1,"content":[]}`, `{"revision":1,"content":{"workload":{"name":"a","regions":["b"]},"canvas":{"nodes":7}}}`} {
		if code, got := projectCall(t, h, "PUT", "/projects/"+id, body); code != http.StatusBadRequest || got["error_code"] != "invalid_request_body" {
			t.Errorf("%s = %d %v", body, code, got)
		}
	}
	if _, now := projectCall(t, h, "GET", "/projects/"+id, nil); now["revision"] != 1.0 {
		t.Errorf("something refused was saved: %v", now)
	}
}

// A version that knew less stored a range AWS refuses. The work on that project is stored all the same, and nothing new
// that is wrong is.
func TestProjects_WhatWasWrongBeforeStopsNoSave(t *testing.T) {
	store := openMemory(t)
	h := projectRoutes(store)
	id := created(t, h, projectContent("x"))
	with := func(name, cidr string) fields {
		content := projectContent(name)
		content["workload"].(fields)["network_ranges"] = []any{fields{"region": "eu-west-1", "cidr": cidr}}
		return content
	}
	old, err := json.Marshal(with("Shop", "127.0.0.0/16"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.StoreContentForTest(id, string(old)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, cidr string
		revision   float64
		code       int
	}{{"Went on", "127.0.0.0/16", 1, 200}, {" ", "127.0.0.0/16", 2, 422}, {"Went on", "169.254.0.0/16", 2, 422}, {"Went on", "10.0.0.0/16", 2, 200}, {"Went on", "127.0.0.0/16", 3, 422}} {
		code, got := projectCall(t, h, "PUT", "/projects/"+id, fields{"revision": c.revision, "content": with(c.name, c.cidr)})
		if code != c.code {
			t.Errorf("%q with %s: %d %v, want %d", c.name, c.cidr, code, got, c.code)
		}
	}
	if code, _ := projectCall(t, h, "PUT", "/projects/gone", fields{"revision": 1, "content": with(" ", "10.0.0.0/16")}); code != 404 {
		t.Errorf("a project that is not there: %d", code)
	}
}

func TestProjects_WhatARangeHasRoomFor(t *testing.T) {
	h := projectRoutes(settingsStore(t))
	for typed, want := range map[string]struct{ cidr, says string }{
		"10.0.0.0/12":    {"10.0.0.0/12", "Room for 16 VPCs of 65,536 addresses each."},
		" 10.0.0.0/8 ":   {"10.0.0.0/8", "Room for 256 VPCs of 65,536 addresses each."},
		"10.0.0.0/15":    {"10.0.0.0/15", "Room for 2 VPCs of 65,536 addresses each."},
		"172.16.0.0/16":  {"172.16.0.0/16", "Room for one VPC of 65,536 addresses, or several smaller ones."},
		"10.0.0.0/20":    {"10.0.0.0/20", "Room for one VPC of 4,096 addresses, or several smaller ones."},
		"10.0.0.0/28":    {"10.0.0.0/28", "Room for one VPC of 16 addresses, the smallest there is."},
		"10.20.30.40/12": {"10.16.0.0/12", "This range starts at 10.16.0.0. Room for 16 VPCs of 65,536 addresses each."},
	} {
		code, got := projectCall(t, h, "POST", "/projects/check", fields{"workload": fields{"name": "Shop", "regions": []any{"eu-west-1"}, "network_ranges": []any{fields{"region": "eu-west-1", "cidr": typed}}}})
		if code != 200 || !reflect.DeepEqual(got["fields"], any([]any{})) || !reflect.DeepEqual(got["network_ranges"], any([]any{fields{"region": "eu-west-1", "cidr": want.cidr, "says": want.says}})) {
			t.Errorf("%q = %d %s", typed, code, asJSON(t, got))
		}
	}
	_, got := projectCall(t, h, "POST", "/projects/check", fields{"workload": fields{"name": "Shop", "regions": []any{"eu-west-1", "us-east-1"}, "network_ranges": []any{
		fields{"region": "eu-west-1", "cidr": "10.0.0.0/12"}, fields{"region": "us-east-1", "cidr": "10.1.0.0/16"}}}})
	ranges, _ := got["network_ranges"].([]any)
	if len(ranges) != 2 || !strings.HasSuffix(ranges[1].(fields)["says"].(string), "It overlaps the range of eu-west-1.") {
		t.Errorf("two regions with one range: %s", asJSON(t, got))
	}
}

// The id of a project is the id of its session. Deleting it takes everything that belongs to it, and nothing else.
func TestProjects_DeletingOneTakesAllThatBelongsToItAndNothingElse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	store, err := server.OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	h := projectRoutes(store)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	id := created(t, h, projectContent("Gone"))
	w := baseInlineWorkload(nil)
	for _, session := range []string{id, "agent"} {
		if _, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: session, Canvas: scenarioDoc(true), Workload: &w}); err != nil {
			t.Fatal(err)
		}
		if err := store.SaveScenario(session, core.SavedScenario{Name: "lose db1", Faults: []core.Fault{{Type: "node_loss", Target: "db1"}}}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.AppendRunEvent(session, server.RunEvent{Source: "p1"}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.AddLocalRecord(session, "journeys", fields{"a": 1}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO settings (key, value_json, updated_at) VALUES (?, '{}', '')`, "loadtest:"+session+":run1"); err != nil {
			t.Fatal(err)
		}
	}
	if _, got := projectCall(t, h, "GET", "/projects/"+id, nil); got["latest_version"] != 1.0 {
		t.Errorf("a tested project says so: %v", got["latest_version"])
	}

	of := func(session string) (rows map[string]int) {
		rows = map[string]int{}
		tables, err := db.Query(`SELECT m.name FROM sqlite_master m JOIN pragma_table_info(m.name) c ON c.name = 'session_id' WHERE m.type = 'table'`)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for tables.Next() {
			var name string
			if err := tables.Scan(&name); err != nil {
				t.Fatal(err)
			}
			names = append(names, name)
		}
		tables.Close()
		for _, name := range names {
			var n int
			if err := db.QueryRow(`SELECT count(*) FROM `+name+` WHERE session_id = ?`, session).Scan(&n); err != nil {
				t.Fatal(err)
			}
			rows[name] = n
		}
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM settings WHERE key LIKE '%:' || ? || '%'`, session).Scan(&n); err != nil {
			t.Fatal(err)
		}
		rows["settings"] = n
		if err := db.QueryRow(`SELECT count(*) FROM sessions WHERE id = ?`, session).Scan(&n); err != nil {
			t.Fatal(err)
		}
		rows["sessions"] = n
		return rows
	}
	before := of("agent")
	if mine := of(id); mine["projects"] != 1 || mine["versions"] != 1 || mine["scenarios"] != 1 || mine["local_events"] != 1 || mine["settings"] != 2 {
		t.Fatalf("the test has nothing to delete: %v", mine)
	}
	if code, _ := projectCall(t, h, "DELETE", "/projects/"+id, nil); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
	for table, n := range of(id) {
		if n != 0 {
			t.Errorf("%d rows of the project are left in %s", n, table)
		}
	}
	if after := of("agent"); !reflect.DeepEqual(before, after) {
		t.Errorf("another session lost something: %v, before %v", after, before)
	}
	for _, ask := range []struct {
		method string
		body   any
	}{{"GET", nil}, {"DELETE", nil}, {"PUT", fields{"revision": 1, "content": projectContent("x")}}} {
		if code, got := projectCall(t, h, ask.method, "/projects/"+id, ask.body); code != 404 || got["error_code"] != "project_not_found" {
			t.Errorf("%s of a deleted project = %d %v", ask.method, code, got)
		}
	}
	// A session that is no project cannot be deleted, read or written this way.
	if code, _ := projectCall(t, h, "DELETE", "/projects/agent", nil); code != 404 {
		t.Errorf("deleting a session that is no project = %d", code)
	}
}

// The settings of the whole app stand beside those of a session. A project with the name of one does not take it along.
func TestProjects_DeletingOneLeavesTheSettingsOfTheApp(t *testing.T) {
	store := openMemory(t)
	h := projectRoutes(store)
	for _, name := range []string{"floci", "k6", "llm"} {
		if err := store.RawSetSettingForTest(name, `{"kept":true}`); err != nil {
			t.Fatal(err)
		}
		content := projectContent("Named like a setting")
		if code, got := projectCall(t, h, "POST", "/projects", fields{"id": name, "content": content}); code != http.StatusCreated {
			t.Fatalf("create = %d %v", code, got)
		}
		if code, _ := projectCall(t, h, "DELETE", "/projects/"+name, nil); code != http.StatusNoContent {
			t.Fatalf("delete = %d", code)
		}
		if got, there := store.RawSettingForTest(name); !there || got != `{"kept":true}` {
			t.Errorf("the setting %s of the app is gone with the project: %q", name, got)
		}
	}
}

// Something that looks like a password in the link to an app is never stored. The rest is.
// Another project is saved at the same time, again and again. Deleting waits for its turn and is not refused.
func TestProjects_DeletingWhileOthersSave(t *testing.T) {
	store, err := server.OpenStore(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	h := projectRoutes(store)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for w := range 4 {
		id := created(t, h, projectContent(fmt.Sprintf("Busy %d", w)))
		wg.Go(func() {
			for n := 1; ; n++ {
				select {
				case <-stop:
					return
				default:
				}
				if code, body := projectCall(t, h, "PUT", "/projects/"+id, fields{"revision": n, "content": projectContent(fmt.Sprintf("Busy %d.%d", w, n))}); code != http.StatusOK {
					t.Errorf("saving while others are deleted: %d %v", code, body)
					return
				}
			}
		})
	}
	for n := range 150 {
		id := created(t, h, projectContent(fmt.Sprintf("Goes %d", n)))
		if code, body := projectCall(t, h, "DELETE", "/projects/"+id, nil); code != http.StatusNoContent {
			t.Errorf("deleting while others are saved: %d %v", code, body)
		}
	}
	close(stop)
	wg.Wait()
}

func TestProjects_APasswordInAnAppLinkIsNotStored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	store, err := server.OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	h := projectRoutes(store)
	const token = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	link := func(repo string) fields {
		return fields{"source": fields{"kind": "github", "repo": repo}, "dockerfile": "Dockerfile"}
	}
	content := projectContent("Shop",
		fields{"id": "bad", "type": "compute", "label": "Orders API", "capability": fields{}, "app_link": link("https://" + token + "@github.com/a/b")},
		fields{"id": "good", "type": "compute", "label": "Mail", "capability": fields{}, "app_link": link("a/b"), "newer": 1.0},
		fields{"id": "unfinished", "type": "compute", "label": "Later", "capability": fields{}, "app_link": link("")})
	code, got := projectCall(t, h, "POST", "/projects", fields{"content": content})
	left, _ := got["left_out"].([]any)
	if code != http.StatusCreated || len(left) != 1 || left[0].(fields)["node_id"] != "bad" || strings.Contains(asJSON(t, got), token) {
		t.Fatalf("create = %d %s", code, asJSON(t, got))
	}
	nodes := got["content"].(fields)["canvas"].(fields)["nodes"].([]any)
	if nodes[0].(fields)["app_link"] != nil || nodes[0].(fields)["label"] != "Orders API" || nodes[1].(fields)["app_link"] == nil || nodes[1].(fields)["newer"] != 1.0 || nodes[2].(fields)["app_link"] == nil {
		t.Errorf("stored = %s", asJSON(t, nodes))
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var kept string
	if err := db.QueryRow(`SELECT content_json FROM projects`).Scan(&kept); err != nil || strings.Contains(kept, token) {
		t.Errorf("the database holds the token (%v)", err)
	}
}

// A database from before projects opens as it was: its sessions stay, and none of them is shown as a project.
func TestProjects_ADatabaseFromBefore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	store, err := server.OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	w := baseInlineWorkload(nil)
	if _, err := server.AssessCanvas(store, server.AssessCanvasRequest{SessionID: "old", Canvas: scenarioDoc(true), Workload: &w}); err != nil {
		t.Fatal(err)
	}
	store.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP TABLE projects`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	if store, err = server.OpenStore(path); err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if v, ok, err := store.LatestVersion("old"); err != nil || !ok || v.VersionNumber != 1 {
		t.Errorf("the old session: %v %v %v", v.VersionNumber, ok, err)
	}
	rec := httptest.NewRecorder()
	h := projectRoutes(store)
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/projects", nil))
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("projects = %s", rec.Body)
	}
	if code, _ := projectCall(t, h, "GET", "/projects/old", nil); code != 404 {
		t.Errorf("an old session opened as a project = %d", code)
	}
}

func TestMoveRegion_SaysWhatIsTouchedAndHasTheChange(t *testing.T) {
	h := projectRoutes(settingsStore(t))
	code, got := projectCall(t, h, "POST", "/canvas/move-region", fields{"from": "eu-west-1", "to": "us-east-1", "canvas": fields{"edges": []any{}, "nodes": []any{
		fields{"id": "s", "type": "network_boundary", "service_id": "aws_subnet", "availability_zone": "eu-west-1b"},
	}}})
	if code != http.StatusOK || got["says"] != "1 subnet is in a zone of eu-west-1." {
		t.Fatalf("%d %v", code, got)
	}
	if moved := got["change"].(fields)["replace_nodes"].([]any)[0].(fields)["availability_zone"]; moved != "us-east-1b" {
		t.Errorf("the subnet goes to %v", moved)
	}
}
