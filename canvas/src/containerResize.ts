import { applyNodeChanges, type Node, type NodeChange } from "@xyflow/react";
import type { CanvasNodeData } from "./types";
import { containerRank, rectOf, type Rect } from "./containment";

type Part = Node<CanvasNodeData>;

// React Flow resizers update width/height attributes. Keep the explicit container
// style in sync too: containment geometry uses that style while measurement catches
// up. A measured-size notification alone must never turn a service into a fixed box.
// limit says how small a box can get, so that it stops at what is in it.
export function applyCanvasNodeChanges(changes: NodeChange<Part>[], nodes: Part[], limit: (box: Part, wanted: Rect) => Rect = (_, wanted) => wanted): Part[] {
  const resized = new Set(changes.flatMap((c) => c.type === "dimensions" && c.setAttributes ? [c.id] : []));
  const before = new Map(nodes.map((n) => [n.id, n]));
  return applyNodeChanges(changes, nodes).map((n) => {
    if (!resized.has(n.id) || containerRank(n.data.serviceID) === 0) return n;
    const old = rectOf(before.get(n.id)!);
    const { x, y, w, h } = limit(before.get(n.id)!, { ...n.position, w: n.width ?? old.w, h: n.height ?? old.h });
    return { ...n, position: { x, y }, width: w, height: h, style: { ...n.style, width: w, height: h } };
  });
}
