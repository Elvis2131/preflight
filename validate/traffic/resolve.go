package traffic

import (
	"maps"
	"slices"
	"strings"

	"preflight/core"
)

// typesOf are the parts of a drawing that a service of a call can be, by their Terraform type or, where the canvas has none, by the ID of
// the service.
var typesOf = map[string]string{
	"sqs": "aws_sqs_queue", "dynamodb": "aws_dynamodb_table", "kinesis": "aws_kinesis_stream", "sns": "aws_sns_topic",
	"events": "aws_cloudwatch_event_bus", "secretsmanager": "aws_secretsmanager_secret", "s3": "aws_s3_bucket", "lambda": "aws_lambda_function",
	"states": "aws_sfn_state_machine", "firehose": "aws_kinesis_firehose_delivery_stream", "iotdata": "aws_service:iot-core",
}

// nameIn is the attribute of the apply outputs that has the name of a resource, and what stands before the name in it.
var nameIn = map[string]struct{ attribute, before string }{
	"aws_sqs_queue": {"url", "/"}, "aws_dynamodb_table": {"name", ""}, "aws_kinesis_stream": {"name", ""}, "aws_sns_topic": {"arn", ":"},
	"aws_cloudwatch_event_bus": {"name", ""}, "aws_secretsmanager_secret": {"name", ""}, "aws_s3_bucket": {"bucket", ""}, "aws_lambda_function": {"function_name", ""},
}

// Resolver finds the canvas node that a call is about.
type Resolver struct {
	types map[string]string          // canvas node to its type
	names map[string]string          // canvas node to its name in the local AWS, where that is known
	joins map[string]map[string]bool // canvas node to those it has an arrow from or to
}

// NewResolver makes the resolver of a design. addresses are generate.Bundle.Addresses, and outputs the apply outputs as
// generate.OutputValues gives them.
func NewResolver(doc core.CanvasDocument, addresses, outputs map[string]string) *Resolver {
	r := &Resolver{types: map[string]string{}, names: map[string]string{}, joins: map[string]map[string]bool{}}
	for _, n := range doc.Nodes {
		typ, name, ok := strings.Cut(addresses[n.ID], ".")
		if !ok {
			r.types[n.ID] = n.ServiceID
			continue
		}
		if typ == "aws_iot_topic_rule" { // what the gateway for devices is made of
			typ = typesOf["iotdata"]
		}
		r.types[n.ID] = typ
		if in, ok := nameIn[typ]; ok {
			value := outputs[strings.TrimPrefix(typ, "aws_")+"_"+name+"_"+in.attribute]
			if in.before != "" {
				value = lastPart(value, in.before)
			}
			if value != "" {
				r.names[n.ID] = value
			}
		}
	}
	for _, e := range doc.Edges {
		for _, ends := range [][2]string{{e.From, e.To}, {e.To, e.From}} {
			if r.joins[ends[0]] == nil {
				r.joins[ends[0]] = map[string]bool{}
			}
			r.joins[ends[0]][ends[1]] = true
		}
	}
	return r
}

// Names are the canvas nodes of one type with their names in the local AWS.
func (r *Resolver) Names(typ string) map[string]string {
	out := map[string]string{}
	for node, name := range r.names {
		if r.types[node] == typ {
			out[node] = name
		}
	}
	return out
}

// Node is the canvas node that a call of from to a service is about, or "" when that is not known. A call that names nothing, or something
// where the design has no names to compare it with, is about the one part of that service that from has an arrow from or to, if there is
// exactly one.
func (r *Resolver) Node(from, service, resource string) string {
	if r == nil || typesOf[service] == "" {
		return ""
	}
	var joined []string
	unnamed := true // no part of this service has a name that is known
	for _, node := range slices.Sorted(maps.Keys(r.types)) {
		if r.types[node] != typesOf[service] {
			continue
		}
		name, known := r.names[node]
		if known && name == resource {
			return node
		}
		unnamed = unnamed && !known
		if r.joins[from][node] {
			joined = append(joined, node)
		}
	}
	if len(joined) == 1 && (resource == "" || unnamed) {
		return joined[0]
	}
	return ""
}

func sortedNames(o obj) []string { return slices.Sorted(maps.Keys(o)) }
