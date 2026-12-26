// Wording for code-analysis hypotheses (PC-171). The server decides every status; this only says it.
import type { CodeAnalysisApp, CodeHypothesis, HypothesisStatus } from "./api";

export const STATUS_COPY: Record<HypothesisStatus, string> = {
  not_yet_confirmed: "AI suspected — not yet confirmed",
  confirmed: "Confirmed by a local test",
  not_confirmed: "Tested locally — not confirmed",
};

export function citationText(c: { path: string; startLine: number; endLine: number }): string {
  return c.startLine === c.endLine ? `${c.path}:${c.startLine}` : `${c.path}:${c.startLine}-${c.endLine}`;
}

export const APP_STATUS_COPY: Record<CodeAnalysisApp["status"], string> = {
  analysed: "Analyzed",
  refused: "Nothing was sent",
  no_snippets: "Nothing to analyze",
  source_error: "Source could not be read",
};

// Group by box, in the order the server gave them; unconfirmed hypotheses stay unconfirmed here.
export function groupByBox(hs: CodeHypothesis[]): Map<string, CodeHypothesis[]> {
  const m = new Map<string, CodeHypothesis[]>();
  for (const h of hs) m.set(h.nodeId, [...(m.get(h.nodeId) ?? []), h]);
  return m;
}
