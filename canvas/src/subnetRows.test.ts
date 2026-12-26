import { describe, expect, it } from "vitest";
import { straightened } from "./arrange";
import { takenAlong } from "./boxRoom";
import { boxesUnder, bottom, containerRank, holds, overlaps, rectOf, right } from "./containment";
import { afterDrop, afterSetting, keepingMoves, underNew, type View } from "./moves";
import { heightsOf, heightWithWords, nameBelow, placeOf, summaryOf, type Design } from "./placement";
import { replaceAttachment, SPECS, visibleServiceNodes, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";

// Rows of subnets as people draw them, with services in one or two of them, and what stays true whatever is moved: a
// card in two neighbours lies over both, no card hides a name, rows stay rows, and an Undo keeps what came after.

const outside = () => false, shown: View = { network: true, outside };
type Place = [x: number, y: number, w?: number, h?: number];
const part = (id: string, serviceID: string, [x, y, w, h]: Place): ServiceNode => ({
  id, type: "golden", position: { x, y }, ...(w ? { style: { width: w, height: h } } : { measured: { width: 220, height: 63 } }),
  data: { label: id, serviceID, nodeType: serviceID === "aws_lb" ? "load_balancer" : "network_boundary", capability: {}, placedOnCanvas: true },
});
const vpc = (...at: Place) => part("net", "aws_vpc", at), subnet = (id: string, ...at: Place) => part(id, "aws_subnet", at), card = (id: string, ...at: Place) => part(id, "aws_lb", at);
const inside = (source: string, target: string): ServiceEdge => ({ id: `${source}:${target}`, source, target, data: { edgeType: "contained_in" } });
// The cards are as high as they are on the screen once they are drawn.
const measured = (d: Design): Design => {
  const drawn = visibleServiceNodes(d.nodes, true);
  return { edges: d.edges, nodes: d.nodes.map((n) => {
    if (containerRank(n.data.serviceID)) return n;
    const bare = { ...n, measured: { width: 220, height: 1 } };
    return { ...n, measured: { width: 220, height: summaryOf(n, d, drawn, true, outside)?.place ? heightWithWords(bare, d) : heightsOf(bare, d)[0] } };
  }) };
};
// Two zones and two rows: Pub A and Pub B above Priv A and Priv B.
const rows = (between: number, below: number, w = 300, h = 190): Design => ({
  nodes: [vpc(0, 0, 80 + 2 * w + between, 100 + 2 * h + below), subnet("Pub A", 40, 60, w, h), subnet("Pub B", 40 + w + between, 60, w, h), subnet("Priv A", 40, 60 + h + below, w, h), subnet("Priv B", 40 + w + between, 60 + h + below, w, h)],
  edges: ["Pub A", "Pub B", "Priv A", "Priv B"].map((s) => inside(s, "net")),
});

const get = (d: Design, id: string) => d.nodes.find((n) => n.id === id)!, at = (d: Design, id: string) => rectOf(get(d, id));
const on = (d: Design, id: string) => boxesUnder(get(d, id), visibleServiceNodes(d.nodes, true)).subnets.toSorted();
const words = (d: Design, id: string) => summaryOf(get(d, id), d, visibleServiceNodes(d.nodes, true), true, outside)?.place;
const nameAt = (d: Design, id: string) => at(d, id).y + nameBelow(get(d, id), d, d.nodes);
// Subnets are chosen one by one in the settings. A card that is new stands far away first.
const choose = (d: Design, id: string, ...subnets: string[]): Design => subnets.reduce((is, _, i) => measured(afterSetting(is, { nodes: is.nodes, edges: replaceAttachment(id, SPECS.subnets, subnets.slice(0, i + 1), is.nodes, is.edges) }, shown)),
  d.nodes.some((n) => n.id === id) ? d : { ...d, nodes: [...d.nodes, card(id, 1600, 900)] });
const drag = (d: Design, id: string, dx: number, dy: number, guided = true): Design => {
  const along = new Set([id, ...takenAlong([id], d, visibleServiceNodes(d.nodes, true), outside)]);
  return measured(afterDrop([id], d, d.nodes.map((n) => along.has(n.id) ? { ...n, position: { x: n.position.x + dx, y: n.position.y + dy } } : n), { ...shown, room: true, guided }));
};

// Everything that is wrong with a drawing of one VPC.
function faults(d: Design): string[] {
  const out: string[] = [], boxes = d.nodes.filter((n) => containerRank(n.data.serviceID) === 2), cards = d.nodes.filter((n) => !containerRank(n.data.serviceID));
  for (const a of boxes) {
    if (placeOf(a.id, d).vpc && !holds(at(d, "net"), rectOf(a))) out.push(`${a.id} is not in the VPC`);
    for (const b of boxes) if (a.id < b.id && overlaps(rectOf(a), rectOf(b), 20)) out.push(`${a.id} and ${b.id} are too near`);
  }
  for (const c of cards) {
    const r = rectOf(c), { subnets } = placeOf(c.id, d), lies = on(d, c.id);
    for (const o of cards) if (o.id < c.id && overlaps(r, rectOf(o))) out.push(`${c.id} covers ${o.id}`);
    for (const b of boxes) if (!subnets.includes(b.id) && overlaps(r, rectOf(b))) out.push(`${c.id} lies on ${b.id}`);
    if (subnets.length === 1 && !holds(at(d, subnets[0]), r)) out.push(`${c.id} sticks out of ${subnets[0]}`);
    if (subnets.length === 1 && r.y < nameAt(d, subnets[0]) + 40) out.push(`${c.id} covers the name of ${subnets[0]}`);
    if (subnets.length !== 2) continue;
    const [a, b] = subnets.map((s) => at(d, s)).sort((p, q) => p.x - q.x || p.y - q.y), side = b.x >= right(a), [u, l] = [a, b].sort((p, q) => p.y - q.y), stacked = l.y >= bottom(u);
    const gap = side ? b.x - right(a) : l.y - bottom(u), facing = side ? Math.min(bottom(a), bottom(b)) - Math.max(a.y, b.y) : Math.min(right(a), right(b)) - Math.max(a.x, b.x);
    if (side !== stacked && gap <= 196 && facing >= (side ? 130 : 252) && (lies.length !== 2 || words(d, c.id))) out.push(`${c.id} is not over ${subnets}, ${gap} apart`);
    if (lies.length === 2 && side && (r.y < Math.max(a.y, b.y) + 40 || bottom(r) > Math.min(bottom(a), bottom(b)))) out.push(`${c.id} covers a name or sticks out of ${subnets}`);
    if (lies.length < 2 && !words(d, c.id)) out.push(`${c.id} does not say where it is`);
  }
  if (straightened(d.nodes, d.edges, outside) !== d.nodes) out.push("opening it again moves something");
  return out;
}

describe("a subnet that is moved", () => {
  const start = () => choose(rows(88, 40), "Entry", "Pub A", "Pub B");

  it.each([["a little", [[80, 0]]], ["and back", [[120, 0], [-120, 0]]], ["too far for one card, and to its neighbour", [[260, 0], [-324, 0]]], ["down a little", [[0, 14]]]])("%s: the card that it shares lies over both again", (_, moves) => {
    const d = moves.reduce((is, [dx, dy]) => drag(is, "Pub B", dx, dy), start());
    expect(faults(d)).toEqual([]);
    expect([on(d, "Entry"), words(d, "Entry")]).toEqual([["Pub A", "Pub B"], undefined]);
    expect(at(d, "Entry").x + 110, "in the middle").toBeCloseTo((right(at(d, "Pub A")) + at(d, "Pub B").x) / 2, 0);
  });

  it("leaves the card beside them, with its words, while they are too far apart", () => {
    const d = drag(start(), "Pub B", 260, 0);
    expect(faults(d)).toEqual([]);
    expect(words(d, "Entry")).toBe("In Pub A and Pub B");
  });
});

describe("rows of subnets", () => {
  it.each([88, 46])("%i px apart, with a card over the border at the side: a second and a third one over both, and the row stays a row", (between) => {
    let d = choose(choose(rows(between, 24), "Entry", "Pub A", "Pub B"), "Web B", "Pub B", "Priv B");
    for (const id of ["Entry two", "Entry three"]) {
      d = choose(d, id, "Pub A", "Pub B");
      expect(faults(d), id).toEqual([]);
      for (const [a, b] of [["Pub A", "Pub B"], ["Priv A", "Priv B"]]) expect([at(d, b).x - right(at(d, a)), at(d, a).x], `${a}, ${b}`).toEqual([between, 40]);
    }
    for (const id of ["Entry", "Entry two", "Entry three"]) expect(on(d, id), id).toEqual(["Pub A", "Pub B"]);
  });

  it("the lower row stays level when only one subnet above it needs more room", () => {
    const d = choose(rows(88, 24, 300, 80), "Entry", "Pub A");
    expect(faults(d)).toEqual([]);
    expect(at(d, "Priv A").y).toBeGreaterThan(rectOf(get(rows(88, 24, 300, 80), "Priv A")).y);
    expect(at(d, "Priv B").y).toBe(at(d, "Priv A").y);
  });

  it("a card in three zones stands beside them and hides no name", () => {
    const zones = ["Zone A", "Zone B", "Zone C"], d = choose({ nodes: [vpc(0, 0, 980, 330), ...zones.map((z, i) => subnet(z, 40 + i * 300, 60, 276, 190))], edges: zones.map((z) => inside(z, "net")) }, "Entry", ...zones);
    expect(faults(d)).toEqual([]);
    expect([on(d, "Entry"), words(d, "Entry")]).toEqual([[], "In Zone A, Zone B and Zone C"]);
  });
});

describe("two subnets that stand one above the other", () => {
  it.each([24, 40, 70, 120, 190])("%i px apart: the card lies over the border, and the name of the lower one stands below it", (below) => {
    const d = choose(choose(rows(60, below), "Web", "Priv A"), "Entry", "Pub A", "Priv A"), card = at(d, "Entry");
    expect(faults(d)).toEqual([]);
    expect([on(d, "Entry"), words(d, "Entry")]).toEqual([["Priv A", "Pub A"], undefined]);
    expect(nameAt(d, "Priv A")).toBe(bottom(card));
    expect(at(d, "Web").y).toBeGreaterThanOrEqual(bottom(card) + 40);
    for (const id of ["net", "Pub A", "Pub B", "Priv B"]) expect(nameBelow(get(d, id), d, d.nodes), id).toBe(0);
  });

  it("further apart than a card is wide: the card stands beside them, with its words", () => {
    const d = choose(rows(60, 200), "Entry", "Pub A", "Priv A");
    expect(faults(d)).toEqual([]);
    expect([on(d, "Entry"), words(d, "Entry")]).toEqual([[], "In Pub A and Priv A"]);
  });
});

// Every VPC has one subnet, 20 px off its sides. What bridges the space between them would be in both VPCs.
describe("the space between two VPCs", () => {
  const two = (between: number): Design => ({
    nodes: [{ ...vpc(0, 0, 340, 330) }, { ...vpc(340 + between, 0, 340, 330), id: "other" }, subnet("One", 20, 60, 300, 200), subnet("Two", 360 + between, 60, 300, 200)], edges: [inside("One", "net"), inside("Two", "other")],
  });
  const kinds: [string, ServiceNode["data"]["nodeType"]][] = [["aws_instance", "compute"], ["aws_lambda_function", "compute"], ["aws_lb", "load_balancer"], ["aws_ec2_transit_gateway", "network_boundary"]];

  it.each([24, 60, 100])("%i px apart: nothing that is let go or moved there is in a subnet of each", (between) => {
    for (const [serviceID, nodeType] of kinds) for (let x = 100; x <= 400 + between; x += 10) {
      const d = two(between), base = card("new", x, 120), fresh = { ...base, data: { ...base.data, serviceID, nodeType } }, all = [...d.nodes, fresh], why = `${serviceID} at ${x}`;
      const dropped = afterDrop(["new"], d, all, { ...shown, room: true, at: underNew(fresh, d.nodes, { x: x + 110, y: 146 }) }), far = { nodes: [...d.nodes, { ...fresh, position: { x: 100, y: 700 } }], edges: d.edges };
      expect(placeOf("new", dropped).subnets.length, `${why}, from the library`).toBeLessThan(2);
      expect(placeOf("new", afterDrop(["new"], far, all, { ...shown, room: true })).subnets.length, `${why}, moved`).toBeLessThan(2);
    }
  });
});

describe("Undo of a choice, after parts were moved by hand", () => {
  const start = () => choose(choose(choose(rows(88, 24), "Entry", "Pub A", "Pub B"), "Web A", "Priv A"), "Web B", "Priv B");
  const undo = (from: Design, now: Design, since: Design) => measured(keepingMoves(from, now, since.nodes, shown));

  it("takes back the choice only, and what was moved stays where it was put", () => {
    const from = start(), chosen = choose(from, "Entry", "Pub A"), later = drag(drag(chosen, "Web A", -24, 10), "Web B", -30, 20), d = undo(from, later, chosen);
    expect(placeOf("Entry", d).subnets).toEqual(["Pub A", "Pub B"]);
    expect(at(d, "Entry")).toEqual(at(from, "Entry"));
    for (const id of ["Web A", "Web B"]) expect([at(d, id), at(d, id).x === at(from, id).x], id).toEqual([at(later, id), false]);
    expect(faults(d)).toEqual([]);
  });

  it("gives back exactly what was there when nothing was moved", () => {
    const from = start(), chosen = choose(from, "Entry", "Pub A");
    expect(keepingMoves(from, chosen, chosen.nodes, shown)).toBe(from);
  });

  it("lays the card over both where they stand now", () => {
    const from = start(), chosen = choose(from, "Entry", "Pub A"), later = drag(chosen, "Pub B", 40, 0), d = undo(from, later, chosen);
    expect([at(d, "Pub B").x, on(d, "Entry")]).toEqual([at(later, "Pub B").x, ["Pub A", "Pub B"]]);
    expect(faults(d)).toEqual([]);
  });
});

// Subnets in two or three rows, level or not, that get services one by one in the settings, and are dragged about.
describe("any row of choices and drags", () => {
  it.each([["level rows", 0], ["three rows", 1], ["rows drawn by hand", 2]])("%s: nothing is hidden, and every card in two neighbours lies over both", (_, kind) => {
    for (let seed = 1; seed <= 250; seed++) {
      let state = seed;
      const next = () => ((state = (state * 1103515245 + 12345) % 2147483648) / 2147483648), upTo = (n: number) => Math.floor(next() * n);
      const down = kind === 1 ? 3 : 2, across = kind === 1 ? 1 + upTo(3) : 2 + upTo(2), gx = 24 + upTo(130), gy = 24 + upTo(130), w = 260 + upTo(160), h = 170 + upTo(120), hand = (n: number) => kind === 2 ? upTo(Math.max(1, n)) : 0;
      const name = (r: number, c: number) => `${"abc"[r]}${c}`, names = Array.from({ length: across * down }, (_, i) => name(Math.floor(i / across), i % across));
      let d: Design = { nodes: [vpc(0, 0, 80 + across * (w + gx), 120 + down * (h + gy)), ...names.map((id, i) => subnet(id, 40 + (i % across) * (w + gx), 60 + Math.floor(i / across) * (h + gy) + hand(Math.min(gy - 23, 40)), w + hand(gx - 40), h))], edges: names.map((s) => inside(s, "net")) };
      const did = [`seed ${seed}`];
      for (let k = 0; k < 6; k++) {
        if (seed % 2 === 0 && k > 2 && next() < 0.7) {
          const id = next() < 0.3 ? `s${upTo(3)}` : names[upTo(names.length)], dx = upTo(200) - 100, dy = upTo(120) - 60;
          did.push(`${id} by ${dx}, ${dy}`);
          d = d.nodes.some((n) => n.id === id) ? drag(d, id, dx, dy) : d;
        } else {
          const r = upTo(down), c = upTo(across), side = across > 1 && next() < 0.5, q = upTo(down - 1), first = Math.min(c, across - 2);
          const into = next() < 0.35 ? [name(r, c)] : side ? [name(r, first), name(r, first + 1)] : [name(q, c), name(q + 1, c)];
          did.push(`s${k} into ${into.join(" and ")}`);
          d = choose(d, `s${k}`, ...into);
        }
        expect(faults(d), did.join(", ")).toEqual([]);
      }
    }
  });
});
