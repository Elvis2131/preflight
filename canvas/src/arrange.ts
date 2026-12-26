import { CARD_WIDTH, containerRank, moreForName, rectOf } from "./containment";
import { missing, putRight, roomFor, withLaid, type Laid } from "./boxRoom";
import { arrangeNetwork, readable, stepsOf } from "./networkLayout";
import { heightsOf, placeOf } from "./placement";
import { isLinkable } from "./appLink";
import { attachedResources, isConfigurationNode, SPECS, visibleServiceNodes, type Outside, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";

// arrange.ts: Arrange, and the two views of one design: with its network on the drawing and without. Each view keeps its
// own places. Nothing here changes the design.

const ROW = 190, COLUMN = 320;
const LOW = 50, HIGH = 240; // no card is lower or higher

// The services alone, one row for every step along the arrows. Parts that were put on the drawing by hand stand beside them.
export function arrangeServices(nodes: ServiceNode[], edges: ServiceEdge[]): ServiceNode[] {
  const services = nodes.filter((n) => !isConfigurationNode(n)), ids = new Set(services.map((n) => n.id));
  const flow = edges.filter((e) => ids.has(e.source) && ids.has(e.target) && e.data?.edgeType !== "contained_in" && e.data?.edgeType !== "authenticates_via" && e.source !== e.target);
  const steps = stepsOf([...ids], flow), at = new Map<string, Laid>();
  const byID = (a: ServiceNode, b: ServiceNode) => a.id < b.id ? -1 : 1;
  [...new Set(steps.values())].sort((a, b) => a - b).forEach((step, y) => services.filter((n) => steps.get(n.id) === step).sort(byID)
    .forEach((n, i, row) => at.set(n.id, { x: (i - (row.length - 1) / 2) * COLUMN, y: y * ROW })));
  const x = services.length ? Math.max(...[...at.values()].map((p) => p.x)) + CARD_WIDTH + 120 : 0;
  visibleServiceNodes(nodes, false, edges).filter(isConfigurationNode).sort(byID).forEach((n, i) => at.set(n.id, { x: x + (i % 3) * 250, y: Math.floor(i / 3) * 110 }));
  return withLaid(nodes, at);
}

export function arrange(nodes: ServiceNode[], edges: ServiceEdge[], network: boolean, outside: Outside): ServiceNode[] {
  const drawn = visibleServiceNodes(nodes, network, edges);
  return drawn.some((n) => containerRank(n.data.serviceID) > 0) ? arrangeNetwork(nodes, edges, drawn, outside) : arrangeServices(nodes, edges);
}

// A card is measured only after it was drawn, and it is shorter in the view with the network. What it will say gives its
// height well enough to lay out the first drawing.
function arrangeUnseen(nodes: ServiceNode[], edges: ServiceEdge[], outside: Outside): ServiceNode[] {
  const uses = (n: ServiceNode) => [SPECS.security_groups, SPECS.iam_role].some((spec) => attachedResources(n.id, spec, nodes, edges).length > 0);
  const guessed = nodes.map((n) => containerRank(n.data.serviceID) > 0 || isConfigurationNode(n) ? n
    : { ...n, measured: { width: CARD_WIDTH, height: 66 + (uses(n) ? 36 : 0) + (isLinkable(n.data.nodeType) ? 23 : 0) + moreForName(n.data.label) } });
  return arrange(guessed, edges, true, outside).map((n, i) => ({ ...n, measured: nodes[i].measured }));
}

// arrangedWith lays out a drawing that got something new, when it was as Arrange leaves it before that: its rows and
// columns stay in line. When somebody moved a part by hand, it is null and everything stays where it was put.
export function arrangedWith(next: { nodes: ServiceNode[]; edges: ServiceEdge[] }, before: { nodes: ServiceNode[]; edges: ServiceEdge[] }, outside: Outside): ServiceNode[] | null {
  const drawn = visibleServiceNodes(before.nodes, true), laid = new Map(arrangeUnseen(before.nodes, before.edges, outside).map((n) => [n.id, rectOf(n)]));
  const near = (a: number, b: number) => Math.abs(a - b) < 1;
  const there = (n: ServiceNode) => { const is = rectOf(n), to = laid.get(n.id)!; return near(is.x, to.x) && near(is.y, to.y) && (containerRank(n.data.serviceID) === 0 || near(is.w, to.w) && near(is.h, to.h)); };
  return drawn.some((n) => containerRank(n.data.serviceID) > 0) && drawn.every(there) ? arrangeUnseen(next.nodes, next.edges, outside) : null;
}

// Which boxes a part is in, by the design. A place in the view with the network is only good for as long as this is the same.
const homeOf = (n: ServiceNode, design: { nodes: ServiceNode[]; edges: ServiceEdge[] }) => { const { subnets, vpc } = placeOf(n.id, design); return [vpc, ...subnets].join(" "); };

// openView lays out a design that is opened. Without a choice of the person, its network is shown when the whole drawing
// can be read with it. A template can say itself where everything stands with the network. Then it is drawn like that.
export function openView(opened: ServiceNode[], edges: ServiceEdge[], choice: boolean | null, outside: Outside): { nodes: ServiceNode[]; network: boolean } {
  const drawn = visibleServiceNodes(opened, true, edges), placed = drawn.length > 0 && drawn.every((n) => n.data.networkPosition);
  const nodes = placed ? opened.map((n) => n.data.networkPosition ? { ...n, data: { ...n.data, networkPosition: { ...n.data.networkPosition, place: homeOf(n, { nodes: opened, edges }) } } } : n) : opened;
  const withNetwork = placed ? nodes.map((n) => { const at = n.data.networkPosition; return at ? { ...n, position: { x: at.x, y: at.y } } : n; }) : arrangeUnseen(nodes, edges, outside);
  const network = choice ?? readable(visibleServiceNodes(withNetwork, true));
  const plain = arrangeServices(nodes, edges).map((n) => n.data.servicePosition ?? n.position);
  return { network, nodes: network ? withNetwork.map((n, i) => ({ ...n, data: { ...n.data, servicePosition: plain[i] } })) : nodes.map((n, i) => ({ ...n, position: plain[i] })) };
}

// straightened puts right the cards that stand outside the subnets they are in, on a drawing with its network that comes
// back as it was stored. A version from before could not lay a card across subnets that stand a little apart. Everything
// else stays where it is, and when there is nothing to put right these are the same nodes.
export function straightened(nodes: ServiceNode[], edges: ServiceEdge[], outside: Outside): ServiceNode[] {
  const design = { nodes, edges }, drawn = visibleServiceNodes(nodes, true, edges);
  // Nothing was measured in this view yet, and working out how high the cards will be takes a while in a large design. So
  // that is done only when one of them could stand outside, low or high.
  if ([LOW, HIGH].every((h) => missing(design, drawn, outside, () => h).length === 0)) return nodes;
  const seen = nodes.map((n) => containerRank(n.data.serviceID) > 0 || isConfigurationNode(n) ? n : { ...n, measured: { width: CARD_WIDTH, height: heightsOf({ ...n, measured: undefined }, design)[0] } });
  const laid = putRight({ nodes: seen, edges }, visibleServiceNodes(seen, true, edges), outside);
  return laid.size > 0 ? withLaid(nodes, laid) : nodes;
}

// switchView goes from one view to the other. A view that was seen before comes back as it was. What is new in the design
// since then, or has another place in it, is put where it belongs. Without the network for the first time, the services
// stay where they are.
export function switchView(nodes: ServiceNode[], edges: ServiceEdge[], network: boolean, outside: Outside): ServiceNode[] {
  const placeNow = (n: ServiceNode) => homeOf(n, { nodes, edges });
  const kept = nodes.map((n) => ({ ...n, data: { ...n.data, ...(network ? { servicePosition: n.position } : { networkPosition: { ...n.position, place: placeNow(n) } }) } }));
  const drawn = visibleServiceNodes(kept, network, edges), seen = (n: ServiceNode) => network ? n.data.networkPosition : n.data.servicePosition;
  if (!drawn.some(seen)) return network && drawn.some((n) => containerRank(n.data.serviceID) > 0) ? arrangeUnseen(kept, edges, outside) : kept;
  const rightmost = Math.max(...drawn.flatMap((n) => { const at = seen(n); return at ? [at.x + rectOf(n).w] : []; }));
  let fresh = 0;
  const back = kept.map((n) => { const at = seen(n) ?? (drawn.includes(n) ? { x: rightmost + 84, y: fresh++ * ROW } : n.position); return { ...n, position: { x: at.x, y: at.y } }; });
  if (!network) return back;
  const shown = visibleServiceNodes(back, true), elsewhere = shown.filter((n) => n.data.networkPosition?.place !== placeNow(n));
  return straightened(withLaid(back, roomFor(elsewhere.map((n) => n.id), { nodes: back, edges }, shown, { drop: false, outside })), edges, outside);
}

const KEY = "preflight-network";

// The choice of the person in this browser, or null when there is none.
export function savedNetworkChoice(): boolean | null {
  try { const choice = localStorage.getItem(KEY); return choice === null ? null : choice === "shown"; } catch { return null; }
}
export function saveNetworkChoice(shown: boolean) {
  try { localStorage.setItem(KEY, shown ? "shown" : "hidden"); } catch { /* the choice lasts as long as the page */ }
}
