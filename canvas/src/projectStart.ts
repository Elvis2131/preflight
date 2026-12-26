import { getTemplate, starterNetwork } from "./api";
import { contentOf, openContent, replacedIn } from "./projectContent";
import { moveRegion, type ProjectContent } from "./projects";
import { detailsOf, type ProjectForm } from "./projectForm";
import type { SavedDesign } from "./savedDesign";
import type { Outside } from "./serviceConfiguration";
import type { CanvasDocument } from "./types";
import { buildWorkload, emptyWorkloadFormValue, workloadToFormValue } from "./workloadModel";

// What a new project begins with. The network is the server's, a template is the server's, and a file is the person's.
export type Start =
  | { kind: "network"; zones: 2 | 3; databases: boolean }
  | { kind: "blank" }
  | { kind: "template"; id: string }
  | { kind: "file"; saved: SavedDesign };

// movedTo is a drawing taken along to another region, as the server says it.
export async function movedTo(doc: CanvasDocument, from: string | undefined, to: string): Promise<CanvasDocument> {
  if (!from || !to || from === to || doc.nodes.length === 0) return doc;
  return replacedIn(doc, (await moveRegion(doc, from, to)).change.replace_nodes);
}

const NOTHING: CanvasDocument = { nodes: [], edges: [] };

async function drawingFor(form: ProjectForm, start: Start): Promise<SavedDesign> {
  const { region, cidr } = form.regions[0];
  switch (start.kind) {
    case "blank": return {};
    case "network": return { ...await starterNetwork({ region: region.trim(), range: cidr.trim(), zones: start.zones, database_subnets: start.databases }), view: { network: true } };
    case "template": return getTemplate(start.id);
    case "file": return start.saved;
  }
}

// contentFor is the project a person asked for, ready to be made.
export async function contentFor(form: ProjectForm, start: Start, outside: Outside): Promise<ProjectContent> {
  const from = await drawingFor(form, start), before = from.workload ? workloadToFormValue(from.workload) : emptyWorkloadFormValue();
  const details = detailsOf(form, before.networkRanges), workload = buildWorkload({ ...before, ...details, criticality: details.criticality || before.criticality });
  const canvas = await movedTo(from.canvas ?? NOTHING, from.workload?.regions?.[0], workload.regions[0]);
  return contentOf(openContent({ ...from, canvas, workload }, outside, start.kind === "template"));
}

// whyNot is a refusal in words for the page.
export function whyNot(e: unknown): string {
  const text = (e instanceof Error ? e.message : String(e)).replace(/^server: /, "").replace(/^./, (c) => c.toUpperCase());
  return /[.!?]$/.test(text) ? text : `${text}.`;
}
