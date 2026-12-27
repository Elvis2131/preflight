package server_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"preflight/core"
	"preflight/golden/templates"
	"preflight/server"
)

const goodSample = `{"name": "Fleet tracking", "template": "fleet-tracking", "parts": [
  {"node_id": "aws_lambda_function.position_writer", "service_id": "aws_lambda_function", "dockerfile": "position-writer/Dockerfile", "context": ".",
   "env_map": {"PREFLIGHT_TABLE_POSITIONS_AND_TRIPS_DYNAMODB_NAME": "POSITIONS_TABLE"}},
  {"node_id": "aws_eks_cluster.services", "service_id": "aws_eks_cluster", "dockerfile": "fleet-services/Dockerfile"}]}`

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// sampleDir is a folder of samples with one that is right.
func sampleDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, part := range []string{"position-writer", "fleet-services"} {
		write(t, filepath.Join(dir, "fleet", part, "Dockerfile"), "FROM scratch\n")
	}
	write(t, filepath.Join(dir, "fleet", "preflight.json"), goodSample)
	return dir
}

func TestSamples_AnswersWithLinksThatAreReady(t *testing.T) {
	dir := sampleDir(t)
	write(t, filepath.Join(dir, "orders-api", "Dockerfile"), "FROM scratch\n") // code that belongs to no template
	write(t, filepath.Join(dir, "README.md"), "x")
	rec := httptest.NewRecorder()
	server.ListSamplesHandler(dir)(rec, httptest.NewRequest("GET", "/samples", nil))
	at := filepath.Join(dir, "fleet")
	want := fmt.Sprintf(`[{"id":"fleet","name":"Fleet tracking","template":"fleet-tracking","parts":[`+
		`{"node_id":"aws_lambda_function.position_writer","service_id":"aws_lambda_function","app_link":{"source":{"kind":"local","path":%[1]q},"dockerfile":"position-writer/Dockerfile","context":".","env_map":{"PREFLIGHT_TABLE_POSITIONS_AND_TRIPS_DYNAMODB_NAME":"POSITIONS_TABLE"}}},`+
		`{"node_id":"aws_eks_cluster.services","service_id":"aws_eks_cluster","app_link":{"source":{"kind":"local","path":%[1]q},"dockerfile":"fleet-services/Dockerfile"}}]}]`, at)
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != 200 || got != want {
		t.Errorf("GET /samples = %d\n got %s\nwant %s", rec.Code, got, want)
	}

	// A folder that is named by a path from where the server runs still gives a whole path.
	t.Chdir(dir)
	got, err := server.ReadSamples(".")
	if err != nil || len(got) != 1 || !filepath.IsAbs(got[0].Parts[0].AppLink.Source.Path) {
		t.Errorf("from a relative folder: %+v %v", got, err)
	}
}

func TestSamples_NoFolderIsAnEmptyList(t *testing.T) {
	rec := httptest.NewRecorder()
	server.ListSamplesHandler(filepath.Join(t.TempDir(), "nothing"))(rec, httptest.NewRequest("GET", "/samples", nil))
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != 200 || got != "[]" {
		t.Errorf("GET /samples = %d %s, want 200 []", rec.Code, got)
	}
}

