package pipeline

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"preflight/applyerr"
	"preflight/core"
	"preflight/generate"
	"preflight/validate/appbuild"
	"preflight/validate/apprun"
	"preflight/validate/journeyrun"
	"preflight/validate/locallab"
	"preflight/validate/traffic"
)

// CurlImage is the image the request is sent from, on the apps' own network. A tag, not a digest:
// it only ever runs `curl` against a container name on a private network.
const CurlImage = "curlimages/curl:8.11.1"

// JourneyRun is one journey to run and what to send into it.
type JourneyRun struct {
	ID      string             `json:"id"`
	Path    []string           `json:"path"`
	Request journeyrun.Request `json:"request"`
}

// JourneysRequest is the body of POST /v1/local/sessions/{id}/journeys.
type JourneysRequest struct {
	Journeys []JourneyRun `json:"journeys"`
}

// JourneysResponse holds one result per journey asked for, in the order asked.
type JourneysResponse struct {
	Results []journeyrun.Result `json:"results"`
}

var (
	methodOK = map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "HEAD": true}
	pathOK   = regexp.MustCompile(`^/[A-Za-z0-9._~!$&'()*+,;=:@%/?-]*$`)
)

// validRequest checks the request before it is turned into a command: the runner builds a URL and
// a curl command line from it.
func validRequest(r journeyrun.Request) error {
	if !methodOK[r.Method] {
		return fmt.Errorf("method %q is not one of GET, POST, PUT, PATCH, DELETE, HEAD", r.Method)
	}
	if !pathOK.MatchString(r.Path) || len(r.Path) > 512 {
		return errors.New("path must start with / and use only URL characters")
	}
	if r.Port < 0 || r.Port > 65535 {
		return errors.New("port must be between 1 and 65535, or 0 for the one that the app names itself")
	}
	if len(r.Body) > 64<<10 {
		return errors.New("body is larger than 64 KiB")
	}
	return nil
}

// port is where an app listens: the port that was asked for, or the first one that its image EXPOSEs, or 8080.
func (l *LiveEnv) port(node string, asked int) int {
	switch ports := l.Ports[node]; {
	case asked != 0:
		return asked
	case len(ports) > 0:
		return ports[0]
	}
	return 8080
}

// dockerProber sends the request from a curl container on the apps' network.
type dockerProber struct {
	runner  apprun.Runner
	network string
	runID   string
}

func (p dockerProber) Do(ctx context.Context, container string, port int, method, path, body string) journeyrun.Answer {
	a, err := p.send(ctx, container, port, method, path, body, 15*time.Second)
	if err != nil {
		a.NoAnswer = err.Error()
	}
	return a
}

// DoWait is Do with the longest the request may take before curl gives up. said is what an answer that is an error says.
func (p dockerProber) DoWait(ctx context.Context, container string, port int, method, path, body string, maxWait time.Duration) (status int, ms int64, said string, err error) {
	a, err := p.send(ctx, container, port, method, path, body, maxWait)
	return a.Status, a.Ms, a.Said, err
}

