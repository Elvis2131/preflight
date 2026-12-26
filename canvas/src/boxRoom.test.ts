import { describe, expect, it } from "vitest";
import { noSmaller, roomFor, roomForTaller, takenAlong, withLaid } from "./boxRoom";
import { boxesUnder, containerRank, CONTAINER_SIZE, holds, NOWHERE, overlaps, rectOf } from "./containment";
import { dropPart, placeIsShown, placeOf, type Design } from "./placement";
import { serialize } from "./serialize";
import type { ServiceEdge, ServiceNode } from "./serviceConfiguration";

type Kind = ServiceNode["data"]["nodeType"];
const part = (id: string, serviceID: string, nodeType: Kind, x = 0, y = 0, w?: number, h?: number): ServiceNode => ({
  id, type: "golden", position: { x, y }, ...(CONTAINER_SIZE[serviceID] ? { style: w ? { width: w, height: h } : { ...CONTAINER_SIZE[serviceID] } } : { measured: { width: 220, height: 130 } }),
  data: { label: id, serviceID, nodeType, capability: {}, placedOnCanvas: true },
});
const inside = (source: string, target: string): ServiceEdge => ({ id: `${source}:${target}`, source, target, data: { edgeType: "contained_in" } });
const app = (id: string, x = 0, y = 0) => part(id, "aws_instance", "compute", x, y);
const subnet = (id: string, x: number, y: number, w?: number, h?: number) => part(id, "aws_subnet", "network_boundary", x, y, w, h);
const get = (d: Design, id: string) => d.nodes.find((n) => n.id === id)!;
const at = (d: Design, id: string) => rectOf(get(d, id));
const files = (n: ServiceNode) => n.data.serviceID === "aws_s3_bucket";

// Drops a part the way the page does: what lies under it before and after decides, then the boxes make room.
function drop(d: Design, id: string, x: number, y: number, fresh = false, byHand = false): Design {
  const old = get(d, id), dx = x - old.position.x, dy = y - old.position.y;
  const along = new Set([id, ...takenAlong([id], d, d.nodes, files)]);
  const nodes = d.nodes.map((n) => along.has(n.id) ? { ...n, position: { x: n.position.x + dx, y: n.position.y + dy } } : n);
  const moved = nodes.find((n) => n.id === id)!;
  const { edges } = dropPart(moved, fresh ? NOWHERE : boxesUnder(old, d.nodes), boxesUnder(moved, nodes), { nodes, edges: d.edges }, files);
  return { nodes: withLaid(nodes, roomFor([id], { nodes, edges }, nodes, { drop: true, byHand, before: d.nodes, outside: files })), edges };
}

// Nothing lies on a box it is not in, no two boxes of a kind lie on each other, and every box holds what is in it.
function untidy(d: Design): string[] {
  const out: string[] = [];
  const boxes = d.nodes.filter((n) => containerRank(n.data.serviceID) > 0), cards = d.nodes.filter((n) => !boxes.includes(n));
  for (const b of boxes) for (const c of boxes) {
    const [p, q] = [containerRank(b.data.serviceID), containerRank(c.data.serviceID)];
    if (b.id < c.id && p === q && overlaps(rectOf(b), rectOf(c))) out.push(`${b.id} on ${c.id}`);
    if (p === 2 && q === 1) {
      if (placeOf(b.id, d).vpc === c.id ? !holds(rectOf(c), rectOf(b)) : overlaps(rectOf(b), rectOf(c))) out.push(`${b.id} and ${c.id}`);
    }
  }
  for (const n of cards) {
    const { subnets } = placeOf(n.id, d);
    for (const b of boxes.filter((x) => containerRank(x.data.serviceID) === 2)) {
      if (!subnets.includes(b.id) && overlaps(rectOf(n), rectOf(b))) out.push(`${n.id} on ${b.id}`);
      if (subnets.length === 1 && subnets[0] === b.id && !holds(rectOf(b), rectOf(n))) out.push(`${n.id} sticks out of ${b.id}`);
    }
    if (subnets.length === 1 && !placeIsShown(n, d, d.nodes)) out.push(`${n.id} is not where it says`);
    for (const m of cards) if (n.id < m.id && overlaps(rectOf(n), rectOf(m))) out.push(`${n.id} on ${m.id}`);
  }
  return out;
}

