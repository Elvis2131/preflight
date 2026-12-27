import { BaseEdge, type Edge, type EdgeProps } from "@xyflow/react";
import type { CanvasEdgeData } from "./types";
import { ArrowWords } from "./ArrowWords";
import { routeOr } from "./drawnArrows";
import { LiveOnArrow, liveHead, liveStyle } from "./LiveArrow";
import { useLiveArrow } from "./useLiveTraffic";
import { usePointedAt } from "./usePointedAt";

// The box for the people outside, which is only on the drawing. The server calls it "internet".
export const INTERNET_DISPLAY_ID = "traffic-display:internet";

export function TrafficEdge(props: EdgeProps<Edge<CanvasEdgeData>>) {
  const { traffic: frame, mark, says, route } = props.data ?? {};
  const { path, middle: { x, y }, wordsAt } = routeOr(route, props);
  const { line, pointed } = usePointedAt();
  const live = useLiveArrow(props.source === INTERNET_DISPLAY_ID ? "internet" : props.source, props.target), is = live.look?.is;
  return <>
    <g ref={line} data-live={is}><BaseEdge id={props.id} path={path} markerEnd={liveHead(is) ?? props.markerEnd} style={{ ...props.style, ...liveStyle(is) }} interactionWidth={24} /></g>
    <ArrowWords id={props.id} at={wordsAt} says={says} words={typeof props.label === "string" ? props.label : undefined} asked={pointed || !!props.selected} behind={is === "aside" || Number(props.style?.opacity ?? 1) < 1} mark={mark} />
    <LiveOnArrow path={path} view={live} />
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
