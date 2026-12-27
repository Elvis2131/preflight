// Package pipeline holds the stages that run after the infrastructure is applied (PC-173): build
// each linked app, connect it to the infrastructure, start it. It is the glue between
// validate/appbuild, validate/apprun and generate.PlanWiring, and it speaks the local lab's event
// stream (validate/locallab) so the progress timeline can be projected from one place.
//
// It runs in P3. A stage that fails fails the whole build: the previous environment keeps
// running (locallab.Manager), and the failure is pinned to the app's box with its log.
package pipeline

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"preflight/core"
	"preflight/generate"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
	"preflight/validate/appbuild"
	"preflight/validate/apprun"
	"preflight/validate/journeyrun"
	"preflight/validate/locallab"
	"preflight/validate/traffic"
)

// AppsStage builds and runs the apps linked in Doc against the environment just applied.
type AppsStage struct {
	Doc    core.CanvasDocument
	Bundle generate.Bundle
	Region string

	// BuildRunner and RunRunner replace docker and git execution in tests; nil means the real ones.
	BuildRunner appbuild.Runner
	RunRunner   apprun.Runner
	// Getenv reads a private-repo token by variable name; nil means os.Getenv.
	Getenv func(string) string
	// HostOS is runtime.GOOS of this computer in tests; "" means the real one.
	HostOS string
	// Coverage says how much of a resource type the local lab can exercise (PC-178). Nil means
	// the AWS registry's recorded values.
	Coverage func(resourceType string) providers.LocalCoverage
	// OnLive is told what is running once the apps stage has finished, for journeys (PC-172). It is
	// called with every build that completes, including one with no apps.
	OnLive func(*LiveEnv)

	early    *earlyBuild   // set by Prepare
	patience time.Duration // how long to ask about one image, in tests; 0 means askLimit
	// What the watch is told, in tests.
	onCall    func(traffic.Call)
	onRunning func(traffic.Running)
}

// earlyBuild is the build of the apps when it began before Run. Its events wait for Run.
type earlyBuild struct {
	done    chan struct{}
	results []appbuild.Result
	// asked is closed when the server has answered whether it runs the linked functions (functions.go).
	asked   chan struct{}
	answers map[string]answer
	// tried is closed when it is known whether the calls of the apps can be seen (recording.go).
	tried     chan struct{}
	seen      *recording
	stopTrial context.CancelFunc // for a build that has failed already

	mu   sync.Mutex
	to   func(appbuild.Event)
	kept []appbuild.Event
}

func (b *earlyBuild) emit(e appbuild.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.to == nil {
		b.kept = append(b.kept, e)
		return
	}
	b.to(e)
}

// follow hands over what was said so far, and from then on everything as it is said.
func (b *earlyBuild) follow(to func(appbuild.Event)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range b.kept {
		to(e)
	}
	b.kept, b.to = nil, to
}

var _ locallab.Preparer = (*AppsStage)(nil)

// Prepare implements locallab.Preparer: an app's image needs nothing of the infrastructure, and neither does the question whether a
// server of the person's own can run it as a function. A server that cannot takes 15 seconds to say so. Whether a container reaches the
// recorder is tried at the same time.
func (a *AppsStage) Prepare(ctx context.Context, env locallab.StageEnv) func() {
	specs := a.specs()
	if len(specs) == 0 {
		return func() {}
	}
	b := &earlyBuild{done: make(chan struct{}), asked: make(chan struct{}), tried: make(chan struct{})}
	a.early = b
	tctx, stopTrial := context.WithCancel(ctx)
	b.stopTrial = stopTrial
	go func() {
		defer close(b.tried)
		nodes := make([]string, len(specs))
		for i, s := range specs {
			nodes[i] = s.NodeID
		}
		b.seen = a.record(tctx, env, nodes)
	}()
	go func() {
		defer close(b.asked)
		b.results = (&appbuild.Builder{Runner: a.BuildRunner, Getenv: a.Getenv, Emit: b.emit}).BuildAll(ctx, specs)
		close(b.done)
		b.answers = a.askAbout(ctx, env, b.results)
	}()
	return func() {
		<-b.asked
		<-b.tried
		if ctx.Err() != nil { // Run will not come, and nobody else closes it
			b.seen.close()
		}
	}
}

// specs are the linked apps, in a stable order.
func (a *AppsStage) specs() []appbuild.Spec {
	var specs []appbuild.Spec
	nodes := append([]core.CanvasNode(nil), a.Doc.Nodes...)
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	for _, n := range nodes {
		if n.AppLink != nil {
			specs = append(specs, appbuild.Spec{NodeID: n.ID, Label: n.Label, Link: *n.AppLink})
		}
	}
	return specs
}

