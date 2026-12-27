package traffic

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"preflight/core"
)

const signed = "AWS4-HMAC-SHA256 Credential=test/20260101/us-east-1/%s/aws4_request, SignedHeaders=host, Signature=local"

// said is a call and its answer in short: "METHOD path" and what goes with it.
type said struct {
	line, target, kind, scope, body string
	status                          int
	answer                          string
	head                            map[string]string // of the answer
}

func (s said) read(shards *iterators) []Call {
	method, path, _ := strings.Cut(s.line, " ")
	r := httptest.NewRequest(method, "http://floci:4566"+path, nil)
	if s.target != "" {
		r.Header.Set("X-Amz-Target", s.target)
	}
	if s.kind != "" {
		r.Header.Set("Content-Type", s.kind)
	}
	if s.scope != "" {
		r.Header.Set("Authorization", fmt.Sprintf(signed, s.scope))
	}
	x := &exchange{method: r.Method, url: r.URL, header: r.Header, status: s.status, said: http.Header{}}
	if x.status == 0 {
		x.status = 200
	}
	x.asked.add([]byte(s.body))
	x.answer.add([]byte(s.answer))
	for k, v := range s.head {
		x.said.Set(k, v)
	}
	return x.calls(shards)
}

const form = "application/x-www-form-urlencoded; charset=utf-8"

