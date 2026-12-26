import { useEffect, useRef, type ReactNode } from "react";
import type { Edge, Node } from "@xyflow/react";
import type { Fault, ScenarioResult, SimulateResponse } from "./api";
import { AnswerMark } from "./AnswerMark";
import { FailureAnswer } from "./FailureAnswer";
import { describeFault, failures, type Failure } from "./faultBuilder";
import { Fold } from "./Fold";
import { SeveralFailures } from "./SeveralFailures";
import type { CanvasEdgeData, CanvasNodeData } from "./types";
import { faultAnswer } from "./whatBreaks";
import { placeOf, type WorkloadField } from "./workloadModel";
import "./testPanel.css";

// "See what breaks" (PC-131): pick what fails, and read what still works. It names a failure and shows what the server
// worked out for it. It works out none of it.
export interface FailureLabProps {
  sessionID: string;
  nodes: Node<CanvasNodeData>[];
  edges: Edge<CanvasEdgeData>[];
  regions: string[];
  busy: boolean;
  // The service that was clicked on the drawing in this step. One that was selected while drawing says nothing here.
  picked: string | null;
  // The last failure that was tried on the design as it is now, and the server's answer.
  tried: { faults: Fault[]; result: SimulateResponse } | null;
  // There is an answer, for an earlier version of the design. It is not shown.
  stale: boolean;
  // unbuildable: the server refused the drawing for rules it breaks. Test names them and has the repairs. field: it
  // refused something that was typed, and that is where it is put right.
  failed: { message: string; refused: boolean; unbuildable?: boolean; field?: WorkloadField } | null;
  onRun: (faults: Fault[]) => void;
  onClear: () => void;
  onDraw: () => void;
  onTest: () => void;
  onOpenWorkload: (field: WorkloadField) => void;
  onOpenSettings: (nodeID: string) => void;
  onRerunAll: () => void;
  results: ScenarioResult[] | null;
  resultsVersion: number | null;
  resultsStale?: boolean;
  labelForNode: (id: string) => string;
  journeyLabel: (id: string) => string;
  // What stands under "Traffic and load" and "More about this".
  traffic?: ReactNode;
  more?: ReactNode;
}

const FIRST = 6;
const same = (a: Fault, b: Fault) => JSON.stringify(a) === JSON.stringify(b);

export function FailureLab(p: FailureLabProps) {
  const { nodes, tried, stale, busy, failed, picked, onRun, labelForNode: names } = p;
  const { likely, more } = failures(nodes, p.edges, p.regions, names);
  // What is selected on the drawing comes first. After it the likely ones, as many as can be read at once.
  const all = [...likely, ...more], first = [...all.filter((f) => f.fault.target === picked).slice(0, 1), ...likely.filter((f) => f.fault.target !== picked)].slice(0, FIRST);
  const rest = all.filter((f) => !first.includes(f));
  const shown = (f: Failure) => tried?.faults.length === 1 && same(tried.faults[0], f.fault);
  const next = first.find((f) => !shown(f));

  // The answer stands at the top, so a new one is brought into view.
  const panel = useRef<HTMLElement>(null);
  const result = tried?.result, problem = failed?.message;
  useEffect(() => { if (result || problem) panel.current?.scrollTo(0, 0); }, [result, problem]);

  const one = (f: Failure) => <li key={JSON.stringify(f.fault)}><button className={`row-action${f === next ? " primary-action" : ""}`} data-main={f === next || undefined} aria-pressed={shown(f)} disabled={busy} onClick={() => onRun([f.fault])}>{f.label}</button></li>;
  const answer = tried && faultAnswer(tried.result, tried.faults, names, p.journeyLabel);
  // The design is the reason that nothing could be tried, so there is only one thing to do.
  const refused = !busy && !!failed?.refused, pickable = nodes.length > 0 && !refused;
  const head = answer?.head ?? (failed && { text: failed.refused ? "Preflight can't try a failure on this design yet" : "Couldn't check just now", tone: "unknown" as const });

  return <aside className="test-results" aria-label="See what breaks" data-testid="failure-lab" ref={panel}>
    <div role="status" className="test-status" data-testid="failure-answer">
      {busy ? <p className="test-note">Trying it…</p> : <>
        {tried && <p className="test-note" data-testid="failure-tried">{tried.faults.map((f) => all.find((x) => same(x.fault, f))?.label ?? describeFault(f, names)).join(", and ")}</p>}
        {head ? <h2 className="test-headline" data-tone={head.tone} data-testid="failure-headline"><AnswerMark tone={head.tone} /><span>{head.text}</span></h2>
          : <h2 className="test-headline"><span>What if something fails?</span></h2>}
        {answer ? answer.line && <p className="test-next-line" data-testid="failure-still-works">{answer.line}</p>
          : failed ? <p className="test-next-line">{failed.unbuildable ? "Part of it can't be built the way it is drawn. Test shows what to fix." : failed.refused ? failed.message : `${failed.message} Press the failure again.`}</p>
            : <p className="test-note">{nodes.length === 0 ? "There is nothing that can fail yet. Draw a service first." : stale ? "The design has changed. Press a failure again." : "Press one to see what still works. Your design stays as it is."}</p>}
      </>}
    </div>
    {!pickable && <div className="test-main">{failed?.unbuildable ? <button className="primary-action" onClick={p.onTest}>Show what to fix</button>
      : failed?.field ? <button className="primary-action" onClick={() => p.onOpenWorkload(failed.field!)}>Open {placeOf(failed.field)}</button> : <button className="primary-action" onClick={p.onDraw}>Go to the drawing</button>}</div>}
    {answer && !busy && <FailureAnswer answer={answer} traffic={p.traffic} more={p.more} names={names} onClear={p.onClear} onOpenSettings={p.onOpenSettings} />}
    {pickable && <section aria-label="What can fail">
      {answer && <h3>Try another</h3>}
      <ul className="failure-list" data-testid="failures">{first.map(one)}</ul>
    </section>}
    {pickable && <section className="test-folds">
      {rest.length > 0 && <Fold title={`More that can fail (${rest.length})`} testID="more-failures"><ul className="failure-list">{rest.map(one)}</ul></Fold>}
      <SeveralFailures {...p} all={all} />
    </section>}
  </aside>;
}