const start = (): Design => ({
  nodes: [part("Main", "aws_vpc", "network_boundary", 0, 0, 620, 420), subnet("A", 20, 60), subnet("B", 304, 60), app("app", 900, 0), app("lb", 900, 200), part("files", "aws_s3_bucket", "object_store", 900, 400)],
  edges: [inside("A", "Main"), inside("B", "Main")],
});

describe("a card dropped on a box", () => {
  it("near the edge of a subnet makes it grow around the card, and the VPC around the subnet", () => {
    const d = drop({ ...start(), nodes: start().nodes.filter((n) => n.id !== "B") }, "app", 120, 140);
    expect(at(d, "app")).toMatchObject({ x: 120, y: 140 }); // the card stays where it was put
    expect(at(d, "A")).toEqual({ x: 20, y: 60, w: 120 + 220 + 16 - 20, h: 140 + 130 + 16 - 60 });
    expect(untidy(d)).toEqual([]);
  });

  it("makes the neighbours go aside when the box needs the room", () => {
    const d = drop(start(), "app", 100, 120);
    expect(placeOf("app", d).subnets).toEqual(["A"]);
    expect(untidy(d)).toEqual([]);
  });

  it("across two subnets keeps it across them, with their titles free", () => {
    const d = drop(start(), "lb", 182, 70);
    expect(placeOf("lb", d).subnets).toEqual(["A", "B"]);
    expect(placeIsShown(get(d, "lb"), d, d.nodes)).toBe(true);
    for (const id of ["A", "B"]) expect(at(d, "lb").y - at(d, id).y).toBeGreaterThanOrEqual(46);
    expect(at(d, "A").y).toBe(at(d, "B").y);
  });

  it("on another card goes beside it", () => {
    let d = drop(start(), "app", 36, 112);
    d = drop(d, "lb", 40, 120);
    expect(placeOf("lb", d).subnets).toEqual(["A"]);
    expect(untidy(d)).toEqual([]);
  });

  it("that belongs outside the network comes to lie outside the VPC", () => {
    const d = drop(start(), "files", 40, 100);
    expect(placeOf("files", d)).toEqual({ subnets: [], vpc: null });
    expect(untidy(d)).toEqual([]);
    expect(overlaps(at(d, "files"), at(d, "Main"))).toBe(false);
  });

  it("that belongs outside the network finds the way out of the middle of a very large VPC", () => {
    const d: Design = { nodes: [part("Main", "aws_vpc", "network_boundary", 0, 0, 2600, 2400), part("Files", "aws_s3_bucket", "object_store", 3000, 0)], edges: [] };
    const after = drop(d, "Files", 1200, 1100);
    expect(overlaps(at(after, "Files"), at(after, "Main"))).toBe(false);
  });

  it("never pushes what was dropped, nor its neighbours in a circle", () => {
    // Two rows of subnets, each joined by a service across it. The lower left one is dropped over the upper left one.
    const d: Design = {
      nodes: [part("Main", "aws_vpc", "network_boundary", 0, 0, 600, 640), subnet("A", 24, 46), subnet("B", 322, 46), subnet("C", 24, 330), subnet("D", 322, 330), app("up", 180, 90), app("down", 180, 374)],
      edges: [...["A", "B", "C", "D"].map((id) => inside(id, "Main")), inside("up", "A"), inside("up", "B"), inside("down", "C"), inside("down", "D")],
    };
    const after = drop(d, "C", 10, 120);
    expect(untidy(after)).toEqual([]);
    expect(at(after, "Main").h).toBeLessThan(1400);
  });

  it("with only a corner on a subnet is not in it, and lies clear of it", () => {
    const d = drop(start(), "app", 20 + 260 + 24 + 200, 60 + 190 - 20);
    expect(placeOf("app", d).subnets).toEqual([]);
    expect(untidy(d)).toEqual([]);
  });
});

