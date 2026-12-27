import type { CSSProperties } from "react";
import type { ArrowIs } from "./liveFeed";
import type { ArrowView } from "./liveStore";
import { HOP_STATUS_LABEL } from "./journeyLive";

// What the traffic of the local environment does to an arrow: its colour, its mark and the dots on it. A colour never stands
// alone: a step that passed, one that failed and one that cannot be seen here each have a mark of their own.

const INK: Record<ArrowIs, string | undefined> = { flowed: "var(--success-ink)", passed: "var(--success-ink)", failing: "var(--danger-ink)", unseen: "var(--muted)", not_reached: "var(--subtle)", running: "var(--accent)", aside: undefined };
const STYLE: Record<ArrowIs, CSSProperties> = {
  flowed: { strokeWidth: 2 }, passed: { strokeWidth: 2.2 }, failing: { strokeWidth: 2.2 }, running: { strokeWidth: 2.2 },
  unseen: { strokeWidth: 2, strokeDasharray: "0.1 5", strokeLinecap: "round" }, not_reached: { strokeWidth: 1.7, strokeDasharray: "6 5", opacity: .55 }, aside: { opacity: .35 },
};
export const liveStyle = (is?: ArrowIs): CSSProperties | undefined => is && { ...STYLE[is], ...(INK[is] && { stroke: INK[is], ...(is === "unseen" ? {} : { strokeDasharray: STYLE[is].strokeDasharray }) }) };
export const liveHead = (is?: ArrowIs) => is && INK[is] && `url(#live-head-${is})`;

// The arrowheads in these colours, once for the drawing.
export function LiveHeads() {
  return <svg className="live-heads" aria-hidden><defs>{Object.entries(INK).map(([is, ink]) => ink && <marker key={is} id={`live-head-${is}`} viewBox="-10 -10 20 20" markerWidth={15} markerHeight={15} orient="auto-start-reverse" refX={0} refY={0}>
    <polyline points="-5,-4 0,0 -5,4 -5,-4" strokeLinecap="round" strokeLinejoin="round" style={{ stroke: ink, fill: ink, strokeWidth: 1 }} />
  </marker>)}</defs></svg>;
}

const MARKS: Partial<Record<ArrowIs, { kind: string; name: string; soft: string; sign: React.ReactNode }>> = {
  passed: { kind: "passed", name: HOP_STATUS_LABEL.passed, soft: "var(--success-soft)", sign: <path d="M-3.4 .2l2.3 2.3L3.4-2.4" /> },
  failing: { kind: "failed", name: HOP_STATUS_LABEL.failed, soft: "var(--danger-soft)", sign: <path d="M-3-3L3 3M-3 3L3-3" /> },
  unseen: { kind: "unseen", name: HOP_STATUS_LABEL.cant_test_locally, soft: "var(--surface-soft)", sign: <text textAnchor="middle" dominantBaseline="central" fontSize={11} fontWeight={700}>?</text> },
};

export function LiveOnArrow({ path, view }: { path: string; view: ArrowView }) {
  const mark = view.look && MARKS[view.look.is], along = { offsetPath: `path('${path}')` };
  return <>
    {view.lit && <path d={path} className="live-lit" data-testid="live-lit" />}
    {view.waits && <circle r={5} className="live-dot live-dot-waits" data-testid="live-dot-waits" style={along} />}
    {view.dots.map((d) => <circle key={d.id} r={d.big ? 7 : 5} className="live-dot" data-failed={d.failed || undefined} data-testid="live-dot" style={{ ...along, animationDuration: `${d.ms}ms` }} />)}
    {mark && <g className="live-mark" data-kind={mark.kind} data-testid="live-mark" role="img" aria-label={[mark.name, view.look!.why].filter(Boolean).join(": ")} style={along}>
      <title>{[mark.name, view.look!.why].filter(Boolean).join(": ")}</title>
      <circle r={8.5} fill={mark.soft} />{mark.sign}
    </g>}
  </>;
}
