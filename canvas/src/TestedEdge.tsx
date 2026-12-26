import { BaseEdge, EdgeLabelRenderer, MarkerType, type Edge, type EdgeProps } from "@xyflow/react";
import type { DesignTestResponse } from "./api";
import { AnswerMark } from "./AnswerMark";
import type { ConnectionTone, ConnectionWords } from "./connectionWords";
import { routeOr } from "./drawnArrows";
import { NOT_CHECKED, shortWords } from "./toFix";
import type { CanvasEdgeData } from "./types";

type Tested = CanvasEdgeData & { tested?: { words: ConnectionWords; accepted?: boolean; selected: boolean } };

const COLOR: Record<ConnectionTone, string> = { ok: "var(--success-ink)", warn: "var(--warning-ink)", bad: "var(--danger-ink)", unknown: "var(--muted)", neutral: "var(--subtle)" };
// An arrow that does not say traffic flows along it: the server left it out of the test.
const NO_TRAFFIC: ConnectionWords = { text: "No traffic", tone: "neutral" };

// An arrow after a test: the colour, the mark and one short word for the server's answer. The meaning it was drawn
// with is not shown here, so that the two are never mixed up.
export function TestedEdge(props: EdgeProps<Edge<Tested>>) {
  const { path, wordsAt: { x, y } } = routeOr(props.data!.route, props);
  const { words, accepted, selected } = props.data!.tested!;
  return <>
    {selected && <path d={path} className="tested-halo" />}
    <BaseEdge id={props.id} path={path} markerEnd={props.markerEnd} style={props.style} interactionWidth={24} />
    <EdgeLabelRenderer><span className="tested-chip" data-tone={words.tone} data-selected={selected} data-edge={props.id} data-testid={`arrow-answer-${props.id}`} style={{ transform: `translate(-50%, -50%) translate(${x}px, ${y}px)` }}>
      <AnswerMark tone={words.tone} accepted={accepted} /><span>{words.text}</span></span></EdgeLabelRenderer>
  </>;
}

// Gives every arrow of the design the server's answer for it, or says that it has none. drawn: the arrows a person drew,
// as against the ones the page adds to show where traffic starts.
export function withAnswers(edges: Edge<CanvasEdgeData>[], r: DesignTestResponse, selected: string | null, names: (id: string) => string, drawn: (edgeID: string) => boolean): Edge<CanvasEdgeData>[] {
  const words = new Map<string, ConnectionWords>([
    ...r.not_checked_as_traffic.map((a) => [a.edge_id, NO_TRAFFIC] as const),
    ...r.connections.map((c) => [c.edge_id, shortWords(c)] as const),
  ]);
  const accepted = new Set(r.connections.filter((c) => c.accepted).map((c) => c.edge_id));
  return edges.map((edge) => {
    if (!drawn(edge.id)) return edge;
    const w = words.get(edge.id) ?? NOT_CHECKED; // the server says nothing about it, such as an entry of a route table
    const on = edge.id === selected, color = COLOR[w.tone];
    return { ...edge, type: "tested", label: undefined, ariaRole: "button", ariaLabel: `${names(edge.source)} → ${names(edge.target)}: ${w.text}`,
      markerEnd: { type: MarkerType.ArrowClosed, color, width: 16, height: 16 },
      style: { stroke: color, strokeWidth: 2, strokeDasharray: w.tone === "ok" ? undefined : "6 4" },
      data: { ...edge.data!, tested: { words: w, accepted: accepted.has(edge.id), selected: on } } };
  });
}
