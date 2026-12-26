import { useState } from "react";
import type { AnswersState, MarkCount } from "./connectionAnswers";
import { NOT_CHECKED_NOW } from "./connectionWords";

const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

// The line under the canvas: how much is drawn and how many arrows need a look. Each count goes to its first arrow,
// and to the next one with every further click.
export function ConnectionCounts({ services, connections, state, marks, nameOf, onShow, onOpen, onRetry }: {
  services: number;
  /** Null after a test: the answer beside the drawing counts the connections, also those the drawing does not show. */
  connections: number | null;
  state: AnswersState;
  marks: MarkCount[];
  nameOf: (edgeID: string) => string;
  onShow: (edgeID: string) => void;
  onOpen: (edgeID: string) => void;
  onRetry: () => void;
}) {
  const [at, setAt] = useState<{ kind: string; id: string } | null>(null);
  const showing = marks.find((m) => m.kind === at?.kind);
  const index = showing && at ? showing.ids.indexOf(at.id) : -1;
  const next = (mark: MarkCount) => {
    const id = mark.ids[at?.kind === mark.kind ? (mark.ids.indexOf(at.id) + 1) % mark.ids.length : 0];
    setAt({ kind: mark.kind, id });
    onShow(id);
  };
  return <span className="canvas-count" data-testid="canvas-count">
    {showing && index >= 0 && <span className="canvas-count-at" role="status"><span>{showing.ids.length > 1 && `${index + 1} of ${showing.ids.length}: `}{nameOf(showing.ids[index])}</span>
      <button onClick={() => onOpen(showing.ids[index])}>Open</button></span>}
    <span>{count(services, "service", "services")}{connections !== null && ` · ${count(connections, "connection", "connections")}`}</span>
    {connections !== null && connections > 0 && state === "checking" && <span> · Checking…</span>}
    {connections !== null && connections > 0 && state === "failed" && <span role="alert"> · {NOT_CHECKED_NOW} <button onClick={onRetry}>Retry</button></span>}
    {state === "ready" && marks.map((mark) => <span key={mark.kind}> · <button data-kind={mark.kind} aria-pressed={showing === mark && index >= 0} title="Show the next one on the canvas" onClick={() => next(mark)}>{mark.text}</button></span>)}
  </span>;
}