func (p dockerProber) send(ctx context.Context, container string, port int, method, path, body string, maxWait time.Duration) (journeyrun.Answer, error) {
	secs := int(maxWait.Seconds())
	if secs < 1 {
		secs = 1
	}
	ctx, cancel := context.WithTimeout(ctx, maxWait+25*time.Second)
	defer cancel()
	args := []string{"run", "--rm", "--network", p.network, "--label", "preflight.run=" + p.runID, "--security-opt", "no-new-privileges",
		CurlImage, "-sS", "-m", strconv.Itoa(secs), "-w", "\n%{http_code} %{time_total}"}
	switch {
	case method == http.MethodHead:
		// "if you want to make a proper HEAD request, using -X HEAD does not suffice. You need to use the --head option."
		// (https://curl.se/docs/manpage.html, --request, fetched 2026-12-27) It prints the headers, and there is no body to send.
		args = append(args, "--head", "-o", "/dev/null")
	case body != "":
		args = append(args, "-X", method, "-H", "Content-Type: application/json", "--data-raw", body)
	default:
		args = append(args, "-X", method)
	}
	args = append(args, "http://"+container+":"+strconv.Itoa(port)+path)
	var out ends
	began := time.Now()
	if err := p.runner.Run(ctx, "", appbuild.DockerEnv(), &out, "docker", args...); err != nil {
		elapsed := time.Since(began).Milliseconds()
		msg := strings.TrimSpace(applyerr.NewScrubber(nil).Scrub(out.String()))
		if i := strings.LastIndex(msg, "curl:"); i >= 0 {
			msg = strings.TrimSpace(msg[i:])
		}
		if msg == "" {
			msg = "the request could not be sent"
		}
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return journeyrun.Answer{Ms: elapsed}, errors.New(msg)
	}
	answer, last := "", out.String()
	if i := strings.LastIndexByte(last, '\n'); i >= 0 {
		answer, last = last[:i], last[i+1:]
	}
	code, seconds, _ := strings.Cut(strings.TrimSpace(last), " ")
	status, err := strconv.Atoi(code)
	if err != nil {
		return journeyrun.Answer{}, errors.New("the answer could not be read")
	}
	took, _ := strconv.ParseFloat(seconds, 64)
	// Docker needs a while to start the container, and to remove it. The last line comes in between: "Make curl display information on
	// stdout after a completed transfer." (same page, --write-out)
	a := journeyrun.Answer{Status: status, Ms: int64(took * 1000), Left: out.last.Add(-time.Duration(took * float64(time.Second)))}
	if status >= 400 {
		a.Said = applyerr.NewScrubber(nil).Scrub(traffic.AnswerText(answer))
	}
	return a, nil
}

// ends keeps the beginning and the end of what is written to it, and when the last of it came: an app can answer with anything, and only
// these are read.
type ends struct {
	head, tail []byte
	last       time.Time
}

func (e *ends) Write(b []byte) (int, error) {
	n := len(b)
	e.last = time.Now()
	take := min(n, 4096-len(e.head))
	e.head = append(e.head, b[:take]...)
	e.tail = append(e.tail, b[take:]...)
	e.tail = e.tail[max(0, len(e.tail)-512):]
	return n, nil
}

func (e *ends) String() string { return string(e.head) + string(e.tail) }

// flociCounter reads queue depth and table size from Floci with plain, unsigned HTTP (Floci accepts
// it; the dummy credentials are never needed for this).
type flociCounter struct {
	endpoint string
	client   *http.Client
}

var sqsValue = regexp.MustCompile(`<Value>(\d+)</Value>`)

