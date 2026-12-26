import { useEffect, useEffectEvent, useId, useRef, useState } from "react";
import type { Node } from "@xyflow/react";
import type { ConnectionCheck, ConnectionEvidence, DerivedConnection } from "./api";
import type { CanvasDocument, CanvasNodeData } from "./types";
import { labelForService } from "./awsIcons";
import { Accepting, type AcceptingActions } from "./AcceptWarning";
import { EVERY_MEANING, GENERAL_TRAFFIC, connectionChoices, explainOnce, inTwoSteps, meaningKey, requestOpener, worksAsDrawn, type ArrowMeaning, type ConnectionChoice } from "./connectionChoices";
import { NOT_CHECKED_NOW, connectionWords } from "./connectionWords";
import { statedValues, stateValue, type StatedSettings } from "./statedSettings";
import { SettingSelect } from "./SettingSelect";
import { namesIn, plainDate, plainDates } from "./simulationLabels";
import { PageLink } from "./PageLink";
import { pageWords, providerOf } from "./sourcePages";
import { StatusPill } from "./StatusMark";
import { useOneConnection } from "./useConnectionAnswers";
import { useServiceCatalog } from "./useServiceCatalog";

// Where the arrow is on the screen: left and right are the outer edges of the two services it joins.
export interface CardAnchor { x: number; y: number; left?: number; right?: number }

interface Props extends AcceptingActions {
  doc: CanvasDocument;
  sessionID: string;
  nodes: Node<CanvasNodeData>[];
  // meaning is what the arrow says today. A new arrow has none.
  edge: { id: string; from: string; to: string; meaning?: ArrowMeaning };
  labelForNode: (id: string) => string;
  anchor: CardAnchor;
  privateWay?: React.ReactNode; // what the server says about reaching the service of this arrow without the internet
  onChoose: (meaning: ArrowMeaning) => void;
  onSettings: (nodeID: string, settings: StatedSettings) => void;
  onDelete: () => void;
  onClose: () => void;
}

// Longer than this without an answer, and the card says that it is being checked.
const PATIENCE_MS = 700;

// ConnectionPicker asks the server about one arrow. A new one that works is drawn at once. The card opens for an arrow
// that is there already, and for a new one when the server has something to say about it.
export function ConnectionPicker(props: Props) {
  const { edge, nodes, onChoose } = props;
  const asked = useOneConnection(props.doc, edge, props.sessionID), { state, options } = asked;
  // Once it is open it stays, also when a setting that is chosen in it makes the arrow work.
  const [open, setOpen] = useState(!!edge.meaning);
  const service = (id: string) => nodes.find((n) => n.id === id)?.data.serviceID;
  const works = !open && state === "ready" && worksAsDrawn(options, service(edge.from) === service(edge.to));
  if (!open && !works && state !== "checking") setOpen(true);
  const draw = useEffectEvent(() => onChoose({ edge_type: "routes_to" }));
  useEffect(() => { if (works) draw(); }, [works]);
  useEffect(() => {
    const timer = setTimeout(() => setOpen(true), PATIENCE_MS);
    return () => clearTimeout(timer);
  }, []);
  return open ? <ConnectionCard {...props} asked={asked} /> : null;
}

