package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"preflight/applyerr"
	"preflight/validate/locallab"
)

// lambdaAPI is the part of the Lambda API that running linked code as a function needs, over plain net/http, with one call to remove a log.
// endpoint is the Floci that passed the guard (validate/locallab), and the keys are its dummy ones: nothing here can reach AWS. The
// requests are those of the AWS Lambda API Reference: API_CreateFunction, API_Invoke, API_DeleteFunction, API_GetFunctionConfiguration,
// API_UpdateFunctionCode, API_UpdateFunctionConfiguration, API_PutFunctionConcurrency, API_ListEventSourceMappings and
// API_UpdateEventSourceMapping (fetched 2026-12-27).
type lambdaAPI struct {
	endpoint string
	region   string
}

const (
	lambdaPath = "/2015-03-31/functions"
	mapperPath = "/2015-03-31/event-source-mappings"
	callLimit  = 30 * time.Second // of a call that runs no function
	bodyLimit  = 1 << 20
)

// lambdaHTTP follows no redirect: another address has not passed the guard.
var lambdaHTTP = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (l lambdaAPI) do(ctx context.Context, method, path string, in, out any) (http.Header, error) {
	return l.send(ctx, "lambda", method, path, http.Header{"Content-Type": {"application/json"}}, in, out)
}

// refusal is an answer that says no. kind is the name that AWS has for it, or "".
type refusal struct{ kind, text string }

func (r refusal) Error() string { return r.text }

func (l lambdaAPI) send(ctx context.Context, service, method, path string, header http.Header, in, out any) (http.Header, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(l.endpoint, "/")+path, body)
	if err != nil {
		return nil, errors.New("the address of the local AWS cannot be used")
	}
	req.Header = header
	// Floci reads the region from here and checks no signature.
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+locallab.DummyAccessKey+"/20000101/"+l.region+"/"+service+"/aws4_request, SignedHeaders=host, Signature=0")
	resp, err := lambdaHTTP.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("the local AWS did not answer in time: %w", context.DeadlineExceeded)
		}
		return nil, fmt.Errorf("the local AWS did not answer: %w", errors.Unwrap(err)) // without the address
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, bodyLimit))
	if err != nil {
		return nil, fmt.Errorf("the answer of the local AWS broke off: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e struct {
			Message string // encoding/json ignores the case of the name
			Type    string `json:"__type"`
		}
		_ = json.Unmarshal(answer, &e)
		return nil, refusal{kind: e.Type, text: strings.TrimSuffix(fmt.Sprintf("the local AWS answered %d: %s", resp.StatusCode, short(e.Message)), ": ")}
	}
	switch to := out.(type) {
	case nil:
	case *[]byte:
		*to = answer
	default:
		if err := json.Unmarshal(answer, out); err != nil {
			return nil, errors.New("the answer of the local AWS could not be read")
		}
	}
	return resp.Header, nil
}

// short is a text of the local AWS as it may be shown.
func short(s string) string {
	s = strings.Join(strings.Fields(applyerr.NewScrubber(nil).Scrub(s)), " ")
	if r := []rune(s); len(r) > 400 {
		return string(r[:400]) + "..."
	}
	return s
}

// call is do for everything that runs no function.
func (l lambdaAPI) call(ctx context.Context, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, callLimit)
	defer cancel()
	_, err := l.do(ctx, method, path, in, out)
	return err
}

func functionPath(name string) string { return lambdaPath + "/" + url.PathEscape(name) }

// createFromImage makes a function from an image, with command in place of the image's own. It gets the memory that the functions of the
// design have: a program that needs more than the 128 MB that Floci gives by itself would end here and not there.
func (l lambdaAPI) createFromImage(ctx context.Context, name, image, command string, vars map[string]string, seconds int) error {
	if vars == nil {
		vars = map[string]string{}
	}
	return l.call(ctx, http.MethodPost, lambdaPath, map[string]any{
		"FunctionName": name, "PackageType": "Image", "Code": map[string]string{"ImageUri": image},
		"ImageConfig": map[string]any{"Command": []string{command}}, "Role": "arn:aws:iam::000000000000:role/" + name, "Timeout": seconds,
		"MemorySize": locallab.FunctionMemoryMB, "Environment": map[string]any{"Variables": vars},
	}, nil)
}