// LiveEnv describes a finished local environment well enough to send a request through it.
type LiveEnv struct {
	RunID string
	Doc   core.CanvasDocument
	// Bundle maps canvas node IDs to resource addresses.
	Bundle generate.Bundle
	// Outputs are the apply outputs (queue URLs, table names).
	Outputs map[string]string
	// Endpoint is Floci as the runner reaches it from the host; Network the Docker network the apps share.
	Endpoint string
	Network  string
	// Region is the one that the local AWS was used in.
	Region string
	// Proxy is the Toxiproxy container in front of the managed Floci, or "" (external Floci, no apps).
	Proxy string
	// Containers maps a canvas node ID to the container running its app.
	Containers map[string]string
	// Functions maps the canvas node of linked code that runs as a function, and so has no container of its own, to the nodes that
	// start it.
	Functions map[string][]string
	// Ports are the ports that the image of an app EXPOSEs, the lowest first, by the canvas node.
	Ports map[string][]int
	// AWSPort is the port at which the app of a canvas node finds the local AWS, for counting its connections.
	AWSPort map[string]int
	// Traffic is what is seen of this environment. It is never nil.
	Traffic *traffic.Watch
	// tests is what the tests of this environment know of the ones before them.
	tests *journeyrun.Past
}

// live tells what runs, to the watch and to who asked for it. l has what only the apps have.
func (a *AppsStage) live(env locallab.StageEnv, l LiveEnv, r traffic.Running) {
	r.Containers, r.StartedBy = l.Containers, l.Functions
	l.Traffic.Started(r)
	if a.onRunning != nil {
		a.onRunning(r)
	}
	if a.OnLive == nil {
		return
	}
	l.RunID, l.Doc, l.Bundle, l.Outputs, l.Endpoint = env.Lab.RunID, a.Doc, a.Bundle, generate.OutputValues(env.Result.Outputs), env.Result.Endpoint
	l.Region, l.tests = lambdaOf(env).region, &journeyrun.Past{}
	a.OnLive(&l)
}

var _ locallab.Stage = (*AppsStage)(nil)

func (a *AppsStage) coverage(resourceType string) providers.LocalCoverage {
	if a.Coverage != nil {
		return a.Coverage(resourceType)
	}
	reg, err := awsprovider.Load()
	if err != nil {
		return providers.LocalAPIOnly // unknown is never claimed to work
	}
	if m, ok := reg[resourceType]; ok && m.LocalCoverage != "" { // "" means that no probe has seen it
		return m.LocalCoverage
	}
	return providers.LocalAPIOnly
}

