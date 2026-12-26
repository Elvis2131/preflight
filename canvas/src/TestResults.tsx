import { useEffect, useRef, useState } from "react";
import { Accepting, type AcceptingActions } from "./AcceptWarning";
import type { CheckedConnection, DerivedConnection, DesignAssessment, DesignTestResponse, HopStatus, JourneyFlowResult, MissingSetting } from "./api";
import { Answer, AnswerMark, StepAnswers, TwoAnswers } from "./AnswerMark";
import { connectionWords } from "./connectionWords";
import { Details } from "./Details";
import { connectionReason, headline, journeyReason, journeyWords, lookupNote, openerIsMissing, pathName, pathReason, pathReplay, portIsMissing, portText, serverText, stopOf, WORST_FIRST, worstFirst } from "./designTest";
import { FLOW_CHECK_JOURNEY_ID, parsePort } from "./flowTrace";
import { ComponentLoads, Latency } from "./JourneyPanel";
import { PageLink } from "./PageLink";
import { DESIGN_CHANGED, plainDate } from "./simulationLabels";
import { SettingSelect } from "./SettingSelect";
import { CapacityNote } from "./SimulationStatus";
import { pagesWords, pageWords } from "./sourcePages";
import type { DesignTest, TestFailure } from "./useDesignTest";
import type { WorkloadField } from "./workloadModel";
import type { DeclaredJourney } from "./workloadTypes";

// The answer to "Test design", in one place: what the server says about every connection, every way through the
// drawing and the traffic the workload describes. It shows answers and offers what to do next. It decides none.
export interface TestResultsProps extends AcceptingActions {
  test: DesignTest | null;
  failed: TestFailure | null;
  // The results are for an earlier version of the design. They are not shown.
  stale: boolean;
  busy: boolean;
  // There is nothing on the canvas to test.
  empty: boolean;
  journeys: DeclaredJourney[];
  names: (id: string) => string;
  typeName: (edgeID: string) => string | undefined;
  // The arrows the canvas shows. Network settings are part of the design and have none.
  shownEdges: Set<string>;
  selectedEdge: string | null;
  // Somebody picked it. A test opens its worst answer by itself, and then the headline stays in view.
  picked: boolean;
  onSelectEdge: (edgeID: string | null) => void;
  onTest: () => void;
  onOpenConnection: (edgeID: string) => void;
  // What the server says about the arrow as it is drawn, which is what a warning is accepted for.
  drawnAnswer: (edgeID: string) => DerivedConnection | undefined;
  onStatePort: (c: CheckedConnection, port: number) => void;
  // Writes a setting into the design and tests it again.
  onStateSetting: (nodeID: string, setting: MissingSetting, value: string) => void;
  onDraw: () => void;
  // Goes to the drawing with the settings of one service open.
  onOpenSettings: (nodeID: string) => void;
  onBreak: () => void;
  onFollow: (what: { id: string; name: string; nodes: string[]; flow: JourneyFlowResult }) => void;
}

export function TestResults(p: TestResultsProps) {
  const { test, failed, stale, busy, empty } = p;
  // While the load is still being worked out, the connections are already there.
  const shown = test && !stale ? test : null;
  const head = shown ? headline(shown.result) : null;
  return <aside className="test-results" aria-label="Test results" data-testid="test-results">
    {/* Always in the page, so that a screen reader hears each new answer. */}
    <div role="status" className="test-status">
      {busy && !shown ? <p className="test-note" data-testid="test-busy">Testing…</p>
        : stale ? <p className="test-note" data-testid="results-stale">{DESIGN_CHANGED}</p>
        : head ? <h2 className="test-headline" data-tone={head.tone} data-testid="test-headline"><AnswerMark tone={head.tone} /><span>{head.text}</span></h2>
        : !failed && <p className="test-note">{empty ? "There is nothing to test yet. Draw at least two services and an arrow between them." : "Not tested yet. Press Test design to check every connection."}</p>}
    </div>
    {failed && !busy && !stale && <Failure failed={failed} onTest={p.onTest} onOpenWorkload={p.onOpenWorkload} onDraw={p.onDraw} names={p.names} onOpenSettings={p.onOpenSettings} />}
    {shown && <Results key={shown.inputKey} {...p} test={shown} />}
  </aside>;
}

