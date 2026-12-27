import { useState } from "react";
import { HOP_STATUS_LABEL, staticLabel, timing, VERDICT_LABEL } from "./journeyLive";
import { LogLines } from "./LiveBar";
import { SendFields } from "./SendFields";
import { DESIGN_CHANGED } from "./simulationLabels";
import { StatusIcon } from "./StatusMark";
import { offerFor, requestsAmong, sendHint, sendOf } from "./testSend";
import type { TestTraffic } from "./useTestTraffic";

const OUTCOME_SHAPE = { passed: "ok", stopped: "bad", unclear: "neutral" } as const;

// LiveJourneysSection (PC-172): the tests of the bar on the drawing in full. Pick described paths, send real traffic through each
// on the running local environment, and read every step next to what the design says. A step the local environment cannot
// exercise is shown as such, never as passed or failed. Nothing here decides.
export function LiveJourneysSection({ journeys, ready, nameOf, traffic: t, stale, onJumpToNode }: {
  journeys: { id: string; name: string }[];
  ready: boolean; // an environment is there, and no build is running
  nameOf: (id: string) => string;
  traffic: TestTraffic;
  // The report was made for an earlier version of the design.
  stale?: boolean;
  onJumpToNode: (id: string) => void;
}) {
  // Until somebody picks, it is the path the bar has.
  const [own, setOwn] = useState<Set<string> | null>(null);
  const first = offerFor(t.offers, t.chosen);
  const picked = journeys.map((j) => j.id).filter((id) => own ? own.has(id) : first?.kind !== "none" && first?.id === id);
  const toggle = (id: string) => setOwn(new Set(picked.includes(id) ? picked.filter((p) => p !== id) : [...picked, id]));
  const allPicked = journeys.length > 0 && picked.length === journeys.length;
  // One set of fields for every picked path that a request goes into, and one for each path that takes messages.
  const offerOf = (id: string) => t.offers.find((o) => o.id === id), requests = requestsAmong(picked, t.offers);
  const forms = [...(requests.length > 0 ? [requests] : []), ...picked.filter((id) => offerOf(id)?.kind === "message").map((id) => [id])];
  const untestable = picked.filter((id) => offerOf(id)?.kind === "none");
  const hint = forms.map((ids) => sendHint(sendOf(ids[0], t.offers, t.drafts), offerOf(ids[0])?.kind ?? "request")).find(Boolean);

  return (
    <section className="live-journeys" data-testid="live-journeys" aria-labelledby="live-journeys-heading">
      <h3 id="live-journeys-heading">Traffic paths on your machine</h3>
      {journeys.length === 0 ? (
        <p data-testid="live-journeys-none">No traffic path is described. Add one in Traffic and limits to send real traffic along it.</p>
      ) : (
        <>
          <p className="local-run-note">Sends real traffic to your app and follows what it did, next to what the design says should happen.</p>
          <ul className="live-picks">
            {journeys.length > 1 && <li><label><input type="checkbox" data-testid="live-journey-all" checked={allPicked} onChange={() => setOwn(new Set(allPicked ? [] : journeys.map((j) => j.id)))} /> All traffic paths</label></li>}
            {journeys.map((j) => (
              <li key={j.id}><label><input type="checkbox" data-testid={`live-journey-pick-${j.id}`} checked={picked.includes(j.id)} onChange={() => toggle(j.id)} /> {j.name || j.id}</label></li>
            ))}
          </ul>
          {untestable.map((id) => <p key={id} className="local-run-note" data-testid="live-journey-why-not">{offerOf(id)?.why_not}</p>)}
          <div className="button-row">
            <button data-testid="live-journeys-run" disabled={!ready || t.busy || forms.length === 0 || !!hint} onClick={() => void t.send(forms.flat())}
              title={!ready ? "Wait until the build is done" : hint || undefined}>
              {t.busy ? "Sending…" : "Send test traffic"}
            </button>
            {forms.length > 0 && <details data-testid="live-message">
              <summary>Edit message</summary>
              {forms.map((ids) => <fieldset key={ids[0]}>
                {forms.length > 1 && <legend>{ids.map((id) => journeys.find((j) => j.id === id)?.name || id).join(", ")}</legend>}
                <SendFields offer={ids.length > 1 ? { ...offerOf(ids[0])!, node_id: undefined, node_name: undefined } : offerOf(ids[0])} send={sendOf(ids[0], t.offers, t.drafts)} edited={ids[0] in t.drafts} nameOf={nameOf} onChange={(change) => t.edit(ids, change)} />
              </fieldset>)}
            </details>}
          </div>
          {!ready && <p className="local-run-note">Wait until the build is done.</p>}
        </>
      )}
      {t.error && <p role="alert" data-testid="live-journeys-error" className="toolbar-error">{t.error}</p>}
      {t.report && stale && <p role="status" data-testid="live-journeys-stale">{DESIGN_CHANGED} The result below is for the design before the change.</p>}
      {t.report?.journeys.map((j) => (
        <div key={j.journeyId} className="live-result" data-testid="live-journey-result" data-journey={j.journeyId} data-mismatches={j.mismatches}>
          <strong>{j.name || j.journeyId}</strong>
          {j.says && <p className="live-result-says" data-testid="live-journey-says" data-outcome={j.outcome}><StatusIcon shape={OUTCOME_SHAPE[j.outcome ?? "unclear"]} /><span>{j.says}</span></p>}
          {j.culprit && <div className="button-row" data-testid="live-journey-culprit">
            <button className="quiet-action" aria-label={`Show ${nameOf(j.culprit.nodeId)}, the cause`} onClick={() => onJumpToNode(j.culprit!.nodeId)}>Show</button>
            {!!j.culprit.log?.length && <details><summary>Its log</summary><LogLines problem={j.culprit} /></details>}
          </div>}
          {j.entry && (
            <p data-testid="live-journey-entry" data-status={j.entry.status}>
              {j.entry.status === "passed" ? "Request answered" : "Request failed"}: {j.entry.reason} {j.entry.measuredMs !== undefined && <span>({timing(j.entry.measuredMs)}, {j.timingLabel})</span>}
            </p>
          )}
          {!j.requestSent && <p data-testid="live-journey-notsent">Nothing was sent: no part of this traffic path can take a test here.</p>}
          {j.mismatches > 0 && <p data-testid="live-journey-mismatch-banner" role="alert" style={{ color: "var(--danger-ink)", fontWeight: 600 }}>{j.mismatches} disagreement{j.mismatches === 1 ? "" : "s"} between the design and the running app. One of the two is wrong here: Preflight's answer or the local AWS. Preflight can't tell which.</p>}
          <table>
            <thead><tr><th align="left">Step</th><th align="left">Design says</th><th align="left">Running app</th><th align="left">Result</th></tr></thead>
            <tbody>
              {j.hops.map((h, i) => (
                <tr key={i} data-testid="live-hop" data-from={h.from} data-to={h.to} data-verdict={h.verdict} data-live={h.live.status} style={{ background: h.verdict === "mismatch" ? "var(--warning-bg, transparent)" : undefined }}>
                  <td>{nameOf(h.from)} → {nameOf(h.to)}<br /><button className="quiet-action" aria-label={`Show ${nameOf(h.to)} on the drawing`} onClick={() => onJumpToNode(h.to)}>Show</button></td>
                  <td data-testid="live-hop-static">{staticLabel(h)}</td>
                  <td data-testid="live-hop-live">
                    {h.live.notReached ? "Not reached" : HOP_STATUS_LABEL[h.live.status]}{h.live.measuredMs !== undefined && <span> · {timing(h.live.measuredMs)} <em>({j.timingLabel})</em></span>}
                    <div style={{ color: "var(--muted)" }}>{h.live.reason}</div>
                  </td>
                  <td data-testid="live-hop-verdict"><strong>{VERDICT_LABEL[h.verdict]}</strong>{h.verdict === "mismatch" && <div>{h.explanation}</div>}</td>
                </tr>
              ))}
            </tbody>
          </table>
          <p className="local-run-note">Result type: {j.evidenceTier}. Timings are {j.timingLabel}; they are not a performance claim.</p>
        </div>
      ))}
    </section>
  );
}
