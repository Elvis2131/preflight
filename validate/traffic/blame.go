package traffic

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Kind is what is wrong with a part.
type Kind string

const (
	KindStopped  Kind = "stopped"   // its program ended
	KindNoAnswer Kind = "no_answer" // a request to it, or a call of another part to it, got no answer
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
	Calls    []Call   // that its code made, the oldest first
	Log      []string // that its code wrote, the oldest first
	At       time.Time
}

// Diagnose finds the cause of what is wrong with a part, or nil when nothing is. The order is that of cause and effect: a program that
// has ended answers nothing, a service that fails makes the code that calls it fail, and only then is it the code itself.
func Diagnose(f Facts) *Problem {
	name := f.Name(f.Node)
	line, wrote := ErrorLine(f.Log)
	p := func(node string, kind Kind, says, detail string) *Problem {
		out := &Problem{NodeID: node, Kind: kind, Says: says, Detail: detail, Log: tail(f.Log), At: f.At}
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
	if c := failing(f.Calls); c != nil && !answered {
		to := cmp.Or(c.Resource, "the local AWS")
		if c.To != "" {
			to = f.Name(c.To)
		}
		said := strings.TrimSuffix(cmp.Or(c.ErrorType, statusWords(c.Status))+": "+c.ErrorText, ": ")
		switch {
		case c.Status == 0:
			return p(cmp.Or(c.To, f.Node), KindNoAnswer, with(fmt.Sprintf("%s did not answer the call %s of %s", to, c.Operation, name), c.ErrorText), c.ErrorText)
		case c.Status >= 500 || c.throttled():
			return p(cmp.Or(c.To, f.Node), KindService, with(fmt.Sprintf("%s could not do the call %s of %s", to, c.Operation, name), said), said)
		default:
			return p(f.Node, KindRefused, with(fmt.Sprintf("%s made the call %s, and %s refused it", name, c.Operation, to), said), said)
		}
	}
	switch {
	case f.NoAnswer != "":
		return p(f.Node, KindNoAnswer, with(name+" did not answer", cmp.Or(line, f.NoAnswer)), cmp.Or(line, f.NoAnswer))
	case f.Status >= 500:
		return p(f.Node, KindError, with(fmt.Sprintf("%s answered %d", name, f.Status), line), line)
	case f.Status >= 400:
		return p(f.Node, KindRefused, fmt.Sprintf("%s answered %d, so it did not accept the request.", name, f.Status), line)
	case wrote && f.Status == 0:
		return p(f.Node, KindError, with(name+" failed", line), line)
	}
	return nil
}

// failing is the newest failed call that was not made good: a program that tries again and gets through has no problem.
func failing(calls []Call) *Call {
	for i, c := range slices.Backward(calls) {
		if !c.Failed() {
			continue
		}
		if !slices.ContainsFunc(calls[i+1:], func(o Call) bool {
			return o.Service == c.Service && o.Operation == c.Operation && o.Resource == c.Resource && !o.Failed()
		}) {
			return &calls[i]
		}
	}
	return nil
}

// Expected reports whether a refusal is a normal answer that programs count on: a condition that does not hold, or a look at whether
// something is there.
func (c Call) Expected() bool {
	switch c.ErrorType {
	case "ConditionalCheckFailedException", "NoSuchKey", "NotModified":
		return true
	}
	return c.Service == "s3" && c.Status == 404 && (c.Operation == "HeadObject" || c.Operation == "GetObject")
}

// throttled: AWS gives these with status 400 too, and they say something about the service and not about the request.
func (c Call) throttled() bool {
	return c.Status == 429 || strings.Contains(c.ErrorType, "Throttl") || strings.Contains(c.ErrorType, "ThroughputExceeded") || c.ErrorType == "TooManyRequestsException"
}

func statusWords(status int) string { return fmt.Sprintf("status %d", status) }

const logTail = 40

func tail(log []string) []string {
	if len(log) > logTail {
		log = log[len(log)-logTail:]
	}
	return slices.Clone(log)
}

var (
	// "KeyError: 'lat'", "botocore.exceptions.ClientError: An error ...", "TypeError: x is not a function"
	namedError = regexp.MustCompile(`^(?:\[ERROR\]\s+)?(?:Uncaught\s+|Caused by:\s+|Exception in thread "[^"]*"\s+)?((?:[A-Za-z_$][\w$]*\.)*[A-Za-z_$][\w$]*(?:Error|Exception|Exit|Interrupt|Fault)\b(?::.*)?)$`)
	goPanic    = regexp.MustCompile(`^(?:panic|fatal error): .+`)
	levelError = regexp.MustCompile(`(?i)(?:^|[\s\[|"=])(?:error|fatal|critical)(?:$|[\s\]|":,=])`)
	stamp      = regexp.MustCompile(`^\[?\d{4}-\d\d-\d\d[T ][\d:.,]+(?:Z|[+-]\d\d:?\d\d)?\]?\s+`)
)

// ErrorLine finds the line of a log that says best what went wrong: the newest error with a name, or else the newest line that a program
// marked as an error. It reads the text as it is and claims no more than that the line is there.
func ErrorLine(log []string) (string, bool) {
	marked := ""
	for _, raw := range slices.Backward(log) {
		line := strings.TrimSpace(stamp.ReplaceAllString(strings.TrimSpace(raw), ""))
		if said := lambdaJSON(line); said != "" {
			return said, true
		}
		if m := namedError.FindStringSubmatch(line); m != nil {
			return clip(m[1]), true
		}
		if goPanic.MatchString(line) {
			return clip(line), true
		}
		if marked == "" && levelError.MatchString(line) {
			marked = clip(line)
		}
	}
	return marked, marked != ""
}

// lambdaJSON reads the error of a function as its runtime writes it: {"errorType": "...", "errorMessage": "..."}, alone or at the end of
// a line.
func lambdaJSON(line string) string {
	at := strings.Index(line, `{"errorType"`)
	if at < 0 {
		if at = strings.Index(line, `{"errorMessage"`); at < 0 {
			return ""
		}
	}
	var e struct{ ErrorType, ErrorMessage string }
	if json.Unmarshal([]byte(line[at:]), &e) != nil || e.ErrorType+e.ErrorMessage == "" {
		return ""
	}
	return clip(strings.TrimSuffix(strings.TrimPrefix(e.ErrorType+": "+e.ErrorMessage, ": "), ": "))
}

func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 240 {
		return string(r[:240]) + "..."
	}
	return s
}
