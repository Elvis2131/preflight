package traffic

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Kind is what is wrong with a part.
type Kind string

const (
	KindStopped  Kind = "stopped"   // its program ended
	KindNoAnswer Kind = "no_answer" // a request to it, or a call of another part to it, got no answer; or its code did not wait for one
	KindError    Kind = "error"     // its own code failed
	KindRefused  Kind = "refused"   // it asked a service for something that the service refused
	KindService  Kind = "service"   // a service could not do what it was rightly asked
	KindNoCall   Kind = "no_call"   // it ran, and the next part on the path heard nothing of it
	KindNotTaken Kind = "not_taken" // a message is there for it and it does not take it
)

// Problem says which part is the cause and what is wrong with it.
type Problem struct {
	NodeID string `json:"nodeId"`
	Kind   Kind   `json:"kind"`
	// Says is one sentence that names the part and what is wrong. Detail is the error in the words of the program or of the local AWS.
	Says   string `json:"says"`
	Detail string `json:"detail,omitempty"`
	// SeenBy is the part that noticed it, when that is another one.
	SeenBy string `json:"seenBy,omitempty"`
	// Log is the end of what its code wrote, the error with it.
	Log []string  `json:"log,omitempty"`
	At  time.Time `json:"at"`
}

// Facts are what is known about one part in some stretch of time.
type Facts struct {
	Node string
	Name func(node string) string
	Stop *Stop
	// Status is what the part answered to a request, or 0 when it was sent none. NoAnswer is why there was no answer to one.
	Status   int
	NoAnswer string
	Said     string   // what an answer that is an error says
	Calls    []Call   // that its code made, the oldest first
	Log      []string // that its code wrote, the oldest first
	At       time.Time
}

// Diagnose finds the cause of what is wrong with a part, or nil when nothing is. The order is that of cause and effect: a program that
// has ended answers nothing, a service that fails makes the code that calls it fail, and only then is it the code itself.
func Diagnose(f Facts) *Problem {
	name := f.Name(f.Node)
	f.Log = rows(f.Log)
	at, line, how := errorIn(f.Log)
	p := func(node string, kind Kind, says, detail string) *Problem {
		out := &Problem{NodeID: node, Kind: kind, Says: says, Detail: detail, Log: around(f.Log, at), At: f.At}
		if node != f.Node {
			out.SeenBy = f.Node
		}
		return out
	}
	with := func(says, detail string) string {
		if detail == "" {
			return says + "."
		}
		return says + ": " + detail
	}
	if f.Stop != nil {
		return p(f.Node, KindStopped, with(fmt.Sprintf("%s stopped with exit code %d", name, f.Stop.ExitCode), line), line)
	}
	answered := f.Status > 0 && f.Status < 500 && f.NoAnswer == ""
	gaveUp := ""
	if c := failing(f.Calls); c != nil && !answered {
		to := cmp.Or(c.Resource, "the local AWS")
		if c.To != "" {
			to = f.Name(c.To)
		}
		said := strings.TrimSuffix(cmp.Or(c.ErrorType, statusWords(c.Status))+": "+c.ErrorText, ": ")
		switch {
		case c.Gone: // nobody knows whether an answer would have come, so this is about the code, and its log can say it better
			gaveUp = fmt.Sprintf("it gave up on the call %s after %d ms, before %s answered", c.Operation, c.Ms, to)
		case c.Status == 0:
			return p(cmp.Or(c.To, f.Node), KindNoAnswer, with(fmt.Sprintf("%s did not answer the call %s of %s", to, c.Operation, name), c.ErrorText), c.ErrorText)
		case c.Status >= 500 || c.throttled():
			return p(cmp.Or(c.To, f.Node), KindService, with(fmt.Sprintf("%s could not do the call %s of %s", to, c.Operation, name), said), said)
		case c.To == "" && c.Resource != "" && missing.MatchString(c.ErrorType):
			return p(f.Node, KindRefused, fmt.Sprintf("%s made the call %s about %s, and the local AWS has nothing of that name.", name, c.Operation, c.Resource), said)
		default:
			return p(f.Node, KindRefused, with(fmt.Sprintf("%s made the call %s, and %s refused it", name, c.Operation, to), said), said)
		}
	}
	switch {
	case f.NoAnswer != "":
		line = cmp.Or(line, gaveUp, f.NoAnswer)
		return p(f.Node, KindNoAnswer, with(name+" did not answer", line), line)
	case f.Status >= 500:
		line = cmp.Or(line, gaveUp, f.Said)
		return p(f.Node, KindError, with(fmt.Sprintf("%s answered %d", name, f.Status), line), line)
	case f.Status >= 400:
		return p(f.Node, KindRefused, with(fmt.Sprintf("%s answered %d, so it did not accept the request", name, f.Status), f.Said), cmp.Or(f.Said, line))
	case how >= ended && f.Status == 0: // a line that is merely marked as an error is no failure: many programs log what they deal with
		return p(f.Node, KindError, with(name+" failed", line), line)
	case gaveUp != "":
		return p(f.Node, KindNoAnswer, with(name+" failed", gaveUp), gaveUp)
	}
	return nil
}

