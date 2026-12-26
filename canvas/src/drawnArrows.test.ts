import type { Edge, Node } from "@xyflow/react";
import { describe, expect, it } from "vitest";
import { partOf, sticksOut, withRoutes } from "./drawnArrows";
import type { CanvasEdgeData, CanvasNodeData } from "./types";

type Drawn = Node<CanvasNodeData>;
const card = (id: string, x: number, y: number): Drawn => ({ id, position: { x, y }, measured: { width: 220, height: 80 }, data: { label: id, nodeType: "compute" } } as unknown as Drawn);
const box = (id: string, x: number, y: number, width: number, height: number, data: Partial<CanvasNodeData> = {}): Drawn =>
  ({ id, position: { x, y }, zIndex: -1, style: { width, height }, data: { label: id, nodeType: "network_boundary", ...data } } as unknown as Drawn);
const arrow = (id: string, source: string, target: string, data: Partial<CanvasEdgeData> = {}): Edge<CanvasEdgeData> =>
  ({ id, source, target, label: "Routes traffic to", data: { edgeType: "routes_to", ...data } }) as Edge<CanvasEdgeData>;
const overlaps = (a: { x: number; y: number; width: number; height: number }, b: typeof a) => a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;

describe("a part of the drawing, as the arrows see it", () => {
  it("is a card with its measured size, or a box with its title line", () => {
    expect(partOf(card("app", 10, 20))).toEqual({ id: "app", x: 10, y: 20, width: 220, height: 80 });
    const subnet = partOf(box("Private A", 100, 50, 600, 300))!;
    expect(subnet.area).toBe(true);
    expect(subnet.titles).toHaveLength(1);
    expect(subnet.titles![0]).toMatchObject({ x: 100, y: 50, height: 48 });
    expect(subnet.titles![0].width).toBeLessThan(600);
  });

  it("keeps the badge of a subnet free too, and a title never wider than its box", () => {
    const small = partOf(box("A very long name for a very small subnet", 0, 0, 160, 120, { subnetFact: { visibility: "public" } } as unknown as Partial<CanvasNodeData>))!;
    expect(small.titles![0].width).toBe(160);
    expect(small.titles![1].x + small.titles![1].width).toBe(160);
  });

  it("is nothing before its size is known", () => {
    expect(partOf({ ...card("app", 0, 0), measured: undefined })).toBeUndefined();
  });
});

