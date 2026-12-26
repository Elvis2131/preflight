// Where every arrow runs. It leaves and enters a service at the sides that face each other, takes the shortest way with
// the fewest corners, goes around other services where that is cheap, stays off the names of the boxes, and never runs
// along the border of one, where it would look like a part of the box. Several arrows on one side are spread. This is only a picture: it reads positions and sizes, and decides nothing.

export interface Point { x: number; y: number }
export interface Box extends Point { width: number; height: number }
export type Side = "top" | "right" | "bottom" | "left";
// Something on the drawing. An area is a box that other parts lie in, such as a subnet: arrows run through it, but not
// through its titles, the places where its name and address range stand.
export interface Part extends Box { id: string; area?: boolean; titles?: Box[] }
export interface Arrow { id: string; source: string; target: string }
export interface Route { points: Point[]; from: Side; to: Side }

export const ARROW_RADIUS = 16;
const LEAVE = 22; // the straight part at each end
const SHORTEST = 12; // when there is no room for more
const APART = 22; // between two arrows on the same side
const CORNER = 16; // no arrow closer than this to the corner of a service
const CLEARANCE = 18; // beside a service it goes around
const BESIDE = 14; // beside another arrow
const NEAR = 10; // closer than this to a service looks like touching it
const OFF_BORDER = 12; // beside the border of a box

// What each of these costs, in pixels of extra way.
const COST = { bend: 75, crossing: 15, near: 60, unlikeOthers: 35, sameSide: 25, sameSideOtherWay: 50, mostForASide: 70, lyingOnAnother: 300, onBorder: 300, nearBorder: 60, service: 600, title: 3000 };

const SIDES: Side[] = ["right", "left", "bottom", "top"];
const OUT: Record<Side, Point> = { top: { x: 0, y: -1 }, right: { x: 1, y: 0 }, bottom: { x: 0, y: 1 }, left: { x: -1, y: 0 } };
const upright = (side: Side) => side === "left" || side === "right"; // the side itself runs from top to bottom

