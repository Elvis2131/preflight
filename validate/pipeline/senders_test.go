package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"preflight/core"
	"preflight/generate"
	"preflight/validate/journeyrun"
	"preflight/validate/traffic"
)

// asked is one request as the local AWS got it.
type asked struct {
	method, path, target, service string
	body                          string
}

// fakeAWS answers with what answer says and keeps what it was asked.
func fakeAWS(t *testing.T, answer func(a asked) (int, string)) (string, func() []asked) {
	t.Helper()
	var mu sync.Mutex
	var all []asked
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		service := ""
		if m := regexp.MustCompile(`Credential=test/\d+/eu-west-1/(\w+)/aws4_request`).FindStringSubmatch(r.Header.Get("Authorization")); m != nil {
			service = m[1]
		}
		a := asked{r.Method, r.URL.EscapedPath(), r.Header.Get("X-Amz-Target"), service, string(b)}
		mu.Lock()
		all = append(all, a)
		mu.Unlock()
		status, body := 200, "{}"
		if answer != nil {
			status, body = answer(a)
		}
		if strings.HasSuffix(a.path, "/invocations") && strings.Contains(body, "errorType") {
			w.Header().Set("X-Amz-Function-Error", "Unhandled")
		}
		if status == http.StatusFound {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []asked { mu.Lock(); defer mu.Unlock(); return slices.Clone(all) }
}

func TestSend_EachServiceIsAskedAsItsAPISays(t *testing.T) {
	for name, c := range map[string]struct {
		typ, target, topic, source string
		want                       asked
	}{
		"IoT Core": {typeIoT, "", "fleet/V 1/telemetry", "", asked{"POST", "/topics/fleet%2FV%201%2Ftelemetry", "", "iotdata", `{"a":1}`}},
		"a stream": {typeStream, "telemetry", "V-001", "", asked{"POST", "/", "Kinesis_20131202.PutRecord", "kinesis", `{"Data":"eyJhIjoxfQ==","PartitionKey":"V-001","StreamName":"telemetry"}`}},
		"a queue":  {typeQueue, "http://localhost:4566/000000000000/jobs", "", "", asked{"POST", "/", "AmazonSQS.SendMessage", "sqs", `{"MessageBody":"{\"a\":1}","QueueUrl":"http://localhost:4566/000000000000/jobs"}`}},
		"a topic":  {typeTopic, "arn:aws:sns:eu-west-1:000000000000:alerts", "", "", asked{"POST", "/", "", "sns", "Action=Publish&Message=%7B%22a%22%3A1%7D&TopicArn=arn%3Aaws%3Asns%3Aeu-west-1%3A000000000000%3Aalerts&Version=2010-03-31"}},
		"a bus": {typeBus, "fleet", "Trip ended", "fleet.trips", asked{"POST", "/", "AWSEvents.PutEvents", "events",
			`{"Entries":[{"Detail":"{\"a\":1}","DetailType":"Trip ended","EventBusName":"fleet","Source":"fleet.trips"}]}`}},
		"a bucket": {typeBucket, "lake", "2026/a b?.json", "", asked{"PUT", "/lake/2026/a%20b%3F.json", "", "s3", `{"a":1}`}},
	} {
		url, got := fakeAWS(t, nil)
		a := testSender{endpoint: url, region: "eu-west-1", typ: c.typ, target: c.target}.Send(context.Background(), "x", journeyrun.Request{Messages: []string{`{"a":1}`}, Topic: c.topic, Source: c.source})
		if a.Taken != 1 || a.Status != 200 || a.Refusal != "" || a.NoAnswer != "" {
			t.Errorf("%s: %+v", name, a)
		}
		if all := got(); len(all) != 1 || all[0] != c.want {
			t.Errorf("%s: asked\n%+v\nwant\n%+v", name, all, c.want)
		}
	}
	// A queue that keeps the order asks for a group.
	url, got := fakeAWS(t, nil)
	testSender{endpoint: url, region: "eu-west-1", typ: typeQueue, target: "http://q/jobs.fifo"}.Send(context.Background(), "x", journeyrun.Request{Messages: []string{"a"}})
	if b := got()[0].body; !strings.Contains(b, `"MessageGroupId":"preflight-test"`) || !strings.Contains(b, `"MessageDeduplicationId":"`) {
		t.Errorf("a queue with an order got %s", b)
	}
}

func TestSend_EachMessageGetsATimeOfItsOwnAndANewID(t *testing.T) {
	url, got := fakeAWS(t, nil)
	r := journeyrun.Request{Topic: "fleet/{{uuid}}", Messages: []string{`{{now_ms}} {{uuid}}`, `{{now_ms}} {{uuid}}`, `{{now_ms}} {{uuid}}`}}
	testSender{endpoint: url, region: "eu-west-1", typ: typeIoT}.Send(context.Background(), "iot", r)
	last, ids := "", map[string]bool{}
	for _, a := range got() {
		at, id, _ := strings.Cut(a.body, " ")
		if at <= last || !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(id) || a.path != "/topics/fleet%2F"+id {
			t.Errorf("%+v after %s", a, last)
		}
		last = at
		ids[id] = true
	}
	if len(ids) != 3 {
		t.Errorf("IDs %v", ids)
	}
}

func TestSend_ARefusalIsReadAsEachServiceWritesIt(t *testing.T) {
	for name, c := range map[string]struct {
		typ    string
		status int
		answer string
		want   journeyrun.Answer
	}{
		"JSON":           {typeStream, 400, `{"__type":"com.amazonaws.kinesis#ResourceNotFoundException","message":"Stream x not found"}`, journeyrun.Answer{Status: 400, Refusal: "ResourceNotFoundException: Stream x not found"}},
		"XML":            {typeBucket, 404, `<Error><Code>NoSuchBucket</Code><Message>The bucket does not exist</Message></Error>`, journeyrun.Answer{Status: 404, Refusal: "NoSuchBucket: The bucket does not exist"}},
		"an event":       {typeBus, 200, `{"FailedEntryCount":1,"Entries":[{"ErrorCode":"InvalidArgument","ErrorMessage":"no source"}]}`, journeyrun.Answer{Status: 400, Refusal: "InvalidArgument: no source"}},
		"it is busy":     {typeStream, 400, `{"__type":"ProvisionedThroughputExceededException","message":"slow down"}`, journeyrun.Answer{Status: 400, Busy: true, Refusal: "ProvisionedThroughputExceededException: slow down"}},
		"without a word": {typeIoT, 500, ``, journeyrun.Answer{Status: 500, Refusal: "status 500"}},
		"a redirect":     {typeIoT, 302, ``, journeyrun.Answer{Status: 302, Refusal: "status 302"}},
	} {
		url, got := fakeAWS(t, func(asked) (int, string) { return c.status, c.answer })
		a := testSender{endpoint: url, region: "eu-west-1", typ: c.typ, target: "x"}.Send(context.Background(), "x", journeyrun.Request{Messages: []string{"{}", "{}"}, Topic: "t"})
		if a.Ms = 0; !reflect.DeepEqual(a, c.want) {
			t.Errorf("%s: %+v, want %+v", name, a, c.want)
		}
		if n := len(got()); n != 1 {
			t.Errorf("%s: %d requests; nothing follows a refusal or a redirect", name, n)
		}
	}
	a := testSender{endpoint: "http://127.0.0.1:1", typ: typeIoT}.Send(context.Background(), "x", journeyrun.Request{Messages: []string{"{}"}, Topic: "t"})
	if a.NoAnswer == "" || strings.Contains(a.NoAnswer, "topics") || a.Taken != 0 {
		t.Errorf("nobody there: %+v", a)
	}
}

func TestValidMessages_EverythingIsCheckedBeforeAnythingIsSent(t *testing.T) {
	many := func(n int, m string) []string { return slices.Repeat([]string{m}, n) }
	for name, c := range map[string]struct {
		typ  string
		r    journeyrun.Request
		want string // "" when it is fine
	}{
		"a position":             {typeIoT, journeyrun.Request{Topic: "fleet/{{uuid}}/telemetry", Messages: []string{`{"at": {{now_ms}}}`}}, ""},
		"only a body":            {typeQueue, journeyrun.Request{Body: "hello"}, ""},
		"an event with a time":   {typeBus, journeyrun.Request{Topic: "Trip ended", Source: "fleet", Messages: []string{`{"at": {{now_ms}}}`}}, ""},
		"nothing":                {typeQueue, journeyrun.Request{}, "there is no message to send into Box"},
		"too many":               {typeQueue, journeyrun.Request{Messages: many(51, "x")}, "a test sends at most 50 messages, and these are 51"},
		"too much":               {typeQueue, journeyrun.Request{Messages: many(2, strings.Repeat("x", 200<<10))}, "the messages of a test may have 256 KB together, and these have more"},
		"no topic":               {typeIoT, journeyrun.Request{Messages: []string{"{}"}}, "a message into Box needs an MQTT topic of at most 256 characters, without + and #"},
		"a topic with wildcards": {typeIoT, journeyrun.Request{Topic: "fleet/#", Messages: []string{"{}"}}, "a message into Box needs an MQTT topic of at most 256 characters, without + and #"},
		"a topic with a newline": {typeIoT, journeyrun.Request{Topic: "a\nb", Messages: []string{"{}"}}, "the topic and the source may only have characters that can be read"},
		"a key that climbs":      {typeBucket, journeyrun.Request{Topic: "a/../../b", Messages: []string{"{}"}}, "an object in Box needs a key of at most 1024 characters, without . or .. between two slashes"},
		"an event of nobody":     {typeBus, journeyrun.Request{Topic: "Trip ended", Messages: []string{"{}"}}, "an event for Box needs a source, and a detail type of at most 128 characters"},
		"an event that is none":  {typeBus, journeyrun.Request{Topic: "Trip ended", Source: "fleet", Messages: []string{"{}", "[1]"}}, "the detail of an event has to be a JSON object, and that of message 2 is none"},
		"an empty message":       {typeTopic, journeyrun.Request{Messages: []string{"a", ""}}, "message 2 is empty, and Box takes no empty ones"},
	} {
		got := ""
		if err := validMessages(c.typ, "Box", c.r); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestCounter_CountsTheRecordsThatCameSinceItWasFirstAsked(t *testing.T) {
	round := 0
	url, _ := fakeAWS(t, func(a asked) (int, string) {
		_, operation, _ := strings.Cut(a.target, ".")
		switch operation {
		case "ListShards":
			return 200, `{"Shards":[{"ShardId":"s-0"},{"ShardId":"s-1"}]}`
		case "GetShardIterator":
			if !strings.Contains(a.body, `"ShardIteratorType":"LATEST"`) {
				t.Errorf("asked for %s", a.body)
			}
			return 200, `{"ShardIterator":"` + a.body[strings.Index(a.body, "s-"):][:3] + `"}`
		case "GetRecords":
			if round++; round == 1 && strings.Contains(a.body, "s-0") {
				return 200, `{"Records":[{"SequenceNumber":"1","Data":"eA=="},{"SequenceNumber":"2","Data":"eA=="}]}` // and this shard is closed
			}
			return 200, `{"Records":[],"NextShardIterator":"s-1"}`
		}
		return 400, `{"__type":"UnknownOperationException"}`
	})
	c := counter{api: testSender{endpoint: url, region: "eu-west-1"}, reads: map[string]*streamRead{}}
	for i, want := range []int{0, 2, 2} {
		if n, err := c.Count(context.Background(), journeyrun.Target{Type: typeStream, Identifier: "telemetry"}); n != want || err != nil {
			t.Errorf("count %d: %d %v, want %d", i+1, n, err, want)
		}
	}
	if round != 3 {
		t.Errorf("records were asked for %d times, want 3: a shard that was read to its end is not asked again", round)
	}
}

func eventFor(t *testing.T, front string, r journeyrun.Request) map[string]any {
	t.Helper()
	b, err := json.Marshal(functionEvent(front, "eu-west-1", r, time.Date(2026, 12, 27, 15, 4, 5, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFunctionEvent_IsThatOfThePartInFront(t *testing.T) {
	post := journeyrun.Request{Method: "POST", Path: "/orders/7?tag=a%20b&tag=c", Body: `{"item":"x"}`}
	at := func(e map[string]any, path string) any {
		var v any = e
		for k := range strings.SplitSeq(path, ".") {
			m, _ := v.(map[string]any)
			v = m[k]
		}
		return v
	}
	for front, want := range map[string]map[string]any{
		frontLoadBalancer: {"httpMethod": "POST", "path": "/orders/7", "queryStringParameters.tag": "c", "body": post.Body, "isBase64Encoded": false, "headers.content-type": "application/json",
			"headers.x-forwarded-proto": "http", "requestContext.elb.targetGroupArn": "arn:aws:elasticloadbalancing:eu-west-1:000000000000:targetgroup/preflight-test/0000000000000000"},
		frontHTTPAPI: {"version": "2.0", "routeKey": "$default", "rawPath": "/orders/7", "rawQueryString": "tag=a%20b&tag=c", "queryStringParameters.tag": "a b,c", "body": post.Body,
			"requestContext.http.method": "POST", "requestContext.http.path": "/orders/7", "requestContext.stage": "$default", "requestContext.time": "27/Dec/2026:15:04:05 +0000", "requestContext.timeEpoch": 1798383845000.0},
		frontRESTAPI: {"resource": "/orders/7", "path": "/orders/7", "httpMethod": "POST", "queryStringParameters.tag": "c", "multiValueQueryStringParameters.tag": []any{"a b", "c"},
			"multiValueHeaders.content-type": []any{"application/json"}, "body": post.Body, "requestContext.httpMethod": "POST", "requestContext.resourcePath": "/orders/7", "pathParameters": nil},
		"": {"item": "x"},
	} {
		e := eventFor(t, front, post)
		for path, v := range want {
			if got := at(e, path); !reflect.DeepEqual(got, v) {
				t.Errorf("%q: %s = %#v, want %#v", front, path, got, v)
			}
		}
	}
	// The load balancer passes on what it got, without decoding it.
	if got := at(eventFor(t, frontLoadBalancer, journeyrun.Request{Method: "GET", Path: "/?q=a%20b"}), "queryStringParameters.q"); got != "a%20b" {
		t.Errorf("q = %v", got)
	}
	if e := eventFor(t, "", journeyrun.Request{}); len(e) != 0 {
		t.Errorf("without a body: %v", e)
	}
	keys := slices.Sorted(maps.Keys(eventFor(t, frontLoadBalancer, journeyrun.Request{Method: "GET", Path: "/"})))
	if want := []string{"body", "headers", "httpMethod", "isBase64Encoded", "path", "queryStringParameters", "requestContext"}; !reflect.DeepEqual(keys, want) {
		t.Errorf("the event of a load balancer has %v", keys)
	}
}

func TestReadFunctionAnswer(t *testing.T) {
	const python = `{"errorMessage": "'lat'", "errorType": "KeyError", "requestId": "1", "stackTrace": ["  File \"/var/task/app.py\", line 3, in handler\n    return event[\"lat\"]\n"]}`
	broke := []string{`  File "/var/task/app.py", line 3, in handler`, `    return event["lat"]`, `{"errorType":"KeyError","errorMessage":"'lat'"}`}
	for name, c := range map[string]struct {
		front, failed, body string
		want                journeyrun.Answer
	}{
		"a load balancer":                  {frontLoadBalancer, "", `{"statusCode": 201, "body": "{}"}`, journeyrun.Answer{Status: 201}},
		"a status in quotes":               {frontRESTAPI, "", `{"statusCode": "404"}`, journeyrun.Answer{Status: 404}},
		"what an error says":               {frontRESTAPI, "", `{"statusCode": 404, "body": "{\"message\": \"no such order\"}"}`, journeyrun.Answer{Status: 404, Said: "no such order"}},
		"none, behind a load balancer":     {frontLoadBalancer, "", `{"ok": true}`, journeyrun.Answer{Wrong: "gave an answer without a statusCode, which a load balancer needs"}},
		"none, behind a REST API":          {frontRESTAPI, "", `null`, journeyrun.Answer{Wrong: "gave an answer without a statusCode, which a REST API needs"}},
		"none, behind an HTTP API":         {frontHTTPAPI, "", `"Hello from Lambda!"`, journeyrun.Answer{Status: 200}},
		"none, called by itself":           {"", "", `null`, journeyrun.Answer{}},
		"it failed":                        {frontLoadBalancer, "Unhandled", python, journeyrun.Answer{Broke: true, Log: broke}},
		"it failed and there is no header": {"", "", python, journeyrun.Answer{Broke: true, Log: broke}},
		"it failed without a word":         {"", "Unhandled", ``, journeyrun.Answer{Broke: true}},
	} {
		if got := readFunctionAnswer(c.front, c.failed, []byte(c.body)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
	if line, ok := traffic.ErrorLine(broke); !ok || line != "KeyError: 'lat'" {
		t.Errorf("the error reads %q", line)
	}
}

// quiet is an environment that sees nothing of its code, or what a test puts into it.
type quiet struct {
	calls  func(time.Time) []traffic.Call
	states []traffic.TestState
}

func (q *quiet) Covers(string) bool { return q.calls != nil }
func (q *quiet) CallsSince(t time.Time) []traffic.Call {
	if q.calls == nil {
		return nil
	}
	return q.calls(t)
}
func (q *quiet) LogSince(context.Context, string, time.Time) ([]string, error) { return nil, nil }
func (q *quiet) Starts(context.Context, string, time.Time) ([]string, error)   { return nil, nil }
func (q *quiet) Stopped(context.Context, string) *traffic.Stop                 { return nil }
func (q *quiet) Show(s traffic.TestState)                                      { q.states = append(q.states, s) }

type proberFunc func(container string, port int, method, path, body string) (int, int64, error)

func (f proberFunc) Do(_ context.Context, container string, port int, method, path, body string) journeyrun.Answer {
	status, ms, err := f(container, port, method, path, body)
	a := journeyrun.Answer{Status: status, Ms: ms}
	if err != nil {
		a.NoAnswer = err.Error()
	}
	return a
}

// gatewayRule is what the code of a design has for the arrow from IoT Core to a stream.
var gatewayRule = map[string][]byte{"main.tf": []byte(`# preflight:node iot
resource "aws_iot_topic_rule" "gateway" {
  kinesis {
    stream_name = aws_kinesis_stream.telemetry.name
  }
}

# preflight:node stream
resource "aws_kinesis_stream" "telemetry" {}
`)}

// smallFleet is IoT Core, a stream, a function and a table, and beside them a load balancer with an app and a function behind it.
func smallFleet(endpoint string) *LiveEnv {
	link := &core.CanvasAppLink{}
	nodes, addresses := []core.CanvasNode{}, map[string]string{}
	add := func(id, label, address string, app *core.CanvasAppLink) {
		typ, _, _ := strings.Cut(address, ".")
		nodes = append(nodes, core.CanvasNode{ID: id, Label: label, ServiceID: typ, AppLink: app})
		addresses[id] = address
	}
	add("iot", "Vehicle gateway", "aws_iot_topic_rule.gateway", nil)
	add("stream", "Telemetry stream", "aws_kinesis_stream.telemetry", nil)
	add("writer", "Position writer", "aws_lambda_function.writer", link)
	add("positions", "Positions", "aws_dynamodb_table.positions", nil)
	add("lb", "Load balancer", "aws_lb.app", nil)
	add("api", "Orders API", "aws_ecs_service.api", link)
	add("fn", "Orders function", "aws_lambda_function.orders", link)
	add("jobs", "Jobs", "aws_sqs_queue.jobs", nil)
	var edges []core.CanvasEdge
	for _, a := range [][2]string{{"iot", "stream"}, {"stream", "writer"}, {"writer", "positions"}, {"lb", "api"}, {"lb", "fn"}, {"jobs", "writer"}} {
		edges = append(edges, core.CanvasEdge{ID: a[0] + a[1], Type: core.EdgeTypeRoutesTo, From: a[0], To: a[1]})
	}
	return &LiveEnv{Doc: core.CanvasDocument{Nodes: nodes, Edges: edges}, Bundle: generate.Bundle{Addresses: addresses, Files: gatewayRule}, Endpoint: endpoint, Region: "eu-west-1",
		Containers: map[string]string{"api": "c-api"}, Functions: map[string][]string{"writer": {"stream"}, "fn": nil}, Ports: map[string][]int{"api": {3000, 9000}},
		Outputs: map[string]string{"kinesis_stream_telemetry_name": "telemetry", "dynamodb_table_positions_name": "positions", "lambda_function_orders_function_name": "orders-1",
			"lambda_function_writer_function_name": "writer-1", "sqs_queue_jobs_url": "http://localhost:4566/000000000000/jobs"}}
}

func TestRunJourneys_APositionGoesIntoIoTCore(t *testing.T) {
	var arrived atomic.Bool
	url, got := fakeAWS(t, func(a asked) (int, string) {
		_, operation, _ := strings.Cut(a.target, ".")
		switch {
		case strings.HasPrefix(a.path, "/topics/"):
			arrived.Store(true)
		case operation == "ListShards":
			return 200, `{"Shards":[{"ShardId":"s-0"}]}`
		case operation == "GetShardIterator":
			return 200, `{"ShardIterator":"i"}`
		case operation == "GetRecords" && arrived.Load():
			return 200, `{"Records":[{"SequenceNumber":"1"}],"NextShardIterator":"i"}`
		}
		return 200, `{}`
	})
	live := smallFleet(url)
	env := &quiet{calls: func(since time.Time) []traffic.Call {
		if !arrived.Load() {
			return nil
		}
		return []traffic.Call{{At: since, From: "writer", To: "positions", Service: "dynamodb", Operation: "PutItem", Items: 1, Status: 200, Ms: 7}}
	}}
	out, err := runJourneys(context.Background(), live, env, nil, JourneysRequest{Journeys: []JourneyRun{{ID: "position", Path: []string{"internet", "iot", "stream", "writer", "positions"},
		Request: journeyrun.Request{Topic: "fleet/V-001/telemetry", Messages: []string{`{"at":{{now_ms}}}`}}}}})
	if err != nil {
		t.Fatal(err)
	}
	r := out.Results[0]
	if r.Outcome != traffic.OutcomePassed || r.Says != "It works: the test reached Positions in 7 ms on this computer." || r.Entry.Reason != "Vehicle gateway took 1 message." {
		t.Errorf("%+v", r)
	}
	if !slices.ContainsFunc(got(), func(a asked) bool {
		return a.path == "/topics/fleet%2FV-001%2Ftelemetry" && regexp.MustCompile(`^{"at":\d{13}}$`).MatchString(a.body)
	}) {
		t.Errorf("asked %+v", got())
	}
	if len(env.states) == 0 || env.states[len(env.states)-1].Says != r.Says {
		t.Error("the feed does not have the end of the test")
	}
}

func TestRunJourneys_ARequestGoesToTheAppOrTheFunction(t *testing.T) {
	url, got := fakeAWS(t, func(a asked) (int, string) {
		if strings.HasSuffix(a.path, "/orders-1/invocations") {
			return 200, `{"statusCode": 201}`
		}
		return 200, `{}`
	})
	live := smallFleet(url)
	var sent []string
	prober := proberFunc(func(container string, port int, method, path, body string) (int, int64, error) {
		sent = append(sent, fmt.Sprint(container, port, " ", method, path, body))
		return 200, 3, nil
	})
	out, err := runJourneys(context.Background(), live, nil, prober, JourneysRequest{Journeys: []JourneyRun{
		{ID: "a", Path: []string{"internet", "lb", "api"}, Request: journeyrun.Request{Method: "GET", Path: "/a"}},
		{ID: "b", Path: []string{"internet", "lb", "api"}, Request: journeyrun.Request{Method: "GET", Path: "/b", Port: 81}},
		{ID: "c", Path: []string{"internet", "lb", "fn"}, Request: journeyrun.Request{Method: "POST", Path: "/orders", Body: `{"at":{{now_ms}}}`}},
		{ID: "d", Path: []string{"lb", "positions"}, Request: journeyrun.Request{}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"c-api3000 GET/a", "c-api81 GET/b"}; !reflect.DeepEqual(sent, want) {
		t.Errorf("the app got %q, want %q", sent, want)
	}
	all := got()
	if len(all) != 1 || all[0].service != "lambda" || !strings.Contains(all[0].body, `"httpMethod":"POST"`) || !regexp.MustCompile(`"body":"{\\"at\\":\d{13}}"`).MatchString(all[0].body) {
		t.Errorf("the function got %+v", all)
	}
	for i, want := range []string{"It works: the test reached Orders API in 3 ms", "It works: the test reached Orders API in 3 ms", "It works: the test reached Orders function in ", "None of your apps is running on this journey"} {
		if r := out.Results[i]; !strings.HasPrefix(r.Says, want) {
			t.Errorf("%s: %q, want %q", r.JourneyID, r.Says, want)
		}
	}
}

func TestRunJourneys_NothingIsSentWhenOneOfThemCannotBe(t *testing.T) {
	url, got := fakeAWS(t, nil)
	live := smallFleet(url)
	good := JourneyRun{ID: "good", Path: []string{"jobs", "writer"}, Request: journeyrun.Request{Messages: []string{"x"}}}
	for want, bad := range map[string]JourneyRun{
		"journey bad: a message into Vehicle gateway needs an MQTT topic":                                            {ID: "bad", Path: []string{"iot", "stream"}, Request: journeyrun.Request{Messages: []string{"x"}}},
		"journey bad: Orders API takes a request and no messages":                                                    {ID: "bad", Path: []string{"lb", "api"}, Request: journeyrun.Request{Method: "GET", Path: "/", Messages: []string{"x"}}},
		"journey bad: path must start with /":                                                                        {ID: "bad", Path: []string{"lb", "api"}, Request: journeyrun.Request{Method: "GET", Path: "x"}},
		"journey bad: nothing on this path sends requests to Orders function, so it gets the body itself, and that ": {ID: "bad", Path: []string{"internet", "fn"}, Request: journeyrun.Request{Method: "POST", Path: "/", Body: "x"}},
	} {
		if _, err := runJourneys(context.Background(), live, nil, nil, JourneysRequest{Journeys: []JourneyRun{good, bad}}); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
	if len(got()) != 0 {
		t.Errorf("something was sent: %+v", got())
	}
	// A queue that the local environment does not have is no mistake of the person.
	delete(live.Outputs, "sqs_queue_jobs_url")
	out, err := runJourneys(context.Background(), live, nil, nil, JourneysRequest{Journeys: []JourneyRun{good}})
	if err != nil || out.Results[0].Says != "Jobs is not in the local environment, so nothing was sent into it." || out.Results[0].RequestSent {
		t.Errorf("%+v %v", out, err)
	}
}

func TestPort_IsTheOneAskedForOrTheFirstOfTheImage(t *testing.T) {
	live := smallFleet("")
	for _, c := range []struct {
		node        string
		asked, want int
	}{{"api", 0, 3000}, {"api", 81, 81}, {"fn", 0, 8080}} {
		if got := live.port(c.node, c.asked); got != c.want {
			t.Errorf("%s %d: %d, want %d", c.node, c.asked, got, c.want)
		}
	}
}

// Whoever asked waits five minutes. A path that there is no time for says so, and the ones before it keep their results.
func TestRunJourneys_ManyPathsEndInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slow := proberFunc(func(string, int, string, string, string) (int, int64, error) {
			time.Sleep(50 * time.Second)
			return 200, 50_000, nil
		})
		var req JourneysRequest
		for i := range 8 {
			req.Journeys = append(req.Journeys, JourneyRun{ID: fmt.Sprint(i), Path: []string{"internet", "lb", "api"}, Request: journeyrun.Request{Method: "GET", Path: "/"}})
		}
		began := time.Now()
		out, err := runJourneys(t.Context(), smallFleet(""), nil, slow, req)
		if err != nil || len(out.Results) != 8 || time.Since(began) > 5*time.Minute {
			t.Fatalf("%d results after %s: %v", len(out.Results), time.Since(began), err)
		}
		if r := out.Results[4]; r.Outcome != traffic.OutcomePassed {
			t.Errorf("the fifth: %+v", r)
		}
		if r := out.Results[7]; r.RequestSent || r.Outcome != traffic.OutcomeUnclear || r.Says != "There was no time left for this path, because the ones before it took 4m10s. Test it by itself." {
			t.Errorf("the last: %+v", r)
		}
	})
}
