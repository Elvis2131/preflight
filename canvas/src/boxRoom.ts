import { bottom, boxesUnder, CARD_WIDTH, containerRank, holds, overlaps, overTop, rectOf, right, SEEN, type Rect, type Under } from "./containment";
import { heightsOf, heightWithWords, placeOf, sitsOnEdge, takes, type Design } from "./placement";
import type { Outside, ServiceNode } from "./serviceConfiguration";

// boxRoom.ts: what happens to the boxes around a change. A box takes along what is in it, grows around what is dropped
// near its edge, and moves its neighbours aside when it needs the room. It is never drawn over something that is not in
// it. All of this moves and sizes things on the screen; none of it changes the design.

export const PAD = 16; // between a box and what is in it
export const TITLE = 46; // the name and the address range at the top of a box
export const BESIDE = 24; // between two subnets: a card that lies across them has a third of itself in each
const APART = 14; // between two cards
const STEP = 12;
const NEAR = 8 * STEP; // how far a drop is put right: whole steps, so that what was level with something can stay so
const ALMOST = 28; // this close to where it would lie in line, somebody meant that place
const COMES_IN = 44; // a card is nearly as wide as a new subnet, so by hand it nearly always sticks out a little
const REACH = CARD_WIDTH - 2 * SEEN; // two subnets that are further apart have no card over both
const LEVEL = 12; // this close to level with another card, or to right under it, a card comes to lie exactly so

interface Way { dx: number; dy: number }
// A card over the border between two subnets, and both of them as they are then. down is how far the lower one goes down
// before it comes to lie so, with everything in it.
interface OverBorder { card: Rect; upper: Rect; lower: Rect; down: number }

const within = (v: number, least: number, most: number) => Math.max(least, Math.min(v, Math.max(least, most)));
// How much of a card lies on the upper and on the lower one of two subnets that are this far apart. heights is without the
// words about its place, which go when it lies there.
const partsOf = ([least, on]: [number, number], space: number): [number, number] => {
  const upper = Math.round(Math.max(0.39 * (on - space), Math.min(0.6 * (on - space), 0.61 * (least - space))));
  return [upper, on - space - upper];
};
const isSubnet = (n: ServiceNode) => containerRank(n.data.serviceID) === 2;
const isBox = (n: ServiceNode) => containerRank(n.data.serviceID) > 0;
const same = (a: string[], b: string[]) => a.length === b.length && a.every((id) => b.includes(id));
export const sameRect = (a: Rect, b: Rect) => holds(a, b) && holds(b, a);
const around = (r: Rect, pad: number): Rect => ({ x: r.x - pad, y: r.y - pad, w: r.w + 2 * pad, h: r.h + 2 * pad });
const needs = (r: Rect): Rect => ({ x: r.x - PAD, y: r.y - TITLE, w: r.w + 2 * PAD, h: r.h + TITLE + PAD });
const union = (a: Rect, b: Rect): Rect => {
  const x = Math.min(a.x, b.x), y = Math.min(a.y, b.y);
  return { x, y, w: Math.max(right(a), right(b)) - x, h: Math.max(bottom(a), bottom(b)) - y };
};

// Drawing holds the places and sizes while a change is worked out. What is in which box is settled when it starts, so
// that a box that is on its way past others never picks something up.
class Drawing {
  readonly at = new Map<string, Rect>();
  readonly design: Design;
  readonly drawn: ServiceNode[];
  readonly homes: Map<string, string[]>;
  private seen: ServiceNode[] | null = null;
  private pushes = 0;

  // before is the drawing before the drop, and dropped is what was dropped. Everything else is still in the box it was in.
  constructor(design: Design, drawn: ServiceNode[], outside: Outside, before = drawn, dropped: string[] = []) {
    this.design = design;
    this.drawn = drawn;
    for (const n of drawn) this.at.set(n.id, rectOf(n));
    const lay = new Map(before.map((n) => [n.id, n]));
    this.homes = new Map(drawn.map((n) => {
      const then = dropped.includes(n.id) ? undefined : lay.get(n.id);
      const old = then && this.homeOf(then, before, outside);
      // A box that is deleted now holds nothing any more.
      const home = old?.every((id) => this.at.has(id)) ? old : this.homeOf(n, drawn, outside);
      const { vpc } = this.under(n.id);
      return [n.id, home.length === 0 && !isBox(n) && !outside(n) && vpc && dropped.includes(vpc) ? [vpc] : home];
    }));
  }

  // The box a part is in on the drawing: one, two when it lies across them, or none.
  private homeOf(n: ServiceNode, drawn: ServiceNode[], outside: Outside): string[] {
    const list = (id: string | null) => id ? [id] : [];
    if (isBox(n)) return containerRank(n.data.serviceID) === 1 ? [] : list(this.vpcOf(n.id));
    const under = boxesUnder(n, drawn), subnets = this.subnetsOf(n.id);
    if (takes(n) === "nothing") return list(under.subnets[0] ?? under.vpc);
    if (subnets.length === 1 || subnets.length > 1 && same(subnets, under.subnets)) return subnets;
    return subnets.length > 1 ? list(this.vpcOf(n.id)) : outside(n) ? [] : list(this.vpcOf(n.id) ?? under.vpc);
  }

  put(id: string, r: Rect) {
    this.at.set(id, r);
    this.seen = null;
  }

  // The parts as they lie now, for the rules that read a part.
  now(): ServiceNode[] {
    return this.seen ??= this.drawn.map((n) => {
      const { x, y, w, h } = this.at.get(n.id)!;
      return { ...n, position: { x, y }, ...(isBox(n) ? { style: { ...n.style, width: w, height: h } } : {}) };
    });
  }

  part = (id: string) => this.drawn.find((n) => n.id === id)!;
  under = (id: string, at = this.at.get(id)!): Under => boxesUnder(this.part(id), this.now(), at);
  subnetsOf = (id: string) => placeOf(id, this.design).subnets.filter((s) => this.at.has(s));
  vpcOf = (id: string) => { const { vpc } = placeOf(id, this.design); return vpc && this.at.has(vpc) ? vpc : null; };

