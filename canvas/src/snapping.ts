import { bottom, holds, overlaps, right, type Rect } from "./containment";

// snapping.ts: what a part that is dragged lines up with. Near enough to being level with something, it goes there: with
// a line from a ruler, with an edge or the middle of another part, or to where the gaps between three parts are the same.
// It says how far the part goes and what to draw. It never decides which box the part falls into: the caller says with
// keeps whether a place is still in the same boxes, and one that is not is left out.

// An x is where an upright line stands, a y where a level one lies.
export type Axis = "x" | "y";
export interface Line { id: string; axis: Axis; at: number }
export interface Other { r: Rect; kind: string } // the gaps are compared between parts of one kind

// What is near on the screen: how far a part goes to be level, what of the drawing is in view, and the lines from the rulers.
export interface Near { within: number; area: Rect; lines: Line[] }

// A thin line at a place on its axis, from and to a place on the other one. gap is the empty stretch between the part and
// the nearest one it is level with.
export interface Level { axis: Axis; at: number; from: number; to: number; gap?: [number, number] }
// One of two gaps that are the same: along its axis from and to, drawn at a place on the other axis.
export interface Gap { axis: Axis; from: number; to: number; at: number }
export interface Marks { levels: Level[]; gaps: Gap[] }
export interface Snap extends Marks { by: { x: number; y: number } }

const SAME = 0.5; // less than this apart is level
const middle = (from: number, to: number) => (from + to) / 2;
const start = (r: Rect, axis: Axis) => axis === "x" ? r.x : r.y;
const end = (r: Rect, axis: Axis) => axis === "x" ? right(r) : bottom(r);
const cross = (axis: Axis): Axis => axis === "x" ? "y" : "x";
// The near edge, the middle and the far edge, in this order. A part is level with the middle of a box that it is in, and
// not with its edges: nobody lays a card on the border of a subnet.
const sides = (r: Rect, axis: Axis) => [start(r, axis), middle(start(r, axis), end(r, axis)), end(r, axis)];
const nested = (a: Rect, b: Rect) => holds(a, b) || holds(b, a);
const pairs = (part: Rect, other: Rect) => nested(part, other) ? [1] : [0, 1, 2];
const moved = (r: Rect, by: { x: number; y: number }): Rect => ({ ...r, x: r.x + by.x, y: r.y + by.y });

interface Row { before?: Rect; beforeThat?: Rect; after?: Rect; afterThat?: Rect }
// The neighbours of a part along an axis: those of its kind that lie in line with it.
function rowOf(part: Rect, others: Rect[], axis: Axis): Row {
  const beside = (a: Rect, b: Rect) => start(a, cross(axis)) < end(b, cross(axis)) && start(b, cross(axis)) < end(a, cross(axis));
  const last = (of: Rect) => others.filter((o) => beside(o, of) && end(o, axis) <= start(of, axis)).sort((a, b) => end(b, axis) - end(a, axis))[0];
  const next = (of: Rect) => others.filter((o) => beside(o, of) && start(o, axis) >= end(of, axis)).sort((a, b) => start(a, axis) - start(b, axis))[0];
  const before = last(part), after = next(part);
  return { before, after, beforeThat: before && last(before), afterThat: after && next(after) };
}
const gap = (a: Rect, b: Rect, axis: Axis) => start(b, axis) - end(a, axis);

// How far the part can go along an axis to be level with something, the shortest way first.
function ways(part: Rect, others: Rect[], kin: Rect[], near: Near, axis: Axis): number[] {
  const out: { by: number; first: number }[] = [], mine = sides(part, axis);
  const add = (by: number, first: number) => { if (Math.abs(by) <= near.within) out.push({ by, first }); };
  for (const line of near.lines) if (line.axis === axis) for (const at of mine) add(line.at - at, 0);
  const borders = others.filter((o) => overlaps(o, part) && o.w > part.w && o.h > part.h).flatMap((o) => [start(o, axis), end(o, axis)]);
  for (const o of others) {
    const theirs = sides(o, axis);
    // Two boxes under each other have their edges at one place. A card in one of them stays off that edge as well, and so
    // does one on its way in.
    for (const i of pairs(part, o)) if (!borders.some((at) => Math.abs(at - theirs[i]) < SAME)) add(theirs[i] - mine[i], 1);
  }
  const { before, beforeThat, after, afterThat } = rowOf(part, kin, axis), size = mine[2] - mine[0];
  if (before && beforeThat) add(end(before, axis) + gap(beforeThat, before, axis) - mine[0], 2);
  if (after && afterThat) add(start(after, axis) - gap(after, afterThat, axis) - mine[2], 2);
  if (before && after) add((end(before, axis) + start(after, axis) - size) / 2 - mine[0], 2);
  // What the person has put there, a line, goes before what happens to be near.
  return [...new Set(out.sort((a, b) => Math.abs(a.by) - Math.abs(b.by) || a.first - b.first).map((w) => w.by))];
}