describe("something that is let go almost where it belongs", () => {
  const one = (): Design => ({ nodes: [part("Main", "aws_vpc", "network_boundary", 0, 0, 900, 700), subnet("A", 20, 60), subnet("B", 2000, 0), { ...app("app", 900, 900), measured: { width: 220, height: 84 } }], edges: [inside("A", "Main")] });
  const put = (d: Design, id: string, x: number, y: number) => drop(d, id, x, y, false, true);

  it("a subnet comes in line with the one beside it or above it, which stays where it is", () => {
    for (const [x, y, to] of [[290, 55, [304, 60]], [312, 74, [304, 60]], [28, 262, [20, 274]], [9, 281, [20, 274]], [300, 268, [304, 274]]] as const) {
      const d = put(one(), "B", x, y);
      expect([at(d, "B").x, at(d, "B").y], `${x}, ${y}`).toEqual(to);
      expect(at(d, "A")).toEqual(at(one(), "A"));
      expect(untidy(d)).toEqual([]);
    }
  });

  it("a subnet that is let go in the open stays there, and one over another one still moves it aside", () => {
    expect(at(put(one(), "B", 420, 390), "B")).toMatchObject({ x: 420, y: 390 });
    const d = put(one(), "B", 120, 90);
    expect(at(d, "B")).toMatchObject({ x: 120 });
    expect(untidy(d)).toEqual([]);
  });

  it("a card that sticks out a little comes in, and the box keeps its size", () => {
    for (const x of [70, 84]) { // 26 and 40 more than there is room for
      const d = put(one(), "app", x, 112);
      expect(placeOf("app", d).subnets).toEqual(["A"]);
      expect(at(d, "A")).toEqual(at(one(), "A"));
      expect(at(d, "app").x).toBe(20 + 260 - 16 - 220);
      expect(untidy(d)).toEqual([]);
    }
    expect(at(put(one(), "app", 120, 112), "A").w).toBe(120 + 220 + 16 - 20); // much further out, the box grows
  });

  it("a card comes to lie level with one beside it, and right under one above it", () => {
    const middle = (r: { y: number; h: number }) => r.y + r.h / 2;
    const plain = (): Design => ({ nodes: [app("api", 0, 0), { ...app("db", 900, 900), measured: { width: 220, height: 84 } }], edges: [] });
    const beside = put(plain(), "db", 320, 14); // its middle is 9 higher
    expect(middle(at(beside, "db"))).toBe(middle(at(beside, "api")));
    expect(at(beside, "db").x).toBe(320);
    const fresh = { ...plain(), nodes: plain().nodes.map((n) => n.id === "db" ? { ...n, measured: undefined } : n) };
    expect(at(put(fresh, "db", 320, 9), "db").y).toBe(0); // its height is not known yet: the upper borders lie level
    expect(at(put(plain(), "db", 8, 300), "db")).toMatchObject({ x: 0, y: 300 });
    expect(at(put(plain(), "db", 40, 300), "db")).toMatchObject({ x: 40, y: 300 }); // that far off, somebody meant it
    expect(at(drop(plain(), "db", 8, 300), "db").x).toBe(8); // the arrow keys
  });

  it("two cards in two subnets come to lie level, and each stays in its own", () => {
    const d = put({ ...start(), nodes: start().nodes.map((n) => n.id === "app" ? { ...n, position: { x: 40, y: 112 } } : n), edges: [...start().edges, inside("app", "A")] }, "lb", 324, 104);
    expect(at(d, "lb").y).toBe(at(d, "app").y);
    expect([placeOf("app", d).subnets, placeOf("lb", d).subnets]).toEqual([["A"], ["B"]]);
    expect(untidy(d)).toEqual([]);
  });

  it("subnets that are added without the mouse stand two in a row, in line, and the next row starts under the first", () => {
    let d: Design = { nodes: [part("Main", "aws_vpc", "network_boundary")], edges: [] };
    for (const id of ["A", "B", "C", "D", "E", "F"]) {
      d = { nodes: [...d.nodes, subnet(id, 16, 46)], edges: [...d.edges, inside(id, "Main")] };
      d = { ...d, nodes: withLaid(d.nodes, roomFor([id], d, d.nodes, { drop: false, outside: files })) };
      expect(untidy(d)).toEqual([]);
    }
    const { width, height } = CONTAINER_SIZE.aws_subnet;
    expect(["A", "B", "C", "D", "E", "F"].map((id) => [at(d, id).x, at(d, id).y])).toEqual([0, 1, 2].flatMap((row) => [0, 1].map((column) => [16 + column * (width + 24), 46 + row * (height + 24)])));
  });

  it("also when the first one was dropped by hand, a little off the corner", () => {
    let d: Design = { nodes: [part("Main", "aws_vpc", "network_boundary"), subnet("A", 40, 80)], edges: [inside("A", "Main")] };
    for (const id of ["B", "C", "D"]) {
      d = { nodes: [...d.nodes, subnet(id, 20, 60)], edges: [...d.edges, inside(id, "Main")] };
      d = { ...d, nodes: withLaid(d.nodes, roomFor([id], d, d.nodes, { drop: false, outside: files })) };
      expect(untidy(d)).toEqual([]);
    }
    const { width, height } = CONTAINER_SIZE.aws_subnet;
    expect(["A", "B", "C", "D"].map((id) => [at(d, id).x, at(d, id).y])).toEqual([[40, 80], [40 + width + 24, 80], [40, 80 + height + 24], [40 + width + 24, 80 + height + 24]]);
  });

  it("what the arrow keys move goes where they say", () => {
    expect(at(drop(one(), "B", 312, 74), "B")).toMatchObject({ x: 312, y: 74 });
    expect(at(drop(one(), "app", 70, 112), "app").x).toBe(70);
  });
});

