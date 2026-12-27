package generate

// The wiring plan (PC-169): which environment variables each linked app container is started
// with so that it reaches the local infrastructure with no glue config. It is a pure function
// of the design, the apply outputs and the in-network Floci address. Nothing here reads the
// process environment, so a real credential cannot get in by accident.
//
// Rules:
//
//   - Scoped by edges. An app is told about a resource only if the design has an edge FROM the
//     app's box TO that resource (depends_on, routes_to, reads/writes or authenticates_via), or
//     an edge that carries data from a queue, stream, table, bucket, database or secret to the app: an arrow shows where
//     data goes, and the app asks those for it. Any other edge into the app, or no edge, means no
//     variable. This is information scoping: all of Floci is reachable on one in-network address,
//     so it limits what an app is TOLD, not what the network would let it reach.
//   - Predictable names: PREFLIGHT_<KIND>_<LABEL>_<FIELD> from the box's label, for example
//     PREFLIGHT_QUEUE_JOBS_URL. Two boxes that would get the same name are told apart by a
//     numeric suffix in node-ID order. The user can rename any variable (app_link.env_map); the
//     app then receives both names.
//   - Always, and only with dummy values: AWS_ENDPOINT_URL (the in-network Floci address),
//     AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY (Floci's dummy keys), and the region.
//   - URLs Floci reports as http://localhost:4566/... are rewritten to the address the
//     container can actually reach.

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"preflight/core"
)

// Floci's dummy credentials. The same two values the local lab (validate/locallab) uses; they are
// repeated here, not imported, because generate may not depend on validate/. A test pins them
// to the lab's constants' shape (non-empty, "test").
const (
	DummyAccessKeyID     = "test"
	DummySecretAccessKey = "test"
)

// WiringEnv is where the local environment can be reached from inside the Docker network.
type WiringEnv struct {
	// Endpoint is Floci's address as an app container sees it, e.g. "http://floci:4566".
	Endpoint string
	Region   string
}

// WiredVar is one environment variable for one app container.
type WiredVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Secret hides Value from the inspector. It is still injected.
	Secret bool `json:"secret,omitempty"`
	// Source says where the value came from: "endpoint", "credentials", "region", or the
	// canvas node it describes (a node ID).
	Source string `json:"source"`
	// Alias is the name the app asked for in env_map; the same value is injected under it too.
	Alias string `json:"alias,omitempty"`
	// Pending is true in a preview made before the environment exists: the name is known from the
	// design, the value only after apply. A pending variable is never injected.
	Pending bool `json:"pending,omitempty"`
}

// AppWiring is everything one app container is started with.
type AppWiring struct {
	NodeID string     `json:"nodeId"`
	Vars   []WiredVar `json:"vars"`
	// UnusedMappings are env_map keys that matched no variable this plan produced: usually a
	// resource the app has no edge to, or one that has not been applied yet. Reported, not an error.
	UnusedMappings []string `json:"unusedMappings,omitempty"`
	// Unreachable names resources the app has an edge to that have no value to inject (nothing
	// was output for them), so the app is not told about them; one line each, in plain words.
	Unreachable []string `json:"unreachable,omitempty"`
	// Warnings are things worth knowing about how this app will reach the environment, such as an
	// address the container cannot use. Set by the caller that knows the endpoint's setting.
	Warnings []string `json:"warnings,omitempty"`
}

// OutputValues parses `tofu output -json` values (name -> JSON value) into strings.
func OutputValues(outputs map[string]json.RawMessage) map[string]string {
	out := make(map[string]string, len(outputs))
	for k, raw := range outputs {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			out[k] = s
			continue
		}
		var n json.Number
		if json.Unmarshal(raw, &n) == nil {
			out[k] = n.String()
		}
	}
	return out
}