func TestCalls_WhatEachProtocolSays(t *testing.T) {
	dynamo := func(op, body, answer string) said {
		return said{line: "POST /", target: "DynamoDB_20120810." + op, body: body, answer: answer}
	}
	sqs := func(op, body, answer string) said {
		return said{line: "POST /", target: "AmazonSQS." + op, scope: "sqs", body: body, answer: answer}
	}
	kinesis := func(op, body, answer string) said {
		return said{line: "POST /", target: "Kinesis_20131202." + op, body: body, answer: answer}
	}
	query := func(scope, body, answer string) said {
		return said{line: "POST /", kind: form, scope: scope, body: body, answer: answer}
	}
	s3 := func(line string) said { return said{line: line, scope: "s3"} }
	write := func(service, op, resource string, items int) Call {
		return Call{Service: service, Operation: op, Resource: resource, Items: items, Status: 200}
	}
	read := func(service, op, resource string, items int) Call {
		return Call{Service: service, Operation: op, Resource: resource, Items: items, Status: 200, Reads: true}
	}
	unread := func(c Call) Call { c.Unread = true; return c }
	const oldCBOR = "application/x-amz-cbor-1.1"
	for _, c := range []struct {
		name string
		said said
		want []Call
	}{
		{"an item", dynamo("PutItem", `{"TableName":"orders","Item":{"id":{"S":"1"}}}`, `{}`), []Call{write("dynamodb", "PutItem", "orders", 1)}},
		{"a table by its ARN", dynamo("PutItem", `{"TableName":"arn:aws:dynamodb:us-east-1:000000000000:table/orders"}`, `{}`), []Call{write("dynamodb", "PutItem", "orders", 1)}},
		{"an item that is there", dynamo("GetItem", `{"TableName":"orders"}`, `{"Item":{"id":{"S":"1"}}}`), []Call{read("dynamodb", "GetItem", "orders", 1)}},
		{"an item that is not", dynamo("GetItem", `{"TableName":"orders"}`, `{}`), []Call{read("dynamodb", "GetItem", "orders", 0)}},
		{"a query", dynamo("Query", `{"TableName":"orders"}`, `{"Count":3,"Items":[{},{},{}]}`), []Call{read("dynamodb", "Query", "orders", 3)}},
		{"a look at a table", dynamo("DescribeTable", `{"TableName":"orders"}`, `{"Table":{}}`), []Call{read("dynamodb", "DescribeTable", "orders", 0)}},
		{"a batch for two tables", dynamo("BatchWriteItem", `{"RequestItems":{"b":[{},{}],"a":[{},{},{}]}}`, `{"UnprocessedItems":{"a":[{}]}}`),
			[]Call{write("dynamodb", "BatchWriteItem", "a", 2), write("dynamodb", "BatchWriteItem", "b", 2)}},
		{"a batch that reads", dynamo("BatchGetItem", `{"RequestItems":{"a":{"Keys":[{},{},{}]}}}`, `{"Responses":{"a":[{},{}]},"UnprocessedKeys":{}}`), []Call{read("dynamodb", "BatchGetItem", "a", 2)}},
		{"a transaction", dynamo("TransactWriteItems", `{"TransactItems":[{"Put":{"TableName":"a"}},{"Update":{"TableName":"b"}},{"Delete":{"TableName":"a"}}]}`, `{}`),
			[]Call{write("dynamodb", "TransactWriteItems", "a", 2), write("dynamodb", "TransactWriteItems", "b", 1)}},
		{"a transaction that reads", dynamo("TransactGetItems", `{"TransactItems":[{"Get":{"TableName":"a"}},{"Get":{"TableName":"a"}}]}`, `{"Responses":[{"Item":{}},{}]}`),
			[]Call{read("dynamodb", "TransactGetItems", "a", 1)}},

		{"a message in JSON", sqs("SendMessage", `{"QueueUrl":"http://floci-api-1:4566/000000000000/jobs","MessageBody":"x"}`, `{"MessageId":"1"}`), []Call{write("sqs", "SendMessage", "jobs", 1)}},
		{"some of a batch", sqs("SendMessageBatch", `{"QueueUrl":"jobs","Entries":[{"Id":"1"},{"Id":"2"}]}`, `{"Successful":[{"Id":"1"}],"Failed":[{"Id":"2","Code":"InternalError","SenderFault":false}]}`),
			[]Call{write("sqs", "SendMessageBatch", "jobs", 1)}},
		{"messages", sqs("ReceiveMessage", `{"QueueUrl":"http://x/0/jobs"}`, `{"Messages":[{},{}]}`), []Call{read("sqs", "ReceiveMessage", "jobs", 2)}},
		{"no messages", sqs("ReceiveMessage", `{"QueueUrl":"http://x/0/jobs"}`, `{}`), []Call{read("sqs", "ReceiveMessage", "jobs", 0)}},
		{"a message that is done", sqs("DeleteMessage", `{"QueueUrl":"http://x/0/jobs","ReceiptHandle":"r"}`, `{}`), []Call{write("sqs", "DeleteMessage", "jobs", 0)}},
		{"the address of a queue", sqs("GetQueueUrl", `{"QueueName":"jobs"}`, `{"QueueUrl":"http://x/0/jobs"}`), []Call{read("sqs", "GetQueueUrl", "jobs", 0)}},

		{"a message in a form", query("sqs", "Action=SendMessage&QueueUrl=http%3A%2F%2Ffloci%3A4566%2F000000000000%2Fjobs&MessageBody=x", "<SendMessageResponse/>"), []Call{write("sqs", "SendMessage", "jobs", 1)}},
		{"a form that is not signed", query("", "Action=SendMessage&QueueUrl=http%3A%2F%2Ffloci%3A4566%2F000000000000%2Fjobs", "<SendMessageResponse/>"), []Call{write("sqs", "SendMessage", "jobs", 1)}},
		{"a form at the address of the queue", said{line: "POST /000000000000/jobs", kind: form, scope: "sqs", body: "Action=SendMessage&MessageBody=x"}, []Call{write("sqs", "SendMessage", "jobs", 1)}},
		{"a call in an address", said{line: "GET /?Action=ReceiveMessage&QueueUrl=http://floci:4566/000000000000/jobs", scope: "sqs", answer: "<R><Message><Body>&lt;Message&gt;</Body></Message><Message></Message></R>"},
			[]Call{read("sqs", "ReceiveMessage", "jobs", 2)}},
		{"some of a batch in a form", query("sqs", "Action=SendMessageBatch&QueueUrl=jobs&SendMessageBatchRequestEntry.1.Id=a&SendMessageBatchRequestEntry.1.MessageBody=x&SendMessageBatchRequestEntry.2.Id=b",
			"<R><BatchResultErrorEntry><Id>b</Id><Code>InternalError</Code><SenderFault>false</SenderFault></BatchResultErrorEntry></R>"), []Call{write("sqs", "SendMessageBatch", "jobs", 1)}},
		{"a topic", query("sns", "Action=Publish&TopicArn=arn%3Aaws%3Asns%3Aus-east-1%3A000000000000%3Anews&Message=x", "<PublishResponse/>"), []Call{write("sns", "Publish", "news", 1)}},
		{"a batch for a topic", query("sns", "Action=PublishBatch&TopicArn=arn:aws:sns:us-east-1:0:news&PublishBatchRequestEntries.member.1.Id=a&PublishBatchRequestEntries.member.2.Id=b", "<R><Failed></Failed></R>"),
			[]Call{write("sns", "PublishBatch", "news", 2)}},

		{"records", kinesis("PutRecords", `{"StreamName":"trips","Records":[{},{},{}]}`, `{"FailedRecordCount":1,"Records":[{"ShardId":"s"},{"ErrorCode":"ProvisionedThroughputExceededException"},{}]}`),
			[]Call{write("kinesis", "PutRecords", "trips", 2)}},
		{"a record by ARN", kinesis("PutRecord", `{"StreamARN":"arn:aws:kinesis:us-east-1:0:stream/trips"}`, `{}`), []Call{write("kinesis", "PutRecord", "trips", 1)}},
		{"a record in the old CBOR", said{line: "POST /", target: "Kinesis_20131202.PutRecord", kind: oldCBOR, body: "\xbfjStreamName\xff", answer: "\xbf\xff"}, []Call{write("kinesis", "PutRecord", "", 1)}},
		{"a call in CBOR", said{line: "POST /service/Kinesis_20131202/operation/GetRecords", scope: "kinesis", body: "\xbf\xff", answer: "\xbfgRecords\x80\xff"}, []Call{unread(read("kinesis", "GetRecords", "", 0))}},
		{"records in the old CBOR", said{line: "POST /", target: "Kinesis_20131202.GetRecords", kind: oldCBOR, body: "\xbfmShardIterator\xff", answer: "\xbfgRecords\x81\xff"}, []Call{unread(read("kinesis", "GetRecords", "", 0))}},
		{"records as a stream of events", kinesis("SubscribeToShard", `{"ConsumerARN":"arn:aws:kinesis:us-east-1:0:stream/trips/consumer/c:1"}`, "\x00\x00\x00\x10"), []Call{unread(read("kinesis", "SubscribeToShard", "trips", 0))}},
		{"messages that are packed", sqs("ReceiveMessage", `{"QueueUrl":"http://x/0/jobs"}`, "\x1f\x8b\x08"), []Call{unread(read("sqs", "ReceiveMessage", "jobs", 0))}},
		{"messages that are packed, in a form", query("sqs", "Action=ReceiveMessage&QueueUrl=jobs", "\x1f\x8b\x08"), []Call{unread(read("sqs", "ReceiveMessage", "jobs", 0))}},
		{"no messages in a form", query("sqs", "Action=ReceiveMessage&QueueUrl=jobs", `<?xml version="1.0"?><R/>`), []Call{read("sqs", "ReceiveMessage", "jobs", 0)}},
		{"a message in CBOR", said{line: "POST /service/AmazonSQS/operation/SendMessage", body: "\xbf\xff"}, []Call{write("sqs", "SendMessage", "", 1)}},

		{"events for two buses", said{line: "POST /", target: "AWSEvents.PutEvents", body: `{"Entries":[{"EventBusName":"shop"},{},{"EventBusName":"arn:aws:events:us-east-1:0:event-bus/shop"}]}`, answer: `{"FailedEntryCount":0,"Entries":[{},{},{}]}`},
			[]Call{write("events", "PutEvents", "shop", 2), write("events", "PutEvents", "default", 1)}},
		{"a secret", said{line: "POST /", target: "secretsmanager.GetSecretValue", body: `{"SecretId":"db/password"}`, answer: `{"SecretString":"x"}`}, []Call{read("secretsmanager", "GetSecretValue", "db/password", 1)}},
		{"a secret by ARN", said{line: "POST /", target: "secretsmanager.GetSecretValue", body: `{"SecretId":"arn:aws:secretsmanager:us-east-1:0:secret:db-password-AbC123"}`}, []Call{read("secretsmanager", "GetSecretValue", "db-password", 1)}},
		{"a flow", said{line: "POST /", target: "AWSStepFunctions.StartExecution", body: `{"stateMachineArn":"arn:aws:states:us-east-1:0:stateMachine:pay"}`}, []Call{write("states", "StartExecution", "pay", 1)}},
		{"a log", said{line: "POST /", target: "Logs_20140328.PutLogEvents", body: `{"logGroupName":"/app","logEvents":[{},{}]}`}, []Call{write("logs", "PutLogEvents", "/app", 2)}},

		{"a function", said{line: "POST /2015-03-31/functions/pay/invocations", scope: "lambda", body: "{}"}, []Call{write("lambda", "Invoke", "pay", 1)}},
		{"a function by ARN and version", said{line: "POST /2015-03-31/functions/arn%3Aaws%3Alambda%3Aus-east-1%3A0%3Afunction%3Apay%3Alive/invocations"}, []Call{write("lambda", "Invoke", "pay", 1)}},
		{"a thing", said{line: "POST /topics/cars/7/position?qos=1", scope: "iotdata", body: "{}"}, []Call{write("iotdata", "Publish", "cars/7/position", 1)}},
		{"another service", said{line: "GET /v1/pipes/x", scope: "pipes"}, []Call{read("pipes", "GET", "/v1/pipes/x", 0)}},
		{"an API of one's own", said{line: "GET /restapis/a1/prod/_user_request_/x"}, []Call{read("execute-api", "GET", "/restapis/a1/prod/_user_request_/x", 0)}},

		{"an object", s3("GET /photos/a/b.jpg?x-id=GetObject"), []Call{read("s3", "GetObject", "photos", 1)}},
		{"an object that is written", s3("PUT /photos/a/b.jpg"), []Call{write("s3", "PutObject", "photos", 1)}},
		{"an object that is not signed", said{line: "GET /photos/a"}, []Call{read("s3", "GetObject", "photos", 1)}},
		{"a signed address", said{line: "PUT /photos/a?X-Amz-Credential=test%2F20260101%2Fus-east-1%2Fs3%2Faws4_request"}, []Call{write("s3", "PutObject", "photos", 1)}},
		{"a list", s3("GET /photos?list-type=2"), []Call{read("s3", "ListObjects", "photos", 0)}},
		{"a look at an object", s3("HEAD /photos/a"), []Call{read("s3", "HeadObject", "photos", 0)}},
		{"a part of an object", s3("PUT /photos/a?partNumber=1&uploadId=u"), []Call{write("s3", "UploadPart", "photos", 0)}},
		{"all parts", s3("POST /photos/a?uploadId=u"), []Call{write("s3", "CompleteMultipartUpload", "photos", 1)}},
		{"the tags of an object", s3("GET /photos/a?tagging"), []Call{read("s3", "GET ?tagging", "photos", 0)}},
		{"more objects", said{line: "POST /photos?delete=", scope: "s3", body: "<Delete><Object><Key>a</Key></Object><Object><Key>b</Key></Object></Delete>", answer: "<DeleteResult/>"}, []Call{write("s3", "DeleteObjects", "photos", 2)}},
	} {
		if got := c.said.read(&iterators{}); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}
}

