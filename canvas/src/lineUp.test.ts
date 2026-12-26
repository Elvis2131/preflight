import { describe, expect, it } from "vitest";
import { openView } from "./arrange";
import { withLaid } from "./boxRoom";
import { boxesUnder, CONTAINER_SIZE, containerRank, overlaps, rectOf } from "./containment";
import { beside, lineUp, linedUpWords, toTheRight, type Lining } from "./lineUp";
import { dropAll, type Design } from "./placement";
import { visibleServiceNodes, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";
import { templateToCanvasState } from "./templateLoader";
import type { CanvasDocument } from "./types";

type Kind = ServiceNode["data"]["nodeType"];
const part = (id: string, serviceID: string, nodeType: Kind, x = 0, y = 0, w?: number, h?: number): ServiceNode => ({
  id, type: "golden", position: { x, y }, ...(CONTAINER_SIZE[serviceID] ? { style: w ? { width: w, height: h } : { ...CONTAINER_SIZE[serviceID] } } : { measured: { width: w ?? 220, height: h ?? 100 } }),
  data: { label: id, serviceID, nodeType, capability: {}, placedOnCanvas: true },
});
const app = (id: string, x: number, y: number, w?: number, h?: number) => part(id, "aws_instance", "compute", x, y, w, h);
const inside = (source: string, target: string): ServiceEdge => ({ id: `${source}:${target}`, source, target, data: { edgeType: "contained_in" } });
const never = () => false;
const alone = (...nodes: ServiceNode[]): Design => ({ nodes, edges: [] });
const run = (how: Lining, ids: string[], d: Design) => {
  const { laid, stayed } = lineUp(how, ids, d, d.nodes, never), nodes = withLaid(d.nodes, laid);
  return { stayed, nodes, at: (id: string) => { const { x, y } = rectOf(nodes.find((n) => n.id === id)!); return [x, y]; } };
};

describe("lining up", () => {
  const d = alone(app("a", 0, 0), app("b", 50, 200, 100, 60), app("c", 400, 420));
  it.each<[Lining, number[][]]>([
    ["left", [[0, 0], [0, 200], [0, 420]]], ["middle", [[200, 0], [260, 200], [200, 420]]], ["right", [[400, 0], [520, 200], [400, 420]]],
  ])("%s", (how, at) => {
    const r = run(how, ["a", "b", "c"], d);
    expect(["a", "b", "c"].map(r.at)).toEqual(at);
    expect(r.stayed).toEqual([]);
  });

  const wide = alone(app("a", 0, 0), app("b", 300, 50, 100, 60), app("c", 700, 200));
  it.each<[Lining, number[]]>([["top", [0, 0, 0]], ["centre", [100, 120, 100]], ["bottom", [200, 240, 200]]])("%s", (how, ys) => {
    const r = run(how, ["a", "b", "c"], wide);
    expect(["a", "b", "c"].map((id) => r.at(id)[1])).toEqual(ys);
  });

  it("the same gaps across and down: the first and the last stay", () => {
    const row = run("across", ["c", "a", "b"], alone(app("a", 0, 0), app("b", 240, 30), app("c", 800, 0)));
    expect(["a", "b", "c"].map(row.at)).toEqual([[0, 0], [400, 30], [800, 0]]);
    const column = run("down", ["a", "b", "c"], alone(app("a", 0, 0), app("b", 0, 110), app("c", 0, 500)));
    expect(["a", "b", "c"].map(column.at)).toEqual([[0, 0], [0, 250], [0, 500]]);
  });

  it("does not put one part on another: the one in the way of the others stays", () => {
    const r = run("left", ["a", "b"], alone(app("a", 0, 0), app("b", 300, 0)));
    expect([r.at("b"), r.stayed]).toEqual([[300, 0], ["b"]]);
    const over = run("left", ["a", "b"], alone(app("a", 0, 0), app("b", 300, 200), app("other", 0, 210)));
    expect(over.stayed).toEqual(["b"]);
  });

  it("two that change places do not stop each other", () => {
    const r = run("left", ["a", "b", "c"], alone(app("a", 0, 0), app("b", 200, 120), app("c", 100, 240)));
    expect(["a", "b", "c"].map((id) => r.at(id)[0])).toEqual([0, 0, 0]);
  });

  const zones: Design = { nodes: [part("vpc", "aws_vpc", "network_boundary", 0, 0, 900, 700), part("A", "aws_subnet", "network_boundary", 20, 60, 260, 200), part("B", "aws_subnet", "network_boundary", 320, 60, 300, 400), app("one", 30, 110), app("two", 360, 150), app("three", 330, 300)],
    edges: [inside("A", "vpc"), inside("B", "vpc"), inside("one", "A"), inside("two", "B"), inside("three", "B")] };
  it("keeps every part in its box", () => {
    const left = run("left", ["one", "two"], zones);
    expect(left.stayed).toEqual(["two"]);
    expect(run("left", ["two", "three"], zones).at("two")).toEqual([330, 150]);
    expect(run("top", ["one", "two"], zones).at("two")).toEqual([360, 110]);
  });

  it("a box moves with what is in it, and a part that is picked with its box moves once", () => {
    const moved = run("top", ["A", "B", "two"], { ...zones, nodes: zones.nodes.map((n) => n.id === "A" ? { ...n, position: { x: 20, y: 80 } } : n.id === "one" ? { ...n, position: { x: 30, y: 130 } } : n) });
    expect([moved.at("A"), moved.at("one"), moved.at("two")]).toEqual([[20, 60], [30, 110], [360, 150]]);
  });

  it("a part and the box it lies in are one thing, and that is said", () => {
    const { laid, stayed, units } = lineUp("left", ["A", "one"], zones, zones.nodes, never);
    expect([laid.size, stayed, units]).toEqual([0, [], 1]);
    expect(linedUpWords("left", 0, [], String, units)).toBe("Nothing moved: what lies in a box goes with it.");
  });

  it("says what stayed", () => {
    const say = (stayed: string[], moved: number) => linedUpWords("left", moved, stayed, (id) => id);
    expect(say([], 3)).toBe("Lined up on the left.");
    expect(say(["b"], 2)).toBe("Lined up on the left. b stayed: it would leave its box or cover something.");
    expect(say(["b", "c"], 2)).toBe("Lined up on the left. b and c stayed: they would leave their box or cover something.");
    expect(say(["b"], 0)).toBe("Nothing moved: the parts would leave their box or cover something.");
    expect(say([], 0)).toBe("They are in line already.");
    expect(linedUpWords("down", 0, [], String)).toBe("The gaps are the same already.");
    expect(linedUpWords("across", 1, [], String)).toBe("The gaps across are the same.");
  });
});

describe("beside", () => {
  const put = (ids: string[], d: Design) => { const by = beside(d.nodes.filter((n) => ids.includes(n.id)), d.nodes); return [by.x, by.y]; };
  it("is next to it on the right, else on the side with the shortest way to a free place", () => {
    expect(put(["a"], alone(app("a", 0, 0)))).toEqual([248, 0]);
    expect(put(["a"], alone(app("a", 0, 0), app("b", 260, 0)))).toEqual([0, 128]);
    expect(put(["a"], alone(app("a", 0, 0), app("b", 260, 0), app("c", 0, 130)))).toEqual([-248, 0]);
  });
  it("is in the same subnet when it can be, and across the same two", () => {
    const d: Design = { nodes: [part("A", "aws_subnet", "network_boundary", 0, 0, 260, 500), part("B", "aws_subnet", "network_boundary", 300, 0, 260, 500), app("one", 20, 60), app("lb", 170, 180)], edges: [] };
    expect(put(["one"], { ...d, nodes: d.nodes.filter((n) => n.id !== "lb") })).toEqual([0, 128]);
    expect(put(["lb"], d)).toEqual([0, 128]);
  });
  it("is below when it has room in its boxes on no side, however far that is", () => {
    const d = alone(part("vpc", "aws_vpc", "network_boundary", 0, 0, 400, 300), part("A", "aws_subnet", "network_boundary", 30, 70, 260, 190), app("files", 0, 320));
    expect(put(["A"], d)[0]).toBe(0);
    expect(put(["A"], d)[1]).toBeGreaterThan(250);
  });
  it("is the place of the original when that is gone, unless something else stands there", () => {
    const by = (...there: ServiceNode[]) => { const { x, y } = beside([app("a", 0, 0)], there); return [x, y]; };
    expect(by(app("b", 400, 0))).toEqual([0, 0]);
    expect(by(app("b", 100, 0))).toEqual([0, 128]);
    expect(by()).toEqual([0, 0]);
    expect(beside([], [app("b", 100, 0)])).toEqual({ x: 0, y: 0 });
  });
  it("of another drawing is to the right of everything", () => {
    expect(toTheRight([app("a", 900, 700)], [app("b", 0, 40), app("c", 300, 90)])).toEqual({ x: 520 + 84 - 900, y: 40 - 700 });
    expect(toTheRight([app("a", 900, 700)], [])).toEqual({ x: 0, y: 0 });
  });
  it("of several parts goes as one, the short way, and of a box is clear of what stands beside it", () => {
    expect(put(["a", "b"], alone(app("a", 0, 0), app("b", 1260, 40)))).toEqual([0, 168]);
    expect(put(["a", "b"], alone(app("a", 0, 0), app("b", 10, 440)))).toEqual([258, 0]);
    const d = alone(part("vpc", "aws_vpc", "network_boundary", 0, 0, 600, 400), app("files", 680, 0));
    const [x, y] = put(["vpc"], d);
    expect(d.nodes.some((n) => overlaps({ x, y, w: 600, h: 400 }, rectOf(n)))).toBe(false);
  });
});

// ---- over every template -----------------------------------------------------------------------------------------------
const files = import.meta.glob<CanvasDocument>("../../golden/templates/*/canvas.json", { eager: true, import: "default" });
it.each(Object.entries(files))("%s: lining up any parts changes nothing in the design and puts nothing on anything", (_, canvas) => {
  const { nodes: loaded, edges } = templateToCanvasState({ canvas, layout: {} });
  const nodes = openView(loaded, edges, true, never).nodes, drawn = visibleServiceNodes(nodes, true), design = { nodes, edges };
  const pairs = (list: ServiceNode[]) => { const cards = list.filter((n) => !containerRank(n.data.serviceID)).map((n) => [n.id, rectOf(n)] as const); return new Set(cards.flatMap(([a, r]) => cards.flatMap(([b, s]) => a < b && overlaps(r, s) ? [`${a} ${b}`] : []))); };
  const lies = (n: ServiceNode, all: ServiceNode[]) => { const { subnets, vpc } = boxesUnder(n, all); return { subnets: subnets.sort(), vpc }; };
  const before = pairs(drawn), under = new Map(drawn.map((n) => [n.id, lies(n, drawn)]));
  drawn.forEach((_n, i) => {
    const ids = [0, 3, 5].map((k) => drawn[(i + k) % drawn.length].id);
    for (const how of ["left", "middle", "right", "top", "centre", "bottom", "across", "down"] as const) {
      const { laid } = lineUp(how, ids, design, drawn, never), now = withLaid(drawn, laid);
      expect(dropAll(ids, drawn, now, design, never).edges).toBe(edges);
      for (const n of now) expect(lies(n, now), `${how} ${n.id}`).toEqual(under.get(n.id));
      expect([...pairs(now)].filter((p) => !before.has(p))).toEqual([]);
    }
  });
});
