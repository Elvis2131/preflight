import { takenAlong, withLaid, type Laid } from "./boxRoom";
import { bottom, boundsOf, boxesUnder, containerRank, holds, overlaps, rectOf, right, type Rect } from "./containment";
import { listed, type Design, type NameOf } from "./placement";
import type { Outside, ServiceNode } from "./serviceConfiguration";

// lineUp.ts: several parts at once. Lining up tidies the drawing and never changes the design: a part that would leave
// its box, or come to lie on something, stays where it is.

export type Lining = "left" | "middle" | "right" | "top" | "centre" | "bottom" | "across" | "down";

// How two parts lie to each other.
const lie = (a: Rect, b: Rect) => !overlaps(a, b) ? "apart" : holds(a, b) ? "around" : holds(b, a) ? "in" : "across";
const same = (a: string[], b: string[]) => a.length === b.length && a.every((id) => b.includes(id));

// Where each part wants to go.
function wanted(how: Lining, parts: { id: string; r: Rect }[]): Map<string, { x: number; y: number }> {
  const all = boundsOf(parts.map((p) => p.r)), to = new Map<string, { x: number; y: number }>();
  if (how === "across" || how === "down") {
    const [from, size] = how === "across" ? ["x", "w"] as const : ["y", "h"] as const;
    const gap = (all[size] - parts.reduce((sum, p) => sum + p.r[size], 0)) / (parts.length - 1);
    let next = all[from];
    for (const { id, r } of [...parts].sort((a, b) => a.r[from] - b.r[from] || (a.id < b.id ? -1 : 1))) {
      to.set(id, { x: r.x, y: r.y, [from]: Math.round(next) });
      next += r[size] + gap;
    }
    return to;
  }
  for (const { id, r } of parts) to.set(id, { x: r.x, y: r.y, ...{
    left: { x: all.x }, middle: { x: Math.round(all.x + (all.w - r.w) / 2) }, right: { x: right(all) - r.w },
    top: { y: all.y }, centre: { y: Math.round(all.y + (all.h - r.h) / 2) }, bottom: { y: bottom(all) - r.h },
  }[how] });
  return to;
}

export function lineUp(how: Lining, ids: string[], design: Design, drawn: ServiceNode[], outside: Outside): { laid: Map<string, Laid>; stayed: string[]; units: number } {
  const first = new Map(drawn.map((n) => [n.id, rectOf(n)])), along = new Map(ids.map((id) => [id, first.has(id) ? takenAlong([id], design, drawn, outside) : []]));
  // What lies in a box that is picked too goes with the box.
  const parts = ids.filter((id) => first.has(id) && ![...along.values()].some((inside) => inside.includes(id))).map((id) => ({ id, r: first.get(id)! }));
  const laid = new Map<string, Laid>();
  if (parts.length < 2) return { laid, stayed: [], units: parts.length };
  const to = wanted(how, parts), before = new Map(drawn.map((n) => [n.id, boxesUnder(n, drawn)]));

  const fits = (moved: string[], next: Map<string, Laid>) => {
    const now = withLaid(drawn, next), at = new Map(now.map((n) => [n.id, rectOf(n)]));
    // Every part is looked at: a box can also move away under a card that lies across it.
    return now.every((n) => {
      const old = before.get(n.id)!, is = boxesUnder(n, now);
      return same(old.subnets, is.subnets) && old.vpc === is.vpc && (!moved.includes(n.id) || now.every((o) => {
        const was = lie(first.get(n.id)!, first.get(o.id)!);
        return moved.includes(o.id) || was === "across" || was === lie(at.get(n.id)!, at.get(o.id)!);
      }));
    });
  };
  // One can stand in the way of another until it has moved itself, so those that stay are asked again.
  let waiting = parts.filter(({ id, r }) => to.get(id)!.x !== r.x || to.get(id)!.y !== r.y);
  for (let moved = true; moved;) {
    moved = false;
    for (const { id, r } of waiting) {
      const unit = [id, ...along.get(id)!], dx = to.get(id)!.x - r.x, dy = to.get(id)!.y - r.y;
      const next = new Map([...laid, ...unit.map((each) => { const o = first.get(each)!; return [each, { x: o.x + dx, y: o.y + dy }] as const; })]);
      if (!fits(unit, next)) continue;
      next.forEach((at, each) => laid.set(each, at));
      waiting = waiting.filter((p) => p.id !== id);
      moved = true;
    }
  }
  return { laid, stayed: waiting.map((p) => p.id), units: parts.length };
}

