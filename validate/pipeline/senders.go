package pipeline

// What a test sends into a part of the local AWS: messages, over plain net/http, with the dummy keys, to the address that has passed the
// guard. The requests are those of the API references of AWS, all fetched on 2026-12-27:
//
//   - https://docs.aws.amazon.com/iot/latest/apireference/API_iotdata_Publish.html: "POST /topics/topic", with the message as the body.
//   - https://docs.aws.amazon.com/kinesis/latest/APIReference/API_PutRecord.html: "Data: The data blob to put into the record, which is
//     base64-encoded when the blob is serialized", and a partition key of at most 256 characters.
//   - https://docs.aws.amazon.com/AWSSimpleQueueService/latest/APIReference/API_SendMessage.html
//   - https://docs.aws.amazon.com/sns/latest/api/API_Publish.html
//   - https://docs.aws.amazon.com/eventbridge/latest/APIReference/API_PutEvents.html: "Detail, DetailType, and Source are required", and
//     Detail is "A valid JSON object". An entry that is refused comes back with status 200 and an ErrorCode.
//   - https://docs.aws.amazon.com/AmazonS3/latest/API/API_PutObject.html

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"preflight/validate/journeyrun"
	"preflight/validate/locallab"
)

const (
	maxMessages     = 50
	maxMessageBytes = 256 << 10 // all messages of a test together
	sendLimit       = 15 * time.Second
	invokeLimit     = 60 * time.Second // the first start of a function can take long, and it may run for 30 seconds (locallab)
)

// The types that a test can put a message into (generate.TestEntry).
const (
	typeIoT    = "aws_iot_topic_rule"
	typeStream = "aws_kinesis_stream"
	typeQueue  = "aws_sqs_queue"
	typeTopic  = "aws_sns_topic"
	typeBus    = "aws_cloudwatch_event_bus"
	typeBucket = "aws_s3_bucket"
)

// messagesOf are the messages of a test. One that has only a body has that as its message.
func messagesOf(r journeyrun.Request) []string {
	if len(r.Messages) == 0 && r.Body != "" {
		return []string{r.Body}
	}
	return r.Messages
}

// validMessages checks everything that is to be sent into a part of the type typ, before the first message is. The rest is for the
// service to say.
func validMessages(typ, name string, r journeyrun.Request) error {
	all, size := messagesOf(r), 0
	switch {
	case len(all) == 0:
		return fmt.Errorf("there is no message to send into %s", name)
	case len(all) > maxMessages:
		return fmt.Errorf("a test sends at most %d messages, and these are %d", maxMessages, len(all))
	}
	for _, m := range all {
		size += len(m)
	}
	if size > maxMessageBytes {
		return errors.New("the messages of a test may have 256 KB together, and these have more")
	}
	fill := (&filler{}).next()
	topic, source := fill(r.Topic), fill(r.Source)
	if bad := func(c rune) bool { return c < ' ' || c == 0x7f || c == utf8.RuneError }; strings.ContainsFunc(topic+source, bad) {
		return errors.New("the topic and the source may only have characters that can be read")
	}
	switch typ {
	case typeIoT:
		if topic == "" || len(topic) > 256 || strings.ContainsAny(topic, "+#") {
			return fmt.Errorf("a message into %s needs an MQTT topic of at most 256 characters, without + and #", name)
		}
	case typeStream:
		if utf8.RuneCountInString(topic) > 256 {
			return fmt.Errorf("the partition key of a record in %s may have 256 characters", name)
		}
	case typeBucket:
		if topic == "" || len(topic) > 1024 || slices.ContainsFunc(strings.Split(topic, "/"), func(p string) bool { return p == "." || p == ".." }) {
			return fmt.Errorf("an object in %s needs a key of at most 1024 characters, without . or .. between two slashes", name)
		}
	case typeBus:
		if topic == "" || source == "" || utf8.RuneCountInString(topic) > 128 {
			return fmt.Errorf("an event for %s needs a source, and a detail type of at most 128 characters", name)
		}
	}
	for i, m := range all {
		if typ == typeBus {
			var detail map[string]any
			if json.Unmarshal([]byte(fill(m)), &detail) != nil || detail == nil {
				return fmt.Errorf("the detail of an event has to be a JSON object, and that of message %d is none", i+1)
			}
		}
		if m == "" && (typ == typeQueue || typ == typeTopic) {
			return fmt.Errorf("message %d is empty, and %s takes no empty ones", i+1, name)
		}
	}
	return nil
}

// filler puts values into the places that a message leaves open.
type filler struct{ last int64 }

// next gives what fills one message, with its topic and source: a time that is later than that of the message before it, and a new ID.
func (f *filler) next() func(string) string {
	f.last = max(time.Now().UnixMilli(), f.last+1)
	return strings.NewReplacer("{{now_ms}}", strconv.FormatInt(f.last, 10), "{{uuid}}", newUUID()).Replace
}