  // What moves with boxes: everything in them, but not a card that lies across one of them and another one that stays.
  along(...ids: string[]): string[] {
    const inside = new Set(ids);
    for (const each of inside) for (const n of this.drawn) if (this.homes.get(n.id)!.includes(each)) inside.add(n.id);
    return [...inside].filter((each) => !ids.includes(each) && this.homes.get(each)!.every((home) => inside.has(home)));
  }

  move(ids: string[], dx: number, dy: number) {
    for (const each of [...ids, ...this.along(...ids)]) {
      const r = this.at.get(each)!;
      this.put(each, { ...r, x: r.x + dx, y: r.y + dy });
    }
  }

  // A box and the ones that it shares a card with. They go aside together, so that the card goes on lying across them. One
  // that is in another box, or that stays, does not go, and nothing behind it either. On the way up or down only those
  // beside it go along: the card over the border to the one above is laid again.
  private tied(id: string, stay: string[], upOrDown: boolean): string[] {
    const beside = (a: Rect, b: Rect) => right(a) <= b.x || right(b) <= a.x, level = (other: string) => isSubnet(this.part(id)) && isSubnet(this.part(other)) && this.at.get(id)!.y === this.at.get(other)!.y;
    const row = new Set([id, ...upOrDown ? this.drawn.filter((n) => n.id !== id && !stay.includes(n.id) && same(this.homes.get(id)!, this.homes.get(n.id)!) && level(n.id)).map((n) => n.id) : []]);
    const goes = (each: string, other: string) => same(this.homes.get(id)!, this.homes.get(other)!) && !stay.includes(other) && (!upOrDown || beside(this.at.get(each)!, this.at.get(other)!));
    for (const each of row) for (const homes of this.homes.values()) if (homes.includes(each)) homes.filter((home) => goes(each, home)).forEach((home) => row.add(home));
    return [...row];
  }

  // The name of a subnet stands below the cards over its upper border. This is how far down.
  private below(id: string, but?: string): number {
    const box = this.at.get(id)!;
    return overTop(box, this.drawn.filter((n) => n.id !== but && this.overBorderOf(n.id)?.[1] === id).map((n) => this.at.get(n.id)!));
  }

  // The upper and the lower one of two subnets that stand one above the other, when a card is laid over both.
  private overBorderOf(id: string): [string, string] | null {
    const homes = isBox(this.part(id)) ? [] : this.homes.get(id)!;
    if (homes.length !== 2) return null;
    const [upper, lower] = [...homes].sort((a, b) => this.at.get(a)!.y - this.at.get(b)!.y);
    return bottom(this.at.get(upper)!) <= this.at.get(lower)!.y ? [upper, lower] : null;
  }

  // grow makes a box as large as it has to be to hold r, and the box around it too. It does not grow on the sides it keeps.
  grow(id: string, r: Rect, keep: { left?: boolean; right?: boolean; top?: boolean; bottom?: boolean } = {}) {
    const old = this.at.get(id)!, want = needs(r);
    const x = keep.left ? old.x : Math.min(old.x, want.x), y = keep.top || this.below(id) > 0 ? old.y : Math.min(old.y, want.y);
    const next = { x, y, w: Math.max(right(old), keep.right ? 0 : right(want)) - x, h: Math.max(bottom(old), keep.bottom ? 0 : bottom(want)) - y };
    if (!holds(old, next)) {
      this.put(id, next);
      this.makeRoom(id, [], old);
    }
    for (const home of this.homes.get(id)!) this.grow(home, this.at.get(id)!);
  }

  // makeRoom moves aside what a box lies on now, by the shortest way, and what that comes to lie on in turn. Only things
  // in the same box can be in its way: the box around them grows, and moves its own neighbours. What sits on the edge of a
  // box is in nobody's way. by is what pushed this one, and what pushed that: they stay, so nothing is ever pushed in a
  // circle. was is this one before it grew or went aside: what stood below it goes down, and what stood on its right goes
  // to the right, so that rows stay rows and columns stay columns.
  makeRoom(id: string, by: string[] = [], was?: Rect) {
    const homes = this.homes.get(id)!, stay = [id, ...by.filter((each) => same(homes, this.homes.get(each)!))];
    for (const other of this.drawn) {
      if (stay.includes(other.id) || sitsOnEdge(other) || this.pushes > 300 || !same(homes, this.homes.get(other.id)!)) continue;
      const a = this.at.get(id)!, b = this.at.get(other.id)!;
      const gap = isBox(other) || isBox(this.part(id)) ? BESIDE : APART;
      if (!overlaps(a, b, gap - 1)) continue;
      this.pushes++;
      const toRight = (from: Rect, r: Rect) => ({ dx: right(from) + gap - r.x, dy: 0 }), toLeft = (from: Rect, r: Rect) => ({ dx: from.x - gap - right(r), dy: 0 });
      const down = (from: Rect, r: Rect) => ({ dx: 0, dy: bottom(from) + gap - r.y }), up = (from: Rect, r: Rect) => ({ dx: 0, dy: from.y - gap - bottom(r) });
      const ways = (was && b.y >= bottom(was) ? [down] : was && isBox(other) && b.x >= right(was) ? [toRight] : [toRight, toLeft, down, up]).map((clear) => {
        const aside = this.tied(other.id, stay, clear === down || clear === up);
        return { aside, ...this.wayOf(aside, stay, gap, clear(a, b), clear) };
      });
      // To the right or down when it is as short: that is where drawings grow.
      const { aside, dx, dy } = ways.reduce((best, w) => Math.abs(w.dx + w.dy) < Math.abs(best.dx + best.dy) - 1 ? w : best), then = new Map(aside.map((each) => [each, this.at.get(each)!]));
      this.move(aside, dx, dy);
      for (const each of aside) this.makeRoom(each, stay, then.get(each));
      for (const home of homes) for (const each of aside) this.grow(home, this.at.get(each)!);
    }
  }

