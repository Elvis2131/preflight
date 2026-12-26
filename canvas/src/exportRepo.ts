// Wording for the export dialog (PC-177). The server decides every status; this only says it.
import type { ExportStep, ExportView } from "./api";

export const STEP_STATUS_COPY: Record<ExportStep["status"], string> = {
  running: "Running",
  passed: "Passed",
  failed: "Failed",
  not_verified: "Not verified",
};

export function statusLine(v: ExportView): string {
  switch (v.status) {
    case "needs_acknowledgement": return "The repository would not hold all of your design. See what is missing first.";
    case "checking": return "Checking the repository before handing it over…";
    case "failed": return "A check failed, so nothing is exported. The failing step is below.";
    case "needs_unverified_acknowledgement": return "Every check that ran passed, but some could not run on this machine.";
    case "ready": return "The repository passed its checks.";
  }
}

// What the repository would lack, in two lists: components it leaves out, and components it holds that still need more.
export function missingParts(v: ExportView): { title: string; parts: ExportView["omitted"] }[] {
  return [
    { title: "Not in the repository:", parts: v.omitted.filter((o) => !o.incomplete) },
    { title: "In the repository, but still missing:", parts: v.omitted.filter((o) => o.incomplete) },
  ].filter((list) => list.parts.length > 0);
}

// The one thing a person can do about a status that holds the export back.
export function nextStep(v: ExportView): "acknowledge_omitted" | "wait" | "fix" | "acknowledge_unverified" | "export" {
  return ({ needs_acknowledgement: "acknowledge_omitted", checking: "wait", failed: "fix", needs_unverified_acknowledgement: "acknowledge_unverified", ready: "export" } as const)[v.status];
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
