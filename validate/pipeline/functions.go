package pipeline

// Linked code that runs as a function (ADR-007). A function whose box has code linked to it is made from the image of that code
// (validate/locallab/functions.go). Whether it can run is for the local AWS to say: it starts a function in a container of its own, and for
// that it needs access to Docker. The one that Preflight starts never has that (locallab.FlociRunArgs); a server of the person's own may.
// So such a server is asked, and where it runs the function, its queues and streams are switched on. Everywhere else the code runs in a
// container as any other app does, nothing starts it, and Preflight says why.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"preflight/core"
	"preflight/generate"
	"preflight/validate/appbuild"
	"preflight/validate/apprun"
	"preflight/validate/command"
	"preflight/validate/locallab"
)

// codeFunctionFailed is the code of a function that the local AWS can run and did not take. The words are in server/localwords.go.
const codeFunctionFailed = "function_failed"

// verdict is what is known about running the code of a box as a function.
type verdict string

const (
	runs          verdict = "runs"
	noDocker      verdict = "no_docker"       // the Floci that Preflight starts; it is not asked
	noContainer   verdict = "no_container"    // the server cannot start one
	noLambdaImage verdict = "no_lambda_image" // it has only a command, and no program that takes one
	programEnded  verdict = "program_ended"   // the program ended before it answered; Run asks once more, with its variables (askAgain)
	noAnswer      verdict = "no_answer"       // the program ran and did not answer in time
	unclear       verdict = "unclear"         // no answer of the server, or one that says neither: never taken for a yes
)

// whyNot ends the sentence "X runs as a container and not as a function, because ...", in the order in which they are said.
var whyNot = []struct {
	is  verdict
	why string
}{
	{noDocker, "the local AWS that Preflight starts has no access to Docker"},
	{noContainer, "your Floci server could not start a container for that"},
	{noLambdaImage, "that takes an image that works with AWS Lambda"},
	{programEnded, "a test call got no answer before the program ended"},
	{noAnswer, fmt.Sprintf("a test call got no answer within %d seconds", askSeconds)},
	{unclear, "your Floci server gave no clear answer whether it can run functions"},
}

const (
	// noSuchHandler takes the place of the image's own command when the server is asked, so that the code of the person is not called.
	noSuchHandler = "preflight_ask.no_such_handler"
	askSeconds    = 20               // that function may take, as Floci counts it
	askLimit      = 90 * time.Second // for the whole question about one image: the first start of an image can take a while
)

// function is a function with linked code.
type function struct {
	node, label string
	name        string // in the local AWS
	answer
	sources []string // the canvas nodes that start it by a trigger, which is off until it is ready
	buses   []string // the event buses that pass their events on to it
	on      []string // the triggers that were switched on
	held    bool     // the local AWS does not start it: it cannot, or was told not to (holdBack)
	notHeld error    // why it could not be told
}

// startedBy are all the canvas nodes that start a function.
func (f *function) startedBy() []string { return slices.Concat(f.sources, f.buses) }

// functionImages says which functions of a design are made from the image of linked code (locallab.Design). The tag of an image is known
// before it is built.
func functionImages(doc core.CanvasDocument, bundle generate.Bundle) map[string]string {
	out := map[string]string{}
	for _, n := range doc.Nodes {
		if typ, _, _ := strings.Cut(bundle.Addresses[n.ID], "."); n.AppLink != nil && typ == locallab.FunctionType {
			out[n.ID] = appbuild.ImageTag(n.ID, *n.AppLink)
		}
	}
	return out
}

func lambdaOf(env locallab.StageEnv) lambdaAPI {
	api := lambdaAPI{endpoint: env.Lab.Endpoint(), region: cmp.Or(env.Lab.Region, "us-east-1")}
	if env.Result != nil {
		api.endpoint = env.Result.Endpoint
	}
	return api
}

// answer is what asking about one image brought.
type answer struct {
	verdict verdict
	said    string   // what the local AWS said, when that is the reason
	image   string   // the ID of the image
	left    []string // what asking left on the server, a sentence for each
}