  // How far a row goes in one direction until none of it lies on what stays. way is the least it goes.
  private wayOf(row: string[], stay: string[], gap: number, way: Way, clear: (from: Rect, r: Rect) => Way): Way {
    const pairs = row.flatMap((id) => stay.map((other) => [this.at.get(other)!, this.at.get(id)!] as const));
    for (;;) {
      const hit = pairs.find(([from, r]) => overlaps(from, { ...r, x: r.x + way.dx, y: r.y + way.dy }, gap - 1));
      if (!hit) return way;
      way = clear(...hit);
    }
  }

  // lineUp puts a subnet that was let go almost in line with others in its VPC in line with them, with the usual room
  // between them. So a row of subnets drawn by hand is a row, and what stood there already does not move. One that was
  // guided stays where it is as long as it lies on nothing.
  lineUp(id: string, guided: boolean) {
    const r = this.at.get(id)!, homes = this.homes.get(id)!;
    const others = this.drawn.filter((n) => n.id !== id && isBox(n) && homes.length > 0 && same(homes, this.homes.get(n.id)!)).map((n) => this.at.get(n.id)!);
    if (guided && others.every((o) => !overlaps(r, o, BESIDE - 1))) return;
    const close = (is: number, places: number[]) => [...places.filter((p) => Math.abs(p - is) <= ALMOST).sort((a, b) => Math.abs(a - is) - Math.abs(b - is) || a - b), is];
    const xs = close(r.x, others.flatMap((o) => [o.x, right(o) + BESIDE, o.x - BESIDE - r.w])), ys = close(r.y, others.flatMap((o) => [o.y, bottom(o) + BESIDE, o.y - BESIDE - r.h]));
    const to = xs.flatMap((x) => ys.map((y) => ({ ...r, x, y }))).find((spot) => others.every((o) => !overlaps(spot, o, BESIDE - 1)));
    if (to) this.move([id], to.x - r.x, to.y - r.y);
  }

  free(id: string, r: Rect, gap = APART): boolean {
    return this.drawn.every((n) => n.id === id || isBox(n) || !overlaps(r, this.at.get(n.id)!, gap));
  }

  // The same for a card whose boxes grow around it. What is only in other subnets moves aside with them, so it is not in
  // the way: going past it would make the boxes grow over a whole row of others. What lies over their lower border goes
  // down with that.
  private freeIn(id: string, r: Rect, subnets: string[]): boolean {
    const goes = (homes: string[]) => homes.some((h) => containerRank(this.part(h).data.serviceID) === 2) && !homes.some((h) => subnets.includes(h));
    return this.drawn.every((n) => n.id === id || isBox(n) || goes(this.homes.get(n.id)!) || subnets.includes(this.overBorderOf(n.id)?.[0] ?? "") || !overlaps(r, this.at.get(n.id)!, APART));
  }

  // The nearest place to where it is that is fine, or null.
  nearest(wanted: Rect, area: Rect, fine: (r: Rect) => boolean): Rect | null {
    if (fine(wanted)) return wanted;
    const spots: Rect[] = [];
    for (let y = area.y; y <= area.y + Math.max(0, area.h - wanted.h); y += STEP) for (let x = area.x; x <= area.x + Math.max(0, area.w - wanted.w); x += STEP) spots.push({ ...wanted, x, y });
    const far = (r: Rect) => Math.hypot(r.x - wanted.x, r.y - wanted.y);
    return spots.map((r) => ({ r, d: far(r) })).sort((a, b) => a.d - b.d || a.r.y - b.r.y || a.r.x - b.r.x).find(({ r }) => fine(r))?.r ?? null;
  }

  // Whether r lies clear of every box that the part is not in.
  private clear(id: string, r: Rect, subnets: string[], vpc: string | null): boolean {
    return this.drawn.every((n) => {
      const rank = containerRank(n.data.serviceID), box = this.at.get(n.id)!;
      if (rank === 0 || n.id === id) return true;
      if (rank === 2) return subnets.includes(n.id) || !overlaps(r, box, BESIDE / 2);
      return n.id === vpc || !overlaps(r, box, BESIDE / 2);
    });
  }

  // stretch is for a card that became taller, because it says more now. What stands under it moves down, and its boxes
  // grow around all of it. was is its height before.
  stretch(id: string, was: number) {
    const card = this.at.get(id)!, homes = this.homes.get(id)!, end = card.y + was;
    for (const n of this.drawn) {
      const other = this.at.get(n.id)!;
      if (n.id === id || isBox(n) || !this.homes.get(n.id)!.some((h) => homes.includes(h))) continue;
      if (other.y < end || other.x >= right(card) || right(other) <= card.x) continue;
      const down = bottom(card) + Math.min(other.y - end, 28) - other.y;
      if (down <= 0) continue;
      this.put(n.id, { ...other, y: other.y + down });
      this.stretch(n.id, other.h - down);
    }
    if (homes.length && !sitsOnEdge(this.part(id))) this.growAround(homes, this.at.get(id)!);
  }

