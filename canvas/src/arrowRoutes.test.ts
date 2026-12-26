import { describe, expect, it } from "vitest";
import { arrowPath, middleOf, routeAll, routeArrows, type Box, type Part, type Point, type Route } from "./arrowRoutes";

const card = (id: string, x: number, y: number, width = 220, height = 90): Part => ({ id, x, y, width, height });
// A drawn box with its name at the top left, as a VPC or a subnet has it.
const area = (id: string, x: number, y: number, width: number, height: number): Part =>
  ({ id, x, y, width, height, area: true, titles: [{ x, y, width: Math.min(width, 180), height: 46 }] });
const arrow = (source: string, target: string, id = `${source}>${target}`) => ({ id, source, target });

const segments = ({ points }: Route) => points.slice(1).map((b, i) => [points[i], b] as const);
const length = (r: Route) => segments(r).reduce((sum, [a, b]) => sum + Math.abs(a.x - b.x) + Math.abs(a.y - b.y), 0);
const runsThrough = (r: Route, box: Box) => segments(r).some(([a, b]) => Math.max(a.x, b.x) > box.x + 0.5 && Math.min(a.x, b.x) < box.x + box.width - 0.5
  && Math.max(a.y, b.y) > box.y + 0.5 && Math.min(a.y, b.y) < box.y + box.height - 0.5);
// How far two arrows run on the same line.
const shared = (r: Route, s: Route) => Math.max(0, ...segments(r).flatMap(([a, b]) => segments(s).map(([c, d]) => {
  const along = (p: "x" | "y", q: "x" | "y") => a[p] === b[p] && c[p] === d[p] && Math.abs(a[p] - c[p]) < 6 ? Math.min(Math.max(a[q], b[q]), Math.max(c[q], d[q])) - Math.max(Math.min(a[q], b[q]), Math.min(c[q], d[q])) : 0;
  return Math.max(along("x", "y"), along("y", "x"));
})));
const farFrom = (p: Point, a: Point, b: Point) => Math.hypot(Math.max(Math.min(a.x, b.x) - p.x, 0, p.x - Math.max(a.x, b.x)), Math.max(Math.min(a.y, b.y) - p.y, 0, p.y - Math.max(a.y, b.y)));
const sides = (r: Route) => `${r.from} to ${r.to}`;

describe("which side of a service an arrow uses", () => {
  const from = card("a", 0, 0);
  it.each([
    ["to the right", 400, 0, "right to left"], ["to the left", -400, 0, "left to right"],
    ["below", 0, 300, "bottom to top"], ["above", 0, -300, "top to bottom"],
  ])("faces a service %s, in a straight line", (_where, x, y, expected) => {
    const r = routeArrows([arrow("a", "b")], [from, card("b", x, y)]).get("a>b")!;
    expect(sides(r)).toBe(expected);
    expect(r.points).toHaveLength(2);
  });

  it("never loops around its own services, wherever the other one is", () => {
    for (let x = -700; x <= 700; x += 70) for (let y = -500; y <= 500; y += 50) {
      if (Math.abs(x) < 250 && Math.abs(y) < 120) continue; // on top of each other
      const to = card("b", x, y), r = routeArrows([arrow("a", "b")], [from, to]).get("a>b")!;
      expect(runsThrough(r, from) || runsThrough(r, to), `${x} ${y}`).toBe(false);
      // Not further than from the middle of one to the middle of the other.
      expect(length(r), `${x} ${y} ${sides(r)}`).toBeLessThanOrEqual(Math.abs(x) + Math.abs(y));
      expect(r.points.length, `${x} ${y}`).toBeLessThanOrEqual(4);
    }
  });

  it("runs straight when two services are only a little out of line, and down from a wide one to what is under it", () => {
    expect(routeArrows([arrow("a", "b")], [from, card("b", 400, 14, 220, 120)]).get("a>b")!.points).toHaveLength(2);
    const wide = card("lb", 0, 0, 640, 90), under = [card("one", 10, 200), card("two", 400, 200)];
    const routes = routeArrows([arrow("lb", "one"), arrow("lb", "two")], [wide, ...under]);
    expect([...routes.values()].map((r) => [sides(r), r.points.length])).toEqual([["bottom to top", 2], ["bottom to top", 2]]);
  });

  it("has a way from a service to itself", () => {
    const r = routeArrows([arrow("a", "a")], [from]).get("a>a")!;
    expect(r.from).not.toBe(r.to);
    expect(runsThrough(r, from)).toBe(false);
  });

  it("leaves out an arrow to something that is not drawn", () => {
    expect(routeArrows([arrow("a", "gone")], [from]).size).toBe(0);
  });
});