// askAbout asks the server of env whether it runs the linked functions, when their images are built. It asks for each image, because not
// every image is one for Lambda, and stops where the server itself is the reason.
func (a *AppsStage) askAbout(ctx context.Context, env locallab.StageEnv, built []appbuild.Result) map[string]answer {
	images := functionImages(a.Doc, a.Bundle)
	if env.ExternalEndpoint == "" || len(images) == 0 || slices.ContainsFunc(built, func(r appbuild.Result) bool { return r.Err != nil }) {
		return nil
	}
	api, limit := lambdaOf(env), cmp.Or(a.patience, askLimit)
	out, byID := map[string]answer{}, map[string]answer{}
	var ends *answer // the answer for every image after this one
	for _, node := range slices.Sorted(maps.Keys(images)) {
		id := a.imageID(ctx, images[node])
		got, known := byID[id]
		switch {
		case id == "":
			got = answer{verdict: unclear, said: "Docker did not give the ID of its image"}
		case known:
		case ends != nil:
			got = *ends
		default:
			got = ask(ctx, api, id, nil, limit)
			byID[id] = got
			if got.verdict == noContainer || got.verdict == unclear {
				ends = &answer{verdict: got.verdict}
			}
		}
		got.image = id
		out[node] = got
	}
	return out
}

// imageID is the ID of an image that was just built. A function is run by it and not by the tag: the tag stays the same when the code
// changes, and Floci keeps the image it first found under one (ImageCacheService, Floci 2.2.0).
func (a *AppsStage) imageID(ctx context.Context, tag string) string {
	runner := a.BuildRunner
	if runner == nil {
		runner = appbuild.ExecRunner{}
	}
	var out bytes.Buffer
	if err := runner.Run(ctx, "", appbuild.DockerEnv(), &out, "docker", "image", "inspect", "--format", "{{.Id}}", tag); err != nil {
		return ""
	}
	id := strings.TrimSpace(out.String())
	if !strings.HasPrefix(id, "sha256:") || strings.ContainsAny(id, " \n") {
		return ""
	}
	return id
}

// askAgain asks once more about each function whose program ended at the first call. Many programs read their variables first and give up
// where one is missing, and those were not known then. The code runs for real this time, but before any app does.
func (a *AppsStage) askAgain(ctx context.Context, env locallab.StageEnv, fns []*function, emit func(locallab.Event)) {
	wiring := a.functionWiring(env, nil)
	for _, f := range fns {
		if f.verdict != programEnded || ctx.Err() != nil {
			continue
		}
		vars, _ := functionVariables(wiring[f.node], "") // the calls of a question are not those of the design
		if len(vars) == 0 || apprun.CheckEnv(envList(vars)) != nil {
			continue // it would be the same question, or variables that its container does not get either and that are named there
		}
		emit(locallab.Event{Phase: locallab.PhaseAppStarting, Step: locallab.StepConnect, NodeID: f.node, Message: "Asking your Floci server whether it can run " + f.label + " with its variables"})
		again := ask(ctx, lambdaOf(env), f.image, vars, cmp.Or(a.patience, askLimit))
		again.image, again.left = f.image, slices.Concat(f.left, again.left)
		f.answer = again
	}
}

// ask makes a function from an image, calls it once and takes it away again. vars are its variables, as far as they are known.
func ask(ctx context.Context, api lambdaAPI, image string, vars map[string]string, limit time.Duration) (got answer) {
	var some [4]byte
	_, _ = rand.Read(some[:])
	name := "preflight-ask-" + hex.EncodeToString(some[:])
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	made := false
	defer func() { // also when the server did not say that it made one
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), min(limit, 20*time.Second))
		defer cancel()
		if err := api.remove(rctx, name); err != nil && made {
			got.left = append(got.left, "Preflight made the function "+name+" to ask your Floci server, and could not remove it: "+err.Error())
		}
		if !made {
			return
		}
		if err := api.removeLog(rctx, name); err != nil {
			got.left = append(got.left, "Preflight could not remove the log /aws/lambda/"+name+" of its question from your Floci server: "+err.Error())
		}
	}()
	// A cancelled build does not cut this call off: the server could make the function after it was told to remove it.
	if err := api.createFromImage(context.WithoutCancel(ctx), name, image, noSuchHandler, vars, askSeconds); err != nil {
		return answer{verdict: unclear, said: err.Error()}
	}
	made = true
	// An image whose program ignores its command gets this event: a batch with nothing in it.
	failed, body, err := api.invoke(ctx, name, map[string]any{"Records": []any{}})
	if err != nil {
		return answer{verdict: unclear, said: err.Error()}
	}
	got.verdict, got.said = readAnswer(failed, body)
	return got
}

