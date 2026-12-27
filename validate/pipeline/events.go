package pipeline

// A test that goes into a function calls it, with the event that the part in front of it on the path makes of a request, and reads its
// answer as that part does. The shapes are those of the AWS documentation, all fetched on 2026-12-27:
//
//   - A load balancer: https://docs.aws.amazon.com/lambda/latest/dg/services-alb.html (the event) and
//     https://docs.aws.amazon.com/elasticloadbalancing/latest/application/lambda-functions.html: "If the query parameters are URL-encoded,
//     the load balancer does not decode them", "the load balancer uses the last value that it receives", and "The response from your Lambda
//     function must include the Base64 encoding status, status code, and headers."
//   - A REST API (payload 1.0): https://docs.aws.amazon.com/apigateway/latest/developerguide/set-up-lambda-proxy-integrations.html: "If the
//     function output is of a different format, API Gateway returns a 502 Bad Gateway error response."
//   - An HTTP API (payload 2.0): https://docs.aws.amazon.com/apigateway/latest/developerguide/http-api-develop-integrations-lambda.html:
//     "Duplicate query strings are combined with commas", and "if your Lambda function returns valid JSON and doesn't return a statusCode",
//     "statusCode is 200".
//
// Preflight writes no code for an API yet (generate), so its kind is the one that the box has. A function that has none of these in front
// of it gets the body itself.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"preflight/applyerr"
	"preflight/validate/journeyrun"
	"preflight/validate/traffic"
)

const (
	frontLoadBalancer = "aws_lb"
	frontRESTAPI      = "aws_api_gateway_rest_api"
	frontHTTPAPI      = "aws_apigatewayv2_api"
)

// functionEvent is what a function gets for a request that came through front.
func functionEvent(front, region string, r journeyrun.Request, now time.Time) any {
	const account, agent, client = "000000000000", "Preflight", "127.0.0.1"
	path, query, _ := strings.Cut(r.Path, "?")
	id, host := newUUID(), "preflight.test"
	headers := map[string]string{"accept": "*/*", "host": host, "user-agent": agent,
		"x-forwarded-for": client, "x-forwarded-port": "80", "x-forwarded-proto": "http"}
	if r.Body != "" {
		headers["content-type"] = "application/json"
		headers["content-length"] = strconv.Itoa(len(r.Body))
	}
	values, _ := url.ParseQuery(query)
	switch front {
	case frontLoadBalancer:
		raw := map[string]string{}
		for part := range strings.SplitSeq(query, "&") {
			if k, v, _ := strings.Cut(part, "="); k != "" {
				raw[k] = v
			}
		}
		return map[string]any{
			"requestContext": map[string]any{"elb": map[string]string{"targetGroupArn": "arn:aws:elasticloadbalancing:" + region + ":" + account + ":targetgroup/preflight-test/0000000000000000"}},
			"httpMethod":     r.Method, "path": path, "queryStringParameters": raw, "headers": headers, "body": r.Body, "isBase64Encoded": false,
		}
	case frontHTTPAPI:
		event := map[string]any{
			"version": "2.0", "routeKey": "$default", "rawPath": path, "rawQueryString": query, "headers": headers, "isBase64Encoded": false,
			"requestContext": map[string]any{
				"accountId": account, "apiId": "preflight", "domainName": host, "domainPrefix": "preflight", "requestId": id, "routeKey": "$default", "stage": "$default",
				"time": now.UTC().Format("02/Jan/2006:15:04:05 -0700"), "timeEpoch": now.UnixMilli(),
				"http": map[string]string{"method": r.Method, "path": path, "protocol": "HTTP/1.1", "sourceIp": client, "userAgent": agent},
			},
		}
		if len(values) > 0 {
			joined := map[string]string{}
			for k, v := range values {
				joined[k] = strings.Join(v, ",")
			}
			event["queryStringParameters"] = joined
		}
		if r.Body != "" {
			event["body"] = r.Body
		}
		return event
	case frontRESTAPI:
		many := map[string][]string{}
		for k, v := range headers {
			many[k] = []string{v}
		}
		event := map[string]any{
			"resource": path, "path": path, "httpMethod": r.Method, "headers": headers, "multiValueHeaders": many,
			"queryStringParameters": nil, "multiValueQueryStringParameters": nil, "pathParameters": nil, "stageVariables": nil, "body": nil, "isBase64Encoded": false,
			"requestContext": map[string]any{
				"accountId": account, "apiId": "preflight", "domainName": host, "domainPrefix": "preflight", "extendedRequestId": id, "httpMethod": r.Method,
				"identity": map[string]any{"sourceIp": client, "userAgent": agent}, "path": path, "protocol": "HTTP/1.1", "requestId": id,
				"requestTime": now.UTC().Format("02/Jan/2006:15:04:05 -0700"), "requestTimeEpoch": now.UnixMilli(), "resourcePath": path, "stage": "$default",
			},
		}
		if len(values) > 0 {
			last := map[string]string{}
			for k, v := range values {
				last[k] = v[len(v)-1]
			}
			event["queryStringParameters"], event["multiValueQueryStringParameters"] = last, map[string][]string(values)
		}
		if r.Body != "" {
			event["body"] = r.Body
		}
		return event
	}
	if strings.TrimSpace(r.Body) == "" {
		return json.RawMessage("{}")
	}
	return json.RawMessage(r.Body)
}

