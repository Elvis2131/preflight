package traffic

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestDiagnoseNamesTheCause(t *testing.T) {
	names := map[string]string{"app": "Orders API", "table": "Orders", "queue": "Order queue"}
	put := func(status int, kind, text string) Call {
		return Call{From: "app", To: "table", Service: "dynamodb", Operation: "PutItem", Resource: "orders", Status: status, ErrorType: kind, ErrorText: text}
	}
	gone := func(c Call) Call { c.Gone, c.Ms = true, 40; return c }
	trace := []string{"starting", "Traceback (most recent call last):", `  File "/app/app.py", line 3, in put`, "KeyError: 'lat'"}
	for name, c := range map[string]struct {
		facts    Facts
		node     string
		kind     Kind
		says     string
		seenBy   string
		noDetail bool
	}{
		"nothing wrong":            {facts: Facts{Status: 200, Calls: []Call{put(200, "", "")}}},
		"a healthy function":       {facts: Facts{Calls: []Call{put(200, "", "")}, Log: []string{"3 positions written"}}},
		"program ended":            {facts: Facts{Stop: &Stop{ExitCode: 1}, NoAnswer: "connection refused", Log: trace}, node: "app", kind: KindStopped, says: "Orders API stopped with exit code 1: KeyError: 'lat'"},
		"program ended silently":   {facts: Facts{Stop: &Stop{ExitCode: 137}}, node: "app", kind: KindStopped, says: "Orders API stopped with exit code 137.", noDetail: true},
		"code of the function":     {facts: Facts{Log: trace}, node: "app", kind: KindError, says: "Orders API failed: KeyError: 'lat'"},
		"code behind a 500":        {facts: Facts{Status: 500, Log: trace}, node: "app", kind: KindError, says: "Orders API answered 500: KeyError: 'lat'"},
		"request not accepted":     {facts: Facts{Status: 404}, node: "app", kind: KindRefused, says: "Orders API answered 404, so it did not accept the request.", noDetail: true},
		"service failed":           {facts: Facts{Status: 500, Calls: []Call{put(500, "InternalServerError", "disk")}, Log: trace}, node: "table", kind: KindService, says: "Orders could not do the call PutItem of Orders API: InternalServerError: disk", seenBy: "app"},
		"service turned it away":   {facts: Facts{Status: 500, Calls: []Call{put(400, "ProvisionedThroughputExceededException", "")}}, node: "table", kind: KindService, says: "Orders could not do the call PutItem of Orders API: ProvisionedThroughputExceededException", seenBy: "app"},
		"service did not answer":   {facts: Facts{NoAnswer: "timed out", Calls: []Call{put(0, "", "connection reset")}}, node: "table", kind: KindNoAnswer, says: "Orders did not answer the call PutItem of Orders API: connection reset", seenBy: "app"},
		"request was wrong":        {facts: Facts{Status: 502, Calls: []Call{put(400, "ValidationException", "One of the required keys was not given a value")}}, node: "app", kind: KindRefused, says: "Orders API made the call PutItem, and Orders refused it: ValidationException: One of the required keys was not given a value"},
		"tried again and it went":  {facts: Facts{Calls: []Call{put(500, "InternalServerError", ""), put(200, "", "")}}},
		"handled by the app":       {facts: Facts{Status: 200, Calls: []Call{put(400, "ValidationException", "")}}},
		"condition does not hold":  {facts: Facts{Calls: []Call{put(400, "ConditionalCheckFailedException", "The conditional request failed")}}},
		"condition in transaction": {facts: Facts{Calls: []Call{put(400, "TransactionCanceledException", "Transaction cancelled, please refer cancellation reasons for specific reasons [None, ConditionalCheckFailed]")}}},
		"the code gave up":         {facts: Facts{Status: 500, Said: "Internal Server Error", Calls: []Call{gone(put(0, "", "the code did not wait for the answer"))}}, node: "app", kind: KindError, says: "Orders API answered 500: it gave up on the call PutItem after 40 ms, before Orders answered"},
		"gave up and says why":     {facts: Facts{Status: 500, Calls: []Call{gone(put(0, "", ""))}, Log: trace}, node: "app", kind: KindError, says: "Orders API answered 500: KeyError: 'lat'"},
		"nobody waited for it":     {facts: Facts{NoAnswer: "timed out after 15 s", Calls: []Call{gone(put(0, "", ""))}}, node: "app", kind: KindNoAnswer, says: "Orders API did not answer: it gave up on the call PutItem after 40 ms, before Orders answered"},
		"function that gave up":    {facts: Facts{Calls: []Call{gone(put(0, "", ""))}}, node: "app", kind: KindNoAnswer, says: "Orders API failed: it gave up on the call PutItem after 40 ms, before Orders answered"},
		"gave up, does not matter": {facts: Facts{Status: 200, Calls: []Call{gone(put(0, "", ""))}}},
		"gave up and tried again":  {facts: Facts{Calls: []Call{gone(put(0, "", "")), put(200, "", "")}}},
		"gave up after a failure":  {facts: Facts{Status: 500, Calls: []Call{put(500, "InternalServerError", "disk"), gone(put(0, "", ""))}}, node: "table", kind: KindService, says: "Orders could not do the call PutItem of Orders API: InternalServerError: disk", seenBy: "app"},
		"no answer and no reason":  {facts: Facts{NoAnswer: "timed out after 15 s"}, node: "app", kind: KindNoAnswer, says: "Orders API did not answer: timed out after 15 s"},
		"an old error in a log":    {facts: Facts{Status: 200, Log: trace}},
		"the word error in a line": {facts: Facts{Log: []string{"batch done records=1 error=0", "batch done without error", `{"level":"INFO","message":"batch done","error":null}`, "[ERROR] the cache is not there, going on without it"}}},
		"the runtime says it":      {facts: Facts{Log: []string{"2026-12-27T15:04:05.005Z 8f507cfc-1111-4222-8333-1234567890ab Task timed out after 30.03 seconds"}}, node: "app", kind: KindError, says: "Orders API failed: Task timed out after 30.03 seconds"},
		"unknown thing was called": {facts: Facts{Calls: []Call{{From: "app", Service: "dynamodb", Operation: "PutItem", Resource: "ordrs", Status: 400, ErrorType: "ResourceNotFoundException"}}}, node: "app", kind: KindRefused, says: "Orders API made the call PutItem about ordrs, and the local AWS has nothing of that name."},
	} {
		t.Run(name, func(t *testing.T) {
			c.facts.Node, c.facts.At = "app", time.Unix(1, 0)
			c.facts.Name = func(n string) string { return names[n] }
			got := Diagnose(c.facts)
			if c.node == "" {
				if got != nil {
					t.Fatalf("got %+v, want no problem", got)
				}
				return
			}
			if got == nil {
				t.Fatal("no problem found")
			}
			if got.NodeID != c.node || got.Kind != c.kind || got.Says != c.says || got.SeenBy != c.seenBy || (got.Detail == "") != c.noDetail {
				t.Errorf("got %+v", *got)
			}
		})
	}
}