// readAnswer tells from the answer to a call whether the code ran as a function. What Floci itself says of a call has one of the error
// types below (LambdaExecutorService and RuntimeApiServer, Floci 2.2.0). Any other error comes from the program in the image, which had
// asked for work as a function does.
func readAnswer(failed string, body []byte) (verdict, string) {
	if failed == "" {
		return runs, ""
	}
	var e struct{ ErrorType, ErrorMessage string }
	if json.Unmarshal(body, &e) != nil || e.ErrorType == "" {
		return unclear, short(string(body))
	}
	said := short(e.ErrorMessage)
	switch e.ErrorType {
	case "Lambda.InitError": // "Failed to start Lambda container: ..."
		if strings.Contains(e.ErrorMessage, noSuchHandler) { // Docker took the handler for a program: the image has none of its own
			return noLambdaImage, said
		}
		return noContainer, said
	case "Runtime.ExitError": // also when it had asked for work
		return programEnded, said
	case "Function.TimedOut": // it did not ask for work, or did not finish it
		return noAnswer, said
	case "Lambda.UnknownError", "InvocationError", "Interrupted", "ContainerStopped":
		return unclear, said
	}
	return runs, ""
}

// functions are the functions with linked code, with what is known about each. answers is nil for the Floci that Preflight starts.
func (a *AppsStage) functions(env locallab.StageEnv, answers map[string]answer) []*function {
	images, starts, rules := functionImages(a.Doc, a.Bundle), locallab.Triggers(a.Bundle), locallab.EventRules(a.Bundle)
	outputs := generate.OutputValues(env.Result.Outputs)
	missing := map[string]bool{}
	for _, l := range env.Result.LeftOut {
		missing[l.NodeID] = true
	}
	var out []*function
	for _, node := range slices.Sorted(maps.Keys(images)) {
		_, res, _ := strings.Cut(a.Bundle.Addresses[node], ".")
		f := &function{node: node, label: a.label(node), name: outputs["lambda_function_"+res+"_function_name"], answer: answer{verdict: noDocker}}
		f.sources = slices.DeleteFunc(starts[node], func(s string) bool { return missing[s] })
		f.buses = slices.DeleteFunc(rules[node], func(s string) bool { return missing[s] })
		if env.ExternalEndpoint != "" {
			f.answer = answers[node]
			f.verdict = cmp.Or(f.verdict, unclear)
		}
		out = append(out, f)
	}
	return out
}

func (a *AppsStage) label(node string) string {
	for _, n := range a.Doc.Nodes {
		if n.ID == node {
			return nameOr(n.Label, node)
		}
	}
	return node
}

func (a *AppsStage) labels(nodes []string) string {
	names := make([]string, len(nodes))
	for i, n := range nodes {
		names[i] = a.label(n)
	}
	return listOf(names)
}