// failing is the newest failed call that was not made good: a program that tries again and gets through has no problem. One that the code
// gave up comes last: code that fails at one call often gives up the others.
func failing(calls []Call) *Call {
	var gone *Call
	for i, c := range slices.Backward(calls) {
		if !c.Failed() {
			continue
		}
		if !slices.ContainsFunc(calls[i+1:], func(o Call) bool {
			return o.Service == c.Service && o.Operation == c.Operation && o.Resource == c.Resource && !o.Failed()
		}) {
			if !c.Gone {
				return &calls[i]
			}
			gone = cmp.Or(gone, &calls[i])
		}
	}
	return gone
}

// Expected reports whether a refusal is a normal answer that programs count on: a condition that does not hold, a look at whether
// something is there, or making something that is there already.
func (c Call) Expected() bool {
	switch c.ErrorType {
	case "ConditionalCheckFailedException", "NoSuchKey", "NotModified":
		return true
	// "You attempted to recreate an existing table." (Amazon DynamoDB API Reference, API_CreateTable.html) "The bucket you tried to
	// create already exists, and you own it." (Amazon S3 API Reference, API_CreateBucket.html; both fetched 2026-12-27)
	case "ResourceInUseException":
		return c.Service == "dynamodb" && c.Operation == "CreateTable"
	case "BucketAlreadyOwnedByYou":
		return c.Operation == "CreateBucket"
	case "TransactionCanceledException":
		return conditionsOnly.MatchString(c.ErrorText)
	}
	return c.Service == "s3" && c.Status == 404 && c.ErrorType != "NoSuchBucket" && (c.Operation == "HeadObject" || c.Operation == "GetObject")
}

// conditionsOnly finds a transaction that was cancelled for nothing but a condition: "if an item has no error it will have None code and Null
// message", "Conditional Check Failed: Code: ConditionalCheckFailed". (Amazon DynamoDB API Reference, API_TransactWriteItems.html, fetched
// 2026-12-27) The codes stand at the end of the message, in the order of the items: "... specific reasons [ConditionalCheckFailed, None]"
// (TransactionCanceledException, Floci 2.2.0).
var conditionsOnly = regexp.MustCompile(`\[(?:None, )*ConditionalCheckFailed(?:, (?:None|ConditionalCheckFailed))*\]$`)

// throttled: AWS gives these with status 400 too, and they say something about the service and not about the request.
func (c Call) throttled() bool {
	return c.Status == 429 || strings.Contains(c.ErrorType, "Throttl") || strings.Contains(c.ErrorType, "ThroughputExceeded") || c.ErrorType == "TooManyRequestsException"
}

