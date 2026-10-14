package codeanalysis

import (
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"preflight/codeprivacy"
)

// Candidate is a snippet chosen for one question, before the gate has seen it. Content is raw:
// codeprivacy.Gate scrubs it.
type Candidate struct {
	NodeID  string
	Pattern Pattern
	Snippet codeprivacy.Snippet
}

// topic is what Select looks for: a line that shows the code does the thing a pattern is about.
// Selection is deliberately a topic filter, not a judgement: it decides what is worth reading,
// never whether something is wrong. Only the model's hypothesis, checked and then tested, says that.
type topic struct {
	pattern Pattern
	re      *regexp.Regexp
	purpose string
}

var topics = []topic{
	{NoTimeout, regexp.MustCompile(`(?i)\b(requests\.(get|post|put|patch|delete|request)|urlopen|http\.(Get|Post|NewRequest)|fetch\(|axios[.(]|HttpClient|http\.Client|urllib3|aiohttp\.Client|got\()`),
		"how this outbound call is made: its timeout, and whether a failing dependency is guarded by a circuit breaker"},
	{RetryWithoutBackoff, regexp.MustCompile(`(?i)(\bretr(y|ies)\b|\battempt(s)?\b|backoff|while\s+True|for\s*\{\s*$|for\s+attempt)`),
		"how failed calls are retried: the delay between attempts, backoff and jitter"},
	{OversizedPool, regexp.MustCompile(`(?i)(pool_size|max_overflow|max_connections|maxPoolSize|connectionLimit|connection_limit|PoolSize|SetMaxOpenConns|pool\s*=|createPool|Pool\()`),
		"how large the database connection pool is allowed to grow"},
	{NPlusOne, regexp.MustCompile(`(?i)(\.execute\(|\.query\(|\.find(One|By\w*)?\(|\bSELECT\b|\.objects\.(get|filter)\(|\.Query(Row)?\()`),
		"whether a query is issued once per item of a loop"},
	{NoGracefulShutdown, regexp.MustCompile(`(?i)(serve_forever|\.listen\(|ListenAndServe|app\.run\(|SIGTERM|signal\.signal|\.shutdown\(|server\.close|graceful)`),
		"how the server starts and how it stops: draining connections on shutdown"},
	{UnboundedCache, regexp.MustCompile(`(?i)(cache\s*=\s*(\{\}|dict\(\)|new Map|make\(map)|maxsize\s*=\s*None|queue\.Queue\(\s*\)|new Map\(\)|sync\.Map)`),
		"whether an in-memory cache or queue has a size bound"},
}

// codeExt is what Select reads: source files only.
var codeExt = map[string]bool{
	".py": true, ".js": true, ".mjs": true, ".ts": true, ".go": true, ".java": true, ".kt": true,
	".rb": true, ".cs": true, ".php": true, ".rs": true,
}

// IsCodeFile reports whether a repo-relative path is source Select reads.
func IsCodeFile(rel string) bool { return codeExt[strings.ToLower(path.Ext(rel))] }

const (
	windowBefore = 8
	windowAfter  = 12
	// perPatternPerFile bounds how many windows of one topic one file contributes.
	perPatternPerFile = 3
)

// Select reads the files of one app (path -> content, repo-relative with forward slashes) and
// returns the snippets worth sending, at most max, in a stable order. It never returns a file the
// gate would refuse, and never a whole file: each snippet is a short window around a match.
func Select(nodeID string, files map[string]string, max int) []Candidate {
	paths := make([]string, 0, len(files))
	for p := range files {
		if codeExt[strings.ToLower(path.Ext(p))] && codeprivacy.SensitivePath(p) == "" {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)

	var all []Candidate
	for _, p := range paths {
		lines := strings.Split(strings.ReplaceAll(files[p], "\r\n", "\n"), "\n")
		for _, t := range topics {
			var hits []int
			for i, l := range lines {
				if t.re.MatchString(l) {
					hits = append(hits, i)
				}
			}
			for _, w := range mergeWindows(hits, len(lines)) {
				if perPatternPerFile > 0 && countFor(all, p, t.pattern) >= perPatternPerFile {
					break
				}
				all = append(all, Candidate{NodeID: nodeID, Pattern: t.pattern, Snippet: codeprivacy.Snippet{
					Path: p, StartLine: w[0] + 1, EndLine: w[1] + 1, Purpose: t.purpose,
					Content: strings.Join(lines[w[0]:w[1]+1], "\n"),
				}})
			}
		}
	}
	all = dedupe(all)
	if max > 0 && len(all) > max {
		all = spread(all, max)
	}
	return all
}

func countFor(cs []Candidate, p string, pat Pattern) int {
	n := 0
	for _, c := range cs {
		if c.Snippet.Path == p && c.Pattern == pat {
			n++
		}
	}
	return n
}

// mergeWindows turns matching line indexes into [start,end] windows, merging overlaps.
func mergeWindows(hits []int, n int) [][2]int {
	var out [][2]int
	for _, h := range hits {
		s, e := max0(h-windowBefore), h+windowAfter
		if e >= n {
			e = n - 1
		}
		if k := len(out); k > 0 && s <= out[k-1][1]+1 {
			if e > out[k-1][1] {
				out[k-1][1] = e
			}
			continue
		}
		out = append(out, [2]int{s, e})
	}
	return out
}

func max0(i int) int {
	if i < 0 {
		return 0
	}
	return i
}

// dedupe drops a candidate whose window is exactly another's (two topics matching the same
// lines), keeping the first, so the same code is not sent twice for the same reason.
func dedupe(cs []Candidate) []Candidate {
	seen := map[string]bool{}
	var out []Candidate
	for _, c := range cs {
		k := c.Snippet.Path + ":" + itoa(c.Snippet.StartLine) + "-" + itoa(c.Snippet.EndLine)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, c)
	}
	return out
}

// spread keeps max candidates while giving every pattern a share, so one noisy topic cannot
// crowd the others out of the limit.
func spread(cs []Candidate, max int) []Candidate {
	by := map[Pattern][]Candidate{}
	var order []Pattern
	for _, c := range cs {
		if _, ok := by[c.Pattern]; !ok {
			order = append(order, c.Pattern)
		}
		by[c.Pattern] = append(by[c.Pattern], c)
	}
	var out []Candidate
	for len(out) < max {
		progressed := false
		for _, p := range order {
			if len(by[p]) > 0 && len(out) < max {
				out = append(out, by[p][0])
				by[p] = by[p][1:]
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Snippet.Path != out[j].Snippet.Path {
			return out[i].Snippet.Path < out[j].Snippet.Path
		}
		return out[i].Snippet.StartLine < out[j].Snippet.StartLine
	})
	return out
}

func itoa(i int) string { return strconv.Itoa(i) }
