import { useState } from "react";
import type { AcceptedRisk, DerivedConnection } from "./api";
import { plainDate } from "./simulationLabels";
import { acceptProblem, endOfDay, type AcceptProblem, type WarningToAccept } from "./warningAcceptance";
import { placeOf, type WorkloadField } from "./workloadModel";

export interface AcceptingActions {
  onAccept: (warning: WarningToAccept, testFirst: boolean) => Promise<void>;
  onWithdraw: (findingID: string) => Promise<void>;
  onOpenWorkload: (field: WorkloadField) => void;
}

// What a person can do about the server's answer for an arrow: accept a warning, or take that back. The answer is a
// warning either way. onChanged is called when the server has said yes.
export function Accepting({ answer, onAccept, onWithdraw, onOpenWorkload, onChanged }: AcceptingActions & { answer: DerivedConnection; onChanged?: () => void }) {
  if (answer.accepted) return <AcceptedWarning accepted={answer.accepted} onWithdraw={() => onWithdraw(answer.finding_id).then(onChanged)} />;
  if (answer.check.verdict !== "no_documented_path") return null;
  return <AcceptWarning findingID={answer.finding_id} onAccept={(warning, testFirst) => onAccept(warning, testFirst).then(onChanged)} onOpenWorkload={onOpenWorkload} />;
}

// The name is asked once. It lives as long as the page does.
let lastName = "";

function AcceptWarning({ findingID, onAccept, onOpenWorkload }: Omit<AcceptingActions, "onWithdraw"> & { findingID: string }) {
  const [open, setOpen] = useState(false);
  const [name, setName] = useState(lastName);
  const [reason, setReason] = useState("");
  const [until, setUntil] = useState("");
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<AcceptProblem | null>(null);
  const ready = name.trim() !== "" && reason.trim() !== "";

  const accept = async (testFirst: boolean) => {
    if (!ready || busy) return;
    lastName = name.trim();
    setBusy(true);
    setProblem(null);
    try {
      await onAccept({ finding_id: findingID, accepted_by: name.trim(), reason: reason.trim(), expires_at: endOfDay(until) }, testFirst);
    } catch (error) {
      setProblem(acceptProblem(error));
    } finally {
      setBusy(false);
    }
  };

  if (!open) return <button className="quiet-action" onClick={() => setOpen(true)}>Accept this warning…</button>;
  return <form className="connection-accept" data-testid="accept-warning" onSubmit={(e) => { e.preventDefault(); void accept(problem?.kind === "test_first"); }}>
    <strong>Accept this warning</strong>
    <p>The warning stays on the drawing with your name and reason.</p>
    <label>Your name<input autoFocus required value={name} onChange={(e) => setName(e.target.value)} /></label>
    <label>Why is it fine?<textarea required rows={2} value={reason} onChange={(e) => setReason(e.target.value)} /></label>
    <label>Accept until (optional)<input type="date" value={until} onChange={(e) => setUntil(e.target.value)} /></label>
    {problem && <div className="connection-accept-problem" role="alert" ref={(element) => element?.scrollIntoView({ block: "center" })}>
      {problem.kind === "test_first" ? <><strong>Test the design first.</strong> A warning is accepted for a tested design, so that it is clear what was accepted.</> : problem.text}
      {problem.kind === "workload" && <div className="button-row"><button type="button" onClick={() => onOpenWorkload(problem.field)}>Open {placeOf(problem.field)}</button></div>}
    </div>}
    <div className="button-row">
      <button type="submit" className="primary-action" disabled={!ready || busy}>{busy ? "Saving…" : problem?.kind === "test_first" ? "Test the design and accept" : "Accept warning"}</button>
      <button type="button" onClick={() => setOpen(false)}>Cancel</button>
    </div>
  </form>;
}

function AcceptedWarning({ accepted, onWithdraw }: { accepted: AcceptedRisk; onWithdraw: () => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const withdraw = async () => {
    setBusy(true);
    setProblem(null);
    try { await onWithdraw(); } catch (error) {
      const found = acceptProblem(error);
      setProblem(found.kind === "test_first" ? "The server no longer knows this design. Test it again." : found.text);
    } finally { setBusy(false); }
  };
  return <div className="connection-accept" data-testid="accepted-warning">
    <strong>Accepted by {accepted.accepted_by} on {plainDate(accepted.accepted_at)}</strong>
    <p>“{accepted.reason}”</p>
    <p>{accepted.expires_at ? `Until ${plainDate(accepted.expires_at)}. After that the warning is back.` : "No end date. The warning is back if the connection changes."}</p>
    {problem && <div className="connection-accept-problem" role="alert">{problem}</div>}
    <div className="button-row"><button onClick={() => void withdraw()} disabled={busy}>{busy ? "Withdrawing…" : "Withdraw"}</button></div>
  </div>;
}
