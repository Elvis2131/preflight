import { useEffect, useRef } from "react";
import type { DesignFix, DesignProblem, DesignTestResponse, UncheckedArrow } from "./api";
import { AnswerMark } from "./AnswerMark";
import { Details } from "./Details";
import { serverText, worstFirst } from "./designTest";
import { Fold } from "./Fold";
import { OtherWays, RepairControl, type RepairActions } from "./RepairControl";
import { DESIGN_CHANGED } from "./simulationLabels";
import { Sources, TestedConnection, type ConnectionContext } from "./TestedConnection";
import { notCheckable, outcome, toFix, type NotCheckable, type Outcome, type ToFix } from "./toFix";
import { TrafficAndLoad, type TrafficActions } from "./TrafficAndLoad";
import type { DesignTest, TestFailure } from "./useDesignTest";
import { placeOf } from "./workloadModel";
import type { DeclaredJourney } from "./workloadTypes";
import "./testPanel.css";

// The answer to "Test design", in the order a person asks: does it work, what is there to fix, and what about this
// arrow. Everything else is under a fold. The panel shows the server's answers and applies its repairs. It decides none.
export interface TestResultsProps extends ConnectionContext, TrafficActions {
  test: DesignTest | null;
  failed: TestFailure | null;
  // The results are for an earlier version of the design. They are not shown.
  stale: boolean;
  busy: boolean;
  // Another panel stands in its place. What was unfolded here stays unfolded.
  hidden?: boolean;
  // There is nothing on the canvas to test.
  empty: boolean;
  journeys: DeclaredJourney[];
  onDraw: () => void;
  onBreak: () => void;
}

export function TestResults(props: TestResultsProps) {
  const { test, failed, stale, busy, empty, names, journeys } = props;
  // While the load is still being worked out, the connections are already there.
  const shown = test && !stale ? test : null, refused = failed && !stale && !busy ? failed : null;
  const rows = shown ? toFix(shown.result, names, journeys) : [], cannot = shown ? notCheckable(shown.result, names) : [];
  const wrong = refused?.problems?.length ?? 1;
  const head: Outcome | null = shown ? outcome(shown.result, rows)
    : refused?.refused ? { text: wrong === 1 ? "1 thing to fix" : `${wrong} things to fix`, tone: "bad" } : null;

  // After a repair the design is tested again, and the next thing to do has the focus.
  const panel = useRef<HTMLElement>(null), repaired = useRef(false);
  const again = <A extends unknown[]>(act: (...args: A) => void) => (...args: A) => { repaired.current = true; act(...args); };
  const p = { ...props, onFix: again(props.onFix), onStatePort: again(props.onStatePort), onStateSetting: again(props.onStateSetting) };
  const answered = shown?.inputKey ?? failed?.inputKey;
  useEffect(() => {
    if (!repaired.current || busy || !answered) return;
    repaired.current = false;
    panel.current?.scrollTo(0, 0);
    panel.current?.querySelector<HTMLElement>("[data-main]")?.focus();
  }, [answered, busy]);

  return <aside className="test-results" aria-label="Test results" data-testid="test-results" hidden={props.hidden} ref={panel}>
    {/* Always in the page, so that a screen reader hears each new answer. */}
    <div role="status" className="test-status">
      {busy && !shown ? <p className="test-note" data-testid="test-busy">Testing…</p>
        : stale ? <p className="test-note" data-testid="results-stale">{DESIGN_CHANGED}</p>
        : head ? <><h2 className="test-headline" data-tone={head.tone} data-testid="test-headline"><AnswerMark tone={head.tone} /><span>{head.text}</span></h2>
          {shown && <p className="test-next-line" data-testid="test-next-line">{nextLine(shown, rows, cannot)}</p>}</>
        : !failed && <p className="test-note">{empty ? "There is nothing to test yet. Draw two services and an arrow between them." : "Not tested yet. Press Test design."}</p>}
    </div>
    {empty && !shown && <div className="test-main"><button className="primary-action" onClick={p.onDraw}>Go to the drawing</button></div>}
    {refused && <Failure {...p} failed={refused} />}
    {shown && <Results key={shown.inputKey} {...p} test={shown} rows={rows} cannot={cannot} />}
  </aside>;
}

// Nothing can be tried on it yet, so See what breaks would only say so.
const tooSmall = (r: DesignTestResponse) => r.assessment?.status === "too_small";

// The server's one change for all of it, when it saves pressing more than one button.
const fixable = (rows: ToFix[]) => rows.filter((row) => row.repair.kind === "fix").length;
const allAtOnce = (r: DesignTestResponse, rows: ToFix[]) => fixable(rows) > 1 ? r.fix_all : null;