// The card for one arrow: what the server says about it, what it can mean, and what would settle it. It shows the
// server's answers in the server's order and never refuses to draw.
function ConnectionCard(props: Props & { asked: ReturnType<typeof useOneConnection> }) {
  const { edge, nodes, labelForNode, onChoose, onClose } = props;
  const dialog = useDialogAt(props.anchor);
  const title = useRef<HTMLHeadingElement>(null);

  const { state, answer, options, refresh, retry } = props.asked;
  const source = labelForNode(edge.from), target = labelForNode(edge.to);
  // The server's text can name a component by its id. People see the name on the drawing, or the service's.
  const words = (text: string) => namesIn(plainDates(text), (id) => labelForNode(id) === id && id.startsWith("aws_") ? labelForService(id) : labelForNode(id));
  const check = answer?.check;
  const choices = connectionChoices(options ?? (state === "checking" ? [] : EVERY_MEANING), { source, target, opener: requestOpener(check) }, edge.meaning);
  const drawn = !!edge.meaning;

  // Start on the first suggestion. With a warning to read first, start above it.
  const settled = state !== "checking";
  const suggested = choices.suggested.length > 0;
  useEffect(() => {
    if (!settled || !dialog.current || dialog.current.contains(document.activeElement) && document.activeElement !== dialog.current && document.activeElement !== title.current) return;
    const first = !drawn && suggested ? dialog.current.querySelector<HTMLElement>("[data-connection-type]") : null;
    (first ?? title.current)?.focus({ preventScroll: true });
  }, [dialog, settled, drawn, suggested]);

  const checking = state === "checking";
  const [touched, setTouched] = useState<string[]>([]);
  const settings = <Settings touched={touched} onTouch={(id) => setTouched((t) => [...t, id])} nodes={nodes} edge={answer?.call ?? edge} check={check} labelForNode={labelForNode} onSettings={props.onSettings} />;
  const failed = state === "failed" || settled && !answer;
  const tone = check && connectionWords(check.verdict).tone;
  return <dialog ref={dialog} className="connection-picker" aria-labelledby="connection-picker-title" onCancel={onClose}
    onClick={(event) => {
      if (event.target !== event.currentTarget) return;
      const box = event.currentTarget.getBoundingClientRect();
      if (event.clientX < box.left || event.clientX > box.right || event.clientY < box.top || event.clientY > box.bottom) onClose();
    }}>
    <div className="connection-picker-heading"><div><span className="eyebrow">{drawn ? "CONNECTION" : "NEW CONNECTION"}</span>
      <h2 id="connection-picker-title" ref={title} tabIndex={-1}>{source} <span aria-hidden>→</span><span className="visually-hidden">to</span> {target}</h2></div>
      <button className="icon-action quiet-action" aria-label={drawn ? "Close connection" : "Cancel connection"} onClick={onClose}>×</button>
    </div>
    {drawn && props.privateWay}
    <div className="connection-answer" role="status" aria-busy={checking} data-testid="connection-answer">
      {checking && !answer && <StatusPill text="Checking…" />}
      {failed && <><StatusPill text={NOT_CHECKED_NOW} />
        <p>The server did not answer. {drawn ? "The connection stays as it is." : "You can draw the connection anyway."}</p>
        <button onClick={retry}>Retry</button></>}
      {answer && (drawn || touched.length > 0 || check!.verdict !== "possible") && <Answer answer={answer} checking={checking} words={words} drawn={drawn} settings={settings} />}
    </div>
    {drawn
      ? <>
        <MeaningSelect choices={choices} current={meaningKey(edge.meaning!)} source={source} target={target} onChoose={onChoose} />
        {answer && settled && (answer.check.verdict === "not_supported"
          ? <p className="connection-not-acceptable">{providerOf(answer.check.evidence?.[0]?.url ?? "") ?? "The provider"} documents that this does not work, so there is no risk to accept. Change what the arrow means, a setting, or the services it joins.</p>
          : <div className="connection-actions button-row"><Accepting {...props} answer={answer} onChanged={refresh} /></div>)}
        <div className="connection-picker-footer"><button className="danger-action" onClick={props.onDelete}>Delete connection</button><span>Changes are saved as you make them.</span></div>
      </>
      : (settled || choices.others.length > 0) && <>
        <Choices choices={choices} banner={check?.verdict} words={words} source={source} target={target} onChoose={onChoose} warned={!suggested && (tone === "warn" || tone === "bad")} />
        <div className="connection-picker-footer">{[...choices.suggested, ...choices.others].some((c) => c.title === GENERAL_TRAFFIC) && `Not sure? Pick "${GENERAL_TRAFFIC}". You can change it later. `}Esc to cancel.</div>
      </>}
  </dialog>;
}

// useDialogAt opens the dialog beside the arrow, and beside both services when there is room, so that they stay in
// view. All of it stays on screen while its content grows and shrinks.
function useDialogAt({ x, y, left = x, right = x }: CardAnchor) {
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const element = dialog.current!, before = document.activeElement;
    element.showModal();
    return () => { element.close(); (before as HTMLElement | null)?.focus({ preventScroll: true }); };
  }, []);
  useEffect(() => {
    const element = dialog.current!;
    const position = () => {
      const box = element.getBoundingClientRect();
      const fits = [right + 16, left - 16 - box.width].find((at) => at >= 12 && at + box.width <= window.innerWidth - 12);
      element.style.left = `${fits ?? Math.max(12, Math.min(x + 16, window.innerWidth - box.width - 12))}px`;
      element.style.top = `${Math.max(12, Math.min(y - 30, window.innerHeight - box.height - 12))}px`;
    };
    position();
    const watch = new ResizeObserver(position);
    watch.observe(element);
    window.addEventListener("resize", position);
    return () => { watch.disconnect(); window.removeEventListener("resize", position); };
  }, [x, y, left, right]);
  return dialog;
}

