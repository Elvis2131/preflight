package loadtest

import (
	"encoding/json"
	"math"
	"sort"
	"sync"
	"time"
)

// Sample is one second of the run, as the live chart draws it.
type Sample struct {
	T        int     `json:"t"`        // seconds since the run started
	Requests int     `json:"requests"` // completed in this second
	Errors   int     `json:"errors"`   // of those, failed or answered with an error status
	AvgMs    float64 `json:"avgMs"`
	P95Ms    float64 `json:"p95Ms"`
	VUs      int     `json:"vus"` // simultaneous users at the end of the second
	// App and generator resources, sampled about every two seconds (carried forward in between).
	AppCPUPercent  float64 `json:"appCpuPercent"`
	AppMemMiB      float64 `json:"appMemMiB"`
	GenCPUPercent  float64 `json:"genCpuPercent"`
	AppConnections int     `json:"appConnections"` // established connections from the app to the local AWS
}

const maxDurationsPerSecond = 4000

type bucket struct {
	requests, errors int
	sum              float64
	durations        []float64
	vus              int
}

// Aggregator turns k6's JSON point stream into per-second samples. It is safe for one writer and
// concurrent readers.
type Aggregator struct {
	mu      sync.Mutex
	start   time.Time
	buckets map[int]*bucket
	dropped int
	total   int
	failed  int
	all     histogram
	vusMax  int
	res     map[int]resourceSample
	connMax int
}

type resourceSample struct {
	appCPU, appMem, genCPU float64
	conns                  int
}

// NewAggregator starts the clock at start (the moment the generator was started).
func NewAggregator(start time.Time) *Aggregator {
	return &Aggregator{start: start, buckets: map[int]*bucket{}, res: map[int]resourceSample{}}
}

type point struct {
	Metric string `json:"metric"`
	Type   string `json:"type"`
	Data   struct {
		Time  time.Time `json:"time"`
		Value float64   `json:"value"`
	} `json:"data"`
}

