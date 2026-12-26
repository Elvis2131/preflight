import { BaseEdge, getStraightPath, useInternalNode, type EdgeProps } from "@xyflow/react";

// The line to a security group, a role, a route table or a group of subnets. It is there while one of the two is looked
// at, and it is no arrow: nothing flows along it. It goes from edge to edge by the shortest way and has no words, because
// the card says them.
export function RelationEdge({ id, source, target }: EdgeProps) {
  const from = useInternalNode(source), to = useInternalNode(target);
  if (!from || !to) return null;
  const box = (n: typeof from) => ({ x: n.internals.positionAbsolute.x, y: n.internals.positionAbsolute.y, w: n.measured.width ?? 0, h: n.measured.height ?? 0 });
  const [a, b] = [box(from), box(to)], middle = (r: typeof a) => ({ x: r.x + r.w / 2, y: r.y + r.h / 2 });
  // Where the line between the two middles leaves the rectangle.
  const edge = (r: typeof a, towards: { x: number; y: number }) => {
    const c = middle(r), dx = towards.x - c.x, dy = towards.y - c.y, by = Math.min(dx ? r.w / 2 / Math.abs(dx) : Infinity, dy ? r.h / 2 / Math.abs(dy) : Infinity);
    return Number.isFinite(by) ? { x: c.x + dx * Math.min(1, by), y: c.y + dy * Math.min(1, by) } : c;
  };
  const start = edge(a, middle(b)), end = edge(b, middle(a));
  const [path] = getStraightPath({ sourceX: start.x, sourceY: start.y, targetX: end.x, targetY: end.y });
  return <BaseEdge id={id} path={path} interactionWidth={0} style={{ stroke: "var(--accent)", strokeWidth: 1, strokeDasharray: "2 4", pointerEvents: "none" }} />;
}
