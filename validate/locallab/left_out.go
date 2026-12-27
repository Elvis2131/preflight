package locallab

// What the local AWS cannot do yet. For some resource types nobody has created one there (untried_locally in the provider
// data). When the local AWS refuses one of those, that says nothing about the design, so the run does not end: it applies
// again without them, and says which parts of the design are not there. A refusal of any other type still ends the run.

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"preflight/applyerr"
	"preflight/generate"
	"preflight/providers"
	awsprovider "preflight/providers/aws"
)

// PhaseLeftOut says that a part of the design is not in the local environment, or not all of it. Message is for a person.
const PhaseLeftOut Phase = "left_out"

// Error codes of a left_out event: the service is not there, or it is there without something that belongs to it.
const (
	CodeLeftOut = "left_out"
	CodePartly  = "partly"
)

// LeftOut is a part of the design that the local AWS did not create.
type LeftOut struct {
	NodeID  string
	Address string
	Code    string // CodeLeftOut or CodePartly
	Message string // what is not there, with the name the person gave it
	Detail  string // what the local AWS answered, scrubbed; "" when it was not asked
}

// part is a resource of the bundle.
type part struct {
	node  string   // the canvas node it was written for
	needs []string // the resources it refers to
}

// nameOwners gives an error about a resource that was written beside a service the node of that service.
func nameOwners(b generate.Bundle, boxes []applyerr.BoxError, nodeByAddr map[string]string) {
	parts, _ := partsOf(b.Files)
	for i := range boxes {
		if owner := parts[boxes[i].Address].node; boxes[i].NodeID == "" && owner != "" {
			boxes[i].NodeID, nodeByAddr[boxes[i].Address] = owner, owner
		}
	}
}

const nodeMarker = "# preflight:node "

// partsOf reads which resource belongs to which node, and what each node is called. The generator writes the resources of a
// node one after the other, under a line that names it.
func partsOf(files map[string][]byte) (parts map[string]part, labels map[string]string) {
	parts, labels = map[string]part{}, map[string]string{}
	for name, src := range files {
		if !strings.HasSuffix(name, ".tf") {
			continue
		}
		f, diags := hclsyntax.ParseConfig(src, name, hcl.InitialPos)
		if diags.HasErrors() {
			continue
		}
		for _, blk := range f.Body.(*hclsyntax.Body).Blocks {
			switch {
			case blk.Type == "locals":
				readLabels(blk.Body.Attributes["preflight"], labels)
			case blk.Type == "resource" && len(blk.Labels) == 2:
				var p part
				above := src[:blk.Range().Start.Byte]
				if i := bytes.LastIndex(above, []byte(nodeMarker)); i >= 0 {
					line, _, _ := bytes.Cut(above[i+len(nodeMarker):], []byte("\n"))
					p.node = strings.TrimSpace(string(line))
				}
				_ = hclsyntax.VisitAll(blk.Body, func(n hclsyntax.Node) hcl.Diagnostics {
					if ref, ok := n.(*hclsyntax.ScopeTraversalExpr); ok && len(ref.Traversal) > 1 {
						if a, ok := ref.Traversal[1].(hcl.TraverseAttr); ok {
							p.needs = append(p.needs, ref.Traversal.RootName()+"."+a.Name)
						}
					}
					return nil
				})
				slices.Sort(p.needs)
				parts[blk.Labels[0]+"."+blk.Labels[1]] = p
			}
		}
	}
	return parts, labels
}

// readLabels reads the names from the design annotations (ADR-008).
func readLabels(a *hclsyntax.Attribute, labels map[string]string) {
	if a == nil {
		return
	}
	v, diags := a.Expr.Value(nil)
	if diags.HasErrors() || !v.Type().IsObjectType() || !v.Type().HasAttribute("nodes") {
		return
	}
	text := func(n cty.Value, name string) string {
		if !n.Type().IsObjectType() || !n.Type().HasAttribute(name) || n.GetAttr(name).Type() != cty.String {
			return ""
		}
		return strings.TrimSpace(n.GetAttr(name).AsString())
	}
	for _, n := range v.GetAttr("nodes").AsValueMap() {
		if id, label := text(n, "id"), text(n, "label"); id != "" && label != "" {
			labels[id] = strings.Join(strings.Fields(label), " ")
		}
	}
}

