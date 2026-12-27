package traffic

import (
	"bytes"
	"cmp"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"preflight/applyerr"
)

// This file reads out of a call to AWS what it was about: the service, the operation, the queue or table it names, how much it carried and
// what went wrong. A call says that in one of these ways:
//
//   - X-Amz-Target: DynamoDB_20120810.PutItem, with a body in JSON (DynamoDB, SQS, Kinesis, EventBridge, Secrets Manager, ...)
//   - Action=SendMessage in a form, with an answer in XML (SNS, and SQS from older programs)
//   - POST /service/<service>/operation/<operation>, with a body in CBOR
//   - the path: Lambda, S3, the data plane of IoT
//
// A body in CBOR is not read, and neither is one that is too long. What the call is about is then unknown. A call that brings something
// counts as one item, and so does an answer that is too long. Any other answer that cannot be read counts as none, and the call says so
// (Call.Unread): nothing here can tell whether anything came back.

// exchange is one call and its answer.
type exchange struct {
	method string
	url    *url.URL
	header http.Header
	called string // the host as the code said it
	host   string // as the local AWS gets it
	bucket string // that stood in front of the host
	asked  seen
	start  time.Time

	status  int // 0 without an answer
	said    http.Header
	answer  seen
	failure string // why there was no answer
	gone    bool   // the code did not wait for one
	done    func()
}

// scope is the service that a call is signed for, "" when it is not signed.
func (x *exchange) scope() string {
	credential := x.url.Query().Get("X-Amz-Credential") // of a signed address
	if _, c, ok := strings.Cut(x.header.Get("Authorization"), "Credential="); ok {
		credential, _, _ = strings.Cut(c, ",")
	}
	if part := strings.Split(credential, "/"); len(part) > 3 { // key/date/region/service/aws4_request; a key has no slash
		return strings.ToLower(part[len(part)-2])
	}
	return ""
}

// about is one thing that a call was about. A batch can write to more than one table.
type about struct {
	resource string
	items    int // sent, or come back
	lost     int // of those, the ones that did not go through
	// why the last of them did not.
	code, text string
	theirs     bool // it was the service, and not what it was asked
}

// call is what a call says, before it is known which parts of the drawing it is between.
type call struct {
	service, operation string
	reads              bool
	unread             bool // something came back, and it could not be read
	about              []about
}

// calls are what is noted of an exchange: one call, or one for each table of a batch.
func (x *exchange) calls(shards *iterators) []Call {
	c := x.read(shards)
	if x.gone && c.operation == "ReceiveMessage" {
		return nil // a program that ends leaves its question for messages behind
	}
	if len(c.about) == 0 {
		c.about = []about{{}}
	}
	kind, text := "", x.failure
	if x.status >= 400 {
		kind, text = x.refusal()
	}
	var out []Call
	for _, a := range c.about {
		n := Call{Service: c.service, Operation: c.operation, Resource: a.resource, Reads: c.reads, Items: a.items, Status: x.status, ErrorType: kind, ErrorText: text, Gone: x.gone}
		switch {
		case n.Status == 0 || n.Status >= 400:
			if c.reads {
				n.Items = 0
			}
		case a.lost > 0 && a.lost >= a.items: // AWS answers 200 to a batch of which nothing went through
			n.Status, n.ErrorType, n.ErrorText = http.StatusBadRequest, tidy(a.code, 100), tidy(a.text, 300)
			if a.theirs {
				n.Status = http.StatusServiceUnavailable
			}
		default:
			n.Items -= a.lost
			n.Unread = c.unread && c.reads && n.Items == 0
		}
		out = append(out, n)
	}
	return out
}

