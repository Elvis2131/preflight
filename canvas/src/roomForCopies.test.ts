import { describe, expect, it } from "vitest";
import { openView } from "./arrange";
import { roomFor, withLaid } from "./boxRoom";
import { boundsOf, containerRank, holds, overlaps, rectOf } from "./containment";
import { copyParts } from "./copyParts";
import { beside } from "./lineUp";
import { placeIsShown, placeOf, takes, type Design } from "./placement";
import { replaceAttachment, SPECS, visibleServiceNodes } from "./serviceConfiguration";
import { templateToCanvasState } from "./templateLoader";
import type { CanvasDocument } from "./types";

// Copies in every template with its network on the drawing: each finds a place that says what the design says, and the
// drawing around it stays the drawing it was.

const never = () => false;
let made = 0;
const newID = (prefix: string) => `${prefix}~${++made}`;
const drawnOf = (d: Design) => visibleServiceNodes(d.nodes, true);
const sizeOf = (d: Design) => boundsOf(drawnOf(d).map(rectOf));
const shown = (id: string, d: Design) => placeIsShown(d.nodes.find((n) => n.id === id)!, d, drawnOf(d));

// The way of the keys, the menu and the settings: beside the original, then the boxes make room.
function duplicate(d: Design, ids: string[]): { after: Design; copies: string[] } {
  const copies = copyParts(ids, d, d, newID), by = beside(drawnOf(d).filter((n) => ids.includes(n.id)), drawnOf(d));
  const nodes = [...d.nodes, ...copies.nodes.map((n) => ({ ...n, position: { x: n.position.x + by.x, y: n.position.y + by.y } }))], edges = [...d.edges, ...copies.edges];
  const laid = roomFor(ids.map((id) => copies.of.get(id)!), { nodes, edges }, visibleServiceNodes(nodes, true), { drop: false, outside: never });
  return { after: { nodes: withLaid(nodes, laid), edges }, copies: ids.map((id) => copies.of.get(id)!) };
}

function untidy(d: Design): string[] {
  const out: string[] = [], drawn = drawnOf(d), boxes = drawn.filter((n) => containerRank(n.data.serviceID) > 0), cards = drawn.filter((n) => !boxes.includes(n));
  for (const b of boxes) for (const c of boxes) {
    const same = containerRank(b.data.serviceID) === containerRank(c.data.serviceID);
    if (b.id < c.id && same && overlaps(rectOf(b), rectOf(c))) out.push(`${b.id} on ${c.id}`);
    if (!same && placeOf(b.id, d).vpc === c.id && !holds(rectOf(c), rectOf(b))) out.push(`${b.id} sticks out of ${c.id}`);
  }
  for (const n of cards) {
    for (const m of cards) if (n.id < m.id && overlaps(rectOf(n), rectOf(m))) out.push(`${n.id} on ${m.id}`);
    if (takes(n) !== "nothing" && placeOf(n.id, d).subnets.length === 1 && !shown(n.id, d)) out.push(`${n.id} is not where it says`);
  }
  return out;
}

const files = import.meta.glob<CanvasDocument>("../../golden/templates/*/canvas.json", { eager: true, import: "default" });
const templates = Object.entries(files).map(([file, canvas]) => {
  const { nodes: loaded, edges } = templateToCanvasState({ canvas, layout: {} });
  const cards = loaded.map((n) => containerRank(n.data.serviceID) ? n : { ...n, measured: { width: 220, height: 66 } });
  return [file.split("/").at(-2)!, { nodes: openView(cards, edges, true, never).nodes, edges }] as const;
});

describe.each(templates)("%s", (_, start) => {
  it("has room for three copies of any part, and is no larger than that", () => {
    expect(untidy(start)).toEqual([]);
    for (const { id, data } of drawnOf(start)) {
      let d = start;
      for (let i = 1; i <= 3; i++) {
        const before = sizeOf(d), own = rectOf(d.nodes.find((n) => n.id === id)!), { after, copies } = duplicate(d, [id]), all = sizeOf(after), what = `${data.label}, copy ${i}`;
        expect(untidy(after), what).toEqual([]);
        // The copy of a load balancer that lies across two subnets lies across both as well.
        if (takes(d.nodes.find((n) => n.id === id)!) !== "nothing" && shown(id, d)) expect(shown(copies[0], after), `${what} says where it is`).toBe(true);
        expect(all.w, what).toBeLessThanOrEqual(before.w + own.w + 200);
        expect(all.h, what).toBeLessThanOrEqual(before.h + own.h + 200);
        d = after;
      }
    }
  });

  it("stays tidy and in one piece after any row of copies and places", () => {
    for (let seed = 1; seed <= 12; seed++) {
      let state = seed;
      const next = () => ((state = (state * 1103515245 + 12345) % 2147483648) / 2147483648);
      let d = start;
      for (let step = 0; step < 6; step++) {
        const drawn = drawnOf(d), any = () => drawn[Math.floor(next() * drawn.length)], before = sizeOf(d), node = any();
        let what: string;
        if (next() < 0.6 || takes(node) !== "subnets") {
          const ids = [...new Set([node.id, ...next() < 0.5 ? [any().id] : []])];
          what = `copy of ${ids.join(" and ")}`;
          d = duplicate(d, ids).after;
        } else {
          const subnets = drawn.filter((n) => containerRank(n.data.serviceID) === 2 && next() < 0.35).map((n) => n.id).slice(0, 2);
          const alone = [SPECS.db_subnet_group, SPECS.cache_subnet_group, SPECS.vpc].reduce((edges, spec) => replaceAttachment(node.id, spec, [], d.nodes, edges), d.edges);
          const edges = replaceAttachment(node.id, SPECS.subnets, subnets, d.nodes, alone);
          what = `${node.id} in ${subnets.join(" and ") || "none"}`;
          d = { nodes: withLaid(d.nodes, roomFor([node.id], { nodes: d.nodes, edges }, drawn, { drop: false, outside: never })), edges };
        }
        const after = sizeOf(d);
        expect(untidy(d), `seed ${seed}, step ${step}: ${what}`).toEqual([]);
        expect(Math.max(after.w - before.w, after.h - before.h), `seed ${seed}, step ${step}: ${what}`).toBeLessThan(2500);
      }
    }
  });
});