function Failure({ failed, onTest, onOpenWorkload, onDraw, names, onOpenSettings }: { failed: TestFailure } & Pick<TestResultsProps, "onTest" | "onOpenWorkload" | "onDraw" | "names" | "onOpenSettings">) {
  return <div className="test-failure" role="alert" data-testid="test-failure">
    <strong>{failed.refused ? "This design could not be tested" : "Couldn't check just now"}</strong>
    <p>{failed.message}</p>
    {failed.problems && <ul>{failed.problems.map((p, i) => <li key={i}>{p.text}
      {names(p.id) !== p.id && <SettingsOf name={names(p.id)} onOpen={() => onOpenSettings(p.id)} />}</li>)}</ul>}
    <div className="button-row">
      {failed.refused === "workload" ? <button onClick={() => onOpenWorkload(failed.field ?? "name")}>Open Workload</button>
        : failed.refused ? <button onClick={onDraw}>Go to the drawing</button> : <button onClick={onTest}>Retry</button>}
    </div>
    {failed.details && <Details value={failed.details} />}
  </div>;
}

const bringIntoView = (e: HTMLElement | null) => e?.scrollIntoView({ block: "nearest" });

function Results({ test, ...p }: Omit<TestResultsProps, "test"> & { test: DesignTest }) {
  const r = test.result;
  const [only, setOnly] = useState<HopStatus | null>(null);
  // The arrow somebody picked on the canvas is always listed, whatever the filter says.
  const listed = worstFirst(r.connections).filter((c) => !only || c.status === only || c.edge_id === p.selectedEdge);
  const present = WORST_FIRST.filter((s) => r.counts[s] > 0);
  return <>
    {r.connections.length > 0 && <section aria-labelledby="test-connections">
      <h3 id="test-connections">Connections</h3>
      {present.length > 1 && <div className="test-counts" role="group" aria-label="Show connections by answer">
        <button aria-pressed={only === null} onClick={() => setOnly(null)}>All {r.connections.length}</button>
        {present.map((s) => <button key={s} aria-pressed={only === s} data-status={s} data-tone={connectionWords(s).tone} onClick={() => setOnly(only === s ? null : s)}>
          <AnswerMark tone={connectionWords(s).tone} />{connectionWords(s).text} {r.counts[s]}</button>)}
      </div>}
      <ul className="test-rows" data-testid="test-connections">
        {listed.map((c, i) => <ConnectionRow key={`${c.edge_id}-${i}`} c={c} {...p} />)}
      </ul>
    </section>}
    {r.assessment && r.assessment.status !== "stored" && <NotAssessed assessment={r.assessment} onOpenWorkload={p.onOpenWorkload} onDraw={p.onDraw} />}
    {r.paths.length > 0 && <Paths r={r} {...p} />}
    <Described test={test} {...p} />
    {r.not_checked_as_traffic.length > 0 && <section aria-labelledby="test-arrows" data-testid="test-not-traffic">
      <h3 id="test-arrows">Not checked as traffic</h3>
      <ul className="test-plain">
        {r.not_checked_as_traffic.map((a) => <li key={a.edge_id} data-testid={`not-traffic-${a.edge_id}`} ref={p.picked && p.selectedEdge === a.edge_id ? bringIntoView : undefined}>
          <strong>{p.names(a.from)} → {p.names(a.to)}</strong>
          <p>{serverText(a.reason, p.names)}</p>
          <button className="quiet-action" onClick={() => p.onOpenConnection(a.edge_id)}>Open connection</button>
        </li>)}
      </ul>
    </section>}
    {r.unconnected.length > 0 && <section aria-labelledby="test-unconnected" data-testid="test-unconnected-list">
      <h3 id="test-unconnected">Not connected to anything</h3>
      <p>{r.unconnected.map(p.names).join(", ")}</p>
    </section>}
    {r.version_number > 0 && <section className="test-next">
      <p>Next: lose a service or a zone, and see what still works.</p>
      <button onClick={p.onBreak} data-testid="see-what-breaks">See what breaks <span aria-hidden>→</span></button>
    </section>}
  </>;
}

