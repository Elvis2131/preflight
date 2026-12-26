import { hits, linesOf, middleOf, type Box, type Point } from "./arrowRoutes";

// Where the words of each arrow go. The middle of a long arrow can lie behind a service, or on top of another arrow,
// and a warning there reads as a warning about the wrong connection. Words on a short arrow would hide it, so they
// stand beside it.

export interface LabelledArrow {
  id: string;
  points: Point[];
  width: number; // of the words, with their mark
  height: number;
  onDemand?: boolean; // shown only while somebody points at the arrow: it takes no room from the others
  beside?: boolean; // something is shown on the arrow itself, such as the traffic that is played
}

const LINE_SEEN = 16; // this much of a line stays visible on both sides of its words
const BESIDE = 7;
const AIR = 3; // around the words
const EDGE = 14; // words that reach less than this over the border of a box, no more than their mark, look like a mistake
const ON_THE_LINE = 80; // words go this much further from the middle before they leave the line

const boxAt = ({ x, y }: Point, { width, height }: LabelledArrow): Box => ({ x: x - width / 2, y: y - height / 2, width, height });
const covered = (a: Box, b: Box) => Math.max(0, Math.min(a.x + a.width, b.x + b.width) - Math.max(a.x, b.x)) * Math.max(0, Math.min(a.y + a.height, b.y + b.height) - Math.max(a.y, b.y));

// Every spot the words can have, the best first: on the line where enough of it stays visible, near the middle, and
// else beside it.
function spots(arrow: LabelledArrow): Point[] {
  const middle = middleOf(arrow.points), parts = linesOf(arrow.points), out: { at: Point; far: number }[] = [];
  const add = (at: Point, extra: number) => out.push({ at, far: Math.hypot(at.x - middle.x, at.y - middle.y) + extra });
  // Beside one part of the line can be on the next one, at a corner.
  const beside = (at: Point, extra: number) => { if (!parts.some(([a, b]) => hits(a, b, boxAt(at, arrow)))) add(at, extra); };
  for (const [a, b] of parts) {
    const length = Math.abs(a.x - b.x) + Math.abs(a.y - b.y), flat = a.y === b.y, needs = (flat ? arrow.width : arrow.height) / 2 + LINE_SEEN;
    const steps = Math.max(1, Math.round(length / 15));
    const along = Array.from({ length: steps + 1 }, (_, n) => ({ x: a.x + (b.x - a.x) * n / steps, y: a.y + (b.y - a.y) * n / steps }));
    if (hits(a, b, { ...middle, width: 0, height: 0 }, 0.01)) along.unshift(middle);
    for (const p of along) {
      const left = Math.min(Math.abs(p.x - a.x) + Math.abs(p.y - a.y), Math.abs(p.x - b.x) + Math.abs(p.y - b.y));
      if (left >= needs && !arrow.beside) add(p, 0);
      const off = (flat ? arrow.height : arrow.width) / 2 + (arrow.beside ? 14 : BESIDE);
      beside(flat ? { x: p.x, y: p.y - off } : { x: p.x + off, y: p.y }, ON_THE_LINE);
      beside(flat ? { x: p.x, y: p.y + off } : { x: p.x - off, y: p.y }, ON_THE_LINE + 1);
    }
  }
  return out.sort((p, q) => p.far - q.far || p.at.x - q.at.x || p.at.y - q.at.y).map((s) => s.at);
}

// Whether words reach a little over a border of a box, so that only their edge hides it.
function grazes(words: Box, box: Box): boolean {
  const little = (from: number, size: number, border: number) => border > from && border < from + size && Math.min(border - from, from + size - border) < EDGE;
  const beside = (from: number, size: number, other: number, length: number) => from < other + length && other < from + size;
  return beside(words.y, words.height, box.y, box.height) && [box.x, box.x + box.width].some((x) => little(words.x, words.width, x))
    || beside(words.x, words.width, box.x, box.width) && [box.y, box.y + box.height].some((y) => little(words.y, words.height, y));
}

// placeLabels gives the words of every arrow the first of its spots where they cover nothing: no service, no other
// words and no other arrow. When there is none, the one where they cover the least. What is always shown chooses
// before what is only shown on demand, and short arrows before long ones, because they have the least room.
export function placeLabels(arrows: LabelledArrow[], inTheWay: Box[], boxes: Box[] = []): Map<string, Point> {
  const length = ({ points }: LabelledArrow) => linesOf(points).reduce((sum, [a, b]) => sum + Math.abs(a.x - b.x) + Math.abs(a.y - b.y), 0);
  const taken = [...inTheWay];
  const placed = new Map<string, Point>();
  const lines = arrows.map(({ id, points }) => ({ id, lines: linesOf(points) }));
  for (const arrow of [...arrows].sort((a, b) => Number(!!a.onDemand) - Number(!!b.onDemand) || length(a) - length(b) || (a.id < b.id ? -1 : 1))) {
    let at = middleOf(arrow.points), least = Infinity;
    // Only what is near the line can be covered, and a spot that already covers more than another one is no better.
    const around = Math.max(arrow.width, arrow.height) + 40, xs = arrow.points.map((p) => p.x), ys = arrow.points.map((p) => p.y);
    const near: Box = { x: Math.min(...xs) - around, y: Math.min(...ys) - around, width: Math.max(...xs) - Math.min(...xs) + 2 * around, height: Math.max(...ys) - Math.min(...ys) + 2 * around };
    const beside = taken.filter((other) => covered(other, near) > 0), crossing = lines.flatMap((other) => other.id === arrow.id ? [] : other.lines.filter(([a, b]) => hits(a, b, near)));
    for (const spot of spots(arrow)) {
      const box = boxAt(spot, arrow), room = { x: box.x - AIR, y: box.y - AIR, width: box.width + 2 * AIR, height: box.height + 2 * AIR };
      let covers = 0;
      for (const other of beside) if (covers < least) covers += covered(other, room);
      for (const [a, b] of crossing) if (covers < least && hits(a, b, box)) covers += 200;
      for (const b of boxes) if (covers < least && grazes(box, b)) covers += 20;
      if (covers < least - 1) [at, least] = [spot, covers];
      if (least < 1) break;
    }
    placed.set(arrow.id, at);
    if (!arrow.onDemand) taken.push(boxAt(at, arrow));
  }
  return placed;
}
