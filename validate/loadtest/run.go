package loadtest

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"preflight/core"
)

// K6Image is the load generator, pinned by tag.
const K6Image = "grafana/k6:2.3.0"

// Runner runs one external command, streaming its combined output to out.
type Runner interface {
	Run(ctx context.Context, dir string, env []string, out io.Writer, name string, args ...string) error
}

// Status of a run.
type Status string

const (
	Running   Status = "running"
	Done      Status = "done"
	Failed    Status = "failed"
	Cancelled Status = "cancelled"
)

// Result is a finished (or running) load test.
type Result struct {
	RunID     string         `json:"runId"`
	NodeID    string         `json:"nodeId"`
	Status    Status         `json:"status"`
	Error     string         `json:"error,omitempty"`
	Plan      Plan           `json:"plan"`
	Samples   []Sample       `json:"samples"`
	Totals    Totals         `json:"totals"`
	Check     GeneratorCheck `json:"generatorCheck"`
	Costs     Costs          `json:"costs"`
	Pattern   string         `json:"pattern,omitempty"`
	Verdict   *Verdict       `json:"verdict,omitempty"`
	Label     string         `json:"label"`
	StartedAt time.Time      `json:"startedAt"`
	// Provenance is functional, rung 1 (I5): what a local run saw, never a performance claim.
	Provenance core.Provenance `json:"provenance"`
}

// MeasuredLabel is the wording a UI shows next to every figure.
const MeasuredLabel = "measured on your machine"

// Deps are the pieces a run needs from the running environment.
type Deps struct {
	Runner    Runner
	Network   string
	RunID     string // the environment's run id, for labels
	App       string // the app container under test
	DockerBin string // default "docker"
	// Image is the k6 image to run; empty means K6Image. It was chosen in Settings and is checked
	// again here (ValidImage) before anything is started.
	Image string
	Env   []string
	// AWSPort is the port at which the app finds the local AWS, for counting its connections; 0 means 4566.
	AWSPort int
	// Poll is how often resources are sampled; 0 means 2 s.
	Poll time.Duration
}

var (
	tcpRow   = regexp.MustCompile(`(?m)^\s*\d+:\s+\S+:\S+\s+\S+:([0-9A-Fa-f]{4})\s+([0-9A-Fa-f]{2})\s`)
	memUsage = regexp.MustCompile(`^([0-9.]+)\s*([KMG]i?B)`)
)

// CountConnections counts established connections to the local AWS's port in a /proc/net/tcp dump.
func CountConnections(procNetTCP string, port int) int {
	want := strings.ToUpper(fmt.Sprintf("%04X", port))
	n := 0
	for _, m := range tcpRow.FindAllStringSubmatch(procNetTCP, -1) {
		if strings.ToUpper(m[1]) == want && m[2] == "01" {
			n++
		}
	}
	return n
}

type statsRow struct {
	Name     string `json:"Name"`
	CPUPerc  string `json:"CPUPerc"`
	MemUsage string `json:"MemUsage"`
}

func parsePercent(s string) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(s), "%"), 64)
	return f
}

func parseMiB(s string) float64 {
	m := memUsage.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0
	}
	v, _ := strconv.ParseFloat(m[1], 64)
	switch strings.ToUpper(m[2][:1]) {
	case "K":
		return v / 1024
	case "G":
		return v * 1024
	}
	return v
}

// lineWriter feeds each complete line to f.
type lineWriter struct {
	buf []byte
	f   func([]byte)
}

func (w *lineWriter) flush() {
	if len(w.buf) > 0 {
		w.f(w.buf)
		w.buf = nil
	}
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.f(w.buf[:i])
		w.buf = w.buf[i+1:]
	}
	if len(w.buf) > 1<<20 {
		w.buf = nil // a line that long is not a k6 point
	}
	return len(p), nil
}

// Live is a run in progress that can be read while it works.
type Live struct {
	mu     sync.Mutex
	res    Result
	agg    *Aggregator
	cancel context.CancelFunc
}

// Snapshot returns the run as it stands.
func (l *Live) Snapshot() Result {
	l.mu.Lock()
	r := l.res
	l.mu.Unlock()
	r.Samples = l.agg.Samples()
	r.Totals = l.agg.Totals()
	return r
}

// Cancel stops the run.
func (l *Live) Cancel() {
	l.mu.Lock()
	c := l.cancel
	l.mu.Unlock()
	if c != nil {
		c()
	}
}

