import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { acknowledgeExport, exportDownloadURL, getExport, pushExport, startExport, type ExportStep, type ExportView } from "./api";
import { ServiceMark } from "./ServiceMark";
import { StatusIcon } from "./StatusMark";
import type { CanvasDocument } from "./types";
import { branchHint, failures, inRepository, leftOut, nextStep, notChecked, notInCode, openValuesLine, repoHint, statusLine, STEP_STATUS_COPY, stillNeeds } from "./exportRepo";

const STEP_SHAPE: Record<ExportStep["status"], "ok" | "bad" | "unknown" | "neutral"> = { running: "neutral", passed: "ok", failed: "bad", not_verified: "unknown" };

function Section({ title, testID, children }: { title: string; testID?: string; children: ReactNode }) {
  return <section data-testid={testID}><h3>{title}</h3>{children}</section>;
}

// What the repository holds, what it does not, and what the person fills in.
function Plan({ view, canvas }: { view: ExportView; canvas: CanvasDocument }) {
  const held = inRepository(view, canvas.nodes), missing = leftOut(view, canvas.nodes), unfinished = stillNeeds(view, canvas.nodes), unsaid = notInCode(view, canvas.nodes), values = openValuesLine(view);
  return <>
    <Section title="In the repository" testID="export-included">
      {held.length > 0 ? <ul className="export-parts">{held.map((s) => <li key={s.service_id}><ServiceMark serviceID={s.service_id} size={18} /><span>{s.service}{s.names && <> <span className="export-names">{s.names}</span></>}</span></li>)}</ul>
        : <p>Nothing yet. Preflight cannot write any part of this design as code.</p>}
    </Section>
    {missing.length > 0 && <Section title="Not in the repository" testID="export-omitted">
      <ul>{missing.map((o) => <li key={o.names}><strong>{o.names}</strong><br />{o.why}</li>)}</ul>
      {held.length > 0 && <p>You can export the rest without {missing.length > 1 || missing[0].names.includes(" and ") ? "them" : "it"}.</p>}
    </Section>}
    {unfinished.length > 0 && <Section title="In the repository, and still needs something" testID="export-unfinished">
      <ul>{unfinished.map((o) => <li key={o.name + o.needs.join()}><strong>{o.name}</strong> needs {o.needs.join(" It also needs ")}</li>)}</ul>
    </Section>}
    {unsaid.length > 0 && <Section title="In the drawing, and not in the code" testID="export-not-in-code">
      <ul>{unsaid.map((o) => <li key={o.name + o.says.join()}><strong>{o.name}</strong><br />{o.says.join(" ")}</li>)}</ul>
    </Section>}
    {values && <Section title="For you to fill in" testID="export-values">
      <p>{values}</p>
      <details><summary>What to fill in</summary><ul>{view.openValues.map((v) => <li key={v.name}>{v.what}</li>)}</ul></details>
    </Section>}
  </>;
}

function ToolText({ text }: { text: string }) {
  return text === "" ? null : <details><summary>Details</summary><pre>{text}</pre></details>;
}

function Steps({ steps }: { steps: ExportStep[] }) {
  return <ul className="export-steps" data-testid="export-steps">
    {steps.map((s) => <li key={s.id} data-testid={`export-step-${s.id}`} data-status={s.status}><StatusIcon shape={STEP_SHAPE[s.status]} /><span>{s.label}</span><span className="export-names">{STEP_STATUS_COPY[s.status]}</span></li>)}
  </ul>;
}