// One that is not right is left out as a whole, with the reason, and the others are still offered.
func TestSamples_AreHeldToTheRules(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	write(t, filepath.Join(outside, "Dockerfile"), "FROM scratch\n")
	const mapped = `"POSITIONS_TABLE"`
	type wrong struct {
		old, new string
		says     string
		also     func(t *testing.T, dir string)
	}
	withTests := func(tests, says string) wrong {
		return wrong{goodSample, strings.TrimSuffix(goodSample, "}") + `, "tests": [` + tests + `]}`, says, nil}
	}
	for name, c := range map[string]wrong{
		"a path out of the folder":         {`"position-writer/Dockerfile"`, `"../orders-api/Dockerfile"`, "must stay inside the source root", nil},
		"an absolute path":                 {`"position-writer/Dockerfile"`, `"/etc/hosts"`, "must be relative", nil},
		"a context out of the folder":      {`"context": "."`, `"context": ".."`, "must stay inside the source root", nil},
		"a context that is not there":      {`"context": "."`, `"context": "nowhere"`, "build context is no folder", nil},
		"a Dockerfile that is not there":   {`"position-writer/Dockerfile"`, `"position-writer/Containerfile"`, "the Dockerfile is not in the folder", nil},
		"a folder that is no Dockerfile":   {`"position-writer/Dockerfile"`, `"position-writer"`, "the Dockerfile is not in the folder", nil},
		"a link that leads out":            {`"position-writer/Dockerfile"`, `"away/Dockerfile"`, "the Dockerfile is not in the folder", func(t *testing.T, dir string) { symlink(t, outside, filepath.Join(dir, "bad", "away")) }},
		"a reserved name":                  {mapped, `"AWS_ENDPOINT_URL"`, "reserves", nil},
		"a name that changes a process":    {mapped, `"LD_PRELOAD"`, "reserves", nil},
		"a value in place of a name":       {mapped, `"https://example.com/x"`, "must be environment variable names", nil},
		"a name that is not Preflight's":   {`"PREFLIGHT_TABLE_POSITIONS_AND_TRIPS_DYNAMODB_NAME"`, `"POSITIONS"`, "must be Preflight variable names", nil},
		"the same part twice":              {`"aws_eks_cluster.services"`, `"aws_lambda_function.position_writer"`, "is there twice", nil},
		"a part without an id":             {`"aws_eks_cluster.services"`, `" "`, "node_id and service_id", nil},
		"a name of two lines":              {`"Fleet tracking"`, `"Fleet\ntracking"`, "one short line", nil},
		"a very long name":                 {`"Fleet tracking"`, `"` + strings.Repeat("a", 201) + `"`, "one short line", nil},
		"a field nobody knows":             {`"context": "."`, `"contxt": "."`, "unknown field", nil},
		"another source":                   {`"context": "."`, `"source": {"kind":"github","repo":"o/r"}`, "unknown field", nil},
		"no parts":                         {goodSample, `{"name":"x","template":"y","parts":[]}`, "1 to 100 parts", nil},
		"more parts than anybody would do": {goodSample, `{"name":"x","template":"y","parts":[` + strings.Repeat(`{},`, 100) + `{}]}`, "1 to 100 parts", nil},
		"something after the end":          {goodSample, goodSample + "{}", "after the end", nil},
		"no JSON":                          {goodSample, "name: x", "invalid character", nil},
		"a file that is too big":           {goodSample, goodSample + strings.Repeat(" ", 64<<10), "at most 64 KB", nil},
		"a test without a journey":         withTests(`{"send": {"messages": ["x"]}}`, "path must be there"),
		"a test that sends nothing":        withTests(`{"path": "a", "send": {"topic": "t"}}`, "a method and a path, or messages"),
		"a test that sends both":           withTests(`{"path": "a", "send": {"method": "GET", "path": "/", "messages": ["x"]}}`, "a method and a path, or messages"),
		"two tests of one journey":         withTests(`{"path": "a", "send": {"messages": ["x"]}}, {"path": "a", "send": {"messages": ["x"]}}`, "a is there twice"),
		"a test with too many messages":    withTests(`{"path": "a", "send": {"messages": ["x"`+strings.Repeat(`,"x"`, 20)+`]}}`, "at most 20 messages"),
		"a field of a test nobody knows":   withTests(`{"path": "a", "send": {"message": "x"}}`, "unknown field"),
	} {
		dir := sampleDir(t)
		for _, part := range []string{"position-writer", "fleet-services"} {
			write(t, filepath.Join(dir, "bad", part, "Dockerfile"), "FROM scratch\n")
		}
		if !strings.Contains(goodSample, c.old) {
			t.Fatalf("%s: %s is not in the sample", name, c.old)
		}
		write(t, filepath.Join(dir, "bad", "preflight.json"), strings.Replace(goodSample, c.old, c.new, 1))
		if c.also != nil {
			c.also(t, dir)
		}
		got, err := server.ReadSamples(dir)
		if len(got) != 1 || got[0].ID != "fleet" {
			t.Errorf("%s: offered %+v, want only the one that is right", name, got)
		}
		if err == nil || !strings.Contains(err.Error(), c.says) || !strings.Contains(err.Error(), "bad") {
			t.Errorf("%s: the reason is %v, want %q in it", name, err, c.says)
		}
	}
	// A folder that is only a link to one somewhere else is no sample.
	dir := sampleDir(t)
	write(t, filepath.Join(outside, "preflight.json"), goodSample)
	symlink(t, outside, filepath.Join(dir, "linked"))
	if got, _ := server.ReadSamples(dir); len(got) != 1 {
		t.Errorf("a linked folder was read: %+v", got)
	}
}

func symlink(t *testing.T, to, at string) {
	t.Helper()
	if err := os.Symlink(to, at); err != nil {
		t.Skip(err)
	}
}

// The answer says where the folder is on this computer, and with it often who uses it.
func TestSamples_APageFromElsewhereCannotReadThem(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /samples", server.ListSamplesHandler(sampleDir(t)))
	h := server.WithCORS(mux)
	for _, path := range []string{"/samples", "//samples"} {
		if rec := fromPage(t, h, "GET", path, "localhost:8080", "https://evil.example", ""); rec.Code != http.StatusForbidden || rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s from elsewhere = %d, allowed for %q", path, rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
		}
	}
	if rec := fromPage(t, h, "GET", "/samples", "localhost:8080", "http://localhost:5173", ""); rec.Code != 200 || rec.Header().Get("Access-Control-Allow-Origin") != "http://localhost:5173" {
		t.Errorf("the workspace gets %d", rec.Code)
	}
}

// What is in samples/ today: each file is right, its parts are parts of its template that can run code, and every variable it
// renames is one that Preflight gives to that part.
func TestSamples_TheOnesInThisRepositoryFitTheirTemplates(t *testing.T) {
	samples, err := server.ReadSamples("../samples")
	if err != nil {
		t.Error(err)
	}
	for _, s := range samples {
		tpl, err := templates.Load(s.Template)
		if err != nil {
			t.Errorf("%s: %v", s.ID, err)
			continue
		}
		doc := tpl.Canvas
		doc.Nodes = slices.Clone(doc.Nodes)
		for _, p := range s.Parts {
			i := slices.IndexFunc(doc.Nodes, func(n core.CanvasNode) bool { return n.ID == p.NodeID && n.ServiceID == p.ServiceID })
			if i < 0 {
				t.Errorf("%s: the template has no %s %s", s.ID, p.ServiceID, p.NodeID)
				continue
			}
			doc.Nodes[i].AppLink = &p.AppLink
		}
		wiring, err := server.PlanCanvasWiring(server.WiringRequest{Canvas: doc})
		if err != nil {
			t.Errorf("%s: %v", s.ID, err)
		}
		for _, w := range wiring {
			if len(w.UnusedMappings) > 0 {
				t.Errorf("%s: %s is not given %s", s.ID, w.NodeID, strings.Join(w.UnusedMappings, ", "))
			}
		}
	}
	t.Logf("%d samples for a template", len(samples))
}
