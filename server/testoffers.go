package server

// What a test of each declared journey would send into the local environment, filled in, so that a person only has to press
// "Test" (GET /sessions/{id}/journeys/live). Nothing is sent from here.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"preflight/core"
	"preflight/generate"
)

// TestOffer is one declared journey and what a test of it would send.
type TestOffer struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Path []string `json:"path"`
	// Kind is what goes in: a request, a message, or none when this path cannot be tested. WhyNot says why then.
	Kind     string `json:"kind" jsonschema:"enum=request,enum=message,enum=none"`
	NodeID   string `json:"node_id,omitempty"` // the part it goes into
	NodeName string `json:"node_name,omitempty"`
	WhyNot   string `json:"why_not,omitempty"`
	// TopicLabel is what Topic of the message is for this part, or "" when it has none.
	TopicLabel string `json:"topic_label,omitempty"`
	// Note is what a person has to know or do before, in the words of the sample it comes from.
	Note string   `json:"note,omitempty"`
	Send LiveSend `json:"send"`
	// From is where Send comes from: the last test, the sample code, or a plain guess.
	From string `json:"from" jsonschema:"enum=last,enum=sample,enum=default"`
	// Sample is what the sample code comes with, when Send is something else.
	Sample *LiveSend `json:"sample,omitempty"`
}

// TestOffers is the answer of GET /sessions/{id}/journeys/live.
type TestOffers struct {
	Offers []TestOffer `json:"offers"`
}

const entryNone = "none"

// topicLabels are the parts whose messages also need a place inside the part.
var topicLabels = map[string]string{"aws_iot_topic_rule": "MQTT topic", "aws_s3_bucket": "Object key", "aws_cloudwatch_event_bus": "Detail type"}

// Limits of what one test sends. The runner has its own; these are asked first.
const (
	maxTestMessages = 20
	maxTestText     = 64 << 10 // bytes of a body or of one message
	maxTestTopic    = 1024     // the longest key of an object in S3
	maxTestSource   = 256
)

func checkSend(s LiveSend) error {
	switch {
	case len(s.Messages) > maxTestMessages:
		return fmt.Errorf("a test sends at most %d messages", maxTestMessages)
	case len(s.Body) > maxTestText || slices.ContainsFunc(s.Messages, func(m string) bool { return len(m) > maxTestText }):
		return fmt.Errorf("a body or a message has at most %d KB", maxTestText>>10)
	case len(s.Topic) > maxTestTopic || len(s.Source) > maxTestSource:
		return fmt.Errorf("the topic has at most %d characters and the source at most %d", maxTestTopic, maxTestSource)
	case len(s.Path) > 512:
		return errors.New("the path has at most 512 characters")
	}
	return nil
}

// fits reports whether s can be sent into a part that takes this kind.
func (s LiveSend) fits(kind generate.EntryKind, topicLabel string) bool {
	if kind == generate.EntryRequest {
		return len(s.Messages) == 0 && s.Method != "" && strings.HasPrefix(s.Path, "/")
	}
	return len(s.Messages) > 0 && s.Method == "" && (topicLabel == "" || s.Topic != "")
}

func defaultSend(kind generate.EntryKind, topicLabel string) LiveSend {
	if kind != generate.EntryMessage {
		return LiveSend{Method: "GET", Path: "/"}
	}
	s := LiveSend{Messages: []string{`{"test": true}`}}
	if topicLabel != "" {
		s.Topic = "test"
	}
	if topicLabel == "Detail type" { // an event has to say who sent it
		s.Source = "test"
	}
	return s
}

// localDesign is the design that was last given to the runner, and the code made from it. After a restart of this process they
// come from what is stored. ok is false when there is none, or none that can still be built.
func (s *Store) localDesign(sessionID string) (doc core.CanvasDocument, bundle generate.Bundle, ok bool) {
	ls := s.local().session(sessionID)
	ls.mu.Lock()
	doc, bundle = ls.doc, ls.bundle
	ls.mu.Unlock()
	if len(doc.Nodes) > 0 {
		return doc, bundle, true
	}
	raw, there := s.getSetting(localDesignKey + sessionID)
	if !there || json.Unmarshal([]byte(raw), &doc) != nil {
		return doc, bundle, false
	}
	problems, bundle, err := GateLocalDesign(doc)
	if err != nil || len(problems) > 0 {
		return doc, bundle, false
	}
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if len(ls.doc.Nodes) == 0 { // no build began in the meantime
		ls.doc, ls.bundle = doc, bundle
	}
	return ls.doc, ls.bundle, true
}