// The connections were checked. What is missing is only needed to see what a failure does.
function NotAssessed({ assessment: a, onOpenWorkload, onDraw }: { assessment: DesignAssessment; onOpenWorkload: (field: WorkloadField) => void; onDraw: () => void }) {
  const field = a.missing.includes("name") ? "name" : a.missing.includes("regions") ? "region" : null;
  const drawing = a.missing.length === 0 || a.missing.some((m) => m !== "name" && m !== "regions");
  return <section className="test-missing" data-testid="test-not-assessed">
    <strong>The connections are checked. To see what breaks, this design needs more:</strong>
    {a.guidance.length ? <ul>{a.guidance.map((g) => <li key={g}>{g}</li>)}</ul> : <p>{a.reason}</p>}
    <div className="button-row">
      {drawing && <button onClick={onDraw}>Go to the drawing</button>}
      {field && <button onClick={() => onOpenWorkload(field)}>Open Workload</button>}
    </div>
  </section>;
}

function ConnectionRow({ c, names, typeName, shownEdges, selectedEdge, picked, onSelectEdge, onOpenConnection, onOpenSettings, onStatePort, onStateSetting, drawnAnswer, ...accepting }: { c: CheckedConnection } & Omit<TestResultsProps, "test">) {
  const open = selectedEdge === c.edge_id;
  const row = useRef<HTMLLIElement>(null);
  useEffect(() => { if (open && picked) row.current?.scrollIntoView({ block: "nearest" }); }, [open, picked]);
  const words = connectionWords(c.status, c.accepted?.accepted_by);
  const type = typeName(c.edge_id);
  const why = connectionReason(c, names);
  const body = `connection-body-${c.edge_id}`;
  const drawn = c.accepted ? undefined : drawnAnswer(c.edge_id);
  const settings = [...c.check?.missing_settings ?? [], ...c.port?.missing_settings ?? []];
  return <li ref={row} className="test-row" data-open={open} data-testid={`connection-${c.edge_id}`} data-status={c.status}>
    <button className="test-row-head row-action" aria-expanded={open} aria-controls={body} onClick={() => onSelectEdge(open ? null : c.edge_id)}>
      <span className="test-row-name">{names(c.from)} → {names(c.to)}</span>
      <Answer words={words} accepted={!!c.accepted} />
      <span className="test-row-why">{why}</span>
    </button>
    {open && <div className="test-row-body" id={body}>
      {portIsMissing(c) && <AskPort c={c} onStatePort={onStatePort} />}
      {c.check?.fix && <Block title="What to do"><p>{serverText(c.check.fix, names)}</p></Block>}
      {settings.length > 0 && <Block title={c.port?.missing_settings?.length ? "Or say what decides it" : "Settings that decide the answer"}>
        {settings.map((m) => <SettingSelect key={`${m.end}-${m.key}`} label={`${m.label} of ${names(settingOf(c, m))}`} stated={[]} values={m.values} onChange={(value) => onStateSetting(settingOf(c, m), m, value)} />)}
        <p className="test-note">It is added to the design, and the design is tested again.</p>
      </Block>}
      {openerIsMissing(c) && <Block title="What to do"><p>Say what this connection is for. Open the connection to choose.</p></Block>}
      <TwoAnswers check={c.check} network={c.network.answer} networkReason={c.network.reason} names={names} said={why} />
      {c.port && c.port.source !== "unknown" && <p data-testid="connection-port"><strong>Port</strong> {portText(c.port)}</p>}
      {c.accepted && <Block title="Accepted warning"><p>{c.accepted.accepted_by} on {plainDate(c.accepted.accepted_at)}: {c.accepted.reason}{/[.!?]$/.test(c.accepted.reason) ? "" : "."} It is still a warning.</p></Block>}
      {!!c.check?.conditions?.length && <Block title="What it needs"><ul>{c.check.conditions.map((t) => <li key={t}>{serverText(t, names)}</li>)}</ul></Block>}
      {c.check?.hint && (c.check.verdict === "possible" ? <details className="other-uses"><summary>Other uses of this arrow</summary><p>{serverText(c.check.hint, names)}</p></details>
        : <p className="test-note">{serverText(c.check.hint, names)}</p>)}
      {!shownEdges.has(c.edge_id) && <p className="test-note">This connection is part of the network settings, so the canvas has no arrow for it.</p>}
      {type && <p className="test-note">Drawn as “{type}”.</p>}
      <div className="button-row">
        {words.tone !== "ok" && [...new Set([c.from, c.to])].filter((id) => names(id) !== id).map((id) => <SettingsOf key={id} name={names(id)} onOpen={() => onOpenSettings(id)} />)}
        {shownEdges.has(c.edge_id) && <button className="quiet-action" onClick={() => onOpenConnection(c.edge_id)}>Open connection</button>}
        {drawn && <Accepting answer={drawn} {...accepting} onChanged={() => row.current?.querySelector("button")?.focus()} />}
        <Sources c={c} />
        <Details value={c} />
      </div>
    </div>}
  </li>;
}