// missing are the errors of AWS that say that what a call names is not there: ResourceNotFoundException (DynamoDB, Kinesis, Secrets Manager,
// EventBridge, Lambda), QueueDoesNotExist and AWS.SimpleQueueService.NonExistentQueue (SQS), NotFound (SNS), NoSuchBucket (S3).
var missing = regexp.MustCompile(`^(?:ResourceNotFound(?:Exception)?|QueueDoesNotExist|.*NonExistentQueue|NotFound(?:Exception)?|NoSuchBucket)$`)

func statusWords(status int) string { return fmt.Sprintf("status %d", status) }

const (
	logTail  = 40 // lines that go with a problem
	afterErr = 30 // of them, at most so many after the error: a stack trace stands below it
)

// Tail is the end of a log, as it goes with a problem.
func Tail(log []string) []string { return around(log, -1) }

// around is the end of a log, or the stretch with the error (at) when much was written after it.
func around(log []string, at int) []string {
	end := len(log)
	if at >= 0 {
		end = min(end, at+1+afterErr)
	}
	log = log[:end]
	// A program that is started again and again writes the same each time.
	var out []string
	times := 1
	for i, line := range log {
		if i+1 < len(log) && log[i+1] == line {
			times++
			continue
		}
		if times > 1 {
			line = fmt.Sprintf("%s (%d times)", line, times)
		}
		out, times = append(out, line), 1
	}
	return out[max(0, len(out)-logTail):]
}

// rows are the lines of a log of which one entry can hold several: a stack trace often comes as one. Between its lines is a newline or,
// from the runtimes of Python and Node.js for Lambda, a carriage return.
func rows(log []string) []string {
	if !slices.ContainsFunc(log, func(s string) bool { return strings.ContainsAny(s, "\r\n") }) {
		return log
	}
	var out []string
	for _, s := range log {
		out = slices.AppendSeq(out, strings.FieldsFuncSeq(s, func(r rune) bool { return r == '\r' || r == '\n' }))
	}
	return out
}

// weight is how well a line tells what went wrong.
type weight int

const (
	nothing weight = iota
	marked         // the program marked it as an error, which it may have dealt with
	ended          // the runtime of a function says that the code ended or took too long
	named          // an error with a name, or a panic
)

var (
	// "KeyError: 'lat'", "botocore.exceptions.ClientError: An error ...", "TypeError: x is not a function", "java.lang.Exception: no table",
	// "Runtime.HandlerNotFound: ..."
	namedError = regexp.MustCompile(`^(?:\[ERROR\]\s+)?(?:Uncaught\s+|Caused by:\s+|Unhandled exception\.\s+|Exception in thread "[^"]*"\s+)?` +
		`((?:(?:[A-Za-z_$][\w$]*\.)*[A-Za-z_$][\w$]*(?:Error|Exception|Exit|Interrupt|Fault)|(?:[A-Za-z_$][\w$]*\.)+(?:Error|Exception)|Exception|Runtime\.[A-Z]\w+)\b(?::.*)?)$`)
	// "Error: no table" is the most common error of Node.js, and also how many programs begin a mere message. The line below tells.
	plainError = regexp.MustCompile(`^(?:Uncaught\s+)?(Error: .+)$`)
	goPanic    = regexp.MustCompile(`^(?:panic|fatal error): .+|^http: panic serving .+`)
	// "Task timed out after 3.00 seconds" (AWS Lambda Developer Guide, troubleshooting-invocation.html, fetched 2026-12-27), "RequestId:
	// ... Error: Runtime exited with error: exit status 1"
	runtimeSays = regexp.MustCompile(`Task timed out after [\d.]+ seconds|Runtime exited (?:with error: .+|without providing a reason)`)
	accounts    = regexp.MustCompile(`^(?:START|END|REPORT|INIT_START|INIT_REPORT|EXTENSION)\b.*(?:RequestId|Runtime Version|Init Duration|Name):`)
	levelError  = regexp.MustCompile(`(?i)(?:^|[\s\[|"=])(?:error|fatal|critical)(?:$|[\s\]|":,=])`)
	stamp       = regexp.MustCompile(`^\[?\d{4}[-/]\d\d[-/]\d\d[T ][\d:.,]+(?:Z|[+-]\d\d:?\d\d)?\]?\s+`)
	// What the runtimes for Lambda put in front of a line that the code logs: "[ERROR]\t<time>\t<request>\t" in Python, and
	// "<time>\t<request>\tERROR\t" in Node.js.
	lambdaFront = regexp.MustCompile(`^(?:\[ERROR\]\t\S+\t)?(?:[0-9a-f]{8}-[0-9a-f-]{27}|undefined)\t(?:(?:ERROR|FATAL)\t)?`)
)

