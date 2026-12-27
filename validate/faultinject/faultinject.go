// Package faultinject breaks the connection between the running app containers and the local AWS
// (Floci) on purpose, then watches what the app does (PC-174). It runs in P3.
//
// How it works without touching the app: a Toxiproxy container sits on the run's private network
// under the alias the apps already use for the local AWS ("floci"); the real Floci is reachable to
// it under another alias, or through the recorder of the calls (validate/traffic). The apps'
// environment is the same with a fault and without one, so they cannot know. A fault is a
// Toxiproxy "toxic" added to that one proxy, driven with the toxiproxy-cli in the container
// (docker exec): nothing is published on the host.
//
// What a fault can honestly say:
//
//   - A proxy sees TCP, not requests. A fault applies to ALL of an app's traffic to the local AWS at
//     once, so it cannot single out the queue from the table. Results say "the local AWS", not a service.
//   - Results are observed at validation rung 1 (a local replica) and typed functional (I5). A
//     latency seen here is what the app did on this machine; it is never a performance figure.
//   - A verdict on an AI hypothesis (Judge) is only given where there is a rule that follows from
//     what was seen. Everywhere else the outcome is inconclusive, with the observation attached.
//   - Availability-zone and region loss cannot be reproduced on one machine (Unsupported).
package faultinject

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"preflight/core"
)

// ProxyName is the Toxiproxy proxy that carries the apps' traffic to the local AWS.
const ProxyName = "floci"

// Kind is a fault the local environment can inject.
type Kind string

const (
	Cut          Kind = "cut"            // the connection is refused
	Latency      Kind = "latency"        // every response is delayed
	Jitter       Kind = "jitter"         // delayed by a base time plus or minus a random amount
	Drop         Kind = "drop"           // a share of connections is reset
	Bandwidth    Kind = "bandwidth"      // throughput is capped
	SlowThenDead Kind = "slow_then_dead" // delayed, then cut after a while
)

// Fault is one fault and its parameters.
type Fault struct {
	Kind Kind `json:"kind"`
	// LatencyMs is the delay for latency, jitter and slow_then_dead.
	LatencyMs int `json:"latencyMs,omitempty"`
	// JitterMs is the random spread for jitter.
	JitterMs int `json:"jitterMs,omitempty"`
	// DropPercent is the share of connections reset, 1-100, for drop.
	DropPercent int `json:"dropPercent,omitempty"`
	// RateKBps caps throughput for bandwidth.
	RateKBps int `json:"rateKBps,omitempty"`
	// DeadAfterMs is when slow_then_dead stops answering altogether.
	DeadAfterMs int `json:"deadAfterMs,omitempty"`
}

// Limits keep a fault from wedging the lab or the user's patience.
const (
	maxLatencyMs = 120000
	maxRateKBps  = 1 << 20
)

// Validate reports why a fault cannot be injected.
func (f Fault) Validate() error {
	switch f.Kind {
	case Cut:
	case Latency:
		if f.LatencyMs < 1 || f.LatencyMs > maxLatencyMs {
			return fmt.Errorf("latency must be between 1 and %d ms", maxLatencyMs)
		}
	case Jitter:
		if f.LatencyMs < 1 || f.LatencyMs > maxLatencyMs || f.JitterMs < 1 || f.JitterMs > f.LatencyMs {
			return fmt.Errorf("jitter needs a base latency of 1-%d ms and a spread of at least 1 ms and at most the base", maxLatencyMs)
		}
	case Drop:
		if f.DropPercent < 1 || f.DropPercent > 100 {
			return errors.New("drop needs a percentage between 1 and 100")
		}
	case Bandwidth:
		if f.RateKBps < 1 || f.RateKBps > maxRateKBps {
			return errors.New("bandwidth needs a rate of at least 1 KB/s")
		}
	case SlowThenDead:
		if f.LatencyMs < 1 || f.LatencyMs > maxLatencyMs || f.DeadAfterMs < 1 || f.DeadAfterMs > maxLatencyMs {
			return fmt.Errorf("slow-then-dead needs a latency and a time to die, each 1-%d ms", maxLatencyMs)
		}
	default:
		return fmt.Errorf("unknown fault %q", f.Kind)
	}
	return nil
}

// Describe is the fault in plain words, for the evidence.
func (f Fault) Describe() string {
	switch f.Kind {
	case Cut:
		return "the connection to the local AWS refused"
	case Latency:
		return fmt.Sprintf("every response from the local AWS delayed by %d ms", f.LatencyMs)
	case Jitter:
		return fmt.Sprintf("every response from the local AWS delayed by %d ms, give or take %d ms", f.LatencyMs, f.JitterMs)
	case Drop:
		return fmt.Sprintf("%d%% of connections to the local AWS reset", f.DropPercent)
	case Bandwidth:
		return fmt.Sprintf("throughput to the local AWS capped at %d KB/s", f.RateKBps)
	case SlowThenDead:
		return fmt.Sprintf("responses delayed by %d ms, then the connection cut after %d ms", f.LatencyMs, f.DeadAfterMs)
	}
	return string(f.Kind)
}