describe("arrows next to each other", () => {
  it("are spread over the side they share", () => {
    const parts = [card("a", 0, 400, 220, 120), ...Array.from({ length: 8 }, (_, i) => card(`t${i}`, 500, i * 130))];
    const routes = [...routeArrows(parts.slice(1).map((t) => arrow("a", t.id)), parts).values()];
    let next = 0;
    for (const a of routes) for (const b of routes) if (a !== b && a.from === b.from) {
      next++;
      expect(Math.abs(a.points[0].x - b.points[0].x) + Math.abs(a.points[0].y - b.points[0].y)).toBeGreaterThanOrEqual(12);
    }
    expect(next).toBeGreaterThan(4);
    for (const a of routes) for (const b of routes) if (a !== b) expect(shared(a, b)).toBe(0);
  });

  it("do not lie on each other when one goes there and one comes back", () => {
    const routes = routeArrows([arrow("a", "b"), arrow("b", "a")], [card("a", 0, 0), card("b", 400, 0)]);
    const [there, back] = [...routes.values()];
    expect(shared(there, back)).toBe(0);
    expect(Math.abs(there.points[0].y - back.points[0].y)).toBeGreaterThanOrEqual(12);
    expect([there.points.length, back.points.length]).toEqual([2, 2]);
  });

  it("do not cross when they fan out", () => {
    const parts = [card("a", 0, 0), card("near", -320, 200), card("far", -640, 200), card("under", 0, 200)];
    const crossing = (r: Route, s: Route) => segments(r).some(([a, b]) => segments(s).some(([c, d]) => {
      const inside = (v: number, p: number, q: number) => v > Math.min(p, q) && v < Math.max(p, q);
      return a.x === b.x && c.y === d.y ? inside(a.x, c.x, d.x) && inside(c.y, a.y, b.y) : a.y === b.y && c.x === d.x ? inside(c.x, a.x, b.x) && inside(a.y, c.y, d.y) : false;
    }));
    for (const turned of [false, true]) {
      const routes = [...routeArrows(["near", "far", "under"].map((t) => turned ? arrow(t, "a") : arrow("a", t)), parts).values()];
      for (const a of routes) for (const b of routes) if (a !== b) expect(crossing(a, b)).toBe(false);
    }
  });
});

