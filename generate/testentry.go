package generate

// Where a test of a traffic path goes in (PC-172). The parts in front of the first one that runs or holds something, a load balancer or a
// name in DNS, are only configuration on a local environment, so a test goes past them and says so.

import (
	"strings"

	"preflight/core"
)

// EntryKind is what a test sends.
type EntryKind string

const (
	EntryRequest EntryKind = "request" // an HTTP request to linked code
	EntryMessage EntryKind = "message" // a message to a gateway for devices, a stream, a queue, a topic, an event bus or a bucket
)

// takesMessages are the resource types that a message can be put into.
var takesMessages = map[string]bool{
	"aws_iot_topic_rule": true, streamService: true, "aws_sqs_queue": true, "aws_sns_topic": true, "aws_cloudwatch_event_bus": true, "aws_s3_bucket": true,
}

// TestEntry is the first part of a path that a test can be sent into, and what it is sent. ok is false when the path has none, and for a
// path whose last part it would be, because there is nothing to follow then. That does not hold for linked code: it can answer.
func TestEntry(path []string, doc core.CanvasDocument, bundle Bundle) (node string, kind EntryKind, ok bool) {
	linked := map[string]bool{}
	for _, n := range doc.Nodes {
		linked[n.ID] = n.AppLink != nil
	}
	for i, group := range path {
		for member := range strings.SplitSeq(group, core.JourneyParallelSeparator) {
			member = strings.TrimSpace(member)
			typ, _, _ := strings.Cut(bundle.Addresses[member], ".")
			switch {
			case linked[member]:
				return member, EntryRequest, true
			case takesMessages[typ] && i < len(path)-1:
				return member, EntryMessage, true
			}
		}
	}
	return "", "", false
}
