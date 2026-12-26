import { bottom, boxesUnder, containerRank, holds, overlaps, rectOf, right, SEEN, type Rect, type Under } from "./containment";
import { nameReaches } from "./boxTitle";
import { heightsOf, placeOf, sitsOnEdge, takes, type Design } from "./placement";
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
const LEVEL = 12; // this close to level with another card, or to right under it, a card comes to lie exactly so

interface Way { dx: number; dy: number }

const isBox = (n: ServiceNode) => containerRank(n.data.serviceID) > 0;
const same = (a: string[], b: string[]) => a.length === b.length && a.every((id) => b.includes(id));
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

  // A box and the ones beside it that it shares a card with. They go aside together, so that the card goes on lying
  // across them. One that is in another box stays where it is.
  private tied(id: string): string[] {
    const row = new Set([id]), beside = (other: string) => same(this.homes.get(id)!, this.homes.get(other)!);
    for (const each of row) for (const homes of this.homes.values()) if (homes.includes(each)) homes.filter(beside).forEach((home) => row.add(home));
    return [...row];
  }

  // grow makes a box as large as it has to be to hold r, and the box around it too. It does not grow on the sides it keeps.
  grow(id: string, r: Rect, keep: { left?: boolean; right?: boolean; top?: boolean; bottom?: boolean } = {}) {
    const old = this.at.get(id)!, want = needs(r);
    const x = keep.left ? old.x : Math.min(old.x, want.x), y = keep.top ? old.y : Math.min(old.y, want.y);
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
  // circle. was is this one before it grew or went aside: what stood below it goes down, so that rows stay rows.
  makeRoom(id: string, by: string[] = [], was?: Rect) {
    const homes = this.homes.get(id)!, stay = [id, ...by.filter((each) => same(homes, this.homes.get(each)!))];
    for (const other of this.drawn) {
      if (stay.includes(other.id) || sitsOnEdge(other) || this.pushes > 300 || !same(homes, this.homes.get(other.id)!)) continue;
      const a = this.at.get(id)!, b = this.at.get(other.id)!;
      const gap = isBox(other) || isBox(this.part(id)) ? BESIDE : APART;
      if (!overlaps(a, b, gap - 1)) continue;
      this.pushes++;
      const aside = this.tied(other.id).filter((each) => !stay.includes(each)), then = new Map(aside.map((each) => [each, this.at.get(each)!]));
      const down = (from: Rect, r: Rect) => ({ dx: 0, dy: bottom(from) + gap - r.y });
      const ways = (was && b.y >= bottom(was) ? [down] : [(from: Rect, r: Rect) => ({ dx: right(from) + gap - r.x, dy: 0 }), (from: Rect, r: Rect) => ({ dx: from.x - gap - right(r), dy: 0 }), down, (from: Rect, r: Rect) => ({ dx: 0, dy: from.y - gap - bottom(r) })])
        .map((clear) => this.wayOf(aside, stay, gap, clear(a, b), clear));
      // To the right or down when it is as short: that is where drawings grow.
      const way = ways.reduce((best, w) => Math.abs(w.dx + w.dy) < Math.abs(best.dx + best.dy) - 1 ? w : best);
      this.move(aside, way.dx, way.dy);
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
  // the way: going past it would make the boxes grow over a whole row of others.
  private freeIn(id: string, r: Rect, subnets: string[]): boolean {
    const goes = (homes: string[]) => homes.some((h) => containerRank(this.part(h).data.serviceID) === 2) && !homes.some((h) => subnets.includes(h));
    return this.drawn.every((n) => n.id === id || isBox(n) || goes(this.homes.get(n.id)!) || !overlaps(r, this.at.get(n.id)!, APART));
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
    const there = this.isOn(id) || subnets.length > 1 && under.subnets.length === 0 && under.vpc === vpc;
    return there && this.free(id, r, 0) && this.clear(id, r, subnets, vpc) && this.whole(id);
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
    const card = byHand && !guided ? this.level(id) : this.at.get(id)!, subnets = this.subnetsOf(id);
    const spot = subnets.length > 0 ? this.spotIn(id, card, subnets, drop, byHand) : null;
    if (spot) {
      this.homes.set(id, subnets);
      this.put(id, spot);
      this.growAround(subnets, spot);
      return;
    }
    // In no subnet, or in subnets that do not lie side by side: beside them, in the VPC when it has one.
    const vpc = subnets.length > 0 ? this.vpcOf(id) : this.homeVPC(id);
    if (subnets.length > 0) this.homes.set(id, vpc ? [vpc] : []);
    if (!vpc) {
      const fine = (at: Rect) => this.free(id, at) && this.clear(id, at, [], null), on = this.under(id).vpc;
      const r = this.nearest(card, around(card, 900), fine)
        // From the middle of a very large VPC it is further.
        ?? this.nearest(card, around(on ? this.at.get(on)! : card, 900), fine);
      if (r) this.put(id, r);
      return;
    }
    if (sitsOnEdge(this.part(id))) {
      this.seatOnEdge(id, vpc, drop);
      return;
    }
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
  // the box does not grow for it. Where somebody drops it in the VPC, it stays.
  private seatOnEdge(id: string, vpc: string, drop: boolean) {
    const card = this.at.get(id)!, box = this.at.get(vpc)!, fine = (at: Rect) => this.free(id, at) && this.clear(id, at, [], vpc) && this.under(id, at).vpc === vpc;
    const first = { ...card, x: right(box) - PAD - card.w, y: Math.round(box.y - card.h / 2) };
    const to = (drop ? this.nearest(card, around(card, NEAR), fine) : null) ?? this.nearest(first, { ...first, x: box.x + PAD, w: box.w - 2 * PAD, h: card.h }, fine) ?? first;
    this.put(id, to);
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
      const area = this.roomIn(subnets[0]);
      const near = { ...card, x: Math.max(area.x, Math.min(card.x, right(area) - card.w)), y: Math.max(area.y, Math.min(card.y, bottom(area) - card.h)) };
      // A card that sticks out a little comes in. One that sticks out more makes the box grow.
      if (byHand && holds(area, near) && Math.abs(near.x - card.x) <= COMES_IN && Math.abs(near.y - card.y) <= COMES_IN && inside(near)) return near;
      return (drop ? this.nearest(card, around(card, NEAR), inside) : null)
        ?? this.asItIs(id, card, subnets)
        // No room left: under what is in it, and the box grows.
        ?? this.nearest({ ...card, x: area.x, y: bottom(area) }, { x: area.x, y: area.y, w: Math.max(card.w, area.w), h: 4000 }, (r) => this.freeIn(id, r, subnets));
    }
    if (drop) { const r = this.nearest(card, around(card, NEAR), inside); if (r) return r; }
    const line = this.lineBetween(id, card, subnets);
    if (!line) return null;
    // No room left as the boxes are: further along the line between them, and both grow. Two boxes that have a good stretch
    // of that line between them push others on, together with what is in them. Two that only meet at a corner never go past
    // another box: that one would be pushed on by the box that grows, again and again.
    const { spot, besides, facing } = line, from = besides ? spot.y : spot.x;
    const others = this.drawn.filter((n) => isBox(n) && !subnets.includes(n.id) && n.id !== this.vpcOf(id)).map((n) => this.at.get(n.id)!);
    const short = (r: Rect) => others.every((o) => !overlaps(union({ ...r, x: line.start.x, y: line.start.y }, r), o)) && this.free(id, r) && this.clear(id, r, subnets, this.vpcOf(id));
    const on = besides ? { x: spot.x, y: line.start.y, w: card.w, h: from - line.start.y + 4000 } : { x: line.start.x, y: spot.y, w: from - line.start.x + 4000, h: card.h };
    return this.asItIs(id, card, subnets) ?? this.nearest(spot, on, inside) ?? this.nearest(spot, on, facing >= card[besides ? "h" : "w"] ? (r) => this.freeIn(id, r, subnets) : short);
  }

  private fits = (id: string, r: Rect, subnets: string[]) => same(this.under(id, r).subnets, subnets) && this.clear(id, r, subnets, this.vpcOf(id)) && this.free(id, r);

  // The room in a box: below its title and off its borders.
  private roomIn(id: string): Rect {
    const { x, y, w, h } = this.at.get(id)!;
    return { x: x + PAD, y: y + TITLE, w: w - 2 * PAD, h: h - TITLE - PAD };
  }

  // Where a card lies across two subnets that stand side by side, or over the border between two that stand one above the
  // other: the place as near to where it is as the subnets reach, where that line starts, and how much of it they have in
  // common. null when they stand too far apart for a card to lie on both, or across a corner from each other.
  private lineBetween(id: string, card: Rect, subnets: string[]): { spot: Rect; start: { x: number; y: number }; besides: boolean; facing: number } | null {
    if (subnets.length !== 2) return null;
    const [a, b] = subnets.map((s) => this.at.get(s)!).sort((p, q) => p.x - q.x || p.y - q.y), besides = b.x >= right(a);
    const start = { x: Math.max(a.x, b.x), y: Math.max(a.y, b.y) }, end = { x: Math.min(right(a), right(b)), y: Math.min(bottom(a), bottom(b)) };
    const within = (v: number, least: number, most: number) => Math.max(least, Math.min(v, most));
    if (besides) {
      const facing = end.y - start.y;
      if (facing <= 0 || start.x - end.x > card.w - 2 * SEEN) return null;
      const x = Math.round((end.x + start.x - card.w) / 2), y = start.y + TITLE;
      return { spot: { ...card, x, y: within(card.y, y, Math.max(y, end.y - PAD - card.h)) }, start: { x, y }, besides, facing };
    }
    // More of it lies on the upper one, because the name of the lower one stands right under the border. The words about its
    // place go when it lies there, so its height without them counts.
    const facing = end.x - start.x, [least, on] = heightsOf(this.part(id), this.design).map((h) => h - (start.y - end.y));
    if (facing <= 0 || start.y < end.y || least < 2 * SEEN) return null;
    const left = start.x + PAD, y = Math.round(end.y - Math.max(0.39 * on, Math.min(0.6 * on, 0.61 * least)));
    return { spot: { ...card, x: within(card.x, left, Math.max(left, end.x - PAD - card.w)), y }, start: { x: left, y }, besides, facing };
  }

  // The nearest place in one subnet, or across two, that is free as everything lies now: no box grows and nothing goes
  // aside for it. In the middle of the space between two subnets when there is one, else a little off it.
  private asItIs(id: string, card: Rect, subnets: string[]): Rect | null {
    if (subnets.length === 1) {
      const area = this.roomIn(subnets[0]);
      const near = { ...card, x: Math.max(area.x, Math.min(card.x, right(area) - card.w)), y: Math.max(area.y, Math.min(card.y, bottom(area) - card.h)) };
      return this.nearest(near, area, (r) => holds(area, r) && this.fits(id, r, subnets));
    }
    const line = this.lineBetween(id, card, subnets);
    if (!line) return null;
    const { spot, start, besides, facing } = line;
    if (besides) {
      const rooms = subnets.map((s) => this.roomIn(s)), fine = (r: Rect) => rooms.every((o) => r.y >= o.y && bottom(r) <= bottom(o)) && this.fits(id, r, subnets);
      const area = { x: spot.x, y: start.y, w: card.w, h: facing - TITLE - PAD };
      return this.nearest(spot, area, fine) ?? this.nearest(spot, { ...area, x: spot.x - STEP * 4, w: card.w + STEP * 8 }, fine);
    }
    // Where the name of the lower subnet can still be read, when it is wide enough for both.
    const lower = subnets.reduce((p, q) => this.at.get(q)!.y > this.at.get(p)!.y ? q : p), name = this.at.get(lower)!.x + nameReaches(this.part(lower).data.label);
    const h = heightsOf(this.part(id), this.design)[1], fine = (r: Rect) => rooms(r) && this.fits(id, { ...r, h }, subnets) && this.free(id, r);
    const rooms = (r: Rect) => r.x >= start.x && right(r) <= start.x + facing - 2 * PAD;
    const area = { x: start.x, y: spot.y, w: facing - 2 * PAD, h: card.h }, readable = (r: Rect) => r.x >= name && fine(r);
    return this.nearest({ ...spot, x: Math.max(spot.x, Math.min(name, right(area) - card.w)) }, area, readable) ?? this.nearest(spot, area, fine);
  }

  // straighten is for a drawing that was stored with a card outside the subnets that it is in. Only that card moves, and
  // only to a place that is free as everything lies. One that touches all of its subnets stays, and so does one that can
  // only stand beside them, or that there is no room for: it says its subnets in words.
  straighten(id: string) {
    const card = this.at.get(id)!, subnets = this.subnetsOf(id), vpc = this.vpcOf(id);
    if (subnets.length === 0 || subnets.every((s) => overlaps(card, this.at.get(s)!))) return;
    const inVPC = () => { const area = vpc && this.roomIn(vpc); return area ? this.nearest(card, area, (r) => holds(area, r) && this.free(id, r) && this.clear(id, r, [], vpc)) : null; };
    const spot = this.asItIs(id, card, subnets) ?? (this.agrees(id) && this.under(id).vpc === vpc ? null : inVPC());
    if (spot) this.put(id, spot);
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
    if (was.x === is.x && was.y === is.y && was.w === is.w && was.h === is.h) continue;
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
  for (const id of known.filter((i) => rank(i) > 0).sort((a, b) => rank(a) - rank(b))) {
    const vpc = rank(id) === 2 ? drawing.vpcOf(id) : null;
    if (vpc && !drop) drawing.bring(id, vpc);
    if (vpc && byHand && known.length === 1) drawing.lineUp(id, guided);
    drawing.makeRoom(id);
    if (vpc) drawing.grow(vpc, drawing.at.get(id)!);
  }
  // One that has just got several subnets lies across them when it can, and beside them only when it cannot.
  for (const id of cards.filter((i) => drop || !drawing.lies(i) || !drawing.isOn(i))) drawing.settle(id, drop, byHand && ids.length === 1, guided);
  const then = new Drawing(was, before, outside);
  drawing.seat(then, ids);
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

// putRight is for a drawing that is opened: the cards that stand outside the subnets they are in, and nothing else.
export function putRight(design: Design, drawn: ServiceNode[], outside: Outside): Map<string, Laid> {
  const drawing = new Drawing(design, drawn, outside);
  for (const n of drawn) if (!isBox(n) && takes(n) !== "nothing" && !sitsOnEdge(n) && !outside(n)) drawing.straighten(n.id);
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
