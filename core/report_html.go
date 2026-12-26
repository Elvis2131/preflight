// This file is PC-122's own core-side half: a pure, deterministic HTML rendering of
// core.Report. Renders layout only, per the Card's own explicit instruction — every
// value on the page already exists on the Report struct; this file computes nothing
// new (no verdict, no derived number, no content decision beyond "which template
// slot does this field go in"). Pure Go html/template — no subprocess, no I/O — so
// this can live in core (I1) exactly like core/graph.go's own RenderDOT; only the
// PDF conversion step (an external tool) needs the subprocess boundary render/
// already established for SVG (PC-81), and lives there instead, not here.
//
// Determinism: html/template's own `range` over a Go map iterates in SORTED key
// order (a documented Go stdlib guarantee, text/template's own spec, since Go 1.12) —
// so ExecutiveSummary.ScorecardStatusCounts/ComplianceCatalogCounts/
// ComplianceResultCounts (all maps) render in stable order with no explicit sort
// needed here. Every other field this template walks is already a slice (stable,
// caller-determined order) or a scalar. No clock read, no randomness — the exact
// same guarantee core.RenderDOT's own doc comment already states for the diagram.
package core

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"
)

// reportHTMLTemplate is deliberately one literal constant, not loaded from disk —
// same "no external file the binary could silently drift from" reasoning
// core/graph.go's own DOT template already follows. Mandatory content, per the
// Card's own explicit list, each marked below with which section renders it: cost
// disclaimer, not_assessable reasons, compliance not-assessable-from-architecture
// counts, and the assumptions appendix.
//
// Paper does not scroll, so in print the whole drawing is made to fit the page and the reader zooms in.
const reportHTMLTemplate = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Architecture Assurance Report — {{.Project.Name}} v{{.VersionNumber}}{{if .LocalRun}} (includes local-run results: measured on your machine, not AWS performance figures){{end}}</title>
<style>
body{font-family:Georgia,serif;max-width:960px;margin:2rem auto;padding:0 1rem;color:#0f172a}
h1,h2,h3{font-family:Arial,sans-serif}
h1{font-size:1.6rem;border-bottom:2px solid #0f172a;padding-bottom:.5rem}
h2{font-size:1.2rem;margin-top:2rem;border-bottom:1px solid #cbd5e1;padding-bottom:.25rem}
table{border-collapse:collapse;width:100%;margin:.5rem 0}
th,td{border:1px solid #cbd5e1;padding:.35rem .5rem;font-size:.85rem;text-align:left;vertical-align:top}
th{background:#f1f5f9}
.disclaimer{background:#fef3c7;border:1px solid #d97706;padding:.75rem;font-size:.85rem;margin:.5rem 0}
.not-assessable{color:#92400e}
.reason{font-style:italic;color:#64748b}
td a{overflow-wrap:anywhere}
.diagram{border:1px solid #cbd5e1;padding:.5rem;overflow:auto}
code{background:#f1f5f9;padding:0 .2rem}
@media print{.diagram{overflow:visible;border:0;padding:0}.diagram svg{max-width:100%;height:auto}h2,h3{break-after:avoid}tr{break-inside:avoid}}
</style>
</head>
<body>
<h1>Architecture Assurance Report</h1>
<p>{{.Project.Name}}, version {{.VersionNumber}}</p>
{{with .Project.Description}}<p>{{.}}</p>
{{end}}{{with .Project.Owner}}<p>Owner: {{.}}</p>
{{end}}
<h2>Diagram</h2>
<div class="diagram">{{.Graph}}</div>

<h2>Executive summary</h2>
<p>Counts for each area only. There is no overall score.</p>
<h3>How the checks came out</h3>
<table><tr><th>Result</th><th>Count</th></tr>
{{range $status, $count := .ExecutiveSummary.ScorecardStatusCounts}}<tr><td>{{words $status}}</td><td>{{$count}}</td></tr>
{{end}}</table>
<h3>Targets you set</h3>
<p>{{.ExecutiveSummary.NFREvaluatedCount}} checked, {{.ExecutiveSummary.NFRNotEvaluatedCount}} not checked.</p>
<h3>How many rules of each standard can be checked from a drawing</h3>
<table><tr><th>Standard</th><th>Can be checked</th><th>Only in part</th><th class="not-assessable">Can't be checked</th></tr>
{{range $fw, $c := .ExecutiveSummary.ComplianceCatalogCounts}}<tr><td>{{standard $fw}}</td><td>{{$c.Assessable}}</td><td>{{$c.Partial}}</td><td class="not-assessable">{{$c.NotAssessable}}</td></tr>
{{end}}</table>

<h2>Targets you set</h2>
<table><tr><th>Target</th><th>Priority</th><th>Value</th><th>Checked</th><th>Checked by, or why not</th></tr>
{{range .NFRConformance}}<tr>
<td>{{words .RequirementID}}</td><td>{{words .Priority}}</td><td>{{.Value}}</td><td>{{if .Evaluated}}yes{{else}}no{{end}}</td>
<td>{{if .Evaluated}}{{range .FindingIDs}}{{findingName $.Report .}}<br>{{end}}{{else}}<span class="reason">{{plain $.Report .Reason}}</span>{{end}}</td>
</tr>{{end}}</table>

<h2>Compliance by framework</h2>
{{range .Compliance}}
<h3>{{standard .Framework}}</h3>
<table><tr><th>Rule</th><th>Title</th><th>Can a drawing show it?</th><th>Result</th><th>Why</th></tr>
{{range .Controls}}<tr>
<td>{{.RequirementID}}</td><td>{{.Title}}</td><td>{{words .Classification}}</td>
<td{{if eq (print .Result.Status) "not_assessable"}} class="not-assessable"{{end}}>{{words .Result.Status}}</td>
<td class="reason">{{plain $.Report .Rationale}}</td>
</tr>{{end}}</table>
{{end}}

<h2>Failure modes</h2>
{{if .FailureModes.Available}}
<table><tr><th>What was checked</th><th>Trigger</th><th>How it is known</th><th>Impact</th><th>Result</th></tr>
{{range .FailureModes.Findings}}<tr>
<td>{{findingName $.Report .ID}}</td>
<td>{{plain $.Report .Dimensions.Trigger}}</td>
<td>{{words .Dimensions.Detection}}</td>
<td{{if eq (print .Dimensions.Impact.State) "not_assessable"}} class="not-assessable"{{end}}>
{{if eq (print .Dimensions.Impact.State) "not_assessable"}}<span class="reason">couldn't be checked: {{plain $.Report .Dimensions.Impact.Reason}}</span>{{else}}{{wordsNamed $.Report .Dimensions.Impact.Value}}{{end}}
</td>
<td{{if eq (print .Outcome.State) "not_assessable"}} class="not-assessable"{{end}}>
{{if eq (print .Outcome.State) "not_assessable"}}<span class="reason">couldn't be checked: {{plain $.Report .Outcome.Reason}}</span>{{else}}{{wordsNamed $.Report .Outcome.Value}}{{end}}{{with acceptedText $.FailureModes .ID}}<br><strong>{{.}}</strong>{{end}}
</td>
</tr>{{end}}</table>
{{with connectionProblems .FailureModes}}<h3>Connections with a problem</h3>
<table><tr><th>Connection</th><th>What is wrong</th><th>What to do</th><th>Pages that were read</th></tr>
{{range .}}<tr><td>{{named $.Report .Title}}</td><td>{{named $.Report .Dimensions.Gap}}{{with acceptedText $.FailureModes .ID}}<br><strong>{{.}}</strong>{{end}}</td><td>{{named $.Report .Dimensions.Recommendation}}</td><td class="reason">{{range .Evidence}}{{if .URL}}“{{.Quote}}” <a href="{{.URL}}">{{.URL}}</a> (read {{.Checked}})<br>{{end}}{{end}}</td></tr>{{end}}</table>{{end}}
{{with connectionSummary .FailureModes}}<h3>Connections between services</h3>
<ul>{{range .Evidence}}<li>{{named $.Report .Description}}</li>{{end}}</ul>{{end}}
{{else}}<p class="reason not-assessable">Not available: {{.FailureModes.UnavailableReason}}</p>{{end}}

{{if .Narratives}}<h2>Explanations <span class="reason">(written by AI)</span></h2>
<div class="disclaimer">{{.Narratives.Notice}}</div>
{{if eq .Narratives.Status "degraded"}}<p class="reason not-assessable">Explanations are incomplete: {{.Narratives.Reason}}. The findings above are unaffected.</p>{{end}}
{{if .Narratives.Annotations}}<table><tr><th>Finding</th><th>Explanation (written by AI)</th><th>Evidence it cites</th></tr>
{{range .Narratives.Annotations}}<tr><td>{{findingName $.Report .FindingID}}</td><td>{{named $.Report .Narrative}}</td><td class="reason">{{range .CitedEvidence}}{{named $.Report .}} {{end}}</td></tr>{{end}}</table>{{end}}
{{end}}{{if .Scenarios}}<h2>Saved failure scenarios</h2>
<p class="reason">Each scenario is re-run against this version; results are never carried over from an earlier one. "Traffic" is what the fault does to the traffic paths you described. "Connections only" says whether the services are still joined up. It does not look at ports, security groups, network ACLs or routes.</p>
<table><tr><th>Scenario</th><th>Traffic</th><th>Connections only</th><th>Broken by the fault</th><th>Works only through its fallback</th><th>Already blocked before the fault</th><th>Couldn't be checked</th><th>Cut off</th></tr>
{{range .Scenarios}}<tr><td>{{.Name}}</td><td{{if ne .Traffic.State "assessed"}} class="not-assessable"{{end}}>{{if eq .Traffic.State "assessed"}}{{wordsNamed $.Report .Traffic.Value}}{{else}}couldn't be checked: {{plain $.Report .Traffic.Reason}}{{end}}</td><td{{if ne .Verdict.State "assessed"}} class="not-assessable"{{end}}>{{if eq .Verdict.State "assessed"}}{{wordsNamed $.Report .Verdict.Value}}{{else}}couldn't be checked: {{plain $.Report .Verdict.Reason}}{{end}}</td><td>{{namesOf $.Report .FailedJourneys}}</td><td>{{namesOf $.Report .DegradedJourneys}}</td><td>{{namesOf $.Report .AlreadyBlockedJourneys}}</td><td>{{namesOf $.Report .UncheckedJourneys}}</td><td>{{range .SeveredPaths}}{{named $.Report .}} {{end}}</td></tr>{{end}}</table>
{{end}}<h2>Traffic and capacity</h2>
{{if .Traffic.Available}}
<table><tr><th>Traffic path</th><th>Answer</th><th>Stopped at</th><th>Why</th></tr>
{{range .Traffic.Flows}}<tr><td>{{journeyName $.Report .JourneyID}}</td><td>{{if .NotAssessable}}couldn't be checked{{else if .Flows}}works{{else}}does not get through{{end}}</td><td>{{named $.Report .BlockedAt}}</td><td class="reason">{{plain $.Report .BlockedReason}}</td></tr>{{end}}
</table>
{{else}}<p class="reason not-assessable">Not available: {{plain $.Report .Traffic.UnavailableReason}}</p>{{end}}

<h2>Cost</h2>
<div class="disclaimer">{{.Cost.Disclaimer}}</div>
{{if .Cost.Available}}
<p>Priced total: {{money .Cost.Report.Currency .Cost.Report.PricedTotal}} (snapshot <code>{{.Cost.Report.SnapshotID}}</code>){{with .Cost.Report.UnpricedCount}}. {{plain $.Report (print . " part(s)")}} of the design {{if eq . 1}}has{{else}}have{{end}} no price and {{if eq . 1}}is{{else}}are{{end}} not in this total{{end}}</p>
<table><tr><th>Part of the design</th><th>Price</th><th>Monthly amount</th><th>Why</th></tr>
{{range .Cost.Report.Components}}<tr>
<td>{{named $.Report .NodeID}}</td>
<td{{if eq (print .Decision) "cost_unknown"}} class="not-assessable"{{end}}>{{words .Decision}}</td>
<td>{{if eq (print .Decision) "priced"}}{{money .Currency .MonthlyAmount}}{{end}}</td>
<td class="reason">{{plain $.Report .Reason}}{{with .SourceURL}} <a href="{{.}}">{{.}}</a>{{end}}</td>
</tr>{{end}}</table>
{{if .Cost.UsageBasedCharges}}<h3>Usage-based charges</h3>
<table><tr><th>Traffic path</th><th>For</th><th>Price</th><th>Monthly amount</th><th>Why</th></tr>
{{range .Cost.UsageBasedCharges}}<tr>
<td>{{journeyName $.Report .JourneyID}}</td><td>{{words .Kind}}</td>
<td{{if eq (print .Decision) "cost_unknown"}} class="not-assessable"{{end}}>{{words .Decision}}</td>
<td>{{if eq (print .Decision) "priced"}}{{money .Currency .MonthlyAmount}}{{end}}</td>
<td class="reason">{{plain $.Report .Reason}}</td>
</tr>{{end}}</table>{{end}}
{{else}}<p class="reason not-assessable">Not available: {{.Cost.UnavailableReason}}</p>{{end}}

{{if .LocalRun}}<h2>Local run</h2>
<div class="disclaimer" data-local-run-disclaimer="true">{{.LocalRun.Disclaimer}}</div>
<p class="reason">Result type: {{.LocalRun.Tier}}. {{.LocalRun.AsOf}}</p>
{{if not .LocalRun.Available}}<p class="reason not-assessable">Not available: {{.LocalRun.UnavailableReason}}</p>{{else}}
{{if .LocalRun.Build}}<h3>Build</h3>
<p>Status: {{.LocalRun.Build.Status}} ({{.LocalRun.Build.BoxesReady}} box(es) ready, {{.LocalRun.Build.BoxesFailed}} failed). Record <code>{{.LocalRun.Build.RecordID}}</code>.</p>
<table><tr><th>Step</th><th>Status</th><th>Took (measured on your machine)</th></tr>
{{range .LocalRun.Build.Steps}}<tr><td>{{.Label}}</td><td>{{.Status}}</td><td>{{if .DurationMs}}{{.DurationMs}} ms{{end}}</td></tr>{{end}}</table>
{{range .LocalRun.Build.Failures}}<div class="disclaimer"><strong>{{.Code}}</strong>{{if .Address}} — <code>{{.Address}}</code>{{end}}
{{if .Explanation}}<p>{{.Explanation}}</p>{{end}}{{if .Fix}}<p>What to do: {{.Fix}}</p>{{end}}
{{if .AIExplanation}}<p><em>{{.AILabel}}</em> {{.AIExplanation}}</p>{{end}}
<p class="reason">Raw error: {{.Raw}}</p></div>{{end}}
{{range .LocalRun.Build.Notices}}<p class="reason">{{.}}</p>{{end}}
{{end}}
<h3>Journeys, live and predicted</h3>
{{if .LocalRun.Journeys}}{{range .LocalRun.Journeys}}<p><strong>{{if .Name}}{{.Name}}{{else}}{{.JourneyID}}{{end}}</strong> (record <code>{{.RecordID}}</code>){{if .Mismatches}} — <span class="not-assessable">{{.Mismatches}} disagreement(s) between the design and the running app</span>{{end}}</p>
<table><tr><th>Hop</th><th>Design says</th><th>Running app (measured on your machine)</th><th>Result</th></tr>
{{range .Hops}}<tr><td>{{named $.Report .From}} → {{named $.Report .To}}</td><td>{{.StaticAnswer}}</td><td>{{.LiveStatus}}{{if .LiveMeasuredMs}} · {{.LiveMeasuredMs}} ms{{end}}<br><span class="reason">{{named $.Report .LiveReason}}</span></td><td{{if eq .Verdict "mismatch"}} class="not-assessable"{{end}}>{{.Verdict}}</td></tr>{{end}}</table>{{end}}
{{else}}<p class="reason">No journey was run on the local environment.</p>{{end}}
<h3>Code risks suspected by AI</h3>
<p class="reason">Each is a hypothesis reasoned from your code, never a finding. Untested ones are listed too: only a local test can confirm or reject one.</p>
{{if .LocalRun.Hypotheses}}<table><tr><th>Suspected</th><th>Where</th><th>Status</th><th>Evidence</th></tr>
{{range .LocalRun.Hypotheses}}<tr><td><code>{{.ID}}</code><br>{{named $.Report .Title}}<br><span class="reason">{{.Pattern}} · {{named $.Report .NodeID}}</span></td>
<td>{{range .Citations}}{{.Path}}:{{.StartLine}}-{{.EndLine}} {{end}}</td>
<td>{{if eq .Status "not_yet_confirmed"}}AI suspected — not yet confirmed{{if .Evidence}} (a local test was inconclusive){{else}} (untested){{end}}{{else if eq .Status "confirmed"}}Confirmed by a local test{{else}}Tested locally — not confirmed{{end}}<br><span class="reason">test: {{.CheckKind}}</span></td>
<td class="reason">{{if .Evidence}}{{.Evidence}} (record <code>{{.EvidenceRecordID}}</code>){{else}}No local test has decided this.{{end}}</td></tr>{{end}}</table>
{{else}}<p class="reason">Code analysis found no suspected risks, or was not run.</p>{{end}}
<h3>Fault injection</h3>
{{if .LocalRun.Faults}}<table><tr><th>Record</th><th>App</th><th>Injected</th><th>Outcome</th><th>Evidence</th></tr>
{{range .LocalRun.Faults}}<tr><td><code>{{.RecordID}}</code></td><td>{{named $.Report .NodeID}}</td><td>{{.Injected}}</td><td>{{.Outcome}}</td><td class="reason">{{.Evidence}}</td></tr>{{end}}</table>
{{else}}<p class="reason">No fault was injected.</p>{{end}}
<h3>Load tests</h3>
{{if .LocalRun.LoadTests}}<table><tr><th>Record</th><th>Shape</th><th>What it saw (measured on your machine — not an AWS performance figure)</th><th>Generator check</th><th>Verdict</th></tr>
{{range .LocalRun.LoadTests}}<tr><td><code>{{.RecordID}}</code><br>{{named $.Report .NodeID}}</td><td>{{.Shape}} to {{.Concurrency}} users over {{.Seconds}} s ({{.Status}})</td>
<td>{{.Requests}} requests, {{.PeakConns}} connections at most, peak {{.PeakUsers}} users{{if .ClaimTiming}}, median {{.MedianMs}} ms{{end}}</td>
<td>{{if .ClaimTiming}}timing may be read as what this app did on this machine{{else}}<span class="not-assessable">no claim about timing:</span> {{range .NoClaimWhy}}{{.}} {{end}}{{end}}</td>
<td class="reason">{{if .Verdict}}{{.Verdict}}: {{.Evidence}}{{else}}no hypothesis judged{{end}}</td></tr>{{end}}</table>
{{else}}<p class="reason">No load test was run.</p>{{end}}
<h3>What could not be tested locally</h3>
{{range .LocalRun.NotTested}}<p><strong>{{.What}}</strong>: <span class="reason">{{.Reason}}</span></p>{{end}}
<h3>Privacy record</h3>
<p>Code analysis was {{if .LocalRun.Privacy.CodeAnalysisEnabled}}enabled{{else}}not enabled{{end}} for this project.{{if .LocalRun.Privacy.Destination}} Destination: {{.LocalRun.Privacy.Provider}}, {{.LocalRun.Privacy.Destination}}.{{end}} {{.LocalRun.Privacy.Pointer}}</p>
{{range .LocalRun.Privacy.SentRuns}}<p class="reason"><code>{{.RunID}}</code>: {{.Snippets}} snippet(s){{if .Refused}}, refused ({{.Refused}}){{end}}{{range .Locations}} {{.}}{{end}}</p>{{end}}
{{end}}{{end}}

<h2>Change since previous version</h2>
{{if .Delta}}<table><tr><th>What was checked</th><th>Change</th><th>Before</th><th>Now</th><th>Why</th></tr>
{{range .Delta}}<tr><td>{{findingName $.Report .FindingID}}</td><td>{{words .Kind}}</td><td>{{words .OldStatus}}</td><td>{{words .NewStatus}}</td><td class="reason">{{plain $.Report .Reason}}</td></tr>{{end}}
</table>{{else}}<p>No previous version to compare against, or nothing changed.</p>{{end}}

<h2>Assumptions and provenance appendix</h2>
<p>What this report takes from you (stated) or takes for granted (assumed), and where from. Everything else was worked out from the design.</p>
{{if .Assumptions}}<table><tr><th>Kind</th><th>Source</th><th>Reason</th></tr>
{{range .Assumptions}}<tr><td>{{.Kind}}</td><td>{{.Source}}</td><td class="reason">{{named $.Report .Reason}}</td></tr>{{end}}
</table>{{else}}<p><em>Nothing: every value in this report was worked out from the design.</em></p>{{end}}
{{if .FailureModes.Findings}}<h3>Ids</h3>
<p>The names of the checks above in the data behind this report. There, "couldn't be checked" is <code>not_assessable</code>.</p>
<table><tr><th>What was checked</th><th>Id</th></tr>
{{range .FailureModes.Findings}}<tr><td>{{findingName $.Report .ID}}</td><td><code>{{.ID}}</code></td></tr>{{end}}</table>{{else}}<p>In the data behind this report, "couldn't be checked" is <code>not_assessable</code>.</p>{{end}}
{{with namedParts .Report}}<p>The names of the parts of the design, and their ids in that data.</p>
<table><tr><th>Part of the design</th><th>Id</th></tr>
{{range .}}<tr><td>{{.Name}}</td><td><code>{{.ID}}</code></td></tr>{{end}}</table>
{{end}}<p>Session <code>{{.SessionID}}</code></p>

</body>
</html>
`

var reportHTMLTmpl = template.Must(template.New("report").Funcs(template.FuncMap{"words": inWords, "standard": standardName, "plain": Report.plain, "money": money, "named": Report.named, "wordsNamed": Report.words, "namedParts": Report.namedParts,
	"findingName": Report.findingName, "journeyName": Report.journeyName, "namesOf": Report.namesOf, "acceptedText": acceptedText, "connectionProblems": connectionProblems, "connectionSummary": connectionSummary}).Parse(reportHTMLTemplate))

// RenderReportHTML renders r to a single, self-contained HTML page — pure, no I/O,
// deterministic for the same Report value (see this file's own doc comment for why
// map ranges don't break that guarantee). Everything a design says comes out as text:
// html/template escapes every field, and drawingHTML the drawing, which is markup itself.
func RenderReportHTML(r Report) (string, error) {
	if r.Project == nil {
		r.Project = &ReportProject{Name: "Session " + r.SessionID}
	}
	data := struct {
		Report
		Graph template.HTML
	}{Report: r, Graph: drawingHTML(r.Graph)}
	var buf bytes.Buffer
	if err := reportHTMLTmpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// acceptedText says who accepted a finding, why and when, or "".
func acceptedText(s ReportFailureModesSection, findingID string) string {
	for _, a := range s.AcceptedRisks {
		if a.FindingID != findingID {
			continue
		}
		day := func(at string) string { return strings.SplitN(at, "T", 2)[0] }
		until := ""
		if a.ExpiresAt != nil {
			until = ", until " + day(*a.ExpiresAt)
		}
		return fmt.Sprintf("Accepted by %s on %s%s: %s It is still a warning.", a.AcceptedBy, day(a.AcceptedAt), until, sentence(a.Reason))
	}
	return ""
}

func connectionProblems(s ReportFailureModesSection) []Finding {
	var out []Finding
	for _, f := range s.Findings {
		if strings.HasPrefix(f.ID, ConnectionFindingPrefix) {
			out = append(out, f)
		}
	}
	return out
}

func connectionSummary(s ReportFailureModesSection) *Finding {
	for i := range s.Findings {
		if s.Findings[i].ID == ConnectionSummaryFindingID {
			return &s.Findings[i]
		}
	}
	return nil
}
