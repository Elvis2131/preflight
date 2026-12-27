import { useEffect, useState } from "react";
import { hypothesisStatusText, locations, untestedCount } from "./reportLocalRun";
import { Answer } from "./AnswerMark";
import { Details } from "./Details";
import { journeyWords, serverText } from "./designTest";
import { changeWords, earlierFindings, findingName, narrativeWords, nothingToSay, statusWords, whyNotMet, type NamedFinding } from "./findingWords";
import { PageLink } from "./PageLink";
import { connectionLabel, plainDate, trafficLabel } from "./simulationLabels";
import { pageWords } from "./sourcePages";
import { COMPLIANCE_FRAMEWORK_OPTIONS } from "./workloadModel";
import { LLM_NOTICE, type WithNarratives } from "./analyze/narratives";
import {
  listVersions,
  getReport,
  getPricingSnapshot,
  reportExportURL,
  type Report,
  type PricingSnapshot,
  type VersionSummary,
} from "./api";

// ReportView is PC-123's own Report mode: thin UI over PC-120 (JSON) and PC-122
// (HTML/PDF). Every value below is displayed exactly as the server returned it —
// this component computes nothing (no verdict, no diff, no derived number). Version
// comparison shows each selected version's OWN already-server-computed delta side by
// side; it never subtracts or compares two reports against each other client-side
// (see readme note in App.tsx's own Report-mode wiring for the grep/test that proves
// this).

// The finding about all connections together. Its reason says that the evidence tells which ones, so the page shows it.
const CONNECTIONS = "finding.connections.summary";

// Where the server says a value came from, when a person accepted a warning.
const ACCEPTED = "accepted_risk:";

// What the report calls a component and a traffic path is an id; people see the names on the drawing.
interface Names { nameOf: (id: string) => string; journeyName: (id: string) => string }

// "No documented way: App to Mail" already gives the answer, so it is not said twice.
const withAnswer = (name: string, answer: string) => name.startsWith(`${answer}:`) ? name : `${name}: ${answer}`;