describe("sides that are free", () => {
  const row = (id: string, x: number, y: number) => card(id, x, y, 220, 100);
  it("do not turn at the same place, where nobody could say which one goes on where", () => {
    // The hybrid network of a template: above, left, right and below of one empty spot, with more arrows to the one below.
    const parts = [card("hub", 700, 380, 220, 111), card("office", 700, 0, 220, 111), card("vpn a", 480, 190), card("vpn b", 920, 190), card("dns in", 480, 570, 220, 129), card("dns out", 920, 570, 220, 129), card("app", 0, 380, 220, 187), card("test app", 0, 800, 220, 187)];
    const routes = routeArrows([arrow("app", "hub", "1"), arrow("test app", "hub", "0"), arrow("hub", "dns in", "2"), arrow("dns out", "hub", "3"), arrow("vpn a", "hub", "4"), arrow("vpn b", "hub", "5"), arrow("office", "vpn a", "6"), arrow("office", "vpn b", "7")], parts);
    for (const [id, r] of routes) for (const [other, s] of routes) if (id !== other) for (const p of r.points.slice(1, -1)) for (const [a, b] of segments(s))
      expect(farFrom(p, a, b), `${id} turns on ${other}`).toBeGreaterThanOrEqual(10);
    expect(Math.max(...[...routes.values()].map((r) => r.points.length))).toBe(3);
  });

  it("are used before the ones that are taken: one side for each arrow of a small tree, both ways", () => {
    const parts = [row("a", 0, 0), row("left", -320, 200), row("under", 0, 200), row("right", 320, 200), row("b", 0, 400)];
    const routes = routeArrows(["left", "under", "right"].flatMap((t) => [arrow("a", t), arrow(t, "b")]), parts);
    expect([...routes].sort().map(([id, r]) => `${id}: ${sides(r)}, ${r.points.length - 2} corners`)).toEqual([
      "a>left: left to top, 1 corners", "a>right: right to top, 1 corners", "a>under: bottom to top, 0 corners",
      "left>b: bottom to left, 1 corners", "right>b: bottom to right, 1 corners", "under>b: bottom to top, 0 corners"]);
  });
  it("look the same on both sides of a fan, also when the services are not equally high", () => {
    const tree = [card("a", 0, 0, 220, 115), row("left", -160, 220), row("right", 160, 220)];
    const sidesOf = (parts: Part[]) => { const r = routeArrows([arrow("a", "left"), arrow("a", "right")], parts); return ["a>left", "a>right"].map((id) => sides(r.get(id)!)); };
    expect(sidesOf(tree)).toEqual(["left to top", "right to top"]);
    // The same drawing from left to right.
    expect(sidesOf(tree.map((p) => ({ ...p, x: p.y * 2, y: p.x })))).toEqual(["top to left", "bottom to left"]);
  });
  it("never make an arrow go to the back of a service", () => {
    const parts = [row("db", 0, 0), ...Array.from({ length: 6 }, (_, i) => row(`app${i}`, 500, i * 130 - 325))];
    for (const r of routeArrows(parts.slice(1).map((p) => arrow(p.id, "db")), parts).values()) expect(r.to).not.toBe("left");
  });
});

describe("two services close to each other under a third one", () => {
  it.each([48, 60, 72])("%i pixels apart get an arrow with one corner each, without a small step on the way", (gap) => {
    const parts = [card("before", -500, 0), card("top", 0, 0), card("left", 110 - gap / 2 - 220, 118, 220, 64), card("right", 110 + gap / 2, 118, 220, 64)];
    const routes = routeArrows([arrow("before", "top"), arrow("top", "left"), arrow("top", "right")], parts);
    for (const [id, r] of routes) if (id !== "before>top") expect(r.points, JSON.stringify(r.points)).toHaveLength(3);
  });
});

describe("what an arrow goes around", () => {
  it("a service between its two ends", () => {
    const parts = [card("a", 0, 0), card("between", 0, 160), card("b", 0, 320)];
    const r = routeArrows([arrow("a", "b")], parts).get("a>b")!;
    expect(runsThrough(r, parts[1])).toBe(false);
  });

  it("not a long wall of services, when that would be a very long way", () => {
    const wall = Array.from({ length: 21 }, (_, i) => card(`w${i}`, i * 230 - 2300, 160));
    const r = routeArrows([arrow("a", "b")], [card("a", 0, 0), card("b", 0, 320), ...wall]).get("a>b")!;
    expect(length(r)).toBeLessThan(1000);
  });

  it("the name of a box", () => {
    const parts = [area("subnet", 0, 200, 300, 260), card("app", 20, 260), card("lb", 20, 0)];
    const r = routeArrows([arrow("lb", "app")], parts).get("lb>app")!;
    expect(runsThrough(r, parts[0].titles![0])).toBe(false);
    expect(runsThrough(r, parts[1]) || runsThrough(r, parts[2])).toBe(false);
  });
});

// How close an arrow runs to a border of a box that it does not cross there. Infinity when it is nowhere beside one.
const besideBorder = (r: Route, boxes: Part[]) => Math.min(Infinity, ...boxes.flatMap((b) => segments(r).flatMap(([p, q]) => {
  const upright = p.x === q.x, [from, to] = upright ? [p.y, q.y] : [p.x, q.x], [start, end] = upright ? [b.y, b.y + b.height] : [b.x, b.x + b.width];
  if (Math.min(Math.max(from, to), end) - Math.max(Math.min(from, to), start) <= 0) return [];
  return (upright ? [b.x, b.x + b.width] : [b.y, b.y + b.height]).map((at) => Math.abs((upright ? p.x : p.y) - at));
})));