func TestCalls_WhatWentWrong(t *testing.T) {
	for _, c := range []struct {
		name string
		said said
		want Call
	}{
		{"JSON with __type", said{line: "POST /", target: "DynamoDB_20120810.PutItem", body: `{"TableName":"orders"}`, status: 400, answer: `{"__type":"com.amazonaws.dynamodb.v20120810#ValidationException","message":"One or more\n parameter values were invalid"}`},
			Call{Service: "dynamodb", Operation: "PutItem", Resource: "orders", Items: 1, Status: 400, ErrorType: "ValidationException", ErrorText: "One or more parameter values were invalid"}},
		{"JSON with a code", said{line: "POST /", target: "AmazonSQS.ReceiveMessage", body: `{"QueueUrl":"jobs"}`, status: 500, answer: `{"code":"InternalError","Message":"x"}`},
			Call{Service: "sqs", Operation: "ReceiveMessage", Resource: "jobs", Reads: true, Status: 500, ErrorType: "InternalError", ErrorText: "x"}},
		{"a header", said{line: "POST /2015-03-31/functions/pay/invocations", scope: "lambda", status: 404, answer: `{"message":"Function not found: pay"}`, head: map[string]string{"x-amzn-errortype": "ResourceNotFoundException:http://internal.amazon.com/x"}},
			Call{Service: "lambda", Operation: "Invoke", Resource: "pay", Items: 1, Status: 404, ErrorType: "ResourceNotFoundException", ErrorText: "Function not found: pay"}},
		{"XML", said{line: "GET /photos/a", scope: "s3", status: 404, answer: `<?xml version="1.0"?><Error><Code>NoSuchKey</Code><Message>The key &quot;a&quot; is not there</Message></Error>`},
			Call{Service: "s3", Operation: "GetObject", Resource: "photos", Reads: true, Status: 404, ErrorType: "NoSuchKey", ErrorText: `The key "a" is not there`}},
		{"XML in a form", said{line: "POST /", kind: form, scope: "sns", body: "Action=Publish&TopicArn=a:b:news", status: 404, answer: `<ErrorResponse><Error><Type>Sender</Type><Code>NotFound</Code><Message>Topic does not exist</Message></Error></ErrorResponse>`},
			Call{Service: "sns", Operation: "Publish", Resource: "news", Items: 1, Status: 404, ErrorType: "NotFound", ErrorText: "Topic does not exist"}},
		{"CBOR", said{line: "POST /service/Kinesis_20131202/operation/GetRecords", body: "\xbf\xff", status: 400, answer: "\xbf\xff"}, Call{Service: "kinesis", Operation: "GetRecords", Reads: true, Status: 400}},
		{"nothing", said{line: "HEAD /photos/a", scope: "s3", status: 404}, Call{Service: "s3", Operation: "HeadObject", Resource: "photos", Reads: true, Status: 404}},
		{"a secret in the message", said{line: "POST /", target: "DynamoDB_20120810.Scan", body: `{"TableName":"t"}`, status: 400, answer: `{"__type":"X","message":"password=hunter2 is wrong"}`},
			Call{Service: "dynamodb", Operation: "Scan", Resource: "t", Reads: true, Status: 400, ErrorType: "X", ErrorText: "password=[redacted] is wrong"}},
		{"a long message", said{line: "POST /", target: "DynamoDB_20120810.Scan", body: `{"TableName":"t"}`, status: 400, answer: `{"__type":"X","message":"` + strings.Repeat("ab ", 400) + `"}`},
			Call{Service: "dynamodb", Operation: "Scan", Resource: "t", Reads: true, Status: 400, ErrorType: "X", ErrorText: strings.TrimSpace(strings.Repeat("ab ", 100))}},

		{"all records", said{line: "POST /", target: "Kinesis_20131202.PutRecords", body: `{"StreamName":"trips","Records":[{},{}]}`, answer: `{"FailedRecordCount":2,"Records":[{"ErrorCode":"ProvisionedThroughputExceededException","ErrorMessage":"slow down"},{"ErrorCode":"ProvisionedThroughputExceededException","ErrorMessage":"slow down"}]}`},
			Call{Service: "kinesis", Operation: "PutRecords", Resource: "trips", Items: 2, Status: 400, ErrorType: "ProvisionedThroughputExceededException", ErrorText: "slow down"}},
		{"all events", said{line: "POST /", target: "AWSEvents.PutEvents", body: `{"Entries":[{"EventBusName":"shop"}]}`, answer: `{"FailedEntryCount":1,"Entries":[{"ErrorCode":"InternalFailure","ErrorMessage":"x"}]}`},
			Call{Service: "events", Operation: "PutEvents", Resource: "shop", Items: 1, Status: 503, ErrorType: "InternalFailure", ErrorText: "x"}},
		{"all messages", said{line: "POST /", target: "AmazonSQS.SendMessageBatch", body: `{"QueueUrl":"jobs","Entries":[{"Id":"1"}]}`, answer: `{"Failed":[{"Id":"1","Code":"InvalidMessageContents","Message":"bad","SenderFault":true}]}`},
			Call{Service: "sqs", Operation: "SendMessageBatch", Resource: "jobs", Items: 1, Status: 400, ErrorType: "InvalidMessageContents", ErrorText: "bad"}},
		{"all messages in a form", said{line: "POST /", kind: form, scope: "sns", body: "Action=PublishBatch&TopicArn=a:news&PublishBatchRequestEntries.member.1.Id=a",
			answer: "<R><Successful/><Failed><member><Code>InternalError</Code><Message>x</Message><SenderFault>false</SenderFault></member></Failed></R>"},
			Call{Service: "sns", Operation: "PublishBatch", Resource: "news", Items: 1, Status: 503, ErrorType: "InternalError", ErrorText: "x"}},
		{"all items", said{line: "POST /", target: "DynamoDB_20120810.BatchWriteItem", body: `{"RequestItems":{"a":[{}]}}`, answer: `{"UnprocessedItems":{"a":[{}]}}`},
			Call{Service: "dynamodb", Operation: "BatchWriteItem", Resource: "a", Items: 1, Status: 503, ErrorType: "UnprocessedItems", ErrorText: "The table did not take them. The same call can be made again."}},
	} {
		got := c.said.read(&iterators{})
		if !reflect.DeepEqual(got, []Call{c.want}) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}
}

