import { labelForService } from "./awsIcons";
import { bottom, boxesUnder, containerRank, moreForName, NOWHERE, overTop, rectOf, right, type Under } from "./containment";
import { attachedResources, configurationSpecs, isConfigurationNode, isVPCEndpoint, replaceAttachment, SPECS, type Outside, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";

// placement.ts: being inside a box. A part that lies in a subnet on the drawing IS in that subnet: there is no line for
// it, and nothing else to do. Dropping a part writes the same contained_in edges that the settings "Subnets" and "VPC"
// write, with the same function, so the drawing and the settings cannot disagree.
//
// A drop says something about the place of a part only when it lies in other boxes than before. So a database that is in
// two far subnets through a subnet group lies in the VPC beside them, says so on its card, and can be moved around there.

// hidden is the drawing as it was when the network was not shown and what happened brought it back. Undo goes there.
export interface Design { nodes: ServiceNode[]; edges: ServiceEdge[]; hidden?: Design }

type Takes = "subnets" | "subnet" | "vpc" | "either" | "nothing";

// Which kind of box a part belongs in, read from the settings it has. Security groups, roles, route tables and subnet
// groups are in no place, so a card of one stays where it is put.
export function takes(node: ServiceNode): Takes {
  const service = node.data.serviceID;
  if (service === SPECS.vpc.serviceID) return "nothing";
  if (service === SPECS.subnets.serviceID || service === SPECS.internet_gateway.serviceID || service === "aws_default_network_acl") return "vpc";
  if (service === SPECS.nat_gateway.serviceID) return "subnet";
  if (isVPCEndpoint(node)) {
    const type = node.data.serviceSettings?.vpc_endpoint_type;
    return type === "Gateway" ? "vpc" : type === "Interface" ? "subnets" : "either";
  }
  return isConfigurationNode(node) ? "nothing" : "subnets";
}

// A gateway endpoint is a route of the VPC and in none of its subnets, so it sits on the edge.
export const sitsOnEdge = (node: ServiceNode) => isVPCEndpoint(node) && takes(node) === "vpc";

export interface Place {
  subnets: string[]; // also the ones that a subnet group gives it
  vpc: string | null; // its own, or the one its subnets are in
}

// What every part is in, and which parts are boxes. It is worked out once for a design: going through all the arrows for
// each of some thousand services takes seconds. size tells a list that somebody has added to since.
const holders = new WeakMap<ServiceEdge[], { size: number; of: Map<string, string[]> }>(), boxes = new WeakMap<ServiceNode[], { size: number; rank: Map<string, number> }>();
function holdersIn(edges: ServiceEdge[]): Map<string, string[]> {
  const known = holders.get(edges);
  if (known?.size === edges.length) return known.of;
  const of = new Map<string, string[]>();
  for (const e of edges) if (e.data?.edgeType === "contained_in") of.set(e.source, [...of.get(e.source) ?? [], e.target]);
  holders.set(edges, { size: edges.length, of });
  return of;
}
function boxesIn(nodes: ServiceNode[]): Map<string, number> {
  const known = boxes.get(nodes);
  if (known?.size === nodes.length) return known.rank;
  const rank = new Map(nodes.flatMap((n) => containerRank(n.data.serviceID) ? [[n.id, containerRank(n.data.serviceID)] as const] : []));
  boxes.set(nodes, { size: nodes.length, rank });
  return rank;
}

// Where the design says that a part is.
export function placeOf(id: string, { nodes, edges }: Design): Place {
  const parents = holdersIn(edges), ranks = boxesIn(nodes);
  const subnets = new Set<string>(), vpcs: string[] = [], seen = new Set<string>();
  const visit = (at: string) => {
    if (seen.has(at)) return;
    seen.add(at);
    const rank = at === id ? 0 : ranks.get(at);
    if (rank === 2) subnets.add(at);
    if (rank === 1) vpcs.push(at);
    parents.get(at)?.forEach(visit);
  };
  visit(id);
  return { subnets: subnets.size > 1 ? nodes.filter((n) => subnets.has(n.id)).map((n) => n.id) : [...subnets], vpc: vpcs[0] ?? null };
}

const same = (a: string[], b: string[]) => a.length === b.length && a.every((id) => b.includes(id));

// True when the place of a part can be read from where it lies. Everything else says its place in words.
export function placeIsShown(node: ServiceNode, design: Design, drawn: ServiceNode[], under = boxesUnder(node, drawn)): boolean {
  const place = placeOf(node.id, design);
  return same(place.subnets, under.subnets) && (place.vpc === null || place.vpc === under.vpc);
}

// The boxes as they are read: from left to right, and those above each other from top to bottom.
function asRead(ids: string[], nodes: ServiceNode[]): string[] {
  const at = new Map(nodes.map((n) => [n.id, rectOf(n)]));
  return [...ids].sort((a, b) => {
    const p = at.get(a)!, q = at.get(b)!;
    return right(p) <= q.x || right(q) <= p.x ? p.x - q.x : p.y - q.y;
  });
}

export interface Dropped {
  edges: ServiceEdge[];
  into: string[]; // the boxes it is in now, when that changed
  outOf: string[]; // the boxes it left, when it is in none now
  released: ServiceNode[]; // subnet groups that gave it another place
  staysOutside: string | null; // the box it was dropped on, when AWS runs this service outside the network
}

// dropPart says what a drop does to the design. before and now are the boxes the part lay in and lies in.
export function dropPart(node: ServiceNode, before: Under, now: Under, design: Design, outside: Outside): Dropped {
  const { nodes, edges } = design;
  const out: Dropped = { edges, into: [], outOf: [], released: [], staysOutside: null };
  const kind = takes(node);
  if (kind === "nothing") return out;
  if (outside(node)) return staysOut(node, before, now, design);

  const groups = [SPECS.db_subnet_group, SPECS.cache_subnet_group];
  const direct = attachedResources(node.id, SPECS.vpc, nodes, edges)[0]?.id ?? null;
  const setVPC = (from: ServiceEdge[], vpc: string | null) => replaceAttachment(node.id, SPECS.vpc, vpc ? [vpc] : [], nodes, from);

  if (kind === "vpc" || kind === "either" && now.subnets.length === 0 && before.subnets.length === 0) {
    if (now.vpc ? now.vpc === direct : !before.vpc || !direct) return out;
    return { ...out, edges: setVPC(edges, now.vpc), into: now.vpc ? [now.vpc] : [], outOf: now.vpc ? [] : [direct!] };
  }

  const was = placeOf(node.id, design), vpcOf = (subnet: string) => placeOf(subnet, design).vpc;
  // A service runs in one VPC. A card that reaches into two of them goes into the one that more of it lies on.
  const other = (subnet: string) => vpcOf(subnet) && vpcOf(now.subnets[0]) && vpcOf(subnet) !== vpcOf(now.subnets[0]);
  if (now.subnets.some(other) && !same(now.subnets, was.subnets)) now = { subnets: now.subnets.filter((s) => !other(s)), vpc: vpcOf(now.subnets[0]) };
  const left = now.subnets.length === 0 && (before.subnets.length > 0 || before.vpc !== null && now.vpc !== before.vpc);
  const next = now.subnets.length > 0 ? (kind === "subnet" ? now.subnets.slice(0, 1) : asRead(now.subnets, nodes)) : left ? [] : was.subnets;
  // A design from before can also name the VPC of a service itself. It goes when the service goes.
  const moved = direct && direct !== now.vpc && (next.length > 0 || direct === before.vpc);
  if (same(next, was.subnets)) return moved ? { ...out, edges: setVPC(edges, null), outOf: next.length ? [] : [direct] } : out;
  const released = groups.flatMap((spec) => attachedResources(node.id, spec, nodes, edges));
  const placed = [SPECS.subnets, ...groups].reduce((list, spec) => replaceAttachment(node.id, spec, spec === SPECS.subnets ? next : [], nodes, list), edges);
  // What it is in through something else, such as the cluster it runs in, stays as it is.
  const still = placeOf(node.id, { nodes, edges: placed }).subnets, outOf = next.length ? [] : was.subnets.filter((id) => !still.includes(id));
  if (next.length === 0 && outOf.length === 0) return moved ? { ...out, edges: setVPC(edges, null), outOf: [direct] } : out;
  return { ...out, edges: moved || kind === "either" ? setVPC(placed, null) : placed, into: next, outOf, released };
}

// AWS runs this service outside the network, so no box takes it. An older design can place it in one all the same. That
// stays as it is until the service is moved to somewhere else.
function staysOut(node: ServiceNode, before: Under, now: Under, design: Design): Dropped {
  const { nodes, edges } = design, was = placeOf(node.id, design), old = was.subnets.length ? was.subnets : was.vpc ? [was.vpc] : [];
  const out: Dropped = { edges, into: [], outOf: [], released: [], staysOutside: now.subnets[0] ?? now.vpc };
  if (old.length === 0) return out;
  if (same(now.subnets, before.subnets) && now.vpc === before.vpc) return { ...out, staysOutside: null };
  const specs = [SPECS.subnets, SPECS.vpc, SPECS.db_subnet_group, SPECS.cache_subnet_group];
  const placed = specs.reduce((list, spec) => replaceAttachment(node.id, spec, [], nodes, list), edges), still = placeOf(node.id, { nodes, edges: placed });
  const outOf = old.filter((id) => id !== still.vpc && !still.subnets.includes(id));
  return outOf.length ? { ...out, outOf, edges: placed } : out;
}

// An arrow drawn from a part to a box, or the other way round, says that the part is in the box.
export function placeInto(node: ServiceNode, box: ServiceNode, design: Design, outside: Outside): Dropped {
  const vpcOf = placeOf(box.id, design).vpc, isVPC = containerRank(box.data.serviceID) === 1;
  const none: Dropped = { edges: design.edges, into: [], outOf: [], released: [], staysOutside: null };
  // Two boxes of the same kind are never in each other.
  if (containerRank(node.data.serviceID) === containerRank(box.data.serviceID)) return none;
  // Rules of a VPC, such as a security group or a route table, have a card without a place. They can belong to a VPC.
  if (takes(node) === "nothing") {
    if (!isVPC || node.data.nodeType !== "network_boundary" || configurationSpecs(node).length > 0 || attachedResources(node.id, SPECS.vpc, design.nodes, design.edges).some((n) => n.id === box.id)) return none;
    return { ...none, edges: replaceAttachment(node.id, SPECS.vpc, [box.id], design.nodes, design.edges), into: [box.id] };
  }
  const here = placeOf(node.id, design).subnets.filter((id) => takes(node) !== "subnet" && id !== box.id);
  const now: Under = isVPC ? { subnets: [], vpc: box.id } : { subnets: takes(node) === "vpc" ? [] : [...here, box.id], vpc: vpcOf };
  return dropPart(node, NOWHERE, now, design, outside);
}

// What an arrow to a box says when it changes nothing.
export function arrowWords(node: ServiceNode, box: ServiceNode, design: Design): string {
  const name = node.data.label, where = box.data.label, isVPC = containerRank(box.data.serviceID) === 1, place = placeOf(node.id, design);
  if (place.vpc === box.id || place.subnets.includes(box.id)) return `${name} is in ${where} already.`;
  if (containerRank(node.data.serviceID) > 0) return isVPC ? "A VPC is not in another VPC." : "A subnet is not in another subnet.";
  if (takes(node) !== "nothing") return `Choose a subnet in ${where}. A service is in a subnet, not in the VPC itself.`;
  if (configurationSpecs(node).some((spec) => spec.id === SPECS.subnets.id)) return `Choose ${isVPC ? "the subnets" : where} in the settings of ${name}.`;
  if (configurationSpecs(box).some((spec) => spec.serviceID === node.data.serviceID)) return `Choose ${name} in the settings of ${where}.`;
  return `${name} is not in a ${isVPC ? "VPC" : "subnet"}. Choose it in the settings of the services that use it.`;
}

// A design from before can name the VPC of a service as well as its subnet. When the subnet goes to another VPC, or to
// none, the service does not name the old one any more.
export function followSubnets(was: Design, { nodes, edges }: Design): ServiceEdge[] {
  const vpcOf = (subnet: string, design: Design) => attachedResources(subnet, SPECS.vpc, design.nodes, design.edges)[0]?.id;
  const left = was.nodes.filter((n) => containerRank(n.data.serviceID) === 2 && vpcOf(n.id, was) && vpcOf(n.id, was) !== vpcOf(n.id, { nodes, edges }));
  if (left.length === 0) return edges;
  return nodes.reduce((list, n) => {
    const own = attachedResources(n.id, SPECS.vpc, nodes, list)[0]?.id, { subnets } = placeOf(n.id, { nodes, edges: list });
    if (!own || containerRank(n.data.serviceID) > 0 || subnets.some((id) => vpcOf(id, { nodes, edges }) === own)) return list;
    return left.some((s) => vpcOf(s.id, was) === own && subnets.includes(s.id)) ? replaceAttachment(n.id, SPECS.vpc, [], nodes, list) : list;
  }, edges);
}

export interface Drop { node: ServiceNode; dropped: Dropped }

// dropAll is a drop of one or more parts. A box that is dropped over parts that are in no box yet takes them in.
// at is where the mouse pointed, for something new from the library.
export function dropAll(ids: string[], before: ServiceNode[], now: ServiceNode[], design: Design, outside: Outside, at?: Under): { edges: ServiceEdge[]; drops: Drop[] } {
  let { edges } = design;
  const drops: Drop[] = [], was = new Map(before.map((n) => [n.id, n]));
  const drop = (node: ServiceNode, to: Under) => {
    const old = was.get(node.id), dropped = dropPart(node, old ? boxesUnder(old, before) : NOWHERE, to, { nodes: design.nodes, edges }, outside);
    edges = dropped.edges;
    drops.push({ node, dropped });
  };
  const parts = now.filter((n) => ids.includes(n.id));
  for (const n of parts) drop(n, at ?? boxesUnder(n, now));
  for (const box of parts.filter((n) => containerRank(n.data.serviceID) > 0)) for (const n of now) {
    const place = placeOf(n.id, { nodes: design.nodes, edges }), to = boxesUnder(n, now);
    if (ids.includes(n.id) || place.vpc || place.subnets.length || outside(n) || !(to.subnets.includes(box.id) || to.vpc === box.id)) continue;
    drop(n, to);
  }
  return { edges: followSubnets(design, { nodes: design.nodes, edges }), drops: drops.filter(({ dropped: d }) => d.staysOutside || d.into.length || d.outOf.length) };
}

export const listed = (names: string[]) => names.length < 2 ? names.join("") : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`;
export type NameOf = (id: string) => string;

// The one line after a drop, or null when the drop changed no place.
export function droppedWords(node: ServiceNode, dropped: Dropped, nameOf: NameOf): string | null {
  const name = nameOf(node.id);
  if (dropped.staysOutside) return `${name} stays outside ${nameOf(dropped.staysOutside)}: AWS runs this service outside your network.`;
  const group = dropped.released.length ? ` It no longer uses the subnet group ${listed(dropped.released.map((g) => g.data.label))}.` : "";
  if (dropped.into.length) return `${name} is now in ${listed(dropped.into.map(nameOf))}.${group}`;
  if (dropped.outOf.length) return `${name} is no longer in ${listed(dropped.outOf.map(nameOf))}.${group}`;
  return null;
}

// The one line after another place was chosen in the settings, or null when the place is the same.
export function chosenWords(node: ServiceNode, was: Design, now: Design, nameOf: NameOf): string | null {
  const old = placeOf(node.id, was), next = placeOf(node.id, now), into = asRead(next.subnets, now.nodes);
  if (same(old.subnets, next.subnets) && (into.length > 0 || old.vpc === next.vpc)) return null;
  if (takes(node) === "nothing") return `The subnets of ${nameOf(node.id)} are ${into.length ? listed(into.map(nameOf)) : "not chosen"} now.`;
  const all = (p: Place) => p.subnets.length ? p.subnets : p.vpc ? [p.vpc] : [];
  return droppedWords(node, { edges: now.edges, into: into.length ? into : all(next), outOf: asRead(all(old), now.nodes), released: [], staysOutside: null }, nameOf);
}

// The one line after a drop of several parts.
export function dropsInWords(drops: Drop[], nameOf: NameOf): string | null {
  const lines = drops.flatMap(({ node, dropped }) => droppedWords(node, dropped, nameOf) ?? []);
  const boxes = new Set(drops.map(({ dropped }) => listed(dropped.into.map(nameOf))));
  if (lines.length < 2) return lines[0] ?? null;
  if (boxes.size > 1 || boxes.has("")) return lines.length === 2 ? lines.join(" ") : `${lines.length} parts are in another place now.`;
  return `${lines.length < 4 ? listed(drops.map(({ node }) => nameOf(node.id))) : `${lines.length} parts`} are now in ${[...boxes][0]}.`;
}

// What each box says while a part is dragged: the same as the line after the drop, before it happens.
export function dropHints(dropped: Dropped, nameOf: NameOf): Map<string, string> {
  if (dropped.staysOutside) return new Map([[dropped.staysOutside, "Stays outside"]]);
  if (dropped.into.length) return new Map(dropped.into.map((id, i) => [id, `${i ? "and" : "Into"} ${nameOf(id)}`]));
  return new Map(dropped.outOf.map((id) => [id, `Out of ${nameOf(id)}`]));
}

// How much fits on one line of a card.
const LINE = 34;
const COUNTS = 38; // the same when it says only how many there are, in narrower letters
const NAME = 60; // the part of a card with its name

// How tall a card is without the words about its place: at least, by what else it says, and as it was measured, less the
// most those words can take. Whether they are needed is decided by both and never by the height as it is now: a card that
// is taller for its words could need them for being taller, and one without them for being shorter.
const WORDS = 36, ONE_MORE = 19; // the first line of what a card says below its name, and every further one
const usesParts = ({ id }: ServiceNode, { nodes, edges }: Design) => [SPECS.security_groups, SPECS.iam_role].some((spec) => attachedResources(id, spec, nodes, edges).length > 0);
export function heightsOf(node: ServiceNode, design: Design): [number, number] {
  const { data } = node, ownName = data.serviceID && data.label === labelForService(data.serviceID);
  const least = (ownName ? 52 : 63) + moreForName(data.label) + (usesParts(node, design) ? WORDS : 0) + (data.appLink ? 23 : 0);
  return [least, Math.max(least, rectOf(node).h - WORDS)];
}
// The same with those words.
export const heightWithWords = (node: ServiceNode, design: Design) => Math.max(rectOf(node).h, heightsOf(node, design)[0] + (usesParts(node, design) ? ONE_MORE : WORDS));

// How far down the name of a subnet stands: below the cards that are also in the subnet above it, and lie over the border
// between the two.
export function nameBelow(box: ServiceNode, design: Design, drawn: ServiceNode[]): number {
  if (containerRank(box.data.serviceID) !== 2) return 0;
  const at = rectOf(box), above = new Set(drawn.filter((n) => containerRank(n.data.serviceID) === 2 && bottom(rectOf(n)) <= at.y).map((n) => n.id));
  const over = drawn.filter((n) => containerRank(n.data.serviceID) === 0 && overTop(at, [rectOf(n)]) > 0);
  return overTop(at, over.filter((n) => { const { subnets } = placeOf(n.id, design); return subnets.length === 2 && subnets.includes(box.id) && subnets.some((s) => above.has(s)); }).map(rectOf));
}

export interface Summary {
  place?: string; // the place, when it cannot be read from where the card lies
  parts?: string; // the security groups and the role
  all: string; // the same in full, for the pointer and for a screen reader
}

// summaryOf is what a card says about the parts it uses: by name where there is room, else how many there are.
export function summaryOf(node: ServiceNode, design: Design, drawn: ServiceNode[], network: boolean, outside: Outside): Summary | undefined {
  if (containerRank(node.data.serviceID) > 0) return undefined;
  const { nodes, edges } = design, nameOf = (id: string) => nodes.find((n) => n.id === id)?.data.label ?? id;
  const named = (ids: string[]) => listed(ids.map(nameOf)), count = (n: number, one: string) => `${n} ${one}${n === 1 ? "" : "s"}`;
  const groups = attachedResources(node.id, SPECS.security_groups, nodes, edges).map((n) => n.id), role = attachedResources(node.id, SPECS.iam_role, nodes, edges)[0]?.id;
  const { subnets, vpc } = placeOf(node.id, design);
  // Something that is neither a box nor a group of subnets, such as the cluster a service runs in.
  const other = edges.filter((e) => e.source === node.id && e.data?.edgeType === "contained_in").flatMap((e) => nodes.filter((n) => n.id === e.target && !isConfigurationNode(n))).map((n) => n.id);
  const where = [...(subnets.length ? subnets : vpc ? [vpc] : []), ...other];
  // Only the part with the name counts: a line more or less, or a card that is not measured yet, changes nothing.
  const at = rectOf(node), under = boxesUnder(node, drawn, { ...at, h: Math.min(at.h, NAME) });
  // Over the border between a subnet and the one below it lies the whole card.
  const lies = () => placeIsShown(node, design, drawn, under) || subnets.length === 2 && heightsOf(node, design).every((h) => placeIsShown(node, design, drawn, boxesUnder(node, drawn, { ...at, h })));
  const shown = other.length === 0 && (where.length === 0 || lies());
  const loose = network && where.length === 0 && under.vpc !== null && ["subnets", "subnet", "either"].includes(takes(node)) && !outside(node);
  const place = loose ? "Not in a subnet yet" : shown ? "" : `In ${named(where)}`;
  const short = place.length > LINE ? `In ${count(where.length, "subnet")}` : place;
  const many = groups.length ? count(groups.length, "security group") : "";
  const join = (...parts: string[]) => parts.filter(Boolean).join(" · ");
  // While the network is hidden, the place stands in the same line, and the shortest words that say it all are used.
  const lines = network ? [join(named(groups), role ? nameOf(role) : ""), join(named(groups), role ? "IAM role" : ""), join(many, role ? "IAM role" : "")]
    : [join(place, named(groups), role ? nameOf(role) : ""), join(place, named(groups), role ? "IAM role" : ""), join(place, many, role ? "IAM role" : ""), join(subnets.length ? count(subnets.length, "subnet") : place, many, role ? "IAM role" : "")];
  const least = lines.at(-1)!, parts = lines.find((l) => l.length <= LINE) ?? (least.length <= COUNTS ? least : least.replace(/IAM role$/, "role"));
  const all = [place && `${place}.`, groups.length && `Security group${groups.length > 1 ? "s" : ""}: ${named(groups)}.`, role && `IAM role: ${nameOf(role)}.`].filter(Boolean).join(" ");
  return all ? { ...(network && place ? { place: short } : {}), ...(parts ? { parts } : {}), all } : undefined;
}

// What the title of a box says besides its name: the parts that belong to it and are not on the drawing themselves.
export function boxParts(box: ServiceNode, { nodes, edges }: Design, drawn: ServiceNode[]): string[] {
  const hidden = (n: ServiceNode) => !drawn.some((d) => d.id === n.id);
  const specs = containerRank(box.data.serviceID) === 1 ? [SPECS.internet_gateway] : [SPECS.route_table, SPECS.nat_gateway];
  return specs.flatMap((spec) => attachedResources(box.id, spec, nodes, edges)).filter(hidden).map((n) => n.data.label);
}

// A line that says which part belongs to which, and not that data flows: a security group, a role, a route table, a
// subnet group. Being inside something is never a line, except in a group of subnets, which is no box.
export function isRelation(edge: ServiceEdge, nodes: ServiceNode[]): boolean {
  const type = edge.data?.edgeType;
  if (type === "contained_in") return true;
  if (type !== "depends_on" && type !== "authenticates_via") return false;
  return nodes.some((n) => (n.id === edge.source || n.id === edge.target) && isConfigurationNode(n));
}

// The line to such a part is drawn while one of the two is looked at.
export function relationShown(edge: ServiceEdge, nodes: ServiceNode[], looked: Set<string>): boolean {
  if (!looked.has(edge.source) && !looked.has(edge.target)) return false;
  return edge.data?.edgeType !== "contained_in" || nodes.some((n) => n.id === edge.target && isConfigurationNode(n) && containerRank(n.data.serviceID) === 0);
}