func listOf(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// notAsFunctions says which linked functions run as a container and why, one sentence for each reason.
func (a *AppsStage) notAsFunctions(fns []*function) []string {
	var out []string
	for _, w := range whyNot {
		var all, started, held, loose []string
		taken := false // by a function that runs, from the same queue
		for _, f := range fns {
			if f.verdict != w.is {
				continue
			}
			all = append(all, f.node)
			if len(f.sources) > 0 {
				started = append(started, f.node)
				taken = taken || slices.ContainsFunc(fns, func(o *function) bool {
					return o.verdict == runs && slices.ContainsFunc(o.sources, func(s string) bool { return slices.Contains(f.sources, s) })
				})
			}
			switch {
			case len(f.buses) == 0:
			case f.held:
				held = append(held, f.node)
			default:
				loose = append(loose, f.node)
			}
		}
		if len(all) == 0 {
			continue
		}
		as := " run as containers and not as functions, because "
		if len(all) == 1 {
			as = " runs as a container and not as a function, because "
		}
		say := a.labels(all) + as + w.why + "."
		if len(started) > 0 {
			say += " No queue or stream starts " + a.labels(started)
			if !taken {
				say += ", and the messages stay where they are"
			}
			say += "."
		}
		if len(held) > 0 {
			say += " An event that goes to " + a.labels(held) + " does nothing there."
		}
		if len(loose) > 0 {
			say += " For each event that goes to " + a.labels(loose) + ", your Floci server may start the code once more, without its variables."
		}
		out = append(out, say)
	}
	return out
}

// sayAnswers says to the person what does not run as a function. What the server answered goes to the box of each.
func (a *AppsStage) sayAnswers(fns []*function, emit func(locallab.Event)) {
	for _, say := range a.notAsFunctions(fns) {
		emit(locallab.Event{Phase: locallab.PhaseNotice, Step: locallab.StepConnect, Message: say})
	}
	for _, f := range fns {
		if f.verdict != runs && f.said != "" {
			logTo(f, emit, "Asked to run "+f.label+" as a function, your Floci server answered: "+f.said)
		}
		if f.notHeld != nil {
			logTo(f, emit, "Preflight could not keep your Floci server from starting "+f.label+": "+f.notHeld.Error())
		}
	}
}

// sayLeft says what is left of asking. The person has to know that of a cancelled build too.
func sayLeft(fns []*function, emit func(locallab.Event)) {
	for _, f := range fns {
		for _, left := range f.left {
			logTo(f, emit, left)
		}
	}
}

func logTo(f *function, emit func(locallab.Event), say string) {
	emit(locallab.Event{Phase: locallab.PhaseAppLog, Step: locallab.StepConnect, NodeID: f.node, Message: say})
}

// holdBack keeps the local AWS from starting a function whose code runs in a container. Its triggers are off, but the rule of an event
// bus is on, and an app can call it. On a server that starts containers, the image would then run a second time beside that container.
// A server that could not start one is told too: that may have been about the one image it was asked about.
func holdBack(ctx context.Context, env locallab.StageEnv, fns []*function) {
	api := lambdaOf(env)
	for _, f := range fns {
		switch f.verdict {
		case runs:
		case noDocker:
			f.held = true
		default:
			f.notHeld = errNoName
			if f.name != "" {
				f.notHeld = api.hold(ctx, f.name)
			}
			f.held = f.notHeld == nil
		}
	}
}

// functionVariables are the variables of a function: the wiring as a container gets it, without the variables of AWS itself. Floci gives a
// function those, with an address of the local AWS that the function can reach. Only that address has another value when the calls of the
// function are seen: own, which only this function has (recording.go). Floci puts the variables of the function itself after the ones that
// it gives, and leaves out no more than its keys (ContainerLauncher.launch, where env is built, Floci 2.2.0). Of two variables with one
// name a container gets the last (tried with Docker 29.8 on 2026-12-27). inside names a variable whose address is of no use there, or is "".
func functionVariables(w generate.AppWiring, own string) (vars map[string]string, inside string) {
	vars = map[string]string{}
	if own != "" {
		vars["AWS_ENDPOINT_URL"] = own
	}
	for _, v := range w.Vars {
		if v.Pending || strings.HasPrefix(v.Name, "AWS_") {
			continue
		}
		vars[v.Name] = v.Value
		if v.Alias != "" {
			vars[v.Alias] = v.Value
		}
		if u, err := url.Parse(v.Value); err == nil && slices.Contains([]string{"localhost", "127.0.0.1"}, cmp.Or(u.Hostname(), v.Value)) {
			inside = cmp.Or(inside, v.Name)
		}
	}
	return vars, inside
}

// functionWiring is the wiring of each function by its node. own is the address of the local AWS that was made for each: it is in the
// address of a queue too, or the calls to that queue would pass the recorder by. A function without one gets the addresses as the local AWS
// reports them.
func (a *AppsStage) functionWiring(env locallab.StageEnv, own map[string]string) map[string]generate.AppWiring {
	wiring, outputs := map[string]generate.AppWiring{}, generate.OutputValues(env.Result.Outputs)
	for node := range functionImages(a.Doc, a.Bundle) {
		for _, w := range generate.PlanWiring(a.Doc, a.Bundle, outputs, generate.WiringEnv{Endpoint: own[node], Region: lambdaOf(env).region}) {
			if w.NodeID == node {
				wiring[node] = w
			}
		}
	}
	return wiring
}

var errNoName = errors.New("the local AWS gave no name for it")

// envList are variables as a container gets them.
func envList(vars map[string]string) []string {
	var list []string
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		list = append(list, k+"="+vars[k])
	}
	return list
}