// A call for records names a shard iterator and no stream.
func TestCalls_RecordsAreOfTheStreamOfTheirIterator(t *testing.T) {
	shards := &iterators{}
	said{line: "POST /", target: "Kinesis_20131202.GetShardIterator", body: `{"StreamName":"trips"}`, answer: `{"ShardIterator":"one"}`}.read(shards)
	for _, step := range [][2]string{{"one", "two"}, {"two", "three"}} {
		got := said{line: "POST /", target: "Kinesis_20131202.GetRecords", body: `{"ShardIterator":"` + step[0] + `"}`, answer: `{"Records":[{},{}],"NextShardIterator":"` + step[1] + `"}`}.read(shards)
		if len(got) != 1 || got[0].Resource != "trips" || got[0].Items != 2 || !got[0].Reads {
			t.Errorf("%s: %+v", step[0], got)
		}
	}
	if got := (said{line: "POST /", target: "Kinesis_20131202.GetRecords", body: `{"ShardIterator":"never seen"}`, answer: `{"Records":[]}`}).read(shards); got[0].Resource != "" {
		t.Errorf("an iterator that nobody has seen is of %q", got[0].Resource)
	}
	for i := range 3 * len(shards.ring) {
		shards.keep(fmt.Sprint("i", i), "other")
	}
	if len(shards.of) != len(shards.ring) || shards.stream("one") != "" {
		t.Errorf("%d iterators are kept", len(shards.of))
	}
}