// newUUID is a random UUID (RFC 9562, version 4).
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// testSender sends what no container can be asked: messages into the local AWS, and a call to a function.
type testSender struct {
	endpoint, region string
	typ              string // of the part that messages go into
	target           string // how the API names it: the URL of a queue, the name or ARN of anything else, or "" for IoT Core
	function         string // the name of the function that is called in place of that
	front            string // the service in front of that function on the path (events.go)
	// sent hears how many messages were taken. The watch has to know who put them there: it counts what arrives in a stream, and would
	// take them for traffic over the arrow into it.
	sent func(began time.Time, taken int)
}

var _ journeyrun.Sender = testSender{}

func (s testSender) Send(ctx context.Context, _ string, r journeyrun.Request) (a journeyrun.Answer) {
	began := time.Now()
	defer func() { a.Ms = time.Since(began).Milliseconds() }()
	if s.function != "" {
		return s.callFunction(ctx, r)
	}
	defer func() {
		if s.sent != nil && a.Taken > 0 {
			s.sent(began, a.Taken)
		}
	}()
	values := &filler{}
	if s.typ == typeStream { // one key for all: only the records of one key stay in order
		r.Topic = cmp.Or(values.next()(r.Topic), newUUID())
	}
	for _, m := range messagesOf(r) {
		fill := values.next()
		no, status, err := s.put(ctx, fill(m), fill(r.Topic), fill(r.Source))
		a.Status = status
		if err != nil {
			a.NoAnswer = err.Error()
			return a
		}
		if no != (refusal{}) {
			a.Refusal, a.Busy = no.text, status == http.StatusTooManyRequests || busy.MatchString(no.kind)
			return a
		}
		a.Taken++
	}
	return a
}

// busy are errors that say something about the service although they come with a status 400.
var busy = regexp.MustCompile(`Throttl|ThroughputExceeded|TooManyRequests|SlowDown`)

// put sends one message. no is the refusal of the service, and err says that it did not answer.
func (s testSender) put(ctx context.Context, message, topic, source string) (no refusal, status int, err error) {
	asJSON := func(version, target string) http.Header {
		return http.Header{"Content-Type": {"application/x-amz-json-" + version}, "X-Amz-Target": {target}}
	}
	body := func(v map[string]any) []byte { b, _ := json.Marshal(v); return b }
	post := func(service, path string, header http.Header, b []byte) ([]byte, refusal, int, error) {
		return s.call(ctx, service, http.MethodPost, path, header, b)
	}
	switch s.typ {
	case typeIoT:
		_, no, status, err = post("iotdata", "/topics/"+url.PathEscape(topic), http.Header{"Content-Type": {"application/octet-stream"}}, []byte(message))
	case typeStream:
		_, no, status, err = post("kinesis", "/", asJSON("1.1", "Kinesis_20131202.PutRecord"),
			body(map[string]any{"StreamName": s.target, "Data": []byte(message), "PartitionKey": topic}))
	case typeQueue:
		in := map[string]any{"QueueUrl": s.target, "MessageBody": message}
		s.inOrder(in, topic)
		_, no, status, err = post("sqs", "/", asJSON("1.0", "AmazonSQS.SendMessage"), body(in))
	case typeTopic:
		in := map[string]any{}
		s.inOrder(in, topic)
		form := url.Values{"Action": {"Publish"}, "Version": {"2010-03-31"}, "TopicArn": {s.target}, "Message": {message}}
		for k, v := range in {
			form.Set(k, fmt.Sprint(v))
		}
		_, no, status, err = post("sns", "/", http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}, []byte(form.Encode()))
	case typeBus:
		var answer []byte
		answer, no, status, err = post("events", "/", asJSON("1.1", "AWSEvents.PutEvents"),
			body(map[string]any{"Entries": []any{map[string]any{"EventBusName": s.target, "Source": source, "DetailType": topic, "Detail": message}}}))
		var out struct {
			FailedEntryCount int
			Entries          []struct{ ErrorCode, ErrorMessage string }
		}
		if json.Unmarshal(answer, &out) == nil && out.FailedEntryCount > 0 && len(out.Entries) > 0 {
			no, status = sayNo(out.Entries[0].ErrorCode, out.Entries[0].ErrorMessage, http.StatusBadRequest), http.StatusBadRequest
		}
	case typeBucket:
		parts := strings.Split(topic, "/")
		for i := range parts {
			parts[i] = url.PathEscape(parts[i])
		}
		_, no, status, err = s.call(ctx, "s3", http.MethodPut, "/"+url.PathEscape(s.target)+"/"+strings.Join(parts, "/"), http.Header{"Content-Type": {"application/octet-stream"}}, []byte(message))
	default:
		return refusal{}, 0, errors.New("nothing can be sent into " + s.typ)
	}
	return no, status, err
}

// inOrder adds what a queue or topic that keeps the order asks for: a group, and a deduplication ID where it makes none of the content.
// "If you do not provide a MessageGroupId when sending a message to a FIFO queue, the action fails." (API_SendMessage.html, as above) "A
// FIFO queue name must end with the .fifo suffix." So must that of such a topic.
// (https://docs.aws.amazon.com/AWSSimpleQueueService/latest/APIReference/API_CreateQueue.html, fetched 2026-12-27)
func (s testSender) inOrder(in map[string]any, group string) {
	if strings.HasSuffix(s.target, ".fifo") {
		in["MessageGroupId"], in["MessageDeduplicationId"] = cmp.Or(group, "preflight-test"), newUUID()
	}
}