// What to do now, in one sentence.
function nextLine({ result: r }: DesignTest, rows: ToFix[], cannot: NotCheckable[]): string {
  if (rows.length === 1) return "The design is tested again after it.";
  if (rows.length > 0) return `${!allAtOnce(r, rows) ? "Start with the first one" : fixable(rows) === rows.length ? "Fix them all at once, or one by one" : `One press fixes ${fixable(rows)} of them`}. The design is tested again each time.`;
  if (r.connections.length === 0) return "Draw an arrow from one service to another, then test again.";
  if (tooSmall(r)) return `To see what breaks, the design needs more. ${r.assessment?.guidance.join(" ")}`;
  if (r.counts.works === 0 && cannot.length > 0) return "The reason is below. That is no fault in your design.";
  if (r.connections.every((c) => c.status === "works") && r.status !== "all_connections_work") return `Every arrow works. What stays open is under ${r.not_checked_as_traffic.length > 0 ? "Good to know" : "Traffic and load"}.`;
  return "Next, see what still works when something fails.";
}

function Failure({ failed, onTest, onOpenWorkload, onDraw, names, onOpenSettings }: Omit<TestResultsProps, "failed"> & { failed: TestFailure }) {
  if (!failed.refused) return <div className="test-failure" role="alert" data-testid="test-failure">
    <strong>Couldn't check just now</strong>
    <p>{failed.message}</p>
    <div className="button-row"><button onClick={onTest}>Retry</button></div>
    {failed.details && <Details value={failed.details} />}
  </div>;
  const drawn = (id: string) => names(id) !== id;
  return <div role="alert" data-testid="test-failure">
    <ul className="fix-rows">
      {failed.problems?.map((problem, i) => <li key={i} className="fix-row">
        <strong>{problem.text}</strong>
        {drawn(problem.id) ? <button data-main={i === 0 || undefined} className={i === 0 ? "primary-action" : undefined} onClick={() => onOpenSettings(problem.id)}>Open {names(problem.id)}</button>
          : <button onClick={onDraw}>Go to the drawing</button>}
      </li>) ?? <li className="fix-row">
        <strong>{failed.message}</strong>
        {failed.refused === "workload" ? <button data-main className="primary-action" onClick={() => onOpenWorkload(failed.field ?? "limits")}>Open {placeOf(failed.field ?? "limits")}</button>
          : <button data-main className="primary-action" onClick={onDraw}>Go to the drawing</button>}
      </li>}
    </ul>
    {failed.details && <Details value={failed.details} />}
  </div>;
}

type ResultsProps = Omit<TestResultsProps, "test"> & { test: DesignTest; rows: ToFix[]; cannot: NotCheckable[] };

function Results({ test, rows, cannot, ...p }: ResultsProps) {
  const r = test.result, unknown = cannot.flatMap((g) => g.connections);
  const listed = worstFirst(r.connections).filter((c) => !unknown.includes(c));
  const all = allAtOnce(r, rows);
  const advice = (r.problems ?? []).filter((problem) => problem.level === "advice");
  const good = advice.length + (r.unconnected.length > 0 ? 1 : 0) + (r.not_checked_as_traffic.length > 0 ? 1 : 0);
  const pickedNoTraffic = r.not_checked_as_traffic.some((a) => a.edge_id === p.selectedEdge);
  return <>
    {all && <div className="test-main"><button className="primary-action" data-main data-testid="fix-all" title={all.says} onClick={() => p.onFix(all)}>{fixable(rows) === rows.length ? `Fix all ${rows.length}` : `Fix ${fixable(rows)} of these ${rows.length}`}</button></div>}
    {rows.length === 0 && <div className="test-main">{r.connections.length === 0 || tooSmall(r) ? <button className="primary-action" data-main onClick={p.onDraw}>Go to the drawing</button>
      : <button className="primary-action" data-main data-testid="see-what-breaks" onClick={p.onBreak}>See what breaks</button>}</div>}

    {rows.length > 0 && <section aria-labelledby="test-to-fix">
      <h3 id="test-to-fix" className="visually-hidden">To fix</h3>
      <ul className="fix-rows" data-testid="test-to-fix">
        {rows.map((row, i) => <FixRow key={row.id} row={row} main={!all && i === 0} {...p} />)}
      </ul>
    </section>}

    {listed.length > 0 && <section aria-labelledby="test-connections">
      <h3 id="test-connections">Connections</h3>
      <ul className="test-rows" data-testid="test-connections">{listed.map((c, i) => <TestedConnection key={`${c.edge_id}-${i}`} c={c} rows={rows} advice={advice} {...p} />)}</ul>
    </section>}

    <section className="test-folds">
      {(r.connections.length > 0 || r.journeys.length > 0) && <Fold title="Traffic and load" says="Which ways a request takes, what each service has to carry, and how long an answer takes." testID="traffic-and-load">
        <TrafficAndLoad test={test} journeys={p.journeys} names={p.names} onFollow={p.onFollow} onOpenWorkload={p.onOpenWorkload} onTest={p.onTest} onCheckPath={p.onCheckPath} />
      </Fold>}
      {good > 0 && <Fold title={`Good to know (${good})`} testID="good-to-know" open={pickedNoTraffic}>
        <ul className="fix-rows">
          {advice.map((problem) => <Advice key={problem.id} problem={problem} names={p.names} onFix={p.onFix} />)}
          {r.unconnected.length > 0 && <li className="fix-row" data-testid="test-unconnected-list"><strong>Not connected to anything</strong><p>{r.unconnected.map(p.names).join(", ")}</p></li>}
          {r.not_checked_as_traffic.length > 0 && <NoTraffic arrows={r.not_checked_as_traffic} {...p} />}
        </ul>
      </Fold>}
    </section>

    {unknown.length > 0 && <section className="test-cannot" aria-labelledby="test-cannot" data-testid="test-cannot">
      <h3 id="test-cannot">Preflight can't check {unknown.length === 1 ? "this one" : `these ${unknown.length}`} yet. That is no fault in your design.</h3>
      {cannot.map((group) => <div key={group.reason}>
        <p>{group.reason}</p>
        <Fold title={group.connections.length === 1 ? "Which one" : `Which ${group.connections.length}`} open={group.connections.some((c) => c.edge_id === p.selectedEdge)}>
          <ul className="test-rows">{group.connections.map((c, i) => <TestedConnection key={`${c.edge_id}-${i}`} c={c} rows={rows} {...p} />)}</ul>
        </Fold>
      </div>)}
    </section>}
  </>;
}