// Answer is the server's answer in full: the words, why, what it needs, what to do about it, and the pages it is from.
// While the next answer is on its way the card keeps its shape, but no longer says what the last one was.
function Answer({ answer, checking, words, drawn, settings }: { answer: DerivedConnection; checking: boolean; words: (text: string) => string; drawn: boolean; settings: React.ReactNode }) {
  const { check, accepted } = answer;
  const ways = check.ways ?? [];
  const pages = check.evidence ?? [];
  return <div className="connection-explained" data-tone={checking ? "unknown" : connectionWords(check.verdict).tone} data-verdict={checking ? undefined : check.verdict}>
    {checking ? <StatusPill text="Checking…" /> : <StatusPill status={check.verdict} acceptedBy={accepted?.accepted_by} />}
    {ways.length > 1 ? <>
      <p>There are {ways.length} documented ways:</p>
      <ul className="connection-ways">{ways.map((way, i) => <li key={i}>{words(way.summary)}
        {way.only_if && <small>{words(way.only_if)}</small>}
        <Needs conditions={way.conditions} words={words} />
      </li>)}</ul>
    </> : <p>{words(check.reason)}</p>}
    {ways.length <= 1 && <Needs conditions={check.conditions} words={words} />}
    {check.fix && <p><strong>What to do.</strong> {words(check.fix)}</p>}
    {drawn && check.hint && <Hint verdict={check.verdict} text={words(check.hint)} />}
    {settings}
    <Pages pages={pages} checked={check.checked ?? pages[0]?.checked} />
  </div>;
}

// What else could settle the answer stands with it. When the arrow already makes sense, its other uses wait to be asked for.
function Hint({ verdict, text }: { verdict: string; text: string }) {
  return verdict === "possible" ? <details className="other-uses"><summary>Other uses of this arrow</summary><p>{text}</p></details> : <p>{text}</p>;
}

function Needs({ conditions, words }: { conditions?: string[]; words: (text: string) => string }) {
  if (!conditions?.length) return null;
  return <div className="connection-needs"><strong>What it needs</strong><ul>{conditions.map((c) => <li key={c}>{words(c)}</li>)}</ul></div>;
}

// The first page is in view. The rest, and what each one says, open on request.
export function Pages({ pages, checked }: { pages: ConnectionEvidence[]; checked?: string }) {
  if (pages.length === 0) return null;
  return <div className="connection-pages button-row">
    <PageLink href={pages[0].url}>{pageWords(pages[0].url)}</PageLink>
    <details><summary>Why: what {pages.length === 1 ? "the page says" : `the ${pages.length} pages say`}</summary>
      <ul>{pages.map((page) => <li key={page.url + page.quote}>“{page.quote}”
        <div className="button-row test-note"><PageLink href={page.url}>{pageWords(page.url)}</PageLink>Checked {plainDate(page.checked)}</div></li>)}</ul>
    </details>
    {checked && <span>Checked {plainDate(checked)}</span>}
  </div>;
}

// Settings that could change the answer: the ones the server asks for, and what the design states for an answer that
// is not a yes. One that was touched here stays, so that it can be changed back.
function Settings({ nodes, edge, check, touched, onTouch, labelForNode, onSettings }: Pick<Props, "nodes" | "labelForNode" | "onSettings"> & {
  edge: { from: string; to: string }; check?: ConnectionCheck; touched: string[]; onTouch: (id: string) => void;
}) {
  const { entries } = useServiceCatalog();
  const missing = check?.missing_settings ?? [];
  const settle = check && check.verdict !== "possible" && check.verdict !== "not_traffic";
  const shown = [...new Set([edge.from, edge.to])].flatMap((id) => {
    const node = nodes.find((n) => n.id === id);
    if (!node) return [];
    const asked = missing.filter((m) => id === (m.end === "source" ? edge.from : edge.to));
    const known = entries.find((e) => e.resource_type === node.data.serviceID)?.settings?.filter((o) => !o.in_capability) ?? []; // those say nothing about a connection
    return [...known, ...asked.filter((m) => !known.some((o) => o.key === m.key)).map(({ key, label, values }) => ({ key, label, values, sizing_field: undefined }))]
      .map((option) => ({ option, node, asked: asked.find((m) => m.key === option.key), stated: statedValues(node.data, option), id: `${id}:${option.key}` }))
      .filter((s) => s.asked || touched.includes(s.id) || settle && s.stated.length > 0);
  });
  if (shown.length === 0) return null;
  return <div className="connection-settle">
    <strong>Settings that decide the answer</strong>
    {shown.map(({ option, node, asked, stated, id }) => <SettingSelect key={id} label={`${option.label} of ${labelForNode(node.id)}`} stated={stated} values={asked?.values ?? option.values}
      onChange={(value) => { onTouch(id); onSettings(node.id, stateValue(node.data, option, value)); }} />)}
  </div>;
}