// Start begins a load test in the background and returns at once. It never returns an error after
// that point: a failure is a Failed result.
func Start(parent context.Context, d Deps, runID, nodeID string, plan Plan, app string, appPort int, pattern string, declaredConnLimit int) (*Live, error) {
	if err := plan.Validate(); err != nil {
		return nil, err
	}
	if d.Poll == 0 {
		d.Poll = 2 * time.Second
	}
	if d.DockerBin == "" {
		d.DockerBin = "docker"
	}
	d.App = app
	if d.Image != "" {
		if why := ValidImage(d.Image); why != "" {
			return nil, errors.New("k6 image: " + why)
		}
	}
	now := time.Now().UTC()
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	l := &Live{agg: NewAggregator(now), cancel: cancel}
	l.res = Result{RunID: runID, NodeID: nodeID, Status: Running, Plan: plan, Pattern: pattern, Label: MeasuredLabel, StartedAt: now,
		Check: GeneratorCheck{Reasons: []string{}}, Samples: []Sample{}, Provenance: core.NewFunctionalObservation("validate/loadtest", core.Rung1TopologyReplica)}
	go l.run(ctx, d, runID, plan, appPort, pattern, declaredConnLimit)
	return l, nil
}

func (l *Live) run(ctx context.Context, d Deps, runID string, plan Plan, appPort int, pattern string, declaredConnLimit int) {
	gen := "preflight-k6-" + sanitize(d.RunID) + "-" + sanitize(runID)
	finish := func(st Status, errMsg string) {
		bg, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = d.Runner.Run(bg, "", d.Env, io.Discard, d.DockerBin, "rm", "-f", gen)
		totals := l.agg.Totals()
		avg, peak := l.agg.GeneratorCPU()
		check := SelfCheck(totals, avg, peak, avg > 0)
		appAvg := 0.0
		if ss := l.agg.Samples(); len(ss) > 0 {
			n := 0
			for _, s := range ss {
				if s.AppCPUPercent > 0 {
					appAvg += s.AppCPUPercent
					n++
				}
			}
			if n > 0 {
				appAvg /= float64(n)
			}
		}
		// All at once: who asks stops at the first answer that is not "running", so that one has to have the result.
		l.mu.Lock()
		l.res.Status, l.res.Error = st, errMsg
		l.res.Check = check
		l.res.Costs = MeasuredCosts(totals, plan, check, appAvg)
		if st == Done && pattern != "" || (st == Done && pattern == "") {
			v := Judge(pattern, plan, totals, declaredConnLimit)
			l.res.Verdict = &v
		}
		l.mu.Unlock()
	}

	image := d.Image
	if image == "" {
		image = K6Image
	}
	url := "http://" + d.App + ":" + strconv.Itoa(appPort) + plan.Request.Path
	script := base64.StdEncoding.EncodeToString([]byte(Script(plan, url)))
	args := []string{"run", "--rm", "--name", gen, "--network", d.Network, "--cpus", "1", "--label", "preflight.run=" + d.RunID,
		"--security-opt", "no-new-privileges", "-e", "PF_SCRIPT=" + script, "--entrypoint", "sh", image, "-c",
		`echo "$PF_SCRIPT" | base64 -d > /tmp/s.js && exec k6 run --quiet --no-usage-report --out json=/dev/stdout /tmp/s.js`}

	runCtx, stop := context.WithTimeout(ctx, time.Duration(plan.Seconds)*time.Second+3*time.Minute)
	defer stop()
	sampleCtx, stopSampling := context.WithCancel(runCtx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); l.sampleResources(sampleCtx, d, gen, appPort) }()

	var k6Err bytes.Buffer
	lw := &lineWriter{f: func(b []byte) {
		if len(b) > 0 && b[0] == '{' {
			l.agg.AddLine(b)
		} else if k6Err.Len() < 2000 {
			k6Err.Write(b)
			k6Err.WriteByte('\n')
		}
	}}
	err := d.Runner.Run(runCtx, "", d.Env, lw, d.DockerBin, args...)
	lw.flush()
	stopSampling()
	wg.Wait()
	switch {
	case ctx.Err() != nil:
		finish(Cancelled, "")
	case err != nil && l.agg.Totals().Requests == 0:
		msg := strings.TrimSpace(k6Err.String())
		if msg == "" {
			msg = "the load generator did not start"
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		finish(Failed, msg)
	default:
		finish(Done, "")
	}
}

