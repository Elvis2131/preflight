import { BaseEdge, EdgeLabelRenderer, getSmoothStepPath, type Edge, type EdgeProps } from "@xyflow/react";
import type { CanvasEdgeData } from "./types";
import { StatusIcon, type StatusShape } from "./StatusMark";
import type { MarkKind } from "./connectionAnswers";
import { ARROW_RADIUS } from "./arrowLabels";

const SHAPES: Partial<Record<MarkKind, StatusShape>> = { warning: "warn", refused: "bad", accepted: "accepted" };

export function TrafficEdge(props: EdgeProps<Edge<CanvasEdgeData>>) {
  const [path, x, y] = getSmoothStepPath({ ...props, borderRadius: ARROW_RADIUS });
  const { traffic: frame, mark, labelAt } = props.data ?? {};
  // A packet is shown in the middle of the arrow, and the step it is on goes with it.
  const label = !frame?.active && labelAt || { x, y };
  const labelY = props.id === "traffic-display:dns-lookup" ? y - 48 : frame?.active ? y - 22 : label.y;
  return <>
    <BaseEdge id={props.id} path={path} markerEnd={props.markerEnd} style={props.style} interactionWidth={24} />
    {props.label && <EdgeLabelRenderer><span className="arrow-label" data-edge={props.id} style={{ transform: `translate(-50%, -50%) translate(${label.x}px, ${labelY}px)` }}>{props.label}</span></EdgeLabelRenderer>}
    {mark && <EdgeLabelRenderer><span className="arrow-mark" data-kind={mark.kind} data-edge={props.id} role="img" aria-label={mark.name} title={mark.name}
      style={{ transform: `translate(-50%, 0) translate(${label.x}px, ${label.y + 14}px)` }}>
      {SHAPES[mark.kind] && <StatusIcon shape={SHAPES[mark.kind]!} />}{mark.text}
    </span></EdgeLabelRenderer>}
    {frame?.active && (frame.kind === "dns" || frame.allowed ? <circle key={frame.packetKey} r={6} fill={frame.kind === "dns" ? "var(--cyan-ink)" : "var(--purple-ink)"} stroke="white" strokeWidth={2}
      className={`traffic-packet${frame.reducedMotion ? " traffic-packet-static" : ""}`} data-testid="traffic-packet"
      data-traffic-kind={frame.kind ?? "assessed"}
      style={{ offsetPath: `path('${path}')`, offsetDistance: frame.reducedMotion ? "50%" : undefined, animationDuration: `${frame.duration}ms`, animationPlayState: frame.playing ? "running" : "paused" }} />
      : frame.unchecked ? <g transform={`translate(${x}, ${y})`} className="traffic-stop-marker" data-testid="traffic-unchecked-marker" aria-label="This hop could not be checked">
        <circle r={10} fill="var(--surface-soft)" stroke="var(--muted)" strokeWidth={2} strokeDasharray="3 2" />
        <text textAnchor="middle" dominantBaseline="central" fontSize={12} fontWeight={700} fill="var(--muted)">?</text>
      </g>
      : <g transform={`translate(${x}, ${y})`} className="traffic-stop-marker" data-testid="traffic-stop-marker" aria-label="This hop did not pass">
        <circle r={10} fill="var(--warning-soft)" stroke="var(--warning-ink)" strokeWidth={2} />
        <path d="M -3 -3 L 3 3 M -3 3 L 3 -3" stroke="var(--warning-ink)" strokeWidth={2} />
      </g>)}
  </>;
}