describe("the borders of boxes", () => {
  // Three rows of two subnets as Arrange draws them, with one card across each pair and two in the last row.
  const rows = [0, 200, 400].flatMap((y, i) => [area(`a${i}`, 16, 46 + y, 252, i === 2 ? 330 : 176), area(`b${i}`, 292, 46 + y, 252, i === 2 ? 330 : 176)]);
  const parts = [area("vpc", 0, 0, 560, 792), ...rows, card("entry", 170, 92, 220, 110), card("app", 170, 292, 220, 110), card("cache", 170, 492, 220, 100), card("db", 170, 620, 220, 100)];

  it("are not where an arrow runs: it keeps 12 pixels beside them, inside or outside", () => {
    const routes = routeArrows([arrow("entry", "app"), arrow("app", "cache"), arrow("app", "db")], parts);
    for (const [id, r] of routes) expect(besideBorder(r, parts.filter((p) => p.area)), `${id}: ${JSON.stringify(r.points)}`).toBeGreaterThanOrEqual(12);
  });

  it("leave room for an arrow between two subnets that stand side by side", () => {
    const [server, db] = [card("server", 32, 292, 220, 110), card("db", 170, 492, 220, 100)];
    const r = routeArrows([arrow("server", "db")], [...parts.filter((p) => p.area), server, db]).get("server>db")!;
    expect(r.points.map((p) => p.x)).toEqual([252, 280, 280]);
  });

  it("leave room for two arrows to a card across two subnets, side by side", () => {
    const cards = [card("one", 32, 292, 220, 110), card("two", 308, 292, 220, 110), card("db", 170, 492, 220, 100)];
    const all = [...parts.filter((p) => p.area), ...cards], routes = [...routeArrows([arrow("one", "db"), arrow("two", "db")], all).values()];
    expect(shared(routes[0], routes[1])).toBe(0);
    for (const r of routes) {
      expect(besideBorder(r, all.filter((p) => p.area)), JSON.stringify(r.points)).toBeGreaterThanOrEqual(6);
      for (const p of all) for (const t of p.titles ?? []) expect(runsThrough(r, t), `${JSON.stringify(r.points)} ${p.id}`).toBe(false);
    }
  });
});

// A network as Arrange draws one: two rows of subnets in a VPC, each with some services, and services outside.
function randomDesign(seed: number) {
  let state = seed * 2654435761 >>> 0;
  const random = (n: number) => { state = (Math.imul(state, 1664525) + 1013904223) >>> 0; return Math.floor(state / 4294967296 * n); };
  const parts: Part[] = [area("vpc", 0, 0, 1700, 1000)];
  for (let i = 0; i < 6; i++) {
    const x = 40 + (i % 3) * 550, y = 70 + Math.floor(i / 3) * 460;
    parts.push(area(`subnet${i}`, x, y, 510, 420));
    for (let n = 0; n < 1 + random(3); n++) parts.push(card(`in${i}-${n}`, x + 20 + (n % 2) * 240, y + 70 + Math.floor(n / 2) * 170, 220, 90 + random(3) * 20));
  }
  for (let i = 0; i < 4; i++) parts.push(card(`out${i}`, -420, i * 220), card(`side${i}`, 1800, i * 220 + 30));
  const cards = parts.filter((p) => !p.area);
  const arrows = Array.from({ length: 14 }, () => arrow(cards[random(cards.length)].id, cards[random(cards.length)].id)).filter((a, i, all) => a.source !== a.target && all.findIndex((b) => b.id === a.id) === i);
  return { parts, cards, arrows, titles: parts.flatMap((p) => p.titles ?? []) };
}

