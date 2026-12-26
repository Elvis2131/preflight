import { getSmoothStepPath, type Edge, type EdgeProps, type Node } from "@xyflow/react";
import type { CanvasEdgeData, CanvasNodeData } from "./types";
import type { ConnectionWords } from "./connectionWords";
import { boxTitle } from "./boxTitle";
import { placeLabels, type LabelledArrow } from "./arrowLabels";
import { ARROW_RADIUS, arrowPath, middleOf, routeAll, type Arrow, type Box, type Part, type Point, type Side } from "./arrowRoutes";

// Gives every arrow on the canvas its line and the place of its words, from where the services lie now. Nothing of it
// is stored or sent.

// takes: the room of the line and of the words that always show.
export interface DrawnRoute { path: string; middle: Point; wordsAt: Point; takes?: Box }

// The size of words on the canvas: a little generous, because it is not measured.
const wordsWide = (text: string, letter = 6.3) => text.length * letter;

// A drawn part as the arrows see it. The name of a box, its kind and address range, and its badge on the right are
// places no arrow runs through.
export function partOf(n: Node<CanvasNodeData>): Part | undefined {
  const style = (n.style ?? {}) as { width?: number; height?: number };
  const width = n.measured?.width ?? style.width, height = n.measured?.height ?? style.height;
  if (!width || !height) return undefined;
  const box = { id: n.id, ...n.position, width, height };
  if ((n.zIndex ?? 0) >= 0) return box;
  return { ...box, area: true, titles: boxTitle(n.data, width).places.map((p) => ({ ...p, x: p.x + box.x, y: p.y + box.y })) };
}

// What an arrow shows: its answer after a test, else its words when they are worth showing and the server's mark.
function wordsOf(edge: Edge<CanvasEdgeData>): Omit<LabelledArrow, "id" | "points"> {
  const { tested, mark, says, traffic } = (edge.data ?? {}) as CanvasEdgeData & { tested?: { words: ConnectionWords } };
  if (tested) {
    const lines = answerLines(tested.words.text);
    return { width: Math.max(...lines.map((l) => wordsWide(l))) + 38, height: lines.length > 1 ? 36 : 23 };
  }
  const beside = !!traffic?.active;
  const label = says ? wordsWide(says) + 20 : 0, badge = !mark ? 0 : mark.text.length < 3 ? 20 : wordsWide(mark.text, 6.6) + 32;
  if (!says && !mark) return { width: wordsWide(String(edge.label ?? "")) + 20, height: 24, onDemand: true, beside };
  return { width: Math.max(label, badge), height: (label ? 24 : 0) + (badge ? 22 : 0) + (label && badge ? 4 : 0), beside };
}

