package pipeline

// Live: what a test sends, against a Floci of its own that has no access to Docker, started as the lab starts one (locallab.FlociRunArgs).
// Off unless PREFLIGHT_LOCALLAB_LIVE is set, as the other live tests.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"preflight/core"
	"preflight/generate"
	"preflight/validate"
	"preflight/validate/journeyrun"
	"preflight/validate/locallab"
	"preflight/validate/traffic"
)

func startFloci(t *testing.T) string {
	t.Helper()
	if os.Getenv("PREFLIGHT_LOCALLAB_LIVE") == "" {
		t.Skip("PREFLIGHT_LOCALLAB_LIVE not set")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not on PATH")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	out, err := exec.Command("docker", locallab.FlociRunArgs("preflight-send-test-"+strconv.FormatInt(time.Now().UnixNano(), 36), port, validate.FlociImage())...).Output()
	if err != nil {
		t.Fatalf("start Floci: %v", err)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", strings.TrimSpace(string(out))).Run() })
	endpoint := fmt.Sprintf("http://127.0.0.1:%d", port)
	for end := time.Now().Add(2 * time.Minute); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if resp, err := http.Get(endpoint + "/_floci/health"); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return endpoint
			}
		}
	}
	t.Fatal("Floci did not become healthy")
	return ""
}

