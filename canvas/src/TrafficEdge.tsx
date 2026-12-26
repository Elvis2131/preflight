import { BaseEdge, type Edge, type EdgeProps } from "@xyflow/react";
import type { CanvasEdgeData } from "./types";
import { ArrowWords } from "./ArrowWords";
import { routeOr } from "./drawnArrows";
import { usePointedAt } from "./usePointedAt";

export function TrafficEdge(props: EdgeProps<Edge<CanvasEdgeData>>) {
  const { traffic: frame, mark, says, route } = props.data ?? {};
  const { path, middle: { x, y }, wordsAt } = routeOr(route, props);
  const { line, pointed } = usePointedAt();
  return <>
    <g ref={line}><BaseEdge id={props.id} path={path} markerEnd={props.markerEnd} style={props.style} interactionWidth={24} /></g>
    <ArrowWords id={props.id} at={wordsAt} says={says} words={typeof props.label === "string" ? props.label : undefined} asked={pointed || !!props.selected} behind={Number(props.style?.opacity ?? 1) < 1} mark={mark} />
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
