import { useEffect, useRef, useState } from "react";
import { acknowledgeExport, exportDownloadURL, getExport, pushExport, startExport, type ExportView } from "./api";
import { labelForService } from "./awsIcons";
import type { CanvasDocument } from "./types";
import { branchHint, missingParts, nextStep, repoHint, statusLine, STEP_STATUS_COPY } from "./exportRepo";

// ExportRepoDialog (PC-177): export the design as an infrastructure repository. The server builds it
// from the same bundle the local environment applied and has it checked before handing it over; this
// dialog shows each check, and offers the zip or a push only when the server says it may.
export function ExportRepoDialog({ sessionID, canvas, name, version, onClose }: {
  sessionID: string;
  canvas: CanvasDocument;
  name: string;
  version: number | null;
  onClose: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [view, setView] = useState<ExportView | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [ackOmitted, setAckOmitted] = useState(false);
  const [ackUnverified, setAckUnverified] = useState(false);
  const [repo, setRepo] = useState("");
  const [branch, setBranch] = useState("preflight-export");
  const [pushed, setPushed] = useState(false);
  const exportID = view?.id;

  useEffect(() => { const el = dialog.current; if (!el) return; el.showModal(); return () => el.close(); }, []);

  const begin = async (acknowledgeOmitted: boolean) => {
    setBusy(true); setError(null);
    try { setView(await startExport(sessionID, { canvas, name, ...(version ? { version_number: version } : {}), acknowledgeOmitted })); }
    catch (e) { setError(e instanceof Error ? e.message : String(e)); }
    finally { setBusy(false); }
  };

  useEffect(() => {
    if (!exportID || view?.status !== "checking") return;
    let stop = false;
    let timer: ReturnType<typeof setTimeout>;
    const tick = async () => {
      try { const v = await getExport(sessionID, exportID); if (!stop) setView(v); if (v.status === "checking" && !stop) timer = setTimeout(() => void tick(), 1500); }
      catch (e) { if (!stop) setError(e instanceof Error ? e.message : String(e)); }
    };
    timer = setTimeout(() => void tick(), 500);
    return () => { stop = true; clearTimeout(timer); };
  }, [exportID, view?.status, sessionID]);

  const acknowledgeUnverified = async () => {
    if (!exportID) return;
    try { await acknowledgeExport(sessionID, exportID); setView(await getExport(sessionID, exportID)); }
    catch (e) { setError(e instanceof Error ? e.message : String(e)); }
  };
  const push = async () => {
    if (!exportID) return;
    setBusy(true); setError(null);
    try { await pushExport(sessionID, exportID, repo.trim(), branch.trim()); setPushed(true); }
    catch (e) { setError(e instanceof Error ? e.message : String(e)); }
    finally { setBusy(false); }
  };

  const next = view ? nextStep(view) : null;
  return (
    <dialog ref={dialog} data-testid="export-dialog" aria-labelledby="export-heading" onCancel={(e) => { e.preventDefault(); onClose(); }} style={{ maxWidth: 640, width: "90vw", padding: 16 }}>
      <h2 id="export-heading" style={{ fontSize: 16, margin: "0 0 6px" }}>Export as an infrastructure repository</h2>
      <p style={{ fontSize: 12, margin: "0 0 8px" }}>
        The code is exactly what Preflight applies to its local AWS, with only the provider settings changed for real AWS. Before it is handed over it is checked
        under OpenTofu and Terraform and applied to a fresh local AWS. No credentials are written into it.
      </p>
      {!view && (
        <button className="primary-action" data-testid="export-start" disabled={busy} onClick={() => void begin(false)}>{busy ? "Preparing…" : "Check and export"}</button>
      )}
      {view && (
        <div data-testid="export-state" data-status={view.status} style={{ fontSize: 12, display: "grid", gap: 6 }}>
          <strong data-testid="export-status-line">{statusLine(view)}</strong>
          {view.omitted.length > 0 && (
            <div data-testid="export-omitted">
              {missingParts(view).map(({ title, parts }) => <div key={title}><strong>{title}</strong>
                <ul style={{ margin: "2px 0", paddingLeft: 16 }}>{parts.map((o) => <li key={o.node_id}><strong>{canvas.nodes.find((n) => n.id === o.node_id)?.label || o.node_id}</strong>{o.service_id ? ` (${labelForService(o.service_id)})` : ""}: {o.reason}</li>)}</ul></div>)}
            </div>
          )}
          {next === "acknowledge_omitted" && (
            <>
              <label><input type="checkbox" data-testid="export-ack-omitted" checked={ackOmitted} onChange={(e) => setAckOmitted(e.target.checked)} /> I understand that these parts are missing.</label>
              <button data-testid="export-continue" disabled={!ackOmitted || busy} onClick={() => void begin(true)}>Check and export anyway</button>
            </>
          )}
          {view.steps.length > 0 && (
            <ol data-testid="export-steps" style={{ listStyle: "none", margin: 0, padding: 0, display: "grid", gap: 2 }}>
              {view.steps.map((s) => (
                <li key={s.id} data-testid={`export-step-${s.id}`} data-status={s.status}>
                  <strong>{STEP_STATUS_COPY[s.status]}</strong> · {s.label}
                  {s.detail && <pre style={{ whiteSpace: "pre-wrap", margin: "2px 0 4px", color: s.status === "failed" ? "var(--danger-ink)" : "var(--muted)" }}>{s.detail}</pre>}
                </li>
              ))}
            </ol>
          )}
          {next === "acknowledge_unverified" && (
            <>
              <div data-testid="export-unverified"><strong>Could not run here:</strong> {view.unverified.join(", ")}. The exported CI workflow runs the tools that were missing.</div>
              <label><input type="checkbox" data-testid="export-ack-unverified" checked={ackUnverified} onChange={(e) => setAckUnverified(e.target.checked)} /> Export anyway, knowing these were not checked.</label>
              <button data-testid="export-unlock" disabled={!ackUnverified} onClick={() => void acknowledgeUnverified()}>Continue</button>
            </>
          )}
          {view.checks.length > 0 && next === "export" && (
            <details><summary>What the exported tests check ({view.checks.length})</summary><ul>{view.checks.map((c) => <li key={c}>{c}</li>)}</ul></details>
          )}
          {next === "export" && exportID && (
            <div data-testid="export-ready" style={{ display: "grid", gap: 6 }}>
              <a data-testid="export-download" className="primary-action" href={exportDownloadURL(sessionID, exportID)} download="infrastructure.zip" style={{ justifySelf: "start", padding: "6px 10px" }}>Download as a zip ({view.files.length} files)</a>
              <fieldset style={{ border: "1px solid var(--line)", borderRadius: 6, padding: 8 }}>
                <legend>Or push to a new branch</legend>
                <p style={{ margin: "0 0 4px", color: "var(--muted)" }}>Uses your own git credentials (your credential helper or ssh agent). Nothing is stored. The branch must not exist yet.</p>
                <span style={{ display: "flex", gap: 6 }}>
                  <input aria-label="Repository address" data-testid="export-repo" placeholder="git@github.com:owner/repo.git" style={{ flex: 1 }} value={repo} onChange={(e) => setRepo(e.target.value)} />
                  <input aria-label="New branch" data-testid="export-branch" style={{ width: 160 }} value={branch} onChange={(e) => setBranch(e.target.value)} />
                </span>
                {(repo !== "" && repoHint(repo)) || branchHint(branch) ? <span data-testid="export-push-hint" style={{ color: "var(--muted)" }}>{(repo !== "" && repoHint(repo)) || branchHint(branch)}</span> : null}
                <button data-testid="export-push" disabled={busy || repoHint(repo) !== "" || branchHint(branch) !== ""} onClick={() => void push()}>{busy ? "Pushing…" : "Push"}</button>
                {pushed && <span data-testid="export-pushed"> Pushed to {branch}.</span>}
              </fieldset>
            </div>
          )}
        </div>
      )}
      {error && <p role="alert" data-testid="export-error" className="toolbar-error">{error}</p>}
      <div style={{ marginTop: 10 }}><button data-testid="export-close" onClick={onClose}>Close</button></div>
    </dialog>
  );
}
