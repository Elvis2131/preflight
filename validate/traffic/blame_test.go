package traffic

import (
	"testing"
	"time"
)

func TestDiagnoseNamesTheCause(t *testing.T) {
	names := map[string]string{"app": "Orders API", "table": "Orders", "queue": "Order queue"}
	put := func(status int, kind, text string) Call {
		return Call{From: "app", To: "table", Service: "dynamodb", Operation: "PutItem", Resource: "orders", Status: status, ErrorType: kind, ErrorText: text}
	}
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
		"no answer and no reason":  {facts: Facts{NoAnswer: "timed out after 15 s"}, node: "app", kind: KindNoAnswer, says: "Orders API did not answer: timed out after 15 s"},
		"an old error in a log":    {facts: Facts{Status: 200, Log: trace}},
		"unknown thing was called": {facts: Facts{Calls: []Call{{From: "app", Service: "dynamodb", Operation: "PutItem", Resource: "ordrs", Status: 400, ErrorType: "ResourceNotFoundException"}}}, node: "app", kind: KindRefused, says: "Orders API made the call PutItem, and ordrs refused it: ResourceNotFoundException"},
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
		"python in lambda": {[]string{"[ERROR] KeyError: 'lat'", "Traceback (most recent call last):", `  File "/var/task/app.py", line 9, in handler`}, "KeyError: 'lat'"},
		"boto":             {[]string{"botocore.exceptions.ClientError: An error occurred (X) when calling the PutItem operation"}, "botocore.exceptions.ClientError: An error occurred (X) when calling the PutItem operation"},
		"node in lambda":   {[]string{`2026-12-27T10:00:00.000Z	abc	ERROR	Invoke Error 	{"errorType":"TypeError","errorMessage":"x is not a function","stack":["a"]}`}, "TypeError: x is not a function"},
		"java":             {[]string{`Exception in thread "main" java.lang.IllegalStateException: no table`, "	at com.example.App.main(App.java:5)"}, "java.lang.IllegalStateException: no table"},
		"go":               {[]string{"panic: runtime error: index out of range [3]", "goroutine 1 [running]:"}, "panic: runtime error: index out of range [3]"},
		"a level":          {[]string{"2026-12-27 10:00:00,123 ERROR could not reach the table", "2026-12-27 10:00:01,000 INFO next"}, "ERROR could not reach the table"},
		"no error":         {[]string{"0 errors so far", "error_count=0", "terrorist", "INFO ready"}, ""},
	} {
		if got, ok := ErrorLine(c.log); got != c.want || ok != (c.want != "") {
			t.Errorf("%s: got %q", name, got)
		}
	}
}
