import type { CanvasChange } from "./api";
import type { ServiceEdge, ServiceNode } from "./serviceConfiguration";
import { templateToCanvasState } from "./templateLoader";

interface Drawing { nodes: ServiceNode[]; edges: ServiceEdge[] }

export const changesNothing = (c: CanvasChange) => c.replace_nodes.length + c.add_nodes.length + c.add_edges.length + c.remove_edges.length === 0;

// What a part says in the design. The rest of its data belongs to the page, and a change from the server says nothing
// about it.
const STATED = ["nodeType", "label", "capability", "sizing", "serviceID", "serviceSettings", "securityGroupRules", "availabilityZone", "cidrBlock", "routes", "naclRules", "appLink"];

// applyChange puts a change the server worked out into the drawing, as it is. A changed part keeps its place, its size
// and its arrows. A new one starts at the place that was asked for, or else beside a part it is joined with; the caller
// makes room for it. What is there already is not added again: a change made twice is the same as made once.
export function applyChange({ nodes, edges }: Drawing, change: CanvasChange, at?: { x: number; y: number }): Drawing {
  const read = templateToCanvasState({ canvas: { nodes: [...change.replace_nodes, ...change.add_nodes], edges: change.add_edges }, layout: {} });
  const by = new Map(read.nodes.map((n) => [n.id, n]));
  const there = new Set([...nodes, ...edges].map((x) => x.id));
  const changed = new Set(change.replace_nodes.map((n) => n.id)), gone = new Set(change.remove_edges);
  const kept = nodes.map((n) => !changed.has(n.id) ? n
    : { ...n, data: { ...Object.fromEntries(Object.entries(n.data).filter(([key]) => !STATED.includes(key))), ...by.get(n.id)!.data } });
  const added: ServiceNode[] = change.add_nodes.filter((n) => !there.has(n.id)).map(({ id }) => {
    const joined = change.add_edges.flatMap((e) => e.from === id ? [e.to] : e.to === id ? [e.from] : []);
    const beside = nodes.find((n) => joined.includes(n.id))?.position;
    return { ...by.get(id)!, position: at ?? (beside ? { x: beside.x + 320, y: beside.y } : { x: 0, y: 0 }) };
  });
  return { nodes: [...kept, ...added], edges: [...edges.filter((e) => !gone.has(e.id)), ...read.edges.filter((e) => !there.has(e.id) || gone.has(e.id))] };
}
