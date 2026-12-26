import { useState, useEffect } from "react";
import { listFullVersions, type AssessResponse } from "./api";
import type { RiskAcceptance } from "../api";
import { Answer } from "../AnswerMark";
import { Details } from "../Details";
import { changeWords, findingName, statusWords } from "../findingWords";
import { plainDate } from "../simulationLabels";
import { buildTimeline } from "./timeline";
import { GraphView } from "./GraphView";
import { NarrativesPanel } from "./NarrativesPanel";

// AnalyzeView (PC-104) is the former standalone viewer (PC-90/91/92) as a workspace mode:
// per-finding status across every stored version of THIS session, coloured by the
// server's own assurance-delta classification, plus the server-rendered graph and diff
// for one version. It authors nothing and computes nothing — no write/edit action
// anywhere, no average, no trend line, no composite score (CLAUDE.md §10). It follows
// the workspace's session, so switching modes never loses which design is being looked at;
// `latestVersion` changing (a new assessment ran in another mode) reloads it.

function StatusCell({ status, deltaKind, accepted, nameOf }: { status: string | null; deltaKind?: string; accepted?: RiskAcceptance; nameOf: (id: string) => string }) {
  if (status === null) return <td><span className="visually-hidden">Not in this version</span><span aria-hidden>—</span></td>;
  const change = deltaKind ? changeWords(deltaKind) : undefined;
  return (
    <td>
      <Answer words={statusWords(status, nameOf)} accepted={!!accepted} />
      {change && <div className="timeline-change" data-tone={change.tone}>{change.text}</div>}
      {accepted && (
        <div className="timeline-note" data-testid="accepted-risk">
          Still a warning. Accepted by {accepted.accepted_by} on {plainDate(accepted.accepted_at)}: {accepted.reason}
        </div>
      )}
    </td>
  );
}

export function AnalyzeView({ sessionID, latestVersion, nameOf }: { sessionID: string; latestVersion: number | null; nameOf: (id: string) => string }) {
  const [versions, setVersions] = useState<AssessResponse[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [selectedVersion, setSelectedVersion] = useState<number | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (latestVersion === null) {
      setVersions(null);
      return;
    }
    let cancelled = false;
    setBusy(true);
    setError(null);
    listFullVersions(sessionID)
      .then((v) => {
        if (cancelled) return;
        setVersions(v);
        // Default to the newest version — "for a given version", never every one at once.
        setSelectedVersion(v.length > 0 ? v[v.length - 1].version_number : null);
      })
      .catch((err) => !cancelled && setError(err instanceof Error ? err.message : String(err)))
      .finally(() => !cancelled && setBusy(false));
    return () => {
      cancelled = true;
    };
  }, [sessionID, latestVersion]);

  if (latestVersion === null) {
    return (
      <div className="mode-empty" style={{ padding: 16, fontSize: 13, color: "var(--muted)" }} data-testid="analyze-empty">
        Nothing to analyze yet. Test the design first, then come back.
      </div>
    );
  }

  const rows = versions ? buildTimeline(versions) : null;
  const current = versions?.find((x) => x.version_number === selectedVersion) ?? null;
  // The newest version says it best; a finding that is gone still has the name it had.
  const found = [...versions ?? []].reverse().flatMap((v) => v.findings);
  const nameOfFinding = (id: string) => findingName(id, found, nameOf);

  return (
    <div className="evidence-view" style={{ padding: 24, fontSize: 13, maxWidth: 1100, margin: "0 auto", boxSizing: "border-box" }}>
      <h1 style={{ fontSize: 18, margin: "0 0 4px" }}>What Preflight checked, version by version</h1>
      <p style={{ fontSize: 12, color: "var(--muted)", margin: "0 0 16px" }}>
        One row for each check, one column for each version of the design you tested. The small word says how it changed since
        the version before. Nothing is added up into one number. Report gives the reasons.
        {busy && " Loading…"}
      </p>
      {error && <div className="mode-error" role="alert" style={{ padding: 10, background: "var(--danger-soft)", color: "var(--danger-ink)", fontSize: 12, marginBottom: 12 }}>
        <strong>Couldn't check just now.</strong> {error}</div>}

      {rows && versions && versions.length > 0 && (
        <div style={{ overflowX: "auto" }}>
          <table className="timeline" data-testid="timeline">
            <thead>
              <tr>
                <th scope="col">Check</th>
                {versions.map((v) => <th key={v.version_number} scope="col">Version {v.version_number}</th>)}
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => (
                <tr key={row.findingID} data-finding={row.findingID}>
                  <th scope="row">{nameOfFinding(row.findingID)}</th>
                  {row.cells.map((cell, i) => (
                    <StatusCell key={i} status={cell.status} deltaKind={cell.deltaKind} accepted={cell.accepted} nameOf={nameOf} />
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
          <Details value={versions.map((v) => ({ version: v.version_number, scorecard: v.scorecard.entries, changes: v.assurance_delta }))} />
        </div>
      )}

      {versions && versions.length > 0 && (
        <div style={{ marginTop: 32, borderTop: "1px solid var(--line)", paddingTop: 16 }}>
          <label style={{ display: "block", marginBottom: 12 }}>
            Version{" "}
            <select value={selectedVersion ?? ""} onChange={(e) => setSelectedVersion(Number(e.target.value))} style={{ fontSize: 12 }}>
              {versions.map((v) => (
                <option key={v.version_number} value={v.version_number}>
                  {v.version_number}
                </option>
              ))}
            </select>
          </label>
          {current && <GraphView version={current} nameOf={nameOf} nameOfFinding={nameOfFinding} />}
          {current && <NarrativesPanel sessionID={sessionID} version={current.version_number} nameOf={nameOf} nameOfFinding={nameOfFinding} />}
        </div>
      )}
    </div>
  );
}
