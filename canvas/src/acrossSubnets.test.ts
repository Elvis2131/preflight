import { describe, expect, it } from "vitest";
import { arrange, openView, switchView } from "./arrange";
import { takenAlong } from "./boxRoom";
import { boxesUnder, containerRank, CONTAINER_SIZE, holds, overlaps, rectOf } from "./containment";
import { copyParts } from "./copyParts";
import { beside } from "./lineUp";
import { afterDrop, afterSetting, underNew, type View } from "./moves";
import { chosenWords, dropsInWords, nameBelow, placeOf, summaryOf, type Design, type Drop } from "./placement";
import { contentOf, openContent, storedOf } from "./projectContent";
import type { ProjectContent } from "./projects";
import { serialize } from "./serialize";
import { replaceAttachment, SPECS, visibleServiceNodes, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";
import { templateFiles } from "./testDesigns";
import { templateToCanvasState } from "./templateLoader";

// A service in two subnets is one card that lies over both, however it came to be in them. The drawing here is a real one:
// a network in two zones, drawn by hand, with 88 px between the subnets of the two zones. That is further apart than
// Arrange puts them, and too far for a third of a card on each. So its load balancer and its database, which are in both
// zones, stood outside. Only the names are other ones.

const outside = (n: ServiceNode) => n.data.serviceID === "aws_s3_bucket";
const shown: View = { network: true, outside };
type Place = [x: number, y: number, w?: number, h?: number];
const LAYOUT: Record<string, Place> = {
  net: [-210, -239, 1092, 865], publicA: [-129, -25, 414, 237], publicB: [373, -25, 414, 237], privateA: [-129, 240, 417, 210], privateB: [373, 240, 416, 212],
  entry: [211, -193], webA: [-32, 311], webB: [470, 309], orders: [211, 489],
};
const PARTS: Record<string, [string, string, string]> = {
  net: ["network_boundary", "aws_vpc", "VPC"], publicA: ["network_boundary", "aws_subnet", "Public Subnet A"], publicB: ["network_boundary", "aws_subnet", "Public Subnet B"],
  privateA: ["network_boundary", "aws_subnet", "Private Subnet A"], privateB: ["network_boundary", "aws_subnet", "Private Subnet B"],
  entry: ["load_balancer", "aws_lb", "Elastic Load Balancing"], webA: ["compute", "aws_instance", "Compute A"], webB: ["compute", "aws_instance", "Compute B"], orders: ["managed_database", "aws_rds_cluster", "Database"],
};
const IN: Record<string, string[]> = { publicA: ["net"], publicB: ["net"], privateA: ["net"], privateB: ["net"], entry: ["publicA", "publicB"], webA: ["privateA"], webB: ["privateB"], orders: ["privateA", "privateB"] };

// The project as the server has it. at and into change some of it.
const stored = (at: Record<string, Place> = {}, into: Record<string, string[]> = {}, network = true): ProjectContent => ({
  workload: { schema_version: "1.0.0", name: "Shop", regions: ["us-east-1"] },
  canvas: {
    nodes: [...Object.entries(PARTS).map(([id, [type, service_id, label]]) => ({ id, type, service_id, label, capability: {} })), { id: "rules", type: "network_boundary", service_id: "aws_security_group", label: "Shop rules", capability: {} }],
    edges: [...Object.entries({ ...IN, ...into }).flatMap(([from, boxes]) => boxes.map((to) => ({ id: `${from}-${to}`, from, to, type: "contained_in" }))),
      ...["entry", "webA", "webB", "orders"].map((from) => ({ id: `${from}-rules`, from, to: "rules", type: "depends_on" })),
      ...[["entry", "webA"], ["entry", "webB"], ["webA", "orders"], ["webB", "orders"]].map(([from, to]) => ({ id: `${from}-${to}`, from, to, type: "routes_to" }))],
  } as ProjectContent["canvas"],
  layout: Object.fromEntries(Object.entries({ ...LAYOUT, ...at }).map(([id, [x, y, width, height]]) => [id, { x, y, ...(width ? { width, height } : {}), placed: true }])),
  view: { network },
});
const open = (content: ProjectContent) => openContent(content, outside);
// The design as the browser has it once it has measured the cards.
const measured = (d: Design): Design => ({ edges: d.edges, nodes: d.nodes.map((n) => containerRank(n.data.serviceID) ? n : { ...n, measured: { width: 220, height: n.id === "entry" ? 88 : 99 } }) });
const drawing = (at?: Record<string, Place>, into?: Record<string, string[]>): Design => measured({ ...open(stored(at, into)), nodes: open(stored(at, into)).stored ?? open(stored(at, into)).nodes });

const get = (d: Design, id: string) => d.nodes.find((n) => n.id === id)!;
const at = (d: Design, id: string) => rectOf(get(d, id));
const under = (d: Design, id: string) => boxesUnder(get(d, id), visibleServiceNodes(d.nodes, true));
const words = (d: Design, id: string) => summaryOf(get(d, id), d, visibleServiceNodes(d.nodes, true), true, outside)?.place;
const nameOf = (d: Design) => (id: string) => get(d, id).data.label;
const choose = (d: Design, id: string, subnets: string[]): Design => afterSetting(d, { nodes: d.nodes, edges: replaceAttachment(id, SPECS.subnets, subnets, d.nodes, d.edges) }, shown);
const moved = (a: Design, b: Design) => a.nodes.filter((n) => n.data.serviceID !== "aws_security_group" && JSON.stringify(rectOf(n)) !== JSON.stringify(at(b, n.id))).map((n) => n.id);
const drag = (d: Design, id: string, dx: number, dy: number): Design & { drops: Drop[] } => {
  const along = new Set([id, ...takenAlong([id], d, visibleServiceNodes(d.nodes, true), outside)]);
  return afterDrop([id], d, d.nodes.map((n) => along.has(n.id) ? { ...n, position: { x: n.position.x + dx, y: n.position.y + dy } } : n), { ...shown, room: true });
};

// The card lies over its two subnets, below their titles, and on nothing else.
function liesOver(d: Design, id: string, subnets: string[]) {
  const card = at(d, id);
  expect(under(d, id).subnets.toSorted(), `${id} at ${JSON.stringify(card)}`).toEqual(subnets.toSorted());
  for (const s of subnets) {
    expect(card.y - at(d, s).y, `${id} below the title of ${s}`).toBeGreaterThanOrEqual(46);
    expect(card.y + card.h, `${id} ends in ${s}`).toBeLessThanOrEqual(at(d, s).y + at(d, s).h);
  }
  expect(words(d, id), `${id} needs no words about its place`).toBeUndefined();
  tidy(d, id);
}
function tidy(d: Design, id: string) {
  const card = at(d, id), { subnets, vpc } = placeOf(id, d);
  for (const n of visibleServiceNodes(d.nodes, true)) {
    if (n.id === id || n.id === vpc || subnets.includes(n.id)) continue;
    expect(overlaps(card, rectOf(n)), `${id} on ${n.id}`).toBe(false);
  }
  if (vpc) expect(card.y - at(d, vpc).y, `${id} below the title of the VPC`).toBeGreaterThanOrEqual(46);
}
const sidesAside = { entry: [0, 100], orders: [900, 700] } as Record<string, Place>;

describe("a second subnet that is chosen in the settings", () => {
  it("lays the card over both, and nothing else moves", () => {
    const one = drawing({ entry: [-60, 60], orders: [-32, 311], webA: [900, 0] }, { entry: ["publicA"], orders: ["privateA"], webA: [] });
    for (const [id, subnets, x] of [["entry", ["publicA", "publicB"], 219], ["orders", ["privateA", "privateB"], 221]] as const) {
      const both = choose(one, id, [...subnets]);
      liesOver(both, id, [...subnets]);
      expect(at(both, id), "as high as it was, in the middle").toMatchObject({ x, y: at(one, id).y });
      expect(moved(one, both)).toEqual([id]);
      expect(chosenWords(get(one, id), one, both, nameOf(one))).toBe(`${nameOf(one)(id)} is now in ${subnets.map(nameOf(one)).join(" and ")}.`);
    }
  });

  it("also from outside: above them, below them and between two others", () => {
    const from = drawing(), entry = choose(choose(from, "entry", ["publicA"]), "entry", ["publicA", "publicB"]);
    liesOver(entry, "entry", ["publicA", "publicB"]);
    const orders = choose(choose(from, "orders", ["privateA"]), "orders", ["privateA", "privateB"]);
    expect(under(orders, "orders").subnets.toSorted()).toEqual(["privateA", "privateB"]);
    tidy(orders, "orders");
  });

  it("puts the card into the subnet that is left when the other one is taken away", () => {
    const both = choose(drawing(sidesAside, { entry: [] }), "entry", ["publicA", "publicB"]);
    for (const left of ["publicA", "publicB"]) {
      const one = choose(both, "entry", [left]);
      expect(holds(at(one, left), at(one, "entry"))).toBe(true);
      expect(words(one, "entry")).toBeUndefined();
      expect(moved(both, one)).toEqual(["entry"]);
      expect(chosenWords(get(both, "entry"), both, one, nameOf(both))).toBe(`Elastic Load Balancing is now in ${nameOf(both)(left)}.`);
      tidy(one, "entry");
    }
    expect(chosenWords(get(both, "entry"), both, choose(both, "entry", []), nameOf(both))).toBe("Elastic Load Balancing is no longer in Public Subnet A and Public Subnet B.");
  });

  it("makes the subnets grow when there is no room, and what is below them goes down", () => {
    // The two servers reach so far to the middle that no card fits between them, and a second row of subnets stands below.
    const full = drawing({ entry: [900, 700], publicA: [-129, -25, 414, 150], publicB: [373, -25, 414, 150], webA: [60, 21], webB: [380, 21], orders: [-60, 290] }, { entry: [], webA: ["publicA"], webB: ["publicB"], orders: ["privateA"] });
    const both = choose(full, "entry", ["publicA", "publicB"]);
    liesOver(both, "entry", ["publicA", "publicB"]);
    const down = at(both, "privateA").y - at(full, "privateA").y;
    expect(down).toBeGreaterThan(0);
    for (const id of ["privateA", "privateB", "orders"]) {
      expect(at(both, id).x, id).toBe(at(full, id).x);
      expect(at(both, id).y - at(full, id).y, id).toBe(down);
    }
    for (const id of ["publicA", "publicB"]) expect(at(both, id)).toMatchObject({ x: at(full, id).x, y: at(full, id).y, w: at(full, id).w });
    expect(moved(full, both).toSorted()).toEqual(["entry", "orders", "privateA", "privateB", "publicA", "publicB"]);
  });

  it("says nothing when the place is the same, and names the subnets of a subnet group", () => {
    const d = drawing();
    expect(chosenWords(get(d, "entry"), d, choose(d, "entry", ["publicB", "publicA"]), nameOf(d))).toBeNull();
    const group = { ...get(d, "rules"), id: "group", data: { ...get(d, "rules").data, serviceID: "aws_db_subnet_group", label: "Data subnets" } }, was = { ...d, nodes: [...d.nodes, group] };
    expect(chosenWords(group, was, choose(was, "group", ["privateB", "privateA"]), nameOf(was))).toBe("The subnets of Data subnets are Private Subnet A and Private Subnet B now.");
  });
});

describe("subnets that do not stand side by side", () => {
  it("one above the other: the card lies over the border between them, where the name of the lower one can be read", () => {
    const from = drawing(sidesAside, { entry: ["publicA"] }), both = choose(from, "entry", ["publicA", "privateA"]);
    expect(under(both, "entry").subnets.toSorted()).toEqual(["privateA", "publicA"]);
    expect(words(both, "entry")).toBeUndefined();
    // Its name stands below the card, wherever along the border that lies.
    expect(nameBelow(get(both, "privateA"), both, visibleServiceNodes(both.nodes, true))).toBe(at(both, "entry").y + at(both, "entry").h - at(both, "privateA").y);
    expect(moved(from, both)).toEqual(["entry"]);
    tidy(both, "entry");
  });

  it.each([["a wide space between them", { publicB: [500, -25, 380, 237] }], ["across a corner", { publicB: [373, 480, 414, 130], privateB: [900, 1200, 300, 200] }]] as [string, Record<string, Place>][])("%s: beside them in the VPC, with their names", (_, places) => {
    const from = drawing({ ...places, entry: [-60, 60], orders: [900, 700] }, { entry: ["publicA"], privateB: [] }), both = choose(from, "entry", ["publicA", "publicB"]);
    expect(under(both, "entry")).toEqual({ subnets: [], vpc: "net" });
    expect(words(both, "entry")).toBe("In 2 subnets");
    expect(moved(from, both)).toEqual(["entry"]);
    tidy(both, "entry");
  });

  it("three: beside them, and across two again when the third is taken away", () => {
    const three = choose(drawing(), "entry", ["publicA", "publicB", "privateA"]);
    expect(under(three, "entry")).toEqual({ subnets: [], vpc: "net" });
    expect(words(three, "entry")).toBe("In 3 subnets");
    tidy(three, "entry");
    liesOver(choose(three, "entry", ["publicA", "publicB"]), "entry", ["publicA", "publicB"]);
  });
});

describe("a stored design in which a card stands outside its subnets", () => {
  it("opens with that card over them, and with everything else where it stood", () => {
    const content = stored(), d = open(content);
    for (const [id, subnets] of [["entry", ["publicA", "publicB"]], ["orders", ["privateA", "privateB"]]] as const) liesOver(measured(d), id, [...subnets]);
    for (const [id, [x, y, w, h]] of Object.entries(LAYOUT)) if (!["entry", "orders"].includes(id)) expect(at(d, id), id).toMatchObject({ x, y, ...(w ? { w, h } : {}) });
    expect(serialize(d.nodes, d.edges)).toEqual({ nodes: content.canvas.nodes, edges: content.canvas.edges });
    expect(contentOf(d).layout).not.toEqual(storedOf(d).layout);
    expect(storedOf(d).layout).toEqual(content.layout && { ...content.layout, rules: storedOf(d).layout!.rules });
  });

  it("puts nothing right a second time, and does the same in every window", () => {
    const saved = JSON.stringify(contentOf(open(stored()))), again = open(JSON.parse(saved));
    expect(JSON.stringify(contentOf(open(stored())))).toBe(saved);
    expect(again.stored).toBeUndefined();
    expect(JSON.stringify(contentOf(again))).toBe(saved);
  });

  it("leaves a card alone that touches all of its subnets, however little, and no other one", () => {
    for (const place of [[160, 120], [170, 40], [270, 60]] as Place[]) expect(at(open(stored({ entry: place })), "entry"), String(place)).toMatchObject({ x: place[0], y: place[1] });
    expect(open(stored({ entry: [219, 60], orders: [221, 330] })).stored).toBeUndefined();
  });

  it("puts one right that lies on the name of a subnet it is not in, also only with its words", () => {
    for (const place of [[200, 205], [160, 150], [276, 160]] as Place[]) {
      const d = open(stored({ entry: place, orders: [221, 330] }));
      liesOver(measured(d), "entry", ["publicA", "publicB"]);
      expect(d.nodes.filter((n, i) => n !== d.stored![i]).map((n) => n.id), String(place)).toEqual(["entry"]);
    }
  });

  it("puts everything right at once: opening it again moves nothing, wherever the cards were", () => {
    for (let seed = 1; seed <= 300; seed++) {
      let state = seed;
      const upTo = (n: number) => Math.floor(((state = (state * 1103515245 + 12345) % 2147483648) / 2147483648) * n), where = (): Place => [upTo(1100) - 220, upTo(900) - 250];
      const first = open(stored({ entry: where(), orders: where(), webA: where(), webB: where(), publicA: [-129, -25, 414, 130 + upTo(110)], publicB: [373, -25, 414, 130 + upTo(110)] }));
      expect(open(contentOf(first)).stored, `seed ${seed}`).toBeUndefined();
    }
  });

  it("brings one back into its only subnet", () => {
    const d = open(stored({ webA: [-32, 480], entry: [219, 60], orders: [221, 330] }));
    expect(d.stored).toBeDefined();
    expect(holds(at(d, "privateA"), at(measured(d), "webA"))).toBe(true);
    expect(d.nodes.filter((n, i) => n !== d.stored![i]).map((n) => n.id)).toEqual(["webA"]);
  });

  it("keeps every box, and leaves a card with its words where there is no room for it", () => {
    const full = stored({ webA: [60, 300], webB: [380, 300] }), d = open(full); // no room for the database between them
    expect(d.nodes.filter((n) => containerRank(n.data.serviceID)).map((n) => [n.id, rectOf(n)])).toEqual(d.stored!.filter((n) => containerRank(n.data.serviceID)).map((n) => [n.id, rectOf(n)]));
    expect(at(d, "orders")).toMatchObject({ x: 211, y: 489 });
    expect(words(measured(d), "orders")).toBe("In 2 subnets");
    liesOver(measured(d), "entry", ["publicA", "publicB"]);
  });

  it("takes a card off a subnet it is not in, and leaves one that can only stand beside its subnets", () => {
    const three = { entry: ["publicA", "publicB", "privateA"] };
    expect(at(open(stored({}, three)), "entry")).toMatchObject({ x: 211, y: -193 });
    const wrong = open(stored({ entry: [430, 300], webB: [900, 900] }, { ...three, webB: [] }));
    expect(under(wrong, "entry")).toEqual({ subnets: [], vpc: "net" });
  });

  it("waits until the network is shown when it was hidden", () => {
    const hidden = stored({}, {}, false);
    for (const place of Object.values(hidden.layout!)) Object.assign(place, { network_x: place.x, network_y: place.y, network_place: "" });
    for (const [id, boxes] of Object.entries(IN)) hidden.layout![id].network_place = ["net", ...boxes.filter((b) => b !== "net")].join(" ");
    const d = open(hidden);
    expect([d.stored, d.network]).toEqual([undefined, false]);
    const back = { nodes: switchView(d.nodes, d.edges, true, outside), edges: d.edges };
    for (const [id, subnets] of [["entry", ["publicA", "publicB"]], ["orders", ["privateA", "privateB"]]] as const) liesOver(measured(back), id, [...subnets]);
    expect(at(back, "webA")).toMatchObject({ x: -32, y: 311 });
  });
});

describe("a card that lies over two subnets and is moved", () => {
  const start = () => measured(open(stored()));
  it("stays in both while it goes on lying over both", () => {
    for (const [dx, dy] of [[0, 60], [14, 20], [-14, 80]]) {
      const d = drag(start(), "entry", dx, dy);
      expect(d.drops, `${dx}, ${dy}`).toEqual([]);
      expect(placeOf("entry", d).subnets).toEqual(["publicA", "publicB"]);
      expect(moved(start(), d).filter((id) => id !== "entry" && id !== "publicA" && id !== "publicB")).toEqual([]);
    }
  });

  it("goes into one that it is clearly dragged into, out of both, and back over both", () => {
    const one = drag(start(), "entry", -250, 30);
    expect(placeOf("entry", one).subnets).toEqual(["publicA"]);
    expect(dropsInWords(one.drops, nameOf(one))).toBe("Elastic Load Balancing is now in Public Subnet A.");
    const out = drag(start(), "entry", 0, -200);
    expect(placeOf("entry", out).subnets).toEqual([]);
    const both = drag(one, "entry", 250, 0);
    expect(placeOf("entry", both).subnets).toEqual(["publicA", "publicB"]);
    liesOver(both, "entry", ["publicA", "publicB"]);
  });

  it("goes with a subnet that is moved, and lies over both again", () => {
    const d = drag(start(), "publicB", 20, 0);
    expect(placeOf("entry", d).subnets).toEqual(["publicA", "publicB"]);
    liesOver(d, "entry", ["publicA", "publicB"]);
  });
});

describe("a card that is new", () => {
  const card = (id: string, x: number, y: number): ServiceNode => ({ id, type: "golden", position: { x, y }, data: { label: id, serviceID: "aws_elasticache_cluster", nodeType: "cache", capability: {}, placedOnCanvas: true } });

  it("from the library, and the server gives it the second subnet", () => {
    const from = drawing({ entry: [219, 60], orders: [221, 330] }), part = card("cache", 320, 80), point = { x: 430, y: 106 };
    const dropped = afterDrop(["cache"], from, [...from.nodes, part], { ...shown, room: true, at: underNew(part, from.nodes, point) });
    expect(placeOf("cache", dropped).subnets).toEqual(["publicB"]);
    const both = choose(dropped, "cache", ["publicA", "publicB"]);
    expect(under(both, "cache").subnets.toSorted()).toEqual(["publicA", "publicB"]);
    tidy(both, "cache");
    expect(at(both, "entry")).toEqual(at(from, "entry"));
  });

  it("let go in the space between the two is in both", () => {
    const from = drawing({ entry: [900, 700], orders: [221, 330] }, { entry: [] }), part = card("cache", 219, 60);
    expect(underNew(part, from.nodes, { x: 329, y: 86 }).subnets.toSorted()).toEqual(["publicA", "publicB"]);
  });

  it("duplicated or pasted lies over the same two", () => {
    let count = 0;
    const from = measured(open(stored())), copies = copyParts(["entry"], from, from, () => `copy-${++count}`), id = copies.of.get("entry")!, by = beside([get(from, "entry")], visibleServiceNodes(from.nodes, true));
    const next = { nodes: [...from.nodes, ...copies.nodes.map((n) => ({ ...n, position: { x: n.position.x + by.x, y: n.position.y + by.y } }))], edges: [...from.edges, ...copies.edges] };
    const after = afterSetting(from, next, { ...shown, ids: [id] });
    liesOver(after, id, ["publicA", "publicB"]);
    for (const n of ["entry", "webA", "webB"]) expect(at(after, n).x).toBe(at(from, n).x);
  });

  it.each(["three-tier-vpc", "simple-aws-network", "enterprise-aws-network"])("in the template %s, in two subnets of a row", (name) => {
    const canvas = Object.entries(templateFiles).find(([path]) => path.includes(`/${name}/`))![1], { nodes, edges } = templateToCanvasState({ canvas, layout: {} });
    const start: Design = { nodes: arrange(openView(nodes, edges, true, outside).nodes, edges, true, outside), edges }, drawn = visibleServiceNodes(start.nodes, true);
    const subnets = drawn.filter((n) => containerRank(n.data.serviceID) === 2), row = subnets.flatMap((a) => subnets.filter((b) => b.position.y === a.position.y && b.position.x > a.position.x).slice(0, 1).map((b) => [a.id, b.id]))[0];
    const added = { nodes: [...start.nodes, card("new", 3000, 0)], edges: [...start.edges, ...row.map((to): ServiceEdge => ({ id: `new-${to}`, source: "new", target: to, data: { edgeType: "contained_in" } }))] };
    const after = afterSetting(start, added, shown);
    expect(under(after, "new").subnets.toSorted()).toEqual(row.toSorted());
    tidy(after, "new");
  });
});

// Two rows of subnets with any space between them, with services in some, and one more card that gets two of a row.
describe("any drawing by hand", () => {
  it("has the card over both, below their titles, on nothing else, and moves only what is below", () => {
    for (let seed = 1; seed <= 400; seed++) {
      let state = seed;
      const next = () => ((state = (state * 1103515245 + 12345) % 2147483648) / 2147483648), upTo = (n: number) => Math.floor(next() * n);
      const gap = 24 + upTo(172), w = 252 + upTo(200), h = 170 + upTo(160), below = h + 24 + upTo(60);
      const box = (id: string, x: number, y: number, size = CONTAINER_SIZE.aws_subnet): ServiceNode => ({ id, type: "golden", position: { x, y }, style: { ...size }, data: { label: id, serviceID: id === "net" ? "aws_vpc" : "aws_subnet", nodeType: "network_boundary", capability: {}, placedOnCanvas: true } });
      const card = (id: string, x: number, y: number): ServiceNode => ({ id, type: "golden", position: { x, y }, measured: { width: 220, height: 63 + upTo(70) }, data: { label: id, serviceID: "aws_instance", nodeType: "compute", capability: {}, placedOnCanvas: true } });
      const nodes = [box("net", 0, 0, { width: 2 * w + gap + 100, height: 46 + below + h + 40 }), box("a", 30, 50, { width: w, height: h }), box("b", 30 + w + gap, 50 + upTo(20), { width: w, height: h - upTo(20) }),
        box("c", 30, 50 + below + 20, { width: w, height: h }), box("d", 30 + w + gap, 50 + below + 20, { width: w, height: h })];
      const edges: ServiceEdge[] = ["a", "b", "c", "d"].map((s) => ({ id: s, source: s, target: "net", data: { edgeType: "contained_in" } }));
      for (const s of ["a", "b", "c", "d"]) if (next() < 0.7) {
        const r = rectOf(nodes.find((n) => n.id === s)!);
        nodes.push(card(`in ${s}`, r.x + 16 + upTo(w - 252), r.y + 46));
        edges.push({ id: `in ${s}`, source: `in ${s}`, target: s, data: { edgeType: "contained_in" } });
      }
      nodes.push(card("new", upTo(1200), 1500));
      const start: Design = { nodes, edges }, row = next() < 0.5 ? ["a", "b"] : ["c", "d"], after = choose(start, "new", row), why = `seed ${seed}, gap ${gap}, ${row}`;
      expect(under(after, "new").subnets.toSorted(), why).toEqual(row);
      const lies = at(after, "new");
      for (const n of after.nodes) {
        const r = rectOf(n), was = at(start, n.id);
        if (n.id === "new" || n.id === "net") continue;
        if (!row.includes(n.id)) expect(overlaps(lies, r), `${why}: on ${n.id}`).toBe(false);
        else expect(lies.y - r.y, `${why}: title of ${n.id}`).toBeGreaterThanOrEqual(46);
        expect(r.x, `${why}: ${n.id} goes sideways`).toBe(was.x);
        if (row.includes("a") ? ["a", "b", "in a", "in b"].includes(n.id) : true) expect(r.y, `${why}: ${n.id}`).toBe(was.y);
        else expect(r.y, `${why}: ${n.id}`).toBeGreaterThanOrEqual(was.y);
      }
    }
  });
});