// refusal is what the local AWS says of a call that it did not do.
func (x *exchange) refusal() (kind, text string) {
	body := x.answer.text()
	var e struct {
		Type    string `json:"__type"`
		Code    string // encoding/json ignores the case of the name
		Message string
	}
	if json.Unmarshal(body, &e) == nil {
		kind, text = cmp.Or(e.Type, e.Code), e.Message
	}
	kind = cmp.Or(kind, x.said.Get("X-Amzn-Errortype"), inXML(body, "Code"))
	if _, name, ok := strings.Cut(kind, "#"); ok {
		kind = name
	}
	kind, _, _ = strings.Cut(kind, ":")
	text, most := cmp.Or(text, inXML(body, "Message")), 300
	if conditionsOnly.MatchString(text) {
		most = len(text) // Expected reads the end of it
	}
	return tidy(kind, 100), tidy(text, most)
}

// tidy is a text of the local AWS as it may be kept: scrubbed, on one line, and not longer than most characters.
func tidy(s string, most int) string {
	s = strings.Join(strings.Fields(applyerr.NewScrubber(nil).Scrub(s)), " ")
	if r := []rune(s); len(r) > most {
		return strings.TrimSpace(string(r[:most]))
	}
	return s
}

var unXML = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", `"`, "&apos;", "'", "&#39;", "'", "&amp;", "&")

// inXML is the text of the first element with this name.
func inXML(b []byte, name string) string {
	_, after, ok := bytes.Cut(b, []byte("<"+name+">"))
	text, _, closed := bytes.Cut(after, []byte("</"+name+">"))
	if !ok || !closed {
		return ""
	}
	return unXML.Replace(string(text))
}

// services are the names that a target or a CBOR path has for a service, where they are not its name in lower case.
var services = map[string]string{"dynamodbstreams": "dynamodb", "amazonsqs": "sqs", "amazonsns": "sns", "awsevents": "events", "awsstepfunctions": "states", "amazonssm": "ssm", "trentservice": "kms"}

func (x *exchange) serviceOf(name string) string {
	name, _, _ = strings.Cut(strings.ToLower(name), "_") // DynamoDB_20120810
	return cmp.Or(services[name], x.scope(), name)
}

var (
	cborPath   = regexp.MustCompile(`^/service/([^/]+)/operation/([^/]+)$`)
	lambdaPath = regexp.MustCompile(`^/\d{4}-\d\d-\d\d/functions/([^/]+)/(?:invocations|invoke-async|response-streaming-invocations)/?$`)
)

func (x *exchange) read(shards *iterators) call {
	path := x.url.Path
	if target := x.header.Get("X-Amz-Target"); target != "" {
		at := strings.LastIndex(target, ".")
		c := call{service: x.serviceOf(target[:max(at, 0)]), operation: target[at+1:]}
		x.readJSON(&c, shards)
		return c
	}
	if m := cborPath.FindStringSubmatch(path); m != nil {
		c := call{service: x.serviceOf(m[1]), operation: m[2], unread: x.answer.any()}
		x.unread(&c, "")
		return c
	}
	if form := x.form(); form.Get("Action") != "" {
		c := call{service: x.scope(), operation: form.Get("Action")}
		if c.service == "" { // not signed, which Floci allows
			switch {
			case form.Has("QueueUrl") || form.Has("QueueName") || form.Has("QueueNamePrefix") || c.operation == "ListQueues":
				c.service = "sqs"
			case form.Has("TopicArn") || form.Has("TargetArn") || c.operation == "ListTopics":
				c.service = "sns"
			}
		}
		x.readForm(&c, form)
		return c
	}
	if m := lambdaPath.FindStringSubmatch(path); m != nil {
		name, _ := url.PathUnescape(m[1])
		return call{service: "lambda", operation: "Invoke", about: []about{{resource: functionName(name), items: 1}}}
	}
	scope := x.scope()
	if topic, ok := strings.CutPrefix(path, "/topics/"); ok && x.method == http.MethodPost && (scope == "" || strings.HasPrefix(scope, "iot")) {
		return call{service: "iotdata", operation: "Publish", about: []about{{resource: topic, items: 1}}}
	}
	if scope == "" && (strings.HasPrefix(path, "/restapis/") || strings.HasPrefix(path, "/execute-api/")) { // how Floci names an API of one's own
		scope = "execute-api"
	}
	if scope == "s3" || scope == "s3express" || scope == "" { // the paths of S3 are all those that are not another's
		return x.readS3()
	}
	return call{service: scope, operation: x.method, reads: x.method == http.MethodGet, about: []about{{resource: tidy(path, 100)}}}
}

// asksForQueue reports whether the answer to a call has addresses of queues in it.
func (x *exchange) asksForQueue() bool {
	operation, ok := strings.CutPrefix(x.header.Get("X-Amz-Target"), "AmazonSQS.")
	if !ok && (x.scope() == "sqs" || x.scope() == "") && strings.HasPrefix(x.header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		operation = x.form().Get("Action")
	}
	return operation == "GetQueueUrl" || operation == "CreateQueue" || operation == "ListQueues"
}

// form is what a call of the query protocol says, in its body or in its address.
func (x *exchange) form() url.Values {
	if x.scope() == "s3" {
		return nil
	}
	form := x.url.Query()
	if strings.HasPrefix(x.header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		body, _ := url.ParseQuery(string(x.asked.text()))
		for k, v := range body {
			form[k] = v
		}
	}
	return form
}

// asks reports whether an operation brings something back, by its name.
func asks(operation string) bool {
	for _, p := range []string{"Get", "BatchGet", "TransactGet", "List", "Describe", "Head", "Query", "Scan", "Receive", "Select", "Subscribe"} {
		if strings.HasPrefix(operation, p) {
			return true
		}
	}
	return false
}

// brings are the operations that bring something. All others that do not ask for data look around or steer, and carry nothing.
var brings = map[string]bool{
	"dynamodb PutItem": true, "dynamodb UpdateItem": true, "dynamodb DeleteItem": true, "dynamodb BatchWriteItem": true, "dynamodb TransactWriteItems": true,
	"sqs SendMessage": true, "sqs SendMessageBatch": true, "sns Publish": true, "sns PublishBatch": true, "events PutEvents": true,
	"kinesis PutRecord": true, "kinesis PutRecords": true, "firehose PutRecord": true, "firehose PutRecordBatch": true,
	"secretsmanager PutSecretValue": true, "secretsmanager CreateSecret": true, "secretsmanager UpdateSecret": true, "ssm PutParameter": true,
	"states StartExecution": true, "states StartSyncExecution": true, "logs PutLogEvents": true,
}

// unread is what can be said of a call whose bodies are not read.
func (x *exchange) unread(c *call, resource string) {
	a := about{resource: resource}
	if brings[c.service+" "+c.operation] {
		a.items = 1
	}
	c.reads, c.about = asks(c.operation), []about{a}
}

// obj is an object in JSON. Reading what is not there gives nothing.
type obj map[string]any

func toObj(b []byte) obj {
	var o obj
	_ = json.Unmarshal(b, &o)
	return o
}

func (o obj) str(names ...string) string {
	for _, n := range names {
		if s, _ := o[n].(string); s != "" {
			return s
		}
	}
	return ""
}

func (o obj) obj(name string) obj { m, _ := o[name].(map[string]any); return m }

func (o obj) list(name string) []obj {
	l, _ := o[name].([]any)
	out := make([]obj, len(l))
	for i, v := range l {
		out[i], _ = v.(map[string]any)
	}
	return out
}

func (o obj) num(name string) int { n, _ := o[name].(float64); return int(n) }

// one is 1 when there is something under name.
func (o obj) one(name string) int {
	if o[name] == nil {
		return 0
	}
	return 1
}

// lose adds the entries of a batch that did not go through: those of a list that have a code.
func (a *about) lose(entries []obj, code, text string) {
	for _, e := range entries {
		if e.str(code) != "" {
			a.lost++
			a.code, a.text = e.str(code), e.str(text)
		}
	}
	a.theirs = strings.Contains(a.code, "Internal")
}

func (x *exchange) readJSON(c *call, shards *iterators) {
	in, out := toObj(x.asked.text()), toObj(x.answer.text())
	c.unread = x.answer.any() && (in == nil || out == nil)
	x.unread(c, subject(c.service, in))
	if in == nil {
		return
	}
	a := &c.about[0]
	switch c.service + " " + c.operation {
	case "dynamodb BatchWriteItem":
		c.about = tables(in.obj("RequestItems"), out.obj("UnprocessedItems"), nil)
	case "dynamodb BatchGetItem":
		c.about = tables(in.obj("RequestItems"), out.obj("UnprocessedKeys"), out.obj("Responses"))
	case "dynamodb TransactWriteItems", "dynamodb TransactGetItems":
		c.about = nil
		back := out.list("Responses")
		for i, entry := range in.list("TransactItems") {
			for action := range entry { // it has one: Put, Update, Delete, ConditionCheck or Get
				n := 1
				if c.reads {
					n = 0
					if i < len(back) {
						n = back[i].one("Item")
					}
				}
				c.add(tableName(entry.obj(action).str("TableName")), n)
			}
		}
	case "dynamodb GetItem":
		a.items = out.one("Item")
	case "dynamodb Query", "dynamodb Scan":
		a.items = out.num("Count")
	case "dynamodb ExecuteStatement": // PartiQL: the table is in the text of the statement
		c.reads = strings.HasPrefix(strings.ToUpper(strings.TrimSpace(in.str("Statement"))), "SELECT")
		if a.items = 1; c.reads {
			a.items = len(out.list("Items"))
		}
	case "sqs SendMessageBatch":
		a.items = len(in.list("Entries"))
		a.lose(out.list("Failed"), "Code", "Message")
		for _, e := range out.list("Failed") {
			fault, said := e["SenderFault"].(bool)
			a.theirs = a.theirs || said && !fault
		}
	case "sqs ReceiveMessage":
		a.items = len(out.list("Messages"))
	case "kinesis PutRecords":
		a.items = len(in.list("Records"))
		a.lose(out.list("Records"), "ErrorCode", "ErrorMessage")
	case "kinesis GetShardIterator", "dynamodb GetShardIterator":
		shards.keep(out.str("ShardIterator"), a.resource)
	case "kinesis GetRecords", "dynamodb GetRecords":
		a.resource, a.items = cmp.Or(a.resource, shards.stream(in.str("ShardIterator"))), len(out.list("Records"))
		shards.keep(out.str("NextShardIterator"), a.resource)
	case "firehose PutRecordBatch":
		a.items = len(in.list("Records"))
		a.lose(out.list("RequestResponses"), "ErrorCode", "ErrorMessage")
	case "events PutEvents":
		c.about = nil
		back := out.list("Entries")
		for i, e := range in.list("Entries") {
			bus := c.add(lastPart(cmp.Or(e.str("EventBusName"), "default"), "/"), 1)
			if i < len(back) {
				bus.lose(back[i:i+1], "ErrorCode", "ErrorMessage")
			}
		}
	case "secretsmanager GetSecretValue":
		a.items = 1
	case "secretsmanager BatchGetSecretValue":
		a.items = len(out.list("SecretValues"))
	case "ssm GetParameter":
		a.items = 1
	case "ssm GetParameters", "ssm GetParametersByPath":
		a.items = len(out.list("Parameters"))
	case "logs PutLogEvents":
		a.items = len(in.list("logEvents"))
	}
	if len(c.about) == 0 { // a batch with nothing in it
		x.unread(c, "")
		c.about[0].items = 0
	}
	if x.answer.long() && c.reads && c.about[0].items == 0 {
		c.about[0].items = 1
	}
}

// add counts n items for a resource, and gives what is known about that one.
func (c *call) add(resource string, n int) *about {
	for i := range c.about {
		if c.about[i].resource == resource {
			c.about[i].items += n
			return &c.about[i]
		}
	}
	c.about = append(c.about, about{resource: resource, items: n})
	return &c.about[len(c.about)-1]
}

// subject is what a call in JSON says it is about.
func subject(service string, in obj) string {
	switch service {
	case "sqs":
		return lastPart(in.str("QueueUrl", "QueueName"), "/")
	case "dynamodb":
		return tableName(in.str("TableName", "TableArn", "ResourceArn", "StreamArn"))
	case "sns":
		return lastPart(in.str("TopicArn", "TargetArn", "Name"), ":")
	case "kinesis":
		if name := in.str("StreamName"); name != "" {
			return name
		}
		_, name, _ := strings.Cut(in.str("StreamARN", "ConsumerARN", "ResourceARN"), ":stream/")
		name, _, _ = strings.Cut(name, "/") // of a consumer
		return name
	case "events":
		return lastPart(in.str("EventBusName", "Name"), "/")
	case "secretsmanager":
		return secretName(in.str("SecretId", "Name"))
	case "ssm":
		return in.str("Name", "Path")
	case "states":
		return lastPart(in.str("stateMachineArn"), ":")
	case "logs":
		return in.str("logGroupName", "logGroupIdentifier")
	case "firehose":
		return in.str("DeliveryStreamName")
	case "kms":
		return lastPart(in.str("KeyId"), "/")
	}
	return ""
}

// lastPart is what stands after the last sep: the name in the address of a queue, or in an ARN.
func lastPart(s, sep string) string { return s[strings.LastIndex(s, sep)+1:] }

// tableName is the name of a table, which a call may give as an ARN: arn:aws:dynamodb:us-east-1:000000000000:table/orders/index/...
func tableName(s string) string {
	if _, after, ok := strings.Cut(s, ":table/"); ok {
		s, _, _ = strings.Cut(after, "/")
	}
	return s
}

// functionName is the name of a function out of its name, its ARN or a part of that, with or without a version.
func functionName(s string) string {
	if _, after, ok := strings.Cut(s, "function:"); ok {
		s = after
	}
	s, _, _ = strings.Cut(s, ":")
	return s
}

var secretEnd = regexp.MustCompile(`-[A-Za-z0-9]{6}$`)

// secretName is the name of a secret. In an ARN there are a hyphen and six random characters after it.
func secretName(s string) string {
	if _, after, ok := strings.Cut(s, ":secret:"); ok {
		return secretEnd.ReplaceAllString(after, "")
	}
	return s
}

// tables are the tables of a batch, in the order of their names. back is what came back, for a batch that reads.
func tables(asked, left, back obj) []about {
	size := func(o obj, table string) int {
		if keys := o.obj(table); keys != nil { // {"orders": {"Keys": [...]}}
			return len(keys.list("Keys"))
		}
		return len(o.list(table))
	}
	c := call{}
	for _, table := range sortedNames(asked) {
		a := c.add(tableName(table), size(asked, table))
		if a.lost = size(left, table); a.lost > 0 {
			a.code, a.text, a.theirs = "UnprocessedItems", "The table did not take them. The same call can be made again.", true
		}
		if back != nil && a.lost < a.items {
			a.items, a.lost = size(back, table), 0
		}
	}
	return c.about
}

var entryID = regexp.MustCompile(`^(?:SendMessageBatchRequestEntry|PublishBatchRequestEntries\.member)\.\d+\.Id$`)

func (x *exchange) readForm(c *call, form url.Values) {
	resource := lastPart(cmp.Or(form.Get("QueueUrl"), form.Get("QueueName")), "/")
	if c.service == "sns" {
		resource = lastPart(cmp.Or(form.Get("TopicArn"), form.Get("TargetArn"), form.Get("Name")), ":")
	}
	if c.service == "sqs" && resource == "" { // the call was sent to the address of the queue itself
		if part := strings.Split(strings.Trim(x.url.Path, "/"), "/"); len(part) == 2 {
			resource = part[1]
		}
	}
	x.unread(c, resource)
	a, said := &c.about[0], x.answer.text()
	c.unread = x.answer.any() && !bytes.HasPrefix(bytes.TrimSpace(said), []byte("<"))
	switch c.operation {
	case "ReceiveMessage":
		a.items = bytes.Count(said, []byte("<Message>"))
	case "SendMessageBatch", "PublishBatch":
		a.items = 0
		for k := range form {
			if entryID.MatchString(k) {
				a.items++
			}
		}
		failed := said
		if c.service == "sns" {
			failed = []byte(inXML(said, "Failed"))
			a.lost = bytes.Count(failed, []byte("<member>"))
		} else {
			a.lost = bytes.Count(failed, []byte("<BatchResultErrorEntry>"))
		}
		a.code, a.text, a.theirs = inXML(failed, "Code"), inXML(failed, "Message"), inXML(failed, "SenderFault") == "false"
	}
}

// besides are the parts of a query that make a call to S3 one about a bucket or an object, and not one for what is in it.
var besides = []string{"acl", "tagging", "policy", "policyStatus", "versioning", "versions", "location", "lifecycle", "cors", "notification", "encryption", "website", "logging",
	"replication", "ownershipControls", "publicAccessBlock", "object-lock", "retention", "legal-hold", "attributes", "torrent", "uploads", "accelerate", "requestPayment", "restore"}

var sdkName = regexp.MustCompile(`^[A-Za-z]+$`)

func (x *exchange) readS3() call {
	bucket, key := x.bucket, strings.TrimPrefix(x.url.Path, "/")
	if bucket == "" {
		bucket, key, _ = strings.Cut(key, "/")
	}
	q := x.url.Query()
	c := call{service: "s3", reads: x.method == http.MethodGet || x.method == http.MethodHead}
	a := about{resource: bucket}
	special := ""
	for _, s := range besides {
		if q.Has(s) {
			special = s
			break
		}
	}
	object := map[string]string{"GET": "GetObject", "HEAD": "HeadObject", "PUT": "PutObject", "DELETE": "DeleteObject", "POST": "PostObject"}
	whole := map[string]string{"GET": "ListObjects", "HEAD": "HeadBucket", "PUT": "CreateBucket", "DELETE": "DeleteBucket", "POST": "PostObject"}
	switch {
	case bucket == "":
		c.operation = "ListBuckets"
	case special == "uploads" && x.method == http.MethodPost:
		c.operation = "CreateMultipartUpload"
	case special != "":
		c.operation = x.method + " ?" + special
	case q.Has("delete") && x.method == http.MethodPost:
		c.operation = "DeleteObjects"
		a.items = bytes.Count(x.asked.text(), []byte("<Key>"))
		a.lost = bytes.Count(x.answer.text(), []byte("<Error>"))
		a.code, a.text = inXML(x.answer.text(), "Code"), inXML(x.answer.text(), "Message")
		a.theirs = strings.Contains(a.code, "Internal")
	case q.Has("uploadId"): // an object in parts is there when it is completed
		c.operation = map[string]string{"GET": "ListParts", "PUT": "UploadPart", "DELETE": "AbortMultipartUpload", "POST": "CompleteMultipartUpload"}[x.method]
		if x.method == http.MethodPost {
			a.items = 1
		}
	case q.Has("select"):
		c.operation, c.reads, a.items = "SelectObjectContent", true, 1
	case key == "":
		c.operation = whole[x.method]
		if x.method == http.MethodPost {
			a.items = 1
		}
	default:
		c.operation = object[x.method]
		if x.method != http.MethodHead {
			a.items = 1
		}
		if x.header.Get("X-Amz-Copy-Source") != "" {
			c.operation = "CopyObject"
		}
	}
	if id := q.Get("x-id"); sdkName.MatchString(id) { // some SDKs say it themselves
		c.operation = id
	}
	c.operation = cmp.Or(c.operation, x.method)
	c.about = []about{a}
	return c
}

// iterators remember which stream a shard iterator is of: a call for records names nothing else. Only the newest ones are kept. A
// program uses each once, and the answer to that names the next.
type iterators struct {
	mu   sync.Mutex
	of   map[string]string
	ring [4096]string
	next int
}

func (i *iterators) keep(iterator, stream string) {
	if iterator == "" || stream == "" {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.of == nil {
		i.of = map[string]string{}
	}
	if _, there := i.of[iterator]; !there {
		delete(i.of, i.ring[i.next])
		i.ring[i.next] = iterator
		i.next = (i.next + 1) % len(i.ring)
	}
	i.of[iterator] = stream
}

func (i *iterators) stream(iterator string) string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.of[iterator]
}