  // bring moves a subnet into its VPC, to the first free place in line with the subnets there, two or more in a row and as
  // near to the column it was in as there is. It leaves it alone when it lies in its VPC already.
  bring(id: string, vpc: string) {
    const box = this.at.get(id)!, home = this.at.get(vpc)!;
    const area = { x: home.x + PAD, y: home.y + TITLE, w: home.w - 2 * PAD, h: home.h - TITLE - PAD };
    const clear = (r: Rect) => this.drawn.every((n) => n.id === id || !this.homes.get(n.id)!.includes(vpc) || !overlaps(r, this.at.get(n.id)!, BESIDE - 1));
    if (holds(home, box) && clear(box)) return;
    const others = this.drawn.filter((n) => n.id !== id && containerRank(n.data.serviceID) === 2 && this.homes.get(n.id)!.includes(vpc)).map((n) => this.at.get(n.id)!);
    // Two in a row always fit, counted from where the row starts: a first one dropped by hand is a little off the corner.
    const start = others.length ? Math.max(area.x, Math.min(...others.map((o) => o.x))) : area.x;
    const rows = { ...area, w: Math.max(area.w, start - area.x + 2 * box.w + BESIDE), h: 6000 };
    const inLine = [area, ...others.flatMap((o) => [{ x: right(o) + BESIDE, y: o.y }, { x: o.x, y: bottom(o) + BESIDE }])].map(({ x, y }) => ({ ...box, x, y }));
    const to = inLine.sort((a, b) => a.y - b.y || Math.abs(a.x - box.x) - Math.abs(b.x - box.x)).find((r) => holds(rows, r) && clear(r))
      ?? this.nearest(box, area, (r) => holds(area, r) && clear(r))
      ?? this.nearest({ ...box, x: area.x, y: bottom(home) }, { x: area.x, y: area.y, w: Math.max(area.w, box.w), h: 6000 }, clear) ?? box;
    this.move([id], to.x - box.x, to.y - box.y);
  }

  // The VPC a card lies in, also when it is in no subnet of it yet.
  private homeVPC = (id: string) => this.homes.get(id)!.find((home) => containerRank(this.part(home).data.serviceID) === 1) ?? null;

  isOn = (id: string) => same(this.under(id).subnets, this.subnetsOf(id));

  // True when a card lies where the design says, and on nothing else. One of several subnets can also lie beside them, in
  // their VPC, and name them.
  lies(id: string): boolean {
    const r = this.at.get(id)!, subnets = this.subnetsOf(id), under = this.under(id);
    const vpc = this.vpcOf(id) ?? (subnets.length > 0 ? null : this.homeVPC(id));
    if (sitsOnEdge(this.part(id)) && under.vpc !== vpc) return false;
    const on = this.isOn(id), there = on || subnets.length > 1 && under.subnets.length === 0 && under.vpc === vpc;
    // Beside its subnets it lies on none of them, or it would cover a name.
    return there && this.free(id, r, 0) && this.clear(id, r, on ? subnets : [], vpc) && this.whole(id);
  }

  // A card that is in no subnet yet lies in a VPC with all of itself, so that it is plain that it does. One that sits on
  // the edge never does.
  private whole(id: string): boolean {
    const vpc = this.subnetsOf(id).length > 0 || sitsOnEdge(this.part(id)) ? null : this.homeVPC(id);
    return !vpc || holds(this.at.get(vpc)!, this.at.get(id)!);
  }

  // True when nothing that a card lies on says something else than the design.
  agrees(id: string): boolean {
    const under = this.under(id), subnets = this.subnetsOf(id);
    return under.subnets.every((s) => subnets.includes(s)) && (subnets.length === 0 || under.vpc === null || under.vpc === this.vpcOf(id)) && this.whole(id);
  }

  // Where a card would lie level with another one, and right under one, when it is nearly there. Arrows are straight then.
  // The height of a card from the library is not known yet, so its upper border counts.
  private level(id: string): Rect {
    const card = this.at.get(id)!, others = this.drawn.filter((n) => n.id !== id && !isBox(n)).map((n) => this.at.get(n.id)!);
    const off = (middle: (r: Rect) => number) => others.map((o) => middle(o) - middle(card)).filter((d) => Math.abs(d) <= LEVEL).sort((a, b) => Math.abs(a) - Math.abs(b) || a - b)[0] ?? 0;
    return { ...card, x: card.x + off((r) => r.x + r.w / 2), y: card.y + off((r) => r.y + (this.part(id).measured ? r.h / 2 : 0)) };
  }

  // settle is for a card: it lies clear of other cards and of boxes it is not in, and its own boxes grow around it.
  // byHand is a drop with the mouse. guided is one that the lines on the drawing led to its place, or that was let go
  // without them on purpose, so it is not made level with anything here.
  settle(id: string, drop: boolean, byHand = false, guided = false) {
    const lying = byHand && !guided ? this.level(id) : this.at.get(id)!, subnets = this.subnetsOf(id);
    const border = this.overBorder(id, lying, subnets);
    if (border) return this.layOver(id, border, subnets);
    const spot = subnets.length > 0 ? this.spotIn(id, lying, subnets, drop, byHand) : null;
    if (spot) {
      this.homes.set(id, subnets);
      this.put(id, spot);
      this.growAround(subnets, spot);
      return;
    }
    // In no subnet, or in subnets that it cannot lie across: beside them, in the VPC when it has one. It says so there, and
    // is as tall as it is with those words.
    const vpc = subnets.length > 0 ? this.vpcOf(id) : this.homeVPC(id), says = subnets.length > 0 || ["subnets", "subnet", "either"].includes(takes(this.part(id)));
    const card = says ? { ...lying, h: heightWithWords(this.part(id), this.design) } : lying;
    if (subnets.length > 0) this.homes.set(id, vpc ? [vpc] : []);
    if (!vpc) {
      const fine = (at: Rect) => this.free(id, at) && this.clear(id, at, [], null), on = this.under(id).vpc;
      const r = this.nearest(card, around(card, 900), fine)
        // From the middle of a very large VPC it is further.
        ?? this.nearest(card, around(on ? this.at.get(on)! : card, 900), fine);
      if (r) this.put(id, r);
      return;
    }
    if (sitsOnEdge(this.part(id))) this.seatOnEdge(id, vpc, drop);
    else this.seatInside(id, vpc, card, drop);
  }

