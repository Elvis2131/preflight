import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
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

const SHAPES: Partial<Record<BarIs, StatusShape>> = { passed: "ok", stopped: "bad", problem: "bad", error: "bad", unclear: "neutral", none: "neutral", away: "neutral" };
const ENOUGH_ROOM = 200; // px above the bar for what opens over it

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
  const bar = barOf({ state: view.state, test: view.test, sending: t.busy && view.state.test?.id === t.before, building, error: t.error, offer });
  const [open, setOpen] = useState<"edit" | "log" | null>(null);
  const [chosen, setChosen] = useState<string>(); // whose problem somebody went to, or whose log they opened
  const root = useRef<HTMLElement>(null), opener = useRef<HTMLButtonElement | null>(null);
  const at = Math.max(0, bar.problems.findIndex((p) => p.nodeId === chosen)), problem = bar.problems[at] as TrafficProblem | undefined;
  const running = bar.is === "running", editing = open === "edit", gone = chosen !== undefined && problem?.nodeId !== chosen;
  const [was, setWas] = useState(bar.is); // when that changes, the first problem is another one that counts more
  if (was !== bar.is) setWas(bar.is);
  if (gone || was !== bar.is && open !== "log" && chosen !== undefined) setChosen(undefined);
  // What was open and has nothing to show any more is closed: opened again by itself, it would take the focus from where somebody is by then.
  if (editing ? !offer : open === "log" && (gone || !problem?.log?.length)) setOpen(null);

  const started = useRef(onStart);
  useEffect(() => { started.current = onStart; });
  const runs = view.test?.outcome === "running" ? view.test.id : undefined;
  useEffect(() => { if (runs) started.current([...new Set(live.now().test?.steps.flatMap((s) => [s.from, s.to]))]); }, [runs, live]);

  // The line that says what was done, with Undo, stands above the bar. What opens over the bar stands above that line. In a low window both
  // lie on the bar then.
  useEffect(() => {
    const bar = root.current!, stage = bar.closest<HTMLElement>(".canvas-stage");
    if (!stage) return;
    const undo = stage.querySelector<HTMLElement>(".undo-offer")!;
    const measure = () => {
      const b = bar.getBoundingClientRect(), s = stage.getBoundingClientRect(), line = undo.offsetHeight && undo.offsetHeight + 8;
      const above = b.top - s.top, low = above - line - 16 < ENOUGH_ROOM;
      bar.toggleAttribute("data-low", low);
      const now = { "--live-bar": b.height + 8, "--live-undo": line, "--live-room": (low ? s.height : above) - line - 16 };
      for (const [name, px] of Object.entries(now)) stage.style.setProperty(name, `${px}px`);
    };
    const observer = new ResizeObserver(measure);
    observer.observe(bar);
    observer.observe(stage);
    observer.observe(undo, { box: "border-box" }); // its padding can come a frame after its words
    return () => { observer.disconnect(); for (const name of ["--live-bar", "--live-undo", "--live-room"]) stage.style.removeProperty(name); };
  }, [folded]);

  // What has the focus can be gone after a change. Then the focus stays here: on the button that took the place of the one that folded or
  // unfolded the bar, on the box when its fields were replaced, and else on the bar.
  const focused = useRef(false), wasFolded = useRef(folded);
  const focus = { tabIndex: -1, onFocus: () => { focused.current = true; }, onBlur: () => { focused.current = false; } };
  useLayoutEffect(() => {
    const turned = wasFolded.current !== folded;
    wasFolded.current = folded;
    if (!focused.current || document.activeElement !== document.body) return;
    (root.current!.querySelector<HTMLElement>(turned ? "[data-fold]" : ".live-popover") ?? root.current!).focus({ preventScroll: true });
  });

  const toggle = (what: "edit" | "log") => (e: React.MouseEvent<HTMLButtonElement>) => {
    opener.current = e.currentTarget;
    if (what === "edit" && offer) t.choose(offer.id); // a test of another path that begins elsewhere does not change what is written here
    if (what === "log") setChosen(problem?.nodeId);
    setOpen(open === what ? null : what);
  };
  const close = () => { setOpen(null); opener.current?.focus({ preventScroll: true }); };
  // Also when what had the focus is gone, as the button of a message that was removed.
  useEffect(() => {
    if (!open) return;
    const outside = (e: PointerEvent) => { if (!root.current?.contains(e.target as Node)) { focused.current = false; setOpen(null); } };
    const escape = (e: KeyboardEvent) => { if (e.key === "Escape") close(); };
    document.addEventListener("pointerdown", outside);
    document.addEventListener("keydown", escape);
    return () => { document.removeEventListener("pointerdown", outside); document.removeEventListener("keydown", escape); };
  }, [open]);

  const icon = SHAPES[bar.is], mark = icon ? <span className="live-bar-mark"><StatusIcon shape={icon} /></span> : <span className="live-bar-mark live-bar-light" aria-hidden />;
  if (folded) return <section ref={root} className="live-bar nokey" data-folded data-is={bar.is} data-testid="live-bar" aria-label="Live traffic" {...focus}>
    <button data-fold data-testid="live-bar-unfold" aria-expanded={false} aria-label={`Show live traffic. ${bar.says}`} title={bar.says} onClick={() => onFold(false)}>{mark}Live traffic</button>
  </section>;

  const send = offer && sendOf(offer.id, t.offers, t.drafts), hint = send ? sendHint(send, offer.kind) : "";
  const testable = !!offer && offer.kind !== "none", none = t.loaded && t.offers.length === 0;
  const cause = bar.is === "stopped" || bar.is === "problem", beside = !cause && !!problem;
  const paths = t.offers.length > 1 && <select aria-label="Traffic path" data-testid="live-path" value={offer?.id ?? ""} disabled={running} onChange={(e) => t.choose(e.target.value)}>
    {t.offers.map((o) => <option key={o.id} value={o.id}>{o.name || o.id}{o.kind === "none" ? " (not here)" : ""}</option>)}
  </select>;
  // While a message is written nothing is taken away beside it. It is only not sent before the build or the other test is over.
  const showsPaths = !problem && !cause && (!building || editing) && !none;
  const waits = running || t.busy || !!building, fresh = bar.is === "idle" || bar.is === "live" || !!building && !view.test;

  const ways = problem && <>
    {bar.problems.length > 1 && <span className="live-bar-pager">{at + 1} of {bar.problems.length}
      <button className="icon-action quiet-action" aria-label="Next problem" onClick={() => setChosen(bar.problems[(at + 1) % bar.problems.length].nodeId)}>›</button></span>}
    <button className={beside ? "quiet-action" : "primary-action"} data-testid="live-show" aria-label={`Show ${nameOf(problem.nodeId)}`} onClick={() => onShow(problem.nodeId)}>Show</button>
    {!!problem.log?.length && <button className={beside ? "quiet-action" : undefined} data-testid="live-log" aria-expanded={open === "log"} onClick={toggle("log")}>Its log</button>}
  </>;

  return <section ref={root} className="live-bar nokey" data-is={bar.is} data-testid="live-bar" aria-label="Live traffic" {...focus}>
    {editing && offer && send && <Popover title="Edit message" onClose={close}>
      {!showsPaths && paths && <label className="live-popover-path">Traffic path{paths}</label>}
      {testable ? <SendFields offer={offer} send={send} edited={offer.id in t.drafts} nameOf={nameOf} onChange={(change) => t.edit([offer.id], change)} /> : <p>{offer.why_not}</p>}
    </Popover>}
    {open === "log" && problem && <LogBox problem={problem} name={nameOf(problem.nodeId)} onClose={close} />}
    <div className="live-bar-row">
      {mark}
      <div className="live-bar-words">
        <p role="status" aria-live={bar.is === "live" ? "off" : undefined} data-testid="live-says" title={bar.says}>{none && bar.is === "idle" ? "Running on this computer. No traffic path is described yet." : bar.says}</p>
        {cause && bar.problems.length > 1 && problem && <p className="live-bar-more" data-testid="live-problem-says" title={problem.says}>{problem.says}</p>}
        {testable && offer.note && (editing || !building && !running) && bar.is !== "passed" && <p className="live-bar-more" data-testid="live-offer-note" title={offer.note}>{offer.note}</p>}
        {bar.steps && bar.steps.length > 0 && <Steps steps={bar.steps} nameOf={nameOf} />}
        {beside && <div className="live-beside"><p role="status" data-testid="live-problem-says" title={problem.says}>{problem.says}</p>{ways}</div>}
      </div>
      <div className="button-row">
        {cause && ways}
        {showsPaths && paths}
        {none ? <button className="primary-action" onClick={onDescribe}>Add a traffic path</button>
          : bar.is === "error" && !t.loaded ? <button data-testid="live-try-again" onClick={t.look}>Try again</button>
          : (!building || editing) && <button className={fresh || running ? "primary-action" : undefined} data-testid="live-send" aria-busy={running || undefined} title={hint || undefined}
            aria-disabled={waits || undefined} disabled={!waits && (!testable || hint !== "" || bar.is === "away")} // a button that is disabled loses the focus
            onClick={() => { if (waits) return; setOpen(null); setChosen(undefined); void t.send([offer!.id]); }}>{running ? "Sending…" : fresh || bar.is === "none" || bar.is === "away" ? "Send test traffic" : "Send again"}</button>}
        {testable && (editing || !running && !building) && <button className="quiet-action" data-testid="live-edit" aria-expanded={editing} onClick={toggle("edit")}>Edit message</button>}
      </div>
      <button className="icon-action quiet-action live-bar-fold" data-fold data-testid="live-bar-fold" aria-label="Fold live traffic" title="Fold" onClick={() => { setOpen(null); onFold(true); }}><svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden><path d="M4 6.5l4 4 4-4" /></svg></button>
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
  return <div ref={box} className="live-popover" role="dialog" tabIndex={-1} aria-labelledby={id} data-testid="live-popover">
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