// ExportRepoDialog (PC-177): export the design as an infrastructure repository. The server says what will be in it, builds it
// from the bundle of the local environment, and has it checked before it hands it over.
export function ExportRepoDialog({ sessionID, canvas, name, version, onClose }: {
  sessionID: string;
  canvas: CanvasDocument;
  name: string;
  version: number | null;
  onClose: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [design] = useState(canvas); // the drawing as it was when the dialog was opened
  const [view, setView] = useState<ExportView | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [repo, setRepo] = useState("");
  const [branch, setBranch] = useState("preflight-export");
  const [pushed, setPushed] = useState("");
  const exportID = view?.id;

  useEffect(() => {
    const el = dialog.current!, before = document.activeElement;
    el.showModal();
    return () => { el.close(); (before as HTMLElement | null)?.focus({ preventScroll: true }); };
  }, []);

  // One request at a time. What goes wrong is said in the dialog.
  const asking = useCallback(async (work: () => Promise<void>) => {
    setBusy(true); setError(null);
    try { await work(); }
    catch (e) { setError(e instanceof Error ? e.message : String(e)); }
    finally { setBusy(false); }
  }, []);
  const ask = useCallback((how: { planOnly: true } | { acknowledgeOmitted: true }) =>
    asking(async () => setView(await startExport(sessionID, { canvas: design, name, ...(version ? { version_number: version } : {}), ...how }))),
  [asking, sessionID, design, name, version]);

  useEffect(() => { void ask({ planOnly: true }); }, [ask]);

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

  const check = () => void ask({ acknowledgeOmitted: true }); // what is left out stands above the button
  const next = view ? nextStep(view) : null;
  const failed = view ? failures(view) : null, unchecked = view && next !== "wait" ? notChecked(view) : [];
  const pushHint = (repo !== "" && repoHint(repo)) || branchHint(branch);
  return (
    <dialog ref={dialog} data-testid="export-dialog" aria-labelledby="export-heading" className="template-confirmation export-dialog" onCancel={(e) => { e.preventDefault(); onClose(); }}>
      <h2 id="export-heading">Export this design as code</h2>
      <div className="export-body">
        <p>
          You get a repository for OpenTofu or Terraform. Preflight first checks the code with both and builds it in a local AWS on
          your machine. It holds no credentials.
        </p>
        {!view && !error && <p role="status">Looking at your design…</p>}
        {view && <div data-testid="export-state" data-status={view.status} className="export-state">
          {next === "check" ? <Plan view={view} canvas={design} /> : <>
            <strong className="answer" role="status" data-testid="export-status-line" data-tone={next === "fix" ? "bad" : next === "wait" ? "neutral" : "ok"}>
              {next !== "wait" && <StatusIcon shape={next === "fix" ? "bad" : "ok"} />}{statusLine(view)}
            </strong>
            {next === "fix" && failed && <Section title="What failed" testID="export-failures">
              {failed.found.map((f) => <div key={f.id} className="export-failure"><p>{f.detail}</p><ToolText text={f.output} /></div>)}
              {failed.todo.map((t) => <p key={t}>{t}</p>)}
            </Section>}
            {unchecked.length > 0 && <Section title="Not checked" testID="export-unverified">
              <ul>{unchecked.map((u) => <li key={u.why}><strong>{u.what}</strong><br />{u.why}<ToolText text={u.output} /></li>)}</ul>
            </Section>}
            {next === "wait" && <Steps steps={view.steps} />}
            {next === "export" && exportID && <div data-testid="export-ready" className="export-state">
              <a data-testid="export-download" className="button-link primary-action" href={exportDownloadURL(sessionID, exportID)} download="infrastructure.zip">Download as a zip ({view.files.length} files)</a>
              <fieldset>
                <legend>Or push to a new branch</legend>
                <p>Uses your own git credentials (your credential helper or ssh agent). Nothing is stored. The branch must not exist yet.</p>
                <div className="export-push">
                  <label>Repository address<input data-testid="export-repo" placeholder="git@github.com:owner/repo.git" value={repo} onChange={(e) => setRepo(e.target.value)} /></label>
                  <label>New branch<input data-testid="export-branch" value={branch} onChange={(e) => setBranch(e.target.value)} /></label>
                </div>
                {pushHint && <p data-testid="export-push-hint">{pushHint}</p>}
                <button data-testid="export-push" disabled={busy || repoHint(repo) !== "" || branchHint(branch) !== ""} onClick={() => void asking(async () => { await pushExport(sessionID, exportID, repo.trim(), branch.trim()); setPushed(branch.trim()); })}>{busy ? "Pushing…" : "Push"}</button>
                {pushed && <span role="status" data-testid="export-pushed">Pushed to {pushed}.</span>}
              </fieldset>
            </div>}
            <div className="button-row">
              {next !== "wait" && <details><summary>All checks ({view.steps.length})</summary><Steps steps={view.steps} /></details>}
              <details data-testid="export-plan"><summary>What is in the repository</summary><div className="export-state">
                <Plan view={view} canvas={design} />
                {view.checks.length > 0 && <Section title="What its own tests check"><ul>{view.checks.map((c) => <li key={c}>{c}</li>)}</ul></Section>}
              </div></details>
            </div>
          </>}
        </div>}
        {error && <p role="alert" data-testid="export-error" className="mode-error">{error}</p>}
      </div>
      <div className="template-confirmation-actions">
        <button data-testid="export-close" onClick={onClose}>Close</button>
        {!view && error && <button className="primary-action" disabled={busy} onClick={() => void ask({ planOnly: true })}>Try again</button>}
        {view && next === "check" && view.included.length > 0 && <button className="primary-action" data-testid="export-start" disabled={busy} onClick={check}>{busy ? "Starting…" : "Check and export"}</button>}
        {(next === "fix" || next === "acknowledge_unverified") && <button data-testid="export-again" disabled={busy} onClick={check}>Check again</button>}
        {next === "acknowledge_unverified" && exportID && <button className="primary-action" data-testid="export-unlock" disabled={busy} onClick={() => void asking(async () => { await acknowledgeExport(sessionID, exportID); setView(await getExport(sessionID, exportID)); })}>Export without these checks</button>}
      </div>
    </dialog>
  );
}
