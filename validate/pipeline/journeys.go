package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"preflight/applyerr"
	"preflight/validate/appbuild"
	"preflight/validate/apprun"
	"preflight/validate/journeyrun"
)

// CurlImage is the image the request is sent from, on the apps' own network. A tag, not a digest:
// it only ever runs `curl` against a container name on a private network.
const CurlImage = "curlimages/curl:8.11.1"

// JourneyRun is one journey to run and the real request to send it.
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
	if r.Port < 1 || r.Port > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	if len(r.Body) > 64<<10 {
		return errors.New("body is larger than 64 KiB")
	}
	return nil
}

// dockerProber sends the request from a curl container on the apps' network.
type dockerProber struct {
	runner  apprun.Runner
	network string
	runID   string
}

func (p dockerProber) Do(ctx context.Context, container string, port int, method, path, body string) (int, int64, error) {
	return p.DoWait(ctx, container, port, method, path, body, 15*time.Second)
}

// DoWait is Do with the longest the request may take before curl gives up.
func (p dockerProber) DoWait(ctx context.Context, container string, port int, method, path, body string, maxWait time.Duration) (int, int64, error) {
	secs := int(maxWait.Seconds())
	if secs < 1 {
		secs = 1
	}
	ctx, cancel := context.WithTimeout(ctx, maxWait+25*time.Second)
	defer cancel()
	args := []string{"run", "--rm", "--network", p.network, "--label", "preflight.run=" + p.runID, "--security-opt", "no-new-privileges",
		CurlImage, "-sS", "-m", strconv.Itoa(secs), "-o", "/dev/null", "-w", "%{http_code} %{time_total}", "-X", method}
	if body != "" {
		args = append(args, "-H", "Content-Type: application/json", "--data-raw", body)
	}
	args = append(args, "http://"+container+":"+strconv.Itoa(port)+path)
	var out bytes.Buffer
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
		return 0, elapsed, errors.New(msg)
	}
	fields := strings.Fields(out.String())
	if len(fields) < 2 {
		return 0, 0, errors.New("the answer could not be read")
	}
	status, err := strconv.Atoi(fields[len(fields)-2])
	if err != nil {
		return 0, 0, errors.New("the answer could not be read")
	}
	took, _ := strconv.ParseFloat(fields[len(fields)-1], 64)
	return status, int64(took * 1000), nil
}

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

// RunJourneys sends each requested journey's real request through the session's running
// environment. It fails, with a reason, only when there is no environment to send it through.
func (s *Service) RunJourneys(ctx context.Context, id string, req JourneysRequest) (JourneysResponse, error) {
	ss := s.session(id, false)
	if ss == nil {
		return JourneysResponse{}, errors.New("no local environment is running for this session")
	}
	ss.mu.Lock()
	live := ss.live
	ss.mu.Unlock()
	if live == nil || ss.mgr.Current() == nil {
		return JourneysResponse{}, errors.New("the local environment is not ready yet")
	}
	if len(req.Journeys) == 0 || len(req.Journeys) > 20 {
		return JourneysResponse{}, errors.New("ask for between 1 and 20 journeys")
	}
	for _, j := range req.Journeys {
		if err := validRequest(j.Request); err != nil {
			return JourneysResponse{}, fmt.Errorf("journey %s: %w", j.ID, err)
		}
	}

	labels, types := map[string]string{}, map[string]string{}
	for _, n := range live.Doc.Nodes {
		labels[n.ID] = n.Label
	}
	targets := map[string]journeyrun.Target{}
	for node, addr := range live.Bundle.Addresses {
		typ, name, _ := strings.Cut(addr, ".")
		types[node] = typ
		prefix := strings.TrimPrefix(typ, "aws_") + "_" + name + "_"
		switch typ {
		case "aws_sqs_queue":
			if u := live.Outputs[prefix+"url"]; u != "" {
				targets[node] = journeyrun.Target{Type: typ, Identifier: u}
			}
		case "aws_dynamodb_table":
			if n := live.Outputs[prefix+"name"]; n != "" {
				targets[node] = journeyrun.Target{Type: typ, Identifier: n}
			}
		}
	}
	cov := (&AppsStage{}).coverage
	rr := s.RunRunner
	if rr == nil {
		rr = apprun.ExecRunner{}
	}
	var out JourneysResponse
	for _, j := range req.Journeys {
		out.Results = append(out.Results, journeyrun.Run(ctx, journeyrun.Input{
			Journey: journeyrun.Journey{ID: j.ID, Path: j.Path}, Request: j.Request,
			Apps: live.Containers, Functions: live.Functions, Labels: labels, Types: types, Targets: targets, Coverage: cov,
			Prober:  dockerProber{runner: rr, network: live.Network, runID: live.RunID},
			Counter: flociCounter{endpoint: strings.TrimRight(live.Endpoint, "/"), client: &http.Client{Timeout: 5 * time.Second}},
		}))
	}
	return out, nil
}