describe("a box that is moved", () => {
  const filled = () => drop(drop(drop(start(), "app", 36, 112), "lb", 182, 320), "lb", 182, 116);

  it("takes along what is in it, and a VPC everything", () => {
    const d = filled();
    expect(takenAlong(["Main"], d, d.nodes, files).sort()).toEqual(["A", "B", "app", "lb"]);
    expect(takenAlong(["A"], d, d.nodes, files)).toEqual(["app"]); // lb lies across A and B
    const moved = drop(d, "Main", 1500, 900);
    expect(serialize(moved.nodes, moved.edges)).toEqual(serialize(d.nodes, d.edges));
    expect(at(moved, "app").x - at(d, "app").x).toBe(1500 - at(d, "Main").x);
    expect(untidy(moved)).toEqual([]);
  });

  it("leaves a card across two subnets in both, wherever one of them goes", () => {
    const d = filled();
    for (const [x, y] of [[20, 700], [900, 60], [-900, -400], [320, 90]]) {
      const moved = drop(d, "A", x, y);
      expect(placeOf("lb", moved).subnets).toEqual(["A", "B"]);
      expect(untidy(moved), `A at ${x}, ${y}`).toEqual([]);
    }
  });
});

describe("a place given in the settings", () => {
  const set = (d: Design, id: string, subnets: string[]): Design => {
    const edges = [...d.edges.filter((e) => e.source !== id), ...subnets.map((s) => inside(id, s))];
    return { nodes: withLaid(d.nodes, roomFor([id], { nodes: d.nodes, edges }, d.nodes, { drop: false, outside: files })), edges };
  };

  it("moves the card into the subnet, and across two that lie side by side", () => {
    const one = set(start(), "app", ["B"]);
    expect(placeIsShown(get(one, "app"), one, one.nodes)).toBe(true);
    const two = set(one, "lb", ["A", "B"]);
    expect(boxesUnder(get(two, "lb"), two.nodes).subnets.sort()).toEqual(["A", "B"]);
    expect(untidy(two)).toEqual([]);
    const both = set(two, "app", ["A", "B"]);
    expect(boxesUnder(get(both, "app"), both.nodes).subnets.sort()).toEqual(["A", "B"]);
    expect(untidy(both)).toEqual([]);
  });

  it("lays a card whose subnets are not side by side beside them in the VPC, and out of the way when it has none", () => {
    const three: Design = { ...start(), nodes: [...start().nodes, subnet("C", 20, 400)], edges: [...start().edges, inside("C", "Main")] };
    const far = set(drop(three, "C", 20, 300), "app", ["A", "B", "C"]);
    expect(boxesUnder(get(far, "app"), far.nodes)).toEqual({ subnets: [], vpc: "Main" });
    expect(untidy(far)).toEqual([]);
    const none = set(set(start(), "app", ["A"]), "app", []);
    expect(boxesUnder(get(none, "app"), none.nodes).subnets).toEqual([]);
    expect(untidy(none)).toEqual([]);
  });

  it("puts a subnet into its VPC where there is room, with what is in it", () => {
    let d: Design = { ...start(), nodes: [...start().nodes, subnet("C", 1500, 0)] };
    d = drop(d, "app", 1530, 60);
    d = set(d, "C", ["Main"]);
    expect(holds(at(d, "Main"), at(d, "C"))).toBe(true);
    expect(placeOf("app", d)).toEqual({ subnets: ["C"], vpc: "Main" });
    expect(untidy(d)).toEqual([]);
  });

  it("puts it under what is there when there is none, in line with where it was", () => {
    const d = set({ ...start(), nodes: [...start().nodes, subnet("C", 304, 60)] }, "C", ["Main"]);
    expect(at(d, "C").x).toBe(at(d, "B").x);
    expect(at(d, "C").y).toBeGreaterThanOrEqual(at(d, "B").y + at(d, "B").h + 24);
    expect(untidy(d)).toEqual([]);
  });
});

