package codeanalysis

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"preflight/codeprivacy"
	"preflight/core"
)

const (
	maxTitle       = 140
	maxExplanation = 700
	maxHypotheses  = 12
)

// SystemRules is the instruction block prepended to the task. The provider adapter adds its own
// system prompt (snippets are data); these are the task-specific rules.
const taskRules = `You look for places where application code is likely to fail under load or when a dependency breaks. You find HYPOTHESES for a developer to test; you never state that something is broken.

Look only for these patterns, by these exact ids:
- no_timeout: an outbound call (HTTP, database, queue) with no timeout, or a very long one.
- retry_without_backoff: retries with no backoff or jitter (retry-storm risk).
- oversized_pool: a connection pool that could grow beyond a database's connection limit.
- n_plus_one: a query issued once per item of a loop.
- no_circuit_breaker: a critical dependency is called with nothing that stops calling it once it keeps failing.
- no_graceful_shutdown: the server does not drain connections when it is stopped.
- unbounded_cache: an in-memory cache or queue with no size bound.

Rules:
1. Report a pattern only if the snippets show it. If the code already handles it (a timeout is set, backoff is used, the pool is small, the query is outside the loop), do not report it. Reporting nothing is a correct answer.
2. Every hypothesis must cite the exact file and line range of the code that shows it, using the paths and line numbers printed on each snippet header. Cite only lines that were sent.
3. Do not name files, functions or libraries that are not in the snippets.
4. Each explanation is at most 3 sentences, no markdown, and says what could go wrong and why, as a possibility.

Reply with ONLY one JSON object, no code fences:
{"hypotheses": [{"pattern": "<id>", "title": "<short title>", "explanation": "<text>", "citations": [{"path": "<path>", "start_line": <n>, "end_line": <n>}]}]}`

// Task is the question handed to the gate with the snippets.
func Task() string { return taskRules }

type rawReply struct {
	Hypotheses []struct {
		Pattern     string `json:"pattern"`
		Title       string `json:"title"`
		Explanation string `json:"explanation"`
		Citations   []struct {
			Path  string `json:"path"`
			Start int    `json:"start_line"`
			End   int    `json:"end_line"`
		} `json:"citations"`
	} `json:"hypotheses"`
}

var filenameInProse = regexp.MustCompile(`[A-Za-z0-9_./-]+\.(py|js|mjs|ts|go|java|kt|rb|cs|php|rs)\b`)

// Parse turns the model's answer into hypotheses for one app box, checking every one against
// what was actually sent (sent is the SentRun's snippets, scrubbed, exactly as they went out).
// A finding that fails a check is dropped and reported as a Rejection; nothing is repaired. The
// result is deterministic for a given answer.
func Parse(answer, nodeID, runID string, sent []codeprivacy.SentSnippet, model string) ([]Hypothesis, []Rejection, error) {
	start, end := strings.Index(answer, "{"), strings.LastIndex(answer, "}")
	if start < 0 || end <= start {
		return nil, nil, errors.New("the reply contains no JSON object")
	}
	var raw rawReply
	if err := json.Unmarshal([]byte(answer[start:end+1]), &raw); err != nil {
		return nil, nil, fmt.Errorf("the reply is not the requested JSON object: %w", err)
	}
	sentPaths := map[string]bool{}
	for _, s := range sent {
		sentPaths[s.Path] = true
		sentPaths[path.Base(s.Path)] = true
	}
	var out []Hypothesis
	var rej []Rejection
	seen := map[string]bool{}
	for i, r := range raw.Hypotheses {
		reject := func(why string) { rej = append(rej, Rejection{Pattern: r.Pattern, Reason: why}) }
		if i >= maxHypotheses {
			reject("more findings than the limit of " + fmt.Sprint(maxHypotheses))
			continue
		}
		pat := Pattern(strings.TrimSpace(r.Pattern))
		kind, detail, known := CheckFor(pat)
		if !known {
			reject("not one of the patterns this analysis looks for")
			continue
		}
		title, expl := strings.TrimSpace(r.Title), strings.TrimSpace(r.Explanation)
		switch {
		case title == "" || expl == "":
			reject("missing title or explanation")
			continue
		case len(title) > maxTitle || len(expl) > maxExplanation:
			reject("title or explanation is too long")
			continue
		case len(r.Citations) == 0:
			reject("cites no code — an uncited finding is rejected")
			continue
		}
		var cites []Citation
		bad := ""
		for _, c := range r.Citations {
			if !citationInSent(c.Path, c.Start, c.End, sent) {
				bad = fmt.Sprintf("cites %s:%d-%d, which is not inside any snippet that was sent", c.Path, c.Start, c.End)
				break
			}
			cites = append(cites, Citation{Path: c.Path, StartLine: c.Start, EndLine: c.End})
		}
		if bad != "" {
			reject(bad)
			continue
		}
		// The prose may not name a file that was not sent either.
		stray := ""
		for _, f := range filenameInProse.FindAllString(title+" "+expl, -1) {
			if !sentPaths[f] && !sentPaths[path.Base(f)] {
				stray = f
				break
			}
		}
		if stray != "" {
			reject("mentions a file that was not sent: " + stray)
			continue
		}
		sort.Slice(cites, func(a, b int) bool {
			if cites[a].Path != cites[b].Path {
				return cites[a].Path < cites[b].Path
			}
			return cites[a].StartLine < cites[b].StartLine
		})
		id := hypothesisID(nodeID, pat, cites[0])
		if seen[id] {
			reject("duplicates an earlier finding")
			continue
		}
		seen[id] = true
		prov := core.NewProvenance(core.KindLLMReasoned, "reason/"+model+":code-analysis:"+string(pat)).
			WithReason(fmt.Sprintf("reasoned from the code sent in run %s, citing %s:%d-%d", runID, cites[0].Path, cites[0].StartLine, cites[0].EndLine))
		if err := prov.Validate(); err != nil {
			reject(err.Error())
			continue
		}
		out = append(out, Hypothesis{
			ID: id, NodeID: nodeID, Pattern: pat, Title: title, Explanation: expl, Citations: cites,
			CheckKind: kind, CheckDetail: detail, Status: NotYetConfirmed, Label: StatusLabel, RunID: runID, Provenance: prov,
		})
	}
	return out, rej, nil
}

// citationInSent reports whether [start,end] of p lies inside one sent snippet's line range.
func citationInSent(p string, start, end int, sent []codeprivacy.SentSnippet) bool {
	if start < 1 || end < start {
		return false
	}
	for _, s := range sent {
		if s.Path == p && start >= s.StartLine && end <= s.EndLine {
			return true
		}
	}
	return false
}

// hypothesisID is stable across runs for the same finding, so a test result recorded against it
// still finds it after the analysis is run again.
func hypothesisID(nodeID string, p Pattern, c Citation) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%d", nodeID, p, c.Path, c.StartLine)))
	return "hyp-" + hex.EncodeToString(sum[:])[:10]
}