// The name of a service can be longer than the panel is wide. The title has all of it.
const SettingsOf = ({ name, onOpen }: { name: string; onOpen: () => void }) => <button className="quiet-action" title={`Settings of ${name}`} onClick={onOpen}>Settings of {name}</button>;

const settingOf = (c: CheckedConnection, m: MissingSetting) => m.end === "source" ? c.from : c.to;

function Block({ title, children }: { title: string; children: React.ReactNode }) {
  return <div className="test-block"><strong>{title}</strong>{children}</div>;
}

function AskPort({ c, onStatePort }: { c: CheckedConnection; onStatePort: (c: CheckedConnection, port: number) => void }) {
  const [text, setText] = useState("");
  const [wrong, setWrong] = useState(false);
  const id = `port-for-${c.edge_id}`;
  return <form className="ask-port" onSubmit={(e) => {
    e.preventDefault();
    const port = parsePort(text);
    if (port === null) setWrong(true); else onStatePort(c, port);
  }}>
    <label htmlFor={id}>Port number</label>
    <input id={id} inputMode="numeric" size={6} value={text} aria-invalid={wrong} aria-describedby={`${id}-help`} data-testid="ask-port" onChange={(e) => { setText(e.target.value); setWrong(false); }} />
    <button type="submit" data-testid="ask-port-check">Check</button>
    <p id={`${id}-help`} role={wrong ? "alert" : undefined}>{wrong ? "Enter a whole number from 1 to 65535." : "It is added to Workload as a traffic path, and the design is tested again."}</p>
  </form>;
}

// Each page once, with the words it was read for and the day.
function Sources({ c }: { c: CheckedConnection }) {
  const all = [...(c.check?.evidence ?? []), ...(c.port?.evidence ?? [])];
  const evidence = all.filter((e, i) => all.findIndex((o) => o.url === e.url && o.quote === e.quote) === i);
  if (evidence.length === 0) return null;
  return <details className="test-sources"><summary>{pagesWords(evidence)}</summary>
    <ul>{evidence.map((e) => <li key={e.url + e.quote}>
      <q>{e.quote}</q>
      <div className="button-row test-note"><PageLink href={e.url}>{pageWords(e.url)}</PageLink>Checked {plainDate(e.checked)}</div>
    </li>)}</ul></details>;
}

const FIRST_PATHS = 6;
function Paths({ r, names, onFollow }: { r: DesignTestResponse } & Omit<TestResultsProps, "test">) {
  const [all, setAll] = useState(false);
  const paths = all ? r.paths : r.paths.slice(0, FIRST_PATHS);
  return <section aria-labelledby="test-paths" data-testid="test-paths">
    <h3 id="test-paths">Paths</h3>
    <p className="test-note">Every way through the drawing, from where it starts to where it ends.</p>
    <ul className="test-plain">
      {paths.map((path) => {
        const name = pathName(path.nodes, names);
        const reason = pathReason(path, r.connections, names);
        const accepted = stopOf(path, r.connections)?.accepted;
        const flow = pathReplay(FLOW_CHECK_JOURNEY_ID, path, r.connections);
        return <li key={path.nodes.join(" ")} data-status={path.status}>
          <strong>{name}</strong>
          <Answer words={connectionWords(path.status, accepted?.accepted_by)} accepted={!!accepted} />
          {reason && <p>{reason}</p>}
          {!!flow.Hops?.length && <button className="quiet-action" aria-label={`Follow ${name}`} onClick={() => onFollow({ id: FLOW_CHECK_JOURNEY_ID, name, nodes: path.nodes, flow })}>Follow</button>}
        </li>;
      })}
    </ul>
    {r.paths.length > paths.length && <button className="quiet-action" onClick={() => setAll(true)}>Show all {r.paths.length} paths</button>}
    {r.paths_truncated && <p className="test-note" data-testid="paths-truncated">{serverText(r.paths_truncated.reason, names)}</p>}
  </section>;
}

