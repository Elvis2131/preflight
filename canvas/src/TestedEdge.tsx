import { BaseEdge, EdgeLabelRenderer, getSmoothStepPath, MarkerType, type Edge, type EdgeProps } from "@xyflow/react";
import type { DesignTestResponse } from "./api";
import { AnswerMark } from "./AnswerMark";
import { connectionWords, type ConnectionTone, type ConnectionWords } from "./connectionWords";
import { ARROW_RADIUS } from "./arrowLabels";
import type { CanvasEdgeData } from "./types";

type Tested = CanvasEdgeData & { tested?: { words: ConnectionWords; accepted?: boolean; selected: boolean } };

const COLOR: Record<ConnectionTone, string> = { ok: "var(--success-ink)", warn: "var(--warning-ink)", bad: "var(--danger-ink)", unknown: "var(--muted)", neutral: "var(--subtle)" };
// An arrow that does not say traffic flows along it: the server left it out of the test.
const NOT_CHECKED: ConnectionWords = { text: "Not checked as traffic", tone: "neutral" };
// An arrow the server says nothing about, such as an entry of a route table.
const NOT_TESTED: ConnectionWords = { text: "Not part of the test", tone: "neutral" };

// An arrow after a test: the colour, the mark and the words of the server's answer for it. The meaning it was drawn
// with is not shown here, so that the two are never mixed up.
export function TestedEdge(props: EdgeProps<Edge<Tested>>) {
  const [path, middleX, middleY] = getSmoothStepPath({ ...props, borderRadius: ARROW_RADIUS });
  const { x, y } = props.data!.labelAt ?? { x: middleX, y: middleY };
  const { words, accepted, selected } = props.data!.tested!;
  // "Makes sense. Network not checked" and an accepted warning take two lines.
  const lines = words.text.split(/(?<=\.) | (?=\()/);
  return <>
    {selected && <path d={path} className="tested-halo" />}
    <BaseEdge id={props.id} path={path} markerEnd={props.markerEnd} style={props.style} interactionWidth={24} />
    <EdgeLabelRenderer><span className="tested-chip" data-tone={words.tone} data-selected={selected} data-edge={props.id} data-testid={`arrow-answer-${props.id}`}
      title={words === NOT_TESTED ? "The server gave no answer for this arrow." : undefined} style={{ transform: `translate(-50%, -50%) translate(${x}px, ${y}px)` }}>
      <AnswerMark tone={words.tone} accepted={accepted} /><span>{lines.map((l) => <span key={l}>{l}</span>)}</span></span></EdgeLabelRenderer>
  </>;
}

// Gives every arrow of the design the server's answer for it, or says that it has none. drawn: the arrows a person drew,
// as against the ones the page adds to show where traffic starts.
export function withAnswers(edges: Edge<CanvasEdgeData>[], r: DesignTestResponse, selected: string | null, names: (id: string) => string, drawn: (edgeID: string) => boolean): Edge<CanvasEdgeData>[] {
  const words = new Map<string, ConnectionWords>([
    ...r.not_checked_as_traffic.map((a) => [a.edge_id, NOT_CHECKED] as const),
    ...r.connections.map((c) => [c.edge_id, connectionWords(c.status, c.accepted?.accepted_by)] as const),
  ]);
  const accepted = new Set(r.connections.filter((c) => c.accepted).map((c) => c.edge_id));
  return edges.map((edge) => {
    if (!drawn(edge.id)) return edge;
    const w = words.get(edge.id) ?? NOT_TESTED;
    const on = edge.id === selected, color = COLOR[w.tone];
    return { ...edge, type: "tested", label: undefined, ariaRole: "button", ariaLabel: `${names(edge.source)} → ${names(edge.target)}: ${w.text}`,
      markerEnd: { type: MarkerType.ArrowClosed, color, width: 16, height: 16 },
      style: { stroke: color, strokeWidth: 2, strokeDasharray: w.tone === "ok" ? undefined : "6 4" },
      data: { ...edge.data!, tested: { words: w, accepted: accepted.has(edge.id), selected: on } } };
  });
}
