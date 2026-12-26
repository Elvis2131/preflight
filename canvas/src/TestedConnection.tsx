import { Fragment, useEffect, useRef, type ReactNode } from "react";
import { Accepting, type AcceptingActions } from "./AcceptWarning";
import type { CheckedConnection, ConnectionEvidence, DerivedConnection, DesignProblem, MissingSetting } from "./api";
import { Answer, TwoAnswers } from "./AnswerMark";
import { Details } from "./Details";
import { connectionReason, endsOf, portText, serverText } from "./designTest";
import { PageLink } from "./PageLink";
import { OtherWays, RepairControl, type RepairActions } from "./RepairControl";
import { plainDate } from "./simulationLabels";
import { pagesWords, pageWords } from "./sourcePages";
import { shortWords, type ToFix } from "./toFix";

export interface ConnectionContext extends AcceptingActions, RepairActions {
  names: (id: string) => string;
  typeName: (edgeID: string) => string | undefined;
  // The arrows the canvas shows. Network settings are part of the design and have none.
  shownEdges: Set<string>;
  selectedEdge: string | null;
  // Somebody picked that arrow, rather than the test having opened the first answer.
  picked: boolean;
  onSelectEdge: (edgeID: string | null) => void;
  // What the server says about the arrow as it is drawn, which is what a warning is accepted for.
  drawnAnswer: (edgeID: string) => DerivedConnection | undefined;
  // How the call of an arrow could reach its service without the internet, when it has a way out already.
  privateWay?: (edgeID: string) => ReactNode;
}

// One connection: its name and one word. Pressed, it says why in a sentence and offers what puts it right. All that is
// known besides stands under one fold.
export function TestedConnection({ c, rows, advice = [], ...p }: { c: CheckedConnection; rows: ToFix[]; advice?: DesignProblem[] } & ConnectionContext) {
  const { names } = p, open = p.selectedEdge === c.edge_id;
  const row = useRef<HTMLLIElement>(null);
  useEffect(() => { if (open && p.picked) row.current?.scrollIntoView({ block: "nearest" }); }, [open, p.picked]);
  const body = `connection-body-${c.edge_id}`, why = connectionReason(c, names);
  const mine = rows.filter((r) => r.arrows.includes(c.edge_id));
  return <li ref={row} className="test-row" data-open={open} data-testid={`connection-${c.edge_id}`} data-status={c.status}>
    <button className="test-row-head row-action" aria-expanded={open} aria-controls={body} onClick={() => p.onSelectEdge(open ? null : c.edge_id)}>
      <span className="test-row-name">{names(c.from)} → {names(c.to)}</span>
      <Answer words={shortWords(c)} accepted={!!c.accepted} />
    </button>
    {open && <div className="test-row-body" id={body}>
      <p className="test-row-why">{why}</p>
      {c.accepted && <p>{c.accepted.accepted_by} accepted this warning on {plainDate(c.accepted.accepted_at)}: {serverText(c.accepted.reason, names)} It is still a warning.</p>}
      {mine.map((r) => <Fragment key={r.id}><RepairControl row={r} {...p} /><OtherWays fixes={r.problem?.fixes.slice(1) ?? []} onFix={p.onFix} /></Fragment>)}
      {/* The call goes past the endpoint it is drawn through. It works, so this is only offered. */}
      {advice.filter((a) => c.call && a.about.includes(c.call.through) && a.arrows.includes(c.edge_id)).map((a) => <OtherWays key={a.id} fixes={a.fixes} onFix={p.onFix} />)}
      <details className="test-more" data-testid="more-about"><summary>More about this</summary><More c={c} why={why} asked={mine.some((r) => r.repair.kind === "port")} onChanged={() => row.current?.querySelector("button")?.focus()} {...p} /></details>
    </div>}
  </li>;
}

const settingOf = (c: CheckedConnection, m: MissingSetting) => m.end === "source" ? endsOf(c).from : endsOf(c).to;

function More({ c, why, asked, onChanged, ...p }: { c: CheckedConnection; why: string; asked: boolean; onChanged: () => void } & ConnectionContext) {
  const { names, drawnAnswer, typeName, shownEdges } = p;
  const type = typeName(c.edge_id), drawn = c.accepted ? undefined : drawnAnswer(c.edge_id);
  const shown = shownEdges.has(c.edge_id), decided = c.port?.missing_settings ?? [];
  return <div className="test-more-body">
    <TwoAnswers check={c.check} network={c.network.answer} networkReason={c.network.reason} names={names} said={why} />
    {c.port && c.port.source !== "unknown" && <p data-testid="connection-port"><strong>Port</strong> {portText(c.port)}</p>}
    {/* The setting that decides the port is asked for first. Somebody who knows the port can say that instead. */}
    {c.port?.source === "unknown" && !asked && decided.length > 0 && <Block title="Or say which port it uses">
      <RepairControl row={{ id: "", tone: "warn", title: "", why: "", arrows: [], button: "Use this port", repair: { kind: "port", connections: [c], suggested: c.port.suggestions?.[0]?.number } }} {...p} />
    </Block>}
    {p.privateWay?.(c.edge_id)}
    {!!c.check?.conditions?.length && <Block title="What it needs"><ul>{c.check.conditions.map((t) => <li key={t}>{serverText(t, names)}</li>)}</ul></Block>}
    {c.check?.hint && <Block title="Other uses of this arrow"><p>{serverText(c.check.hint, names)}</p></Block>}
    {!shown ? <p className="test-note">This connection is part of the network settings, so the canvas has no arrow for it.</p> : type && <p className="test-note">Drawn as “{type}”.</p>}
    <div className="button-row">
      {shown && <button className="quiet-action" onClick={() => p.onOpenConnection(c.edge_id)}>Change this arrow</button>}
      {[...new Set([c.from, c.to, ...[...c.check?.missing_settings ?? [], ...decided].map((m) => settingOf(c, m))])].filter((id) => names(id) !== id)
        .map((id) => <button key={id} className="quiet-action" title={`Settings of ${names(id)}`} onClick={() => p.onOpenSettings(id)}>Settings of {names(id)}</button>)}
      {drawn && <Accepting answer={drawn} onAccept={p.onAccept} onWithdraw={p.onWithdraw} onOpenWorkload={p.onOpenWorkload} onChanged={onChanged} />}
      <Sources evidence={[...(c.check?.evidence ?? []), ...(c.port?.evidence ?? [])]} />
      <Details value={c} />
    </div>
  </div>;
}

function Block({ title, children }: { title: string; children: ReactNode }) {
  return <div className="test-block"><strong>{title}</strong>{children}</div>;
}

// Each page once, with the words it was read for and the day.
export function Sources({ evidence: all }: { evidence: ConnectionEvidence[] }) {
  const evidence = all.filter((e, i) => all.findIndex((o) => o.url === e.url && o.quote === e.quote) === i);
  if (evidence.length === 0) return null;
  return <details className="test-sources"><summary>{pagesWords(evidence)}</summary>
    <ul>{evidence.map((e) => <li key={e.url + e.quote}>
      <q>{e.quote}</q>
      <div className="button-row test-note"><PageLink href={e.url}>{pageWords(e.url)}</PageLink>Checked {plainDate(e.checked)}</div>
    </li>)}</ul></details>;
}