// lastSent is what the newest test of each journey sent. Records from before that was kept have nothing.
func (s *Store) lastSent(sessionID string) map[string]LiveSend {
	out := map[string]LiveSend{}
	for _, r := range s.LocalRecords(sessionID, "journey") {
		var j struct {
			JourneyID string    `json:"journeyId"`
			Request   *LiveSend `json:"request"`
		}
		if json.Unmarshal(r.Payload, &j) == nil && j.Request != nil {
			out[j.JourneyID] = *j.Request
		}
	}
	return out
}

// sampleTest finds the test for a journey among the samples whose code is linked to one of these parts.
func sampleTest(samples []SampleApp, doc core.CanvasDocument, parts []string, journey string, kind generate.EntryKind, topicLabel string) (SampleTest, bool) {
	folders := map[string]string{}
	for _, n := range doc.Nodes {
		if n.AppLink != nil && n.AppLink.Source.Kind == "local" {
			folders[n.ID] = filepath.Clean(n.AppLink.Source.Path)
		}
	}
	for _, part := range parts {
		for _, s := range samples {
			if folders[part] == "" || folders[part] != s.Parts[0].AppLink.Source.Path {
				continue
			}
			for _, t := range s.Tests {
				if t.Path == journey && t.Send.fits(kind, topicLabel) {
					return t, true
				}
			}
		}
	}
	return SampleTest{}, false
}

// pathParts are the parts of a path, also those that stand beside each other.
func pathParts(path []string) (parts []string) {
	for _, group := range path {
		for member := range strings.SplitSeq(group, core.JourneyParallelSeparator) {
			parts = append(parts, strings.TrimSpace(member))
		}
	}
	return parts
}

// TestOffersFor says for each journey that a version declares, in their order, what a test of it would send and where that goes in.
// samplesDir is the folder with the code that comes with Preflight.
func (s *Store) TestOffersFor(sessionID string, version int, samplesDir string) (TestOffers, error) {
	stored, ok, err := s.GetVersion(sessionID, version)
	if err != nil {
		return TestOffers{}, err
	}
	if !ok {
		return TestOffers{}, newAPIError(http.StatusNotFound, "version_not_found", "no version %d for session %s", version, sessionID)
	}
	out := TestOffers{Offers: []TestOffer{}}
	if len(stored.Workload.Journeys) == 0 {
		return out, nil
	}
	doc, bundle, built := s.localDesign(sessionID)
	last := s.lastSent(sessionID)
	samples, _ := ReadSamples(samplesDir) // what is wrong with one is in the log since GET /samples
	names, takesCode := map[string]string{}, map[string]bool{}
	for _, n := range doc.Nodes {
		names[n.ID] = n.Label
		takesCode[n.ID] = n.Type == core.NodeTypeCompute || n.Type == core.NodeTypeContainerWorkload
	}
	for _, j := range stored.Workload.Journeys {
		o := TestOffer{ID: j.ID, Name: j.Name, Path: j.Path, Kind: entryNone, Send: defaultSend("", ""), From: "default"}
		if o.Name == "" {
			o.Name = j.ID
		}
		if o.Path == nil {
			o.Path = []string{}
		}
		if !built {
			o.WhyNot = "Build this design on your computer first. Then its paths can be tested."
			out.Offers = append(out.Offers, o)
			continue
		}
		node, kind, ok := generate.TestEntry(j.Path, doc, bundle)
		if !ok {
			o.WhyNot = "Nothing on this path can take a test on your computer."
			if slices.ContainsFunc(pathParts(j.Path), func(part string) bool { return takesCode[part] }) {
				o.WhyNot += " Link code to one of its parts, and build again."
			}
			out.Offers = append(out.Offers, o)
			continue
		}
		typ, _, _ := strings.Cut(bundle.Addresses[node], ".")
		o.Kind, o.NodeID, o.NodeName = string(kind), node, names[node]
		parts := []string{node}
		if kind == generate.EntryMessage { // what the code behind the part can read
			o.TopicLabel = topicLabels[typ]
			parts = append(parts, pathParts(j.Path)...)
		}
		o.Send = defaultSend(kind, o.TopicLabel)
		test, hasSample := sampleTest(samples, doc, parts, j.ID, kind, o.TopicLabel)
		if hasSample {
			o.Send, o.Note, o.From = test.Send, test.Note, "sample"
		}
		// The guess that was sent before the sample code was linked is not worth more than what comes with that code.
		if was, ok := last[j.ID]; ok && was.fits(kind, o.TopicLabel) && !(hasSample && reflect.DeepEqual(was, defaultSend(kind, o.TopicLabel))) {
			if hasSample && !reflect.DeepEqual(was, test.Send) {
				o.Sample = &test.Send
			}
			o.Send, o.From = was, "last"
		}
		out.Offers = append(out.Offers, o)
	}
	return out, nil
}

