import { useEffect, useId, useRef, useState } from "react";
import { barOf, type BarIs } from "./liveFeed";
import type { LiveTraffic } from "./liveStore";
import type { TrafficProblem, TrafficStep } from "./liveTraffic";
import { HOP_STATUS_LABEL } from "./journeyLive";
import { SendFields } from "./SendFields";
import { StatusIcon, type StatusShape } from "./StatusMark";
import { offerFor, sendHint, sendOf } from "./testSend";
import { useLiveView } from "./useLiveTraffic";
import type { TestTraffic } from "./useTestTraffic";
import "./liveBar.css";

const SHAPES: Partial<Record<BarIs, StatusShape>> = { passed: "ok", stopped: "bad", problem: "bad", error: "bad", unclear: "neutral", none: "neutral" };

interface Props {
  live: LiveTraffic;
  traffic: TestTraffic;
  building?: string; // what the build says, while there is one
  folded: boolean;
  onFold: (folded: boolean) => void;
  nameOf: (id: string) => string;
  onShow: (nodeId: string) => void;
  onStart: (path: string[]) => void; // a test began to run along these parts
  onDescribe: () => void;
}

// The traffic of the local environment, in one line on the drawing: send a test, see how it stands, and go to the part that is
// the cause. Every sentence about a test or a problem is the server's.
export function LiveBar({ live, traffic: t, building, folded, onFold, nameOf, onShow, onStart, onDescribe }: Props) {
  const view = useLiveView(live), offer = offerFor(t.offers, t.chosen ?? view.test?.journeyId);
  // Somebody who chose another path is not asking about the test before.
  const test = view.test && (view.test.outcome === "running" || !t.chosen || !t.loaded || t.chosen === view.test.journeyId) ? view.test : undefined;
  const bar = barOf({ state: view.state, test, sending: t.busy && view.test?.id === t.before, building, error: t.error, offer });
  const [open, setOpen] = useState<"edit" | "log" | null>(null);
  const [at, setAt] = useState(0);
  const root = useRef<HTMLElement>(null), opener = useRef<HTMLButtonElement | null>(null);
  const problem = bar.problems[at % (bar.problems.length || 1)] as TrafficProblem | undefined;
  const running = bar.is === "running", panel = open === "log" && !problem?.log?.length || running || building ? null : open;

  const started = useRef(onStart);
  useEffect(() => { started.current = onStart; });
  const runs = view.test?.outcome === "running" ? view.test.id : undefined;
  useEffect(() => { if (runs) started.current([...new Set(live.now().test?.steps.flatMap((s) => [s.from, s.to]))]); }, [runs, live]);

  // The line that says what was done stands above the bar.
  useEffect(() => {
    const bar = root.current!, stage = bar.closest<HTMLElement>(".canvas-stage");
    const observer = new ResizeObserver(() => stage?.style.setProperty("--live-bar", `${bar.offsetHeight + 8}px`));
    observer.observe(bar);
    return () => { observer.disconnect(); stage?.style.removeProperty("--live-bar"); };
  }, [folded]);

  const toggle = (what: "edit" | "log") => (e: React.MouseEvent<HTMLButtonElement>) => { opener.current = e.currentTarget; setOpen(open === what ? null : what); };
  const close = () => { setOpen(null); opener.current?.focus({ preventScroll: true }); };
  // Also when what had the focus is gone, as the button of a message that was removed.
  useEffect(() => {
    if (!panel) return;
    const outside = (e: PointerEvent) => { if (!root.current?.contains(e.target as Node)) setOpen(null); };
    const escape = (e: KeyboardEvent) => { if (e.key === "Escape") close(); };
    document.addEventListener("pointerdown", outside);
    document.addEventListener("keydown", escape);
    return () => { document.removeEventListener("pointerdown", outside); document.removeEventListener("keydown", escape); };
  }, [panel]);

  const icon = SHAPES[bar.is], mark = icon ? <span className="live-bar-mark"><StatusIcon shape={icon} /></span> : <span className="live-bar-mark live-bar-light" aria-hidden />;
  if (folded) return <section ref={root} className="live-bar" data-folded data-is={bar.is} data-testid="live-bar" aria-label="Live traffic">
    <button data-testid="live-bar-unfold" aria-expanded={false} aria-label={`Show live traffic. ${bar.says}`} title={bar.says} onClick={() => onFold(false)}>{mark}Live traffic</button>
  </section>;

  const send = offer && sendOf(offer.id, t.offers, t.drafts), hint = send ? sendHint(send, offer.kind) : "";
  const testable = !!offer && offer.kind !== "none", none = t.loaded && t.offers.length === 0;
  const cause = bar.is === "stopped" || bar.is === "problem";
  const paths = t.offers.length > 1 && <select aria-label="Traffic path" data-testid="live-path" value={offer?.id ?? ""} disabled={running} onChange={(e) => t.choose(e.target.value)}>
    {t.offers.map((o) => <option key={o.id} value={o.id}>{o.name || o.id}{o.kind === "none" ? " (not here)" : ""}</option>)}
  </select>;
  const showsPaths = !cause && !building && !none;

  return <section ref={root} className="live-bar" data-is={bar.is} data-testid="live-bar" aria-label="Live traffic">
    {panel === "edit" && offer && send && <Popover title="Edit message" onClose={close}>
      {!showsPaths && paths && <label className="live-popover-path">Traffic path{paths}</label>}
      {testable ? <SendFields offer={offer} send={send} edited={offer.id in t.drafts} nameOf={nameOf} onChange={(change) => t.edit([offer.id], change)} /> : <p>{offer.why_not}</p>}
    </Popover>}
    {panel === "log" && problem && <LogBox problem={problem} name={nameOf(problem.nodeId)} onClose={close} />}
    <div className="live-bar-row">
      {mark}
      <div className="live-bar-words">
        <p role="status" data-testid="live-says" title={bar.says}>{none && bar.is === "idle" ? "Running on this computer. No traffic path is described yet." : bar.says}</p>
        {bar.problems.length > 1 && problem && <p className="live-bar-more" data-testid="live-problem-says" title={problem.says}>{problem.says}</p>}
        {testable && offer.note && !building && !running && bar.is !== "passed" && <p className="live-bar-more" data-testid="live-offer-note" title={offer.note}>{offer.note}</p>}
        {bar.steps && bar.steps.length > 0 && <Steps steps={bar.steps} nameOf={nameOf} />}
      </div>
      <div className="button-row">
        {bar.problems.length > 1 && <span className="live-bar-pager">{at % bar.problems.length + 1} of {bar.problems.length}
          <button className="icon-action quiet-action" aria-label="Next problem" onClick={() => setAt(at + 1)}>›</button></span>}
        {problem && <button className="primary-action" data-testid="live-show" aria-label={`Show ${nameOf(problem.nodeId)}`} onClick={() => onShow(problem.nodeId)}>Show</button>}
        {!!problem?.log?.length && <button data-testid="live-log" aria-expanded={panel === "log"} onClick={toggle("log")}>Its log</button>}
        {showsPaths && paths}
        {none ? <button className="primary-action" onClick={onDescribe}>Add a traffic path</button>
          : bar.is === "error" && !t.loaded ? <button data-testid="live-try-again" onClick={t.look}>Try again</button>
          : !building && <button className={bar.is === "idle" || bar.is === "live" || running ? "primary-action" : undefined} data-testid="live-send" aria-busy={running || undefined} disabled={running || t.busy || !testable || hint !== ""} title={hint || undefined}
            onClick={() => { setOpen(null); setAt(0); void t.send([offer!.id]); }}>{running ? "Sending…" : bar.is === "idle" || bar.is === "live" || bar.is === "none" ? "Send test traffic" : "Send again"}</button>}
        {testable && !running && !building && <button className="quiet-action" data-testid="live-edit" aria-expanded={panel === "edit"} onClick={toggle("edit")}>Edit message</button>}
      </div>
      <button className="icon-action quiet-action live-bar-fold" data-testid="live-bar-fold" aria-label="Fold live traffic" title="Fold" onClick={() => { setOpen(null); onFold(true); }}><svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden><path d="M4 6.5l4 4 4-4" /></svg></button>
    </div>
  </section>;
}