describe("a card that says more than before", () => {
  it("pushes down what is under it, and its boxes grow around all of it", () => {
    let d = drop(drop(start(), "app", 36, 106), "lb", 40, 190);
    expect(placeOf("lb", d).subnets).toEqual(["A"]);
    d = drop({ ...d, nodes: [...d.nodes, subnet("C", 1500, 0)] }, "C", 20, at(d, "A").y + at(d, "A").h + 24);
    const taller = d.nodes.map((n) => n.id === "app" ? { ...n, measured: { width: 220, height: 170 } } : n);
    const after: Design = { edges: d.edges, nodes: withLaid(taller, roomForTaller(new Map([["app", 130]]), { nodes: taller, edges: d.edges }, taller, files)) };
    expect(at(after, "app")).toMatchObject({ x: at(d, "app").x, y: at(d, "app").y, h: 170 });
    expect(at(after, "lb").y).toBe(at(d, "lb").y + 40);
    expect(untidy(after)).toEqual([]);
    expect(serialize(after.nodes, after.edges)).toEqual(serialize(d.nodes, d.edges));
  });

  it("moves a card that is in no subnet yet off the subnet it would reach", () => {
    const d: Design = { nodes: [part("Main", "aws_vpc", "network_boundary", 0, 0, 500, 500), subnet("A", 24, 200), { ...app("new", 40, 120), measured: { width: 220, height: 100 } }], edges: [inside("A", "Main")] };
    const after = { ...d, nodes: withLaid(d.nodes, roomForTaller(new Map([["new", 64]]), d, d.nodes, files)) };
    expect(overlaps(at(after, "new"), at(after, "A"))).toBe(false);
    expect(boxesUnder(get(after, "new"), after.nodes).vpc).toBe("Main");
  });

  it("moves a whole row down when the boxes in it share a card", () => {
    // C and D lie under A and B, with a database across them. Only A needs more room.
    let d = drop(start(), "app", 36, 112);
    for (const [id, x] of [["C", 20], ["D", 304]] as const) d = drop({ ...d, nodes: [...d.nodes, subnet(id, 1500, 0)] }, id, x, at(d, "A").y + at(d, "A").h + 24);
    d = drop({ ...d, nodes: [...d.nodes, app("db", 1800, 0)] }, "db", 180, at(d, "C").y + 60, true);
    expect(placeOf("db", d).subnets).toEqual(["C", "D"]);
    const taller = d.nodes.map((n) => n.id === "app" ? { ...n, measured: { width: 220, height: 170 } } : n);
    const after: Design = { edges: d.edges, nodes: withLaid(taller, roomForTaller(new Map([["app", 130]]), { nodes: taller, edges: d.edges }, taller, files)) };
    const down = at(after, "C").y - at(d, "C").y;
    expect(down).toBeGreaterThan(0);
    for (const id of ["D", "db"]) expect(at(after, id).y - at(d, id).y, id).toBe(down);
    expect(placeIsShown(get(after, "db"), after, after.nodes)).toBe(true);
    expect(untidy(after)).toEqual([]);
  });
});