// ErrorLine finds the line of a log that says best what went wrong: the newest error with a name, or else what the runtime of a function
// said, or else the newest line that a program marked as an error. It reads the text as it is and claims no more than that the line is there.
func ErrorLine(log []string) (string, bool) {
	_, line, _ := errorIn(rows(log))
	return line, line != ""
}

// Broke reports whether a log says that code failed: with an error that has a name, or in the words of the runtime of a function.
func Broke(log []string) bool {
	_, _, how := errorIn(rows(log))
	return how >= ended
}

// errorIn is ErrorLine with the place of the line, or -1, and with what kind of line it is.
func errorIn(log []string) (at int, line string, how weight) {
	at = -1
	for i := range slices.Backward(log) {
		if said, w := weigh(log, i); w > how {
			at, line, how = i, said, w
		}
		if how == named {
			break
		}
	}
	return at, line, how
}

// weigh says what one line of a log tells about what went wrong, and how well.
func weigh(log []string, i int) (string, weight) {
	line := strings.TrimSpace(stamp.ReplaceAllString(strings.TrimSpace(log[i]), ""))
	if accounts.MatchString(line) {
		return "", nothing
	}
	bare := strings.TrimSpace(lambdaFront.ReplaceAllString(line, ""))
	said := lambdaJSON(line)
	if said == "" {
		said = line
		if m := namedError.FindStringSubmatch(bare); m != nil {
			said = m[1]
		} else if m := plainError.FindStringSubmatch(bare); m != nil && i+1 < len(log) && strings.HasPrefix(strings.TrimSpace(log[i+1]), "at ") {
			said = m[1]
		} else if goPanic.MatchString(bare) {
			said = bare
		} else if m := runtimeSays.FindString(line); m != "" {
			return clip(m), ended
		} else if levelError.MatchString(line) {
			return clip(Plain(line)), marked
		} else {
			return "", nothing
		}
	}
	if m := runtimeSays.FindString(said); m != "" {
		return clip(m), ended
	}
	if said == "Runtime.ExitError" { // another line says how it ended
		return said, marked
	}
	return clip(said), named
}

var jsonField = regexp.MustCompile(`"(errorType|errorMessage)"\s*:\s*"((?:[^"\\]|\\.)*)`)

// lambdaJSON reads the error of a function as its runtime writes it: {"errorType": "...", "errorMessage": "..."}, alone or somewhere in a
// line, and also when the line was cut off behind them.
func lambdaJSON(line string) string {
	if !strings.Contains(line, `"errorType"`) {
		return ""
	}
	found := map[string]string{}
	for _, m := range jsonField.FindAllStringSubmatch(line, -1) {
		if _, ok := found[m[1]]; !ok {
			text, err := strconv.Unquote(`"` + m[2] + `"`)
			if err != nil {
				text = m[2]
			}
			found[m[1]] = text
		}
	}
	if found["errorType"] == "" {
		return ""
	}
	return strings.TrimSuffix(found["errorType"]+": "+found["errorMessage"], ": ")
}

func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 240 {
		return string(r[:240]) + "..."
	}
	return s
}