// TestOffersHandler serves GET /sessions/{id}/journeys/live?version=N.
func TestOffersHandler(store *Store, samplesDir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		version, err := strconv.Atoi(r.URL.Query().Get("version"))
		if err != nil || version < 1 {
			writeError(w, newAPIError(http.StatusBadRequest, "invalid_request_body", "version has to be the number of a version of this design"))
			return
		}
		offers, err := store.TestOffersFor(r.PathValue("id"), version, samplesDir)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, offers)
	}
}

// liveJourneysAPI describes both routes: what would be sent, and sending it.
func liveJourneysAPI() map[string]any {
	failed := func(description string) map[string]any { return jsonAnswer(description, reflectSchema(errorBody{})) }
	return map[string]any{
		"get": map[string]any{
			"summary": "What a test of each declared journey would send, filled in",
			"description": "One offer for each journey of the version, in their order. A test goes into the first part of the path that runs or holds something on this computer: a request to linked code, or messages to a gateway for devices, a stream, a queue, a topic, an event bus or a bucket. " +
				"from says where send comes from: last is what was sent the last time, sample comes with the sample code that is linked, and default is a plain guess, to be looked at first. sample is what comes with the sample code when something else was sent the last time. kind none is a path that cannot be tested, and why_not says why.",
			"parameters": []any{sessionParameter(), map[string]any{"name": "version", "in": "query", "required": true, "schema": map[string]any{"type": "integer"}, "description": "Version number."}},
			"responses": map[string]any{
				"200": jsonAnswer("The offers. An empty list when the version declares no journeys", reflectSchema(TestOffers{})),
				"400": failed("version is missing or is no number (error_code: invalid_request_body)"),
				"404": failed("No such version of this session (error_code: version_not_found)"),
			},
		},
		"post": map[string]any{
			"summary": "Test declared journeys on the local environment",
			"description": "Sends a request, or messages when there are any, into the local environment and follows the journey hop by hop. Next to each hop is what the design says about it, and whether the two agree; neither is preferred. " +
				"outcome is passed, stopped or unclear, says is the same in one sentence, and culprit is the part that is the cause when it stopped. A hop that nothing here can show is cant_test_locally, neither good nor bad, and one behind a hop that failed has notReached. " +
				"{{now_ms}} and {{uuid}} in a body or a message stand for the time in milliseconds and for a new ID. Port 0 is the first port that the app EXPOSEs. A test that stops is still a 200. Without a runner the answer is 503 too (error_code: runner_unavailable). " +
				fmt.Sprintf("Sizes: %d messages, %d KB for a body or a message.", maxTestMessages, maxTestText>>10),
			"parameters":  []any{sessionParameter()},
			"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": reflectSchema(LiveJourneysRequest{})}}},
			"responses": map[string]any{
				"200": jsonAnswer("The journeys were tested", reflectSchema(LiveJourneysReport{})),
				"400": failed("Not JSON of this shape, no journey, or too much to send (error_code: invalid_request_body)"),
				"404": failed("No such version of this session (error_code: version_not_found)"),
				"422": failed("The version does not declare this journey (error_code: unknown_journey), or the runner could not start the test and says why (error_code: journeys_not_run)"),
				"502": failed("The answer of the runner could not be read (error_code: runner_error), or was not typed as observed and functional (error_code: result_not_functional)"),
				"504": failed("The runner took too long (error_code: runner_slow)"),
			},
		},
	}
}
