import { roomFor, sameRect, withLaid } from "./boxRoom";
import { dropAll, followSubnets, placeOf, takes, type Design, type Drop } from "./placement";
import { configurationSpecs, SPECS, visibleServiceNodes, type Outside, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";
import { boxesAt, boxesUnder, containerRank, NAME_LINE, rectOf, type Under } from "./containment";

// moves.ts: one change of the drawing as a whole, without the mouse. A drop first says what the design is now, and then
// the boxes make room. A change in the settings goes the other way round: the design is known, and the cards and boxes
// go where it says. usePlacing.ts joins this to the mouse, the finger and the keyboard.

export interface View { network: boolean; outside: Outside }
const both = (a: Design, b: Design): Design => ({ nodes: [...a.nodes, ...b.nodes], edges: [...a.edges, ...b.edges] });

// Something from the library goes into the box the mouse points at. Between two boxes, it lies across both. A part of a
// VPC, such as an internet gateway, is never in a subnet, so only the VPC counts for it. How tall a new card will be is
// not known yet, so the line with its name counts, which is the one under the mouse.
export function underNew(part: ServiceNode, drawn: ServiceNode[], point?: { x: number; y: number }): Under {
  const at = rectOf(part), pointed = point && boxesAt(point, drawn), lies = boxesUnder(part, drawn, containerRank(part.data.serviceID) > 0 ? at : { ...at, h: Math.min(at.h, NAME_LINE) });
  return pointed?.subnets.length && takes(part) !== "vpc" ? pointed : { subnets: lies.subnets, vpc: pointed?.vpc ?? lies.vpc };
}

// now is the drawing with the parts where they were let go. at is where the mouse pointed, for something new. guided is
// a drag that showed what it lies level with. copies are put down by dragging: they come from where their originals lie.
export function afterDrop(ids: string[], from: Design, now: ServiceNode[], { network, outside, room, at, guided, copies }: View & { room: boolean; at?: Under; guided?: boolean; copies?: Design }): Design & { drops: Drop[] } {
  const start = copies ? both(from, copies) : from, seen = (nodes: ServiceNode[]) => visibleServiceNodes(nodes, network, start.edges);
  const before = seen(from.nodes), drawn = seen(now);
  const { edges, drops } = dropAll(ids, copies ? seen(start.nodes) : before, drawn, { nodes: now, edges: start.edges }, outside, at);
  const moved = [...new Set([...ids, ...(copies?.nodes ?? []).map((n) => n.id), ...drops.map((d) => d.node.id)])];
  return { nodes: room ? withLaid(now, roomFor(moved, { nodes: now, edges }, drawn, { drop: true, byHand: true, guided, before, was: from, outside })) : now, edges, drops };
}

// Parts that another service was chosen for. What was in a box is not in it when it is another kind of box now, or
// none, and one that has no place, such as a security group, is in no subnet.
function withoutOldPlaces(was: Design, { nodes, edges }: Design): ServiceEdge[] {
  const old = new Map(was.nodes.map((n) => [n.id, n])), now = new Map(nodes.map((n) => [n.id, n])), rank = (n?: ServiceNode) => containerRank(n?.data.serviceID);
  const other = nodes.filter((n) => old.has(n.id) && old.get(n.id)!.data.serviceID !== n.data.serviceID);
  if (other.length === 0) return edges;
  const group = (n: ServiceNode) => takes(n) === "nothing" && configurationSpecs(n).some((spec) => spec.id === SPECS.subnets.id);
  const box = new Set(other.filter((n) => rank(n) !== rank(old.get(n.id))).map((n) => n.id)), held = new Set(other.filter((n) => box.has(n.id) || group(old.get(n.id)!)).map((n) => n.id));
  const loose = new Set(other.filter((n) => takes(n) === "nothing" && !group(n)).map((n) => n.id));
  return edges.filter((e) => e.data?.edgeType !== "contained_in" || !box.has(e.source) && !held.has(e.target) && !(loose.has(e.source) && rank(now.get(e.target)) === 2));
}

// Undo, when parts were moved by hand since. since is the drawing before the first of those moves: what lies elsewhere now
// or has another size stays so, and only the rest goes back to before. What the design puts somewhere else then goes there,
// and the boxes make room for what was moved.
export function keepingMoves(before: Design, now: Design, since: ServiceNode[], { network, outside }: View): Design {
  const old = new Map(since.map((n) => [n.id, rectOf(n)])), is = new Map(now.nodes.map((n) => [n.id, n]));
  const moved = before.nodes.filter((n) => { const at = is.get(n.id), was = old.get(n.id); return at && was && !(containerRank(n.data.serviceID) ? sameRect(rectOf(at), was) : at.position.x === was.x && at.position.y === was.y); }).map((n) => n.id);
  if (moved.length === 0) return before;
  const drawn = (nodes: ServiceNode[]) => visibleServiceNodes(nodes, network, before.edges), place = (id: string, d: Design) => JSON.stringify(placeOf(id, d));
  const other = before.nodes.filter((n) => !is.has(n.id) || place(n.id, before) !== place(n.id, now)).map((n) => n.id);
  const kept = before.nodes.map((n) => { const at = is.get(n.id)!; return moved.includes(n.id) ? { ...n, position: at.position, style: at.style, width: at.width, height: at.height } : n; });
  const there = withLaid(kept, roomFor(other, { nodes: kept, edges: before.edges }, drawn(kept), { drop: false, before: visibleServiceNodes(now.nodes, network, now.edges), was: now, outside }));
  return { nodes: withLaid(there, roomFor(moved, { nodes: there, edges: before.edges }, drawn(there), { drop: true, outside })), edges: before.edges };
}

// next is the design as the settings have it now, or without the parts that were deleted. ids are the parts that look for
// a place, when it is known: what came along in a copied box lies in it as it did in the original.
export function afterSetting(was: Design, next: Design, { network, outside, ids }: View & { ids?: string[] }): Design {
  const design = { nodes: next.nodes, edges: followSubnets(was, { nodes: next.nodes, edges: withoutOldPlaces(was, next) }) }, old = new Map(was.nodes.map((n) => [n.id, n]));
  const moved = ids ?? next.nodes.filter((n) => {
    const from = placeOf(n.id, was), to = placeOf(n.id, design), before = old.get(n.id);
    return from.vpc !== to.vpc || from.subnets.join() !== to.subnets.join() || !before || takes(before) !== takes(n) || containerRank(before.data.serviceID) !== containerRank(n.data.serviceID);
  }).map((n) => n.id);
  const laid = roomFor(moved, design, visibleServiceNodes(design.nodes, network, design.edges), { drop: false, before: visibleServiceNodes(was.nodes, network, was.edges), was, outside });
  return { nodes: withLaid(design.nodes, laid), edges: design.edges };
}