describe("a full subnet that gets one more part from its settings", () => {
  // Rows of subnets under each other, and a service across every row, as in the template of a three-tier app.
  const rows = (): Design => ({
    nodes: [part("Main", "aws_vpc", "network_boundary", 0, 0, 598, 819), subnet("A1", 24, 252, 252, 187), subnet("B1", 322, 252, 252, 187), subnet("A2", 24, 463, 252, 340), subnet("B2", 322, 463, 252, 340),
      app("app", 189, 298), app("cache", 189, 509), app("db", 189, 655), part("dns", "aws_route53_record", "dns", -304, 119)],
    edges: [...["A1", "B1", "A2", "B2"].map((s) => inside(s, "Main")), inside("app", "A1"), inside("app", "B1"), ...["cache", "db"].flatMap((c) => [inside(c, "A2"), inside(c, "B2")])],
  });
  const put = (d: Design, card: ServiceNode, subnets: string[]): Design => {
    const next = { nodes: [...d.nodes, card], edges: [...d.edges, ...subnets.map((s) => inside(card.id, s))] };
    return { ...next, nodes: withLaid(next.nodes, roomFor([card.id], next, next.nodes, { drop: false, outside: files })) };
  };

  it.each([["both subnets of the row", ["A1", "B1"]], ["one of them", ["A1"]]])("grows down, and the rows below go down with what is in them: %s", (_, subnets) => {
    let d = rows();
    for (let i = 1; i <= 4; i++) {
      d = put(d, app(`more${i}`, 700, 0), subnets);
      expect(untidy(d), `part ${i}`).toEqual([]);
      expect(placeIsShown(get(d, `more${i}`), d, d.nodes), `part ${i}`).toBe(true);
      expect(at(d, "Main"), `part ${i}`).toMatchObject({ x: 0, y: 0, w: 598 });
      expect([at(d, "cache").y - at(d, "A2").y, at(d, "db").y - at(d, "A2").y]).toEqual([46, 192]);
    }
    expect(at(d, "dns")).toEqual(at(rows(), "dns"));
  });
});

describe("the smallest a box can be", () => {
  it("is around what is in it, for a subnet and for a VPC", () => {
    const d = drop(start(), "app", 36, 112), a = at(d, "A");
    expect(noSmaller(get(d, "A"), { ...a, w: 60, h: 60 }, d, d.nodes, files)).toEqual({ x: a.x, y: a.y, w: 252, h: 112 - 60 + 130 + 16 });
    expect(holds(noSmaller(get(d, "Main"), { ...at(d, "Main"), w: 60, h: 60 }, d, d.nodes, files), at(d, "B"))).toBe(true);
    const wide = { ...a, w: 700, h: 500 };
    expect(noSmaller(get(d, "A"), wide, d, d.nodes, files)).toEqual(wide);
    expect(noSmaller(get(d, "B"), { ...at(d, "B"), w: 60 }, d, d.nodes, files).w).toBe(60); // nothing is in it
  });
});

describe("any row of drops", () => {
  const random = (seed: number) => () => ((seed = (seed * 1103515245 + 12345) % 2147483648) / 2147483648);

  it("leaves a tidy drawing in which every part lies where the design says", () => {
    for (let seed = 1; seed <= 100; seed++) {
      const next = random(seed);
      let d: Design = { ...start(), nodes: [...start().nodes, app("w1", 1200, 0), app("w2", 1200, 200), subnet("C", 1500, 0), part("Second", "aws_vpc", "network_boundary", 0, 1200)] };
      for (let step = 0; step < 14; step++) {
        const id = d.nodes[Math.floor(next() * d.nodes.length)].id;
        const box = d.nodes.filter((n) => containerRank(n.data.serviceID) > 0)[Math.floor(next() * 5)];
        const to = next() < 0.75 ? at(d, box.id) : { x: 0, y: 0, w: 2000, h: 1600 };
        const was = d;
        d = drop(d, id, Math.round(to.x + (next() - 0.3) * to.w), Math.round(to.y + (next() - 0.3) * to.h));
        expect(untidy(d), `seed ${seed}, step ${step}: ${id}, from ${JSON.stringify(was.nodes.map((n) => [n.id, rectOf(n)]))}`).toEqual([]);
      }
    }
  }, 30_000); // 1400 drops: seconds on a busy machine
});