// outcome is what an apply did: every resource it planned, created and could not create.
type outcome struct {
	planned, created map[string]bool
	refused          map[string]string // address -> what the local AWS answered
	other            bool              // there was an error that is not about creating a resource
}

func readOutcome(log []byte, boxes []applyerr.BoxError) outcome {
	o := outcome{planned: map[string]bool{}, created: map[string]bool{}, refused: map[string]string{}}
	tried := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(log))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		type resource struct {
			Addr string `json:"addr"`
		}
		var line struct {
			Type   string `json:"type"`
			Change struct {
				Action   string   `json:"action"`
				Resource resource `json:"resource"`
			} `json:"change"`
			Hook struct {
				Resource resource `json:"resource"`
			} `json:"hook"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		planned, _, _ := strings.Cut(line.Change.Resource.Addr, "[")
		addr, _, _ := strings.Cut(line.Hook.Resource.Addr, "[")
		switch {
		case line.Type == "planned_change" && line.Change.Action != "noop" && line.Change.Action != "read":
			o.planned[planned] = true
		case line.Type == "apply_complete":
			o.created[addr] = true
		case line.Type == "apply_errored":
			tried[addr] = true
		}
	}
	for _, b := range boxes {
		if !tried[b.Address] {
			o.other = true
			continue
		}
		o.refused[b.Address] = cmp.Or(o.refused[b.Address], b.Raw)
	}
	for addr := range o.refused { // one of several of the same kind may have been created
		delete(o.created, addr)
	}
	return o
}

// applyWithout runs apply, and as long as the local AWS only refuses types nobody has created there yet, runs it again without
// those. OpenTofu leaves out what depends on them as well. It returns what is not there, or the error that ends the run; log
// then holds what the run that failed wrote.
func (l *Lab) applyWithout(b generate.Bundle, log *bytes.Buffer, apply func(done int, without []string) error) ([]LeftOut, error) {
	planned, created, refused := map[string]bool{}, map[string]bool{}, map[string]string{}
	var without []string
	for {
		before := append([]byte(nil), log.Bytes()...)
		log.Reset()
		err := apply(len(created), without)
		boxes, _ := applyerr.Map(bytes.NewReader(log.Bytes()), nil, nil)
		o := readOutcome(log.Bytes(), boxes)
		for addr := range o.planned {
			planned[addr] = true
		}
		for addr := range o.created {
			created[addr] = true
		}
		if err == nil {
			break
		}
		if len(boxes) == 0 && len(without) > 0 { // OpenTofu could not do it (it is older than 1.9): the first answer counts
			log.Reset()
			log.Write(before)
			return nil, err
		}
		more := l.onlyUntried(o)
		if len(more) == 0 {
			return nil, err
		}
		for _, addr := range more {
			if slices.Contains(without, addr) {
				return nil, err
			}
			refused[addr] = o.refused[addr]
		}
		without = append(without, more...)
		slices.Sort(without)
		l.emit(Event{Phase: PhaseApplying, Message: "Building the rest without what the local AWS did not create"})
	}
	if len(refused) == 0 {
		return nil, nil
	}
	return l.leftOut(b, planned, created, refused), nil
}

// onlyUntried lists the refused resources, when nothing else went wrong and each is of a type nobody has created there yet.
func (l *Lab) onlyUntried(o outcome) []string {
	if o.other || len(o.refused) == 0 {
		return nil
	}
	var out []string
	for addr := range o.refused {
		typ, _, _ := strings.Cut(addr, ".")
		if _, ok := l.Untried[typ]; !ok {
			return nil
		}
		out = append(out, addr)
	}
	slices.Sort(out)
	return out
}

// leftOut says, for each part of the design, what of it is not there and why.
func (l *Lab) leftOut(b generate.Bundle, planned, created map[string]bool, refused map[string]string) []LeftOut {
	parts, labels := partsOf(b.Files)
	name := func(node string) string { return cmp.Or(labels[node], node) }
	called := func(addr string) string { // what a person calls a resource that belongs to a service
		typ, _, _ := strings.Cut(addr, ".")
		return cmp.Or(l.Untried[typ].Name, "its "+strings.ReplaceAll(strings.TrimPrefix(typ, "aws_"), "_", " "))
	}
	// cause is the refused resource that addr is, or needs, directly or through others.
	var cause func(addr string, seen map[string]bool) string
	cause = func(addr string, seen map[string]bool) string {
		if _, no := refused[addr]; no {
			return addr
		}
		seen[addr] = true
		for _, n := range parts[addr].needs {
			if _, ok := parts[n]; ok && !created[n] && !seen[n] {
				if c := cause(n, seen); c != "" {
					return c
				}
			}
		}
		return ""
	}
	missing := map[string][]string{} // node -> its resources that are not there
	for _, addr := range slices.Sorted(maps.Keys(planned)) {
		if p := parts[addr]; !created[addr] && p.node != "" {
			missing[p.node] = append(missing[p.node], addr)
		}
	}
	var out []LeftOut
	for _, node := range slices.Sorted(maps.Keys(missing)) {
		addrs, own := missing[node], b.Addresses[node]
		lo := LeftOut{NodeID: node, Address: own, Code: CodePartly}
		first := addrs[0]
		if slices.Contains(addrs, own) {
			lo.Code, first = CodeLeftOut, own
			lo.Message = name(node) + " is not in the local environment"
		} else {
			names := make([]string, len(addrs))
			for i, addr := range addrs {
				names[i] = called(addr)
			}
			lo.Message = name(node) + " is in the local environment without " + listOf(slices.Compact(names))
		}
		c := cause(first, map[string]bool{})
		switch owner := parts[c].node; {
		case c != "" && c == b.Addresses[owner] && owner != node:
			lo.Message += ", because " + name(owner) + " is not there."
		case c == first && len(addrs) > 1 && lo.Code == CodePartly:
			lo.Message += ". The local AWS did not create them."
		case c == first:
			lo.Message += ". The local AWS did not create it."
		case c != "":
			lo.Message += ". The local AWS did not create " + called(c) + "."
		default:
			lo.Message += "."
		}
		var answers []string
		for _, addr := range addrs {
			if answer := refused[addr]; answer != "" && !slices.Contains(answers, answer) {
				answers = append(answers, answer)
			}
		}
		lo.Detail = strings.Join(answers, "\n\n")
		out = append(out, lo)
	}
	return out
}

func listOf(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// untriedTypes is the provider's list, for a Lab that was given none.
var untriedTypes = sync.OnceValue(func() map[string]providers.UntriedLocally {
	reg, err := awsprovider.Load()
	if err != nil {
		return nil // it is compiled in, and a test reads it
	}
	return reg.UntriedLocally()
})

const patienceOverrideFileName = "zz_preflight_locallab_patience_override.tf"

// patient are the resource types for which OpenTofu waits until AWS says they are ready, for up to two hours. A local AWS
// that never says so would keep the person waiting that long, so the local copy waits a few minutes. A cache takes Floci 2.2.0
// almost two minutes, and a cluster a minute and a half where it looks for Docker (measured on 2026-12-26).
var patient = map[string]string{
	"aws_instance": "3m", "aws_rds_cluster": "3m", "aws_rds_cluster_instance": "3m",
	"aws_elasticache_replication_group": "6m", "aws_eks_cluster": "6m", "aws_eks_node_group": "6m",
}

// patienceOverrides is the override file for that, or nil when the bundle has none of them.
func patienceOverrides(files map[string][]byte) []byte {
	parts, _ := partsOf(files)
	var b bytes.Buffer
	for _, addr := range slices.Sorted(maps.Keys(parts)) {
		if typ, name, _ := strings.Cut(addr, "."); patient[typ] != "" {
			fmt.Fprintf(&b, "resource %q %q {\n  timeouts {\n    create = %q\n    delete = %q\n  }\n}\n\n", typ, name, patient[typ], patient[typ])
		}
	}
	if b.Len() == 0 {
		return nil
	}
	return append([]byte("# Written by Preflight's local lab. Local-only: how long to wait for the local AWS.\n"), b.Bytes()...)
}

const (
	triggerOverrideFileName = "zz_preflight_locallab_trigger_override.tf"
	triggerType             = "aws_lambda_event_source_mapping"
)

// triggerOverrides switches off what starts a function in the local copy. The function there is a stand-in that answers and does
// nothing (stubZip), so it would take each message off the queue before the person's own app could read it. One that reads a stream
// takes nothing away, and is off too, so that all of them are the same. The triggers of a function that runs linked code are switched on
// when it is ready (validate/pipeline/functions.go).
//
// A trigger of a stream also gets the size of a batch that it has on AWS: "Amazon Kinesis – Default 100." and "Amazon Simple Queue
// Service – Default 10." (AWS Lambda API Reference, API_CreateEventSourceMapping.html, fetched 2026-12-27) Floci 2.2.0 takes 10 for both
// (LambdaService) and asks a shard for one batch a second (KinesisEventSourcePoller), so a function would never catch up with a busy stream.
func triggerOverrides(files map[string][]byte) []byte {
	parts, _ := partsOf(files)
	var b bytes.Buffer
	for _, addr := range slices.Sorted(maps.Keys(parts)) {
		typ, name, _ := strings.Cut(addr, ".")
		if typ != triggerType {
			continue
		}
		size := ""
		if slices.ContainsFunc(parts[addr].needs, func(need string) bool { return strings.HasPrefix(need, "aws_kinesis_stream.") }) {
			size = "  batch_size = 100\n"
		}
		fmt.Fprintf(&b, "resource %q %q {\n  enabled = false\n%s}\n\n", typ, name, size)
	}
	if b.Len() == 0 {
		return nil
	}
	return append([]byte("# Written by Preflight's local lab. Local-only: a function that is not ready must not take messages from your app.\n"), b.Bytes()...)
}

// PhaseNotice is a sentence about the environment that a person has to know, and that is no fault of the design.
const PhaseNotice Phase = "notice"

// rulesTakeAll says that the rules of a gateway for devices choose nothing in the local copy, or "" when the bundle has none. filled
// are the values the lab gave, and the query of a rule is one of them.
func rulesTakeAll(files map[string][]byte, filled []FilledInput) string {
	_, labels := partsOf(files)
	var gateways []string
	query := ""
	for _, in := range filled {
		if !strings.HasPrefix(in.Address, "aws_iot_topic_rule.") || !strings.HasPrefix(in.Argument, "sql_") {
			continue
		}
		query = strings.Trim(in.Value, `"`)
		if name := cmp.Or(labels[in.NodeID], in.NodeID); !slices.Contains(gateways, name) {
			gateways = append(gateways, name)
		}
	}
	if len(gateways) == 0 {
		return ""
	}
	return "In the local environment each rule of " + listOf(gateways) + " passes on every message (" + query + "). The drawing does not say which message goes where, so a queue that is meant for failed messages gets all of them too. In the export as code you choose the messages for each rule."
}