  // seatInside puts a part that is in the VPC and in no subnet beside what is there, or below it: the VPC grows then.
  private seatInside(id: string, vpc: string, card: Rect, drop: boolean) {
    const box = this.at.get(vpc)!, area = { x: box.x + PAD, y: box.y + TITLE, w: box.w - 2 * PAD, h: box.h - TITLE - PAD };
    const fine = (at: Rect) => this.free(id, at) && this.clear(id, at, [], vpc);
    const r = (drop ? this.nearest(card, around(card, NEAR), (at) => this.under(id, at).vpc === vpc && fine(at)) : null)
      ?? this.nearest(card, area, (at) => holds(area, at) && fine(at))
      ?? this.nearest({ ...card, x: Math.max(card.x, area.x), y: bottom(box) }, { x: area.x, y: bottom(box), w: Math.max(area.w, card.w), h: 4000 }, (at) => this.free(id, at));
    if (!r) return;
    this.put(id, r);
    this.grow(vpc, r);
  }

  // seatOnEdge puts a gateway endpoint on the upper edge of its VPC, from the right corner on. Half of it is in the VPC, so
  // the box does not grow for it. Where somebody drops it in the VPC, it stays. When the edge is full, it goes inside.
  private seatOnEdge(id: string, vpc: string, drop: boolean) {
    const card = this.at.get(id)!, box = this.at.get(vpc)!, fits = (at: Rect) => this.free(id, at) && this.under(id, at).vpc === vpc, fine = (at: Rect) => fits(at) && this.clear(id, at, [], vpc);
    const first = { ...card, x: right(box) - PAD - card.w, y: Math.round(box.y - card.h / 2) }, edge = { ...first, x: box.x + PAD, w: box.w - 2 * PAD, h: card.h };
    // A card with a long name comes close to the subnets under the edge. Only other cards make the edge full.
    const to = (drop ? this.nearest(card, around(card, NEAR), fine) : null) ?? this.nearest(first, edge, fine) ?? this.nearest(first, edge, fits);
    if (to) this.put(id, to);
    else this.seatInside(id, vpc, card, drop);
  }

  // keepOnEdge moves the ones that sat on an edge before along with it.
  keepOnEdge(before: Drawing) {
    for (const n of this.drawn.filter(sitsOnEdge)) {
      const [vpc] = this.homes.get(n.id)!, was = vpc ? before.at.get(vpc) : undefined, card = before.at.get(n.id), now = this.at.get(n.id)!;
      if (!was || !card || !(card.y < was.y && bottom(card) > was.y)) continue;
      const box = this.at.get(vpc)!, y = Math.round(box.y - now.h / 2);
      if (y !== now.y || now.x < box.x || right(now) > right(box)) this.seatOnEdge(n.id, vpc, false);
    }
  }

  // seat goes over the cards after the boxes have moved: a box can be gone from under a card that lies across it, or have
  // come under one that is not in it. A card that lay well before does so afterwards. One that did not is left to the
  // person who put it there, as long as it says the same as the design.
  seat(then: Drawing, moved: string[] = []) {
    const cards = this.drawn.filter((n) => !isBox(n) && takes(n) !== "nothing").map((n) => n.id);
    const well = new Set(cards.filter((id) => moved.includes(id) || then.at.has(id) && then.lies(id))), all = cards.filter((id) => well.has(id) || !then.at.has(id) || then.agrees(id));
    for (let round = 0; round < 4; round++) for (const id of all) if (!(well.has(id) ? this.lies(id) : this.agrees(id))) this.settle(id, false);
  }

  private spotIn(id: string, card: Rect, subnets: string[], drop: boolean, byHand: boolean): Rect | null {
    const inside = (r: Rect) => this.fits(id, r, subnets);
    if (subnets.length === 1) {
      const { area, near } = this.nearIn(card, subnets[0]);
      // A card that sticks out a little comes in. One that sticks out more makes the box grow.
      if (byHand && holds(area, near) && Math.abs(near.x - card.x) <= COMES_IN && Math.abs(near.y - card.y) <= COMES_IN && inside(near)) return near;
      return (drop ? this.nearest(card, around(card, NEAR), inside) : null)
        ?? this.asItIs(id, card, subnets)
        // No room left: under what is in it, and the box grows.
        ?? this.nearest({ ...card, x: area.x, y: bottom(area) }, { x: area.x, y: area.y, w: Math.max(card.w, area.w), h: 4000 }, (r) => this.freeIn(id, r, subnets));
    }
    if (drop) { const r = this.nearest(card, around(card, NEAR), inside); if (r) return r; }
    const line = this.lineBetween(card, subnets);
    if (!line) return null;
    // No room left as the boxes are: further down the line between them, and both grow. Two boxes that have a good stretch
    // of that line between them push others on, together with what is in them. Two that only meet at a corner never go past
    // another box: that one would be pushed on by the box that grows, again and again.
    const { spot, top, facing } = line;
    const others = this.drawn.filter((n) => isBox(n) && !subnets.includes(n.id) && n.id !== this.vpcOf(id)).map((n) => this.at.get(n.id)!);
    const short = (r: Rect) => others.every((o) => !overlaps(union({ ...r, y: top }, r), o)) && this.free(id, r) && this.clear(id, r, subnets, this.vpcOf(id));
    const on = { x: spot.x, y: top, w: card.w, h: spot.y - top + 4000 };
    return this.asItIs(id, card, subnets) ?? this.nearest(spot, on, inside) ?? this.nearest(spot, on, facing >= card.h ? (r) => this.freeIn(id, r, subnets) : short);
  }

  // A place in subnets as they are, below what lies over their upper border.
  private fits = (id: string, r: Rect, subnets: string[]) => same(this.under(id, r).subnets, subnets) && this.clear(id, r, subnets, this.vpcOf(id)) && this.free(id, r)
    && subnets.every((s) => this.below(s, id) === 0 || r.y >= this.roomIn(s, id).y);

  // The room in a box: below its title and off its borders.
  private roomIn(id: string, but?: string): Rect {
    const { x, y, w, h } = this.at.get(id)!, title = TITLE + this.below(id, but);
    return { x: x + PAD, y: y + title, w: w - 2 * PAD, h: h - title - PAD };
  }
  // That room, and the place in it that is nearest to where a card is.
  private nearIn(card: Rect, id: string): { area: Rect; near: Rect } {
    const area = this.roomIn(id);
    return { area, near: { ...card, x: within(card.x, area.x, right(area) - card.w), y: within(card.y, area.y, bottom(area) - card.h) } };
  }