export function ReportSummary({ report, onRepriced, nameOf, journeyName, earlier }: { report: Report; onRepriced?: () => void; earlier: (version: number) => NamedFinding[] } & Names) {
  const [snapshot, setSnapshot] = useState<PricingSnapshot | null>(null);
  // null, "making", or what the server said when it could not make one.
  const [pdf, setPDF] = useState<string | null>(null);
  const exportPDF = async (url: string) => {
    setPDF("making");
    try {
      const answer = await fetch(url);
      if (!answer.ok) throw new Error(await answer.text());
      const link = document.createElement("a");
      link.href = URL.createObjectURL(await answer.blob());
      link.download = `preflight-report-v${report.version_number}.pdf`;
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 10_000);
      setPDF(null);
    } catch (e) {
      setPDF(e instanceof Error ? e.message : String(e));
    }
  };

  useEffect(() => {
    setSnapshot(null);
    const id = report.cost.report?.SnapshotID;
    if (!id) return;
    let cancelled = false;
    getPricingSnapshot(id)
      .then((s) => {
        if (!cancelled) setSnapshot(s);
      })
      .catch(() => {
        /* snapshot metadata is a nicety; the cost figures themselves already rendered */
      });
    return () => {
      cancelled = true;
    };
  }, [report.cost.report?.SnapshotID]);

  const said = (text: string | undefined) => serverText(text ?? "", nameOf);
  const finding = (id: string) => findingName(id, [...report.failure_modes.findings ?? [], ...earlier(report.version_number)], nameOf);
  const paths = (ids: string[] | undefined) => ids?.length ? ids.map(journeyName).join(", ") : "None";
  const costRows = report.cost.report?.Components.filter((c) => c.Decision === "priced" || c.Reason.includes("region")) ?? [];
  const free = report.cost.report?.Components.filter((c) => c.Decision === "no_charge") ?? [];
  const freePages = [...new Set(free.flatMap((c) => c.SourceURL ?? []))].sort();
  const targets = report.executive_summary;
  // A total of nothing is 0.00, which reads as free.
  const noTotal = !!report.cost.report?.UnpricedCount && !report.cost.report.Components.some((c) => c.Decision === "priced");
  const changed = report.delta.filter((d) => d.kind !== "unchanged" && !nothingToSay(d));
  return (
    <div>
      <div className="report-heading">
        <h3>Version {report.version_number}</h3>
        <a className="button-link" href={reportExportURL(report.session_id, report.version_number, "html")} target="_blank" rel="noreferrer">Export HTML<span className="visually-hidden"> (opens in a new tab)</span></a>
        <a className="button-link" href={reportExportURL(report.session_id, report.version_number, "pdf")} onClick={(event) => { event.preventDefault(); void exportPDF(event.currentTarget.href); }}>{pdf === "making" ? "Making the PDF…" : "Export PDF"}</a>
      </div>
      {pdf && pdf !== "making" && <div className="mode-error" role="alert"><strong>Couldn't make the PDF.</strong> Export HTML instead and print it from your browser.<Details value={{ server: pdf }} /></div>}

      {report.project?.description && <p className="report-project">{report.project.description}</p>}
      {report.project?.owner && <p className="report-project">Owner: {report.project.owner}</p>}

      <div className="report-card">
        <strong>What was checked</strong>
        {targets.nfr_evaluated_count + targets.nfr_not_evaluated_count > 0 && <div>
          Targets you set: {targets.nfr_evaluated_count} checked, {targets.nfr_not_evaluated_count} not checked
        </div>}
        {report.failure_modes.available ? (
          <>
            <ul data-testid="report-findings">{(report.failure_modes.findings ?? []).map((f) => <li key={f.id}>
              {withAnswer(finding(f.id), statusWords(f.outcome.state === "assessed" ? String(f.outcome.value) : f.outcome.state, nameOf).text)}{f.outcome.reason && `. ${said(f.outcome.reason)}`}
              {whyNotMet(f, nameOf) && <div className="report-note">{said(whyNotMet(f, nameOf))}</div>}
              {f.id === CONNECTIONS && f.outcome.state !== "assessed" && f.evidence?.map((e) => <div key={e.description} className="report-note">{said(e.description)}</div>)}
            </li>)}</ul>
            {report.failure_modes.accepted_risks?.map((r) => (
              <div key={r.finding_id} data-testid="report-accepted-risk">
                {finding(r.finding_id)} is still a warning. Accepted by {r.accepted_by} on {plainDate(r.accepted_at)}: {r.reason}
              </div>
            ))}
          </>
        ) : (
          <div className="report-unknown">
            Not available: {said(report.failure_modes.unavailable_reason)}
          </div>
        )}
        {/* The same for every design, so it is folded away. */}
        <details className="report-standards">
          <summary>How much of each standard can be checked from a drawing</summary>
          <table>
            <thead>
              <tr>
                <th>Standard</th>
                <th>Rules that can be checked</th>
                <th>Only in part</th>
                <th>Can't be checked</th>
              </tr>
            </thead>
            <tbody>
              {Object.entries(targets.compliance_catalog_counts).map(([fw, c]) => (
                <tr key={fw}>
                  <td>{COMPLIANCE_FRAMEWORK_OPTIONS.find((p) => p.id === fw)?.label ?? fw}</td>
                  <td>{c.Assessable}</td>
                  <td>{c.Partial}</td>
                  <td className={c.NotAssessable ? "report-unknown" : undefined}>{c.NotAssessable}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </details>
      </div>

      <div className="report-card">
        <strong>Traffic and capacity</strong>
        {report.traffic.available ? (
          <table>
            <thead>
              <tr>
                <th>Traffic path</th>
                <th>Answer</th>
                <th>Stopped at</th>
              </tr>
            </thead>
            <tbody>
              {(report.traffic.flows ?? []).map((f) => (
                <tr key={f.JourneyID}>
                  <td>{journeyName(f.JourneyID)}</td>
                  <td><Answer words={journeyWords(f)} /></td>
                  <td>{f.BlockedAt ? nameOf(f.BlockedAt) : ""}</td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : (
          <div className="report-unknown">
            Not available: {said(report.traffic.unavailable_reason)}
          </div>
        )}
      </div>

      {report.local_run && (
        <div className="report-card" data-testid="report-local-run">
          <strong>Local run</strong>
          <div data-testid="report-local-run-disclaimer" className="report-limit">{report.local_run.disclaimer}</div>
          <div className="report-note">Result type: {report.local_run.tier}. {report.local_run.as_of}</div>
          {report.local_run.build && (
            <div data-testid="report-local-build">
              <strong>Build</strong>: {report.local_run.build.status} ({report.local_run.build.boxes_ready} ready, {report.local_run.build.boxes_failed} failed)
              {report.local_run.build.failures.map((f, i) => (
                <div key={i}>
                  <strong>{f.code}</strong>{f.address ? ` · ${f.address}` : ""} {f.explanation}
                  {f.ai_explanation && <div><em>{f.ai_label}</em> {f.ai_explanation}</div>}
                  <div className="report-note">Raw error: {f.raw}</div>
                </div>
              ))}
            </div>
          )}
          {report.local_run.journeys.map((j) => (
            <div key={j.record_id} data-testid="report-local-journey">
              <strong>Traffic path {j.name || journeyName(j.journey_id)}</strong>{j.mismatches > 0 ? ` · ${j.mismatches} disagreement(s)` : ""}
              {j.hops.map((hop, i) => <div key={i} data-verdict={hop.verdict}>{nameOf(hop.from)} → {nameOf(hop.to)}: design {hop.static_answer}; running app {hop.live_status}{hop.live_measured_ms !== undefined ? ` (${hop.live_measured_ms} ms, measured on your machine)` : ""} — {hop.verdict}{hop.live_reason && <div className="report-note">{hop.live_reason}</div>}</div>)}
            </div>
          ))}
          <div data-testid="report-local-hypotheses">
            <strong>Code risks suspected by AI</strong> ({report.local_run.hypotheses.length}, {untestedCount(report.local_run)} untested)
            {report.local_run.hypotheses.map((h) => (
              <div key={h.id} data-testid="report-local-hypothesis" data-status={h.status}>
                <strong>{h.title}</strong> · {locations(h)} · {hypothesisStatusText(h)}
                {h.evidence && <div className="report-note">{h.evidence}</div>}
              </div>
            ))}
          </div>
          {report.local_run.faults.map((f) => <div key={f.record_id} data-testid="report-local-fault"><strong>Fault</strong>: {f.injected} → {f.outcome}. {f.evidence}</div>)}
          {report.local_run.load_tests.map((l) => (
            <div key={l.record_id} data-testid="report-local-load">
              <strong>Load test</strong>: {l.shape} to {l.concurrency} users over {l.seconds} s — {l.requests} requests, at most {l.peak_connections} connections (measured on your machine — not an AWS performance figure). {l.claim_timing ? "Timing may be read as what this app did on this machine." : `No claim about timing: ${l.no_claim_reasons.join(" ")}`}
              {l.verdict && <div className="report-note">{l.verdict}: {l.evidence}</div>}
            </div>
          ))}
          <div data-testid="report-local-not-tested">
            <strong>Could not be tested locally</strong>
            {report.local_run.not_tested_locally.map((n, i) => <div key={i}>{n.what}: <span className="report-note">{n.reason}</span></div>)}
          </div>
          <div data-testid="report-local-privacy">
            <strong>Privacy</strong>: code analysis was {report.local_run.privacy.code_analysis_enabled ? "enabled" : "not enabled"}. {report.local_run.privacy.pointer}
          </div>
          <Details value={report.local_run} />
        </div>
      )}

      {(report as WithNarratives<typeof report>).narratives && (
        <div className="report-card report-ai" data-testid="report-narratives">
          <strong>Explanations (written by AI)</strong>
          <p>{(report as WithNarratives<typeof report>).narratives!.notice || LLM_NOTICE}</p>
          {(report as WithNarratives<typeof report>).narratives!.status === "degraded" && (
            <p className="report-unknown">
              Explanations are incomplete: {(report as WithNarratives<typeof report>).narratives!.reason}. The answers above do not depend on them.
            </p>
          )}
          <ul className="lab-list">
            {(report as WithNarratives<typeof report>).narratives!.annotations.map((a) => (
              <li key={a.finding_id}>
                <strong>{finding(a.finding_id)}</strong>
                <div>{narrativeWords(a.narrative, nameOf, finding)}</div>
              </li>
            ))}
          </ul>
        </div>
      )}

      {(report.scenarios ?? []).length > 0 && (
        <div className="report-card" data-testid="report-scenarios">
          <strong>Saved failure scenarios</strong>
          <p className="report-note">
            Each one was run again for this version. "Connections only" says which services are still joined up, and nothing
            about whether traffic gets through.
          </p>
          <table>
            <thead>
              <tr>
                <th>Scenario</th>
                <th>Traffic</th>
                <th>Connections only</th>
                <th>Broken by the fault</th>
                <th>Works only through its fallback</th>
                <th>Already blocked before the fault</th>
                <th>Couldn't check</th>
              </tr>
            </thead>
            <tbody>
              {(report.scenarios ?? []).map((sc) => (
                <tr key={sc.name}>
                  <td>{sc.name}</td>
                  <td className={sc.traffic?.state === "assessed" ? undefined : "report-unknown"}>
                    {trafficLabel(sc.traffic).text} {said(trafficLabel(sc.traffic).reason)}
                  </td>
                  <td className={sc.verdict.state === "assessed" ? undefined : "report-unknown"}>
                    {connectionLabel(sc.verdict).text} {said(connectionLabel(sc.verdict).reason)}
                  </td>
                  <td>{paths(sc.failed_journeys)}</td>
                  <td>{paths(sc.degraded_journeys)}</td>
                  <td>{paths(sc.already_blocked_journeys)}</td>
                  <td>{paths(sc.unchecked_journeys)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <div className="report-card">
        <strong>Cost</strong>
        <p className="report-limit">
          {report.cost.disclaimer}
        </p>
        {report.cost.available && report.cost.report ? (
          <>
            <div>
              {noTotal ? <span className="report-unknown">There is no total: no part that costs something has a price here.</span> : <>
                Priced total: {report.cost.report.Currency} {report.cost.report.PricedTotal.toFixed(2)} a month
                {snapshot && <>, with AWS prices of {plainDate(snapshot.fetched_at)}</>}
                {report.cost.report.UnpricedCount > 0 && (
                  <span className="report-unknown">. {report.cost.report.UnpricedCount === 1 ? "1 part of the design has" : `${report.cost.report.UnpricedCount} parts of the design have`} no price and {report.cost.report.UnpricedCount === 1 ? "is" : "are"} not in this total</span>
                )}
              </>}
            </div>
            {free.length > 0 && (
              <div data-testid="cost-free">
                {free.length === 1 ? "1 part has" : `${free.length} parts have`} no charge of {free.length === 1 ? "its" : "their"} own.
                <div className="button-row">{freePages.map((url, i) => <PageLink key={url} href={url}>{pageWords(url)}{freePages.length > 1 && ` ${i + 1}`}</PageLink>)}</div>
              </div>
            )}
            {costRows.length > 0 && <table data-testid="cost-components">
              <thead>
                <tr>
                  <th>Part of the design</th>
                  <th>Monthly</th>
                  <th>Region</th>
                  <th>Note</th>
                </tr>
              </thead>
              <tbody>
                {costRows.map((c) => (
                  <tr key={c.NodeID}>
                    <td>{nameOf(c.NodeID)}</td>
                    <td className={c.Decision === "priced" ? undefined : "report-unknown"}>
                      {c.Decision === "priced" ? `${c.Currency} ${c.MonthlyAmount.toFixed(2)}` : "No price"}
                    </td>
                    <td>{c.Region ? `${c.Region} (${c.RegionSource === "component" ? "set on the service" : "the project's region"})` : ""}</td>
                    <td className={c.Decision === "priced" ? undefined : "report-unknown"}>{c.Decision === "priced" ? "" : said(c.Reason)}</td>
                  </tr>
                ))}
              </tbody>
            </table>}
            {onRepriced && (
              <button onClick={onRepriced}>
                Use the latest prices (makes a new version)
              </button>
            )}
            <Details value={{ price_snapshot: report.cost.report.SnapshotID }} />
          </>
        ) : (
          <div className="report-unknown">Not available: {said(report.cost.unavailable_reason)}</div>
        )}
      </div>

      {(report.version_number > 1 || changed.length > 0) && <div className="report-card">
        <strong>Changes since the version before</strong>
        {changed.length > 0 ? (
          <table>
            <thead>
              <tr>
                <th>Check</th>
                <th>Change</th>
              </tr>
            </thead>
            <tbody>
              {changed.map((d) => (
                <tr key={d.finding_id}>
                  <td>{finding(d.finding_id)}</td>
                  <td>{changeWords(d.kind).text}</td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : (
          <div className="report-note">Every check has the same answer as before.</div>
        )}
      </div>}

      <div className="report-card">
        <strong>What this report takes for granted</strong>
        {report.assumptions.length > 0 ? (
          <ul>
            {report.assumptions.map((a, i) => (
              <li key={i}>
                <strong>{a.source.startsWith(ACCEPTED) ? "Accepted warning" : a.kind === "stated" ? "You said" : "Assumed"}</strong>: {a.source.startsWith(ACCEPTED) ? finding(a.source.slice(ACCEPTED.length)) : a.reason ? said(a.reason) : "The server gave no reason. See Details."}
              </li>
            ))}
          </ul>
        ) : (
          <div className="report-note">
            Nothing. No answer here rests on an assumed value.
          </div>
        )}
      </div>

      <Details value={{ session: report.session_id, findings: report.failure_modes, changes: report.delta, assumptions: report.assumptions, scenarios: report.scenarios }} />
    </div>
  );
}

export function ReportView({
  sessionID,
  saved,
  onReprice,
  ...drawing
}: {
  sessionID: string;
  // Whether the server has the project as it is now. A report has the project's own words, so it is read again once they
  // are there: somebody can be here before what they typed was saved.
  saved: boolean;
  // onReprice re-runs assessCanvas against the CURRENT canvas/workload state (App.tsx
  // owns that state, not this component — Report mode only ever displays already-
  // computed results) and returns the new version number it created.
  onReprice: () => Promise<number>;
} & Names) {
  const [stored, setStored] = useState<VersionSummary[] | null>(null);
  const versions = stored?.map((v) => v.version_number).sort((a, b) => b - a);
  const names = { ...drawing, earlier: (version: number) => earlierFindings(stored ?? [], version) };
  const [selectedA, setSelectedA] = useState<number | null>(null);
  const [selectedB, setSelectedB] = useState<number | null>(null);
  const [compareMode, setCompareMode] = useState(false);
  const [reportA, setReportA] = useState<Report | null>(null);
  const [reportB, setReportB] = useState<Report | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [attempt, setAttempt] = useState(0);

  // The newest version is shown at once, and any other as soon as it is chosen.
  useEffect(() => {
    let gone = false;
    setError(null);
    listVersions(sessionID)
      .then((list) => {
        if (gone) return;
        setStored(list);
        setSelectedA((now) => now ?? (list.length ? Math.max(...list.map((v) => v.version_number)) : null));
      })
      .catch((err) => !gone && setError(err instanceof Error ? err.message : String(err)));
    return () => { gone = true; };
  }, [sessionID, attempt]);

  const other = compareMode ? selectedB : null;
  useEffect(() => {
    if (selectedA === null) return;
    let gone = false;
    setError(null);
    setBusy(true);
    Promise.all([getReport(sessionID, selectedA), other === null ? null : getReport(sessionID, other)])
      .then(([first, second]) => {
        if (gone) return;
        setReportA(first);
        setReportB(second);
      })
      .catch((err) => {
        if (gone) return;
        setReportA(null);
        setReportB(null);
        setError(err instanceof Error ? err.message : String(err));
      })
      .finally(() => !gone && setBusy(false));
    return () => { gone = true; };
  }, [sessionID, selectedA, other, attempt, saved]);

  const reprice = async () => {
    setBusy(true);
    setError(null);
    try {
      setSelectedA(await onReprice());
      setAttempt((n) => n + 1);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="report-view">
      <h2>Report</h2>
      <div className="report-choice">
        {(versions ?? []).length > 0 && <label>
          Version{" "}
          <select value={selectedA ?? ""} onChange={(e) => setSelectedA(Number(e.target.value))}>
            {(versions ?? []).map((v) => (
              <option key={v} value={v}>
                {v}
              </option>
            ))}
          </select>
        </label>}
        {(versions ?? []).length > 1 && <label>
          <input type="checkbox" checked={compareMode} onChange={(e) => setCompareMode(e.target.checked)} /> Compare with another version
        </label>}
        {compareMode && (
          <select aria-label="The other version" value={selectedB ?? ""} onChange={(e) => setSelectedB(e.target.value ? Number(e.target.value) : null)}>
            <option value="">Choose a version…</option>
            {(versions ?? [])
              .filter((v) => v !== selectedA)
              .map((v) => (
                <option key={v} value={v}>
                  {v}
                </option>
              ))}
          </select>
        )}
        <span role="status">{busy ? "Loading…" : ""}</span>
      </div>

      {error && <div className="mode-error" role="alert"><strong>Couldn't get the report just now.</strong> {error} <button onClick={() => setAttempt((n) => n + 1)}>Retry</button></div>}

      {stored?.length === 0 && !error && !reportA && <p className="page-wait" data-testid="no-report">There is no report yet. Test the design first, then come back.</p>}

      {reportA && !reportB && <ReportSummary report={reportA} onRepriced={reprice} {...names} />}

      {reportA && reportB && (
        <div className="report-pair">
          <ReportSummary report={reportA} {...names} />
          <ReportSummary report={reportB} {...names} />
        </div>
      )}
    </div>
  );
}
