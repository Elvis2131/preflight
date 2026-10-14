package pipeline

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckK6Image_UsesALocalImage_PullsAMissingOne_AndSaysWhenItCannot(t *testing.T) {
	// Present locally: no pull.
	f := &fake{}
	r := (&Service{RunRunner: f}).CheckK6Image(context.Background(), "grafana/k6:2.3.0")
	if !r.OK || f.count("docker", "pull") != 0 || f.count("docker", "image") != 1 {
		t.Errorf("local: %+v calls=%v", r, f.calls)
	}
	// Missing locally, pull works.
	f = &fake{fn: func(r run, out io.Writer) error {
		if len(r.args) > 0 && r.args[0] == "image" {
			return errors.New("no such image")
		}
		return nil
	}}
	r = (&Service{RunRunner: f}).CheckK6Image(context.Background(), "registry.example.com/team/k6:1.2.3")
	if !r.OK || f.count("docker", "pull") != 1 || !strings.Contains(r.Message, "pulled") {
		t.Errorf("pull: %+v", r)
	}
	// Missing and the pull fails: said in words, with Docker's reason scrubbed.
	f = &fake{fn: func(r run, out io.Writer) error {
		io.WriteString(out, "Error response from daemon: manifest unknown password=hunter2hunter2")
		return errors.New("exit 1")
	}}
	r = (&Service{RunRunner: f}).CheckK6Image(context.Background(), "registry.example.com/team/k6:9.9.9")
	if r.OK || !strings.Contains(r.Message, "could not be pulled") || strings.Contains(r.Message, "hunter2hunter2") {
		t.Errorf("failed pull: %+v", r)
	}
}

func TestCheckK6Image_AnInvalidReferenceRunsNoDockerAtAll(t *testing.T) {
	f := &fake{}
	for _, img := range []string{"", "grafana/k6", "grafana/k6:latest", "--privileged:1", "x:1; rm -rf /"} {
		if r := (&Service{RunRunner: f}).CheckK6Image(context.Background(), img); r.OK {
			t.Errorf("%q passed", img)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("docker ran for an invalid image: %v", f.calls)
	}
}

// runnerd mounts the service under /v1/local/ only; a route outside that prefix is unreachable.
func TestK6CheckRouteIsUnderTheMountedPrefix(t *testing.T) {
	s := &Service{RunRunner: &fake{}}
	req := httptest.NewRequest("POST", "/v1/local/k6/check", strings.NewReader(`{"image":"grafana/k6:2.3.0"}`))
	req.Header.Set("X-Preflight-Runner", "1")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Errorf("%d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest("POST", "/v1/local/k6/check", strings.NewReader(`{"image":"grafana/k6:2.3.0"}`))
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("without the guard header: %d", rec.Code)
	}
}