var (
	xmlCode    = regexp.MustCompile(`<Code>([^<]*)</Code>`)
	xmlMessage = regexp.MustCompile(`<Message>([^<]*)</Message>`)
)

// call is one request to the local AWS. Nothing follows a redirect (lambdaHTTP), and nothing of what is sent is kept.
func (s testSender) call(ctx context.Context, service, method, path string, header http.Header, body []byte) (answer []byte, no refusal, status int, err error) {
	ctx, cancel := context.WithTimeout(ctx, sendLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(s.endpoint, "/")+path, bytes.NewReader(body))
	if err != nil {
		return nil, refusal{}, 0, errors.New("the address of the local AWS cannot be used")
	}
	req.Header = header
	// Floci reads the region from here and checks no signature.
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+locallab.DummyAccessKey+"/20000101/"+s.region+"/"+service+"/aws4_request, SignedHeaders=host, Signature=0")
	resp, err := lambdaHTTP.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, refusal{}, 0, fmt.Errorf("nothing came back in %s", sendLimit)
		}
		return nil, refusal{}, 0, errors.New(short(errors.Unwrap(err).Error())) // without the address
	}
	defer resp.Body.Close()
	answer, _ = io.ReadAll(io.LimitReader(resp.Body, bodyLimit))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return answer, refusal{}, resp.StatusCode, nil
	}
	var e struct {
		Type    string `json:"__type"`
		Message string // encoding/json ignores the case of the name
	}
	_ = json.Unmarshal(answer, &e)
	if m := xmlCode.FindSubmatch(answer); m != nil {
		e.Type = string(m[1])
	}
	if m := xmlMessage.FindSubmatch(answer); m != nil {
		e.Message = string(m[1])
	}
	kind, _, _ := strings.Cut(cmp.Or(e.Type, resp.Header.Get("X-Amzn-ErrorType")), ":")
	return answer, sayNo(kind, e.Message, resp.StatusCode), resp.StatusCode, nil
}

// sayNo is a refusal in the words of the service.
func sayNo(kind, message string, status int) refusal {
	kind = kind[strings.LastIndexByte(kind, '#')+1:]
	text := strings.TrimSuffix(kind+": "+short(message), ": ")
	return refusal{kind: kind, text: cmp.Or(strings.TrimPrefix(text, ": "), fmt.Sprintf("status %d", status))}
}

// counter counts what is in the targets of a path. Of a stream it counts the records that came since it was first asked, and it keeps
// nothing of them. "LATEST - Start reading just after the most recent record in the shard" (Amazon Kinesis Data Streams API Reference,
// https://docs.aws.amazon.com/kinesis/latest/APIReference/API_GetShardIterator.html, fetched 2026-12-27) On AWS a shard is read five times
// a second by all its readers together. Floci has no such limit (KinesisService, Floci 2.2.0), so this takes nothing away from them.
type counter struct {
	flociCounter
	api   testSender
	reads map[string]*streamRead
}

type streamRead struct {
	places []string // an iterator for each shard
	got    int
}

func (c counter) Count(ctx context.Context, t journeyrun.Target) (int, error) {
	if t.Type != typeStream {
		return c.flociCounter.Count(ctx, t)
	}
	if c.reads[t.Identifier] == nil {
		var shards struct{ Shards []struct{ ShardId string } }
		if err := c.kinesis(ctx, "ListShards", map[string]any{"StreamName": t.Identifier}, &shards); err != nil {
			return 0, err
		}
		read := &streamRead{}
		for _, s := range shards.Shards {
			var at struct{ ShardIterator string }
			if err := c.kinesis(ctx, "GetShardIterator", map[string]any{"StreamName": t.Identifier, "ShardId": s.ShardId, "ShardIteratorType": "LATEST"}, &at); err != nil {
				return 0, err
			}
			read.places = append(read.places, at.ShardIterator)
		}
		c.reads[t.Identifier] = read
		return 0, nil
	}
	read := c.reads[t.Identifier]
	for i, at := range read.places {
		if at == "" {
			continue // a shard that was closed and read to its end
		}
		var out struct {
			Records           []struct{ SequenceNumber string }
			NextShardIterator string
		}
		if err := c.kinesis(ctx, "GetRecords", map[string]any{"ShardIterator": at, "Limit": 100}, &out); err != nil {
			return read.got, err
		}
		read.got += len(out.Records)
		read.places[i] = out.NextShardIterator
	}
	return read.got, nil
}

func (c counter) kinesis(ctx context.Context, operation string, in map[string]any, out any) error {
	b, _ := json.Marshal(in)
	answer, no, _, err := c.api.call(ctx, "kinesis", http.MethodPost, "/", http.Header{"Content-Type": {"application/x-amz-json-1.1"}, "X-Amz-Target": {"Kinesis_20131202." + operation}}, b)
	switch {
	case err != nil:
		return err
	case no != (refusal{}):
		return no
	}
	return json.Unmarshal(answer, out)
}