// marksFor is what there is to see for a part where it lies: one line for each side that is level with something.
export function marksFor(part: Rect, others: Rect[], kin: Rect[]): Marks {
  const levels: Level[] = [], gaps: Gap[] = [];
  for (const axis of ["x", "y"] as const) {
    const along = cross(axis), mine = sides(part, axis), seen = new Set<Rect>();
    // The middle of the box around it comes last, and is only shown when nothing else is.
    for (const [i, box] of [[0, false], [1, false], [2, false], [1, true]] as const) {
      if (box && levels.some((l) => l.axis === axis)) continue;
      const level = others.filter((o) => !seen.has(o) && nested(part, o) === box && pairs(part, o).includes(i) && Math.abs(sides(o, axis)[i] - mine[i]) < SAME);
      if (level.length === 0) continue;
      level.forEach((o) => seen.add(o));
      const apart = level.flatMap((o): [number, number][] => end(o, along) <= start(part, along) ? [[end(o, along), start(part, along)]] : start(o, along) >= end(part, along) ? [[end(part, along), start(o, along)]] : []);
      const all = [part, ...level];
      levels.push({ axis, at: mine[i], from: Math.min(...all.map((r) => start(r, along))), to: Math.max(...all.map((r) => end(r, along))),
        gap: apart.sort((a, b) => a[1] - a[0] - b[1] + b[0])[0] });
    }
    const { before, beforeThat, after, afterThat } = rowOf(part, kin, axis);
    const three = before && after && Math.abs(gap(before, part, axis) - gap(part, after, axis)) < SAME ? [before, part, after]
      : before && beforeThat && Math.abs(gap(beforeThat, before, axis) - gap(before, part, axis)) < SAME ? [beforeThat, before, part]
        : after && afterThat && Math.abs(gap(after, afterThat, axis) - gap(part, after, axis)) < SAME ? [part, after, afterThat] : null;
    if (three) for (const [a, b] of [[three[0], three[1]], [three[1], three[2]]]) {
      if (gap(a, b, axis) > 0) gaps.push({ axis, from: end(a, axis), to: start(b, axis), at: middle(Math.max(start(a, along), start(b, along)), Math.min(end(a, along), end(b, along))) });
    }
  }
  // The number stands once: at the gaps when they are the same, else at the line.
  return { levels: levels.map((l) => gaps.some((g) => g.axis === cross(l.axis)) ? { ...l, gap: undefined } : l), gaps };
}

// snapTo looks for the nearest place where the part is level with something, on each axis by itself.
export function snapTo(part: Rect, kind: string, others: Other[], near: Near, keeps: (by: { x: number; y: number }) => boolean): Snap {
  const inView = others.filter((o) => overlaps(o.r, near.area)), rects = inView.map((o) => o.r), kin = inView.filter((o) => o.kind === kind).map((o) => o.r);
  const x = ways(part, rects, kin, near, "x").slice(0, 2), y = ways(part, rects, kin, near, "y").slice(0, 2);
  const tries = [...x.flatMap((dx) => y.map((dy) => ({ x: dx, y: dy }))), ...x.map((dx) => ({ x: dx, y: 0 })), ...y.map((dy) => ({ x: 0, y: dy }))];
  // Both axes before one of them, and the shortest way first.
  const by = tries.find(keeps) ?? { x: 0, y: 0 }, there = moved(part, by);
  return { by, ...marksFor(there, rects, kin) };
}
