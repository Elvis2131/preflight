import { useEffect, useRef, useState } from "react";
import type { LocalView, StepFailure, TimelineStep } from "./api";
import { isBusy, RUN_STATUS_LABEL, STEP_STATE_LABEL, stepTiming, stepToOpen } from "./localRun";

// LocalRunPanel (PC-173): the progress timeline of the local environment. It shows the server's
// projection and nothing else: steps, their real durations, estimates from real earlier runs,
// and — on a failure — the plain-language explanation, the AI's separately labelled suggestion
// (never applied), and the raw error. Closing the panel does not stop the run.
export function LocalRunPanel({ view, error, onBuild, onCancel, onStop, onClose, onJumpToNode, children }: {
  view: LocalView | null;
  error: string | null;
  onBuild: () => void;
  onCancel: () => void;
  onStop: () => void;
  onClose: () => void;
  onJumpToNode: (nodeId: string) => void;
  children?: React.ReactNode;
}) {
  const t = view?.timeline;
  const busy = t ? isBusy(t.status) : false;
  // The keyboard goes to the panel when it opens, and back to where it was when it closes.
  const heading = useRef<HTMLElement>(null);
  useEffect(() => {
    const before = document.activeElement;
    heading.current?.focus({ preventScroll: true });
    return () => (before as HTMLElement | null)?.focus({ preventScroll: true });
  }, []);
  return (
    <aside className="local-run-panel" data-testid="local-run-panel" aria-label="Local environment">
      <header>
        <strong ref={heading} tabIndex={-1}>Local environment</strong>
        <button onClick={onClose} aria-label="Close local environment panel" data-testid="local-run-close">Close</button>
      </header>
      {view && !view.runnerAvailable && (
        <p role="alert" data-testid="local-run-unavailable">The local runner is not running, so nothing can be built locally. Start it and try again.</p>
      )}
      {error && <p role="alert" className="toolbar-error" data-testid="local-run-error">{error}</p>}
      {t && (
        <>
          <p role="status" data-testid="local-run-status" data-status={t.status} className={`local-run-status local-run-${t.status}`}>
            {RUN_STATUS_LABEL[t.status]}
          </p>
          {t.pendingChanges && <p data-testid="local-run-pending">Changes pending — will rebuild when you're done.</p>}
          {t.status === "idle" ? <p className="setting-help">Builds this design in a local AWS on your machine, so that you can send it real requests.</p> : <ol className="local-run-steps">
            {t.steps.map((s) => <StepRow key={s.id} step={s} openByDefault={stepToOpen(t) === s.id} onJumpToNode={onJumpToNode} />)}
          </ol>}
          {t.notices.map((n, i) => <p key={i} className="local-run-notice" data-testid="local-run-notice">{n}</p>)}
        </>
      )}
      <div className="button-row">
        <button className="primary-action" data-testid="local-run-build" onClick={onBuild} disabled={busy || (view ? !view.runnerAvailable : false)}>
          {t?.hasEnvironment ? "Rebuild locally" : "Build locally"}
        </button>
        <button data-testid="local-run-cancel" onClick={onCancel} disabled={!busy}>Cancel</button>
        <button data-testid="local-run-stop" onClick={onStop} disabled={!view?.active}>Stop environment</button>
      </div>
      {children}
    </aside>
  );
}

function StepRow({ step, openByDefault, onJumpToNode }: { step: TimelineStep; openByDefault: boolean; onJumpToNode: (id: string) => void }) {
  const [open, setOpen] = useState(openByDefault);
  // A step that fails opens itself once; after that the person's own choice stands.
  useEffect(() => { if (openByDefault) setOpen(true); }, [openByDefault]);
  const timing = stepTiming(step);
  return (
    <li data-testid={`local-step-${step.id}`} data-status={step.status} className={`local-step local-step-${step.status}`}>
      <button className="local-step-head row-action" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
        <span className="local-step-state">{STEP_STATE_LABEL[step.status]}</span>
        <span className="local-step-label">{step.label}</span>
        {step.progress && step.progress.total > 0 && <span className="local-step-progress">{step.progress.done}/{step.progress.total}</span>}
        {timing && <span className="local-step-time" data-testid={`local-step-time-${step.id}`}>{timing}</span>}
      </button>
      {open && (
        <div className="local-step-body">
          {(step.failures ?? []).map((f, i) => <Failure key={i} f={f} onJumpToNode={onJumpToNode} />)}
          {step.detail.length > 0 && (
            <ul className="local-step-log" data-testid={`local-step-log-${step.id}`}>
              {step.detail.map((d, i) => <li key={i} data-kind={d.kind}>{d.text}</li>)}
            </ul>
          )}
          {step.detail.length === 0 && !(step.failures?.length) && <p className="local-step-empty">Nothing to report for this step yet.</p>}
        </div>
      )}
    </li>
  );
}

function Failure({ f, onJumpToNode }: { f: StepFailure; onJumpToNode: (id: string) => void }) {
  return (
    <div className="local-failure" data-testid="local-failure" data-code={f.code}>
      {f.nodeId && <button className="quiet-action" data-testid="local-failure-jump" onClick={() => onJumpToNode(f.nodeId!)}>Show the service</button>}
      {f.explanation && <p data-testid="local-failure-explanation">{f.explanation}</p>}
      {f.fix && <p data-testid="local-failure-fix"><strong>What to do:</strong> {f.fix}</p>}
      {f.aiPending && <p data-testid="local-failure-ai-pending">Asking for a second opinion…</p>}
      {f.ai && (
        <div className="local-failure-ai" data-testid="local-failure-ai">
          <p className="local-ai-label"><em>{f.ai.label}</em></p>
          <p>{f.ai.what_went_wrong}</p>
          <p><strong>Likely cause:</strong> {f.ai.likely_cause}</p>
          <p><strong>Suggestion:</strong> {f.ai.suggested_fix}</p>
        </div>
      )}
      <details>
        <summary>The raw error</summary>
        <pre data-testid="local-failure-raw">{f.raw}</pre>
      </details>
      {f.logTail && f.logTail.length > 0 && <pre data-testid="local-failure-log">{f.logTail.join("\n")}</pre>}
    </div>
  );
}