  // Where a card lies across two subnets that stand side by side: in the middle of the space between them, as high as it is
  // when they reach so far, with the highest place for it and how much of that line they have in common. null when they
  // stand too far apart for a card to lie on both.
  private lineBetween(card: Rect, subnets: string[]): { spot: Rect; top: number; facing: number } | null {
    if (subnets.length !== 2) return null;
    const [a, b] = subnets.map((s) => this.at.get(s)!).sort((p, q) => p.x - q.x), rooms = subnets.map((s) => this.roomIn(s));
    const top = Math.max(...rooms.map((r) => r.y)), facing = Math.min(bottom(a), bottom(b)) - Math.max(a.y, b.y);
    if (b.x < right(a) || facing <= 0 || b.x - right(a) > REACH) return null;
    return { spot: { ...card, x: Math.round((right(a) + b.x - card.w) / 2), y: within(card.y, top, Math.min(...rooms.map(bottom)) - card.h) }, top, facing };
  }

  // How a card comes to lie over the border between two subnets that stand one above the other, or null when they do not
  // or are too far apart. The larger part of it lies on the upper one. The two come so close that it reaches from one to
  // the other: the lower one reaches up below it, and the upper one down. In the lower one the name stands below the card,
  // and what is in it below the name, so without room there all of it goes down.
  private overBorder(id: string, card: Rect, subnets: string[], stay = false): OverBorder | null {
    if (subnets.length !== 2) return null;
    const [upper, lower] = [...subnets].sort((p, q) => this.at.get(p)!.y - this.at.get(q)!.y), u = this.at.get(upper)!, l = this.at.get(lower)!, gap = l.y - bottom(u);
    const from = Math.max(u.x, l.x) + PAD, to = Math.min(right(u), right(l)) - PAD - card.w, facing = to - from + card.w + 2 * PAD;
    if (gap < 0 || gap > REACH || facing <= 0) return null;
    const homes = (n: ServiceNode) => n.id === id ? [] : this.homes.get(n.id)!, cards = this.drawn.filter((n) => n.id !== id && !isBox(n)).map((n) => ({ n, r: this.at.get(n.id)! }));
    // The others over the same border lie as they do, so the space between the two boxes is one for all of them.
    const over = cards.filter(({ n }) => homes(n).includes(upper) && homes(n).includes(lower));
    const sizes = [id, ...over.map(({ n }) => n.id)].map((each) => heightsOf(this.part(each), this.design));
    const space = Math.min(...sizes.map(([least]) => least)) - gap >= 3 * SEEN ? gap : BESIDE;
    const [own, reach] = partsOf(sizes[0], space), deepest = Math.max(...sizes.map((h) => partsOf(h, space)[1]));
    const first = Math.min(...cards.filter(({ n }) => homes(n).includes(lower) && !homes(n).includes(upper)).map(({ r }) => r.y));
    const others = this.drawn.filter((n) => isBox(n) && !subnets.includes(n.id) && n.id !== this.vpcOf(id)).map((n) => this.at.get(n.id)!);
    const upTo = (y: number) => !others.some((o) => overlaps({ ...l, y, h: l.y - y }, o, BESIDE - 1)), lift = upTo(l.y - Math.min(gap - space, deepest)) ? Math.min(gap - space, deepest) : 0;

    const place = (x: number): OverBorder | null => {
      const near = cards.filter(({ r }) => r.x < x + card.w + APART && x < right(r) + APART), inUpper = near.filter(({ n }) => homes(n).includes(upper) && !homes(n).includes(lower));
      const end = Math.max(bottom(u) + gap - space - lift, this.roomIn(upper).y + own, ...inUpper.map(({ r }) => bottom(r) + APART + own)), start = end + space;
      const at = { ...card, x, y: end - own, h: own + space + reach };
      // What is only in other subnets goes aside with them.
      if (near.some(({ n, r }) => over.some((o) => o.n === n) || !homes(n).some((h) => isSubnet(this.part(h))) && overlaps(r, at, APART))) return null;
      const down = Math.max(0, start - l.y, start + deepest + TITLE - first), w = (b: Rect) => Math.max(right(b), x + card.w + PAD) - b.x;
      return { card: at, down, upper: { ...u, w: w(u), h: end - u.y }, lower: { ...l, y: start, w: w(l), h: Math.max(bottom(l) + down, start + deepest + TITLE + PAD) - start } };
    };
    const wanted = within(card.x, from, to), grows = ({ upper: a, down }: OverBorder) => a.h - u.h + down;
    const beside = Array.from({ length: Math.max(0, Math.floor((to - from) / STEP) + 1) }, (_, i) => from + i * STEP);
    // The boxes grow as little as they can, and it stays near to where it was. stay: they shall not grow at all.
    const best = [...to >= from ? [wanted, ...beside, to] : []].flatMap((x) => place(x) ?? []).map((p) => ({ p, cost: (stay ? 1e6 : 4) * grows(p) + Math.abs(p.card.x - wanted) })).sort((a, b) => a.cost - b.cost || a.p.card.x - b.p.card.x)[0]?.p;
    if (best) return best;
    // No room left beside the others over this border: next to them, and both boxes become wider. Two that only meet at a
    // corner do so when nothing is in their way.
    const wider = place(Math.max(from, ...over.map(({ r }) => right(r) + APART)));
    return wider && (facing >= card.w || others.every((o) => !overlaps(wider.upper, o) && !overlaps(wider.lower, o))) ? wider : null;
  }