// eventsFlow says what the lab chose for the events and messages that flow on their own, or "" when the bundle has none: the rules of
// a bus pass on every event, and a message that keeps failing moves on after a few tries. filled are the values the lab gave.
func eventsFlow(files map[string][]byte, filled []FilledInput, linked map[string]string) string {
	_, labels := partsOf(files)
	var buses, queues []string
	tries := ""
	add := func(to *[]string, in FilledInput) {
		if name := cmp.Or(labels[in.NodeID], in.NodeID); !slices.Contains(*to, name) {
			*to = append(*to, name)
		}
	}
	for _, in := range filled {
		switch {
		case strings.HasPrefix(in.Address, "aws_cloudwatch_event_bus.") && strings.HasSuffix(in.Argument, "_event_pattern"):
			add(&buses, in)
		case strings.HasPrefix(in.Address, "aws_sqs_queue.") && in.Argument == "max_receive_count":
			add(&queues, in)
			tries = in.Value
		}
	}
	rules := "each rule of " + listOf(buses) + " passes on every event (" + generate.EveryEvent + ")"
	moves := "a message in " + listOf(queues) + " that was received " + tries + " times and not deleted goes to the queue for failed ones"
	lost := ""
	if functions := functionsBehind(files, "aws_cloudwatch_event_target", linked); len(functions) > 0 {
		lost = " An event that goes to " + listOf(functions) + " does nothing there, because a function is only a stand-in."
	}
	switch {
	case len(buses) == 0 && len(queues) == 0:
		return ""
	case len(queues) == 0:
		return "In the local environment " + rules + "." + lost + " The drawing does not say which event goes where. In the export as code you choose the events for each rule."
	case len(buses) == 0:
		return "In the local environment " + moves + ". The drawing does not say after how many tries. In the export as code you choose the number."
	}
	return "In the local environment " + rules + ", and " + moves + "." + lost + " The drawing says neither which event goes where nor how many tries there are. In the export as code you choose both."
}