// kindOf names a resource type's role in a variable name, and fieldOf each output attribute.
var (
	wireKind = map[string]string{
		"aws_sqs_queue": "QUEUE", "aws_dynamodb_table": "TABLE", "aws_db_instance": "DB",
		"aws_lambda_function": "FUNCTION", "aws_lb": "LB", "aws_rds_cluster": "DB", "aws_s3_bucket": "BUCKET",
		streamService: "STREAM", "aws_sns_topic": "TOPIC", "aws_cloudwatch_event_bus": "BUS", "aws_secretsmanager_secret": "SECRET",
	}
	wireField = map[string]string{
		"url": "URL", "name": "NAME", "address": "HOST", "port": "PORT", "function_name": "NAME", "dns_name": "HOST", "endpoint": "HOST", "bucket": "NAME", "arn": "ARN",
	}
	// askedFor are the kinds an app asks for their data: it opens the connection, whichever way the data goes.
	askedFor = map[string]bool{"QUEUE": true, "TABLE": true, "DB": true, "BUCKET": true, "STREAM": true, "SECRET": true}
	nonName  = regexp.MustCompile(`[^A-Z0-9]+`)
)

func upperSnake(s string) string {
	u := strings.Trim(nonName.ReplaceAllString(strings.ToUpper(s), "_"), "_")
	if u == "" {
		return "X"
	}
	return u
}

// reachableEdge reports whether an edge of this type means "the app uses the target".
func reachableEdge(t core.EdgeType) bool {
	switch t {
	case core.EdgeTypeDependsOn, core.EdgeTypeRoutesTo, core.EdgeTypeReadsWrites, core.EdgeTypeAuthenticatesVia:
		return true
	}
	return false
}

// carriesData reports whether an edge of this type shows data going from one end to the other.
func carriesData(t core.EdgeType) bool {
	return t == core.EdgeTypeRoutesTo || t == core.EdgeTypeReadsWrites
}