const STEP_WORDS: Record<TrafficStep["state"], string> = { ...HOP_STATUS_LABEL, waiting: "Not yet", running: "Now", not_reached: "Not reached" };

function Steps({ steps, nameOf }: { steps: TrafficStep[]; nameOf: (id: string) => string }) {
  return <ol className="live-steps" data-testid="live-steps" aria-label="Steps">{steps.map((s, i) => {
    const said = `${nameOf(s.from)} → ${nameOf(s.to)}. ${STEP_WORDS[s.state]}${s.reason ? `: ${s.reason}` : ""}`;
    return <li key={i} data-state={s.state} title={said}><span className="visually-hidden">{said}</span></li>;
  })}</ol>;
}

function Popover({ title, actions, onClose, children }: { title: string; actions?: React.ReactNode; onClose: () => void; children: React.ReactNode }) {
  const id = useId(), box = useRef<HTMLDivElement>(null);
  useEffect(() => { box.current?.querySelector<HTMLElement>("select, input, textarea, pre")?.focus({ preventScroll: true }); }, []);
  return <div ref={box} className="live-popover" role="dialog" aria-labelledby={id} data-testid="live-popover">
    <header><h3 id={id}>{title}</h3>{actions}<button className="icon-action quiet-action" aria-label="Close" onClick={onClose}>×</button></header>
    {children}
  </div>;
}

function LogBox({ problem, name, onClose }: { problem: TrafficProblem; name: string; onClose: () => void }) {
  return <Popover title={`Log of ${name}`} actions={<CopyLog lines={problem.log ?? []} />} onClose={onClose}><LogLines problem={problem} /></Popover>;
}

export function LogLines({ problem }: { problem: TrafficProblem }) {
  return <pre className="live-log" tabIndex={0} aria-label="Log" data-testid="live-log-lines">{problem.log?.map((line, i) => <span key={i} data-cause={!!problem.detail && line.includes(problem.detail) || undefined}>{line}{"\n"}</span>)}</pre>;
}

export function CopyLog({ lines }: { lines: string[] }) {
  const [copied, setCopied] = useState(false);
  return <button data-testid="live-log-copy" onClick={() => void navigator.clipboard.writeText(lines.join("\n")).then(() => setCopied(true), () => undefined)} onBlur={() => setCopied(false)}>{copied ? "Copied" : "Copy"}</button>;
}