func TestErrorLine(t *testing.T) {
	for name, c := range map[string]struct {
		log  []string
		want string
	}{
		"python in lambda":            {[]string{"[ERROR] KeyError: 'lat'", "Traceback (most recent call last):", `  File "/var/task/app.py", line 9, in handler`}, "KeyError: 'lat'"},
		"boto":                        {[]string{"botocore.exceptions.ClientError: An error occurred (X) when calling the PutItem operation"}, "botocore.exceptions.ClientError: An error occurred (X) when calling the PutItem operation"},
		"node in lambda":              {[]string{`2026-12-27T10:00:00.000Z	abc	ERROR	Invoke Error 	{"errorType":"TypeError","errorMessage":"x is not a function","stack":["a"]}`}, "TypeError: x is not a function"},
		"java":                        {[]string{`Exception in thread "main" java.lang.IllegalStateException: no table`, "	at com.example.App.main(App.java:5)"}, "java.lang.IllegalStateException: no table"},
		"go":                          {[]string{"panic: runtime error: index out of range [3]", "goroutine 1 [running]:"}, "panic: runtime error: index out of range [3]"},
		"a level in JSON":             {[]string{`{"time": "2026-12-27T10:00:00Z", "level": "ERROR", "message": "could not reach the table", "tries": 3}`}, "could not reach the table (tries 3)"},
		"a level":                     {[]string{"2026-12-27 10:00:00,123 ERROR could not reach the table", "2026-12-27 10:00:01,000 INFO next"}, "ERROR could not reach the table"},
		"python in lambda, one event": {[]string{"[ERROR] KeyError: 'lat'\rTraceback (most recent call last):\r\u00a0\u00a0File \"/var/task/app.py\", line 9, in handler"}, "KeyError: 'lat'"},
		"python, bad import": {[]string{"[ERROR] Runtime.ImportModuleError: Unable to import module 'app': No module named 'requests'\rTraceback (most recent call last):",
			"INIT_REPORT Init Duration: 120.11 ms\tPhase: init\tStatus: error\tError Type: Runtime.ImportModuleError"}, "Runtime.ImportModuleError: Unable to import module 'app': No module named 'requests'"},
		"python logger":  {[]string{"[ERROR]\t2026-12-27T10:00:00.000Z\t8f507cfc-1111-4222-8333-1234567890ab\tcould not save\nTraceback (most recent call last):\n  File \"/var/task/app.py\", line 9\nKeyError: 'lat'"}, "KeyError: 'lat'"},
		"node, logged":   {[]string{"2026-12-27T10:00:00.000Z\t8f507cfc-1111-4222-8333-1234567890ab\tERROR\tTypeError: Cannot read properties of undefined (reading 'lat')\r    at handler (/var/task/index.js:3:9)"}, "TypeError: Cannot read properties of undefined (reading 'lat')"},
		"node, cut off":  {[]string{`2026-12-27T10:00:00.000Z	abc	ERROR	Invoke Error 	{"errorType":"Error","errorMessage":"no \"lat\" in it","stack":["Error: no lat","    at hand`}, `Error: no "lat" in it`},
		"node program":   {[]string{"/app/index.js:3", "    throw new Error('no table')", "    ^", "", "Error: no table", "    at Object.<anonymous> (/app/index.js:3:9)", "", "Node.js v22.1.0"}, "Error: no table"},
		"only a message": {[]string{"Error: no config file, going on without", "ready"}, "Error: no config file, going on without"},
		"java in lambda": {[]string{"no table: java.lang.IllegalStateException\njava.lang.IllegalStateException: no table\n\tat com.example.Handler.handleRequest(Handler.java:12)\nCaused by: java.lang.Exception: refused\n\t... 3 more"}, "java.lang.Exception: refused"},
		"go in lambda":   {[]string{`2026/12/27 10:00:00 {"errorMessage":"no table","errorType":"errorString"}`}, "errorString: no table"},
		"go server":      {[]string{"2026/12/27 10:00:00 http: panic serving 172.18.0.1:5000: assignment to entry in nil map", "goroutine 9 [running]:"}, "http: panic serving 172.18.0.1:5000: assignment to entry in nil map"},
		"dotnet":         {[]string{"Unhandled exception. System.InvalidOperationException: no table", "   at Program.Main()"}, "System.InvalidOperationException: no table"},
		"timed out":      {[]string{"2026-12-27T10:00:03.005Z 8f507cfc-1111-4222-8333-1234567890ab Task timed out after 3.00 seconds", "", "REPORT RequestId: 8f507cfc-1111-4222-8333-1234567890ab\tDuration: 3000.00 ms\tStatus: error"}, "Task timed out after 3.00 seconds"},
		"runtime ended":  {[]string{"ERROR giving up", "RequestId: 8f507cfc-1111-4222-8333-1234567890ab Error: Runtime exited with error: exit status 1", "Runtime.ExitError"}, "Runtime exited with error: exit status 1"},
		"a name wins":    {[]string{"KeyError: 'lat'", "ERROR giving up", "RequestId: 8f507cfc-1111-4222-8333-1234567890ab Error: Runtime exited with error: exit status 1", "Runtime.ExitError"}, "KeyError: 'lat'"},
		"no error":       {[]string{"0 errors so far", "error_count=0", "terrorist", "INFO ready"}, ""},
	} {
		if got, ok := ErrorLine(c.log); got != c.want || ok != (c.want != "") {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestTheLogOfAProblemHasTheErrorInIt(t *testing.T) {
	log := []string{"starting\nready"}
	for i := range 30 {
		log = append(log, fmt.Sprint("before ", i))
	}
	log = append(log, "KeyError: 'lat'")
	for i := range 100 {
		log = append(log, fmt.Sprint("after ", i))
	}
	p := Diagnose(Facts{Node: "app", Name: func(n string) string { return n }, Log: log})
	if p == nil || len(p.Log) != logTail || !slices.Contains(p.Log, "KeyError: 'lat'") || p.Log[logTail-1] != "after 29" {
		t.Errorf("got %+v", p)
	}
}

func TestTheSameLineAgainAndAgainIsWrittenOnce(t *testing.T) {
	log := []string{"starting"}
	for range 90 {
		log = append(log, "no table")
	}
	log = append(log, "ready", "no table")
	want := []string{"starting", "no table (90 times)", "ready", "no table"}
	if got := Tail(log); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := Tail(nil); len(got) != 0 {
		t.Errorf("no log gave %q", got)
	}
}

func TestExpectedRefusals(t *testing.T) {
	transaction := func(reasons string) Call {
		return Call{Service: "dynamodb", Operation: "TransactWriteItems", Status: 400, ErrorType: "TransactionCanceledException",
			ErrorText: "Transaction cancelled, please refer cancellation reasons for specific reasons " + reasons}
	}
	for _, c := range []struct {
		call   Call
		failed bool
	}{
		{Call{Service: "dynamodb", Operation: "CreateTable", Status: 400, ErrorType: "ResourceInUseException"}, false},
		{Call{Service: "dynamodb", Operation: "DeleteTable", Status: 400, ErrorType: "ResourceInUseException"}, true},
		{Call{Service: "s3", Operation: "CreateBucket", Status: 409, ErrorType: "BucketAlreadyOwnedByYou"}, false},
		{Call{Service: "s3", Operation: "GetObject", Status: 404, ErrorType: "NoSuchBucket"}, true},
		{Call{Service: "s3", Operation: "HeadObject", Status: 404}, false},
		{Call{Service: "sqs", Operation: "SendMessage", Status: 0}, true},
		{transaction("[ConditionalCheckFailed]"), false},
		{transaction("[None, ConditionalCheckFailed, None, ConditionalCheckFailed]"), false},
		{transaction("[ConditionalCheckFailed, ValidationError]"), true},
		{transaction("[TransactionConflict, None]"), true},
		{transaction("[None, None]"), true},
		{transaction("[ConditionalCheckFailed, None, No"), true}, // cut off, so the rest is not known
	} {
		if c.call.Failed() != c.failed {
			t.Errorf("%+v: failed = %v", c.call, !c.failed)
		}
	}
}