// callFunction calls the function that the test goes into.
func (s testSender) callFunction(ctx context.Context, r journeyrun.Request) journeyrun.Answer {
	ctx, cancel := context.WithTimeout(ctx, invokeLimit)
	defer cancel()
	failed, body, err := lambdaAPI{endpoint: s.endpoint, region: s.region}.invoke(ctx, s.function, functionEvent(s.front, s.region, r, time.Now()))
	if err != nil {
		return journeyrun.Answer{NoAnswer: err.Error()}
	}
	return readFunctionAnswer(s.front, failed, body)
}

// readFunctionAnswer reads the answer of a function as the part in front of it does. "X-Amz-Function-Error: If present, indicates that an
// error occurred during function execution. Details about the error are included in the response payload." (AWS Lambda API Reference,
// https://docs.aws.amazon.com/lambda/latest/api/API_Invoke.html, fetched 2026-12-27) A runtime writes them as errorType, errorMessage and
// stackTrace, or trace for Node.js.
func readFunctionAnswer(front, failed string, body []byte) journeyrun.Answer {
	var out struct {
		StatusCode   json.RawMessage `json:"statusCode"`
		Body         any             `json:"body"`
		ErrorType    string          `json:"errorType"`
		ErrorMessage string          `json:"errorMessage"`
		StackTrace   []any           `json:"stackTrace"`
		Trace        []any           `json:"trace"`
	}
	notJSON := json.Unmarshal(body, &out) != nil
	if failed != "" || out.ErrorType != "" {
		a := journeyrun.Answer{Broke: true}
		scrub := applyerr.NewScrubber(nil)
		for _, frame := range append(out.StackTrace, out.Trace...) {
			if text, ok := frame.(string); ok {
				for l := range strings.Lines(text) {
					if l = strings.TrimRight(scrub.Scrub(l), "\r\n "); l != "" && len(a.Log) < 40 {
						a.Log = append(a.Log, l)
					}
				}
			}
		}
		if out.ErrorType+out.ErrorMessage == "" {
			return a
		}
		// The form in which a runtime writes it to the log: traffic.ErrorLine reads any name of an error from it.
		line, _ := json.Marshal(struct {
			ErrorType    string `json:"errorType"`
			ErrorMessage string `json:"errorMessage"`
		}{out.ErrorType, short(out.ErrorMessage)})
		a.Log = append(a.Log, string(line))
		return a
	}
	if status, err := strconv.Atoi(strings.Trim(string(out.StatusCode), `"`)); err == nil && status > 0 {
		a := journeyrun.Answer{Status: status}
		if text, ok := out.Body.(string); ok && status >= 400 {
			a.Said = applyerr.NewScrubber(nil).Scrub(traffic.AnswerText(text))
		}
		return a
	}
	switch front {
	case frontHTTPAPI:
		if !notJSON || json.Valid(body) {
			return journeyrun.Answer{Status: http.StatusOK}
		}
		return journeyrun.Answer{Wrong: "gave an answer that is not JSON, which an HTTP API cannot pass on"}
	case frontLoadBalancer:
		return journeyrun.Answer{Wrong: "gave an answer without a statusCode, which a load balancer needs"}
	case frontRESTAPI:
		return journeyrun.Answer{Wrong: "gave an answer without a statusCode, which a REST API needs"}
	}
	return journeyrun.Answer{} // called by itself, it may answer with anything
}