// Unsupported lists faults that look like they belong here and do not, with the reason.
var Unsupported = []struct{ ID, Name, Reason string }{
	{"az_loss", "Availability zone loss", "Not reproducible locally: one machine has no zones. Use the sandbox."},
	{"region_loss", "Region loss", "Not reproducible locally: one machine has no regions. Use the sandbox."},
}

// Runner runs one external command (docker), as the other P3 packages do.
type Runner interface {
	Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error
}

// Injector drives the Toxiproxy container.
type Injector struct {
	Runner    Runner
	Container string // the Toxiproxy container's name
	DockerBin string // default "docker"
	Env       []string
}

func (i *Injector) cli(ctx context.Context, args ...string) (string, error) {
	bin := i.DockerBin
	if bin == "" {
		bin = "docker"
	}
	var out bytes.Buffer
	full := append([]string{"exec", i.Container, "/toxiproxy-cli"}, args...)
	err := i.Runner.Run(ctx, "", i.Env, &out, bin, full...)
	return strings.TrimSpace(out.String()), err
}

const toxicName = "preflight_fault"

// Apply injects f and returns a function that removes it again. Removal is idempotent and uses a
// context that survives cancellation, so a fault is never left behind by an abandoned test.
func (i *Injector) Apply(ctx context.Context, f Fault) (remove func(), err error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	var (
		mu       sync.Mutex
		timer    *time.Timer
		removed  bool
		disabled bool
	)
	remove = func() {
		mu.Lock()
		if removed {
			mu.Unlock()
			return
		}
		removed = true
		if timer != nil {
			timer.Stop()
		}
		wasDisabled := disabled
		mu.Unlock()
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		_, _ = i.cli(bg, "toxic", "delete", "--toxicName", toxicName, ProxyName)
		if wasDisabled || f.Kind == Cut {
			// toggling twice would disable again: only enable if it is disabled now. `inspect` says nothing at all of a proxy
			// without toxics when no terminal reads it (Toxiproxy 2.9.0), and there is only this one proxy to list.
			if out, _ := i.cli(bg, "list"); strings.Contains(out, "disabled") {
				_, _ = i.cli(bg, "toggle", ProxyName)
			}
		}
	}
	add := func(args ...string) error {
		_, err := i.cli(ctx, append([]string{"toxic", "add", "--toxicName", toxicName}, args...)...)
		return err
	}
	var aerr error
	switch f.Kind {
	case Cut:
		_, aerr = i.cli(ctx, "toggle", ProxyName)
		mu.Lock()
		disabled = true
		mu.Unlock()
	case Latency:
		aerr = add("--type", "latency", "--attribute", "latency="+strconv.Itoa(f.LatencyMs), ProxyName)
	case Jitter:
		aerr = add("--type", "latency", "--attribute", "latency="+strconv.Itoa(f.LatencyMs), "--attribute", "jitter="+strconv.Itoa(f.JitterMs), ProxyName)
	case Drop:
		aerr = add("--type", "reset_peer", "--attribute", "timeout=0", "--toxicity", strconv.FormatFloat(float64(f.DropPercent)/100, 'f', 2, 64), ProxyName)
	case Bandwidth:
		aerr = add("--type", "bandwidth", "--attribute", "rate="+strconv.Itoa(f.RateKBps), ProxyName)
	case SlowThenDead:
		aerr = add("--type", "latency", "--attribute", "latency="+strconv.Itoa(f.LatencyMs), ProxyName)
		if aerr == nil {
			timer = time.AfterFunc(time.Duration(f.DeadAfterMs)*time.Millisecond, func() {
				bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
				defer cancel()
				mu.Lock()
				defer mu.Unlock()
				if !removed {
					_, _ = i.cli(bg, "toggle", ProxyName)
					disabled = true
				}
			})
		}
	}
	if aerr != nil {
		remove()
		return nil, errors.New("the fault could not be injected: " + scrub(aerr.Error()))
	}
	return remove, nil
}

func scrub(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}

// ---- running a test ------------------------------------------------------------------------

// Request is the request sent to the app while the fault is in place.
type Request struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Body   string `json:"body,omitempty"`
	Port   int    `json:"port"`
}

// Prober sends the request inside the apps' network and gives up after maxWait.
type Prober interface {
	Do(ctx context.Context, container string, port int, method, path, body string, maxWait time.Duration) (status int, ms int64, err error)
}

// Observation is what one request did.
type Observation struct {
	Status   int    `json:"status"`             // 0 when there was no answer
	Ms       int64  `json:"ms"`                 // how long it took on this machine
	Error    string `json:"error,omitempty"`    // why there was no answer (a timeout, a refusal)
	TimedOut bool   `json:"timedOut,omitempty"` // the test's own wait ran out
}

