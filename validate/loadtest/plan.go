// Package loadtest runs a load shape against a running app with k6 (in a container on the apps'
// private network) and reports what the app did under pressure (PC-175). It runs in P3.
//
// What it is for: finding CODE problems that show up whatever the hardware — a connection pool
// that grows without bound, errors that climb with concurrency, memory that keeps rising. What it is
// not: a prediction of AWS performance. Every number is what this machine did, is labelled so, and
// is typed functional at rung 1 (I5); none of it can populate a performance field.
//
// The load generator is an established tool (k6), not a home-grown one. Its own influence on the
// numbers is checked every run (SelfCheck): a run whose timing the generator dominates is reported
// as no-claim for latency and throughput, never as a measurement (the PC-128 lesson).
package loadtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Shape of the load.
type Shape string

const (
	Ramp  Shape = "ramp"  // concurrency climbs steadily to the target
	Spike Shape = "spike" // a low base, a sudden jump to the target, then back
	Soak  Shape = "soak"  // the target held for a long time
)

// Limits keep a test inside what one laptop and one patient person can run.
const (
	MaxConcurrency = 200
	MinSeconds     = 5
	MaxSeconds     = 1800
)

// Request is what every virtual user sends.
type Request struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Body   string `json:"body,omitempty"`
	Port   int    `json:"port"`
}

// Plan is one load test.
type Plan struct {
	Shape Shape `json:"shape"`
	// Concurrency is the number of simultaneous users at the peak of the shape. The test controls
	// concurrency, not a request rate: an app's problems under load follow how many requests are in
	// flight at once.
	Concurrency int     `json:"concurrency"`
	Seconds     int     `json:"seconds"`
	Request     Request `json:"request"`
}

// Validate reports why a plan cannot be run.
func (p Plan) Validate() error {
	switch p.Shape {
	case Ramp, Spike, Soak:
	default:
		return fmt.Errorf("unknown shape %q: use ramp, spike or soak", p.Shape)
	}
	if p.Concurrency < 1 || p.Concurrency > MaxConcurrency {
		return fmt.Errorf("concurrency must be between 1 and %d", MaxConcurrency)
	}
	if p.Seconds < MinSeconds || p.Seconds > MaxSeconds {
		return fmt.Errorf("duration must be between %d and %d seconds", MinSeconds, MaxSeconds)
	}
	r := p.Request
	switch r.Method {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD":
	default:
		return fmt.Errorf("method %q is not one of GET, POST, PUT, PATCH, DELETE, HEAD", r.Method)
	}
	if !strings.HasPrefix(r.Path, "/") || len(r.Path) > 512 || strings.ContainsAny(r.Path, " \t\r\n\"'`\\<>{}") {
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

type stage struct {
	Duration string `json:"duration"`
	Target   int    `json:"target"`
}

// Stages is the shape as k6 stages. It is exported so the shape can be tested without k6.
func (p Plan) Stages() []stage {
	st := func(sec, target int) stage {
		if sec < 1 {
			sec = 1
		}
		return stage{Duration: strconv.Itoa(sec) + "s", Target: target}
	}
	d, t := p.Seconds, p.Concurrency
	switch p.Shape {
	case Ramp:
		return []stage{st(d, t)}
	case Spike:
		base := t / 10
		if base < 1 {
			base = 1
		}
		hold := d * 3 / 10
		jump := d / 10
		return []stage{st(hold, base), st(jump, t), st(hold, t), st(jump, base), st(d-2*hold-2*jump, base)}
	default: // soak: arrive at the target quickly, then hold
		warm := d / 20
		if warm < 1 {
			warm = 1
		}
		return []stage{st(warm, t), st(d-warm, t)}
	}
}

// Script is the k6 script for p against url. Every value that reaches it is validated or comes from
// json.Marshal, so none of it can break out of a string literal.
func Script(p Plan, url string) string {
	stages, _ := json.Marshal(p.Stages())
	method, _ := json.Marshal(p.Request.Method)
	u, _ := json.Marshal(url)
	body, _ := json.Marshal(p.Request.Body)
	return `import http from 'k6/http';
http.setResponseCallback(http.expectedStatuses({ min: 200, max: 399 }));
export const options = {
  scenarios: { load: { executor: 'ramping-vus', startVUs: 1, stages: ` + string(stages) + `, gracefulRampDown: '3s' } },
  discardResponseBodies: true,
  summaryTrendStats: ['avg', 'med', 'p(95)', 'max'],
};
const METHOD = ` + string(method) + `;
const URL = ` + string(u) + `;
const BODY = ` + string(body) + `;
const PARAMS = { headers: BODY ? { 'Content-Type': 'application/json' } : {}, timeout: '30s' };
export default function () { http.request(METHOD, URL, BODY || null, PARAMS); }
`
}