function Described({ test, journeys, names, onFollow, onOpenWorkload, onTest }: Omit<TestResultsProps, "test"> & { test: DesignTest }) {
  const { result: r, simulation, loadError } = test;
  const nameOf = (id: string) => journeys.find((j) => j.id === id)?.name ?? id;
  const fallbackOf = (id: string) => journeys.find((j) => j.id === id)?.fallback?.path ?? [];
  const stepName = (step: string) => step.split("|").map(names).join(" or ");
  const rows = [
    ...r.journeys.map((flow) => ({ flow, name: nameOf(flow.JourneyID), nodes: journeys.find((j) => j.id === flow.JourneyID)?.path ?? [], fallback: false })),
    ...(r.journey_fallbacks ?? []).map((flow) => ({ flow, name: `${nameOf(flow.JourneyID)}, fallback`, nodes: fallbackOf(flow.JourneyID), fallback: true })),
  ];
  if (rows.length === 0) return <section aria-labelledby="test-described" data-testid="test-described">
    <h3 id="test-described">Traffic you described</h3>
    <p>None yet. Add a traffic path to check load, response time and ports.</p>
    <button onClick={() => onOpenWorkload("paths")}>Describe traffic</button>
  </section>;
  const missingRate = journeys.filter((j) => j.peak_rps === undefined);
  return <section aria-labelledby="test-described" data-testid="test-described">
    <h3 id="test-described">Traffic you described</h3>
    <ul className="test-plain">
      {rows.map(({ flow, name, nodes, fallback }, i) => {
        const latency = fallback ? undefined : simulation?.latency?.find((l) => l.journey_id === flow.JourneyID)?.result;
        const note = lookupNote(r, flow, fallback);
        const reason = note ? serverText(note, names) : journeyReason(flow, names);
        // A fallback has the name of its own traffic path in the results, so it is played as a path of its own.
        const id = fallback ? FLOW_CHECK_JOURNEY_ID : flow.JourneyID;
        // The server stops at the first step that does not get through.
        const reached = flow.Hops?.at(-1)?.GroupIndex ?? 0;
        const rest = flow.Flows ? [] : nodes.slice(reached + 1).map((_, n) => nodes.slice(reached + n, reached + n + 2).map(stepName).join(" → "));
        return <li key={i} data-testid={fallback ? undefined : `journey-${flow.JourneyID}`} data-status={flow.NotAssessable || note ? "unknown" : flow.Flows ? "flows" : "stopped"}>
          <strong>{name}</strong>
          <div className="test-journey-answer"><Answer words={note ? connectionWords("could_not_check") : journeyWords(flow)} />{reason && <p>{reason}</p>}</div>
          <p className="test-note">{nodes.map(stepName).join(" → ")}</p>
          <div className="button-row">
            {!!flow.Hops?.length && <button className="quiet-action" aria-label={`Follow ${name}`} data-testid="follow-traffic" data-journey={flow.JourneyID} onClick={() => onFollow({ id, name, nodes, flow: fallback ? { ...flow, JourneyID: id } : flow })}>Follow</button>}
            <details className="test-more"><summary>Steps and response time</summary>
              <StepAnswers flow={flow} names={names} rest={rest} />
              {latency && <Latency result={latency} labelForNode={names} />}
              <Details value={flow} />
            </details>
          </div>
        </li>;
      })}
    </ul>
    {simulation ? <div className="test-load" data-testid="test-load">
      <ComponentLoads journeys={journeys} flowDetail={simulation.flow_detail ?? []} load={simulation.load} labelForNode={names} />
      {missingRate.length > 0 && <button onClick={() => onOpenWorkload("paths")}>Add requests per second</button>}
      <CapacityNote capacity={simulation.capacity} noFault labelForNode={names} onSetCapacity={() => onOpenWorkload("capacity")} />
    </div>
      : loadError ? <div className="test-failure" role="alert"><strong>Load and response time: couldn't check just now</strong><p>{loadError.message}</p><button onClick={onTest}>Retry</button>{loadError.details && <Details value={loadError.details} />}</div>
      : r.version_number < 1 ? <p className="test-note">Load and response time need the missing parts listed above.</p>
      : <p className="test-note">Working out load and response time…</p>}
  </section>;
}
