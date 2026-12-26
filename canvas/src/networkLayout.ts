import { CARD_WIDTH, containerRank, rectOf, type Rect } from "./containment";
import { BESIDE, PAD, TITLE, withLaid, type Laid } from "./boxRoom";
import { placeOf, sitsOnEdge, takes } from "./placement";
import { isVPCEndpoint, type Outside, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";

// networkLayout.ts: Arrange for a drawing with its network on it, the way a reference drawing of AWS has it. The zones of
// a VPC are its columns and the kinds of subnets its rows, so that a load balancer or a database of two zones lies across
// both. The traffic goes from top to bottom through the VPC. What AWS runs outside the network stands beside the VPC: on
// the left what comes before it, on the right what it calls.
//
// It gives places and sizes and never changes the design. Laying a part where it puts it means the same as the design.

const LINE = 28; // between two cards under each other, for an arrow
const GUTTER = 46; // between two zones: room for two arrows next to each other, clear of both borders
const SIDE = 24; // between a VPC and the subnets at its left and right, for an arrow
const AROUND = 84; // between a VPC and what stands beside it
const TWINS = 60; // between two that stand side by side: an arrow from above comes down beside its own service
const MOST_IN_A_COLUMN = 3;
// The step of what has no arrow yet, which says nothing about the order, and of a VPC endpoint: no traffic starts at it, so
// it stands under the services.
const UNKNOWN = 1e6, LAST = 2e6;

interface Block { w: number; h: number; at: Map<string, Laid> }

const byName = (a: ServiceNode, b: ServiceNode) => a.data.label.localeCompare(b.data.label, "en", { numeric: true }) || (a.id < b.id ? -1 : 1);

// "public-a" and "public-b" are the same kind of subnet in two zones.
const kindOf = (n: ServiceNode) => /^(.*[^\s_-])[\s_-]+(?:[a-z]|\d|\w+-\w+-\d[a-z]?)$/i.exec(n.data.label)?.[1].toLowerCase();
const zoneOf = (n: ServiceNode) => n.data.availabilityZone ?? (kindOf(n) ? n.data.label.slice(kindOf(n)!.length).replace(/^[\s_-]+/, "").toLowerCase() : "");

// How far down the arrows each service is. An arrow back does not count.
export function stepsOf(ids: string[], flow: ServiceEdge[]): Map<string, number> {
  const steps = new Map(ids.map((id) => [id, 0]));
  const waiting = new Map(ids.map((id) => [id, flow.filter((e) => e.target === id).length]));
  const queue = ids.filter((id) => waiting.get(id) === 0).sort();
  for (const id of queue) for (const e of flow.filter((x) => x.source === id)) {
    steps.set(e.target, Math.max(steps.get(e.target)!, steps.get(id)! + 1));
    waiting.set(e.target, waiting.get(e.target)! - 1);
    if (waiting.get(e.target) === 0) queue.push(e.target);
  }
  return steps;
}

function orders<T>(items: T[]): T[][] {
  return items.length < 2 ? [items] : items.flatMap((item, i) => orders([...items.slice(0, i), ...items.slice(i + 1)]).map((rest) => [item, ...rest]));
}

export function arrangeNetwork(nodes: ServiceNode[], edges: ServiceEdge[], drawn: ServiceNode[], outside: Outside): ServiceNode[] {
  const design = { nodes, edges }, onDrawing = new Set(drawn.map((n) => n.id));
  const size = new Map(drawn.map((n) => [n.id, rectOf(n)]));
  const subnets = drawn.filter((n) => containerRank(n.data.serviceID) === 2), vpcs = drawn.filter((n) => containerRank(n.data.serviceID) === 1);
  const cards = drawn.filter((n) => containerRank(n.data.serviceID) === 0 && takes(n) !== "nothing"), quiet = drawn.filter((n) => containerRank(n.data.serviceID) === 0 && takes(n) === "nothing");
  const place = new Map([...cards, ...subnets].map((n) => {
    const p = placeOf(n.id, design), vpc = p.vpc && onDrawing.has(p.vpc) ? p.vpc : null;
    return [n.id, { subnets: containerRank(n.data.serviceID) ? [] : p.subnets.filter((s) => onDrawing.has(s)), vpc: outside(n) && p.subnets.length === 0 ? null : vpc }];
  }));

  const isCard = new Set(cards.map((n) => n.id));
  const flow = edges.filter((e) => isCard.has(e.source) && isCard.has(e.target) && e.source !== e.target && e.data?.edgeType !== "contained_in" && e.data?.edgeType !== "authenticates_via");
  const step = stepsOf(cards.map((n) => n.id), flow);
  for (const n of cards) if (!flow.some((e) => e.source === n.id || e.target === n.id)) step.set(n.id, isVPCEndpoint(n) ? LAST : UNKNOWN);
  const byStep = (a: ServiceNode, b: ServiceNode) => step.get(a.id)! - step.get(b.id)! || byName(a, b);

  // One VPC with everything in it. Subnets that are in no VPC are laid out the same way, without a box around them.
  const blockOf = (vpc: ServiceNode | null): Block => {
    const own = subnets.filter((s) => place.get(s.id)!.vpc === (vpc?.id ?? null)).sort(byName), isOwn = new Set(own.map((s) => s.id));
    const across = (n: ServiceNode) => place.get(n.id)!.subnets;
    // Rows: subnets of one kind, and subnets that share a service.
    const row = new Map(own.map((s) => [s.id, kindOf(s) ?? s.id]));
    const join = (a: string, b: string) => { const [from, to] = [row.get(b)!, row.get(a)!]; for (const [id, key] of row) if (key === from) row.set(id, to); };
    const pairs = cards.map(across).filter((s) => s.length === 2 && s.every((id) => isOwn.has(id)));
    for (const [a, b] of pairs) join(a, b);
    const rows = [...new Set(own.map((s) => row.get(s.id)!))].map((key) => own.filter((s) => row.get(s.id) === key));
    const zones = [...new Set(own.map(zoneOf))].sort((a, b) => a.localeCompare(b, "en", { numeric: true }));
    const lined = rows.map((list) => {
      const natural = [...list].sort((a, b) => zones.indexOf(zoneOf(a)) - zones.indexOf(zoneOf(b)) || byName(a, b));
      const near = (order: ServiceNode[]) => pairs.filter(([a, b]) => Math.abs(order.findIndex((s) => s.id === a) - order.findIndex((s) => s.id === b)) === 1 && order.some((s) => s.id === a)).length;
      return natural.length > 6 ? natural : orders(natural).reduce((best, order) => near(order) > near(best) ? order : best);
    });
    // Subnets that stand alone and say nothing about their zone fill up a row two by two.
    const alone = lined.filter((l) => l.length === 1 && !zoneOf(l[0])), full = lined.filter((l) => !alone.includes(l));
    const stepIn = (list: ServiceNode[]) => Math.min(...cards.filter((n) => across(n).some((s) => list.some((x) => x.id === s))).map((n) => step.get(n.id)!), UNKNOWN);
    // Rows that are as far down the traffic keep the order in which they were drawn.
    const drawnAt = (list: ServiceNode[]) => Math.min(...list.map((s) => subnets.indexOf(s)));
    const inFlow = (a: ServiceNode[], b: ServiceNode[]) => stepIn(a) !== stepIn(b) ? stepIn(a) - stepIn(b) : drawnAt(a) - drawnAt(b);
    alone.sort(inFlow);
    for (let i = 0; i < alone.length; i += 2) full.push(alone.slice(i, i + 2).flat());

    const column = (list: ServiceNode[]) => {
      const at = list.map((s) => zones.indexOf(zoneOf(s)));
      const fits = at.every((c, i) => i === 0 || c > at[i - 1]) && pairs.every(([a, b]) => {
        const [i, j] = [a, b].map((id) => list.findIndex((s) => s.id === id));
        return i < 0 || j < 0 || Math.abs(i - j) !== 1 || Math.abs(at[i] - at[j]) === 1;
      });
      return fits ? at : list.map((_, i) => i);
    };
    const shown = (n: ServiceNode, list: ServiceNode[]) => {
      const at = column(list), mine = list.flatMap((s, i) => across(n).includes(s.id) ? [at[i]] : []);
      return mine.length === across(n).length && (mine.length === 1 || mine.length === 2 && mine[1] - mine[0] === 1);
    };
    type Row = { list: ServiceNode[]; step: number; free: ServiceNode[] };
    const subnetRows: Row[] = full.map((list) => ({ list, step: stepIn(list), free: [] }));
    // A service of subnets that are not side by side lies in the VPC beside them, in a row of its own.
    const onEdge = cards.filter((n) => vpc && sitsOnEdge(n) && place.get(n.id)!.vpc === vpc.id).sort(byName);
    const besides = cards.filter((n) => !onEdge.includes(n) && place.get(n.id)!.vpc === (vpc?.id ?? null) && (vpc || across(n).some((s) => isOwn.has(s))) && !full.some((list) => across(n).length > 0 && shown(n, list)));
    const freeRows: Row[] = [...new Set(besides.map((n) => step.get(n.id)!))].map((s) => ({ list: [], step: s, free: besides.filter((n) => step.get(n.id) === s).sort(byName) }));
    const all = [...freeRows, ...subnetRows.filter((r) => r.step < UNKNOWN)].sort((a, b) => (a.step === b.step ? 0 : a.step - b.step) || (a.list.length && b.list.length ? inFlow(a.list, b.list) : a.list.length - b.list.length));
    // Subnets with nothing on the way of the traffic stay before the ones that were drawn after them.
    for (const empty of subnetRows.filter((r) => r.step === UNKNOWN).sort((a, b) => drawnAt(a.list) - drawnAt(b.list))) {
      const next = all.findIndex((r) => r.list.length > 0 && drawnAt(r.list) > drawnAt(empty.list));
      all.splice(next < 0 ? all.length : next, 0, empty);
    }

    const loners = (s: ServiceNode) => cards.filter((n) => across(n).length === 1 && across(n)[0] === s.id).sort(byStep);
    const columns = Math.max(1, ...full.map((list) => Math.max(...column(list)) + 1));
    // A column is as wide as one card, or as more of them when a subnet has many.
    const wide = Array.from({ length: columns }, (_, c) => Math.max(1, ...full.map((list) => { const i = column(list).indexOf(c); return i < 0 ? 1 : Math.ceil(loners(list[i]).length / MOST_IN_A_COLUMN); })));
    const widths = wide.map((n) => 2 * PAD + n * CARD_WIDTH + (n - 1) * LINE), left: number[] = [];
    widths.forEach((_, c) => left.push(c ? left[c - 1] + widths[c - 1] + GUTTER : 0));
    const inner = left[columns - 1] + widths[columns - 1];
    const at = new Map<string, Laid>(), x0 = vpc ? SIDE : 0;
    let y = vpc ? TITLE : 0, w = 0;
    const height = (list: ServiceNode[]) => Math.max(0, ...list.map((n) => size.get(n.id)!.h));

    for (const { list, free } of all) {
      if (list.length === 0) {
        const per = Math.max(1, Math.floor((inner + LINE) / (CARD_WIDTH + LINE)));
        for (let i = 0; i < free.length; i += per) {
          const line = free.slice(i, i + per), span = line.length * CARD_WIDTH + (line.length - 1) * LINE, from = x0 + Math.max(0, (inner - span) / 2);
          line.forEach((n, j) => at.set(n.id, { x: from + j * (CARD_WIDTH + LINE), y }));
          y += height(line) + LINE;
        }
        w = Math.max(w, Math.min(per, free.length) * (CARD_WIDTH + LINE) - LINE);
        y += BESIDE - LINE;
        continue;
      }
      const cols = column(list);
      let down = y + TITLE;
      // What lies across two subnets and what is in one stand under each other, the first of the traffic on top.
      const shared = list.slice(1).map((s, i) => cards.filter((n) => across(n).length === 2 && across(n).includes(s.id) && across(n).includes(list[i].id)).sort(byStep));
      const lieAcross = () => {
        for (let i = 0; i < Math.max(0, ...shared.map((l) => l.length)); i++) {
          const line = shared.flatMap((l, k) => l[i] ? [{ n: l[i], x: x0 + left[cols[k + 1]] - GUTTER / 2 - size.get(l[i].id)!.w / 2 }] : []);
          for (const { n, x } of line) at.set(n.id, { x, y: down });
          down += height(line.map((l) => l.n)) + LINE;
        }
      };
      const lieInOne = () => {
        let end = down;
        for (const [i, s] of list.entries()) {
          const mine = loners(s), many = wide[cols[i]];
          let under = down;
          for (let k = 0; k < mine.length; k += many) {
            const line = mine.slice(k, k + many);
            line.forEach((n, j) => at.set(n.id, { x: x0 + left[cols[i]] + PAD + j * (CARD_WIDTH + LINE), y: under }));
            under += height(line) + LINE;
          }
          end = Math.max(end, under);
        }
        down = end;
      };
      // While no arrow says who calls whom, what was put there first stays on top.
      const inOne = list.flatMap(loners), inTwo = shared.flat();
      const first = (some: ServiceNode[]) => Math.min(...some.map((n) => step.get(n.id)!)), one = first(inOne), two = first(inTwo), put = (some: ServiceNode[]) => Math.min(...some.map((n) => cards.indexOf(n)));
      const oneFirst = one < two || one === two && one === UNKNOWN && put(inOne) < put(inTwo);
      for (const lie of oneFirst ? [lieInOne, lieAcross] : [lieAcross, lieInOne]) lie();
      const h = Math.max(down - LINE + PAD, y + TITLE + 40) - y;
      for (const [i, s] of list.entries()) at.set(s.id, { x: x0 + left[cols[i]], y, w: widths[cols[i]], h });
      w = Math.max(w, left[cols.at(-1)!] + widths[cols.at(-1)!]);
      y += h + BESIDE;
    }
    if (all.length > 0) y -= BESIDE;
    if (!vpc) return { w, h: Math.max(0, y), at };
    w = Math.max(w, onEdge.reduce((sum, n) => sum + size.get(n.id)!.w + LINE, onEdge.length ? 120 : 0)); // the name of the VPC stands beside them
    const block = { w: Math.max(w, all.length ? 0 : 260) + 2 * SIDE, h: Math.max(y + PAD, all.length ? 0 : TITLE + 60), at };
    at.set(vpc.id, { x: 0, y: 0, w: block.w, h: block.h });
    onEdge.reduce((end, n) => { const { w: wide, h } = size.get(n.id)!; at.set(n.id, { x: end - wide, y: Math.round(-h / 2) }); return end - wide - LINE; }, block.w - PAD);
    return block;
  };

  const loose = subnets.some((s) => !place.get(s.id)!.vpc);
  const placed = [...vpcs, ...(loose ? [null] : [])].map((vpc) => ({ vpc, block: blockOf(vpc) }));
  const first = ({ block }: { block: Block }) => Math.min(...[...block.at.keys()].flatMap((id) => step.get(id) ?? []), UNKNOWN);
  placed.sort((a, b) => (first(a) === first(b) ? 0 : first(a) - first(b)) || (a.vpc?.id ?? "") .localeCompare(b.vpc?.id ?? ""));

  // Several VPCs stand in rows of two.
  const at = new Map<string, Laid>(), per = placed.length > 1 ? 2 : 1;
  let y = 0, width = 0;
  for (let i = 0; i < placed.length; i += per) {
    let x = 0;
    for (const { block } of placed.slice(i, i + per)) {
      for (const [id, to] of block.at) at.set(id, { ...to, x: to.x + x, y: to.y + y });
      x += block.w + AROUND;
    }
    width = Math.max(width, x - AROUND);
    y += Math.max(...placed.slice(i, i + per).map((p) => p.block.h)) + AROUND;
  }
  const height = Math.max(0, y - AROUND);

  const rest = cards.filter((n) => !at.has(n.id));
  const reach = (from: string[], forward: boolean) => {
    const seen = new Set(from);
    for (const id of seen) for (const e of flow) { const [a, b] = forward ? [e.source, e.target] : [e.target, e.source]; if (a === id) seen.add(b); }
    return seen;
  };
  const inside = [...at.keys()].filter((id) => isCard.has(id)), after = reach(inside, true), before = reach(inside, false);
  const comesFirst = (n: ServiceNode) => before.has(n.id) && !after.has(n.id);
  // Two services with the same neighbours, such as a main line and its backup, stand side by side.
  const neighbours = (n: ServiceNode) => { const of = (end: "source" | "target", other: "source" | "target") => flow.filter((e) => e[end] === n.id).map((e) => e[other]).sort().join(); return `${of("target", "source")}>${of("source", "target")}`; };
  const twins = (list: ServiceNode[]) => {
    const rows: ServiceNode[][] = [];
    for (const n of list) {
      const twin = rows.find((r) => r.length === 1 && r[0].id !== n.id && neighbours(n) !== ">" && neighbours(r[0]) === neighbours(n));
      if (twin) twin.push(n); else rows.push([n]);
    }
    return rows;
  };
  // One column of cards beside the VPC, each as near as it can be to what it talks to, and a next one when it is full.
  // away says to which side the columns go on.
  const beside = (list: ServiceNode[], edge: number, away: 1 | -1) => {
    const room = Math.max(height, 460), lowest = Math.max(height, 600);
    const high = (row: ServiceNode[]) => Math.max(...row.map((n) => size.get(n.id)!.h)), wide = (row: ServiceNode[]) => row.length * (CARD_WIDTH + TWINS) - TWINS;
    const tall = (rows: ServiceNode[][]) => rows.reduce((sum, row) => sum + high(row) + LINE, -LINE);
    let column: ServiceNode[][] = [], next = edge;
    const put = () => {
      const w = Math.max(...column.map(wide)), x = away > 0 ? next : next - w;
      let from = 0, left = tall(column);
      for (const row of column) {
        const h = high(row), ids = row.map((n) => n.id), near = flow.flatMap((e) => ids.includes(e.source) ? [e.target] : ids.includes(e.target) ? [e.source] : []).flatMap((id) => { const p = at.get(id); return p ? [p.y + size.get(id)!.h / 2] : []; });
        const wanted = near.length ? near.reduce((a, b) => a + b, 0) / near.length - h / 2 : from;
        const top = Math.max(from, Math.min(wanted, lowest - left));
        row.forEach((n, i) => at.set(n.id, { x: x + (w - wide(row)) / 2 + i * (CARD_WIDTH + TWINS), y: Math.round(top) }));
        from = top + h + LINE;
        left -= h + LINE;
      }
      next += away * (w + AROUND);
      column = [];
    };
    for (const row of twins([...list].sort(byStep))) {
      if (column.length && tall([...column, row]) > room) put();
      column.push(row);
    }
    if (column.length) put();
  };
  beside(rest.filter(comesFirst), -AROUND, -1);
  beside(rest.filter((n) => !comesFirst(n)), (placed.length ? width + AROUND : 0), 1);

  // Cards of parts that are in no box stand in rows under everything else.
  const under = Math.max(height, ...[...at].map(([id, p]) => p.y + (p.h ?? size.get(id)!.h))) + 48;
  const each = Math.max(1, Math.floor((Math.max(width, 600) + LINE) / (CARD_WIDTH + LINE)));
  let down = under;
  for (let i = 0; i < quiet.length; i += each) {
    const line = [...quiet].sort(byName).slice(i, i + each);
    line.forEach((n, j) => at.set(n.id, { x: j * (CARD_WIDTH + LINE), y: down }));
    down += Math.max(...line.map((n) => size.get(n.id)!.h)) + LINE;
  }
  return withLaid(nodes, at);
}

export function around(drawn: ServiceNode[]): Rect {
  const all = drawn.map(rectOf), x = Math.min(...all.map((r) => r.x)), y = Math.min(...all.map((r) => r.y));
  return { x, y, w: Math.max(...all.map((r) => r.x + r.w)) - x, h: Math.max(...all.map((r) => r.y + r.h)) - y };
}

// The drawing beside the library in a window of 1440 by 900, less the rulers, the hint above it and the line below it.
const STAGE = { w: 998, h: 546 };
const SMALLEST_TEXT = 11, READABLE = 9;

// readable says whether the small text of a card can still be read when the whole drawing is in view.
export function readable(drawn: ServiceNode[]): boolean {
  if (drawn.length === 0) return true;
  const { w, h } = around(drawn);
  return Math.min(1, STAGE.w / w, STAGE.h / h) * SMALLEST_TEXT >= READABLE;
}
