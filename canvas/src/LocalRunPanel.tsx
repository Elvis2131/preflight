import { useEffect, useRef } from "react";
import type { HelpLink, LocalNeed, OpenApp, StepFailure, Timeline, TimelineStep } from "./api";
import { serverText } from "./designTest";
import { failuresOf, functionsOf, isBusy, leftOutOf, mainAction, openAppsOf, statusLine, STEP_STATE_LABEL, stepTiming } from "./localRun";
import { PageLink } from "./PageLink";
import { sampleOffer } from "./sampleCode";
import type { LocalRun } from "./useLocalRun";
import { StatusIcon } from "./StatusMark";
import "./localRun.css";

// LocalRunPanel (PC-173): the local environment, beside the drawing. One line says where it is, one button is what helps
// next, and the steps stand below. What this computer lacks comes before everything: then nothing was started. All of it
// is the server's projection, in the names of the drawing. Closing the panel does not stop the run.
export function LocalRunPanel({ run, hidden, nameOf, inNames, sample, onShow, onOpenSettings, onClose, children }: {
  run: LocalRun;
  hidden?: boolean; // the settings of a service have the place
  nameOf: (id: string) => string | undefined; // undefined for what is not on the drawing any more
  inNames: (id: string) => string; // the same, for the ids in a sentence of the server
  sample?: { parts: number; onUse: () => void }; // sample code for parts of the design that have none
  onShow: (nodeId: string) => void;
  onOpenSettings: () => void;
  onClose: () => void;
  children?: React.ReactNode;
}) {
  const t = run.view?.timeline, busy = t ? isBusy(t.status) : false;
  // The keyboard goes to the panel when it opens, and back to where it was when it closes.
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    const before = document.activeElement;
    heading.current?.focus({ preventScroll: true });
    return () => (before as HTMLElement | null)?.focus({ preventScroll: true });
  }, []);
  const lacking = run.needs.length > 0 && !busy && !run.starting && !run.stopping;
  const main = t && !run.starting && !run.stopping ? mainAction(t, run.needs, run.changed, (id) => nameOf(id) !== undefined) : { is: "none" as const };
  const text = (s: string) => serverText(s, inNames);
  const mainClass = (is: string) => main.is === is ? "primary-action" : undefined;
  // While this computer is looked at, the steps of the build before would read as those of this one.
  const steps = t && !run.starting && !run.stopping && t.status !== "idle" && t.status !== "stopped" && <Steps t={t} nameOf={nameOf} text={text} main={main.is === "show" ? main.nodeId : undefined} onShow={onShow} />;
  const toolsSaid = run.needs.map((n) => n.details).filter(Boolean).join("\n\n");
  const folded = lacking || t?.status === "ready" || t?.status === "cancelled";
  return (
    <aside className="workspace-panel local-run-panel" data-testid="local-run-panel" aria-label="Local environment" hidden={hidden}>
      <header>
        <h2 ref={heading} tabIndex={-1}>Local environment</h2>
        <button className="icon-action quiet-action" onClick={onClose} aria-label="Close local environment" data-testid="local-run-close">×</button>
      </header>
      {lacking && <Needs needs={run.needs} />}
      {!lacking && <p role="status" className="local-run-status" data-testid="local-run-status" data-status={t?.status}>
        {run.stopping ? "Stopping the environment." : run.starting ? "Checking this computer." : t ? statusLine(t) : "One moment."}
      </p>}
      {run.error && <p role="alert" className="local-run-error" data-testid="local-run-error">{text(run.error)}</p>}
      {t && !lacking && t.status !== "running" && t.pendingChanges && t.status !== "ready" && <p className="local-run-note" data-testid="local-run-pending">Your changes are built when you pause.</p>}
      {t?.status === "idle" && !lacking && <p className="local-run-note">Builds this design in a local AWS on this computer, so that you can send it real requests. Nothing reaches your AWS account. The first time takes some minutes, because it is downloaded.</p>}
      {t && !lacking && !run.stopping && <OpenApps apps={openAppsOf(t)} nameOf={nameOf} />}
      {t && !lacking && <Notices said={t.notices} />}
      {t && !lacking && <Functions told={functionsOf(t)} />}
      {t && !lacking && <LeftOut parts={leftOutOf(t)} nameOf={nameOf} onShow={onShow} />}
      {t && !lacking && !busy && !run.starting && !run.stopping && !!sample?.parts && <div className="local-sample" data-testid="local-sample">
        <p>{sampleOffer(sample.parts)}</p>
        <button onClick={() => { sample.onUse(); heading.current?.focus({ preventScroll: true }); }}>Use the sample code</button>
      </div>}
      <div className="button-row">
        {main.is === "settings" && <button className="primary-action" data-testid="local-run-settings" onClick={onOpenSettings}>Open Settings</button>}
        {t && !busy && !run.stopping && <button className={mainClass("build")} data-testid="local-run-build" onClick={run.build} disabled={run.starting}>{t.status === "ready" && !lacking ? "Build again" : "Build locally"}</button>}
        {t && !run.stopping && (t.status === "running" || t.pendingChanges) && <button data-testid="local-run-cancel" onClick={run.cancel}>Cancel</button>}
        {t?.hasEnvironment && t.status !== "cancelling" && !run.stopping && <button data-testid="local-run-stop" onClick={run.stop}>Stop environment</button>}
        {lacking && toolsSaid && <Details><pre data-testid="local-run-need-details">{toolsSaid}</pre></Details>}
        {steps && folded && <details><summary>{lacking && t.status !== "ready" ? "The last build" : "Steps"}</summary>{steps}</details>}
      </div>
      {!folded && steps}
      {t && !lacking && <NotBuilt ids={t.notBuilt ?? []} why={t.notBuiltWhy ?? {}} nameOf={nameOf} />}
      {children}
    </aside>
  );
}

