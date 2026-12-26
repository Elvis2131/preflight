import type { Edge, Node } from "@xyflow/react";
import type { CanvasEdgeData, CanvasNodeData, CanvasNode } from "./types";
import type { PartPlace, ProjectContent } from "./projects";
import type { Workload } from "./workloadTypes";
import { openView, savedNetworkChoice, straightened } from "./arrange";
import { containerRank, rectOf } from "./containment";
import type { Outside } from "./serviceConfiguration";
import { serialize } from "./serialize";
import { templateToCanvasState } from "./templateLoader";
import { buildWorkload, drawnServices, emptyWorkloadFormValue, namesOf, onDrawing, workloadToFormValue, type WorkloadFormValue } from "./workloadModel";

// projectContent.ts: a project as it is stored, and as it is on the screen. What one holds the other holds too, down to
// the fields this version does not know, so that opening and saving a project never takes anything out of it.

export interface OpenDesign {
  nodes: Node<CanvasNodeData>[];
  edges: Edge<CanvasEdgeData>[];
  form: WorkloadFormValue; // as typed
  network: boolean;
  stored?: Node<CanvasNodeData>[]; // the parts as they are stored, when a card was put right on opening
  kept?: { content: Record<string, unknown>; canvas: Record<string, unknown> }; // fields of a newer version
}

const near = (n: number) => Math.round(n * 100) / 100;

function placeOf(n: Node<CanvasNodeData>): PartPlace {
  const { servicePosition: plain, networkPosition: net, placedOnCanvas } = n.data, box = containerRank(n.data.serviceID) > 0 ? rectOf(n) : null;
  return {
    x: near(n.position.x), y: near(n.position.y),
    ...(box ? { width: near(box.w), height: near(box.h) } : {}),
    ...(placedOnCanvas ? { placed: true } : {}),
    ...(plain ? { service_x: near(plain.x), service_y: near(plain.y) } : {}),
    ...(net ? { network_x: near(net.x), network_y: near(net.y), network_place: net.place } : {}),
  };
}

// workloadOf is the workload the form says, for the parts that are drawn.
export const workloadOf = (nodes: Node<CanvasNodeData>[], form: WorkloadFormValue): Workload => buildWorkload(onDrawing(form, namesOf(drawnServices(nodes))));

// typedOnly is the form without what it was loaded from.
function typedOnly({ loaded: _loaded, ...form }: WorkloadFormValue): Omit<WorkloadFormValue, "loaded"> {
  return { ...form, requirementRows: form.requirementRows.map(({ loaded: _r, ...r }) => r), journeyRows: form.journeyRows.map(({ loaded: _j, missingStep: _m, ...j }) => j) };
}

const sorted = (v: unknown): unknown => Array.isArray(v) ? v.map(sorted)
  : v && typeof v === "object" ? Object.fromEntries(Object.entries(v).filter(([, x]) => x !== undefined).sort(([a], [b]) => a < b ? -1 : 1).map(([k, x]) => [k, sorted(x)])) : v;
const same = (a: unknown, b: unknown) => JSON.stringify(sorted(a)) === JSON.stringify(sorted(b));

// contentOf is what is stored of a design. A workload leaves out what is not finished, such as a path without a port, so
// what is typed goes along when it says more.
export function contentOf({ nodes, edges, form, network, kept }: OpenDesign): ProjectContent {
  const workload = workloadOf(nodes, form), typed = typedOnly(form);
  return {
    ...kept?.content,
    workload,
    canvas: { ...kept?.canvas, ...serialize(nodes, edges) },
    layout: Object.fromEntries(nodes.map((n) => [n.id, placeOf(n)])),
    view: { network },
    ...(same(typed, typedOnly(workloadToFormValue(workload))) ? {} : { draft: { workload: typed } }),
  };
}

// storedOf is what the server has of a design that was just opened.
export const storedOf = (design: OpenDesign): ProjectContent => contentOf({ ...design, nodes: design.stored ?? design.nodes });

// formOf is what was typed, if it says what the workload says. Otherwise somebody changed the workload since.
function formOf(content: ProjectContent, nodes: Node<CanvasNodeData>[]): WorkloadFormValue {
  const { workload } = content, stated = workloadToFormValue(workload);
  try {
    const typed = content.draft?.workload as Partial<WorkloadFormValue> | undefined;
    if (!typed) return stated;
    const form: WorkloadFormValue = { ...emptyWorkloadFormValue(), ...typed, loaded: workload };
    form.requirementRows = form.requirementRows.map((r) => { const loaded = workload.requirements?.find((l) => l.id === r.id); return loaded ? { ...r, loaded } : r; });
    form.journeyRows = form.journeyRows.map((r) => { const loaded = workload.journeys?.find((l) => l.id === r.id); return loaded ? { ...r, loaded } : r; });
    return same(workloadOf(nodes, form), workload) ? form : stated;
  } catch { return stated; }
}

const CONTENT_FIELDS = new Set(["workload", "canvas", "layout", "view", "draft"]);

// openContent puts a stored design on the screen: every part where it stood, in the view it was left in, but for a card
// that stands outside the subnets it is in, which is put right. One that never had places is laid out, and so is a template, whose layout only says where its services stand without the network.
export function openContent(content: ProjectContent, outside: Outside, template = false): OpenDesign {
  const layout = content.layout ?? {}, { nodes: drawn, edges } = templateToCanvasState({ canvas: content.canvas, layout });
  const kept = {
    content: Object.fromEntries(Object.entries(content).filter(([key]) => !CONTENT_FIELDS.has(key))),
    canvas: Object.fromEntries(Object.entries(content.canvas).filter(([key]) => key !== "nodes" && key !== "edges")),
  };
  const form = formOf(content, drawn), stood = drawn.filter((n) => layout[n.id]);
  if (drawn.length > 0 && (template || stood.length === 0)) return { ...openView(drawn, edges, content.view?.network ?? savedNetworkChoice(), outside), edges, form, kept };
  const right = Math.max(0, ...stood.map((n) => n.position.x + rectOf(n).w)) + 84, top = Math.min(0, ...stood.map((n) => n.position.y));
  let fresh = 0;
  const nodes = drawn.map((n) => layout[n.id] ? n : { ...n, position: { x: right, y: top + 190 * fresh++ } });
  // Without the network on the drawing, its places wait until it is shown (switchView).
  const network = content.view?.network ?? savedNetworkChoice() ?? true, neat = network ? straightened(nodes, edges, outside) : nodes;
  return { nodes: neat, ...(neat === nodes ? {} : { stored: nodes }), edges, form, kept, network };
}

// withParts gives parts of a drawing what a changed document says about them. They stay where they are.
export function withParts(nodes: Node<CanvasNodeData>[], changed: CanvasNode[]): Node<CanvasNodeData>[] {
  const now = new Map(templateToCanvasState({ canvas: { nodes: changed, edges: [] }, layout: {} }).nodes.map((n) => [n.id, n.data]));
  return nodes.map((n) => {
    const data = now.get(n.id), { placedOnCanvas, servicePosition, networkPosition } = n.data;
    return data ? { ...n, data: { ...data, ...(placedOnCanvas ? { placedOnCanvas } : {}), ...(servicePosition ? { servicePosition } : {}), ...(networkPosition ? { networkPosition } : {}) } } : n;
  });
}

// replacedIn is a document with the changed parts in it.
export function replacedIn(doc: ProjectContent["canvas"], changed: CanvasNode[]): ProjectContent["canvas"] {
  const now = new Map(changed.map((n) => [n.id, n]));
  return { ...doc, nodes: doc.nodes.map((n) => now.get(n.id) ?? n) };
}