// invoke calls a function and waits for its answer, as long as ctx allows. "X-Amz-Function-Error: If present, indicates that an error
// occurred during function execution. Details about the error are included in the response payload." failed is that header.
func (l lambdaAPI) invoke(ctx context.Context, name string, event any) (failed string, answer []byte, err error) {
	h, err := l.do(ctx, http.MethodPost, functionPath(name)+"/invocations", event, &answer)
	return h.Get("X-Amz-Function-Error"), answer, err
}

func (l lambdaAPI) remove(ctx context.Context, name string) error {
	return l.call(ctx, http.MethodDelete, functionPath(name), nil, nil)
}

// removeLog removes what a function wrote to its log, which stays when the function is removed. "Deletes the specified log group and
// permanently deletes all the archived log events associated with the log group." (Amazon CloudWatch Logs API Reference,
// API_DeleteLogGroup.html, fetched 2026-12-27) Floci makes one with this name when it starts a function (ContainerLauncher, Floci 2.2.0).
func (l lambdaAPI) removeLog(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, callLimit)
	defer cancel()
	_, err := l.send(ctx, "logs", http.MethodPost, "/", http.Header{"Content-Type": {"application/x-amz-json-1.1"}, "X-Amz-Target": {"Logs_20140328.DeleteLogGroup"}},
		map[string]string{"logGroupName": "/aws/lambda/" + name}, nil)
	if no := (refusal{}); errors.As(err, &no) && no.kind == "ResourceNotFoundException" {
		return nil
	}
	return err
}

// setImage gives a function the image to run. "For a function defined as a container image, Lambda resolves the image tag to an image
// digest. In Amazon ECR, if you update the image tag to a new image, Lambda does not automatically update the function."
func (l lambdaAPI) setImage(ctx context.Context, name, image string) error {
	return l.call(ctx, http.MethodPut, functionPath(name)+"/code", map[string]string{"ImageUri": image}, nil)
}

// addVariables gives a function variables beside the ones it has: the call that sets them replaces them all.
func (l lambdaAPI) addVariables(ctx context.Context, name string, vars map[string]string) error {
	var now struct {
		Environment struct{ Variables map[string]string }
	}
	if err := l.call(ctx, http.MethodGet, functionPath(name)+"/configuration", nil, &now); err != nil {
		return err
	}
	all := now.Environment.Variables
	if all == nil {
		all = map[string]string{}
	}
	for k, v := range vars {
		all[k] = v
	}
	return l.call(ctx, http.MethodPut, functionPath(name)+"/configuration", map[string]any{"Environment": map[string]any{"Variables": all}}, nil)
}

// hold keeps a function from being started by anything. "To intentionally throttle an Event Function, set its reserved concurrency
// to 0. This stops your Event Function from processing any events until you remove the limit." (AWS Lambda Developer Guide,
// configuration-concurrency.html, fetched 2026-12-27) Floci refuses each start then, before it looks for a container
// (LambdaConcurrencyLimiter, Floci 2.2.0).
func (l lambdaAPI) hold(ctx context.Context, name string) error {
	return l.call(ctx, http.MethodPut, "/2017-10-31/functions/"+url.PathEscape(name)+"/concurrency", map[string]int{"ReservedConcurrentExecutions": 0}, nil)
}

// eventSource is a trigger as the local AWS has it.
type eventSource struct {
	UUID           string
	EventSourceArn string
}

func (l lambdaAPI) eventSources(ctx context.Context, name string) ([]eventSource, error) {
	var out struct{ EventSourceMappings []eventSource }
	err := l.call(ctx, http.MethodGet, mapperPath+"?FunctionName="+url.QueryEscape(name), nil, &out)
	return out.EventSourceMappings, err
}

// switchSource switches a trigger on or off. "When true, the event source mapping is active. When false, Lambda pauses polling and
// invocation."
func (l lambdaAPI) switchSource(ctx context.Context, uuid string, on bool) error {
	var now struct{ State string }
	if err := l.call(ctx, http.MethodPut, mapperPath+"/"+url.PathEscape(uuid), map[string]bool{"Enabled": on}, &now); err != nil {
		return err
	}
	if on && !strings.HasPrefix(now.State, "Enabl") { // Enabled, or Enabling on its way there
		return fmt.Errorf("the local AWS says that it is %q", short(now.State))
	}
	return nil
}