func TestSend_Live(t *testing.T) {
	endpoint, ctx := startFloci(t), context.Background()
	api := testSender{endpoint: endpoint, region: "us-east-1"}
	call := func(service, method, path, version, target string, in any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(in)
		h := http.Header{"Content-Type": {"application/json"}}
		if target != "" {
			h = http.Header{"Content-Type": {"application/x-amz-json-" + version}, "X-Amz-Target": {target}}
		}
		answer, no, _, err := api.call(ctx, service, method, path, h, b)
		if err != nil || no != (refusal{}) {
			t.Fatalf("%s %s: %v %v", target, path, err, no)
		}
		var out map[string]any
		_ = json.Unmarshal(answer, &out)
		return out
	}
	queue := func(name string) (address, arn string) {
		address = call("sqs", "POST", "/", "1.0", "AmazonSQS.CreateQueue", map[string]string{"QueueName": name})["QueueUrl"].(string)
		return address, "arn:aws:sqs:us-east-1:000000000000:" + name
	}
	form := func(values url.Values) {
		t.Helper()
		if _, no, _, err := api.call(ctx, "sns", "POST", "/", http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}, []byte(values.Encode())); err != nil || no != (refusal{}) {
			t.Fatal(err, no)
		}
	}

	// A stream that a rule of IoT Core writes to, a queue, a topic and a bus that each pass on to a queue, and a bucket.
	call("kinesis", "POST", "/", "1.1", "Kinesis_20131202.CreateStream", map[string]any{"StreamName": "telemetry", "ShardCount": 2})
	call("iot", "POST", "/rules/gateway", "", "", map[string]any{"sql": "SELECT * FROM '#'", "awsIotSqlVersion": "2016-03-23", "ruleDisabled": false,
		"actions": []any{map[string]any{"kinesis": map[string]string{"streamName": "telemetry", "partitionKey": "${topic()}", "roleArn": "arn:aws:iam::000000000000:role/r"}}}})
	jobs, _ := queue("jobs")
	fromTopic, fromTopicARN := queue("from-topic")
	fromBus, fromBusARN := queue("from-bus")
	topic := "arn:aws:sns:us-east-1:000000000000:alerts"
	form(url.Values{"Action": {"CreateTopic"}, "Version": {"2010-03-31"}, "Name": {"alerts"}})
	form(url.Values{"Action": {"Subscribe"}, "Version": {"2010-03-31"}, "TopicArn": {topic}, "Protocol": {"sqs"}, "Endpoint": {fromTopicARN}})
	call("events", "POST", "/", "1.1", "AWSEvents.CreateEventBus", map[string]string{"Name": "fleet"})
	call("events", "POST", "/", "1.1", "AWSEvents.PutRule", map[string]string{"Name": "trips", "EventBusName": "fleet", "EventPattern": `{"source":["fleet.trips"],"detail-type":["Trip ended"]}`})
	call("events", "POST", "/", "1.1", "AWSEvents.PutTargets", map[string]any{"Rule": "trips", "EventBusName": "fleet", "Targets": []any{map[string]string{"Id": "1", "Arn": fromBusARN}}})
	if _, no, _, err := api.call(ctx, "s3", "PUT", "/lake", http.Header{}, nil); err != nil || no != (refusal{}) {
		t.Fatal(err, no)
	}

	for name, c := range map[string]struct {
		typ, target string
		r           journeyrun.Request
		into        journeyrun.Target
	}{
		"IoT Core, by its rule":  {typeIoT, "", journeyrun.Request{Topic: "fleet/V-001/telemetry"}, journeyrun.Target{Type: typeStream, Identifier: "telemetry"}},
		"a stream":               {typeStream, "telemetry", journeyrun.Request{Topic: "V-001"}, journeyrun.Target{Type: typeStream, Identifier: "telemetry"}},
		"a queue":                {typeQueue, jobs, journeyrun.Request{}, journeyrun.Target{Type: typeQueue, Identifier: jobs}},
		"a topic, to its queue":  {typeTopic, topic, journeyrun.Request{}, journeyrun.Target{Type: typeQueue, Identifier: fromTopic}},
		"a bus, by its rule":     {typeBus, "fleet", journeyrun.Request{Topic: "Trip ended", Source: "fleet.trips"}, journeyrun.Target{Type: typeQueue, Identifier: fromBus}},
		"a bucket, with a slash": {typeBucket, "lake", journeyrun.Request{Topic: "2026/a b.json"}, journeyrun.Target{}},
	} {
		s := api
		s.typ, s.target = c.typ, c.target
		c.r.Messages = []string{`{"n":1,"at":{{now_ms}}}`, `{"n":2,"at":{{now_ms}}}`, `{"n":3,"at":{{now_ms}}}`}
		count := counter{flociCounter: flociCounter{endpoint: endpoint, client: http.DefaultClient}, api: api, reads: map[string]*streamRead{}}
		before := 0
		if c.into.Type != "" {
			var err error
			if before, err = count.Count(ctx, c.into); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		if a := s.Send(ctx, "x", c.r); a.Taken != 3 || a.Status != 200 || a.NoAnswer+a.Refusal != "" {
			t.Errorf("%s: %+v", name, a)
			continue
		}
		if c.typ == typeBucket {
			resp, err := http.Get(endpoint + "/lake/2026/a%20b.json")
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if !strings.HasPrefix(string(b), `{"n":3,`) {
				t.Errorf("%s holds %d %s", name, resp.StatusCode, b)
			}
			continue
		}
		got := 0
		for end := time.Now().Add(10 * time.Second); got < 3 && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			n, err := count.Count(ctx, c.into)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			got = n - before
		}
		if got != 3 {
			t.Errorf("%s: %d messages arrived, want 3", name, got)
		}
	}

	for name, c := range map[string]struct{ typ, target, want string }{
		"a stream that is not there": {typeStream, "nope", "ResourceNotFoundException"},
		"a bucket that is not there": {typeBucket, "nope", "NoSuchBucket"},
		"a queue that is not there":  {typeQueue, endpoint + "/000000000000/nope", "QueueDoesNotExist"},
		"a topic that is not there":  {typeTopic, topic + "x", "NotFound"},
	} {
		s := api
		s.typ, s.target = c.typ, c.target
		a := s.Send(ctx, "x", journeyrun.Request{Topic: "t", Messages: []string{"{}"}})
		t.Logf("%s: %+v", name, a)
		if a.Status < 400 || a.Status > 499 || !strings.Contains(a.Refusal, c.want) {
			t.Errorf("%s: %+v, want %s", name, a, c.want)
		}
	}

	// The whole way in: a path from IoT Core to the stream.
	live := &LiveEnv{Endpoint: endpoint, Region: "us-east-1", Outputs: map[string]string{"kinesis_stream_telemetry_name": "telemetry"},
		Doc: core.CanvasDocument{Nodes: []core.CanvasNode{{ID: "iot", Label: "Vehicle gateway"}, {ID: "stream", Label: "Telemetry stream"}},
			Edges: []core.CanvasEdge{{ID: "e", Type: core.EdgeTypeRoutesTo, From: "iot", To: "stream"}}},
		Bundle: generate.Bundle{Files: gatewayRule, Addresses: map[string]string{"iot": "aws_iot_topic_rule.gateway", "stream": "aws_kinesis_stream.telemetry"}}}
	env := &quiet{}
	out, err := runJourneys(ctx, live, env, nil, JourneysRequest{Journeys: []JourneyRun{{ID: "position", Path: []string{"internet", "iot", "stream"},
		Request: journeyrun.Request{Topic: "fleet/V-001/telemetry", Messages: []string{`{"at":{{now_ms}}}`}}}}})
	if err != nil {
		t.Fatal(err)
	}
	r := out.Results[0]
	t.Logf("%s %+v", r.Says, r.Hops)
	if r.Outcome != traffic.OutcomePassed || r.Hops[1].Status != journeyrun.Passed || r.Hops[1].Reason != "Telemetry stream got 1 new record after the message." {
		t.Errorf("%+v", r)
	}
}