// Run implements locallab.Stage.
func (a *AppsStage) Run(ctx context.Context, env locallab.StageEnv, emit func(locallab.Event)) (stop func(context.Context), err error) {
	specs := a.specs()
	parts := traffic.NewResolver(a.Doc, a.Bundle.Addresses, generate.OutputValues(env.Result.Outputs))
	watch := traffic.New(traffic.Config{Doc: a.Doc, Endpoint: env.Result.Endpoint, Region: a.Region, Runner: a.runRunner(), Streams: parts.Names("aws_kinesis_stream")})
	if len(specs) == 0 {
		emit(locallab.Event{Phase: locallab.PhaseAppBuilding, Step: locallab.StepBuild, StepStatus: locallab.StepSkipped, Message: "No app is linked to a service, so there is nothing to build"})
		emit(locallab.Event{Phase: locallab.PhaseAppBuilding, Step: locallab.StepConnect, StepStatus: locallab.StepSkipped, Message: "No app to connect"})
		a.live(env, LiveEnv{Containers: map[string]string{}, Traffic: watch}, traffic.Running{})
		return func(context.Context) { watch.Close() }, nil
	}

	// 1. Build every linked app. A failed build does not stop the others being built, so one
	// run reports every broken box at once. The build began after the guard, if the manager could do that.
	if a.early == nil {
		a.Prepare(ctx, env)
	}
	var fronts []func()
	forget := func() { // everything that is of the traffic
		for _, closeIt := range fronts {
			closeIt()
		}
		a.early.stopTrial()
		<-a.early.tried
		a.early.seen.close()
		watch.Close()
	}
	defer func() {
		if err != nil {
			forget()
		}
	}()
	started := false
	a.early.follow(func(e appbuild.Event) {
		ev := locallab.Event{Step: locallab.StepBuild, NodeID: e.NodeID, Message: e.Message}
		if !started {
			ev.StepStatus, started = locallab.StepRunning, true
		}
		switch e.Phase {
		case appbuild.PhaseLog:
			ev.Phase = locallab.PhaseAppLog
		case appbuild.PhaseBuilt:
			ev.Phase, ev.Image = locallab.PhaseAppBuilt, e.Image
		case appbuild.PhaseFailed:
			ev.Phase, ev.LogTail = locallab.PhaseAppFailed, e.LogTail
			if e.Error != nil {
				code := e.Error.Code
				if code == appbuild.CodeDockerUnavailable {
					code = cmp.Or(locallab.DockerProblemIn(strings.Join(e.LogTail, "\n")), code)
				}
				if code == appbuild.CodeBuildFailed && strings.Contains(strings.Join(e.LogTail, "\n"), "no space left on device") {
					code = locallab.CodeDockerDiskFull // the build runs on Docker's disk
				}
				ev.Error = &locallab.EventError{Code: code, Resource: e.NodeID, Detail: e.Error.Detail}
			}
		default:
			ev.Phase = locallab.PhaseAppBuilding
		}
		emit(ev)
	})
	<-a.early.done
	results := a.early.results
	images := map[string]string{}
	var failed []string
	for _, r := range results {
		if r.Err != nil {
			failed = append(failed, r.NodeID)
			continue
		}
		images[r.NodeID] = r.Image
	}
	if len(failed) > 0 {
		return nil, fmt.Errorf("%d app build(s) failed: %s", len(failed), strings.Join(failed, ", "))
	}

	<-a.early.tried
	seen := a.early.seen
	if seen.rec != nil {
		note := watch.Record
		if a.onCall != nil {
			note = func(c traffic.Call) { watch.Record(c); a.onCall(c) }
		}
		seen.rec.Record(note, parts)
	}

	// 2. Connect: the wiring comes from the REAL apply outputs. Where the calls of the code are seen, it has an address of its own for the
	// local AWS.
	endpoint, here, away := "http://"+apprun.FlociAlias+":4566", lambdaOf(env).endpoint, ""
	if env.ExternalEndpoint != "" {
		norm, err := awsprovider.NormalizeFlociEndpoint(env.ExternalEndpoint)
		if err != nil {
			return nil, err
		}
		endpoint, here = awsprovider.FlociEndpointForContainers(norm), norm
		if len(seen.own) == 0 { // a container that reaches the recorder reaches the server
			away = awsprovider.FlociContainerWarning(norm, endpoint != norm && locallab.EngineOnLinux(ctx, a.runRunner(), cmp.Or(a.HostOS, runtime.GOOS)))
		}
	}
	byApp := map[string]generate.AppWiring{}
	for _, s := range specs {
		for _, w := range generate.PlanWiring(a.Doc, a.Bundle, generate.OutputValues(env.Result.Outputs), generate.WiringEnv{Endpoint: cmp.Or(seen.own[s.NodeID], endpoint), Region: a.Region}) {
			if w.NodeID == s.NodeID {
				byApp[w.NodeID] = w
			}
		}
	}
	emit(locallab.Event{Phase: locallab.PhaseAppStarting, Step: locallab.StepConnect, StepStatus: locallab.StepRunning, Message: "Connecting your apps to the infrastructure"})
	if seen.notice != "" && ctx.Err() == nil {
		emit(locallab.Event{Phase: locallab.PhaseNotice, Step: locallab.StepConnect, Message: seen.notice})
	}

	// 3. Linked code that runs as a function gets its variables first, and what starts it is switched on last, when everything that it
	// may call is there.
	if env.ExternalEndpoint != "" && len(functionImages(a.Doc, a.Bundle)) > 0 {
		emit(locallab.Event{Phase: locallab.PhaseAppStarting, Step: locallab.StepConnect, Message: "Asking your Floci server whether it can run functions"})
	}
	<-a.early.asked
	fns := a.functions(env, a.early.answers)
	a.askAgain(ctx, env, fns, emit)
	holdBack(ctx, env, fns)
	sayLeft(fns, emit)
	if err := ctx.Err(); err != nil {
		return nil, err // a question that the person cut off says nothing about the server
	}
	a.sayAnswers(fns, emit)
	asFunctions, functionNames := map[string][]string{}, map[string]string{}
	for _, f := range fns {
		if f.verdict == runs {
			asFunctions[f.node], functionNames[f.node] = f.startedBy(), f.name
		}
	}
	if err := a.setUpFunctions(ctx, env, fns, asFunctions, seen.ofFunctions, emit); err != nil {
		return nil, err
	}

	var apps []apprun.App
	for _, s := range specs {
		if _, ok := asFunctions[s.NodeID]; ok {
			continue
		}
		w := byApp[s.NodeID]
		if away != "" {
			w.Warnings = append(w.Warnings, away)
		}
		apps = append(apps, apprun.App{NodeID: s.NodeID, Label: s.Label, Image: images[s.NodeID], Env: w.ContainerEnv(), Endpoint: seen.own[s.NodeID]})
		for _, note := range a.notes(s.NodeID, w, asFunctions) {
			emit(locallab.Event{Phase: locallab.PhaseAppLog, Step: locallab.StepConnect, NodeID: s.NodeID, Message: note})
		}
	}
	rt := &apprun.Runtime{RunID: env.Lab.RunID, Runner: a.RunRunner, ExternalEndpoint: env.ExternalEndpoint, Proxy: env.ExternalEndpoint == "", Upstream: seen.upstream, LocalAWS: here}
	rt.Front = func(node, address string) string {
		at, closeIt, err := traffic.OpenFront(address, func(request string, status int, ms int64) { watch.Request(node, request, status, ms) })
		if err != nil {
			return address
		}
		fronts = append(fronts, closeIt)
		return at
	}
	rt.Emit = func(e apprun.Event) {
		ev := locallab.Event{Step: locallab.StepConnect, NodeID: e.NodeID, Message: e.Message}
		for _, p := range e.Ports {
			ev.Ports = append(ev.Ports, locallab.AppPort(p))
		}
		switch e.Phase {
		case apprun.PhaseStarting:
			ev.Phase = locallab.PhaseAppStarting
		case apprun.PhaseRunning:
			ev.Phase = locallab.PhaseAppRunning
		case apprun.PhaseFailed:
			ev.Phase = locallab.PhaseAppFailed
			ev.Error = &locallab.EventError{Code: cmp.Or(locallab.DockerProblemIn(e.Output), "start_failed"), Resource: e.NodeID, Detail: e.Message, Output: e.Output}
		default:
			return // the stopped notice belongs to teardown, not to this step
		}
		emit(ev)
	}
	containers, ports, awsPorts := map[string]string{}, map[string][]int{}, map[string]int{}
	if len(apps) > 0 { // functions need no network of containers
		running, err := rt.Start(ctx, env.Container, apps)
		if err != nil {
			return nil, errors.New("the apps could not be started: " + err.Error())
		}
		for _, st := range running {
			containers[st.NodeID], awsPorts[st.NodeID] = st.Container, portOf(cmp.Or(seen.own[st.NodeID], endpoint))
			if len(st.Ports) > 0 {
				ports[st.NodeID] = st.Ports
			}
		}
	}
	if err := a.startFunctions(ctx, env, fns, emit); err != nil {
		_ = rt.Stop(ctx)
		return nil, err
	}
	r := traffic.Running{Functions: functionNames, Covered: map[string]bool{}}
	for _, s := range specs {
		if seen.own[s.NodeID] != "" {
			r.Covered[s.NodeID] = true
		} else {
			r.Unseen = append(r.Unseen, traffic.Unseen{NodeID: s.NodeID, Reason: seen.why})
		}
	}
	a.live(env, LiveEnv{Network: rt.Network(), Proxy: rt.ProxyContainer(), Containers: containers, Functions: asFunctions, Ports: ports, AWSPort: awsPorts, Traffic: watch}, r)
	emit(locallab.Event{Phase: locallab.PhaseAppRunning, Step: locallab.StepConnect, StepStatus: locallab.StepDone, Message: "Your apps are running and connected"})
	return func(ctx context.Context) {
		stopFunctions(ctx, env, fns)
		_ = rt.Stop(ctx)
		forget()
	}, nil
}

