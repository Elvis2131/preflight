package loadtest

import (
	"fmt"
	"strings"
)

// Thresholds of the generator self-check. They are conventions, stated here and in every result
// that uses them, not facts about k6.
const (
	// A generator using this much of the one core it is given may be what limits the numbers.
	GeneratorCPULimitPercent = 80.0
	// Below this median, the time a request takes is mostly the cost of making and timing it.
	MinTrustworthyMedianMs = 3.0
	// A test that ended with this share of its target concurrency never really applied the load.
	MinLoadReachedFraction = 0.9
)

// GeneratorCheck is the recorded answer to "is the load generator distorting this run?".
type GeneratorCheck struct {
	// ClaimTiming is false when latency and throughput figures must not be quoted from this run.
	ClaimTiming bool     `json:"claimTiming"`
	Reasons     []string `json:"reasons"`
	AvgCPU      float64  `json:"generatorAvgCpuPercent"`
	PeakCPU     float64  `json:"generatorPeakCpuPercent"`
	MedianMs    float64  `json:"medianMs"`
	Dropped     int      `json:"droppedIterations"`
}

// SelfCheck decides whether the run's timing can be quoted. The default is "no claim": a run has to
// pass every check to earn one.
func SelfCheck(t Totals, genAvgCPU, genPeakCPU float64, sampled bool) GeneratorCheck {
	c := GeneratorCheck{ClaimTiming: true, Reasons: []string{}, AvgCPU: genAvgCPU, PeakCPU: genPeakCPU, MedianMs: t.MedianMs, Dropped: t.DroppedIters}
	no := func(why string) { c.ClaimTiming = false; c.Reasons = append(c.Reasons, why) }
	if t.Requests == 0 {
		no("no request completed, so there is nothing to measure.")
		return c
	}
	if !sampled {
		no("the generator's own CPU use could not be sampled, so its influence cannot be ruled out.")
	} else if genAvgCPU >= GeneratorCPULimitPercent {
		no(fmt.Sprintf("the load generator used %.0f%% of its CPU on average (limit %.0f%%), so it may be what limits the numbers.", genAvgCPU, GeneratorCPULimitPercent))
	}
	if t.DroppedIters > 0 {
		no(fmt.Sprintf("the generator could not start %d planned iterations.", t.DroppedIters))
	}
	if t.MedianMs < MinTrustworthyMedianMs {
		no(fmt.Sprintf("the median response (%.1f ms) is below %.0f ms, where the cost of sending and timing the request is most of what is measured.", t.MedianMs, MinTrustworthyMedianMs))
	}
	return c
}

// Outcome of judging a hypothesis.
type Outcome string

const (
	Confirmed    Outcome = "confirmed"
	NotConfirmed Outcome = "not_confirmed"
	Inconclusive Outcome = "inconclusive"
)

// Verdict is the outcome plus the evidence that led to it.
type Verdict struct {
	Outcome  Outcome `json:"outcome"`
	Evidence string  `json:"evidence"`
}

// Judge decides what a load test says about a hypothesis. A pure function of what was observed.
// Only oversized_pool has a rule so far, and it needs the database's connection limit as a STATED
// input: the test cannot know what limit the real database has.
func Judge(pattern string, plan Plan, t Totals, declaredConnLimit int) Verdict {
	saw := fmt.Sprintf("Load: %s to %d simultaneous users over %d s. The app opened at most %d connections to the local AWS; %d requests, %.1f%% errors (measured on your machine).",
		plan.Shape, plan.Concurrency, plan.Seconds, t.PeakConns, t.Requests, t.ErrorRate*100)
	if pattern == "" {
		return Verdict{Inconclusive, saw + " No hypothesis was being tested."}
	}
	if pattern != "oversized_pool" {
		return Verdict{Inconclusive, saw + " There is no rule yet for deciding this hypothesis from a load test; the observation is kept as evidence."}
	}
	if declaredConnLimit < 1 {
		return Verdict{Inconclusive, saw + " Say how many connections the database allows (it is not known locally) to judge a pool."}
	}
	if t.PeakVUs < int(float64(plan.Concurrency)*MinLoadReachedFraction) {
		return Verdict{Inconclusive, saw + fmt.Sprintf(" The test only reached %d of %d simultaneous users, so it did not apply the load it was asked to.", t.PeakVUs, plan.Concurrency)}
	}
	if t.PeakConns > declaredConnLimit {
		return Verdict{Confirmed, saw + fmt.Sprintf(" You said the database allows %d connections; the app opened %d, so its pool can outgrow that limit.", declaredConnLimit, t.PeakConns)}
	}
	return Verdict{NotConfirmed, saw + fmt.Sprintf(" You said the database allows %d connections; with %d simultaneous users the app stayed within it (%d).", declaredConnLimit, t.PeakVUs, t.PeakConns)}
}

// Costs are per-request figures measured in the run, offered as inputs to the declared-input
// models only if the user accepts them.
type Costs struct {
	Available    bool    `json:"available"`
	CPUMsPerReq  float64 `json:"cpuMsPerRequest"`
	PeakMemMiB   float64 `json:"peakMemMiB"`
	ConnsPerUser float64 `json:"connectionsPerUser"`
	Tag          string  `json:"tag"`
	Why          string  `json:"why"`
}

// CostsTag is how an accepted figure is labelled wherever it is used.
const CostsTag = "measured locally"

// MeasuredCosts derives per-request costs. They are only offered when the run's timing can be
// claimed: a cost taken from a distorted run would be a number with a false pedigree.
func MeasuredCosts(t Totals, plan Plan, check GeneratorCheck, avgAppCPUPercent float64) Costs {
	c := Costs{Tag: CostsTag}
	switch {
	case !check.ClaimTiming:
		c.Why = "Not offered: " + strings.Join(check.Reasons, " ")
		return c
	case t.Requests == 0 || plan.Seconds <= 0:
		c.Why = "Not offered: no requests completed."
		return c
	}
	// CPU percent is of one core: percent/100 core-seconds per second, over the whole run.
	cpuSeconds := avgAppCPUPercent / 100 * float64(plan.Seconds)
	c.CPUMsPerReq = round(cpuSeconds * 1000 / float64(t.Requests))
	c.PeakMemMiB = t.PeakAppMemMiB
	if t.PeakVUs > 0 {
		c.ConnsPerUser = round(float64(t.PeakConns) / float64(t.PeakVUs))
	}
	c.Available = true
	c.Why = "Measured on this machine for this app; offered as an input only if you accept it."
	return c
}
