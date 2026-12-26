import { describe, expect, it } from "vitest";
import { placeLabels, type LabelledArrow } from "./arrowLabels";

const service = (x: number, y: number) => ({ x, y, width: 220, height: 90 });
// The middle of a service's lower and upper edge, where arrows leave and arrive.
const arrow = (id: string, from: { x: number; y: number }, to: { x: number; y: number }, marked = false): LabelledArrow =>
  ({ id, marked, source: { x: from.x + 110, y: from.y + 90 }, target: { x: to.x + 110, y: to.y } });
const clear = (at: { x: number; y: number }, box: { x: number; y: number; width: number; height: number }) =>
  at.x + 60 <= box.x || at.x - 60 >= box.x + box.width || at.y + 34 <= box.y || at.y - 12 >= box.y + box.height;

// Load balancer over app over database, close together, and a table at the top: the arrow from the database to the
// table runs up behind the other two, and its middle is the gap between them.
const lb = service(300, 200), app = service(300, 340), db = service(140, 540), table = service(460, 0);
const stack = [lb, app, db, table];

describe("where the labels of the arrows go", () => {
  it("stays in the middle when nothing is there", () => {
    expect(placeLabels([arrow("a", service(0, 0), service(0, 300))], [service(0, 0), service(0, 300)]).get("a")).toEqual({ x: 110, y: 195 });
  });

  it("keeps a warning off another arrow and off the services", () => {
    const at = placeLabels([arrow("bad", db, table, true), arrow("fine", lb, app)], stack);
    expect(at.get("fine")).toEqual({ x: 410, y: 315 });
    const bad = at.get("bad")!;
    expect(Math.abs(bad.y - 315)).toBeGreaterThan(40);
    for (const box of stack) expect(clear(bad, box), JSON.stringify({ bad, box })).toBe(true);
  });

  it("does not depend on the order the arrows come in", () => {
    const arrows = [arrow("bad", db, table, true), arrow("fine", lb, app), arrow("other", app, db)];
    const sorted = (m: Map<string, unknown>) => JSON.stringify([...m].sort());
    expect(sorted(placeLabels(arrows, stack))).toBe(sorted(placeLabels([...arrows].reverse(), stack)));
  });

  it("takes the spot that covers the least when none is free", () => {
    // The arrow passes behind the left service, then runs down a gap that is a little too narrow for a label.
    const from = service(0, -50), to = service(160, 420), left = { ...service(0, 60), height: 340 }, right = { ...service(320, 60), height: 340 };
    expect(placeLabels([arrow("a", from, to)], [from, to, left, right]).get("a")!.x).toBe(270);
  });

  it("stays in the middle when there is no room anywhere", () => {
    const wall = { x: -1000, y: -1000, width: 3000, height: 3000 };
    expect(placeLabels([arrow("a", service(0, 0), service(0, 300), true)], [wall]).get("a")).toEqual({ x: 110, y: 195 });
  });
});