// What is missing on this computer. Nothing about the design is wrong, and nothing was started.
function Needs({ needs }: { needs: LocalNeed[] }) {
  return <div role="status" className="local-needs" data-testid="local-run-needs">
    {needs.map((n) => <section key={n.code} data-testid="local-run-need" data-code={n.code}>
      <p className="local-run-status">{n.what}</p>
      <p>{n.todo}</p>
      {n.link && <HelpPage link={n.link} />}
    </section>)}
    <p className="local-run-note">Nothing was started. Preflight looks again every few seconds.</p>
  </div>;
}

const HelpPage = ({ link }: { link: HelpLink }) => <PageLink href={link.url}>{link.label}</PageLink>;

// What the tools wrote themselves.
const detailsOf = (f: StepFailure) => [f.raw, ...f.logTail ?? []].filter(Boolean).join("\n");

const Details = ({ children }: { children: React.ReactNode }) => <details><summary>Details</summary>{children}</details>;

// The steps are lines of text. Only what went wrong stands open under its step; what was done is one fold for all of them.
function Steps({ t, main, nameOf, text, onShow }: { t: Timeline; main?: string; nameOf: (id: string) => string | undefined; text: (s: string) => string; onShow: (id: string) => void }) {
  const told = t.steps.filter((s) => s.detail.length > 0);
  const mainOne = failuresOf(t).find((f) => f.nodeId && f.nodeId === main);
  return <div className="local-run-steps">
    <ol>{t.steps.map((s) => <li key={s.id} data-testid={`local-step-${s.id}`} data-status={s.status} className="local-step">
      <StepLine step={s} />
      {s.failures?.length ? <ul className="local-failures">{s.failures.map((f, i) => <Failure key={i} f={f} main={f === mainOne} name={f.nodeId ? nameOf(f.nodeId) : undefined} text={text} onShow={onShow} />)}</ul> : null}
    </li>)}</ol>
    {told.length > 0 && <details><summary>What was done</summary>{told.map((s) => <Lines key={s.id} step={s} text={text} nameOf={nameOf} />)}</details>}
  </div>;
}

function StepLine({ step }: { step: TimelineStep }) {
  const timing = stepTiming(step);
  return <div className="local-step-line">
    <StepMark status={step.status} />
    <span className="local-step-label">{step.label}<span className="visually-hidden">, {STEP_STATE_LABEL[step.status].toLowerCase()}</span></span>
    {step.status === "running" && step.progress && step.progress.total > 0 && <span className="local-step-time">{step.progress.done} of {step.progress.total}</span>}
    {timing && <span className="local-step-time" data-testid={`local-step-time-${step.id}`}>{timing}</span>}
  </div>;
}

function StepMark({ status }: { status: TimelineStep["status"] }) {
  if (status === "done" || status === "failed" || status === "skipped") return <span className="local-step-mark"><StatusIcon shape={status === "done" ? "ok" : status === "failed" ? "bad" : "neutral"} /></span>;
  return <span className="local-step-mark"><svg className="status-icon" viewBox="0 0 16 16" width="13" height="13" aria-hidden><circle cx="8" cy="8" r={status === "running" ? 4.5 : 3} fill={status === "running" ? "currentColor" : "none"} stroke="currentColor" strokeWidth="1.5" /></svg></span>;
}

function Lines({ step, text, nameOf }: { step: TimelineStep; text: (s: string) => string; nameOf: (id: string) => string | undefined }) {
  return <section>
    <h3>{step.label}</h3>
    <ul className="local-step-log" data-testid={`local-step-log-${step.id}`}>
      {step.detail.map((d, i) => { const name = d.nodeId && nameOf(d.nodeId); return <li key={i} data-kind={d.kind}>{name && !d.text.includes(name) ? `${name}: ${d.text}` : d.kind === "log" ? d.text : text(d.text)}</li>; })}
    </ul>
  </section>;
}

