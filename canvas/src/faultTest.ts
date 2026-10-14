// Wording and input handling for local fault tests (PC-174). The server decides every outcome;
// this phrases them and catches obvious input slips before a request is sent.
import type { LocalFault, LocalFaultResult } from "./api";

export const FAULT_DEFAULTS: Record<string, Record<string, string>> = {
  cut: {},
  latency: { latencyMs: "8000" },
  jitter: { latencyMs: "2000", jitterMs: "1000" },
  drop: { dropPercent: "50" },
  bandwidth: { rateKBps: "5" },
  slow_then_dead: { latencyMs: "2000", deadAfterMs: "6000" },
};

export const PARAM_LABEL: Record<string, string> = {
  latencyMs: "Delay (ms)",
  jitterMs: "Spread (ms)",
  dropPercent: "Share dropped (%)",
  rateKBps: "Rate (KB/s)",
  deadAfterMs: "Cut after (ms)",
};

// toFault builds the wire fault from the form's text values.
export function toFault(kind: string, values: Record<string, string>): LocalFault {
  const f: Record<string, unknown> = { kind };
  for (const [k, v] of Object.entries(values)) if (k in PARAM_LABEL && v.trim() !== "") f[k] = Number(v);
  return f as unknown as LocalFault;
}

export function faultHint(kind: string, values: Record<string, string>): string {
  for (const p of Object.keys(FAULT_DEFAULTS[kind] ?? {})) {
    const n = Number(values[p]);
    if (!Number.isInteger(n) || n < 1) return `${PARAM_LABEL[p]} must be a whole number of at least 1.`;
  }
  if (kind === "drop" && Number(values.dropPercent) > 100) return "A share cannot be more than 100%.";
  if (kind === "jitter" && Number(values.jitterMs) > Number(values.latencyMs)) return "The spread cannot be larger than the delay.";
  return "";
}

export const OUTCOME_COPY: Record<LocalFaultResult["outcome"], string> = {
  confirmed: "Confirmed by this fault",
  not_confirmed: "Not confirmed: the app handled this fault",
  inconclusive: "Inconclusive: no verdict can be drawn from this run",
};

export function obsText(o: { status: number; ms: number; error?: string; timedOut?: boolean }): string {
  if (o.timedOut) return `no answer after ${o.ms} ms`;
  if (o.error) return `no answer (${o.error}) after ${o.ms} ms`;
  return `answered ${o.status} in ${o.ms} ms`;
}