func (a *AppsStage) runRunner() apprun.Runner {
	if a.RunRunner == nil {
		return apprun.ExecRunner{}
	}
	return a.RunRunner
}

// notes are plain-language things worth saying about one app's wiring: resources it connects to
// that the local lab only configures (so the app will not find anything behind them), and
// resources with no value to inject. Honest, not alarming: they are facts about the lab. functions are the
// nodes whose linked code runs as a function: there something does run.
func (a *AppsStage) notes(appID string, w generate.AppWiring, functions map[string][]string) []string {
	var out []string
	label := map[string]string{}
	for _, n := range a.Doc.Nodes {
		label[n.ID] = n.Label
	}
	seen := map[string]bool{}
	for _, e := range a.Doc.Edges {
		if e.From != appID || seen[e.To] {
			continue
		}
		addr, ok := a.Bundle.Addresses[e.To]
		if !ok {
			continue
		}
		typ, _, _ := strings.Cut(addr, ".")
		if _, runs := functions[e.To]; runs {
			continue
		}
		if cov := a.coverage(typ); !cov.AllowsLiveVerdict() {
			seen[e.To] = true
			out = append(out, fmt.Sprintf("%s is configured locally but nothing runs behind it (%s), so %s cannot use it here.", nameOr(label[e.To], e.To), cov, nameOr(label[appID], appID)))
		}
	}
	out = append(out, w.Unreachable...)
	out = append(out, w.Warnings...)
	return out
}

func nameOr(s, fallback string) string {
	if s != "" {
		return s
	}
	return fallback
}
