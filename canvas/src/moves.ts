import { roomFor, withLaid } from "./boxRoom";
import { dropAll, followSubnets, placeOf, takes, type Design, type Drop } from "./placement";
import { configurationSpecs, SPECS, visibleServiceNodes, type Outside, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";
import { boxesAt, boxesUnder, containerRank, type Under } from "./containment";

// moves.ts: one change of the drawing as a whole, without the mouse. A drop first says what the design is now, and then
// the boxes make room. A change in the settings goes the other way round: the design is known, and the cards and boxes
// go where it says. usePlacing.ts joins this to the mouse, the finger and the keyboard.

export interface View { network: boolean; outside: Outside }

// Something from the library goes into the box the mouse points at. Between two boxes, it lies across both. A part of a
// VPC, such as an internet gateway, is never in a subnet, so only the VPC counts for it.
export function underNew(part: ServiceNode, drawn: ServiceNode[], point?: { x: number; y: number }): Under {
  const pointed = point && boxesAt(point, drawn), lies = boxesUnder(part, drawn);
  return pointed?.subnets.length && takes(part) !== "vpc" ? pointed : { subnets: lies.subnets, vpc: pointed?.vpc ?? lies.vpc };
}

// now is the drawing with the parts where they were let go. at is where the mouse pointed, for something new.
export function afterDrop(ids: string[], from: Design, now: ServiceNode[], { network, outside, room, at }: View & { room: boolean; at?: Under }): Design & { drops: Drop[] } {
  const before = visibleServiceNodes(from.nodes, network), drawn = visibleServiceNodes(now, network);
  const { edges, drops } = dropAll(ids, before, drawn, { nodes: now, edges: from.edges }, outside, at);
  const moved = [...new Set([...ids, ...drops.map((d) => d.node.id)])];
  return { nodes: room ? withLaid(now, roomFor(moved, { nodes: now, edges }, drawn, { drop: true, byHand: true, before, was: from, outside })) : now, edges, drops };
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

// next is the design as the settings have it now, or without the parts that were deleted.
export function afterSetting(was: Design, next: Design, { network, outside }: View): Design {
  const design = { nodes: next.nodes, edges: followSubnets(was, { nodes: next.nodes, edges: withoutOldPlaces(was, next) }) }, old = new Map(was.nodes.map((n) => [n.id, n]));
  const moved = next.nodes.filter((n) => {
    const from = placeOf(n.id, was), to = placeOf(n.id, design), before = old.get(n.id);
    return from.vpc !== to.vpc || from.subnets.join() !== to.subnets.join() || !before || takes(before) !== takes(n) || containerRank(before.data.serviceID) !== containerRank(n.data.serviceID);
  }).map((n) => n.id);
  const laid = roomFor(moved, design, visibleServiceNodes(design.nodes, network), { drop: false, before: visibleServiceNodes(was.nodes, network), was, outside });
  return { nodes: withLaid(design.nodes, laid), edges: design.edges };
}
