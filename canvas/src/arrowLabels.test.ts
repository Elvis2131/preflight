import { describe, expect, it } from "vitest";
import { placeLabels, type LabelledArrow } from "./arrowLabels";
import { routeArrows, type Box, type Point } from "./arrowRoutes";

const service = (x: number, y: number, height = 90) => ({ x, y, width: 220, height });
const arrow = (id: string, points: Point[], width = 116, height = 26): LabelledArrow => ({ id, points, width, height });
const words = (at: Point, a: LabelledArrow): Box => ({ x: at.x - a.width / 2, y: at.y - a.height / 2, width: a.width, height: a.height });
const clear = (a: Box, b: Box) => a.x + a.width <= b.x || b.x + b.width <= a.x || a.y + a.height <= b.y || b.y + b.height <= a.y;

// Load balancer over app over database, close together, and a table at the top: the arrow from the database to the
// table runs up beside the other two.
const parts = { lb: service(300, 200), app: service(300, 340), db: service(140, 540), table: service(460, 0) };
const stack = Object.values(parts);
const routes = routeArrows([{ id: "bad", source: "db", target: "table" }, { id: "fine", source: "lb", target: "app" }, { id: "other", source: "app", target: "db" }],
  Object.entries(parts).map(([id, box]) => ({ id, ...box })));
const drawn = [...routes].map(([id, r]) => arrow(id, r.points, id === "bad" ? 136 : 116, id === "bad" ? 49 : 26));

describe("where the words of the arrows go", () => {
  it("stay in the middle of the line when nothing is there and enough of it stays visible", () => {
    const line = arrow("a", [{ x: 110, y: 90 }, { x: 110, y: 300 }]);
    expect(placeLabels([line], [service(0, 0), service(0, 300)]).get("a")).toEqual({ x: 110, y: 195 });
  });

  it("stand beside a line that is so short that they would hide it", () => {
    const down = placeLabels([arrow("a", [{ x: 110, y: 90 }, { x: 110, y: 135 }])], [service(0, 0), service(0, 135)]).get("a")!;
    expect(down.x - 58).toBeGreaterThan(110);
    expect(down.y).toBeCloseTo(112.5);
    const across = placeLabels([arrow("a", [{ x: 220, y: 45 }, { x: 330, y: 45 }], 80)], [service(0, 0), service(330, 0)]).get("a")!;
    expect(across.x).toBeCloseTo(275);
    expect(across.y + 13).toBeLessThan(45);
  });

  it("rather stand further along the line than beside it", () => {
    // Halfway is right at the corner. Both parts have room for the words.
    expect(placeLabels([arrow("a", [{ x: 0, y: 0 }, { x: 0, y: 130 }, { x: 200, y: 130 }], 20, 22)], []).get("a")!.y).toBe(130);
    expect(placeLabels([arrow("a", [{ x: 0, y: 0 }, { x: 0, y: 200 }, { x: 130, y: 200 }], 20, 22)], []).get("a")!.x).toBe(0);
  });

  it("keep off the corners of their own line", () => {
    const line = arrow("a", [{ x: 0, y: 0 }, { x: 110, y: 0 }, { x: 110, y: 100 }], 20, 22);
    const box = words(placeLabels([line], [service(-220, -45), service(0, 100)]).get("a")!, line);
    expect(clear(box, { x: 110 - 16, y: 0, width: 16, height: 16 })).toBe(true);
    const ends = [{ x: 0, y: 0, width: 110, height: 0 }, { x: 110, y: 0, width: 0, height: 100 }].filter((part) => !clear(box, part));
    expect(ends.length).toBeLessThanOrEqual(1);
  });

  it("stand beside it too when something else is shown on it", () => {
    const at = placeLabels([{ ...arrow("a", [{ x: 110, y: 90 }, { x: 110, y: 300 }]), beside: true }], []).get("a")!;
    expect(Math.abs(at.x - 110)).toBeGreaterThan(58 + 10);
  });

  it("cover no service, no other words and no other arrow", () => {
    const at = placeLabels(drawn, stack);
    for (const a of drawn) {
      const box = words(at.get(a.id)!, a);
      for (const other of stack) expect(clear(box, other), a.id).toBe(true);
      for (const b of drawn) if (a !== b) {
        expect(clear(box, words(at.get(b.id)!, b)), `${a.id} ${b.id}`).toBe(true);
        for (const [i, p] of b.points.slice(1).entries()) {
          const q = b.points[i];
          expect(clear(box, { x: Math.min(p.x, q.x), y: Math.min(p.y, q.y), width: Math.abs(p.x - q.x), height: Math.abs(p.y - q.y) }), `${a.id} on ${b.id}`).toBe(true);
        }
      }
    }
  });

  it("do not lie on the border of a box with only their edge", () => {
    const line = arrow("a", [{ x: 300, y: 0 }, { x: 300, y: 200 }], 64, 24), box = { x: 0, y: -100, width: 270, height: 500 };
    expect(placeLabels([line], []).get("a")).toEqual({ x: 300, y: 100 });
    const at = placeLabels([line], [], [box]).get("a")!;
    expect(at.x - 32).toBeGreaterThanOrEqual(270); // two pixels of them were on the border
    // The next spot would have eleven pixels over the border, which is the mark in front of the words and no more.
    const into = arrow("b", [{ x: 0, y: 40 }, { x: 195, y: 40 }], 126, 23);
    const inside = placeLabels([into], [], [{ x: 37, y: 0, width: 300, height: 200 }]).get("b")!;
    expect(inside.y).toBe(40);
    expect(inside.x - 63).toBeGreaterThanOrEqual(37);
    // A border that goes through the middle of them can be followed on both sides.
    expect(placeLabels([line], [], [{ ...box, width: 300 }]).get("a")).toEqual({ x: 300, y: 100 });
  });

  it("do not depend on the order the arrows come in", () => {
    const sorted = (m: Map<string, unknown>) => JSON.stringify([...m].sort());
    expect(sorted(placeLabels(drawn, stack))).toBe(sorted(placeLabels([...drawn].reverse(), stack)));
  });

  it("that are only shown on demand take no room from the others", () => {
    // The shorter one would choose first and take the middle, which is too narrow for both.
    const short = arrow("a", [{ x: 180, y: 100 }, { x: 180, y: 290 }]), long = arrow("b", [{ x: 110, y: 90 }, { x: 110, y: 300 }]);
    expect(placeLabels([short, long], []).get("b")).not.toEqual({ x: 110, y: 195 });
    expect(placeLabels([{ ...short, onDemand: true }, long], []).get("b")).toEqual({ x: 110, y: 195 });
  });

  it("take the spot that covers the least when none is free", () => {
    // The arrow runs down a gap that is a little too narrow for its words, between two tall services.
    const at = placeLabels([arrow("a", [{ x: 270, y: 40 }, { x: 270, y: 420 }])], [service(0, 60, 340), service(320, 60, 340), service(160, -50), service(160, 420)]).get("a")!;
    expect(at.x).toBe(270);
  });

  it("stay near the middle when there is no room anywhere", () => {
    const wall = { x: -1000, y: -1000, width: 3000, height: 3000 };
    expect(placeLabels([arrow("a", [{ x: 110, y: 90 }, { x: 110, y: 300 }])], [wall]).get("a")).toEqual({ x: 110, y: 195 });
  });
});