// PlanWiring computes the wiring of every linked app in doc. bundle supplies the node ->
// resource address map the outputs are matched through; outputs are the apply outputs
// (OutputValues). A nil outputs map means "not applied yet": the plan is a PREVIEW, every
// variable the design will produce is listed with Pending set and no value. An app with no
// link gets no entry. The result is sorted by node ID, and each
// app's variables by name (NFR-1).
func PlanWiring(doc core.CanvasDocument, bundle Bundle, outputs map[string]string, env WiringEnv) []AppWiring {
	byID := make(map[string]core.CanvasNode, len(doc.Nodes))
	for _, n := range doc.Nodes {
		byID[n.ID] = n
	}
	region := env.Region
	if region == "" {
		region = "us-east-1"
	}

	// Assign every resource's variable names once, in node-ID order, so a collision resolves the
	// same way for every app and every run.
	type resVar struct {
		name, value string
		pending     bool
	}
	perNode := map[string][]resVar{}
	unreachable := map[string]string{}
	ids := make([]string, 0, len(bundle.Addresses))
	for id := range bundle.Addresses {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	taken := map[string]bool{}
	for _, id := range ids {
		addr := bundle.Addresses[id]
		typ, name, _ := strings.Cut(addr, ".")
		kind, ok := wireKind[typ]
		if !ok {
			continue
		}
		label := upperSnake(byID[id].Label)
		if byID[id].Label == "" {
			label = upperSnake(id)
		}
		prefix := "PREFLIGHT_" + kind + "_" + label
		for n := 2; ; n++ { // the suffix goes on the label, so all of one box's variables agree
			clash := false
			for _, f := range wireField {
				if taken[prefix+"_"+f] {
					clash = true
				}
			}
			if !clash {
				break
			}
			prefix = fmt.Sprintf("PREFLIGHT_%s_%s_%d", kind, label, n)
		}
		outPrefix := strings.TrimPrefix(typ, "aws_") + "_" + name + "_"
		var vars []resVar
		for _, attr := range outputAttrs[typ] {
			v, have := outputs[outPrefix+attr]
			if outputs == nil {
				field := wireField[attr]
				vars = append(vars, resVar{prefix + "_" + field, "", true})
				taken[prefix+"_"+field] = true
				continue
			}
			if !have || v == "" {
				continue
			}
			if attr == "url" || attr == "dns_name" {
				v = reachableURL(v, env.Endpoint)
			}
			field := wireField[attr]
			vars = append(vars, resVar{prefix + "_" + field, v, false})
			taken[prefix+"_"+field] = true
		}
		if len(vars) == 0 && outputs != nil {
			unreachable[id] = fmt.Sprintf("%s (%s) has no value yet: it was not applied or exposes nothing to an app", byID[id].Label, kind)
		}
		perNode[id] = vars
	}

	var out []AppWiring
	nodes := append([]core.CanvasNode(nil), doc.Nodes...)
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	for _, app := range nodes {
		if app.AppLink == nil {
			continue
		}
		w := AppWiring{NodeID: app.ID, Vars: []WiredVar{
			{Name: "AWS_ENDPOINT_URL", Value: env.Endpoint, Source: "endpoint"},
			{Name: "AWS_ACCESS_KEY_ID", Value: DummyAccessKeyID, Source: "credentials"},
			{Name: "AWS_SECRET_ACCESS_KEY", Value: DummySecretAccessKey, Secret: true, Source: "credentials"},
			{Name: "AWS_REGION", Value: region, Source: "region"},
			{Name: "AWS_DEFAULT_REGION", Value: region, Source: "region"},
		}}
		targets := map[string]bool{}
		for _, e := range doc.Edges {
			if e.From == app.ID && reachableEdge(e.Type) && e.To != app.ID {
				targets[e.To] = true
			}
			if typ, _, _ := strings.Cut(bundle.Addresses[e.From], "."); e.To == app.ID && carriesData(e.Type) && askedFor[wireKind[typ]] {
				targets[e.From] = true
			}
		}
		tids := make([]string, 0, len(targets))
		for id := range targets {
			tids = append(tids, id)
		}
		sort.Strings(tids)
		for _, id := range tids {
			for _, v := range perNode[id] {
				w.Vars = append(w.Vars, WiredVar{Name: v.name, Value: v.value, Source: id, Pending: v.pending})
			}
			if msg, ok := unreachable[id]; ok {
				w.Unreachable = append(w.Unreachable, msg)
			}
		}

		// The user's renames: the app gets both names.
		used := map[string]bool{}
		for i := range w.Vars {
			if alias, ok := app.AppLink.EnvMap[w.Vars[i].Name]; ok {
				w.Vars[i].Alias = alias
				used[w.Vars[i].Name] = true
			}
		}
		for k := range app.AppLink.EnvMap {
			if !used[k] {
				w.UnusedMappings = append(w.UnusedMappings, k)
			}
		}
		sort.Strings(w.UnusedMappings)
		sort.SliceStable(w.Vars, func(i, j int) bool { return w.Vars[i].Name < w.Vars[j].Name })
		sort.Strings(w.Unreachable)
		out = append(out, w)
	}
	return out
}

// reachableURL rewrites the scheme and host of a URL Floci reported (http://localhost:4566/...)
// to endpoint, keeping the path and query. A value that is not a URL (a DNS name) is returned
// unchanged, and so is any value when there is no endpoint to rewrite to.
func reachableURL(v, endpoint string) string {
	e, err := url.Parse(endpoint)
	if err != nil || e.Host == "" {
		return v
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return v
	}
	u.Scheme, u.Host = e.Scheme, e.Host
	return u.String()
}

// ContainerEnv flattens an app's wiring into the NAME=VALUE list the container is started with:
// every variable, plus each alias carrying the same value. Sorted, so it is deterministic.
func (w AppWiring) ContainerEnv() []string {
	var out []string
	for _, v := range w.Vars {
		if v.Pending {
			continue // a preview variable has no value to inject
		}
		out = append(out, v.Name+"="+v.Value)
		if v.Alias != "" {
			out = append(out, v.Alias+"="+v.Value)
		}
	}
	sort.Strings(out)
	return out
}