// One thing to put right: what it is, and the button. Why, the page it rests on and other ways are one press further.
function FixRow({ row, main, names, ...on }: { row: ToFix; main: boolean } & Pick<ConnectionContext, "names"> & RepairActions) {
  const { problem } = row, others = problem?.fixes.slice(1) ?? [], pressed = row.repair.kind === "fix", choose = problem?.choose;
  return <li className="fix-row" data-testid={`fix-${row.id}`} data-tone={row.tone}>
    <div className="fix-title"><AnswerMark tone={row.tone} /><strong>{row.title}</strong></div>
    {!pressed && row.why && <p>{row.why}</p>}
    <div className="button-row">
      <RepairControl row={row} main={main && !choose} {...on} />
      {choose && others.map((fix) => <button key={fix.label} title={fix.says} onClick={() => on.onFix(fix)}>{fix.label}</button>)}
      {(pressed || problem?.source || others.length > 0) && <details className="fix-why"><summary>Why</summary>
        {pressed && <p>{row.why}</p>}
        {(choose ? problem.fixes : row.repair.kind === "fix" ? [row.repair.fix] : []).map((fix) => fix.says && <p key={fix.label} data-testid="fix-says">{fix.label}: {serverText(fix.says, names)}</p>)}
        {problem?.parts && <ul className="fix-parts">{problem.parts.map((part) => <li key={part.id}><strong>{names(part.id)}</strong> {serverText(part.says, names)}</li>)}</ul>}
        {!choose && <OtherWays fixes={others} onFix={on.onFix} />}
        {problem?.source && <Sources evidence={[problem.source]} />}
      </details>}
    </div>
  </li>;
}

function Advice({ problem, names, onFix }: { problem: DesignProblem; names: (id: string) => string; onFix: (fix: DesignFix) => void }) {
  return <li className="fix-row"><strong>{serverText(problem.title, names)}</strong><p>{serverText(problem.why, names)}</p>
    <OtherWays fixes={problem.fixes} onFix={onFix} />{problem.source && <Sources evidence={[problem.source]} />}</li>;
}

// Arrows such as "depends on" carry no traffic, so there is nothing to test on them. The reason is said once.
function NoTraffic({ arrows, names, selectedEdge, onOpenConnection }: { arrows: UncheckedArrow[] } & ConnectionContext) {
  const reasons = [...new Set(arrows.map((a) => a.reason))];
  return <li className="fix-row" data-testid="test-not-traffic">
    <strong>{arrows.length === 1 ? "1 arrow carries" : `${arrows.length} arrows carry`} no traffic</strong>
    {reasons.map((reason) => <div key={reason}>
      <p>{serverText(reason, names)}</p>
      <ul>{arrows.filter((a) => a.reason === reason).map((a) => <li key={a.edge_id} data-testid={`not-traffic-${a.edge_id}`} data-picked={a.edge_id === selectedEdge || undefined}>
        <button className="quiet-action" title="Change this arrow" onClick={() => onOpenConnection(a.edge_id)}>{names(a.from)} → {names(a.to)}</button></li>)}</ul>
    </div>)}
  </li>;
}