describe("forty random networks", () => {
  const designs = Array.from({ length: 40 }, (_, i) => { const d = randomDesign(i + 1); return { ...d, seed: i + 1, routes: routeArrows(d.arrows, d.parts) }; });
  it("keep every arrow off the names of the boxes, off its own services and, nearly always, off the others", () => {
    let total = 0, over = 0;
    for (const { seed, cards, arrows, titles, routes } of designs) {
      expect(routes.size).toBe(arrows.length);
      for (const { id, source, target } of arrows) {
        const r = routes.get(id)!;
        for (const t of titles) expect(runsThrough(r, t), `${seed} ${id} through a name`).toBe(false);
        for (const c of cards) {
          if (c.id === source || c.id === target) expect(runsThrough(r, c), `${seed} ${id} through ${c.id}`).toBe(false);
          else if (runsThrough(r, c)) over++;
        }
        total++;
      }
    }
    expect(over / total).toBeLessThan(0.02);
  });

  it("never run on the border of a box, and seldom closer than 12 pixels to one", () => {
    let total = 0, close = 0;
    for (const { seed, parts, routes } of designs) for (const [id, r] of routes) {
      const away = besideBorder(r, parts.filter((p) => p.area));
      expect(away, `${seed} ${id}`).toBeGreaterThanOrEqual(6);
      total++;
      if (away < 12) close++;
    }
    expect(close / total).toBeLessThan(0.04);
  });

  it("do not depend on the order the arrows and the services come in", () => {
    for (const { parts, arrows, routes } of designs.slice(0, 5)) {
      const sorted = (m: Map<string, Route>) => JSON.stringify([...m].sort(([a], [b]) => a < b ? -1 : 1));
      expect(sorted(routes)).toBe(sorted(routeArrows([...arrows].reverse(), [...parts].reverse())));
    }
  });

  it("seldom let two arrows lie on each other", () => {
    let pairs = 0, lying = 0;
    for (const { routes } of designs) {
      const lines = [...routes.values()];
      lines.forEach((a, i) => lines.slice(i + 1).forEach((b) => { pairs++; if (shared(a, b) > 20) lying++; }));
    }
    expect(lying / pairs).toBeLessThan(0.002);
  });
});

describe("the line that is drawn", () => {
  const points: Point[] = [{ x: 0, y: 0 }, { x: 100, y: 0 }, { x: 100, y: 20 }, { x: 300, y: 20 }];
  it("starts and ends at its two ends, with round corners that fit", () => {
    const path = arrowPath(points);
    expect(path.startsWith("M0 0")).toBe(true);
    expect(path.endsWith("L300 20")).toBe(true);
    expect(path).toContain("L90 0Q100 0 100 10"); // half of the short part between the two corners
  });
  it("has its middle halfway along the line", () => {
    expect(middleOf(points)).toEqual({ x: 140, y: 20 });
  });
});

describe("a design with two hundred services", () => {
  // Rows of subnets with services in them, and arrows from everywhere to everywhere.
  const parts: Part[] = Array.from({ length: 24 }, (_, i) => area(`subnet${i}`, (i % 6) * 560, Math.floor(i / 6) * 900, 510, 860));
  const cards = Array.from({ length: 200 }, (_, i) => { const s = i % 24, n = Math.floor(i / 24); return card(`s${i}`, (s % 6) * 560 + 20 + (n % 2) * 240, Math.floor(s / 6) * 900 + 70 + Math.floor(n / 2) * 150); });
  const arrows = Array.from({ length: 200 }, (_, i) => arrow(`s${i}`, `s${(i * 67 + 31) % 200}`)).filter((a) => a.source !== a.target);

  it("gets all its lines after a limited amount of work, in the same way each time", () => {
    const { routes, work } = routeAll(arrows, [...parts, ...cards]);
    expect(work).toBe(Infinity); // more than there is time for, so they are shared out
    expect(routes.size).toBe(arrows.length);
    const titles = parts.flatMap((p) => p.titles ?? []);
    let through = 0;
    for (const { id, source, target } of arrows) {
      const r = routes.get(id)!, own = cards.filter((c) => c.id === source || c.id === target);
      for (const c of own) expect(runsThrough(r, c), `${id} through ${c.id}`).toBe(false);
      if (titles.some((t) => runsThrough(r, t))) through++;
      for (const [a, b] of segments(r)) expect(a.x === b.x || a.y === b.y, id).toBe(true);
    }
    expect(through / arrows.length).toBeLessThan(0.1);
    expect(JSON.stringify([...routeAll([...arrows].reverse(), [...cards, ...parts]).routes].sort())).toBe(JSON.stringify([...routes].sort()));
  });
});