// AddLine consumes one line of k6 JSON output. Lines that are not points are ignored.
func (a *Aggregator) AddLine(line []byte) {
	if len(line) < 10 || line[0] != '{' {
		return
	}
	var p point
	if json.Unmarshal(line, &p) != nil || p.Type != "Point" {
		return
	}
	sec := int(p.Data.Time.Sub(a.start).Seconds())
	if sec < 0 {
		sec = 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	b := a.buckets[sec]
	if b == nil {
		b = &bucket{}
		a.buckets[sec] = b
	}
	switch p.Metric {
	case "http_reqs":
		b.requests++
		a.total++
	case "http_req_failed":
		if p.Data.Value > 0 {
			b.errors++
			a.failed++
		}
	case "http_req_duration":
		b.sum += p.Data.Value
		if len(b.durations) < maxDurationsPerSecond {
			b.durations = append(b.durations, p.Data.Value)
		}
		a.all.add(p.Data.Value)
	case "vus":
		b.vus = int(p.Data.Value)
		if b.vus > a.vusMax {
			a.vusMax = b.vus
		}
	case "dropped_iterations":
		a.dropped += int(p.Data.Value)
	}
}

// AddResources records what the containers were using at second sec.
func (a *Aggregator) AddResources(sec int, appCPU, appMemMiB, genCPU float64, conns int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.res[sec] = resourceSample{appCPU, appMemMiB, genCPU, conns}
	if conns > a.connMax {
		a.connMax = conns
	}
}

// AddConnections records the app's established connections to the local AWS at second sec, keeping
// the largest seen in that second (connections come and go faster than resources are sampled).
func (a *Aggregator) AddConnections(sec, conns int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.res[sec]
	if conns > r.conns {
		r.conns = conns
	}
	a.res[sec] = r
	if conns > a.connMax {
		a.connMax = conns
	}
}

// Samples returns the per-second series so far, in time order.
func (a *Aggregator) Samples() []Sample {
	a.mu.Lock()
	defer a.mu.Unlock()
	secs := make([]int, 0, len(a.buckets)+len(a.res))
	seen := map[int]bool{}
	for s := range a.buckets {
		secs = append(secs, s)
		seen[s] = true
	}
	for s := range a.res {
		if !seen[s] {
			secs = append(secs, s)
		}
	}
	sort.Ints(secs)
	out := make([]Sample, 0, len(secs))
	var last resourceSample
	lastVUs := 0
	for _, s := range secs {
		smp := Sample{T: s}
		if b := a.buckets[s]; b != nil {
			smp.Requests, smp.Errors = b.requests, b.errors
			if len(b.durations) > 0 {
				smp.AvgMs = round(b.sum / float64(len(b.durations)))
				d := append([]float64(nil), b.durations...)
				sort.Float64s(d)
				smp.P95Ms = round(d[int(math.Ceil(0.95*float64(len(d))))-1])
			}
			if b.vus > 0 {
				lastVUs = b.vus
			}
		}
		smp.VUs = lastVUs
		if r, ok := a.res[s]; ok {
			last = r
		}
		smp.AppCPUPercent, smp.AppMemMiB, smp.GenCPUPercent, smp.AppConnections = last.appCPU, last.appMem, last.genCPU, last.conns
		out = append(out, smp)
	}
	return out
}

// Totals is the run so far in whole.
type Totals struct {
	Requests       int     `json:"requests"`
	Errors         int     `json:"errors"`
	ErrorRate      float64 `json:"errorRate"`
	MedianMs       float64 `json:"medianMs"`
	P95Ms          float64 `json:"p95Ms"`
	PeakVUs        int     `json:"peakVus"`
	DroppedIters   int     `json:"droppedIterations"`
	PeakConns      int     `json:"peakConnections"`
	PeakAppCPU     float64 `json:"peakAppCpuPercent"`
	PeakAppMemMiB  float64 `json:"peakAppMemMiB"`
	StartAppMemMiB float64 `json:"startAppMemMiB"`
	EndAppMemMiB   float64 `json:"endAppMemMiB"`
}

// Totals summarises the run so far.
func (a *Aggregator) Totals() Totals {
	a.mu.Lock()
	defer a.mu.Unlock()
	t := Totals{Requests: a.total, Errors: a.failed, PeakVUs: a.vusMax, DroppedIters: a.dropped, PeakConns: a.connMax,
		MedianMs: round(a.all.quantile(0.5)), P95Ms: round(a.all.quantile(0.95))}
	if a.total > 0 {
		t.ErrorRate = round(float64(a.failed) / float64(a.total))
	}
	secs := make([]int, 0, len(a.res))
	for s := range a.res {
		secs = append(secs, s)
	}
	sort.Ints(secs)
	for i, s := range secs {
		r := a.res[s]
		if r.appCPU > t.PeakAppCPU {
			t.PeakAppCPU = r.appCPU
		}
		if r.appMem > t.PeakAppMemMiB {
			t.PeakAppMemMiB = r.appMem
		}
		if i == 0 {
			t.StartAppMemMiB = r.appMem
		}
		t.EndAppMemMiB = r.appMem
	}
	return t
}

// GeneratorCPU returns the average and peak of the generator container's CPU use.
func (a *Aggregator) GeneratorCPU() (avg, peak float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, r := range a.res {
		avg += r.genCPU
		if r.genCPU > peak {
			peak = r.genCPU
		}
		n++
	}
	if n > 0 {
		avg /= float64(n)
	}
	return avg, peak
}

func round(f float64) float64 { return math.Round(f*100) / 100 }

// histogram is a fixed set of log-spaced buckets, accurate to a few percent, so a long soak does
// not keep every latency.
type histogram struct {
	counts [400]int
	n      int
}

func bucketOf(v float64) int {
	if v <= 0.01 {
		return 0
	}
	i := int(math.Log(v/0.01)/math.Log(1.05)) + 1
	if i >= 400 {
		return 399
	}
	return i
}

func (h *histogram) add(v float64) { h.counts[bucketOf(v)]++; h.n++ }

func (h *histogram) quantile(q float64) float64 {
	if h.n == 0 {
		return 0
	}
	target := int(math.Ceil(q * float64(h.n)))
	seen := 0
	for i, c := range h.counts {
		seen += c
		if seen >= target {
			if i == 0 {
				return 0.01
			}
			return 0.01 * math.Pow(1.05, float64(i)-0.5)
		}
	}
	return 0
}