function Failure({ f, name, main, text, onShow }: { f: StepFailure; name?: string; main: boolean; text: (s: string) => string; onShow: (id: string) => void }) {
  const details = detailsOf(f);
  return (
    <li className="local-failure" data-testid="local-failure" data-code={f.code}>
      {name && <strong>{name}</strong>}
      {f.explanation && <p data-testid="local-failure-explanation">{text(f.explanation)}</p>}
      {f.fix && <p data-testid="local-failure-fix">{text(f.fix)}</p>}
      {f.aiPending && <p className="local-run-note" data-testid="local-failure-ai-pending">Asking for a second opinion.</p>}
      {f.ai && (
        <div className="local-failure-ai" data-testid="local-failure-ai">
          <p className="local-ai-label"><em>{f.ai.label}</em></p>
          <p>{f.ai.what_went_wrong}</p>
          <p><strong>Likely cause:</strong> {f.ai.likely_cause}</p>
          <p><strong>Suggestion:</strong> {f.ai.suggested_fix}</p>
        </div>
      )}
      {(name || f.link || details) && <div className="button-row">
        {name && <button className={main ? "primary-action" : "quiet-action"} data-testid="local-failure-jump" aria-label={`Show ${name}`} onClick={() => onShow(f.nodeId!)}>Show</button>}
        {f.link && <HelpPage link={f.link} />}
        {details && <Details><pre data-testid="local-failure-raw">{details}</pre></Details>}
      </div>}
    </li>
  );
}

// The apps that can be opened in the browser, each with one address. The other ports of its image are only named.
function OpenApps({ apps, nameOf }: { apps: OpenApp[]; nameOf: (id: string) => string | undefined }) {
  const shown = apps.flatMap((a) => { const name = nameOf(a.nodeId); return name === undefined ? [] : [{ ...a, name }]; });
  if (shown.length === 0) return null;
  return <div className="local-open" data-testid="local-open">
    <div className="button-row">{shown.map((a) => <PageLink key={a.nodeId} href={a.url} title={a.url}>Open {a.name}</PageLink>)}</div>
    {shown.flatMap((a) => (a.others ?? []).map((o) => <p key={a.nodeId + o.port} className="local-run-note">Port {o.port} of {a.name} is at {o.url.replace(/^https?:\/\//, "")}.</p>))}
  </div>;
}

// What the server says about the environment. More than one of these sentences would push the buttons away.
function Notices({ said }: { said: string[] }) {
  const list = said.map((n) => <p key={n} className="local-run-note" data-testid="local-run-notice">{n}</p>);
  return said.length < 2 ? list : <details className="local-run-fold"><summary>{said.length} things to know about this environment</summary>{list}</details>;
}

// The code that runs as a function, and what starts each.
function Functions({ told }: { told: string[] }) {
  const list = told.map((s) => <p key={s} className="local-run-note" data-testid="local-run-function">{s}</p>);
  return told.length <= 3 ? list : <details className="local-run-fold"><summary>{told.length} functions run your code</summary>{list}</details>;
}

// What the local AWS did not create, each in the server's sentence. More than a few would push the buttons away.
function LeftOut({ parts, nameOf, onShow }: { parts: { nodeId: string; message: string }[]; nameOf: (id: string) => string | undefined; onShow: (id: string) => void }) {
  if (parts.length === 0) return null;
  const list = <ul className="local-left-out" data-testid="local-left-out">{parts.map(({ nodeId, message }) => {
    const name = nameOf(nodeId);
    return <li key={nodeId}><span>{message}</span>{name && <button className="quiet-action" aria-label={`Show ${name}`} onClick={() => onShow(nodeId)}>Show</button>}</li>;
  })}</ul>;
  return parts.length <= 3 ? list : <details className="local-run-fold"><summary>{parts.length} services are missing or not complete</summary>{list}</details>;
}

// What the build leaves out, and why.
function NotBuilt({ ids, why, nameOf }: { ids: string[]; why: Record<string, string>; nameOf: (id: string) => string | undefined }) {
  const parts = ids.flatMap((id) => {
    const name = nameOf(id);
    return name === undefined ? [] : [{ id, name, reason: why[id] || "Preflight cannot build this locally yet" }];
  });
  const count = parts.length;
  if (count === 0) return null;
  const summary = count === 1 ? "1 service is not built locally" : `${count} services are not built locally`;
  const list = <ul className="local-left-out">{parts.map(({ id, name, reason }) => <li key={id}><span><strong>{name}</strong>: {reason}.</span></li>)}</ul>;
  return <div data-testid="local-not-built">{count <= 3
    ? <><p className="local-run-note">{summary}. The rest is built without {count > 1 ? "them" : "it"}.</p>{list}</>
    : <details className="local-run-fold"><summary>{summary}</summary><p className="local-run-note">The rest is built without them.</p>{list}</details>}</div>;
}

// The same failure in the settings of its service, with the way back.
export function LocalProblem({ failure, changed, text, onBuild, onBack }: { failure: StepFailure; changed: boolean; text: (s: string) => string; onBuild: () => void; onBack: () => void }) {
  const details = detailsOf(failure);
  return <ul className="part-problems" aria-label="Local environment">
    <li data-level="must_fix" data-testid="local-problem">
      <strong>Not built locally</strong>
      <p>{[failure.explanation, failure.fix].filter(Boolean).map((s) => text(s!)).join(" ")}</p>
      <div className="button-row">
        {changed && <button type="button" className="primary-action" onClick={onBuild}>Build locally</button>}
        <button type="button" onClick={onBack}>Local environment</button>
        {details && <Details><pre>{details}</pre></Details>}
      </div>
    </li>
  </ul>;
}