// Outcome of judging a hypothesis.
type Outcome string

const (
	OutcomeConfirmed    Outcome = "confirmed"
	OutcomeNotConfirmed Outcome = "not_confirmed"
	OutcomeInconclusive Outcome = "inconclusive"
)

// Result is one fault test.
type Result struct {
	Fault    Fault       `json:"fault"`
	NodeID   string      `json:"nodeId"`
	Baseline Observation `json:"baseline"` // the same request with no fault
	During   Observation `json:"during"`
	After    Observation `json:"after"` // and once the fault was removed
	// Pattern is the hypothesis pattern judged, if any; Outcome and Evidence are always set.
	Pattern  string  `json:"pattern,omitempty"`
	Outcome  Outcome `json:"outcome"`
	Evidence string  `json:"evidence"`
	// Label is shown with every figure: these are what this machine did.
	Label      string          `json:"label"`
	StartedAt  time.Time       `json:"startedAt"`
	Provenance core.Provenance `json:"provenance"`
}

// MeasuredLabel is the wording a UI shows with every timing.
const MeasuredLabel = "measured on your machine"

// Test runs the request without a fault, with it, and after it, and judges pattern if given.
func Test(ctx context.Context, inj *Injector, pr Prober, appContainer, nodeID string, req Request, f Fault, pattern string) (Result, error) {
	if err := f.Validate(); err != nil {
		return Result{}, err
	}
	res := Result{Fault: f, NodeID: nodeID, Pattern: pattern, Label: MeasuredLabel, StartedAt: time.Now().UTC(),
		Provenance: core.NewFunctionalObservation("validate/faultinject", core.Rung1TopologyReplica)}
	observe := func(maxWait time.Duration) Observation {
		st, ms, err := pr.Do(ctx, appContainer, req.Port, req.Method, req.Path, req.Body, maxWait)
		o := Observation{Status: st, Ms: ms}
		if err != nil {
			o.Error = err.Error()
			o.TimedOut = strings.Contains(err.Error(), "timed out") || strings.Contains(err.Error(), "(28)")
		}
		return o
	}
	res.Baseline = observe(20 * time.Second)

	// A longer wait than the fault itself, so the test can tell "waited the whole delay" from "gave up".
	wait := 30 * time.Second
	switch f.Kind {
	case Latency, Jitter, SlowThenDead:
		wait = time.Duration(f.LatencyMs)*time.Millisecond*4 + 15*time.Second
	}
	if wait > 5*time.Minute {
		wait = 5 * time.Minute
	}
	remove, err := inj.Apply(ctx, f)
	if err != nil {
		return Result{}, err
	}
	res.During = observe(wait)
	remove()
	res.After = observe(20 * time.Second)

	res.Outcome, res.Evidence = Judge(pattern, f, res.Baseline, res.During, res.After)
	return res, nil
}

// Judge decides what a fault test says about a hypothesis. It is a pure function of what was
// observed. Where no rule follows from the observation, the outcome is inconclusive and the
// evidence says what was seen; it never guesses.
func Judge(pattern string, f Fault, baseline, during, after Observation) (Outcome, string) {
	saw := fmt.Sprintf("Injected: %s. Without the fault the request %s. With it, the request %s. After it was removed, the request %s (%s).",
		f.Describe(), describe(baseline), describe(during), describe(after), MeasuredLabel)
	if pattern == "" {
		return OutcomeInconclusive, saw + " No hypothesis was being tested."
	}
	if baseline.Error != "" || baseline.Status < 200 || baseline.Status >= 400 {
		return OutcomeInconclusive, saw + " The request did not work even without the fault, so the fault cannot be blamed for what happened."
	}
	switch {
	case pattern == "no_timeout" && (f.Kind == Latency || f.Kind == Jitter):
		injected := int64(f.LatencyMs)
		if f.Kind == Jitter {
			injected = int64(f.LatencyMs - f.JitterMs) // the least delay a response can have
		}
		if during.TimedOut || during.Ms*10 >= injected*9 {
			return OutcomeConfirmed, saw + fmt.Sprintf(" The app waited at least as long as the delay (%d ms against %d ms injected), so nothing cut the wait short.", during.Ms, injected)
		}
		return OutcomeNotConfirmed, saw + fmt.Sprintf(" The app stopped waiting after %d ms although the dependency was delayed by at least %d ms, so something limits how long it waits.", during.Ms, injected)
	}
	return OutcomeInconclusive, saw + " There is no rule yet for deciding this hypothesis from this fault; the observation is kept as evidence."
}

func describe(o Observation) string {
	switch {
	case o.TimedOut:
		return fmt.Sprintf("had not answered when the test stopped waiting (%d ms)", o.Ms)
	case o.Error != "":
		return fmt.Sprintf("got no answer after %d ms (%s)", o.Ms, o.Error)
	default:
		return fmt.Sprintf("was answered with %d after %d ms", o.Status, o.Ms)
	}
}