func sanitize(s string) string {
	return strings.Trim(regexp.MustCompile(`[^a-z0-9_.-]+`).ReplaceAllString(strings.ToLower(s), "-"), "-._")
}

// sampleResources reads the app's and the generator's CPU and memory (about every Poll), and the
// app's connections to the local AWS (several times a second, since they come and go), until ctx ends.
func (l *Live) sampleResources(ctx context.Context, d Deps, gen string, _ int) {
	started := l.res.StartedAt
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(d.Poll / 8)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			var tcp bytes.Buffer
			_ = d.Runner.Run(ctx, "", d.Env, &tcp, d.DockerBin, "exec", d.App, "sh", "-c", "cat /proc/net/tcp /proc/net/tcp6 2>/dev/null")
			l.agg.AddConnections(int(time.Since(started).Seconds()), CountConnections(tcp.String(), cmp.Or(d.AWSPort, 4566)))
		}
	}()
	t := time.NewTicker(d.Poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case <-t.C:
		}
		var out bytes.Buffer
		_ = d.Runner.Run(ctx, "", d.Env, &out, d.DockerBin, "stats", "--no-stream", "--format", "{{json .}}", d.App, gen)
		var appCPU, appMem, genCPU float64
		sc := bufio.NewScanner(&out)
		for sc.Scan() {
			var r statsRow
			if json.Unmarshal(sc.Bytes(), &r) != nil {
				continue
			}
			switch r.Name {
			case d.App:
				appCPU, appMem = parsePercent(r.CPUPerc), parseMiB(r.MemUsage)
			case gen:
				genCPU = parsePercent(r.CPUPerc)
			}
		}
		l.agg.AddResources(int(time.Since(started).Seconds()), appCPU, appMem, genCPU, 0)
	}
}

var errNoRun = errors.New("loadtest: no such run")

// Registry holds a session's load tests.
type Registry struct {
	mu   sync.Mutex
	runs map[string]*Live
	n    int
}

// Begin starts a run and files it under a new id. Only one run is active at a time.
func (r *Registry) Begin(ctx context.Context, d Deps, nodeID string, plan Plan, app string, appPort int, pattern string, declaredConnLimit int) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.runs == nil {
		r.runs = map[string]*Live{}
	}
	for _, l := range r.runs {
		if l.Snapshot().Status == Running {
			return "", errors.New("another load test is running; wait for it to finish or cancel it")
		}
	}
	r.n++
	id := "lt" + strconv.Itoa(r.n)
	l, err := Start(ctx, d, id, nodeID, plan, app, appPort, pattern, declaredConnLimit)
	if err != nil {
		return "", err
	}
	r.runs[id] = l
	return id, nil
}

// Get returns a run's current state.
func (r *Registry) Get(id string) (Result, error) {
	r.mu.Lock()
	l := r.runs[id]
	r.mu.Unlock()
	if l == nil {
		return Result{}, errNoRun
	}
	return l.Snapshot(), nil
}

// Cancel stops a run.
func (r *Registry) Cancel(id string) error {
	r.mu.Lock()
	l := r.runs[id]
	r.mu.Unlock()
	if l == nil {
		return errNoRun
	}
	l.Cancel()
	return nil
}

// CancelAll stops every run (used when the environment goes away).
func (r *Registry) CancelAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range r.runs {
		l.Cancel()
	}
}

var imageRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*(:[0-9]{1,5})?(/[a-z0-9][a-z0-9._-]*)*(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?(@sha256:[a-f0-9]{64})?$`)

// ValidImage reports why an image reference cannot be run, or "". It is the same rule Settings
// applies (server.ValidK6Image); a test in validate/pipeline keeps the two equal. A tag or a digest is
// required: a floating latest would make a load test depend on the day it ran.
func ValidImage(img string) string {
	if img == "" || len(img) > 300 || strings.HasPrefix(img, "-") || strings.ContainsAny(img, " \t\r\n\\'\"`$;&|<>()") || strings.Contains(img, "..") || !imageRe.MatchString(img) {
		return "not an image reference"
	}
	last := img[strings.LastIndex(img, "/")+1:]
	if (!strings.Contains(last, ":") && !strings.Contains(img, "@sha256:")) || strings.HasSuffix(last, ":latest") {
		return "needs a fixed tag or a digest"
	}
	return ""
}
