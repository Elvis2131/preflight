import { useViewport } from "@xyflow/react";
import type { Axis, Marks } from "./snapping";
import "./canvasTools.css";

// The thin lines while something is dragged: what it is level with, and gaps that are the same, with their size. They are
// drawn over the drawing and not in it, so that they stay thin at every zoom.
export function SnapLines({ marks }: { marks: Marks }) {
  const { x, y, zoom } = useViewport();
  const at = (axis: Axis, v: number) => axis === "x" ? v * zoom + x : v * zoom + y;
  // A line at a place of one axis, from and to on the other.
  const line = (axis: Axis, place: number, from: number, to: number) => axis === "x"
    ? `M${at("x", place)} ${at("y", from)}V${at("y", to)}` : `M${at("x", from)} ${at("y", place)}H${at("x", to)}`;
  const size = (key: string, axis: Axis, place: number, from: number, to: number) => {
    const words = String(Math.round(to - from)), w = words.length * 7 + 8, middle = (from + to) / 2;
    if (words === "0") return null;
    const [cx, cy] = axis === "x" ? [at("x", place), at("y", middle)] : [at("x", middle), at("y", place)];
    return <g key={key} transform={`translate(${cx} ${cy})`}><rect x={-w / 2} y={-8} width={w} height={16} rx={4} /><text textAnchor="middle" dominantBaseline="central">{words}</text></g>;
  };
  const other = (axis: Axis): Axis => axis === "x" ? "y" : "x";
  const end = 4 / zoom; // the short bar at each end of a gap
  return <svg className="snap-lines" aria-hidden data-testid="snap-lines">
    {marks.levels.map((l) => <path key={`${l.axis}${l.at}`} data-level={l.axis} d={line(l.axis, l.at, l.from - 6 / zoom, l.to + 6 / zoom)} />)}
    {marks.gaps.map((g) => <path key={`${g.axis}${g.from}`} data-gap={g.axis} d={[line(other(g.axis), g.at, g.from, g.to), line(g.axis, g.from, g.at - end, g.at + end), line(g.axis, g.to, g.at - end, g.at + end)].join("")} />)}
    {marks.levels.map((l) => l.gap && size(`${l.axis}${l.at}`, l.axis, l.at, ...l.gap))}
    {marks.gaps.map((g) => size(`${g.axis}${g.from}`, other(g.axis), g.at, g.from, g.to))}
  </svg>;
}