// triggersOff says that queues and streams start nothing in the local copy, or "" when the bundle has no trigger. A person who
// puts a message in one there would otherwise wait for a function that never runs.
func triggersOff(files map[string][]byte, linked map[string]string) string {
	functions := functionsBehind(files, triggerType, linked)
	if len(functions) == 0 {
		return ""
	}
	stay := ", and the messages stay where they are"
	if sharesWithLinked(files, linked) {
		stay = ""
	}
	return "No queue or stream starts " + listOf(functions) + " in the local environment. A function there is a stand-in that does nothing, so Preflight switches its trigger off" + stay + ". In the export as code the trigger is on."
}

// sharesWithLinked reports whether a queue or stream of a stand-in also starts a function with code of its own. That one may run, and
// then it takes the messages.
func sharesWithLinked(files map[string][]byte, linked map[string]string) bool {
	parts, _ := partsOf(files)
	mine, others := map[string]bool{}, map[string]bool{}
	for function, sources := range triggers(parts, triggerType) {
		to := others
		if _, ok := linked[function]; ok {
			to = mine
		}
		for _, s := range sources {
			to[s] = true
		}
	}
	for s := range mine {
		if others[s] {
			return true
		}
	}
	return false
}

// functionsBehind are the functions that resources of a type lead to, by the names the person gave them. linked are the functions with
// code of their own, by canvas node, which are left out: whether those run is not known yet, and is said when it is.
func functionsBehind(files map[string][]byte, typ string, linked map[string]string) []string {
	parts, labels := partsOf(files)
	var functions []string
	for _, addr := range slices.Sorted(maps.Keys(parts)) {
		if !strings.HasPrefix(addr, typ+".") {
			continue
		}
		for _, need := range parts[addr].needs {
			node := parts[need].node
			if _, ok := linked[node]; ok {
				continue
			}
			if name := cmp.Or(labels[node], node); strings.HasPrefix(need, "aws_lambda_function.") && !slices.Contains(functions, name) {
				functions = append(functions, name)
			}
		}
	}
	return functions
}