// functionFailed says on its box that a function could not be set up, and gives the error that ends the build.
func functionFailed(f *function, emit func(locallab.Event), what string, err error) error {
	emit(locallab.Event{Phase: locallab.PhaseAppFailed, Step: locallab.StepConnect, NodeID: f.node, Message: what,
		Error: &locallab.EventError{Code: codeFunctionFailed, Resource: f.node, Detail: what + ": " + err.Error()}})
	return fmt.Errorf("%s: %s: %w", f.label, what, err)
}

// setUpFunctions gives each function that runs its code and its variables. Nothing starts one yet. own is the address of the local AWS that
// was made for each.
func (a *AppsStage) setUpFunctions(ctx context.Context, env locallab.StageEnv, fns []*function, asFunctions map[string][]string, own map[string]string, emit func(locallab.Event)) error {
	api, wiring := lambdaOf(env), a.functionWiring(env, own)
	for _, f := range fns {
		if f.verdict != runs {
			continue
		}
		emit(locallab.Event{Phase: locallab.PhaseAppStarting, Step: locallab.StepConnect, NodeID: f.node, Message: "Setting up " + f.label + " as a function"})
		vars, inside := functionVariables(wiring[f.node], own[f.node])
		notes := a.notes(f.node, wiring[f.node], asFunctions)
		if inside != "" {
			notes = append(notes, inside+" is an address with localhost, as your Floci server reports it. Inside a function that is the function itself. A Floci that is started with FLOCI_HOSTNAME reports an address that a function can reach.")
		}
		for _, note := range notes {
			logTo(f, emit, note)
		}
		if f.name == "" {
			return functionFailed(f, emit, "The function was not found", errNoName)
		}
		if err := apprun.CheckEnvOwn(envList(vars), env.ExternalEndpoint, own[f.node]); err != nil {
			return functionFailed(f, emit, "Its variables were not set", err)
		}
		if err := api.setImage(ctx, f.name, f.image); err != nil {
			return functionFailed(f, emit, "The function did not get its code", err)
		}
		if err := api.addVariables(ctx, f.name, vars); err != nil {
			return functionFailed(f, emit, "The function did not get its variables", err)
		}
	}
	return nil
}

// startFunctions switches on what starts each function that runs. When one cannot be switched on, all of them are off again.
func (a *AppsStage) startFunctions(ctx context.Context, env locallab.StageEnv, fns []*function, emit func(locallab.Event)) error {
	api := lambdaOf(env)
	for _, f := range fns {
		if f.verdict != runs {
			continue
		}
		if err := switchOn(ctx, api, f); err != nil {
			stopFunctions(ctx, env, fns)
			return functionFailed(f, emit, "What starts the function could not be switched on", err)
		}
	}
	for _, f := range fns { // only now: a function that fails takes the others with it
		if f.verdict != runs {
			continue
		}
		say := f.label + " runs as a function. No queue or stream starts it, but it can be called."
		if by := f.startedBy(); len(by) > 0 {
			say = f.label + " runs as a function and is started by " + a.labels(by) + "."
		}
		// Service is what tells this from an app that runs in a container (server/reportlocal.go).
		emit(locallab.Event{Phase: locallab.PhaseAppRunning, Step: locallab.StepConnect, NodeID: f.node, Service: locallab.FunctionType, Message: say})
	}
	return nil
}

func switchOn(ctx context.Context, api lambdaAPI, f *function) error {
	if len(f.sources) == 0 {
		return nil
	}
	there, err := api.eventSources(ctx, f.name)
	if err != nil {
		return err
	}
	if len(there) < len(f.sources) {
		return fmt.Errorf("the design has %d for it, and the local AWS has %d", len(f.sources), len(there))
	}
	for _, s := range there {
		f.on = append(f.on, s.UUID) // before the call: an answer that is lost says nothing about the trigger
		if err := api.switchSource(ctx, s.UUID, true); err != nil {
			return fmt.Errorf("%s: %w", s.EventSourceArn, err)
		}
	}
	return nil
}

// stopFunctions switches everything off again that was switched on. The functions themselves go with the environment.
func stopFunctions(ctx context.Context, env locallab.StageEnv, fns []*function) {
	ctx, cancel := command.Removal(ctx)
	defer cancel()
	api := lambdaOf(env)
	for _, f := range fns {
		for _, uuid := range f.on {
			_ = api.switchSource(ctx, uuid, false)
		}
		f.on = nil
	}
}
