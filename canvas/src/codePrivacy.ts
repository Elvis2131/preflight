// Wording for the code-analysis privacy panel (PC-170). Every fact shown comes from the
// server (the disclosure, the recorded consent, the sent-code log); this file only phrases it.
import type { CodePrivacyState, SentRunSummary } from "./api";

export type ConsentView = "unavailable" | "off" | "on" | "needs_renewal";

// consentView names the state in one word. "needs_renewal" is consent that was given but no
// longer covers a send, because the wording, provider or destination changed since.
export function consentView(s: CodePrivacyState): ConsentView {
  if (!s.available) return "unavailable";
  if (s.covered) return "on";
  return s.consent?.granted ? "needs_renewal" : "off";
}

export const CONSENT_COPY: Record<ConsentView, string> = {
  unavailable: "Code analysis is unavailable, so no code can be sent.",
  off: "Code analysis is off. No code is sent anywhere.",
  on: "Code analysis is on for this project. Short snippets may be sent, as described above.",
  needs_renewal: "The description of what is sent has changed since you agreed, so code analysis is off until you agree again.",
};

// destinationLine says where code goes in plain words. leavesMachine is the server's claim,
// derived from the configured provider.
export function destinationLine(d: { destination: string; leavesMachine: boolean }): string {
  return d.leavesMachine ? `Snippets would be sent over the internet to ${d.destination}.` : `Snippets stay on this machine and go only to ${d.destination}.`;
}

export const RUN_ERROR_COPY: Record<string, string> = {
  consent_required: "Not sent: code analysis was off, or your agreement did not cover this provider.",
  scrubber_failed: "Not sent: secrets could not be checked for, so nothing went out.",
  snippet_rejected: "Not sent: the snippets were too large, too many, or from a file that holds secrets.",
  log_failed: "Not sent: this log could not be written.",
  provider_failed: "Sent, but the provider did not return an answer.",
};

// runSummary is one line for the log list: what went out, or that nothing did.
export function runSummary(r: Pick<SentRunSummary, "snippetCount" | "destination" | "error">): string {
  const n = r.snippetCount;
  if (r.error && n === 0) return RUN_ERROR_COPY[r.error.code] ?? `Not sent: ${r.error.detail}`;
  const sent = `${n} snippet${n === 1 ? "" : "s"} sent to ${r.destination}`;
  return r.error ? `${sent}. ${RUN_ERROR_COPY[r.error.code] ?? r.error.detail}` : sent;
}

// redactionSummary counts what was removed from one snippet, never the values.
export function redactionSummary(red?: Record<string, number>): string {
  const entries = Object.entries(red ?? {}).filter(([, n]) => n > 0).sort(([a], [b]) => a.localeCompare(b));
  if (entries.length === 0) return "nothing redacted";
  return entries.map(([k, n]) => `${n} ${k.replaceAll("_", " ")}`).join(", ") + " redacted";
}