export const LINED_UP: Record<Lining, string> = {
  left: "Lined up on the left.", middle: "Lined up in the middle.", right: "Lined up on the right.", top: "Lined up at the top.", centre: "Lined up in the centre.", bottom: "Lined up at the bottom.",
  across: "The gaps across are the same.", down: "The gaps down are the same.",
};

// The one line after it. A button that did nothing says why. units is how many were lined up: a box and what lies in it
// are one.
export function linedUpWords(how: Lining, moved: number, stayed: string[], nameOf: NameOf, units = 2): string {
  if (moved === 0) return stayed.length ? "Nothing moved: the parts would leave their box or cover something."
    : units < 2 ? "Nothing moved: what lies in a box goes with it." : how === "across" || how === "down" ? "The gaps are the same already." : "They are in line already.";
  const one = stayed.length === 1;
  return LINED_UP[how] + (stayed.length ? ` ${stayed.length < 4 ? listed(stayed.map(nameOf)) : `${stayed.length} parts`} stayed: ${one ? "it" : "they"} would leave ${one ? "its" : "their"} box or cover something.` : "");
}

const GAP = 28; // between a part and its copy

// beside says how far a copy lies from the original: next to it on the right, else on the side where it has the shortest
// way to a free place. Copies of several parts that are far apart go the short way, or they would be out of sight.
// Staying in the same boxes comes first. Where no side does, it goes below, and the boxes make room.
// parts are the originals. One that is gone from the drawing left its place free, and the copy goes there.
export function beside(parts: ServiceNode[], drawn: ServiceNode[]): { x: number; y: number } {
  if (parts.length === 0) return { x: 0, y: 0 };
  const ids = parts.map((n) => n.id), all = boundsOf(parts.map(rectOf)), homes = new Map(parts.map((n) => [n.id, boxesUnder(n, drawn)]));
  // The boxes the parts lie in are in nobody's way.
  const theirs = new Set([...homes.values()].flatMap((h) => [...h.subnets, h.vpc]));
  const others = drawn.filter((n) => !theirs.has(n.id) && !(containerRank(n.data.serviceID) > 0 && !ids.includes(n.id) && holds(rectOf(n), all))).map(rectOf);
  if (!drawn.some((n) => ids.includes(n.id)) && !others.some((o) => overlaps(all, o))) return { x: 0, y: 0 };
  const ways = ([[1, 0], [0, 1], [-1, 0], [0, -1]] as const).map(([dx, dy]) => {
    const next = (dx ? all.w : all.h) + GAP;
    let far = next;
    const at = () => ({ ...all, x: all.x + dx * far, y: all.y + dy * far });
    for (let hit = others.find((o) => overlaps(at(), o, GAP - 1)); hit; hit = others.find((o) => overlaps(at(), o, GAP - 1))) {
      far = GAP + (dx > 0 ? right(hit) - all.x : dy > 0 ? bottom(hit) - all.y : dx < 0 ? right(all) - hit.x : bottom(all) - hit.y);
    }
    const stays = parts.every((n) => {
      const r = rectOf(n), is = boxesUnder(n, drawn, { ...r, x: r.x + dx * far, y: r.y + dy * far }), was = homes.get(n.id)!;
      return same(is.subnets, was.subnets) && is.vpc === was.vpc;
    });
    return { x: dx * far, y: dy * far, cost: stays ? far - (parts.length > 1 ? 0 : next) : 1e6 + (dy > 0 ? 0 : far) };
  });
  const { x, y } = ways.reduce((best, way) => way.cost < best.cost ? way : best);
  return { x: x || 0, y: y || 0 };
}

// toTheRight is for copies that come from another drawing: to the right of everything, where nothing is in their way.
export function toTheRight(parts: ServiceNode[], drawn: ServiceNode[]): { x: number; y: number } {
  if (parts.length === 0 || drawn.length === 0) return { x: 0, y: 0 };
  const from = boundsOf(parts.map(rectOf)), there = boundsOf(drawn.map(rectOf));
  return { x: right(there) + 84 - from.x, y: there.y - from.y };
}
