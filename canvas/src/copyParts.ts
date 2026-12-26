import { containerRank } from "./containment";
import { dropsInWords, isRelation, listed, placeOf, type Design, type Drop, type NameOf } from "./placement";
import { isConfigurationNode, SPECS, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";

// copyParts.ts: what a copy of a part is. Duplicate, Alt and drag, and copy and paste all come here.
//
// A copy has the settings of the original and is where the original is: in the same subnets, with the same security
// groups and role, which both use from then on. Arrows between copied parts are copied. An arrow to anything else is a
// decision of the person, so it is only offered. What belongs to one thing only stays with it: the app a service is
// linked to, a result, its measured capacity (which the workload keeps by id) and an accepted warning (which the server
// keeps by id).
//
// A box takes along what lies in it and nowhere else, and comes without an address range, because two boxes cannot have the
// same: the server gives it the next one. One subnet that is copied gets the next zone in the same way. Several, or those of
// a copied VPC, stay spread over the zones as they are.
// Route tables, rules and gateways belong to one network, so a copy of a whole VPC has its own.

export interface Copies {
  nodes: ServiceNode[];
  edges: ServiceEdge[];
  of: Map<string, string>; // the id of the copy, by the id of the original
  arrows: ServiceEdge[]; // the arrows to parts that were not copied, ready to be added
}

// "Shop server" gives "Shop server 2", and that "Shop server 3". A long number is part of the name. A name that nothing has
// any more, as in another design, stays as it is.
export function nextName(name: string, taken: Iterable<string>): string {
  const used = new Set([...taken].map((t) => t.trim().toLowerCase())), whole = name.trim();
  if (!whole) return "Copy";
  if (!used.has(whole.toLowerCase())) return whole;
  const [, base, number] = /^(.*\S)\s+(\d{1,3})$/.exec(whole) ?? [null, whole, "1"];
  for (let n = Number(number) + 1; ; n++) if (!used.has(`${base} ${n}`.toLowerCase())) return `${base} ${n}`;
}

// A name nobody typed: a part is called after its service, and the second one of a kind has a number.
export const unnamed = (name: string, service: string) => name === service || name.startsWith(`${service} `) && /^\d{1,3}$/.test(name.slice(service.length + 1));

// The parts and what goes along with them.
export function withContents(ids: string[], design: Design): Set<string> {
  const rank = new Map(design.nodes.map((n) => [n.id, containerRank(n.data.serviceID)])), all = new Set(ids);
  if (!ids.some((id) => rank.get(id))) return all;
  // The subnets of a VPC first, then what is in the subnets.
  for (const inBox of [2, 0]) for (const n of design.nodes) {
    if (rank.get(n.id) !== inBox) continue;
    const { subnets, vpc } = placeOf(n.id, design), homes = subnets.length ? subnets : vpc ? [vpc] : [];
    if (homes.length && homes.every((id) => all.has(id))) all.add(n.id);
  }
  if (ids.some((id) => rank.get(id) === 1)) {
    const ofNetwork = new Set(design.nodes.filter((n) => isConfigurationNode(n) && n.data.nodeType === "network_boundary" && !rank.get(n.id)).map((n) => n.id));
    for (const id of all) for (const e of design.edges) if (e.source === id && ofNetwork.has(e.target)) all.add(e.target);
  }
  return all;
}

// copyParts copies the parts of one design into another, which is the same one or a later state of it.
export function copyParts(ids: string[], from: Design, into: Design, newID: (prefix: string, taken: { id: string }[]) => string): Copies {
  const all = withContents(ids, from), originals = from.nodes.filter((n) => all.has(n.id));
  const of = new Map(originals.map((n) => [n.id, newID(isConfigurationNode(n) ? "config" : n.data.nodeType, into.nodes)]));
  const names = into.nodes.map((n) => n.data.label);
  const renamed = (id: string) => of.get(id) ?? id;
  const one = ids.length === 1 && containerRank(originals.find((n) => n.id === ids[0])?.data.serviceID) === 2;
  const inWords = (fields: Record<string, string> | undefined) => fields && Object.fromEntries(Object.entries(fields).map(([key, value]) => [key, renamed(value)]));
  const nodes = originals.map((n): ServiceNode => {
    const { appLink: _app, appBuild: _build, simState: _state, servicePosition: _service, networkPosition: _network, cidrBlock, availabilityZone, ...data } = n.data;
    void [_app, _build, _state, _service, _network];
    const label = nextName(data.label, names);
    names.push(label);
    return { ...n, id: of.get(n.id)!, selected: false, dragging: false, data: {
      ...structuredClone(data), label, capability: inWords(data.capability) ?? {},
      ...(data.serviceSettings ? { serviceSettings: inWords(data.serviceSettings) } : {}),
      ...(cidrBlock && !containerRank(data.serviceID) ? { cidrBlock } : {}),
      ...(availabilityZone && !(one && n.id === ids[0]) ? { availabilityZone } : {}),
      ...(data.securityGroupRules ? { securityGroupRules: data.securityGroupRules.map((r) => r.source_security_group ? { ...r, source_security_group: renamed(r.source_security_group) } : { ...r }) } : {}),
      ...(data.routes ? { routes: data.routes.map((r) => ({ ...r, target: renamed(r.target) })) } : {}),
    } };
  });

  const there = new Set(into.nodes.map((n) => n.id)), edges: ServiceEdge[] = [], arrows: ServiceEdge[] = [];
  for (const e of from.edges) {
    const source = of.get(e.source), target = of.get(e.target);
    if (!source && !target || !e.data) continue;
    const relation = isRelation(e, from.nodes), outer = source ? e.target : e.source;
    if (!(source && target) && (!there.has(outer) || relation && !source)) continue;
    const copy: ServiceEdge = { id: newID("connection", into.edges), source: source ?? e.source, target: target ?? e.target, type: e.type, label: e.label,
      data: { edgeType: e.data.edgeType, ...(e.data.purpose ? { purpose: e.data.purpose } : {}) } };
    (source && target || relation ? edges : arrows).push(copy);
  }
  return { nodes, edges, of, arrows };
}

// The one line after it. ids are the copies of what was picked, without what came along, and drops is what the place where
// they were put changed.
export function copiedWords(ids: string[], { nodes }: Copies, drops: Drop[], nameOf: NameOf): string {
  const some = (all: string[]) => all.length > 3 ? `${all.length} parts` : listed(all.map(nameOf));
  const boxes = nodes.filter((n) => containerRank(n.data.serviceID) > 0);
  // A gateway is not on the drawing, but it is one more to run and to pay for.
  const gateway = (n: ServiceNode) => n.data.serviceID === SPECS.nat_gateway.serviceID || n.data.serviceID === SPECS.internet_gateway.serviceID;
  const inIt = ids.length > 1 ? [] : nodes.filter((n) => !ids.includes(n.id) && (!isConfigurationNode(n) || boxes.includes(n) || gateway(n))).map((n) => n.id);
  // One place for all of them is said in the same sentence.
  const places = new Set(drops.map(({ dropped: d }) => d.staysOutside || d.released.length ? "" : d.into.length ? ` to ${listed(d.into.map(nameOf))}` : ` outside ${listed(d.outOf.map(nameOf))}`));
  const place = drops.length === ids.length && places.size === 1 ? [...places][0] : "";
  return [`${ids.length > 3 ? `${ids.length} copies` : listed(ids.map(nameOf))} added${place}${inIt.length ? `, with ${some(inIt)} in it` : ""}.`,
    !place && dropsInWords(drops, nameOf)].filter(Boolean).join(" ");
}

// The copied boxes, which need an address range each, and what is said about it when the server gave them none.
export const boxesOf = ({ nodes }: Copies): string[] => nodes.filter((n) => containerRank(n.data.serviceID) > 0).map((n) => n.id);
export const needsRange = (boxes: number): string => boxes === 1 ? "The copied box needs an address range of its own." : `The ${boxes} copied boxes need address ranges of their own.`;

export function offerWords(arrows: number, picked: number): string | null {
  return arrows ? `Also copy ${picked > 1 ? "their" : "its"} ${arrows > 1 ? `${arrows} connections` : "connection"}` : null;
}