func TestResolver(t *testing.T) {
	node := func(id, service string) core.CanvasNode { return core.CanvasNode{ID: id, ServiceID: service} }
	doc := core.CanvasDocument{Nodes: []core.CanvasNode{node("api", ""), node("jobs", ""), node("mails", ""), node("orders", ""), node("secret", ""), node("topic", ""),
		node("flow", "aws_sfn_state_machine"), node("cars", "aws_service:iot-core"), node("far", "aws_service:iot-core")},
		Edges: []core.CanvasEdge{{From: "api", To: "jobs"}, {From: "mails", To: "api"}, {From: "orders", To: "api"}, {From: "api", To: "cars"}}}
	addresses := map[string]string{"jobs": "aws_sqs_queue.j", "mails": "aws_sqs_queue.m", "orders": "aws_dynamodb_table.o", "secret": "aws_secretsmanager_secret.s", "topic": "aws_sns_topic.t"}
	r := NewResolver(doc, addresses, map[string]string{"sqs_queue_j_url": "http://localhost:4566/000000000000/jobs-1", "sqs_queue_m_url": "http://localhost:4566/000000000000/mails-1",
		"dynamodb_table_o_name": "orders-1", "secretsmanager_secret_s_name": "db/password", "sns_topic_t_arn": "arn:aws:sns:us-east-1:000000000000:news"})
	for _, c := range []struct{ from, service, resource, want string }{
		{"api", "sqs", "jobs-1", "jobs"},
		{"other", "sqs", "mails-1", "mails"}, // by its name, whether there is an arrow or not
		{"api", "sqs", "no-such", ""},
		{"api", "sqs", "", ""}, // one of two
		{"api", "dynamodb", "", "orders"},
		{"other", "dynamodb", "", ""},
		{"api", "dynamodb", "orders-2", ""}, // it named another one
		{"api", "secretsmanager", "db/password", "secret"},
		{"api", "sns", "news", "topic"},
		{"api", "sns", "", ""}, // no arrow
		{"api", "iotdata", "cars/7", "cars"},
		{"api", "states", "pay", ""},
		{"api", "execute-api", "x", ""},
	} {
		if got := r.Node(c.from, c.service, c.resource); got != c.want {
			t.Errorf("%s of %s for %q = %q, want %q", c.service, c.from, c.resource, got, c.want)
		}
	}
	if got := r.Names("aws_sqs_queue"); !reflect.DeepEqual(got, map[string]string{"jobs": "jobs-1", "mails": "mails-1"}) {
		t.Errorf("names = %v", got)
	}
	// The gateway for devices is drawn as one part and made as a rule for its topics.
	gateway := NewResolver(core.CanvasDocument{Nodes: []core.CanvasNode{node("api", ""), node("gateway", "")}, Edges: []core.CanvasEdge{{From: "api", To: "gateway"}}}, map[string]string{"gateway": "aws_iot_topic_rule.g"}, nil)
	if got := gateway.Node("api", "iotdata", "fleet/V-001/commands"); got != "gateway" {
		t.Errorf("a message for a device went to %q", got)
	}
}

// The codes of a transaction stand at the end of a text that grows with it.
func TestALongTransactionOfConditionsIsNoFailure(t *testing.T) {
	for _, c := range []struct {
		code   string
		failed bool
	}{{"ConditionalCheckFailed", false}, {"ThrottlingError", true}} {
		for _, n := range []int{1, 9, 10, 99} {
			reasons := strings.Repeat("ConditionalCheckFailed, ", n) + c.code
			got := said{line: "POST /", target: "DynamoDB_20120810.TransactWriteItems", body: `{"TransactItems":[{"Put":{"TableName":"orders"}}]}`, status: 400,
				answer: `{"__type":"TransactionCanceledException","message":"Transaction cancelled, please refer cancellation reasons for specific reasons [` + reasons + `]"}`}.read(nil)
			if len(got) != 1 || got[0].Failed() != c.failed || c.failed && len(got[0].ErrorText) > 300 {
				t.Errorf("%d conditions and %s: %+v", n, c.code, got)
			}
		}
	}
}
