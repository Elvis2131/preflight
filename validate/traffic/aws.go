package traffic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"preflight/applyerr"
	"preflight/validate/locallab"
)

// What is asked of the local AWS, over plain net/http and with its dummy keys, as validate/pipeline does it (lambda_api.go). The requests
// are those of the Amazon CloudWatch Logs API Reference (API_FilterLogEvents) and of the Amazon Kinesis Data Streams API Reference
// (API_ListShards, API_GetShardIterator, API_GetRecords), all fetched 2026-12-27.

const answerLimit = 16 << 20 // GetRecords gives up to 10 MB of data, which is longer as text

// refused is an answer that says no, with the name that AWS has for it.
type refused struct{ kind, text string }

func (r refused) Error() string { return r.text }

func (w *Watch) ask(ctx context.Context, service, target string, in, out any) error {
	if w.endpoint == "" {
		return errors.New("the address of the local AWS cannot be used")
	}
	ctx, cancel := context.WithTimeout(ctx, askFor)
	defer cancel()
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.endpoint+"/", bytes.NewReader(body))
	if err != nil {
		return errors.New("the address of the local AWS cannot be used")
	}
	req.Header.Set("Content-Type", "application/x-amz-json-1.1")
	req.Header.Set("X-Amz-Target", target)
	// Floci reads the region from here and checks no signature.
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+locallab.DummyAccessKey+"/20000101/"+w.cfg.Region+"/"+service+"/aws4_request, SignedHeaders=host, Signature=0")
	resp, err := w.http.Do(req)
	if err != nil {
		return fmt.Errorf("the local AWS did not answer: %w", errors.Unwrap(err)) // without the address
	}
	defer resp.Body.Close()
	answer := json.NewDecoder(io.LimitReader(resp.Body, answerLimit))
	if resp.StatusCode != http.StatusOK {
		var no struct {
			Message string // encoding/json ignores the case of the name
			Type    string `json:"__type"`
		}
		_ = answer.Decode(&no)
		return refused{no.Type, strings.TrimSuffix(fmt.Sprintf("the local AWS answered %d: %s", resp.StatusCode, clip(applyerr.NewScrubber(nil).Scrub(no.Message))), ": ")}
	}
	if err := answer.Decode(out); err != nil {
		return errors.New("the answer of the local AWS could not be read")
	}
	return nil
}

// event is one entry in the log of a function.
//
// Floci 2.2.0 puts there what the container of the function writes to its output, one entry for each line, in the stream
// "<yyyy/MM/dd>/[$LATEST]<8 characters of the container>", with the time at which Floci got it (ContainerLauncher, ContainerLogStreamer).
// The runtime of the language writes its error there itself. Floci adds no line of its own: no START, END or REPORT, and what it says of a
// function that took too long or whose program ended goes only to the caller (LambdaExecutorService, RuntimeApiServer).
type event struct {
	EventID   string `json:"eventId"`
	Timestamp int64  `json:"timestamp"`
	Message   string `json:"message"`
	Stream    string `json:"logStreamName"`
}

func (e event) time() time.Time { return time.UnixMilli(e.Timestamp) }

// events is what a function wrote from then on. "If the results don't include a nextToken, then pagination is finished." Floci keeps
// 20,000 entries for all functions together.
func (w *Watch) events(ctx context.Context, function string, from time.Time) ([]event, error) {
	var all []event
	ask := map[string]any{"logGroupName": "/aws/lambda/" + function, "startTime": from.UnixMilli()}
	for range 20 {
		var page struct {
			Events    []event `json:"events"`
			NextToken string  `json:"nextToken"`
		}
		err := w.ask(ctx, "logs", "Logs_20140328.FilterLogEvents", ask, &page)
		if no := (refused{}); errors.As(err, &no) && no.kind == "ResourceNotFoundException" {
			return nil, nil // it has not run yet
		}
		if err != nil {
			return nil, err
		}
		if all = append(all, page.Events...); len(all) > 2*keepLines {
			all = slices.Clone(all[len(all)-keepLines:])
		}
		if page.NextToken == "" {
			break
		}
		ask["nextToken"] = page.NextToken
	}
	return all, nil
}

// eventLines are the lines of the entries of a log. An entry can hold several.
func eventLines(events []event) []line {
	var raw strings.Builder
	oneRow := strings.NewReplacer("\r\n", "\r", "\n", "\r")
	for _, e := range events {
		fmt.Fprintf(&raw, "%s %s\n", e.time().UTC().Format(time.RFC3339Nano), oneRow.Replace(e.Message))
	}
	return readLog(raw.String())
}