function Choices({ choices, banner, words, source, target, onChoose, warned }: {
  choices: ReturnType<typeof connectionChoices>; banner?: string; words: (text: string) => string; source: string; target: string;
  onChoose: (meaning: ArrowMeaning) => void; warned: boolean;
}) {
  const id = useId();
  const { first, more } = inTwoSteps(choices);
  const list = (items: ConnectionChoice[]) => explainOnce(items).map((group) => <ChoiceGroup key={group.choices[0].key} group={group} banner={banner} words={words} onChoose={onChoose} />);
  return <div className="connection-options" role="group" aria-labelledby={id}>
    <h3 id={id}>{warned && "Draw it anyway. "}What goes from {source} to {target}?</h3>
    {list(first)}
    {more.length > 0 && <details className="connection-more"><summary>More types</summary>{list(more)}</details>}
  </div>;
}

function ChoiceGroup({ group, banner, words, onChoose }: { group: ReturnType<typeof explainOnce>[number]; banner?: string; words: (text: string) => string; onChoose: (meaning: ArrowMeaning) => void }) {
  const id = useId();
  const { verdict } = group.choices[0].option;
  // What the banner above already says is not said again for every choice.
  const explained = !!group.reason && (verdict !== banner || verdict === "possible");
  const reason = explained && <>
    {verdict !== "not_traffic" && <StatusPill status={verdict} />}
    <span className="connection-reason">{words(group.reason!)}</span>
  </>;
  // One choice carries its own reason. Several with the same reason are listed under it.
  const alone = group.choices.length === 1;
  return <div className="connection-group">
    {explained && !alone && <div className="connection-group-reason" id={id}>{reason}<Needs conditions={group.conditions} words={words} /></div>}
    {group.choices.map(({ key, title, option }) => <button key={key} className="connection-option row-action" data-connection-type={option.edge_type} data-purpose={option.purpose}
      aria-describedby={explained ? id : undefined} onClick={() => onChoose({ edge_type: option.edge_type, purpose: option.purpose })}>
      {title}{alone && explained && <small id={id}>{reason}{group.conditions.length > 0 && <span className="connection-reason">Needs: {group.conditions.map(words).join(" ")}</span>}</small>}
    </button>)}
  </div>;
}

function MeaningSelect({ choices, current, source, target, onChoose }: { choices: ReturnType<typeof connectionChoices>; current: string; source: string; target: string; onChoose: (meaning: ArrowMeaning) => void }) {
  const id = useId();
  const all = [...choices.suggested, ...choices.others, ...choices.sameAgain];
  const group = (label: string, items: ConnectionChoice[]) => items.length > 0 && <optgroup label={label}>{items.map(({ key, title, option }) => <option key={key} value={key}>
    {title}{key !== current && option.verdict && option.verdict !== "possible" && option.verdict !== "not_traffic" ? ` · ${connectionWords(option.verdict).text}` : ""}</option>)}</optgroup>;
  return <div className="setting-select connection-meaning">
    <label htmlFor={id}>What goes from {source} to {target}?</label>
    <select id={id} data-testid="connection-meaning" value={current} onChange={(e) => {
      const { edge_type, purpose } = all.find((c) => c.key === e.target.value)!.option;
      onChoose({ edge_type, purpose });
    }}>
      {group("Documented", choices.suggested)}
      {group(choices.suggested.length ? "Other types" : "Types", choices.others)}
      {group("More types", choices.sameAgain)}
    </select>
  </div>;
}
