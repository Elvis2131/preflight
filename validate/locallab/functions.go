package locallab

// The code that a person linked to a function. In the local copy such a function is made from the image of that code and not from the
// stand-in (stubZip), so that a server that can run functions runs it (validate/pipeline/functions.go asks the server). "If the deployment
// package is a container image, then you set the package type to Image. For a container image, the code property must include the URI of a
// container image in the Amazon ECR registry. You do not need to specify the handler and runtime properties." (AWS Lambda API Reference,
// API_CreateFunction.html, fetched 2026-12-27) A local AWS takes the tag of an image on this computer there.

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"preflight/generate"
)

// FunctionType is the resource type of a function.
const FunctionType = "aws_lambda_function"

const functionOverrideFileName = "zz_preflight_locallab_function_override.tf"

// functionSettings are the values of every function that runs linked code. The drawing states neither, and what AWS gives without them, 3
// seconds and 128 MB, is short for the first start of an image.
var functionSettings = [][2]string{{"timeout", "30"}, {"memory_size", strconv.Itoa(FunctionMemoryMB)}}

const FunctionMemoryMB = 512

// functionOverrides is the override file that makes each function of images (canvas node -> image) from its image, and the entries to
// report. The export stays as it is. The image need not be there yet: nothing looks for it before the function is called.
func functionOverrides(images, addresses map[string]string) ([]byte, []FilledInput) {
	var b bytes.Buffer
	var filled []FilledInput
	for _, node := range slices.Sorted(maps.Keys(images)) {
		typ, name, _ := strings.Cut(addresses[node], ".")
		if typ != FunctionType {
			continue
		}
		set := append([][2]string{{"package_type", `"Image"`}, {"image_uri", fmt.Sprintf("%q", images[node])}}, functionSettings...)
		fmt.Fprintf(&b, "resource %q %q {\n", typ, name)
		for _, kv := range set {
			fmt.Fprintf(&b, "  %s = %s\n", kv[0], kv[1])
			filled = append(filled, FilledInput{Variable: "(local override)", Address: addresses[node], NodeID: node, Argument: kv[0], Value: kv[1], Provenance: "assumed"})
		}
		b.WriteString("  filename = null\n  handler = null\n  runtime = null\n}\n\n")
	}
	if b.Len() == 0 {
		return nil, nil
	}
	return append([]byte("# Written by Preflight's local lab. Local-only: a function with linked code is made from the image of that code.\n"), b.Bytes()...), filled
}

// Triggers says for each function of the bundle which queues and streams start it, by canvas node and in a stable order.
func Triggers(b generate.Bundle) map[string][]string {
	parts, _ := partsOf(b.Files)
	return triggers(parts, triggerType)
}

// EventRules says for each function of the bundle which event buses pass their events on to it, by canvas node and in a stable order.
// Such a rule has no switch of its own in the local copy: it is on from the start.
func EventRules(b generate.Bundle) map[string][]string {
	parts, _ := partsOf(b.Files)
	return triggers(parts, "aws_cloudwatch_event_target")
}

// PassesOn says for each bus and IoT Core of the bundle which parts its rules send to, by canvas node and in a stable order. The code has
// nothing of that kind for a topic or a bucket (generate/named.go and storage.go), so one of those is never in it.
func PassesOn(b generate.Bundle) map[string][]string {
	parts, _ := partsOf(b.Files)
	out := map[string][]string{}
	for addr, p := range parts {
		typ, _, _ := strings.Cut(addr, ".")
		from := p.node // a rule of IoT Core stands with the part that it is of
		if typ == "aws_cloudwatch_event_target" {
			from = ""
			for _, need := range p.needs {
				if strings.HasPrefix(need, "aws_cloudwatch_event_bus.") {
					from = parts[need].node
				}
			}
		} else if typ != "aws_iot_topic_rule" {
			continue
		}
		for _, need := range p.needs {
			if to := parts[need].node; from != "" && to != "" && to != from && !strings.HasPrefix(need, "aws_iam_") {
				out[from] = append(out[from], to)
			}
		}
	}
	for from, all := range out {
		slices.Sort(all)
		out[from] = slices.Compact(all)
	}
	return out
}

// triggers says what the resources of a type join to each function.
func triggers(parts map[string]part, typ string) map[string][]string {
	out := map[string][]string{}
	for _, addr := range slices.Sorted(maps.Keys(parts)) {
		if !strings.HasPrefix(addr, typ+".") {
			continue
		}
		var functions, sources []string
		for _, need := range parts[addr].needs {
			switch node := parts[need].node; {
			case node == "":
			case strings.HasPrefix(need, FunctionType+"."):
				functions = append(functions, node)
			default:
				sources = append(sources, node)
			}
		}
		for _, f := range functions {
			out[f] = append(out[f], sources...)
		}
	}
	for f, sources := range out {
		slices.Sort(sources)
		out[f] = slices.Compact(sources)
	}
	return out
}
