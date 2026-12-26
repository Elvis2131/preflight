import { useState } from "react";
import type { LiveJourney } from "./api";
import { HOP_STATUS_LABEL, METHODS, requestHint, staticLabel, timing, toRequest, VERDICT_LABEL } from "./journeyLive";
import type { LiveRequest } from "./api";
import { DESIGN_CHANGED } from "./simulationLabels";

// LiveJourneysSection (PC-172): pick declared journeys, send a real request through each on the
// running local environment, and read the result next to what the design says. A hop the local
// environment cannot exercise is shown as such, never as passed or failed. Nothing here decides.
export function LiveJourneysSection({ journeys, ready, nameOf, busy, report, stale, error, onRun, onJumpToNode }: {
  journeys: { id: string; name: string }[];
  ready: boolean; // an environment is there, and no build is running
  nameOf: (id: string) => string;
  busy: boolean;
  report: LiveJourney[] | null;
  // The report was made for an earlier version of the design.
  stale?: boolean;
  error: string | null;
  onRun: (ids: string[], request: LiveRequest) => void;
  onJumpToNode: (id: string) => void;
}) {
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [form, setForm] = useState({ method: "GET", path: "/health", port: "8080", body: "" });
  const hint = requestHint(form);
  const toggle = (id: string) => setPicked((p) => { const n = new Set(p); if (n.has(id)) n.delete(id); else n.add(id); return n; });
  const allPicked = journeys.length > 0 && picked.size === journeys.length;

  return (
    <section className="live-journeys" data-testid="live-journeys" aria-labelledby="live-journeys-heading">
      <h3 id="live-journeys-heading" style={{ fontSize: 13, margin: "0 0 4px" }}>Traffic paths on your machine</h3>
      {journeys.length === 0 ? (
        <p data-testid="live-journeys-none" style={{ fontSize: 12 }}>No traffic path is described. Add one in Traffic and limits to send a real request along it.</p>
      ) : (
        <>
          <p style={{ fontSize: 12, margin: "0 0 6px", color: "var(--muted)" }}>Sends one real request to your app and follows what it did, next to what the design says should happen.</p>
          <ul style={{ listStyle: "none", margin: 0, padding: 0, fontSize: 12 }}>
            <li><label><input type="checkbox" data-testid="live-journey-all" checked={allPicked} onChange={() => setPicked(allPicked ? new Set() : new Set(journeys.map((j) => j.id)))} /> All traffic paths</label></li>
            {journeys.map((j) => (
              <li key={j.id}><label><input type="checkbox" data-testid={`live-journey-pick-${j.id}`} checked={picked.has(j.id)} onChange={() => toggle(j.id)} /> {j.name || j.id}</label></li>
            ))}
          </ul>
          <fieldset style={{ border: "none", padding: 0, margin: "8px 0", display: "grid", gap: 8, fontSize: 12 }}>
            <legend style={{ padding: 0 }}>The request sent to your app</legend>
            <span style={{ display: "flex", gap: 8 }}>
              <select aria-label="Method" data-testid="live-request-method" value={form.method} onChange={(e) => setForm({ ...form, method: e.target.value })}>{METHODS.map((m) => <option key={m}>{m}</option>)}</select>
              <input aria-label="Path" data-testid="live-request-path" value={form.path} onChange={(e) => setForm({ ...form, path: e.target.value })} style={{ flex: 1 }} />
              <input aria-label="Port inside the container" data-testid="live-request-port" value={form.port} onChange={(e) => setForm({ ...form, port: e.target.value })} style={{ width: 64 }} />
            </span>
            <textarea aria-label="Body (JSON, optional)" data-testid="live-request-body" rows={2} value={form.body} onChange={(e) => setForm({ ...form, body: e.target.value })} placeholder='Body (JSON, optional), like {"item":"book"}' />
            {hint && <span data-testid="live-request-hint" style={{ color: "var(--muted)" }}>{hint}</span>}
          </fieldset>
          <button data-testid="live-journeys-run" disabled={!ready || busy || picked.size === 0 || hint !== ""} onClick={() => onRun([...picked], toRequest(form))}
            title={!ready ? "Wait until the build is done" : undefined}>
            {busy ? "Running…" : "Run on my machine"}
          </button>
          {!ready && <span style={{ fontSize: 12, marginLeft: 8 }}>Wait until the build is done.</span>}
        </>
      )}
      {error && <p role="alert" data-testid="live-journeys-error" className="toolbar-error">{error}</p>}
      {report && stale && <p role="status" data-testid="live-journeys-stale" style={{ fontSize: 12 }}>{DESIGN_CHANGED} The result below is for the design before the change.</p>}
      {report?.map((j) => (
        <div key={j.journeyId} data-testid="live-journey-result" data-journey={j.journeyId} data-mismatches={j.mismatches} style={{ marginTop: 8, fontSize: 12 }}>
          <strong>{j.name || j.journeyId}</strong>
          {j.entry && (
            <p data-testid="live-journey-entry" data-status={j.entry.status} style={{ margin: "2px 0" }}>
              {j.entry.status === "passed" ? "Request answered" : "Request failed"}: {j.entry.reason} {j.entry.measuredMs !== undefined && <span>({timing(j.entry.measuredMs)}, {j.timingLabel})</span>}
            </p>
          )}
          {!j.requestSent && <p data-testid="live-journey-notsent">No request was sent: none of your apps is on this traffic path.</p>}
          {j.mismatches > 0 && <p data-testid="live-journey-mismatch-banner" role="alert" style={{ color: "var(--danger-ink)", fontWeight: 600 }}>{j.mismatches} disagreement{j.mismatches === 1 ? "" : "s"} between the design and the running app. One of the two is wrong here: Preflight's answer or the local AWS. Preflight can't tell which.</p>}
          <table style={{ width: "100%", borderCollapse: "collapse" }}>
            <thead><tr><th align="left">Step</th><th align="left">Design says</th><th align="left">Running app</th><th align="left">Result</th></tr></thead>
            <tbody>
              {j.hops.map((h, i) => (
                <tr key={i} data-testid="live-hop" data-from={h.from} data-to={h.to} data-verdict={h.verdict} data-live={h.live.status} style={{ borderTop: "1px solid var(--line)", background: h.verdict === "mismatch" ? "var(--warning-bg, transparent)" : undefined }}>
                  <td>{nameOf(h.from)} → {nameOf(h.to)}<br /><button className="quiet-action" aria-label={`Show ${nameOf(h.to)} on the drawing`} onClick={() => onJumpToNode(h.to)}>Show</button></td>
                  <td data-testid="live-hop-static">{staticLabel(h)}</td>
                  <td data-testid="live-hop-live">
                    {HOP_STATUS_LABEL[h.live.status]}{h.live.measuredMs !== undefined && <span> · {timing(h.live.measuredMs)} <em>({j.timingLabel})</em></span>}
                    <div style={{ color: "var(--muted)" }}>{h.live.reason}</div>
                  </td>
                  <td data-testid="live-hop-verdict"><strong>{VERDICT_LABEL[h.verdict]}</strong>{h.verdict === "mismatch" && <div>{h.explanation}</div>}</td>
                </tr>
              ))}
            </tbody>
          </table>
          <p style={{ color: "var(--muted)", margin: "4px 0 0" }}>Result type: {j.evidenceTier}. Timings are {j.timingLabel}; they are not a performance claim.</p>
        </div>
      ))}
    </section>
  );
}
