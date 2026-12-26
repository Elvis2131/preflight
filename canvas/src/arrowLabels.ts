import { Position, getSmoothStepPath, type Edge, type Node } from "@xyflow/react";

// Where the label of each arrow goes. The middle of a long arrow can lie behind a service, or on top of another
// arrow, and a warning there reads as a warning about the wrong connection.

interface Point { x: number; y: number }
interface Box extends Point { width: number; height: number }

export interface LabelledArrow {
  id: string;
  marked: boolean; // the server's answer is shown under the label
  answer?: boolean; // the answer of a test is shown instead of the label, in up to two lines
  source: Point;
  target: Point;
}

export const ARROW_RADIUS = 16;

// The label with the mark under it, a little generously.
const boxAt = ({ x, y }: Point, { marked, answer }: LabelledArrow): Box => answer ? { x: x - 80, y: y - 21, width: 160, height: 42 }
  : { x: x - (marked ? 68 : 58), y: y - 13, width: marked ? 136 : 116, height: marked ? 49 : 26 };
const covered = (a: Box, b: Box) => Math.max(0, Math.min(a.x + a.width, b.x + b.width) - Math.max(a.x, b.x)) * Math.max(0, Math.min(a.y + a.height, b.y + b.height) - Math.max(a.y, b.y));

// Points along the line React Flow draws, about 15 apart, the nearest to the middle first.
function spotsAlong(path: string, middle: Point): Point[] {
  const corners = [...path.matchAll(/[MLQ][^MLQ]*/g)].map(([part]) => part.match(/-?\d+(?:\.\d+)?(?:e-?\d+)?/g)!.slice(-2).map(Number));
  const spots = corners.slice(1).flatMap(([x, y], i) => {
    const [fromX, fromY] = corners[i], steps = Math.max(1, Math.round(Math.hypot(x - fromX, y - fromY) / 15));
    return Array.from({ length: steps }, (_, n) => ({ x: fromX + (x - fromX) * (n + 1) / steps, y: fromY + (y - fromY) * (n + 1) / steps }));
  });
  const far = (p: Point) => Math.hypot(p.x - middle.x, p.y - middle.y);
  return [middle, ...spots.sort((a, b) => far(a) - far(b) || a.x - b.x || a.y - b.y)];
}

// placeLabels gives every label the spot on its own arrow where it covers the least, the nearest to the middle when
// there are several. The shortest arrows choose first, because they have the least room.
export function placeLabels(arrows: LabelledArrow[], services: Box[]): Map<string, Point> {
  const length = ({ source, target }: LabelledArrow) => Math.abs(source.x - target.x) + Math.abs(source.y - target.y);
  const taken = [...services];
  const placed = new Map<string, Point>();
  for (const arrow of [...arrows].sort((a, b) => length(a) - length(b) || (a.id < b.id ? -1 : 1))) {
    const [path, x, y] = getSmoothStepPath({ sourceX: arrow.source.x, sourceY: arrow.source.y, sourcePosition: Position.Bottom,
      targetX: arrow.target.x, targetY: arrow.target.y, targetPosition: Position.Top, borderRadius: ARROW_RADIUS });
    let at = { x, y }, least = Infinity;
    for (const spot of spotsAlong(path, at)) {
      const covers = taken.reduce((sum, box) => sum + covered(box, boxAt(spot, arrow)), 0);
      if (covers < least - 1) [at, least] = [spot, covers];
      if (least < 1) break;
    }
    placed.set(arrow.id, at);
    taken.push(boxAt(at, arrow));
  }
  return placed;
}

// labelsOf places the labels of the arrows on the canvas. An arrow from another port than the usual two, or to a
// service that has not been measured yet, keeps its label in the middle.
export function labelsOf(edges: Edge[], nodes: Node[], marked: (edgeID: string) => boolean, answer = false): Map<string, Point> {
  const boxes = new Map(nodes.filter((n) => n.measured?.width && n.measured.height)
    .map((n) => [n.id, { ...n.position, width: n.measured!.width!, height: n.measured!.height! }]));
  // The areas drawn behind the services (a network, a subnet) are not in the way.
  const services = nodes.filter((n) => (n.zIndex ?? 0) >= 0).flatMap((n) => boxes.get(n.id) ?? []);
  return placeLabels(edges.flatMap((edge) => {
    const from = boxes.get(edge.source), to = boxes.get(edge.target);
    if (!from || !to || edge.sourceHandle || edge.targetHandle) return [];
    return [{ id: edge.id, marked: marked(edge.id), answer, source: { x: from.x + from.width / 2, y: from.y + from.height }, target: { x: to.x + to.width / 2, y: to.y } }];
  }), services);
}
