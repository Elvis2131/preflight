// Wording for the export dialog (PC-177). The server decides every status; this only says it.
import type { ExportStep, ExportView } from "./api";
import { labelForService } from "./awsIcons";
import type { CanvasNode } from "./types";

export const STEP_STATUS_COPY: Record<ExportStep["status"], string> = {
  running: "Checking",
  passed: "Passed",
  failed: "Failed",
  not_verified: "Not checked",
};

export function statusLine(v: ExportView): string {
  switch (v.status) {
    case "planned": case "needs_acknowledgement": return "";
    case "checking": return "Checking the code. The first time takes a few minutes.";
    case "failed": return "A check failed, so nothing is exported.";
    case "needs_unverified_acknowledgement": case "ready":
      return notChecked(v).length > 0 || v.unverified.length > 0 ? "Everything that could be checked here passed." : "The code passed its checks.";
  }
}

// The one thing a person can do next.
export function nextStep(v: ExportView): "check" | "wait" | "fix" | "acknowledge_unverified" | "export" {
  return ({ planned: "check", needs_acknowledgement: "check", checking: "wait", failed: "fix", needs_unverified_acknowledgement: "acknowledge_unverified", ready: "export" } as const)[v.status];
}

// Asks how the check is going until it is over, or until the function it returns is called. An answer that does not come is said
// and asked for again: the check goes on by itself, and a busy or restarted server must not leave the dialog waiting for ever.
export function followExport(ask: () => Promise<ExportView>, on: { view: (v: ExportView) => void; error: (message: string | null) => void }): () => void {
  let stop = false;
  let timer = setTimeout(() => void tick(), 500);
  const tick = async () => {
    let again = 1500;
    try {
      const v = await ask();
      if (stop) return;
      on.error(null); on.view(v);
      if (v.status !== "checking") return;
    } catch (e) {
      if (stop) return;
      on.error(e instanceof Error ? e.message : String(e));
      again = 3000;
    }
    timer = setTimeout(() => void tick(), again);
  };
  return () => { stop = true; clearTimeout(timer); };
}

// ---- what is in the repository, by the names on the drawing -----------------------------------

type Part = { node_id: string; service_id?: string };

function groupBy<T>(all: T[], key: (one: T) => string): Map<string, T[]> {
  const out = new Map<string, T[]>();
  for (const one of all) out.set(key(one), [...(out.get(key(one)) ?? []), one]);
  return out;
}
const sentence = (text: string) => /[.!?]$/.test(text) ? text : `${text}.`;
const listOf = (names: string[]) => names.length < 2 ? names.join("") : `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;

function nameOf(part: Part, nodes: CanvasNode[]): { name: string; service: string } {
  const service = part.service_id ? labelForService(part.service_id) : "";
  return { name: nodes.find((n) => n.id === part.node_id)?.label?.trim() || service || "A part without a name", service };
}

// Everything the repository holds, one line for each service.
export function inRepository(v: ExportView, nodes: CanvasNode[]): { service_id: string; service: string; names: string }[] {
  return [...groupBy(v.included, (part) => part.service_id)].map(([service_id, parts]) => {
    const named = groupBy(parts.map((part) => nameOf(part, nodes).name), (name) => name);
    const service = labelForService(service_id);
    const names = [...named].map(([name, all]) => all.length > 1 ? `${name} (${all.length})` : name).join(", ");
    return { service_id, service, names: names === service ? "" : names };
  }).sort((a, b) => a.service.localeCompare(b.service));
}

// What it does not hold. Parts that are missing for the same reason share a line.
export function leftOut(v: ExportView, nodes: CanvasNode[]): { names: string; why: string }[] {
  return [...groupBy(v.omitted.filter((o) => !o.incomplete), (o) => sentence(o.reason))].map(([why, parts]) => ({
    names: listOf(parts.map((part) => { const { name, service } = nameOf(part, nodes); return service && service !== name ? `${name} (${service})` : name; })), why,
  }));
}

// What is in the code and does not work before something is added.
export function stillNeeds(v: ExportView, nodes: CanvasNode[]): { name: string; needs: string[] }[] {
  return byPart(v, nodes, (o) => !!o.incomplete && !o.not_in_code).map(({ name, says }) => ({ name, needs: says }));
}

// What the drawing says about a part and its code does not. The part needs nothing for it.
export const notInCode = (v: ExportView, nodes: CanvasNode[]) => byPart(v, nodes, (o) => !!o.not_in_code);

function byPart(v: ExportView, nodes: CanvasNode[], which: (o: ExportView["omitted"][number]) => boolean): { name: string; says: string[] }[] {
  return [...groupBy(v.omitted.filter(which), (o) => o.node_id).values()].map((all) => ({ name: nameOf(all[0], nodes).name, says: all.map((o) => sentence(o.reason)) }));
}

export function openValuesLine(v: ExportView): string {
  const n = v.openValues.length;
  if (n === 0) return "";
  return `The drawing does not say ${n === 1 ? "one value" : `${n} values`} that AWS needs. You fill ${n === 1 ? "it" : "them"} in before you deploy: the file terraform.tfvars.example says what to put there.`;
}

// ---- what the checks found --------------------------------------------------------------------

export function failures(v: ExportView): { found: { id: string; detail: string; output: string }[]; todo: string[] } {
  const failed = v.steps.filter((s) => s.status === "failed");
  return {
    found: failed.map((s) => ({ id: s.id, detail: s.detail || `This did not pass: ${s.label}.`, output: s.output ?? "" })),
    todo: [...new Set(failed.flatMap((s) => s.todo ? [s.todo] : []))],
  };
}

// What could not run, with why. "Terraform: a" and "Terraform: b" become "Terraform: a, b" when they share the reason.
export function notChecked(v: ExportView): { what: string; why: string; output: string }[] {
  return [...groupBy(v.steps.filter((s) => s.status === "not_verified"), (s) => s.detail || "It could not run on this computer.")].map(([why, steps]) => ({
    what: steps.map((s) => s.label).map((label, i, all) => i > 0 && label.split(": ")[0] === all[i - 1].split(": ")[0] ? label.slice(label.indexOf(": ") + 2) : label).join(", "),
    why, output: steps.map((s) => s.output).filter(Boolean).join("\n"),
  }));
}

export function branchHint(b: string): string {
  if (!/^[A-Za-z0-9][A-Za-z0-9._/-]{0,98}$/.test(b) || b.includes("..") || b.endsWith("/") || b.endsWith(".lock") || b.includes("//")) return "Use letters, digits and . _ - / in the branch name.";
  return "";
}

export function repoHint(r: string): string {
  const v = r.trim();
  if (v === "") return "Give the address of the repository.";
  if (/^[A-Za-z0-9._-]+@[A-Za-z0-9.-]+:[A-Za-z0-9._/~-]+$/.test(v)) return "";
  let u: URL;
  try { u = new URL(v); } catch { return "Use an https:// or ssh:// address, or git@host:owner/repo."; }
  if (u.protocol !== "https:" && u.protocol !== "ssh:") return "Use an https:// or ssh:// address, or git@host:owner/repo.";
  if (u.password || (u.username && u.protocol === "https:")) return "Remove the username and password. Preflight pushes with your own git credentials.";
  return "";
}