  private layOver(id: string, { card, upper, lower, down }: OverBorder, subnets: string[]) {
    const [up, low] = [...subnets].sort((p, q) => this.at.get(p)!.y - this.at.get(q)!.y), was = this.at.get(up)!;
    this.homes.set(id, subnets);
    if (down > 0) {
      const row = this.tied(low, [up], true), then = new Map(row.map((each) => [each, this.at.get(each)!]));
      this.move(row, 0, down);
      for (const each of row) this.makeRoom(each, [up, ...row], then.get(each));
      for (const each of row) for (const home of this.homes.get(each)!) this.grow(home, this.at.get(each)!);
    }
    const old = this.at.get(low)!, more = bottom(upper) - bottom(was);
    this.put(up, upper);
    this.put(low, lower);
    this.put(id, card);
    // The others over this border go along with it.
    if (more > 0) for (const n of this.drawn) if (n.id !== id && this.overBorderOf(n.id)?.join() === [up, low].join()) { const r = this.at.get(n.id)!; this.put(n.id, { ...r, y: r.y + more }); }
    this.makeRoom(up, [low], was);
    this.makeRoom(low, [up], old);
    for (const box of [up, low]) for (const home of this.homes.get(box)!) this.grow(home, this.at.get(box)!);
  }

  // The nearest place in one subnet, or across two, that is free as everything lies now: no box grows and nothing goes
  // aside for it. In the middle of the space between two subnets when there is one, else a little off it.
  private asItIs(id: string, card: Rect, subnets: string[]): Rect | null {
    if (subnets.length === 1) {
      const { area, near } = this.nearIn(card, subnets[0]);
      return this.nearest(near, area, (r) => holds(area, r) && this.fits(id, r, subnets));
    }
    const border = this.overBorder(id, card, subnets, true);
    if (border) return subnets.every((s) => [border.upper, border.lower].some((r) => sameRect(r, this.at.get(s)!))) ? border.card : null;
    const line = this.lineBetween(card, subnets);
    if (!line) return null;
    const { spot, top } = line, rooms = subnets.map((s) => this.roomIn(s)), fine = (r: Rect) => rooms.every((o) => r.y >= o.y && bottom(r) <= bottom(o)) && this.fits(id, r, subnets);
    const area = { x: spot.x, y: top, w: card.w, h: Math.min(...rooms.map(bottom)) - top };
    return this.nearest(spot, area, fine) ?? this.nearest(spot, { ...area, x: spot.x - STEP * 4, w: card.w + STEP * 8 }, fine);
  }

  // straighten is for a drawing that was stored with a card outside the subnets that it is in. Only that card moves, and
  // only to a place that is free as everything lies. One that can only stand beside its subnets stays, and so does one that
  // there is no room for: it says its subnets in words. True when it went somewhere.
  straighten(id: string): boolean {
    const card = this.at.get(id)!, subnets = this.subnetsOf(id), vpc = this.vpcOf(id);
    const inVPC = () => { const area = vpc && this.roomIn(vpc); return area ? this.nearest(card, area, (r) => holds(area, r) && this.free(id, r) && this.clear(id, r, [], vpc)) : null; };
    const spot = this.asItIs(id, card, subnets) ?? (this.agrees(id) && this.under(id).vpc === vpc ? null : inVPC());
    if (spot) this.put(id, spot);
    if (this.isOn(id)) this.homes.set(id, subnets);
    return spot !== null && !sameRect(spot, card);
  }

  // rejoin is for two subnets that do not stand to each other as they did, because one was moved or has another size. The
  // card that they share lies over both again when they are near enough, also when it had to stand beside them before. Until
  // it is laid down again it is in nobody's way. old has the places from before, and done the cards that have their place.
  rejoin(old: Map<string, Rect>, done: Set<string>): string[] {
    const again = this.drawn.filter((n) => {
      const both = isBox(n) || done.has(n.id) || takes(n) === "nothing" ? [] : this.subnetsOf(n.id), r = this.at.get(n.id)!;
      if (both.length !== 2) return false;
      const [[a, b], [p, q]] = [both.map((s) => old.get(s)), both.map((s) => this.at.get(s)!)];
      if (a && b && sameRect({ ...b, x: b.x - a.x, y: b.y - a.y }, { ...q, x: q.x - p.x, y: q.y - p.y }) && a.w === p.w && a.h === p.h) return false;
      if (this.overBorder(n.id, r, both)) return true;
      const line = this.lineBetween(r, both);
      return line !== null && !(this.isOn(n.id) && r.y >= line.top && bottom(r) <= Math.min(bottom(p), bottom(q)));
    }).map((n) => n.id);
    for (const id of again) this.homes.set(id, this.subnetsOf(id));
    again.forEach((id) => done.add(id));
    return again;
  }

  private growAround(subnets: string[], card: Rect) {
    for (const id of subnets) {
      const box = this.at.get(id)!, others = subnets.filter((s) => s !== id).map((s) => this.at.get(s)!);
      this.grow(id, card, { left: others.some((o) => right(o) <= box.x), right: others.some((o) => o.x >= right(box)), top: others.some((o) => bottom(o) <= box.y), bottom: others.some((o) => o.y >= bottom(box)) });
    }
  }
}

export interface Laid { x: number; y: number; w?: number; h?: number }

// What has moved or grown, by id. A card has no size here: its size follows from what it says.
function changesOf(drawing: Drawing): Map<string, Laid> {
  const out = new Map<string, Laid>();
  for (const n of drawing.drawn) {
    const was = rectOf(n), is = drawing.at.get(n.id)!;
    if (isBox(n) ? sameRect(was, is) : was.x === is.x && was.y === is.y) continue;
    out.set(n.id, isBox(n) ? is : { x: is.x, y: is.y });
  }
  return out;
}

export function withLaid(nodes: ServiceNode[], laid: Map<string, Laid>): ServiceNode[] {
  return nodes.map((n) => {
    const to = laid.get(n.id);
    return to ? { ...n, position: { x: to.x, y: to.y }, ...(to.w && to.h ? { width: undefined, height: undefined, style: { ...n.style, width: to.w, height: to.h } } : {}) } : n;
  });
}

