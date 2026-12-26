import { containerRank, innermostContainer } from "./containment";
import type { ServiceEdge, ServiceNode } from "./serviceConfiguration";

type Size = { w: number; h: number };
type Place = { x: number; y: number };

export const CARD = { w: 230, h: 130 };
const GAP = 40;
const TITLE = 70; // the name and address range at the top of a box
export const ROOM_FOR_ARROWS = 120; // between the services and the network parts, for the arrows and their words

function sizeOf(n: ServiceNode): Size {
  const style = (n.style ?? {}) as { width?: number; height?: number };
  return { w: Math.max(CARD.w, n.measured?.width ?? 0, style.width ?? 0), h: Math.max(CARD.h, n.measured?.height ?? 0, style.height ?? 0) };
}

const isBox = (n: ServiceNode) => containerRank(n.data.serviceID) > 0;
const byID = (a: ServiceNode, b: ServiceNode) => a.id.localeCompare(b.id);

// A grid of things of different sizes: where each one goes, and how much room they take together.
function grid(items: ServiceNode[], sizes: Map<string, Size>, columns: number): { at: Map<string, Place>; size: Size } {
  const at = new Map<string, Place>();
  let y = 0, w = 0;
  for (let i = 0; i < items.length; i += columns) {
    let x = 0, h = 0;
    for (const n of items.slice(i, i + columns)) {
      const s = sizes.get(n.id)!;
      at.set(n.id, { x, y });
      x += s.w + GAP;
      h = Math.max(h, s.h);
    }
    w = Math.max(w, x - GAP);
    y += h + GAP;
  }
  return { at, size: { w, h: Math.max(0, y - GAP) } };
}

// boxOf says in which drawn box a part belongs: the only one it is placed inside. A part of two subnets is in neither.
export function boxOf(node: ServiceNode, nodes: ServiceNode[], edges: ServiceEdge[]): string | null {
  const parents = new Set(edges.filter((e) => e.source === node.id && e.data?.edgeType === "contained_in").map((e) => e.target));
  if (parents.size !== 1) return null;
  const box = nodes.find((n) => parents.has(n.id));
  if (!box || !isBox(box) || !box.data.placedOnCanvas) return null;
  if (isBox(node)) return containerRank(node.data.serviceID) > containerRank(box.data.serviceID) ? box.id : null;
  // What the drawing itself would say when the part sits in the middle of that box.
  const s = sizeOf(node), b = sizeOf(box);
  return innermostContainer({ ...node, position: { x: box.position.x + (b.w - s.w) / 2, y: box.position.y + (b.h - s.h) / 2 } }, [box]) === box.id ? box.id : null;
}

// showsPlacement is true when the drawing itself shows what a "Placed inside" arrow would say: the part is drawn in that box.
export function showsPlacement(edge: ServiceEdge, drawn: ServiceNode[]): boolean {
  if (edge.data?.edgeType !== "contained_in") return false;
  const part = drawn.find((n) => n.id === edge.source);
  return !!part && innermostContainer(part, drawn) === edge.target;
}

// Network parts drawn by hand go beside the services, never over them. What is placed inside one box is drawn inside
// it, and nothing else is: the drawing must not say that a service is in a subnet when the design does not.
export function arrangeDrawnBoxes(nodes: ServiceNode[], edges: ServiceEdge[], beside: ServiceNode[], from: Place): Map<string, Place & Partial<Size>> {
  const out = new Map<string, Place & Partial<Size>>();
  const inside = new Map<string, ServiceNode[]>();
  for (const n of [...nodes].sort(byID)) {
    const box = boxOf(n, nodes, edges);
    if (box) inside.set(box, [...(inside.get(box) ?? []), n]);
  }
  const boxed = new Set([...inside.values()].flat().map((n) => n.id));
  const sizes = new Map(nodes.map((n) => [n.id, sizeOf(n)]));
  const contents = new Map<string, Map<string, Place>>();
  // Subnets first, because the size of a VPC follows from what is in it.
  for (const box of nodes.filter((n) => isBox(n) && n.data.placedOnCanvas).sort((a, b) => containerRank(b.data.serviceID) - containerRank(a.data.serviceID) || byID(a, b))) {
    const parts = (inside.get(box.id) ?? []).sort((a, b) => Number(isBox(b)) - Number(isBox(a)) || byID(a, b));
    if (parts.length === 0) continue;
    const { at, size } = grid(parts, sizes, 2);
    contents.set(box.id, at);
    const own = sizes.get(box.id)!;
    sizes.set(box.id, { w: Math.max(own.w, size.w + 2 * GAP), h: Math.max(own.h, size.h + TITLE + GAP) });
  }
  const place = (n: ServiceNode, x: number, y: number) => {
    out.set(n.id, { x, y, ...(isBox(n) ? sizes.get(n.id)! : {}) });
    for (const [id, p] of contents.get(n.id) ?? []) place(nodes.find((m) => m.id === id)!, x + GAP + p.x, y + TITLE + p.y);
  };
  const outer = beside.filter((n) => !boxed.has(n.id)).sort(byID);
  let y = from.y;
  for (const box of outer.filter(isBox)) {
    place(box, from.x, y);
    y += sizes.get(box.id)!.h + GAP;
  }
  const rest = grid(outer.filter((n) => !isBox(n)), sizes, 3);
  for (const [id, p] of rest.at) place(nodes.find((n) => n.id === id)!, from.x + p.x, y + p.y);
  return out;
}
