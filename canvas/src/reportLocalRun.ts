// Wording for the report's local run section (PC-176). Everything shown was stored by the lab; this
// only phrases it. An untested hypothesis is shown as untested, never dropped.
import type { ReportLocalRun } from "./api";

export type LocalHypothesis = ReportLocalRun["hypotheses"][number];

export function hypothesisStatusText(h: LocalHypothesis): string {
  if (h.status === "confirmed") return "Confirmed by a local test";
  if (h.status === "not_confirmed") return "Tested locally — not confirmed";
  return h.evidence ? "AI suspected — not yet confirmed (a local test was inconclusive)" : "AI suspected — not yet confirmed (untested)";
}

export function untestedCount(s: ReportLocalRun): number {
  return s.hypotheses.filter((h) => h.status === "not_yet_confirmed").length;
}

export function locations(h: LocalHypothesis): string {
  return h.citations.map((c) => (c.start_line === c.end_line ? `${c.path}:${c.start_line}` : `${c.path}:${c.start_line}-${c.end_line}`)).join(", ");
}