const inOrder = <T extends { id: string }>(list: Iterable<T>) => [...list].sort((a, b) => a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
const far = (a: Point, b: Point) => Math.abs(a.x - b.x) + Math.abs(a.y - b.y);

// A side as a line: from where to where it runs, and its middle.
const spanOf = (b: Box, side: Side) => upright(side) ? { from: b.y, to: b.y + b.height, middle: b.y + b.height / 2 } : { from: b.x, to: b.x + b.width, middle: b.x + b.width / 2 };
const pointOn = (b: Box, side: Side, along: number): Point => upright(side) ? { x: side === "left" ? b.x : b.x + b.width, y: along } : { x: along, y: side === "top" ? b.y : b.y + b.height };

// Two sides that look at each other can be joined by a straight line when the services are nearly in line, or when one
// is much wider than the other. This is where that line lies.
function straightAt(a: Box, from: Side, b: Box, to: Side): number | undefined {
  if (OUT[from].x !== -OUT[to].x || OUT[from].y !== -OUT[to].y) return undefined;
  const p = pointOn(a, from, 0), q = pointOn(b, to, 0);
  if ((upright(from) ? (q.x - p.x) * OUT[from].x : (q.y - p.y) * OUT[from].y) <= 0) return undefined;
  const [small, large] = [spanOf(a, from), spanOf(b, to)].sort((s, t) => s.to - s.from - (t.to - t.from));
  const size = small.to - small.from;
  const fits = (at: number) => [small, large].every((s) => at >= s.from + CORNER && at <= s.to - CORNER);
  if (large.to - large.from >= 1.5 * size && fits(small.middle)) return small.middle;
  const between = (small.middle + large.middle) / 2;
  return Math.abs(small.middle - large.middle) <= size / 3 && fits(between) ? between : undefined;
}

// No line between these places has fewer corners than this.
function leastCorners(p: Point, from: Side, q: Point, to: Side): number {
  const ahead = (side: Side, by: 1 | -1) => by * ((q.x - p.x) * OUT[side].x + (q.y - p.y) * OUT[side].y) > 0;
  if (upright(from) !== upright(to)) return ahead(from, 1) && ahead(to, -1) ? 1 : 3;
  return from === to ? 2 : !ahead(from, 1) ? 4 : (upright(from) ? p.y === q.y : p.x === q.x) ? 0 : 2;
}

// Without double points and with one part per direction. Undefined when the line turns back on itself.
function tidy(points: Point[]): Point[] | undefined {
  const out: Point[] = [];
  for (const p of points) {
    const b = out.at(-1), a = out.at(-2);
    if (b && b.x === p.x && b.y === p.y) continue;
    if (a && b && (a.x === b.x && b.x === p.x || a.y === b.y && b.y === p.y)) {
      if ((b.x - a.x) * (p.x - b.x) + (b.y - a.y) * (p.y - b.y) < 0) return undefined;
      out[out.length - 1] = p;
    } else out.push(p);
  }
  return out;
}

// Whether a line runs through a box, or closer to it than the room it should have.
export const hits = (a: Point, b: Point, box: Box, room = 0) => Math.max(a.x, b.x) > box.x - room && Math.min(a.x, b.x) < box.x + box.width + room
  && Math.max(a.y, b.y) > box.y - room && Math.min(a.y, b.y) < box.y + box.height + room;

export type Line = readonly [Point, Point];
const lengthOf = (points: Point[]) => linesOf(points).reduce((sum, [a, b]) => sum + far(a, b), 0);
export const linesOf = (points: Point[]): Line[] => points.slice(1).map((b, i) => [points[i], b] as const);

// One straight part of an arrow as numbers, because very many are compared: it lies at this height, or this far to the
// right when it runs up or down, from here to there.
interface Stretch { flat: boolean; at: number; from: number; to: number }
const stretch = (a: Point, b: Point): Stretch => a.y === b.y ? { flat: true, at: a.y, from: Math.min(a.x, b.x), to: Math.max(a.x, b.x) } : { flat: false, at: a.x, from: Math.min(a.y, b.y), to: Math.max(a.y, b.y) };
const stretchesOf = (points: Point[]) => linesOf(points).map(([a, b]) => stretch(a, b));
// How far inside a stretch a place lies. Less than nothing when it is outside.
const within = (at: number, from: number, to: number) => Math.min(at - from, to - at);

// Another arrow on the same line for a while, or across this one. An arrow that turns on another one is as hard to tell
// from it as one that runs along it.
function meeting(a: Stretch, b: Stretch): number {
  if (a.flat === b.flat) return Math.abs(a.at - b.at) < NEAR && Math.min(a.to, b.to) > Math.max(a.from, b.from) ? COST.lyingOnAnother : 0;
  const inside = Math.min(within(b.at, a.from, a.to), within(a.at, b.from, b.to));
  return inside >= NEAR ? COST.crossing : inside > -NEAR ? COST.lyingOnAnother : 0;
}

// An arrow beside the border of a box for a while. Across it is as it should be.
function alongBorder(a: Stretch, border: Stretch): number {
  const away = Math.abs(a.at - border.at);
  return a.flat !== border.flat || away >= OFF_BORDER || Math.min(a.to, border.to) <= Math.max(a.from, border.from) ? 0 : away < OFF_BORDER / 2 ? COST.onBorder : COST.nearBorder;
}

interface Border extends Stretch { out: 1 | -1 } // to which side of it the box ends
const bordersOf = ({ x, y, width, height }: Box): Border[] => [{ flat: true, at: y, from: x, to: x + width, out: -1 }, { flat: true, at: y + height, from: x, to: x + width, out: 1 },
  { flat: false, at: x, from: y, to: y + height, out: -1 }, { flat: false, at: x + width, from: y, to: y + height, out: 1 }];

// The best lines cost much work in a large design. left is how many parts of lines may still be looked at. When that is
// not enough for the whole design, every arrow gets a share instead, and takes the best way it finds with that.
interface Work { left: number; share?: number }
const PLENTY = 500_000, TO_SHARE = 25_000, IN_A_HURRY = 100;
const LARGE = 4000; // arrows times services: here it is never enough
class TooMuch extends Error {}
const startOne = ({ work }: { work: Work }) => { if (work.share) work.left = work.share; };

interface Surroundings { services: Part[]; titles: Box[]; borders: Border[]; lines: Stretch[]; work: Work }

// What one part of a line costs. It stops counting at the limit.
function costOfPart(a: Point, b: Point, own: Part | undefined, ends: [Part, Part], { services, titles, borders, lines, work }: Surroundings, limit: number): number {
  if (--work.left < 0 && !work.share) throw new TooMuch();
  let cost = 0;
  const left = Math.min(a.x, b.x), right = Math.max(a.x, b.x), top = Math.min(a.y, b.y), bottom = Math.max(a.y, b.y);
  for (const s of services) {
    if (right <= s.x - NEAR || left >= s.x + s.width + NEAR || bottom <= s.y - NEAR || top >= s.y + s.height + NEAR) continue;
    cost += hits(a, b, s) ? ends.includes(s) ? COST.title : COST.service : s === own ? 0 : COST.near;
    if (cost >= limit) return cost;
  }
  for (const t of titles) if (right > t.x && left < t.x + t.width && bottom > t.y && top < t.y + t.height) cost += COST.title;
  if (cost >= limit) return cost;
  const line = stretch(a, b);
  let along = 0;
  for (const border of borders) if (border.flat === line.flat) along = Math.max(along, alongBorder(line, border));
  cost += along;
  for (const other of lines) {
    if (cost >= limit) return cost;
    cost += meeting(line, other);
  }
  return cost;
}

function costOf(points: Point[], ends: [Part, Part], around: Surroundings, limit: number): number {
  const last = points.length - 2;
  let cost = last * COST.bend + lengthOf(points);
  // The first and the last part touch their own service.
  for (let i = 0; i <= last && cost < limit; i++) cost += costOfPart(points[i], points[i + 1], i === 0 ? ends[0] : i === last ? ends[1] : undefined, ends, around, limit - cost);
  return cost;
}

interface Way { points: Point[]; cost: number }

// How far an arrow runs straight before it turns: far enough to be seen, and not to where a border stands beside it.
function leaveAt(p: Point, side: Side, borders: Stretch[]): number {
  const beside = borders.filter((b) => b.flat !== upright(side) && within(upright(side) ? p.y : p.x, b.from, b.to) > 0).map((b) => (b.at - (upright(side) ? p.x : p.y)) * (OUT[side].x + OUT[side].y));
  const free = [LEAVE, ...beside.flatMap((at) => [at - OFF_BORDER, at + OFF_BORDER])].filter((d) => d >= SHORTEST && d <= 60 && beside.every((at) => Math.abs(at - d) >= OFF_BORDER));
  return free.length ? free.reduce((a, b) => Math.abs(b - LEAVE) < Math.abs(a - LEAVE) ? b : a) : LEAVE;
}

// The cheapest line from p, on this side of its service, to q. First a straight one, one with one corner and one with
// two. When those run through something or along another arrow, the corners move, and a third one is allowed.
function bestWay(p: Point, from: Side, q: Point, to: Side, ends: [Part, Part], around: Surroundings, limit = Infinity): Way | undefined {
  const region: Box = { x: Math.min(p.x, q.x) - 180, y: Math.min(p.y, q.y) - 180, width: Math.abs(p.x - q.x) + 360, height: Math.abs(p.y - q.y) + 360 };
  const meets = (a: Box, b: Box) => a.x < b.x + b.width && a.x + a.width > b.x && a.y < b.y + b.height && a.y + a.height > b.y;
  const reaches = ({ flat, at, from, to }: Stretch, b: Box) => flat ? at > b.y && at < b.y + b.height && to > b.x && from < b.x + b.width : at > b.x && at < b.x + b.width && to > b.y && from < b.y + b.height;
  const inside = (b: Box): Surroundings => ({ services: around.services.filter((s) => meets(s, b)), titles: around.titles.filter((t) => meets(t, b)), borders: around.borders.filter((l) => reaches(l, b)), lines: around.lines.filter((l) => reaches(l, b)), work: around.work });
  const close = inside(region), { work } = around;
  // Where the parts between the ends can lie: halfway, beside what is in the way, and next to the arrows that run here
  // already, where there is room for one more. Not on a border.
  const placesFrom = (flat: boolean, middle: number, sides: [number, number][]): number[] => {
    const borders = close.borders.filter((b) => b.flat === flat);
    const own = [...[14, -14, 28, -28, 42, -42].map((d) => middle + d), ...sides.flatMap(([from, to]) => [from - CLEARANCE, to + CLEARANCE]), ...borders.map((b) => b.at + b.out * OFF_BORDER)];
    return [...new Set([middle, ...own.filter((at) => !borders.some((b) => Math.abs(b.at - at) < OFF_BORDER)), ...close.lines.flatMap((l) => l.flat === flat ? [l.at - BESIDE, l.at + BESIDE] : [])])];
  };
  // With little time, it only looks for a way around what the simplest lines run into.
  const simplest = work.share ? [...linesOf([p, { x: q.x, y: p.y }, q]), ...linesOf([p, { x: p.x, y: q.y }, q]), ...linesOf([p, { x: (p.x + q.x) / 2, y: p.y }, { x: (p.x + q.x) / 2, y: q.y }, q]), ...linesOf([p, { x: p.x, y: (p.y + q.y) / 2 }, { x: q.x, y: (p.y + q.y) / 2 }, q])] : [];
  if (work.share) { close.borders = []; close.lines = []; }
  const boxes = [...close.services, ...close.titles].filter((b) => !work.share || simplest.some(([from, to]) => hits(from, to, b)));
  const xs = placesFrom(false, (p.x + q.x) / 2, boxes.map((b) => [b.x, b.x + b.width])), ys = placesFrom(true, (p.y + q.y) / 2, boxes.map((b) => [b.y, b.y + b.height]));
  // Only what the line can reach has to be looked at for every line that is tried.
  const [left, right, top, bottom] = [Math.min(p.x, q.x, ...xs) - 60, Math.max(p.x, q.x, ...xs) + 60, Math.min(p.y, q.y, ...ys) - 60, Math.max(p.y, q.y, ...ys) + 60];
  const near = inside({ x: left, y: top, width: right - left, height: bottom - top });
  // Two services close to each other leave less room for the straight parts. Around one corner a shorter one is better
  // than a small step on the way.
  const facing = OUT[from].x === -OUT[to].x && OUT[from].y === -OUT[to].y, gap = (q.x - p.x) * OUT[from].x + (q.y - p.y) * OUT[from].y;
  const toCorner = (side: Side, by: 1 | -1) => { const d = by * ((q.x - p.x) * OUT[side].x + (q.y - p.y) * OUT[side].y); return upright(from) !== upright(to) && d >= SHORTEST && d < LEAVE ? d : Infinity; };
  const [most, mostAtEnd] = facing && gap > 0 ? [gap / 2, gap / 2] : [toCorner(from, 1), toCorner(to, -1)];
  let best: Way | undefined;
  const search = (start: number, end: number, corners: 2 | 3) => {
    const s = { x: p.x + OUT[from].x * Math.min(start, most), y: p.y + OUT[from].y * Math.min(start, most) }, t = { x: q.x + OUT[to].x * Math.min(end, mostAtEnd), y: q.y + OUT[to].y * Math.min(end, mostAtEnd) };
    const attempt = (known: number, ...way: Point[]) => {
      if (best && work.left <= 0) return;
      const cheapest = best?.cost ?? limit;
      // It has at least this many corners; what is left out here was tried with fewer.
      if (known + [0, 0, 1, 3][way.length] * COST.bend + far(p, s) + far(t, q) + far(s, way[0]) + far(way[0], way[way.length - 1]) + far(way[way.length - 1], t) >= cheapest) return;
      const points = tidy([p, s, ...way, t, q]);
      if (!points) return;
      const cost = costOf(points, ends, near, cheapest);
      if (cost < cheapest) best = { points, cost };
    };
    if (corners === 2) {
      attempt(0, { x: t.x, y: s.y });
      attempt(0, { x: s.x, y: t.y });
      for (const x of xs) attempt(0, { x, y: s.y }, { x, y: t.y });
      for (const y of ys) attempt(0, { x: s.x, y }, { x: t.x, y });
      return;
    }
    // What the first and the last part cost alone is known before the many ways between them are tried.
    const leaving = (to: Point) => costOfPart(s, to, ends[0], ends, near, best?.cost ?? limit), arriving = (from: Point) => costOfPart(from, t, ends[1], ends, near, best?.cost ?? limit);
    const [down, up] = [ys.map((y) => arriving({ x: t.x, y })), ys.map((y) => leaving({ x: s.x, y }))];
    for (const x of xs) {
      const over = leaving({ x, y: s.y }), back = arriving({ x, y: t.y });
      for (const [i, y] of ys.entries()) {
        attempt(over + down[i], { x, y: s.y }, { x, y }, { x: t.x, y });
        attempt(up[i] + back, { x: s.x, y }, { x, y }, { x, y: t.y });
      }
    }
  };
  const clean = () => !!best && best.cost - lengthOf(best.points) - (best.points.length - 2) * COST.bend < COST.lyingOnAnother;
  const [first, last] = [leaveAt(p, from, around.borders), leaveAt(q, to, around.borders)];
  search(first, last, 2);
  if (work.share) return best;
  if (first !== LEAVE || last !== LEAVE) search(LEAVE, LEAVE, 2);
  for (const start of [first, 36, 50, SHORTEST]) for (const end of [last, 36, 50, SHORTEST]) if (!clean()) search(start, end, 2);
  if (!clean()) search(first, last, 3);
  return best;
}

interface Planned extends Arrow { ends: [Part, Part]; from: Side; to: Side; straight?: number }

const sideKey = (part: Part, side: Side) => `${side} ${part.id}`;

// The sides each arrow uses: the ones with the cheapest way between them. A side that other arrows use costs a little,
// more so when one comes in where the other goes out, so that arrows take the free sides when those are as good. The
// second round knows what all the others took. An arrow with one corner can turn it in two ways that are as long: those
// that fan out leave across the direction of the whole drawing, and those that come together arrive across it, so that
// both halves of a fan look the same.
function chooseSides(arrows: { arrow: Arrow; ends: [Part, Part] }[], around: Surroundings): Planned[] {
  const chosen = new Map<string, Planned>();
  const used = new Map<string, [number, number]>(); // how many arrows start and how many end there
  const count = ({ ends, from, to }: Planned, by: number) => {
    for (const [end, key] of [sideKey(ends[0], from), sideKey(ends[1], to)].entries()) {
      const now = used.get(key) ?? [0, 0];
      now[end] += by;
      used.set(key, now);
    }
  };
  const crowd = (key: string, end: 0 | 1) => { const now = used.get(key); return now ? Math.min(COST.mostForASide, now[end] * COST.sameSide + now[1 - end] * COST.sameSideOtherWay) : 0; };
  const centre = (b: Box) => ({ x: b.x + b.width / 2, y: b.y + b.height / 2 });
  const way = arrows.reduce((sum, { ends: [a, b] }) => ({ x: sum.x + centre(b).x - centre(a).x, y: sum.y + centre(b).y - centre(a).y }), { x: 0, y: 0 });
  const down = Math.abs(way.y) >= Math.abs(way.x);
  const fansOut = ({ source, target }: Arrow) => arrows.filter((o) => o.arrow.source === source).length >= arrows.filter((o) => o.arrow.target === target).length;
  const order = [...arrows].sort((v, w) => far(centre(v.ends[0]), centre(v.ends[1])) - far(centre(w.ends[0]), centre(w.ends[1])));
  for (let round = 0; round < 2; round++) for (const { arrow, ends } of order) {
    startOne(around);
    const [a, b] = ends, before = chosen.get(arrow.id), leavesAcross = fansOut(arrow);
    if (before) count(before, -1);
    const pairs = SIDES.flatMap((from) => SIDES.flatMap((to) => {
      if (a === b && from === to) return [];
      const straight = straightAt(a, from, b, to);
      const p = pointOn(a, from, straight ?? spanOf(a, from).middle), q = pointOn(b, to, straight ?? spanOf(b, to).middle);
      const unlike = upright(from) !== upright(to) && (upright(from) === down) !== leavesAcross ? COST.unlikeOthers : 0;
      const extra = crowd(sideKey(a, from), 0) + crowd(sideKey(b, to), 1) + unlike;
      return [{ from, to, straight, p, q, extra, least: far(p, q) + leastCorners(p, from, q, to) * COST.bend + extra }];
    })).sort((v, w) => v.least - w.least);
    let best = pairs[0], limit = Infinity;
    for (const pair of pairs) {
      if (pair.least >= limit || limit < Infinity && around.work.share && around.work.left <= 0) break;
      const found = bestWay(pair.p, pair.from, pair.q, pair.to, ends, around, limit - pair.extra);
      if (found) [best, limit] = [pair, found.cost + pair.extra];
    }
    const planned = { ...arrow, ends, from: best.from, to: best.to, straight: best.straight };
    chosen.set(arrow.id, planned);
    count(planned, 1);
  }
  return arrows.map(({ arrow }) => chosen.get(arrow.id)!);
}

// The places for a row of arrows, in their order and at least this far apart, that cost the least together.
function cheapestPlaces(spots: number[], costs: number[][], apart: number): { places: number[]; cost: number } | undefined {
  let best = spots.map((at, i) => ({ places: [at], cost: costs[0][i] }));
  for (const cost of costs.slice(1)) {
    let before: typeof best[0] | undefined, next = 0;
    best = spots.map((at, i) => {
      for (; next < spots.length && spots[next] <= at - apart; next++) if (!before || best[next].cost < before.cost) before = best[next];
      return before ? { places: [...before.places, at], cost: before.cost + cost[i] } : { places: [], cost: Infinity };
    });
  }
  const found = best.reduce((a, b) => b.cost < a.cost ? b : a, { places: [] as number[], cost: Infinity });
  return found.cost < Infinity ? found : undefined;
}

// Where on its side each arrow starts and ends. The ones that go further around the corner are further out, so that
// arrows from one side do not cross each other.
function spread(planned: Planned[], around: Surroundings): Map<string, [number, number]> {
  const at = new Map<string, [number, number]>(planned.map((a) => [a.id, [spanOf(a.ends[0], a.from).middle, spanOf(a.ends[1], a.to).middle]]));
  const groups = new Map<string, { arrow: Planned; end: 0 | 1 }[]>();
  for (const arrow of planned) for (const end of [0, 1] as const) {
    const key = sideKey(arrow.ends[end], end ? arrow.to : arrow.from);
    groups.set(key, [...groups.get(key) ?? [], { arrow, end }]);
  }
  for (const group of groups.values()) {
    const { arrow: first, end: at0 } = group[0], side = at0 ? first.to : first.from, span = spanOf(first.ends[at0], side);
    const own = pointOn(first.ends[at0], side, span.middle), out = OUT[side];
    const angle = ({ arrow, end }: typeof group[0]) => {
      const other = arrow.ends[end ? 0 : 1], facing = end ? arrow.from : arrow.to, q = pointOn(other, facing, spanOf(other, facing).middle);
      return Math.atan2(upright(side) ? q.y - own.y : q.x - own.x, (q.x - own.x) * out.x + (q.y - own.y) * out.y);
    };
    const row = group.map((g) => ({ ...g, angle: angle(g) })).sort((g, h) => g.angle - h.angle || (g.arrow.id < h.arrow.id ? -1 : 1));
    const step = Math.min(APART, (span.to - span.from - 2 * CORNER) / Math.max(1, row.length - 1));
    const alone = (g: typeof row[0]) => g.arrow.straight ?? span.middle;
    // The ones that want the same place stand around it. Then each keeps its distance from the one before it.
    const places = row.map((g) => { const same = row.filter((h) => alone(h) === alone(g)); return alone(g) + (same.indexOf(g) - (same.length - 1) / 2) * step; });
    for (let i = 1; i < places.length; i++) places[i] = Math.max(places[i], places[i - 1] + step);
    for (let i = places.length - 1, last = span.to - CORNER; i >= 0; i--, last = places[i + 1] - step) if (row.length > 1) places[i] = Math.min(places[i], last);
    // Between two subnets there is less room than on a free side: where an arrow would stand on a border or under a
    // name, the places are chosen by what the whole way costs from there.
    const beside = around.borders.filter((b) => b.flat === upright(side) && within(own.x * Math.abs(out.x) + own.y * Math.abs(out.y) + (out.x + out.y) * OFF_BORDER, b.from, b.to) > 0 && b.at > span.from && b.at < span.to).map((b) => b.at);
    const meets = (place: number) => {
      const p = pointOn(first.ends[at0], side, place), q = { x: p.x + out.x * LEAVE, y: p.y + out.y * LEAVE };
      return beside.some((b) => Math.abs(b - place) < OFF_BORDER) || around.titles.some((t) => hits(p, q, t));
    };
    if (!around.work.share && places.some(meets)) {
      const spots = [...new Set([...places, ...row.map(alone), ...beside.flatMap((b) => [6, 7, 8, OFF_BORDER, 18, 24, 34].flatMap((d) => [b - d, b + d]))])].filter((s) => within(s, span.from, span.to) >= CORNER).sort((a, b) => a - b);
      const costs = row.map(({ arrow, end }, i) => {
        const other = pointOn(arrow.ends[1 - end], end ? arrow.from : arrow.to, at.get(arrow.id)![1 - end]);
        return spots.map((s) => {
          const p = pointOn(arrow.ends[end], side, s), way = end ? bestWay(other, arrow.from, p, arrow.to, arrow.ends, around) : bestWay(p, arrow.from, other, arrow.to, arrow.ends, around);
          return (way?.cost ?? Infinity) + Math.abs(s - places[i]) / 10;
        });
      });
      const found = [APART, OFF_BORDER, NEAR].flatMap((apart) => { const f = cheapestPlaces(spots, costs, Math.min(step, apart)); return f ? [{ ...f, cost: f.cost + (APART - apart) }] : []; });
      if (found.length) places.splice(0, places.length, ...found.reduce((a, b) => b.cost < a.cost ? b : a).places);
    }
    row.forEach((g, i) => { at.get(g.arrow.id)![g.end] = places[i]; });
  }
  // An arrow that was moved at one end is moved at the other too when nothing else is there, and stays straight.
  for (const arrow of planned) {
    const own = at.get(arrow.id)!;
    if (arrow.straight === undefined || own[0] === own[1]) continue;
    const move = ([0, 1] as const).find((end) => {
      const side = end ? arrow.to : arrow.from, span = spanOf(arrow.ends[end], side), at = own[1 - end];
      return groups.get(sideKey(arrow.ends[end], side))!.length === 1 && at >= span.from + CORNER && at <= span.to - CORNER;
    });
    if (move !== undefined) own[move] = own[1 - move];
  }
  return at;
}

// Finds the lines, and says how much work it was. The same drawing always gives the same lines. In a hurry, while
// something is dragged, a good line now is better than the best one later.
export function routeAll(arrows: Arrow[], parts: Part[], hurry = false): { routes: Map<string, Route>; work: number } {
  const work: Work = { left: PLENTY };
  if (!hurry && arrows.length * parts.length <= LARGE) try {
    return { routes: routesWith(work, arrows, parts), work: PLENTY - work.left };
  } catch (e) {
    if (!(e instanceof TooMuch)) throw e;
  }
  return { routes: routesWith({ left: 0, share: hurry ? IN_A_HURRY : Math.max(30, TO_SHARE / arrows.length) }, arrows, parts), work: Infinity };
}
export const routeArrows = (arrows: Arrow[], parts: Part[]): Map<string, Route> => routeAll(arrows, parts).routes;

function routesWith(work: Work, arrows: Arrow[], parts: Part[]): Map<string, Route> {
  const byID = new Map(parts.map((p) => [p.id, p]));
  const around: Surroundings = { work, services: inOrder(parts.filter((p) => !p.area)), titles: inOrder(parts).flatMap((p) => p.titles ?? []), borders: inOrder(parts).flatMap((p) => p.area ? bordersOf(p) : []), lines: [] };
  const planned = chooseSides(inOrder(arrows).flatMap((arrow) => {
    const from = byID.get(arrow.source), to = byID.get(arrow.target);
    return from && to ? [{ arrow, ends: [from, to] as [Part, Part] }] : [];
  }), around);
  const places = spread(planned, around);
  const routes = new Map<string, Route>();
  // The shortest arrows choose first, because they have the least room.
  const ends = ({ id, ends: [a, b], from, to }: Planned) => [pointOn(a, from, places.get(id)![0]), pointOn(b, to, places.get(id)![1])] as const;
  const order = [...planned].sort((a, b) => far(...ends(a)) - far(...ends(b)));
  const lyingOnAnother = (id: string) => [...routes].some(([other, r]) => other !== id && stretchesOf(r.points).some((l) => stretchesOf(routes.get(id)!.points).some((m) => meeting(l, m) === COST.lyingOnAnother)));
  // An arrow that has its side for itself can stand a little beside the middle of it.
  const free = ({ id, ends: parts, from, to }: Planned, end: 0 | 1): number[] => {
    const side = end ? to : from, part = parts[end], span = spanOf(part, side);
    if (planned.some((o) => o.id !== id && (o.ends[0] === part && o.from === side || o.ends[1] === part && o.to === side))) return [0];
    return [0, BESIDE, -BESIDE, 2 * BESIDE, -2 * BESIDE].filter((by) => within(places.get(id)![end] + by, span.from, span.to) >= CORNER);
  };
  const route = (arrow: Planned): Point[] => {
    const [p, q] = ends(arrow), { from, to } = arrow, others = { ...around, lines: [...routes.values()].flatMap((r) => stretchesOf(r.points)) };
    startOne(around);
    let best = bestWay(p, from, q, to, arrow.ends, others);
    if (work.share) return best?.points ?? [p, q];
    const alone = bestWay(p, from, q, to, arrow.ends, around);
    if (!best || !alone) return [p, q];
    // The other arrows make it take a detour. Standing a little to the side can be enough to pass them.
    if (best.cost >= alone.cost + COST.bend) for (const one of free(arrow, 0)) for (const two of free(arrow, 1)) {
      const [a, b] = places.get(arrow.id)!, moved = Math.abs(one) + Math.abs(two);
      const found = bestWay(pointOn(arrow.ends[0], from, a + one), from, pointOn(arrow.ends[1], to, b + two), to, arrow.ends, others, best.cost - moved);
      if (found && found.cost + moved < best.cost) best = { points: found.points, cost: found.cost + moved };
    }
    return best.points;
  };
  // Those that share a line with another one try again when all the others are there.
  for (const again of [false, true]) for (const arrow of order) {
    if (again && !lyingOnAnother(arrow.id)) continue;
    routes.delete(arrow.id);
    routes.set(arrow.id, { points: route(arrow), from: arrow.from, to: arrow.to });
  }
  return routes;
}

// The line as SVG draws it, with round corners.
export function arrowPath(points: Point[]): string {
  return points.map((p, i) => {
    if (i === 0) return `M${p.x} ${p.y}`;
    const next = points[i + 1];
    if (!next) return `L${p.x} ${p.y}`;
    const before = points[i - 1], r = Math.min(ARROW_RADIUS, far(before, p) / 2, far(p, next) / 2);
    const to = (q: Point) => `${p.x + Math.sign(q.x - p.x) * r} ${p.y + Math.sign(q.y - p.y) * r}`;
    return `L${to(before)}Q${p.x} ${p.y} ${to(next)}`;
  }).join("");
}

// Halfway along the line.
export function middleOf(points: Point[]): Point {
  let left = lengthOf(points) / 2;
  for (const [a, b] of linesOf(points)) {
    const length = far(a, b);
    if (left <= length) return length ? { x: a.x + (b.x - a.x) * left / length, y: a.y + (b.y - a.y) * left / length } : a;
    left -= length;
  }
  return points[points.length - 1];
}
