package pipeline

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"preflight/validate/journeyrun"
)

func TestValidRequest_RefusesAnythingThatCouldBecomeAnotherCommand(t *testing.T) {
	ok := journeyrun.Request{Method: "POST", Path: "/orders?x=1", Port: 8080, Body: "{}"}
	if err := validRequest(ok); err != nil {
		t.Fatalf("a normal request was refused: %v", err)
	}
	if err := validRequest(journeyrun.Request{Method: "GET", Path: "/"}); err != nil {
		t.Errorf("a request that leaves the port to the app was refused: %v", err)
	}
	for name, r := range map[string]journeyrun.Request{
		"a method with a command in it": {Method: "GET; rm -rf /", Path: "/", Port: 80},
		"a lowercase method":            {Method: "get", Path: "/", Port: 80},
		"a path with a space":           {Method: "GET", Path: "/a b", Port: 80},
		"a path that is a URL":          {Method: "GET", Path: "http://169.254.169.254/", Port: 80},
		"a path with a newline":         {Method: "GET", Path: "/a\nHost: x", Port: 80},
		"a port below zero":             {Method: "GET", Path: "/", Port: -1},
		"port too high":                 {Method: "GET", Path: "/", Port: 70000},
		"a huge body":                   {Method: "POST", Path: "/", Port: 80, Body: strings.Repeat("x", 70<<10)},
	} {
		if validRequest(r) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestDockerProber_SendsFromTheAppsNetwork_WithNoPublishedPort_AndReadsTheAnswer(t *testing.T) {
	answer := "{}\n201 0.041"
	f := &fake{fn: func(r run, out io.Writer) error { out.Write([]byte(answer)); return nil }}
	prober := dockerProber{runner: f, network: "preflight-net-r1", runID: "r1"}
	if a := prober.Do(context.Background(), "preflight-app-r1-api", 8080, "POST", "/orders", `{"item":"x"}`); !reflect.DeepEqual(a, journeyrun.Answer{Status: 201, Ms: 41}) {
		t.Fatalf("got %+v", a)
	}
	args := strings.Join(f.calls[0].args, " ")
	for _, want := range []string{"run --rm", "--network preflight-net-r1", "--label preflight.run=r1", CurlImage, "-X POST", "http://preflight-app-r1-api:8080/orders", "--data-raw {\"item\":\"x\"}"} {
		if !strings.Contains(args, want) {
			t.Errorf("command %q is missing %q", args, want)
		}
	}
	for _, bad := range []string{" -p ", "--publish", "--privileged", "-v ", "--volume", "--network host"} {
		if strings.Contains(args, bad) {
			t.Errorf("command %q contains %q; the request container must publish nothing and mount nothing", args, bad)
		}
	}
	// What an app says about an error is kept, however much it writes, and nothing else is.
	for body, want := range map[string]journeyrun.Answer{
		`{"error": "No such vehicle."}`: {Status: 404, Ms: 41, Said: "No such vehicle."},
		"":                              {Status: 404, Ms: 41},
		strings.Repeat("no\n", 1<<20):   {Status: 404, Ms: 41, Said: "no"},
		"{\"error\":\"" + strings.Repeat("a", 1<<20): {Status: 404, Ms: 41},
	} {
		answer = body + "\n404 0.041"
		if a := prober.Do(context.Background(), "c", 1, "GET", "/", ""); !reflect.DeepEqual(a, want) {
			t.Errorf("an answer of %d bytes gave %+v, want %+v", len(body), a, want)
		}
	}
	// A failing curl is reported by its own message, not as a status.
	f.fn = func(r run, out io.Writer) error {
		out.Write([]byte("curl: (7) Failed to connect to x port 8080"))
		return io.ErrUnexpectedEOF
	}
	if a := prober.Do(context.Background(), "c", 1, "GET", "/", ""); a.Status != 0 || a.NoAnswer != "curl: (7) Failed to connect to x port 8080" {
		t.Errorf("got %+v", a)
	}
}

func TestFlociCounter_ReadsQueueDepthAndTableSize(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch {
		case r.Header.Get("X-Amz-Target") == "DynamoDB_20120810.Scan" && strings.Contains(string(b), `"TableName":"orders_t"`):
			w.Write([]byte(`{"Count":7,"ScannedCount":7}`))
		case strings.Contains(string(b), "GetQueueAttributes") && strings.Contains(string(b), "QueueUrl=http%3A%2F%2Fq"):
			w.Write([]byte(`<R><Attribute><Name>ApproximateNumberOfMessages</Name><Value>3</Value></Attribute></R>`))
		default:
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	c := flociCounter{endpoint: srv.URL, client: srv.Client()}
	if n, err := c.Count(context.Background(), journeyrun.Target{Type: "aws_dynamodb_table", Identifier: "orders_t"}); err != nil || n != 7 {
		t.Errorf("table = %d %v", n, err)
	}
	if n, err := c.Count(context.Background(), journeyrun.Target{Type: "aws_sqs_queue", Identifier: "http://q"}); err != nil || n != 3 {
		t.Errorf("queue = %d %v", n, err)
	}
	if _, err := c.Count(context.Background(), journeyrun.Target{Type: "aws_dynamodb_table", Identifier: "nope"}); err == nil {
		t.Error("an error answer was read as a count")
	}
	if _, err := c.Count(context.Background(), journeyrun.Target{Type: "aws_s3_bucket", Identifier: "b"}); err == nil {
		t.Error("a service with no counter was counted")
	}
}

func TestRunJourneys_WithoutAReadyEnvironment_SaysSo(t *testing.T) {
	s := &Service{}
	if _, err := s.RunJourneys(context.Background(), "nope", JourneysRequest{Journeys: []JourneyRun{{ID: "j", Path: []string{"internet"}, Request: journeyrun.Request{Method: "GET", Path: "/", Port: 80}}}}); err == nil {
		t.Error("journeys ran with no environment")
	}
}
