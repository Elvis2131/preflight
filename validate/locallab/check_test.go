package locallab

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"preflight/validate"
)

func check(t *testing.T, endpoint string) CheckResult {
	t.Helper()
	return CheckFloci(context.Background(), &http.Client{}, endpoint)
}

func TestCheckFloci_TellsApartEveryWayAServerCanBeWrong(t *testing.T) {
	good := fmt.Sprintf("http://127.0.0.1:%d", fakeFloci(t, validate.FlociVersion(), FlociAccount))
	if r := check(t, good); !r.OK || r.FlociVersion != validate.FlociVersion() || !strings.Contains(r.Message, "Connected") {
		t.Errorf("the pinned Floci: %+v", r)
	}

	wrongVersion := fmt.Sprintf("http://127.0.0.1:%d", fakeFloci(t, "0.0.1-other", FlociAccount))
	if r := check(t, wrongVersion); r.OK || r.Layer != "identity" || !strings.Contains(r.Message, "0.0.1-other") || !strings.Contains(r.Message, validate.FlociVersion()) {
		t.Errorf("wrong version: %+v; want the identity layer naming both versions", r)
	}

	wrongAccount := fmt.Sprintf("http://127.0.0.1:%d", fakeFloci(t, validate.FlociVersion(), "123456789012"))
	if r := check(t, wrongAccount); r.OK || r.Layer != "identity" || !strings.Contains(r.Message, "account") {
		t.Errorf("wrong account: %+v", r)
	}

	notFloci := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>hello</html>") }))
	defer notFloci.Close()
	if r := check(t, notFloci.URL); r.OK || r.Layer != "identity" {
		t.Errorf("a web server that is not Floci: %+v", r)
	}

	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := dead.URL
	dead.Close()
	if r := check(t, deadURL); r.OK || r.Layer != "reachability" || !strings.Contains(r.Message, "127.0.0.1") || !strings.Contains(r.Message, "refused") {
		t.Errorf("nothing listening: %+v; want reachability naming the host and the reason", r)
	}

	for name, ep := range map[string]string{
		"an AWS host":          "https://sqs.us-east-1.amazonaws.com:443",
		"the metadata address": "http://169.254.169.254:80",
		"credentials":          "http://user:secretpw@10.0.0.5:4566",
		"nothing":              "",
	} {
		r := check(t, ep)
		if r.OK || r.Layer != "endpoint" {
			t.Errorf("%s: %+v; want the endpoint layer to refuse before anything is sent", name, r)
		}
		if strings.Contains(r.Message, "secretpw") {
			t.Errorf("%s: the message repeats a credential", name)
		}
	}
}

// What a check sends to the server: the health path and an unsigned STS call with the dummy
// key. Nothing else, and never anything from the environment.
func TestCheckFloci_SendsOnlyTheIdentityRequests(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIAREALREALREAL1234")
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path+" auth="+r.Header.Get("Authorization"))
		if r.URL.Path == "/_floci/health" {
			fmt.Fprintf(w, `{"version":%q}`, validate.FlociVersion())
			return
		}
		fmt.Fprintf(w, `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>%s</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`, FlociAccount)
	}))
	defer srv.Close()
	if r := check(t, srv.URL); !r.OK {
		t.Fatalf("check: %+v", r)
	}
	all := strings.Join(seen, "\n")
	if strings.Contains(all, "AKIAREALREALREAL1234") {
		t.Error("a real credential was sent to the server being checked")
	}
	for _, line := range seen {
		if !strings.HasPrefix(line, "GET /_floci/health") && !strings.HasPrefix(line, "POST /") {
			t.Errorf("unexpected request: %s", line)
		}
		if strings.HasPrefix(line, "POST") && !strings.Contains(line, "Credential="+DummyAccessKey+"/") {
			t.Errorf("the STS request was not signed with the dummy key: %s", line)
		}
	}
}

func TestCheckHandler_RequiresTheRunnerHeaderAndJSON_NoCORS(t *testing.T) {
	good := fmt.Sprintf("http://127.0.0.1:%d", fakeFloci(t, validate.FlociVersion(), FlociAccount))
	h := NewCheckHandler(nil)
	do := func(method, ct, header, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/v1/floci/check", strings.NewReader(body))
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		if header != "" {
			req.Header.Set(RunnerHeader, header)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	body := `{"endpoint":"` + good + `"}`
	rec := do("POST", "application/json", "1", body)
	var res CheckResult
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &res) != nil || !res.OK {
		t.Fatalf("a proper request: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("the handler sends CORS headers, which would let a web page call it")
	}
	for name, got := range map[string]int{
		"GET":                 do("GET", "", "", "").Code,
		"no header":           do("POST", "application/json", "", body).Code,
		"wrong header value":  do("POST", "application/json", "0", body).Code,
		"text/plain (a form)": do("POST", "text/plain", "1", body).Code,
		"form encoded":        do("POST", "application/x-www-form-urlencoded", "1", body).Code,
		"JSON with a charset": do("POST", "application/json; charset=utf-8", "1", body).Code,
		"not JSON":            do("POST", "application/json", "1", "endpoint=x").Code,
	} {
		if got == 200 {
			t.Errorf("%s was accepted", name)
		}
	}
}