func (c flociCounter) Count(ctx context.Context, t journeyrun.Target) (int, error) {
	var req *http.Request
	var err error
	switch t.Type {
	case "aws_sqs_queue":
		form := "Action=GetQueueAttributes&Version=2012-11-05&AttributeName.1=ApproximateNumberOfMessages&QueueUrl=" + urlEscape(t.Identifier)
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+"/", strings.NewReader(form))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	case "aws_dynamodb_table":
		b, _ := json.Marshal(map[string]string{"TableName": t.Identifier, "Select": "COUNT"})
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+"/", bytes.NewReader(b))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-amz-json-1.0")
			req.Header.Set("X-Amz-Target", "DynamoDB_20120810.Scan")
		}
	default:
		return 0, errors.New("nothing can be counted for " + t.Type)
	}
	if err != nil {
		return 0, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("floci answered %d", resp.StatusCode)
	}
	if t.Type == "aws_sqs_queue" {
		m := sqsValue.FindSubmatch(body)
		if m == nil {
			return 0, errors.New("no queue depth in the answer")
		}
		return strconv.Atoi(string(m[1]))
	}
	var out struct {
		Count int `json:"Count"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return 0, err
	}
	return out.Count, nil
}

func urlEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

const (
	testLimit = 90 * time.Second
	// testsLimit is for all tests of a request together. Whoever asked waits five minutes for the answer.
	testsLimit = 4*time.Minute + 30*time.Second
)

// RunJourneys tests each requested journey on the session's running environment, one after the other.
// It fails, with a reason, only when there is no environment to test, or when something that was asked
// for cannot be sent. Then nothing was.
func (s *Service) RunJourneys(ctx context.Context, id string, req JourneysRequest) (JourneysResponse, error) {
	_, live, err := s.liveFor(id)
	if err != nil {
		return JourneysResponse{}, err
	}
	if len(req.Journeys) == 0 || len(req.Journeys) > 20 {
		return JourneysResponse{}, errors.New("ask for between 1 and 20 journeys")
	}
	var seen traffic.Evidence // nil and not a nil *Watch
	if live.Traffic != nil {
		seen = live.Traffic
	}
	rr := s.RunRunner
	if rr == nil {
		rr = apprun.ExecRunner{}
	}
	return runJourneys(ctx, live, seen, dockerProber{runner: rr, network: live.Network, runID: live.RunID}, req)
}

func runJourneys(ctx context.Context, live *LiveEnv, seen traffic.Evidence, prober journeyrun.Prober, req JourneysRequest) (JourneysResponse, error) {
	common := live.testInput()
	common.Evidence, common.Prober = seen, prober
	tests := make([]journeyrun.Input, len(req.Journeys))
	for i, j := range req.Journeys {
		in, err := live.test(common, j)
		if err != nil {
			return JourneysResponse{}, fmt.Errorf("journey %s: %w", j.ID, err)
		}
		tests[i] = in
	}
	var out JourneysResponse
	for began, i := time.Now(), 0; i < len(tests); i++ {
		in := tests[i]
		in.Limit = min(testLimit, testsLimit-time.Since(began))
		if in.Limit < testLimit/3 {
			in.NoEntry = "There was no time left for this path, because the ones before it took " + time.Since(began).Round(time.Second).String() + ". Test it by itself."
		}
		if !in.Message { // messages get theirs one by one, when they are sent (testSender)
			in.Request.Body = (&filler{}).next()(in.Request.Body)
		}
		out.Results = append(out.Results, journeyrun.Run(ctx, in))
	}
	return out, nil
}

// testInput is what all tests of an environment have in common.
func (l *LiveEnv) testInput() journeyrun.Input {
	in := journeyrun.Input{Apps: l.Containers, Functions: l.Functions, Labels: map[string]string{}, Types: map[string]string{},
		Targets: map[string]journeyrun.Target{}, Coverage: (&AppsStage{}).coverage, Wired: locallab.PassesOn(l.Bundle), Arrows: arrowsOf(l.Doc), Past: l.tests}
	if in.Past == nil {
		in.Past = &journeyrun.Past{}
	}
	for _, n := range l.Doc.Nodes {
		in.Labels[n.ID] = n.Label
	}
	for node, addr := range l.Bundle.Addresses {
		typ, _, _ := strings.Cut(addr, ".")
		in.Types[node] = typ
		switch typ {
		case typeQueue, typeStream, "aws_dynamodb_table":
			if name := l.nameOf(node); name != "" {
				in.Targets[node] = journeyrun.Target{Type: typ, Identifier: name}
			}
		}
	}
	return in
}

// arrowsOf says where the arrows of each part lead. One that goes through a private endpoint leads to what is behind it.
func arrowsOf(doc core.CanvasDocument) map[string][]string {
	out, endpoint := map[string][]string{}, map[string]bool{}
	for _, n := range doc.Nodes {
		endpoint[n.ID] = n.ServiceID == "aws_vpc_endpoint"
	}
	for _, e := range doc.Edges {
		if e.Type != core.EdgeTypeContainedIn {
			out[e.From] = append(out[e.From], e.To)
		}
	}
	for from, all := range out {
		for _, to := range slices.Clone(all) {
			if endpoint[to] && !endpoint[from] {
				out[from] = append(out[from], out[to]...)
			}
		}
	}
	return out
}

// nameOf is what the local AWS calls a part in its API, or "" for one that it does not have.
func (l *LiveEnv) nameOf(node string) string {
	typ, name, _ := strings.Cut(l.Bundle.Addresses[node], ".")
	attribute := map[string]string{typeQueue: "url", typeTopic: "arn", typeBucket: "bucket", locallab.FunctionType: "function_name"}[typ]
	return l.Outputs[strings.TrimPrefix(typ, "aws_")+"_"+name+"_"+cmp.Or(attribute, "name")]
}

// test makes the test of one journey, and says what is wrong with what was asked for.
func (l *LiveEnv) test(in journeyrun.Input, j JourneyRun) (journeyrun.Input, error) {
	in.Journey, in.Request = journeyrun.Journey{ID: j.ID, Path: j.Path}, j.Request
	api := testSender{endpoint: strings.TrimRight(l.Endpoint, "/"), region: cmp.Or(l.Region, "us-east-1")}
	in.Counter = counter{flociCounter: flociCounter{endpoint: api.endpoint, client: &http.Client{Timeout: 5 * time.Second}}, api: api, reads: map[string]*streamRead{}}
	entry, kind, ok := generate.TestEntry(j.Path, l.Doc, l.Bundle)
	if !ok {
		return in, nil // and the test says that there is nothing to send it to
	}
	in.Entry, in.Message = entry, kind == generate.EntryMessage
	name := cmp.Or(in.Labels[entry], entry)
	_, function := l.Functions[entry]
	_, container := l.Containers[entry]
	switch {
	case in.Message:
		if err := validMessages(in.Types[entry], name, j.Request); err != nil {
			return in, err
		}
		api.typ, api.target = in.Types[entry], l.nameOf(entry)
		if api.target == "" && api.typ != typeIoT { // IoT Core has no name: there is one in every account
			in.NoEntry = name + " is not in the local environment, so nothing was sent into it."
		}
		if l.Traffic != nil && api.typ == typeStream {
			api.sent = func(began time.Time, taken int) {
				l.Traffic.Record(traffic.Call{At: began, To: entry, Service: "kinesis", Operation: "PutRecord", Resource: api.target, Items: taken, Status: http.StatusOK})
			}
		}
	case !function && !container:
		in.NoEntry = name + " does not run in the local environment, so nothing was sent to it."
	default:
		if len(j.Request.Messages) > 0 {
			return in, fmt.Errorf("%s takes a request and no messages", name)
		}
		if err := validRequest(j.Request); err != nil {
			return in, err
		}
		in.Request.Port = l.port(entry, j.Request.Port)
		if !function {
			break
		}
		api.function, api.front = l.nameOf(entry), l.inFrontOf(entry, j.Path)
		if api.function == "" {
			in.NoEntry = name + " is not in the local environment, so nothing was sent to it."
		}
		if body := (&filler{}).next()(j.Request.Body); api.front == "" && strings.TrimSpace(body) != "" && !json.Valid([]byte(body)) {
			return in, fmt.Errorf("nothing on this path sends requests to %s, so it gets the body itself, and that has to be JSON", name)
		}
	}
	in.Sender = api
	return in, nil
}

// inFrontOf is the service that hands requests to a function on a path, or "" when the part in front of it is none that does.
func (l *LiveEnv) inFrontOf(entry string, path []string) string {
	service := map[string]string{}
	for _, n := range l.Doc.Nodes {
		service[n.ID] = n.ServiceID
	}
	members := func(group string) []string {
		out := strings.Split(group, core.JourneyParallelSeparator)
		for i := range out {
			out[i] = strings.TrimSpace(out[i])
		}
		return out
	}
	for i, group := range path {
		if i == 0 || !slices.Contains(members(group), entry) {
			continue
		}
		for _, m := range members(path[i-1]) {
			switch service[m] {
			case frontLoadBalancer, frontRESTAPI, frontHTTPAPI:
				return service[m]
			}
		}
		break
	}
	return ""
}
