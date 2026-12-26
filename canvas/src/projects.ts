import { APIError, ASSESSD_BASE_URL, NO_ANSWER, type CanvasChange } from "./api";
import type { NodeType } from "./goldenVocabulary";
import type { CanvasDocument } from "./types";
import type { Workload } from "./workloadTypes";

// Projects on the server (server/projects.go). A project has the id of its session, so its tests, reports, scenarios
// and accepted warnings belong to it.

// Where a part stands on the drawing, for the view it was saved in, and where it stood in the other one.
export interface PartPlace {
  x: number;
  y: number;
  width?: number;
  height?: number;
  placed?: boolean; // put on the drawing by hand
  service_x?: number;
  service_y?: number;
  network_x?: number;
  network_y?: number;
  network_place?: string;
}

// ProjectContent is everything a project holds. The server keeps the text as it was sent, so a field of a newer version
// is still there afterwards (projectContent.ts keeps it here).
export interface ProjectContent {
  workload: Workload;
  canvas: CanvasDocument;
  layout?: Record<string, PartPlace>;
  view?: { network: boolean };
  draft?: { workload?: unknown }; // typed and not finished
}

export interface Project {
  id: string;
  revision: number;
  created_at: string;
  changed_at: string;
  latest_version: number; // 0: nothing was tested
  content: ProjectContent;
  left_out?: Array<{ node_id: string; name: string; why: string }>;
}

export interface ProjectPart { type: NodeType; service_id?: string; x: number; y: number; width?: number; height?: number; placed?: boolean }

export interface ProjectSummary { id: string; name: string; regions: string[]; changed_at: string; parts: ProjectPart[]; network: boolean }

export interface FieldProblem { field: string; message: string }

export interface ProjectCheck { fields: FieldProblem[]; network_ranges: Array<{ region: string; cidr: string; says: string }> }

// Somebody else saved a newer revision. now is the project as it is.
export class ProjectChanged extends Error {
  now: Project;
  constructor(now: Project) {
    super("This project was changed somewhere else.");
    this.now = now;
  }
}

export class NoSuchProject extends Error {
  constructor() { super("This project is not there. It may have been deleted."); }
}

// What was filled in cannot be used. Each problem belongs to a field.
export class InvalidProject extends Error {
  status = 422;
  fields: FieldProblem[];
  constructor(message: string, fields: FieldProblem[]) {
    super(message);
    this.fields = fields;
  }
}

async function ask<T>(method: string, path: string, body?: unknown, keepalive = false): Promise<T> {
  const answer = await fetch(`${ASSESSD_BASE_URL}${path}`, { method, keepalive, ...(body === undefined ? {} : { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }) })
    .catch((cause) => { throw new Error(NO_ANSWER, { cause }); });
  if (answer.status === 204) return undefined as T;
  const text = await answer.text();
  let read: { error_code?: string; message?: string; project?: Project; fields?: FieldProblem[] };
  try { read = JSON.parse(text); } catch {
    throw answer.status === 404 ? new Error("This server does not keep projects. Start the current version of it.") : new Error(NO_ANSWER, { cause: new Error(text) });
  }
  if (answer.ok) return read as T;
  if (read.error_code === "project_changed" && read.project) throw new ProjectChanged(read.project);
  if (read.error_code === "project_not_found") throw new NoSuchProject();
  if (read.error_code === "invalid_project") throw new InvalidProject(read.message ?? "", read.fields ?? []);
  throw new APIError(answer.status, read.error_code ?? "", read.message ?? text);
}

const one = (id: string) => `/projects/${encodeURIComponent(id)}`;

export const listProjects = () => ask<ProjectSummary[]>("GET", "/projects");
export const getProject = (id: string) => ask<Project>("GET", one(id));
// With an id of its own, a project that is sent twice because an answer got lost is made once.
export const createProject = (content: ProjectContent, id: string = crypto.randomUUID()) => ask<Project>("POST", "/projects", { id, content });
// leaving: the page is closing, and the browser finishes the request without it. It does that for 64 KB at most.
export const saveProject = (id: string, revision: number, content: ProjectContent, leaving = false) => ask<Project>("PUT", one(id), { revision, content }, leaving);
export const deleteProject = (id: string) => ask<void>("DELETE", one(id));
export const checkProject = (workload: Partial<Workload>) => ask<ProjectCheck>("POST", "/projects/check", { workload });

export interface RegionMove { says: string; stays: string[]; change: CanvasChange }

// What a change of region touches in a drawing. The words and the change are the server's.
export const moveRegion = (canvas: CanvasDocument, from: string, to: string) => ask<RegionMove>("POST", "/canvas/move-region", { canvas, from, to });