// takenAlong is what moves with boxes when they are dragged.
export const takenAlong = (ids: string[], design: Design, drawn: ServiceNode[], outside: Outside): string[] => new Drawing(design, drawn, outside).along(...ids);

// roomFor tidies the drawing around parts that were dropped (drop) or got another place in their settings. before is the
// drawing before that, and was the design. byHand is a drop with the mouse, which is never exact, unless it was guided:
// the lines on the drawing have shown on the way what it lies level with.
export function roomFor(ids: string[], design: Design, drawn: ServiceNode[], { drop, byHand = false, guided = false, before = drawn, was = design, outside }: { drop: boolean; byHand?: boolean; guided?: boolean; before?: ServiceNode[]; was?: Design; outside: Outside }): Map<string, Laid> {
  const drawing = new Drawing(design, drawn, outside, before, ids);
  const cards = drawn.filter((n) => ids.includes(n.id) && !isBox(n) && takes(n) !== "nothing").map((n) => n.id);
  const known = ids.filter((id) => drawing.at.has(id)), rank = (id: string) => containerRank(drawing.part(id).data.serviceID);
  // Boxes first, the large ones before the ones in them, because the cards go where the boxes are.
  const old = new Map(before.map((n) => [n.id, rectOf(n)])), done = new Set(cards);
  let loose: string[] = [];
  for (const id of known.filter((i) => rank(i) > 0).sort((a, b) => rank(a) - rank(b))) {
    const vpc = rank(id) === 2 ? drawing.vpcOf(id) : null;
    if (vpc && !drop) drawing.bring(id, vpc);
    if (vpc && byHand && known.length === 1) drawing.lineUp(id, guided);
    if (rank(id) === 2) loose.push(...drawing.rejoin(old, done));
    drawing.makeRoom(id);
    if (vpc) drawing.grow(vpc, drawing.at.get(id)!);
  }
  // One that has just got several subnets lies across them when it can, and beside them only when it cannot.
  for (const id of cards.filter((i) => drop || !drawing.lies(i) || !drawing.isOn(i))) drawing.settle(id, drop, byHand && ids.length === 1, guided);
  // Some subnets are larger now, or went aside, and that can have brought two together.
  for (; loose.length > 0 || (loose = drawing.rejoin(old, done)).length > 0; loose = []) for (const id of loose) drawing.settle(id, false);
  const then = new Drawing(was, before, outside);
  drawing.seat(then, [...ids, ...done]);
  drawing.keepOnEdge(then);
  return changesOf(drawing);
}

// roomForTaller makes room for cards that became taller. was has their heights before.
export function roomForTaller(was: Map<string, number>, design: Design, drawn: ServiceNode[], outside: Outside): Map<string, Laid> {
  const before = drawn.map((n) => was.has(n.id) ? { ...n, measured: { width: rectOf(n).w, height: was.get(n.id)! } } : n);
  const drawing = new Drawing(design, drawn, outside, before);
  for (const n of [...drawn].filter((x) => was.has(x.id) && drawing.homes.get(x.id)!.length > 0).sort((a, b) => a.position.y - b.position.y)) drawing.stretch(n.id, was.get(n.id)!);
  const then = new Drawing(design, before, outside);
  drawing.seat(then);
  drawing.keepOnEdge(then);
  return changesOf(drawing);
}

// The cards that miss one of the subnets they are in, or reach into another one, when they are this high.
export function missing(design: Design, drawn: ServiceNode[], outside: Outside, high = (n: ServiceNode) => rectOf(n).h): ServiceNode[] {
  const subnets = drawn.filter(isSubnet).map((n) => ({ id: n.id, r: rectOf(n) })), known = new Set(subnets.map((s) => s.id));
  if (subnets.length === 0) return [];
  return drawn.filter((n) => {
    if (isBox(n) || takes(n) === "nothing" || sitsOnEdge(n) || outside(n)) return false;
    const own = placeOf(n.id, design).subnets.filter((s) => known.has(s)), card = { ...rectOf(n), h: high(n) };
    return own.length > 0 && subnets.some(({ id, r }) => overlaps(card, r) !== own.includes(id));
  });
}

// putRight is for a drawing that is opened: the cards that stand outside the subnets they are in, and nothing else. They
// do not lie as the design says, and miss one of their subnets or reach into another one. A card that touches all of its
// own and nothing else was put there by somebody. One that went to its place can have made room for another one, so those
// that are left are looked at again.
export function putRight(design: Design, drawn: ServiceNode[], outside: Outside): Map<string, Laid> {
  // One that does not lie as the design says is as high as it is with the words that say so.
  let ids = missing(design, drawn, outside, (n) => heightWithWords(n, design)).map((n) => n.id);
  if (ids.length === 0) return new Map();
  const drawing = new Drawing(design, drawn, outside);
  ids = ids.filter((id) => !drawing.isOn(id));
  for (let moved = true; moved;) {
    moved = ids.filter((id) => drawing.straighten(id)).length > 0;
    ids = ids.filter((id) => !drawing.isOn(id));
  }
  return changesOf(drawing);
}

// The smallest a box can be drawn: around what is in it. What stuck out before may go on sticking out.
export function noSmaller(box: ServiceNode, wanted: Rect, design: Design, drawn: ServiceNode[], outside: Outside): Rect {
  const old = rectOf(box), along = takenAlong([box.id], design, drawn, outside);
  const inside = drawn.filter((n) => along.includes(n.id) || !isBox(n) && boxesUnder(n, drawn).subnets.includes(box.id));
  return inside.reduce((r, n) => {
    const need = needs(rectOf(n)), x = Math.max(old.x, need.x), y = Math.max(old.y, need.y);
    return union(r, { x, y, w: Math.max(0, Math.min(right(old), right(need)) - x), h: Math.max(0, Math.min(bottom(old), bottom(need)) - y) });
  }, wanted);
}