// "Makes sense. Network not checked" and an accepted warning take two lines.
export const answerLines = (text: string) => text.split(/(?<=\.) | (?=\()/);

type Asked = Arrow & Omit<LabelledArrow, "points">;
interface Known { key: string; routes: Map<string, DrawnRoute>; points: Map<string, Point[]>; parts: Map<string, Part>; work: number }
let last: Known | undefined, moved: { key: string; from: Known; routes: Map<string, DrawnRoute> } | undefined;
const MUCH = 25_000; // more work than this is too much for every step of a drag

function drawn(arrow: Asked, points: Point[], wordsAt: Point): DrawnRoute {
  const xs = points.map((p) => p.x), ys = points.map((p) => p.y);
  if (!arrow.onDemand) {
    xs.push(wordsAt.x - arrow.width / 2, wordsAt.x + arrow.width / 2);
    ys.push(wordsAt.y - arrow.height / 2, wordsAt.y + arrow.height / 2);
  }
  const x = Math.min(...xs), y = Math.min(...ys);
  return { path: arrowPath(points), middle: middleOf(points), wordsAt, takes: { x, y, width: Math.max(...xs) - x, height: Math.max(...ys) - y } };
}

// The page is drawn again for many reasons. The lines are only worked out again when something they depend on moved.
function routesOf(arrows: Asked[], parts: Part[], moving: boolean): Map<string, DrawnRoute> {
  const key = JSON.stringify([arrows, parts]);
  if (last?.key === key) return last.routes;
  if (moving && last && last.work > MUCH) {
    if (moved?.key !== key || moved.from !== last) moved = { key, from: last, routes: whileMoving(arrows, parts, last) };
    return moved.routes;
  }
  const { routes, work } = routeAll(arrows, parts), points = new Map([...routes].map(([id, r]) => [id, r.points]));
  const words = placeLabels(arrows.flatMap((a) => points.has(a.id) ? [{ ...a, points: points.get(a.id)! }] : []), parts.flatMap((p) => p.area ? p.titles ?? [] : [p]), parts.filter((p) => p.area));
  last = { key, points, work, parts: new Map(parts.map((p) => [p.id, p])),
    routes: new Map(arrows.flatMap((a) => points.has(a.id) && words.has(a.id) ? [[a.id, drawn(a, points.get(a.id)!, words.get(a.id)!)] as const] : [])) };
  return last.routes;
}

// In a large design, only the arrows of what is dragged follow it at every step. An arrow between two parts that go
// together goes with them. When the part is let go, all of them are worked out again.
function whileMoving(arrows: Asked[], parts: Part[], from: Known): Map<string, DrawnRoute> {
  const by = new Map(parts.map((p) => { const was = from.parts.get(p.id); return [p.id, was && was.width === p.width && was.height === p.height ? { x: p.x - was.x, y: p.y - was.y } : undefined] as const; }));
  const out = new Map<string, DrawnRoute>(), others: Asked[] = [];
  for (const a of arrows) {
    const [start, end] = [by.get(a.source), by.get(a.target)], route = from.routes.get(a.id);
    if (!route || !start || !end || start.x !== end.x || start.y !== end.y) others.push(a);
    else if (start.x === 0 && start.y === 0) out.set(a.id, route);
    else out.set(a.id, drawn(a, from.points.get(a.id)!.map((p) => ({ x: p.x + start.x, y: p.y + start.y })), { x: route.wordsAt.x + start.x, y: route.wordsAt.y + start.y }));
  }
  const { routes } = routeAll(others, parts, true);
  for (const a of others) if (routes.has(a.id)) out.set(a.id, drawn(a, routes.get(a.id)!.points, middleOf(routes.get(a.id)!.points)));
  return out;
}

// moving is true while something is dragged, resized or moved with the keys.
export function withRoutes(edges: Edge<CanvasEdgeData>[], nodes: Node<CanvasNodeData>[], moving = nodes.some((n) => n.dragging || "resizing" in n && n.resizing === true)): Edge<CanvasEdgeData>[] {
  const routes = routesOf(edges.map((e) => ({ id: e.id, source: e.source, target: e.target, ...wordsOf(e) })), nodes.flatMap((n) => partOf(n) ?? []), moving);
  return edges.map((e) => ({ ...e, data: { ...e.data!, route: routes.get(e.id) } }));
}

// How far the arrows and their words stand outside everything else that is drawn, on each side.
export function sticksOut(edges: Edge<CanvasEdgeData>[], nodes: Node<CanvasNodeData>[]): Record<Side, number> {
  const parts = nodes.flatMap((n) => partOf(n) ?? []), takes = edges.flatMap((e) => (e.data?.route as DrawnRoute | undefined)?.takes ?? []);
  const out = (edge: (b: Box) => number) => parts.length && takes.length ? Math.max(0, Math.ceil(Math.max(...takes.map(edge)) - Math.max(...parts.map(edge)))) : 0;
  return { left: out((b) => -b.x), right: out((b) => b.x + b.width), top: out((b) => -b.y), bottom: out((b) => b.y + b.height) };
}

// The line of an arrow. One whose services have not been measured yet gets the plain line of the library for a moment.
export function routeOr(route: DrawnRoute | undefined, props: EdgeProps): DrawnRoute {
  if (route) return route;
  const [path, x, y] = getSmoothStepPath({ ...props, borderRadius: ARROW_RADIUS });
  return { path, middle: { x, y }, wordsAt: { x, y } };
}
