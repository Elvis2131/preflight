package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func canvasFolder(t *testing.T) string {
	t.Helper()
	top := t.TempDir()
	dir := filepath.Join(top, "dist")
	for name, text := range map[string]string{
		"dist/index.html":          "<div id=root>",
		"dist/favicon.svg":         "<svg/>",
		"dist/assets/index-1a2.js": "run()",
		"secret.txt":               "outside",
	} {
		p := filepath.Join(top, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(top, "secret.txt"), filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestWithCanvas_ServesThePageAndLeavesEveryOtherRequestToTheAPI(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("api " + r.Method + " " + r.URL.Path))
	})
	h, err := WithCanvas(canvasFolder(t), api)
	if err != nil {
		t.Fatal(err)
	}
	const fresh, kept = "no-cache", "public, max-age=31536000, immutable"
	for _, tc := range []struct{ method, path, body, kind, cache string }{
		{"GET", "/", "<div id=root>", "text/html", fresh},
		{"GET", "/favicon.svg", "<svg/>", "image/svg+xml", fresh},
		{"GET", "/assets/index-1a2.js", "run()", "text/javascript", kept},
		{"HEAD", "/assets/index-1a2.js", "", "text/javascript", kept},
		{"GET", "/healthz", "api GET /healthz", "", ""},
		{"POST", "/", "api POST /", "", ""},
		{"POST", "/assess", "api POST /assess", "", ""},
		{"GET", "/assets/gone.js", "api GET /assets/gone.js", "", ""},
		{"GET", "/assets/", "api GET /assets/", "", ""}, // no list of the folder
		{"GET", "/assets", "api GET /assets", "", ""},
		{"GET", "/link.txt", "api GET /link.txt", "", ""}, // a link out of the folder
		{"GET", "/../secret.txt", "api GET /../secret.txt", "", ""},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			want := http.StatusOK
			if strings.HasPrefix(tc.body, "api ") {
				want = http.StatusTeapot
			}
			if w.Code != want || w.Body.String() != tc.body {
				t.Fatalf("got %d %q, want %d %q", w.Code, w.Body, want, tc.body)
			}
			if got := w.Header().Get("Cache-Control"); got != tc.cache {
				t.Errorf("Cache-Control %q, want %q", got, tc.cache)
			}
			if got := w.Header().Get("Content-Type"); tc.kind != "" && !strings.HasPrefix(got, tc.kind) {
				t.Errorf("Content-Type %q, want %q", got, tc.kind)
			}
		})
	}
}

func TestWithCanvas_SaysWhenTheFolderHoldsNoCanvas(t *testing.T) {
	for _, dir := range []string{t.TempDir(), filepath.Join(t.TempDir(), "missing")} {
		if _, err := WithCanvas(dir, http.NotFoundHandler()); err == nil {
			t.Errorf("%s: no error", dir)
		}
	}
}