describe("the lines of all arrows", () => {
  it("gives each arrow a line, its middle and a place for its words, off the services", () => {
    const nodes = [card("a", 0, 0), card("b", 0, 300), card("c", 400, 300)];
    const [ab, ac] = withRoutes([arrow("ab", "a", "b"), arrow("ac", "a", "c", { says: "Events or messages" })], nodes);
    expect(ab.data!.route!.path).toMatch(/^M/);
    expect(ab.data!.route!.middle.y).toBeGreaterThan(80);
    expect(ab.data!.route!.middle.y).toBeLessThan(300);
    const at = ac.data!.route!.wordsAt, words = { x: at.x - 65, y: at.y - 12, width: 130, height: 24 };
    for (const n of nodes) expect(overlaps(words, partOf(n)!), n.id).toBe(false);
  });

  it("follows a service that is moved, and works nothing out again when nothing moved", () => {
    const edges = [arrow("ab", "a", "b")], nodes = [card("a", 0, 0), card("b", 0, 300)];
    const first = withRoutes(edges, nodes)[0].data!.route;
    expect(withRoutes(edges, nodes.map((n) => ({ ...n, selected: true })))[0].data!.route).toBe(first);
    expect(withRoutes(edges, [nodes[0], card("b", 500, 0)])[0].data!.route!.path).not.toBe(first!.path);
  });

  it("in a large design, only works out the arrows of what is dragged until it is let go", () => {
    // Fifty pairs, each with an arrow, and one arrow across.
    const nodes = Array.from({ length: 100 }, (_, i) => card(`n${i}`, (i % 20) * 300, Math.floor(i / 20) * 300)), at = (list: Drawn[], id: string) => list.find((n) => n.id === id)!;
    const edges = [...Array.from({ length: 50 }, (_, i) => arrow(`a${i}`, `n${2 * i}`, `n${2 * i + 1}`)), arrow("across", "n0", "n50")];
    const paths = (list: Drawn[]) => new Map(withRoutes(edges, list).map((e) => [e.id, e.data!.route!]));
    const moved = (ids: string[], dx: number, dy: number, dragging: boolean) => nodes.map((n) => ids.includes(n.id) ? { ...n, dragging, position: { x: n.position.x + dx, y: n.position.y + dy } } : n);
    const start = paths(nodes), one = paths(moved(["n0"], 40, 700, true));
    for (const [id, r] of start) if (!["a0", "across"].includes(id)) expect(one.get(id), id).toBe(r);
    const end = (r: { path: string }, first: boolean) => { const all = r.path.match(/-?[\d.]+/g)!.map(Number); return first ? all.slice(0, 2) : all.slice(-2); };
    const on = (p: number[], n: Drawn) => { const { x, y } = n.position; return p[0] >= x && p[0] <= x + 220 && p[1] >= y && p[1] <= y + 80; };
    for (const id of ["a0", "across"]) expect(on(end(one.get(id)!, true), at(moved(["n0"], 40, 700, true), "n0")), id).toBe(true);
    // Both ends go along: the same line, somewhere else.
    const both = paths(moved(["n0", "n1"], 40, 700, true)).get("a0")!;
    expect(both.middle).toEqual({ x: start.get("a0")!.middle.x + 40, y: start.get("a0")!.middle.y + 700 });
    expect(on(end(both, false), at(moved(["n0", "n1"], 40, 700, true), "n1"))).toBe(true);
    // The same while one gets another size: only the arrows that end on it follow.
    const larger = nodes.map((n) => n.id === "n1" ? { ...n, resizing: true, measured: { width: 220, height: 200 } } : n), sized = paths(larger);
    expect(sized.get("a1")).toBe(start.get("a1"));
    const [x, y] = end(sized.get("a0")!, false);
    expect(x >= 300 && x <= 520 && y >= 0 && y <= 200).toBe(true);
    expect(sized.get("a0")).not.toBe(start.get("a0"));
    // Let go, everything is worked out as for a design that was opened like that.
    const dropped = JSON.stringify([...paths(moved(["n0"], 40, 700, false))]);
    paths([card("other", 0, 0)]);
    expect(JSON.stringify([...paths(moved(["n0"], 40, 700, false))])).toBe(dropped);
  });

  it("changes neither the arrows nor the services it is given", () => {
    const edges = [arrow("ab", "a", "b")], nodes = [card("a", 0, 0), card("b", 0, 300)], before = JSON.stringify([edges, nodes]);
    withRoutes(edges, nodes);
    expect(JSON.stringify([edges, nodes])).toBe(before);
  });

  it("leaves an arrow without a line while one of its services has no size yet", () => {
    expect(withRoutes([arrow("ab", "a", "b")], [card("a", 0, 0)])[0].data!.route).toBeUndefined();
  });

  it("says how far arrows and their words stand outside the services, so that the whole drawing can be shown", () => {
    const nodes = [card("a", 0, 0), card("between", 0, 160), card("b", 0, 320)];
    const drawn = withRoutes([arrow("ab", "a", "b", { says: "Events or messages" })], nodes), out = sticksOut(drawn, nodes);
    expect(out.top).toBe(0);
    expect(out.bottom).toBe(0);
    // The arrow goes around the service between its ends, on one side.
    expect(Math.min(out.left, out.right)).toBe(0);
    expect(Math.max(out.left, out.right)).toBeGreaterThanOrEqual(18);
    const plain = sticksOut(withRoutes([arrow("ab", "a", "b")], nodes), nodes);
    expect(Math.max(plain.left, plain.right)).toBeLessThan(Math.max(out.left, out.right)); // words that show on demand take no room
    expect(sticksOut([], nodes)).toEqual({ left: 0, right: 0, top: 0, bottom: 0 });
  });
});
