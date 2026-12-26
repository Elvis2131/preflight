import type { CanvasDocument } from "./types";
import type { PartPlace, ProjectContent } from "./projects";
import type { Workload } from "./workloadTypes";
import { EDGE_TYPE_LABELS, NODE_TYPE_LABELS } from "./goldenVocabulary";

// A design kept as JSON: the drawing, the workload, or both in one file. This reads the text back and says in plain
// words what it cannot read. Whether the design is a valid one is the server's answer, asked before it is opened.

export interface SavedDesign { canvas?: CanvasDocument; workload?: Workload; layout?: Record<string, PartPlace>; view?: { network: boolean } }

// A file holds what a project holds, but for what is typed and not finished.
export function savedDesignText({ canvas, workload, draft: _draft, ...rest }: ProjectContent): string {
  return JSON.stringify({ canvas, workload, ...rest }, null, 2);
}

type Fields = Record<string, unknown>;
const isFields = (v: unknown): v is Fields => typeof v === "object" && v !== null && !Array.isArray(v);
const isText = (v: unknown): v is string => typeof v === "string";
const areTexts = (v: unknown) => v === undefined || Array.isArray(v) && v.every(isText);
const areTextFields = (v: unknown) => v === undefined || isFields(v) && Object.values(v).every(isText);
const areRecords = (v: unknown) => v === undefined || Array.isArray(v) && v.every(isFields);

// readSavedDesign throws an Error whose message is written for a person.
export function readSavedDesign(text: string): SavedDesign {
  if (text.trim() === "") throw new Error("There is nothing to open yet. Paste a design or choose a file.");
  let read: unknown;
  try { read = JSON.parse(text); } catch { throw new Error("This is not complete JSON. Copy the whole text and try again."); }
  if (!isFields(read)) throw new Error(NOT_A_DESIGN);
  if ("nodes" in read) return { canvas: drawingOf(read) };
  if ("canvas" in read) return { ...read, canvas: drawingOf(read.canvas), workload: read.workload == null ? undefined : workloadOf(read.workload), ...viewOf(read) };
  if (["regions", "requirements", "journeys", "criticality"].some((key) => key in read)) return { workload: workloadOf(read) };
  throw new Error(NOT_A_DESIGN);
}

// Where the parts stand is a help and never a reason to refuse a file.
function viewOf(read: Fields): Pick<SavedDesign, "layout" | "view"> {
  const layout = isFields(read.layout) ? Object.fromEntries(Object.entries(read.layout).filter(([, at]) => isFields(at) && Number.isFinite(at.x) && Number.isFinite(at.y))) : undefined;
  const view = isFields(read.view) && typeof read.view.network === "boolean" ? { network: read.view.network } : undefined;
  return { layout: layout as SavedDesign["layout"], view };
}

const NOT_A_DESIGN = "This is JSON, but not a Preflight design or workload.";

function drawingOf(v: unknown): CanvasDocument {
  if (!isFields(v) || !Array.isArray(v.nodes) || !v.nodes.every(isFields)) throw new Error("The services in this design can't be read.");
  // An old file can have null where there are no arrows.
  const edges = v.edges ?? [];
  if (!Array.isArray(edges) || !edges.every(isFields)) throw new Error("The connections in this design can't be read.");
  const ids = new Set<string>();
  for (const n of v.nodes) {
    if (!isText(n.id) || n.id === "") throw new Error("A service in this design has no id.");
    const name = isText(n.label) && n.label ? n.label : n.id;
    if (ids.has(n.id)) throw new Error(`Two services in this design have the id "${n.id}".`);
    ids.add(n.id);
    if (!isText(n.type) || !Object.hasOwn(NODE_TYPE_LABELS, n.type)) throw new Error(`"${name}" is of a type Preflight does not know.`);
    if (![n.label, n.service_id, n.availability_zone, n.cidr_block].every((t) => t === undefined || isText(t)) || ![n.capability ?? undefined, n.sizing, n.service_settings].every(areTextFields)
      || ![n.security_group_rules, n.routes, n.nacl_rules].every(areRecords)) throw new Error(`The settings of "${name}" can't be read.`);
  }
  for (const e of edges) {
    if (![e.id, e.from, e.to].every(isText) || !isText(e.type) || !Object.hasOwn(EDGE_TYPE_LABELS, e.type)) throw new Error("A connection in this design can't be read.");
  }
  return { nodes: v.nodes, edges } as unknown as CanvasDocument;
}

function workloadOf(v: unknown): Workload {
  const wrong = new Error("The workload can't be read.");
  if (!isFields(v)) throw wrong;
  const paths = v.journeys ?? [];
  if (![v.regions, v.compliance_profiles].every((t) => areTexts(t ?? undefined)) || !areRecords(v.requirements ?? undefined) || !areRecords(paths)) throw wrong;
  if ((paths as Fields[]).some((j) => !isText(j.id) || !Array.isArray(j.path) || !j.path.every(isText))) throw new Error("A traffic path in the workload can't be read.");
  return { ...v, name: isText(v.name) ? v.name : "" } as unknown as Workload;
}
